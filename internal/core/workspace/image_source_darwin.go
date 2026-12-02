package workspace

import (
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func openPickedFile(absolute string) (*os.File, os.FileInfo, error) {
	// A dropped screenshot can be readable even when opening its enclosing
	// TemporaryItems directory for reading is denied.
	file, err := os.OpenFile(absolute, os.O_RDONLY|unix.O_NOFOLLOW_ANY|unix.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, fmt.Errorf("%q is not a regular file", filepath.Base(absolute))
	}
	return file, info, nil
}
