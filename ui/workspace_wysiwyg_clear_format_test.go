// spec: FEAT-001 / EV-ARCMD-006. Clear Formatting acts on the WYSIWYG selection or typing style.
package ui

import (
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

func TestVisualClearFormattingPreservesMarkdownStructure(t *testing.T) {
	const literal = "`$v^2$` `a[i]` `==label==`"
	const block = "\n\n```go\nfmt.Println(\"raw\")\n```\n"
	const source = "## **标题**\n\n- [x] *完成*\n\n==标记== ~~去掉~~ `代码` [链接](https://example.invalid/) $x^2$ ![图片](image.png) " + literal + block
	const want = "## 标题\n\n- [x] 完成\n\n标记 去掉 代码 链接 $x^2$ ![图片](image.png) " + literal + block
	app, tester, _ := snippetsWorkspace(t, "Formatting.md", source, wysiwygMode)
	app.preferences.ShowFormatToolbar = true
	tester.Frame()
	if !tester.Focused("WYSIWYG editor") {
		t.Fatal("the WYSIWYG editor is unavailable")
	}
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	if err := tester.Click("Clear Formatting"); err != nil {
		t.Fatal(err)
	}
	if got := app.draft.String(); got != want {
		t.Fatalf("clearing the selected formatting wrote %q, want %q", got, want)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != source || app.wys.session.Document.CanUndo() {
		t.Fatalf("one Undo must restore the styles and document: %q", got)
	}
}

func TestVisualClearFormattingAtCaretResetsTyping(t *testing.T) {
	const source = "**Alpha**\n"
	app, tester, _ := snippetsWorkspace(t, "Typing.md", source, wysiwygMode)
	doc := app.wys.session.Document
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	tester.Key(0, mygoui.KeyLeft)
	tester.Key(0, mygoui.KeyRight)
	if doc.Formatting().Bold != richtext.FormatOn {
		t.Fatal("the caret must inherit bold from its text")
	}
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyBackslash)
	if app.draft.String() != source || doc.CanUndo() {
		t.Fatal("resetting typing style must leave the draft and text history intact")
	}
	tester.Type("q")
	text := doc.Text()
	if text.PlainText() != "Aqlpha" || text.AttributesAt(1).Bold() || !text.AttributesAt(0).Bold() || !text.AttributesAt(2).Bold() {
		t.Fatalf("expected only the new character to use plain styling: %q", text.PlainText())
	}
}

func TestVisualClearFormattingCommitsOneTableCellUndo(t *testing.T) {
	const source = "| 名称 | 数量 |\n| --- | ---: |\n| **==甲\\|乙==** [链接](https://example.invalid/) | 1 |\n"
	const want = "| 名称 | 数量 |\n| --- | ---: |\n| 甲\\|乙 链接 | 1 |\n"
	app, tester, _ := snippetsWorkspace(t, "Table.md", source, wysiwygMode)
	app.preferences.ShowFormatToolbar = true
	tester.Frame()
	cell, found := tester.AccessByRole(mygoui.RoleTextField, "Row 1, column 1")
	if !found {
		t.Fatal("the editable table cell is unavailable")
	}
	tester.ClickAt(cell.Bounds.X+16, cell.Bounds.Y+cell.Bounds.H/2)
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	if err := tester.Click("Clear Formatting"); err != nil {
		t.Fatal(err)
	}
	if got := app.draft.String(); got != want {
		t.Fatalf("clearing a cell changed its data or table shape: %q", got)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != source || app.wys.session.Document.CanUndo() {
		t.Fatalf("one Undo must restore the original cell source: %q", got)
	}
}
