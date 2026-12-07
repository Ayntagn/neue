// Package markdowndetails identifies Markdown sections delimited by HTML
// details and summary tags.
package markdowndetails

import (
	"slices"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

var detailsParserPool = sync.Pool{}

func acquireDetailsParser(extensions parser.Extensions) *parser.Document {
	if pooled := detailsParserPool.Get(); pooled != nil {
		if doc, ok := pooled.(*parser.Document); ok && doc.Extensions() == extensions {
			return doc
		}
	}
	return parser.New(extensions)
}

func releaseDetailsParser(doc *parser.Document) {
	// Release source string reference while keeping backing slices for reuse;
	// sync.Pool automatically drops pooled objects on GC when idle.
	doc.Set("")
	detailsParserPool.Put(doc)
}

// Block describes one complete disclosure block in the original source.
// Start and Close point to the opening and closing tags. The body excludes
// both tag lines, and End follows the closing line and its line ending.
type Block struct {
	Start, Close, BodyStart, BodyEnd, End int
	Summary                               string
	Open                                  bool
}

type delimiter struct {
	line, at, end, next int
	summary             string
	open, close         bool
}

// Project replaces the matched envelope lines with inert HTML declarations
// so the Markdown parser reads the body normally. The caller identifies the
// two declarations by Start and Close and renders controls for them. The
// projection preserves source byte offsets and line endings.
func Project(source string, extensions parser.Extensions) (string, []Block) {
	if !strings.Contains(source, "<") {
		return source, nil
	}
	delimiters := readDelimiters(source)
	if len(delimiters) < 2 {
		return source, nil
	}
	projected := []byte(source)
	for _, marker := range delimiters {
		marker.mask(projected)
	}
	doc := acquireDetailsParser(extensions)
	defer releaseDetailsParser(doc)
	doc.Set(string(projected))
	var nesting, group []int
	keep := make([]bool, len(delimiters))
	for i := range doc.Children(0) {
		block := doc.Block(i)
		if block.Kind != parser.HTMLBlock {
			continue
		}
		markerIndex, ok := slices.BinarySearchFunc(delimiters, block.Start, func(mark delimiter, position int) int { return mark.at - position })
		if !ok || block.End != delimiters[markerIndex].end {
			continue
		}
		if !delimiters[markerIndex].close {
			nesting = append(nesting, markerIndex)
			continue
		}
		if len(nesting) == 0 {
			continue
		}
		opening := nesting[len(nesting)-1]
		nesting = nesting[:len(nesting)-1]
		group = append(group, opening, markerIndex)
		if len(nesting) == 0 {
			for _, part := range group {
				keep[part] = true
			}
			group = group[:0]
		}
	}
	var blocks []Block
	nesting = nesting[:0]
	for i, marker := range delimiters {
		if !keep[i] {
			copy(projected[marker.at:marker.end], source[marker.at:marker.end])
			continue
		}
		if !marker.close {
			nesting = append(nesting, len(blocks))
			blocks = append(blocks, Block{Start: marker.at, BodyStart: marker.next, Summary: marker.summary, Open: marker.open})
			continue
		}
		block := &blocks[nesting[len(nesting)-1]]
		block.Close, block.BodyEnd, block.End = marker.at, marker.line, marker.next
		nesting = nesting[:len(nesting)-1]
	}
	if len(blocks) == 0 {
		return source, nil
	}
	return string(projected), blocks
}

func (marker delimiter) mask(projected []byte) {
	for i := marker.at; i < marker.end; i++ {
		if projected[i] != '\r' && projected[i] != '\n' {
			projected[i] = ' '
		}
	}
	// A declaration can span the summary line without making it blank. It
	// does not end an enclosing HTML comment the way a comment marker would.
	copy(projected[marker.at:], "<!D")
	projected[marker.end-1] = '>'
}

func readDelimiters(source string) []delimiter {
	var found []delimiter
	for line := 0; line < len(source); {
		end, next := lineBounds(source, line)
		at := line
		for at < end && at-line < 3 && source[at] == ' ' {
			at++
		}
		if marker, ok := readDelimiter(source, delimiter{line: line, at: at, end: end, next: next}); ok {
			found = append(found, marker)
			next = marker.next
		}
		line = next
	}
	return found
}

func hasDetailsTagPrefix(line string) (closing bool, ok bool) {
	if len(line) < 9 || line[0] != '<' {
		return false, false
	}
	pos := 1
	if line[1] == '/' {
		closing = true
		pos = 2
	}
	if len(line) < pos+7 {
		return false, false
	}
	// Case-insensitive ASCII check for "details" without allocating.
	const tag = "details"
	for i := 0; i < 7; i++ {
		c := line[pos+i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != tag[i] {
			return false, false
		}
	}
	if len(line) == pos+7 {
		return false, false
	}
	next := line[pos+7]
	if next != '>' && next != ' ' && next != '\t' && next != '\r' && next != '\n' && next != '/' {
		return false, false
	}
	return closing, true
}

func readDelimiter(source string, marker delimiter) (delimiter, bool) {
	line := source[marker.at:marker.end]
	closing, ok := hasDetailsTagPrefix(line)
	if !ok {
		return delimiter{}, false
	}
	if closing {
		// Fast path for `</details>` (with optional whitespace before `>` or after `>`).
		i := 9 // right after "</details"
		for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
			i++
		}
		if i < len(line) && line[i] == '>' {
			if strings.Trim(line[i+1:], " \t") == "" {
				marker.close = true
				return marker, true
			}
			return delimiter{}, false
		}
	}

	var rest string
	var isOpen bool
	var parsedFast bool
	if !closing {
		// Fast path for plain `<details>` and `<details open>` without allocating html.Tokenizer.
		if len(line) >= 9 && line[8] == '>' {
			rest = strings.Trim(line[9:], " \t")
			parsedFast = true
		} else if len(line) >= 14 && (line[8] == ' ' || line[8] == '\t') {
			j := 8
			for j < len(line) && (line[j] == ' ' || line[j] == '\t') {
				j++
			}
			if j+5 <= len(line) && strings.EqualFold(line[j:j+4], "open") {
				k := j + 4
				for k < len(line) && (line[k] == ' ' || line[k] == '\t') {
					k++
				}
				if k < len(line) && line[k] == '>' {
					rest = strings.Trim(line[k+1:], " \t")
					isOpen = true
					parsedFast = true
				}
			}
		}
	}

	if !parsedFast {
		tokens := html.NewTokenizer(strings.NewReader(line))
		kind := tokens.Next()
		if kind != html.StartTagToken && kind != html.EndTagToken {
			return delimiter{}, false
		}
		token := tokens.Token()
		if token.DataAtom != atom.Details {
			return delimiter{}, false
		}
		rest = strings.Trim(line[len(tokens.Raw()):], " \t")
		if kind == html.EndTagToken {
			marker.close = true
			return marker, rest == ""
		}
		isOpen = slices.ContainsFunc(token.Attr, func(attr html.Attribute) bool { return attr.Key == "open" })
	}

	if rest == "" {
		// HTML accepts empty lines between the opening tag and the summary.
		for start := marker.next; start < len(source) && rest == ""; {
			marker.end, marker.next = lineBounds(source, start)
			rest = strings.Trim(source[start:marker.end], " \t")
			start = marker.next
		}
	}
	marker.summary, ok = readSummary(rest)
	marker.open = isOpen
	return marker, ok
}

func readSummary(line string) (string, bool) {
	// Fast path for `<summary>plain text</summary>` without entities or nested tags.
	if len(line) >= 19 && line[0] == '<' && strings.EqualFold(line[:9], "<summary>") {
		trimmed := strings.TrimRight(line[9:], " \t")
		if len(trimmed) >= 10 && strings.EqualFold(trimmed[len(trimmed)-10:], "</summary>") {
			inner := trimmed[:len(trimmed)-10]
			if !strings.ContainsAny(inner, "<&") {
				return normalizeSummarySpace(inner), true
			}
		}
	}
	tokens := html.NewTokenizer(strings.NewReader(line))
	if tokens.Next() != html.StartTagToken || tokens.Token().DataAtom != atom.Summary {
		return "", false
	}
	var title strings.Builder
	for remaining := line[len(tokens.Raw()):]; ; remaining = remaining[len(tokens.Raw()):] {
		switch tokens.Next() {
		case html.ErrorToken:
			return "", false
		case html.TextToken:
			title.Write(tokens.Text())
		case html.EndTagToken:
			if tokens.Token().DataAtom == atom.Summary {
				return normalizeSummarySpace(title.String()), strings.Trim(remaining[len(tokens.Raw()):], " \t") == ""
			}
		}
	}
}

func normalizeSummarySpace(s string) string {
	// Fast zero-alloc check for already normalized single-spaced summary text.
	start := 0
	for start < len(s) && (s[start] == ' ' || s[start] == '\t' || s[start] == '\r' || s[start] == '\n') {
		start++
	}
	end := len(s)
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\r' || s[end-1] == '\n') {
		end--
	}
	trimmed := s[start:end]
	clean := true
	prevSpace := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c == ' ' {
			if prevSpace {
				clean = false
				break
			}
			prevSpace = true
		} else if c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v' || c >= 0x80 {
			clean = false
			break
		} else {
			prevSpace = false
		}
	}
	if clean {
		return trimmed
	}
	return strings.Join(strings.Fields(s), " ")
}

func lineBounds(source string, start int) (end, next int) {
	length := strings.IndexAny(source[start:], "\r\n")
	if length < 0 {
		return len(source), len(source)
	}
	end = start + length
	next = end + 1
	if source[end] == '\r' && next < len(source) && source[next] == '\n' {
		next++
	}
	return end, next
}
