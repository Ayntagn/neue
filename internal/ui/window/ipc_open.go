package window

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
	"github.com/caelyreth/incipit/internal/app/workspace"
)

// openFromIPC runs on the UI thread. A new floating page is registered without
// ever mounting it on the Desk; existing columns move with their reading place.
func (a *AppState) openFromIPC(ctx context.Context, req ipc.Request) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := req.ValidateOpen(); err != nil {
		return err
	}
	if u := strings.TrimSpace(req.URL); u != "" {
		return a.openIPCURL(ctx, u, req)
	}
	path := a.resolveIPCPath(req.Path)
	heading := strings.TrimSpace(req.Heading)
	existing := a.diskSessionForPath(path)
	if existing != nil && !req.Split {
		if fp := a.floatingForPage(existing.page); fp != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
			a.focusFloatingPane(fp)
			a.scrollFloatingNoteToHeading(fp, existing, heading)
			return nil
		}
	}
	if req.Float && !isMarkdownPath(path) {
		return fmt.Errorf("floating note must be a Markdown file: %s", path)
	}
	vb, err := a.ensureVault()
	if err != nil {
		return err
	}
	// Only unwind registrations created by this request. A previously opened
	// loose file remains in the library even if it is no longer readable.
	if _, mounted := vb.mgr.VaultForPath(path); !mounted {
		loose := false
		for _, file := range vb.mgr.LooseFiles() {
			if file.Path == path {
				loose = true
				break
			}
		}
		if !loose {
			_, indexed := vb.index.Note(path)
			defer func() {
				if err != nil {
					err = errors.Join(err, vb.mgr.CloseLooseFile(path))
					if !indexed {
						vb.index.RemoveFile(path)
					}
				}
			}()
		}
	}
	sess, err := a.prepareDiskOpenUntracked(path)
	if err != nil {
		return err
	}
	if existing == nil {
		defer func() {
			if err != nil {
				_ = a.Workspace.Discard(sess.page)
				a.dropSession(sess.page)
			}
		}()
	}
	if req.Float {
		if err := a.loadFloatingSheet(sess.page); err != nil {
			return err
		}
		col, onDesk := a.ipcMatchingColumn(func(id workspace.PageID) bool { return id == sess.page })
		if err := ctx.Err(); err != nil {
			return err
		}
		var fp *floatingPane
		if onDesk {
			fp, err = a.floatColumn(col)
		} else {
			fp, err = a.floatNewPage(sess.page)
		}
		if err != nil {
			return err
		}
		vb.mgr.TouchNoteOpened(path, time.Now())
		a.bumpVaultState()
		a.scrollFloatingNoteToHeading(fp, sess, heading)
		return nil
	}
	mode := openInPlace
	if req.Split {
		mode = openBeside
	} else if a.ipcProtectFrontColumn() {
		mode = openNewTab
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := a.placeDiskSession(sess, mode); err != nil {
		return err
	}
	vb.mgr.TouchNoteOpened(path, time.Now())
	a.scrollOpenedNoteToHeading(sess, heading)
	a.ensureMainWindowVisible()
	return nil
}

func (a *AppState) ipcProtectFrontColumn() bool {
	col, ok := a.Workspace.Front()
	if !ok {
		return false
	}
	id, _ := a.Workspace.ColumnPage(col)
	cp, tp := a.codes[id], a.terminals[id]
	protected := cp != nil && cp.doc.dirty() ||
		tp != nil && a.Product.Toolkit.Terminal.Normalized().ConfirmClose && tp.hasForegroundChild()
	return protected && !a.hasOtherView(id, col)
}

// Prefer the selected column when the same page has two independent views.
func (a *AppState) ipcMatchingColumn(match func(workspace.PageID) bool) (workspace.ColumnID, bool) {
	front, hasFront := a.Workspace.Front()
	if hasFront {
		if id, ok := a.Workspace.ColumnPage(front); ok && match(id) {
			return front, true
		}
	}
	for _, col := range a.Workspace.Columns() {
		if (!hasFront || col.ID != front) && match(col.Page.ID) {
			return col.ID, true
		}
	}
	return 0, false
}

func (a *AppState) openIPCURL(ctx context.Context, raw string, req ipc.Request) error {
	match := func(id workspace.PageID) bool {
		bp := a.browsers[id]
		if bp == nil {
			return false
		}
		bp.mu.Lock()
		private, mode, loading, requested := bp.privateMode, bp.mode, bp.loading, bp.lastRequestedURL
		ws, webURL, pg := bp.webSession, bp.webURL, bp.page
		bp.mu.Unlock()
		if private {
			return false
		}
		// The old document may still be displayed while a new URL loads. A
		// successful redirect is also the same request, not a second browser.
		if mode == browserModeLite {
			if loading || requested == raw {
				return requested == raw
			}
			return pg != nil && pg.FinalURL == raw
		}
		if ws != nil {
			if live, err := ws.CurrentURL(); err == nil && live != "" {
				return live == raw
			}
		}
		return webURL != "" && webURL == raw
	}
	if !req.Split {
		for _, fp := range a.floating {
			if match(fp.tab.SheetID) {
				if err := ctx.Err(); err != nil {
					return err
				}
				a.focusFloatingPane(fp)
				return nil
			}
		}
	}
	if req.Float {
		col, ok := a.ipcMatchingColumn(match)
		if err := ctx.Err(); err != nil {
			return err
		}
		if ok {
			_, err := a.floatColumn(col)
			return err
		}
		_, err := a.openFloatingBrowser(raw)
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := a.OpenBrowser(raw, req.Split); err != nil {
		return err
	}
	a.ensureMainWindowVisible()
	return nil
}
