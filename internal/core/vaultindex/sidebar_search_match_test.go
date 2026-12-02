package vaultindex

import (
	"slices"
	"strings"
	"testing"
	"unicode"

	"cyberwriter/internal/core/workspace"
	"github.com/go-text/typesetting/segmenter"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

func TestSidebarSearchRangeMatchesOriginal(t *testing.T) {
	var matcher sidebarSearchMatcher
	for _, test := range []struct {
		name, source, query string
		match, snippet      string
	}{
		{"ASCII", "prefix\nFind THIS instance.\nsuffix", "this", "THIS", "Find THIS instance."},
		{"Chinese", "首行\n潮汐观测记录\n末行", "潮汐", "潮汐", "潮汐观测记录"},
		{"mixed", "这里的 FIELD 记录", "的 field", "的 FIELD", "这里的 FIELD 记录"},
		{"NFC", "记录 CAFÉ 潮汐", "cafe\u0301", "CAFÉ", "记录 CAFÉ 潮汐"},
		{"NFD", "记录 CAFE\u0301 潮汐", "cafÉ", "CAFE\u0301", "记录 CAFE\u0301 潮汐"},
		{"dotted I", "前 İST 后", "i\u0307st", "İST", "前 İST 后"},
		{"dotted I partial", "前 İ 后 I", "i", "I", "前 İ 后 I"},
		{"sharp S", "之前 sßt 之后", "ss", "ß", "之前 sßt 之后"},
		{"sharp S partial", "之前 ßs 之后", "s", "s", "之前 ßs 之后"},
		{"emoji", "🌕🌑👩‍🔬观察", "👩‍🔬观", "👩‍🔬观", "🌕🌑👩‍🔬观察"},
		{"emoji partial", "旧👩‍🔬与👩新", "👩", "👩", "旧👩‍🔬与👩新"},
		{"multiple", "first CAFE\u0301 second CAFÉ", "café", "CAFE\u0301", "first CAFE\u0301 second CAFÉ"},
		{"CRLF partial", "first\r\nsecond\nthird", "\n", "\n", "second\nthird"},
		{"CRLF full", "a\r\nb", "a\r\nb", "a\r\nb", "a\r\nb"},
		{"grapheme boundary", "e\u0301 👩‍🔬 xßt", "e", "", ""},
		{"miss", "潮汐 Cafe\u0301 👩‍🔬", "珊瑚", "", ""},
		{"fold chunk boundary", strings.Repeat("x", 127) + "潮 İST", "潮 i\u0307st", "潮 İST", "…" + strings.Repeat("x", 30) + "潮 İST"},
	} {
		t.Run(test.name, func(t *testing.T) {
			query := originalSidebarSearchFold(test.query)
			wantStart, wantEnd := originalSidebarSearchRange(test.source, query)
			start, end := matcher.matchRange(test.source, query)
			if start != wantStart || end != wantEnd {
				t.Fatalf("range [%d, %d) differs from original [%d, %d)", start, end, wantStart, wantEnd)
			}
			if test.match == "" {
				if start != -1 || end != -1 {
					t.Fatalf("unexpected match at [%d, %d)", start, end)
				}
				return
			}
			if start < 0 || test.source[start:end] != test.match {
				t.Fatalf("range [%d, %d) did not select %q", start, end, test.match)
			}
			if snippet := sidebarSearchSnippet(test.source, start, end); snippet != test.snippet {
				t.Fatalf("snippet %q, want %q", snippet, test.snippet)
			}
		})
	}
}

func TestSidebarSearchASCIIUsesNoAllocations(t *testing.T) {
	source := strings.Repeat("Some uppercase WORDS and a plain ASCII paragraph.\n", 1<<10) + " TARGET."
	if got := testing.AllocsPerRun(20, func() {
		var matcher sidebarSearchMatcher
		matcher.matchRange(source, "target")
	}); got != 0 {
		t.Fatalf("ASCII exact matching allocated %.2f objects per search, want 0", got)
	}
}

func TestSidebarSearchOrdersUpdatedSnapshots(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	entries := []workspace.Entry{
		{Name: "C.md", Path: "C.md"},
		{Name: "B", Path: "B", IsDir: true, Children: []workspace.Entry{
			{Name: "D.md", Path: "B/D.md"}, {Name: "A.md", Path: "B/A.md"},
		}},
		{Name: "a.md", Path: "a.md"},
	}
	var index *Index
	check := func(entries []workspace.Entry, want ...string) {
		t.Helper()
		var paths []string
		for _, hit := range index.SearchSidebar(t.Context(), vault, entries, "m", "") {
			paths = append(paths, hit.Entry.Path)
		}
		if !slices.Equal(paths, want) {
			t.Fatalf("search paths = %v, want %v", paths, want)
		}
	}
	check(entries, "a.md", "B/A.md", "B/D.md", "C.md")
	updated := slices.Clone(entries)
	updated[1].Children = []workspace.Entry{{Name: "E.md", Path: "B/E.md"}}
	check(updated, "a.md", "B/E.md", "C.md")
	check(entries, "a.md", "B/A.md", "B/D.md", "C.md")
}

// Keep the pre-optimization matcher as a reference for original byte offsets.
func originalSidebarSearchRange(source, query string) (int, int) {
	if query == "" {
		return 0, 0
	}
	if strings.IndexFunc(source, func(r rune) bool { return r > unicode.MaxASCII }) < 0 &&
		(!strings.ContainsAny(query, "\r\n") || !strings.Contains(source, "\r\n")) {
		if start := strings.Index(strings.ToLower(source), query); start >= 0 {
			return start, start + len(query)
		}
		return -1, -1
	}
	folded := originalSidebarSearchFold(source)
	match := strings.Index(folded, query)
	if match < 0 {
		return -1, -1
	}
	var segments segmenter.Segmenter
	if err := segments.InitWithString(source); err != nil {
		return -1, -1
	}
	type boundary struct{ after, original int }
	foldedAt := 0
	var active []boundary
	for start, end := range sidebarGraphemes(&segments) {
		if foldedAt == match {
			active = append(active, boundary{after: match + len(query), original: start})
		}
		foldedAt += len(originalSidebarSearchFold(source[start:end]))
		if foldedAt > len(folded) {
			return -1, -1
		}
		for len(active) > 0 && active[0].after <= foldedAt {
			if active[0].after == foldedAt {
				return active[0].original, end
			}
			active = active[1:]
		}
		if match < foldedAt {
			match = strings.Index(folded[foldedAt:], query)
			if match >= 0 {
				match += foldedAt
			} else {
				match = len(folded)
			}
		}
		if match == len(folded) && len(active) == 0 {
			break
		}
	}
	return -1, -1
}

func originalSidebarSearchFold(source string) string {
	return norm.NFC.String(cases.Fold().String(source))
}

func BenchmarkSidebarSearchRange(b *testing.B) {
	const fixtureSize = 126<<10 + 512
	for _, fixture := range []struct {
		name, line, match, query string
	}{
		{"ASCII", "ASCII Field NOTES: Map legend and reference measurements.\n", "TIDAL STATION", "tidal station"},
		{"Chinese", "北海潮汐观测，校核各站记录。\n", "海岸标识", "海岸标识"},
		{"MixedNFD", "观测 Station Cafe\u0301: Save the tidal chart without changing its legend.\n", "港口 ETUDE\u0301", "港口 etudé"},
	} {
		contentSize := fixtureSize - len(fixture.match)
		source := strings.Repeat(fixture.line, contentSize/len(fixture.line)) +
			strings.Repeat(" ", contentSize%len(fixture.line)) + fixture.match
		query := originalSidebarSearchFold(fixture.query)
		for _, probe := range []struct{ name, query string }{{"Hit", query}, {"Miss", query + "x"}} {
			b.Run(fixture.name+"/"+probe.name, func(b *testing.B) {
				wantStart, wantEnd := originalSidebarSearchRange(source, probe.query)
				b.ReportAllocs()
				b.SetBytes(int64(len(source)))
				for b.Loop() {
					var matcher sidebarSearchMatcher
					start, end := matcher.matchRange(source, probe.query)
					if start != wantStart || end != wantEnd {
						b.Fatalf("range [%d, %d), want [%d, %d)", start, end, wantStart, wantEnd)
					}
				}
			})
		}
	}
}
