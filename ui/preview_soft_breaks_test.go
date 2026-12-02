// spec: FEAT-001 / EV-MYGO-342. Markdown readers can preserve single source line breaks.
package ui

import (
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestMarkdownPreviewSingleLineBreakPreference(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const source = "第一行\n第二行\n\n硬换行一  \n硬换行二\\\n硬换行三\n\n另起一段。\n"
	prefs, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	tab := &workspaceTab{document: workspace.Document{Path: "Line breaks.md"}, draft: editor.NewBuffer(source), previewThemeID: "modern"}
	app := &workspaceWindow{workspaceTab: tab, preferences: &prefs}
	reader := mygoui.NewTester(func(c *mygoui.Context) { app.drawMultiFileMarkdown(c, tab, nil) }, 680, 430)
	settings := mygoui.NewTester(app.generalSettings, 800, 1100)
	expect := func(firstParagraph string) {
		t.Helper()
		reader.Frame()
		for _, paragraph := range []string{firstParagraph, "硬换行一\n硬换行二\n硬换行三", "另起一段。"} {
			if _, ok := reader.AccessByRole(mygoui.RoleText, paragraph); !ok {
				t.Fatalf("reader is missing paragraph %q", paragraph)
			}
		}
		if tab.draft.String() != source || tab.draft.Modified() {
			t.Fatal("changing the preview altered the draft")
		}
	}
	toggle := func() {
		t.Helper()
		settings.Frame()
		if err := settings.Click("Preserve Single Line Breaks"); err != nil {
			t.Fatal(err)
		}
		reloaded, err := loadWorkspacePreferences()
		if err != nil {
			t.Fatal(err)
		}
		*app.preferences = reloaded
	}
	expect("第一行 第二行")
	toggle()
	expect("第一行\n第二行")
	toggle()
	expect("第一行 第二行")
}

func TestLivePreviewSwitchesCachedSingleLineBreaks(t *testing.T) {
	const prose = "Long Markdown preview keeps this paragraph between frame updates.\n\n"
	source := "SOFT_FIRST\nSOFT_SECOND  \nHARD_THIRD\n\n另起一段。\n\n" +
		strings.Repeat(prose, longPreviewBytes/len(prose)+1) + "```go\nvar n = 1\n```\n"
	doc := parser.New(webPreviewExtensions)
	var cache previewRenderCache
	var transport previewTransport
	for i, preserve := range []bool{false, true, false} {
		live := previewMarkup{doc: doc, preserveSoftBreaks: preserve, codeTheme: zedCodeTheme}
		result := live.renderLive(source, "Line breaks", &cache, false)
		fresh := previewMarkup{doc: parser.New(webPreviewExtensions), preserveSoftBreaks: preserve, codeTheme: live.codeTheme}
		expected, _ := fresh.render(source, "Line breaks", true)
		breakMarkup := "\n"
		if preserve {
			breakMarkup = "<br>"
		}
		if result.blocks == nil || result.fullHTML() != expected ||
			!strings.Contains(expected, "SOFT_FIRST"+breakMarkup+"SOFT_SECOND<br>HARD_THIRD</p>") {
			t.Fatalf("preserve=%t rendered stale line breaks", preserve)
		}
		revision := uint64(i + 1)
		if i > 0 {
			patch := transport.patch(1, revision, result.blocks)
			if patch == nil || patch.Start != 0 || patch.Delete != 1 || patch.Insert != 1 ||
				patch.HTML != result.blocks[0].markup() || result.reused == 0 || result.fenceHits != 1 {
				t.Fatalf("preserve=%t patch=%+v, reused=%d, fence hits=%d", preserve, patch, result.reused, result.fenceHits)
			}
		}
		transport.commit(1, revision, result.blocks)
	}
}
