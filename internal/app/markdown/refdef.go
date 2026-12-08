package markdown

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// RefDef is one parsed CommonMark link reference definition (`[id]: url "title"`).
type RefDef struct {
	Label       string
	Destination string
	Title       string
}

// RefDefTable stores document-wide link reference definitions indexed by their
// CommonMark-normalized (case-folded, whitespace-collapsed) label.
type RefDefTable struct {
	order []string
	defs  map[string]RefDef
}

// NewRefDefTable returns an empty RefDefTable.
func NewRefDefTable() *RefDefTable {
	return &RefDefTable{defs: make(map[string]RefDef)}
}

// NormalizeRefLabel applies CommonMark label normalization: Unicode case
// folding with trimmed edges and collapsed internal whitespace.
func NormalizeRefLabel(label string) string {
	return util.ToLinkReference([]byte(label))
}

// Add registers def in t. Following CommonMark §4.7, if a definition with the
// same normalized label already exists, the first definition wins.
func (t *RefDefTable) Add(def RefDef) {
	if t == nil {
		return
	}
	key := NormalizeRefLabel(def.Label)
	if key == "" {
		return
	}
	if _, exists := t.defs[key]; exists {
		return
	}
	if t.defs == nil {
		t.defs = make(map[string]RefDef)
	}
	t.order = append(t.order, key)
	t.defs[key] = def
}

// Lookup finds the definition for label using CommonMark label matching.
func (t *RefDefTable) Lookup(label string) (RefDef, bool) {
	if t == nil || len(t.defs) == 0 {
		return RefDef{}, false
	}
	def, ok := t.defs[NormalizeRefLabel(label)]
	return def, ok
}

// Len returns the number of distinct definitions in t.
func (t *RefDefTable) Len() int {
	if t == nil {
		return 0
	}
	return len(t.defs)
}

// PopulateContext registers every definition in t on pc so goldmark resolves
// full, collapsed, and shortcut reference links against them.
func (t *RefDefTable) PopulateContext(pc parser.Context) {
	if t == nil || pc == nil {
		return
	}
	for _, key := range t.order {
		def := t.defs[key]
		pc.AddReference(parser.NewReference([]byte(def.Label), []byte(def.Destination), []byte(def.Title)))
	}
}

// collectRefDefs scans the entire document (including blockquotes, callouts,
// lists, and <details> containers, while skipping YAML/TOML frontmatter, fenced
// code blocks, and indented code blocks) and collects active CommonMark link
// reference definitions in document order into a RefDefTable.
func collectRefDefs(lines []rawLine, _ []rawSegment) *RefDefTable {
	tbl := NewRefDefTable()
	scanLines := toScanLines(lines)
	scanRefDefsInLines(scanLines, true, func(def RefDef, _, _ int) bool {
		tbl.Add(def)
		return false
	})
	return tbl
}

type scanLine struct {
	text     string
	rawStart int
	padBytes int // virtual leading spaces synthesized from partial tab expansion
}

func toScanLines(lines []rawLine) []scanLine {
	out := make([]scanLine, len(lines))
	for i, l := range lines {
		out[i] = scanLine{text: l.text, rawStart: l.rawStart}
	}
	return out
}

func (sl scanLine) rawOffset(pos int) int {
	if pos <= sl.padBytes {
		return sl.rawStart
	}
	return sl.rawStart + (pos - sl.padBytes)
}

func leadingIndentColumns(s string) int {
	col := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case ' ':
			col++
		case '\t':
			col += 4 - (col % 4)
		default:
			return col
		}
	}
	return col
}

// stripLeadingColumns removes up to maxCols columns of leading whitespace from
// sl while maintaining exact byte offsets back into the original raw buffer.
func stripLeadingColumns(sl scanLine, maxCols int) scanLine {
	col := 0
	i := 0
	s := sl.text
	for i < len(s) && col < maxCols {
		switch s[i] {
		case ' ':
			col++
			i++
		case '\t':
			step := 4 - (col % 4)
			if col+step > maxCols {
				rem := (col + step) - maxCols
				return scanLine{
					text:     strings.Repeat(" ", rem) + s[i+1:],
					rawStart: sl.rawOffset(i + 1),
					padBytes: rem,
				}
			}
			col += step
			i++
		default:
			return scanLine{
				text:     s[i:],
				rawStart: sl.rawOffset(i),
			}
		}
	}
	return scanLine{
		text:     s[i:],
		rawStart: sl.rawOffset(i),
	}
}

// stripBlockquotePrefix removes one leading `>` (with up to 3 leading spaces)
// and an optional following space (or 1 column of a following tab), preserving
// exact byte offsets into the original raw buffer.
func stripBlockquotePrefix(sl scanLine) scanLine {
	s := sl.text
	lead := leadingSpaces(s)
	if lead > 3 || lead >= len(s) || s[lead] != '>' {
		return sl
	}
	i := lead + 1
	if i < len(s) {
		if s[i] == ' ' {
			i++
		} else if s[i] == '\t' {
			// Tab after '>' expands to next multiple of 4 columns; consume 1 column
			// as the optional blockquote space and keep any remaining columns as padding.
			colAfterGT := lead + 1
			tabWidth := 4 - (colAfterGT % 4)
			rem := tabWidth - 1
			if rem > 0 {
				return scanLine{
					text:     strings.Repeat(" ", rem) + s[i+1:],
					rawStart: sl.rawOffset(i + 1),
					padBytes: rem,
				}
			}
			i++
		}
	}
	return scanLine{
		text:     s[i:],
		rawStart: sl.rawOffset(i),
	}
}

// listMarkerInfo checks whether s starts a CommonMark list item and returns
// the stripped first line plus the content indentation column width required
// for continuation lines of that list item.
func listMarkerInfo(sl scanLine) (first scanLine, contentCol int, ok bool) {
	s := sl.text
	lead := leadingSpaces(s)
	if lead > 3 || lead >= len(s) {
		return scanLine{}, 0, false
	}
	pos := lead
	switch s[pos] {
	case '-', '*', '+':
		if isThematicBreak(s) {
			return scanLine{}, 0, false
		}
		pos++
	default:
		if s[pos] < '0' || s[pos] > '9' {
			return scanLine{}, 0, false
		}
		digits := 0
		for pos < len(s) && s[pos] >= '0' && s[pos] <= '9' && digits < 9 {
			pos++
			digits++
		}
		if digits == 0 || pos >= len(s) || (s[pos] != '.' && s[pos] != ')') {
			return scanLine{}, 0, false
		}
		pos++
	}
	if pos < len(s) && s[pos] != ' ' && s[pos] != '\t' {
		return scanLine{}, 0, false
	}

	markerCol := pos // all chars before pos are single-column ASCII
	if pos == len(s) || strings.TrimSpace(s[pos:]) == "" {
		return scanLine{text: "", rawStart: sl.rawOffset(len(s))}, markerCol + 1, true
	}

	// Count columns of whitespace after marker.
	wsCol := markerCol
	wsEnd := pos
	for wsEnd < len(s) && (s[wsEnd] == ' ' || s[wsEnd] == '\t') {
		if s[wsEnd] == ' ' {
			wsCol++
		} else {
			wsCol += 4 - (wsCol % 4)
		}
		wsEnd++
	}
	afterMarkerCols := wsCol - markerCol
	if afterMarkerCols >= 5 {
		// CommonMark §5.2: indented code starts inside the list item; marker + 1 space.
		contentCol = markerCol + 1
		if s[pos] == ' ' {
			return scanLine{text: s[pos+1:], rawStart: sl.rawOffset(pos + 1)}, contentCol, true
		}
		// Tab right after marker: consume 1 col, leave remaining tab spaces.
		tabW := 4 - (markerCol % 4)
		rem := tabW - 1
		return scanLine{
			text:     strings.Repeat(" ", rem) + s[pos+1:],
			rawStart: sl.rawOffset(pos + 1),
			padBytes: rem,
		}, contentCol, true
	}
	contentCol = wsCol
	return scanLine{text: s[wsEnd:], rawStart: sl.rawOffset(wsEnd)}, contentCol, true
}

func scanFenceEndSL(lines []scanLine, from int, ch byte, minLen int) int {
	for j := from; j < len(lines); j++ {
		if leadingSpaces(lines[j].text) <= 3 {
			s := strings.TrimLeft(lines[j].text, " ")
			count := 0
			for count < len(s) && s[count] == ch {
				count++
			}
			if count >= minLen && strings.TrimSpace(s[count:]) == "" {
				return j
			}
		}
	}
	return len(lines) - 1
}

// scanRefDefsInLines walks lines in document order, skipping YAML/TOML
// frontmatter, fenced code blocks (``` / ~~~), indented code blocks (4+ cols /
// tab), HTML comments, and paragraph continuations, while descending into
// CommonMark containers (blockquotes, callouts, list items, and <details>).
// visit is called for each active CommonMark link reference definition with
// exact destination byte offsets [destStart, destEnd) into the original raw
// document; returning true stops the scan immediately.
func scanRefDefsInLines(lines []scanLine, topLevel bool, visit func(def RefDef, destStart, destEnd int) bool) bool {
	n := len(lines)
	i := 0

	// Skip optional YAML/TOML frontmatter at line 0 of top-level document.
	if topLevel && i < n {
		openTrim := strings.TrimRight(lines[i].text, " \t")
		if openTrim == "---" || openTrim == "+++" {
			delim := openTrim
			for j := i + 1; j < n; j++ {
				t := strings.TrimRight(lines[j].text, " \t")
				if t == delim || (delim == "---" && t == "...") {
					i = j + 1
					break
				}
			}
		}
	}

	inParagraph := false
	for i < n {
		line := lines[i].text
		trimmed := strings.TrimSpace(line)

		// Blank line ends any paragraph.
		if trimmed == "" {
			inParagraph = false
			i++
			continue
		}

		// Indented code block (4+ spaces or leading tab when not continuing a paragraph).
		if !inParagraph && leadingIndentColumns(line) >= 4 {
			i++
			continue
		}

		// Fenced code block (``` or ~~~, up to 3 leading spaces).
		if fc, fl, ok := matchFenceOpen(line); ok {
			inParagraph = false
			end := scanFenceEndSL(lines, i+1, fc, fl)
			i = end + 1
			continue
		}

		// Display math block ($$).
		if isMathOpen(line) {
			inParagraph = false
			end := i
			s := strings.TrimSpace(line)
			rest := strings.TrimSpace(strings.TrimPrefix(s, "$$"))
			if !(len(rest) >= 2 && strings.HasSuffix(rest, "$$")) {
				for j := i + 1; j < n; j++ {
					end = j
					t := strings.TrimSpace(lines[j].text)
					if strings.HasPrefix(t, "$$") && strings.TrimSpace(strings.TrimLeft(t, "$")) == "" {
						break
					}
				}
			}
			i = end + 1
			continue
		}

		// HTML comment <!-- ... -->.
		if !inParagraph && leadingSpaces(line) <= 3 && strings.HasPrefix(trimmed, "<!--") {
			inParagraph = false
			end := i
			if !strings.Contains(trimmed[4:], "-->") {
				for j := i + 1; j < n; j++ {
					end = j
					if strings.Contains(lines[j].text, "-->") {
						break
					}
				}
			}
			i = end + 1
			continue
		}

		// <pre>, <script>, <style> raw HTML blocks cannot contain refdefs.
		if !inParagraph && leadingSpaces(line) <= 3 {
			lower := strings.ToLower(trimmed)
			matchedRawHTML := false
			for _, pair := range [][2]string{{"<pre", "</pre>"}, {"<script", "</script>"}, {"<style", "</style>"}} {
				if strings.HasPrefix(lower, pair[0]) &&
					(len(lower) == len(pair[0]) || lower[len(pair[0])] == '>' || lower[len(pair[0])] == ' ' || lower[len(pair[0])] == '\t') {
					inParagraph = false
					end := i
					for j := i; j < n; j++ {
						end = j
						if strings.Contains(strings.ToLower(lines[j].text), pair[1]) {
							break
						}
					}
					i = end + 1
					matchedRawHTML = true
					break
				}
			}
			if matchedRawHTML {
				continue
			}
		}

		// <details> / </details> / <summary> wrapper lines reset paragraph state
		// so inner Markdown reference definitions are scanned in document order.
		if !inParagraph && leadingSpaces(line) <= 3 {
			lower := strings.ToLower(trimmed)
			if strings.HasPrefix(lower, "<details") || strings.HasPrefix(lower, "</details>") || strings.HasPrefix(lower, "<summary") || strings.HasPrefix(lower, "</summary>") {
				inParagraph = false
				i++
				continue
			}
		}

		// Blockquote / Callout container (`> ...`).
		if leadingSpaces(line) <= 3 && strings.HasPrefix(strings.TrimLeft(line, " "), ">") {
			inParagraph = false
			start := i
			end := i
			for end+1 < n {
				nxt := lines[end+1].text
				if leadingSpaces(nxt) <= 3 && strings.HasPrefix(strings.TrimLeft(nxt, " "), ">") {
					end++
					continue
				}
				break
			}
			innerStart := start
			if calloutHeaderRe.MatchString(strings.TrimLeft(line, " ")) {
				innerStart = start + 1
			}
			if innerStart <= end {
				inner := make([]scanLine, 0, end-innerStart+1)
				for j := innerStart; j <= end; j++ {
					inner = append(inner, stripBlockquotePrefix(lines[j]))
				}
				if scanRefDefsInLines(inner, false, visit) {
					return true
				}
			}
			i = end + 1
			continue
		}

		// ATX heading or thematic break interrupts paragraphs.
		if atxHeadingRe.MatchString(line) || isThematicBreak(line) {
			inParagraph = false
			i++
			continue
		}

		// Footnote definition [^id]: ...
		if !inParagraph && footnoteDefRe.MatchString(line) {
			inParagraph = false
			end := i
			for j := i + 1; j < n; {
				if strings.TrimSpace(lines[j].text) == "" {
					k := j + 1
					for k < n && strings.TrimSpace(lines[k].text) == "" {
						k++
					}
					if k < n && leadingIndentColumns(lines[k].text) >= 4 {
						end = k
						j = k + 1
						continue
					}
					break
				}
				if strings.HasPrefix(lines[j].text, "  ") || strings.HasPrefix(lines[j].text, "\t") {
					end = j
					j++
					continue
				}
				break
			}
			i = end + 1
			continue
		}

		// List item container (bullet or ordered list).
		if firstLine, contentCol, isList := listMarkerInfo(lines[i]); isList {
			inParagraph = false
			itemLines := []scanLine{firstLine}
			j := i + 1
			for j < n {
				if strings.TrimSpace(lines[j].text) == "" {
					// Keep blank lines only if another indented line of this item follows.
					k := j + 1
					for k < n && strings.TrimSpace(lines[k].text) == "" {
						k++
					}
					if k < n && leadingIndentColumns(lines[k].text) >= contentCol {
						for b := j; b < k; b++ {
							itemLines = append(itemLines, scanLine{text: "", rawStart: lines[b].rawStart})
						}
						j = k
						continue
					}
					break
				}
				if leadingIndentColumns(lines[j].text) >= contentCol {
					itemLines = append(itemLines, stripLeadingColumns(lines[j], contentCol))
					j++
					continue
				}
				break
			}
			if scanRefDefsInLines(itemLines, false, visit) {
				return true
			}
			i = j
			continue
		}

		// Active CommonMark link reference definition (cannot interrupt a paragraph).
		if !inParagraph {
			if end, def, destStart, destEnd, ok := matchRefDefWithSpanSL(lines, i, n-1); ok {
				if visit(def, destStart, destEnd) {
					return true
				}
				i = end + 1
				continue
			}
		}

		// Ordinary paragraph line.
		inParagraph = true
		i++
	}
	return false
}

// matchRefDefAt checks whether a valid CommonMark link reference definition
// starts at lines[start]. It supports single-line and multi-line definitions
// (destination or title on the following line) and rejects footnote definitions.
func matchRefDefAt(lines []rawLine, start int) (endLine int, def RefDef, ok bool) {
	endLine, def, _, _, ok = matchRefDefWithSpan(lines, start, len(lines)-1)
	return endLine, def, ok
}

// matchRefDefWithSpan parses a CommonMark link reference definition starting at
// lines[start] (within lines[start..maxLine]) and also returns the exact byte
// offsets [destStart, destEnd) of the destination token relative to the raw
// buffer used to build lines.
func matchRefDefWithSpan(lines []rawLine, start, maxLine int) (endLine int, def RefDef, destStart, destEnd int, ok bool) {
	if start < 0 || start > maxLine || maxLine >= len(lines) {
		return 0, RefDef{}, 0, 0, false
	}
	// Only convert the small slice needed starting at start.
	sub := toScanLines(lines[start : maxLine+1])
	endOff, d, ds, de, matched := matchRefDefWithSpanSL(sub, 0, len(sub)-1)
	if !matched {
		return 0, RefDef{}, 0, 0, false
	}
	return start + endOff, d, ds, de, true
}

func matchRefDefWithSpanSL(lines []scanLine, start, maxLine int) (endLine int, def RefDef, destStart, destEnd int, ok bool) {
	if start < 0 || start > maxLine || maxLine >= len(lines) {
		return 0, RefDef{}, 0, 0, false
	}
	first := lines[start].text
	if footnoteDefRe.MatchString(first) {
		return 0, RefDef{}, 0, 0, false
	}
	indent := leadingSpaces(first)
	if indent > 3 || indent >= len(first) || first[indent] != '[' {
		return 0, RefDef{}, 0, 0, false
	}

	// 1. Parse [label]: (allowing label to wrap across lines without blank lines).
	labelLine := start
	pos := indent + 1
	var labelBuf strings.Builder
	foundClose := false
	for labelLine <= maxLine {
		s := lines[labelLine].text
		if labelLine > start {
			if strings.TrimSpace(s) == "" {
				return 0, RefDef{}, 0, 0, false
			}
			labelBuf.WriteByte('\n')
			pos = 0
		}
		for pos < len(s) {
			ch := s[pos]
			if ch == '\\' && pos+1 < len(s) {
				labelBuf.WriteByte(ch)
				labelBuf.WriteByte(s[pos+1])
				pos += 2
				continue
			}
			if ch == '[' {
				return 0, RefDef{}, 0, 0, false
			}
			if ch == ']' {
				foundClose = true
				pos++
				break
			}
			labelBuf.WriteByte(ch)
			pos++
			if labelBuf.Len() > 999 {
				return 0, RefDef{}, 0, 0, false
			}
		}
		if foundClose {
			break
		}
		labelLine++
	}
	if !foundClose {
		return 0, RefDef{}, 0, 0, false
	}
	label := labelBuf.String()
	if strings.TrimSpace(label) == "" {
		return 0, RefDef{}, 0, 0, false
	}
	colonLine := lines[labelLine].text
	if pos >= len(colonLine) || colonLine[pos] != ':' {
		return 0, RefDef{}, 0, 0, false
	}
	pos++ // consume ':'

	// 2. Optional spaces/tabs, plus at most one line ending before destination.
	destLine := labelLine
	s := colonLine
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		pos++
	}
	if pos >= len(s) {
		if destLine+1 > maxLine {
			return 0, RefDef{}, 0, 0, false
		}
		next := lines[destLine+1].text
		if strings.TrimSpace(next) == "" {
			return 0, RefDef{}, 0, 0, false
		}
		destLine++
		s = next
		pos = 0
		for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
			pos++
		}
	}

	// 3. Parse destination (<...> or bare URL with balanced parens).
	dst, dStart, dEnd, okDest := parseRefDestination(s, pos)
	if !okDest {
		return 0, RefDef{}, 0, 0, false
	}
	destStart = lines[destLine].rawOffset(dStart)
	destEnd = lines[destLine].rawOffset(dEnd)
	pos = dEnd

	// 4. Optional title on same line or next line.
	hadSpace := false
	for pos < len(s) && (s[pos] == ' ' || s[pos] == '\t') {
		hadSpace = true
		pos++
	}
	if pos < len(s) {
		// Remainder on the same line MUST be a valid title separated by whitespace.
		if !hadSpace {
			return 0, RefDef{}, 0, 0, false
		}
		title, tEnd, okTitle := parseRefTitleLine(s, pos)
		if !okTitle || strings.TrimSpace(s[tEnd:]) != "" {
			return 0, RefDef{}, 0, 0, false
		}
		return destLine, RefDef{
			Label:       label,
			Destination: dst,
			Title:       title,
		}, destStart, destEnd, true
	}

	// Same line ended cleanly after destination. Peek at the next line for a
	// standalone multi-line CommonMark title; if the next line is not a valid
	// standalone title, the refdef still succeeds on destLine without a title.
	if destLine+1 <= maxLine {
		next := lines[destLine+1].text
		np := 0
		for np < len(next) && (next[np] == ' ' || next[np] == '\t') {
			np++
		}
		if np < len(next) && (next[np] == '"' || next[np] == '\'' || next[np] == '(') {
			if title, tEnd, okTitle := parseRefTitleLine(next, np); okTitle && strings.TrimSpace(next[tEnd:]) == "" {
				return destLine + 1, RefDef{
					Label:       label,
					Destination: dst,
					Title:       title,
				}, destStart, destEnd, true
			}
		}
	}

	return destLine, RefDef{
		Label:       label,
		Destination: dst,
	}, destStart, destEnd, true
}

func parseRefDestination(line string, start int) (dest string, from, to int, ok bool) {
	if start >= len(line) {
		return "", 0, 0, false
	}
	if line[start] == '<' {
		var b strings.Builder
		i := start + 1
		for i < len(line) {
			ch := line[i]
			if ch == '\\' && i+1 < len(line) && isASCIIPunct(line[i+1]) {
				b.WriteByte(line[i+1])
				i += 2
				continue
			}
			if ch == '<' || ch == '\n' || ch == '\r' {
				return "", 0, 0, false
			}
			if ch == '>' {
				return b.String(), start, i + 1, true
			}
			b.WriteByte(ch)
			i++
		}
		return "", 0, 0, false
	}
	var b strings.Builder
	depth := 0
	i := start
	for i < len(line) {
		ch := line[i]
		if ch <= 0x20 || ch == 0x7f {
			break
		}
		if ch == '\\' && i+1 < len(line) && isASCIIPunct(line[i+1]) {
			b.WriteByte(line[i+1])
			i += 2
			continue
		}
		if ch == '(' {
			depth++
			if depth > 32 {
				return "", 0, 0, false
			}
		} else if ch == ')' {
			if depth == 0 {
				return "", 0, 0, false
			}
			depth--
		}
		b.WriteByte(ch)
		i++
	}
	if i == start || depth != 0 {
		return "", 0, 0, false
	}
	return b.String(), start, i, true
}

func parseRefTitleLine(line string, start int) (title string, end int, ok bool) {
	if start >= len(line) {
		return "", 0, false
	}
	openCh := line[start]
	var closeCh byte
	switch openCh {
	case '"', '\'':
		closeCh = openCh
	case '(':
		closeCh = ')'
	default:
		return "", 0, false
	}
	var b strings.Builder
	i := start + 1
	for i < len(line) {
		ch := line[i]
		if ch == '\\' && i+1 < len(line) && isASCIIPunct(line[i+1]) {
			b.WriteByte(line[i+1])
			i += 2
			continue
		}
		if openCh == '(' && ch == '(' {
			return "", 0, false
		}
		if ch == closeCh {
			return b.String(), i + 1, true
		}
		b.WriteByte(ch)
		i++
	}
	return "", 0, false
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}

// UpdateRefDef rewrites the destination URL of the effective active CommonMark
// link reference definition matching refLabel (case-folded, whitespace-collapsed)
// inside raw while skipping fenced code blocks, indented code blocks,
// frontmatter, and paragraph continuations, and preserving original formatting,
// titles, line endings, and all other definitions verbatim.
func UpdateRefDef(raw, refLabel, newTarget string) (string, bool) {
	want := NormalizeRefLabel(refLabel)
	if want == "" || raw == "" {
		return raw, false
	}
	body := raw
	bomPrefix := ""
	if strings.HasPrefix(raw, "\uFEFF") {
		bomPrefix = "\uFEFF"
		body = raw[len("\uFEFF"):]
	}
	lines, _ := splitRawLines([]byte(body))
	var (
		matched   bool
		destStart int
		destEnd   int
	)
	scanRefDefsInLines(toScanLines(lines), true, func(def RefDef, ds, de int) bool {
		if NormalizeRefLabel(def.Label) == want {
			matched = true
			destStart = ds
			destEnd = de
			return true
		}
		return false
	})
	if !matched || destStart < 0 || destEnd < destStart || destEnd > len(body) {
		return raw, false
	}
	formatted := formatLinkDestination(newTarget, true)
	return bomPrefix + body[:destStart] + formatted + body[destEnd:], true
}

var (
	linkDestAngleEscaper = strings.NewReplacer(`\`, `\\`, `<`, `\<`, `>`, `\>`)
	linkTitleEscaper     = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

func formatLinkDestination(dst string, allowEmptyAngle bool) string {
	if dst == "" {
		if allowEmptyAngle {
			return "<>"
		}
		return ""
	}
	if strings.ContainsAny(dst, " ()\t\n\r<>\\") {
		return "<" + linkDestAngleEscaper.Replace(dst) + ">"
	}
	return dst
}

// --- goldmark reference-link metadata tracking -------------------------------

const (
	attrLinkRef       = "incipit_link_ref"
	attrLinkStyle     = "incipit_link_style"
	attrLinkFromTable = "incipit_link_from_table"
)

type refTrackingContext struct {
	parser.Context
	tableKeys     map[string]bool
	lastMatched   bool
	lastFromTable bool
	lastLabel     string
}

func newRefTrackingContext(refs *RefDefTable) *refTrackingContext {
	base := parser.NewContext()
	var keys map[string]bool
	if refs != nil {
		refs.PopulateContext(base)
		keys = make(map[string]bool, len(refs.defs))
		for k := range refs.defs {
			keys[k] = true
		}
	}
	return &refTrackingContext{Context: base, tableKeys: keys}
}

func (c *refTrackingContext) Reference(label string) (parser.Reference, bool) {
	ref, ok := c.Context.Reference(label)
	if ok {
		c.lastMatched = true
		c.lastLabel = label
		c.lastFromTable = c.tableKeys[NormalizeRefLabel(label)]
	}
	return ref, ok
}

type trackingLinkParser struct {
	inner parser.InlineParser
}

var defaultTrackingLinkParser = &trackingLinkParser{inner: parser.NewLinkParser()}

func (p *trackingLinkParser) Trigger() []byte {
	return p.inner.Trigger()
}

func (p *trackingLinkParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	if block.Peek() != ']' {
		return p.inner.Parse(parent, block, pc)
	}
	_, beforeSeg := block.Position()
	beforeStart := beforeSeg.Start
	rc, _ := pc.(*refTrackingContext)
	if rc != nil {
		rc.lastMatched = false
		rc.lastFromTable = false
		rc.lastLabel = ""
	}
	node := p.inner.Parse(parent, block, pc)
	link, ok := node.(*ast.Link)
	if !ok || rc == nil || !rc.lastMatched {
		return node
	}
	src := block.Source()
	style, ref := classifyRefSuffix(src, beforeStart, rc.lastLabel)
	link.SetAttributeString(attrLinkStyle, style)
	link.SetAttributeString(attrLinkRef, ref)
	if rc.lastFromTable {
		link.SetAttributeString(attrLinkFromTable, true)
	}
	return node
}

// classifyRefSuffix inspects src starting at the closing ']' of a resolved
// reference link's label to distinguish full ([text][id]), collapsed ([text][]),
// and shortcut ([text]) styles while preserving original reference label casing.
func classifyRefSuffix(src []byte, closeBracket int, matchedLabel string) (style, ref string) {
	if closeBracket < 0 || closeBracket >= len(src) || src[closeBracket] != ']' {
		return profile.LinkStyleShortcut, matchedLabel
	}
	next := closeBracket + 1
	if next >= len(src) || src[next] != '[' {
		return profile.LinkStyleShortcut, matchedLabel
	}
	if next+1 < len(src) && src[next+1] == ']' {
		return profile.LinkStyleCollapsed, matchedLabel
	}
	// Scan for closing ']' of [ref] without unescaped '['.
	i := next + 1
	for i < len(src) {
		ch := src[i]
		if ch == '\\' && i+1 < len(src) {
			i += 2
			continue
		}
		if ch == '[' {
			return profile.LinkStyleShortcut, matchedLabel
		}
		if ch == ']' {
			return profile.LinkStyleFull, string(src[next+1 : i])
		}
		i++
	}
	return profile.LinkStyleShortcut, matchedLabel
}

type refLinkExtension struct{}

var incipitRefLinks = &refLinkExtension{}

func (e *refLinkExtension) Extend(m goldmark.Markdown) {
	// Register right before goldmark's built-in link parser (priority 200) so
	// every link passes through defaultTrackingLinkParser and records its
	// reference label & style on *ast.Link.
	m.Parser().AddOptions(
		parser.WithInlineParsers(
			util.Prioritized(defaultTrackingLinkParser, 199),
		),
	)
}
