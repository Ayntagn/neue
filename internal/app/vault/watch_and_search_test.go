package vault

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/caelyreth/incipit/modules/vaultcore"
	"github.com/egoist/mygo/native"
)

func TestReadOnlyScanDoesNotPersistPageKeys(t *testing.T) {
	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	note1 := filepath.Join(vaultDir, "Alpha.md")
	note2 := filepath.Join(vaultDir, "Beta.md")
	if err := os.WriteFile(note1, []byte("# Alpha\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(note2, []byte("# Beta\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Mount once so vaults.json exists, then snapshot its exact bytes.
	setupMgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := setupMgr.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dataDir, "vaults.json")
	beforeBytes, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Manager.SetPersistKeys(false) prevents pure-Go and NativeFastBackend scans from rewriting vaults.json.
	mgr1, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	mgr1.SetPersistKeys(false)
	idx1 := NewIndex(mgr1)
	backend1 := NewNativeFastBackend(mgr1)
	defer backend1.Close()
	idx1.SetFastBackend(backend1)
	if err := idx1.IndexVault(vaultDir); err != nil {
		t.Fatalf("IndexVault (native, mgr read-only): %v", err)
	}
	if n, _, _ := idx1.VaultStats(vaultDir); n != 2 {
		t.Fatalf("VaultStats = %d, want 2", n)
	}
	afterBytes1, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes1) {
		t.Fatalf("mgr.SetPersistKeys(false) scan rewrote vaults.json!\nbefore=%s\nafter =%s", beforeBytes, afterBytes1)
	}

	// 2. VaultIndex.SetPersistKeys(false) ALSO prevents rewriting vaults.json even when mgr.PersistKeys() is true.
	mgr2, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	idx2 := NewIndex(mgr2)
	idx2.SetPersistKeys(false)
	backend2 := NewNativeFastBackend(mgr2)
	defer backend2.Close()
	idx2.SetFastBackend(backend2)
	if err := idx2.IndexVault(vaultDir); err != nil {
		t.Fatalf("IndexVault (native, idx read-only): %v", err)
	}
	if err := idx2.IndexFile(note1); err != nil {
		t.Fatalf("IndexFile (idx read-only): %v", err)
	}
	afterBytes2, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(beforeBytes, afterBytes2) {
		t.Fatalf("idx.SetPersistKeys(false) scan rewrote vaults.json!\nbefore=%s\nafter =%s", beforeBytes, afterBytes2)
	}
}

func TestManagerCrossProcessFlockReloadAndMerge(t *testing.T) {
	dataDir := t.TempDir()
	vaultInitial := t.TempDir()
	vaultA := t.TempDir()
	vaultB := t.TempDir()

	// Seed initial vaults.json with vaultInitial.
	seed, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seed.MountVault(vaultInitial); err != nil {
		t.Fatal(err)
	}

	// Simulate two separate processes loading the same baseline vaults.json.
	procA, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	procB, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	noteA1 := filepath.Join(vaultA, "a1.md")
	noteA2 := filepath.Join(vaultA, "a2.md")
	noteB1 := filepath.Join(vaultB, "b1.md")
	noteB2 := filepath.Join(vaultB, "b2.md")

	// Process A mounts vaultA, pins noteA1, and allocates keys for a1/a2.
	if _, err := procA.MountVault(vaultA); err != nil {
		t.Fatalf("procA MountVault: %v", err)
	}
	if err := procA.SetNotePinned(noteA1, true); err != nil {
		t.Fatalf("procA SetNotePinned: %v", err)
	}
	keysA, err := procA.EnsureNoteKeys([]string{noteA1, noteA2})
	if err != nil {
		t.Fatalf("procA EnsureNoteKeys: %v", err)
	}

	// Process B (with stale baseline!) unmounts vaultInitial, mounts vaultB, pins noteB1,
	// and allocates keys for b1/b2 (which would collide with procA's nextKey without merge!).
	if err := procB.UnmountVault(vaultInitial); err != nil {
		t.Fatalf("procB UnmountVault: %v", err)
	}
	if _, err := procB.MountVault(vaultB); err != nil {
		t.Fatalf("procB MountVault: %v", err)
	}
	if err := procB.SetNotePinned(noteB1, true); err != nil {
		t.Fatalf("procB SetNotePinned: %v", err)
	}
	keysB, err := procB.EnsureNoteKeys([]string{noteB1, noteB2})
	if err != nil {
		t.Fatalf("procB EnsureNoteKeys: %v", err)
	}

	// Reload fresh Manager from disk and verify ALL non-conflicting updates survived.
	reloaded, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for _, v := range reloaded.Vaults() {
		roots = append(roots, v.Root)
	}
	normA, _ := normalizeAbsPath(vaultA)
	normB, _ := normalizeAbsPath(vaultB)
	normInit, _ := normalizeAbsPath(vaultInitial)
	wantRoots := []string{normA, normB}
	if !reflect.DeepEqual(roots, wantRoots) {
		t.Fatalf("merged vaults = %v, want %v (initial %s should be unmounted)", roots, wantRoots, normInit)
	}
	if !reloaded.IsNotePinned(noteA1) || !reloaded.IsNotePinned(noteB1) {
		t.Fatalf("merged pinned notes lost pin: A=%v B=%v", reloaded.IsNotePinned(noteA1), reloaded.IsNotePinned(noteB1))
	}

	// All 4 keys must be present and distinct (no collision).
	seenKeys := map[PageKey]string{}
	for _, p := range []string{noteA1, noteA2, noteB1, noteB2} {
		normP, _ := normalizeAbsPath(p)
		k := reloaded.PageKeyForPath(normP)
		if prev, dup := seenKeys[k]; dup {
			t.Fatalf("PageKey collision %d between %s and %s", k, prev, normP)
		}
		seenKeys[k] = normP
	}
	normA1, _ := normalizeAbsPath(noteA1)
	normB1, _ := normalizeAbsPath(noteB1)
	if reloaded.PageKeyForPath(normA1) != keysA[normA1] {
		t.Fatalf("noteA1 key drifted: got %d want %d", reloaded.PageKeyForPath(normA1), keysA[normA1])
	}
	if reloaded.PageKeyForPath(normB1) != keysB[normB1] {
		t.Fatalf("noteB1 key drifted: got %d want %d", reloaded.PageKeyForPath(normB1), keysB[normB1])
	}

	// Concurrent stress test across 4 independent Manager instances sharing dataDir.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			m, err := NewManager(dataDir)
			if err != nil {
				t.Errorf("concurrent NewManager: %v", err)
				return
			}
			for j := 0; j < 10; j++ {
				p := filepath.Join(vaultA, fmt.Sprintf("conc-%d-%d.md", id, j))
				if _, err := m.EnsureNoteKeys([]string{p}); err != nil {
					t.Errorf("concurrent EnsureNoteKeys: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()

	finalMgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	finalMgr.mu.RLock()
	totalKeys := len(finalMgr.pathToKey)
	revKeys := len(finalMgr.keyToPath)
	finalMgr.mu.RUnlock()
	if totalKeys != 4+40 || revKeys != totalKeys {
		t.Fatalf("after concurrent merge: pathToKey=%d keyToPath=%d, want 44", totalKeys, revKeys)
	}
}

func TestHintsOnlyWatcherNanosecondInodeAndRenameCorrelation(t *testing.T) {
	root := t.TempDir()
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		t.Fatal(err)
	}
	dirA := filepath.Join(absRoot, "dirA")
	dirB := filepath.Join(absRoot, "dirB")
	if err := os.MkdirAll(dirA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirB, 0o755); err != nil {
		t.Fatal(err)
	}

	notePath := filepath.Join(dirA, "atomic.md")
	if err := os.WriteFile(notePath, []byte("aaaa"), 0o600); err != nil {
		t.Fatal(err)
	}
	fixedSec := time.Date(2026, 6, 1, 12, 0, 0, 123_000_000, time.UTC)
	if err := os.Chtimes(notePath, fixedSec, fixedSec); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(absRoot); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(absRoot); err != nil {
		t.Fatal(err)
	}
	differ := newHintDiffer(mgr, absRoot)

	// 1. Atomic replacement keeping identical size (4 bytes) and identical millisecond mtime
	//    must STILL emit DeltaWrite because inode changed (and/or nanosecond mtime changed).
	tmp := filepath.Join(dirA, ".tmp-replace")
	if err := os.WriteFile(tmp, []byte("bbbb"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(tmp, fixedSec, fixedSec); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, notePath); err != nil {
		t.Fatal(err)
	}
	deltas := differ.reconcile("dirA")
	if len(deltas) != 1 || deltas[0].Op != DeltaWrite || deltas[0].Path != notePath {
		t.Fatalf("atomic same-size/same-ms replace deltas = %+v, want [DeltaWrite %s]", deltas, notePath)
	}
	if err := idx.IndexFile(notePath); err != nil {
		t.Fatal(err)
	}

	// 2. Sub-millisecond nanosecond mtime change on same inode & same size must emit DeltaWrite.
	//    (Check if filesystem supports sub-millisecond resolution; skip only this subcheck if not.)
	subMsTime := time.Date(2026, 6, 1, 12, 0, 0, 123_456_789, time.UTC)
	if err := os.Chtimes(notePath, subMsTime, subMsTime); err != nil {
		t.Fatal(err)
	}
	if info, serr := os.Stat(notePath); serr == nil && info.ModTime().UnixNano() != fixedSec.UnixNano() {
		deltas = differ.reconcile("dirA")
		if len(deltas) != 1 || deltas[0].Op != DeltaWrite || deltas[0].Path != notePath {
			t.Fatalf("nanosecond mtime bump deltas = %+v, want [DeltaWrite %s]", deltas, notePath)
		}
		if err := idx.IndexFile(notePath); err != nil {
			t.Fatal(err)
		}
	}

	// 3. Same-directory external rename must correlate via (dev, ino) and emit DeltaRename.
	renamedSameDir := filepath.Join(dirA, "renamed.md")
	if err := os.Rename(notePath, renamedSameDir); err != nil {
		t.Fatal(err)
	}
	deltas = differ.reconcile("dirA")
	if len(deltas) != 1 || deltas[0].Op != DeltaRename || deltas[0].OldPath != notePath || deltas[0].Path != renamedSameDir {
		t.Fatalf("same-dir rename deltas = %+v, want [DeltaRename %s -> %s]", deltas, notePath, renamedSameDir)
	}
	if err := idx.RenamePath(notePath, renamedSameDir); err != nil {
		t.Fatal(err)
	}

	// 4. Cross-directory external move in the same debounced batch must correlate into DeltaRename.
	movedCrossDir := filepath.Join(dirB, "moved.md")
	if err := os.Rename(renamedSameDir, movedCrossDir); err != nil {
		t.Fatal(err)
	}
	deltas = differ.reconcileBatch([]string{"dirA", "dirB"})
	if len(deltas) != 1 || deltas[0].Op != DeltaRename || deltas[0].OldPath != renamedSameDir || deltas[0].Path != movedCrossDir {
		t.Fatalf("cross-dir move deltas = %+v, want [DeltaRename %s -> %s]", deltas, renamedSameDir, movedCrossDir)
	}
}

func TestWhitespaceFolderNamesPreserved(t *testing.T) {
	root := t.TempDir()
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		t.Fatal(err)
	}
	spaceDir := filepath.Join(absRoot, "Notes ")
	if err := os.MkdirAll(spaceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	note1 := filepath.Join(spaceDir, "first.md")
	if err := os.WriteFile(note1, []byte("# First\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(absRoot); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(absRoot); err != nil {
		t.Fatal(err)
	}

	direct := idx.DirectNotesMeta(absRoot, "Notes ")
	if len(direct) != 1 || direct[0].Path != note1 {
		t.Fatalf("DirectNotesMeta('Notes ') = %+v, want [%s]", direct, note1)
	}
	stamps := idx.subtreeNoteStamps(absRoot, "Notes ")
	if _, ok := stamps[note1]; !ok {
		t.Fatalf("subtreeNoteStamps('Notes ') missing %s: %+v", note1, stamps)
	}

	differ := newHintDiffer(mgr, absRoot)
	note2 := filepath.Join(spaceDir, "second.md")
	if err := os.WriteFile(note2, []byte("# Second\nworld\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deltas := differ.reconcile("Notes ")
	if len(deltas) != 1 || deltas[0].Op != DeltaCreate || deltas[0].Path != note2 {
		t.Fatalf("reconcile('Notes ') = %+v, want [DeltaCreate %s]", deltas, note2)
	}
}

func TestScanMarkdownMultiBacktickAndIndentedHeadings(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "code.md")
	content := "# Top\n" +
		"    # FourSpaceNotHeading\n" +
		"\t# TabNotHeading\n" +
		"Inline ``[[not-a-link]]`` and `` `[[no]]` `` and ``#notatag``.\n" +
		"Real [[TargetNote]] and #realtag.\n"
	if err := os.WriteFile(note, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	meta, err := scanMarkdownFile(note, dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(meta.Headings) != 1 || meta.Headings[0].Text != "Top" {
		t.Fatalf("scanMarkdownFile headings = %+v, want [Top]", meta.Headings)
	}
	if len(meta.Wikilinks) != 1 || meta.Wikilinks[0].Target != "TargetNote" {
		t.Fatalf("scanMarkdownFile wikilinks = %+v, want [TargetNote]", meta.Wikilinks)
	}
	if !reflect.DeepEqual(meta.Tags, []string{"realtag"}) {
		t.Fatalf("scanMarkdownFile tags = %v, want [realtag]", meta.Tags)
	}
}

type mismatchRelPathStubVault struct {
	returnedRel string
}

func (s *mismatchRelPathStubVault) Close() error                                         { return nil }
func (s *mismatchRelPathStubVault) Scan() ([]vaultcore.NoteMeta, error)                  { return nil, nil }
func (s *mismatchRelPathStubVault) ScanSlim() ([]vaultcore.SlimNoteMeta, error)          { return nil, nil }
func (s *mismatchRelPathStubVault) RemoveFile(string) error                              { return nil }
func (s *mismatchRelPathStubVault) Search(string, int) ([]vaultcore.SearchHit, error)    { return nil, nil }
func (s *mismatchRelPathStubVault) FuzzyPaths(string, int) ([]vaultcore.FuzzyHit, error) { return nil, nil }
func (s *mismatchRelPathStubVault) SearchFolders(string, int) ([]vaultcore.FolderHit, error) {
	return nil, nil
}
func (s *mismatchRelPathStubVault) TopKCosine([]float32, *native.Buffer, int32, int32) ([]vaultcore.VectorHit, error) {
	return nil, nil
}
func (s *mismatchRelPathStubVault) TrimMemory() error { return nil }
func (s *mismatchRelPathStubVault) UpdateFile(string) (vaultcore.NoteMeta, error) {
	return vaultcore.NoteMeta{
		RelPath: s.returnedRel,
		Title:   "Wrong Note",
	}, nil
}

func TestUnixBackslashFilenameAndRelPathVerification(t *testing.T) {
	root := t.TempDir()
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(absRoot, "target.md")
	if err := os.WriteFile(notePath, []byte("# Real Target\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. Verify UpdateAbsPathMeta refuses to publish mismatched RelPath returned by a vault.
	backend := NewNativeFastBackend(nil)
	backend.vaults[absRoot] = &mismatchRelPathStubVault{returnedRel: "other/wrong.md"}
	if _, handled, err := backend.UpdateAbsPathMeta(notePath, 0); err != nil || handled {
		t.Fatalf("UpdateAbsPathMeta mismatch: handled=%v err=%v, want (false, nil)", handled, err)
	}

	// 2. On Unix, verify a literal backslash filename coexisting with a nested file works end-to-end.
	if os.PathSeparator == '\\' {
		return
	}
	if err := os.MkdirAll(filepath.Join(absRoot, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	bsPath := filepath.Join(absRoot, `a\b.md`)
	nestedPath := filepath.Join(absRoot, "a", "b.md")
	if err := os.WriteFile(bsPath, []byte("# Backslash\nbackslash-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedPath, []byte("# Nested\nnested-content\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	nb := NewNativeFastBackend(mgr)
	defer nb.Close()
	idx.SetFastBackend(nb)
	if err := idx.IndexVault(absRoot); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}
	if err := idx.IndexFile(bsPath); err != nil {
		t.Fatalf("IndexFile(a\\b.md): %v", err)
	}
	meta, ok := idx.Note(bsPath)
	if !ok || meta.RelPath != `a\b.md` || meta.Excerpt != "backslash-content" {
		t.Fatalf("Note(a\\b.md) = %+v (ok=%v), want RelPath='a\\b.md' Excerpt='backslash-content'", meta, ok)
	}
}

func TestDeterministicTagSearchSnippet(t *testing.T) {
	root := t.TempDir()
	exactAndChild := filepath.Join(root, "exact.md")
	childrenOnly := filepath.Join(root, "children.md")
	fmOnly := filepath.Join(root, "fm.md")
	if err := os.WriteFile(exactAndChild, []byte("# Exact\nTags: #project/ui #project #project/alpha\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(childrenOnly, []byte("# Children\nTags: #project/zebra #project/alpha #project/mid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fmOnly, []byte("---\ntags: [project/ui, project, project/alpha]\n---\n\n# Frontmatter\nPlain body without hash.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, withNative := range []bool{false, true} {
		idx := NewIndex(nil)
		var nb *NativeFastBackend
		if withNative {
			nb = NewNativeFastBackend(nil)
			idx.SetFastBackend(nb)
		}
		if err := idx.IndexVault(root); err != nil {
			t.Fatal(err)
		}

		for iter := 0; iter < 50; iter++ {
			hits := idx.Search("#project", root, 10)
			if len(hits) != 3 {
				t.Fatalf("native=%v iter %d: Search(#project) returned %d hits, want 3", withNative, iter, len(hits))
			}
			byRel := map[string]SearchHit{}
			for _, h := range hits {
				byRel[h.RelPath] = h
			}
			if got := byRel["exact.md"].Snippet; got != "#project" {
				t.Fatalf("native=%v iter %d: exact.md snippet = %q, want #project", withNative, iter, got)
			}
			if got := byRel["fm.md"].Snippet; got != "#project" {
				t.Fatalf("native=%v iter %d: fm.md snippet = %q, want #project", withNative, iter, got)
			}
			if got := byRel["children.md"].Snippet; got != "#project/alpha" {
				t.Fatalf("native=%v iter %d: children.md snippet = %q, want #project/alpha", withNative, iter, got)
			}
		}
		if nb != nil {
			_ = nb.Close()
		}
	}
}

func TestHintsOnlyWatcherAttachmentCreateRemoveAndSubdirDelete(t *testing.T) {
	root := t.TempDir()
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		t.Fatal(err)
	}
	assetsDir := filepath.Join(absRoot, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(absRoot); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(absRoot); err != nil {
		t.Fatal(err)
	}

	differ := newHintDiffer(mgr, absRoot)

	// 1. Creating a PDF in assets/ emits DeltaAttachment.
	pdfPath := filepath.Join(assetsDir, "spec.pdf")
	if err := os.WriteFile(pdfPath, []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	if deltas := differ.reconcile("assets"); len(deltas) != 1 || deltas[0].Op != DeltaAttachment {
		t.Fatalf("pdf create deltas = %+v, want [DeltaAttachment]", deltas)
	}

	// 2. Reconciling again with no changes emits 0 deltas.
	if deltas := differ.reconcile("assets"); len(deltas) != 0 {
		t.Fatalf("unchanged assets deltas = %+v, want empty", deltas)
	}

	// 3. Removing assets/ directory emits DeltaAttachment plus the IsDir DeltaRemove.
	if err := os.RemoveAll(assetsDir); err != nil {
		t.Fatal(err)
	}
	deltas := differ.reconcile("assets")
	hasAttach, hasDirRemove := false, false
	for _, d := range deltas {
		if d.Op == DeltaAttachment {
			hasAttach = true
		}
		if d.Op == DeltaRemove && d.IsDir {
			hasDirRemove = true
		}
	}
	if !hasAttach || !hasDirRemove {
		t.Fatalf("assets remove deltas = %+v, want DeltaAttachment and IsDir DeltaRemove", deltas)
	}
}
