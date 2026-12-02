package ui

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/markdown"
)

func TestVaultWatchPathsAndReconciliation(t *testing.T) {
	changes := vaultWatchChanges([]mygo.FileEvent{
		{Op: mygo.FileRename, Path: "two/A.md", OldPath: "one/A.md"},
		{Op: mygo.FileWrite, Path: "two/A.md"},
	})
	if changes.full || !slices.Equal(changes.paths, []string{"one/A.md", "two/A.md"}) {
		t.Fatalf("file rename/write batch = %+v", changes)
	}
	changes = vaultWatchChanges([]mygo.FileEvent{
		{Op: mygo.FileRename, Path: "new", OldPath: "old", IsDir: true},
	})
	if changes.full || !slices.Equal(changes.directories, []string{"new", "old"}) {
		t.Fatalf("directory rename batch = %+v", changes)
	}
	if changes = vaultWatchChanges([]mygo.FileEvent{{Op: mygo.FileHint, Path: ".", IsDir: true}}); !changes.full {
		t.Fatal("a root overflow hint did not request reconciliation")
	}
	overflow := make([]mygo.FileEvent, maxVaultChangePaths+1)
	for i := range overflow {
		overflow[i] = mygo.FileEvent{Op: mygo.FileWrite, Path: "Note.md"}
	}
	if !vaultWatchChanges(overflow).full {
		t.Fatal("an oversized native batch did not request reconciliation")
	}
}

func TestVaultWatcherSharesRefreshAndStopsAtLastWindow(t *testing.T) {
	root := t.TempDir()
	initial := map[string]string{"sub/First.md": "[[Shared]] #old", "Shared.md": "# Shared"}
	for path, source := range initial {
		writeVaultWatchFixture(t, root, path, source)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("create a second spelling of the Vault: %v", err)
	}
	application, tasks, started, stopped := testVaultWatchApplication(t)
	openWindow := func(path string) *workspaceWindow {
		t.Helper()
		vault, err := workspace.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { vault.Close() })
		entries, count, err := readWorkspaceEntries(vault, false)
		if err != nil {
			t.Fatal(err)
		}
		window := &workspaceWindow{application: application, preferences: &application.preferences,
			vault: vault, root: path, entries: entries, vaultFileCount: count}
		application.vaultObservers.attachWindow(window)
		t.Cleanup(window.stopVaultWatch)
		return window
	}
	first, second := openWindow(root), openWindow(alias)
	observer := first.index.watch
	if observer == nil || observer != second.index.watch || len(application.vaultObservers.groups) != 1 {
		t.Fatal("the two spellings of one Vault did not share an observer")
	}
	emit := waitVaultWatchTest(t, started)
	emit(vaultChanges{full: true})
	waitVaultPublication(t, tasks, func() bool { return first.index.data != nil && !observer.building })
	old := first.index.data
	if second.index.data != old || !slices.Equal(old.Tags("sub/First.md"), []string{"old"}) {
		t.Fatal("initial immutable index was not shared")
	}

	file := filepath.Join(root, "sub", "First.md")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	writeVaultWatchFixture(t, root, "sub/First.md", "[[Shared]] #new")
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	first.vaultFilesChanged(first.vault, "sub/First.md")
	intermediate := waitVaultWatchTest(t, tasks)
	writeVaultWatchFixture(t, root, "Shared.md", "# Shared\n\n#fresh")
	first.vaultFilesChanged(first.vault, "Shared.md")
	intermediate()
	if first.index.data != old || second.index.data != old {
		t.Fatal("a superseded batch was published before the pending save")
	}
	waitVaultPublication(t, tasks, func() bool { return second.index.data != old && !observer.building })
	if second.index.data != first.index.data || !slices.Equal(second.index.data.Tags("sub/First.md"), []string{"new"}) ||
		!slices.Equal(second.index.data.Tags("Shared.md"), []string{"fresh"}) ||
		!slices.Equal(old.Tags("sub/First.md"), []string{"old"}) {
		t.Fatal("a same-size, same-mtime save did not publish one new shared snapshot")
	}
	first.stopVaultWatch()
	if err := first.vault.Close(); err != nil {
		t.Fatal(err)
	}
	if observer.ctx.Err() != nil || len(observer.windows) != 1 {
		t.Fatal("closing the first window stopped the surviving window's observer")
	}

	if err := os.Rename(file, filepath.Join(root, "Moved.md")); err != nil {
		t.Fatal(err)
	}
	emit(vaultWatchChanges([]mygo.FileEvent{{Op: mygo.FileRename, Path: "Moved.md", OldPath: "sub/First.md"}}))
	waitVaultPublication(t, tasks, func() bool { return len(second.index.data.Tags("Moved.md")) != 0 && !observer.building })
	fresh, err := (*vaultindex.Index)(nil).RefreshMetadata(second.vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(second.index.data.Edges(), fresh.Edges()) ||
		!reflect.DeepEqual(second.index.data.Graph(), fresh.Graph()) ||
		!reflect.DeepEqual(second.index.data.WikiBacklinks("Shared.md"), fresh.WikiBacklinks("Shared.md")) {
		t.Fatal("the surviving window's watcher refresh differs from the full scan")
	}
	second.stopVaultWatch()
	waitVaultWatchTest(t, stopped)
	if len(application.vaultObservers.groups) != 0 || observer.ctx.Err() == nil {
		t.Fatal("the last close did not drop the observer and cancel its watcher")
	}
	select {
	case <-started:
		t.Fatal("the second window started a duplicate watcher")
	default:
	}
}

func TestVaultWatcherRefreshesPreviewDependenciesWithoutMetadataChange(t *testing.T) {
	root := t.TempDir()
	writeVaultWatchFixture(t, root, "Main.md", "![[Previewed]]")
	writeVaultWatchFixture(t, root, "Previewed.md", "old")
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vault.Close() })
	application, tasks, started, _ := testVaultWatchApplication(t)
	app := &workspaceWindow{application: application, preferences: &application.preferences, vault: vault}
	app.workspaceTab = &workspaceTab{document: workspace.Document{Path: "Main.md"}}
	app.previewPane.tab, app.previewPane.path = app.workspaceTab, app.document.Path
	application.vaultObservers.attachWindow(app)
	t.Cleanup(app.stopVaultWatch)
	group := app.index.watch
	emit := waitVaultWatchTest(t, started)
	emit(vaultChanges{full: true})
	waitVaultPublication(t, tasks, func() bool { return app.index.data != nil && !group.building })

	_, previous, err := readPreviewNoteDependency(vault, "Previewed.md")
	if err != nil {
		t.Fatal(err)
	}
	deps := &previewNoteDependencies{vault: vault, files: map[string]previewNoteDependency{"Previewed.md": previous}}
	reader := &nativePreviewNoteDependencies{previewNoteDependencies: deps}
	app.previewPane.noteDependencies = deps
	app.nativeNoteReaders = []*nativePreviewNoteDependencies{reader}
	index := app.index.data
	app.previewPane.refreshPending = false

	// Simulate a watcher that could not derive a named change from metadata.
	writeVaultWatchFixture(t, root, "Previewed.md", "new")
	emit(vaultChanges{poll: true})
	waitVaultPublication(t, tasks, func() bool { return app.previewPane.refreshPending && reader.stale })
	if app.index.data != index || group.building {
		t.Fatal("an idle polling check should refresh preview dependencies without reindexing the Vault")
	}

	const imagePath = "photo.png"
	images := &nativePreviewImages{vault: vault, options: &markdown.Options{}, used: map[string]struct{}{imagePath: {}}}
	images.loads.Store(imagePath, &nativeImageLoad{files: []nativeImageDependency{{path: imagePath}}})
	app.nativeImageReaders = []*nativePreviewImages{images}
	app.previewPane.localImages = map[string]previewLocalImage{imagePath: {vault: vault, relative: imagePath}}
	app.previewPane.refreshPending = false
	group.invalidatePreviewDependencies(vaultChanges{paths: []string{"elsewhere/photo.png"}})
	if app.previewPane.refreshPending {
		t.Fatal("an unrelated image invalidated the preview")
	}
	group.invalidatePreviewDependencies(vaultChanges{paths: []string{imagePath}})
	if _, cached := images.loads.Load(imagePath); cached || !app.previewPane.refreshPending {
		t.Fatal("named image change did not invalidate both native and web preview images")
	}
}

func testVaultWatchApplication(t *testing.T) (*workspaceApplication, <-chan func(), <-chan func(vaultChanges), <-chan struct{}) {
	t.Helper()
	tasks := make(chan func(), 16)
	started := make(chan func(vaultChanges), 4)
	stopped := make(chan struct{}, 4)
	app := &workspaceApplication{}
	app.vaultObservers.dispatch = func(task func()) {
		select {
		case tasks <- task:
		case <-t.Context().Done():
		}
	}
	app.vaultObservers.observe = func(ctx context.Context, _ string, emit func(vaultChanges)) {
		started <- emit
		<-ctx.Done()
		stopped <- struct{}{}
	}
	return app, tasks, started, stopped
}

func waitVaultWatchTest[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the Vault observer")
		var zero T
		return zero
	}
}

func waitVaultPublication(t *testing.T, tasks <-chan func(), condition func() bool) {
	t.Helper()
	for !condition() {
		waitVaultWatchTest(t, tasks)()
	}
}

func writeVaultWatchFixture(t testing.TB, root, relative, source string) {
	t.Helper()
	file := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
}
