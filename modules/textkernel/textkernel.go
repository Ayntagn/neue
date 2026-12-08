// Package textkernel is a zero-cgo Zig 0.17.1 MyGo native module (with
// automatic pure-Go fallback) providing high-speed code-block focus & highlight
// scanning, smooth sine-wave polyline generation, line offset table indexing,
// and CJK-aware text statistics.
package textkernel

// ByteSpan is a half-open [Start, End) byte range inside a source string.
type ByteSpan struct {
	Start int32
	End   int32
}

// CodeFocusResult holds 1-based focused lines, 1-based highlighted lines, and
// exact byte spans of inline [!code focus] directive comments to hide at rest.
type CodeFocusResult struct {
	FocusLines     []int32
	HighlightLines []int32
	DirectiveSpans []ByteSpan
}

// TextStats holds line count, CJK character count, and CJK-aware word count.
type TextStats struct {
	LineCount int32
	CJKCount  int32
	WordCount int32
}

// Kernel is the native module entry point for textkernel.
//
//mygo:native
type Kernel interface {
	// ParseCodeFocus parses fence meta (focus=5-6,9 and {1,3-5}) and scans code
	// bytes in a single pass for inline [!code focus] / [!code focus:N] directives.
	ParseCodeFocus(info string, code string) (CodeFocusResult, error)
	// BuildSineWave generates interleaved [x, y, ...] points for a smooth sine
	// wave over [x0, x1] centered at baselineY, anchored to phase x0.
	BuildSineWave(x0 float32, x1 float32, baselineY float32, period float32, amplitude float32) ([]float32, error)
	// LineStarts returns the 0-based byte offset of the start of each line in text.
	LineStarts(text string) ([]int32, error)
	// CountLinesAndCJK computes line count, CJK character count, and word count.
	CountLinesAndCJK(text string) (TextStats, error)
}
