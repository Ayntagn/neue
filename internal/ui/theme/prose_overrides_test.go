package theme

import (
	"testing"

	"github.com/caelyreth/incipit/internal/app/themes"
)

func TestBuildProseOverridesPrecedence(t *testing.T) {
	t.Parallel()

	// Layer 1: Built-in defaults.
	s := DefaultSettings()
	s.Appearance = Starfield
	def := Build(s)
	wantHL := themes.DefaultHighlightColors(true)
	wantIC := themes.DefaultInlineCodeColors(true)
	if def.Prose.HighlightFg != uiColor(wantHL.Fg) || def.Prose.HighlightBg != uiColor(wantHL.Bg) {
		t.Fatalf("default dark highlight mismatch: %+v", def.Prose)
	}
	if def.Prose.InlineCodeFg != uiColor(wantIC.Fg) || def.Prose.InlineCodeBg != uiColor(wantIC.Bg) || def.Prose.InlineCodeBorder != uiColor(wantIC.Border) {
		t.Fatalf("default dark inline code mismatch: %+v", def.Prose)
	}
	if s.ParagraphIndent() {
		t.Fatal("default ParagraphIndent should be false")
	}

	// Layer 2: App settings override.
	s.ProseOverrides = &themes.ProseOverrides{
		Highlight:          themes.ProseHighlightOverride{Preset: "butter"},
		InlineCode:         themes.ProseInlineCodeOverride{Preset: "clay"},
		HasParagraphIndent: true,
		ParagraphIndent:    true,
	}
	appT := Build(s)
	butter, _ := themes.HighlightPresetByID("butter")
	clay, _ := themes.InlineCodePresetByID("clay")
	if appT.Prose.HighlightBg != uiColor(butter.Dark.Bg) || appT.Prose.InlineCodeFg != uiColor(clay.Dark.Fg) {
		t.Fatalf("app override did not apply: hlBg=%v icFg=%v", appT.Prose.HighlightBg, appT.Prose.InlineCodeFg)
	}
	if !s.ParagraphIndent() {
		t.Fatal("app ParagraphIndent should be true")
	}

	// Layer 3: Vault .incipit-theme.json wins over App settings.
	s.VaultProseOverrides = &themes.ProseOverrides{
		Highlight: themes.ProseHighlightOverride{
			DarkBg: themes.ProseColorOverride{Set: true, Color: themes.RGB(0x55, 0x33, 0x11)},
		},
		HasParagraphIndent: true,
		ParagraphIndent:    false,
	}
	vaultT := Build(s)
	if vaultT.Prose.HighlightBg != uiColor(themes.RGB(0x55, 0x33, 0x11)) {
		t.Fatalf("vault dark bg override did not win: %v", vaultT.Prose.HighlightBg)
	}
	// Highlight Fg not overridden by vault keeps App layer's butter fg.
	if vaultT.Prose.HighlightFg != uiColor(butter.Dark.Fg) {
		t.Fatalf("vault partial merge lost app fg: got %v want %v", vaultT.Prose.HighlightFg, uiColor(butter.Dark.Fg))
	}
	if s.ParagraphIndent() {
		t.Fatal("vault ParagraphIndent off should win over app true")
	}
}
