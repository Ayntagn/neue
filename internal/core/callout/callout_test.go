// spec: FEAT-WYS-CALLOUT / EV-UI-155 / EV-MYGO-274.
package callout

import (
	"errors"
	"testing"
)

func TestStyleOverridesAndAliases(t *testing.T) {
	warning, err := Normalize(Style{Kind: " WARNING ", Color: "#123ABC", Icon: "✦"})
	if err != nil {
		t.Fatal(err)
	}
	styles := []Style{warning, {Kind: "lab-note", Name: "实验记录", Icon: "🧪"}}
	if got := Resolve("CAUTION", styles); got.Kind != "caution" || got.Color != "#123abc" || got.Icon != "✦" {
		t.Fatalf("style of caution = %+v", got)
	}
	menu := Menu(styles)
	if len(menu) != 12 || menu[3].Kind != "warning" || menu[11].Kind != "lab-note" || menu[11].Name != "实验记录" || menu[11].Color != Resolve("note", nil).Color {
		t.Fatalf("menu = %+v", menu)
	}
	if _, err := Normalize(Style{Kind: "note", Color: "#123456; display: none"}); !errors.Is(err, ErrColor) {
		t.Fatalf("invalid accent accepted: %v", err)
	}
}

func TestResolveToneMapsAllObsidianAliasesToStudioTones(t *testing.T) {
	cases := map[string]Tone{
		"note":       ToneNote,
		"info":       ToneNote,
		"abstract":   ToneNote,
		"summary":    ToneNote,
		"tldr":       ToneNote,
		"todo":       ToneNote,
		"example":    ToneNote,
		"quote":      ToneNote,
		"cite":       ToneNote,
		"theorem":    ToneNote,
		"tip":        ToneTip,
		"hint":       ToneTip,
		"important":  ToneTip,
		"success":    ToneTip,
		"check":      ToneTip,
		"done":       ToneTip,
		"definition": ToneTip,
		"warning":    ToneWarn,
		"warn":       ToneWarn,
		"caution":    ToneWarn,
		"attention":  ToneWarn,
		"question":   ToneWarn,
		"help":       ToneWarn,
		"faq":        ToneWarn,
		"danger":     ToneDanger,
		"error":      ToneDanger,
		"failure":    ToneDanger,
		"fail":       ToneDanger,
		"missing":    ToneDanger,
		"bug":        ToneDanger,
		"custom-box": ToneNote,
		"":           ToneNote,
	}
	for kind, want := range cases {
		if got := ResolveTone(kind); got != want {
			t.Errorf("ResolveTone(%q) = %q, want %q", kind, got, want)
		}
		if st := Resolve(kind, nil); st.Tone != want || st.Color != StudioToneColor(want) {
			t.Errorf("Resolve(%q) tone/color = %q/%q, want %q/%q", kind, st.Tone, st.Color, want, StudioToneColor(want))
		}
	}
}

func TestParseAndReadQuoteHeader(t *testing.T) {
	h, titleStart, lineEnd, ok := ReadQuoteHeader("> [!WARNING]- Heads up\n> body", 0)
	if !ok || h.Kind != "WARNING" || h.Fold != '-' || h.Title != "Heads up" {
		t.Fatalf("ReadQuoteHeader = %+v, ok=%v", h, ok)
	}
	if titleStart != 14 || lineEnd != 22 {
		t.Fatalf("offsets = (%d, %d), want (14, 22)", titleStart, lineEnd)
	}
	if !ExplicitQuoteBreak("\n> > next", 2) || ExplicitQuoteBreak("\n> lazy", 2) {
		t.Fatal("ExplicitQuoteBreak did not distinguish explicit and lazy quote continuations")
	}
}
