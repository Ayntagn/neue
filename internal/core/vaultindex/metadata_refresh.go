package vaultindex

import (
	"io/fs"
	"maps"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
)

const (
	maxMetadataPathChanges = 128
	maxMetadataDependents  = 512
)

type metadataRefreshState struct {
	dependents map[linkLookup][]string
	graphNames graphNames
	graphEdges map[string][]string
}

type metadataNoteChange struct {
	before, after *note
}

// RefreshMetadataPaths refreshes a snapshot using a complete set of changed
// Vault-relative file paths, including both sides of a rename. Entries is
// the complete sidebar listing. An unknown path set or listing (nil), or a
// snapshot without trustworthy file versions, falls back to RefreshMetadata.
func (previous *Index) RefreshMetadataPaths(vault *workspace.Vault, entries []workspace.Entry, changedPaths []string) (*Index, error) {
	if previous == nil || previous.vault != vault || previous.metadata == nil ||
		entries == nil || changedPaths == nil || len(changedPaths) > maxMetadataPathChanges {
		return previous.RefreshMetadata(vault, entries)
	}
	changes, ok := previous.metadataNoteChanges(entries, changedPaths)
	if !ok {
		return previous.RefreshMetadata(vault, entries)
	}
	structural := false
	for relative, change := range changes {
		if change.before == nil || change.after == nil {
			structural = true
		}
		if change.after == nil {
			continue
		}
		reused := change.after.load(vault, change.before, nil, false)
		if change.after.stamp == (workspace.IndexedNoteStamp{}) {
			return previous.RefreshMetadata(vault, entries)
		}
		if reused && change.before.entry.SameListingAttributes(change.after.entry) {
			delete(changes, relative)
		}
	}
	if len(changes) == 0 {
		return previous, nil
	}
	affected, ok := previous.affectedLinkSources(changes)
	if !ok {
		return previous.RefreshMetadata(vault, entries)
	}

	// Shallow copies share untouched, immutable lookup tables and buckets.
	index, metadata := *previous, *previous.metadata
	index.metadata = &metadata
	index.replaceNotes(changes, structural)
	index.refreshNoteLinks(previous, affected)
	if !index.refreshGraph(previous, changes, structural) {
		return previous.RefreshMetadata(vault, entries)
	}
	return &index, nil
}

func (previous *Index) metadataNoteChanges(entries []workspace.Entry, paths []string) (map[string]metadataNoteChange, bool) {
	changes := make(map[string]metadataNoteChange, len(paths))
	for _, relative := range paths {
		if relative == "." || !fs.ValidPath(relative) {
			return nil, false
		}
		var change metadataNoteChange
		if id, found := previous.byPath[relative]; found {
			change.before = &previous.notes[id]
		}
		changes[relative] = change
	}
	count, ok := previous.checkMetadataEntries(entries, changes)
	if !ok {
		return nil, false
	}
	expected := len(previous.notes)
	for relative, change := range changes {
		switch {
		case change.before == nil && change.after == nil:
			delete(changes, relative) // An attachment or a no-op event.
		case change.before == nil:
			expected++
		case change.after == nil:
			expected--
		}
	}
	return changes, count == expected
}

// Verify that membership and listed attributes outside the dirty set still
// agree with the old snapshot. Content-only writes use their saved-text stamp.
func (previous *Index) checkMetadataEntries(entries []workspace.Entry, changes map[string]metadataNoteChange) (int, bool) {
	count := 0
	for _, entry := range entries {
		if entry.IsDir {
			if _, dirty := changes[entry.Path]; dirty {
				return 0, false
			}
			children, ok := previous.checkMetadataEntries(entry.Children, changes)
			if !ok {
				return 0, false
			}
			count += children
			continue
		}
		if !workspace.IsMarkdownPath(entry.Path) {
			continue
		}
		count++
		if change, dirty := changes[entry.Path]; dirty {
			if change.after != nil {
				return 0, false
			}
			entry.Children = nil
			change.after = &note{entry: entry, lowerPath: strings.ToLower(entry.Path)}
			changes[entry.Path] = change
			continue
		}
		if id, ok := previous.byPath[entry.Path]; !ok || !previous.notes[id].entry.SameListingAttributes(entry) {
			return 0, false
		}
	}
	return count, true
}

func (previous *Index) affectedLinkSources(changes map[string]metadataNoteChange) (map[string]struct{}, bool) {
	paths := make(map[string]struct{}, len(changes))
	for relative, change := range changes {
		if change.before != nil && change.after != nil {
			if !slices.Equal(change.before.links, change.after.links) {
				paths[relative] = struct{}{}
			}
			continue
		}
		paths[relative] = struct{}{}
		for _, lookup := range notePathLookups(relative) {
			for _, source := range previous.metadata.dependents[lookup] {
				paths[source] = struct{}{}
				if len(paths) > maxMetadataDependents {
					return nil, false
				}
			}
		}
	}
	return paths, len(paths) <= maxMetadataDependents
}

func (index *Index) replaceNotes(changes map[string]metadataNoteChange, structural bool) {
	if !structural {
		index.notes = slices.Clone(index.notes)
		for relative, change := range changes {
			index.notes[index.byPath[relative]] = *change.after
		}
		return
	}

	count := len(index.notes)
	for _, change := range changes {
		if change.before == nil {
			count++
		} else if change.after == nil {
			count--
		}
	}
	notes := make([]note, 0, count)
	for _, old := range index.notes {
		if _, changed := changes[old.entry.Path]; !changed {
			notes = append(notes, old)
		}
	}
	for _, change := range changes {
		if change.after != nil {
			notes = append(notes, *change.after)
		}
	}
	slices.SortFunc(notes, func(a, b note) int { return strings.Compare(a.entry.Path, b.entry.Path) })
	index.notes = notes
	index.buildLookups()
	index.metadata.graphNames = index.graphNameGroups()
}

func (index *Index) refreshNoteLinks(previous *Index, affected map[string]struct{}) {
	dependencies := make(pathGroupChanges[linkLookup])
	backlinks := make(pathGroupChanges[string])
	outgoingChanged := false
	for source := range affected {
		if id, found := previous.byPath[source]; found {
			previous.resolveNoteLinks(&previous.notes[id], func(lookup linkLookup) {
				dependencies.set(lookup, source, false)
			})
		}
		var targets []string
		if id, found := index.byPath[source]; found {
			targets = index.resolveNoteLinks(&index.notes[id], func(lookup linkLookup) {
				dependencies.set(lookup, source, true)
			})
		}
		oldTargets := previous.outgoing[source]
		if slices.Equal(oldTargets, targets) {
			continue
		}
		if !outgoingChanged {
			index.outgoing = maps.Clone(previous.outgoing)
			outgoingChanged = true
		}
		if len(targets) == 0 {
			delete(index.outgoing, source)
		} else {
			index.outgoing[source] = targets
		}
		for _, target := range oldTargets {
			backlinks.set(target, source, false)
		}
		for _, target := range targets {
			backlinks.set(target, source, true)
		}
	}
	index.metadata.dependents = dependencies.apply(previous.metadata.dependents)
	index.incoming = backlinks.apply(previous.incoming)
}

// Path groups hold ordered, immutable lists of source notes. Applying a
// change copies only the map and buckets that receive new membership.
type pathGroupChanges[K comparable] map[K]map[string]bool

func (changes pathGroupChanges[K]) set(key K, relative string, present bool) {
	if changes[key] == nil {
		changes[key] = make(map[string]bool)
	}
	changes[key][relative] = present
}

func (changes pathGroupChanges[K]) apply(previous map[K][]string) map[K][]string {
	var next map[K][]string
	for key, replacements := range changes {
		paths := replaceGroupPaths(previous[key], replacements)
		if slices.Equal(paths, previous[key]) {
			continue
		}
		if next == nil {
			next = maps.Clone(previous)
		}
		if len(paths) == 0 {
			delete(next, key)
		} else {
			next[key] = paths
		}
	}
	if next != nil {
		return next
	}
	return previous
}

func replaceGroupPaths(previous []string, replacements map[string]bool) []string {
	paths := make([]string, 0, len(previous)+len(replacements))
	for _, relative := range previous {
		if _, changed := replacements[relative]; !changed {
			paths = append(paths, relative)
		}
	}
	for relative, present := range replacements {
		if present {
			paths = append(paths, relative)
		}
	}
	slices.Sort(paths)
	return paths
}
