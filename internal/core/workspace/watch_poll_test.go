package workspace

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestPollWatcherTracksHiddenDatasetsAndDirectoryMoves(t *testing.T) {
	root := t.TempDir()
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	var snapshot *WatcherSnapshot
	poll := func() WatcherChanges {
		t.Helper()
		next, delta, err := vault.PollWatcherSnapshot(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		snapshot = next
		return delta
	}
	poll()
	unchanged := snapshot
	if delta := poll(); len(delta.Files)+len(delta.Directories) != 0 || snapshot != unchanged {
		t.Fatalf("idle probe changed the snapshot: %+v", delta)
	}
	dir := filepath.Join(root, ".datasets")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "data.json")
	if err := os.WriteFile(file, []byte("[1]"), 0o600); err != nil {
		t.Fatal(err)
	}
	delta := poll()
	if !slices.Equal(delta.Files, []string{".datasets/data.json"}) || !slices.Equal(delta.Directories, []string{".datasets"}) {
		t.Fatalf("new hidden dataset = %+v", delta)
	}
	if err := os.Rename(dir, filepath.Join(root, "Data")); err != nil {
		t.Fatal(err)
	}
	delta = poll()
	slices.Sort(delta.Directories)
	if !slices.Equal(delta.Directories, []string{".datasets", "Data"}) {
		t.Fatalf("directory rename = %+v", delta)
	}
}

func TestPollWatcherReportsSameSizeRewriteWithRestoredModTime(t *testing.T) {
	root := t.TempDir()
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	if !vault.HasIndexedTextVersions() {
		t.Skip("the volume lacks dependable change times")
	}
	file := filepath.Join(root, "data.json")
	if err := os.WriteFile(file, []byte("[1]"), 0o600); err != nil {
		t.Fatal(err)
	}
	observed, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, _, err := vault.PollWatcherSnapshot(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("[2]"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, observed.ModTime(), observed.ModTime()); err != nil {
		t.Fatal(err)
	}
	_, delta, err := vault.PollWatcherSnapshot(snapshot)
	if err != nil || !slices.Equal(delta.Files, []string{"data.json"}) || len(delta.Directories) != 0 {
		t.Fatalf("same-stamp dataset write = %+v, %v", delta, err)
	}
}
