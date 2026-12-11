package window

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo/ui"
)

type codeOpenOptions struct {
	Path       string
	Line       int
	Col        int
	Mode       string // "", "slide", "split", "tab", "replace"
	Float      bool
	ReadOnly   bool
	SourcePage string
}

// The native text widget owns selection and scroll, not the text buffer.
// Keep the view state by column so a split and its detached sibling do not
// overwrite one another's place.
type codeColumnView struct {
	host      *floatingPane // nil while on the Desk
	focused   bool
	selection [2]int
	scroll    ui.ScrollState
	lines     ui.TextLines
	// SetTextSelection reveals the caret during layout. Restore the independent
	// viewport only after that layout has committed the new host's scroll limits.
	viewport      workspace.ScrollPosition
	restoreScroll bool
}

func (cp *codePane) codeEditorFocused(col workspace.ColumnID) bool {
	view := cp.views[columnName(col)]
	return view != nil && view.focused
}

func (cp *codePane) pruneColumnViews() {
	for key := range cp.views {
		col, _ := columnOf(key)
		if fp := cp.app.floating[col]; fp != nil && fp.tab.SheetID == cp.pageID {
			continue
		}
		if page, ok := cp.app.Workspace.ColumnPage(col); ok && page == cp.pageID {
			continue
		}
		delete(cp.views, key)
		if cp.editColumn == key {
			cp.editColumn = ""
		}
	}
}

// codePane is the editor session shared by the page's Desk and native hosts.
type codePane struct {
	app    *AppState
	pageID workspace.PageID

	doc *codeDoc
	hl  *codeHighlighter

	views      map[string]*codeColumnView
	editColumn string // column targeted by the next programmatic selection or queued edit

	pendingSel        *[2]int
	pendingScrollLine int
	pendingCmd        func(cp *codePane)
	focusEditor       bool

	// Lightweight in-file Find (⌘F) & Go to Line (⌃G) overlays.
	overlayColumn string
	findOpen     bool
	findQuery    string
	findFocus    bool
	findCase     bool
	findMatchIdx int

	gotoOpen  bool
	gotoInput string
	gotoFocus bool

	confirmClosePending bool
	done                chan struct{} // closed on final page release, never on a host change
}

// Title implements workspace.Session.
func (cp *codePane) Title() string {
	if cp == nil || cp.doc == nil {
		return ""
	}
	name := cp.doc.baseName()
	if cp.doc.dirty() {
		return name + " •"
	}
	return name
}

func (cp *codePane) close() {
	if cp == nil {
		return
	}
	if cp.hl != nil {
		cp.hl.close()
	}
	if cp.done != nil {
		close(cp.done)
		cp.done = nil
	}
}

func (cp *codePane) jumpToLineCol(line, col int) {
	if cp == nil || cp.doc == nil || cp.doc.buf == nil {
		return
	}
	if line <= 0 {
		return
	}
	off := codeOffsetForLineCol(cp.doc.buf.String(), line, col)
	cp.pendingSel = &[2]int{off, off}
	cp.pendingScrollLine = line
	cp.focusEditor = true
}

func (cp *codePane) openFindFor(column string) {
	if cp == nil {
		return
	}
	cp.overlayColumn, cp.editColumn = column, column
	cp.gotoOpen = false
	cp.findOpen = true
	cp.findFocus = true
}

func (cp *codePane) openGoToLine(column string) {
	if cp == nil {
		return
	}
	cp.overlayColumn, cp.editColumn = column, column
	cp.findOpen = false
	cp.gotoOpen = true
	cp.gotoFocus = true
	cp.gotoInput = ""
}

func (cp *codePane) save() error {
	if cp == nil || cp.doc == nil {
		return nil
	}
	err := cp.doc.save()
	if err == nil {
		cp.confirmClosePending = false
		if cp.app != nil {
			cp.app.refreshShell()
			cp.app.redraw()
		}
	}
	return err
}

func (cp *codePane) canonicalKey() string {
	if cp == nil || cp.doc == nil {
		return ""
	}
	return canonicalDiskKey(cp.doc.path)
}

func (a *AppState) findOpenCodeByPath(absPath string) *codePane {
	if a == nil || absPath == "" {
		return nil
	}
	key := canonicalDiskKey(absPath)
	for _, cp := range a.codes {
		if cp != nil && cp.canonicalKey() == key {
			return cp
		}
	}
	return nil
}

// OpenCodeFile opens a minimalist code file editor either embedded in the Desk
// (default, smartly docking beside the originating terminal or joining the
// active code sliding strip) or in a standalone native floating window (--float).
func (a *AppState) OpenCodeFile(opts codeOpenOptions) (*codePane, <-chan struct{}, error) {
	if a == nil || a.Workspace == nil {
		return nil, nil, fmt.Errorf("window: workspace unavailable")
	}
	clean := filepath.Clean(opts.Path)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = filepath.Clean(abs)
	}

	// Reuse already-open code editor for the same file if present.
	if existing := a.findOpenCodeByPath(clean); existing != nil {
		fp := a.floatingForPage(existing.pageID)
		var target workspace.ColumnID
		if opts.Float && fp != nil {
			target = fp.tab.ColumnID
			a.focusFloatingPane(fp)
		} else if col, ok := a.ipcMatchingColumn(func(id workspace.PageID) bool { return id == existing.pageID }); ok {
			target = col
			if opts.Float {
				if _, err := a.floatColumn(col); err != nil {
					return nil, nil, err
				}
			} else {
				if err := a.Workspace.Focus(col); err != nil {
					return nil, nil, err
				}
				a.selectMounted()
				if a.Shell != nil {
					a.Shell.ShowDesk()
				}
				a.ensureMainWindowVisible()
			}
		} else if fp != nil {
			target = fp.tab.ColumnID
			if err := a.dockFloatingPane(fp); err != nil {
				return nil, nil, err
			}
		} else {
			return nil, nil, workspace.ErrColumnNotFound
		}
		if opts.Line > 0 {
			existing.editColumn = columnName(target)
		}
		existing.doc.checkExternalChange(true)
		existing.jumpToLineCol(opts.Line, opts.Col)
		a.redraw()
		return existing, existing.done, nil
	}

	doc, err := loadCodeDoc(clean, opts.ReadOnly)
	if err != nil {
		return nil, nil, err
	}
	cp := &codePane{
		app:         a,
		doc:         doc,
		hl:          newCodeHighlighter(doc.language, a.wakeNonBlocking),
		focusEditor: true,
		done:        make(chan struct{}),
	}
	cp.jumpToLineCol(opts.Line, opts.Col)
	pageID, err := a.Workspace.CreatePageFrom(func(workspace.PageID) (workspace.Session, error) {
		return cp, nil
	})
	if err != nil {
		cp.close()
		return nil, nil, err
	}
	cp.pageID = pageID
	if a.codes == nil {
		a.codes = make(map[workspace.PageID]*codePane)
	}
	a.codes[pageID] = cp
	if opts.Float {
		_, err = a.floatNewPage(pageID)
	} else {
		err = a.mountCodePaneOnDesk(pageID, opts)
	}
	if err != nil {
		delete(a.codes, pageID)
		_ = a.Workspace.Discard(pageID)
		cp.close()
		return nil, nil, err
	}
	return cp, cp.done, nil
}

func (a *AppState) mountCodePaneOnDesk(pageID workspace.PageID, opts codeOpenOptions) error {
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil {
			a.Workspace.SetTree(shellTree)
		}
	}

	// Locate optional source terminal pane and any already-open code pane so the
	// code editor pops cleanly beside the terminal without ever clobbering it.
	var sourcePaneID, existingCodePaneID workspace.PaneID
	if opts.SourcePage != "" {
		if pid, ok := pageIDFromName(opts.SourcePage); ok {
			sourcePaneID = a.paneIDForPage(pid)
		}
	}
	for id := range a.codes {
		if id == pageID {
			continue
		}
		if pid := a.paneIDForPage(id); pid != "" {
			existingCodePaneID = pid
			break
		}
	}
	frontPane, hasFront := a.Workspace.FrontPane()

	placeErr := error(nil)
	switch strings.ToLower(strings.TrimSpace(opts.Mode)) {
	case "replace":
		placeErr = a.Workspace.OpenInPlace(pageID)
	case "tab":
		anchor := existingCodePaneID
		if anchor == "" && hasFront && frontPane != sourcePaneID {
			anchor = frontPane
		}
		if anchor != "" {
			_, placeErr = a.Workspace.StackSheet(anchor, pageID)
		} else if sourcePaneID != "" {
			_, _, placeErr = a.Workspace.SplitHorizontal(sourcePaneID, pageID)
		} else {
			placeErr = a.Workspace.Open(pageID)
		}
	case "split":
		anchor := existingCodePaneID
		if anchor == "" {
			anchor = sourcePaneID
		}
		if anchor == "" && hasFront {
			anchor = frontPane
		}
		if anchor != "" {
			_, _, placeErr = a.Workspace.SplitHorizontal(anchor, pageID)
		} else {
			placeErr = a.Workspace.Open(pageID)
		}
	case "slide":
		anchor := existingCodePaneID
		if anchor == "" {
			anchor = sourcePaneID
		}
		if anchor == "" && hasFront {
			anchor = frontPane
		}
		if anchor != "" {
			_, _, placeErr = a.Workspace.SlideSheet(anchor, pageID, false)
		} else {
			placeErr = a.Workspace.Open(pageID)
		}
	default:
		// Smart default:
		// 1. Existing code pane -> slide smoothly alongside it in the code strip.
		// 2. Invoked from terminal -> pop beside terminal (slide in StripMode, else 2D split).
		// 3. Otherwise open beside front pane (slide if inside strip or StripMode, else split).
		switch {
		case existingCodePaneID != "":
			_, _, placeErr = a.Workspace.SlideSheet(existingCodePaneID, pageID, false)
		case sourcePaneID != "":
			if a.stripModeEnabled() || a.Workspace.PaneInStrip(sourcePaneID) {
				_, _, placeErr = a.Workspace.SlideSheet(sourcePaneID, pageID, false)
			} else {
				_, _, placeErr = a.Workspace.SplitHorizontal(sourcePaneID, pageID)
			}
		case hasFront:
			if a.stripModeEnabled() || a.Workspace.PaneInStrip(frontPane) {
				_, _, placeErr = a.Workspace.SlideSheet(frontPane, pageID, false)
			} else {
				_, _, placeErr = a.Workspace.SplitHorizontal(frontPane, pageID)
			}
		default:
			placeErr = a.Workspace.Open(pageID)
		}
	}
	if placeErr != nil {
		return placeErr
	}

	a.selectMounted()
	if a.Shell != nil {
		a.Shell.RestoreDeskTree(a.Workspace.Tree())
		a.deskTreeDirty = true
		a.Shell.ShowDesk()
	}
	a.ensureMainWindowVisible()
	a.markMenuDirty()
	a.redraw()
	return nil
}

func (a *AppState) paneIDForPage(pageID workspace.PageID) workspace.PaneID {
	if a == nil || a.Workspace == nil {
		return ""
	}
	tree := a.Workspace.Tree()
	if tree == nil {
		return ""
	}
	for _, leaf := range tree.Leaves() {
		for _, tab := range leaf.Tabs {
			if tab.SheetID == pageID {
				return leaf.ID
			}
		}
	}
	return ""
}

func pageIDFromName(name string) (workspace.PageID, bool) {
	n, err := strconv.Atoi(strings.TrimSpace(name))
	if err != nil || n < 0 {
		return 0, false
	}
	return workspace.PageID(n), true
}

func (a *AppState) closeCodes() {
	if a == nil {
		return
	}
	for id, cp := range a.codes {
		delete(a.codes, id)
		if cp != nil {
			cp.close()
		}
	}
}

func (a *AppState) activeCodePane() (*codePane, bool) {
	if a == nil || a.Workspace == nil {
		return nil, false
	}
	col, ok := a.Workspace.Front()
	if !ok {
		return nil, false
	}
	page, ok := a.Workspace.ColumnPage(col)
	if !ok {
		return nil, false
	}
	cp, ok := a.codes[page]
	return cp, ok && cp != nil
}

// resolveCodePaneForColumn returns the codePane backing colName, if any.
func (a *AppState) resolveCodePaneForColumn(colName string) (*codePane, bool) {
	col, ok := columnOf(colName)
	if !ok {
		return nil, false
	}
	page, ok := a.Workspace.ColumnPage(col)
	if !ok {
		return nil, false
	}
	cp, ok := a.codes[page]
	return cp, ok && cp != nil
}
