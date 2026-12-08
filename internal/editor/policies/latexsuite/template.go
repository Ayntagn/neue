package latexsuite

import (
	"slices"
	"strconv"
	"strings"
)

type stopRange struct {
	from, to int // byte offsets into text; from < to pre-selects default text
}

type parsedTemplate struct {
	text  string
	stops []stopRange // in traversal order
}

type stopEntry struct {
	index    int
	from, to int
}

// parseTemplate turns a TextMate snippet template emitted by mdshortcuts into
// flat replacement text plus ordered caret/tab-stop byte ranges.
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
				start := out.Len()
				if def != "" {
					out.WriteString(def)
				}
				stops = append(stops, stopEntry{index: idx, from: start, to: out.Len()})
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

	var ranges []stopRange
	seenIdx := map[int]bool{}
	for _, s := range stops {
		if seenIdx[s.index] {
			continue
		}
		seenIdx[s.index] = true
		ranges = append(ranges, stopRange{from: s.from, to: s.to})
	}
	// If the final stop is before the end of the expansion (or selects default
	// text up to the end, e.g. \int_{a}^{b} \,\mathrm{d}x), add a collapsed exit
	// stop at the end of the expanded text so Tab accepts/steps cleanly out.
	// Skip for LaTeX \begin{...}...\end{...} environments so matrix Tab (&)
	// stays active inside the environment instead of jumping out.
	if len(ranges) > 0 && ranges[len(ranges)-1].from < len(text) && !strings.Contains(text, `\end{`) {
		ranges = append(ranges, stopRange{from: len(text), to: len(text)})
	}
	return parsedTemplate{text: text, stops: ranges}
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
