//go:build unix

package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// ErrNotRegularFile is returned when attempting to read or index a non-regular
// filesystem entry such as a named pipe (FIFO), device node, socket, or directory.
var ErrNotRegularFile = errors.New("vault: not a regular file")

func readRegularFile(path string) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", path, info.Mode(), ErrNotRegularFile)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	return raw, info, nil
}
