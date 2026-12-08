//go:build unix

package vaultcore

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestVaultCoreFIFORejectionNoHang(t *testing.T) {
	root := t.TempDir()
	writeTestFile(t, root, "normal.md", "# Normal\nHello world\n")
	fifo := filepath.Join(root, "named-pipe.md")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatalf("Mkfifo: %v", err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)

		rustVault, isNative, err := OpenVault(root)
		if err != nil || !isNative {
			t.Errorf("OpenVault native=%v err=%v", isNative, err)
			return
		}
		defer rustVault.Close()

		goVault, err := NewPureGoVault(root)
		if err != nil {
			t.Errorf("NewPureGoVault: %v", err)
			return
		}
		defer goVault.Close()

		if metas, err := rustVault.Scan(); err != nil || len(metas) != 1 || metas[0].RelPath != "normal.md" {
			t.Errorf("rust Scan with FIFO = (%d, %v), want 1 normal.md", len(metas), err)
		}
		if metas, err := goVault.Scan(); err != nil || len(metas) != 1 || metas[0].RelPath != "normal.md" {
			t.Errorf("go Scan with FIFO = (%d, %v), want 1 normal.md", len(metas), err)
		}
		if _, err := rustVault.UpdateFile("named-pipe.md"); err == nil {
			t.Errorf("rust UpdateFile(fifo) unexpectedly succeeded")
		}
		if _, err := goVault.UpdateFile("named-pipe.md"); err == nil {
			t.Errorf("go UpdateFile(fifo) unexpectedly succeeded")
		}
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("vaultcore FIFO test hung")
	}
}
