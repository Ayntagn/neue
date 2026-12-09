package vault

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

func moveRootedNote(src, dst rootedPath) error {
	info, err := src.dir.Lstat(src.name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return ErrNotRegularFile
	}
	if err := renameRooted(src, dst); err != nil {
		if !shouldFallbackExclusiveCopy(err) {
			return err
		}
		if err := copyTreeEntry(src, dst, info); err != nil {
			return err
		}
		_ = syncDir(dst.dir.Name())
		if err := src.dir.Remove(src.name); err != nil {
			return err // The intact copy remains available at dst.
		}
	}
	syncMoveParents(src, dst)
	return nil
}

func syncMoveParents(src, dst rootedPath) {
	_ = syncDir(src.dir.Name())
	if src.dir.Name() != dst.dir.Name() {
		_ = syncDir(dst.dir.Name())
	}
}

func newTransferDir(parent *os.Root) (rootedPath, error) {
	name := ".tmp-folder-" + rand.Text()
	return rootedPath{parent, name}, parent.Mkdir(name, 0o700)
}

// stageFolderCopy copies the tree into a directory created exclusively for
// this operation. The original stays intact until the copy has been published.
func stageFolderCopy(src rootedPath, staging rootedPath) (rootedPath, error) {
	copy := rootedPath{staging.dir, filepath.Join(staging.name, "tree")}
	var directories []struct {
		path string
		mode os.FileMode
	}
	err := fs.WalkDir(src.dir.FS(), filepath.ToSlash(src.name), func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		path = filepath.FromSlash(path)
		info, err := src.dir.Lstat(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src.name, path)
		if err != nil {
			return err
		}
		target := filepath.Join(copy.name, rel)
		if info.IsDir() {
			directories = append(directories, struct {
				path string
				mode os.FileMode
			}{target, info.Mode().Perm()})
			return copy.dir.Mkdir(target, 0o700)
		}
		return copyTreeEntry(rootedPath{src.dir, path}, rootedPath{copy.dir, target}, info)
	})
	if err != nil {
		return rootedPath{}, err
	}
	for i := len(directories) - 1; i >= 0; i-- {
		dir := directories[i]
		f, err := copy.dir.Open(dir.path)
		if err != nil {
			return rootedPath{}, err
		}
		chmodErr := f.Chmod(dir.mode)
		syncErr := f.Sync()
		if errors.Is(syncErr, syscall.EINVAL) || errors.Is(syncErr, syscall.ENOTSUP) || errors.Is(syncErr, syscall.EBADF) {
			syncErr = nil
		}
		if err := errors.Join(chmodErr, syncErr, f.Close()); err != nil {
			return rootedPath{}, err
		}
	}
	return copy, nil
}

func copyTreeEntry(src, dst rootedPath, info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 {
		target, err := src.dir.Readlink(src.name)
		if err != nil {
			return err
		}
		return dst.dir.Symlink(target, dst.name)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("vault: copy %s (%s): %w", src.path(), info.Mode(), ErrNotRegularFile)
	}
	in, err := src.dir.OpenFile(src.name, os.O_RDONLY|treeCopyNonblock, 0)
	if err != nil {
		return err
	}
	defer in.Close()
	if actual, err := in.Stat(); err != nil || !actual.Mode().IsRegular() || !os.SameFile(info, actual) {
		return fmt.Errorf("vault: source changed during copy: %s", src.path())
	}
	out, err := dst.dir.OpenFile(dst.name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm())
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Chmod(info.Mode().Perm())
	}
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if err := errors.Join(copyErr, out.Close()); err != nil {
		_ = dst.dir.Remove(dst.name)
		return err
	}
	return nil
}
