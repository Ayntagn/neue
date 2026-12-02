package ui

import (
	"crypto/rand"
	"strconv"
	"strings"

	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

func pastedHTMLTables(source string) (string, bool) {
	if !strings.Contains(strings.ToLower(source), "<table") {
		return "", false
	}
	document, err := html.Parse(strings.NewReader(source))
	if err != nil {
		return "", false
	}
	var tables []*html.Node
	for node := range document.Descendants() {
		if node.Type == html.ElementNode && node.DataAtom == atom.Table {
			tables = append(tables, node)
		}
	}
	if len(tables) == 0 {
		return "", false
	}
	// Let the usual rich-text converter handle the rest of the document.
	// Restore a table only where its marker survives as a whole paragraph.
	prefix := "ClipboardTable" + rand.Text() + "Row"
	replacements := make(map[string]string, len(tables))
	for i, table := range tables {
		markdown, ok := pastedHTMLTable(table)
		if !ok {
			return "", false
		}
		key := prefix + strconv.Itoa(i)
		replacements[key] = markdown
		marker := &html.Node{Type: html.ElementNode, DataAtom: atom.P, Data: "p"}
		marker.AppendChild(&html.Node{Type: html.TextNode, Data: key})
		table.Parent.InsertBefore(marker, table)
		table.Parent.RemoveChild(table)
	}
	var fragment strings.Builder
	if err := html.Render(&fragment, document); err != nil {
		return "", false
	}
	paragraphs := strings.Split(richtext.ParseHTML(fragment.String()).Markdown(), "\n\n")
	for i, paragraph := range paragraphs {
		if table, ok := replacements[paragraph]; ok {
			paragraphs[i] = table
			delete(replacements, paragraph)
		}
	}
	if len(replacements) != 0 {
		return "", false
	}
	return strings.Join(paragraphs, "\n\n"), true
}

func pastedHTMLTable(table *html.Node) (string, bool) {
	var rows [][]string
	var align []parser.Align
	for node := range table.Descendants() {
		switch node.DataAtom {
		case atom.Table:
			return "", false
		case atom.Tr:
			var row []string
			for cell := range node.ChildNodes() {
				if cell.DataAtom != atom.Th && cell.DataAtom != atom.Td {
					continue
				}
				value, alignment, ok := pastedHTMLCell(cell)
				if !ok {
					return "", false
				}
				col := len(row)
				if len(rows) == 0 {
					align = append(align, alignment)
				} else if col < len(align) && align[col] == parser.AlignNone {
					align[col] = alignment
				}
				row = append(row, value)
			}
			rows = append(rows, row)
		}
	}
	markdown, ok := wysiwyg.PastedTableMarkdown(rows, align)
	if !ok {
		return "", false
	}
	for node := range table.ChildNodes() {
		if node.DataAtom == atom.Caption {
			caption, ok := pastedHTMLContents(node)
			if !ok {
				return "", false
			}
			if text := strings.TrimSpace(caption.Markdown()); text != "" {
				markdown = text + "\n\n" + markdown
			}
		}
	}
	return markdown, true
}

func pastedHTMLCell(cell *html.Node) (string, parser.Align, bool) {
	var align, style string
	for _, attribute := range cell.Attr {
		switch attribute.Key {
		case "align":
			align = attribute.Val
		case "style":
			style = attribute.Val
		case "colspan", "rowspan":
			if strings.TrimSpace(attribute.Val) != "1" {
				return "", parser.AlignNone, false
			}
		}
	}
	for declaration := range strings.SplitSeq(style, ";") {
		name, value, _ := strings.Cut(declaration, ":")
		if strings.EqualFold(strings.TrimSpace(name), "text-align") {
			align, _, _ = strings.Cut(value, "!")
		}
	}
	alignment := parser.AlignNone
	switch strings.ToLower(strings.TrimSpace(align)) {
	case "left", "start":
		alignment = parser.AlignLeft
	case "center":
		alignment = parser.AlignCenter
	case "right", "end":
		alignment = parser.AlignRight
	}
	text, ok := pastedHTMLContents(cell)
	if !ok {
		return "", parser.AlignNone, false
	}
	if text.Len() == 0 {
		return "", alignment, true
	}
	return wysiwyg.TableCellMarkdown(text), alignment, true
}

func pastedHTMLContents(node *html.Node) (richtext.Text, bool) {
	// A span retains inline cell styling. Standalone td, th and caption
	// tags would be discarded by the HTML parser outside a table.
	span := *node
	span.Data, span.DataAtom = "span", atom.Span
	var inner strings.Builder
	if err := html.Render(&inner, &span); err != nil {
		return richtext.Text{}, false
	}
	return richtext.ParseHTML(inner.String()), true
}
