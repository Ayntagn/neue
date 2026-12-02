package wysiwyg

import (
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

type typedTableHeader struct {
	start, end int
	markdown   string
	region     tableRegion
}

func (s *Session) typedTableHeader() (typedTableHeader, bool) {
	if s.Document == nil || !s.Current(s.draft) {
		return typedTableHeader{}, false
	}
	anchor, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	if anchor != caret || caret != end || start == end || text.RuneAt(start) != '|' {
		return typedTableHeader{}, false
	}
	style := text.ParagraphStyleAt(start)
	if style.CodeBlock || style.Quote || style.Heading != 0 || style.List != richtext.NoList || style.Indent != 0 ||
		style.SoftBreak || calloutID(style) != "" || end < text.Len() && text.ParagraphStyleAt(end+1).SoftBreak {
		return typedTableHeader{}, false
	}
	for _, run := range text.Runs(start, end) {
		if run.Attributes != (richtext.Attributes{}) {
			return typedTableHeader{}, false
		}
	}
	line := text.Slice(start, end).String()
	if strings.ContainsAny(line, "\r\u2028\u2029") {
		return typedTableHeader{}, false
	}
	cells := splitTableLine(line, 0)
	header := make([]string, len(cells))
	delimiter := make([]string, len(cells))
	body := make([]string, len(cells))
	populated := 0
	for column, cell := range cells {
		value := line[cell.start:cell.end]
		header[column], delimiter[column], body[column] = value, "---", tableEmptyParagraphMarkdown
		if strings.Trim(value, "-:") != "" {
			populated++
		}
	}
	if populated < 2 {
		return typedTableHeader{}, false
	}
	markdown := writeTableMarkdown([][]string{header, body}, delimiter)
	doc := parser.New(Extensions)
	doc.Set(markdown)
	if doc.Len() < 2 || doc.Block(1).Kind != parser.Table {
		return typedTableHeader{}, false
	}
	region, ok := readTableRegion(doc, 1, 0)
	if !ok || region.end != len(markdown) || !supportsVisualTable(doc, 1, region.end) {
		return typedTableHeader{}, false
	}
	return typedTableHeader{start: start, end: end, markdown: markdown, region: region}, true
}

func (s *Session) CanCompleteTypedTableHeader() bool {
	_, ok := s.typedTableHeader()
	return ok
}

// CompleteTypedTableHeader replaces one pipe row in the same undo step that
// creates the table and keeps its first body row ready for input.
func (s *Session) CompleteTypedTableHeader() (int, *Table) {
	header, ok := s.typedTableHeader()
	if !ok {
		return -1, nil
	}
	return s.insertMarkdownTableAt(header.markdown, header.region, header.start, header.end)
}
