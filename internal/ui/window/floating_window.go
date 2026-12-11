package window

import (
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// A window owns a view, not its underlying document, PTY or browser session.
// The same column cannot be in the floating registry and the Desk tree.
// A native callback must still own *this instance* before acting on its tab.
type floatingPane struct {
	tab       workspace.PaneTab
	win       *mygo.Window
	sheet     floatingSheetState
	pinned    bool
	palette   bool
	claim     bool
	approved  bool
	lastTitle string
	edited    bool
}

func (a *AppState) floatColumn(col workspace.ColumnID) (*floatingPane, error) {
	if fp := a.floating[col]; fp != nil {
		a.focusFloatingPane(fp)
		return fp, nil
	}
	id, ok := a.Workspace.ColumnPage(col)
	if !ok {
		return nil, workspace.ErrColumnNotFound
	}
	if err := a.loadFloatingSheet(id); err != nil {
		return nil, err
	}
	a.captureViews()
	place, _ := a.Workspace.Place(col)
	fp := &floatingPane{tab: workspace.PaneTab{SheetID: id, ColumnID: col, Place: place}, claim: true}
	if a.sessions[id] != nil {
		a.prepareFloatingSheet(fp)
	}
	tab, err := a.Workspace.DetachColumn(col)
	if err != nil {
		return nil, err
	}
	fp.tab = tab
	a.registerFloating(fp)
	a.projectTransferredLayout()
	a.showFloating(fp)
	return fp, nil
}

func (a *AppState) floatNewPage(id workspace.PageID) (*floatingPane, error) {
	if err := a.loadFloatingSheet(id); err != nil {
		return nil, err
	}
	tab, err := a.Workspace.NewDetachedTab(id)
	if err != nil {
		return nil, err
	}
	fp := &floatingPane{tab: tab, claim: true}
	a.registerFloating(fp)
	if a.sessions[id] != nil {
		a.prepareFloatingSheet(fp)
	}
	a.showFloating(fp)
	return fp, nil
}

func (a *AppState) loadFloatingSheet(id workspace.PageID) error {
	s := a.sessions[id]
	if s == nil || s.engine != nil {
		return nil
	}
	e, err := a.openEngine(s)
	if err != nil {
		return err
	}
	s.setEngine(e)
	a.trackOpenSession(s)
	return nil
}

func (a *AppState) projectTransferredLayout() {
	a.selectMounted()
	a.Shell.RestoreDeskTree(a.Workspace.Tree())
	a.deskTreeDirty = true
}

func (a *AppState) registerFloating(fp *floatingPane) {
	if a.floating == nil {
		a.floating = make(map[workspace.ColumnID]*floatingPane)
	}
	a.floating[fp.tab.ColumnID] = fp
}

func (a *AppState) ownsFloating(fp *floatingPane) bool {
	return fp != nil && a.floating[fp.tab.ColumnID] == fp
}

func (a *AppState) unregisterFloating(fp *floatingPane) {
	delete(a.floating, fp.tab.ColumnID)
	if a.focusedFloat == fp {
		a.focusedFloat = nil
	}
	a.publishFloatingWindows()
	a.markMenuDirty()
}

func (a *AppState) floatingForPage(id workspace.PageID) *floatingPane {
	if f := a.focusedFloat; f != nil && f.tab.SheetID == id {
		return f
	}
	var first *floatingPane
	for _, f := range a.floating {
		if f.tab.SheetID == id && (first == nil || f.tab.ColumnID < first.tab.ColumnID) {
			first = f
		}
	}
	return first
}

func (a *AppState) floatingForWindow(w *mygo.Window) *floatingPane {
	if len(a.floating) == 0 {
		return nil
	}
	if w == nil {
		w = mygo.FocusedWindow()
		if w == nil {
			return a.focusedFloat
		}
	}
	for _, fp := range a.floating {
		if fp.win == w {
			return fp
		}
	}
	return nil
}

func (a *AppState) showFloating(fp *floatingPane) {
	if !a.nativeUI.Load() {
		if a.browsers[fp.tab.SheetID] != nil {
			a.floatingBrowserHostChanged(fp.tab.SheetID, nil)
		}
		a.focusFloatingPane(fp)
		return
	}
	pg, _ := a.Workspace.Page(fp.tab.SheetID)
	fp.lastTitle = pg.Title
	win := mygo.NewWindow(mygo.WindowOptions{
		Title: pg.Title, Width: 760, Height: 620, MinWidth: 420, MinHeight: 300,
		Hidden: true, TitleBarStyle: mygo.TitleBarHidden, TitleBarHeight: 36,
		TrafficLightPosition: &mygo.Point{X: 12, Y: 10},
		Content: ui.View(func(c *ui.Context) { a.floatingView(c, fp) }),
		BackgroundColor: colorHex(a.Shell.Settings.Semantic().Surface.Page),
	})
	fp.win = win
	a.publishFloatingWindows()
	win.OnFocus(func() {
		if !a.ownsFloating(fp) {
			return
		}
		a.focusedFloat = fp
		if cp := a.codes[fp.tab.SheetID]; cp != nil {
			cp.doc.checkExternalChange(true)
		}
		a.markMenuDirty()
		a.syncMenu()
		win.Invalidate()
	})
	win.OnBlur(func() {
		if a.focusedFloat == fp {
			a.focusedFloat = nil
		}
		a.markMenuDirty()
		a.syncMenu()
	})
	win.OnClose(func(e *mygo.CloseEvent) {
		if a.ownsFloating(fp) && !a.allowFloatingClose(fp) {
			e.PreventDefault()
		}
	})
	win.OnClosed(func() { a.finishFloatingClose(fp) })
	if a.browsers[fp.tab.SheetID] != nil {
		a.floatingBrowserHostChanged(fp.tab.SheetID, win)
	}
	win.Show()
}

func (a *AppState) focusFloatingPane(fp *floatingPane) {
	if !a.ownsFloating(fp) {
		return
	}
	if fp.win != nil {
		fp.win.Restore()
		fp.win.Focus()
		fp.win.Invalidate()
	} else {
		a.focusedFloat = fp
	}
}

func (a *AppState) dockFloatingPane(fp *floatingPane) error {
	if !a.ownsFloating(fp) {
		return workspace.ErrColumnNotFound
	}
	if err := a.Workspace.AttachColumn(fp.tab); err != nil {
		return err
	}
	if a.sessions[fp.tab.SheetID] != nil {
		a.dockFloatingSheet(fp)
	}
	a.unregisterFloating(fp)
	a.projectTransferredLayout()
	a.Shell.ShowDesk()
	a.ensureMainWindowVisible()
	if a.browsers[fp.tab.SheetID] != nil {
		a.floatingBrowserHostChanged(fp.tab.SheetID, a.mainWindow)
	}
	retireNativeWindow(fp.win)
	a.redraw()
	return nil
}

// Closing an old host after a dock or explicit deletion cannot release a view
// which has already moved. Window.Update always queues, even on the UI thread.
func retireNativeWindow(win *mygo.Window) {
	if win != nil && !win.IsDestroyed() {
		win.Update(func() { win.Close() })
	}
}

func (a *AppState) floatNamedColumn(name string) {
	col, ok := columnOf(name)
	if !ok {
		return
	}
	a.deferWindowAction(func() {
		if _, err := a.floatColumn(col); err != nil {
			a.fail(locales.CouldntOpenPage(), err)
		}
	})
}
