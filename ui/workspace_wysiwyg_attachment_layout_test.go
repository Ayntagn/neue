// spec: EV-MYGO-436 / EV-ARCMD-002 / EV-UI-142
package ui

import (
	"math"
	"strings"
	"testing"

	"cyberwriter/ui/wysiwyg"
)

func TestVisualTablesMeasureBothChangedParagraphs(t *testing.T) {
	const source = "# 双表 🧭\n\n| First | Count |\n| --- | --- |\n| one | 1 |\n\nBetween tables.\n\n" +
		"| Second | Count |\n| --- | --- |\n| two | 2 |\n\nAfter tables.\n"
	app, tester, _ := snippetsWorkspace(t, "Two tables.md", source, wysiwygMode)
	session := app.wys.session
	document := session.Document
	tester.Frame()
	type tableParagraph struct {
		offset       int
		table        *wysiwyg.Table
		beforeHeight float32
	}
	var tables []tableParagraph
	for _, box := range document.VisibleParagraphs() {
		if table, ok := session.TableAt(box.Start); ok {
			bounds, laidOut := document.AttachmentBounds(box.Start)
			if !laidOut {
				t.Fatalf("table at rune %d has no attachment bounds", box.Start)
			}
			tables = append(tables, tableParagraph{box.Start, table, bounds.H})
		}
	}
	if len(tables) != 2 {
		t.Fatalf("fixture laid out %d tables", len(tables))
	}
	wide := strings.TrimSpace(strings.Repeat("a longer value with many words ", 8))
	for _, entry := range tables {
		if _, err := session.ChangeTableCell(entry.offset, entry.table, 1, 0, wide); err != nil {
			t.Fatal(err)
		}
	}
	version := document.Version()
	anchor, caret := document.Selection()
	tester.Frame()
	for _, entry := range tables {
		table, _ := session.TableAt(entry.offset)
		bounds, laidOut := document.AttachmentBounds(entry.offset)
		if !laidOut || bounds.H <= entry.beforeHeight || math.Abs(float64(bounds.H-table.Height())) > .5 {
			t.Errorf("table at rune %d reserved %.1f points but laid out %.1f points (before %.1f)",
				entry.offset, table.Height(), bounds.H, entry.beforeHeight)
		}
	}
	want := strings.Replace(strings.Replace(source, "| one |", "| "+wide+" |", 1), "| two |", "| "+wide+" |", 1)
	if a, z := document.Selection(); document.Version() != version || a != anchor || z != caret || app.draft.String() != want {
		t.Fatal("measuring table heights changed the document version, selection or Markdown")
	}
}
