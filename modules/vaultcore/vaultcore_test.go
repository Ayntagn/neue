package vaultcore

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func writeTestFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func normalizeMeta(m NoteMeta) NoteMeta {
	if len(m.Frontmatter) == 0 {
		m.Frontmatter = nil
	}
	if len(m.Aliases) == 0 {
		m.Aliases = nil
	}
	if len(m.Tags) == 0 {
		m.Tags = nil
	}
	if len(m.Wikilinks) == 0 {
		m.Wikilinks = nil
	}
	if len(m.Headings) == 0 {
		m.Headings = nil
	}
	return m
}

func buildTestVault(t *testing.T) string {
	t.Helper()
	root := t.TempDir()

	writeTestFile(t, root, "alpha.md", `---
title: "Alpha Architecture"
aliases: [Alpha Spec, "Arch Primer"]
tags:
  - "#rust/simd"
  - design
---
# Ignored Because Frontmatter Title Wins

Hello **world** from ==Alpha==! See [[Beta Note|Beta]] and [[projects/gamma#overview|Gamma Overview]].
Nested tags: #work/deep-dive, #笔记/架构, and duplicate #design.
Ignore inline code `+"`#not-a-tag [[NotALink]]`"+` and numbers #12345.

`+"```go"+`
// #fenced-tag [[FencedLink]]
# Not a heading inside fence
func main() {}
`+"```"+`

## Section Two ###
中文测试：潮汐与页面引擎，性能极速提升。
`)

	writeTestFile(t, root, "projects/gamma.md", `# Gamma Heading Title

Quick note linking back to [[alpha]] and [[alpha|duplicate target]].
Tags here: #perf/neon #rust/simd

~~~markdown
# Fake Tilde Heading
#fake-tilde-tag [[FakeTildeLink]]
~~~

### Subheading 3
Some trailing words here.
`)

	writeTestFile(t, root, "plain-stem.md", `No frontmatter and no H1 heading.
Just a paragraph with #solo and [[orphan-link]].
`)

	writeTestFile(t, root, "inline-tags-fm.md", "---\ntags: [one, two/three, \"#four\"]\n...\n# Inline FM Title\nBody text.\n")

	// Files/directories that MUST be skipped.
	writeTestFile(t, root, ".obsidian/config.md", "# Should be skipped")
	writeTestFile(t, root, ".git/HEAD.md", "# Should be skipped")
	writeTestFile(t, root, "node_modules/pkg/README.md", "# Should be skipped")
	writeTestFile(t, root, "notes/readme.txt", "Not a markdown file")

	return root
}

func TestVaultCoreNativeLoadsOnHost(t *testing.T) {
	root := buildTestVault(t)
	v, isNative, err := OpenVault(root)
	if err != nil {
		t.Fatalf("OpenVault failed: %v", err)
	}
	defer v.Close()
	if !isNative {
		t.Fatal("expected Rust native module to load on host darwin/arm64, got pure-Go fallback")
	}
}

func TestParityScanSearchFuzzyIncremental(t *testing.T) {
	root := buildTestVault(t)

	rustVault, isNative, err := OpenVault(root)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer rustVault.Close()
	if !isNative {
		t.Fatal("expected Rust native module")
	}

	goVault, err := NewPureGoVault(root)
	if err != nil {
		t.Fatalf("NewPureGoVault: %v", err)
	}
	defer goVault.Close()

	// 1. Scan parity
	rustMeta, err := rustVault.Scan()
	if err != nil {
		t.Fatalf("rust Scan: %v", err)
	}
	goMeta, err := goVault.Scan()
	if err != nil {
		t.Fatalf("go Scan: %v", err)
	}
	if len(rustMeta) != 4 || len(goMeta) != 4 {
		t.Fatalf("expected 4 notes, got rust=%d go=%d", len(rustMeta), len(goMeta))
	}
	for i := range rustMeta {
		rm := normalizeMeta(rustMeta[i])
		gm := normalizeMeta(goMeta[i])
		if !reflect.DeepEqual(rm, gm) {
			t.Fatalf("Scan parity mismatch at %d (%s):\nrust=%+v\ngo  =%+v", i, rm.RelPath, rm, gm)
		}
	}

	// Spot-check extracted metadata on alpha.md
	alpha := normalizeMeta(rustMeta[0])
	if alpha.RelPath != "alpha.md" || alpha.Title != "Alpha Architecture" {
		t.Fatalf("unexpected alpha meta: %+v", alpha)
	}
	wantTags := []string{"rust/simd", "design", "work/deep-dive", "笔记/架构"}
	if !reflect.DeepEqual(alpha.Tags, wantTags) {
		t.Fatalf("alpha tags=%v, want %v", alpha.Tags, wantTags)
	}
	wantAliases := []string{"Alpha Spec", "Arch Primer"}
	if !reflect.DeepEqual(alpha.Aliases, wantAliases) {
		t.Fatalf("alpha aliases=%v, want %v", alpha.Aliases, wantAliases)
	}
	wantExcerpt := "Hello world from Alpha! See Beta and Gamma Overview."
	if alpha.Excerpt != wantExcerpt {
		t.Fatalf("alpha excerpt=%q, want %q", alpha.Excerpt, wantExcerpt)
	}
	wantLinks := []LinkEntry{
		{
			Target:  "Beta Note",
			Alias:   "Beta",
			Raw:     "Beta Note|Beta",
			Context: "Hello **world** from ==Alpha==! See [[Beta Note|Beta]] and [[projects/gamma#overview|Gamma Overview]].",
			Line:    10,
		},
		{
			Target:  "projects/gamma",
			Heading: "overview",
			Alias:   "Gamma Overview",
			Raw:     "projects/gamma#overview|Gamma Overview",
			Context: "Hello **world** from ==Alpha==! See [[Beta Note|Beta]] and [[projects/gamma#overview|Gamma Overview]].",
			Line:    10,
		},
	}
	if !reflect.DeepEqual(alpha.Wikilinks, wantLinks) {
		t.Fatalf("alpha wikilinks=%+v, want %+v", alpha.Wikilinks, wantLinks)
	}
	wantHeadings := []HeadingEntry{
		{Level: 1, Text: "Ignored Because Frontmatter Title Wins", Line: 8},
		{Level: 2, Text: "Section Two", Line: 20},
	}
	if !reflect.DeepEqual(alpha.Headings, wantHeadings) {
		t.Fatalf("alpha headings=%+v, want %+v", alpha.Headings, wantHeadings)
	}
	if alpha.WordCount <= 0 {
		t.Fatalf("expected positive word count, got %d", alpha.WordCount)
	}

	// Spot-check filename stem fallback title
	if rustMeta[2].RelPath != "plain-stem.md" || rustMeta[2].Title != "plain-stem" {
		t.Fatalf("expected plain-stem fallback title, got %+v", rustMeta[2])
	}

	// 2. Full-text Search parity (EN, CJK, Title, Miss)
	for _, query := range []string{"alpha", "潮汐", "gamma", "性能", "nonexistent-needle", ""} {
		rHits, err := rustVault.Search(query, 20)
		if err != nil {
			t.Fatalf("rust Search(%q): %v", query, err)
		}
		gHits, err := goVault.Search(query, 20)
		if err != nil {
			t.Fatalf("go Search(%q): %v", query, err)
		}
		if len(rHits) == 0 && len(gHits) == 0 {
			continue
		}
		if !reflect.DeepEqual(rHits, gHits) {
			t.Fatalf("Search(%q) parity mismatch:\nrust=%+v\ngo  =%+v", query, rHits, gHits)
		}
	}

	// 3. FuzzyPaths parity
	for _, query := range []string{"", "alg", "pgam", "alpha", "stem", "zzz"} {
		rFuzzy, err := rustVault.FuzzyPaths(query, 10)
		if err != nil {
			t.Fatalf("rust FuzzyPaths(%q): %v", query, err)
		}
		gFuzzy, err := goVault.FuzzyPaths(query, 10)
		if err != nil {
			t.Fatalf("go FuzzyPaths(%q): %v", query, err)
		}
		if len(rFuzzy) == 0 && len(gFuzzy) == 0 {
			continue
		}
		if !reflect.DeepEqual(rFuzzy, gFuzzy) {
			t.Fatalf("FuzzyPaths(%q) parity mismatch:\nrust=%+v\ngo  =%+v", query, rFuzzy, gFuzzy)
		}
	}

	// 4. Incremental UpdateFile (add new + modify existing) & RemoveFile parity
	writeTestFile(t, root, "delta.md", "# Delta Signal\nFresh keyword quantum-neon #fresh\n")
	rDelta, err := rustVault.UpdateFile("delta.md")
	if err != nil {
		t.Fatalf("rust UpdateFile: %v", err)
	}
	gDelta, err := goVault.UpdateFile("delta.md")
	if err != nil {
		t.Fatalf("go UpdateFile: %v", err)
	}
	if !reflect.DeepEqual(normalizeMeta(rDelta), normalizeMeta(gDelta)) {
		t.Fatalf("UpdateFile parity mismatch:\nrust=%+v\ngo  =%+v", rDelta, gDelta)
	}

	rHits, _ := rustVault.Search("quantum-neon", 10)
	gHits, _ := goVault.Search("quantum-neon", 10)
	if len(rHits) != 1 || !reflect.DeepEqual(rHits, gHits) {
		t.Fatalf("post-UpdateFile Search mismatch: rust=%+v go=%+v", rHits, gHits)
	}

	if err := rustVault.RemoveFile("delta.md"); err != nil {
		t.Fatalf("rust RemoveFile: %v", err)
	}
	if err := goVault.RemoveFile("delta.md"); err != nil {
		t.Fatalf("go RemoveFile: %v", err)
	}
	rHitsAfter, _ := rustVault.Search("quantum-neon", 10)
	gHitsAfter, _ := goVault.Search("quantum-neon", 10)
	if len(rHitsAfter) != 0 || len(gHitsAfter) != 0 {
		t.Fatalf("post-RemoveFile expected 0 hits, got rust=%d go=%d", len(rHitsAfter), len(gHitsAfter))
	}

	// Error parity checks
	if _, err := rustVault.UpdateFile("../escape.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("rust UpdateFile traversal err=%v, want ErrInvalidPath", err)
	}
	if _, err := goVault.UpdateFile("../escape.md"); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("go UpdateFile traversal err=%v, want ErrInvalidPath", err)
	}
	if _, err := rustVault.UpdateFile("missing.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("rust UpdateFile missing err=%v, want ErrNotFound", err)
	}
	if _, err := goVault.UpdateFile("missing.md"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("go UpdateFile missing err=%v, want ErrNotFound", err)
	}
}

func TestParityTopKCosineNEON(t *testing.T) {
	eng, err := NewEngine()
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	rng := rand.New(rand.NewSource(42))
	for _, tc := range []struct {
		n, dims, k int
	}{
		{n: 50, dims: 7, k: 5},
		{n: 200, dims: 16, k: 10},
		{n: 1500, dims: 128, k: 15},
		{n: 2048, dims: 768, k: 20},
	} {
		query := make([]float32, tc.dims)
		for i := range query {
			query[i] = rng.Float32()*2 - 1
		}
		flat := make([]float32, tc.n*tc.dims)
		for i := range flat {
			flat[i] = rng.Float32()*2 - 1
		}
		// Make row 13 an exact scaled copy of query so score == 1.0
		for d := 0; d < tc.dims; d++ {
			flat[13*tc.dims+d] = query[d] * 3.5
		}
		// Make row 7 all zeros to verify zero-norm handling
		for d := 0; d < tc.dims; d++ {
			flat[7*tc.dims+d] = 0
		}

		buf := PackFloat32Buffer(flat)
		rHits, err := eng.TopKCosine(query, buf, int32(tc.dims), int32(tc.k))
		if err != nil {
			t.Fatalf("rust TopKCosine(%dx%d): %v", tc.n, tc.dims, err)
		}
		gHits, err := TopKCosinePureGo(query, buf, int32(tc.dims), int32(tc.k))
		if err != nil {
			t.Fatalf("go TopKCosine(%dx%d): %v", tc.n, tc.dims, err)
		}

		if len(rHits) != tc.k || len(gHits) != tc.k {
			t.Fatalf("dims=%d: len rust=%d go=%d want %d", tc.dims, len(rHits), len(gHits), tc.k)
		}
		if rHits[0].Index != 13 || math.Abs(float64(rHits[0].Score-1.0)) > 1e-4 {
			t.Fatalf("dims=%d: expected top hit idx=13 score=1.0, got %+v", tc.dims, rHits[0])
		}
		for i := range rHits {
			if rHits[i].Index != gHits[i].Index {
				t.Fatalf("dims=%d rank=%d: index mismatch rust=%+v go=%+v", tc.dims, i, rHits[i], gHits[i])
			}
			if diff := math.Abs(float64(rHits[i].Score - gHits[i].Score)); diff > 1e-4 {
				t.Fatalf("dims=%d rank=%d: score mismatch rust=%v go=%v (diff=%v)", tc.dims, i, rHits[i].Score, gHits[i].Score, diff)
			}
		}
	}

	// Invalid dims check
	buf := PackFloat32Buffer([]float32{1, 2, 3})
	if _, err := eng.TopKCosine([]float32{1, 2}, buf, 2, 5); !errors.Is(err, ErrInvalidDims) {
		t.Fatalf("rust invalid buffer len err=%v, want ErrInvalidDims", err)
	}
	if _, err := TopKCosinePureGo([]float32{1, 2}, buf, 2, 5); !errors.Is(err, ErrInvalidDims) {
		t.Fatalf("go invalid buffer len err=%v, want ErrInvalidDims", err)
	}
}

func TestMarkdownExtensionAndUnicodeFilenamesParity(t *testing.T) {
	root := t.TempDir()

	// Files that MUST be scanned.
	writeTestFile(t, root, "idea-🚀.markdown", "Emoji markdown note with #launch and [[other]].\n")
	writeTestFile(t, root, "upper.MARKDOWN", "Upper extension note.\n")
	writeTestFile(t, root, "文档-🌟.MD", "CJK + emoji note.\n")

	// Files that MUST be skipped without panicking on UTF-8 byte boundaries.
	writeTestFile(t, root, "notes-🚀.txt", "Not markdown with emoji.")
	writeTestFile(t, root, "🚀", "Single 4-byte emoji filename with no extension.")
	writeTestFile(t, root, "a🚀", "Ends in multi-byte emoji.")
	writeTestFile(t, root, ".hidden.md", "# Hidden file should be skipped")
	writeTestFile(t, root, "backup.md~", "# Backup swap file should be skipped")
	writeTestFile(t, root, ".git/hook.markdown", "# Git dir should be skipped")
	writeTestFile(t, root, ".obsidian/workspace.markdown", "# Obsidian dir should be skipped")
	writeTestFile(t, root, "node_modules/pkg/readme.markdown", "# node_modules should be skipped")

	rustVault, isNative, err := OpenVault(root)
	if err != nil {
		t.Fatalf("OpenVault: %v", err)
	}
	defer rustVault.Close()
	if !isNative {
		t.Fatal("expected Rust native module")
	}

	goVault, err := NewPureGoVault(root)
	if err != nil {
		t.Fatalf("NewPureGoVault: %v", err)
	}
	defer goVault.Close()

	rustMeta, err := rustVault.Scan()
	if err != nil {
		t.Fatalf("rust Scan failed on unicode/.markdown vault: %v", err)
	}
	goMeta, err := goVault.Scan()
	if err != nil {
		t.Fatalf("go Scan failed on unicode/.markdown vault: %v", err)
	}

	if len(rustMeta) != 3 || len(goMeta) != 3 {
		t.Fatalf("expected 3 notes, got rust=%d (%+v) go=%d (%+v)", len(rustMeta), rustMeta, len(goMeta), goMeta)
	}
	for i := range rustMeta {
		rm := normalizeMeta(rustMeta[i])
		gm := normalizeMeta(goMeta[i])
		if !reflect.DeepEqual(rm, gm) {
			t.Fatalf("parity mismatch at %d:\nrust=%+v\ngo  =%+v", i, rm, gm)
		}
	}

	if rustMeta[0].RelPath != "idea-🚀.markdown" || rustMeta[0].Title != "idea-🚀" {
		t.Fatalf("expected idea-🚀 stem for .markdown, got %+v", rustMeta[0])
	}
	if rustMeta[1].RelPath != "upper.MARKDOWN" || rustMeta[1].Title != "upper" {
		t.Fatalf("expected upper stem for .MARKDOWN, got %+v", rustMeta[1])
	}
	if rustMeta[2].RelPath != "文档-🌟.MD" || rustMeta[2].Title != "文档-🌟" {
		t.Fatalf("expected 文档-🌟 stem for .MD, got %+v", rustMeta[2])
	}

	// Verify search works on .markdown files too.
	rHits, err := rustVault.Search("Emoji markdown", 10)
	if err != nil || len(rHits) != 1 || rHits[0].RelPath != "idea-🚀.markdown" {
		t.Fatalf("rust Search(.markdown) = %+v, err=%v", rHits, err)
	}
	gHits, err := goVault.Search("Emoji markdown", 10)
	if err != nil || !reflect.DeepEqual(rHits, gHits) {
		t.Fatalf("Search(.markdown) parity mismatch: rust=%+v go=%+v err=%v", rHits, gHits, err)
	}
}

func TestSearchFoldersParity(t *testing.T) {
	root := t.TempDir()
	// Nested folders with varying note counts & depths.
	writeTestFile(t, root, "Work/2026/Q4/plan.md", "# Plan\n")
	writeTestFile(t, root, "Work/2026/Q4/budget.md", "# Budget\n")
	writeTestFile(t, root, "Work/2026/Q4/retro.md", "# Retro\n")
	writeTestFile(t, root, "Work/2026/Q3/summary.md", "# Summary\n")
	writeTestFile(t, root, "Work/Q4-Archive/old.md", "# Old\n")
	writeTestFile(t, root, "Personal/2026/journal.md", "# Journal\n")
	writeTestFile(t, root, "Personal/2026/goals.md", "# Goals\n")
	// Hidden/system folders must NEVER be indexed.
	writeTestFile(t, root, ".git/Q4/secret.md", "# Ignored\n")
	writeTestFile(t, root, ".obsidian/Q4/cfg.md", "# Ignored\n")
	writeTestFile(t, root, ".trash/Q4/deleted.md", "# Ignored\n")
	writeTestFile(t, root, ".objectna/drafts/a.md", "# Ignored\n")
	writeTestFile(t, root, "node_modules/Q4/readme.md", "# Ignored\n")

	rustVault, isNative, err := OpenVault(root)
	if err != nil || !isNative {
		t.Fatalf("OpenVault native=%v err=%v", isNative, err)
	}
	defer rustVault.Close()
	goVault, err := NewPureGoVault(root)
	if err != nil {
		t.Fatalf("NewPureGoVault: %v", err)
	}
	defer goVault.Close()

	if _, err := rustVault.Scan(); err != nil {
		t.Fatalf("rust Scan: %v", err)
	}
	if _, err := goVault.Scan(); err != nil {
		t.Fatalf("go Scan: %v", err)
	}

	for _, q := range []string{"", "q4", "work/q4", "2026", "wkq4", "nonexistent"} {
		rHits, err := rustVault.SearchFolders(q, 20)
		if err != nil {
			t.Fatalf("rust SearchFolders(%q): %v", q, err)
		}
		gHits, err := goVault.SearchFolders(q, 20)
		if err != nil {
			t.Fatalf("go SearchFolders(%q): %v", q, err)
		}
		if len(rHits) == 0 && len(gHits) == 0 {
			continue
		}
		if !reflect.DeepEqual(rHits, gHits) {
			t.Fatalf("SearchFolders(%q) parity mismatch:\nrust=%+v\ngo  =%+v", q, rHits, gHits)
		}
	}

	// Exact name "Q4" must outrank prefix "Q4-Archive"
	q4Hits, _ := rustVault.SearchFolders("Q4", 10)
	if len(q4Hits) < 2 || q4Hits[0].RelPath != "Work/2026/Q4" || q4Hits[0].NoteCount != 3 || q4Hits[0].SubfolderCount != 0 {
		t.Fatalf("SearchFolders(\"Q4\") = %+v, want Work/2026/Q4 (notes=3) first", q4Hits)
	}

	// Path segment query "work/q4" matches Work/2026/Q4
	segHits, _ := rustVault.SearchFolders("work/q4", 10)
	if len(segHits) == 0 || segHits[0].RelPath != "Work/2026/Q4" {
		t.Fatalf("SearchFolders(\"work/q4\") = %+v, want Work/2026/Q4 first", segHits)
	}

	// Tie-breaking on exact name "2026": Work/2026 (4 notes) > Personal/2026 (2 notes)
	yHits, _ := rustVault.SearchFolders("2026", 10)
	if len(yHits) < 2 || yHits[0].RelPath != "Work/2026" || yHits[0].NoteCount != 4 || yHits[0].SubfolderCount != 2 || yHits[1].RelPath != "Personal/2026" {
		t.Fatalf("SearchFolders(\"2026\") = %+v, want Work/2026 (4 notes, 2 subfolders) before Personal/2026", yHits)
	}

	// Verify Work recursive counts: 5 notes (3+1+1), 4 subfolders (2026, 2026/Q4, 2026/Q3, Q4-Archive)
	wHits, _ := rustVault.SearchFolders("Work", 10)
	if len(wHits) == 0 || wHits[0].RelPath != "Work" || wHits[0].NoteCount != 5 || wHits[0].SubfolderCount != 4 {
		t.Fatalf("SearchFolders(\"Work\") = %+v, want Work (notes=5, subfolders=4)", wHits)
	}
}

func TestBoundedLinkContextLongLineUTF8(t *testing.T) {
	root := t.TempDir()
	var sb strings.Builder
	sb.WriteString("# Long Line Test\n\n")
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&sb, "潮汐笔记🌊段落%03d参考[[Target-%03d|别名%03d]]以及更多中文上下文描述，", i, i, i)
	}
	sb.WriteByte('\n')
	writeTestFile(t, root, "long-line.md", sb.String())

	rustVault, isNative, err := OpenVault(root)
	if err != nil || !isNative {
		t.Fatalf("OpenVault native=%v err=%v", isNative, err)
	}
	defer rustVault.Close()
	goVault, err := NewPureGoVault(root)
	if err != nil {
		t.Fatalf("NewPureGoVault: %v", err)
	}
	defer goVault.Close()

	rMeta, err := rustVault.Scan()
	if err != nil {
		t.Fatalf("rust Scan: %v", err)
	}
	gMeta, err := goVault.Scan()
	if err != nil {
		t.Fatalf("go Scan: %v", err)
	}
	if len(rMeta) != 1 || len(gMeta) != 1 {
		t.Fatalf("expected 1 note, got rust=%d go=%d", len(rMeta), len(gMeta))
	}
	if !reflect.DeepEqual(normalizeMeta(rMeta[0]), normalizeMeta(gMeta[0])) {
		t.Fatalf("Rust/Go parity mismatch on long line:\nrust=%+v\ngo  =%+v", rMeta[0].Wikilinks[:2], gMeta[0].Wikilinks[:2])
	}
	links := rMeta[0].Wikilinks
	if len(links) != 200 {
		t.Fatalf("wikilinks count = %d, want 200", len(links))
	}
	totalCtxBytes := 0
	for i, wl := range links {
		if !utf8.ValidString(wl.Context) {
			t.Fatalf("wikilink %d context is invalid UTF-8: %q", i, wl.Context)
		}
		if len(wl.Context) > 200 {
			t.Fatalf("wikilink %d context exceeded 200 bytes: len=%d ctx=%q", i, len(wl.Context), wl.Context)
		}
		wantToken := fmt.Sprintf("[[Target-%03d|别名%03d]]", i, i)
		if !strings.Contains(wl.Context, wantToken) {
			t.Fatalf("wikilink %d context %q missing link token %q", i, wl.Context, wantToken)
		}
		totalCtxBytes += len(wl.Context)
	}
	// Total context across all 200 links must stay bounded (~40KB max instead of multi-MB blowup).
	if totalCtxBytes > 200*200 {
		t.Fatalf("total context bytes %d exceeded bound %d", totalCtxBytes, 200*200)
	}
}

func TestTOMLFrontmatterParity(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "toml-note.md", strings.Join([]string{
		"+++",
		`title = "TOML Architecture"`,
		`aliases = ["Toml Spec", 'Primer One']`,
		`tags = ["rust/toml", "#notes/2026"] # inline comment`,
		`author = "Ada Lovelace"`,
		"+++",
		"",
		"# Body Heading",
		"",
		"Body text with #inline-tag and [[Other]].",
		"",
	}, "\n"))

	rustVault, isNative, err := OpenVault(root)
	if err != nil || !isNative {
		t.Fatalf("OpenVault native=%v err=%v", isNative, err)
	}
	defer rustVault.Close()
	goVault, err := NewPureGoVault(root)
	if err != nil {
		t.Fatalf("NewPureGoVault: %v", err)
	}
	defer goVault.Close()

	rMeta, err := rustVault.Scan()
	if err != nil {
		t.Fatalf("rust Scan: %v", err)
	}
	gMeta, err := goVault.Scan()
	if err != nil {
		t.Fatalf("go Scan: %v", err)
	}
	if len(rMeta) != 1 || len(gMeta) != 1 {
		t.Fatalf("expected 1 note, got rust=%d go=%d", len(rMeta), len(gMeta))
	}
	rm := normalizeMeta(rMeta[0])
	gm := normalizeMeta(gMeta[0])
	if !reflect.DeepEqual(rm, gm) {
		t.Fatalf("TOML Scan parity mismatch:\nrust=%+v\ngo  =%+v", rm, gm)
	}
	if rm.FrontmatterKind != "toml" {
		t.Fatalf("FrontmatterKind = %q, want toml", rm.FrontmatterKind)
	}
	if rm.Title != "TOML Architecture" {
		t.Fatalf("Title = %q, want TOML Architecture", rm.Title)
	}
	wantAliases := []string{"Toml Spec", "Primer One"}
	if !reflect.DeepEqual(rm.Aliases, wantAliases) {
		t.Fatalf("Aliases = %v, want %v", rm.Aliases, wantAliases)
	}
	wantTags := []string{"rust/toml", "notes/2026", "inline-tag"}
	if !reflect.DeepEqual(rm.Tags, wantTags) {
		t.Fatalf("Tags = %v, want %v", rm.Tags, wantTags)
	}
}
