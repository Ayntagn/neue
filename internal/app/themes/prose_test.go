package themes

import (
	"os"
	"path/filepath"
	"testing"
)

func TestProsePresetsMeetWCAGContrast(t *testing.T) {
	t.Parallel()

	hlPresets := HighlightPresets()
	if len(hlPresets) != 6 {
		t.Fatalf("expected 6 highlight presets, got %d", len(hlPresets))
	}
	for _, p := range hlPresets {
		darkCR := p.Dark.Fg.ContrastRatio(p.Dark.Bg)
		if darkCR < 4.5 {
			t.Errorf("highlight preset %q dark contrast %.2f < 4.5 (fg=%s bg=%s)", p.ID, darkCR, FormatHex(p.Dark.Fg), FormatHex(p.Dark.Bg))
		}
		lightCR := p.Light.Fg.ContrastRatio(p.Light.Bg)
		if lightCR < 4.5 {
			t.Errorf("highlight preset %q light contrast %.2f < 4.5 (fg=%s bg=%s)", p.ID, lightCR, FormatHex(p.Light.Fg), FormatHex(p.Light.Bg))
		}
		if got, ok := HighlightPresetByID(p.ID); !ok || got.ID != p.ID {
			t.Errorf("HighlightPresetByID(%q) lookup failed", p.ID)
		}
	}

	icPresets := InlineCodePresets()
	if len(icPresets) != 5 {
		t.Fatalf("expected 5 inline code presets, got %d", len(icPresets))
	}
	for _, p := range icPresets {
		darkCR := p.Dark.Fg.ContrastRatio(p.Dark.Bg)
		if darkCR < 4.5 {
			t.Errorf("inline code preset %q dark contrast %.2f < 4.5 (fg=%s bg=%s)", p.ID, darkCR, FormatHex(p.Dark.Fg), FormatHex(p.Dark.Bg))
		}
		lightCR := p.Light.Fg.ContrastRatio(p.Light.Bg)
		if lightCR < 4.5 {
			t.Errorf("inline code preset %q light contrast %.2f < 4.5 (fg=%s bg=%s)", p.ID, lightCR, FormatHex(p.Light.Fg), FormatHex(p.Light.Bg))
		}
		if p.Dark.Border == (Color{}) || p.Light.Border == (Color{}) {
			t.Errorf("inline code preset %q must define dark and light hairline border", p.ID)
		}
		if got, ok := InlineCodePresetByID(p.ID); !ok || got.ID != p.ID {
			t.Errorf("InlineCodePresetByID(%q) lookup failed", p.ID)
		}
	}

	// Verify defaults match the Round 4 high-distinction specification.
	hlDark := DefaultHighlightColors(true)
	hlLight := DefaultHighlightColors(false)
	if hlDark.Fg != RGB(0xFF, 0xF3, 0xD6) || hlDark.Bg != RGB(0x59, 0x43, 0x1A) {
		t.Fatalf("unexpected default dark highlight: %+v", hlDark)
	}
	if hlLight.Fg != RGB(0x24, 0x20, 0x16) || hlLight.Bg != RGB(0xFC, 0xE4, 0x9C) {
		t.Fatalf("unexpected default light highlight: %+v", hlLight)
	}

	icDark := DefaultInlineCodeColors(true)
	icLight := DefaultInlineCodeColors(false)
	if icDark.Fg != RGB(0xA9, 0xC7, 0xBC) || icDark.Bg != RGB(0x1E, 0x25, 0x23) || icDark.Border != RGB(0x32, 0x40, 0x3B) {
		t.Fatalf("unexpected default dark inline code: %+v", icDark)
	}
	if icLight.Fg != RGB(0x2F, 0x61, 0x50) || icLight.Bg != RGB(0xEB, 0xF2, 0xEE) || icLight.Border != RGB(0xC9, 0xD8, 0xD0) {
		t.Fatalf("unexpected default light inline code: %+v", icLight)
	}
}

func TestParseProseHighlightInlineCodeAndIndentNestedAndFlat(t *testing.T) {
	t.Parallel()

	// Nested form (Opus 5.5 §2.3) in full theme file + invalid hex resilience.
	nested := []byte(`{
		"kind": "incipit.theme",
		"version": 1,
		"id": "prose-nested",
		"name": "Prose Nested",
		"appearance": "dark",
		"surfaces": { "background": "#171716", "page": "#1b1b19" },
		"borders": { "default": "#2e2e2a" },
		"text": { "primary": "#c1bfb3", "muted": "#8e8c84" },
		"families": {
			"halo": "#a19ec2",
			"afterglow": "#d4a373",
			"remnant": "#e07a6b",
			"unripe": "#d9c27a",
			"life": "#8ab89a",
			"regolith": "#cfa37a"
		},
		"overrides": {
			"prose": {
				"highlight": {
					"preset": "sky",
					"dark": { "fg": "#FFFFFF", "bg": "not-a-hex" },
					"light": { "fg": "#111111", "bg": "#E0F0FF" }
				},
				"inlineCode": {
					"preset": "clay",
					"dark": { "border": "#554433" }
				},
				"paragraphIndent": "2em"
			}
		}
	}`)
	_, pal, err := Parse(nested, "")
	if err != nil {
		t.Fatalf("Parse nested theme failed on invalid prose hex (should drop field, not fail): %v", err)
	}
	sky, _ := HighlightPresetByID("sky")
	if pal.ProseHighlightFg != RGB(0xFF, 0xFF, 0xFF) {
		t.Fatalf("dark highlight fg = %s, want #ffffff", pal.ProseHighlightFg.Hex())
	}
	// Invalid dark bg was dropped, so sky preset dark bg remains.
	if pal.ProseHighlightBg != sky.Dark.Bg {
		t.Fatalf("dark highlight bg = %s, want sky preset bg %s", pal.ProseHighlightBg.Hex(), sky.Dark.Bg.Hex())
	}
	clay, _ := InlineCodePresetByID("clay")
	if pal.ProseInlineCodeFg != clay.Dark.Fg || pal.ProseInlineCodeBg != clay.Dark.Bg || pal.ProseInlineCodeBorder != RGB(0x55, 0x44, 0x33) {
		t.Fatalf("inline code = fg:%s bg:%s border:%s", pal.ProseInlineCodeFg.Hex(), pal.ProseInlineCodeBg.Hex(), pal.ProseInlineCodeBorder.Hex())
	}
	if !pal.HasProseParagraphIndent || !pal.ProseParagraphIndent {
		t.Fatalf("expected paragraphIndent 2em, got has=%v val=%v", pal.HasProseParagraphIndent, pal.ProseParagraphIndent)
	}

	// Flat form compatibility ({foreground, background, border}).
	flat := []byte(`{
		"kind": "incipit.theme",
		"version": 1,
		"id": "prose-flat",
		"name": "Prose Flat",
		"appearance": "light",
		"surfaces": { "background": "#f3f2ef", "page": "#fcfcfa" },
		"borders": { "default": "#dddad2" },
		"text": { "primary": "#535248", "muted": "#8a887d" },
		"families": {
			"halo": "#4f5d95",
			"afterglow": "#9c6a2e",
			"remnant": "#b4442f",
			"unripe": "#8c7228",
			"life": "#3f6b5c",
			"regolith": "#9b5f1e"
		},
		"overrides": {
			"prose": {
				"highlight": { "foreground": "#101010", "background": "#FFEEAA" },
				"inlineCode": { "foreground": "#114433", "background": "#E6F4EE", "border": "#B8D4C8" },
				"paragraphIndent": "off"
			}
		}
	}`)
	_, palFlat, err := Parse(flat, "")
	if err != nil {
		t.Fatalf("Parse flat theme failed: %v", err)
	}
	if palFlat.ProseHighlightFg != RGB(0x10, 0x10, 0x10) || palFlat.ProseHighlightBg != RGB(0xFF, 0xEE, 0xAA) {
		t.Fatalf("flat highlight mismatch: %+v", palFlat)
	}
	if palFlat.ProseInlineCodeFg != RGB(0x11, 0x44, 0x33) || palFlat.ProseInlineCodeBg != RGB(0xE6, 0xF4, 0xEE) || palFlat.ProseInlineCodeBorder != RGB(0xB8, 0xD4, 0xC8) {
		t.Fatalf("flat inline code mismatch: %+v", palFlat)
	}
	if !palFlat.HasProseParagraphIndent || palFlat.ProseParagraphIndent {
		t.Fatalf("expected paragraphIndent off, got has=%v val=%v", palFlat.HasProseParagraphIndent, palFlat.ProseParagraphIndent)
	}
}

func TestLoadVaultThemeAndPrecedence(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	// Missing file returns Exists=false, err=nil.
	vt, err := LoadVaultTheme(dir)
	if err != nil || vt.Exists {
		t.Fatalf("missing vault theme: vt=%+v err=%v", vt, err)
	}

	raw := []byte(`{
		"overrides": {
			"prose": {
				"highlight": {
					"preset": "rose",
					"dark": { "fg": "#FFE8EC", "bg": "BADHEX" }
				},
				"inlineCode": {
					"preset": "plum",
					"light": { "border": "#D0C0DC" }
				},
				"paragraphIndent": "2em"
			}
		}
	}`)
	if err := os.WriteFile(filepath.Join(dir, FileExtension), raw, 0o644); err != nil {
		t.Fatal(err)
	}

	vt, err = LoadVaultTheme(dir)
	if err != nil || !vt.Exists {
		t.Fatalf("LoadVaultTheme failed: vt=%+v err=%v", vt, err)
	}
	if len(vt.Warnings) != 1 {
		t.Fatalf("expected 1 warning for invalid hex, got %d: %v", len(vt.Warnings), vt.Warnings)
	}

	// Precedence: built-in -> app settings -> vault theme.
	appOv := &ProseOverrides{
		Highlight:          ProseHighlightOverride{Preset: "butter"},
		InlineCode:         ProseInlineCodeOverride{Preset: "slate"},
		HasParagraphIndent: true,
		ParagraphIndent:    false,
	}
	rose, _ := HighlightPresetByID("rose")
	gotHL := ResolveProseHighlight(DefaultHighlightColors(true), true, appOv, &vt.Prose)
	if gotHL.Fg != RGB(0xFF, 0xE8, 0xEC) || gotHL.Bg != rose.Dark.Bg {
		t.Fatalf("resolved dark highlight = %+v, want fg=#FFE8EC bg=%s", gotHL, rose.Dark.Bg.Hex())
	}

	plum, _ := InlineCodePresetByID("plum")
	gotIC := ResolveProseInlineCode(DefaultInlineCodeColors(false), false, appOv, &vt.Prose)
	if gotIC.Fg != plum.Light.Fg || gotIC.Bg != plum.Light.Bg || gotIC.Border != RGB(0xD0, 0xC0, 0xDC) {
		t.Fatalf("resolved light inline code = %+v", gotIC)
	}
	if !ResolveParagraphIndent(false, appOv, &vt.Prose) {
		t.Fatal("vault paragraphIndent 2em should override app off")
	}
}
