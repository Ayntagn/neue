package vaultindex

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cyberwriter/internal/core/workspace"
)

func TestGraphScannersMatchExpectedEdgeCases(t *testing.T) {
	src := "Intro [[Alpha]] and [[Dir/Beta.md#Heading|Display]] and [[alpha]] and [[Broken]Link]] and [[Nested[[Ok]]].\n" +
		"Tags: #valid-tag #Camel_123 #fff #aabbcc not#tag\n\t#indented-tag\n"
	gotTargets := collectGraphTargets(src)
	wantTargets := []string{"alpha", "beta", "nested[[ok"}
	if !slices.Equal(gotTargets, wantTargets) {
		t.Fatalf("collectGraphTargets = %v, want %v", gotTargets, wantTargets)
	}
	gotTags := collectGraphTags(src, "tags: [FrontTag, \"#Quoted\"]\n")
	wantTags := []string{"camel_123", "fronttag", "indented-tag", "quoted", "valid-tag"}
	if !slices.Equal(gotTags, wantTags) {
		t.Fatalf("collectGraphTags = %v, want %v", gotTags, wantTags)
	}
}

func BenchmarkVaultIndexRefreshMetadata500(b *testing.B) {
	dir := b.TempDir()
	for i := range 500 {
		sub := filepath.Join(dir, fmt.Sprintf("folder-%02d", i%10))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			b.Fatal(err)
		}
		name := filepath.Join(sub, fmt.Sprintf("note-%04d.md", i))
		content := fmt.Sprintf("---\ntitle: Note %d\ntags: [topic-%d, bench]\n---\n\n# Note %d\n\nSee [[note-%04d]] and [[note-%04d|alias]] with #inline-%d.\n\n```go\nfunc f%d() int { return %d }\n```\n",
			i, i%25, i, (i+1)%500, (i+7)%500, i%20, i, i)
		if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	vault, err := workspace.Open(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer vault.Close()
	entries, err := vault.SidebarEntries(false)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		var idx *Index
		built, err := idx.RefreshMetadata(vault, entries)
		if err != nil || len(built.notes) != 500 {
			b.Fatalf("RefreshMetadata failed: %v", err)
		}
	}
}
