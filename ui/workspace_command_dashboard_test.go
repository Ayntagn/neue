package ui

import (
	"fmt"
	"testing"

	"cyberwriter/internal/core/commandpalette"
	mygoui "github.com/egoist/mygo/ui"
)

func TestCommandDashboardColumns(t *testing.T) {
	cases := []struct {
		width float32
		want  int
	}{
		{320, 1},
		{559, 1},
		{560, 2},
		{839, 2},
		{840, 3},
		{1119, 3},
		{1120, 4},
		{1440, 4},
	}
	for _, tc := range cases {
		if got := commandDashboardColumns(tc.width); got != tc.want {
			t.Errorf("commandDashboardColumns(%g) = %d, want %d", tc.width, got, tc.want)
		}
	}
}

func TestCommandDashboardScopeFiltering(t *testing.T) {
	all := commandpalette.Search("")
	if got := len(commandPaletteMatches("", "")); got != len(all) {
		t.Fatalf("empty scope count = %d, want %d", got, len(all))
	}
	if got := len(commandPaletteMatches("", "All")); got != len(all) {
		t.Fatalf("All scope count = %d, want %d", got, len(all))
	}

	partitionTotal := 0
	for _, scope := range commandDashboardScopes {
		if scope == "All" {
			continue
		}
		matches := commandPaletteMatches("", scope)
		if len(matches) == 0 {
			t.Errorf("scope %q matched 0 commands", scope)
		}
		for _, m := range matches {
			if got := commandPaletteScopeFor(m); got != scope {
				t.Errorf("commandPaletteScopeFor(%s/%s) = %q, want %q", m.Section, m.Name, got, scope)
			}
		}
		partitionTotal += len(matches)
	}
	if partitionTotal != len(all) {
		t.Fatalf("sum of scoped matches = %d, want total catalog %d", partitionTotal, len(all))
	}

	// Query + scope intersection.
	viewFocus := commandPaletteMatches("Focus", "View")
	if len(viewFocus) != 1 || viewFocus[0].Name != "Focus Mode" {
		t.Fatalf("commandPaletteMatches(\"Focus\", \"View\") = %+v, want [Focus Mode]", viewFocus)
	}
	if wrongScope := commandPaletteMatches("Focus Mode", "AI"); len(wrongScope) != 0 {
		t.Fatalf("commandPaletteMatches(\"Focus Mode\", \"AI\") = %+v, want empty", wrongScope)
	}

	// Dismissing resets scope, query, selection, and open flag.
	app := &workspaceWindow{
		commandPalette: workspaceCommandPalette{
			open:     true,
			query:    "bold",
			scope:    "Formatting",
			selected: 3,
		},
	}
	app.dismissCommandPalette()
	if app.commandPalette.open || app.commandPalette.query != "" || app.commandPalette.scope != "" || app.commandPalette.selected != 0 {
		t.Fatalf("dismissCommandPalette did not reset state: %+v", app.commandPalette)
	}
}

func TestCommandDashboardKeyboardNavigationAndScopeChips(t *testing.T) {
	executed := ""
	actions := map[commandPaletteKey]func(){
		{"HEADINGS", "Heading 1"}: func() { executed = "Heading 1" },
		{"HEADINGS", "Heading 2"}: func() { executed = "Heading 2" },
		{"HEADINGS", "Heading 3"}: func() { executed = "Heading 3" },
	}
	prefs := workspacePreferences{Appearance: appearanceStudioDark}
	app := &workspaceWindow{
		preferences: &prefs,
		commandPalette: workspaceCommandPalette{
			open:    true,
			focus:   true,
			actions: actions,
		},
	}

	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		mygoui.Box(c).Fill().Children(func() {
			app.drawCommandPalette(c)
		})
	}, 1180, 760)
	tester.SetDark(true)
	tester.Frame()

	// Initially Clear button is hidden when query and scope are empty.
	if _, ok := tester.AccessByRole(mygoui.RoleButton, "Clear"); ok {
		t.Fatal("Clear button should be hidden when query and scope are empty")
	}

	// Click "Headings" scope chip and verify count updates and Clear appears.
	if err := tester.Click("Headings"); err != nil {
		t.Fatalf("clicking Headings scope chip failed: %v", err)
	}
	if app.commandPalette.scope != "Headings" {
		t.Fatalf("scope after clicking Headings = %q, want %q", app.commandPalette.scope, "Headings")
	}
	headingsCount := len(commandPaletteMatches("", "Headings"))
	if !tester.HasText(fmt.Sprintf("%d commands", headingsCount)) {
		t.Fatalf("expected live count %q; texts=%v", fmt.Sprintf("%d commands", headingsCount), tester.Texts())
	}
	if _, ok := tester.AccessByRole(mygoui.RoleButton, "Clear"); !ok {
		t.Fatal("Clear button missing when scope is active")
	}

	// Navigate Down, Down, Up -> lands on index 1 ("Heading 2"), then Enter executes it.
	tester.Key(0, mygoui.KeyDown)
	tester.Key(0, mygoui.KeyDown)
	tester.Key(0, mygoui.KeyUp)
	if app.commandPalette.selected != 1 {
		t.Fatalf("selected index after Down/Down/Up = %d, want 1", app.commandPalette.selected)
	}
	tester.Key(0, mygoui.KeyEnter)
	if executed != "Heading 2" {
		t.Fatalf("executed command = %q, want %q", executed, "Heading 2")
	}
	if app.commandPalette.open || app.commandPalette.scope != "" {
		t.Fatalf("palette should close and reset scope after Enter: %+v", app.commandPalette)
	}

	// Re-open, type query + select scope, then click Clear to reset both.
	app.commandPalette = workspaceCommandPalette{
		open:    true,
		focus:   true,
		scope:   "View",
		query:   "Focus",
		actions: actions,
	}
	tester.Frame()
	if err := tester.Click("Clear"); err != nil {
		t.Fatalf("clicking Clear failed: %v", err)
	}
	if app.commandPalette.query != "" || app.commandPalette.scope != "" {
		t.Fatalf("Clear did not reset query/scope: query=%q scope=%q", app.commandPalette.query, app.commandPalette.scope)
	}

	// Escape closes palette.
	app.commandPalette.scope = "AI"
	tester.Frame()
	tester.Key(0, mygoui.KeyEscape)
	if app.commandPalette.open || app.commandPalette.scope != "" {
		t.Fatalf("Escape did not dismiss palette and reset scope: %+v", app.commandPalette)
	}
}

func TestCommandDashboardHeadlessRenderResponsiveAndSearch(t *testing.T) {
	widths := []int{1280, 900, 640, 480}
	themes := []struct {
		name       string
		appearance workspaceAppearance
		dark       bool
	}{
		{"Studio Dark", appearanceStudioDark, true},
		{"Studio Light", appearanceStudioLight, false},
	}

	for _, th := range themes {
		for _, w := range widths {
			t.Run(fmt.Sprintf("%s_%d", th.name, w), func(t *testing.T) {
				prefs := workspacePreferences{
					Appearance: th.appearance,
					Keybindings: map[string]string{
						"toggle-sidebar": "Cmd+Shift+K",
					},
				}
				app := &workspaceWindow{
					preferences: &prefs,
					commandPalette: workspaceCommandPalette{
						open:    true,
						focus:   true,
						actions: map[commandPaletteKey]func(){},
					},
				}

				tester := mygoui.NewTester(func(c *mygoui.Context) {
					app.applyAppearance(c)
					mygoui.Box(c).Fill().Children(func() {
						app.drawCommandPalette(c)
					})
				}, w, 720)
				tester.SetDark(th.dark)
				tester.Frame()

				dialog, ok := tester.AccessByRole(mygoui.RoleDialog, "Command Palette")
				if !ok || dialog.Offscreen || dialog.Bounds.W <= 0 || dialog.Bounds.H <= 0 {
					t.Fatalf("Command Palette dialog invalid: %+v (ok=%t)", dialog, ok)
				}
				if _, ok := tester.Access("Search commands..."); !ok {
					t.Fatal("Search commands... input missing")
				}
				if !tester.HasText("object-N-A") {
					t.Fatal("object-N-A wordmark missing")
				}
				for _, chip := range commandDashboardScopes {
					if _, ok := tester.AccessByRole(mygoui.RoleButton, chip); !ok {
						t.Fatalf("scope chip %q missing", chip)
					}
				}
				// Verify keycap rendering for Bold's shortcut.
				for _, tok := range splitKeycapTokens(commandPaletteShortcut("⌘B")) {
					if !tester.HasText(tok) {
						t.Fatalf("missing keycap token %q for Bold shortcut", tok)
					}
				}
				if img := tester.Image(); img == nil {
					t.Fatal("rendered image is nil")
				}

				// Switch to query mode and verify ranked list + live rebound shortcut.
				app.commandPalette.query = "Toggle Vault Sidebar"
				tester.Frame()
				wantShortcut := formatKeybindingDisplay("Cmd+Shift+K")
				if !tester.HasText(wantShortcut) {
					t.Fatalf("search mode missing live rebound shortcut %q", wantShortcut)
				}
				if !tester.HasText("View") {
					t.Fatal("search mode missing section pill")
				}
				if img := tester.Image(); img == nil {
					t.Fatal("search mode rendered image is nil")
				}

				// Clicking outside the dialog on the scrim closes the dashboard.
				tester.ClickAt(4, 4)
				if app.commandPalette.open {
					t.Fatal("clicking backdrop scrim did not dismiss command palette")
				}
			})
		}
	}
}
