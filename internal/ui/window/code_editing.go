package window

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
)

func codeIndentUnit(useTabs bool, tabSize int) string {
	if useTabs {
		return "\t"
	}
	if tabSize <= 0 {
		tabSize = 4
	}
	return strings.Repeat(" ", tabSize)
}

// codeLineByteStarts returns the byte offset of the start of each line in text.
func codeLineByteStarts(text string) []int {
	starts := []int{0}
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			starts = append(starts, i+1)
		}
	}
	return starts
}

// codeLineRuneRange returns the inclusive-start, exclusive-end rune offsets of
// the line containing runeOffset (excluding the trailing '\n').
func codeLineRuneRange(runes []rune, runeOffset int) (start, end int) {
	if runeOffset < 0 {
		runeOffset = 0
	}
	if runeOffset > len(runes) {
		runeOffset = len(runes)
	}
	start = runeOffset
	for start > 0 && runes[start-1] != '\n' {
		start--
	}
	end = runeOffset
	for end < len(runes) && runes[end] != '\n' {
		end++
	}
	return start, end
}

// codeOffsetForLineCol converts 1-based (line, col) into a clamped rune offset.
func codeOffsetForLineCol(text string, line, col int) int {
	if line <= 1 {
		line = 1
	}
	if col <= 1 {
		col = 1
	}
	curLine := 1
	runeIdx := 0
	for _, r := range text {
		if curLine == line {
			break
		}
		runeIdx++
		if r == '\n' {
			curLine++
		}
	}
	// Advance col-1 runes within the target line without crossing '\n'.
	runes := []rune(text)
	if runeIdx > len(runes) {
		return len(runes)
	}
	target := runeIdx
	for step := 1; step < col && target < len(runes) && runes[target] != '\n'; step++ {
		target++
	}
	return target
}

// codeLineColForOffset returns 1-based (line, col) for rune offset in text.
func codeLineColForOffset(text string, offset int) (line, col int) {
	if offset < 0 {
		offset = 0
	}
	line, col = 1, 1
	i := 0
	for _, r := range text {
		if i >= offset {
			break
		}
		if r == '\n' {
			line++
			col = 1
		} else {
			col++
		}
		i++
	}
	return line, col
}

// codeEditNewLine inserts a newline with smart indentation (carrying leading
// whitespace, adding one level after '{'/'('/'[' or trailing ':', and
// expanding empty bracket pairs onto an indented middle line).
func codeEditNewLine(buf *ui.TextBuffer, start, end int, useTabs bool, tabSize int) (int, int) {
	if start > end {
		start, end = end, start
	}
	runes := []rune(buf.String())
	lineStart, _ := codeLineRuneRange(runes, start)

	indentEnd := lineStart
	for indentEnd < start && (runes[indentEnd] == ' ' || runes[indentEnd] == '\t') {
		indentEnd++
	}
	baseIndent := string(runes[lineStart:indentEnd])

	// Check last non-space rune before start on the current line.
	prevIdx := start - 1
	for prevIdx >= lineStart && (runes[prevIdx] == ' ' || runes[prevIdx] == '\t') {
		prevIdx--
	}
	var prevRune rune
	if prevIdx >= lineStart {
		prevRune = runes[prevIdx]
	}

	var nextRune rune
	if end < len(runes) {
		nextRune = runes[end]
	}

	unit := codeIndentUnit(useTabs, tabSize)
	betweenBrackets := (prevRune == '{' && nextRune == '}') ||
		(prevRune == '(' && nextRune == ')') ||
		(prevRune == '[' && nextRune == ']')

	if betweenBrackets {
		ins := "\n" + baseIndent + unit + "\n" + baseIndent
		buf.Replace(start, end, ins)
		caret := start + 1 + utf8.RuneCountInString(baseIndent) + utf8.RuneCountInString(unit)
		return caret, caret
	}

	extra := ""
	if prevRune == '{' || prevRune == '(' || prevRune == '[' || prevRune == ':' {
		extra = unit
	}
	ins := "\n" + baseIndent + extra
	buf.Replace(start, end, ins)
	caret := start + utf8.RuneCountInString(ins)
	return caret, caret
}

// codeEditIndent handles Tab (indent) and Shift+Tab (unindent) for single
// caret or multi-line selections.
func codeEditIndent(buf *ui.TextBuffer, start, end int, unindent, useTabs bool, tabSize int) (int, int) {
	if start > end {
		start, end = end, start
	}
	unit := codeIndentUnit(useTabs, tabSize)
	unitRunes := utf8.RuneCountInString(unit)
	if tabSize <= 0 {
		tabSize = 4
	}

	// Single caret Tab without selection -> insert indent unit at caret.
	if !unindent && start == end {
		buf.Replace(start, end, unit)
		return start + unitRunes, start + unitRunes
	}

	runes := []rune(buf.String())
	blockStart, _ := codeLineRuneRange(runes, start)
	endProbe := end
	if end > start && end > 0 && end <= len(runes) && runes[end-1] == '\n' {
		endProbe = end - 1
	}
	_, blockEnd := codeLineRuneRange(runes, endProbe)

	segment := string(runes[blockStart:blockEnd])
	lines := strings.Split(segment, "\n")
	var out strings.Builder
	firstDelta := 0
	totalDelta := 0
	for i, line := range lines {
		if i > 0 {
			out.WriteByte('\n')
		}
		if !unindent {
			out.WriteString(unit)
			out.WriteString(line)
			if i == 0 {
				firstDelta = unitRunes
			}
			totalDelta += unitRunes
			continue
		}
		removed := 0
		if strings.HasPrefix(line, "\t") {
			line = line[1:]
			removed = 1
		} else {
			for removed < tabSize && removed < len(line) && line[removed] == ' ' {
				removed++
			}
			line = line[removed:]
		}
		out.WriteString(line)
		if i == 0 {
			firstDelta = -removed
		}
		totalDelta -= removed
	}

	buf.Replace(blockStart, blockEnd, out.String())
	newStart := max(blockStart, start+firstDelta)
	newEnd := max(newStart, end+totalDelta)
	return newStart, newEnd
}

// codeCommentPrefix returns the single-line comment token for language.
func codeCommentPrefix(language string) string {
	switch strings.ToLower(language) {
	case "python", "ruby", "bash", "yaml", "toml", "ini", "make", "docker", "cmake", "nix", "elixir", "r", "julia", "perl", "powershell", "graphql", "hcl":
		return "#"
	case "sql", "lua", "haskell", "ada", "elm":
		return "--"
	case "lisp", "clojure", "scheme", "asm":
		return ";"
	case "tex", "matlab", "erlang", "prolog":
		return "%"
	default:
		return "//"
	}
}

// codeEditToggleComment toggles single-line comments across all touched lines.
func codeEditToggleComment(buf *ui.TextBuffer, start, end int, language string) (int, int) {
	if start > end {
		start, end = end, start
	}
	prefix := codeCommentPrefix(language)
	runes := []rune(buf.String())
	blockStart, _ := codeLineRuneRange(runes, start)
	endProbe := end
	if end > start && end > 0 && end <= len(runes) && runes[end-1] == '\n' {
		endProbe = end - 1
	}
	_, blockEnd := codeLineRuneRange(runes, endProbe)

	lines := strings.Split(string(runes[blockStart:blockEnd]), "\n")
	allCommented := true
	hasNonEmpty := false
	minIndent := -1
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" {
			continue
		}
		hasNonEmpty = true
		indent := len(line) - len(trimmed)
		if minIndent < 0 || indent < minIndent {
			minIndent = indent
		}
		if !strings.HasPrefix(trimmed, prefix) {
			allCommented = false
		}
	}
	if !hasNonEmpty {
		allCommented = false
		minIndent = 0
	}

	var out strings.Builder
	firstDelta := 0
	totalDelta := 0
	for i, line := range lines {
		if i > 0 {
			out.WriteByte('\n')
		}
		trimmed := strings.TrimLeft(line, " \t")
		if trimmed == "" && hasNonEmpty {
			out.WriteString(line)
			continue
		}
		var delta int
		if allCommented {
			indent := len(line) - len(trimmed)
			rest := strings.TrimPrefix(trimmed, prefix)
			removed := utf8.RuneCountInString(prefix)
			if strings.HasPrefix(rest, " ") {
				rest = rest[1:]
				removed++
			}
			out.WriteString(line[:indent])
			out.WriteString(rest)
			delta = -removed
		} else {
			cut := min(minIndent, len(line))
			ins := prefix + " "
			out.WriteString(line[:cut])
			out.WriteString(ins)
			out.WriteString(line[cut:])
			delta = utf8.RuneCountInString(ins)
		}
		if i == 0 {
			firstDelta = delta
		}
		totalDelta += delta
	}

	buf.Replace(blockStart, blockEnd, out.String())
	newStart := max(blockStart, start+firstDelta)
	newEnd := max(newStart, end+totalDelta)
	return newStart, newEnd
}

// codeEditMoveLines moves the selected line range up (delta < 0) or down (delta > 0).
func codeEditMoveLines(buf *ui.TextBuffer, start, end, delta int) (int, int, bool) {
	if delta == 0 {
		return start, end, false
	}
	if start > end {
		start, end = end, start
	}
	runes := []rune(buf.String())
	blockStart, _ := codeLineRuneRange(runes, start)
	endProbe := end
	if end > start && end > 0 && end <= len(runes) && runes[end-1] == '\n' {
		endProbe = end - 1
	}
	_, blockEnd := codeLineRuneRange(runes, endProbe)

	if delta < 0 {
		if blockStart == 0 {
			return start, end, false
		}
		prevStart, prevEnd := codeLineRuneRange(runes, blockStart-1)
		prevLen := prevEnd - prevStart + 1 // including '\n'
		swapped := string(runes[blockStart:blockEnd]) + "\n" + string(runes[prevStart:prevEnd])
		buf.Replace(prevStart, blockEnd, swapped)
		return start - prevLen, end - prevLen, true
	}

	if blockEnd >= len(runes) {
		return start, end, false
	}
	nextStart, nextEnd := codeLineRuneRange(runes, blockEnd+1)
	nextLen := nextEnd - nextStart + 1
	swapped := string(runes[nextStart:nextEnd]) + "\n" + string(runes[blockStart:blockEnd])
	buf.Replace(blockStart, nextEnd, swapped)
	return start + nextLen, end + nextLen, true
}

// codeEditAutoClose handles auto-closing brackets/quotes when typing open
// delimiters and skipping over existing closing delimiters.
func codeEditAutoClose(buf *ui.TextBuffer, start, end int, ch rune) (int, int, bool) {
	pairs := map[rune]rune{
		'(':  ')',
		'[':  ']',
		'{':  '}',
		'"':  '"',
		'\'': '\'',
		'`':  '`',
	}
	closers := map[rune]bool{')': true, ']': true, '}': true, '"': true, '\'': true, '`': true}

	if start > end {
		start, end = end, start
	}
	runes := []rune(buf.String())

	// Wrapping a non-empty selection in a pair.
	if closer, ok := pairs[ch]; ok && start < end {
		inner := string(runes[start:end])
		buf.Replace(start, end, string(ch)+inner+string(closer))
		return start + 1, end + 1, true
	}

	// Skip over an immediately following closing character.
	if closers[ch] && start == end && start < len(runes) && runes[start] == ch {
		if ch != '"' && ch != '\'' && ch != '`' || (start > 0 && runes[start-1] != '\\') {
			return start + 1, start + 1, true
		}
	}

	// Auto-close at caret when next rune is EOL, whitespace, or a closer.
	closer, ok := pairs[ch]
	if !ok || start != end {
		return start, end, false
	}
	if start < len(runes) {
		next := runes[start]
		if next != '\n' && !unicode.IsSpace(next) && next != ')' && next != ']' && next != '}' && next != ',' && next != ';' {
			return start, end, false
		}
	}
	if (ch == '"' || ch == '\'' || ch == '`') && start > 0 {
		prev := runes[start-1]
		if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '\\' {
			return start, end, false
		}
	}
	buf.Replace(start, end, string(ch)+string(closer))
	return start + 1, start + 1, true
}

// codeEditBackspacePair removes both characters of an empty pair when
// pressing Backspace right between them.
func codeEditBackspacePair(buf *ui.TextBuffer, start, end int) (int, int, bool) {
	if start != end || start <= 0 {
		return start, end, false
	}
	runes := []rune(buf.String())
	if start >= len(runes) {
		return start, end, false
	}
	prev, next := runes[start-1], runes[start]
	isPair := (prev == '(' && next == ')') ||
		(prev == '[' && next == ']') ||
		(prev == '{' && next == '}') ||
		(prev == '"' && next == '"') ||
		(prev == '\'' && next == '\'') ||
		(prev == '`' && next == '`')
	if !isPair {
		return start, end, false
	}
	buf.Replace(start-1, start+1, "")
	return start - 1, start - 1, true
}

// codeFindMatches returns all non-overlapping rune offset pairs matching query.
func codeFindMatches(text, query string, caseSensitive bool) [][2]int {
	if query == "" || text == "" {
		return nil
	}
	hay := text
	needle := query
	if !caseSensitive {
		hay = strings.ToLower(text)
		needle = strings.ToLower(query)
	}
	if len(needle) == 0 {
		return nil
	}
	needleRunes := utf8.RuneCountInString(needle)
	var matches [][2]int
	bytePos := 0
	runePos := 0
	for bytePos < len(hay) {
		idx := strings.Index(hay[bytePos:], needle)
		if idx < 0 {
			break
		}
		runePos += utf8.RuneCountInString(hay[bytePos : bytePos+idx])
		matches = append(matches, [2]int{runePos, runePos + needleRunes})
		bytePos += idx + len(needle)
		runePos += needleRunes
	}
	return matches
}
