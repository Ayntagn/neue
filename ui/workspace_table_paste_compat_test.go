// spec: FEAT-001 / EV-TABLE-PASTE-001. External clipboard tables keep their grid.
package ui

import (
	"html"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const goroutineClipboardTable = "| **维度** | **Goroutine**        | **OS 线程**             |\n" +
	"| :----- | :------------------- | :-------------------- |\n" +
	"| 创建者    | Go 运行时               | 操作系统内核                |\n" +
	"| 调度     | Go 调度器（用户态）          | OS 调度器（内核态）           |\n" +
	"| 栈大小    | 2KB 初始，动态增长          | 固定 1-8MB              |\n" +
	"| 切换开销   | \\~100ns（保存/恢复少量寄存器）  | \\~1-10μs（陷入内核、TLB 刷新） |\n" +
	"| 创建开销   | \\~0.3μs              | \\~10μs（系统调用）          |\n" +
	"| 通信方式   | Channel（首选）、共享内存     | 共享内存 + 锁、信号量          |\n" +
	"| 身份标识   | 无暴露的 goroutine ID    | 有线程 ID                |\n" +
	"| 数量级    | 百万级                  | 千级                    |\n" +
	"| 抢占     | 协作式 + 异步抢占（Go 1.14+） | 时间片抢占                 |"

func TestPasteExternalTableKeepsStructure(t *testing.T) {
	const before = "保留前文。"
	const literal = "| 外部表格：<br> |\n| --- |\n\n" + goroutineClipboardTable
	const rendered = `<p>浏览器前文。</p><table><thead><tr><th><strong>维度</strong></th><th style="text-align:right">Goroutine</th></tr></thead>
		<tbody><tr><td>切换开销</td><td><code>a | b</code><br>~100ns</td></tr></tbody></table><p>浏览器后文。</p>`
	both := func(text, rich string) transfer.Data {
		return transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte(text)), transfer.Bytes(transfer.HTML, []byte(rich))))
	}
	for _, example := range []struct {
		name, snippet string
		source        transfer.Data
		rows, cols    int
		tables        int
	}{
		{"literal with HTML wrapper", literal, both(literal, "<p>"+strings.ReplaceAll(html.EscapeString(literal), "\n", "</p><p>")+"</p>"), 10, 3, 2},
		{"browser grid", "<code>a | b</code><br", both("浏览器前文。\n维度 Goroutine\n切换开销 a | b ~100ns\n浏览器后文。", rendered), 2, 2, 1},
		{"tabular plain text", "a \\| b", transfer.TextData("维度\tGoroutine\r\n切换开销\t\"a | b\"\r\n"), 2, 2, 1},
		{"copied layout padding", "**OS 线程**", transfer.TextData("\u00a0\u00a0\u00a0\u00a0" +
			strings.ReplaceAll(strings.Replace(goroutineClipboardTable, "| :----- |", "|\u00a0:-----\u00a0|", 1), "\n", "\n\u00a0\u00a0\u00a0\u00a0")), 10, 3, 1},
	} {
		for _, mode := range []struct {
			name string
			id   int
		}{{"Split", splitMode}, {"WYSIWYG", wysiwygMode}} {
			t.Run(example.name+"/"+mode.name, func(t *testing.T) {
				app, view, _ := snippetsWorkspace(t, "Paste.md", before, mode.id)
				app.preferences.AutoIndentParagraphs = true
				if mode.id == wysiwygMode {
					end := utf8.RuneCountInString(before)
					app.wys.session.Document.SetSelection(end, end)
				} else {
					app.code.Select(len(before), len(before))
				}
				view.SetClipboardData(example.source)
				view.Key(mygoui.Cmd, mygoui.KeyV)
				draft := app.draft.String()
				body, _ := renderPreview(parser.New(webPreviewExtensions), draft, "Paste")
				if strings.Count(body, "<table>") != example.tables || strings.Count(body, "<th") < example.cols {
					t.Fatalf("preview lost the copied grid: %s", draft)
				}
				evidence := draft
				if example.name == "browser grid" {
					evidence = body
					suffix := "浏览器后文。"
					if mode.id == splitMode {
						suffix = paragraphIndent + suffix
					}
					for _, selector := range []string{"<strong>维度</strong>", `class="right"`, "<p>" + suffix + "</p>"} {
						if !strings.Contains(body, selector) {
							t.Fatalf("preview lost %q: %s", selector, body)
						}
					}
				}
				if !strings.Contains(evidence, example.snippet) {
					t.Fatalf("preview lost clipboard content: %s", evidence)
				}
				if mode.id == wysiwygMode {
					session := app.wys.session
					if session.TableCount() != example.tables {
						t.Fatalf("WYSIWYG projected %d table(s)", session.TableCount())
					}
					rows := session.EditTable(example.tables - 1).Rows()
					if len(rows) != example.rows || len(rows[0]) != example.cols {
						t.Fatalf("WYSIWYG table was not %d by %d: %v", example.rows, example.cols, rows)
					}
				}
				view.Key(mygoui.Cmd, mygoui.KeyZ)
				if got := app.draft.String(); got != before {
					t.Fatalf("one undo left %q", got)
				}
			})
		}
	}
}
