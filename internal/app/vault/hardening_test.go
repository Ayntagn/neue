package vault

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSaveNoteCheckedConflictDeletedAndForceBackup(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(tmp, "note.md")
	writeTestFile(t, notePath, "initial content\n")

	dn, err := mgr.LoadNote(notePath)
	if err != nil {
		t.Fatalf("LoadNote: %v", err)
	}

	// External writer modifies file on disk.
	externalContent := "external writer edit\n"
	writeTestFile(t, notePath, externalContent)
	externalHash := sha256.Sum256([]byte(externalContent))

	// Ordinary checked save MUST fail with ErrExternalConflict and NOT overwrite disk.
	_, err = mgr.SaveNoteIfUnchanged(notePath, dn.Snapshot, dn.SourceMap, dn.Hash, dn.Mtime)
	if !errors.Is(err, ErrExternalConflict) {
		t.Fatalf("SaveNoteIfUnchanged err = %v, want ErrExternalConflict", err)
	}
	var ce *ExternalConflictError
	if !errors.As(err, &ce) {
		t.Fatalf("expected *ExternalConflictError, got %T", err)
	}
	if ce.DiskHash != externalHash || ce.ExpectedHash != dn.Hash || ce.DiskMtime.IsZero() {
		t.Fatalf("unexpected conflict details: %+v", ce)
	}
	diskNow, _ := os.ReadFile(notePath)
	if string(diskNow) != externalContent {
		t.Fatalf("conflict save overwrote disk: got %q, want %q", string(diskNow), externalContent)
	}

	// Keep Mine (Force: true) when disk changed since ExpectedHash MUST write a
	// timestamped conflict backup copy before overwriting.
	localContent := "local user draft\n"
	res, err := mgr.SaveBytesChecked(notePath, []byte(localContent), SaveOptions{
		ExpectedHash:    dn.Hash,
		HasExpectedHash: true,
		ExpectedModTime: dn.Mtime,
		Force:           true,
	})
	if err != nil {
		t.Fatalf("Force SaveBytesChecked: %v", err)
	}
	if res.ConflictCopyPath == "" {
		t.Fatal("expected ConflictCopyPath to be created on forced overwrite of diverged file")
	}
	if !strings.Contains(filepath.Base(res.ConflictCopyPath), "note.conflict-") {
		t.Fatalf("unexpected conflict backup filename: %s", res.ConflictCopyPath)
	}
	backupRaw, err := os.ReadFile(res.ConflictCopyPath)
	if err != nil {
		t.Fatalf("read conflict backup: %v", err)
	}
	if string(backupRaw) != externalContent {
		t.Fatalf("conflict backup content = %q, want %q", string(backupRaw), externalContent)
	}
	diskAfter, _ := os.ReadFile(notePath)
	if string(diskAfter) != localContent {
		t.Fatalf("disk after Force save = %q, want %q", string(diskAfter), localContent)
	}

	// Remove file on disk -> checked save with Force=false MUST return ErrFileDeleted.
	if err := os.Remove(notePath); err != nil {
		t.Fatal(err)
	}
	_, err = mgr.SaveBytesChecked(notePath, []byte("draft\n"), SaveOptions{
		ExpectedHash:    res.Hash,
		HasExpectedHash: true,
	})
	if !errors.Is(err, ErrFileDeleted) {
		t.Fatalf("deleted checked save err = %v, want ErrFileDeleted", err)
	}
}

func TestSavePreservesSymlinkAndSerializesAliases(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	targetDir := filepath.Join(tmp, "real")
	linkDir := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}

	targetPath := filepath.Join(targetDir, "real-note.md")
	linkPath := filepath.Join(linkDir, "alias-note.md")
	writeTestFile(t, targetPath, "original via symlink\n")
	if err := os.Symlink(targetPath, linkPath); err != nil {
		t.Fatalf("os.Symlink: %v", err)
	}

	dn, err := mgr.LoadNote(linkPath)
	if err != nil {
		t.Fatalf("LoadNote(symlink): %v", err)
	}

	// Save via symlink with matching baseline hash -> updates target and keeps symlink intact.
	res, err := mgr.SaveBytesChecked(linkPath, []byte("updated via symlink\n"), SaveOptions{
		ExpectedHash:    dn.Hash,
		HasExpectedHash: true,
	})
	if err != nil {
		t.Fatalf("SaveBytesChecked(symlink): %v", err)
	}
	linfo, err := os.Lstat(linkPath)
	if err != nil {
		t.Fatalf("Lstat(symlink): %v", err)
	}
	if linfo.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced with regular file! mode=%v", linfo.Mode())
	}
	targetRaw, _ := os.ReadFile(targetPath)
	if string(targetRaw) != "updated via symlink\n" {
		t.Fatalf("target content = %q, want updated via symlink", string(targetRaw))
	}

	// External edit through targetPath MUST be detected as conflict when saving via linkPath.
	writeTestFile(t, targetPath, "external edit on target\n")
	_, err = mgr.SaveBytesChecked(linkPath, []byte("stale write\n"), SaveOptions{
		ExpectedHash:    res.Hash,
		HasExpectedHash: true,
	})
	if !errors.Is(err, ErrExternalConflict) {
		t.Fatalf("conflict through symlink alias err = %v, want ErrExternalConflict", err)
	}

	// Concurrent writes across symlink alias and real target must serialize cleanly under -race.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			p := linkPath
			if n%2 == 1 {
				p = targetPath
			}
			_, werr := mgr.SaveBytesChecked(p, []byte(fmt.Sprintf("concurrent-%d\n", n)), SaveOptions{})
			if werr != nil {
				t.Errorf("concurrent write %d failed: %v", n, werr)
			}
		}(i)
	}
	wg.Wait()
	if linfo2, err := os.Lstat(linkPath); err != nil || linfo2.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink lost after concurrent writes: err=%v mode=%v", err, linfo2.Mode())
	}
}

func TestEnsureNoteKeysBatchPersistence(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	paths := make([]string, 50)
	for i := range paths {
		paths[i] = filepath.Join(tmp, "vault", fmt.Sprintf("note-%02d.md", i))
	}
	keys, err := mgr.EnsureNoteKeys(paths)
	if err != nil {
		t.Fatalf("EnsureNoteKeys: %v", err)
	}
	if len(keys) != len(paths) {
		t.Fatalf("got %d keys, want %d", len(keys), len(paths))
	}

	// Reload manager and verify all 50 keys persisted identically.
	mgr2, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range paths {
		norm, _ := normalizeAbsPath(p)
		want := keys[norm]
		if got := mgr2.PageKeyForPath(p); got != want {
			t.Fatalf("path %s key mismatch after reload: got %d, want %d", p, got, want)
		}
	}
}

type failingBackend struct{}

func (failingBackend) ScanVault(string) ([]NoteMeta, error) {
	return nil, errors.New("simulated recoverable backend scan error")
}

func (failingBackend) Search(string, string, int) ([]SearchHit, error) {
	return nil, errors.New("simulated search failure")
}

func TestIndexVaultFallsBackOnRecoverableBackendError(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "Vault")
	writeTestFile(t, filepath.Join(root, "Note.markdown"), "# Fallback Note\n\nStill **indexed** via Go walker.\n")

	idx := NewIndex(mgr)
	idx.SetFastBackend(failingBackend{})
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault should fall back cleanly on recoverable backend error, got: %v", err)
	}
	notes := idx.Notes(root)
	if len(notes) != 1 || notes[0].RelPath != "Note.markdown" {
		t.Fatalf("unexpected fallback notes: %+v", notes)
	}
}

func TestNativeBackendMetadataParityLooseSearchUnmountAndRename(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "Vault")
	loosePath := filepath.Join(tmp, "scratch-loose.md")

	writeTestFile(t, filepath.Join(root, "Quantum.md"), `---
aliases: [QC Primer]
tags: [physics/quantum]
---
# Quantum

This **bold** and ==highlighted== line mentions [[Relativity|Einstein Theory]] cleanly.
`)
	writeTestFile(t, filepath.Join(root, "Relativity.markdown"), `# Relativity

Discusses QC Primer in plain prose without wikilink brackets yet.
`)
	writeTestFile(t, loosePath, `# Loose Scratch

Unique loose keyword xylophone-nebula lives only outside mounted roots.
`)

	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.OpenLooseFile(loosePath); err != nil {
		t.Fatal(err)
	}

	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)

	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}
	if err := idx.IndexFile(loosePath); err != nil {
		t.Fatalf("IndexFile(loose): %v", err)
	}

	// 1. Metadata parity on initial mount (before opening any note):
	//    - Plain-text stripped Excerpt without raw ** / == syntax.
	//    - Frontmatter alias resolution.
	//    - Unlinked mentions over unopened notes' body text.
	qPath := filepath.Join(root, "Quantum.md")
	rPath := filepath.Join(root, "Relativity.markdown")
	qMeta, ok := idx.Note(qPath)
	if !ok {
		t.Fatal("missing Quantum.md after NativeFastBackend mount")
	}
	if strings.Contains(qMeta.Excerpt, "**") || strings.Contains(qMeta.Excerpt, "==") || strings.Contains(qMeta.Excerpt, "[[") {
		t.Fatalf("Excerpt kept raw markdown syntax: %q", qMeta.Excerpt)
	}
	if !strings.Contains(qMeta.Excerpt, "This bold and highlighted line mentions Einstein Theory cleanly.") {
		t.Fatalf("unexpected stripped Excerpt: %q", qMeta.Excerpt)
	}
	if !slices.Contains(qMeta.Aliases, "QC Primer") {
		t.Fatalf("missing frontmatter alias on initial mount: %+v", qMeta.Aliases)
	}
	if resolved, ok := idx.ResolveWikilink(rPath, "QC Primer"); !ok || resolved != qPath {
		t.Fatalf("ResolveWikilink(alias) on initial mount = %q, %v; want %q", resolved, ok, qPath)
	}
	mentions := idx.UnlinkedMentions(qPath)
	if len(mentions) != 1 || mentions[0].SourcePath != rPath || mentions[0].MatchedTerm != "QC Primer" {
		t.Fatalf("UnlinkedMentions on initial mount = %+v, want match from Relativity.markdown", mentions)
	}

	// 2. Search MUST return loose-file matches even when NativeFastBackend returns empty for mounted roots.
	looseHits := idx.Search("xylophone-nebula", "", 10)
	if len(looseHits) != 1 || looseHits[0].Path != loosePath {
		t.Fatalf("Search for loose-only term = %+v, want %s", looseHits, loosePath)
	}

	// 3. RenamePath MUST remove the old path and index the new path in both Go & NativeFastBackend.
	renamedPath := filepath.Join(root, "Einstein.markdown")
	if err := os.Rename(rPath, renamedPath); err != nil {
		t.Fatal(err)
	}
	if err := idx.RenamePath(rPath, renamedPath); err != nil {
		t.Fatalf("RenamePath: %v", err)
	}
	if hits := idx.Search("without wikilink brackets", "", 10); len(hits) != 1 || hits[0].Path != renamedPath {
		t.Fatalf("Search after RenamePath = %+v, want only %s (no stale %s)", hits, renamedPath, rPath)
	}
	for _, h := range idx.Search("Relativity", "", 10) {
		if h.Path == rPath {
			t.Fatalf("stale old path %s lingered in Search results after RenamePath", rPath)
		}
	}

	// 4. UnmountRoot MUST purge the native corpus so unmounted notes never linger in search.
	idx.UnmountRoot(root)
	if hits := idx.Search("Quantum", "", 10); len(hits) != 0 {
		t.Fatalf("Search after UnmountRoot returned stale hits: %+v", hits)
	}
	if backend.HasRoot(root) {
		t.Fatal("expected NativeFastBackend.HasRoot(root) == false after UnmountRoot")
	}
	// Loose file MUST still be searchable after unmounting the vault!
	if hits := idx.Search("xylophone-nebula", "", 10); len(hits) != 1 || hits[0].Path != loosePath {
		t.Fatalf("loose note lost after UnmountRoot: %+v", hits)
	}
	_ = time.Now()
}
