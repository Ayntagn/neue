package ui

import (
	"strings"
	"testing"
	"unsafe"

	"cyberwriter/internal/core/mdshortcuts"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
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

func BenchmarkEditorTypingHotpaths122KiB(b *testing.B) {
	const block = "## Section\n```go\nfunc f() int { return 1 }\n```\n中文 prose with math $x^2$ and notes.\n\n"
	text := "---\ntitle: Benchmark\ntags: [perf]\n---\n\n" + strings.Repeat(block, (122*1024)/len(block)) + "中文末尾"
	buf := editor.NewBuffer(text)
	snap := buf.Snapshot()
	end := snap.Len()

	b.Run("MixedSpacingAfterClosedFences", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			got, _ := mixedLanguageInsertion(snap, end, end, "Go")
			if got != " Go" {
				b.Fatalf("got %q", got)
			}
		}
	})

	rules := []mdshortcuts.Rule{
		{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
		{Trigger: "sr", Replacement: `^{2}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
		{Trigger: "mk", Replacement: `$$0$`, Scope: mdshortcuts.Text, Enabled: true, Automatic: true},
		{Trigger: `([A-Za-z])(\d)`, Replacement: `[[0]]_{[[1]]}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true, Regex: true},
	}
	prog, err := mdshortcuts.Compile(rules)
	if err != nil {
		b.Fatal(err)
	}
	lineStart := snap.LineStart(snap.LineOf(end))
	lineBefore := snap.Slice(lineStart, end)

	b.Run("ShortcutMissZeroFlatten", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			_, ok := prog.MatchChunks(mdshortcuts.ChunkInput{
				LineStart:  lineStart,
				Start:      end,
				End:        end,
				LineBefore: lineBefore,
				Typed:      "x",
				Chunks:     snap.Chunks,
			})
			if ok {
				b.Fatal("unexpected match")
			}
		}
	})

	b.Run("UTF16LenZeroAlloc", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if n := snapshotUTF16Len(snap, end); n <= 0 {
				b.Fatalf("invalid len %d", n)
			}
		}
	})
}

func BenchmarkWorkspaceSourceFrame122KiB(b *testing.B) {
	const block = "## Notes\n中文 e\u0301 🙂 Markdown with #31ad70 and $x^2 + y^2$.\n\n"
	text := strings.Repeat(block, (122*1024)/len(block))
	tab := &workspaceTab{mode: sourceMode}
	app := &workspaceWindow{
		workspaceTab: tab,
		tabs:         []*workspaceTab{tab},
		preferences:  &workspacePreferences{LineNumbers: true, ScrollPastEnd: true, UserStylesheetEnabled: true},
	}
	app.setTabDocument(tab, workspace.Document{Path: "notes.md", Text: text})
	view := mygoui.NewTester(app.view, 1280, 800)
	view.Frame()
	view.Frame()
	b.ReportAllocs()
	for b.Loop() {
		view.Frame()
	}
}
