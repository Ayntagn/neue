//go:build !unix

package vault

import (
	"errors"
	"fmt"
	"io"
	"os"
)

// ErrNotRegularFile is returned when attempting to read or index a non-regular
// filesystem entry such as a named pipe (FIFO), device node, socket, or directory.
var ErrNotRegularFile = errors.New("vault: not a regular file")

func readRegularFile(path string) ([]byte, os.FileInfo, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", path, info.Mode(), ErrNotRegularFile)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()

	finfo, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !finfo.Mode().IsRegular() {
		return nil, nil, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", path, finfo.Mode(), ErrNotRegularFile)
	}
	raw, err := io.ReadAll(f)
	if err != nil {
		return nil, nil, err
	}
	return raw, finfo, nil
}
