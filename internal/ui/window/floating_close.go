package window

import (
	"strconv"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/locales"
)

func (a *AppState) requestFloatingClose(fp *floatingPane) { a.queueFloatingClose(fp, false) }
func (a *AppState) confirmFloatingClose(fp *floatingPane) { a.queueFloatingClose(fp, true) }

func (a *AppState) queueFloatingClose(fp *floatingPane, confirmed bool) {
	if !a.ownsFloating(fp) {
		return
	}
	closeTarget := func() {
		if !a.ownsFloating(fp) || a.closing.Load() {
			return
		}
		fp.approved = confirmed && a.floatingClosePending(fp)
		if fp.win != nil {
			fp.win.Close()
		} else if a.allowFloatingClose(fp) {
			a.finishFloatingClose(fp)
		}
		fp.approved = false
	}
	if fp.win == nil {
		closeTarget()
	} else {
		fp.win.Update(closeTarget)
	}
}

func (a *AppState) floatingClosePending(fp *floatingPane) bool {
	if cp := a.codes[fp.tab.SheetID]; cp != nil {
		return cp.confirmClosePending
	}
	if tp := a.terminals[fp.tab.SheetID]; tp != nil {
		return tp.isConfirmClosePending()
	}
	return false
}

func (a *AppState) hasOtherView(page workspace.PageID, except workspace.ColumnID) bool {
	for _, fp := range a.floating {
		if fp.tab.ColumnID != except && fp.tab.SheetID == page {
			return true
		}
	}
	for _, col := range a.Workspace.Columns() {
		if col.ID != except && col.Page.ID == page {
			return true
		}
	}
	return false
}

func (a *AppState) armCustomClose(page workspace.PageID) bool {
	if cp := a.codes[page]; cp != nil && cp.doc.dirty() {
		cp.confirmClosePending = true
		return true
	}
	if tp := a.terminals[page]; tp != nil && a.Product.Toolkit.Terminal.Normalized().ConfirmClose && tp.hasForegroundChild() {
		tp.setConfirmClosePending(true)
		return true
	}
	return false
}

func (a *AppState) allowFloatingClose(fp *floatingPane) bool {
	if fp.approved || a.closing.Load() || a.quitConfirmed {
		return true
	}
	if a.sessions[fp.tab.SheetID] != nil {
		if a.canCloseFloatingSheet(fp) {
			return true
		}
	} else if a.hasOtherView(fp.tab.SheetID, fp.tab.ColumnID) || !a.armCustomClose(fp.tab.SheetID) {
		return true
	}
	fp.palette = false
	a.markMenuDirty()
	a.redraw()
	return false
}

func (a *AppState) finishFloatingClose(fp *floatingPane) {
	if !a.ownsFloating(fp) {
		return
	}
	a.unregisterFloating(fp)
	a.Workspace.ReleaseDetachedTab(fp.tab)
	if a.sessions[fp.tab.SheetID] != nil {
		a.finishFloatingSheet(fp)
	}
	a.reconcileCustomPanes()
	a.syncMenu()
	a.redraw()
}

// A page explicitly removed from the library must not outlive its session.
func (a *AppState) retireFloatingPage(id workspace.PageID) {
	for _, fp := range a.floating {
		if fp.tab.SheetID == id {
			if a.sessions[id] != nil {
				a.dismissSheetOverlays(fp)
			}
			a.unregisterFloating(fp)
			a.Workspace.ReleaseDetachedTab(fp.tab)
			retireNativeWindow(fp.win)
		}
	}
}

func (a *AppState) shutdownFloatingWindows() {
	for _, fp := range a.floating {
		delete(a.floating, fp.tab.ColumnID)
		a.Workspace.ReleaseDetachedTab(fp.tab)
		if fp.win != nil && !fp.win.IsDestroyed() {
			fp.win.Close()
		}
	}
	a.focusedFloat = nil
	a.floatingWindows.Store(nil)
}

// Check all hosts before MyGo begins closing *any* window during Quit.
func (a *AppState) customQuitWarning() string {
	files, terminals := 0, 0
	for _, cp := range a.codes {
		if cp.doc.dirty() {
			files++
		}
	}
	if a.Product.Toolkit.Terminal.Normalized().ConfirmClose {
		for _, tp := range a.terminals {
			if tp.hasForegroundChild() {
				terminals++
			}
		}
	}
	if files == 0 && terminals == 0 {
		return ""
	}
	return locales.QuitActivePanesMessage(strconv.Itoa(files), strconv.Itoa(terminals))
}

func (a *AppState) unresolvedFloatingSheet() (*floatingPane, error) {
	for _, fp := range a.floating {
		s := a.sessions[fp.tab.SheetID]
		if s == nil {
			continue
		}
		switch {
		case s.draftPending || s.diskConflict:
			return fp, &PendingConflictError{Path: s.diskPath, Page: s.page}
		case s.diskSaveErr != nil:
			return fp, s.diskSaveErr
		case s.sourceParseErr != nil:
			return fp, s.sourceParseErr
		}
	}
	return nil, nil
}
