package vaultindex

import (
	"bytes"
	"context"
	"encoding/binary"
	"iter"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
	"github.com/go-text/typesetting/segmenter"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type SidebarSearchHit struct {
	Entry   workspace.Entry
	Snippet string
}

// TrimSidebarSearchQuery removes Foundation whitespace at the field's edges.
func TrimSidebarSearchQuery(query string) string {
	return strings.TrimFunc(query, func(r rune) bool {
		return foundationWhitespace(r) || strings.ContainsRune(sidebarSearchNewlines, r)
	})
}

// SidebarSearchQueryLength counts graphemes in the trimmed search field.
func SidebarSearchQueryLength(query string) int {
	return sidebarGraphemeCount(TrimSidebarSearchQuery(query))
}

// SearchSidebar matches a contiguous query against a Vault snapshot. File names,
// paths and tags rank before body-only hits. Body matches read saved source.
// A nil Index permits search without tags while the index is being built.
func (index *Index) SearchSidebar(ctx context.Context, vault *workspace.Vault, entries []workspace.Entry, query, graphTag string) []SidebarSearchHit {
	return index.searchSidebar(ctx, vault, vault.OrderedSidebarFiles(ctx, entries), query, graphTag, nil)
}

func (index *Index) searchSidebar(ctx context.Context, vault *workspace.Vault, files []workspace.Entry, query, graphTag string, readBody func(string) bool) []SidebarSearchHit {
	query = TrimSidebarSearchQuery(query)
	// A typed query takes over the results while the selected tag stays visible.
	if query != "" {
		graphTag = ""
	}
	if ctx.Err() != nil || (index == nil && graphTag != "") {
		return nil
	}
	folded := foldSidebarSearch(query)
	tagQuery := norm.NFC.String(strings.ToLower(query))
	searchBody := vault != nil && sidebarGraphemeCount(query) >= 2
	var primary, bodyOnly []SidebarSearchHit
	var matcher sidebarSearchMatcher
	for _, entry := range files {
		if ctx.Err() != nil {
			return nil
		}
		var indexed *note
		if index != nil {
			if id, ok := index.byPath[entry.Path]; ok {
				indexed = &index.notes[id]
			}
		}
		if graphTag != "" && (indexed == nil || !slices.Contains(indexed.graphTags, graphTag)) {
			continue
		}
		metadata := matcher.contains(entry.Name, folded) || matcher.contains(entry.Path, folded)
		if !metadata && indexed != nil {
			metadata = slices.ContainsFunc(indexed.graphTags, func(tag string) bool {
				return strings.Contains(norm.NFC.String(tag), tagQuery)
			})
		}
		hit := SidebarSearchHit{Entry: entry}
		if searchBody && sidebarSearchableBody(entry.Path) && (readBody == nil || readBody(entry.Path)) {
			if document, err := vault.ReadTextDocument(entry.Path); err == nil && ctx.Err() == nil {
				source := strings.TrimPrefix(document.Text, "\ufeff")
				if start, end := matcher.matchRange(source, folded); start >= 0 {
					hit.Snippet = sidebarSearchSnippet(source, start, end)
				}
			}
		}
		if metadata {
			primary = append(primary, hit)
		} else if hit.Snippet != "" {
			bodyOnly = append(bodyOnly, hit)
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	return append(primary, bodyOnly...)
}

const sidebarSearchNewlines = "\n\v\f\r\u0085\u2028\u2029"

func sidebarGraphemeCount(text string) int {
	var segments segmenter.Segmenter
	if err := segments.InitWithString(text); err != nil {
		return 0
	}
	count := 0
	for range sidebarGraphemes(&segments) {
		count++
	}
	return count
}

func sidebarGraphemes(segments *segmenter.Segmenter) iter.Seq2[int, int] {
	return func(yield func(start, end int) bool) {
		it := segments.GraphemeIterator()
		if !it.Next() {
			return
		}
		current := it.Grapheme()
		start := current.OffsetInBytes
		for it.Next() {
			next := it.Grapheme()
			// typesetting v0.3.5 can miss a join in adjacent pictographs.
			// With those clusters isolated, its regular GB11 rule applies.
			if current.Text[len(current.Text)-1] != '\u200d' || !sidebarEmojiJoin(current.Text, next.Text[0]) {
				if !yield(start, next.OffsetInBytes) {
					return
				}
				start = next.OffsetInBytes
			}
			current = next
		}
		yield(start, current.OffsetInBytes+current.LengthInBytes)
	}
}

func sidebarEmojiJoin(left []rune, right rune) bool {
	if len(left) < 2 || !(unicode.IsSymbol(right) || unicode.IsPunct(right)) {
		return false
	}
	var segments segmenter.Segmenter
	joined := make([]rune, len(left)+1)
	copy(joined, left)
	joined[len(left)] = right
	segments.Init(joined)
	it := segments.GraphemeIterator()
	return it.Next() && !it.Next()
}

func sidebarSearchableBody(relative string) bool {
	switch strings.ToLower(path.Ext(relative)) {
	case ".md", ".markdown", ".txt":
		return true
	}
	return false
}

var sidebarCaseFold = cases.Fold()

func foldSidebarSearch(text string) string {
	return norm.NFC.String(sidebarCaseFold.String(text))
}

type sidebarSearchMatcher struct {
	caseBuffer         []byte
	folded, normalized []byte
	offsets            *sidebarSearchOffsets
}

type sidebarSearchOffsets struct {
	segments segmenter.Segmenter
	lengths  sidebarFoldedLengths
}

func (matcher *sidebarSearchMatcher) contains(source, query string) bool {
	start, _ := matcher.matchRange(source, query)
	return start >= 0
}

// matchRange maps a case-folded, canonically normalized match back to
// its exact original bytes. A match cannot split a grapheme or a case expansion.
func (matcher *sidebarSearchMatcher) matchRange(source, query string) (int, int) {
	if query == "" {
		return 0, 0
	}
	if isSidebarASCII(source) {
		return sidebarASCIISearchRange(source, query)
	}
	folded, foldedBytes := matcher.foldSource(source)
	foldedLen := len(folded) + len(foldedBytes)
	indexFrom := func(at int) int {
		if foldedBytes != nil {
			return bytes.Index(foldedBytes[at:], []byte(query))
		}
		return strings.Index(folded[at:], query)
	}
	match := indexFrom(0)
	if match < 0 {
		return -1, -1
	}
	if matcher.offsets == nil {
		matcher.offsets = &sidebarSearchOffsets{}
	}
	offsets := matcher.offsets
	if err := offsets.segments.InitWithString(source); err != nil {
		return -1, -1
	}
	// Case expansions can produce overlapping candidates. Search from each
	// boundary so a partial match at "sß" cannot hide the following "ß".
	foldedAt := 0
	var firstMatches [4]sidebarMatchBoundary
	active := firstMatches[:0]
	defer func() { clear(offsets.lengths.seen) }()
	for start, end := range sidebarGraphemes(&offsets.segments) {
		if foldedAt == match {
			active = append(active, sidebarMatchBoundary{after: match + len(query), original: start})
		}
		foldedAt += offsets.lengths.grapheme(source[start:end])
		if foldedAt > foldedLen {
			return -1, -1
		}
		for len(active) > 0 && active[0].after <= foldedAt {
			if active[0].after == foldedAt {
				return active[0].original, end
			}
			active = active[1:]
		}
		if match < foldedAt {
			match = indexFrom(foldedAt)
			if match >= 0 {
				match += foldedAt
			} else {
				match = foldedLen
			}
		}
		if match == foldedLen && len(active) == 0 {
			break
		}
	}
	return -1, -1
}

// foldSource reuses buffers across files. Unchanged text can be searched in place.
func (matcher *sidebarSearchMatcher) foldSource(source string) (string, []byte) {
	if matcher.caseBuffer == nil {
		matcher.caseBuffer = make([]byte, 256)
	}
	in := matcher.caseBuffer[:len(matcher.caseBuffer)/2]
	out := matcher.caseBuffer[len(in):]
	changed := false
	for at := 0; at < len(source); {
		n := copy(in, source[at:])
		written, read, _ := sidebarCaseFold.Transform(out, in[:n], at+n == len(source))
		if read == 0 {
			return foldSidebarSearch(source), nil
		}
		if !changed && !bytes.Equal(out[:written], in[:read]) {
			matcher.folded = slices.Grow(matcher.folded[:0], len(source))
			matcher.folded = append(matcher.folded, source[:at]...)
			changed = true
		}
		if changed {
			matcher.folded = append(matcher.folded, out[:written]...)
		}
		at += read
	}
	if !changed {
		if norm.NFC.QuickSpanString(source) == len(source) {
			return source, nil
		}
		matcher.normalized = slices.Grow(matcher.normalized[:0], len(source))
		matcher.normalized = norm.NFC.AppendString(matcher.normalized, source)
		return "", matcher.normalized
	}
	if norm.NFC.QuickSpan(matcher.folded) == len(matcher.folded) {
		return "", matcher.folded
	}
	matcher.normalized = slices.Grow(matcher.normalized[:0], len(matcher.folded))
	matcher.normalized = norm.NFC.Append(matcher.normalized, matcher.folded...)
	return "", matcher.normalized
}

func isSidebarASCII(text string) bool {
	const highBits = 0x8080808080808080
	for len(text) >= 8 {
		if binary.LittleEndian.Uint64([]byte(text[:8]))&highBits != 0 {
			return false
		}
		text = text[8:]
	}
	for i := range len(text) {
		if text[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

func sidebarASCIISearchRange(source, query string) (int, int) {
	if len(query) > len(source) || !isSidebarASCII(query) {
		return -1, -1
	}
	// Boyer–Moore–Horspool skips positions that cannot end a match. Fold the
	// bytes being compared in place to avoid copying the entire ASCII source.
	var shift [utf8.RuneSelf]int
	last := len(query) - 1
	for i := range last {
		shift[query[i]] = last - i
	}
	for at := last; at < len(source); {
		value := sidebarLowerASCII(source[at])
		start, end := at-last, at+1
		if value == query[last] && !sidebarSplitsCRLF(source, start) && !sidebarSplitsCRLF(source, end) {
			i := last
			for i > 0 && sidebarLowerASCII(source[start+i-1]) == query[i-1] {
				i--
			}
			if i == 0 {
				return start, end
			}
		}
		skip := shift[value]
		if skip == 0 {
			skip = len(query)
		}
		at += skip
	}
	return -1, -1
}

func sidebarLowerASCII(value byte) byte {
	if 'A' <= value && value <= 'Z' {
		return value + ('a' - 'A')
	}
	return value
}

func sidebarSplitsCRLF(source string, at int) bool {
	return at > 0 && at < len(source) && source[at-1] == '\r' && source[at] == '\n'
}

type sidebarFoldedLengths struct {
	seen map[string]int
	in   [32]byte
	out  [norm.MaxTransformChunkSize]byte
}

func (lengths *sidebarFoldedLengths) grapheme(text string) int {
	if len(text) == 1 {
		return 1
	}
	if n, ok := lengths.seen[text]; ok {
		return n
	}
	if len(text) > len(lengths.in) {
		return len(foldSidebarSearch(text))
	}
	copy(lengths.in[:], text)
	length, _, err := sidebarCaseFold.Transform(lengths.out[:], lengths.in[:len(text)], true)
	if err != nil || norm.NFC.QuickSpan(lengths.out[:length]) != length {
		length = len(foldSidebarSearch(text))
	}
	// Cap retained keys for text with many distinct or long clusters.
	if len(lengths.seen) < 256 {
		if lengths.seen == nil {
			lengths.seen = make(map[string]int)
		}
		lengths.seen[text] = length
	}
	return length
}

type sidebarMatchBoundary struct {
	after    int
	original int
}

func sidebarSearchSnippet(source string, start, end int) string {
	const contextSize = 30
	lineStart, lineEnd := 0, len(source)
	if before := strings.LastIndexAny(source[:start], sidebarSearchNewlines); before >= 0 {
		_, size := utf8.DecodeRuneInString(source[before:])
		lineStart = before + size
	}
	if after := strings.IndexAny(source[end:], sidebarSearchNewlines); after >= 0 {
		lineEnd = end + after
	}
	line := source[lineStart:lineEnd]
	start, end = start-lineStart, end-lineStart
	var segments segmenter.Segmenter
	if err := segments.InitWithString(line); err != nil {
		return ""
	}
	var preceding [contextSize]int
	first, last := start, end
	before, after := 0, 0
	for at, next := range sidebarGraphemes(&segments) {
		if at < start {
			preceding[before%contextSize] = at
			before++
		} else if at >= end {
			after++
			if after > contextSize {
				break
			}
			last = next
		}
	}
	if before > 0 {
		first = preceding[max(0, before-contextSize)%contextSize]
	}
	text := strings.TrimFunc(line[first:last], foundationWhitespace)
	if before > contextSize {
		text = "…" + text
	}
	if after > contextSize {
		text += "…"
	}
	return strings.Clone(text)
}
