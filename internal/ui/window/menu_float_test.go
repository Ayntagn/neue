package window

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestNativeMenuTargetsExactFloatThenFocusedFloat(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	first := &floatingPane{tab: workspace.PaneTab{SheetID: 101, ColumnID: 201}, win: &mygo.Window{}}
	second := &floatingPane{tab: workspace.PaneTab{SheetID: 102, ColumnID: 202}, win: &mygo.Window{}}
	a.floating = map[workspace.ColumnID]*floatingPane{201: first, 202: second}
	a.codes = map[workspace.PageID]*codePane{101: {}, 102: {}}
	a.focusedFloat = first
	a.Shell.ShowField()
	menu := a.MainMenu()
	find := menu.ItemByID(string(keymap.FindInSheet))
	find.Click(find, second.win)
	if a.codes[101].findOpen || !a.codes[102].findOpen {
		t.Fatal("explicit window must beat focused window")
	}
	find.Click(find, nil)
	if !a.codes[101].findOpen {
		t.Fatal("nil native target did not use focused float")
	}
	var closeRole, quit *mygo.MenuItem
	eachMenuItem(menu, func(item *mygo.MenuItem) {
		switch item.Role {
		case mygo.RoleClose:
			closeRole = item
		case mygo.RoleQuit:
			quit = item
		}
	})
	page := menu.ItemByID(string(keymap.ClosePage))
	if page.Disabled || page.Hidden || page.Accelerator == "" || closeRole == nil || !closeRole.Hidden || closeRole.Accelerator != "" {
		t.Fatal("Cmd+W must belong exclusively to the float close request, even over the Field")
	}
	if quit == nil || quit.Accelerator == "" {
		t.Fatal("focused pane stole the native quit shortcut")
	}
	if dock := menu.ItemByID(string(keymap.FloatPane)); dock.Label != locales.CodeDockToDesk() || dock.Disabled || dock.Accelerator != "" {
		t.Fatalf("floating menu action = %+v", dock)
	}
	for _, id := range []keymap.CommandID{keymap.CloseOthers, keymap.NewPage, keymap.SplitPage} {
		item := menu.ItemByID(string(id))
		if !item.Disabled || item.Accelerator != "" {
			t.Fatalf("background command %s owns a key", id)
		}
	}
	before := len(a.Workspace.Columns())
	a.menuCommandClick(keymap.NewPage)(nil, &mygo.Window{})
	a.menuCommandClick(keymap.NewPage)(nil, first.win)
	if len(a.Workspace.Columns()) != before || a.Shell.OnDesk() {
		t.Fatal("non-main callback changed the main workspace")
	}
	called := false
	a.menuClick(func() { called = true })(nil, second.win)
	if called {
		t.Fatal("background field undo or format callback escaped")
	}
	// An exact File Tree callback still belongs there even though the focus
	// snapshot points at a different floating window.
	a.fileTree.win = &mygo.Window{}
	find.Click(find, a.fileTree.win)
	if !a.fileTree.focusSearch {
		t.Fatal("explicit tree callback was routed to the focused pane")
	}
	a.fileTree.win = nil
	a.focusedFloat = nil
	a.syncMenu()
	if !page.Hidden || closeRole.Hidden || closeRole.Accelerator == "" {
		t.Fatal("Field did not recover the native close role after blur")
	}
}

func TestFloatingPaletteRunsInItsOwnPane(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	fp := &floatingPane{tab: workspace.PaneTab{ColumnID: 73, SheetID: 83}}
	a.floating = map[workspace.ColumnID]*floatingPane{73: fp}
	a.codes = map[workspace.PageID]*codePane{83: {}}
	a.focusedFloat = fp
	a.menuCommandClick(keymap.Commands)(nil, nil)
	tester := ui.NewTester(func(c *ui.Context) {
		if fp.palette {
			a.floatingPalette(c, fp, shell.PaneFrame{Width: 450, Height: 300, Focus: true})
		}
	}, 450, 300)
	tester.Frame()
	if _, ok := tester.Find(locales.CodeDockToDesk()); !ok {
		t.Fatal("palette offered no way back to Desk")
	}
	find, _ := a.Product.Keymap.Command(keymap.FindInSheet)
	if err := tester.Click(find.Label()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if fp.palette || !a.codes[83].findOpen || a.Shell.SwitcherOpen() {
		t.Fatal("palette did not run Find on its own editor")
	}
}

func TestFloatingEditMenuPreservesLocalHistoryAndSavesOnlyItsFile(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	dir := t.TempDir()
	open := func(name string, float bool) *codePane {
		t.Helper()
		cp, _, err := a.OpenCodeFile(codeOpenOptions{Path: filepath.Join(dir, name), Float: float})
		if err != nil {
			t.Fatal(err)
		}
		return cp
	}
	background := open("desk.txt", false)
	background.doc.buf.Set("unsaved desk")
	cp := open("float.txt", true)
	fp := a.floatingForPage(cp.pageID)
	if fp == nil {
		t.Fatal("missing floating view")
	}
	menu := a.MainMenu()
	tester := ui.NewTester(func(c *ui.Context) {
		a.renderFloatingCode(c, fp, shell.PaneFrame{Width: 600, Height: 340, Theme: a.Shell.Settings.Semantic(), Focus: true})
		a.syncMenu()
	}, 600, 340)
	tester.Frame()
	tester.Type("typed in float")
	tester.Frame()
	undo, redo := a.undoItem, a.redoItem
	if undo.Hidden || undo.Disabled {
		t.Fatal("code editor did not expose its retained undo")
	}
	undo.Click(undo, nil)
	tester.Frame()
	if cp.doc.buf.String() != "" || redo.Disabled {
		t.Fatal("native Undo did not revert the float's edit")
	}
	redo.Click(redo, nil)
	tester.Frame()
	save := menu.ItemByID(string(floatingSave))
	save.Click(save, nil)
	if data, err := os.ReadFile(cp.doc.path); err != nil || string(data) != "typed in float" {
		t.Fatalf("saved float = %q, %v", data, err)
	}
	if _, err := os.Stat(background.doc.path); !os.IsNotExist(err) || background.doc.buf.String() != "unsaved desk" {
		t.Fatal("float edit commands affected the background file")
	}
	find := menu.ItemByID(string(keymap.FindInSheet))
	find.Click(find, nil)
	tester.Frame()
	tester.Frame() // focus transfer to the find input is reflected in the next build
	if !undo.Hidden {
		t.Fatal("code undo intercepted the find field's native editing roles")
	}
}

func TestUnmanagedNativePanelKeepsTheCloseRole(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	a.Shell.ShowDesk()
	a.mainWindow = &mygo.Window{}
	a.nativeUI.Store(true) // the test has no native key window (e.g. an AppKit-only panel)
	a.fileTree.focused = true
	before := len(a.Workspace.Columns())
	menu := a.MainMenu()
	item := menu.ItemByID(string(keymap.ClosePage))
	if item.Accelerator != "" || !item.Hidden {
		t.Fatal("background document kept Cmd+W without a key window")
	}
	hasNativeClose := false
	eachMenuItem(menu, func(it *mygo.MenuItem) {
		if it.Role == mygo.RoleClose && !it.Hidden && !it.Disabled && it.Accelerator != "" {
			hasNativeClose = true
		}
	})
	item.Click(item, nil)
	if !hasNativeClose || !a.fileTree.focused || len(a.Workspace.Columns()) != before {
		t.Fatal("unmanaged window did not retain exclusive ownership of close")
	}
}
