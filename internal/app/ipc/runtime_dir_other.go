//go:build !unix

package ipc

import (
	"fmt"
	"os"
)

func ensurePrivateRuntimeDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("ipc: create runtime dir %s: %w", dir, err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("ipc: stat runtime dir %s: %w", dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("ipc: runtime dir %s is not a real directory", dir)
	}
	return nil
}
