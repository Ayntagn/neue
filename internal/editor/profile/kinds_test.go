package profile

import (
	"slices"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
)

func TestExtendedMarksAndBlocksValidate(t *testing.T) {
	marks := doc.NewInterner()

	linkSet := marks.Intern([]doc.Mark{
		{Kind: Strong},
		LinkMark("https://example.com", "Example"),
	})
	highlightSet := marks.Intern([]doc.Mark{
		{Kind: MarkHighlight},
		{Kind: Emphasis},
	})
	wikiSet := marks.Intern([]doc.Mark{
		WikilinkMark("Research/Paper", "the paper"),
	})
	codeLinkSet := marks.Intern([]doc.Mark{
		{Kind: CodeMark},
		LinkMark("https://pkg.go.dev/fmt", ""),
	})

	fm := NewFrontmatter(FrontmatterYAML, "title: Hello\ntags:\n  - research/2024", []FrontmatterProp{
		{Key: "title", Value: "Hello"},
		{Key: "tags", Value: "research/2024"},
	})
	para := NewParagraph(
		doc.TextItem("Read ", nil),
		doc.TextItem("Example", linkSet),
		doc.TextItem(" ", nil),
		doc.TextItem("key insight", highlightSet),
		doc.TextItem(" ", nil),
		doc.TextItem("the paper", wikiSet),
		doc.TextItem(" ", nil),
		doc.TextItem("fmt.Println", codeLinkSet),
	)
	callout := NewCallout(CalloutSpec{
		Tone:      CalloutTip,
		Title:     "Pro Tip",
		Foldable:  true,
		Collapsed: true,
		RawType:   "hint",
	}, NewParagraph(doc.TextItem("Keep it simple.", nil)))
	disclosure := NewDisclosure(DisclosureSpec{
		Summary:    "FAQ Item",
		Open:       true,
		RawAttrs:   `name="faq"`,
		RawSummary: `<summary class="q">FAQ Item</summary>`,
	}, NewParagraph(doc.TextItem("Answer here.", nil)))
	rawBlock := NewRawBlock("footnote", "[^1]: Footnote body")

	snap, err := EmptyPage(1, 42, marks)
	if err != nil {
		t.Fatal(err)
	}
	tx := snap.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{
		Parent: snap.Root().ID(),
		Nodes:  []*doc.Node{fm, para, callout, disclosure, rawBlock},
	}); err != nil {
		t.Fatalf("Insert failed: %v", err)
	}
	out, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}

	children := out.Root().Slot(0).Children()
	// children[0..4] inserted at index 0 before the initial empty paragraph.
	if got := FrontmatterFormatOf(children[0]); got != FrontmatterYAML {
		t.Fatalf("FrontmatterFormatOf = %q, want %q", got, FrontmatterYAML)
	}
	props := FrontmatterPropsOf(children[0])
	wantProps := []FrontmatterProp{{Key: "title", Value: "Hello"}, {Key: "tags", Value: "research/2024"}}
	if !slices.Equal(props, wantProps) {
		t.Fatalf("FrontmatterPropsOf = %+v, want %+v", props, wantProps)
	}
	cs := CalloutOf(children[2])
	if cs.Tone != CalloutTip || cs.Title != "Pro Tip" || !cs.Foldable || !cs.Collapsed || cs.RawType != "hint" {
		t.Fatalf("CalloutOf = %+v", cs)
	}
	ds := DisclosureOf(children[3])
	if ds.Summary != "FAQ Item" || !ds.Open || ds.RawAttrs != `name="faq"` || ds.RawSummary != `<summary class="q">FAQ Item</summary>` {
		t.Fatalf("DisclosureOf = %+v", ds)
	}
	if got := RawBlockKindOf(children[4]); got != "footnote" {
		t.Fatalf("RawBlockKindOf = %q, want footnote", got)
	}
}

func TestLinkAndWikilinkMutualExclusion(t *testing.T) {
	marks := doc.NewInterner()
	bad := marks.Intern([]doc.Mark{
		LinkMark("https://example.com", ""),
		WikilinkMark("Note", ""),
	})
	snap, err := EmptyPage(1, 9, marks)
	if err != nil {
		t.Fatal(err)
	}
	tx := snap.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{
		Parent: snap.Root().ID(),
		Nodes:  []*doc.Node{NewParagraph(doc.TextItem("conflict", bad))},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Commit(); err == nil {
		t.Fatal("expected MarkLink + MarkWikilink to fail schema validation")
	}
}

func TestNormalizeCalloutTone(t *testing.T) {
	cases := map[string]CalloutTone{
		"note":     CalloutNote,
		"INFO":     CalloutNote,
		"abstract": CalloutNote,
		"tip":      CalloutTip,
		"SUCCESS":  CalloutTip,
		"warn":     CalloutWarn,
		"WARNING":  CalloutWarn,
		"caution":  CalloutWarn,
		"danger":   CalloutDanger,
		"BUG":      CalloutDanger,
		"unknown":  CalloutNote,
	}
	for in, want := range cases {
		if got := NormalizeCalloutTone(in); got != want {
			t.Errorf("NormalizeCalloutTone(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFigureShapeMetadataAndAlignModes(t *testing.T) {
	s := Schema()
	plain := NewFigure(s, Picture{Media: "a.png", Width: 800, Height: 600}, "Alt")
	sh := ShapeOf(plain)
	if sh.Media != "a.png" || sh.Alt != "Alt" || sh.NeedsHTML() {
		t.Fatalf("plain figure shape = %+v, want NeedsHTML=false", sh)
	}
	if sh.AlignMode() != ImageAlignBlock {
		t.Fatalf("plain figure AlignMode = %v, want ImageAlignBlock", sh.AlignMode())
	}

	sh.DisplayWidth = "50%"
	sh.DisplayHeight = "auto"
	sh.HSpace = 250 // clamps to 200
	sh.VSpace = 12
	sh.SetAlignMode(ImageAlignFloatLeft)
	if !sh.NeedsHTML() || sh.AlignMode() != ImageAlignFloatLeft || sh.Float != FloatLeft {
		t.Fatalf("float-left shape = %+v", sh)
	}

	styled := NewFigureWithShape(s, sh, "")
	got := ShapeOf(styled)
	if got.DisplayWidth != "50%" || got.DisplayHeight != "auto" || got.HSpace != 200 || got.VSpace != 12 ||
		got.Float != FloatLeft || got.Alt != "Alt" || styled.Text() != "Alt" || !got.NeedsHTML() {
		t.Fatalf("round-tripped attrs shape = %+v text=%q", got, styled.Text())
	}

	// Explicit center sets ExplicitAlign and NeedsHTML.
	got.DisplayWidth = ""
	got.DisplayHeight = ""
	got.HSpace = 0
	got.VSpace = 0
	got.SetAlignMode(ImageAlignCenter)
	if !got.NeedsHTML() || got.AlignMode() != ImageAlignCenter || !got.ExplicitAlign {
		t.Fatalf("explicit center shape = %+v", got)
	}

	// Clearing back to Block returns NeedsHTML to false.
	got.SetAlignMode(ImageAlignBlock)
	if got.NeedsHTML() || got.AlignMode() != ImageAlignBlock {
		t.Fatalf("reset block shape = %+v", got)
	}
}

func TestLinkMarkRefAndStyleFields(t *testing.T) {
	plain := LinkMark("https://go.dev", "Go")
	if LinkTarget(plain) != "https://go.dev" || LinkTitle(plain) != "Go" || LinkRef(plain) != "" || LinkStyle(plain) != "" {
		t.Fatalf("plain LinkMark = %+v", plain)
	}
	if !plain.Attrs.Equal(LinkMarkWithRef("https://go.dev", "Go", "", "").Attrs) {
		t.Fatal("LinkMark and LinkMarkWithRef with empty ref/style should produce identical Attrs")
	}

	full := LinkMarkWithRef("https://go.dev", "Go", "go-doc", LinkStyleFull)
	if LinkTarget(full) != "https://go.dev" || LinkTitle(full) != "Go" || LinkRef(full) != "go-doc" || LinkStyle(full) != LinkStyleFull {
		t.Fatalf("full LinkMarkWithRef = %+v", full)
	}

	marks := doc.NewInterner()
	snap, err := EmptyPage(1, 5, marks)
	if err != nil {
		t.Fatal(err)
	}
	tx := snap.Begin(doc.Origin{Class: doc.OriginCommand})
	ms := marks.Intern([]doc.Mark{full, {Kind: Strong}})
	if err := tx.Apply(doc.Insert{
		Parent: snap.Root().ID(),
		Nodes:  []*doc.Node{NewParagraph(doc.TextItem("Go Docs", ms))},
	}); err != nil {
		t.Fatal(err)
	}
	out, err := tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Validate(); err != nil {
		t.Fatalf("Validate failed for LinkMarkWithRef: %v", err)
	}
}
