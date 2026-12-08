package settings

import (
	"errors"
	"math"
	"testing"
)

func TestParseHexColor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in         string
		r, g, b, a uint8
		ok         bool
	}{
		{"#000000", 0x00, 0x00, 0x00, 0xFF, true},
		{"#FFFFFF", 0xFF, 0xFF, 0xFF, 0xFF, true},
		{"#f2e6d6", 0xF2, 0xE6, 0xD6, 0xFF, true},
		{" #41362A80 ", 0x41, 0x36, 0x2A, 0x80, true},
		{"#1E242200", 0x1E, 0x24, 0x22, 0x00, true},
		{"41362A", 0, 0, 0, 0, false},
		{"#FFF", 0, 0, 0, 0, false},
		{"#12345", 0, 0, 0, 0, false},
		{"#1234567", 0, 0, 0, 0, false},
		{"#123456789", 0, 0, 0, 0, false},
		{"#GGGGGG", 0, 0, 0, 0, false},
		{"", 0, 0, 0, 0, false},
	}
	for _, tc := range tests {
		r, g, b, a, ok := ParseHexColor(tc.in)
		if ok != tc.ok || r != tc.r || g != tc.g || b != tc.b || a != tc.a {
			t.Errorf("ParseHexColor(%q) = (%#x,%#x,%#x,%#x,%v), want (%#x,%#x,%#x,%#x,%v)",
				tc.in, r, g, b, a, ok, tc.r, tc.g, tc.b, tc.a, tc.ok)
		}
	}
}

func TestContrastRatio(t *testing.T) {
	t.Parallel()

	ratio, ok := ContrastRatio("#FFFFFF", "#000000")
	if !ok || math.Abs(ratio-21.0) > 1e-6 {
		t.Fatalf("white/black contrast = %v, %v; want 21.0", ratio, ok)
	}
	ratioRev, ok := ContrastRatio("#000000", "#FFFFFF")
	if !ok || math.Abs(ratioRev-21.0) > 1e-6 {
		t.Fatalf("black/white contrast = %v, %v; want 21.0", ratioRev, ok)
	}
	same, ok := ContrastRatio("#3F6B5C", "#3F6B5C")
	if !ok || math.Abs(same-1.0) > 1e-6 {
		t.Fatalf("identical contrast = %v, %v; want 1.0", same, ok)
	}
	// Alpha-composited foreground over background: 0% alpha equals background -> ratio 1.0.
	transparent, ok := ContrastRatio("#FFFFFF00", "#000000")
	if !ok || math.Abs(transparent-1.0) > 1e-6 {
		t.Fatalf("transparent fg contrast = %v, %v; want 1.0", transparent, ok)
	}
	// Transparent background composites over the active page surface first:
	// dark ink #171716 over fully transparent white #FFFFFF00 on dark page #171716 is invisible (1.0:1).
	invisibleOnDark, ok := ContrastRatioOnPage("#171716", "#FFFFFF00", DefaultDarkPageBg)
	if !ok || math.Abs(invisibleOnDark-1.0) > 1e-6 {
		t.Fatalf("ContrastRatioOnPage(#171716, #FFFFFF00, #171716) = %v, %v; want 1.0", invisibleOnDark, ok)
	}
	// Same transparent bg on light page #FAF9F6 renders dark text over light page (high contrast).
	visibleOnLight, ok := ContrastRatioOnPage("#171716", "#FFFFFF00", DefaultLightPageBg)
	if !ok || visibleOnLight < 15.0 {
		t.Fatalf("ContrastRatioOnPage(#171716, #FFFFFF00, #FAF9F6) = %v, %v; want >= 15", visibleOnLight, ok)
	}
	// ContrastRatio without explicit page bg never approves invisible transparent-bg text.
	conservative, ok := ContrastRatio("#171716", "#FFFFFF00")
	if !ok || math.Abs(conservative-1.0) > 1e-6 {
		t.Fatalf("ContrastRatio(#171716, #FFFFFF00) = %v, %v; want 1.0", conservative, ok)
	}
	// Invalid inputs fail cleanly.
	if _, ok := ContrastRatio("bad", "#000000"); ok {
		t.Fatal("accepted invalid fg hex")
	}
	if _, ok := ContrastRatio("#FFFFFF", "#123"); ok {
		t.Fatal("accepted invalid bg hex")
	}
	if _, ok := ContrastRatioOnPage("#FFFFFF", "#000000", "bad"); ok {
		t.Fatal("accepted invalid pageBg hex")
	}

	// Verify all built-in highlight and inline code presets pass WCAG 2.1 AA (4.5:1).
	for _, preset := range HighlightPresets {
		if preset == HighlightPresetCustom {
			continue
		}
		for _, dark := range []bool{true, false} {
			pair, ok := HighlightPresetColors(preset, dark)
			if !ok {
				t.Fatalf("missing highlight preset %q dark=%v", preset, dark)
			}
			r, ok := ContrastRatio(pair.Fg, pair.Bg)
			if !ok {
				t.Fatalf("invalid hex in highlight preset %q dark=%v: %+v", preset, dark, pair)
			}
			if r < WCAGAAContrast {
				t.Errorf("highlight preset %q dark=%v contrast %.2f < %.1f (%+v)", preset, dark, r, WCAGAAContrast, pair)
			}
		}
	}
	for _, preset := range InlineCodePresets {
		if preset == InlineCodePresetCustom {
			continue
		}
		for _, dark := range []bool{true, false} {
			colors, ok := InlineCodePresetColors(preset, dark)
			if !ok {
				t.Fatalf("missing inline code preset %q dark=%v", preset, dark)
			}
			r, ok := ContrastRatio(colors.Fg, colors.Bg)
			if !ok {
				t.Fatalf("invalid hex in inline code preset %q dark=%v: %+v", preset, dark, colors)
			}
			if r < WCAGAAContrast {
				t.Errorf("inline code preset %q dark=%v contrast %.2f < %.1f (%+v)", preset, dark, r, WCAGAAContrast, colors)
			}
		}
	}
}

func TestProseColorsAndParagraphIndentChanges(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	if state.Appearance.HighlightPreset != HighlightPresetAfterglow {
		t.Fatalf("default HighlightPreset = %q", state.Appearance.HighlightPreset)
	}
	if state.Appearance.InlineCodePreset != InlineCodePresetSage {
		t.Fatalf("default InlineCodePreset = %q", state.Appearance.InlineCodePreset)
	}
	if state.Appearance.ParagraphIndent {
		t.Fatal("default ParagraphIndent should be false")
	}

	// Switch presets.
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetHighlightPreset, Preset: HighlightPresetSage})); err != nil {
		t.Fatal(err)
	}
	if fg, bg := state.Appearance.ResolvedHighlightColors(true); fg != "#DDEBDF" || bg != "#2A3A30" {
		t.Fatalf("resolved dark sage highlight = %q / %q", fg, bg)
	}

	// Set custom highlight colors (lowercase normalized to uppercase).
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetHighlightColors, Dark: true, Fg: "#ffeedd", Bg: "#221100"})); err != nil {
		t.Fatal(err)
	}
	if state.Appearance.HighlightPreset != HighlightPresetCustom {
		t.Fatalf("HighlightPreset = %q, want custom", state.Appearance.HighlightPreset)
	}
	if fg, bg := state.Appearance.ResolvedHighlightColors(true); fg != "#FFEEDD" || bg != "#221100" {
		t.Fatalf("custom dark highlight = %q / %q", fg, bg)
	}
	// Missing light custom colors fall back to default preset.
	if fg, bg := state.Appearance.ResolvedHighlightColors(false); fg != "#242320" || bg != "#F7E6C4" {
		t.Fatalf("fallback light highlight = %q / %q", fg, bg)
	}

	// Reject invalid hex without mutating state.
	before := state.Appearance
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetHighlightColors, Dark: true, Fg: "#ZZZZZZ"})); !errors.Is(err, ErrInvalidAppearance) {
		t.Fatalf("invalid highlight hex err = %v", err)
	}
	if state.Appearance != before {
		t.Fatal("invalid highlight color mutated state")
	}

	// Custom inline code colors + reset.
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{
		Kind:   SetInlineCodeColors,
		Dark:   false,
		Fg:     "#112233",
		Bg:     "#eef0f2",
		Border: "#ccddee",
	})); err != nil {
		t.Fatal(err)
	}
	if fg, bg, border := state.Appearance.ResolvedInlineCodeColors(false); fg != "#112233" || bg != "#EEF0F2" || border != "#CCDDEE" {
		t.Fatalf("custom light inline code = %q / %q / %q", fg, bg, border)
	}
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: ResetInlineCode})); err != nil {
		t.Fatal(err)
	}
	if state.Appearance.InlineCodePreset != DefaultInlineCodePreset || state.Appearance.InlineCodeLightFg != "" {
		t.Fatalf("ResetInlineCode did not reset: %+v", state.Appearance)
	}

	// Paragraph indent toggle.
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetParagraphIndent, ParagraphIndent: true})); err != nil {
		t.Fatal(err)
	}
	if !state.Appearance.ParagraphIndent {
		t.Fatal("ParagraphIndent was not enabled")
	}
}

func TestExternalIDESettingsAndMigrationDefaults(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	if state.ExternalIDE.ExternalIDEPreset != ExternalIDEPresetVSCode || !state.ExternalIDE.ExternalIDEReturnFocus {
		t.Fatalf("default ExternalIDE = %+v", state.ExternalIDE)
	}

	// Apply valid external IDE changes.
	for _, ch := range []ExternalIDEChange{
		{Kind: SetExternalIDEPreset, Preset: ExternalIDEPresetZed},
		{Kind: SetExternalIDECommand, Command: "myide --wait {file}"},
		{Kind: SetExternalIDEReturnFocus, ReturnFocus: false},
	} {
		if _, err := state.Apply(NewExternalIDEChange(ch)); err != nil {
			t.Fatalf("apply %+v: %v", ch, err)
		}
	}
	data := state.Data()
	if data.ExternalIDE.ExternalIDEPreset != ExternalIDEPresetZed ||
		data.ExternalIDE.ExternalIDECommand != "myide --wait {file}" ||
		data.ExternalIDE.ExternalIDEReturnFocus {
		t.Fatalf("Data.ExternalIDE = %+v", data.ExternalIDE)
	}

	// Reject invalid preset & multiline command.
	before := state.ExternalIDE
	if _, err := state.Apply(NewExternalIDEChange(ExternalIDEChange{Kind: SetExternalIDEPreset, Preset: "emacs"})); !errors.Is(err, ErrInvalidExternalIDE) {
		t.Fatalf("invalid preset err = %v", err)
	}
	if _, err := state.Apply(NewExternalIDEChange(ExternalIDEChange{Kind: SetExternalIDECommand, Command: "bad\ncmd"})); !errors.Is(err, ErrInvalidExternalIDE) {
		t.Fatalf("multiline cmd err = %v", err)
	}
	if state.ExternalIDE != before {
		t.Fatal("rejected change mutated ExternalIDE")
	}

	// Legacy v2 settings.json omitting all new fields must decode cleanly with safe defaults
	// (specifically ExternalIDEReturnFocus == true!).
	var legacy State
	rawOldV2 := []byte(`{"version":2,"appearance":"dark","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8}`)
	if err := legacy.Decode(rawOldV2); err != nil {
		t.Fatalf("decode old v2 failed: %v", err)
	}
	if legacy.Appearance.HighlightPreset != DefaultHighlightPreset {
		t.Fatalf("legacy HighlightPreset = %q, want %q", legacy.Appearance.HighlightPreset, DefaultHighlightPreset)
	}
	if legacy.Appearance.InlineCodePreset != DefaultInlineCodePreset {
		t.Fatalf("legacy InlineCodePreset = %q, want %q", legacy.Appearance.InlineCodePreset, DefaultInlineCodePreset)
	}
	if legacy.Appearance.ParagraphIndent {
		t.Fatal("legacy ParagraphIndent should default to false")
	}
	if legacy.ExternalIDE.ExternalIDEPreset != DefaultExternalIDEPreset {
		t.Fatalf("legacy ExternalIDEPreset = %q, want %q", legacy.ExternalIDE.ExternalIDEPreset, DefaultExternalIDEPreset)
	}
	if !legacy.ExternalIDE.ExternalIDEReturnFocus {
		t.Fatal("legacy ExternalIDEReturnFocus should default to true when omitted from JSON")
	}

	// Explicit false in JSON must decode as false.
	var explicitFalse State
	rawFalse := []byte(`{"version":2,"appearance":"dark","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8,"externalIDEReturnFocus":false}`)
	if err := explicitFalse.Decode(rawFalse); err != nil {
		t.Fatalf("decode explicit false failed: %v", err)
	}
	if explicitFalse.ExternalIDE.ExternalIDEReturnFocus {
		t.Fatal("explicit externalIDEReturnFocus:false decoded as true")
	}
}
