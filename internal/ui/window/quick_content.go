package window

import (
	"slices"
	"strings"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/search"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/shell"
)

// PrepareQuickContent snapshots UI-owned metadata on the UI thread. The
// actual corpus searches run against the thread-safe indexes in the worker.
func (a *AppState) PrepareQuickContent(text string, scope *shell.FolderTarget, excluded []shell.SheetItem, limit int) (func() []shell.FoundSheet, func()) {
	var target shell.FolderTarget
	if scope != nil {
		target = *scope
	}
	var idx *vault.VaultIndex
	var mgr *vault.Manager
	openByCanon := map[string]string{}
	if a.vault != nil && (scope == nil || target.VaultRoot != "") {
		idx, mgr = a.vault.index, a.vault.mgr
		for canon, sess := range a.diskSessions {
			openByCanon[canon] = sheetName(sess.page)
		}
	}

	var notebook *search.Index
	var request search.Request
	items := map[library.SheetID]shell.SheetItem{}
	if scope == nil || target.VaultRoot == "" {
		if f := a.ensureFinder(); f != nil {
			notebook = f.index
			all := a.library.Held()
			eligible := a.library.All()
			if target.GroupID != "" {
				eligible = a.library.Sheets(groupOf(target.GroupID))
			}
			sessions := a.sessionsBySheet()
			for _, sh := range eligible {
				if row := sheetItemsWithSessions([]library.Sheet{sh}, sessions); len(row) == 1 {
					items[sh.ID] = row[0]
				}
			}
			groups := map[string][]int64{}
			a.filingGroups(func(g library.Group) {
				name := query.Fold(g.Name)
				groups[name] = append(groups[name], int64(g.ID))
			})
			env := a.searchEnv()
			env.Groups = func(name string) []int64 { return groups[name] }
			request = search.Request{Env: env, Limit: max(len(all), limit)}
		}
	}
	if idx == nil && notebook == nil {
		return nil, nil
	}

	a.quickContentWg.Add(1)
	return func() []shell.FoundSheet {
		defer a.quickContentWg.Done()
		seenID, seenPath := map[string]bool{}, map[string]bool{}
		for _, sh := range excluded {
			seenID[sh.ID] = true
			if sh.DiskPath != "" {
				seenPath[canonicalDiskKey(sh.DiskPath)] = true
			}
		}
		parsed := query.Parse(text)
		var out []shell.FoundSheet
		if notebook != nil && len(items) != 0 {
			result, _ := notebook.Search(parsed, request)
			matcher := query.NewMatcher(parsed, result.Close)
			for _, hit := range result.Hits {
				sh, ok := items[library.SheetID(hit.Key)]
				if !ok || seenID[sh.ID] {
					continue
				}
				seenID[sh.ID] = true
				out = append(out, shell.FoundSheet{SheetItem: sh, Score: hit.Score, TitleMatches: matcher.Find(sh.Title)})
				if len(out) == limit {
					break
				}
			}
		}
		if idx != nil {
			matcher := query.NewMatcher(parsed, false)
			added := 0
			for _, hit := range idx.SearchInScope(text, target.VaultRoot, target.RelPath, max(idx.NoteCount(), limit)) {
				if target.RelPath != "" && !strings.HasPrefix(hit.RelPath, target.RelPath+"/") {
					continue
				}
				canon := canonicalDiskKey(hit.Path)
				id := openByCanon[canon]
				if id == "" {
					id = mgr.StableID(hit.Path)
				}
				if seenID[id] || seenPath[canon] {
					continue
				}
				seenID[id], seenPath[canon] = true, true
				sh := shell.SheetItem{
					ID: id, Title: hit.Title, DiskPath: hit.Path, Excerpt: hit.Snippet,
					Breadcrumb: noteRelDir(hit.RelPath), Disambiguation: formatDisambig(hit.Disambiguation),
				}
				out = append(out, shell.FoundSheet{
					SheetItem: sh, Score: hit.Score, Line: hit.Snippet,
					TitleMatches: matcher.Find(sh.Title), LineMatches: matcher.Find(hit.Snippet),
				})
				added++
				if added == limit {
					break
				}
			}
		}
		slices.SortStableFunc(out, func(x, y shell.FoundSheet) int {
			switch {
			case x.Score > y.Score:
				return -1
			case x.Score < y.Score:
				return 1
			default:
				return strings.Compare(x.Title, y.Title)
			}
		})
		return out[:min(limit, len(out))]
	}, a.wakeNonBlocking
}
