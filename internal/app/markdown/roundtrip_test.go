package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

func richObsidianCRLF() []byte {
	lf := strings.Join([]string{
		"---",
		"# custom YAML comment",
		"title: \"Lossless Vault Note\"",
		"tags:",
		"  - research/2024/papers",
		"  - obsidian",
		"nested_meta:",
		"  score: 99",
		"  flags: [alpha, beta]",
		"---",
		"",
		"# Overview",
		"",
		"See [**bold** docs](https://go.dev \"Go Home\"), [`fmt.Println`](https://pkg.go.dev/fmt), ==key insight==, [[Target Note]], and [[Deep/Page|custom alias]] with $E = mc^2$.",
		"",
		"> [!tip]- Foldable Obsidian Tip",
		"> Keep the original **markdown** formatting.",
		">",
		"> - [ ] first task",
		"> - [x] done task",
		"",
		`<details name="faq" data-id="7">`,
		`<summary class="q"><b>Why lossless?</b></summary>`,
		"",
		"Because Git diffs should stay minimal.",
		"</details>",
		"",
		"<!-- preserve this exact HTML comment -->",
		"",
		"Edit target paragraph here.",
		"",
		"![[diagram.png|420]]",
		"",
		"![Relative Diagram](assets/arch.png)",
		"",
		"| Name | Value |",
		"| :--- | ---: |",
		"| Alpha | 42 |",
		"",
		"```go",
		"fmt.Println(\"hi\")",
		"```",
		"",
		"$$",
		"\\int_0^1 x^2 \\, dx",
		"$$",
		"",
		"---",
		"",
		"[^1]: Footnote body with",
		"    indented continuation line.",
		"",
	}, "\n")
	return []byte(strings.ReplaceAll(lf, "\n", "\r\n"))
}

func TestRoundTripUnmodifiedByteIdentical(t *testing.T) {
	raw := richObsidianCRLF()
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := parsed.Snapshot.Validate(); err != nil {
		t.Fatalf("Snapshot.Validate: %v", err)
	}
	if parsed.SourceMap.LineEnding != "\r\n" {
		t.Fatalf("LineEnding = %q, want CRLF", parsed.SourceMap.LineEnding)
	}
	if !parsed.SourceMap.TrailingNewline {
		t.Fatal("expected TrailingNewline=true")
	}

	// Verify parsed block kinds and rich structures.
	children := parsed.Snapshot.Root().Slot(0).Children()
	if len(children) < 12 {
		t.Fatalf("expected rich parsed blocks, got %d", len(children))
	}
	if children[0].Kind() != profile.KindFrontmatter {
		t.Fatalf("block 0 kind = %v, want KindFrontmatter", children[0].Kind())
	}
	props := profile.FrontmatterPropsOf(children[0])
	if len(props) < 2 || props[0].Key != "title" || props[0].Value != "Lossless Vault Note" {
		t.Fatalf("unexpected frontmatter props: %+v", props)
	}

	// Find callout & disclosure and verify parsed attributes.
	var foundCallout, foundDisclosure, foundFootnote, foundComment bool
	for _, ch := range children {
		switch ch.Kind() {
		case profile.KindCallout:
			foundCallout = true
			cs := profile.CalloutOf(ch)
			if cs.Tone != profile.CalloutTip || !cs.Foldable || !cs.Collapsed || cs.Title != "Foldable Obsidian Tip" {
				t.Fatalf("callout spec = %+v", cs)
			}
		case profile.KindDisclosure:
			foundDisclosure = true
			ds := profile.DisclosureOf(ch)
			if ds.Open || ds.RawAttrs != `name="faq" data-id="7"` || ds.Summary != "Why lossless?" {
				t.Fatalf("disclosure spec = %+v", ds)
			}
		case profile.KindRawBlock:
			switch profile.RawBlockKindOf(ch) {
			case "footnote":
				foundFootnote = true
			case "comment":
				foundComment = true
			}
		}
	}
	if !foundCallout || !foundDisclosure || !foundFootnote || !foundComment {
		t.Fatalf("missing constructs: callout=%v disclosure=%v footnote=%v comment=%v",
			foundCallout, foundDisclosure, foundFootnote, foundComment)
	}

	// Zero-edit serialization MUST be 100% byte-identical.
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("unmodified round-trip differed!\ngot:\n%q\nwant:\n%q", string(got), string(raw))
	}
}

func TestRoundTripEditOneParagraphPreservesEverythingElseByteIdentical(t *testing.T) {
	raw := richObsidianCRLF()
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}

	// Locate "Edit target paragraph here." and edit ONLY that paragraph via a doc.Tx.
	var targetID doc.ID
	for _, ch := range parsed.Snapshot.Root().Slot(0).Children() {
		if ch.Kind() == profile.Paragraph && ch.Text() == "Edit target paragraph here." {
			targetID = ch.ID()
			break
		}
	}
	if targetID == 0 {
		t.Fatal("target paragraph not found")
	}

	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.EditText{
		At:    doc.SlotRef{Node: targetID, Slot: 0},
		From:  0,
		To:    len("Edit target paragraph here."),
		Items: []doc.Item{doc.TextItem("Updated paragraph with ==new== text.", nil)},
	}); err != nil {
		t.Fatalf("EditText: %v", err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	got, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}

	want := bytes.Replace(raw, []byte("Edit target paragraph here."), []byte("Updated paragraph with ==new== text."), 1)
	if !bytes.Equal(got, want) {
		t.Fatalf("single-paragraph edit mutated untouched bytes!\ngot:\n%s\n\nwant:\n%s", string(got), string(want))
	}
}

func TestRoundTripDisclosureOpenTogglePreservesAttrsAndSummaryHTML(t *testing.T) {
	raw := richObsidianCRLF()
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}

	var disc *doc.Node
	for _, ch := range parsed.Snapshot.Root().Slot(0).Children() {
		if ch.Kind() == profile.KindDisclosure {
			disc = ch
			break
		}
	}
	if disc == nil {
		t.Fatal("disclosure node not found")
	}

	// Toggle ONLY FieldDisclosureOpen -> true.
	newAttrs := disc.Attrs().With(profile.FieldDisclosureOpen, doc.Bool(true))
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.SetNode{ID: disc.ID(), Kind: profile.KindDisclosure, Attrs: newAttrs}); err != nil {
		t.Fatalf("SetNode: %v", err)
	}
	toggled, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}

	got, err := SerializeRoundTrip(toggled, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}

	want := bytes.Replace(raw,
		[]byte(`<details name="faq" data-id="7">`),
		[]byte(`<details name="faq" data-id="7" open>`),
		1,
	)
	if !bytes.Equal(got, want) {
		t.Fatalf("disclosure open toggle mutated extra bytes!\ngot:\n%s\n\nwant:\n%s", string(got), string(want))
	}

	// Toggle back to closed -> returns to exact original bytes!
	reParsed, err := ParseDocument(got)
	if err != nil {
		t.Fatalf("re-parse toggled: %v", err)
	}
	var disc2 *doc.Node
	for _, ch := range reParsed.Snapshot.Root().Slot(0).Children() {
		if ch.Kind() == profile.KindDisclosure {
			disc2 = ch
			break
		}
	}
	if !profile.DisclosureOf(disc2).Open {
		t.Fatal("expected re-parsed disclosure to be open")
	}
	tx2 := reParsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	closedAttrs := profile.Schema().Canonical(profile.KindDisclosure, disc2.Attrs().With(profile.FieldDisclosureOpen, doc.Bool(false)))
	if err := tx2.Apply(doc.SetNode{ID: disc2.ID(), Kind: profile.KindDisclosure, Attrs: closedAttrs}); err != nil {
		t.Fatalf("SetNode close: %v", err)
	}
	closedSnap, err := tx2.Commit()
	if err != nil {
		t.Fatalf("Commit close: %v", err)
	}
	back, err := SerializeRoundTrip(closedSnap, reParsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip close: %v", err)
	}
	if !bytes.Equal(back, raw) {
		t.Fatalf("toggling open->closed did not restore original bytes!\ngot:\n%s\nwant:\n%s", string(back), string(raw))
	}
}

func TestRoundTripTOMLFrontmatterAndBOMAndFreshSerialize(t *testing.T) {
	raw := append([]byte{0xEF, 0xBB, 0xBF}, []byte("+++\ntitle = \"TOML Note\"\ntags = [\"a/b\", \"c\"]\n+++\n\nHello ==world== and [[Note|Alias]] and [Go](https://go.dev).\n")...)
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if !parsed.SourceMap.HasBOM {
		t.Fatal("expected HasBOM=true")
	}
	fm := parsed.Snapshot.Root().Slot(0).Child(0)
	if profile.FrontmatterFormatOf(fm) != profile.FrontmatterTOML {
		t.Fatalf("format = %q, want toml", profile.FrontmatterFormatOf(fm))
	}
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("TOML+BOM round-trip mismatch:\ngot:  %q\nwant: %q", string(got), string(raw))
	}

	// Fresh serialize with prev == nil verifies full re-serialization of rich marks & frontmatter.
	fresh, err := SerializeRoundTrip(parsed.Snapshot, nil, Options{})
	if err != nil {
		t.Fatalf("fresh SerializeRoundTrip: %v", err)
	}
	wantFresh := "+++\ntitle = \"TOML Note\"\ntags = [\"a/b\", \"c\"]\n+++\n\nHello ==world== and [[Note|Alias]] and [Go](https://go.dev).\n"
	if string(fresh) != wantFresh {
		t.Fatalf("fresh serialize:\ngot:  %q\nwant: %q", string(fresh), wantFresh)
	}
}

func TestRoundTripInsertNewBlockKeepsCRLFAndUntouchedBlocks(t *testing.T) {
	raw := []byte("---\ntitle: A\n---\r\n\r\nFirst.\r\n")
	raw = bytes.ReplaceAll(raw, []byte("---\ntitle: A\n---"), []byte("---\r\ntitle: A\r\n---"))
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	marks := parsed.Snapshot.Marks()
	hi := marks.Intern([]doc.Mark{{Kind: profile.MarkHighlight}})
	wiki := marks.Intern([]doc.Mark{profile.WikilinkMark("Second Note", "")})
	newPara := profile.NewParagraph(
		doc.TextItem("Added ", nil),
		doc.TextItem("important", hi),
		doc.TextItem(" link ", nil),
		doc.TextItem("Second Note", wiki),
	)
	newCallout := profile.NewCallout(profile.CalloutSpec{
		Tone:  profile.CalloutWarn,
		Title: "Watch out",
	}, profile.NewParagraph(doc.TextItem("Check line endings.", nil)))

	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{
		Parent: parsed.Snapshot.Root().ID(),
		Index:  parsed.Snapshot.Root().Slot(0).Len(),
		Nodes:  []*doc.Node{newPara, newCallout},
	}); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	updated, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, err := SerializeRoundTrip(updated, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	want := strings.Join([]string{
		"---",
		"title: A",
		"---",
		"",
		"First.",
		"",
		"Added ==important== link [[Second Note]]",
		"",
		"> [!warn] Watch out",
		"> Check line endings.",
		"",
	}, "\r\n")
	if string(got) != want {
		t.Fatalf("inserted CRLF round-trip mismatch:\ngot:\n%q\nwant:\n%q", string(got), want)
	}
}

func TestRoundTripAdjacentImagesWithQuotedTitles(t *testing.T) {
	raw := []byte(strings.Join([]string{
		"Intro paragraph.",
		"",
		`![First](assets/one.png "First Title")`,
		`![Second](assets/two.png "Second Title")`,
		"",
		"Trailing paragraph.",
		"",
	}, "\n"))

	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := parsed.Snapshot.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Zero-edit round-trip MUST preserve both quoted titles and zero extra blank lines.
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("unmodified adjacent images differed!\ngot:\n%q\nwant:\n%q", string(got), string(raw))
	}

	// Edit ONLY "Intro paragraph." -> untouched adjacent image group MUST remain byte-identical!
	children := parsed.Snapshot.Root().Slot(0).Children()
	intro := children[0]
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.EditText{
		At:    doc.SlotRef{Node: intro.ID(), Slot: 0},
		From:  0,
		To:    len("Intro paragraph."),
		Items: []doc.Item{doc.TextItem("Edited intro.", nil)},
	}); err != nil {
		t.Fatalf("EditText: %v", err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	gotEdited, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip(edited): %v", err)
	}
	wantEdited := bytes.Replace(raw, []byte("Intro paragraph."), []byte("Edited intro."), 1)
	if !bytes.Equal(gotEdited, wantEdited) {
		t.Fatalf("edited doc mutated untouched adjacent images!\ngot:\n%q\nwant:\n%q", string(gotEdited), string(wantEdited))
	}
}

func TestRoundTripInlineHTMLPreservedAcrossParagraphEdits(t *testing.T) {
	raw := []byte("Before **bold** and <span class=\"hl\" data-k=\"1\">word</span> end.\n")
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	p := parsed.Snapshot.Root().Slot(0).Child(0)

	// 1. Insert a word at the start of the paragraph.
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.EditText{
		At:    doc.SlotRef{Node: p.ID(), Slot: 0},
		From:  0,
		To:    0,
		Items: []doc.Item{doc.TextItem("Lead ", nil)},
	}); err != nil {
		t.Fatalf("EditText insert: %v", err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	want := "Lead Before **bold** and <span class=\"hl\" data-k=\"1\">word</span> end.\n"
	if string(got) != want {
		t.Fatalf("inline HTML lost on prefix insert!\ngot:  %q\nwant: %q", string(got), want)
	}

	// 2. Edit BOTH before and after the attributed <span>.
	p2 := edited.Root().Slot(0).Child(0)
	curText := p2.Text()
	tx2 := edited.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx2.Apply(doc.EditText{
		At:    doc.SlotRef{Node: p2.ID(), Slot: 0},
		From:  len(curText) - len("end."),
		To:    len(curText),
		Items: []doc.Item{doc.TextItem("tail!", nil)},
	}); err != nil {
		t.Fatalf("EditText suffix: %v", err)
	}
	edited2, err := tx2.Commit()
	if err != nil {
		t.Fatalf("Commit 2: %v", err)
	}
	got2, err := SerializeRoundTrip(edited2, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip 2: %v", err)
	}
	want2 := "Lead Before **bold** and <span class=\"hl\" data-k=\"1\">word</span> tail!\n"
	if string(got2) != want2 {
		t.Fatalf("inline HTML lost on two-sided edit!\ngot:  %q\nwant: %q", string(got2), want2)
	}
}

func TestRoundTripUnicodeDisclosureSafe(t *testing.T) {
	// Turkish dotted capital İ (2 bytes -> 3 bytes under Unicode ToLower) before
	// <summary> and inside body must never corrupt offsets or panic.
	raw := []byte("<DETAILS data-city=\"İSTANBUL\">\n<!-- İİİİ -->\n<SUMMARY>İstanbul ß 中文</SUMMARY>\n\nİçerik ve detaylar.\n</DETAILS>\n")
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	children := parsed.Snapshot.Root().Slot(0).Children()
	if len(children) != 1 || children[0].Kind() != profile.KindDisclosure {
		t.Fatalf("expected 1 KindDisclosure, got %d", len(children))
	}
	ds := profile.DisclosureOf(children[0])
	if ds.Summary != "İstanbul ß 中文" {
		t.Fatalf("disclosure summary = %q, want %q", ds.Summary, "İstanbul ß 中文")
	}
	if ds.RawAttrs != `data-city="İSTANBUL"` {
		t.Fatalf("disclosure rawAttrs = %q", ds.RawAttrs)
	}
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("Unicode disclosure round-trip mismatch:\ngot:  %q\nwant: %q", string(got), string(raw))
	}
}

func TestRoundTripDetailsQuotedGreaterThanAttr(t *testing.T) {
	raw := []byte("<details data-x=\"a>b\" class='c>d'>\n<summary data-tip=\"x>y\">Quoted Attr</summary>\n\nBody text.\n</details>\n")
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	disc := parsed.Snapshot.Root().Slot(0).Child(0)
	if disc.Kind() != profile.KindDisclosure {
		t.Fatalf("kind = %v, want KindDisclosure", disc.Kind())
	}
	ds := profile.DisclosureOf(disc)
	if ds.Open || ds.RawAttrs != `data-x="a>b" class='c>d'` || ds.Summary != "Quoted Attr" {
		t.Fatalf("unexpected disclosure spec: %+v", ds)
	}

	// Toggle open -> true: MUST place `open` after the real closing quote, NOT inside "a>b"!
	newAttrs := disc.Attrs().With(profile.FieldDisclosureOpen, doc.Bool(true))
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.SetNode{ID: disc.ID(), Kind: profile.KindDisclosure, Attrs: newAttrs}); err != nil {
		t.Fatalf("SetNode: %v", err)
	}
	toggled, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, err := SerializeRoundTrip(toggled, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	want := "<details data-x=\"a>b\" class='c>d' open>\n<summary data-tip=\"x>y\">Quoted Attr</summary>\n\nBody text.\n</details>\n"
	if string(got) != want {
		t.Fatalf("quoted-attr open patch corrupted tag!\ngot:  %q\nwant: %q", string(got), want)
	}
}

func TestRoundTripFrontmatterStrictColumnZeroDelimiter(t *testing.T) {
	raw := []byte(strings.Join([]string{
		"---",
		"title: Block Scalar Test",
		"notes: |",
		"  first line",
		"  ---",
		"  still inside yaml scalar",
		"tags: [yaml]",
		"---",
		"",
		"Body paragraph after real closing delimiter.",
		"",
	}, "\n"))

	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	children := parsed.Snapshot.Root().Slot(0).Children()
	if len(children) != 2 {
		t.Fatalf("expected 2 blocks (frontmatter + paragraph), got %d", len(children))
	}
	if children[0].Kind() != profile.KindFrontmatter {
		t.Fatalf("block 0 = %v, want KindFrontmatter", children[0].Kind())
	}
	if !strings.Contains(children[0].Text(), "still inside yaml scalar") {
		t.Fatalf("indented `---` prematurely closed frontmatter: %q", children[0].Text())
	}
	if children[1].Kind() != profile.Paragraph || children[1].Text() != "Body paragraph after real closing delimiter." {
		t.Fatalf("unexpected block 1: kind=%v text=%q", children[1].Kind(), children[1].Text())
	}
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("frontmatter block scalar round-trip mismatch:\ngot:\n%q\nwant:\n%q", string(got), string(raw))
	}
}

func TestRoundTripDetailsInlineCodeDoesNotSwallowTrailingParagraph(t *testing.T) {
	raw := []byte(strings.Join([]string{
		`<details name="faq">`,
		`<summary>How does lossless saving work?</summary>`,
		"",
		"Untouched blocks, YAML frontmatter, and `<details>` attributes (plus `` `<details>` ``) are preserved byte-for-byte.",
		"</details>",
		"",
		"See also [[Research/Field Notes]].",
		"",
	}, "\n"))

	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	children := parsed.Snapshot.Root().Slot(0).Children()
	if len(children) != 2 {
		t.Fatalf("expected 2 top-level blocks (KindDisclosure + trailing Paragraph), got %d", len(children))
	}
	if children[0].Kind() != profile.KindDisclosure {
		t.Fatalf("block 0 kind = %v, want KindDisclosure", children[0].Kind())
	}
	if children[1].Kind() != profile.Paragraph {
		t.Fatalf("block 1 kind = %v, want Paragraph", children[1].Kind())
	}
	if !strings.Contains(children[1].Text(), "Research/Field Notes") {
		t.Fatalf("trailing paragraph text = %q, want Research/Field Notes", children[1].Text())
	}

	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("disclosure with inline code round-trip mismatch:\ngot:\n%q\nwant:\n%q", string(got), string(raw))
	}
}

func TestRoundTripMarkdownImagePromotesToHTMLOnSizeEdit(t *testing.T) {
	raw := []byte("Before.\n\n![alt](path.png)\n\nAfter.\n")
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	fig := parsed.Snapshot.Root().Slot(0).Child(1)
	if fig.Kind() != profile.Figure {
		t.Fatalf("block 1 kind = %v, want Figure", fig.Kind())
	}
	shape := profile.ShapeOf(fig)
	if shape.Media != "path.png" || shape.Alt != "alt" || shape.NeedsHTML() {
		t.Fatalf("unexpected initial shape: %+v", shape)
	}

	// Untouched round-trip stays byte-identical.
	gotUntouched, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip untouched: %v", err)
	}
	if !bytes.Equal(gotUntouched, raw) {
		t.Fatalf("untouched mismatch:\ngot:  %q\nwant: %q", string(gotUntouched), string(raw))
	}

	// Edit DisplayWidth -> "50%" promotes cleanly to HTML <img>.
	shape.DisplayWidth = "50%"
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := profile.SetShape(fig.ID(), shape)(tx); err != nil {
		t.Fatalf("SetShape: %v", err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	got, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip edited: %v", err)
	}
	want := "Before.\n\n<img src=\"path.png\" alt=\"alt\" width=\"50%\">\n\nAfter.\n"
	if string(got) != want {
		t.Fatalf("promoted HTML mismatch:\ngot:  %q\nwant: %q", string(got), want)
	}
}

func TestRoundTripHTMLImageParseEditAndRevertToMarkdown(t *testing.T) {
	raw := []byte("Lead paragraph.\n\n<img src=\"pic.png\" alt=\"demo\" width=\"50%\" hspace=\"16\" vspace=\"8\" align=\"left\">\n\nTail paragraph.\n")
	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := parsed.Snapshot.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	fig := parsed.Snapshot.Root().Slot(0).Child(1)
	if fig.Kind() != profile.Figure {
		t.Fatalf("block 1 kind = %v, want Figure", fig.Kind())
	}
	shape := profile.ShapeOf(fig)
	if shape.Media != "pic.png" || shape.Alt != "demo" || shape.DisplayWidth != "50%" ||
		shape.HSpace != 16 || shape.VSpace != 8 || shape.Float != profile.FloatLeft ||
		shape.AlignMode() != profile.ImageAlignFloatLeft || !shape.NeedsHTML() {
		t.Fatalf("parsed HTML img shape = %+v", shape)
	}
	if fig.Text() != "demo" {
		t.Fatalf("caption = %q, want demo", fig.Text())
	}

	// 1. Untouched round-trip preserves exact bytes verbatim.
	gotUntouched, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip untouched: %v", err)
	}
	if !bytes.Equal(gotUntouched, raw) {
		t.Fatalf("untouched HTML img differed:\ngot:  %q\nwant: %q", string(gotUntouched), string(raw))
	}

	// 2. Editing attributes serializes cleanly.
	editedShape := shape
	editedShape.DisplayWidth = "60%"
	editedShape.DisplayHeight = "auto"
	editedShape.SetAlignMode(profile.ImageAlignFloatRight)
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := profile.SetShape(fig.ID(), editedShape)(tx); err != nil {
		t.Fatalf("SetShape edit: %v", err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatalf("Commit edit: %v", err)
	}
	gotEdited, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip edited: %v", err)
	}
	wantEdited := "Lead paragraph.\n\n<img src=\"pic.png\" alt=\"demo\" width=\"60%\" height=\"auto\" hspace=\"16\" vspace=\"8\" align=\"right\">\n\nTail paragraph.\n"
	if string(gotEdited) != wantEdited {
		t.Fatalf("edited HTML img mismatch:\ngot:  %q\nwant: %q", string(gotEdited), wantEdited)
	}

	// 3. Clearing all size/spacing/align reverts cleanly back to Markdown ![demo](pic.png)!
	clearedShape := editedShape
	clearedShape.DisplayWidth = ""
	clearedShape.DisplayHeight = ""
	clearedShape.HSpace = 0
	clearedShape.VSpace = 0
	clearedShape.Inline = false
	clearedShape.SetAlignMode(profile.ImageAlignBlock)
	if clearedShape.NeedsHTML() {
		t.Fatalf("expected NeedsHTML() == false after clearing styling, got %+v", clearedShape)
	}
	tx2 := edited.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := profile.SetShape(fig.ID(), clearedShape)(tx2); err != nil {
		t.Fatalf("SetShape clear: %v", err)
	}
	cleared, err := tx2.Commit()
	if err != nil {
		t.Fatalf("Commit clear: %v", err)
	}
	gotCleared, err := SerializeRoundTrip(cleared, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip cleared: %v", err)
	}
	wantCleared := "Lead paragraph.\n\n![demo](pic.png)\n\nTail paragraph.\n"
	if string(gotCleared) != wantCleared {
		t.Fatalf("reverted Markdown mismatch:\ngot:  %q\nwant: %q", string(gotCleared), wantCleared)
	}
}

func TestRoundTripCenteredWrapperAndQuoteAwareHTMLImages(t *testing.T) {
	raw := []byte(strings.Join([]string{
		`<p align="center">`,
		`  <img src="hero.png" alt="a>b &amp; c" width="480px" height="320px" />`,
		`</p>`,
		"",
		`<div align="center"><img src="icon.png" alt='single "quoted"' data-inline="true" hspace="4"></div>`,
		"",
	}, "\n"))

	parsed, err := ParseDocument(raw)
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	children := parsed.Snapshot.Root().Slot(0).Children()
	if len(children) != 2 {
		t.Fatalf("expected 2 figure blocks, got %d", len(children))
	}

	s0 := profile.ShapeOf(children[0])
	if s0.Media != "hero.png" || s0.Alt != "a>b & c" || s0.DisplayWidth != "480px" || s0.DisplayHeight != "320px" ||
		s0.AlignMode() != profile.ImageAlignCenter || !s0.ExplicitAlign || !s0.NeedsHTML() {
		t.Fatalf("figure 0 shape = %+v", s0)
	}

	s1 := profile.ShapeOf(children[1])
	if s1.Media != "icon.png" || s1.Alt != `single "quoted"` || !s1.Inline || s1.HSpace != 4 || !s1.NeedsHTML() {
		t.Fatalf("figure 1 shape = %+v", s1)
	}

	// Untouched round-trip stays byte-identical.
	got, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(got, raw) {
		t.Fatalf("untouched wrapped HTML images differed:\ngot:\n%q\nwant:\n%q", string(got), string(raw))
	}

	// Fresh serialization (prev == nil) emits clean round-trippable HTML.
	fresh, err := SerializeRoundTrip(parsed.Snapshot, nil, Options{})
	if err != nil {
		t.Fatalf("fresh SerializeRoundTrip: %v", err)
	}
	wantFresh := "<p align=\"center\"><img src=\"hero.png\" alt=\"a&gt;b &amp; c\" width=\"480px\" height=\"320px\"></p>\n\n<img src=\"icon.png\" alt=\"single &quot;quoted&quot;\" hspace=\"4\" data-inline=\"true\">\n"
	if string(fresh) != wantFresh {
		t.Fatalf("fresh HTML serialization:\ngot:  %q\nwant: %q", string(fresh), wantFresh)
	}

	// Re-parsing fresh HTML yields identical semantic shapes.
	reparsed, err := ParseDocument(fresh)
	if err != nil {
		t.Fatalf("reparse fresh: %v", err)
	}
	if got0 := profile.ShapeOf(reparsed.Snapshot.Root().Slot(0).Child(0)); got0 != s0 {
		t.Fatalf("reparsed figure 0 = %+v, want %+v", got0, s0)
	}
	got1 := profile.ShapeOf(reparsed.Snapshot.Root().Slot(0).Child(1))
	if got1.Media != s1.Media || got1.Alt != s1.Alt || got1.Inline != s1.Inline || got1.HSpace != s1.HSpace {
		t.Fatalf("reparsed figure 1 = %+v, want %+v", got1, s1)
	}
}
