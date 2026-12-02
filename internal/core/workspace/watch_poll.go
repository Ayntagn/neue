package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// WatcherSnapshot is the file state used when native change notifications
// are unavailable. It includes chart datasets outside the sidebar filter.
type WatcherSnapshot struct {
	root *watchedVaultEntry
}

// WatcherChanges contains observed paths relative to the Vault.
type WatcherChanges struct {
	Files, Directories []string
}

type watchedVaultEntry struct {
	relative string
	info     fs.FileInfo
	change   int64
	children []*watchedVaultEntry
}

// PollWatcherSnapshot probes known paths. A directory is enumerated only
// when its identity or version changes, or when it is first encountered.
func (v *Vault) PollWatcherSnapshot(previous *WatcherSnapshot) (*WatcherSnapshot, WatcherChanges, error) {
	var old *watchedVaultEntry
	if previous != nil {
		old = previous.root
	}
	var changes WatcherChanges
	root, err := v.pollVaultEntry(".", old, &changes)
	if err != nil || root == nil {
		if err == nil {
			err = fs.ErrNotExist
		}
		return previous, WatcherChanges{}, err
	}
	if old == root {
		return previous, changes, nil
	}
	return &WatcherSnapshot{root: root}, changes, nil
}

func (v *Vault) pollVaultEntry(relative string, before *watchedVaultEntry, changes *WatcherChanges) (*watchedVaultEntry, error) {
	info, err := v.root.Lstat(filepath.FromSlash(relative))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
		if before != nil {
			changes.record(before.relative, before.info.IsDir())
		}
		return nil, nil
	}
	device, _, change := indexedNoteIdentity(info)
	if device != v.indexedNoteDevice {
		change = 0
	}
	sameObject := before != nil && before.info.Mode().Type() == info.Mode().Type() && os.SameFile(before.info, info)
	sameVersion := sameObject && before.info.ModTime().Equal(info.ModTime()) &&
		before.info.Size() == info.Size() && before.change == change
	if !info.IsDir() {
		if sameVersion {
			return before, nil
		}
		if before != nil && before.info.IsDir() {
			changes.record(relative, true)
		}
		changes.record(relative, false)
		return &watchedVaultEntry{relative: relative, info: info, change: change}, nil
	}

	if !sameObject {
		changes.record(relative, true)
	}
	if sameVersion {
		var children []*watchedVaultEntry
		for i, prior := range before.children {
			next, err := v.pollVaultEntry(prior.relative, prior, changes)
			if err != nil {
				return nil, err
			}
			if children == nil && next == prior {
				continue
			}
			if children == nil {
				children = make([]*watchedVaultEntry, 0, len(before.children))
				children = append(children, before.children[:i]...)
			}
			if next != nil {
				children = append(children, next)
			}
		}
		if children == nil {
			return before, nil
		}
		return &watchedVaultEntry{relative: relative, info: info, change: change, children: children}, nil
	}
	children, err := v.pollVaultDirectory(relative, before, changes)
	if err != nil {
		return nil, err
	}
	return &watchedVaultEntry{relative: relative, info: info, change: change, children: children}, nil
}

func (v *Vault) pollVaultDirectory(relative string, before *watchedVaultEntry, changes *WatcherChanges) ([]*watchedVaultEntry, error) {
	entries, err := fs.ReadDir(v.root.FS(), relative)
	if err != nil {
		return nil, err
	}
	var previous map[string]*watchedVaultEntry
	if before != nil && len(before.children) != 0 {
		previous = make(map[string]*watchedVaultEntry, len(before.children))
		for _, child := range before.children {
			previous[child.relative] = child
		}
	}
	children := make([]*watchedVaultEntry, 0, len(entries))
	for _, entry := range entries {
		if relative == "." && strings.EqualFold(entry.Name(), TrashDirectory) ||
			strings.HasPrefix(entry.Name(), moveStagePrefix) {
			continue
		}
		child := path.Join(relative, entry.Name())
		next, err := v.pollVaultEntry(child, previous[child], changes)
		if err != nil {
			return nil, err
		}
		delete(previous, child)
		if next != nil {
			children = append(children, next)
		}
	}
	for _, removed := range previous {
		changes.record(removed.relative, removed.info.IsDir())
	}
	return children, nil
}

func (changes *WatcherChanges) record(relative string, directory bool) {
	if directory {
		changes.Directories = append(changes.Directories, relative)
	} else {
		changes.Files = append(changes.Files, relative)
	}
}
