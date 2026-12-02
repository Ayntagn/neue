package ui

import (
	"encoding/csv"
	"strings"

	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo/ui/richtext"
)

// pasteMarkdownTable recognizes a complete Markdown table on the clipboard.
// Keep each row's original spacing and inline Markdown for the saved note.
func pasteMarkdownTable(text string) (string, bool) {
	if !strings.Contains(text, "|") || !strings.Contains(text, "\n") {
		return "", false
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	for len(lines) > 0 && strings.Trim(lines[0], " \t") == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.Trim(lines[len(lines)-1], " \t") == "" {
		lines = lines[:len(lines)-1]
	}
	markdown := strings.Join(lines, "\n")
	if !wysiwyg.SupportsMarkdownTable(markdown) {
		return "", false
	}
	return markdown, true
}

// A copied table can pick up layout padding that the Markdown parser treats
// as code indentation. Accept the repair only for a complete valid table.
func repairPastedMarkdownTable(text string) (string, bool) {
	if !strings.Contains(text, "|") || !strings.Contains(text, "\n") {
		return "", false
	}
	lines := strings.Split(text, "\n")
	changed := false
	for i, line := range lines {
		row := strings.TrimLeft(line, " \t\u00a0")
		if strings.ContainsRune(row, '\u00a0') && strings.Trim(row, " \t\u00a0|:-") == "" {
			row = strings.ReplaceAll(row, "\u00a0", " ")
		}
		changed = changed || row != line
		lines[i] = row
	}
	if !changed {
		return "", false
	}
	return pasteMarkdownTable(strings.Join(lines, "\n"))
}

// Clipboard grids from spreadsheets can arrive as TSV with quoted cells.
// A populated header keeps ordinary indented text from becoming a grid.
func pasteTabularText(text string) (string, bool) {
	if !strings.Contains(text, "\t") || !strings.ContainsAny(text, "\r\n") {
		return "", false
	}
	reader := csv.NewReader(strings.NewReader(strings.TrimPrefix(text, "\ufeff")))
	reader.Comma = '\t'
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 || len(rows[0]) < 2 {
		return "", false
	}
	for _, cell := range rows[0] {
		if strings.TrimSpace(cell) == "" {
			return "", false
		}
	}
	for _, row := range rows {
		for column, cell := range row {
			row[column] = wysiwyg.TableCellMarkdown(richtext.NewText(cell))
		}
	}
	return wysiwyg.PastedTableMarkdown(rows, nil)
}
