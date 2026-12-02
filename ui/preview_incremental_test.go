// spec: FEAT-001 / EV-MYGO-304. Reused preview blocks keep fresh markup, source lines and code-copy targets.
package ui

import (
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/markdown/parser"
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
		if i == 3 && (result.blocks != nil || result.fenceHits != 1) {
			t.Fatal("a disclosure must ship a complete body without re-highlighting unchanged code")
		}
	}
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
