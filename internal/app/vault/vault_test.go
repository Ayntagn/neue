package vault

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestManagerMountLooseFilesPersistenceAndNoVaultJunk(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "appdata")
	vaultDir := filepath.Join(tmp, "MyVault")
	loosePath := filepath.Join(tmp, "scratch.md")

	writeTestFile(t, filepath.Join(vaultDir, "Alpha.md"), "# Alpha\n")
	writeTestFile(t, loosePath, "# Scratch\n")

	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	v, err := mgr.MountVault(vaultDir)
	if err != nil {
		t.Fatalf("MountVault: %v", err)
	}
	if v.Name != "MyVault" || len(mgr.Vaults()) != 1 {
		t.Fatalf("unexpected vaults: %+v", mgr.Vaults())
	}

	lf, key, err := mgr.OpenLooseFile(loosePath)
	if err != nil {
		t.Fatalf("OpenLooseFile: %v", err)
	}
	if lf.Name != "scratch" || !IsDiskPageKey(key) {
		t.Fatalf("unexpected loose file: %+v key=%d", lf, key)
	}

	alphaKey := mgr.PageKeyForPath(filepath.Join(vaultDir, "Alpha.md"))
	alphaID := mgr.StableID(filepath.Join(vaultDir, "Alpha.md"))
	if !IsDiskPageKey(alphaKey) || alphaKey == key {
		t.Fatalf("unexpected alphaKey=%d looseKey=%d", alphaKey, key)
	}

	// Reload Manager from dataDir and verify stable mappings & mounts survive.
	mgr2, err := NewManager(dataDir)
	if err != nil {
		t.Fatalf("reload NewManager: %v", err)
	}
	if len(mgr2.Vaults()) != 1 || len(mgr2.LooseFiles()) != 1 {
		t.Fatalf("reloaded state lost: vaults=%d loose=%d", len(mgr2.Vaults()), len(mgr2.LooseFiles()))
	}
	if got := mgr2.PageKeyForPath(filepath.Join(vaultDir, "Alpha.md")); got != alphaKey {
		t.Fatalf("PageKey changed across reload: %d != %d", got, alphaKey)
	}
	if p, ok := mgr2.PathForPageKey(key); !ok || p != loosePath {
		t.Fatalf("PathForPageKey(%d) = %q, %v", key, p, ok)
	}
	if p, ok := mgr2.PathForID(alphaID); !ok || p != filepath.Join(vaultDir, "Alpha.md") {
		t.Fatalf("PathForID(%q) = %q, %v", alphaID, p, ok)
	}

	// Verify ZERO junk files were written inside vaultDir.
	entries, err := os.ReadDir(vaultDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "Alpha.md" {
		t.Fatalf("vaultDir was polluted with extra entries: %v", entries)
	}

	// Unmount vault and close loose file without deleting user files.
	if err := mgr2.UnmountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if err := mgr2.CloseLooseFile(loosePath); err != nil {
		t.Fatal(err)
	}
	if len(mgr2.Vaults()) != 0 || len(mgr2.LooseFiles()) != 0 {
		t.Fatalf("expected empty mounts after unmount/close")
	}
	if _, err := os.Stat(loosePath); err != nil {
		t.Fatalf("CloseLooseFile deleted user file: %v", err)
	}
}

func TestLoadSaveLosslessAndExternalDetection(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(tmp, "vault", "Note.md")
	original := strings.ReplaceAll(strings.Join([]string{
		"---",
		"# keep yaml comment",
		"title: \"Atomic Test\"",
		"tags: [research/2024]",
		"---",
		"",
		"<details name=\"faq\">",
		"<summary class=\"q\"><b>Q</b></summary>",
		"",
		"Answer.",
		"</details>",
		"",
		"Editable line.",
		"",
	}, "\n"), "\n", "\r\n")
	writeTestFile(t, notePath, original)

	dn, err := mgr.LoadNote(notePath)
	if err != nil {
		t.Fatalf("LoadNote: %v", err)
	}
	if status, err := mgr.CheckExternal(notePath); err != nil || status != ExternalClean {
		t.Fatalf("initial CheckExternal = %v, %v; want clean", status, err)
	}

	// Edit ONLY "Editable line." and save losslessly.
	var targetID doc.ID
	for _, ch := range dn.Snapshot.Root().Slot(0).Children() {
		if ch.Kind() == profile.Paragraph && ch.Text() == "Editable line." {
			targetID = ch.ID()
		}
	}
	if targetID == 0 {
		t.Fatal("target paragraph missing")
	}
	tx := dn.Snapshot.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.EditText{
		At:    doc.SlotRef{Node: targetID, Slot: 0},
		From:  0,
		To:    len("Editable line."),
		Items: []doc.Item{doc.TextItem("Edited safely.", nil)},
	}); err != nil {
		t.Fatal(err)
	}
	edited, err := tx.Commit()
	if err != nil {
		t.Fatal(err)
	}

	res, err := mgr.SaveNote(notePath, edited, dn.SourceMap)
	if err != nil {
		t.Fatalf("SaveNote: %v", err)
	}
	if res.Bytes == 0 {
		t.Fatal("SaveNote wrote 0 bytes")
	}
	gotDisk, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	wantDisk := bytes.Replace([]byte(original), []byte("Editable line."), []byte("Edited safely."), 1)
	if !bytes.Equal(gotDisk, wantDisk) {
		t.Fatalf("lossless SaveNote mismatch:\ngot:\n%q\nwant:\n%q", string(gotDisk), string(wantDisk))
	}

	// After own save, disk must still report ExternalClean.
	if status, err := mgr.CheckExternal(notePath); err != nil || status != ExternalClean {
		t.Fatalf("post-save CheckExternal = %v, %v; want clean", status, err)
	}

	// External edit while buffer is clean -> ExternalReloadable.
	time.Sleep(10 * time.Millisecond)
	writeTestFile(t, notePath, string(wantDisk)+"External edit.\r\n")
	if status, err := mgr.CheckExternal(notePath); err != nil || status != ExternalReloadable {
		t.Fatalf("external clean edit CheckExternal = %v, %v; want reloadable", status, err)
	}

	// Same external edit while buffer is dirty -> ExternalConflict.
	mgr.SetDirty(notePath, true)
	if status, err := mgr.CheckExternal(notePath); err != nil || status != ExternalConflict {
		t.Fatalf("external dirty edit CheckExternal = %v, %v; want conflict", status, err)
	}

	// File removed on disk -> ExternalDeleted.
	if err := os.Remove(notePath); err != nil {
		t.Fatal(err)
	}
	if status, err := mgr.CheckExternal(notePath); err != nil || status != ExternalDeleted {
		t.Fatalf("deleted file CheckExternal = %v, %v; want deleted", status, err)
	}
}

type stubWatcher struct {
	deltas []WatchDelta
}

func (s stubWatcher) Watch(ctx context.Context, root string, onDelta func([]WatchDelta)) (func() error, error) {
	if onDelta != nil && len(s.deltas) > 0 {
		onDelta(s.deltas)
	}
	return func() error { return nil }, nil
}

func TestWatchVaultCustomWatcher(t *testing.T) {
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	vaultDir := filepath.Join(tmp, "v")
	writeTestFile(t, filepath.Join(vaultDir, "a.md"), "# A\n")
	mgr.SetWatcher(stubWatcher{
		deltas: []WatchDelta{{VaultRoot: vaultDir, Path: filepath.Join(vaultDir, "a.md"), Op: DeltaWrite}},
	})
	var got []WatchDelta
	stop, err := mgr.WatchVault(context.Background(), vaultDir, func(d []WatchDelta) {
		got = append(got, d...)
	})
	if err != nil {
		t.Fatalf("WatchVault: %v", err)
	}
	if err := stop(); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if len(got) != 1 || got[0].Op != DeltaWrite {
		t.Fatalf("unexpected watch deltas: %+v", got)
	}
}
