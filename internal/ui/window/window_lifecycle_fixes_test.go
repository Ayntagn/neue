package window

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo/ui"
)

type spyWatcher struct {
	mu       sync.Mutex
	watched  []string
	emitters map[string]func([]vault.WatchDelta)
	stopped  atomic.Int32
}

func newSpyWatcher() *spyWatcher {
	return &spyWatcher{emitters: map[string]func([]vault.WatchDelta){}}
}

func (s *spyWatcher) Watch(ctx context.Context, root string, onDelta func([]vault.WatchDelta)) (func() error, error) {
	s.mu.Lock()
	s.watched = append(s.watched, root)
	s.emitters[root] = onDelta
	s.mu.Unlock()
	return func() error {
		s.stopped.Add(1)
		return nil
	}, nil
}

func (s *spyWatcher) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.watched)
}

func (s *spyWatcher) emit(root string, deltas []vault.WatchDelta) {
	s.mu.Lock()
	fn := s.emitters[root]
	s.mu.Unlock()
	if fn != nil {
		fn(deltas)
	}
}

// Visual P1-1: InitVault with pre-existing vaults.json BEFORE StartVaultWatchers
// must NOT invoke mygo.WatchFiles (zero pre-Run panic) and must defer watcher
// startup until StartVaultWatchers() runs inside OnReady.
func TestVaultInitDeferredWatcherNoPreRunPanic(t *testing.T) {
	dataDir := t.TempDir()
	vaultDir := filepath.Join(t.TempDir(), "RememberedVault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "Welcome.md"), []byte("# Welcome\n\nHello.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Pre-populate vaults.json to simulate a relaunch with a remembered vault.
	mgr, err := vault.NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	// Fresh AppState calls InitVault BEFORE StartVaultWatchers (mygo.App.Run).
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()

	if err := app.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault with pre-existing vaults.json failed: %v", err)
	}
	if got := len(app.vault.watchers); got != 0 {
		t.Fatalf("watchers started prematurely before StartVaultWatchers: got %d, want 0", got)
	}
	if notes := app.vault.index.Notes(vaultDir); len(notes) != 1 {
		t.Fatalf("remembered vault should still be indexed before watchers start; got %d notes", len(notes))
	}

	// Install spy watcher and invoke StartVaultWatchers (simulating OnReady).
	spy := newSpyWatcher()
	app.vault.mgr.SetWatcher(spy)
	app.StartVaultWatchers()
	if spy.count() != 1 {
		t.Fatalf("expected 1 watcher started after StartVaultWatchers, got %d", spy.count())
	}

	// Mounting another vault after StartVaultWatchers starts its watcher immediately.
	vault2 := filepath.Join(t.TempDir(), "SecondVault")
	if err := os.MkdirAll(vault2, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vault2); err != nil {
		t.Fatal(err)
	}
	if spy.count() != 2 {
		t.Fatalf("expected 2 watchers after MountVault post-start, got %d", spy.count())
	}
}

// P1-6: Nonblocking watcher delivery tagged with mountGen drops stale events
// after UnmountVault and never deadlocks Close()/UnmountVault().
func TestVaultNonBlockingWatcherDeliveryAndShutdownNoDeadlock(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	spy := newSpyWatcher()
	app.vault.mgr.SetWatcher(spy)
	app.StartVaultWatchers()

	vaultDir := filepath.Join(t.TempDir(), "LiveVault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(vaultDir, "Note.md")
	if err := os.WriteFile(notePath, []byte("# Note\n\nv1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v, err := app.MountVault(vaultDir)
	if err != nil {
		t.Fatal(err)
	}

	// Emit a delta from a background goroutine while concurrently updating file.
	if err := os.WriteFile(notePath, []byte("# Note\n\nv2 from watcher\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		spy.emit(v.Root, []vault.WatchDelta{{
			VaultRoot: v.Root,
			Path:      notePath,
			Op:        vault.DeltaWrite,
		}})
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher delivery blocked instead of enqueuing nonblockingly")
	}

	// Draining on UI thread processes the queued delta.
	app.drainVaultEvents()
	meta, ok := app.vault.index.Note(notePath)
	if !ok || !strings.Contains(meta.Excerpt, "v2 from watcher") {
		t.Fatalf("expected queued delta to refresh index on drain; ok=%v meta=%+v", ok, meta)
	}

	// Enqueue another event, then unmount BEFORE draining -> stale mountGen must be dropped.
	staleNote := filepath.Join(vaultDir, "Stale.md")
	if err := os.WriteFile(staleNote, []byte("# Stale\n\nShould not index.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	spy.emit(v.Root, []vault.WatchDelta{{
		VaultRoot: v.Root,
		Path:      staleNote,
		Op:        vault.DeltaCreate,
	}})
	if err := app.UnmountVault(v.Root); err != nil {
		t.Fatal(err)
	}
	app.drainVaultEvents()
	if _, found := app.vault.index.Note(staleNote); found {
		t.Fatal("stale mountGen delta was NOT dropped after UnmountVault")
	}

	// Concurrent emit + Close must finish cleanly with zero deadlock or race.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 20 {
			spy.emit(v.Root, []vault.WatchDelta{{VaultRoot: v.Root, Path: notePath, Op: vault.DeltaWrite}})
		}
	}()
	if err := app.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	wg.Wait()
}

// P1-1 & P1-2: External edit on a loose file (no watcher) is caught by
// SaveNoteChecked on FlushPending; unresolved conflict blocks flushForQuit &
// last-tab close; Keep Mine preserves a conflict backup on concurrent disk race.
func TestConflictLooseFileExternalEditAndFlushRejectsQuit(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	loosePath := filepath.Join(dir, "LooseConflict.md")
	if err := os.WriteFile(loosePath, []byte("# Draft\n\nInitial version.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(loosePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// Edit in memory.
	tester.Type("Local edit ")
	tester.Frame()

	// Externally edit the loose file behind the app's back (no watcher!).
	externalText := "# Draft\n\nExternal change from another editor.\n"
	if err := os.WriteFile(loosePath, []byte(externalText), 0o644); err != nil {
		t.Fatal(err)
	}

	// FlushPending MUST detect conflict, NOT overwrite disk, and return errPendingConflict.
	err = app.FlushPending()
	if !errors.Is(err, errPendingConflict) || !errors.Is(err, vault.ErrExternalConflict) {
		t.Fatalf("FlushPending err = %v, want errPendingConflict wrapping ErrExternalConflict", err)
	}
	if !sess.diskConflict {
		t.Fatal("expected sess.diskConflict=true after checked save conflict")
	}
	onDisk, err := os.ReadFile(loosePath)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != externalText {
		t.Fatalf("external edit was overwritten on disk! got:\n%s", string(onDisk))
	}

	// flushForQuit MUST reject quit while conflict is unresolved.
	if app.flushForQuit() {
		t.Fatal("flushForQuit accepted quit with an unresolved disk conflict")
	}
	// Closing the last column of the conflicted sheet must be blocked so controls stay reachable.
	colName := sheetColumn(t, app, sheetName(sess.page))
	app.closeColumn(colName)
	if len(app.Workspace.Columns()) == 0 {
		t.Fatal("closeColumn hid the last column of an unresolved conflicted sheet")
	}

	// Simulate a second external edit sneaking in before Keep Mine runs.
	raceText := "# Draft\n\nSecond external edit before Keep Mine.\n"
	if err := os.WriteFile(loosePath, []byte(raceText), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.KeepDiskSession(sess); err != nil {
		t.Fatalf("KeepDiskSession failed: %v", err)
	}
	if sess.diskConflict {
		t.Fatal("expected conflict to clear after KeepDiskSession succeeded")
	}
	saved, err := os.ReadFile(loosePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "Local edit") {
		t.Fatalf("KeepDiskSession did not persist local draft:\n%s", string(saved))
	}
	// Verify displaced race edit was preserved as a .conflict-*.md backup copy.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	foundBackup := false
	for _, e := range entries {
		if strings.Contains(e.Name(), ".conflict-") {
			raw, _ := os.ReadFile(filepath.Join(dir, e.Name()))
			if string(raw) == raceText {
				foundBackup = true
			}
		}
	}
	if !foundBackup {
		t.Fatalf("expected .conflict-* backup preserving displaced external edit in %v", entries)
	}
	// After resolving, flushForQuit succeeds.
	if !app.flushForQuit() {
		t.Fatal("flushForQuit should succeed after conflict is resolved")
	}
}

// P2-1: Vertical splits, custom ratios, and disk tabs persist to desk_tree.json
// and restore cleanly into a fresh AppState, pruning missing disk files gracefully.
func TestDeskTreeVerticalSplitPersistsAndRestores(t *testing.T) {
	dataDir := t.TempDir()
	noteDir := t.TempDir()
	noteA := filepath.Join(noteDir, "Alpha.md")
	noteB := filepath.Join(noteDir, "Beta.md")
	if err := os.WriteFile(noteA, []byte("# Alpha\n\nBody A.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("# Beta\n\nBody B.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	app1, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	if err := app1.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app1.OpenDiskFile(noteA, false); err != nil {
		t.Fatal(err)
	}
	if !app1.Shell.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	tree1 := app1.Workspace.Tree()
	if tree1 == nil || tree1.Split == nil || tree1.Split.Axis != workspace.AxisVertical {
		t.Fatalf("Workspace.Tree() was not synced with vertical split via OnTreeChanged: %#v", tree1)
	}
	if !app1.Shell.SetDeskSplitRatio(tree1.Split.ID, 0.35) {
		t.Fatal("SetDeskSplitRatio failed")
	}
	if err := app1.FlushPending(); err != nil {
		t.Fatal(err)
	}
	if err := app1.Close(); err != nil {
		t.Fatal(err)
	}

	// Restore into a fresh AppState with the same dataDir.
	app2, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app2.Close() }()
	if err := app2.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	wsTree := app2.Workspace.Tree()
	if wsTree == nil || wsTree.Split == nil || wsTree.Split.Axis != workspace.AxisVertical {
		t.Fatalf("restored Workspace.Tree() missing vertical split: %#v", wsTree)
	}
	if diff := wsTree.Split.Ratio - 0.35; diff < -0.01 || diff > 0.01 {
		t.Fatalf("restored Workspace split ratio = %v, want ~0.35", wsTree.Split.Ratio)
	}
	shellTree := app2.Shell.DeskPaneTree()
	if shellTree == nil || shellTree.Split == nil || shellTree.Split.Axis != workspace.AxisVertical {
		t.Fatalf("restored Shell.DeskPaneTree() missing vertical split: %#v", shellTree)
	}
	if diff := shellTree.Split.Ratio - 0.35; diff < -0.01 || diff > 0.01 {
		t.Fatalf("restored Shell split ratio = %v, want ~0.35", shellTree.Split.Ratio)
	}

	// Missing disk file is pruned gracefully on restore.
	if err := os.Remove(noteA); err != nil {
		t.Fatal(err)
	}
	app3, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app3.Close() }()
	if err := app3.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault with missing persisted disk file should not fail: %v", err)
	}
}

// P2-5: Cold-launch OnOpenFile buffering, cwd resolution for OnSecondInstance,
// and deduplication of identical paths delivered within the dedup window.
func TestVaultExternalOpenQueueAndSecondInstanceDedup(t *testing.T) {
	dir := t.TempDir()
	fileA := filepath.Join(dir, "First.md")
	fileB := filepath.Join(dir, "-DashLead.md")
	if err := os.WriteFile(fileA, []byte("# First\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("# DashLead\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Cold-launch paths buffered before AppState is attached.
	queue := &openFileQueue{}
	queue.Receive(fileA)

	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	buffered := queue.AttachAndTake(app)
	if len(buffered) != 1 || buffered[0] != fileA {
		t.Fatalf("expected buffered cold-launch path %q, got %v", fileA, buffered)
	}
	if n := app.HandleExternalPathsFrom(buffered, "", true); n != 1 {
		t.Fatalf("handled cold-launch = %d, want 1", n)
	}

	// Duplicate delivery (simulating OnSecondInstance + OnOpenFile for the same file) is deduplicated.
	if n := app.HandleExternalPathsFrom([]string{fileA}, "", true); n != 0 {
		t.Fatalf("duplicate external open within window should be deduplicated, handled=%d", n)
	}

	// Relative path with leading dash resolves against cwd verbatim.
	if n := app.HandleExternalPathsFrom([]string{"-DashLead.md"}, dir, true); n != 1 {
		t.Fatalf("relative dash-prefixed filename with cwd should open, handled=%d", n)
	}
}
