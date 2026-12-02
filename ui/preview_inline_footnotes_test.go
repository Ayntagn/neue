// spec: EV-MYGO-338 / EV-MYGO-345. Footnotes share a sequence in reading order.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestInlineFootnotesShareTheNamedSequence(t *testing.T) {
	const text = "说明^[脚注带 **加粗**]。再见[^named]，再次[^named]。\n\n" +
		"[^named]: 命名脚注正文。\n\n" +
		"这里有 \\^[转义] 和 `^[代码]`。"
	body, _ := renderPreview(parser.New(webPreviewExtensions), text, "Note")
	for _, want := range []string{
		`说明<sup class="footnote-ref" id="inline-footnote-ref-1"><a href="#inline-footnote-1">[1]</a></sup>。`,
		`id="numbered-footnote-ref-2"><a href="#numbered-footnote-2">[2]</a></sup>`,
		`id="numbered-footnote-ref-2-1"><a href="#numbered-footnote-2">[2-1]</a></sup>`,
		`<section class="footnotes" data-footnotes><ol><li id="inline-footnote-1">脚注带 <strong>加粗</strong>`,
		`href="#inline-footnote-ref-1"`,
		`<li id="numbered-footnote-2"><p>命名脚注正文。 <a`,
		`href="#numbered-footnote-ref-2"`,
		`href="#numbered-footnote-ref-2-1"`,
		`^[转义] 和 <code>^[代码]</code>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
	if strings.Index(body, `<section class="footnotes"`) <= strings.Index(body, "^[转义]") {
		t.Fatalf("note section did not follow the visible body: %s", body)
	}
}

func TestNamedFootnotesFollowFirstReferenceOrder(t *testing.T) {
	const text = "找不到[^missing]。第一次[^alpha]，第二次[^beta]，再引用[^ALPHA]。\n\n" +
		"[^beta]: TEXT_BETA\n\n[^alpha]: TEXT_ALPHA\n"
	body, _ := renderPreview(parser.New(livePreviewExtensions), text, "Named footnotes")
	for _, want := range []string{
		`找不到[^missing]。`,
		`id="numbered-footnote-ref-1"><a href="#numbered-footnote-1">[1]</a></sup>`,
		`id="numbered-footnote-ref-2"><a href="#numbered-footnote-2">[2]</a></sup>`,
		`id="numbered-footnote-ref-1-1"><a href="#numbered-footnote-1">[1-1]</a></sup>`,
		`<li id="numbered-footnote-1"><p>TEXT_ALPHA <a`,
		`<li id="numbered-footnote-2"><p>TEXT_BETA <a`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in %s", want, body)
		}
	}
	if strings.Index(body, "TEXT_ALPHA") >= strings.Index(body, "TEXT_BETA") {
		t.Fatalf("definitions follow source order, want first-reference order: %s", body)
	}
	doc := exportDocument{source: text, name: "Named footnotes", kind: documentMarkdown, theme: "modern"}
	shared, err := renderSharedHTML(doc, false)
	if err != nil {
		t.Fatal(err)
	}
	_, printable := renderPDFHTML(doc)
	for _, output := range []string{shared, printable} {
		if !strings.Contains(output, `href="#footnote-ALPHA">[alpha]</a>`) || strings.Index(output, "TEXT_BETA") >= strings.Index(output, "TEXT_ALPHA") {
			t.Fatal("standalone export changed its named footnote labels or definition order")
		}
	}
}

func TestNamedFootnoteCrossReferencesLinkBackWithoutRepeatingDefinitions(t *testing.T) {
	const text = "Text[^first] then repeated[^first].\n\n" +
		"[^unused]: UNUSED_DEFINITION\n\n[^second]: SECOND_BODY to first[^first].\n\n" +
		"[^first]: FIRST_BODY to second[^second].\n"
	body, _ := renderPreview(parser.New(livePreviewExtensions), text, "Footnotes")
	if strings.Count(body, "FIRST_BODY") != 1 || strings.Count(body, "SECOND_BODY") != 1 || strings.Contains(body, "UNUSED_DEFINITION") {
		t.Fatalf("cyclic or unused definitions rendered incorrectly: %s", body)
	}
	for _, reference := range []string{"1", "1-1", "1-2", "2"} {
		id := "numbered-footnote-ref-" + reference
		if strings.Count(body, `id="`+id+`"`) != 1 || strings.Count(body, `href="#`+id+`"`) != 1 {
			t.Errorf("reference %s did not have one anchor and one backlink: %s", reference, body)
		}
	}
}

func TestLiveFootnotesKeepEmbedIDsAndFooter(t *testing.T) {
	const padding = "An ordinary paragraph.\n\n"
	long := "# Host\n\n说明^[宿主 $x$] 和[^named]。\n\n![[Target#Section]]\n\n![[Target#Section]]\n\n" +
		strings.Repeat(padding, longPreviewBytes/len(padding)) + "[^named]: 原脚注。\n"
	root := t.TempDir()
	for name, text := range map[string]string{
		"Host.md": long, "Target.md": "# Section\n\n嵌入^[局部脚注]，引用[^named]。再次[^named]。\n\n# End\n\n[^named]: 嵌入脚注。",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	entries, err := vault.Entries()
	if err != nil {
		t.Fatal(err)
	}
	index, err := vaultindex.Build(vault, entries)
	if err != nil {
		t.Fatal(err)
	}
	origin := previewResourceOrigin{vault: vault, index: index, note: "Host.md"}
	doc := parser.New(webPreviewExtensions)
	var cache previewRenderCache
	var transport previewTransport
	inserted := "先说明^[新增脚注]。\n\n" + long
	updated := strings.Replace(inserted, "原脚注", "新脚注", 1)
	for step, source := range []string{long, inserted, updated} {
		live := previewMarkup{doc: doc, resources: origin.resources(), relative: origin.note}
		result := live.renderLive(source, "Host", &cache, false)
		if len(result.blocks) == 0 || !strings.HasPrefix(result.blocks[len(result.blocks)-1].html, `<section class="footnotes"`) {
			t.Fatal("footnotes did not ship as the last incremental block")
		}
		fresh := previewMarkup{doc: parser.New(webPreviewExtensions), resources: origin.resources(), relative: origin.note}
		want, _ := fresh.render(source, "Host", true)
		if got := result.fullHTML(); got != want || !result.math || result.reused == 0 {
			t.Fatalf("incremental notes differ from full preview or lost caching and math")
		}
		rootID := "numbered-footnote-2"
		if step > 0 {
			rootID = "numbered-footnote-3"
		}
		for id, links := range map[string]int{
			"inline-footnote-1": 1, "inline-footnote-e1-1": 1, "inline-footnote-e2-1": 1, rootID: 1,
			"numbered-footnote-e1-2": 2, "numbered-footnote-e2-2": 2,
			"numbered-footnote-ref-e1-2-1": 1, "numbered-footnote-ref-e2-2-1": 1,
		} {
			if strings.Count(want, `id="`+id+`"`) != 1 || strings.Count(want, `href="#`+id+`"`) != links {
				t.Fatalf("footnote target %q was missing or reused", id)
			}
		}
		revision := uint64(step + 1)
		if step == 2 {
			patch := transport.patch(1, revision, result.blocks)
			if patch == nil || patch.Start != len(result.blocks)-1 || patch.Delete != 1 || patch.Insert != 1 || !strings.Contains(patch.HTML, "新脚注") {
				t.Fatalf("editing a definition did not update only its footer: %+v", patch)
			}
		}
		transport.commit(1, revision, result.blocks)
	}
}
