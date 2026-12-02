package wysiwyg

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// PastedTableMarkdown renders formatted inline cells as an editable table.
// The first row is its header. A nil alignment slice uses default alignment.
func PastedTableMarkdown(rows [][]string, align []parser.Align) (string, bool) {
	if len(rows) == 0 || len(rows[0]) == 0 || align != nil && len(align) != len(rows[0]) {
		return "", false
	}
	columns := len(rows[0])
	delimiter := make([]string, columns)
	for col := range delimiter {
		delimiter[col] = "---"
	}
	for col, value := range align {
		switch value {
		case parser.AlignNone:
		case parser.AlignLeft:
			delimiter[col] = ":---"
		case parser.AlignCenter:
			delimiter[col] = ":---:"
		case parser.AlignRight:
			delimiter[col] = "---:"
		default:
			return "", false
		}
	}
	cells := make([][]string, len(rows))
	for row, values := range rows {
		if len(values) != columns {
			return "", false
		}
		cells[row] = make([]string, columns)
		for col, value := range values {
			if !utf8.ValidString(value) || strings.ContainsAny(value, "\r\n\x00") {
				return "", false
			}
			cells[row][col] = escapeTablePipes(strings.Trim(value, " \t"))
		}
	}
	markdown := writeTableMarkdown(cells, delimiter)
	if _, ok := singleTableRegion(markdown); !ok {
		return "", false
	}
	return markdown, true
}
