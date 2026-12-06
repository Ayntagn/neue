package mdshortcuts

import "strings"

// Mode classifies the Markdown editing context at a position.
type Mode uint8

const (
	TextMode Mode = iota
	InlineMathMode
	BlockMathMode
	CodeMode
)

func (s Scope) allows(current Mode) bool {
	switch s {
	case Any:
		return current != CodeMode
	case Text:
		return current == TextMode
	case Math:
		return current == InlineMathMode || current == BlockMathMode
	case InlineMath:
		return current == InlineMathMode
	case BlockMath:
		return current == BlockMathMode
	default:
		return false
	}
}

// ModeAt classifies the Markdown context at byte offset start using streamed
// chunks before lineStart so callers do not need to flatten the document.
func ModeAt(chunks func(start, end int, yield func(string) bool), lineStart int, lineBefore, contents, lineAfter string) Mode {
	return markdownModeChunks(chunks, lineStart, lineBefore, contents, lineAfter)
}

type modeScanner struct {
	math        Mode
	inlineCode  int
	fenceLength int
	fence       byte
	mathFence   bool
}

func (s *modeScanner) scanPriorLine(line string) {
	if marker, length, tail := fenceMarker(line); length >= 3 {
		if s.fence == 0 && s.math != BlockMathMode && s.inlineCode == 0 && (marker != '`' || !strings.ContainsRune(tail, '`')) {
			s.fence, s.fenceLength, s.mathFence = marker, length, isMathFenceInfo(tail)
			return
		}
		if s.fence == marker && length >= s.fenceLength && strings.TrimSpace(tail) == "" {
			s.fence, s.mathFence = 0, false
			return
		}
	}
	if s.fence != 0 {
		return
	}
	if strings.TrimSpace(line) == "" && s.math != BlockMathMode {
		s.inlineCode = 0
	}
	if !strings.ContainsAny(line, "`$") {
		return
	}
	for i := 0; i < len(line); {
		mark := line[i]
		if mark == '\\' && s.inlineCode == 0 && i+1 < len(line) {
			i += 2
			continue
		}
		if mark != '`' && mark != '$' {
			i++
			continue
		}
		end := i + runLength(line[i:], mark)
		count := end - i
		switch {
		case mark == '`' && s.math == TextMode:
			s.inlineCode = toggleCodeSpan(s.inlineCode, count)
		case mark == '$' && s.inlineCode == 0:
			switch {
			case count == 1 && s.math == TextMode:
				if close := inlineMathClose(line, i); close >= 0 {
					end = close + 1
				}
			case count == 2 && s.math == TextMode:
				s.math = BlockMathMode
			case count == 2 && s.math == BlockMathMode:
				s.math = TextMode
			}
		}
		i = end
	}
}

func (s *modeScanner) scanCurrentLine(lineBefore, contents, lineAfter string) Mode {
	line := lineBefore
	if marker, length, tail := fenceMarker(line); length >= 3 {
		if s.fence == 0 && s.math != BlockMathMode && s.inlineCode == 0 && (marker != '`' || !strings.ContainsRune(tail, '`')) {
			s.fence, s.fenceLength, s.mathFence = marker, length, isMathFenceInfo(tail)
			return CodeMode
		}
		if s.fence == marker && length >= s.fenceLength && strings.TrimSpace(tail) == "" {
			s.fence, s.mathFence = 0, false
			return s.math
		}
	}
	if s.fence != 0 {
		if s.mathFence {
			return BlockMathMode
		}
		return CodeMode
	}
	boundary := len(line)
	if strings.ContainsRune(line, '$') {
		if first, _, multiline := strings.Cut(contents, "\n"); multiline {
			line += first
		} else {
			tail, _, _ := strings.Cut(lineAfter, "\n")
			line = line + contents + tail
		}
	}
	for i := 0; i < boundary; {
		mark := line[i]
		if mark == '\\' && s.inlineCode == 0 && i+1 < len(line) {
			i += 2
			continue
		}
		if mark != '`' && mark != '$' {
			i++
			continue
		}
		end := i + runLength(line[i:], mark)
		count := end - i
		switch {
		case mark == '`' && s.math == TextMode:
			s.inlineCode = toggleCodeSpan(s.inlineCode, count)
		case mark == '$' && s.inlineCode == 0:
			switch {
			case count == 1 && s.math == TextMode:
				if close := inlineMathClose(line, i); close >= 0 {
					if close >= boundary {
						return InlineMathMode
					}
					end = close + 1
				}
			case count == 2 && s.math == TextMode:
				s.math = BlockMathMode
			case count == 2 && s.math == BlockMathMode:
				s.math = TextMode
			}
		}
		i = end
	}
	if s.fence != 0 || s.inlineCode != 0 {
		return CodeMode
	}
	return s.math
}

func markdownModeChunks(chunks func(start, end int, yield func(string) bool), lineStart int, lineBefore, contents, lineAfter string) Mode {
	var scanner modeScanner
	if lineStart > 0 && chunks != nil {
		var carry string
		chunks(0, lineStart, func(chunk string) bool {
			for chunk != "" {
				nl := strings.IndexByte(chunk, '\n')
				if nl < 0 {
					carry += chunk
					return true
				}
				if carry != "" {
					scanner.scanPriorLine(carry + chunk[:nl])
					carry = ""
				} else {
					scanner.scanPriorLine(chunk[:nl])
				}
				chunk = chunk[nl+1:]
			}
			return true
		})
		if carry != "" {
			scanner.scanPriorLine(carry)
		}
	}
	return scanner.scanCurrentLine(lineBefore, contents, lineAfter)
}

// markdownMode classifies the start of the trigger. Inline math needs a
// closing dollar on the same line. An open display block still counts while typing.
func markdownMode(prefix, contents, suffix string) Mode {
	lineStart := strings.LastIndexByte(prefix, '\n') + 1
	var scanner modeScanner
	prior := prefix[:lineStart]
	for prior != "" {
		line, rest, _ := strings.Cut(prior, "\n")
		prior = rest
		scanner.scanPriorLine(line)
	}
	return scanner.scanCurrentLine(prefix[lineStart:], contents, suffix)
}

func inlineMathClose(line string, open int) int {
	if open+1 == len(line) || mathDelimiterSpace(line[open+1]) {
		return -1
	}
	codeTicks := 0
	for i := open + 1; i < len(line); i++ {
		switch line[i] {
		case '\\':
			if codeTicks == 0 {
				i++
			}
		case '`':
			count := runLength(line[i:], '`')
			codeTicks = toggleCodeSpan(codeTicks, count)
			i += count - 1
		case '$':
			// An unrelated opening dollar, a dollar inside code, or a display
			// delimiter cannot close this span.
			if codeTicks != 0 || mathDelimiterSpace(line[i-1]) {
				return -1
			}
			if i+1 < len(line) && (line[i+1] == '$' || (line[i+1] >= '0' && line[i+1] <= '9')) {
				return -1
			}
			return i
		}
	}
	return -1
}

func mathDelimiterSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\r'
}

func toggleCodeSpan(open, count int) int {
	if open == count {
		return 0
	}
	if open == 0 {
		return count
	}
	return open
}

func fenceMarker(line string) (byte, int, string) {
	trimmed := line
	for {
		next := strings.TrimLeft(trimmed, " ")
		if len(trimmed)-len(next) > 3 {
			return 0, 0, ""
		}
		if len(next) > 0 && next[0] == '>' {
			trimmed = next[1:]
			if len(trimmed) > 0 && trimmed[0] == ' ' {
				trimmed = trimmed[1:]
			}
			continue
		}
		trimmed = next
		break
	}
	if len(trimmed) == 0 || trimmed[0] != '`' && trimmed[0] != '~' {
		return 0, 0, ""
	}
	marker := trimmed[0]
	count := runLength(trimmed, marker)
	return marker, count, trimmed[count:]
}

func isMathFenceInfo(tail string) bool {
	info := strings.TrimSpace(tail)
	if info == "" {
		return false
	}
	if i := strings.IndexAny(info, " \t{,"); i >= 0 {
		info = info[:i]
	}
	switch strings.ToLower(info) {
	case "latex", "tex", "math":
		return true
	default:
		return false
	}
}

func runLength(text string, mark byte) int {
	count := 0
	for count < len(text) && text[count] == mark {
		count++
	}
	return count
}
