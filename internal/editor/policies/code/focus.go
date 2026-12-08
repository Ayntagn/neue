package code

import (
	"slices"
	"strconv"
	"strings"
)

// CodeFocusComment is the byte span within a code block's text of an inline
// `[!code focus]` or `[!code focus:N]` directive comment.
type CodeFocusComment struct {
	Line       int // 1-based line number
	Start, End int // byte offsets in text (covering leading separator space + comment)
	Count      int // focus count N (>= 1)
}

// CodeFocusResult holds the parsed focus and highlight state for a code block.
type CodeFocusResult struct {
	// HasFocus is true only when at least one line in the block is focused.
	// Ordinary code blocks (and blocks with only {1,3-5} highlights) have
	// HasFocus == false and receive zero mist.
	HasFocus bool
	// Focused marks 1-based focused line numbers (from fence focus=... or
	// inline [!code focus] comments).
	Focused map[int]bool
	// FenceFocused marks 1-based line numbers explicitly listed in the fence
	// info string's focus=... attribute.
	FenceFocused map[int]bool
	// Highlighted marks 1-based line numbers listed in VitePress/Shiki {1,3-5}
	// fence metadata (subtle line tint, no mist).
	Highlighted map[int]bool
	// Comments records each inline [!code focus] / [!code focus:N] comment span.
	Comments []CodeFocusComment
}

type lineSpan struct {
	start, end int // byte offsets in text excluding trailing '\n'
}

func splitLineSpans(text string) []lineSpan {
	var spans []lineSpan
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			spans = append(spans, lineSpan{start: start, end: i})
			start = i + 1
		}
	}
	spans = append(spans, lineSpan{start: start, end: len(text)})
	return spans
}

// ParseCodeFocus parses canonical fence metadata (`focus=5-6,9,18-19`),
// VitePress/Shiki highlight metadata (`{1,3-5}`), and inline comments
// (`[!code focus]` / `[!code focus:N]` in //, #, --, ;, /* */, <!-- -->).
func ParseCodeFocus(info, text string) CodeFocusResult {
	spans := splitLineSpans(text)
	numLines := len(spans)
	var res CodeFocusResult

	// 1. Parse unquoted tokens in fence info string.
	for _, tok := range scanInfoTokens(info) {
		raw := info[tok.start:tok.end]
		if len(raw) > 6 && strings.EqualFold(raw[:6], "focus=") {
			if res.FenceFocused == nil {
				res.FenceFocused = make(map[int]bool)
			}
			if parseLineRangeList(raw[6:], numLines, res.FenceFocused) {
				if res.Focused == nil {
					res.Focused = make(map[int]bool)
				}
				for ln := range res.FenceFocused {
					res.Focused[ln] = true
				}
			}
			continue
		}
		// VitePress/Shiki highlight syntax: `{1,3-5}` or `zig{1,3-5}`.
		if open := strings.IndexByte(raw, '{'); open >= 0 && strings.HasSuffix(raw, "}") {
			inner := raw[open+1 : len(raw)-1]
			tmp := make(map[int]bool)
			if parseLineRangeList(inner, numLines, tmp) {
				if res.Highlighted == nil {
					res.Highlighted = make(map[int]bool)
				}
				for ln := range tmp {
					res.Highlighted[ln] = true
				}
			}
		}
	}

	// 2. Parse inline `[!code focus]` and `[!code focus:N]` comments per line.
	for i, sp := range spans {
		lineNum := i + 1
		cs, ce, count, ok := parseInlineFocusComment(text[sp.start:sp.end])
		if !ok {
			continue
		}
		res.Comments = append(res.Comments, CodeFocusComment{
			Line:  lineNum,
			Start: sp.start + cs,
			End:   sp.start + ce,
			Count: count,
		})
		if res.Focused == nil {
			res.Focused = make(map[int]bool)
		}
		limit := min(lineNum+count-1, numLines)
		for ln := lineNum; ln <= limit; ln++ {
			res.Focused[ln] = true
		}
	}

	res.HasFocus = len(res.Focused) > 0
	return res
}

type infoToken struct {
	start, end int
}

// scanInfoTokens splits a fence info string into whitespace-separated tokens
// while keeping quoted substrings ("..." and '...') intact so `title="focus=1"`
// is never mistaken for a focus attribute.
func scanInfoTokens(info string) []infoToken {
	var out []infoToken
	n := len(info)
	i := 0
	for i < n {
		for i < n && (info[i] == ' ' || info[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		var quote byte
		for i < n {
			c := info[i]
			if quote != 0 {
				if c == '\\' && i+1 < n {
					i += 2
					continue
				}
				if c == quote {
					quote = 0
				}
				i++
				continue
			}
			if c == ' ' || c == '\t' {
				break
			}
			if c == '"' || c == '\'' {
				quote = c
			}
			i++
		}
		out = append(out, infoToken{start: start, end: i})
	}
	return out
}

// parseLineRangeList parses a comma-separated list of 1-based line numbers and
// ranges (e.g. "5-6,9,18-19"). Returns true iff the string is non-empty and
// every element is syntactically valid. Out-of-bounds line numbers (> maxLine)
// are clamped cleanly when maxLine > 0; if maxLine == 0 no upper bound is
// applied (used when reading/editing fence metadata).
func parseLineRangeList(s string, maxLine int, out map[int]bool) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	parts := strings.Split(s, ",")
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return false
		}
		if loStr, hiStr, hasDash := strings.Cut(part, "-"); hasDash {
			lo, ok1 := parsePositiveInt(strings.TrimSpace(loStr))
			hi, ok2 := parsePositiveInt(strings.TrimSpace(hiStr))
			if !ok1 || !ok2 || hi < lo {
				return false
			}
			if maxLine > 0 {
				if lo > maxLine {
					continue
				}
				if hi > maxLine {
					hi = maxLine
				}
			}
			for ln := lo; ln <= hi; ln++ {
				out[ln] = true
			}
		} else {
			ln, ok := parsePositiveInt(part)
			if !ok {
				return false
			}
			if maxLine > 0 && ln > maxLine {
				continue
			}
			out[ln] = true
		}
	}
	return true
}

func parsePositiveInt(s string) (int, bool) {
	if s == "" {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	v, err := strconv.Atoi(s)
	return v, err == nil && v >= 1
}

// parseInlineFocusComment detects a trailing `[!code focus]` or
// `[!code focus:N]` comment on a single line (without '\n') across supported
// comment styles: //, #, --, ;, /* ... */, and <!-- ... -->.
func parseInlineFocusComment(line string) (start, end, count int, ok bool) {
	const needle = "[!code focus"
	trimmed := strings.TrimRight(line, " \t")
	idx := strings.LastIndex(trimmed, needle)
	if idx < 0 {
		return 0, 0, 0, false
	}
	pos := idx + len(needle)
	if pos >= len(trimmed) {
		return 0, 0, 0, false
	}
	count = 1
	switch trimmed[pos] {
	case ']':
		pos++
	case ':':
		pos++
		numStart := pos
		for pos < len(trimmed) && trimmed[pos] >= '0' && trimmed[pos] <= '9' {
			pos++
		}
		if pos == numStart || pos >= len(trimmed) || trimmed[pos] != ']' {
			return 0, 0, 0, false
		}
		n, err := strconv.Atoi(trimmed[numStart:pos])
		if err != nil || n < 1 {
			return 0, 0, 0, false
		}
		count = n
		pos++
	default:
		return 0, 0, 0, false
	}

	tail := strings.TrimSpace(trimmed[pos:])
	before := strings.TrimRight(trimmed[:idx], " \t")

	openerStart := -1
	switch tail {
	case "":
		switch {
		case strings.HasSuffix(before, "//"):
			openerStart = len(before) - 2
		case strings.HasSuffix(before, "--"):
			openerStart = len(before) - 2
		case strings.HasSuffix(before, "#"):
			openerStart = len(before) - 1
		case strings.HasSuffix(before, ";"):
			openerStart = len(before) - 1
		default:
			return 0, 0, 0, false
		}
	case "*/":
		if !strings.HasSuffix(before, "/*") {
			return 0, 0, 0, false
		}
		openerStart = len(before) - 2
	case "-->":
		if !strings.HasSuffix(before, "<!--") {
			return 0, 0, 0, false
		}
		openerStart = len(before) - 4
	default:
		return 0, 0, 0, false
	}

	// Include leading horizontal space before the comment opener if there is
	// non-whitespace code before it on the line so hiding/removing the comment
	// leaves no trailing whitespace.
	spanStart := openerStart
	codeBefore := strings.TrimRight(line[:openerStart], " \t")
	if strings.TrimSpace(codeBefore) != "" {
		spanStart = len(codeBefore)
	}
	return spanStart, len(line), count, true
}

// formatFocusRanges compacts a set of 1-based line numbers into sorted ranges
// such as "5-6,9,18-19".
func formatFocusRanges(lines map[int]bool) string {
	if len(lines) == 0 {
		return ""
	}
	nums := make([]int, 0, len(lines))
	for ln := range lines {
		if ln >= 1 {
			nums = append(nums, ln)
		}
	}
	if len(nums) == 0 {
		return ""
	}
	slices.Sort(nums)
	var b strings.Builder
	for i := 0; i < len(nums); {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		lo := nums[i]
		hi := lo
		for i+1 < len(nums) && nums[i+1] == hi+1 {
			i++
			hi = nums[i]
		}
		b.WriteString(strconv.Itoa(lo))
		if hi > lo {
			b.WriteByte('-')
			b.WriteString(strconv.Itoa(hi))
		}
		i++
	}
	return b.String()
}

// updateInfoFocus rewrites or inserts the canonical `focus=...` token in a
// code block's info string while preserving its language name and any other
// fence metadata. Passing an empty lines set removes the `focus=...` token.
func updateInfoFocus(info string, lines map[int]bool) string {
	formatted := formatFocusRanges(lines)
	tokens := scanInfoTokens(info)
	var kept []string
	replaced := false
	for _, tok := range tokens {
		raw := info[tok.start:tok.end]
		if len(raw) >= 6 && strings.EqualFold(raw[:6], "focus=") {
			if !replaced && formatted != "" {
				kept = append(kept, "focus="+formatted)
				replaced = true
			}
			continue
		}
		kept = append(kept, raw)
	}
	if !replaced && formatted != "" {
		kept = append(kept, "focus="+formatted)
	}
	return strings.Join(kept, " ")
}
