package markdown

import (
	"bytes"
	"regexp"
	"strings"
)

type rawLine struct {
	text       string // line text without \r or \n
	rawStart   int    // byte offset in raw (after BOM) of line start
	rawEnd     int    // byte offset of line end (excluding \r\n or \n)
	rawEndFull int    // byte offset including line ending
	eol        string // "\r\n", "\n", or ""
}

type blockKindHint uint8

const (
	hintAuto blockKindHint = iota
	hintFrontmatterYAML
	hintFrontmatterTOML
	hintCallout
	hintDisclosure
	hintFootnote
	hintRefDef
	hintHTMLComment
	hintHTMLBlock
	hintHTMLImage
	hintObsidianEmbed
)

type rawSegment struct {
	startLine int
	endLine   int // inclusive
	hint      blockKindHint
}

func splitRawLines(body []byte) (lines []rawLine, lineEnding string) {
	crlfCount, lfCount := 0, 0
	i := 0
	for i < len(body) {
		start := i
		for i < len(body) && body[i] != '\n' && body[i] != '\r' {
			i++
		}
		end := i
		eol := ""
		if i < len(body) {
			if body[i] == '\r' && i+1 < len(body) && body[i+1] == '\n' {
				eol = "\r\n"
				crlfCount++
				i += 2
			} else if body[i] == '\n' {
				eol = "\n"
				lfCount++
				i++
			} else {
				eol = "\r"
				i++
			}
		}
		lines = append(lines, rawLine{
			text:       string(body[start:end]),
			rawStart:   start,
			rawEnd:     end,
			rawEndFull: i,
			eol:        eol,
		})
	}
	if crlfCount > lfCount {
		lineEnding = "\r\n"
	} else {
		lineEnding = "\n"
	}
	return lines, lineEnding
}

var (
	calloutHeaderRe = regexp.MustCompile(`^>\s*\[!([A-Za-z0-9_-]+)\]([+-])?(?:\s+(.*))?$`)
	footnoteDefRe   = regexp.MustCompile(`^\[\^([^\]\s]+)\]:`)
	refDefRe        = regexp.MustCompile(`^ {0,3}\[([^\]]+)\]:\s*\S`)
	atxHeadingRe    = regexp.MustCompile(`^ {0,3}#{1,6}(?:[ \t]|$)`)
	orderedItemRe   = regexp.MustCompile(`^ {0,3}\d{1,9}[.)](?:[ \t]|$)`)
	bulletItemRe    = regexp.MustCompile(`^ {0,3}[-*+](?:[ \t]|$)`)
	setextRuleRe    = regexp.MustCompile(`^ {0,3}(?:=+|-+)\s*$`)
	htmlBlockOpenRe = regexp.MustCompile(`(?i)^ {0,3}<(address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|pre|script|search|section|style|summary|table|tbody|td|textarea|tfoot|th|thead|title|tr|track|ul|svg|video|audio|canvas)(?:[\s/>]|$)`)
)

func segmentTopLevel(lines []rawLine) []rawSegment {
	var segs []rawSegment
	n := len(lines)
	i := 0

	// 1. Optional frontmatter at very start of document (line 0).
	// Require both opening and closing delimiters to begin at column 0
	// (only trailing horizontal whitespace allowed) so indented `---` inside
	// a YAML block scalar never terminates frontmatter prematurely.
	if i < n {
		openTrim := strings.TrimRight(lines[i].text, " \t")
		if openTrim == "---" || openTrim == "+++" {
			delim := openTrim
			for j := i + 1; j < n; j++ {
				t := strings.TrimRight(lines[j].text, " \t")
				if t == delim || (delim == "---" && t == "...") {
					hint := hintFrontmatterYAML
					if delim == "+++" {
						hint = hintFrontmatterTOML
					}
					segs = append(segs, rawSegment{startLine: i, endLine: j, hint: hint})
					i = j + 1
					break
				}
			}
		}
	}

	for i < n {
		if strings.TrimSpace(lines[i].text) == "" {
			i++
			continue
		}
		line := lines[i].text
		trimmed := strings.TrimSpace(line)

		// 2. <details ...> disclosure block.
		if _, _, isDetails := extractDetailsOpenTag(line); isDetails {
			end := scanDetailsEnd(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintDisclosure})
			i = end + 1
			continue
		}

		// 3. HTML comment <!-- ... -->
		if strings.HasPrefix(trimmed, "<!--") {
			end := i
			if !strings.Contains(trimmed[4:], "-->") {
				for j := i + 1; j < n; j++ {
					end = j
					if strings.Contains(lines[j].text, "-->") {
						break
					}
				}
			}
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintHTMLComment})
			i = end + 1
			continue
		}

		// 3b. Standalone HTML <img> (or <p|div|center><img ...></...>).
		if end, ok := matchHTMLImageBlock(lines, i); ok {
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintHTMLImage})
			i = end + 1
			continue
		}

		// 4. Raw HTML block.
		if htmlBlockOpenRe.MatchString(line) {
			end := scanHTMLBlockEnd(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintHTMLBlock})
			i = end + 1
			continue
		}

		// 5. Fenced code block (``` or ~~~).
		if fenceChar, fenceLen, ok := matchFenceOpen(line); ok {
			end := scanFenceEnd(lines, i+1, fenceChar, fenceLen)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintAuto})
			i = end + 1
			continue
		}

		// 6. Display math block ($$).
		if isMathOpen(line) {
			end := scanMathEnd(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintAuto})
			i = end + 1
			continue
		}

		// 7. Footnote definition [^id]: ...
		if footnoteDefRe.MatchString(line) {
			end := scanIndentedContinuation(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintFootnote})
			i = end + 1
			continue
		}

		// 8. Link reference definition [id]: url (including multi-line CommonMark definitions).
		if end, _, ok := matchRefDefAt(lines, i); ok {
			for end+1 < n {
				nextEnd, _, nextOK := matchRefDefAt(lines, end+1)
				if !nextOK {
					break
				}
				end = nextEnd
			}
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintRefDef})
			i = end + 1
			continue
		}

		// 9. Callout or Blockquote (> ...).
		if strings.HasPrefix(strings.TrimLeft(line, " "), ">") && leadingSpaces(line) <= 3 {
			hint := hintAuto
			if calloutHeaderRe.MatchString(strings.TrimLeft(line, " ")) {
				hint = hintCallout
			}
			end := scanBlockquoteEnd(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hint})
			i = end + 1
			continue
		}

		// 10. ATX Heading.
		if atxHeadingRe.MatchString(line) {
			segs = append(segs, rawSegment{startLine: i, endLine: i, hint: hintAuto})
			i++
			continue
		}

		// 11. Thematic break (---, ***, ___).
		if isThematicBreak(line) {
			segs = append(segs, rawSegment{startLine: i, endLine: i, hint: hintAuto})
			i++
			continue
		}

		// 12. GFM Table (header + delimiter row).
		if i+1 < n && isTableStart(lines[i].text, lines[i+1].text) {
			end := i + 1
			for end+1 < n && strings.TrimSpace(lines[end+1].text) != "" && strings.Contains(lines[end+1].text, "|") && !startsNonParaBlock(lines, end+1) {
				end++
			}
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintAuto})
			i = end + 1
			continue
		}

		// 13. Bullet or Ordered List.
		if isListStart(line) {
			end := scanListEnd(lines, i)
			segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintAuto})
			i = end + 1
			continue
		}

		// 14. Standalone Obsidian embed ![[...]]
		if _, _, ok := parseObsidianEmbed(line); ok {
			segs = append(segs, rawSegment{startLine: i, endLine: i, hint: hintObsidianEmbed})
			i++
			continue
		}

		// 15. Paragraph (or Setext heading if next line is === / ---).
		end := i
		for end+1 < n {
			next := lines[end+1].text
			if strings.TrimSpace(next) == "" {
				break
			}
			if setextRuleRe.MatchString(next) {
				end++
				break
			}
			if startsNonParaBlock(lines, end+1) {
				break
			}
			end++
		}
		segs = append(segs, rawSegment{startLine: i, endLine: end, hint: hintAuto})
		i = end + 1
	}
	return segs
}

func leadingSpaces(s string) int {
	n := 0
	for n < len(s) && s[n] == ' ' {
		n++
	}
	return n
}

func matchFenceOpen(line string) (byte, int, bool) {
	if leadingSpaces(line) > 3 {
		return 0, 0, false
	}
	s := strings.TrimLeft(line, " ")
	if len(s) < 3 || (s[0] != '`' && s[0] != '~') {
		return 0, 0, false
	}
	ch := s[0]
	count := 0
	for count < len(s) && s[count] == ch {
		count++
	}
	if count < 3 {
		return 0, 0, false
	}
	if ch == '`' && strings.ContainsRune(s[count:], '`') {
		return 0, 0, false
	}
	return ch, count, true
}

func scanFenceEnd(lines []rawLine, from int, ch byte, minLen int) int {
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

func isMathOpen(line string) bool {
	if leadingSpaces(line) > 3 {
		return false
	}
	s := strings.TrimLeft(line, " ")
	if !strings.HasPrefix(s, "$$") {
		return false
	}
	rest := strings.TrimSpace(s[2:])
	if strings.HasSuffix(rest, "$$") && len(rest) >= 2 {
		return true
	}
	switch strings.ToLower(rest) {
	case "", "tex", "latex", "typst":
		return true
	}
	return false
}

func scanMathEnd(lines []rawLine, start int) int {
	s := strings.TrimSpace(lines[start].text)
	rest := strings.TrimSpace(strings.TrimPrefix(s, "$$"))
	if len(rest) >= 2 && strings.HasSuffix(rest, "$$") {
		return start
	}
	for j := start + 1; j < len(lines); j++ {
		t := strings.TrimSpace(lines[j].text)
		if strings.HasPrefix(t, "$$") && strings.TrimSpace(strings.TrimLeft(t, "$")) == "" {
			return j
		}
	}
	return len(lines) - 1
}

func scanDetailsEnd(lines []rawLine, start int) int {
	depth := 0
	var fenceChar byte
	fenceLen := 0
	for j := start; j < len(lines); j++ {
		line := lines[j].text
		if fenceChar != 0 {
			if leadingSpaces(line) <= 3 {
				s := strings.TrimLeft(line, " ")
				c := 0
				for c < len(s) && s[c] == fenceChar {
					c++
				}
				if c >= fenceLen && strings.TrimSpace(s[c:]) == "" {
					fenceChar, fenceLen = 0, 0
				}
			}
			continue
		}
		if fc, fl, ok := matchFenceOpen(line); ok {
			fenceChar, fenceLen = fc, fl
			continue
		}
		// Count <details openings and </details> closings on this line using
		// ASCII case-insensitive matching while skipping inline backtick code
		// spans so `<details>` in prose never skews nesting depth.
		unquoted := stripInlineCodeSpans(line)
		depth += countTagOpen(unquoted, "<details")
		depth -= countASCIICaseInsensitive(unquoted, "</details>")
		if depth <= 0 {
			return j
		}
	}
	return len(lines) - 1
}

// stripInlineCodeSpans replaces inline backtick code spans (`...`, ``...``)
// with spaces so HTML tag scanning ignores literal tags inside inline code.
func stripInlineCodeSpans(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	b := []byte(line)
	for i := 0; i < len(b); {
		if b[i] != '`' {
			i++
			continue
		}
		ticks := 0
		for i+ticks < len(b) && b[i+ticks] == '`' {
			ticks++
		}
		j := i + ticks
		found := -1
		for j < len(b) {
			if b[j] != '`' {
				j++
				continue
			}
			c := 0
			for j+c < len(b) && b[j+c] == '`' {
				c++
			}
			if c == ticks {
				found = j + c
				break
			}
			j += c
		}
		if found < 0 {
			i += ticks
			continue
		}
		for k := i; k < found; k++ {
			b[k] = ' '
		}
		i = found
	}
	return string(b)
}

func countTagOpen(s, tag string) int {
	count := 0
	for idx := 0; idx < len(s); {
		pos := indexASCIICaseInsensitive(s[idx:], tag)
		if pos < 0 {
			return count
		}
		end := idx + pos + len(tag)
		if end >= len(s) || s[end] == '>' || s[end] == ' ' || s[end] == '\t' || s[end] == '/' {
			count++
		}
		idx = end
	}
	return count
}

func scanHTMLBlockEnd(lines []rawLine, start int) int {
	// CommonMark type 1 tags (<pre>, <script>, <style>) end at closing tag;
	// other HTML blocks end at the next blank line (or matching closing tag on same line).
	lower := strings.ToLower(strings.TrimSpace(lines[start].text))
	for _, endTag := range []string{"</script>", "</style>", "</pre>"} {
		openTag := "<" + endTag[2:len(endTag)-1]
		if strings.HasPrefix(lower, openTag) {
			for j := start; j < len(lines); j++ {
				if strings.Contains(strings.ToLower(lines[j].text), endTag) {
					return j
				}
			}
			return len(lines) - 1
		}
	}
	end := start
	for end+1 < len(lines) && strings.TrimSpace(lines[end+1].text) != "" {
		end++
	}
	return end
}

func scanIndentedContinuation(lines []rawLine, start int) int {
	end := start
	n := len(lines)
	for j := start + 1; j < n; {
		if strings.TrimSpace(lines[j].text) == "" {
			// Look ahead past blank lines to see if indented continuation follows.
			k := j + 1
			for k < n && strings.TrimSpace(lines[k].text) == "" {
				k++
			}
			if k < n && (strings.HasPrefix(lines[k].text, "    ") || strings.HasPrefix(lines[k].text, "\t")) {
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
	return end
}

func scanBlockquoteEnd(lines []rawLine, start int) int {
	end := start
	for end+1 < len(lines) {
		next := lines[end+1].text
		if strings.TrimSpace(next) == "" {
			break
		}
		if strings.HasPrefix(strings.TrimLeft(next, " "), ">") && leadingSpaces(next) <= 3 {
			end++
			continue
		}
		// Lazy continuation stops if a new block construct starts.
		if startsNonParaBlock(lines, end+1) {
			break
		}
		end++
	}
	return end
}

func isThematicBreak(line string) bool {
	if leadingSpaces(line) > 3 {
		return false
	}
	s := strings.TrimSpace(line)
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	count := 0
	for i := 0; i < len(s); i++ {
		if s[i] == ch {
			count++
		} else if s[i] != ' ' && s[i] != '\t' {
			return false
		}
	}
	return count >= 3
}

func isTableStart(header, delim string) bool {
	if !strings.Contains(header, "|") || !strings.Contains(delim, "-") {
		return false
	}
	t := strings.TrimSpace(delim)
	if t == "" {
		return false
	}
	// Strip optional leading/trailing pipes and validate every cell is :--- / --- / ---: / :---:.
	t = strings.TrimPrefix(t, "|")
	t = strings.TrimSuffix(t, "|")
	cells := strings.Split(t, "|")
	if len(cells) == 0 {
		return false
	}
	for _, c := range cells {
		c = strings.TrimSpace(c)
		if c == "" {
			return false
		}
		dashes := strings.Trim(c, ":")
		if dashes == "" || strings.Trim(dashes, "-") != "" {
			return false
		}
	}
	return true
}

func isListStart(line string) bool {
	if isThematicBreak(line) {
		return false
	}
	return bulletItemRe.MatchString(line) || orderedItemRe.MatchString(line)
}

func listStyleChar(line string) byte {
	s := strings.TrimLeft(line, " ")
	if len(s) == 0 {
		return 0
	}
	if s[0] == '-' || s[0] == '*' || s[0] == '+' {
		return s[0]
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '.' || s[i] == ')' {
			return s[i]
		}
	}
	return 0
}

func scanListEnd(lines []rawLine, start int) int {
	style := listStyleChar(lines[start].text)
	end := start
	n := len(lines)
	for j := start + 1; j < n; {
		line := lines[j].text
		if strings.TrimSpace(line) == "" {
			// Peek ahead past blank lines for continued list items or indented sub-blocks.
			k := j + 1
			for k < n && strings.TrimSpace(lines[k].text) == "" {
				k++
			}
			if k < n && (isIndented(lines[k].text) || (isListStart(lines[k].text) && listStyleChar(lines[k].text) == style)) {
				end = k
				j = k + 1
				continue
			}
			break
		}
		if isIndented(line) || (isListStart(line) && listStyleChar(line) == style) {
			end = j
			j++
			continue
		}
		// Another list style or non-list block ends this list.
		if startsNonParaBlock(lines, j) || isListStart(line) {
			break
		}
		// Lazy continuation line of current list item.
		end = j
		j++
	}
	return end
}

func isIndented(line string) bool {
	return strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "\t")
}

func startsNonParaBlock(lines []rawLine, idx int) bool {
	line := lines[idx].text
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return true
	}
	if _, _, ok := extractDetailsOpenTag(line); ok {
		return true
	}
	if strings.HasPrefix(trimmed, "<!--") || htmlBlockOpenRe.MatchString(line) || isStandaloneHTMLImageLine(line) {
		return true
	}
	if _, _, ok := matchFenceOpen(line); ok {
		return true
	}
	if isMathOpen(line) || footnoteDefRe.MatchString(line) {
		return true
	}
	if _, _, ok := matchRefDefAt(lines, idx); ok {
		return true
	}
	if strings.HasPrefix(strings.TrimLeft(line, " "), ">") && leadingSpaces(line) <= 3 {
		return true
	}
	if atxHeadingRe.MatchString(line) || isThematicBreak(line) || isListStart(line) {
		return true
	}
	if idx+1 < len(lines) && isTableStart(line, lines[idx+1].text) {
		return true
	}
	if _, _, ok := parseObsidianEmbed(line); ok {
		return true
	}
	return false
}

func joinLineTexts(lines []rawLine, start, end int) string {
	var b strings.Builder
	for i := start; i <= end; i++ {
		if i > start {
			b.WriteByte('\n')
		}
		b.WriteString(lines[i].text)
	}
	return b.String()
}

func applyLineEnding(s, eol string) []byte {
	if eol == "" || eol == "\n" {
		return []byte(s)
	}
	return bytes.ReplaceAll([]byte(s), []byte("\n"), []byte(eol))
}
