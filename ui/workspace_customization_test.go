package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestCustomizationAccentColorHexAndThemeApplication(t *testing.T) {
	valid := []struct {
		in, want string
	}{
		{"#3b82f6", "#3B82F6"},
		{"10b981", "#10B981"},
		{"  #A78BFA  ", "#A78BFA"},
		{"000000", "#000000"},
		{"#ffffff", "#FFFFFF"},
	}
	for _, tc := range valid {
		got, ok := normalizeHexColor(tc.in)
		if !ok || got != tc.want {
			t.Errorf("normalizeHexColor(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "#", "#FFF", "#12345", "#1234567", "#GGGGGG", "blue"} {
		if got, ok := normalizeHexColor(bad); ok || got != "" {
			t.Errorf("normalizeHexColor(%q) = (%q, %v), want (\"\", false)", bad, got, ok)
		}
	}

	// Bright amber and emerald accents should select dark (black) contrast text under WCAG 2.1; deep blue selects white.
	if got := contrastingAccentText(mygoui.Hex("#F59E0B")); got != mygoui.RGB(0, 0, 0) {
		t.Fatalf("amber contrast text = %+v, want black", got)
	}
	if got := contrastingAccentText(mygoui.Hex("#10B981")); got != mygoui.RGB(0, 0, 0) {
		t.Fatalf("emerald contrast text = %+v, want black (WCAG > 8:1)", got)
	}
	if got := contrastingAccentText(mygoui.Hex("#1D4ED8")); got != mygoui.RGB(255, 255, 255) {
		t.Fatalf("blue contrast text = %+v, want white", got)
	}

	prefs := workspacePreferences{
		Appearance:     appearanceDark,
		AccentColor:    "#10b981",
		WindowMaterial: windowMaterialFrosted,
		UIDensity:      uiDensityComfortable,
	}
	app := &workspaceWindow{preferences: &prefs}
	var resolved mygoui.Theme
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		resolved = *c.Theme()
	}, 600, 400)
	tester.SetDark(true)
	tester.Frame()

	wantAccent := mygoui.Hex("#10B981")
	if resolved.Accent != wantAccent || resolved.Focus != wantAccent {
		t.Fatalf("theme accent/focus = %+v / %+v, want %+v", resolved.Accent, resolved.Focus, wantAccent)
	}
	if resolved.Selection != wantAccent.Alpha(0.32) {
		t.Fatalf("dark selection = %+v, want %+v", resolved.Selection, wantAccent.Alpha(0.32))
	}

	// Light mode uses lighter selection alpha (0.22).
	prefs.Appearance = appearanceLight
	tester.SetDark(false)
	tester.Frame()
	if resolved.Selection != wantAccent.Alpha(0.22) {
		t.Fatalf("light selection = %+v, want %+v", resolved.Selection, wantAccent.Alpha(0.22))
	}

	// High Contrast mode ignores custom AccentColor overrides.
	tester.SetPreferences(mygoui.Preferences{HighContrast: true})
	tester.Frame()
	if resolved.Accent == wantAccent {
		t.Fatalf("HighContrast unexpectedly applied custom AccentColor %+v", resolved.Accent)
	}
}

func TestCustomizationWindowVibrancyAndChromeSurface(t *testing.T) {
	if got := windowVibrancyForMaterial(windowMaterialSolid); got != mygo.VibrancyNone {
		t.Fatalf("solid vibrancy = %q, want VibrancyNone", got)
	}
	if runtime.GOOS == "darwin" {
		if got := windowVibrancyForMaterial(windowMaterialFrosted); got != mygo.VibrancySidebar {
			t.Fatalf("frosted vibrancy = %q, want VibrancySidebar", got)
		}
		if got := windowVibrancyForMaterial(windowMaterialLiquidGlass); got != mygo.VibrancyGlass {
			t.Fatalf("liquid glass vibrancy = %q, want VibrancyGlass", got)
		}
		if got := windowVibrancyForMaterial(windowMaterialClearGlass); got != mygo.VibrancyGlassClear {
			t.Fatalf("clear glass vibrancy = %q, want VibrancyGlassClear", got)
		}
	}

	prefs := workspacePreferences{
		Appearance:     appearanceDark,
		WindowMaterial: windowMaterialFrosted,
		UIDensity:      uiDensityComfortable,
	}
	app := &workspaceWindow{preferences: &prefs}
	var surface mygoui.Color
	var themeSurface mygoui.Color
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		surface = workspaceChromeSurface(c)
		themeSurface = c.Theme().Surface
	}, 600, 400)
	tester.SetDark(true)
	tester.SetVibrancy(true)
	tester.Frame()

	if surface != mygoui.Transparent {
		t.Fatalf("systemDark + frosted with vibrancy chrome surface = %+v, want Transparent", surface)
	}

	// Solid material forces opaque surface even when vibrancy is available.
	prefs.WindowMaterial = windowMaterialSolid
	tester.Frame()
	if surface != themeSurface || surface.A != 255 {
		t.Fatalf("solid chrome surface = %+v, want opaque %+v", surface, themeSurface)
	}

	// Cyber + Liquid Glass uses a translucent tinted surface over vibrancy.
	prefs.Appearance = appearanceCyber
	prefs.WindowMaterial = windowMaterialLiquidGlass
	tester.Frame()
	if surface.A == 0 || surface.A == 255 {
		t.Fatalf("cyber + liquid glass chrome surface alpha = %d, want translucent (1..254)", surface.A)
	}

	// Blackout + Frosted stays pure opaque dark; Blackout + Liquid Glass enables subtle dark glass.
	app.blackout = true
	prefs.Appearance = appearanceBlackout
	prefs.WindowMaterial = windowMaterialFrosted
	tester.Frame()
	if surface.A != 255 {
		t.Fatalf("blackout + frosted chrome surface alpha = %d, want opaque 255", surface.A)
	}
	prefs.WindowMaterial = windowMaterialLiquidGlass
	tester.Frame()
	if surface.A == 0 || surface.A == 255 {
		t.Fatalf("blackout + liquid glass chrome surface alpha = %d, want translucent (1..254)", surface.A)
	}
}

func TestCustomizationUIDensitySpacing(t *testing.T) {
	prefs := workspacePreferences{Appearance: appearanceDark}
	app := &workspaceWindow{preferences: &prefs}
	var spacing float32
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		spacing = c.Theme().Spacing
	}, 600, 400)

	cases := []struct {
		density string
		want    float32
	}{
		{uiDensityCompact, 3},
		{uiDensityComfortable, 4},
		{uiDensitySpacious, 5},
		{"unknown", 4},
	}
	for _, tc := range cases {
		prefs.UIDensity = tc.density
		tester.Frame()
		if spacing != tc.want {
			t.Fatalf("UIDensity %q -> Theme.Spacing = %v, want %v", tc.density, spacing, tc.want)
		}
	}
}

func TestCustomizationSourceEditorControlsAndProseWidth(t *testing.T) {
	app, tester, _ := snippetsWorkspace(t, "Prose.md", "Hello world\n", sourceMode)
	app.preferences.CursorShape = cursorShapeBlock
	app.preferences.TabSize = 2
	app.preferences.TypewriterHighlightLine = true
	app.preferences.SourceProseWidth = 680
	tester.Frame()

	if app.code.CursorShape != editor.CursorBlock {
		t.Fatalf("CursorShape = %v, want CursorBlock", app.code.CursorShape)
	}
	if app.code.TabSize != 2 {
		t.Fatalf("TabSize = %d, want 2", app.code.TabSize)
	}
	if app.code.NoActiveLine {
		t.Fatal("NoActiveLine = true when TypewriterHighlightLine is true")
	}

	// Verify centered prose width constrains the source editor width below the full 1200pt viewport.
	if info, ok := tester.Access("Source editor"); !ok {
		t.Fatal("Source editor accessibility node missing")
	} else if info.Bounds.W > 681 {
		t.Fatalf("Source editor width with SourceProseWidth=680 = %.1f, want <= 680", info.Bounds.W)
	}

	// Switching to Underline and Full width removes the width cap.
	app.preferences.CursorShape = cursorShapeUnderline
	app.preferences.TabSize = 8
	app.preferences.TypewriterHighlightLine = false
	app.preferences.SourceProseWidth = 0
	tester.Frame()
	if app.code.CursorShape != editor.CursorUnderline || app.code.TabSize != 8 || !app.code.NoActiveLine {
		t.Fatalf("updated editor controls: shape=%v tabSize=%d noActiveLine=%v", app.code.CursorShape, app.code.TabSize, app.code.NoActiveLine)
	}
	if info, ok := tester.Access("Source editor"); ok && info.Bounds.W <= 680 {
		t.Fatalf("Source editor width with SourceProseWidth=0 = %.1f, want wider than 680", info.Bounds.W)
	}

	// DisableAutoCloseBrackets disables Markdown bracket pairing on typing.
	app.draft.Edit(editor.Edit{Start: 0, End: app.draft.Len(), Text: ""})
	app.code.Select(0, 0)
	app.preferences.DisableAutoCloseBrackets = true
	tester.Frame()
	tester.Type("(")
	if got := app.draft.String(); got != "(" {
		t.Fatalf("typing '(' with DisableAutoCloseBrackets=true got %q, want %q", got, "(")
	}

	// For non-Markdown source files, code.NoAutoClose follows DisableAutoCloseBrackets directly.
	app.workspaceTab.document = workspace.Document{Path: "main.go"}
	app.preferences.DisableAutoCloseBrackets = false
	tester.Frame()
	if app.code.NoAutoClose {
		t.Fatal("code.NoAutoClose = true for .go file when DisableAutoCloseBrackets is false")
	}
	app.preferences.DisableAutoCloseBrackets = true
	tester.Frame()
	if !app.code.NoAutoClose {
		t.Fatal("code.NoAutoClose = false for .go file when DisableAutoCloseBrackets is true")
	}
}

func TestCustomizationPreviewCSSOverrides(t *testing.T) {
	base, ok := findPreviewTheme("academic")
	if !ok {
		t.Fatal("academic preview theme missing")
	}
	// Default (zero) overrides produce clean base CSS without override rules.
	plainCSS := base.withPreviewOverrides("", 0, 0).cssVariables()
	if strings.Contains(plainCSS, "--doc-accent:") || strings.Contains(plainCSS, "max-width:") {
		t.Fatalf("zero overrides unexpectedly injected accent/max-width rules: %s", plainCSS)
	}
	wantBaseFontSize := fmt.Sprintf("--doc-font-size: %dpt;", base.BaseFontSize)
	if !strings.Contains(plainCSS, wantBaseFontSize) {
		t.Fatalf("zero font size override did not keep base pt size (%s): %s", wantBaseFontSize, plainCSS)
	}

	// Explicit overrides inject --doc-accent, --doc-link, --doc-font-size px, and max-width px.
	overridden := base.withPreviewOverrides("#3b82f6", 18, 960)
	css := overridden.cssVariables()
	for _, want := range []string{
		"--doc-accent: #3B82F6;",
		"--doc-link: #3B82F6;",
		"--doc-quote-border: #3B82F6;",
		"--doc-font-size: 18px;",
		"max-width: 960px;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("preview CSS missing %q:\n%s", want, css)
		}
	}

	// Native markdown theme reflects font size and accent overrides too.
	native := overridden.markdownTheme(100, 0)
	if native.FontSize != 18 {
		t.Fatalf("native markdown FontSize = %v, want 18", native.FontSize)
	}
	if native.Link != mygoui.Hex("#3B82F6") {
		t.Fatalf("native markdown Link = %+v, want #3B82F6", native.Link)
	}

	// Full width (-1) injects max-width: none.
	fullCSS := base.withPreviewOverrides("", 0, -1).cssVariables()
	if !strings.Contains(fullCSS, "max-width: none;") {
		t.Fatalf("PreviewMaxWidth=-1 did not inject max-width: none:\n%s", fullCSS)
	}
}

func TestCustomizationAppearancePresets(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	prefs := workspacePreferences{
		Appearance:     appearanceBlackout,
		PreviewThemeID: systemPreviewThemeID,
		WindowMaterial: windowMaterialFrosted,
		UIDensity:      uiDensityComfortable,
	}
	app := &workspaceWindow{preferences: &prefs, blackout: true}

	if len(builtInAppearancePresets) != 4 {
		t.Fatalf("builtInAppearancePresets count = %d, want 4", len(builtInAppearancePresets))
	}

	// Apply Minimal Glass.
	app.applyAppearancePreset(builtInAppearancePresets[0])
	if app.blackout || prefs.Appearance != appearanceDark || prefs.WindowMaterial != windowMaterialLiquidGlass ||
		prefs.AccentColor != "#A78BFA" || prefs.UIDensity != uiDensityCompact || !prefs.CompactTabBar || prefs.SourceProseWidth != 760 {
		t.Fatalf("Minimal Glass preset did not apply cleanly: %+v", prefs)
	}
	if !app.matchesAppearancePreset(builtInAppearancePresets[0]) {
		t.Fatal("matchesAppearancePreset returned false right after applying Minimal Glass")
	}

	// Apply Academic Daylight.
	app.applyAppearancePreset(builtInAppearancePresets[3])
	if prefs.Appearance != appearanceLight || prefs.PreviewThemeID != "academic" ||
		prefs.AccentColor != "#3B82F6" || !prefs.ShowFormatToolbar || prefs.PreviewMaxWidth != 800 {
		t.Fatalf("Academic Daylight preset did not apply cleanly: %+v", prefs)
	}

	// Reject empty custom preset names.
	if app.saveCurrentAppearancePreset("   ") {
		t.Fatal("saveCurrentAppearancePreset accepted whitespace-only name")
	}

	// Save custom preset, switch to OLED Blackout, then restore custom preset.
	prefs.AccentColor = "#F43F5E"
	prefs.PreviewFontSize = 16
	if !app.saveCurrentAppearancePreset("My Studio") {
		t.Fatal("saveCurrentAppearancePreset failed")
	}
	if len(prefs.AppearancePresets) != 1 || prefs.AppearancePresets[0].AccentColor != "#F43F5E" {
		t.Fatalf("saved presets = %+v", prefs.AppearancePresets)
	}
	// Upsert case-insensitively replaces rather than duplicating.
	prefs.PreviewFontSize = 18
	if !app.saveCurrentAppearancePreset("my studio") || len(prefs.AppearancePresets) != 1 || prefs.AppearancePresets[0].PreviewFontSize != 18 {
		t.Fatalf("case-insensitive upsert failed: %+v", prefs.AppearancePresets)
	}

	// Switch to OLED Blackout and verify blackout flips back on.
	app.applyAppearancePreset(builtInAppearancePresets[2])
	if !app.blackout || prefs.Appearance != appearanceBlackout || prefs.WindowMaterial != windowMaterialSolid || prefs.AccentColor != "" {
		t.Fatalf("OLED Blackout preset failed: blackout=%v prefs=%+v", app.blackout, prefs)
	}

	// Re-apply saved custom preset and then delete it.
	app.applyAppearancePreset(prefs.AppearancePresets[0])
	if app.blackout || prefs.AccentColor != "#F43F5E" || prefs.PreviewFontSize != 18 {
		t.Fatalf("re-applying custom preset failed: %+v", prefs)
	}
	if !app.deleteAppearancePreset("MY STUDIO") || len(prefs.AppearancePresets) != 0 {
		t.Fatalf("deleteAppearancePreset failed: %+v", prefs.AppearancePresets)
	}
}

func TestCustomizationSettingsPagesSmokeRender(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	prefs := workspacePreferences{
		Appearance:     appearanceDark,
		PreviewThemeID: systemPreviewThemeID,
		WindowMaterial: windowMaterialFrosted,
		UIDensity:      uiDensityComfortable,
		TabSize:        4,
		CursorShape:    cursorShapeBar,
		Keybindings:    map[string]string{"toggle-sidebar": "Cmd+Alt+B"},
	}
	app := &workspaceWindow{preferences: &prefs, settingsTab: "Themes"}

	// 1. Settings -> Themes
	themesTester := mygoui.NewTester(app.appearanceSettings, 900, 3200)
	if !themesTester.HasText("One-Click Presets") || !themesTester.HasText("Accent Color") || !themesTester.HasText("Window Material & Chrome") {
		t.Fatalf("Themes settings missing new customization sections; texts = %v", themesTester.Texts())
	}
	if err := themesTester.Click("Zen Writing"); err != nil {
		t.Fatalf("clicking Zen Writing preset failed: %v", err)
	}
	if prefs.AccentColor != "#10B981" || !prefs.HideStatusBar || prefs.SourceProseWidth != 680 {
		t.Fatalf("Zen Writing click did not update preferences: %+v", prefs)
	}

	// 2. Settings -> General
	app.settingsTab = "General"
	generalTester := mygoui.NewTester(app.appearanceSettings, 900, 2200)
	if !generalTester.HasText("Source Prose Width") || !generalTester.HasText("Cursor Shape") || !generalTester.HasText("Homepage") || !generalTester.HasText("Daily Notes Folder") {
		t.Fatalf("General settings missing new editor/vault controls; texts = %v", generalTester.Texts())
	}

	// 3. Settings -> Shortcuts (Application Keybindings)
	app.settingsTab = "Shortcuts"
	shortcutsTester := mygoui.NewTester(app.appearanceSettings, 900, 2600)
	if !shortcutsTester.HasText("Application Keybindings") || !shortcutsTester.HasText("Reset to Defaults") {
		t.Fatalf("Shortcuts settings missing Application Keybindings section; texts = %v", shortcutsTester.Texts())
	}
	// Verify bindings across all 22 appKeybindingSpecs are rendered (including Navigation/Formatting items).
	for _, label := range []string{"Toggle Vault Sidebar", "Toggle Multi-File View", "Previous Tab", "Insert Code Block", "Task List"} {
		if !shortcutsTester.HasText(label) {
			t.Fatalf("Shortcuts settings missing keybinding row %q", label)
		}
	}
	if err := shortcutsTester.Click("Reset to Defaults"); err != nil {
		t.Fatalf("clicking Reset to Defaults failed: %v", err)
	}
	if len(prefs.Keybindings) != 0 {
		t.Fatalf("Keybindings after Reset to Defaults = %+v, want empty", prefs.Keybindings)
	}
}

func TestCustomizationDailyNoteRejectsPathTraversal(t *testing.T) {
	parent := t.TempDir()
	vaultDir := filepath.Join(parent, "vault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	prefs := workspacePreferences{}
	tab := &workspaceTab{mode: sourceMode}
	app := &workspaceWindow{
		vault: vault, root: vaultDir, preferences: &prefs,
		workspaceTab: tab, tabs: []*workspaceTab{tab},
	}

	escapeTargets := []string{
		"../../escape-dir",
		"../escape-dir",
		"Journal/../../escape-dir",
		filepath.Join(parent, "abs-escape"),
	}
	for _, bad := range escapeTargets {
		prefs.DailyNotesFolder = bad
		app.problem = ""
		app.openDailyNote()
		if app.problem == "" {
			t.Fatalf("DailyNotesFolder=%q did not report an error", bad)
		}
	}
	for _, forbidden := range []string{filepath.Join(parent, "escape-dir"), filepath.Join(parent, "abs-escape")} {
		if _, err := os.Stat(forbidden); !os.IsNotExist(err) {
			t.Fatalf("path traversal created external path %q: err=%v", forbidden, err)
		}
	}

	// A valid nested vault-relative folder creates the daily note safely inside the vault.
	prefs.DailyNotesFolder = "Journal/Daily"
	app.problem = ""
	app.openDailyNote()
	if app.problem != "" {
		t.Fatalf("valid DailyNotesFolder failed: %s", app.problem)
	}
	wantRel := "Journal/Daily/" + time.Now().Format("2006-01-02") + ".md"
	if _, err := vault.StatEntry(wantRel); err != nil {
		t.Fatalf("expected daily note %q inside vault: %v", wantRel, err)
	}
}

func TestCustomizationKeybindingsValidationAndLoadSanitization(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	file, err := preferenceFile()
	if err != nil {
		t.Fatal(err)
	}
	raw := `{
		"previewFontSize": -10,
		"keybindings": {
			"toggle-sidebar": "Cmd+Alt+B",
			"toggle-ai": "a",
			"toggle-outline": "Shift+O",
			"toggle-focus-mode": "Not+A+Key",
			"unknown-action": "Cmd+Alt+Z"
		}
	}`
	if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if loaded.PreviewFontSize != 0 {
		t.Fatalf("negative PreviewFontSize loaded as %d, want 0", loaded.PreviewFontSize)
	}
	if len(loaded.Keybindings) != 1 || loaded.Keybindings["toggle-sidebar"] != "Cmd+Alt+B" {
		t.Fatalf("loaded Keybindings = %+v, want only valid toggle-sidebar override", loaded.Keybindings)
	}

	// Interactive validation in Settings -> Shortcuts -> Application Keybindings.
	prefs := workspacePreferences{}
	app := &workspaceWindow{preferences: &prefs, settingsTab: "Shortcuts"}
	tester := mygoui.NewTester(app.appearanceSettings, 900, 2600)
	editField := func(label, text string) {
		t.Helper()
		field, ok := tester.AccessByRole(mygoui.RoleTextField, label)
		if !ok {
			t.Fatalf("keybinding field %q missing", label)
		}
		tester.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
		tester.Key(mygoui.Cmd, mygoui.KeyA)
		tester.Type(text)
	}

	// Bare letter rejected with inline alert; preference remains unset.
	editField("Toggle Vault Sidebar", "x")
	if prefs.Keybindings["toggle-sidebar"] != "" {
		t.Fatalf("bare letter saved to Keybindings: %+v", prefs.Keybindings)
	}
	if !tester.HasText("Include Cmd, Ctrl, or Alt") {
		t.Fatal("missing inline validation error for bare letter keybinding")
	}

	// Conflicting shortcut with Toggle AI Panel (default Cmd+Shift+A / Ctrl+Shift+A) rejected.
	aiSpec, _ := findKeybindingSpec("toggle-ai")
	editField("Toggle Vault Sidebar", aiSpec.defaultSpec())
	if prefs.Keybindings["toggle-sidebar"] != "" {
		t.Fatalf("conflicting shortcut saved to Keybindings: %+v", prefs.Keybindings)
	}
	if !tester.HasText("Conflicts with Toggle AI Panel.") {
		t.Fatalf("missing inline conflict error; texts=%v", tester.Texts())
	}

	// Valid non-conflicting shortcut saves cleanly.
	editField("Toggle Vault Sidebar", "Cmd+Alt+B")
	if prefs.Keybindings["toggle-sidebar"] != "Cmd+Alt+B" {
		t.Fatalf("valid keybinding not saved: %+v", prefs.Keybindings)
	}
}

func TestCustomizationPresetSyncsAllOpenTabs(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	prefs := workspacePreferences{
		Appearance:     appearanceDark,
		PreviewThemeID: "night",
	}
	tab1 := &workspaceTab{previewThemeID: "night"}
	tab2 := &workspaceTab{previewThemeID: "sepia"}
	app := &workspaceWindow{
		preferences:  &prefs,
		workspaceTab: tab1,
		tabs:         []*workspaceTab{tab1, tab2},
	}

	preset := builtInAppearancePresets[3] // Academic Daylight (PreviewThemeID: "academic")
	preset.PreviewFontSize = -8
	app.applyAppearancePreset(preset)

	if tab1.previewThemeID != "academic" || tab2.previewThemeID != "academic" {
		t.Fatalf("open tabs previewThemeID = (%q, %q), want both \"academic\"", tab1.previewThemeID, tab2.previewThemeID)
	}
	if prefs.PreviewFontSize != 0 {
		t.Fatalf("negative preset PreviewFontSize = %d, want 0", prefs.PreviewFontSize)
	}
}

func TestCustomizationOpenHomepageOnLaunchAndReboundLineNumbers(t *testing.T) {
	vaultDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(vaultDir, "Home.md"), []byte("# Welcome Home\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	prefs := workspacePreferences{
		Homepage:             "Home.md",
		OpenHomepageOnLaunch: false,
	}
	tab := &workspaceTab{mode: sourceMode}
	app := &workspaceWindow{
		vault: vault, root: vaultDir, preferences: &prefs,
		workspaceTab: tab, tabs: []*workspaceTab{tab},
	}
	app.openLaunchHomepage()
	if app.document.Path != "" {
		t.Fatalf("OpenHomepageOnLaunch=false still opened %q", app.document.Path)
	}

	prefs.OpenHomepageOnLaunch = true
	app.openLaunchHomepage()
	if app.document.Path != "Home.md" {
		t.Fatalf("OpenHomepageOnLaunch=true opened %q, want Home.md", app.document.Path)
	}

	// Rebinding toggle-line-numbers disables legacy hardcoded Cmd+; in sourceInput.
	srcApp, srcTester, _ := snippetsWorkspace(t, "Rebind.md", "hello\n", sourceMode)
	srcApp.preferences.Keybindings = map[string]string{"toggle-line-numbers": "Cmd+Alt+L"}
	srcTester.Frame()

	srcTester.Key(mygoui.Cmd, mygoui.KeySemicolon)
	if srcApp.preferences.LineNumbers {
		t.Fatal("legacy hardcoded Cmd+; still toggled line numbers after rebinding")
	}
	srcTester.Key(mygoui.Cmd|mygoui.Alt, mygoui.KeyL)
	if !srcApp.preferences.LineNumbers {
		t.Fatal("rebound Cmd+Alt+L did not toggle line numbers")
	}
}
