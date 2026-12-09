package tags

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type conformanceSuite struct {
	Version int               `json:"version"`
	Cases   []conformanceCase `json:"cases"`
}

type conformanceCase struct {
	Name         string   `json:"name"`
	Markdown     string   `json:"markdown"`
	ExpectedKeys []string `json:"expected_keys"`
}

func TestConformanceCorpus(t *testing.T) {
	path := filepath.Join("..", "..", "..", "testdata", "tags", "conformance.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read conformance corpus: %v", err)
	}
	var suite conformanceSuite
	if err := json.Unmarshal(raw, &suite); err != nil {
		t.Fatalf("unmarshal conformance corpus: %v", err)
	}
	if len(suite.Cases) < 60 {
		t.Fatalf("expected >= 60 conformance cases, got %d", len(suite.Cases))
	}

	seenNames := map[string]bool{}
	for _, tc := range suite.Cases {
		if seenNames[tc.Name] {
			t.Fatalf("duplicate conformance case name %q", tc.Name)
		}
		seenNames[tc.Name] = true
		t.Run(tc.Name, func(t *testing.T) {
			gotKeys, _ := ExtractDocument(tc.Markdown)
			if gotKeys == nil {
				gotKeys = []string{}
			}
			want := tc.ExpectedKeys
			if want == nil {
				want = []string{}
			}
			if !slices.Equal(gotKeys, want) {
				t.Fatalf("ExtractDocument(%q)\n got: %v\nwant: %v", tc.Markdown, gotKeys, want)
			}
		})
	}
}

func TestCanonAndNFC(t *testing.T) {
	// NFD "cafe\u0301" must canonicalize identically to NFC "caf\u00e9".
	nfdKey, ok := Canon("Cafe\u0301/Sub")
	if !ok {
		t.Fatal("Canon(NFD) failed")
	}
	nfcKey, ok := Canon("caf\u00e9/sub")
	if !ok {
		t.Fatal("Canon(NFC) failed")
	}
	if nfdKey != nfcKey {
		t.Fatalf("NFC mismatch: %q != %q", nfdKey, nfcKey)
	}

	// Turkish dotted I simple lowercase.
	if k, ok := Canon("#İstanbul"); !ok || k != "istanbul" {
		t.Fatalf("Canon(#İstanbul) = %q, %v; want istanbul, true", k, ok)
	}

	// Canon allows all-digit and hex colors; CanonInline rejects them.
	for _, explicit := range []string{"123", "#2024/12", "#ff00aa", "a1b", "12345678"} {
		if _, ok := Canon(explicit); !ok {
			t.Errorf("Canon(%q) = false, want true", explicit)
		}
		if _, ok := CanonInline(explicit); ok {
			t.Errorf("CanonInline(%q) = true, want false", explicit)
		}
	}

	// Hex-like words without digits are allowed inline.
	for _, okWord := range []string{"cafe", "fff", "abc", "deadbeef", "2024/q4", "ff00aa/color"} {
		if _, ok := CanonInline(okWord); !ok {
			t.Errorf("CanonInline(%q) = false, want true", okWord)
		}
	}

	// Structural rejections.
	tooDeep := strings.Repeat("a/", MaxDepth) + "b"
	tooLong := strings.Repeat("x", MaxSegmentRunes+1)
	for _, bad := range []string{"", "#", "/", "/a", "a//b", "a b", "##a", tooDeep, tooLong} {
		if _, ok := Canon(bad); ok {
			t.Errorf("Canon(%q) = true, want false", bad)
		}
	}
}

func TestScanOffsetsAndScanAt(t *testing.T) {
	src := "---\ntags: [fm]\n---\nIntro （#架构/设计） and #Project/Arch.\n"
	spans := Scan(src)
	if len(spans) != 2 {
		t.Fatalf("Scan returned %d spans: %+v", len(spans), spans)
	}
	for _, sp := range spans {
		if src[sp.Start:sp.End] != sp.Raw {
			t.Fatalf("span offset mismatch: src[%d:%d]=%q, Raw=%q", sp.Start, sp.End, src[sp.Start:sp.End], sp.Raw)
		}
	}
	if spans[0].Key != "架构/设计" || spans[1].Key != "project/arch" {
		t.Fatalf("unexpected keys: %+v", spans)
	}

	sp, ok := ScanAt(src, spans[0].Start+2)
	if !ok || sp != spans[0] {
		t.Fatalf("ScanAt inside first tag = %+v, %v; want %+v", sp, ok, spans[0])
	}
	if _, ok := ScanAt(src, 0); ok {
		t.Fatal("ScanAt inside frontmatter should be false")
	}
}

func TestScanLine(t *testing.T) {
	line := "See [sec](#intro) and （#架构/设计） and `#code` and #2024/q4"
	spans := ScanLine(line)
	wantKeys := []string{"架构/设计", "2024/q4"}
	var gotKeys []string
	for _, sp := range spans {
		if line[sp.Start:sp.End] != sp.Raw {
			t.Fatalf("ScanLine offset mismatch: %q != %q", line[sp.Start:sp.End], sp.Raw)
		}
		gotKeys = append(gotKeys, sp.Key)
	}
	if !slices.Equal(gotKeys, wantKeys) {
		t.Fatalf("ScanLine keys = %v, want %v", gotKeys, wantKeys)
	}
}

func TestMatchesPrefixAndAncestors(t *testing.T) {
	if !MatchesPrefix("project/arch/v2", "project") {
		t.Fatal("expected project/arch/v2 to match project")
	}
	if !MatchesPrefix("project/arch", "project/arch") {
		t.Fatal("expected exact match")
	}
	if MatchesPrefix("projects/arch", "project") {
		t.Fatal("segment boundary violated: projects/arch must not match project")
	}
	if MatchesPrefix("project", "") {
		t.Fatal("empty prefix must not match")
	}

	got := Ancestors("a/b/c")
	want := []string{"a", "a/b", "a/b/c"}
	if !slices.Equal(got, want) {
		t.Fatalf("Ancestors(a/b/c) = %v, want %v", got, want)
	}
	if Ancestors("") != nil {
		t.Fatal("Ancestors('') should be nil")
	}
}

func TestSplitFrontmatterValue(t *testing.T) {
	got := SplitFrontmatterValue(`[Go, "go", #Project/Arch, #2024] # trailing comment`)
	want := []string{"go", "project/arch", "2024"}
	if !slices.Equal(got, want) {
		t.Fatalf("SplitFrontmatterValue = %v, want %v", got, want)
	}

	got2 := SplitFrontmatterValue(`#project foo bar, baz # comment`)
	want2 := []string{"project", "foo", "bar", "baz"}
	if !slices.Equal(got2, want2) {
		t.Fatalf("SplitFrontmatterValue scalar = %v, want %v", got2, want2)
	}
}
