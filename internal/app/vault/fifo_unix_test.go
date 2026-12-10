//go:build unix

package vault

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestRejectNonRegularFIFOFiles(t *testing.T) {
	vaultDir := t.TempDir()
	regularPath := filepath.Join(vaultDir, "regular.md")
	if err := os.WriteFile(regularPath, []byte("# Regular\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fifoPath := filepath.Join(vaultDir, "pipe.md")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)

		if _, err := scanMarkdownFile(fifoPath, vaultDir, 0); !errors.Is(err, ErrNotRegularFile) {
			t.Errorf("scanMarkdownFile(fifo) err = %v, want ErrNotRegularFile", err)
		}

		mgr, err := NewManager(t.TempDir())
		if err != nil {
			t.Errorf("NewManager: %v", err)
			return
		}
		if _, err := mgr.LoadNote(fifoPath); !errors.Is(err, ErrNotRegularFile) {
			t.Errorf("LoadNote(fifo) err = %v, want ErrNotRegularFile", err)
		}
		if _, _, err := mgr.OpenLooseFile(fifoPath); !errors.Is(err, ErrNotRegularFile) {
			t.Errorf("OpenLooseFile(fifo) err = %v, want ErrNotRegularFile", err)
		}
		if _, err := mgr.CheckExternalDirty(fifoPath, false); !errors.Is(err, ErrNotRegularFile) {
			t.Errorf("CheckExternalDirty(fifo) err = %v, want ErrNotRegularFile", err)
		}

		// Indexing a vault containing a .md FIFO must not hang and must still index regular notes.
		idx := NewIndex(mgr)
		if err := idx.IndexVault(vaultDir); err != nil {
			t.Errorf("IndexVault (Go) with FIFO: %v", err)
		}
		if n, _, _ := idx.VaultStats(vaultDir); n != 1 {
			t.Errorf("VaultStats (Go) = %d, want 1", n)
		}

		backend := NewNativeFastBackend(mgr)
		defer backend.Close()
		idx.SetFastBackend(backend)
		if err := idx.IndexVault(vaultDir); err != nil {
			t.Errorf("IndexVault (native) with FIFO: %v", err)
		}
		if n, _, _ := idx.VaultStats(vaultDir); n != 1 {
			t.Errorf("VaultStats (native) = %d, want 1", n)
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("FIFO handling hung instead of rejecting non-regular file immediately")
	}
}
