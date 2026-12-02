package workspace

import "unicode"

type TextMetrics struct {
	Words          int
	Characters     int
	ReadingMinutes int
}

// MeasureText counts the Markdown draft. ReadingMinutes is an estimate.
func MeasureText(markdown string) TextMetrics {
	var metrics TextMetrics
	inWord := false
	for _, r := range markdown {
		metrics.Characters++
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_':
			if !inWord {
				metrics.Words++
				inWord = true
			}
		case !unicode.IsMark(r):
			inWord = false
		}
	}
	metrics.ReadingMinutes = readingMinutes(metrics.Words)
	return metrics
}

func readingMinutes(words int) int {
	const wordsPerMinute = 200
	return max(1, (words+wordsPerMinute-1)/wordsPerMinute)
}

// WithoutPrefix removes a measured prefix ending at a word boundary, such
// as a frontmatter block immediately before the start of the document body.
func (m TextMetrics) WithoutPrefix(prefix TextMetrics) TextMetrics {
	m.Characters -= prefix.Characters
	m.Words -= prefix.Words
	m.ReadingMinutes = readingMinutes(m.Words)
	return m
}

// metricSnapshot provides byte offsets into immutable, LF-delimited text.
type metricSnapshot interface {
	Len() int
	LineOf(offset int) int
	LineStart(line int) int
	LineEnd(line int) int
	Slice(start, end int) string
}

// UpdateTextMetrics updates the metrics of before for one replacement of [start, oldEnd)
// with [start, newEnd) in after. It returns false when a full scan is needed.
func UpdateTextMetrics[S metricSnapshot](m TextMetrics, before, after S, start, oldEnd, newEnd int) (TextMetrics, bool) {
	if start < 0 || oldEnd < start || oldEnd > before.Len() || newEnd < start || newEnd > after.Len() ||
		before.Len()-oldEnd != after.Len()-newEnd {
		return TextMetrics{}, false
	}

	// LF resets the word counter, even after combining marks. The prefix up to
	// the first affected line and the suffix past the last are shared.
	left := before.LineStart(before.LineOf(start))
	oldRight := before.LineEnd(before.LineOf(oldEnd))
	newRight := newEnd + (oldRight - oldEnd)
	const scanBudget = 64 << 10
	oldBytes := oldRight - left
	if oldBytes > scanBudget || newRight-left > scanBudget-oldBytes {
		return TextMetrics{}, false
	}

	old := MeasureText(before.Slice(left, oldRight))
	next := MeasureText(after.Slice(left, newRight))
	m.Words += next.Words - old.Words
	m.Characters += next.Characters - old.Characters
	m.ReadingMinutes = readingMinutes(m.Words)
	return m, true
}
