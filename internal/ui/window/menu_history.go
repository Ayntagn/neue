package window

import (
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo"
)

// A native text field owns its undo stack. The code editor's history belongs
// to its document instead (a text area recreated on docking has a new native
// stack). Use the document only while that particular code area has focus.
type menuCodeHistory struct {
	pane       *codePane
	column     workspace.ColumnID
	undo, redo bool
}

func (a *AppState) codeHistoryFor(target menuTarget) menuCodeHistory {
	var col workspace.ColumnID
	var id workspace.PageID
	switch {
	case len(a.codes) == 0 || target.tree || target.utility:
		return menuCodeHistory{}
	case target.float != nil:
		fp := target.float
		if fp.palette || a.floatingClosePending(fp) {
			return menuCodeHistory{}
		}
		col, id = fp.tab.ColumnID, fp.tab.SheetID
	case a.Shell.OnDesk() && !a.Shell.ModalOpen && !a.Shell.SwitcherOpen() && !a.Shell.InfoShown() && a.exportWindow == nil && !a.floatingSheetModal(nil):
		col, _ = a.Workspace.Front()
		id, _ = a.Workspace.ColumnPage(col)
	default:
		return menuCodeHistory{}
	}
	cp := a.codes[id]
	if cp == nil || cp.doc == nil || cp.doc.readOnly || !cp.codeEditorFocused(col) {
		return menuCodeHistory{}
	}
	return menuCodeHistory{pane: cp, column: col, undo: len(cp.doc.hist.undo) != 0, redo: len(cp.doc.hist.redo) != 0}
}

func (a *AppState) menuHistoryClick(redo bool) func(*mygo.MenuItem, *mygo.Window) {
	return func(_ *mygo.MenuItem, w *mygo.Window) {
		target := a.menuTarget(w)
		if h := a.codeHistoryFor(target); h.pane != nil {
			h.pane.editColumn = columnName(h.column)
			if redo && h.redo {
				h.pane.redo()
			} else if !redo && h.undo {
				h.pane.undo()
			}
		} else if target == (menuTarget{}) && a.Shell.FieldUndoes() && a.exportWindow == nil {
			if redo {
				a.Shell.Redo()
			} else {
				a.Shell.Undo()
			}
		} else {
			return
		}
		a.redraw()
	}
}
