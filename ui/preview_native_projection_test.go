// spec: EV-MYGO-358 / Native preview Markdown copy retains authored Wiki links and highlighter delimiters.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestNativePreviewCopiesOriginalProjection(t *testing.T) {
	const link = "[[课件.pdf#page=22|课件 ASCII 表]]"
	const paragraph = "前缀%%不显示%%正文 ==重点== " + link + " 尾声"
	const source = paragraph + "\n\n<details>\n<summary>练习</summary>\n\n答案\n\n</details>\n"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "课件.pdf"), []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	var state nativeMarkdownProjection
	state.prepare(source, parser.GFM, previewResourceOrigin{vault: vault, note: "习题.md"})
	rendered := state.rendered
	if state.copy == nil || state.disclosure == nil ||
		!strings.Contains(rendered, "正文 <mark>重点</mark> [课件 ASCII 表](") {
		t.Fatalf("the preview did not project the fixture: %q", rendered)
	}
	if _, _, all := state.copy(0, len(rendered)); all != source {
		t.Fatalf("whole document changed: %q", all)
	}

	start := strings.Index(rendered, "正文")
	if _, _, prefix := state.copy(0, start); prefix != "前缀" {
		t.Fatalf("selection ending at a hidden comment included it: %q", prefix)
	}
	end := strings.Index(rendered, "ASCII")
	linkEnd := strings.Index(rendered, " 尾声")
	gotStart, gotEnd, selected := state.copy(start, end)
	if want := "正文 ==重点== " + link; selected != want || gotStart != start || gotEnd != linkEnd {
		t.Fatalf("selection should copy %q at [%d:%d], got %q at [%d:%d]", want, start, linkEnd, selected, gotStart, gotEnd)
	}
}
