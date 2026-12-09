package vault

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"
)

// openFolderPath anchors each traversal step to its opened parent. Existing
// directory entries retain their spelling and symlinks are refused.
func openFolderPath(root, dir string, create bool) (*os.Root, error) {
	if !hasPathPrefix(dir, root) {
		return nil, ErrFolderOutsideRoot
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrFolderSymlink
	}
	cur, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	if actual, err := cur.Stat("."); err != nil || !os.SameFile(info, actual) {
		cur.Close()
		return nil, ErrFolderSymlink
	}
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		cur.Close()
		return nil, err
	}
	if rel == "." {
		return cur, nil
	}
	return walkOpenedFolders(cur, rel, create)
}

// walkOpenedFolders takes ownership of cur and returns its opened descendant.
func walkOpenedFolders(cur *os.Root, rel string, create bool) (*os.Root, error) {
	if rel == "" {
		return cur, nil
	}
	for _, name := range strings.Split(rel, string(filepath.Separator)) {
		next, err := openFolderChild(cur, name, create)
		cur.Close()
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

func openFolderChild(parent *os.Root, name string, create bool) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if errors.Is(err, os.ErrNotExist) && create {
		if err := parent.Mkdir(name, 0o755); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		info, err = parent.Lstat(name)
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrFolderSymlink
	}
	if !info.IsDir() {
		return nil, &os.PathError{Op: "open", Path: filepath.Join(parent.Name(), name), Err: syscall.ENOTDIR}
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if actual, err := child.Stat("."); err != nil || !os.SameFile(info, actual) {
		child.Close()
		return nil, ErrFolderSymlink
	}
	return child, nil
}

// trashParent confines every trash artifact to the app's trash tree.
func (m *Manager) trashParent(path string, create bool) (*os.Root, error) {
	trash := filepath.Join(m.dataDir, "trash")
	if path == trash || !hasPathPrefix(path, trash) {
		return nil, ErrFolderOutsideRoot
	}
	return openFolderPath(m.dataDir, filepath.Dir(path), create)
}

type rootedPath struct {
	dir  *os.Root
	name string
}

func (p rootedPath) path() string { return filepath.Join(p.dir.Name(), p.name) }

func renameRooted(src, dst rootedPath) error {
	from, err := src.dir.Open(".")
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := dst.dir.Open(".")
	if err != nil {
		return err
	}
	defer to.Close()
	if err := renameExclusive(from, src.name, to, dst.name); err != nil {
		return &os.LinkError{Op: "rename", Old: src.path(), New: dst.path(), Err: err}
	}
	return nil
}

const maxComponentBytes = 255

func filenameWithSuffix(stem, suffix string) (string, error) {
	end := maxComponentBytes - len(suffix)
	if end < 1 {
		return "", ErrFolderNameTooLong
	}
	if end < len(stem) {
		for end > 0 && !utf8.RuneStart(stem[end]) {
			end--
		}
		stem = stem[:end]
	}
	return stem + suffix, nil
}

// withUniqueFilename lets the filesystem claim each candidate exclusively.
// Only an actual collision can advance the suffix.
func withUniqueFilename(stem, ext, separator string, publish func(string) error) (string, error) {
	for n := 1; ; n++ {
		suffix := ext
		if n > 1 {
			suffix = fmt.Sprintf("%s%d%s", separator, n, ext)
		}
		name, err := filenameWithSuffix(stem, suffix)
		if err != nil {
			return "", err
		}
		if err = publish(name); !errors.Is(err, os.ErrExist) {
			return name, err
		}
	}
}

func createNoteExclusive(dir *os.Root, name string, data []byte, mode os.FileMode) error {
	temp := ".tmp-" + rand.Text()
	f, err := dir.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer dir.Remove(temp)
	_, writeErr := f.Write(data)
	if writeErr == nil {
		writeErr = f.Sync()
	}
	if err := errors.Join(writeErr, f.Close()); err != nil {
		return err
	}
	if err := renameRooted(rootedPath{dir, temp}, rootedPath{dir, name}); err != nil {
		if !shouldFallbackExclusiveCopy(err) {
			return err
		}
		if err := dir.Link(temp, name); err != nil {
			return err
		}
	}
	_ = syncDir(dir.Name())
	return nil
}
