package latexsuite

import (
	"slices"
	"strconv"
	"strings"
)

type parsedTemplate struct {
	text  string
	stops []int // byte offsets into text in traversal order
}

type stopEntry struct {
	index  int
	offset int
}

// parseTemplate turns a TextMate snippet template emitted by mdshortcuts into
// flat replacement text plus ordered caret/tab-stop byte offsets.
func parseTemplate(tpl string) parsedTemplate {
	var out strings.Builder
	var stops []stopEntry

	for i := 0; i < len(tpl); {
		if tpl[i] == '\\' && i+1 < len(tpl) && strings.ContainsRune(`$}\`, rune(tpl[i+1])) {
			out.WriteByte(tpl[i+1])
			i += 2
			continue
		}
		if tpl[i] == '$' {
			if idx, def, next, ok := parsePlaceholder(tpl, i); ok {
				if def != "" {
					out.WriteString(def)
				}
				stops = append(stops, stopEntry{index: idx, offset: out.Len()})
				i = next
				continue
			}
		}
		out.WriteByte(tpl[i])
		i++
	}

	text := out.String()
	if len(stops) == 0 {
		return parsedTemplate{text: text}
	}

	// Sort stops by TextMate stop index (1, 2, ..., with 0 last).
	slices.SortStableFunc(stops, func(a, b stopEntry) int {
		ai, bi := a.index, b.index
		if ai == 0 {
			ai = 1 << 30
		}
		if bi == 0 {
			bi = 1 << 30
		}
		return ai - bi
	})

	var offsets []int
	seenIdx := map[int]bool{}
	for _, s := range stops {
		if seenIdx[s.index] {
			continue
		}
		seenIdx[s.index] = true
		offsets = append(offsets, s.offset)
	}
	// If the final stop is before the end of the expansion (e.g. \frac{$1}{$2}),
	// add an exit stop at the end of the expanded text so Tab steps cleanly out.
	if len(offsets) > 0 && offsets[len(offsets)-1] < len(text) {
		offsets = append(offsets, len(text))
	}
	return parsedTemplate{text: text, stops: offsets}
}

func parsePlaceholder(s string, at int) (index int, def string, next int, ok bool) {
	if at+1 >= len(s) {
		return 0, "", at, false
	}
	if s[at+1] != '{' {
		end := at + 1
		for end < len(s) && s[end] >= '0' && s[end] <= '9' {
			end++
		}
		if end == at+1 {
			return 0, "", at, false
		}
		n, err := strconv.Atoi(s[at+1 : end])
		if err != nil {
			return 0, "", at, false
		}
		return n, "", end, true
	}

	j := at + 2
	numStart := j
	for j < len(s) && s[j] >= '0' && s[j] <= '9' {
		j++
	}
	if j == numStart || j >= len(s) {
		return 0, "", at, false
	}
	n, err := strconv.Atoi(s[numStart:j])
	if err != nil {
		return 0, "", at, false
	}
	if s[j] == '}' {
		return n, "", j + 1, true
	}
	if s[j] != ':' {
		return 0, "", at, false
	}
	j++
	var b strings.Builder
	depth := 0
	for j < len(s) {
		if s[j] == '\\' && j+1 < len(s) && strings.ContainsRune(`$}\`, rune(s[j+1])) {
			b.WriteByte(s[j+1])
			j += 2
			continue
		}
		if s[j] == '{' {
			depth++
		} else if s[j] == '}' {
			if depth == 0 {
				return n, b.String(), j + 1, true
			}
			depth--
		}
		b.WriteByte(s[j])
		j++
	}
	return 0, "", at, false
}
