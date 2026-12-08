package vaultcore

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

var (
	benchVaultOnce sync.Once
	benchVaultDir  string
	benchVaultErr  error
)

// getSynthetic4501Vault generates a realistic 4,501-note bilingual Obsidian-style
// synthetic vault once per benchmark process (~12-15 MiB total Markdown).
func getSynthetic4501Vault(b *testing.B) string {
	b.Helper()
	benchVaultOnce.Do(func() {
		dir, err := os.MkdirTemp("", "vaultcore-bench-4501-*")
		if err != nil {
			benchVaultErr = err
			return
		}
		folders := []string{
			"daily", "projects/engine", "projects/design", "research/ai",
			"research/systems", "reading/books", "reading/papers", "archive/2025",
		}
		for _, f := range folders {
			if err := os.MkdirAll(filepath.Join(dir, f), 0o755); err != nil {
				benchVaultErr = err
				return
			}
		}
		const totalNotes = 4501
		for i := 0; i < totalNotes; i++ {
			folder := folders[i%len(folders)]
			rel := filepath.Join(folder, fmt.Sprintf("note-%04d.md", i))
			rare := ""
			if i%500 == 17 {
				rare = "\n特别记录：潮汐调度器在低功耗核心上的延迟稳定在亚毫秒级。\n"
			}
			common := ""
			if i%7 == 0 {
				common = "页面渲染与增量布局缓存确保了 120Hz 滚动流畅度。\n"
			}
			content := fmt.Sprintf(`---
title: "Note %04d — Vault Architecture & Performance"
tags:
  - area/%s
  - perf/native
---
# Note %04d

This note documents local-first indexing strategies and links to [[note-%04d|Prev]] and [[note-%04d#benchmarks]].
Inline metadata #obsidian/graph #systems/rust-ffi helps build the knowledge graph.
%s%s
## Implementation Details

Zero-cgo native modules keep large Markdown corpora outside Go's garbage-collected heap while
preserving fast incremental edits, backlink extraction, and sub-millisecond full-text queries.
Repeating body paragraph %d to reflect realistic ~2.5 KiB note density across a 4,501-note vault.
When searching across thousands of documents, SIMD vectorized prefiltering avoids unnecessary allocations
and keeps per-keystroke latency comfortably inside an 8.3ms ProMotion frame budget.
`, i, folders[i%len(folders)], i, (i+totalNotes-1)%totalNotes, (i+1)%totalNotes, rare, common, i)
			if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
				benchVaultErr = err
				return
			}
		}
		benchVaultDir = dir
	})
	if benchVaultErr != nil {
		b.Fatalf("creating synthetic 4501 vault: %v", benchVaultErr)
	}
	return benchVaultDir
}

func BenchmarkVaultCore(b *testing.B) {
	vaultDir := getSynthetic4501Vault(b)

	// 1. Full 4,501-note Vault Scan & Metadata Extraction
	b.Run("Scan_4501Notes/PureGo", func(b *testing.B) {
		v, err := NewPureGoVault(vaultDir)
		if err != nil {
			b.Fatal(err)
		}
		defer v.Close()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			metas, err := v.Scan()
			if err != nil || len(metas) != 4501 {
				b.Fatalf("scan: len=%d err=%v", len(metas), err)
			}
		}
	})

	b.Run("Scan_4501Notes/RustNative", func(b *testing.B) {
		v, isNative, err := OpenVault(vaultDir)
		if err != nil || !isNative {
			b.Fatalf("OpenVault native=%v err=%v", isNative, err)
		}
		defer v.Close()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			metas, err := v.Scan()
			if err != nil || len(metas) != 4501 {
				b.Fatalf("scan: len=%d err=%v", len(metas), err)
			}
		}
	})

	// Pre-scan both vaults once for Search / Fuzzy / Update benchmarks.
	goVault, err := NewPureGoVault(vaultDir)
	if err != nil {
		b.Fatal(err)
	}
	defer goVault.Close()
	if _, err := goVault.Scan(); err != nil {
		b.Fatal(err)
	}

	rustVault, isNative, err := OpenVault(vaultDir)
	if err != nil || !isNative {
		b.Fatalf("OpenVault native=%v err=%v", isNative, err)
	}
	defer rustVault.Close()
	if _, err := rustVault.Scan(); err != nil {
		b.Fatal(err)
	}

	// 2. Full-Text Search (Rare CJK query over 4,501 notes)
	b.Run("Search_RareCJK_4501Notes/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := goVault.Search("潮汐", 50)
			if err != nil || len(hits) == 0 {
				b.Fatalf("search: len=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("Search_RareCJK_4501Notes/RustNative", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := rustVault.Search("潮汐", 50)
			if err != nil || len(hits) == 0 {
				b.Fatalf("search: len=%d err=%v", len(hits), err)
			}
		}
	})

	// 3. Full-Text Search (Common query over 4,501 notes)
	b.Run("Search_Common_4501Notes/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := goVault.Search("ProMotion", 50)
			if err != nil || len(hits) != 50 {
				b.Fatalf("search: len=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("Search_Common_4501Notes/RustNative", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := rustVault.Search("ProMotion", 50)
			if err != nil || len(hits) != 50 {
				b.Fatalf("search: len=%d err=%v", len(hits), err)
			}
		}
	})

	// 4. Fuzzy Quick Switcher over 4,501 paths + titles
	b.Run("FuzzyPaths_4501Notes/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := goVault.FuzzyPaths("pengn42", 30)
			if err != nil || len(hits) == 0 {
				b.Fatalf("fuzzy: len=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("FuzzyPaths_4501Notes/RustNative", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := rustVault.FuzzyPaths("pengn42", 30)
			if err != nil || len(hits) == 0 {
				b.Fatalf("fuzzy: len=%d err=%v", len(hits), err)
			}
		}
	})

	// 5. Zero-Copy ARM NEON SIMD Cosine Top-K (10,000 x 768 f32 vectors, Top-20)
	const (
		numVecs = 10000
		dims    = 768
		topK    = 20
	)
	rng := rand.New(rand.NewSource(7))
	query := make([]float32, dims)
	for i := range query {
		query[i] = rng.Float32()*2 - 1
	}
	flat := make([]float32, numVecs*dims)
	for i := range flat {
		flat[i] = rng.Float32()*2 - 1
	}
	corpusBuf := PackFloat32Buffer(flat)

	b.Run("TopKCosine_10000x768/PureGo", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := TopKCosinePureGo(query, corpusBuf, dims, topK)
			if err != nil || len(hits) != topK {
				b.Fatalf("cosine: len=%d err=%v", len(hits), err)
			}
		}
	})

	b.Run("TopKCosine_10000x768/RustNativeNEON", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			hits, err := rustVault.TopKCosine(query, corpusBuf, dims, topK)
			if err != nil || len(hits) != topK {
				b.Fatalf("cosine: len=%d err=%v", len(hits), err)
			}
		}
	})
}
