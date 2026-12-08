package markdown

import (
	"bytes"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

func TestReferenceLinksResolveAndPreserveStyle(t *testing.T) {
	raw := strings.Join([]string{
		`See [Go Docs][Go   Doc], [Collapsed][], [Shortcut], <https://pkg.go.dev>, and [Inline](https://example.com "Ex").`,
		``,
		`> [!tip] Callout ref`,
		`> Check [Inside Callout][go doc] too.`,
		``,
		`<details>`,
		`<summary>More</summary>`,
		``,
		`Check [Inside Details][multiline] here.`,
		`</details>`,
		``,
		`[go doc]: https://go.dev/doc "Go Documentation"`,
		`[collapsed]: <https://example.com/my path> 'Collapsed Title'`,
		`[shortcut]: https://shortcut.example.com (Paren Title)`,
		`[multiline]: https://multi.example.com`,
		`  "Title on next line"`,
		`[nextline-url]:`,
		`  https://nextline.example.com`,
		``,
	}, "\n")

	parsed, err := ParseDocument([]byte(raw))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	if err := parsed.Snapshot.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}

	// Zero-edit round-trip MUST be byte-identical.
	gotRaw, err := SerializeRoundTrip(parsed.Snapshot, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatalf("SerializeRoundTrip: %v", err)
	}
	if !bytes.Equal(gotRaw, []byte(raw)) {
		t.Fatalf("unmodified round-trip mismatch:\ngot:\n%s\n\nwant:\n%s", string(gotRaw), raw)
	}

	// Inspect first paragraph's MarkLink metadata.
	children := parsed.Snapshot.Root().Slot(0).Children()
	p0 := children[0]
	type linkInfo struct {
		text, target, title, ref, style string
	}
	var links []linkInfo
	p0.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks == nil {
			return true
		}
		if lm, ok := it.Marks.Get(profile.MarkLink); ok {
			links = append(links, linkInfo{
				text:   it.Text,
				target: profile.LinkTarget(lm),
				title:  profile.LinkTitle(lm),
				ref:    profile.LinkRef(lm),
				style:  profile.LinkStyle(lm),
			})
		}
		return true
	})
	want := []linkInfo{
		{text: "Go Docs", target: "https://go.dev/doc", title: "Go Documentation", ref: "Go   Doc", style: profile.LinkStyleFull},
		{text: "Collapsed", target: "https://example.com/my path", title: "Collapsed Title", ref: "collapsed", style: profile.LinkStyleCollapsed},
		{text: "Shortcut", target: "https://shortcut.example.com", title: "Paren Title", ref: "shortcut", style: profile.LinkStyleShortcut},
		{text: "https://pkg.go.dev", target: "https://pkg.go.dev", title: "", ref: "", style: profile.LinkStyleAuto},
		{text: "Inline", target: "https://example.com", title: "Ex", ref: "", style: profile.LinkStyleInline},
	}
	if len(links) != len(want) {
		t.Fatalf("got %d links (%+v), want %d", len(links), links, len(want))
	}
	for i := range want {
		if links[i] != want[i] {
			t.Errorf("link[%d] = %+v, want %+v", i, links[i], want[i])
		}
	}

	// Verify callout and disclosure resolved refdefs too.
	var foundCalloutLink, foundDisclosureLink, foundRefDefBlock bool
	for _, ch := range children {
		switch ch.Kind() {
		case profile.KindCallout:
			for _, sub := range ch.Slot(0).Children() {
				sub.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
					if it.Marks != nil {
						if lm, ok := it.Marks.Get(profile.MarkLink); ok && profile.LinkTarget(lm) == "https://go.dev/doc" && profile.LinkStyle(lm) == profile.LinkStyleFull {
							foundCalloutLink = true
						}
					}
					return true
				})
			}
		case profile.KindDisclosure:
			for _, sub := range ch.Slot(0).Children() {
				sub.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
					if it.Marks != nil {
						if lm, ok := it.Marks.Get(profile.MarkLink); ok && profile.LinkTarget(lm) == "https://multi.example.com" && profile.LinkTitle(lm) == "Title on next line" {
							foundDisclosureLink = true
						}
					}
					return true
				})
			}
		case profile.KindRawBlock:
			if profile.RawBlockKindOf(ch) == "refdef" {
				foundRefDefBlock = true
			}
		}
	}
	if !foundCalloutLink || !foundDisclosureLink || !foundRefDefBlock {
		t.Fatalf("calloutLink=%v disclosureLink=%v refDefBlock=%v", foundCalloutLink, foundDisclosureLink, foundRefDefBlock)
	}

	// Edit the first paragraph (forcing re-serialization) and verify every link
	// serializes back in its original style!
	tx := parsed.Snapshot.Begin(doc.Origin{Class: doc.OriginTyping})
	if err := tx.Apply(doc.EditText{
		At:    doc.SlotRef{Node: p0.ID(), Slot: 0},
		From:  0,
		To:    3,
		Items: []doc.Item{doc.TextItem("Read", nil)},
	}); err != nil {
		t.Fatal(err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	reserialized, err := SerializeRoundTrip(edited, parsed.SourceMap, Options{})
	if err != nil {
		t.Fatal(err)
	}
	wantEditedLine := `Read [Go Docs][Go   Doc], [Collapsed][], [Shortcut], <https://pkg.go.dev>, and [Inline](https://example.com "Ex").`
	if !strings.HasPrefix(string(reserialized), wantEditedLine+"\n") {
		t.Fatalf("edited serialization:\n%s\n\nwant prefix:\n%s", string(reserialized), wantEditedLine)
	}
}

func TestUpdateRefDef(t *testing.T) {
	raw := "[Go Doc]: https://go.dev/doc \"Old Title\"\r\n[Multi]: https://multi.example.com\r\n  \"Next line title\"\r\n[Angle]: <https://example.com/a b>\r\n"

	// Case-folded & collapsed whitespace match, preserving CRLF and title.
	got, ok := UpdateRefDef(raw, "  go   doc ", "https://pkg.go.dev")
	if !ok {
		t.Fatal("expected UpdateRefDef to match 'go doc'")
	}
	want1 := "[Go Doc]: https://pkg.go.dev \"Old Title\"\r\n[Multi]: https://multi.example.com\r\n  \"Next line title\"\r\n[Angle]: <https://example.com/a b>\r\n"
	if got != want1 {
		t.Fatalf("got:\n%q\nwant:\n%q", got, want1)
	}

	// Target with spaces and '>' wraps in <...> and escapes '>'.
	got2, ok := UpdateRefDef(raw, "multi", "https://example.com/a > b")
	if !ok {
		t.Fatal("expected UpdateRefDef to match 'multi'")
	}
	want2 := "[Go Doc]: https://go.dev/doc \"Old Title\"\r\n[Multi]: <https://example.com/a \\> b>\r\n  \"Next line title\"\r\n[Angle]: <https://example.com/a b>\r\n"
	if got2 != want2 {
		t.Fatalf("got:\n%q\nwant:\n%q", got2, want2)
	}

	// Missing label returns original and false.
	if same, ok := UpdateRefDef(raw, "missing", "https://x.com"); ok || same != raw {
		t.Fatalf("expected missing refdef to return false, got ok=%v", ok)
	}
}

func TestWriteMarkdownLinkEscapingAndStyles(t *testing.T) {
	marks := doc.NewInterner()

	// 1. Brackets in prose label escaped, brackets inside inline code preserved.
	codeLink := marks.Intern([]doc.Mark{
		{Kind: profile.CodeMark},
		profile.LinkMark("https://go.dev", ""),
	})
	proseLink := marks.Intern([]doc.Mark{
		profile.LinkMark("https://go.dev", ""),
	})
	p := profile.NewParagraph(
		doc.TextItem("arr[0] ", proseLink),
		doc.TextItem("a[1]", codeLink),
	)
	w := writer{}
	if got, want := w.formatNode(p, 0), `[arr\[0\] `+"`a[1]`"+`](https://go.dev)`; got != want {
		t.Fatalf("bracket escaping got %q, want %q", got, want)
	}

	// 2. Destination containing '>' wrapped in <...> with '>' escaped.
	gtLink := marks.Intern([]doc.Mark{
		profile.LinkMark("https://example.com/a>b", ""),
	})
	p2 := profile.NewParagraph(doc.TextItem("cmp", gtLink))
	if got, want := w.formatNode(p2, 0), `[cmp](<https://example.com/a\>b>)`; got != want {
		t.Fatalf("dest escaping got %q, want %q", got, want)
	}

	// 3. Title with backslash and quotes escapes '\' before '"'.
	titleLink := marks.Intern([]doc.Mark{
		profile.LinkMark("https://example.com", `say "hi" \`),
	})
	p3 := profile.NewParagraph(doc.TextItem("quote", titleLink))
	if got, want := w.formatNode(p3, 0), `[quote](https://example.com "say \"hi\" \\")`; got != want {
		t.Fatalf("title escaping got %q, want %q", got, want)
	}

	// Re-parse the escaped link to verify CommonMark round-trip fidelity!
	reparsed, err := ParseDocument([]byte(w.formatNode(p3, 0) + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	var gotTitle string
	reparsed.Snapshot.Root().Slot(0).Children()[0].Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				gotTitle = profile.LinkTitle(lm)
			}
		}
		return true
	})
	if gotTitle != `say "hi" \` {
		t.Fatalf("re-parsed title = %q, want %q", gotTitle, `say "hi" \`)
	}
}

func TestUpdateRefDefSkipsCodeFencesAndIndentedCodeBlocks(t *testing.T) {
	raw := strings.Join([]string{
		"```markdown",
		"[id]: https://in-backtick-fence.example",
		"```",
		"",
		"~~~markdown",
		"[id]: https://in-tilde-fence.example",
		"~~~",
		"",
		"    [id]: https://in-four-space-code.example",
		"",
		"\t[id]: https://in-tab-code.example",
		"",
		"Paragraph line that continues",
		"[id]: https://in-paragraph-continuation.example",
		"",
		"[id]: https://real.example \"Active\"",
		"",
		"[id]: https://shadowed-second.example",
		"",
	}, "\n")

	got, ok := UpdateRefDef(raw, "id", "https://updated.example")
	if !ok {
		t.Fatal("expected UpdateRefDef to update active refdef")
	}
	if !strings.Contains(got, "[id]: https://in-backtick-fence.example") {
		t.Fatalf("backtick fence was modified:\n%s", got)
	}
	if !strings.Contains(got, "[id]: https://in-tilde-fence.example") {
		t.Fatalf("tilde fence was modified:\n%s", got)
	}
	if !strings.Contains(got, "    [id]: https://in-four-space-code.example") {
		t.Fatalf("4-space indented code was modified:\n%s", got)
	}
	if !strings.Contains(got, "\t[id]: https://in-tab-code.example") {
		t.Fatalf("tab-indented code was modified:\n%s", got)
	}
	if !strings.Contains(got, "[id]: https://in-paragraph-continuation.example") {
		t.Fatalf("paragraph continuation was modified:\n%s", got)
	}
	if !strings.Contains(got, `[id]: https://updated.example "Active"`) {
		t.Fatalf("active refdef was not updated:\n%s", got)
	}
	if !strings.Contains(got, "[id]: https://shadowed-second.example") {
		t.Fatalf("shadowed second refdef should remain untouched:\n%s", got)
	}

	// Only-in-fence refdef must return ok=false and never touch the fence.
	onlyFence := "````\n```\n[ghost]: https://fake.example\n```\n````\n"
	if same, ok := UpdateRefDef(onlyFence, "ghost", "https://evil.example"); ok || same != onlyFence {
		t.Fatalf("expected UpdateRefDef to refuse editing inside 4-backtick fence: ok=%v got=%q", ok, same)
	}
}

func TestEditedCollapsedAndShortcutLinksPromoteToFullRefStyle(t *testing.T) {
	raw := strings.Join([]string{
		"Visit [Collapsed][] and [Shortcut] today.",
		"",
		"[collapsed]: https://collapsed.example",
		"[shortcut]: https://shortcut.example",
		"",
	}, "\n")

	parsed, err := ParseDocument([]byte(raw))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	p0 := parsed.Snapshot.Root().Slot(0).Children()[0]
	var collapsedMark, shortcutMark *doc.MarkSet
	p0.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Text == "Collapsed" {
			collapsedMark = it.Marks
		}
		if it.Text == "Shortcut" {
			shortcutMark = it.Marks
		}
		return true
	})
	if collapsedMark == nil || shortcutMark == nil {
		t.Fatalf("missing link marks: collapsed=%v shortcut=%v", collapsedMark, shortcutMark)
	}

	// Simulate user editing the visible labels of both links while keeping their MarkLink marks.
	editedPara := profile.NewParagraph(
		doc.TextItem("Visit ", nil),
		doc.TextItem("Renamed Collapsed", collapsedMark),
		doc.TextItem(" and ", nil),
		doc.TextItem("Renamed Shortcut", shortcutMark),
		doc.TextItem(" today.", nil),
	)
	w := writer{}
	got := w.formatNode(editedPara, 0)
	want := "Visit [Renamed Collapsed][collapsed] and [Renamed Shortcut][shortcut] today."
	if got != want {
		t.Fatalf("edited collapsed/shortcut serialization = %q, want %q", got, want)
	}

	// Re-parse the serialized paragraph with the original refdefs and verify both links still resolve!
	reRaw := got + "\n\n[collapsed]: https://collapsed.example\n[shortcut]: https://shortcut.example\n"
	reparsed, err := ParseDocument([]byte(reRaw))
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	targets := map[string]string{}
	reparsed.Snapshot.Root().Slot(0).Children()[0].Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				targets[it.Text] = profile.LinkTarget(lm)
			}
		}
		return true
	})
	if targets["Renamed Collapsed"] != "https://collapsed.example" || targets["Renamed Shortcut"] != "https://shortcut.example" {
		t.Fatalf("re-parsed links did not survive label edit: %+v", targets)
	}
}

func TestContainerRefDefsResolveDocumentWide(t *testing.T) {
	raw := strings.Join([]string{
		"Forward refs: [bq-link], [nested-bq], [list-link], and [not-a-def].",
		"",
		"> [bq-link]: https://blockquote.example \"BQ Title\"",
		">",
		"> > [nested-bq]: https://nested.example",
		">",
		"> ```",
		"> [not-a-def]: https://inside-bq-fence.example",
		"> ```",
		"",
		"- list item",
		"",
		"  [list-link]: https://list.example",
		"",
	}, "\n")

	parsed, err := ParseDocument([]byte(raw))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	p0 := parsed.Snapshot.Root().Slot(0).Children()[0]
	resolved := map[string]string{}
	p0.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				resolved[it.Text] = profile.LinkTarget(lm)
			}
		}
		return true
	})
	if resolved["bq-link"] != "https://blockquote.example" {
		t.Fatalf("bq-link target = %q, want https://blockquote.example", resolved["bq-link"])
	}
	if resolved["nested-bq"] != "https://nested.example" {
		t.Fatalf("nested-bq target = %q, want https://nested.example", resolved["nested-bq"])
	}
	if resolved["list-link"] != "https://list.example" {
		t.Fatalf("list-link target = %q, want https://list.example", resolved["list-link"])
	}
	if _, bad := resolved["not-a-def"]; bad {
		t.Fatalf("fenced def inside blockquote should NOT resolve, got %q", resolved["not-a-def"])
	}

	// UpdateRefDef should also cleanly rewrite refdefs inside a blockquote.
	updated, ok := UpdateRefDef(raw, "bq-link", "https://updated-bq.example")
	if !ok {
		t.Fatal("expected UpdateRefDef to update blockquoted refdef")
	}
	if !strings.Contains(updated, `> [bq-link]: https://updated-bq.example "BQ Title"`) {
		t.Fatalf("unexpected blockquoted UpdateRefDef result:\n%s", updated)
	}
}

func TestBackslashEscapedLinkDestinationRoundTrip(t *testing.T) {
	raw := `See [Appendix](Appendix\(Draft\).md) and [Star](foo\\*bar.md).` + "\n"
	parsed, err := ParseDocument([]byte(raw))
	if err != nil {
		t.Fatalf("ParseDocument: %v", err)
	}
	p0 := parsed.Snapshot.Root().Slot(0).Children()[0]
	targets := map[string]string{}
	p0.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				targets[it.Text] = profile.LinkTarget(lm)
			}
		}
		return true
	})
	if targets["Appendix"] != "Appendix(Draft).md" {
		t.Fatalf("Appendix target = %q, want %q", targets["Appendix"], "Appendix(Draft).md")
	}
	if targets["Star"] != `foo\*bar.md` {
		t.Fatalf("Star target = %q, want %q", targets["Star"], `foo\*bar.md`)
	}

	// Force re-serialization via writer and re-parse to verify lossless destination round-trip!
	w := writer{}
	ser := w.formatNode(p0, 0)
	wantSer := `See [Appendix](<Appendix(Draft).md>) and [Star](<foo\\*bar.md>).`
	if ser != wantSer {
		t.Fatalf("serialized = %q, want %q", ser, wantSer)
	}
	reparsed, err := ParseDocument([]byte(ser + "\n"))
	if err != nil {
		t.Fatalf("re-parse: %v", err)
	}
	reTargets := map[string]string{}
	reparsed.Snapshot.Root().Slot(0).Children()[0].Slot(0).Content().Each(func(_ int, it doc.Item) bool {
		if it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				reTargets[it.Text] = profile.LinkTarget(lm)
			}
		}
		return true
	})
	if reTargets["Appendix"] != "Appendix(Draft).md" || reTargets["Star"] != `foo\*bar.md` {
		t.Fatalf("re-parsed targets mismatch: %+v", reTargets)
	}
}
