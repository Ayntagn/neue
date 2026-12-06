package workspace

import (
	"path/filepath"
	"slices"
	"strings"
)

// SameListingAttributes compares both listings' attributes for an entry.
// Directory descendants are compared separately.
func (entry Entry) SameListingAttributes(other Entry) bool {
	return entry.Name == other.Name && entry.Path == other.Path && entry.IsDir == other.IsDir &&
		entry.hasHardLinks == other.hasHardLinks && entry.modified == other.modified && entry.size == other.size
}

// RefreshSidebarFiles updates the listed attributes of known regular files.
// Paths must describe the complete batch. A false result requests directory
// reconciliation because a file may have been added, removed, or replaced
// with a directory, or because a write can also affect another hard link.
func (v *Vault) RefreshSidebarFiles(previous []Entry, paths []string) ([]Entry, bool) {
	entries := previous
	for _, relative := range paths {
		if _, err := lifecyclePath(relative); err != nil {
			return previous, false
		}
		updated, ok := v.refreshSidebarFile(entries, relative)
		if !ok {
			return previous, false
		}
		entries = updated
	}
	return entries, true
}

func (v *Vault) refreshSidebarFile(entries []Entry, relative string) ([]Entry, bool) {
	name, rest, directory := strings.Cut(relative, "/")
	at, found := slices.BinarySearchFunc(entries, name, func(entry Entry, name string) int {
		// The listings sort directories first, followed by regular files.
		if entry.IsDir != directory {
			if entry.IsDir {
				return -1
			}
			return 1
		}
		return strings.Compare(entry.Name, name)
	})
	if !found {
		return entries, false
	}
	entry := entries[at]
	info, err := v.root.Lstat(filepath.FromSlash(entry.Path))
	if err != nil || directory != info.IsDir() || !directory &&
		(!info.Mode().IsRegular() || entry.hasHardLinks || fileHasHardLinks(info)) {
		return entries, false
	}
	unchanged := entry.modified.Equal(info.ModTime()) && entry.size == info.Size()
	if directory {
		children, ok := v.refreshSidebarFile(entry.Children, rest)
		if !ok {
			return entries, false
		}
		unchanged = unchanged && sameEntrySlice(entry.Children, children)
		entry.Children = children
	}
	if unchanged {
		return entries, true
	}
	entry.modified, entry.created, entry.size = info.ModTime(), creationTime(info), info.Size()
	updated := slices.Clone(entries)
	updated[at] = entry
	return updated, true
}

func sameEntrySlice(a, b []Entry) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}
