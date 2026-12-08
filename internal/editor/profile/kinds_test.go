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
