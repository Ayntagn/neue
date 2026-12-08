package vault

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestNativeFastBackendScanAndSearch(t *testing.T) {
	root := t.TempDir()
	notes := map[string]string{
		"Alpha.md":          "---\ntitle: Alpha Note\ntags: [research/2026]\n---\n\n# Alpha Note\n\nLinks to [[Beta|Beta Alias]] with 潮汐信号.\n",
		"Research/Beta.md":  "# Beta\n\nSecond note referencing [[Alpha]].\n",
		"Archive/Alpha.md":  "# Alpha Note\n\nDuplicate title in Archive.\n",
	}
	for rel, content := range notes {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()

	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault via NativeFastBackend: %v", err)
	}
	if got := len(idx.Notes(root)); got != 3 {
		t.Fatalf("indexed %d notes, want 3", got)
	}
	hits := idx.Search("潮汐信号", root, 10)
	if len(hits) != 1 || hits[0].RelPath != "Alpha.md" {
		t.Fatalf("Search(\"潮汐信号\") = %+v, want Alpha.md", hits)
	}
	fuzzy, err := backend.FuzzyPaths(root, "rbeta", 5)
	if err != nil || len(fuzzy) == 0 || fuzzy[0].RelPath != "Research/Beta.md" {
		t.Fatalf("FuzzyPaths(\"rbeta\") = %+v, err=%v", fuzzy, err)
	}
	backlinks := idx.Backlinks(filepath.Join(root, "Research", "Beta.md"))
	if len(backlinks) != 1 || backlinks[0].SourceRel != "Alpha.md" {
		t.Fatalf("Backlinks(Beta) = %+v, want Alpha.md", backlinks)
	}
}

func TestTOMLFrontmatterScanVaultAndIndexFileParity(t *testing.T) {
	root := t.TempDir()
	notePath := filepath.Join(root, "TomlDoc.md")
	content := strings.Join([]string{
		"+++",
		`title = "TOML Deep Dive"`,
		`aliases = ["Toml Alias", "Second Alias"]`,
		`tags = ["research/toml", "#vault/core"]`,
		`status = "draft"`,
		`rating = 5`,
		"+++",
		"",
		"# Overview",
		"",
		"Body mentions #body/tag and [[TargetNote]].",
		"",
	}, "\n")
	if err := os.WriteFile(notePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}

	// 1. Scan via Rust native FastBackend (ScanVault)
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	nativeIdx := NewIndex(mgr)
	nativeIdx.SetFastBackend(backend)
	if err := nativeIdx.IndexVault(root); err != nil {
		t.Fatalf("native IndexVault: %v", err)
	}
	nativeMeta, ok := nativeIdx.Note(notePath)
	if !ok {
		t.Fatal("native note missing after IndexVault")
	}

	// 2. Scan via single-file Go refresh (IndexFile)
	goIdx := NewIndex(mgr)
	if err := goIdx.IndexFile(notePath); err != nil {
		t.Fatalf("go IndexFile: %v", err)
	}
	goMeta, ok := goIdx.Note(notePath)
	if !ok {
		t.Fatal("go note missing after IndexFile")
	}

	if len(nativeMeta.Properties) == 0 {
		t.Fatal("native ScanVault lost TOML frontmatter Properties")
	}
	if !reflect.DeepEqual(nativeMeta.Properties, goMeta.Properties) {
		t.Fatalf("Properties mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Properties, goMeta.Properties)
	}
	if !reflect.DeepEqual(nativeMeta.Aliases, goMeta.Aliases) {
		t.Fatalf("Aliases mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Aliases, goMeta.Aliases)
	}
	if !reflect.DeepEqual(nativeMeta.Tags, goMeta.Tags) {
		t.Fatalf("Tags mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Tags, goMeta.Tags)
	}
}
