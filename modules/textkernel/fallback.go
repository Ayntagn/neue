package textkernel

import (
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	defaultOnce   sync.Once
	defaultKernel Kernel
	defaultNative bool
)

func getDefaultKernel() (Kernel, bool) {
	defaultOnce.Do(func() {
		k, isNative, err := OpenKernel()
		if err == nil {
			defaultKernel = k
			defaultNative = isNative
			return
		}
		defaultKernel = NewPureGoKernel()
		defaultNative = false
	})
	return defaultKernel, defaultNative
}

// OpenKernel returns the Zig native Kernel when available, falling back
// automatically to pure Go when native loading returns errors.ErrUnsupported.
func OpenKernel() (Kernel, bool, error) {
	k, err := NewKernel()
	if err == nil {
		return k, true, nil
	}
	if !errors.Is(err, errors.ErrUnsupported) {
		return nil, false, err
	}
	return NewPureGoKernel(), false, nil
}

// IsNative reports whether the Zig native implementation is active.
func IsNative() bool {
	_, isNative := getDefaultKernel()
	return isNative
}

// ParseCodeFocus parses fence meta (focus=5-6,9 and {1,3-5}) and scans code
// bytes in a single pass for inline [!code focus] / [!code focus:N] directives.
func ParseCodeFocus(info, code string) CodeFocusResult {
	k, _ := getDefaultKernel()
	res, err := k.ParseCodeFocus(info, code)
	if err != nil {
		res, _ = NewPureGoKernel().ParseCodeFocus(info, code)
	}
	return res
}

// BuildSineWave generates interleaved [x, y, ...] points for a smooth sine
// wave over [x0, x1] centered at baselineY, anchored to phase x0.
func BuildSineWave(x0, x1, baselineY, period, amplitude float32) []float32 {
	k, _ := getDefaultKernel()
	pts, err := k.BuildSineWave(x0, x1, baselineY, period, amplitude)
	if err != nil {
		pts, _ = NewPureGoKernel().BuildSineWave(x0, x1, baselineY, period, amplitude)
	}
	return pts
}

// LineStarts returns the 0-based byte offset of the start of each line in text.
func LineStarts(text string) []int32 {
	k, _ := getDefaultKernel()
	starts, err := k.LineStarts(text)
	if err != nil {
		starts, _ = NewPureGoKernel().LineStarts(text)
	}
	return starts
}

// CountLinesAndCJK computes line count, CJK character count, and word count.
func CountLinesAndCJK(text string) TextStats {
	k, _ := getDefaultKernel()
	stats, err := k.CountLinesAndCJK(text)
	if err != nil {
		stats, _ = NewPureGoKernel().CountLinesAndCJK(text)
	}
	return stats
}

// LineForOffset performs O(log N) binary search over a sorted LineStarts table
// to return the 0-based line index containing byte offset.
func LineForOffset(lineStarts []int32, offset int32) int32 {
	if len(lineStarts) == 0 || offset <= 0 {
		return 0
	}
	idx := sort.Search(len(lineStarts), func(i int) bool {
		return lineStarts[i] > offset
	})
	if idx <= 0 {
		return 0
	}
	return int32(idx - 1)
}

// NewPureGoKernel returns the pure-Go fallback implementation of Kernel.
func NewPureGoKernel() Kernel {
	return pureGoKernel{}
}

type pureGoKernel struct{}

func (pureGoKernel) ParseCodeFocus(info, code string) (CodeFocusResult, error) {
	return parseCodeFocusGo(info, code), nil
}

func (pureGoKernel) BuildSineWave(x0, x1, baselineY, period, amplitude float32) ([]float32, error) {
	return buildSineWaveGo(x0, x1, baselineY, period, amplitude), nil
}

func (pureGoKernel) LineStarts(text string) ([]int32, error) {
	return lineStartsGo(text), nil
}

func (pureGoKernel) CountLinesAndCJK(text string) (TextStats, error) {
	return countLinesAndCJKGo(text), nil
}

func countLogicalLinesGo(code string) int32 {
	if len(code) == 0 {
		return 0
	}
	effective := code
	if effective[len(effective)-1] == '\n' {
		effective = effective[:len(effective)-1]
	}
	lines := int32(1)
	for i := 0; i < len(effective); i++ {
		if effective[i] == '\n' {
			lines++
		}
	}
	return lines
}

func isSpaceOrTabGo(b byte) bool {
	return b == ' ' || b == '\t'
}

func isASCIIWhitespaceGo(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func parseRangeListGo(spec string, maxLine int32, out *[]int32) {
	if maxLine <= 0 {
		return
	}
	for _, rawPart := range strings.Split(spec, ",") {
		part := strings.Trim(rawPart, " \t\r\n")
		if part == "" {
			continue
		}
		if dash := strings.IndexByte(part, '-'); dash >= 0 {
			left := strings.Trim(part[:dash], " \t")
			right := strings.Trim(part[dash+1:], " \t")
			a, errA := strconv.ParseInt(left, 10, 64)
			b, errB := strconv.ParseInt(right, 10, 64)
			if errA != nil || errB != nil {
				continue
			}
			lo := max(min(a, b), 1)
			hi := min(max(a, b), int64(maxLine))
			for ln := lo; ln <= hi; ln++ {
				*out = append(*out, int32(ln))
			}
		} else {
			v, err := strconv.ParseInt(part, 10, 64)
			if err != nil {
				continue
			}
			if v >= 1 && v <= int64(maxLine) {
				*out = append(*out, int32(v))
			}
		}
	}
}

func sortAndDedupeInt32Go(list []int32) []int32 {
	if len(list) == 0 {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i] < list[j] })
	write := 1
	for read := 1; read < len(list); read++ {
		if list[read] != list[write-1] {
			list[write] = list[read]
			write++
		}
	}
	return list[:write]
}

type directiveMatchGo struct {
	spanStart int32
	spanEnd   int32
	count     int32
}

func matchInlineDirectiveGo(line string, lineBaseOffset int) (directiveMatchGo, bool) {
	const marker = "[!code focus"
	tagPos := strings.Index(line, marker)
	if tagPos < 0 {
		return directiveMatchGo{}, false
	}
	after := tagPos + len(marker)
	if after >= len(line) {
		return directiveMatchGo{}, false
	}

	count := int32(1)
	if line[after] == ']' {
		after++
	} else if line[after] == ':' {
		after++
		numStart := after
		for after < len(line) && line[after] >= '0' && line[after] <= '9' {
			after++
		}
		if after == numStart || after >= len(line) || line[after] != ']' {
			return directiveMatchGo{}, false
		}
		parsed, err := strconv.ParseInt(line[numStart:after], 10, 64)
		if err != nil || parsed < 1 {
			return directiveMatchGo{}, false
		}
		if parsed > 1_000_000 {
			parsed = 1_000_000
		}
		count = int32(parsed)
		after++
	} else {
		return directiveMatchGo{}, false
	}

	pre := tagPos
	for pre > 0 && isSpaceOrTabGo(line[pre-1]) {
		pre--
	}

	var commentStart, commentEnd int
	switch {
	case pre >= 4 && line[pre-4:pre] == "<!--":
		closePos := after
		for closePos < len(line) && isSpaceOrTabGo(line[closePos]) {
			closePos++
		}
		if closePos+3 > len(line) || line[closePos:closePos+3] != "-->" {
			return directiveMatchGo{}, false
		}
		commentStart = pre - 4
		commentEnd = closePos + 3
		for commentEnd < len(line) && isSpaceOrTabGo(line[commentEnd]) {
			commentEnd++
		}
	case pre >= 2 && line[pre-2:pre] == "/*":
		closePos := after
		for closePos < len(line) && isSpaceOrTabGo(line[closePos]) {
			closePos++
		}
		if closePos+2 > len(line) || line[closePos:closePos+2] != "*/" {
			return directiveMatchGo{}, false
		}
		commentStart = pre - 2
		commentEnd = closePos + 2
		for commentEnd < len(line) && isSpaceOrTabGo(line[commentEnd]) {
			commentEnd++
		}
	case pre >= 2 && (line[pre-2:pre] == "//" || line[pre-2:pre] == "--"):
		tail := after
		for tail < len(line) && isSpaceOrTabGo(line[tail]) {
			tail++
		}
		if tail != len(line) {
			return directiveMatchGo{}, false
		}
		commentStart = pre - 2
		commentEnd = len(line)
	case pre >= 1 && (line[pre-1] == '#' || line[pre-1] == ';'):
		tail := after
		for tail < len(line) && isSpaceOrTabGo(line[tail]) {
			tail++
		}
		if tail != len(line) {
			return directiveMatchGo{}, false
		}
		commentStart = pre - 1
		commentEnd = len(line)
	default:
		return directiveMatchGo{}, false
	}

	spanStart := commentStart
	for spanStart > 0 && isSpaceOrTabGo(line[spanStart-1]) {
		spanStart--
	}
	return directiveMatchGo{
		spanStart: int32(lineBaseOffset + spanStart),
		spanEnd:   int32(lineBaseOffset + commentEnd),
		count:     count,
	}, true
}

func parseCodeFocusGo(info, code string) CodeFocusResult {
	lineCount := countLogicalLinesGo(code)
	if lineCount == 0 {
		return CodeFocusResult{}
	}

	var focusList []int32
	var highlightList []int32
	var spans []ByteSpan

	idx := 0
	for idx < len(info) {
		for idx < len(info) && isASCIIWhitespaceGo(info[idx]) {
			idx++
		}
		if idx >= len(info) {
			break
		}
		if info[idx] == '{' {
			if relClose := strings.IndexByte(info[idx+1:], '}'); relClose >= 0 {
				closeIdx := idx + 1 + relClose
				parseRangeListGo(info[idx+1:closeIdx], lineCount, &highlightList)
				idx = closeIdx + 1
				continue
			}
		}
		tokStart := idx
		for idx < len(info) && !isASCIIWhitespaceGo(info[idx]) {
			idx++
		}
		tok := info[tokStart:idx]
		if len(tok) > 6 && strings.EqualFold(tok[:6], "focus=") {
			parseRangeListGo(tok[6:], lineCount, &focusList)
		} else if len(tok) >= 3 && tok[0] == '{' && tok[len(tok)-1] == '}' {
			parseRangeListGo(tok[1:len(tok)-1], lineCount, &highlightList)
		}
	}

	pos := 0
	lineNo := int32(1)
	for pos < len(code) {
		relNL := strings.IndexByte(code[pos:], '\n')
		rawEnd := len(code)
		if relNL >= 0 {
			rawEnd = pos + relNL
		}
		lineEnd := rawEnd
		if lineEnd > pos && code[lineEnd-1] == '\r' {
			lineEnd--
		}
		line := code[pos:lineEnd]
		if m, ok := matchInlineDirectiveGo(line, pos); ok {
			spans = append(spans, ByteSpan{Start: m.spanStart, End: m.spanEnd})
			endLine := min(lineNo+m.count-1, lineCount)
			for ln := lineNo; ln <= endLine; ln++ {
				focusList = append(focusList, ln)
			}
		}
		if relNL >= 0 {
			pos = rawEnd + 1
			if pos >= len(code) {
				break
			}
			lineNo++
		} else {
			break
		}
	}

	return CodeFocusResult{
		FocusLines:     sortAndDedupeInt32Go(focusList),
		HighlightLines: sortAndDedupeInt32Go(highlightList),
		DirectiveSpans: spans,
	}
}

func isFiniteF32Go(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func buildSineWaveGo(x0, x1, baselineY, period, amplitude float32) []float32 {
	if !isFiniteF32Go(x0) || !isFiniteF32Go(x1) || !isFiniteF32Go(baselineY) || !isFiniteF32Go(period) || !isFiniteF32Go(amplitude) {
		return nil
	}
	if !(x1 > x0) || !(period > 0) {
		return nil
	}
	span := float64(x1) - float64(x0)
	step := math.Max(float64(period)/8.0, 0.5)
	if math.IsNaN(span) || math.IsInf(span, 0) || math.IsNaN(step) || math.IsInf(step, 0) || !(step > 0) {
		return nil
	}
	const maxSteps = 65536
	const maxSamples = maxSteps + 1
	rawSamples := math.Ceil(span/step) + 1.0
	if math.IsNaN(rawSamples) || math.IsInf(rawSamples, 0) {
		return nil
	}
	if rawSamples < 2.0 {
		rawSamples = 2.0
	}
	if rawSamples > float64(maxSamples) {
		rawSamples = float64(maxSamples)
	}
	numPoints := int(rawSamples)
	nSteps := numPoints - 1
	out := make([]float32, numPoints*2)
	omega := (2.0 * math.Pi) / float64(period)
	x0F64 := float64(x0)
	baseF64 := float64(baselineY)
	ampF64 := float64(amplitude)

	for i := 0; i < numPoints; i++ {
		var dx float64
		var x float32
		if i == nSteps {
			dx = span
			x = x1
		} else {
			dx = math.Min(float64(i)*step, span)
			x = float32(x0F64 + dx)
		}
		y := float32(baseF64 + ampF64*math.Sin(omega*dx))
		out[i*2] = x
		out[i*2+1] = y
	}
	return out
}

func lineStartsGo(text string) []int32 {
	nlCount := strings.Count(text, "\n")
	out := make([]int32, nlCount+1)
	out[0] = 0
	write := 1
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			out[write] = int32(i + 1)
			write++
		}
	}
	return out
}

func isCJKCodepointGo(cp rune) bool {
	return (cp >= 0x4E00 && cp <= 0x9FFF) ||
		(cp >= 0x3400 && cp <= 0x4DBF) ||
		(cp >= 0xF900 && cp <= 0xFAFF) ||
		(cp >= 0x3040 && cp <= 0x30FF) ||
		(cp >= 0xAC00 && cp <= 0xD7AF)
}

func isNonASCIIWordCodepointGo(cp rune) bool {
	return (cp >= 0x00C0 && cp <= 0x02AF && cp != 0x00D7 && cp != 0x00F7) ||
		(cp >= 0x0370 && cp <= 0x052F) ||
		(cp >= 0x0590 && cp <= 0x06FF) ||
		(cp >= 0x0900 && cp <= 0x0E7F) ||
		(cp >= 0x1E00 && cp <= 0x1FFF)
}

func countLinesAndCJKGo(text string) TextStats {
	if len(text) == 0 {
		return TextStats{}
	}
	var lines, cjk, words int32
	lines = 1
	inWord := false
	for i := 0; i < len(text); {
		b := text[i]
		if b < 0x80 {
			if b == '\n' {
				lines++
				inWord = false
			} else if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
				if !inWord {
					words++
					inWord = true
				}
			} else {
				inWord = false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(text[i:])
		if r == utf8.RuneError && size == 1 {
			inWord = false
			i++
			continue
		}
		if isCJKCodepointGo(r) {
			cjk++
			words++
			inWord = false
		} else if isNonASCIIWordCodepointGo(r) {
			if !inWord {
				words++
				inWord = true
			}
		} else {
			inWord = false
		}
		i += size
	}
	return TextStats{
		LineCount: lines,
		CJKCount:  cjk,
		WordCount: words,
	}
}
