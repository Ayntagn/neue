package ui

import (
	"strings"
	"testing"
	"unsafe"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/editor"
)

func BenchmarkWorkspaceEdit122KiB(b *testing.B) {
	const size = 122 * 1024
	const line = "## Notes\n中文 e\u0301 🙂 Markdown with a #31ad70 color and plain text.\n"
	text := strings.Repeat(line, size/len(line)) + strings.Repeat(" ", size%len(line))
	for _, colors := range []bool{false, true} {
		name := "TextAndMetrics"
		if colors {
			name = "TextMetricsAndColors"
		}
		b.Run(name, func(b *testing.B) {
			tab := &workspaceTab{}
			app := &workspaceWindow{workspaceTab: tab, preferences: &workspacePreferences{}}
			app.setTabDocument(tab, workspace.Document{Path: "notes.md", Text: text})
			theme := &editor.Theme{}
			if colors {
				tab.code.Theme = theme
				tab.applySourceHexColors(sourceMarkdownExpandedHex)
			}
			next := "x"
			pos := strings.Index(text[len(text)/2:], "Markdown") + len(text)/2
			b.ReportAllocs()
			for b.Loop() {
				tab.draft.Edit(editor.Edit{Start: pos, End: pos + 1, Text: next})
				if next == "x" {
					next = "M"
				} else {
					next = "x"
				}
				if len(app.workingText()) != size || tab.metrics.Words == 0 {
					b.Fatal("incorrect draft")
				}
				if colors {
					tab.code.Theme = theme
					tab.applySourceHexColors(sourceMarkdownExpandedHex)
				}
			}
		})
	}
}

func TestWorkspaceCachesFollowDraftSnapshots(t *testing.T) {
	tab := &workspaceTab{}
	app := &workspaceWindow{workspaceTab: tab, preferences: &workspacePreferences{}}
	source := strings.Repeat("中文 e\u0301 🙂 first #abcd\n", 4096)
	app.setTabDocument(tab, workspace.Document{Path: "notes.md", Text: source})
	if unsafe.StringData(tab.text) != unsafe.StringData(source) {
		t.Fatal("LF load allocated a second copy of the source")
	}
	initial := tab.textSnapshot
	tab.code.Theme = &editor.Theme{}
	tab.applySourceHexColors(sourceMarkdownExpandedHex)
	tab.draft.Edit(editor.Edit{Start: 0, Text: "new #fff "})
	s := tab.refreshDraft(false)
	tab.applySourceHexColors(sourceMarkdownExpandedHex)
	if tab.textSnapshot != initial || tab.metrics != workspace.MeasureText("new #fff "+source) {
		t.Fatal("local status or color update flattened the draft or produced stale metrics")
	}
	if text := app.workingText(); text != "new #fff "+source || tab.textSnapshot != s {
		t.Fatal("explicit text request did not refresh the shared cache")
	}
	// Skipping two revisions forces the full color pass. It also populates the
	// text cache used by a subsequent full metrics refresh.
	tab.draft.Edit(editor.Edit{Text: "a"})
	tab.draft.Edit(editor.Edit{Text: "b"})
	tab.applySourceHexColors(sourceMarkdownExpandedHex)
	cached := tab.text
	if tab.textSnapshot != tab.draft.Snapshot() || unsafe.StringData(app.workingText()) != unsafe.StringData(cached) {
		t.Fatal("full color pass and workingText did not share the same string")
	}
	if tab.metrics != workspace.MeasureText(cached) {
		t.Fatal("metrics fallback disagrees with MeasureText")
	}
	app.setTabDocument(tab, workspace.Document{Path: "other.md", Text: "a\r\nb\r\n"})
	if app.workingText() != "a\nb\n" || tab.draft.LineEnding() != "\r\n" || tab.dirty() {
		t.Fatal("opening a CRLF document did not preserve its saved state")
	}
}
