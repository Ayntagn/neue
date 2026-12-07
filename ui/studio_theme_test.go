package ui

import (
	"os"
	"slices"
	"testing"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

func TestStudioPalettesTokensAndWCAGContrast(t *testing.T) {
	dark := studioDarkPalette()
	light := studioLightPalette()

	if !dark.Dark || light.Dark {
		t.Fatalf("palette dark flags = (%v, %v), want (true, false)", dark.Dark, light.Dark)
	}
	if dark.Canvas != mygoui.Hex("#171716") || dark.Page != mygoui.Hex("#1B1B19") || dark.Elevated != mygoui.Hex("#252423") || dark.Inset != mygoui.Hex("#21201F") {
		t.Fatalf("unexpected dark surface tokens: %+v", dark)
	}
	if light.Canvas != mygoui.Hex("#F3F2EF") || light.Page != mygoui.Hex("#FCFCFA") || light.Elevated != mygoui.Hex("#FEFEFD") || light.Inset != mygoui.Hex("#EDEDEA") {
		t.Fatalf("unexpected light surface tokens: %+v", light)
	}
	if dark.Halo.Fg != mygoui.Hex("#A19EC2") || dark.Afterglow.Fg != mygoui.Hex("#DC8789") ||
		dark.Remnant.Fg != mygoui.Hex("#C88DA5") || dark.Unripe.Fg != mygoui.Hex("#A0A77B") ||
		dark.Life.Fg != mygoui.Hex("#7DAD96") || dark.Regolith.Fg != mygoui.Hex("#BD9976") {
		t.Fatalf("unexpected dark semantic family foregrounds: %+v", dark)
	}
	if light.Halo.Fg != mygoui.Hex("#696685") || light.Afterglow.Fg != mygoui.Hex("#9A5255") ||
		light.Remnant.Fg != mygoui.Hex("#975172") || light.Unripe.Fg != mygoui.Hex("#6A7038") ||
		light.Life.Fg != mygoui.Hex("#4C7663") || light.Regolith.Fg != mygoui.Hex("#8D6135") {
		t.Fatalf("unexpected light semantic family foregrounds: %+v", light)
	}

	palettes := []struct {
		name string
		p    studioPalette
	}{
		{"Studio Dark", dark},
		{"Studio Light", light},
	}
	for _, tc := range palettes {
		checks := []struct {
			label string
			a, b  mygoui.Color
		}{
			{"TextHeading on Canvas", tc.p.TextHeading, tc.p.Canvas},
			{"TextPrimary on Page", tc.p.TextPrimary, tc.p.Page},
			{"OnInverse on InverseFill", tc.p.OnInverse, tc.p.InverseFill},
		}
		for _, chk := range checks {
			ratio := contrastRatio(chk.a, chk.b)
			if ratio < 4.5 {
				t.Errorf("%s %s contrast ratio = %.2f:1, want >= 4.5:1", tc.name, chk.label, ratio)
			}
		}
	}
}

func TestSplitKeycapTokens(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"⌘⇧B", []string{"⌘", "⇧", "B"}},
		{"⇧⌘H", []string{"⇧", "⌘", "H"}},
		{"⌘⌃1", []string{"⌘", "⌃", "1"}},
		{"Ctrl+Shift+B", []string{"Ctrl", "Shift", "B"}},
		{"⌘↵", []string{"⌘", "↵"}},
		{"⌘/", []string{"⌘", "/"}},
		{"⌘+", []string{"⌘", "+"}},
		{"Ctrl++", []string{"Ctrl", "+"}},
		{"", nil},
		{"   ", nil},
	}
	for _, tc := range cases {
		got := splitKeycapTokens(tc.in)
		if !slices.Equal(got, tc.want) {
			t.Errorf("splitKeycapTokens(%q) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}

func TestStudioPrimitivesHeadlessRender(t *testing.T) {
	clicked := 0
	disabledClicked := 0
	active := false
	prefs := workspacePreferences{Appearance: appearanceStudioDark}
	app := &workspaceWindow{preferences: &prefs}

	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		p := app.studioPalette(c)
		mygoui.Column(c).Fill().Padding(12).Gap(10).Background(p.Canvas).Children(func() {
			studioCard(c, p, 12).FillWidth().Padding(12).Gap(8).Children(func() {
				mygoui.Row(c).Gap(8).AlignItems(mygoui.Center).Children(func() {
					studioRailCircleButton(c.Key("vault-btn"), p, "sidebar.left", "Toggle Vault", "Toggle Vault (⌘⇧B)", active, false, func() {
						clicked++
						active = !active
					})
					studioRailCircleButton(c.Key("disabled-btn"), p, "gear", "Disabled Action", "", false, true, func() {
						disabledClicked++
					})
					studioKeycaps(c, p, "⌘⇧B")
					studioKeycaps(c, p, "")
				})
			})
			mygoui.Box(c).FillWidth().Height(80).Background(p.Page).Children(func() {
				studioEdgeFade(c.Key("top-fade"), p.Page, 16, false)
				studioEdgeFade(c.Key("bottom-fade"), p.Page, 16, true)
			})
		})
	}, 480, 260)

	for _, tok := range []string{"⌘", "⇧", "B"} {
		if !tester.HasText(tok) {
			t.Fatalf("studioKeycaps missing token %q; texts=%v", tok, tester.Texts())
		}
	}

	if btn, ok := tester.Access("Toggle Vault"); !ok || btn.Bounds.W != 32 || btn.Bounds.H != 32 {
		t.Fatalf("studioRailCircleButton bounds = %+v (ok=%v), want 32x32", btn, ok)
	}
	if err := tester.Click("Toggle Vault"); err != nil {
		t.Fatalf("clicking Toggle Vault failed: %v", err)
	}
	if clicked != 1 || !active {
		t.Fatalf("after click: clicked=%d active=%v, want 1 / true", clicked, active)
	}
	// Re-render in active state and in Studio Light to verify both branches render cleanly.
	prefs.Appearance = appearanceStudioLight
	tester.SetDark(false)
	tester.Frame()
	if btn, ok := tester.Access("Toggle Vault"); !ok || !btn.Checked {
		t.Fatalf("active studioRailCircleButton checked=%v (ok=%v), want true", btn.Checked, ok)
	}
	_ = tester.Click("Disabled Action")
	if disabledClicked != 0 {
		t.Fatalf("disabled studioRailCircleButton triggered onClick %d times", disabledClicked)
	}
}

func TestStudioPaletteAndThemeApplication(t *testing.T) {
	prefs := workspacePreferences{Appearance: appearanceSystem}
	app := &workspaceWindow{preferences: &prefs}

	var resolved mygoui.Theme
	var pal studioPalette
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.applyAppearance(c)
		resolved = *c.Theme()
		pal = app.studioPalette(c)
	}, 600, 400)

	// appearanceSystem in dark mode resolves to Studio Dark.
	tester.SetDark(true)
	tester.Frame()
	dark := studioDarkPalette()
	if !resolved.Dark || resolved.Background != dark.Canvas || resolved.Surface != dark.Page ||
		resolved.SurfacePressed != dark.Elevated || resolved.Border != dark.Hairline ||
		resolved.Text != dark.TextPrimary || resolved.TextMuted != dark.TextMuted ||
		resolved.Accent != dark.Accent || resolved.AccentText != dark.OnInverse ||
		resolved.Selection != dark.Selection || resolved.Focus != dark.Accent ||
		resolved.Danger != dark.Afterglow.Fg {
		t.Fatalf("appearanceSystem (dark) theme mismatch: %+v", resolved)
	}
	if pal != dark {
		t.Fatalf("studioPalette (dark) mismatch: %+v", pal)
	}

	// appearanceSystem in light mode resolves to Studio Light.
	tester.SetDark(false)
	tester.Frame()
	light := studioLightPalette()
	if resolved.Dark || resolved.Background != light.Canvas || resolved.Surface != light.Page ||
		resolved.SurfacePressed != light.Elevated || resolved.Border != light.Hairline ||
		resolved.Text != light.TextPrimary || resolved.TextMuted != light.TextMuted ||
		resolved.Accent != light.Accent || resolved.AccentText != light.OnInverse ||
		resolved.Selection != light.Selection || resolved.Focus != light.Accent ||
		resolved.Danger != light.Afterglow.Fg {
		t.Fatalf("appearanceSystem (light) theme mismatch: %+v", resolved)
	}

	// Explicit Studio Dark overrides a light platform theme.
	prefs.Appearance = appearanceStudioDark
	tester.SetDark(false)
	tester.Frame()
	if !resolved.Dark || resolved.Background != dark.Canvas || appearanceStudioDark.themeSource() != mygo.ThemeDark {
		t.Fatalf("appearanceStudioDark did not force dark studio palette: dark=%v bg=%+v", resolved.Dark, resolved.Background)
	}

	// Explicit Studio Light overrides a dark platform theme.
	prefs.Appearance = appearanceStudioLight
	tester.SetDark(true)
	tester.Frame()
	if resolved.Dark || resolved.Background != light.Canvas || appearanceStudioLight.themeSource() != mygo.ThemeLight {
		t.Fatalf("appearanceStudioLight did not force light studio palette: dark=%v bg=%+v", resolved.Dark, resolved.Background)
	}

	// Custom AccentColor updates studioPalette Accent and Selection (0.24 dark / 0.18 light),
	// and is ignored under HighContrast.
	prefs.AccentColor = "#10B981"
	wantAccent := mygoui.Hex("#10B981")

	prefs.Appearance = appearanceStudioDark
	tester.SetDark(true)
	tester.Frame()
	if pal.Accent != wantAccent || pal.Selection != wantAccent.Alpha(0.24) {
		t.Fatalf("studioPalette dark custom accent = (%+v, %+v), want (%+v, %+v)", pal.Accent, pal.Selection, wantAccent, wantAccent.Alpha(0.24))
	}

	prefs.Appearance = appearanceStudioLight
	tester.SetDark(false)
	tester.Frame()
	if pal.Accent != wantAccent || pal.Selection != wantAccent.Alpha(0.18) {
		t.Fatalf("studioPalette light custom accent = (%+v, %+v), want (%+v, %+v)", pal.Accent, pal.Selection, wantAccent, wantAccent.Alpha(0.18))
	}

	tester.SetPreferences(mygoui.Preferences{HighContrast: true})
	tester.Frame()
	if pal.Accent == wantAccent {
		t.Fatalf("HighContrast unexpectedly applied custom AccentColor to studioPalette: %+v", pal.Accent)
	}
}

func TestLoadWorkspacePreferencesStudioDefaultsAndNormalization(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())

	// Missing settings file returns Studio System + WYSIWYG defaults.
	defaults, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if defaults.Appearance != appearanceSystem {
		t.Fatalf("default Appearance = %q, want %q", defaults.Appearance, appearanceSystem)
	}
	if defaults.DefaultView != wysiwygMode {
		t.Fatalf("default DefaultView = %d, want %d (wysiwygMode)", defaults.DefaultView, wysiwygMode)
	}

	file, err := preferenceFile()
	if err != nil {
		t.Fatal(err)
	}

	// Accepts studioDark and DefaultView: wysiwygMode.
	if err := os.WriteFile(file, []byte(`{"appAppearance":"studioDark","defaultView":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadWorkspacePreferences()
	if err != nil || loaded.Appearance != appearanceStudioDark || loaded.DefaultView != wysiwygMode {
		t.Fatalf("loaded studioDark+wysiwyg = (%q, %d), err=%v", loaded.Appearance, loaded.DefaultView, err)
	}

	// Accepts studioLight and preserves explicit sourceMode (0).
	if err := os.WriteFile(file, []byte(`{"appAppearance":"studioLight","defaultView":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err = loadWorkspacePreferences()
	if err != nil || loaded.Appearance != appearanceStudioLight || loaded.DefaultView != sourceMode {
		t.Fatalf("loaded studioLight+source = (%q, %d), err=%v", loaded.Appearance, loaded.DefaultView, err)
	}

	// Out-of-range DefaultView normalizes to wysiwygMode; unknown appearance falls back to appearanceSystem.
	if err := os.WriteFile(file, []byte(`{"appAppearance":"unknownMode","defaultView":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err = loadWorkspacePreferences()
	if err != nil || loaded.Appearance != appearanceSystem || loaded.DefaultView != wysiwygMode {
		t.Fatalf("normalized invalid prefs = (%q, %d), err=%v", loaded.Appearance, loaded.DefaultView, err)
	}
}
