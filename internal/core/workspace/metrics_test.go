// spec: FEAT-001 / EV-UI-009, EV-UI-030, EV-UI-031
package workspace

import (
	"strings"
	"testing"
)

func TestMeasureTextFromWindowSamples(t *testing.T) {
	tests := []struct {
		source       string
		words, chars int
	}{
		{"# AX 测试笔记\n\n这是主窗口 AX 采集用的一次性 Markdown 夹具。\n\n[[Notes/Child]]\n", 9, 58},
		{"# Nested probe\n\nNESTED_PROBE", 3, 28},
		{"# Root probe\n\nROOT_PROBE", 3, 24},
		{"# Root probe\n\nROOT_PROBE7", 3, 25},
	}
	for _, test := range tests {
		if got := MeasureText(test.source); got != (TextMetrics{Words: test.words, Characters: test.chars, ReadingMinutes: 1}) {
			t.Errorf("MeasureText(%q) = %+v, want %d words, %d chars and 1 min", test.source, got, test.words, test.chars)
		}
	}
}

// A byte-indexed, LF-delimited source with the editor snapshot's line semantics.
type metricText string

func (s metricText) Len() int                    { return len(s) }
func (s metricText) Slice(start, end int) string { return string(s[start:end]) }
func (s metricText) LineOf(offset int) int       { return strings.Count(string(s[:offset]), "\n") }

func (s metricText) LineStart(line int) int {
	start := 0
	for range line {
		start += strings.IndexByte(string(s[start:]), '\n') + 1
	}
	return start
}

func (s metricText) LineEnd(line int) int {
	start := s.LineStart(line)
	if end := strings.IndexByte(string(s[start:]), '\n'); end >= 0 {
		return start + end
	}
	return len(s)
}

func TestTextMetricsAfterEditMatchesFullScanAndUndo(t *testing.T) {
	tests := []struct {
		name, left, deleted, inserted, right string
	}{
		{"type in empty note", "", "", "中", ""},
		{"delete whole note", "", "a中\n👩‍🔬", "", ""},
		{"split mixed word", "# header\n中ab", "", "\u3000", "文2_三\nlast"},
		{"join words", "one", "\t \u00a0", "", "_two"},
		{"delete newline", "head\n北京", "\n", "", "City\nend"},
		{"start of line", "head\n", "", "\u0301x", "word"},
		{"trailing newline", "word", "", "\n", ""},
		{"paste paragraphs", "\nleft", " x ", " \n\n👩‍🔬\n你好_3 ", "right\n"},
		{"marks after separator", "a", " ", "", "\u0301\u0308b"},
		{"replace emoji cluster", "a", "🧑🏽‍💻", "\u0300", "9"},
		{"reading time threshold", strings.Repeat("word\n", 200), "", "last", ""},
		{"small edit in large file", strings.Repeat("unchanged line\n", 5000), "", "x", "\nend"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := metricText(tc.left + tc.deleted + tc.right)
			after := metricText(tc.left + tc.inserted + tc.right)
			start := len(tc.left)
			oldEnd, newEnd := start+len(tc.deleted), start+len(tc.inserted)
			base := MeasureText(string(before))
			got, ok := UpdateTextMetrics(base, before, after, start, oldEnd, newEnd)
			if want := MeasureText(string(after)); !ok || got != want {
				t.Fatalf("after edit = %+v, %v; want %+v", got, ok, want)
			}
			if undone, ok := UpdateTextMetrics(got, after, before, start, newEnd, oldEnd); !ok || undone != base {
				t.Errorf("after undo = %+v, %v; want %+v", undone, ok, base)
			}
		})
	}
}

func TestTextMetricsAfterEditRequestsFullScan(t *testing.T) {
	short := metricText("ab")
	large := metricText(strings.Repeat("b\n", 64<<10))
	for _, tc := range []struct {
		before, after         metricText
		start, oldEnd, newEnd int
	}{
		{short, large, 0, len(short), len(large)},
		{large, short, 0, len(large), len(short)},
		{short, short, -1, 0, 0},
		{short, short, 2, 1, 2},
		{short, short, 2, 2, 3},
		{short, short, 0, 1, 2}, // Inconsistent unchanged suffix lengths.
	} {
		if _, ok := UpdateTextMetrics(MeasureText(string(tc.before)), tc.before, tc.after, tc.start, tc.oldEnd, tc.newEnd); ok {
			t.Errorf("expected full scan for lengths %d -> %d at (%d, %d, %d)", len(tc.before), len(tc.after), tc.start, tc.oldEnd, tc.newEnd)
		}
	}
}
