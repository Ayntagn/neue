package ui

import (
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestParseKeybinding(t *testing.T) {
	cases := []struct {
		spec   string
		darwin bool
		mods   mygoui.Modifiers
		key    mygoui.Key
		ok     bool
	}{
		{"Cmd+Shift+B", true, mygoui.Super | mygoui.Shift, mygoui.KeyB, true},
		{"Cmd+Shift+B", false, mygoui.Ctrl | mygoui.Shift, mygoui.KeyB, true},
		{"Ctrl+Alt+T", true, mygoui.Ctrl | mygoui.Alt, mygoui.KeyT, true},
		{"Ctrl+Alt+T", false, mygoui.Ctrl | mygoui.Alt, mygoui.KeyT, true},
		{"Cmd+;", true, mygoui.Super, mygoui.KeySemicolon, true},
		{"Cmd+Shift+[", true, mygoui.Super | mygoui.Shift, mygoui.KeyBracketLeft, true},
		{"Cmd+Shift+]", true, mygoui.Super | mygoui.Shift, mygoui.KeyBracketRight, true},
		{"Cmd+Alt+Enter", true, mygoui.Super | mygoui.Alt, mygoui.KeyEnter, true},
		{"Cmd+Alt+=", true, mygoui.Super | mygoui.Alt, mygoui.KeyEqual, true},
		{"Cmd+Alt+-", true, mygoui.Super | mygoui.Alt, mygoui.KeyMinus, true},
		{"Cmd+Alt+0", true, mygoui.Super | mygoui.Alt, mygoui.Key0, true},
		{"Cmd+Alt++", true, mygoui.Super | mygoui.Alt, mygoui.KeyEqual, true},
		{"Cmd+Shift+8", true, mygoui.Super | mygoui.Shift, mygoui.Key8, true},
		{"", true, 0, mygoui.KeyUnknown, false},
		{"Cmd+", true, 0, mygoui.KeyUnknown, false},
		{"Unknown+B", true, 0, mygoui.KeyUnknown, false},
		{"Cmd+NotAKey", true, 0, mygoui.KeyUnknown, false},
	}
	for _, tc := range cases {
		mods, key, ok := parseKeybindingForOS(tc.spec, tc.darwin)
		if ok != tc.ok || mods != tc.mods || key != tc.key {
			t.Errorf("parseKeybindingForOS(%q, darwin=%t) = (%v, %v, %t), want (%v, %v, %t)",
				tc.spec, tc.darwin, mods, key, ok, tc.mods, tc.key, tc.ok)
		}
	}
}

func TestFormatKeybindingDisplay(t *testing.T) {
	cases := []struct {
		spec   string
		darwin bool
		want   string
	}{
		{"Cmd+Shift+B", true, "⌘⇧B"},
		{"Cmd+Shift+B", false, "Ctrl+Shift+B"},
		{"Ctrl+Alt+T", false, "Ctrl+Alt+T"},
		{"Cmd+Alt+T", true, "⌘⌥T"},
		{"Cmd+;", true, "⌘;"},
		{"Cmd+Alt+Enter", true, "⌘⌥↩"},
		{"Cmd+Alt+Enter", false, "Ctrl+Alt+Enter"},
		{"Cmd+Shift+[", true, "⌘⇧["},
	}
	for _, tc := range cases {
		if got := formatKeybindingDisplayForOS(tc.spec, tc.darwin); got != tc.want {
			t.Errorf("formatKeybindingDisplayForOS(%q, darwin=%t) = %q, want %q", tc.spec, tc.darwin, got, tc.want)
		}
	}
}

func TestAllDefaultKeybindingsParseWithoutConflict(t *testing.T) {
	var prefs workspacePreferences
	for _, spec := range appKeybindingSpecs {
		if !isValidCustomKeybindingForOS(spec.DefaultMac, true) {
			t.Errorf("%s DefaultMac %q is not a valid custom keybinding", spec.ID, spec.DefaultMac)
		}
		if !isValidCustomKeybindingForOS(spec.DefaultOther, false) {
			t.Errorf("%s DefaultOther %q is not a valid custom keybinding", spec.ID, spec.DefaultOther)
		}
		if conflict := prefs.keybindingConflictForOS(spec.ID, spec.DefaultMac, true); conflict != "" {
			t.Errorf("%s DefaultMac %q conflicts with %s", spec.ID, spec.DefaultMac, conflict)
		}
		if conflict := prefs.keybindingConflictForOS(spec.ID, spec.DefaultOther, false); conflict != "" {
			t.Errorf("%s DefaultOther %q conflicts with %s", spec.ID, spec.DefaultOther, conflict)
		}
	}
	if spec, ok := findKeybindingSpec("format-highlight"); !ok || spec.DefaultMac != "Cmd+Shift+M" || spec.DefaultOther != "Ctrl+Shift+M" {
		t.Fatalf("format-highlight spec = %+v, want Cmd+Shift+M / Ctrl+Shift+M", spec)
	}
}

func TestKeybindingValidationAndFixedConflicts(t *testing.T) {
	for _, invalid := range []string{"", "a", "B", "Shift+A", "Shift+8", "Enter", "F2", "Cmd+"} {
		if isValidCustomKeybindingForOS(invalid, true) || isValidCustomKeybindingForOS(invalid, false) {
			t.Errorf("isValidCustomKeybinding(%q) = true, want false", invalid)
		}
	}
	for _, valid := range []string{"Cmd+Shift+M", "Ctrl+Shift+M", "Alt+K", "Cmd+;", "Ctrl+Alt+Enter"} {
		if !isValidCustomKeybindingForOS(valid, true) {
			t.Errorf("isValidCustomKeybindingForOS(%q, true) = false, want true", valid)
		}
	}
	prefs := &workspacePreferences{
		Keybindings: map[string]string{
			"toggle-ai":       "a",
			"toggle-sidebar":  "Shift+B",
			"toggle-outline":  "Cmd+Alt+O",
			"toggle-focus-mode": "Cmd+Alt+F9",
		},
	}
	if got := prefs.keybindingForOS("toggle-ai", true); got != "Cmd+Shift+A" {
		t.Fatalf("bare letter override was not rejected: got %q", got)
	}
	if got := prefs.keybindingForOS("toggle-sidebar", true); got != "Cmd+Shift+B" {
		t.Fatalf("shift-only override was not rejected: got %q", got)
	}
	if got := prefs.menuAcceleratorForOS("toggle-outline", true); got != "Cmd+Alt+O" {
		t.Fatalf("menuAcceleratorForOS(toggle-outline) = %q, want Cmd+Alt+O", got)
	}
	if got := prefs.keybindingConflictForOS("format-highlight", "Cmd+Alt+H", true); got != "fixed:Hide Others" {
		t.Fatalf("macOS Hide Others conflict = %q, want fixed:Hide Others", got)
	}
	if got := prefs.keybindingConflictForOS("toggle-ai", "Cmd+S", true); got != "fixed:Save" {
		t.Fatalf("Save conflict = %q, want fixed:Save", got)
	}
	if got := prefs.keybindingConflictForOS("toggle-ai", "Ctrl+P", false); got != "fixed:Quick Switcher" {
		t.Fatalf("Quick Switcher conflict = %q, want fixed:Quick Switcher", got)
	}
}

func TestPreviewZoomStepClampsAtMinAndMax(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, _, _ := snippetsWorkspace(t, "ZoomClamp.md", "# Zoom\n", splitMode)
	app.setPreviewZoom(previewZoomMin)
	app.stepPreviewZoom(-previewZoomStep)
	if app.previewZoom != previewZoomMin {
		t.Fatalf("Zoom Out at %d%% produced %d%%, want %d%%", previewZoomMin, app.previewZoom, previewZoomMin)
	}
	app.setPreviewZoom(previewZoomMax)
	app.stepPreviewZoom(previewZoomStep)
	if app.previewZoom != previewZoomMax {
		t.Fatalf("Zoom In at %d%% produced %d%%, want %d%%", previewZoomMax, app.previewZoom, previewZoomMax)
	}
}

func TestPortableHeadingShortcutsAndPreviewOnlyInsert(t *testing.T) {
	for _, sample := range []struct{ in, want string }{
		{"⌘ ⌃ 1", "Ctrl+Shift+1"},
		{"⌘⌃2", "Ctrl+Shift+2"},
		{"⌘ ⌃ 3", "Ctrl+Shift+3"},
	} {
		if got := shortcutLabelForOS(sample.in, false); got != sample.want {
			t.Errorf("shortcutLabelForOS(%q, false) = %q, want %q", sample.in, got, sample.want)
		}
	}
	app, _, _ := snippetsWorkspace(t, "ReadOnly.md", "# Read only\n", previewMode)
	if app.insertMarkdownAtSelection("inserted") {
		t.Fatal("insertMarkdownAtSelection should return false in Preview Only mode")
	}
	if got := app.draft.String(); got != "# Read only\n" {
		t.Fatalf("Preview Only insert modified draft: %q", got)
	}
}

func TestKeybindingOverridesAndConflicts(t *testing.T) {
	prefs := &workspacePreferences{
		Keybindings: map[string]string{
			"toggle-ai":      "Cmd+Alt+A",
			"toggle-sidebar": "invalid-binding",
		},
	}
	if got := prefs.keybindingFor("toggle-ai"); got != "Cmd+Alt+A" {
		t.Fatalf("custom toggle-ai = %q, want Cmd+Alt+A", got)
	}
	if got := prefs.keybindingFor("toggle-sidebar"); got == "invalid-binding" || got == "" {
		t.Fatalf("invalid override did not fall back to default: %q", got)
	}
	if conflict := prefs.keybindingConflict("toggle-outline", "Cmd+Alt+A"); conflict != "toggle-ai" {
		t.Fatalf("conflict = %q, want toggle-ai", conflict)
	}
	if conflict := prefs.keybindingConflict("toggle-ai", "Cmd+Alt+A"); conflict != "" {
		t.Fatalf("self-conflict = %q, want empty", conflict)
	}
	if conflict := prefs.keybindingConflict("toggle-outline", "Cmd+Alt+Shift+Y"); conflict != "" {
		t.Fatalf("unexpected conflict = %q", conflict)
	}
}

func TestCollapsibleFormatToolbarAndHideStatusBar(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, window, _ := snippetsWorkspace(t, "Minimal.md", "# Minimal\n\nBody text.\n", splitMode)

	// Default: format toolbar is collapsed, status bar is visible.
	if app.preferences.ShowFormatToolbar {
		t.Fatal("ShowFormatToolbar should default to false")
	}
	if _, found := window.Access("Source tools"); found {
		t.Fatal("Source tools should be hidden when ShowFormatToolbar is false")
	}
	if _, found := window.Access("Document status"); !found {
		t.Fatal("Document status should be visible when HideStatusBar is false")
	}
	if _, found := window.Access("Warning"); found {
		t.Fatal("dead Warning button should be removed from main toolbar")
	}

	// Toggling Formatting Toolbar via More actions reveals the Floating Writing Dock and removes dead stubs.
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Formatting Toolbar"); err != nil {
		t.Fatal(err)
	}
	if !app.preferences.ShowFormatToolbar {
		t.Fatal("choosing Formatting Toolbar did not set ShowFormatToolbar")
	}
	if _, found := window.Access("Formatting Toolbar"); !found {
		t.Fatal("Formatting Toolbar dock did not appear after enabling ShowFormatToolbar")
	}
	if _, found := window.Access("Left Speech Bubble And Right Text Bubble"); found {
		t.Fatal("dead Speech Bubble button should be removed")
	}
	if _, found := window.Access("Microphone"); found {
		t.Fatal("dead Microphone menu should be removed")
	}

	// Custom shortcut toggles format bar off again.
	mods, key, ok := parseKeybinding(app.preferences.keybindingFor("toggle-format-bar"))
	if !ok {
		t.Fatal("toggle-format-bar failed to parse")
	}
	window.Key(mods, key)
	if app.preferences.ShowFormatToolbar {
		t.Fatal("toggle-format-bar shortcut did not collapse format bar")
	}
	if _, found := window.Access("Formatting Toolbar"); found {
		t.Fatal("Formatting Toolbar dock remained visible after collapsing")
	}

	// HideStatusBar via More actions menu hides the status bar and persists.
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Status Bar"); err != nil {
		t.Fatal(err)
	}
	if !app.preferences.HideStatusBar {
		t.Fatal("Status Bar menu item did not set HideStatusBar")
	}
	if _, found := window.Access("Document status"); found {
		t.Fatal("Document status remained visible when HideStatusBar is true")
	}
	loaded, err := loadWorkspacePreferences()
	if err != nil || !loaded.HideStatusBar || loaded.ShowFormatToolbar {
		t.Fatalf("persisted layout preferences = %+v, err=%v", loaded, err)
	}
}

func TestWorkspaceCustomShortcutsExecuteActions(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, window, filename := snippetsWorkspace(t, "Shortcuts.md", "hello world", splitMode)
	vault, err := workspace.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	app.vault, app.root = vault, filepath.Dir(filename)
	window.Frame()

	press := func(id string) {
		t.Helper()
		mods, key, ok := parseKeybinding(app.preferences.keybindingFor(id))
		if !ok {
			t.Fatalf("invalid binding for %s", id)
		}
		window.Key(mods, key)
	}

	// Toggle AI panel (Cmd+Shift+A)
	press("toggle-ai")
	if !app.inspectorPanelVisible() || !app.showingAI() {
		t.Fatal("toggle-ai shortcut did not open AI panel")
	}
	press("toggle-ai")
	if app.inspectorPanelVisible() {
		t.Fatal("toggle-ai shortcut did not close AI panel")
	}

	// Toggle Vault sidebar (Cmd+Shift+B)
	press("toggle-sidebar")
	if !app.vaultPanelVisible() || app.showingAI() || app.showingProperties() {
		t.Fatal("toggle-sidebar shortcut did not open Files sidebar")
	}

	// Toggle Properties inspector (Cmd+Alt+I)
	press("toggle-properties")
	if !app.inspectorPanelVisible() || !app.showingProperties() {
		t.Fatal("toggle-properties shortcut did not open Properties inspector")
	}
	press("toggle-properties")
	if app.inspectorPanelVisible() {
		t.Fatal("toggle-properties shortcut did not close Properties inspector")
	}

	// Formatting shortcut: Strikethrough on selected word
	app.code.Select(0, 5)
	app.focusSource = true
	window.Frame()
	press("format-strikethrough")
	if got := app.draft.String(); got != "~~hello~~ world" {
		t.Fatalf("after format-strikethrough, draft = %q, want %q", got, "~~hello~~ world")
	}

	// Rebind toggle-ai and verify custom binding fires instead of default.
	app.preferences.Keybindings = map[string]string{"toggle-ai": "Cmd+Alt+U"}
	window.Frame()
	press("toggle-ai")
	if !app.inspectorPanelVisible() || !app.showingAI() {
		t.Fatal("custom rebound toggle-ai shortcut did not open AI panel")
	}
}
