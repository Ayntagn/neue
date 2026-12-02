// spec: FEAT-001 / EV-MYGO-295, EV-TABLE-PASTE-001
package ui

import (
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestSourcePasteMarkdownTableCreatesSeparateBlock(t *testing.T) {
	const original = "前面的正文。"
	const table = "| 对比 | context | trapframe |\n" +
		"| ---- | ------- | --------- |\n" +
		"| 目的 | 内核线程切换 | 保存进入内核前的执行现场 |\n" +
		"| 保存位置 | " + "\x60struct proc\x60" + " 内嵌结构 | 内核栈上的结构 |"
	app, view, _ := snippetsWorkspace(t, "Table.md", original, splitMode)
	app.preferences.AutoIndentParagraphs = true
	app.code.Select(len(original), len(original))
	view.SetClipboard(table)
	view.Key(mygoui.Cmd, mygoui.KeyV)

	want := original + "\n\n" + table
	if got := app.draft.String(); got != want {
		t.Fatalf("paste = %q, want %q", got, want)
	}
	body, _ := renderPreview(parser.New(webPreviewExtensions), want, "Table")
	if !strings.Contains(body, "<table>") || !strings.Contains(body, "<code>struct proc</code>") {
		t.Fatalf("preview did not preserve the table and code cell: %s", body)
	}
	view.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != original {
		t.Fatalf("undo = %q, want %q", got, original)
	}
}

// EV-TABLE-PASTE-001: a table pasted at the end of an existing table
// must keep both tables, including the first table's final delimiter.
func TestSourcePasteMarkdownTableAfterTable(t *testing.T) {
	const original = "| 说明<br> |\n| --- |"
	const table = "| **维度** | **Goroutine** | **OS 线程** |\n" +
		"| :------- | :------------ | :---------- |\n" +
		"| 创建者 | Go 运行时 | 操作系统内核 |"
	app, view, _ := snippetsWorkspace(t, "Table.md", original, splitMode)
	app.code.Select(len(original), len(original))
	view.SetClipboard(table)
	view.Key(mygoui.Cmd, mygoui.KeyV)

	want := original + "\n\n" + table
	if got := app.draft.String(); got != want {
		t.Fatalf("adjacent table paste = %q, want %q", got, want)
	}
	body, _ := renderPreview(parser.New(webPreviewExtensions), want, "Table")
	if strings.Count(body, "<table>") != 2 {
		t.Fatalf("preview did not preserve both tables: %s", body)
	}
	view.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != original {
		t.Fatalf("undo = %q, want %q", got, original)
	}
}
