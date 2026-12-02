//go:build !darwin

package workspace

import (
	"os"
	"path/filepath"
	"strings"
)

func openPickedFile(absolute string) (*os.File, os.FileInfo, error) {
	volume := filepath.VolumeName(absolute)
	rootPath := volume + string(filepath.Separator)
	source, err := os.OpenRoot(rootPath)
	if err != nil {
		return nil, nil, err
	}
	defer source.Close()
	name := strings.TrimPrefix(absolute, rootPath)
	dir, err := openVaultDirectory(source, filepath.Dir(name))
	if err != nil {
		return nil, nil, err
	}
	defer dir.Close()
	base := filepath.Base(name)
	info, err := dir.Lstat(base)
	if err != nil {
		return nil, nil, err
	}
	return openObservedRegularFile(dir, base, info)
}
