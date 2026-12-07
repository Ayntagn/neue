package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	mixedSpacingOther = iota
	mixedSpacingHan
	mixedSpacingLatin
	mixedSpacingDigit
)

type mixedSpacingOptions struct {
	spaceNumbers      bool
	spaceInlineSyntax bool
}

// mixedLanguageInsertion only changes the current input. A generated space
// before the existing right-hand text should stay to the right of the caret.
func mixedLanguageInsertion(snapshot editor.Snapshot, start, end int, input string) (text string, trailingSpace bool) {
	return mixedLanguageInsertionWithOptions(snapshot, start, end, input, mixedSpacingOptions{})
}

func mixedLanguageInsertionWithOptions(snapshot editor.Snapshot, start, end int, input string, opts mixedSpacingOptions) (text string, trailingSpace bool) {
	if input == "" || strings.ContainsAny(input, "\r\n\u2028\u2029") ||
		start < 0 || end < start || end > snapshot.Len() {
		return input, false
	}
	leftRune := mixedSpacingPreviousRune(snapshot, start)
	rightRune, _ := utf8.DecodeRuneInString(snapshot.Slice(end, min(snapshot.Len(), end+utf8.UTFMax)))
	positions := mixedSpacingBoundariesWithOptions(leftRune, input, rightRune, opts)
	if len(positions) == 0 {
		return input, false
	}

	lineStart := snapshot.LineStart(snapshot.LineOf(start))
	left := snapshot.Slice(lineStart, start)
	right := snapshot.Slice(end, snapshot.LineEnd(snapshot.LineOf(end)))
	line := left + input + right
	document, bodyStart, frontmatter := mixedSpacingMarkdown(snapshot, lineStart, line)
	if frontmatter {
		return input, false
	}
	return mixedSpacingApply(input, positions, func(position int) bool {
		at := len(left) + position
		return mixedSpacingInSyntax(line, at) || mixedSpacingInMarkdown(document, lineStart+at-bodyStart)
	})
}

// spaceMixedLanguage also handles rendered editor text, whose parser provides
// its own syntax boundaries. Zero denotes a missing adjacent character.
func spaceMixedLanguage(left rune, input string, right rune) (text string, trailingSpace bool) {
	if input == "" || strings.ContainsAny(input, "\r\n\u2028\u2029") {
		return input, false
	}
	return mixedSpacingApply(input, mixedSpacingBoundaries(left, input, right), nil)
}

func mixedSpacingApply(input string, positions []int, protected func(int) bool) (string, bool) {
	var result strings.Builder
	last := 0
	for _, position := range positions {
		if protected != nil && protected(position) {
			continue
		}
		result.WriteString(input[last:position])
		result.WriteByte(' ')
		last = position
	}
	if result.Len() == 0 {
		return input, false
	}
	result.WriteString(input[last:])
	return result.String(), last == len(input)
}

func mixedSpacingPreviousRune(snapshot editor.Snapshot, start int) rune {
	for offset := start; offset > 0; {
		r, width := utf8.DecodeLastRuneInString(snapshot.Slice(max(0, offset-utf8.UTFMax), offset))
		if !unicode.IsMark(r) {
			return r
		}
		offset -= width
	}
	return 0
}

func mixedSpacingBoundaries(left rune, input string, right rune) []int {
	return mixedSpacingBoundariesWithOptions(left, input, right, mixedSpacingOptions{})
}

func mixedSpacingBoundariesWithOptions(left rune, input string, right rune, opts mixedSpacingOptions) []int {
	previous := mixedSpacingScriptWithOptions(left, opts)
	prevRune := left
	var positions []int
	for offset, r := range input {
		if unicode.IsMark(r) {
			continue
		}
		current := mixedSpacingScriptWithOptions(r, opts)
		if mixedSpacingNeedsSpace(previous, current, prevRune, r, opts) {
			positions = append(positions, offset)
		}
		previous = current
		prevRune = r
	}
	if next := mixedSpacingScriptWithOptions(right, opts); mixedSpacingNeedsSpace(previous, next, prevRune, right, opts) {
		positions = append(positions, len(input))
	}
	return positions
}

func mixedSpacingNeedsSpace(prev, curr int, prevRune, currRune rune, opts mixedSpacingOptions) bool {
	if prev != mixedSpacingOther && curr != mixedSpacingOther && prev != curr {
		// Always separate Han <-> Latin; separate Han <-> Digit when spaceNumbers is enabled.
		if prev == mixedSpacingHan || curr == mixedSpacingHan {
			return true
		}
	}
	if opts.spaceInlineSyntax {
		// Add space between Han and closing/opening inline code/math delimiters (` or $).
		if (prevRune == '`' || prevRune == '$') && curr == mixedSpacingHan {
			return true
		}
		if prev == mixedSpacingHan && (currRune == '`' || currRune == '$') {
			return true
		}
	}
	return false
}

func mixedSpacingScript(r rune) int {
	return mixedSpacingScriptWithOptions(r, mixedSpacingOptions{})
}

func mixedSpacingScriptWithOptions(r rune, opts mixedSpacingOptions) int {
	switch {
	case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
		return mixedSpacingLatin
	case opts.spaceNumbers && r >= '0' && r <= '9':
		return mixedSpacingDigit
	case r < utf8.RuneSelf:
		return mixedSpacingOther
	case unicode.Is(unicode.Han, r):
		return mixedSpacingHan
	case unicode.IsLetter(r) && unicode.Is(unicode.Latin, r):
		return mixedSpacingLatin
	default:
		return mixedSpacingOther
	}
}

func mixedSpacingMarkdown(snapshot editor.Snapshot, lineStart int, line string) (*parser.Document, int, bool) {
	firstLine := line
	if lineStart > 0 {
		firstLine = snapshot.Line(0)
	}
	firstLine = strings.TrimRight(strings.TrimPrefix(firstLine, "\ufeff"), " \t")
	mayHaveFrontmatter := firstLine == "---" || firstLine == "+++"
	const delimiters = "`~$\\[<"
	hasSyntax := strings.ContainsAny(line, delimiters+"\t") || strings.Contains(line, "    ")
	if !hasSyntax && !mayHaveFrontmatter {
		// Scan the existing pieces before the edited line without copying
		// the document. Plain prose does not need a Markdown parse.
		snapshot.Chunks(0, lineStart, func(chunk string) bool {
			hasSyntax = strings.ContainsAny(chunk, delimiters)
			return !hasSyntax
		})
		if !hasSyntax {
			return nil, 0, false
		}
	}

	bodyStart := 0
	if mayHaveFrontmatter {
		endOffset, inside := mixedSpacingFrontmatterEnd(snapshot, lineStart)
		if inside {
			return nil, 0, true
		}
		bodyStart = endOffset
	}

	// Earlier inline markup cannot cross a blank line. Fences, display
	// math, HTML, and continuations indented under a list can cross one.
	restart := lineStart
	for prev := snapshot.LineOf(lineStart) - 1; prev >= 0; prev-- {
		at := snapshot.LineStart(prev)
		if at < bodyStart || strings.Trim(snapshot.Line(prev), " \t") == "" {
			break
		}
		restart = at
	}
	if restart > bodyStart && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") ||
		mixedSpacingHasOpenBlock(snapshot, bodyStart, restart)) {
		restart = bodyStart
	}
	body := snapshot.Slice(restart, lineStart) + line
	if restart == 0 {
		trimmed := strings.TrimPrefix(body, "\ufeff")
		restart = len(body) - len(trimmed)
		body = trimmed
	}
	if !strings.ContainsAny(body, delimiters+"\t") && !strings.Contains(body, "    ") {
		return nil, restart, false
	}
	// Streaming mode recognizes syntax still being entered, including
	// partial link targets.
	doc := parser.New(parser.Default | parser.ExtDollarMath)
	doc.SetStreaming(true)
	doc.Set(body)
	return doc, restart, false
}

// mixedSpacingFrontmatterEnd locates the closing frontmatter delimiter without
// flattening the entire prefix before lineStart.
func mixedSpacingFrontmatterEnd(snapshot editor.Snapshot, lineStart int) (bodyStart int, inside bool) {
	if lineStart == 0 {
		return 0, true
	}
	firstLine := strings.TrimRight(strings.TrimPrefix(snapshot.Line(0), "\ufeff"), " \t")
	delimiter := firstLine
	if delimiter != "---" && delimiter != "+++" {
		return 0, false
	}
	maxLine := snapshot.LineOf(lineStart)
	for i := 1; i < maxLine; i++ {
		trimmed := strings.TrimRight(snapshot.Line(i), " \t")
		if trimmed == delimiter || (delimiter == "---" && trimmed == "...") {
			end := snapshot.LineEnd(i)
			if end < snapshot.Len() {
				if snapshot.Slice(end, end+1) == "\n" {
					end++
				} else if end+1 < snapshot.Len() && snapshot.Slice(end, end+2) == "\r\n" {
					end += 2
				}
			}
			// Double-check using SplitFrontmatter on just the bounded frontmatter prefix.
			prefix, _, _ := workspace.SplitFrontmatter(snapshot.Slice(0, end))
			if prefix != "" && prefix != "\ufeff" {
				return len(prefix), false
			}
			return 0, false
		}
	}
	return 0, true
}

// mixedSpacingHasOpenBlock scans [start, end) line-by-line over chunks and
// returns true only if an unclosed fence, display math block, or multiline HTML
// block is still open at end (avoiding a full-document parse when earlier code
// blocks are properly closed).
func mixedSpacingHasOpenBlock(snapshot editor.Snapshot, start, end int) bool {
	if start >= end {
		return false
	}
	var fence byte
	fenceLen := 0
	inDollarBlock := false
	inBracketMath := false
	inHTML := false

	// Fast ASCII prefix helpers without allocating or scanning whole lines.
	trimLinePrefix := func(s string) string {
		i := 0
		for i < len(s) {
			c := s[i]
			if c == ' ' || c == '\t' || c == '>' {
				i++
				continue
			}
			break
		}
		return s[i:]
	}
	isBlank := func(s string) bool {
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c != ' ' && c != '\t' && c != '\r' {
				return false
			}
		}
		return true
	}

	processLine := func(raw string) {
		if len(raw) > 0 && raw[len(raw)-1] == '\r' {
			raw = raw[:len(raw)-1]
		}
		if fence != 0 {
			s := trimLinePrefix(raw)
			if len(s) >= fenceLen && s[0] == fence {
				n := 0
				for n < len(s) && s[n] == fence {
					n++
				}
				if n >= fenceLen && isBlank(s[n:]) {
					fence, fenceLen = 0, 0
				}
			}
			return
		}
		if inHTML {
			s := trimLinePrefix(raw)
			if isBlank(s) ||
				(strings.IndexByte(s, '>') >= 0 && (strings.Contains(s, "-->") || strings.Contains(s, "</pre>") ||
					strings.Contains(s, "</script>") || strings.Contains(s, "</style>"))) {
				inHTML = false
			}
			return
		}
		if len(raw) == 0 {
			return
		}
		s := trimLinePrefix(raw)
		if len(s) == 0 {
			return
		}
		first := s[0]
		if !inDollarBlock && !inBracketMath && (first == '`' || first == '~') && len(s) >= 3 && s[1] == first && s[2] == first {
			n := 3
			for n < len(s) && s[n] == first {
				n++
			}
			if first != '`' || strings.IndexByte(s[n:], '`') < 0 {
				fence, fenceLen = first, n
				return
			}
		}
		// Only inspect for $$ / \[ / \] if the line actually contains '$' or '\'.
		if strings.IndexByte(s, '$') >= 0 && strings.Contains(s, "$$") {
			for i := 0; i < len(s)-1; i++ {
				if s[i] == '\\' {
					i++
					continue
				}
				if s[i] == '$' && s[i+1] == '$' {
					inDollarBlock = !inDollarBlock
					i++
				}
			}
		}
		if !inDollarBlock && strings.IndexByte(s, '\\') >= 0 {
			if strings.Contains(s, `\[`) {
				inBracketMath = true
			}
			if inBracketMath && strings.Contains(s, `\]`) {
				inBracketMath = false
			}
		}
		if !inDollarBlock && !inBracketMath && first == '<' && len(s) >= 4 {
			c1 := s[1]
			if c1 == '!' {
				if strings.HasPrefix(s, "<!--") && !strings.Contains(s, "-->") {
					inHTML = true
				}
			} else if c1 == 'p' || c1 == 'P' || c1 == 's' || c1 == 'S' {
				lower := strings.ToLower(s)
				if (strings.HasPrefix(lower, "<pre") && !strings.Contains(lower, "</pre>")) ||
					(strings.HasPrefix(lower, "<script") && !strings.Contains(lower, "</script>")) ||
					(strings.HasPrefix(lower, "<style") && !strings.Contains(lower, "</style>")) {
					inHTML = true
				}
			}
		}
	}

	var carry string
	snapshot.Chunks(start, end, func(chunk string) bool {
		// Fast chunk-skip when no block is open and chunk has no block-opener bytes.
		if carry == "" && fence == 0 && !inDollarBlock && !inBracketMath && !inHTML &&
			strings.IndexByte(chunk, '`') < 0 && strings.IndexByte(chunk, '~') < 0 &&
			strings.IndexByte(chunk, '$') < 0 && strings.IndexByte(chunk, '\\') < 0 &&
			strings.IndexByte(chunk, '<') < 0 {
			return true
		}
		for chunk != "" {
			nl := strings.IndexByte(chunk, '\n')
			if nl < 0 {
				carry += chunk
				return true
			}
			if carry != "" {
				processLine(carry + chunk[:nl])
				carry = ""
			} else {
				processLine(chunk[:nl])
			}
			chunk = chunk[nl+1:]
		}
		return true
	})
	if carry != "" {
		processLine(carry)
	}
	return fence != 0 || inDollarBlock || inBracketMath || inHTML
}

func mixedSpacingInMarkdown(doc *parser.Document, at int) bool {
	if doc == nil {
		return false
	}
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if at < block.Start {
			break
		}
		if at >= block.End {
			i = block.Next - 1
			continue
		}
		switch block.Kind {
		case parser.CodeBlock, parser.MathBlock, parser.HTMLBlock:
			return true
		}
		inlines := doc.Inlines(i)
		for j, span := range inlines {
			if at <= span.Start || at >= span.End {
				continue
			}
			switch span.Kind {
			case parser.Code, parser.Math, parser.HTML, parser.FootnoteRef:
				return true
			case parser.Link, parser.Image:
				// Only the nested label is prose. The rest of the link
				// contains its destination, reference ID, or title.
				if span.Auto || span.Next <= j+1 ||
					at < inlines[j+1].Start || at > inlines[span.Next-1].End {
					return true
				}
			}
		}
	}
	return false
}

// Check syntax that the Markdown parser does not expose as prose spans,
// including Vault tags and incomplete wiki targets.
func mixedSpacingInSyntax(line string, at int) bool {
	before := line[:at]
	if opener := strings.LastIndex(before, "[["); opener >= 0 && mixedSpacingUnescaped(line, opener) {
		if !strings.Contains(before[opener:], "]]") && !strings.Contains(before[opener:], "|") {
			return true
		}
	}
	for _, markers := range [][2]string{{`\(`, `\)`}, {`\[`, `\]`}} {
		if opener := strings.LastIndex(before, markers[0]); opener >= 0 &&
			mixedSpacingUnescaped(line, opener) && opener > strings.LastIndex(before, markers[1]) {
			return true
		}
	}
	// The matching reference definition can sit outside the parsed excerpt.
	if opener := strings.LastIndex(before, "]["); opener >= 0 && strings.Contains(before[:opener], "[") &&
		!strings.Contains(before[opener+2:], "]") {
		return true
	}
	trimmed := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(trimmed, "[") {
		if end := strings.IndexByte(trimmed, ']'); end > 1 && strings.HasPrefix(trimmed[end:], "]:") {
			return true
		}
	}

	tagStart := strings.LastIndexFunc(before, func(r rune) bool { return !mixedSpacingTagRune(r) })
	if tagStart >= 0 && before[tagStart] == '#' && mixedSpacingUnescaped(line, tagStart) {
		r, _ := utf8.DecodeLastRuneInString(before[:tagStart])
		if r != '#' && !mixedSpacingTagRune(r) {
			return true
		}
	}
	tokenStart := 0
	if space := strings.LastIndexFunc(before, unicode.IsSpace); space >= 0 {
		_, width := utf8.DecodeRuneInString(before[space:])
		tokenStart = space + width
	}
	token := strings.TrimLeft(before[tokenStart:], "<([\"'")
	return strings.Contains(token, "://") || strings.HasPrefix(token, "www.") || strings.HasPrefix(token, "mailto:")
}

func mixedSpacingTagRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || r == '_' || r == '-' || r == '/'
}

func mixedSpacingUnescaped(text string, at int) bool {
	i := at
	for i > 0 && text[i-1] == '\\' {
		i--
	}
	return (at-i)%2 == 0
}
