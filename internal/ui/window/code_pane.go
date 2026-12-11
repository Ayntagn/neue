package window

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	codeFloatDefaultW = 760
	codeFloatDefaultH = 620
	codeFloatMinW     = 420
	codeFloatMinH     = 300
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

// codePane hosts a minimalist code file editor either embedded inside the Desk
// (as a workspace.Session with shell.Page Kind="code") or inside a standalone
// native floating window (--float).
type codePane struct {
	app    *AppState
	pageID workspace.PageID // 0 while floating-only

	doc *codeDoc
	hl  *codeHighlighter

	vscroll ui.ScrollState
	lines   ui.TextLines
	wrap    bool

	pendingSel        *[2]int
	pendingScrollLine int
	pendingCmd        func(cp *codePane)
	focusEditor       bool

	// Lightweight in-file Find (⌘F) & Go to Line (⌃G) overlays.
	findOpen     bool
	findQuery    string
	findFocus    bool
	findCase     bool
	findMatchIdx int

	gotoOpen  bool
	gotoInput string
	gotoFocus bool

	confirmClosePending bool
	forceClose          bool

	// Floating window handle when opened with --float or popped out from Desk.
	floatWin *mygo.Window

	mu      sync.Mutex
	waiters []chan struct{}
	closed  bool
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

func (cp *codePane) addWaiter() <-chan struct{} {
	ch := make(chan struct{})
	cp.mu.Lock()
	if cp.closed {
		close(ch)
	} else {
		cp.waiters = append(cp.waiters, ch)
	}
	cp.mu.Unlock()
	return ch
}

func (cp *codePane) notifyWaiters() {
	cp.mu.Lock()
	if cp.closed {
		cp.mu.Unlock()
		return
	}
	cp.closed = true
	waiters := cp.waiters
	cp.waiters = nil
	cp.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}

func (cp *codePane) close() {
	if cp == nil {
		return
	}
	if cp.hl != nil {
		cp.hl.close()
	}
	cp.notifyWaiters()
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

func (cp *codePane) openFind() {
	if cp == nil {
		return
	}
	cp.gotoOpen = false
	cp.findOpen = true
	cp.findFocus = true
}

func (cp *codePane) openGoToLine() {
	if cp == nil {
		return
	}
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
		if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.floatWin.SetTitle(cp.Title())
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

func (a *AppState) findOpenCodeByPath(absPath string) (*codePane, bool, bool) {
	if a == nil || absPath == "" {
		return nil, false, false
	}
	key := canonicalDiskKey(absPath)
	for _, cp := range a.codes {
		if cp != nil && cp.canonicalKey() == key {
			return cp, true, false
		}
	}
	if cp, ok := a.floatingCodes[key]; ok && cp != nil {
		return cp, true, true
	}
	return nil, false, false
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
	if existing, found, isFloat := a.findOpenCodeByPath(clean); found {
		existing.doc.checkExternalChange(true)
		existing.jumpToLineCol(opts.Line, opts.Col)
		waitCh := existing.addWaiter()
		if opts.Float && !isFloat {
			a.FloatCodePane(existing)
		} else if !opts.Float && isFloat {
			a.DockFloatingCodePane(existing)
		} else if isFloat && existing.floatWin != nil && !existing.floatWin.IsDestroyed() {
			existing.floatWin.Restore()
			existing.floatWin.Focus()
		} else if !isFloat {
			_ = a.Workspace.Open(existing.pageID)
			a.selectMounted()
			if a.Shell != nil {
				a.Shell.ShowDesk()
			}
			a.ensureMainWindowVisible()
		}
		a.redraw()
		return existing, waitCh, nil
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
	}
	cp.jumpToLineCol(opts.Line, opts.Col)
	waitCh := cp.addWaiter()

	if opts.Float {
		a.openCodeFloatingWindow(cp)
		return cp, waitCh, nil
	}
	if err := a.mountCodePaneOnDesk(cp, opts); err != nil {
		cp.close()
		return nil, nil, err
	}
	return cp, waitCh, nil
}

func (a *AppState) mountCodePaneOnDesk(cp *codePane, opts codeOpenOptions) error {
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil {
			a.Workspace.SetTree(shellTree)
		}
	}

	pageID, err := a.Workspace.CreatePageFrom(func(workspace.PageID) (workspace.Session, error) {
		return cp, nil
	})
	if err != nil {
		return err
	}
	cp.pageID = pageID
	if a.codes == nil {
		a.codes = map[workspace.PageID]*codePane{}
	}
	a.codes[pageID] = cp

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
		delete(a.codes, pageID)
		_ = a.Workspace.Discard(pageID)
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

// FloatCodePane detaches an embedded Desk code pane into a standalone native
// floating window without losing unsaved edits, undo history, or --wait callers.
func (a *AppState) FloatCodePane(cp *codePane) {
	if a == nil || cp == nil {
		return
	}
	if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
		cp.floatWin.Restore()
		cp.floatWin.Focus()
		return
	}
	if cp.pageID != 0 {
		pid := cp.pageID
		cp.pageID = 0
		delete(a.codes, pid)
		_ = a.Workspace.ClosePage(pid)
		_ = a.Workspace.Discard(pid)
		a.selectMounted()
		if a.Shell != nil {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
			a.deskTreeDirty = true
		}
	}
	a.openCodeFloatingWindow(cp)
	a.redraw()
}

// DockFloatingCodePane moves a floating code window back into the Desk without
// losing edits, undo history, or --wait callers.
func (a *AppState) DockFloatingCodePane(cp *codePane) {
	if a == nil || cp == nil {
		return
	}
	key := cp.canonicalKey()
	delete(a.floatingCodes, key)
	win := cp.floatWin
	cp.floatWin = nil
	if win != nil && !win.IsDestroyed() {
		cp.forceClose = true
		win.Destroy()
		cp.forceClose = false
	}
	_ = a.mountCodePaneOnDesk(cp, codeOpenOptions{Path: cp.doc.path})
}

func (a *AppState) openCodeFloatingWindow(cp *codePane) {
	if a == nil || cp == nil {
		return
	}
	key := cp.canonicalKey()
	if a.floatingCodes == nil {
		a.floatingCodes = map[string]*codePane{}
	}
	a.floatingCodes[key] = cp

	if a.mainWindow == nil {
		// Headless unit test mode: keep floating pane tracked without spawning an OS window.
		return
	}

	bg := colorHex(a.Shell.Settings.Semantic().Surface.Page)
	opts := mygo.WindowOptions{
		Title:                cp.Title(),
		Width:                codeFloatDefaultW,
		Height:               codeFloatDefaultH,
		MinWidth:             codeFloatMinW,
		MinHeight:            codeFloatMinH,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 12, Y: 10},
		Content:              ui.View(func(c *ui.Context) { a.codeFloatingWindowView(c, cp) }),
		BackgroundColor:      bg,
	}
	if !a.mainWindow.IsDestroyed() {
		mb := a.mainWindow.Bounds()
		if mb.Width > 0 && mb.Height > 0 {
			offset := len(a.floatingCodes) * 24
			opts.Position = &mygo.Point{
				X: mb.X + max(24, (mb.Width-codeFloatDefaultW)/2) + offset,
				Y: mb.Y + max(32, (mb.Height-codeFloatDefaultH)/2) + offset,
			}
		}
	}

	win := mygo.NewWindow(opts)
	win.OnFocus(func() {
		if reloaded, _ := cp.doc.checkExternalChange(true); reloaded {
			a.wakeNonBlocking()
		}
	})
	win.OnClose(func(ev *mygo.CloseEvent) {
		if cp.forceClose {
			return
		}
		if cp.doc.dirty() && !cp.confirmClosePending {
			cp.confirmClosePending = true
			ev.PreventDefault()
			a.wakeNonBlocking()
		}
	})
	win.OnClosed(func() {
		if cp.floatWin == win {
			cp.floatWin = nil
		}
		if existing, ok := a.floatingCodes[key]; ok && existing == cp {
			delete(a.floatingCodes, key)
			if cp.pageID == 0 {
				cp.close()
			}
		}
		a.redraw()
	})
	cp.floatWin = win
	win.Focus()
}

func (a *AppState) closeAllFloatingCodeWindows() {
	if a == nil {
		return
	}
	for k, cp := range a.floatingCodes {
		delete(a.floatingCodes, k)
		if cp == nil {
			continue
		}
		cp.forceClose = true
		if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.floatWin.Destroy()
		}
		cp.floatWin = nil
		cp.close()
	}
}

func (a *AppState) closeCodes() {
	if a == nil {
		return
	}
	a.closeAllFloatingCodeWindows()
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

func (a *AppState) codePaneTheme(c *ui.Context) (theme.Theme, float32) {
	semantic := a.Shell.Settings.Semantic()
	uiSize := a.Shell.Settings.UIFontSize
	if uiSize <= 0 {
		uiSize = theme.DefaultUIFontSize
	}
	return semantic, uiSize / theme.DefaultUIFontSize
}
