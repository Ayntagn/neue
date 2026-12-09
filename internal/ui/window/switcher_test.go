package window

import (
	"math"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// Return selects the other open column, Command-Option-Return opens it
// beside, and Escape puts the switcher away.
func TestGoToSheetSwitchesOnTheDesk(t *testing.T) {
	app, tester := deskApp(t)
	app.Shell.ShowDesk()
	run(tester, time.Second)
	front := app.Shell.ActiveColumn
	other := ""
	for _, page := range app.Shell.Open {
		if page.Column != front {
			other = page.Column
		}
	}
	open := func() {
		t.Helper()
		if err := app.routeCommand(keymap.FindPage); err != nil {
			t.Fatal(err)
		}
		run(tester, time.Second)
		if !app.Shell.OnDesk() {
			t.Fatal("Go to Sheet left the desk.")
		}
		if _, ok := tester.Find("Go to sheet"); !ok {
			t.Fatalf("Go to Sheet on the desk did not open the switcher: %v", tester.Texts())
		}
	}

	open()
	tester.Key(0, ui.KeyEnter)
	run(tester, time.Second)
	if app.Shell.ActiveColumn != other {
		t.Fatalf("Return went to %s, want the column beside the one in front, %s.", app.Shell.ActiveColumn, other)
	}
	if _, ok := tester.Find("Go to sheet"); ok {
		t.Fatal("The switcher stayed after Return.")
	}

	open()
	tester.Key(fileTreePrimaryModifier()|ui.Alt, ui.KeyEnter)
	run(tester, time.Second)
	if len(app.Shell.Open) != 3 {
		t.Fatalf("⌘⌥Return on an open column left %d columns, want it split beside.", len(app.Shell.Open))
	}

	open()
	tester.Key(0, ui.KeyEscape)
	run(tester, time.Second)
	if _, ok := tester.Find("Go to sheet"); ok {
		t.Fatal("Escape left the switcher open.")
	}
}

// While open the switcher holds the keyboard: the pointer passing over
// the columns brings none in front, and a press on the desk around it
// puts it away and does nothing else.
func TestTheSwitcherHoldsTheKeyboard(t *testing.T) {
	app, tester := deskApp(t)
	app.Shell.ShowDesk()
	run(tester, time.Second)
	front := app.Shell.ActiveColumn
	if err := app.routeCommand(keymap.FindPage); err != nil {
		t.Fatal(err)
	}
	run(tester, time.Second)
	for _, x := range []float32{300, 1100} {
		tester.Move(x, 300)
		run(tester, 300*time.Millisecond)
	}
	if app.Shell.ActiveColumn != front {
		t.Fatal("The pointer passing over a column brought it in front under the switcher.")
	}
	if !tester.Focused("Go to sheet") {
		t.Fatal("The switcher's field lost the keyboard to the pointer.")
	}
	x := float32(1100)
	if app.Shell.Open[len(app.Shell.Open)-1].Column == front {
		x = 300
	}
	tester.ClickAt(x, 300)
	run(tester, time.Second)
	if _, ok := tester.Find("Go to sheet"); ok {
		t.Fatal("A press on the desk left the switcher open.")
	}
	if app.Shell.ActiveColumn != front {
		t.Fatal("The press that put the switcher away went on to the column under it.")
	}
}

// A sheet closed from the desk is listed in Recent with a Closed badge.
func TestTheSwitcherListsSheetsClosedLately(t *testing.T) {
	app, tester := deskApp(t)
	app.Shell.ShowDesk()
	run(tester, time.Second)
	app.Shell.OpenSwitcher()
	tester.Frame()
	if _, ok := tester.Find(locales.SwitcherBadgeClosed()); ok {
		t.Fatal("Nothing was closed, but the switcher lists something closed.")
	}
	app.Shell.CloseSwitcher()
	app.Shell.CloseColumnID(app.Shell.Open[0].Column)
	run(tester, time.Second)
	if err := app.routeCommand(keymap.FindPage); err != nil {
		t.Fatal(err)
	}
	run(tester, time.Second)
	if !tester.HasText(locales.SwitcherSectionRecent()) || !tester.HasText(locales.SwitcherBadgeClosed()) {
		t.Fatalf("The closed sheet is missing from Recent: %v", tester.Texts())
	}
	tester.Key(fileTreePrimaryModifier(), ui.KeyEnter)
	run(tester, time.Second)
	leaves := app.Workspace.Tree().Leaves()
	if len(leaves) != 1 || len(leaves[0].Tabs) != 2 {
		t.Fatalf("⌘Return did not reopen the recent sheet as a tab: %+v", leaves)
	}
}

func TestTheSwitcherGrowsFromBottomLeftWithASheetAlone(t *testing.T) {
	app, tester := deskApp(t)
	app.Shell.CloseColumnID(app.Shell.Open[0].Column)
	app.Shell.ShowDesk()
	run(tester, 2*time.Second)
	if err := app.routeCommand(keymap.FindPage); err != nil {
		t.Fatal(err)
	}
	bounds := func() ui.Rect {
		t.Helper()
		tester.Frame()
		got, ok := tester.AccessByRole(ui.RoleGroup, locales.GoToSheet())
		if !ok {
			t.Fatal("Go to Sheet did not open the switcher.")
		}
		return got.Bounds
	}
	first := bounds()
	run(tester, time.Second)
	atRest := bounds()
	k := app.Shell.Settings.UIFontSize / theme.DefaultUIFontSize
	gutter := theme.DefaultLayout.ContentGutter * k
	for _, rect := range []ui.Rect{first, atRest} {
		if rect.W <= 0 || math.Abs(float64(rect.X-gutter)) > 1 || math.Abs(float64(rect.Y+rect.H-(900-gutter))) > 1 {
			t.Fatalf("the switcher is not anchored to the bottom-left gutter: %+v", rect)
		}
	}
	if first.W >= atRest.W || first.H >= atRest.H || math.Abs(float64(atRest.W-460*k)) > 1 || !tester.Focused(locales.GoToSheet()) {
		t.Fatalf("the switcher did not grow from the scrubber or focus search: first=%+v settled=%+v", first, atRest)
	}
}
