package window

import (
	"path/filepath"
	"testing"

	"github.com/caelyreth/incipit/internal/app/keymap"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/ui/shell"
)

func TestSlidingStripModePreferenceFlattensAndOpensAsSlidingColumns(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Alpha.md": "# Alpha\n\nBody A\n",
		"Beta.md":  "# Beta\n\nBody B\n",
		"Gamma.md": "# Gamma\n\nBody C\n",
	}, nil)

	alpha := filepath.Join(root, "Alpha.md")
	beta := filepath.Join(root, "Beta.md")
	gamma := filepath.Join(root, "Gamma.md")

	// Start with Alpha open, then open Beta in a stacked tab (2D composed state).
	if _, err := app.OpenDiskFile(alpha, false); err != nil {
		t.Fatalf("open Alpha: %v", err)
	}
	if _, err := app.openDiskFileWithMode(beta, openNewTab); err != nil {
		t.Fatalf("stack Beta: %v", err)
	}
	if !app.Shell.DeskComposed() {
		t.Fatal("with StripMode off, openNewTab should activate composed tab stack")
	}

	// Enabling StripMode via command route flattens existing stacked/split panes
	// into the horizontally scrolling strip without losing open sheets.
	if err := app.routeCommand(keymap.StripMode); err != nil {
		t.Fatalf("routeCommand(StripMode): %v", err)
	}
	if !app.stripModeEnabled() || !app.Shell.Appearance.StripMode {
		t.Fatal("StripMode should be enabled in Product and Shell.Appearance")
	}
	if !app.commandState(keymap.StripMode, "").Checked {
		t.Fatal("StripMode commandState should report Checked=true")
	}
	if app.Shell.DeskComposed() {
		t.Fatal("enabling StripMode should flatten Desk out of 2D composed mode")
	}
	if got := len(app.Workspace.Columns()); got != 2 {
		t.Fatalf("expected 2 flattened strip columns, got %d", got)
	}

	// Opening Gamma via openBeside or openNewTab appends to the sliding strip
	// instead of entering 2D split or tab stack.
	if _, err := app.openDiskFileWithMode(gamma, openBeside); err != nil {
		t.Fatalf("openBeside Gamma in StripMode: %v", err)
	}
	if app.Shell.DeskComposed() {
		t.Fatal("openBeside in StripMode must stay in sliding strip")
	}
	if got := len(app.Workspace.Columns()); got != 3 {
		t.Fatalf("expected 3 strip columns after openBeside, got %d", got)
	}

	// Creating a new note via CreateNoteAt (⌘⇧N) and smart ⌘N both append new
	// sliding strip columns instead of clobbering or stacking tabs.
	target := app.vaultFolderTarget(root, "", "")
	if _, err := app.CreateNoteAt(target, "Delta", shell.OpenInPlace); err != nil {
		t.Fatalf("CreateNoteAt in StripMode: %v", err)
	}
	if app.Shell.DeskComposed() {
		t.Fatal("CreateNoteAt in StripMode must stay in sliding strip")
	}
	if got := len(app.Workspace.Columns()); got != 4 {
		t.Fatalf("expected 4 strip columns after CreateNoteAt, got %d", got)
	}

	// Opening a new Browser pane also opens as a sliding column in StripMode.
	if _, err := app.OpenBrowser("", true); err != nil {
		t.Fatalf("OpenBrowser in StripMode: %v", err)
	}
	if app.Shell.DeskComposed() {
		t.Fatal("OpenBrowser in StripMode must stay in sliding strip")
	}
	if got := len(app.Workspace.Columns()); got != 5 {
		t.Fatalf("expected 5 strip columns after OpenBrowser, got %d", got)
	}

	// Turning StripMode off via Settings UI change restores default preference.
	app.Settings.Apply(appsettings.SetPresentation(appsettings.PresentationStrip, false))
	if app.stripModeEnabled() || app.Shell.Appearance.StripMode {
		t.Fatal("StripMode should be disabled after SetPresentation(false)")
	}
}

func TestDetachTabToStripShortcutFreeCombination(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"One.md": "# One\n",
		"Two.md": "# Two\n",
	}, nil)
	one := filepath.Join(root, "One.md")
	two := filepath.Join(root, "Two.md")

	if _, err := app.OpenDiskFile(one, false); err != nil {
		t.Fatalf("open One: %v", err)
	}
	if _, err := app.openDiskFileWithMode(two, openNewTab); err != nil {
		t.Fatalf("stack Two: %v", err)
	}
	if !app.Shell.DeskComposed() {
		t.Fatal("expected composed stacked tab pane before detach")
	}
	if !app.commandState(keymap.DetachTabToStrip, "").Enabled {
		t.Fatal("DetachTabToStrip should be enabled on stacked tabs")
	}

	// ⌘⌥D pops the active tab out into a side-by-side sliding strip without toggling global StripMode.
	if err := app.routeCommand(keymap.DetachTabToStrip); err != nil {
		t.Fatalf("routeCommand(DetachTabToStrip): %v", err)
	}
	if app.stripModeEnabled() {
		t.Fatal("DetachTabToStrip must not mutate the global StripMode preference")
	}
	if app.Shell.DeskComposed() {
		t.Fatal("DetachTabToStrip should turn the 2-tab pane into horizontally sliding pages")
	}
	if got := len(app.Workspace.Columns()); got != 2 {
		t.Fatalf("expected 2 sliding columns, got %d", got)
	}

	// Now split explicitly (2D fixed split) and press ⌘⌥D again -> converts back to sliding strip!
	if !app.Shell.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	if !app.Shell.DeskComposed() {
		t.Fatal("vertical split should activate DeskComposed")
	}
	if err := app.routeCommand(keymap.DetachTabToStrip); err != nil {
		t.Fatalf("second DetachTabToStrip: %v", err)
	}
	if app.Shell.DeskComposed() {
		t.Fatal("DetachTabToStrip on a 2D split should flatten into horizontally sliding pages")
	}
}

func TestHybridPinnedPaneBesideSlidingStripWorkflow(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Pin.md":   "# Pin\n\nReference.\n",
		"SlideA.md": "# SlideA\n\nPage A.\n",
		"SlideB.md": "# SlideB\n\nPage B.\n",
		"SlideC.md": "# SlideC\n\nPage C.\n",
	}, nil)

	pinPath := filepath.Join(root, "Pin.md")
	slideA := filepath.Join(root, "SlideA.md")
	slideB := filepath.Join(root, "SlideB.md")
	slideC := filepath.Join(root, "SlideC.md")

	if err := app.routeCommand(keymap.StripMode); err != nil {
		t.Fatalf("enable StripMode: %v", err)
	}
	if _, err := app.OpenDiskFile(pinPath, false); err != nil {
		t.Fatalf("open Pin: %v", err)
	}
	if _, err := app.openDiskFileWithMode(slideA, openBeside); err != nil {
		t.Fatalf("open SlideA: %v", err)
	}
	if _, err := app.openDiskFileWithMode(slideB, openBeside); err != nil {
		t.Fatalf("open SlideB: %v", err)
	}
	if app.Shell.DeskComposed() {
		t.Fatal("3 sliding sheets in StripMode should stay in pure 1D sliding strip")
	}

	// Pin the first sheet out of the strip into a fixed left split beside the right sliding strip.
	pinCol := app.Shell.Open[0].Column
	if !app.Shell.PinColumnFromStrip(pinCol) {
		t.Fatal("PinColumnFromStrip failed")
	}
	if !app.Shell.DeskComposed() {
		t.Fatal("hybrid pinned + sliding strip should activate composed Desk")
	}
	wsTree := app.Workspace.Tree()
	if wsTree == nil || !wsTree.IsSplit() || !wsTree.Split.Second.IsStrip() || len(wsTree.Split.Second.Strip.Items) != 2 {
		t.Fatalf("workspace tree not synced to Split(H, Pin, Strip[A, B]): %#v", wsTree)
	}

	// Focus SlideB inside the right sliding strip, then open SlideC beside it -> joins the right strip!
	slideBCol := app.Shell.Open[2].Column
	app.Shell.SelectColumn(slideBCol)
	if _, err := app.openDiskFileWithMode(slideC, openBeside); err != nil {
		t.Fatalf("openBeside SlideC inside right strip: %v", err)
	}
	wsTree = app.Workspace.Tree()
	if wsTree == nil || !wsTree.IsSplit() || !wsTree.Split.First.IsLeaf() || !wsTree.Split.Second.IsStrip() || len(wsTree.Split.Second.Strip.Items) != 3 {
		t.Fatalf("opening beside inside right strip should preserve pinned left pane and expand right strip to 3 items: %#v", wsTree)
	}

	// Vertical split on SlideC keeps the right strip sliding while splitting SlideC vertically inside it!
	if !app.Shell.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical inside right strip failed")
	}
	wsTree = app.Workspace.Tree()
	if wsTree == nil || !wsTree.IsSplit() || !wsTree.Split.First.IsLeaf() || !wsTree.Split.Second.IsStrip() || len(wsTree.Split.Second.Strip.Items) != 3 {
		t.Fatalf("vertical split inside right strip must preserve pinned pane and 3-slot right strip: %#v", wsTree)
	}
	if !wsTree.Split.Second.Strip.Items[2].IsSplit() {
		t.Fatalf("third slot of right strip should be a vertical split, got %#v", wsTree.Split.Second.Strip.Items[2])
	}
}
