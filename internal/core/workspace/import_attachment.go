package workspace

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// ImportAttachment links a regular Vault file in place or copies an external
// file into attachments beside a saved note. It returns a Markdown URL.
func (v *Vault) ImportAttachment(notePath, pickedAbsolute string) (string, error) {
	note, err := lifecycleNotePath(notePath)
	if err != nil {
		return "", err
	}
	picked := filepath.Clean(pickedAbsolute)
	if !filepath.IsAbs(picked) || picked != pickedAbsolute || strings.ContainsRune(picked, 0) ||
		strings.ContainsRune(filepath.ToSlash(picked), '\\') {
		return "", fmt.Errorf("invalid picked file path %q", pickedAbsolute)
	}
	picked = systemPickedPath(picked)
	noteDir, err := openVaultDirectory(v.root, filepath.Dir(note))
	if err != nil {
		return "", err
	}
	defer noteDir.Close()
	if info, err := noteDir.Lstat(filepath.Base(note)); err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("save the note before importing a file")
	}

	root := systemPickedPath(v.root.Name())
	if relative, err := filepath.Rel(root, picked); err == nil && filepath.IsLocal(relative) {
		info, err := v.StatEntry(filepath.ToSlash(relative))
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() {
			return "", fmt.Errorf("%q is not a regular file", filepath.Base(picked))
		}
		return noteFileDestination(note, relative)
	}

	source, observed, err := openPickedFile(picked)
	if err != nil {
		return "", err
	}
	defer source.Close()
	const folder = "attachments"
	if err := noteDir.Mkdir(folder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	dir, err := openVaultDirectory(noteDir, folder)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	staged, err := stageLifecycleFile(dir, ".", io.LimitReader(source, observed.Size()), 0o600, time.Time{})
	if err != nil {
		return "", err
	}
	defer dir.Remove(staged)
	current, err := source.Stat()
	if err != nil {
		return "", err
	}
	copied, err := dir.Stat(staged)
	if err != nil {
		return "", err
	}
	if current.Size() != observed.Size() || copied.Size() != observed.Size() || !current.ModTime().Equal(observed.ModTime()) {
		return "", errors.New("the dropped file changed during import")
	}

	// Copy without the Vault write lock; verify the drop destination still
	// names the same directory before making the staged bytes visible.
	v.writes.Lock()
	defer v.writes.Unlock()
	attachmentPath := filepath.Join(filepath.Dir(note), folder)
	expected, err := dir.Stat(".")
	if err != nil {
		return "", err
	}
	target, err := v.statEntry(attachmentPath)
	if err != nil {
		return "", err
	}
	if !os.SameFile(expected, target) {
		return "", ErrChangedOnDisk
	}
	if info, err := v.statEntry(note); err != nil || !info.Mode().IsRegular() {
		return "", ErrChangedOnDisk
	}
	name, err := publishNoteImport(dir, staged, filepath.Base(picked))
	if err != nil {
		return "", err
	}
	return noteFileDestination(note, filepath.Join(attachmentPath, name))
}

func noteFileDestination(note, file string) (string, error) {
	relative, err := filepath.Rel(filepath.Dir(note), file)
	if err != nil {
		return "", err
	}
	target := url.URL{Path: filepath.ToSlash(relative)}
	return target.String(), nil
}

func publishNoteImport(dir *os.Root, staged, name string) (string, error) {
	parent, err := dir.Open(".")
	if err != nil {
		return "", err
	}
	defer parent.Close()
	extension := filepath.Ext(name)
	base := strings.TrimSuffix(name, extension)
	candidate := name
	for suffix := 1; ; suffix++ {
		err := renameEntry(parent, staged, parent, candidate)
		if unsupportedLifecycleCommit(err) || (runtime.GOOS == "linux" && errors.Is(err, syscall.EINVAL)) {
			err = dir.Link(staged, candidate)
		}
		if !errors.Is(err, fs.ErrExist) {
			return candidate, err
		}
		candidate = base + "-" + strconv.Itoa(suffix) + extension
	}
}
