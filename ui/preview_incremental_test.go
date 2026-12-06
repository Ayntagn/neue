// spec: FEAT-001 / EV-MYGO-304. Reused preview blocks keep fresh markup, source lines and code-copy targets.
package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unsafe"

	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func TestLivePreviewReusesIndependentTableWithCurrentRowAnchors(t *testing.T) {
	const table = "| Formula | Label |\n| --- | :---: |\n| $x^2$ | **静态** 🙂 |\n| $y$ | Blank |\n"
	const linked = "| Reference |\n| --- |\n| [label][ref] |\n\n[ref]: https://example.invalid/"
	filler := "```\n" + strings.Repeat("some text\n", longPreviewBytes/len("some text\n")) + "```\n\n"
	doc := parser.New(livePreviewExtensions)
	var cache previewRenderCache
	for i, source := range []string{
		filler + table + "\n" + linked + "first\n",
		"# Inserted above\n\n" + filler + table + "\n" + linked + "second\n",
		"# Inserted above\n\n" + filler + table + "\n^table-anchor\n\n" + linked + "second\n",
	} {
		live := previewMarkup{doc: doc}
		frame := live.renderLive(source, "Table", &cache, false)
		fresh := previewMarkup{doc: parser.New(livePreviewExtensions), trackScrollLines: true}
		want, _ := fresh.render(source, "Table", true)
		slices.Sort(fresh.scrollLines)
		if frame.fullHTML() != want || !slices.Equal(frame.scrollLines, slices.Compact(fresh.scrollLines)) || !frame.math {
			t.Fatalf("revision %d lost rendered content, row anchors or math", i+1)
		}
		if i == 1 && frame.reused != 1 {
			t.Fatalf("reused %d blocks after shifting the table and changing a reference, want 1", frame.reused)
		}
		if i == 2 && (frame.reused != 0 || !strings.Contains(want, `id="^table-anchor"`)) {
			t.Fatalf("adding a detached anchor left %d reused blocks", frame.reused)
		}
	}
}

func TestLivePreviewBlocksMatchCompleteRender(t *testing.T) {
	const introduction = "# Repeat\n\nStart of the article.\n\n"
	const finish = "# Repeat\n\n[An external link][a]\n\n[a]: https://example.invalid/one\n\n" +
		"> A quoted $x^2$.\n>\n> - A list item.\n\n" +
		"```go\nfunc main() {}\n```\n\n```mermaid\nflowchart LR\n A --> B\n```\n"
	const prose = "正文 $x$、==重点== 与 `VALUE`。\n\n"
	long := introduction + strings.Repeat(prose, longPreviewBytes/len(prose)+1) + finish
	doc := parser.New(webPreviewExtensions)
	var cache previewRenderCache
	for i, source := range []string{
		long,
		strings.Replace(long, "Start of", "A new paragraph.\n\nStart of", 1),
		strings.Replace(long, "invalid/one", "invalid/two", 1),
		long + "\n<details>\n<summary>Summary</summary>\n\n**Body**\n\n</details>\n",
		long + "\n<details>\n<summary>Summary</summary>\n\n<div>Raw HTML</div>\n\n</details>\n",
	} {
		newMarkup := func(parsed *parser.Document) previewMarkup {
			return previewMarkup{doc: parsed, charts: true, codeTheme: zedCodeTheme,
				codeCopies: &previewCodeCopies{revision: uint64(i + 1)}, liveAPIFences: true}
		}
		live := newMarkup(doc)
		result := live.renderLive(source, "Fixture", &cache, false)
		fresh := newMarkup(parser.New(webPreviewExtensions))
		want, title := fresh.render(source, "Fixture", true)
		if got := result.fullHTML(); got != want || result.title != title || !result.math || !result.mermaid {
			t.Fatalf("revision %d differs from the complete render (HTML %d vs %d bytes, title %q vs %q)", i+1, len(got), len(want), result.title, title)
		}
		if i == 1 && (result.reused == 0 || result.fenceHits != 1) {
			t.Fatalf("line insertion reused %d paragraphs and %d code bodies", result.reused, result.fenceHits)
		}
		if i == 3 && (len(result.blocks) == 0 || !strings.HasPrefix(result.blocks[len(result.blocks)-1].markup(), "<details") || result.fenceHits != 1) {
			t.Fatal("a disclosure should use one patchable node and retain unchanged fence highlighting")
		}
		if i == 4 && (result.blocks != nil || result.fenceHits != 1) {
			t.Fatal("raw HTML in a disclosure should use a complete body with cached fence highlighting")
		}
	}
}

func previewDisclosureFixture() [2]string {
	var source strings.Builder
	source.WriteString("# Preview fixture\n\n")
	for i := range 140 {
		fmt.Fprintf(&source, "<details open>\n<summary>Section %d</summary>\n\n", i)
		if i == 70 {
			source.WriteString("<details>\n<summary>Inner</summary>\n\nA word to change. $x^2$\n\n</details>\n\n")
		}
		source.WriteString(strings.Repeat("混排内容 with **formatted words** and `code`. ", 20))
		source.WriteString("\n\n</details>\n\n")
	}
	original := source.String()
	return [2]string{original, strings.Replace(original, "A word to change.", "A word to revise.", 1)}
}

func TestLiveDetailsPatchMatchesCompleteRender(t *testing.T) {
	sources := previewDisclosureFixture()
	doc := parser.New(livePreviewExtensions)
	var cache previewRenderCache
	var transport previewTransport
	oldMarkup := previewMarkup{doc: doc}
	old := oldMarkup.renderLive(sources[0], "Fixture", &cache, false)
	transport.commit(1, 1, old.blocks)
	markup := previewMarkup{doc: doc}
	current := markup.renderLive(sources[1], "Fixture", &cache, false)
	patch := transport.patch(1, 2, current.blocks)
	fresh := previewMarkup{doc: parser.New(livePreviewExtensions), trackScrollLines: true}
	want, _ := fresh.render(sources[1], "Fixture", true)
	slices.Sort(fresh.scrollLines)
	if patch == nil || patch.Insert != 1 || patch.Delete != 1 || current.reused < 139 {
		t.Fatalf("expected a single disclosure patch and 139 reused groups, got %+v, reused %d", patch, current.reused)
	}
	if current.fullHTML() != want || !current.math || !slices.Equal(current.scrollLines, slices.Compact(fresh.scrollLines)) {
		t.Fatal("grouped render changed markup, math detection or source anchors")
	}
	var patched strings.Builder
	for _, block := range old.blocks[:patch.Start] {
		block.writeMarkup(&patched)
	}
	patched.WriteString(patch.HTML)
	for _, block := range old.blocks[patch.Start+patch.Delete:] {
		block.writeMarkup(&patched)
	}
	if patched.String() != want {
		t.Fatal("the bytewise splice differs from the contiguous render")
	}
	parse := func(body string) []*html.Node {
		t.Helper()
		nodes, err := html.ParseFragment(strings.NewReader(body), &html.Node{Type: html.ElementNode, Data: "main", DataAtom: atom.Main})
		if err != nil {
			t.Fatal(err)
		}
		return nodes
	}
	prior, inserted, expected := parse(old.fullHTML()), parse(patch.HTML), parse(want)
	if len(prior) != patch.Before || len(inserted) != patch.Insert || len(prior) != len(expected) {
		t.Fatalf("DOM child counts got prior %d, inserted %d, final %d", len(prior), len(inserted), len(expected))
	}
	prior[patch.Start] = inserted[0]
	for i, node := range prior {
		var got, want bytes.Buffer
		if err := html.Render(&got, node); err != nil {
			t.Fatal(err)
		}
		if err := html.Render(&want, expected[i]); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got.Bytes(), want.Bytes()) {
			t.Fatalf("patched DOM child %d differs from the full render", i)
		}
	}

	shifted := "\n\n" + sources[1]
	markup = previewMarkup{doc: doc}
	current = markup.renderLive(shifted, "Fixture", &cache, false)
	fresh = previewMarkup{doc: parser.New(livePreviewExtensions), trackScrollLines: true}
	want, _ = fresh.render(shifted, "Fixture", true)
	slices.Sort(fresh.scrollLines)
	if current.fullHTML() != want || !slices.Equal(current.scrollLines, slices.Compact(fresh.scrollLines)) {
		t.Fatal("shifting cached disclosures changed markup or source anchors")
	}
}

func BenchmarkPreviewDisclosurePatch(b *testing.B) {
	sources := previewDisclosureFixture()
	doc := parser.New(livePreviewExtensions)
	var cache previewRenderCache
	var transport previewTransport
	first := previewMarkup{doc: doc}
	render := first.renderLive(sources[0], "Fixture", &cache, false)
	transport.commit(1, 1, render.blocks)
	revision, size := uint64(2), 0
	b.ReportAllocs()
	for b.Loop() {
		markup := previewMarkup{doc: doc}
		render = markup.renderLive(sources[(revision-1)%2], "Fixture", &cache, false)
		frame := previewFrame{Document: 1, Revision: revision, Title: render.title}
		if frame.Patch = transport.patch(1, revision, render.blocks); frame.Patch == nil {
			frame.HTML = render.fullHTML()
		}
		transport.commit(1, revision, render.blocks)
		wire, err := json.Marshal(frame)
		if err != nil {
			b.Fatal(err)
		}
		size = len(wire)
		revision++
	}
	b.ReportMetric(float64(size), "frame-B")
}

// An edit outside a highlighted fence should not replace that fence when its
// rendered size crosses a threshold that the Markdown input did not cross.
func TestLivePreviewPatchesAroundHighlightedCode(t *testing.T) {
	for _, count := range []int{440, 3800} {
		const line = "func measure(value int) int { return value + 42 } // preserve syntax\n"
		code := strings.Repeat(line, count)
		fence := "```go\n" + code + "```\n"
		doc := parser.New(livePreviewExtensions)
		var cache previewRenderCache
		var transport previewTransport
		const changed = "Opening updated.\n\nNew paragraph.\n\n"
		const newCode = "func another() {}\n"
		for i, prefix := range []string{"Opening.\n\n", changed, changed + "```go\n" + newCode + "```\n\n"} {
			revision := uint64(i + 1)
			copies := previewCodeCopies{revision: revision}
			markup := previewMarkup{doc: doc, codeTheme: zedCodeTheme, codeCopies: &copies}
			frame := markup.renderLive(prefix+fence, "Code", &cache, false)
			freshCopies := previewCodeCopies{revision: revision}
			fresh := previewMarkup{doc: parser.New(livePreviewExtensions), codeTheme: zedCodeTheme, codeCopies: &freshCopies}
			full, _ := fresh.render(prefix+fence, "Code", true)
			if frame.fullHTML() != full || !slices.Equal(copies.blocks, freshCopies.blocks) {
				t.Fatalf("full frame %d lost a current code anchor, HTML, or clipboard address", revision)
			}
			if i == 1 {
				patch := transport.patch(1, revision, frame.blocks)
				if patch == nil || patch.Delete != 1 || patch.Insert != 2 ||
					strings.Contains(patch.HTML, "<pre") || frame.fenceHits != 1 ||
					!slices.Equal(patch.Shifts, []previewLineShift{{Start: 1, Count: 1, Delta: 2}}) {
					t.Fatalf("editing above %d code lines did not retain the fence, copies or source alignment", count)
				}
				if len(copies.blocks) != 1 || copies.blocks[0] != code {
					t.Fatal("the retained fence must still copy its full source")
				}
			}
			if i == 2 {
				patch := transport.patch(1, revision, frame.blocks)
				if patch == nil || patch.Delete != 0 || patch.Insert != 1 || patch.Copies != 2 ||
					!strings.Contains(patch.HTML, "another</span>") || !slices.Equal(copies.blocks, []string{newCode, code}) {
					t.Fatalf("inserting code above %d lines lost the new fence or renumbered copies", count)
				}
			}
			transport.commit(1, revision, frame.blocks)
		}
	}
}

func TestPreviewCacheDetachesKeysAndCachesMathBlocks(t *testing.T) {
	pad := strings.Repeat("Paragraph text for preview cache detachment test.\n\n", 400)
	source := pad + "$$\n\\int_0^1 x^2 \\, dx = \\frac{1}{3}\n$$\n\n---\n\n```go\nfunc main() {}\n```\n"
	doc := parser.New(livePreviewExtensions)
	var cache previewRenderCache
	markup := previewMarkup{doc: doc, codeTheme: zedCodeTheme}
	first := markup.renderLive(source, "Math", &cache, false)
	if !first.math {
		t.Fatal("expected math block to set render.math")
	}
	baseStart := uintptr(unsafe.Pointer(unsafe.StringData(source)))
	baseEnd := baseStart + uintptr(len(source))
	for k := range cache.blocks {
		ptr := uintptr(unsafe.Pointer(unsafe.StringData(k.source)))
		if ptr >= baseStart && ptr < baseEnd {
			t.Fatalf("cached block key pins full document string backing array")
		}
	}
	for k := range cache.fences {
		ptr := uintptr(unsafe.Pointer(unsafe.StringData(k.source)))
		if ptr >= baseStart && ptr < baseEnd {
			t.Fatalf("cached fence key pins full document string backing array")
		}
	}
	updated := "Updated opening line.\n\n" + source
	markup = previewMarkup{doc: doc, codeTheme: zedCodeTheme}
	second := markup.renderLive(updated, "Math", &cache, false)
	if second.reused == 0 || second.fenceHits != 1 {
		t.Fatalf("expected cached math/paragraph/fence reuse, got reused=%d fenceHits=%d", second.reused, second.fenceHits)
	}
}
