package markdown

import (
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// InlineHTMLAnchor records one raw inline HTML token and its exact byte offset
// in the block's baseline serialized Markdown output.
type InlineHTMLAnchor struct {
	Offset  int
	Raw     string
	IsClose bool
}

func isClosingHTMLTag(raw string) bool {
	s := strings.TrimSpace(raw)
	return strings.HasPrefix(s, "</")
}

// extractInlineHTMLAnchors strips sentinel placeholders produced by shadow
// parsing from shadowSerialized, returning the clean baseline serialized text
// and the exact byte offsets of every raw inline HTML token.
func extractInlineHTMLAnchors(shadowSerialized string, tokens []string) (string, []InlineHTMLAnchor) {
	if len(tokens) == 0 || !strings.Contains(shadowSerialized, rawHTMLSentinelStart) {
		return shadowSerialized, nil
	}
	var clean strings.Builder
	clean.Grow(len(shadowSerialized))
	var anchors []InlineHTMLAnchor

	i := 0
	for i < len(shadowSerialized) {
		rel := strings.Index(shadowSerialized[i:], rawHTMLSentinelStart)
		if rel < 0 {
			clean.WriteString(shadowSerialized[i:])
			break
		}
		clean.WriteString(shadowSerialized[i : i+rel])
		numStart := i + rel + len(rawHTMLSentinelStart)
		endRel := strings.Index(shadowSerialized[numStart:], rawHTMLSentinelEnd)
		if endRel < 0 {
			clean.WriteString(shadowSerialized[i+rel:])
			break
		}
		idx, err := strconv.Atoi(shadowSerialized[numStart : numStart+endRel])
		if err == nil && idx >= 0 && idx < len(tokens) {
			raw := tokens[idx]
			anchors = append(anchors, InlineHTMLAnchor{
				Offset:  clean.Len(),
				Raw:     raw,
				IsClose: isClosingHTMLTag(raw),
			})
		}
		i = numStart + endRel + len(rawHTMLSentinelEnd)
	}
	return clean.String(), anchors
}

type alignedSpan struct {
	oStart int
	oEnd   int
	eStart int
	eEnd   int
}

type diffToken struct {
	start int
	end   int
	text  string
}

// spliceInlineHTML re-inserts preserved inline HTML anchors into an edited
// block's newly serialized Markdown by aligning orig -> edited.
func spliceInlineHTML(orig, edited string, anchors []InlineHTMLAnchor) string {
	if len(anchors) == 0 {
		return edited
	}
	if orig == edited {
		return applyAnchorsAt(edited, anchors, nil)
	}

	// 1. Common UTF-8 prefix and suffix.
	pref := commonPrefixUTF8(orig, edited)
	suff := commonSuffixUTF8(orig[pref:], edited[pref:])

	oMidStart, oMidEnd := pref, len(orig)-suff
	eMidStart, eMidEnd := pref, len(edited)-suff

	var aligned []alignedSpan
	if pref > 0 {
		aligned = append(aligned, alignedSpan{oStart: 0, oEnd: pref, eStart: 0, eEnd: pref})
	}
	if oMidStart < oMidEnd && eMidStart < eMidEnd {
		midAligned := alignMiddleTokens(orig[oMidStart:oMidEnd], edited[eMidStart:eMidEnd], oMidStart, eMidStart)
		aligned = append(aligned, midAligned...)
	}
	if suff > 0 {
		aligned = append(aligned, alignedSpan{
			oStart: oMidEnd,
			oEnd:   len(orig),
			eStart: eMidEnd,
			eEnd:   len(edited),
		})
	}
	aligned = coalesceAlignedSpans(aligned)

	mapped := make([]int, len(anchors))
	for i, a := range anchors {
		mapped[i] = mapAnchorOffset(a.Offset, a.IsClose, len(orig), len(edited), aligned)
	}
	return applyAnchorsAt(edited, anchors, mapped)
}

func commonPrefixUTF8(a, b string) int {
	n := min(len(a), len(b))
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	for i > 0 && i < len(a) && !utf8.RuneStart(a[i]) {
		i--
	}
	return i
}

func commonSuffixUTF8(a, b string) int {
	na, nb := len(a), len(b)
	n := min(na, nb)
	s := 0
	for s < n && a[na-1-s] == b[nb-1-s] {
		s++
	}
	for s > 0 && !utf8.RuneStart(a[na-s]) {
		s--
	}
	return s
}

func tokenizeForAlign(s string) []diffToken {
	var out []diffToken
	for i := 0; i < len(s); {
		r, sz := utf8.DecodeRuneInString(s[i:])
		start := i
		switch {
		case unicode.IsSpace(r):
			i += sz
			for i < len(s) {
				r2, sz2 := utf8.DecodeRuneInString(s[i:])
				if !unicode.IsSpace(r2) {
					break
				}
				i += sz2
			}
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_':
			i += sz
			for i < len(s) {
				r2, sz2 := utf8.DecodeRuneInString(s[i:])
				if !(unicode.IsLetter(r2) || unicode.IsDigit(r2) || r2 == '_') {
					break
				}
				i += sz2
			}
		default:
			i += sz
		}
		out = append(out, diffToken{start: start, end: i, text: s[start:i]})
	}
	return out
}

func alignMiddleTokens(origMid, editedMid string, oBase, eBase int) []alignedSpan {
	ot := tokenizeForAlign(origMid)
	et := tokenizeForAlign(editedMid)
	if len(ot) == 0 || len(et) == 0 {
		return nil
	}
	// Guard DP memory for unusually huge paragraphs.
	if len(ot)*len(et) > 250000 {
		return nil
	}
	m, n := len(ot), len(et)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if ot[i].text == et[j].text {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	var out []alignedSpan
	i, j := 0, 0
	for i < m && j < n {
		if ot[i].text == et[j].text {
			out = append(out, alignedSpan{
				oStart: oBase + ot[i].start,
				oEnd:   oBase + ot[i].end,
				eStart: eBase + et[j].start,
				eEnd:   eBase + et[j].end,
			})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			i++
		} else {
			j++
		}
	}
	return out
}

func coalesceAlignedSpans(in []alignedSpan) []alignedSpan {
	if len(in) <= 1 {
		return in
	}
	out := []alignedSpan{in[0]}
	for _, cur := range in[1:] {
		last := &out[len(out)-1]
		if last.oEnd == cur.oStart && last.eEnd == cur.eStart {
			last.oEnd = cur.oEnd
			last.eEnd = cur.eEnd
			continue
		}
		out = append(out, cur)
	}
	return out
}

func mapAnchorOffset(off int, isClose bool, origLen, editedLen int, aligned []alignedSpan) int {
	if off < 0 {
		off = 0
	}
	if off > origLen {
		off = origLen
	}
	if len(aligned) == 0 {
		if isClose {
			return editedLen
		}
		return 0
	}

	// Check exact interior or boundary matches on aligned spans.
	for idx, sp := range aligned {
		if off > sp.oStart && off < sp.oEnd {
			return sp.eStart + (off - sp.oStart)
		}
		if off == sp.oStart {
			// If a previous aligned span ended at the exact same orig offset,
			// there was a pure insertion at this point in edited.
			if idx > 0 && aligned[idx-1].oEnd == off {
				if isClose {
					return aligned[idx-1].eEnd
				}
				return sp.eStart
			}
			// Opening tag sticks to the start of the matched content that follows it.
			if !isClose {
				return sp.eStart
			}
			// Closing tag at start of next matched span: if there was preceding
			// unmatched content, stick to its end (which is sp.eStart).
			return sp.eStart
		}
		if off == sp.oEnd {
			// If next aligned span also starts at off (pure insertion in edited),
			// defer to the next iteration's branch above.
			if idx+1 < len(aligned) && aligned[idx+1].oStart == off {
				continue
			}
			if isClose {
				return sp.eEnd
			}
			// Opening tag right after a matched span: if nothing matched after, stick to eEnd;
			// otherwise let gap logic below handle whether to stick to next span start.
			if idx+1 < len(aligned) {
				return aligned[idx+1].eStart
			}
			return sp.eEnd
		}
	}

	// Offset falls strictly inside an unmatched gap between aligned spans.
	prevEEnd := 0
	nextEStart := editedLen
	for _, sp := range aligned {
		if sp.oEnd <= off {
			prevEEnd = sp.eEnd
		}
		if sp.oStart >= off {
			nextEStart = sp.eStart
			break
		}
	}
	if isClose {
		return prevEEnd
	}
	return nextEStart
}

func applyAnchorsAt(edited string, anchors []InlineHTMLAnchor, mapped []int) string {
	type placement struct {
		pos int
		seq int
		raw string
	}
	places := make([]placement, len(anchors))
	for i, a := range anchors {
		p := a.Offset
		if mapped != nil {
			p = mapped[i]
		}
		if p < 0 {
			p = 0
		}
		if p > len(edited) {
			p = len(edited)
		}
		// Ensure UTF-8 boundary.
		for p > 0 && !utf8.RuneStart(edited[p]) {
			p--
		}
		places[i] = placement{pos: p, seq: i, raw: a.Raw}
	}
	sort.SliceStable(places, func(i, j int) bool {
		if places[i].pos != places[j].pos {
			return places[i].pos < places[j].pos
		}
		return places[i].seq < places[j].seq
	})

	var b strings.Builder
	b.Grow(len(edited) + len(places)*16)
	cursor := 0
	for _, pl := range places {
		if pl.pos > cursor {
			b.WriteString(edited[cursor:pl.pos])
			cursor = pl.pos
		}
		b.WriteString(pl.raw)
	}
	if cursor < len(edited) {
		b.WriteString(edited[cursor:])
	}
	return b.String()
}
