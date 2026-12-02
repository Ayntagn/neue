package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

const missingDataVegaSpec = `{"data":{"url":"data.csv"},"mark":"point"}`

func TestVegaVaultEventsRefreshMissingModifiedAndRenamedData(t *testing.T) {
	root := t.TempDir()
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	app, tasks, started, stopped := testVaultWatchApplication(t)
	window := &workspaceWindow{application: app}
	prepare := func() (string, *previewChartFiles) {
		origin := previewResourceOrigin{vault: vault, note: "Note.md"}
		preparer := previewMarkup{resources: origin.resources(), relative: origin.note}
		return preparer.preparedVega(missingDataVegaSpec, "vega-lite"), preparer.resources.chartFiles
	}
	prepared, files := prepare()
	if prepared != missingDataVegaSpec || files == nil {
		t.Fatal("the missing reference was not registered")
	}
	var refreshes int
	sub := window.subscribeToVaultCharts(vault, func(changes vaultChanges) {
		if files.affected(changes) {
			refreshes++
			prepared, files = prepare()
		}
	})
	t.Cleanup(sub.close)
	emit := waitVaultWatchTest(t, started)
	event := func(events ...mygo.FileEvent) {
		t.Helper()
		emit(vaultWatchChanges(events))
		waitVaultWatchTest(t, tasks)()
	}
	writeVaultWatchFixture(t, root, "different.csv", "x\n0\n")
	event(mygo.FileEvent{Op: mygo.FileCreate, Path: "different.csv"})
	if refreshes != 0 {
		t.Fatal("an unrelated data file invalidated the chart")
	}
	// Cover a full tick of the removed per-chart two-second poll.
	timer := time.NewTimer(2100 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-tasks:
		t.Fatal("an idle chart queued work without a Vault change")
	case <-timer.C:
	}

	data := "datasets/data.csv"
	writeVaultWatchFixture(t, root, data, "x\n1\n")
	event(mygo.FileEvent{Op: mygo.FileCreate, Path: data})
	if refreshes != 1 || !strings.Contains(prepared, `x\n1\n`) {
		t.Fatalf("creation did not prepare the chart from local data: %s", prepared)
	}
	writeVaultWatchFixture(t, root, data, "x\n2\n")
	event(mygo.FileEvent{Op: mygo.FileWrite, Path: data})
	if refreshes != 2 || !strings.Contains(prepared, `x\n2\n`) {
		t.Fatalf("write did not refresh local data: %s", prepared)
	}
	moved := "datasets/renamed.csv"
	if err := os.Rename(filepath.Join(root, data), filepath.Join(root, moved)); err != nil {
		t.Fatal(err)
	}
	event(mygo.FileEvent{Op: mygo.FileRename, OldPath: data, Path: moved})
	if refreshes != 3 || prepared != missingDataVegaSpec {
		t.Fatalf("rename did not drop the obsolete binding: %s", prepared)
	}
	sub.close()
	waitVaultWatchTest(t, stopped)
	if len(app.vaultObservers.groups) != 0 {
		t.Fatal("closing the last chart left a watch alive")
	}
}

func TestVegaPreviewResourcesCloseChartSubscription(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	app, _, started, stopped := testVaultWatchApplication(t)
	window := &workspaceWindow{application: app}
	pane := &window.previewPane
	pane.watchChartFiles(window, &previewChartFiles{vault: vault})
	t.Cleanup(window.closeVaultChartSubscriptions)
	waitVaultWatchTest(t, started)
	pane.clearResources()
	waitVaultWatchTest(t, stopped)
	if pane.chartWatch != nil || len(window.chartSubscriptions) != 0 || len(app.vaultObservers.groups) != 0 {
		t.Fatal("resetting the preview left its chart subscription alive")
	}
}

func TestVegaVaultEventsFollowDatasetDirectoryAlias(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "datasets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("datasets", filepath.Join(root, "alias")); err != nil {
		t.Skipf("creating a symlink: %v", err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	const source = `{"data":{"url":"alias/data.csv"},"mark":"point"}`
	origin := previewResourceOrigin{vault: vault, note: "Note.md"}
	prepare := func() (string, *previewChartFiles) {
		m := previewMarkup{resources: origin.resources(), relative: origin.note}
		return m.preparedVega(source, "vega-lite"), m.resources.chartFiles
	}
	unresolved, files := prepare()
	if unresolved != source {
		t.Fatal("the file is missing from the Vault")
	}
	writeVaultWatchFixture(t, root, "datasets/data.csv", "x\n42\n")
	change := vaultChanges{paths: []string{"datasets/data.csv"}}
	if !files.affected(change) {
		t.Fatal("the missing dataset did not observe creation in the aliased directory")
	}
	resolved, files := prepare()
	if !strings.Contains(resolved, `x\n42\n`) || !files.affected(change) {
		t.Fatal("the chart did not track writes to the resolved dataset")
	}
	if !files.affected(vaultChanges{paths: []string{"alias"}}) {
		t.Fatal("the chart did not track replacement of the alias")
	}
}

func BenchmarkVegaMissingDataWatch(b *testing.B) {
	root := b.TempDir()
	for i := range 4501 {
		writeVaultWatchFixture(b, root, fmt.Sprintf("sets/%02d/note-%04d.md", i%30, i), "# Note")
	}
	vault, err := workspace.Open(root)
	if err != nil {
		b.Fatal(err)
	}
	defer vault.Close()
	markup := previewMarkup{relative: "Note.md", resources: (&previewResourceOrigin{vault: vault, note: "Note.md"}).resources()}
	markup.preparedVega(missingDataVegaSpec, "vega-lite")
	files := markup.resources.chartFiles
	b.Run("previous-tick", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if files.changed() {
				b.Fatal("missing data unexpectedly resolved")
			}
		}
		b.ReportMetric(1, "vault-walks/op")
	})
	b.Run("event-filter", func(b *testing.B) {
		changes := vaultChanges{paths: []string{"unrelated.md"}}
		b.ReportAllocs()
		for b.Loop() {
			if files.affected(changes) {
				b.Fatal("an unrelated file invalidated the chart")
			}
		}
		b.ReportMetric(0, "vault-walks/op")
	})
}
