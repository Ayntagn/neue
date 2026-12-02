package vaultindex

import (
	"context"
	"iter"
	"time"

	"cyberwriter/internal/core/workspace"
	"object-na.local/shortsearch"
)

const (
	sidebarBodyFileLimit  = 8 << 20
	sidebarBodyBatchLimit = 2 << 20
)

// SidebarBodyCacheVersion also distinguishes how the saved source was passed
// to shortsearch. The module alone removes the initial BOM.
const SidebarBodyCacheVersion = shortsearch.CacheVersion + "-2"

// RefreshSidebarBodyIndex brings a disposable candidate cache up to date with
// the saved files from the Files snapshot. Searches independently validate its
// versions, including while a refresh is still in flight.
func RefreshSidebarBodyIndex(ctx context.Context, vault *workspace.Vault, entries []workspace.Entry, filename string) error {
	if vault == nil || !vault.HasIndexedTextVersions() || filename == "" {
		return nil
	}
	store, err := shortsearch.Open(ctx, filename)
	if err != nil {
		return err
	}
	defer store.Close()
	versions, err := store.Versions(ctx)
	if err != nil {
		return err
	}
	var batch []shortsearch.Document
	var batchBytes int
	flush := func() error {
		err := store.Update(ctx, batch, nil)
		clear(batch)
		batch, batchBytes = batch[:0], 0
		return err
	}
	for path := range sidebarBodyPaths(entries) {
		if err := ctx.Err(); err != nil {
			return err
		}
		known := versions[path]
		delete(versions, path)
		text, version, readErr := vault.ReadIndexedText(path, known, sidebarBodyFileLimit)
		if readErr != nil || version == "" || version == known {
			continue
		}
		batch = append(batch, shortsearch.Document{Path: path, Version: version, Text: text})
		batchBytes += len(text)
		if batchBytes >= sidebarBodyBatchLimit || len(batch) >= 64 {
			if err := flush(); err != nil {
				return err
			}
		}
	}
	removed := make([]string, 0, len(versions))
	for path := range versions {
		removed = append(removed, path)
	}
	if len(batch) != 0 || len(removed) != 0 {
		return store.Update(ctx, batch, removed)
	}
	return ctx.Err()
}

// RefreshSidebarBodyIndexPaths updates the disposable search candidates for
// explicit file changes. A rename includes both its old and new path.
func RefreshSidebarBodyIndexPaths(ctx context.Context, vault *workspace.Vault, paths []string, filename string) error {
	if vault == nil || !vault.HasIndexedTextVersions() || filename == "" {
		return nil
	}
	store, err := shortsearch.Open(ctx, filename)
	if err != nil {
		return err
	}
	defer store.Close()
	var batch []shortsearch.Document
	var removed []string
	var size int
	for _, relative := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !sidebarSearchableBody(relative) {
			continue
		}
		known, err := store.Version(ctx, relative)
		if err != nil {
			return err
		}
		text, version, err := vault.ReadIndexedText(relative, known, sidebarBodyFileLimit)
		if err != nil || version == "" {
			if known != "" {
				removed = append(removed, relative)
			}
			continue
		}
		if known == version {
			continue
		}
		batch = append(batch, shortsearch.Document{Path: relative, Version: version, Text: text})
		size += len(text)
		if size >= sidebarBodyBatchLimit || len(batch) >= 64 {
			if err := store.Update(ctx, batch, nil); err != nil {
				return err
			}
			clear(batch)
			batch, size = batch[:0], 0
		}
	}
	if len(batch) == 0 && len(removed) == 0 {
		return ctx.Err()
	}
	return store.Update(ctx, batch, removed)
}

func sidebarBodyPaths(entries []workspace.Entry) iter.Seq[string] {
	return func(yield func(string) bool) {
		for _, entry := range entries {
			if entry.IsDir {
				for path := range sidebarBodyPaths(entry.Children) {
					if !yield(path) {
						return
					}
				}
			} else if sidebarSearchableBody(entry.Path) && !yield(entry.Path) {
				return
			}
		}
	}
}

// SearchSidebarWithBodyIndex uses the disk index as a conservative negative
// filter. Files without a verified cache version use the ordinary matcher.
func (index *Index) SearchSidebarWithBodyIndex(ctx context.Context, vault *workspace.Vault,
	entries []workspace.Entry, query, graphTag, filename string) []SidebarSearchHit {
	files := vault.OrderedSidebarFiles(ctx, entries)
	query = TrimSidebarSearchQuery(query)
	if len(files) == 0 || vault == nil || filename == "" || !vault.HasIndexedTextVersions() || sidebarGraphemeCount(query) < 2 {
		return index.searchSidebar(ctx, vault, files, query, graphTag, nil)
	}
	lookup, cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	var candidates shortsearch.CandidateSnapshot
	reader, err := vault.SidebarBodyReader(lookup, filename)
	if err == nil {
		candidates, err = reader.Lookup(lookup, query)
	}
	usable := err == nil && lookup.Err() == nil
	cancel()
	if !usable {
		return index.searchSidebar(ctx, vault, files, query, graphTag, nil)
	}
	return index.searchSidebar(ctx, vault, files, query, graphTag, func(path string) bool {
		if _, match := candidates.Matches[path]; match {
			return true
		}
		version := candidates.Version(path)
		return version == "" || vault.IndexedTextVersion(path) != version
	})
}
