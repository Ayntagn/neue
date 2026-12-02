// spec: FEAT-001 / EV-MYGO-344. Obsidian task markers render in Markdown reading views.
package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestMarkdownPreviewTaskStatusMarkers(t *testing.T) {
	const source = "- [ ] OPEN_CHECK\n- [x] DONE_CHECK\n- [X] UPPER_CHECK\n" +
		"- [-] DASH_CHECK\n- [?] QUESTION_CHECK\n- [/] SLASH_CHECK\n- [a] LETTER_CHECK\n" +
		"- [中] CJK_CHECK\n- [✓] TICK_CHECK\n- []] BRACKET_CHECK\n- [😀] EMOJI_CHECK\n"
	body, _ := renderPreview(parser.New(livePreviewExtensions), source, "Task markers")
	for _, label := range []string{"DONE_CHECK", "UPPER_CHECK", "DASH_CHECK", "QUESTION_CHECK", "SLASH_CHECK", "LETTER_CHECK", "CJK_CHECK", "TICK_CHECK", "BRACKET_CHECK"} {
		const checked = `<input type="checkbox" checked disabled aria-label="Complete"> `
		if !strings.Contains(body, checked+label+"</li>") {
			t.Errorf("expected a completed checkbox for %s", label)
		}
	}
	for _, want := range []string{`<input type="checkbox" disabled aria-label="Incomplete"> OPEN_CHECK</li>`, `<li>[😀] EMOJI_CHECK</li>`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing task boundary %q in %s", want, body)
		}
	}
	standard, _ := renderPreview(parser.New(webPreviewExtensions), source, "Task markers")
	if !strings.Contains(standard, `<li>[中] CJK_CHECK</li>`) || strings.Count(standard, `type="checkbox"`) != 3 {
		t.Fatal("the shared editor/export extensions picked up the reading-only syntax")
	}
}
