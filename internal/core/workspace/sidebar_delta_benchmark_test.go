// spec: EV-UI-188 / EV-MYGO-253 / EV-MYGO-309

package workspace_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"object-na.local/vaultdelta"
)

func BenchmarkVaultRefresh(b *testing.B) {
	scope := vaultdelta.Hints("Folder-00/Section-00")
	readScoped := func(vault *workspace.Vault, previous []workspace.Entry, _ []string) ([]workspace.Entry, error) {
		entries, used, err := vault.RefreshSidebarEntries(previous, false, scope)
		if err == nil && used.Full() {
			err = errors.New("leaf change unexpectedly needed a full scan")
		}
		return entries, err
	}
	b.Run("full", func(b *testing.B) {
		benchmarkVaultRefresh(b, func(vault *workspace.Vault, _ []workspace.Entry, _ []string) ([]workspace.Entry, error) {
			return vault.SidebarEntries(false)
		}, false)
	})
	b.Run("scoped", func(b *testing.B) {
		benchmarkVaultRefresh(b, readScoped, false)
	})
	b.Run("ScopedIncremental", func(b *testing.B) {
		benchmarkVaultRefresh(b, readScoped, true)
	})
	b.Run("ExactIncremental", func(b *testing.B) {
		benchmarkVaultRefresh(b, func(vault *workspace.Vault, previous []workspace.Entry, paths []string) ([]workspace.Entry, error) {
			if entries, exact := vault.RefreshSidebarFiles(previous, paths); exact {
				return entries, nil
			}
			return readScoped(vault, previous, paths)
		}, true)
	})
}

func benchmarkVaultRefresh(b *testing.B, readEntries func(*workspace.Vault, []workspace.Entry, []string) ([]workspace.Entry, error), incremental bool) {
	for _, operation := range []string{"save", "rename"} {
		b.Run(operation, func(b *testing.B) {
			root := b.TempDir()
			makeRefreshFixture(b, root)
			vault, err := workspace.Open(root)
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = vault.Close() })
			if incremental && !vault.HasIndexedTextVersions() {
				b.Skip("the fixture volume does not supply reusable note versions")
			}
			entries, err := vault.SidebarEntries(false)
			if err != nil {
				b.Fatal(err)
			}
			var previous *vaultindex.Index
			previous, err = previous.RefreshMetadata(vault, entries)
			if err != nil {
				b.Fatal(err)
			}
			const (
				source  = "Folder-00/Section-00/Note-0000.md"
				renamed = "Folder-00/Section-00/Renamed-0000.md"
			)
			first := filepath.Join(root, filepath.FromSlash(source))
			second := filepath.Join(root, filepath.FromSlash(renamed))
			changedPaths := []string{source}
			if operation == "rename" {
				changedPaths = append(changedPaths, renamed)
			}
			b.ReportAllocs()
			var round int
			var treeTime, indexTime time.Duration
			for b.Loop() {
				b.StopTimer()
				if operation == "save" {
					err = os.WriteFile(first, fmt.Appendf(nil, "# Updated\n\n[[Note-0001]] #round-%d\n", round), 0o600)
				} else {
					err = os.Rename(first, second)
					first, second = second, first
				}
				if err != nil {
					b.Fatal(err)
				}
				round++
				b.StartTimer()
				start := time.Now()
				entries, err = readEntries(vault, entries, changedPaths)
				if err != nil {
					b.Fatal(err)
				}
				treeTime += time.Since(start)
				start = time.Now()
				if incremental {
					previous, err = previous.RefreshMetadataPaths(vault, entries, changedPaths)
				} else {
					previous, err = previous.RefreshMetadata(vault, entries)
				}
				if err != nil {
					b.Fatal(err)
				}
				indexTime += time.Since(start)
			}
			b.ReportMetric(float64(treeTime.Nanoseconds())/float64(b.N), "tree-ns/op")
			b.ReportMetric(float64(indexTime.Nanoseconds())/float64(b.N), "metadata-ns/op")
			if operation == "save" {
				want := fmt.Sprintf("round-%d", round-1)
				if got := previous.Tags(source); len(got) != 1 || got[0] != want {
					b.Fatalf("saved tags = %v, want [%s]", got, want)
				}
			} else {
				live, removed, wantLinks := source, renamed, 1
				if round%2 == 1 {
					live, removed, wantLinks = renamed, source, 0
				}
				if previous.Tags(live) == nil || previous.Tags(removed) != nil || len(previous.LinksFrom("Index.md")) != wantLinks {
					b.Fatalf("rename did not update the indexed paths and incoming link for %s", live)
				}
			}
		})
	}
}

func makeRefreshFixture(b *testing.B, root string) {
	b.Helper()
	if err := os.WriteFile(filepath.Join(root, "Index.md"), []byte("# Synthetic index\n\n[[Note-0000]]\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	for folder := range 9 {
		for section := range 10 {
			directory := filepath.Join(root, fmt.Sprintf("Folder-%02d", folder), fmt.Sprintf("Section-%02d", section))
			if err := os.MkdirAll(directory, 0o700); err != nil {
				b.Fatal(err)
			}
			for note := range 50 {
				id := (folder*10+section)*50 + note
				filename := filepath.Join(directory, fmt.Sprintf("Note-%04d.md", id))
				text := fmt.Sprintf("---\ncategory: section-%02d\n---\n\n# Note %d\n\n[[Note-%04d]] #benchmark\n\n%s\n",
					section, id, (id+1)%4500, strings.Repeat("Synthetic Markdown content. ", 4))
				if err := os.WriteFile(filename, []byte(text), 0o600); err != nil {
					b.Fatal(err)
				}
			}
		}
	}
}
