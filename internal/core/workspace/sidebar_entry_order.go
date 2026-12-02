package workspace

import (
	"context"
	"slices"
	"sync"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

type sidebarEntryOrder struct {
	mu    sync.Mutex
	tree  []Entry
	files []Entry
}

// OrderedSidebarFiles returns the files of an immutable sidebar snapshot in
// depth-first order. A Vault reuses the read-only result across queries.
func (v *Vault) OrderedSidebarFiles(ctx context.Context, entries []Entry) []Entry {
	if len(entries) == 0 || ctx.Err() != nil {
		return nil
	}
	if v == nil {
		return orderSidebarFiles(ctx, entries)
	}
	state := &v.sidebarOrder
	state.mu.Lock()
	defer state.mu.Unlock()
	if sameEntrySlice(state.tree, entries) {
		return state.files
	}
	files := orderSidebarFiles(ctx, entries)
	if ctx.Err() == nil {
		state.tree, state.files = entries, files
	}
	return files
}

func orderSidebarFiles(ctx context.Context, entries []Entry) []Entry {
	// Root collation approximates Foundation's localized comparison across platforms.
	names := collate.New(language.Und, collate.IgnoreCase)
	files := make([]Entry, 0, len(entries))
	var walk func([]Entry)
	walk = func(entries []Entry) {
		if ctx.Err() != nil {
			return
		}
		ordered := slices.Clone(entries)
		slices.SortStableFunc(ordered, func(a, b Entry) int { return names.CompareString(a.Name, b.Name) })
		for _, entry := range ordered {
			if ctx.Err() != nil {
				return
			}
			if entry.IsDir {
				walk(entry.Children)
			} else {
				files = append(files, entry)
			}
		}
	}
	walk(entries)
	if ctx.Err() != nil {
		return nil
	}
	return files
}
