// © 2016 and later: Unicode, Inc. and others.
// Copyright (C) 2006-2016, International Business Machines Corporation and others.
// ICU CjkBreakEngine translation; see LICENSES/Unicode-3.0.txt and LICENSES/LicenseRef-ICU-CJK.txt.

package wordseg

import (
	_ "embed"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// cjkDictionary is ICU release-78.3's cjdict.txt as tools/dictionary
// indexes it, in Incipit's format: "NVCJ", the format's version, the
// count of words, their offsets, a cost for each, and the words, sorted.
// Lookup borrows its embedded bytes; it builds no map on the input loop.
//
// The dictionary is not stored in Git: go tool fetch
// builds it, verified.
//
//go:generate go tool fetch
//go:embed cjk_dictionary.bin
var cjkDictionary string

// dictionaryHead is the length of the format's name and version, and
// dictionaryVersion the version read.
const (
	dictionaryHead    = 8
	dictionaryVersion = 1
)

// dictionaryValid reports whether the dictionary embedded is of the
// format this package reads.
func dictionaryValid() bool {
	return len(cjkDictionary) > dictionaryHead+4 && cjkDictionary[:4] == "NVCJ" &&
		dictionaryUint32At(4) == dictionaryVersion
}

func dictionaryUint32At(at int) uint32 {
	return uint32(cjkDictionary[at]) |
		uint32(cjkDictionary[at+1])<<8 |
		uint32(cjkDictionary[at+2])<<16 |
		uint32(cjkDictionary[at+3])<<24
}

func dictionaryUint32(offset int) int {
	return int(dictionaryUint32At(dictionaryHead + offset))
}

func dictionaryWordAt(wordStart, index int) string {
	off := dictionaryHead + 4 + index*4
	lo := int(dictionaryUint32At(off))
	hi := int(dictionaryUint32At(off + 4))
	return cjkDictionary[wordStart+lo : wordStart+hi]
}

func dictionaryWord(index int) string {
	count := dictionaryUint32(0)
	wordStart := dictionaryHead + 4 + (count+1)*4 + count
	return dictionaryWordAt(wordStart, index)
}

func dictionaryMatches(text string, offsets []int, start int, visit func(length int, cost uint32)) {
	count := dictionaryUint32(0)
	costStart := dictionaryHead + 4 + (count+1)*4
	wordStart := costStart + count
	low, high := 0, count
	for length := 1; length <= 20 && start+length < len(offsets); length++ {
		prefix := text[offsets[start]:offsets[start+length]]
		lo, hi := low, high
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			if dictionaryWordAt(wordStart, mid) < prefix {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		low = lo
		lo, hi = low, high
		for lo < hi {
			mid := int(uint(lo+hi) >> 1)
			if strings.HasPrefix(dictionaryWordAt(wordStart, mid), prefix) {
				lo = mid + 1
			} else {
				hi = mid
			}
		}
		high = lo
		if low == high {
			return
		}
		if dictionaryWordAt(wordStart, low) == prefix {
			visit(length, uint32(cjkDictionary[costStart+low]))
		}
	}
}

func katakana(r rune) bool {
	return r >= 0x30a1 && r <= 0x30fe && r != 0x30fb || r >= 0xff66 && r <= 0xff9f
}

// cjkBoundaries ports ICU 78.3 CjkBreakEngine::divideUpDictionaryRange (word, not phrase, mode): NFKC mapping, weighted shortest path, unknown-character cost and Katakana-run candidates. Returned positions index the original UTF-8 text.
func cjkBoundaries(text string) []int {
	normalized := text
	var inputMap []int
	if !norm.NFKC.IsNormalString(text) {
		var builder strings.Builder
		var iterator norm.Iter
		iterator.InitString(norm.NFKC, text)
		for !iterator.Done() {
			start := iterator.Pos()
			fragment := iterator.Next()
			builder.Write(fragment)
			for range string(fragment) {
				inputMap = append(inputMap, start)
			}
		}
		inputMap = append(inputMap, len(text))
		normalized = builder.String()
	}
	var offsets []int
	var chars []rune
	for index, r := range normalized {
		offsets = append(offsets, index)
		chars = append(chars, r)
	}
	offsets = append(offsets, len(normalized))
	n := len(chars)
	const unreachable = ^uint32(0)
	best := make([]uint32, n+1)
	previous := make([]int, n+1)
	for i := range n + 1 {
		best[i] = unreachable
		previous[i] = -1
	}
	best[0] = 0
	wasKatakana := false
	for i, r := range chars {
		if best[i] == unreachable {
			continue
		}
		single := false
		consider := func(length int, cost uint32) {
			if length == 1 {
				single = true
			}
			next := i + length
			total := best[i] + cost
			if total < best[next] {
				best[next] = total
				previous[next] = i
			}
		}
		dictionaryMatches(normalized, offsets, i, consider)
		if !single && (r < 0xac00 || r > 0xd7a3) {
			consider(1, 255)
		}
		isKatakana := katakana(r)
		if !wasKatakana && isKatakana {
			length := 1
			for i+length < n && length < 20 && katakana(chars[i+length]) {
				length++
			}
			if length < 20 {
				costs := [...]uint32{8192, 984, 408, 240, 204, 252, 300, 372, 480}
				cost := uint32(8192)
				if length < len(costs) {
					cost = costs[length]
				}
				consider(length, cost)
			}
		}
		wasKatakana = isKatakana
	}
	var reversed []int
	if best[n] == unreachable {
		reversed = append(reversed, n)
	} else {
		for i := n; i > 0; i = previous[i] {
			reversed = append(reversed, i)
		}
	}
	var boundaries []int
	last := 0
	for _, index := range slices.Backward(reversed) {
		position := offsets[index]
		if inputMap != nil {
			position = inputMap[index]
		}
		if position > last {
			boundaries = append(boundaries, position)
			last = position
		}
	}
	return boundaries
}
