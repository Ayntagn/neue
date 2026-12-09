package vault

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"
)

func newFolderTestVault(t *testing.T) (*Manager, *VaultIndex, string) {
	t.Helper()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	vaultRoot := filepath.Join(tmp, "vault")
	if err := os.MkdirAll(vaultRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	v, err := mgr.MountVault(vaultRoot)
	if err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(v.Root); err != nil {
		t.Fatal(err)
	}
	return mgr, idx, v.Root
}

func TestValidateFolderName(t *testing.T) {
	valid := []string{"Architecture", "2026 Plans", "中文文件夹", "notes_v2", "a-b.c"}
	for _, name := range valid {
		got, err := ValidateFolderName(name)
		if err != nil || got == "" {
			t.Fatalf("ValidateFolderName(%q) = (%q, %v), want valid", name, got, err)
		}
	}

	invalid := []struct {
		name string
		want error
	}{
		{"", ErrFolderNameEmpty},
		{"   ", ErrFolderNameEmpty},
		{".", ErrFolderNameInvalid},
		{"..", ErrFolderNameInvalid},
		{".hidden", ErrFolderNameHidden},
		{".git", ErrFolderNameHidden},
		{"a/b", ErrFolderNameInvalid},
		{"a\\b", ErrFolderNameInvalid},
		{"a:b", ErrFolderNameInvalid},
		{"a*b", ErrFolderNameInvalid},
		{"a?b", ErrFolderNameInvalid},
		{"a\"b", ErrFolderNameInvalid},
		{"a<b", ErrFolderNameInvalid},
		{"a>b", ErrFolderNameInvalid},
		{"a|b", ErrFolderNameInvalid},
		{"a\x00b", ErrFolderNameInvalid},
		{"a\nb", ErrFolderNameInvalid},
		{"trailing ", ErrFolderNameInvalid},
		{"trailing.", ErrFolderNameInvalid},
		{strings.Repeat("a", 256), ErrFolderNameTooLong},
	}
	for _, tc := range invalid {
		if _, err := ValidateFolderName(tc.name); !errors.Is(err, tc.want) {
			t.Fatalf("ValidateFolderName(%q) err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

func TestEmptyFolderDiscoveryAndCreateFolder(t *testing.T) {
	_, idx, root := newFolderTestVault(t)

	// Pre-create an empty nested directory and re-index.
	preEmpty := filepath.Join(root, "EmptyParent", "EmptyChild")
	if err := os.MkdirAll(preEmpty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexVault(root); err != nil {
		t.Fatal(err)
	}

	top := idx.ChildSubfolders(root, "")
	if len(top) != 1 || top[0].Name != "EmptyParent" || top[0].NoteCount != 0 || !top[0].HasChildren {
		t.Fatalf("ChildSubfolders(root, '') = %+v, want EmptyParent(0, hasChildren=true)", top)
	}
	nested := idx.ChildSubfolders(root, "EmptyParent")
	if len(nested) != 1 || nested[0].RelPath != "EmptyParent/EmptyChild" || nested[0].NoteCount != 0 {
		t.Fatalf("ChildSubfolders(EmptyParent) = %+v, want EmptyChild", nested)
	}

	// CreateFolder updates index immediately without rescan.
	created, err := idx.CreateFolder(root, "Drafts")
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	if created != filepath.Join(root, "Drafts") {
		t.Fatalf("created = %q", created)
	}
	// Duplicate (case-insensitive) must be rejected.
	if _, err := idx.CreateFolder(root, "drafts"); !errors.Is(err, os.ErrExist) {
		t.Fatalf("CreateFolder(drafts) err = %v, want os.ErrExist", err)
	}

	all := idx.AllSubfolders(root)
	if len(all) != 3 {
		t.Fatalf("AllSubfolders = %+v, want 3 folders", all)
	}
	allVault := idx.AllVaultSubfolders()
	if len(allVault) != 3 {
		t.Fatalf("AllVaultSubfolders = %+v, want 3", allVault)
	}
}

func TestFolderRenamePrefixBoundaryAndCaseOnly(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)

	projDir, err := idx.CreateFolder(root, "Proj")
	if err != nil {
		t.Fatal(err)
	}
	projectsDir, err := idx.CreateFolder(root, "Projects")
	if err != nil {
		t.Fatal(err)
	}
	n1, k1, err := idx.CreateNoteInDir(projDir, "Alpha", "# Alpha\n")
	if err != nil {
		t.Fatal(err)
	}
	n2, k2, err := idx.CreateNoteInDir(projectsDir, "Beta", "# Beta\n")
	if err != nil {
		t.Fatal(err)
	}
	_ = mgr.SetFolderPinned(projDir, true)
	_ = mgr.SetFolderPinned(projectsDir, true)
	_ = mgr.SetNotePinned(n1, true)
	_ = mgr.SetNotePinned(n2, true)
	now := time.Now().UTC().Truncate(time.Second)
	mgr.TouchNoteOpened(n1, now)

	// Rename Proj -> Work; Projects MUST remain completely untouched.
	mv, err := idx.RenameFolder(projDir, "Work")
	if err != nil {
		t.Fatalf("RenameFolder(Proj->Work): %v", err)
	}
	workDir := filepath.Join(root, "Work")
	if mv.OldDir != projDir || mv.NewDir != workDir || len(mv.Notes) != 1 {
		t.Fatalf("unexpected FolderMove: %+v", mv)
	}
	wantN1 := filepath.Join(workDir, "Alpha.md")
	if got := mgr.PageKeyForPath(wantN1); got != k1 {
		t.Fatalf("PageKey for moved note = %d, want %d", got, k1)
	}
	if got := mgr.PageKeyForPath(n2); got != k2 {
		t.Fatalf("PageKey for sibling Projects note = %d, want %d", got, k2)
	}
	if !mgr.IsFolderPinned(workDir) || mgr.IsFolderPinned(projDir) {
		t.Fatalf("folder pin did not migrate: work=%v proj=%v", mgr.IsFolderPinned(workDir), mgr.IsFolderPinned(projDir))
	}
	if !mgr.IsFolderPinned(projectsDir) {
		t.Fatalf("sibling Projects folder pin was corrupted")
	}
	if !mgr.IsNotePinned(wantN1) || !mgr.IsNotePinned(n2) {
		t.Fatalf("note pins mismatch: n1=%v n2=%v", mgr.IsNotePinned(wantN1), mgr.IsNotePinned(n2))
	}
	if ts, ok := mgr.NoteOpenedAt(wantN1); !ok || !ts.Equal(now) {
		t.Fatalf("recentOpened did not migrate: ok=%v ts=%v", ok, ts)
	}

	// Case-only rename on APFS: Work -> work.
	mv2, err := idx.RenameFolder(workDir, "work")
	if err != nil {
		t.Fatalf("case-only RenameFolder(Work->work): %v", err)
	}
	lowerWork := filepath.Join(root, "work")
	if mv2.NewDir != lowerWork {
		t.Fatalf("case-only NewDir = %q, want %q", mv2.NewDir, lowerWork)
	}
	if got := mgr.PageKeyForPath(filepath.Join(lowerWork, "Alpha.md")); got != k1 {
		t.Fatalf("PageKey lost after case-only rename: got %d want %d", got, k1)
	}

	// Vault root rename must be refused.
	if _, err := idx.RenameFolder(root, "Other"); !errors.Is(err, ErrFolderRootDenied) {
		t.Fatalf("RenameFolder(root) err = %v, want ErrFolderRootDenied", err)
	}
}

func TestFolderMoveAndGuards(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)

	src, err := idx.CreateFolder(root, "Src")
	if err != nil {
		t.Fatal(err)
	}
	sub, err := idx.CreateFolder(src, "Sub")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := idx.CreateFolder(root, "Dst")
	if err != nil {
		t.Fatal(err)
	}
	_, key, err := idx.CreateNoteInDir(sub, "Deep", "# Deep\n")
	if err != nil {
		t.Fatal(err)
	}

	// Reject moving into self, descendant, or current parent.
	if _, err := idx.MoveFolder(src, src); !errors.Is(err, ErrFolderIntoSelf) {
		t.Fatalf("MoveFolder into self = %v, want ErrFolderIntoSelf", err)
	}
	if _, err := idx.MoveFolder(src, sub); !errors.Is(err, ErrFolderIntoSelf) {
		t.Fatalf("MoveFolder into descendant = %v, want ErrFolderIntoSelf", err)
	}
	if _, err := idx.MoveFolder(src, root); !errors.Is(err, ErrFolderSameTarget) {
		t.Fatalf("MoveFolder into current parent = %v, want ErrFolderSameTarget", err)
	}

	// Collision must be rejected (folders never merge).
	if _, err := idx.CreateFolder(dst, "Src"); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.MoveFolder(src, dst); !errors.Is(err, os.ErrExist) {
		t.Fatalf("MoveFolder collision = %v, want os.ErrExist", err)
	}
	// Remove colliding folder and move cleanly.
	if _, err := idx.TrashFolder(filepath.Join(dst, "Src")); err != nil {
		t.Fatal(err)
	}
	mv, err := idx.MoveFolder(src, dst)
	if err != nil {
		t.Fatalf("MoveFolder(Src->Dst): %v", err)
	}
	movedNote := filepath.Join(dst, "Src", "Sub", "Deep.md")
	if mv.NewDir != filepath.Join(dst, "Src") || len(mv.Notes) != 1 || mv.Notes[0].New != movedNote {
		t.Fatalf("unexpected MoveFolder result: %+v", mv)
	}
	if got := mgr.PageKeyForPath(movedNote); got != key {
		t.Fatalf("PageKey after MoveFolder = %d, want %d", got, key)
	}
}

func TestFolderTrashAndRestoreRoundTrip(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)

	folder, err := idx.CreateFolder(root, "Archive")
	if err != nil {
		t.Fatal(err)
	}
	emptySub, err := idx.CreateFolder(folder, "EmptySub")
	if err != nil {
		t.Fatal(err)
	}
	notePath, origKey, err := idx.CreateNoteInDir(folder, "Summary", "# Summary\n")
	if err != nil {
		t.Fatal(err)
	}
	_ = mgr.SetFolderPinned(folder, true)
	_ = mgr.SetNotePinned(notePath, true)

	trashed, err := idx.TrashFolder(folder)
	if err != nil {
		t.Fatalf("TrashFolder: %v", err)
	}
	if _, err := os.Lstat(folder); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("original folder still exists after trash: %v", err)
	}
	if len(idx.AllSubfolders(root)) != 0 {
		t.Fatalf("trashed folders still in index: %+v", idx.AllSubfolders(root))
	}
	if mgr.IsFolderPinned(folder) || mgr.IsNotePinned(notePath) {
		t.Fatalf("pins should be cleared while trashed")
	}

	// Restore back.
	restored, err := idx.RestoreTrashedFolder(trashed)
	if err != nil {
		t.Fatalf("RestoreTrashedFolder: %v", err)
	}
	if restored.NewDir != folder || len(restored.Notes) != 1 || restored.Notes[0].New != notePath {
		t.Fatalf("unexpected restore result: %+v", restored)
	}
	if _, err := os.Stat(emptySub); err != nil {
		t.Fatalf("empty subfolder not restored: %v", err)
	}
	if got := mgr.PageKeyForPath(notePath); got != origKey {
		t.Fatalf("restored PageKey = %d, want %d", got, origKey)
	}
	if !mgr.IsFolderPinned(folder) || !mgr.IsNotePinned(notePath) {
		t.Fatalf("pins not restored: folder=%v note=%v", mgr.IsFolderPinned(folder), mgr.IsNotePinned(notePath))
	}
	if len(idx.AllSubfolders(root)) != 2 {
		t.Fatalf("restored folders missing from index: %+v", idx.AllSubfolders(root))
	}

	// Refusal when destination already exists on restore.
	trashed2, err := idx.TrashFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.CreateFolder(root, "Archive"); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RestoreTrashedFolder(trashed2); !errors.Is(err, os.ErrExist) {
		t.Fatalf("RestoreTrashedFolder collision = %v, want os.ErrExist", err)
	}
}

func TestFolderSymlinkRefusal(t *testing.T) {
	_, idx, root := newFolderTestVault(t)
	outside := t.TempDir()
	sym := filepath.Join(root, "EscapeLink")
	if err := os.Symlink(outside, sym); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}
	if _, err := idx.CreateFolder(sym, "Child"); !errors.Is(err, ErrFolderSymlink) {
		t.Fatalf("CreateFolder under symlink = %v, want ErrFolderSymlink", err)
	}
	if _, err := idx.RenameFolder(sym, "Other"); !errors.Is(err, ErrFolderSymlink) {
		t.Fatalf("RenameFolder on symlink = %v, want ErrFolderSymlink", err)
	}
	if _, err := idx.TrashFolder(sym); !errors.Is(err, ErrFolderSymlink) {
		t.Fatalf("TrashFolder on symlink = %v, want ErrFolderSymlink", err)
	}
}

func TestCanonicalizeDirPath(t *testing.T) {
	_, idx, root := newFolderTestVault(t)
	arch, err := idx.CreateFolder(root, "Architecture")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := idx.CreateFolder(arch, "WebHost"); err != nil {
		t.Fatal(err)
	}

	rel, exact, fuzzy := idx.CanonicalizeDirPath(root, "architecture/webhost")
	if !exact || rel != "Architecture/WebHost" || fuzzy != "" {
		t.Fatalf("exact case-fold failed: rel=%q exact=%v fuzzy=%q", rel, exact, fuzzy)
	}
	rel, exact, fuzzy = idx.CanonicalizeDirPath(root, "arch")
	if exact || rel != "" || fuzzy != "Architecture" {
		t.Fatalf("fuzzy match failed: rel=%q exact=%v fuzzy=%q", rel, exact, fuzzy)
	}
	rel, exact, fuzzy = idx.CanonicalizeDirPath(root, "zzzz-nonexistent")
	if exact || rel != "" || fuzzy != "" {
		t.Fatalf("non-match should have no fuzzy hit: rel=%q exact=%v fuzzy=%q", rel, exact, fuzzy)
	}
}

func TestFolderOpsConcurrentRace(t *testing.T) {
	_, idx, root := newFolderTestVault(t)
	base, err := idx.CreateFolder(root, "Concurrent")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, _ = idx.CreateNoteInDir(base, "Note", "# Note\n")
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = idx.CreateFolder(base, "Sub")
	}()
	wg.Wait()
}

func TestRound7BoundedTrashAndExclusiveNoteCreation(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	for _, name := range []string{strings.Repeat("a", 230), strings.Repeat("界", 84)} {
		dir, err := mgr.CreateFolder(root, name)
		if err != nil {
			t.Fatal(err)
		}
		trash, err := mgr.TrashFolder(dir)
		if err != nil {
			t.Fatal(err)
		}
		if base := filepath.Base(trash.TrashPath); len(base) > 255 || !utf8.ValidString(base) {
			t.Fatalf("invalid trash name %q", base)
		}
		if _, err := mgr.RestoreTrashedFolder(trash); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := mgr.CreateNoteInDir(root, strings.Repeat("a", 252), ""); !errors.Is(err, ErrFolderNameTooLong) {
		t.Fatalf("long note creation: %v", err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			want := fmt.Sprintf("# Note %d\n", i)
			path, _, err := mgr.CreateNoteInDir(root, "Same title", want)
			if err != nil {
				t.Error(err)
				return
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != want {
				t.Errorf("create %d wrote %q, error %v", i, got, err)
			}
		}()
	}
	wg.Wait()
	paths, err := filepath.Glob(filepath.Join(root, "Same title*.md"))
	if err != nil || len(paths) != 12 {
		t.Fatalf("concurrent creates produced %d files, error %v", len(paths), err)
	}
}

func TestRound7UndoRejectsReplacedParentsAndUnownedTrash(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	parent, err := mgr.CreateFolder(root, "Parent")
	if err != nil {
		t.Fatal(err)
	}
	dir, err := mgr.CreateFolder(parent, "Sub")
	if err != nil {
		t.Fatal(err)
	}
	note, _, err := mgr.CreateNoteInDir(parent, "Note", "# Note\n")
	if err != nil {
		t.Fatal(err)
	}
	trashedNote, err := mgr.TrashNote(note)
	if err != nil {
		t.Fatal(err)
	}
	trashedDir, err := mgr.TrashFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, parent); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := mgr.RestoreTrashedNote(trashedNote, note); !errors.Is(err, ErrFolderSymlink) {
		t.Errorf("note restore through symlink: %v", err)
	}
	if _, err := mgr.RestoreTrashedFolder(trashedDir); !errors.Is(err, ErrFolderSymlink) {
		t.Errorf("folder restore through symlink: %v", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("outside directory changed: %v (%v)", entries, err)
	}
	if _, err := mgr.RestoreTrashedFolder(TrashedFolder{TrashPath: outside, OrigDir: filepath.Join(root, "Fake")}); !errors.Is(err, ErrFolderOutsideRoot) {
		t.Fatalf("unowned folder source: %v", err)
	}
}

func TestRound7FolderOperationsProtectNestedMounts(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	ancestor, err := mgr.CreateFolder(root, "Parent")
	if err != nil {
		t.Fatal(err)
	}
	nested, err := mgr.CreateFolder(ancestor, "Nested")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(nested); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{ancestor, nested, filepath.Join(ancestor, "nested")} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			continue // Case-sensitive filesystem.
		}
		if _, err := mgr.RenameFolder(dir, "Other"); !errors.Is(err, ErrFolderRootDenied) {
			t.Fatalf("rename of %q: %v", dir, err)
		}
		if _, err := mgr.TrashFolder(dir); !errors.Is(err, ErrFolderRootDenied) {
			t.Fatalf("trash of %q: %v", dir, err)
		}
	}
}

func TestRound7FolderRestoreRollsBackOnStateError(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)
	dir, err := mgr.CreateFolder(root, "Pinned")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetFolderPinned(dir, true); err != nil {
		t.Fatal(err)
	}
	trashed, err := mgr.TrashFolder(dir)
	if err != nil {
		t.Fatal(err)
	}
	statePath := mgr.statePath
	mgr.statePath = mgr.DataDir()
	_, err = mgr.RestoreTrashedFolder(trashed)
	mgr.statePath = statePath
	if err == nil || mgr.IsFolderPinned(dir) || len(idx.ChildSubfolders(root, "")) != 0 {
		t.Fatalf("failed restore changed metadata: %v", err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed restore left destination behind: %v", err)
	}
	if _, err := mgr.RestoreTrashedFolder(trashed); err != nil || !mgr.IsFolderPinned(dir) {
		t.Fatalf("restore retry: %v", err)
	}
}

func TestRound7FolderTransferPreservesSymlinksAndRejectsFIFO(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	dir, err := openFolderPath(root, root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	from, to := rootedPath{dir, "Source"}, rootedPath{dir, "Target"}
	if err := dir.Mkdir(from.name, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := dir.Symlink("../missing.md", filepath.Join(from.name, "link.md")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := dir.WriteFile(filepath.Join(from.name, "Note.md"), []byte("# Preserved\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	source, err := folderID(from.path())
	if err != nil {
		t.Fatal(err)
	}
	newIntent := func() folderIntent {
		return folderIntent{Op: folderRelocate, From: from.path(), To: to.path(), Source: source, Target: source}
	}
	if mkfifo, err := exec.LookPath("mkfifo"); err == nil {
		fifo := filepath.Join(from.path(), "pipe")
		if out, err := exec.Command(mkfifo, fifo).CombinedOutput(); err != nil {
			t.Fatalf("create test FIFO: %s (%v)", out, err)
		}
		intent := newIntent()
		if _, err := mgr.transferFolderAcrossVolumes(from, to, &intent); !errors.Is(err, ErrNotRegularFile) {
			t.Fatalf("copy with FIFO: %v", err)
		}
		if _, err := dir.Lstat(to.name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("partial copy published: %v", err)
		}
		if err := os.Remove(fifo); err != nil {
			t.Fatalf("source FIFO lost: %v", err)
		}
	}
	if err := dir.Mkdir(to.name, 0o755); err != nil {
		t.Fatal(err)
	}
	destInfo, _ := dir.Lstat(to.name)
	intent := newIntent()
	if _, err := mgr.transferFolderAcrossVolumes(from, to, &intent); !errors.Is(err, os.ErrExist) {
		t.Fatalf("copy onto existing empty directory: %v", err)
	}
	if after, err := dir.Lstat(to.name); err != nil || !os.SameFile(destInfo, after) {
		t.Fatalf("collision replaced or deleted the destination: %v", err)
	}
	if err := dir.Remove(to.name); err != nil {
		t.Fatal(err)
	}
	intent = newIntent()
	if _, err := mgr.transferFolderAcrossVolumes(from, to, &intent); err != nil {
		t.Fatal(err)
	}
	if target, err := dir.Readlink(filepath.Join(to.name, "link.md")); err != nil || target != "../missing.md" {
		t.Fatalf("symlink was lost or rewritten: %q (%v)", target, err)
	}
	if body, err := dir.ReadFile(filepath.Join(to.name, "Note.md")); err != nil || string(body) != "# Preserved\n" {
		t.Fatalf("file was lost or rewritten: %q (%v)", body, err)
	}
	if err := mgr.replayFolderIntent(); err != nil {
		t.Fatalf("recover completed transfer: %v", err)
	}
	if _, err := os.Stat(intent.Backup); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("committed transfer left a private backup: %v", err)
	}
}

func TestRound7FolderJournalReplaysInterruptedMove(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	from, err := mgr.CreateFolder(root, "Old")
	if err != nil {
		t.Fatal(err)
	}
	note, key, err := mgr.CreateNoteInDir(from, "Note", "# Note\n")
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetNotePinned(note, true); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().UTC()
	mgr.TouchNoteOpened(note, stamp)
	if err := mgr.FlushRecentNotes(); err != nil {
		t.Fatal(err)
	}
	to := filepath.Join(root, "New")
	id, err := folderID(from)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.writeFolderIntent(folderIntent{Op: folderRelocate, From: from, To: to, Source: id, Target: id}); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	reloaded, err := NewManager(mgr.DataDir())
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(to, "Note.md")
	got, _ := reloaded.PathForPageKey(key)
	when, _ := reloaded.NoteOpenedAt(want)
	if got != want || !reloaded.IsNotePinned(want) || reloaded.IsNotePinned(note) || !when.Equal(stamp) {
		t.Fatalf("replayed metadata: key path=%q, pinned=%t, recent=%v", got, reloaded.IsNotePinned(want), when)
	}
	if _, err := os.Stat(mgr.folderJournalPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("journal not retired after replay: %v", err)
	}
}

func TestRound7DirectoryIndexUsesDiskSpelling(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)
	if err := os.MkdirAll(filepath.Join(root, "e\u0301", "Child"), 0o755); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("read vault folders: %v (%v)", entries, err)
	}
	diskName := entries[0].Name()
	if err := idx.IndexVault(root); err != nil {
		t.Fatal(err)
	}
	if folders := idx.ChildSubfolders(root, ""); len(folders) != 1 || folders[0].RelPath != diskName {
		t.Fatalf("folder paths use a different spelling: %+v", folders)
	}
	if path, exact, _ := idx.CanonicalizeDirPath(root, "é/Child"); !exact || path != diskName+"/Child" {
		t.Fatalf("canonical query returned %q (%t)", path, exact)
	}
	diff := newHintDiffer(mgr, root)
	for _, hint := range []string{"", "é", diskName} {
		if deltas := diff.reconcile(hint); len(deltas) != 0 {
			t.Fatalf("unchanged directory produced deltas for %q: %+v", hint, deltas)
		}
	}
}

type pausedFolderScan struct {
	unsupportedBackend
	start, resume chan struct{}
	first, second string
	calls         int
}

func (b *pausedFolderScan) ScanVault(string) ([]NoteMeta, error) {
	b.calls++
	if b.calls == 1 {
		close(b.start)
		<-b.resume
		return []NoteMeta{{Path: b.first, Title: "Note"}}, nil
	}
	return []NoteMeta{{Path: b.second, Title: "Note"}}, nil
}

func TestRound7FolderScanRetriesAfterMutation(t *testing.T) {
	mgr, idx, root := newFolderTestVault(t)
	from, err := mgr.CreateFolder(root, "Old")
	if err != nil {
		t.Fatal(err)
	}
	old, key, err := mgr.CreateNoteInDir(from, "Note", "# Note\n")
	if err != nil {
		t.Fatal(err)
	}
	next := filepath.Join(root, "New", "Note.md")
	backend := &pausedFolderScan{start: make(chan struct{}), resume: make(chan struct{}), first: old, second: next}
	idx.SetFastBackend(backend)
	done := make(chan error, 1)
	go func() { done <- idx.IndexMountedVault(root) }()
	<-backend.start
	_, err = mgr.RenameFolder(from, "New")
	close(backend.resume)
	if scanErr := <-done; err != nil || scanErr != nil {
		t.Fatalf("rename: %v, scan: %v", err, scanErr)
	}
	if _, ok := idx.Note(old); ok {
		t.Fatal("a stale scan reinserted the old path")
	}
	if note, ok := idx.Note(next); !ok || note.PageKey != key || backend.calls != 2 {
		t.Fatalf("retried scan did not preserve identity: %+v (%t), scans=%d", note, ok, backend.calls)
	}
}

func TestRound7SaveWaitsForFolderMutation(t *testing.T) {
	mgr, _, root := newFolderTestVault(t)
	dir, err := mgr.CreateFolder(root, "Old")
	if err != nil {
		t.Fatal(err)
	}
	const original = "# Note\n"
	note, _, err := mgr.CreateNoteInDir(dir, "Note", original)
	if err != nil {
		t.Fatal(err)
	}
	mgr.treeMu.Lock()
	started, done := make(chan struct{}), make(chan error, 1)
	go func() {
		close(started)
		_, err := mgr.SaveBytesChecked(note, []byte("# Edited\n"), SaveOptions{
			ExpectedHash: sha256.Sum256([]byte(original)), HasExpectedHash: true,
		})
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		mgr.treeMu.Unlock()
		t.Fatalf("save crossed the tree write lock: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	next := filepath.Join(root, "New")
	err = os.Rename(dir, next)
	mgr.treeMu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var deleted *FileDeletedError
	if err := <-done; !errors.As(err, &deleted) {
		t.Fatalf("save of the old path returned %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(next, "Note.md")); err != nil || string(raw) != original {
		t.Fatalf("moved note was changed by the stale save: %q (%v)", raw, err)
	}
}
