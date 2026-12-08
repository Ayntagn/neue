package vault

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestSearchFoldersNativeAndGoParity(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "Vault")
	writeTestFile(t, filepath.Join(root, "Work", "2026", "Q4", "Plan.md"), "# Plan\n")
	writeTestFile(t, filepath.Join(root, "Work", "2026", "Q4", "Budget.md"), "# Budget\n")
	writeTestFile(t, filepath.Join(root, "Work", "2026", "Q4", "Retro.md"), "# Retro\n")
	writeTestFile(t, filepath.Join(root, "Work", "2026", "Q3", "Summary.md"), "# Summary\n")
	writeTestFile(t, filepath.Join(root, "Work", "Q4-Archive", "Old.md"), "# Old\n")
	writeTestFile(t, filepath.Join(root, "Personal", "2026", "Journal.md"), "# Journal\n")
	writeTestFile(t, filepath.Join(root, ".trash", "Q4", "Removed.md"), "# Removed\n")
	writeTestFile(t, filepath.Join(root, ".objectna", "drafts", "Draft.md"), "# Draft\n")

	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}
	q4Abs := filepath.Join(root, "Work", "2026", "Q4")
	if err := mgr.SetFolderPinned(q4Abs, true); err != nil {
		t.Fatal(err)
	}

	// 1. NativeFastBackend (Rust vaultcore)
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	nativeIdx := NewIndex(mgr)
	nativeIdx.SetFastBackend(backend)
	if err := nativeIdx.IndexVault(root); err != nil {
		t.Fatalf("native IndexVault: %v", err)
	}

	// 2. Pure-Go VaultIndex (no FastBackend)
	goIdx := NewIndex(mgr)
	if err := goIdx.IndexVault(root); err != nil {
		t.Fatalf("go IndexVault: %v", err)
	}

	for _, tc := range []struct {
		name      string
		idx       *VaultIndex
	}{
		{"NativeRust", nativeIdx},
		{"PureGo", goIdx},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Path-segment query "work/q4" matches Work/2026/Q4 first with Pinned=true.
			segHits := tc.idx.SearchFolders("work/q4", 10)
			if len(segHits) == 0 || segHits[0].RelPath != "Work/2026/Q4" {
				t.Fatalf("SearchFolders(\"work/q4\") = %+v, want Work/2026/Q4 first", segHits)
			}
			if segHits[0].NoteCount != 3 || segHits[0].Breadcrumb != "Work / 2026" || !segHits[0].Pinned {
				t.Fatalf("unexpected Work/2026/Q4 hit metadata: %+v", segHits[0])
			}

			// Exact name "2026": Work/2026 (4 notes, 2 subfolders) > Personal/2026 (1 note).
			yHits := tc.idx.SearchFolders("2026", 10)
			if len(yHits) < 2 || yHits[0].RelPath != "Work/2026" || yHits[0].NoteCount != 4 || yHits[0].SubfolderCount != 2 {
				t.Fatalf("SearchFolders(\"2026\") = %+v, want Work/2026 (4 notes, 2 subfolders) first", yHits)
			}

			// Hidden/system folders must never appear.
			for _, h := range tc.idx.SearchFolders("", 50) {
				if strings.Contains(h.RelPath, ".trash") || strings.Contains(h.RelPath, ".objectna") {
					t.Fatalf("system/hidden folder leaked into SearchFolders: %+v", h)
				}
			}
		})
	}
}

func TestDraftStoreAtomicOutsideVaultAndConcurrent(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "appdata")
	vaultDir := filepath.Join(tmp, "Vault")
	noteA := filepath.Join(vaultDir, "Alpha.md")
	noteB := filepath.Join(vaultDir, "Beta.md")
	writeTestFile(t, noteA, "# Alpha\n")
	writeTestFile(t, noteB, "# Beta\n")

	store, err := NewDraftStore(dataDir)
	if err != nil {
		t.Fatalf("NewDraftStore: %v", err)
	}
	if store.HasDraft(noteA) {
		t.Fatal("expected HasDraft(noteA) == false initially")
	}

	if err := store.WriteDraft(noteA, []byte("# Alpha\nUnsaved edits"), "hashA", "autosave"); err != nil {
		t.Fatalf("WriteDraft A: %v", err)
	}
	if err := store.WriteDraft(noteB, []byte("# Beta\nCrash recovery"), "hashB", "conflict"); err != nil {
		t.Fatalf("WriteDraft B: %v", err)
	}
	if !store.HasDraft(noteA) || !store.HasDraft(noteB) {
		t.Fatal("expected HasDraft true after WriteDraft")
	}

	entry, ok := store.LoadDraft(noteA)
	if !ok {
		t.Fatal("LoadDraft(noteA) returned false")
	}
	if string(entry.Content) != "# Alpha\nUnsaved edits" || entry.BaseHash != "hashA" || entry.Reason != "autosave" || entry.SavedAt.IsZero() {
		t.Fatalf("unexpected draft entry: %+v", entry)
	}

	list, err := store.ListDrafts()
	if err != nil || len(list) != 2 {
		t.Fatalf("ListDrafts = %d, err=%v; want 2", len(list), err)
	}

	// Verify ZERO draft files were written inside vaultDir!
	entries, err := os.ReadDir(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("vaultDir polluted with extra files: %v", entries)
	}

	// Concurrent writes under -race.
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			if err := store.WriteDraft(noteA, []byte(fmt.Sprintf("rev-%d", n)), "hashA", "typing"); err != nil {
				t.Errorf("concurrent WriteDraft %d: %v", n, err)
			}
			_, _ = store.LoadDraft(noteA)
		}(i)
	}
	wg.Wait()

	if err := store.ClearDraft(noteA); err != nil {
		t.Fatalf("ClearDraft: %v", err)
	}
	if store.HasDraft(noteA) {
		t.Fatal("HasDraft(noteA) still true after ClearDraft")
	}
	if _, ok := store.LoadDraft(noteA); ok {
		t.Fatal("LoadDraft(noteA) still loaded after ClearDraft")
	}
}

func TestFileOpsCreateRenameMoveDuplicateTrashRestoreAndPin(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "appdata")
	vaultA := filepath.Join(tmp, "VaultA")
	vaultB := filepath.Join(tmp, "VaultB")
	if err := os.MkdirAll(vaultA, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(vaultB, 0o755); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(vaultA); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(vaultB); err != nil {
		t.Fatal(err)
	}

	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)
	if err := idx.IndexVault(vaultA); err != nil {
		t.Fatal(err)
	}

	// 1. CreateNoteInDir (sanitization + collision avoidance + indexing)
	p1, k1, err := mgr.CreateNoteInDir(filepath.Join(vaultA, "Projects"), "Q4: Launch / Plan?", "# Q4 Launch Plan\n\nInitial draft with unique-omega.\n")
	if err != nil {
		t.Fatalf("CreateNoteInDir: %v", err)
	}
	if filepath.Base(p1) != "Q4 Launch Plan.md" {
		t.Fatalf("sanitized filename = %q, want Q4 Launch Plan.md", filepath.Base(p1))
	}
	if !IsDiskPageKey(k1) {
		t.Fatalf("expected disk PageKey, got %d", k1)
	}
	p1Dup, k1Dup, err := mgr.CreateNoteInDir(filepath.Join(vaultA, "Projects"), "Q4: Launch / Plan?", "# Second\n")
	if err != nil {
		t.Fatalf("CreateNoteInDir collision: %v", err)
	}
	if filepath.Base(p1Dup) != "Q4 Launch Plan 2.md" || k1Dup == k1 {
		t.Fatalf("collision path=%q key=%d (orig=%d)", p1Dup, k1Dup, k1)
	}
	if hits := idx.Search("unique-omega", vaultA, 5); len(hits) != 1 || hits[0].Path != p1 {
		t.Fatalf("newly created note not searchable: %+v", hits)
	}

	// Pin p1, Projects folder, and VaultB; verify VaultB sorts first.
	if err := mgr.SetNotePinned(p1, true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetFolderPinned(filepath.Join(vaultA, "Projects"), true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetVaultPinned(vaultB, true); err != nil {
		t.Fatal(err)
	}
	if vaults := mgr.Vaults(); len(vaults) != 2 || vaults[0].Root != vaultB || !vaults[0].Pinned {
		t.Fatalf("expected pinned VaultB first, got %+v", vaults)
	}

	// 2. RenameNote: MUST preserve exact PageKey, migrate pin, leave zero stale keys!
	renamed, kRenamed, err := mgr.RenameNote(p1, "Q4 Final: Roadmap*")
	if err != nil {
		t.Fatalf("RenameNote: %v", err)
	}
	if filepath.Base(renamed) != "Q4 Final Roadmap.md" {
		t.Fatalf("renamed base = %q, want Q4 Final Roadmap.md", filepath.Base(renamed))
	}
	if kRenamed != k1 {
		t.Fatalf("RenameNote changed PageKey: got %d, want %d", kRenamed, k1)
	}
	if resolved, ok := mgr.PathForPageKey(k1); !ok || resolved != renamed {
		t.Fatalf("PathForPageKey(%d) = %q, %v; want %q", k1, resolved, ok, renamed)
	}
	// Verify no stale old path remains in pathToKey.
	mgr.mu.RLock()
	_, staleExists := mgr.pathToKey[p1]
	mgr.mu.RUnlock()
	if staleExists {
		t.Fatalf("stale path %q leaked in pathToKey after RenameNote", p1)
	}
	if !mgr.IsNotePinned(renamed) || mgr.IsNotePinned(p1) {
		t.Fatalf("pin did not migrate on RenameNote: new=%v old=%v", mgr.IsNotePinned(renamed), mgr.IsNotePinned(p1))
	}
	if hits := idx.Search("unique-omega", vaultA, 5); len(hits) != 1 || hits[0].Path != renamed {
		t.Fatalf("Search after RenameNote = %+v, want only %s", hits, renamed)
	}

	// 3. MoveNote into Archive/2026: preserves PageKey, updates index & folder search!
	destDir := filepath.Join(vaultA, "Archive", "2026")
	moved, kMoved, err := idx.MoveNote(renamed, destDir)
	if err != nil {
		t.Fatalf("MoveNote: %v", err)
	}
	if filepath.Dir(moved) != destDir || kMoved != k1 {
		t.Fatalf("MoveNote path=%q key=%d (want dir=%q key=%d)", moved, kMoved, destDir, k1)
	}
	if !mgr.IsNotePinned(moved) {
		t.Fatal("pin lost after MoveNote")
	}
	if fHits := idx.SearchFolders("archive/2026", 5); len(fHits) == 0 || fHits[0].RelPath != "Archive/2026" {
		t.Fatalf("SearchFolders after MoveNote = %+v, want Archive/2026", fHits)
	}

	// 4. DuplicateNote: copies bytes to `<stem> Copy.md`, allocates new PageKey!
	origBytes, err := os.ReadFile(moved)
	if err != nil {
		t.Fatal(err)
	}
	copyPath, kCopy, err := idx.DuplicateNote(moved)
	if err != nil {
		t.Fatalf("DuplicateNote: %v", err)
	}
	if filepath.Base(copyPath) != "Q4 Final Roadmap Copy.md" || kCopy == k1 || !IsDiskPageKey(kCopy) {
		t.Fatalf("unexpected duplicate path=%q key=%d", copyPath, kCopy)
	}
	copyBytes, err := os.ReadFile(copyPath)
	if err != nil || !bytes.Equal(copyBytes, origBytes) {
		t.Fatalf("duplicate content mismatch: err=%v", err)
	}
	if _, ok := idx.Note(copyPath); !ok {
		t.Fatal("duplicated note missing from VaultIndex")
	}

	// 5. TrashNote + RestoreTrashedNote (Undo): zero permanent loss, exact bytes restored!
	trashedPath, err := idx.TrashNote(moved)
	if err != nil {
		t.Fatalf("TrashNote: %v", err)
	}
	if !strings.HasPrefix(trashedPath, filepath.Join(dataDir, "trash")) {
		t.Fatalf("trashedPath %q not inside dataDir/trash", trashedPath)
	}
	if _, statErr := os.Stat(moved); !os.IsNotExist(statErr) {
		t.Fatalf("original file still exists after TrashNote: %v", statErr)
	}
	if _, ok := idx.Note(moved); ok {
		t.Fatal("trashed note still present in VaultIndex")
	}
	if err := idx.RestoreTrashedNote(trashedPath, moved); err != nil {
		t.Fatalf("RestoreTrashedNote: %v", err)
	}
	restoredBytes, err := os.ReadFile(moved)
	if err != nil || !bytes.Equal(restoredBytes, origBytes) {
		t.Fatalf("restored bytes mismatch: err=%v", err)
	}
	if _, ok := idx.Note(moved); !ok {
		t.Fatal("restored note missing from VaultIndex")
	}

	// 6. Reload Manager from vaults.json and verify Pin + PageKey migration persisted!
	mgr2, err := NewManager(dataDir)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	if !mgr2.IsVaultPinned(vaultB) || mgr2.IsVaultPinned(vaultA) {
		t.Fatalf("vault pin state did not persist: B=%v A=%v", mgr2.IsVaultPinned(vaultB), mgr2.IsVaultPinned(vaultA))
	}
	if !mgr2.IsNotePinned(moved) || !slices.Contains(mgr2.PinnedNotes(), moved) {
		t.Fatalf("note pin state did not persist: %v", mgr2.PinnedNotes())
	}
	if !mgr2.IsFolderPinned(filepath.Join(vaultA, "Projects")) {
		t.Fatalf("folder pin state did not persist: %v", mgr2.PinnedFolders())
	}
	if p, ok := mgr2.PathForPageKey(k1); !ok || p != moved {
		t.Fatalf("migrated PageKey did not persist across reload: got %q (%v), want %q", p, ok, moved)
	}
}

func TestRenameCollisionAndNoReplace(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "appdata"))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tmp, "Vault")
	aPath := filepath.Join(dir, "Alpha.md")
	bPath := filepath.Join(dir, "Beta.md")
	writeTestFile(t, aPath, "alpha-content")
	writeTestFile(t, bPath, "beta-content")

	// Renaming Alpha.md onto existing Beta.md MUST return a collision error
	// and MUST NOT overwrite Beta.md.
	if _, _, err := mgr.RenameNote(aPath, "Beta"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("RenameNote onto existing Beta.md err = %v, want os.ErrExist", err)
	}
	gotA, err := os.ReadFile(aPath)
	if err != nil || string(gotA) != "alpha-content" {
		t.Fatalf("Alpha.md altered after failed rename: %q err=%v", gotA, err)
	}
	gotB, err := os.ReadFile(bPath)
	if err != nil || string(gotB) != "beta-content" {
		t.Fatalf("Beta.md overwritten after failed rename: %q err=%v", gotB, err)
	}

	// moveFileNoReplace MUST atomically fail with os.ErrExist without clobbering dst.
	if err := moveFileNoReplace(aPath, bPath); !errors.Is(err, os.ErrExist) {
		t.Fatalf("moveFileNoReplace onto existing dst err = %v, want os.ErrExist", err)
	}
	if gotB, _ := os.ReadFile(bPath); string(gotB) != "beta-content" {
		t.Fatalf("Beta.md clobbered by moveFileNoReplace: %q", gotB)
	}

	// Case-only rename on case-insensitive FS (same inode) succeeds cleanly;
	// on case-sensitive FS where a distinct lowercase file exists it refuses overwrite.
	caseSrc := filepath.Join(dir, "CamelCase.md")
	writeTestFile(t, caseSrc, "camel-body")
	kCamel := mgr.PageKeyForPath(caseSrc)
	renamedCase, kAfter, err := mgr.RenameNote(caseSrc, "camelcase")
	if err != nil {
		t.Fatalf("case-only RenameNote failed: %v", err)
	}
	if filepath.Base(renamedCase) != "camelcase.md" || kAfter != kCamel {
		t.Fatalf("case-only rename got path=%q key=%d (want camelcase.md, %d)", renamedCase, kAfter, kCamel)
	}
	if body, err := os.ReadFile(renamedCase); err != nil || string(body) != "camel-body" {
		t.Fatalf("case-only rename content=%q err=%v", body, err)
	}

	// RestoreTrashedNote MUST refuse to overwrite a newly created note at origPath.
	trashed, err := mgr.TrashNote(bPath)
	if err != nil {
		t.Fatalf("TrashNote: %v", err)
	}
	writeTestFile(t, bPath, "replacement-content")
	if err := mgr.RestoreTrashedNote(trashed, bPath); !errors.Is(err, os.ErrExist) {
		t.Fatalf("RestoreTrashedNote onto existing file err = %v, want os.ErrExist", err)
	}
	if gotB, _ := os.ReadFile(bPath); string(gotB) != "replacement-content" {
		t.Fatalf("RestoreTrashedNote overwrote existing file: %q", gotB)
	}
	if _, err := os.Stat(trashed); err != nil {
		t.Fatalf("trashed copy disappeared after failed restore: %v", err)
	}
}

func TestRenameAndMoveRollbackOnStateSaveFailure(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "appdata")
	vaultDir := filepath.Join(tmp, "Vault")
	destDir := filepath.Join(vaultDir, "Sub")

	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(vaultDir, "Original.md")
	writeTestFile(t, notePath, "# Original\nKeep intact.\n")

	// Register as loose file, pin it, load it (populates fileState), and allocate PageKey.
	if _, _, err := mgr.OpenLooseFile(notePath); err != nil {
		t.Fatalf("OpenLooseFile: %v", err)
	}
	if err := mgr.SetNotePinned(notePath, true); err != nil {
		t.Fatalf("SetNotePinned: %v", err)
	}
	if _, err := mgr.LoadNote(notePath); err != nil {
		t.Fatalf("LoadNote: %v", err)
	}
	origKey := mgr.PageKeyForPath(notePath)
	origID := mgr.StableID(notePath)
	origCanon, _ := CanonicalPath(notePath)

	// Point statePath into a path where atomicWriteFile cannot create a temp file
	// (using a regular file as parent directory guarantees ENOTDIR even if run as root).
	blocker := filepath.Join(tmp, "not-a-dir")
	writeTestFile(t, blocker, "blocker")
	origStatePath := mgr.statePath
	mgr.statePath = filepath.Join(blocker, "vaults.json")
	defer func() { mgr.statePath = origStatePath }()

	checkRolledBack := func(op string, attemptedNewPath string) {
		t.Helper()
		// Disk state: original path must exist, attempted new path must NOT exist.
		if body, err := os.ReadFile(notePath); err != nil || string(body) != "# Original\nKeep intact.\n" {
			t.Fatalf("%s rollback failed on disk: orig read=%q err=%v", op, body, err)
		}
		if _, err := os.Lstat(attemptedNewPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s left file behind at %s (err=%v)", op, attemptedNewPath, err)
		}
		// Manager maps must match exact pre-call values.
		if p, ok := mgr.PathForPageKey(origKey); !ok || p != notePath {
			t.Fatalf("%s rollback: PathForPageKey=%q (%v), want %q", op, p, ok, notePath)
		}
		if p, ok := mgr.PathForID(origID); !ok || p != notePath {
			t.Fatalf("%s rollback: PathForID=%q (%v), want %q", op, p, ok, notePath)
		}
		if !mgr.IsNotePinned(notePath) || mgr.IsNotePinned(attemptedNewPath) {
			t.Fatalf("%s rollback: pin state corrupted (orig=%v new=%v)", op, mgr.IsNotePinned(notePath), mgr.IsNotePinned(attemptedNewPath))
		}
		loose := mgr.LooseFiles()
		if len(loose) != 1 || loose[0].Path != notePath {
			t.Fatalf("%s rollback: looseFiles=%+v, want [%s]", op, loose, notePath)
		}
		mgr.mu.RLock()
		_, hasOldPathKey := mgr.pathToKey[notePath]
		_, hasNewPathKey := mgr.pathToKey[attemptedNewPath]
		_, hasOldState := mgr.fileState[origCanon]
		newCanon, _ := CanonicalPath(attemptedNewPath)
		_, hasNewState := mgr.fileState[newCanon]
		mgr.mu.RUnlock()
		if !hasOldPathKey || hasNewPathKey {
			t.Fatalf("%s rollback: pathToKey corrupted (old=%v new=%v)", op, hasOldPathKey, hasNewPathKey)
		}
		if !hasOldState || hasNewState {
			t.Fatalf("%s rollback: fileState corrupted (old=%v new=%v)", op, hasOldState, hasNewState)
		}
	}

	// 1. RenameNote fails to persist vaults.json -> must roll back disk + all maps.
	if _, _, err := mgr.RenameNote(notePath, "Renamed"); err == nil {
		t.Fatal("expected RenameNote to fail with unwritable statePath")
	}
	checkRolledBack("RenameNote", filepath.Join(vaultDir, "Renamed.md"))

	// 2. MoveNote fails to persist vaults.json -> must roll back disk + all maps.
	if _, _, err := mgr.MoveNote(notePath, destDir); err == nil {
		t.Fatal("expected MoveNote to fail with unwritable statePath")
	}
	checkRolledBack("MoveNote", filepath.Join(destDir, "Original.md"))
}

func TestTrashAndRestoreLooseFile(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "appdata")
	loosePath := filepath.Join(tmp, "Standalone.md")
	writeTestFile(t, loosePath, "# Standalone\nLoose note content.\n")

	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	lf, _, err := mgr.OpenLooseFile(loosePath)
	if err != nil {
		t.Fatalf("OpenLooseFile: %v", err)
	}
	if len(mgr.LooseFiles()) != 1 {
		t.Fatalf("expected 1 loose file, got %+v", mgr.LooseFiles())
	}

	// Trash the loose file -> MUST disappear from LooseFiles() and persisted vaults.json!
	trashedPath, err := mgr.TrashNote(loosePath)
	if err != nil {
		t.Fatalf("TrashNote: %v", err)
	}
	if got := mgr.LooseFiles(); len(got) != 0 {
		t.Fatalf("trashed loose file still visible in LooseFiles(): %+v", got)
	}
	rec, ok := mgr.TrashedNote(trashedPath)
	if !ok || !rec.WasLoose || !rec.LooseOpenedAt.Equal(lf.OpenedAt) {
		t.Fatalf("unexpected TrashedNote metadata: ok=%v rec=%+v", ok, rec)
	}
	// Reload from vaults.json to confirm persistence.
	reloadedAfterTrash, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloadedAfterTrash.LooseFiles(); len(got) != 0 {
		t.Fatalf("trashed loose file still persisted in vaults.json: %+v", got)
	}

	// RestoreTrashedNote -> MUST reappear in LooseFiles() and persisted vaults.json!
	if err := mgr.RestoreTrashedNote(trashedPath, loosePath); err != nil {
		t.Fatalf("RestoreTrashedNote: %v", err)
	}
	gotAfterRestore := mgr.LooseFiles()
	if len(gotAfterRestore) != 1 || gotAfterRestore[0].Path != loosePath || !gotAfterRestore[0].OpenedAt.Equal(lf.OpenedAt) {
		t.Fatalf("restored loose file mismatch: got %+v, want path=%s openedAt=%v", gotAfterRestore, loosePath, lf.OpenedAt)
	}
	reloadedAfterRestore, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := reloadedAfterRestore.LooseFiles(); len(got) != 1 || got[0].Path != loosePath {
		t.Fatalf("restored loose file did not persist to vaults.json: %+v", got)
	}
}

func TestScopedSearchAndFolderSearchBeforeLimit(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "appdata"))
	if err != nil {
		t.Fatal(err)
	}
	vaultA := filepath.Join(tmp, "VaultA")
	vaultB := filepath.Join(tmp, "VaultB")

	// Populate VaultA with 15 folders matching "sprint" and notes matching "quantum-token".
	for i := 0; i < 15; i++ {
		dir := filepath.Join(vaultA, fmt.Sprintf("Alpha%02d", i), "sprint")
		writeTestFile(t, filepath.Join(dir, fmt.Sprintf("Note%02d.md", i)),
			fmt.Sprintf("# Sprint %02d\n\nHigh-priority quantum-token quantum-token quantum-token.\n", i))
	}
	// Populate VaultB with:
	// - 10 folders outside TargetSubtree matching "sprint"
	// - 3 folders inside TargetSubtree matching "sprint"
	for i := 0; i < 10; i++ {
		dir := filepath.Join(vaultB, fmt.Sprintf("Noise%02d", i), "sprint")
		writeTestFile(t, filepath.Join(dir, fmt.Sprintf("Noise%02d.md", i)),
			fmt.Sprintf("# Noise %02d\n\nquantum-token quantum-token quantum-token.\n", i))
	}
	for i := 0; i < 3; i++ {
		dir := filepath.Join(vaultB, "Projects", "Deep", fmt.Sprintf("sprint-%02d", i))
		writeTestFile(t, filepath.Join(dir, fmt.Sprintf("Target%02d.md", i)),
			fmt.Sprintf("# Target %02d\n\nBody mentions quantum-token once.\n", i))
	}

	if _, err := mgr.MountVault(vaultA); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(vaultB); err != nil {
		t.Fatal(err)
	}

	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	nativeIdx := NewIndex(mgr)
	nativeIdx.SetFastBackend(backend)
	if err := nativeIdx.IndexVault(vaultA); err != nil {
		t.Fatal(err)
	}
	if err := nativeIdx.IndexVault(vaultB); err != nil {
		t.Fatal(err)
	}

	goIdx := NewIndex(mgr)
	if err := goIdx.IndexVault(vaultA); err != nil {
		t.Fatal(err)
	}
	if err := goIdx.IndexVault(vaultB); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		idx  *VaultIndex
	}{
		{"NativeRust", nativeIdx},
		{"PureGo", goIdx},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// 1. SearchFoldersInVault scoped to VaultB with small limit=5 MUST NOT be starved by VaultA's 15 matches!
			vBHits := tc.idx.SearchFoldersInVault("sprint", vaultB, 5)
			if len(vBHits) != 5 {
				t.Fatalf("SearchFoldersInVault(VaultB, limit=5) = %d hits (%+v), want 5", len(vBHits), vBHits)
			}
			for _, h := range vBHits {
				if h.VaultRoot != vaultB {
					t.Fatalf("unexpected hit outside VaultB: %+v", h)
				}
			}

			// 2. SearchFoldersInScope scoped to Projects/Deep with limit=3 MUST return all 3 subtree folders
			// even though 10 other folders in VaultB have higher exact-name scores ("sprint" vs "sprint-00")!
			subFolderHits := tc.idx.SearchFoldersInScope("sprint", vaultB, "Projects/Deep", 3)
			if len(subFolderHits) != 3 {
				t.Fatalf("SearchFoldersInScope(Projects/Deep, limit=3) = %d hits (%+v), want 3", len(subFolderHits), subFolderHits)
			}
			for _, h := range subFolderHits {
				if !strings.HasPrefix(h.RelPath, "Projects/Deep/") {
					t.Fatalf("folder hit outside Projects/Deep: %+v", h)
				}
			}

			// 3. SearchWithFolderScope scoped to Projects/Deep with limit=3 MUST return all 3 subtree notes
			// even though 25 other notes have higher match counts for "quantum-token"!
			noteHits := tc.idx.SearchWithFolderScope("quantum-token", vaultB, "Projects/Deep", 3)
			if len(noteHits) != 3 {
				t.Fatalf("SearchWithFolderScope(Projects/Deep, limit=3) = %d hits (%+v), want 3", len(noteHits), noteHits)
			}
			for _, h := range noteHits {
				if h.VaultRoot != vaultB || !strings.HasPrefix(h.RelPath, "Projects/Deep/") {
					t.Fatalf("note hit outside VaultB/Projects/Deep: %+v", h)
				}
			}
		})
	}
}
