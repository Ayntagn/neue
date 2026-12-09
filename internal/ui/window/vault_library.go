package window

import (
	"crypto/sha256"
	"encoding/binary"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/statistics"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

func vaultGroupID(root string) string { return vaultGroupPrefix + root }

func vaultFolderID(root, folder string) string {
	return vaultFolderGroupPrefix + root + "::" + folder
}

func parseVaultFolderID(id string) (root, folder string, ok bool) {
	rest, ok := strings.CutPrefix(id, vaultFolderGroupPrefix)
	if !ok {
		return "", "", false
	}
	root, folder, ok = strings.Cut(rest, "::")
	return root, folder, ok && root != "" && folder != ""
}

func (a *AppState) diskSheetID(absPath string) string {
	if s := a.diskSessionForPath(absPath); s != nil {
		return sheetName(s.page)
	}
	if a.vault != nil {
		return a.vault.mgr.StableID(absPath)
	}
	return ""
}

func (a *AppState) diskPathForSheetID(id string) (string, bool) {
	if s, ok := a.sessionOf(id); ok && a.isDiskSession(s) {
		return s.diskPath, true
	}
	if strings.HasPrefix(id, diskSheetPrefix) && a.vault != nil {
		return a.vault.mgr.PathForID(id)
	}
	return "", false
}

func noteRelDir(relPath string) string {
	slash := strings.LastIndexByte(relPath, '/')
	if slash <= 0 {
		return ""
	}
	return relPath[:slash]
}

func (a *AppState) vaultNameForRoot(root string) string {
	if a == nil || a.vault == nil || a.vault.mgr == nil || root == "" {
		return ""
	}
	for _, v := range a.vault.mgr.Vaults() {
		if v.Root == root {
			return v.Name
		}
	}
	return filepath.Base(root)
}

// vaultChildSubfolders returns immediate child subfolder GroupItems under
// (root, parentRel) with precomputed O(1) recursive note/word counts,
// HasGroups, and Pinned status.
func (a *AppState) vaultChildSubfolders(root, parentRel string) []shell.GroupItem {
	if a.vault == nil || a.vault.index == nil {
		return nil
	}
	children := a.vault.index.ChildSubfolders(root, parentRel)
	if len(children) == 0 {
		return nil
	}
	vaultName := a.vaultNameForRoot(root)
	out := make([]shell.GroupItem, 0, len(children))
	for _, ch := range children {
		absDir := filepath.Join(root, filepath.FromSlash(ch.RelPath))
		out = append(out, shell.GroupItem{
			ID:        vaultFolderID(root, ch.RelPath),
			Name:      ch.Name,
			RelPath:   ch.RelPath,
			Count:     ch.NoteCount,
			Words:     ch.WordCount,
			HasGroups: ch.HasChildren,
			VaultRoot: root,
			VaultName: vaultName,
			Pinned:    a.vault.mgr.IsFolderPinned(absDir),
		})
	}
	slices.SortFunc(out, func(x, y shell.GroupItem) int {
		if x.Pinned != y.Pinned {
			if x.Pinned {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	return out
}

// vaultGroups returns Field groups for mounted Vaults (at top level), their
// nested subfolders (at any depth), and the Loose group (when loose .md files
// are open).
func (a *AppState) vaultGroups(parent string) []shell.GroupItem {
	if a.vault == nil {
		return nil
	}
	if parent == "" {
		var out []shell.GroupItem
		for _, v := range a.vault.mgr.Vaults() {
			count, words, hasSub := a.vault.index.VaultStats(v.Root)
			out = append(out, shell.GroupItem{
				ID:        vaultGroupID(v.Root),
				Name:      v.Name,
				Count:     count,
				Words:     words,
				HasGroups: hasSub,
				VaultRoot: v.Root,
				VaultName: v.Name,
				Pinned:    a.vault.mgr.IsVaultPinned(v.Root),
			})
		}
		if loose := a.vault.mgr.LooseFiles(); len(loose) > 0 {
			out = append(out, shell.GroupItem{
				ID:    looseGroupID,
				Name:  locales.VaultLooseGroup(),
				Count: len(loose),
				Loose: true,
			})
		}
		return out
	}
	if root, ok := strings.CutPrefix(parent, vaultGroupPrefix); ok {
		return a.vaultChildSubfolders(root, "")
	}
	if root, folder, ok := parseVaultFolderID(parent); ok {
		return a.vaultChildSubfolders(root, folder)
	}
	return nil
}

func (a *AppState) vaultGroup(id string) (shell.GroupItem, bool) {
	if a.vault == nil {
		return shell.GroupItem{}, false
	}
	if id == looseGroupID {
		loose := a.vault.mgr.LooseFiles()
		if len(loose) == 0 {
			return shell.GroupItem{}, false
		}
		return shell.GroupItem{ID: looseGroupID, Name: locales.VaultLooseGroup(), Count: len(loose), Loose: true}, true
	}
	if root, ok := strings.CutPrefix(id, vaultGroupPrefix); ok {
		for _, g := range a.vaultGroups("") {
			if g.ID == vaultGroupID(root) {
				return g, true
			}
		}
		return shell.GroupItem{}, false
	}
	if root, folder, ok := parseVaultFolderID(id); ok {
		parentID := vaultGroupID(root)
		if slash := strings.LastIndexByte(folder, '/'); slash > 0 {
			parentID = vaultFolderID(root, folder[:slash])
		}
		for _, g := range a.vaultGroups(parentID) {
			if g.ID == vaultFolderID(root, folder) {
				return g, true
			}
		}
		absDir := filepath.Join(root, filepath.FromSlash(folder))
		if info, err := os.Stat(absDir); err == nil && info.IsDir() {
			name := folder
			if slash := strings.LastIndexByte(folder, '/'); slash >= 0 {
				name = folder[slash+1:]
			}
			return shell.GroupItem{
				ID:        vaultFolderID(root, folder),
				Name:      name,
				RelPath:   folder,
				VaultRoot: root,
				VaultName: a.vaultNameForRoot(root),
				Pinned:    a.vault.mgr.IsFolderPinned(absDir),
			}, true
		}
	}
	return shell.GroupItem{}, false
}

func (a *AppState) vaultNoteToSheetItem(n vault.NoteMeta, loose bool) shell.SheetItem {
	title := n.Title
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(n.Path), filepath.Ext(n.Path))
	}
	pinned := false
	if a.vault != nil && a.vault.mgr != nil {
		pinned = a.vault.mgr.IsNotePinned(n.Path)
	}
	return shell.SheetItem{
		ID:             a.diskSheetID(n.Path),
		Title:          title,
		Excerpt:        n.Excerpt,
		Created:        n.Mtime,
		Updated:        n.Mtime,
		Words:          n.WordCount,
		Tags:           n.Tags,
		Pinned:         pinned,
		Disambiguation: n.DisambiguationLabel(),
		Breadcrumb:     n.Breadcrumb,
		Loose:          loose,
		DiskPath:       n.Path,
	}
}

func (a *AppState) vaultSheetsForGroup(groupID string) ([]shell.SheetItem, bool) {
	if a.vault == nil {
		return nil, false
	}
	if groupID == looseGroupID {
		loose := a.vault.mgr.LooseFiles()
		items := make([]shell.SheetItem, 0, len(loose))
		for _, lf := range loose {
			if meta, ok := a.vault.index.Note(lf.Path); ok {
				items = append(items, a.vaultNoteToSheetItem(meta, true))
			} else {
				items = append(items, shell.SheetItem{
					ID:       a.diskSheetID(lf.Path),
					Title:    lf.Name,
					Created:  lf.OpenedAt,
					Updated:  lf.OpenedAt,
					Pinned:   a.vault.mgr.IsNotePinned(lf.Path),
					Loose:    true,
					DiskPath: lf.Path,
				})
			}
		}
		return items, true
	}
	if root, ok := strings.CutPrefix(groupID, vaultGroupPrefix); ok {
		notes := a.vault.index.DirectNotes(root, "")
		items := make([]shell.SheetItem, 0, len(notes))
		for _, n := range notes {
			items = append(items, a.vaultNoteToSheetItem(n, false))
		}
		return items, true
	}
	if root, folder, ok := parseVaultFolderID(groupID); ok {
		notes := a.vault.index.DirectNotes(root, folder)
		items := make([]shell.SheetItem, 0, len(notes))
		for _, n := range notes {
			items = append(items, a.vaultNoteToSheetItem(n, false))
		}
		return items, true
	}
	return nil, false
}

func (a *AppState) vaultSheetGroup(id string) (string, bool) {
	path, ok := a.diskPathForSheetID(id)
	if !ok || a.vault == nil {
		return "", false
	}
	if v, inVault := a.vault.mgr.VaultForPath(path); inVault {
		if meta, ok := a.vault.index.Note(path); ok {
			if dir := noteRelDir(meta.RelPath); dir != "" {
				return vaultFolderID(v.Root, dir), true
			}
		}
		return vaultGroupID(v.Root), true
	}
	return looseGroupID, true
}

// resolveVaultScope matches an $in: condition value against mounted vault names
// and nested vault subfolders (e.g. "MyVault", "Work/2026", "MyVault/Work/2026",
// or "docs").
func (a *AppState) resolveVaultScope(val string) (vaultRoot, folderRel string, matched bool) {
	if a.vault == nil || val == "" {
		return "", "", false
	}
	vClean := strings.Trim(filepath.ToSlash(strings.TrimSpace(val)), "/")
	if vClean == "" {
		return "", "", false
	}
	vaults := a.vault.mgr.Vaults()
	// 1. Exact mounted vault name.
	for _, v := range vaults {
		if strings.EqualFold(v.Name, vClean) {
			return v.Root, "", true
		}
	}
	// 2. Vault-prefixed subfolder path (e.g. "MyVault/Work/2026").
	if first, rest, split := strings.Cut(vClean, "/"); split && rest != "" {
		for _, v := range vaults {
			if strings.EqualFold(v.Name, first) {
				if hits := a.vault.index.SearchFoldersInVault(rest, v.Root, 512); len(hits) > 0 {
					for _, h := range hits {
						if strings.EqualFold(h.RelPath, rest) {
							return h.VaultRoot, h.RelPath, true
						}
					}
				}
				// Check if directory exists directly inside this vault.
				abs := filepath.Join(v.Root, filepath.FromSlash(rest))
				if info, err := os.Stat(abs); err == nil && info.IsDir() {
					return v.Root, rest, true
				}
			}
		}
	}
	// 3. Exact relative subfolder path or folder name across mounted vaults.
	if a.vault.index != nil {
		hits := a.vault.index.SearchFolders(vClean, 512)
		for _, h := range hits {
			if strings.EqualFold(h.RelPath, vClean) {
				return h.VaultRoot, h.RelPath, true
			}
		}
		for _, h := range hits {
			if strings.EqualFold(h.Name, vClean) {
				return h.VaultRoot, h.RelPath, true
			}
		}
	}
	return "", "", false
}

func noteInFolderScope(relPath, folderRel string) bool {
	if folderRel == "" {
		return true
	}
	dir := noteRelDir(relPath)
	return strings.EqualFold(dir, folderRel) || strings.HasPrefix(strings.ToLower(dir), strings.ToLower(folderRel)+"/")
}

type vaultQueryPlan struct {
	parsed          query.Query
	vaultQ          query.Query
	terms           []string
	needle          string
	hasTerm         bool
	vaultScope      string
	folderScope     string
	looseOnly       bool
	inNonVaultGroup bool
	skipVault       bool
	requireOpen     bool
	requireClosed   bool
}

func (a *AppState) planVaultQuery(rawQuery string) vaultQueryPlan {
	q := query.Parse(rawQuery)
	p := vaultQueryPlan{parsed: q}
	if q.Root == nil {
		p.skipVault = true
		return p
	}
	if q.Scope&query.InSettings != 0 {
		p.skipVault = true
		return p
	}
	issued := q.Issued()
	query.Walk(q.Root, func(n query.Node) {
		if t, ok := n.(*query.Term); ok && !issued[t.Span] && strings.TrimSpace(t.Text) != "" {
			p.terms = append(p.terms, t.Text)
		}
	})
	p.needle = strings.TrimSpace(strings.Join(p.terms, " "))
	p.hasTerm = p.needle != ""

	for _, cond := range query.Conditions(q) {
		switch cond.Key.Name {
		case "trash":
			if !cond.Not {
				p.skipVault = true
				return p
			}
		case "settings":
			p.skipVault = true
			return p
		case "inbox":
			if !cond.Not {
				p.skipVault = true
				return p
			}
		case "open":
			if cond.Not {
				p.requireClosed = true
			} else {
				p.requireOpen = true
			}
		case "in":
			if !cond.Not {
				if vr, fr, ok := a.resolveVaultScope(cond.Value); ok {
					p.vaultScope, p.folderScope = vr, fr
				} else if strings.EqualFold(cond.Value, locales.VaultLooseGroup()) || strings.EqualFold(cond.Value, "loose") {
					p.looseOnly = true
				} else {
					p.inNonVaultGroup = true
				}
			}
		}
	}
	p.vaultQ = a.rewriteVaultQuery(q)
	return p
}

func (a *AppState) rewriteVaultQuery(q query.Query) query.Query {
	out := q
	out.Root = a.rewriteVaultQueryNode(q.Root)
	return out
}

func (a *AppState) rewriteVaultQueryNode(n query.Node) query.Node {
	switch n := n.(type) {
	case nil:
		return nil
	case *query.Group:
		cp := *n
		cp.Part = a.rewriteVaultQueryNode(n.Part)
		return &cp
	case *query.All:
		cp := *n
		cp.Parts = make([]query.Node, len(n.Parts))
		for i, part := range n.Parts {
			cp.Parts[i] = a.rewriteVaultQueryNode(part)
		}
		return &cp
	case *query.Any:
		cp := *n
		cp.Parts = make([]query.Node, len(n.Parts))
		for i, part := range n.Parts {
			cp.Parts[i] = a.rewriteVaultQueryNode(part)
		}
		return &cp
	case *query.Not:
		cp := *n
		cp.Part = a.rewriteVaultQueryNode(n.Part)
		return &cp
	case *query.Filter:
		if n.Key != nil && n.Key.Name == "in" {
			if vr, fr, ok := a.resolveVaultScope(n.Value); ok {
				cp := *n
				if fr != "" {
					cp.Value = fr
				} else {
					cp.Value = filepath.Base(vr)
				}
				return &cp
			}
			if strings.EqualFold(n.Value, locales.VaultLooseGroup()) || strings.EqualFold(n.Value, "loose") {
				cp := *n
				cp.Value = "loose"
				return &cp
			}
		}
		return n
	default:
		return n
	}
}

func (a *AppState) openDiskCanonicalPaths() map[string]bool {
	if a == nil || a.Workspace == nil {
		return nil
	}
	out := map[string]bool{}
	for _, pid := range a.Workspace.Opened() {
		if s, ok := a.sessions[pid]; ok && a.isDiskSession(s) && s.diskPath != "" {
			out[canonicalDiskKey(s.diskPath)] = true
		}
	}
	return out
}

func (a *AppState) looseDiskCanonicalPaths() map[string]bool {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return nil
	}
	loose := a.vault.mgr.LooseFiles()
	out := make(map[string]bool, len(loose))
	for _, lf := range loose {
		if lf.Path != "" {
			out[lf.Path] = true
		}
	}
	return out
}

func (a *AppState) evalVaultHits(plan vaultQueryPlan, limit int, pathsOnly bool) []vault.SearchHit {
	if a == nil || a.vault == nil || a.vault.index == nil || plan.skipVault || plan.inNonVaultGroup {
		return nil
	}
	fetchLimit := limit
	if plan.folderScope != "" || plan.looseOnly || plan.requireOpen || plan.requireClosed {
		totalNotes, _, _ := a.vault.index.VaultStats(plan.vaultScope)
		if fetchLimit > 0 {
			fetchLimit = max(totalNotes+64, 4096)
		}
	}
	opts := vault.EvalQueryOpts{
		VaultScope: plan.vaultScope,
		OpenPaths:  a.openDiskCanonicalPaths(),
		LoosePaths: a.looseDiskCanonicalPaths(),
		PathsOnly:  pathsOnly,
	}
	hits := a.vault.index.EvalQueryWithOpts(plan.vaultQ, opts, fetchLimit)
	if len(hits) == 0 {
		return nil
	}
	out := make([]vault.SearchHit, 0, len(hits))
	for _, h := range hits {
		if plan.looseOnly && h.VaultRoot != "" {
			continue
		}
		if plan.folderScope != "" && !noteInFolderScope(h.RelPath, plan.folderScope) {
			continue
		}
		out = append(out, h)
	}
	return out
}

func parsedSortOrder(q query.Query) (field string, reverse bool) {
	for _, c := range query.Conditions(q) {
		if c.Key != nil && c.Key.Name == "sort" && strings.TrimSpace(c.Value) != "" {
			val := strings.ToLower(strings.TrimSpace(c.Value))
			if strings.HasPrefix(val, "-") {
				return val[1:], true
			}
			return val, false
		}
	}
	return "", false
}

// mergeVaultSearch evaluates the full parsed query AST against VaultIndex
// (supporting #tag, #parent/child, AND/OR/NOT, $tag:none/any/=exact, $in:,
// $open, and free-text terms), interleaves vault hits cleanly with SQLite sheet
// hits, and populates Found.Groups when plain text search terms are present.
func (a *AppState) mergeVaultSearch(rawQuery string, base shell.Found) shell.Found {
	return a.mergeVaultSearchWithLimit(rawQuery, base, 200)
}

func (a *AppState) mergeVaultSearchWithLimit(rawQuery string, base shell.Found, maxVaultSheetHits int) shell.Found {
	plan := a.planVaultQuery(rawQuery)
	if plan.skipVault {
		return base
	}
	if plan.needle != "" {
		base.Groups = a.searchFoundGroups(plan.needle, plan.vaultScope, plan.folderScope, plan.looseOnly, plan.inNonVaultGroup)
	}
	if a.vault == nil || a.vault.index == nil || plan.inNonVaultGroup {
		return base
	}

	hits := a.evalVaultHits(plan, maxVaultSheetHits, false)
	if len(hits) == 0 {
		return base
	}

	hadSQLite := len(base.Sheets) > 0
	seenID := make(map[string]bool, len(base.Sheets))
	seenPath := make(map[string]bool, len(base.Sheets))
	for _, s := range base.Sheets {
		seenID[s.ID] = true
		if s.DiskPath != "" {
			seenPath[canonicalDiskKey(s.DiskPath)] = true
		}
	}

	var matcher *query.Matcher
	if plan.hasTerm {
		matcher = query.NewMatcher(plan.parsed, base.Close)
	}

	added := 0
	for _, h := range hits {
		id := a.diskSheetID(h.Path)
		ck := canonicalDiskKey(h.Path)
		if seenID[id] || (ck != "" && seenPath[ck]) {
			continue
		}
		seenID[id] = true
		if ck != "" {
			seenPath[ck] = true
		}
		base.Total++
		if maxVaultSheetHits > 0 && added >= maxVaultSheetHits {
			continue
		}
		loose := h.VaultRoot == ""
		item := shell.SheetItem{
			ID:             id,
			Title:          h.Title,
			Excerpt:        h.Snippet,
			Disambiguation: formatDisambig(h.Disambiguation),
			Loose:          loose,
			DiskPath:       h.Path,
		}
		if meta, ok := a.vault.index.Note(h.Path); ok {
			item = a.vaultNoteToSheetItem(meta, loose)
		}
		fs := shell.FoundSheet{
			SheetItem: item,
			Score:     h.Score,
			Line:      h.Snippet,
		}
		if matcher != nil && !matcher.Empty() {
			fs.TitleMatches = matcher.Find(fs.Title)
			if fs.Line != "" {
				fs.LineMatches = matcher.Find(fs.Line)
			}
		}
		base.Sheets = append(base.Sheets, fs)
		added++
	}

	sortField, sortRev := parsedSortOrder(plan.parsed)
	if added > 0 && (hadSQLite || sortField != "") {
		slices.SortStableFunc(base.Sheets, func(x, y shell.FoundSheet) int {
			var cmp int
			switch sortField {
			case "title":
				cmp = strings.Compare(strings.ToLower(x.Title), strings.ToLower(y.Title))
				if sortRev {
					cmp = -cmp
				}
			case "updated":
				if !x.Updated.Equal(y.Updated) {
					if x.Updated.After(y.Updated) {
						cmp = -1
					} else {
						cmp = 1
					}
					if sortRev {
						cmp = -cmp
					}
				}
			case "created":
				if !x.Created.Equal(y.Created) {
					if x.Created.After(y.Created) {
						cmp = -1
					} else {
						cmp = 1
					}
					if sortRev {
						cmp = -cmp
					}
				}
			case "words":
				if x.Words != y.Words {
					if x.Words > y.Words {
						cmp = -1
					} else {
						cmp = 1
					}
					if sortRev {
						cmp = -cmp
					}
				}
			default:
				if plan.hasTerm && x.Score != y.Score {
					if x.Score > y.Score {
						return -1
					}
					return 1
				}
				if !x.Updated.Equal(y.Updated) {
					if x.Updated.After(y.Updated) {
						return -1
					}
					return 1
				}
			}
			if cmp != 0 {
				return cmp
			}
			return strings.Compare(x.Title, y.Title)
		})
	}
	return base
}

func (a *AppState) searchFoundGroups(needle, vaultScope, folderScope string, looseOnly, inNonVaultGroup bool) []shell.FoundGroup {
	qLower := strings.ToLower(strings.TrimSpace(needle))
	if qLower == "" || looseOnly {
		return nil
	}
	var out []shell.FoundGroup
	seen := map[string]bool{}

	scoreName := func(name, fullPath string) (float64, bool) {
		nl := strings.ToLower(name)
		pl := strings.ToLower(fullPath)
		switch {
		case nl == qLower:
			return 1000, true
		case strings.HasPrefix(nl, qLower):
			return float64(850 - min(len(nl)-len(qLower), 100)), true
		case strings.Contains(nl, qLower):
			return float64(600 - min(strings.Index(nl, qLower)+len(nl), 100)), true
		case pl == qLower:
			return 950, true
		case strings.HasPrefix(pl, qLower):
			return float64(720 - min(len(pl)-len(qLower), 100)), true
		case strings.Contains(pl, qLower):
			return float64(420 - min(strings.Index(pl, qLower)+len(pl), 100)), true
		default:
			return 0, false
		}
	}

	// 1. Mounted Vaults and nested vault subfolders.
	if a.vault != nil && !inNonVaultGroup {
		vaultNames := map[string]string{}
		for _, v := range a.vault.mgr.Vaults() {
			vaultNames[v.Root] = v.Name
			if vaultScope != "" && v.Root != vaultScope {
				continue
			}
			if folderScope == "" {
				if sc, ok := scoreName(v.Name, v.Name); ok {
					gid := vaultGroupID(v.Root)
					if !seen[gid] {
						seen[gid] = true
						count, words, hasSub := a.vault.index.VaultStats(v.Root)
						out = append(out, shell.FoundGroup{
							Group: shell.GroupItem{
								ID:        gid,
								Name:      v.Name,
								Count:     count,
								Words:     words,
								HasGroups: hasSub,
								VaultRoot: v.Root,
								VaultName: v.Name,
								Pinned:    a.vault.mgr.IsVaultPinned(v.Root),
							},
							Score: sc,
						})
					}
				}
			}
		}
		if a.vault.index != nil {
			const maxFoundGroups = 24
			folderLimit := maxFoundGroups
			if folderScope != "" || vaultScope != "" {
				totalNotes, _, _ := a.vault.index.VaultStats(vaultScope)
				folderLimit = max(totalNotes+64, 512)
			}
			hits := a.vault.index.SearchFoldersInVault(needle, vaultScope, folderLimit)
			for _, hit := range hits {
				if folderScope != "" && !strings.HasPrefix(strings.ToLower(hit.RelPath), strings.ToLower(folderScope)+"/") {
					continue
				}
				gid := vaultGroupID(hit.VaultRoot)
				pinned := a.vault.mgr.IsVaultPinned(hit.VaultRoot)
				if hit.RelPath != "" {
					gid = vaultFolderID(hit.VaultRoot, hit.RelPath)
					pinned = a.vault.mgr.IsFolderPinned(hit.AbsPath)
				}
				if seen[gid] {
					continue
				}
				seen[gid] = true
				vName := vaultNames[hit.VaultRoot]
				if vName == "" {
					vName = hit.VaultName
				}
				var pathSegs []string
				if vName != "" {
					pathSegs = append(pathSegs, vName)
				}
				if hit.RelPath != "" {
					segs := strings.Split(hit.RelPath, "/")
					if len(segs) > 1 {
						pathSegs = append(pathSegs, segs[:len(segs)-1]...)
					}
				}
				out = append(out, shell.FoundGroup{
					Group: shell.GroupItem{
						ID:        gid,
						Name:      hit.Name,
						RelPath:   hit.RelPath,
						Count:     int(hit.NoteCount),
						HasGroups: hit.SubfolderCount > 0,
						VaultRoot: hit.VaultRoot,
						VaultName: vName,
						Pinned:    pinned,
					},
					Path:  pathSegs,
					Score: hit.Score,
				})
			}
		}
	}

	// 2. Internal SQLite notebook groups (non-trashed, non-smart).
	if vaultScope == "" && a.library != nil {
		var walk func(parent library.GroupID, path []string)
		walk = func(parent library.GroupID, path []string) {
			for _, g := range a.library.Groups(parent) {
				if g.Smart() || a.library.GroupInTrash(g.ID) {
					continue
				}
				full := strings.Join(append(slices.Clone(path), g.Name), "/")
				if sc, ok := scoreName(g.Name, full); ok {
					gid := groupName(g.ID)
					if !seen[gid] {
						seen[gid] = true
						out = append(out, shell.FoundGroup{
							Group: a.groupItem(g),
							Path:  slices.Clone(path),
							Score: sc,
						})
					}
				}
				walk(g.ID, append(slices.Clone(path), g.Name))
			}
		}
		walk(0, nil)
	}

	slices.SortStableFunc(out, func(x, y shell.FoundGroup) int {
		if x.Score != y.Score {
			if x.Score > y.Score {
				return -1
			}
			return 1
		}
		if x.Group.Count != y.Group.Count {
			if x.Group.Count > y.Group.Count {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(x.Group.Name), strings.ToLower(y.Group.Name))
	})
	if len(out) > 24 {
		out = out[:24]
	}
	return out
}

func formatDisambig(s string) string {
	if s == "" {
		return ""
	}
	return "· " + s
}

func (a *AppState) vaultSheetInfo(id string) (shell.SheetInfo, bool) {
	path, ok := a.diskPathForSheetID(id)
	if !ok || a.vault == nil {
		return shell.SheetInfo{}, false
	}
	meta, hasMeta := a.vault.index.Note(path)
	loose := true
	vaultName := locales.VaultLooseGroup()
	if v, inVault := a.vault.mgr.VaultForPath(path); inVault {
		loose = false
		vaultName = v.Name
	}
	var item shell.SheetItem
	if hasMeta {
		item = a.vaultNoteToSheetItem(meta, loose)
	} else {
		item = shell.SheetItem{
			ID:       a.diskSheetID(path),
			Title:    strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
			Loose:    loose,
			DiskPath: path,
		}
	}
	place := vaultName
	if hasMeta && meta.Breadcrumb != "" {
		place = vaultName + " / " + meta.Breadcrumb
	}
	backlinks := a.vault.index.Backlinks(path)
	local := a.convertGraph(a.vault.index.LocalGraph(path, 1), path)
	info := shell.SheetInfo{
		SheetItem:     item,
		Place:         place,
		VaultName:     vaultName,
		PropertyCount: len(meta.Properties),
		BacklinkCount: len(backlinks),
		LocalGraph:    local,
	}
	if sess, ok := a.sessionOf(id); ok {
		info.Viewed = sess.viewed
		if snap := sess.text(); snap != nil {
			counts := statistics.CountsOf(snap.Root())
			info.Words, info.Characters, info.CJK = counts.Words, counts.Characters, counts.CJK
		}
	} else if raw, rerr := os.ReadFile(path); rerr == nil {
		// Pure-Go line/word/CJK stats on closed disk notes.
		stats := countTextLinesAndCJK(string(raw))
		info.Words = int(stats.WordCount)
		info.Characters = utf8.RuneCount(raw)
		info.CJK = int(stats.CJKCount)
	}
	return info, true
}

func (a *AppState) diskBannerFor(sheetID string) shell.DiskBanner {
	sess, ok := a.sessionOf(sheetID)
	if !ok || !a.isDiskSession(sess) {
		return shell.DiskBanner{}
	}
	return shell.DiskBanner{
		Conflict:       sess.diskConflict,
		Missing:        sess.diskMissing,
		DraftRecovered: sess.draftPending,
		DraftSavedAt:   sess.draftSavedAt,
		SaveFailed:     sess.diskSaveErr != nil,
		SavedAt:        sess.explicitSavedAt,
		OnReload: func() {
			if err := a.ReloadDiskSession(sess); err != nil {
				a.fail(locales.CouldntReloadFile(), err)
			}
		},
		OnKeepMine: func() {
			if err := a.KeepDiskSession(sess); err != nil {
				a.fail(locales.CouldntSaveFile(), err)
			}
		},
		OnKeepDraft: func() {
			if err := a.KeepRecoveredDraft(sess); err != nil {
				a.fail(locales.CouldntReloadFile(), err)
			}
		},
		OnDiscardDraft: func() {
			if err := a.DiscardRecoveredDraft(sess); err != nil {
				a.fail(locales.CouldntSaveFile(), err)
			}
		},
	}
}

func (a *AppState) backlinksDataFor(sheetID string) shell.BacklinksData {
	return a.backlinksDataForLazy(sheetID, true)
}

func (a *AppState) backlinksDataForLazy(sheetID string, includeUnlinked bool) shell.BacklinksData {
	path, ok := a.diskPathForSheetID(sheetID)
	if !ok || a.vault == nil {
		return shell.BacklinksData{}
	}
	rev := a.vaultRev()
	if !includeUnlinked && a.backlinksCache != nil && a.backlinksCacheRev == rev {
		if cached, hit := a.backlinksCache[sheetID]; hit {
			return cached
		}
	}
	incoming := a.vault.index.Backlinks(path)
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if meta, ok := a.vault.index.Note(path); ok && meta.Title != "" {
		title = meta.Title
	}
	loadUnlinked := func() []shell.UnlinkedMentionItem {
		if a.vault == nil || a.vault.index == nil {
			return nil
		}
		raw := a.vault.index.UnlinkedMentions(path)
		if len(raw) == 0 {
			return nil
		}
		items := make([]shell.UnlinkedMentionItem, 0, len(raw))
		for _, u := range raw {
			items = append(items, shell.UnlinkedMentionItem{
				SourcePath:  u.SourcePath,
				SourceTitle: u.SourceTitle,
				SourceRel:   u.SourceRel,
				MatchedTerm: u.MatchedTerm,
				Line:        u.Line,
				ByteOffset:  u.ByteOffset,
				Context:     u.Context,
			})
		}
		return items
	}

	out := shell.BacklinksData{
		TargetPath:  path,
		TargetTitle: title,
		Rev:         rev,
		OnOpen: func(srcPath string, alongside bool) {
			_, _ = a.OpenDiskFile(srcPath, alongside)
		},
		OnLink: func(m shell.UnlinkedMentionItem) {
			a.linkUnlinkedMention(m, title)
		},
	}
	for _, b := range incoming {
		out.Incoming = append(out.Incoming, shell.BacklinkItem{
			SourcePath:  b.SourcePath,
			SourceTitle: b.SourceTitle,
			SourceRel:   b.SourceRel,
			Line:        b.Line,
			Context:     b.Context,
			Alias:       b.Alias,
			Heading:     b.Heading,
		})
	}
	if includeUnlinked {
		out.Unlinked = loadUnlinked()
		if len(out.Incoming) == 0 && len(out.Unlinked) == 0 {
			return shell.BacklinksData{}
		}
	} else {
		out.LoadUnlinked = loadUnlinked
		if a.backlinksCache == nil || a.backlinksCacheRev != rev || len(a.backlinksCache) >= 64 {
			a.backlinksCache = map[string]shell.BacklinksData{}
			a.backlinksCacheRev = rev
		}
		a.backlinksCache[sheetID] = out
	}
	return out
}

// linkUnlinkedMention converts one unlinked mention in source file into [[Target]].
// If the target note is open in a live session, edits are applied directly to the
// open buffer/engine (preserving unsaved edits and undo history) rather than
// overwriting from disk. Closed notes are updated atomically via SaveBytesChecked
// using UTF-8-safe rune matching that skips frontmatter, fenced code, and inline code.
func (a *AppState) linkUnlinkedMention(m shell.UnlinkedMentionItem, targetTitle string) {
	if m.SourcePath == "" || m.MatchedTerm == "" {
		return
	}
	if sess := a.diskSessionForPath(m.SourcePath); sess != nil && (sess.engine != nil || sess.sourceDirty) {
		if sess.sourceDirty {
			updated, ok := replaceUnlinkedMentionInMarkdown(sess.sourceRaw, m.MatchedTerm, targetTitle, m.Context, m.Line)
			if !ok {
				return
			}
			_ = a.syncSourceToEngine(sess, updated)
			a.bumpVaultState()
			return
		}
		if a.linkMentionInOpenEngine(sess, m, targetTitle) {
			sess.diskDirty = true
			a.markSessionDirty(sess)
			if a.vault != nil {
				a.vault.mgr.SetDirty(sess.diskPath, true)
			}
			if !sess.diskConflict {
				a.scheduleDiskAutosave()
			}
			a.bumpVaultState()
			return
		}
	}

	info, err := os.Stat(m.SourcePath)
	if err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	raw, err := os.ReadFile(m.SourcePath)
	if err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	updated, ok := replaceUnlinkedMentionInMarkdown(string(raw), m.MatchedTerm, targetTitle, m.Context, m.Line)
	if !ok {
		return
	}
	if a.vault == nil {
		return
	}
	expectedHash := sha256.Sum256(raw)
	if _, err := a.vault.mgr.SaveBytesChecked(m.SourcePath, []byte(updated), vault.SaveOptions{
		ExpectedHash:    expectedHash,
		HasExpectedHash: true,
		ExpectedModTime: info.ModTime(),
	}); err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	_ = a.vault.index.IndexFile(m.SourcePath)
	a.bumpVaultState()
}

func (a *AppState) linkMentionInOpenEngine(sess *sheetSession, m shell.UnlinkedMentionItem, targetTitle string) bool {
	if sess == nil || sess.engine == nil {
		return false
	}
	snap := sess.engine.Snapshot()
	if snap == nil || snap.Root() == nil {
		return false
	}
	type candidate struct {
		ref      doc.SlotRef
		start    int
		end      int
		matched  string
		marks    *doc.MarkSet
		exactCtx bool
	}
	wantCtx := strings.TrimSpace(m.Context)
	var best *candidate

	var walk func(n *doc.Node)
	walk = func(n *doc.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case profile.Code, profile.KindFrontmatter, profile.KindRawBlock, profile.Math:
			return
		}
		for sIdx, slot := range n.Slots() {
			if !slot.IsInline() {
				for _, child := range slot.Children() {
					walk(child)
					if best != nil && best.exactCtx {
						return
					}
				}
				continue
			}
			slotText := strings.TrimSpace(n.Text())
			exactCtx := wantCtx != "" && strings.Contains(wantCtx, slotText) && slotText != "" || slotText == wantCtx
			items := slot.Content().Slice(0, slot.Len())
			offset := 0
			for _, it := range items {
				if it.Node != nil {
					offset += it.Len()
					continue
				}
				if it.Marks != nil && (it.Marks.Has(profile.MarkWikilink) || it.Marks.Has(profile.MarkLink) || it.Marks.Has(profile.CodeMark)) {
					offset += len(it.Text)
					continue
				}
				if s, e, ok := findTermInProseLine(it.Text, m.MatchedTerm); ok {
					cand := &candidate{
						ref:      doc.SlotRef{Node: n.ID(), Slot: sIdx},
						start:    offset + s,
						end:      offset + e,
						matched:  it.Text[s:e],
						marks:    it.Marks,
						exactCtx: exactCtx,
					}
					if best == nil || (cand.exactCtx && !best.exactCtx) {
						best = cand
					}
					if best.exactCtx {
						return
					}
				}
				offset += len(it.Text)
			}
		}
	}
	walk(snap.Root())
	if best == nil {
		return false
	}

	a.nextView++
	viewID := a.nextView
	sess.engine.OpenView(viewID)
	defer sess.engine.CloseView(viewID)

	now := time.Now()
	if _, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(best.ref, best.start))},
		At:     now,
	}); err != nil {
		return false
	}
	if _, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(best.ref, best.end)), Extend: true},
		At:     now,
	}); err != nil {
		return false
	}
	alias := ""
	if !strings.EqualFold(best.matched, targetTitle) {
		alias = best.matched
	}
	baseMarks := best.marks
	if baseMarks == nil {
		baseMarks = snap.Marks().Empty()
	}
	newMarks := baseMarks.With(profile.WikilinkMark(targetTitle, alias))
	slice := vocab.Slice{Inline: []doc.Item{doc.TextItem(best.matched, newMarks)}}
	pub, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Paste{Slice: slice, Text: best.matched},
		At:     now,
	})
	return err == nil && pub != nil && pub.Changed
}

func replaceUnlinkedMentionInMarkdown(raw, matchedTerm, targetTitle, contextHint string, lineHint int) (string, bool) {
	lines := strings.Split(raw, "\n")
	startLine := 0
	// Skip leading YAML frontmatter block if present.
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "---" || t == "..." {
				startLine = i + 1
				break
			}
		}
	}

	type hit struct {
		lineIdx  int
		start    int
		end      int
		exactCtx bool
		dist     int
	}
	wantCtx := strings.TrimSpace(contextHint)
	var best *hit

	var fenceChar byte
	fenceLen := 0
	for i := startLine; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " ")
		if fenceChar != 0 {
			if len(line)-len(trimmed) <= 3 &&
				strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceLen)) &&
				strings.TrimSpace(strings.TrimLeft(trimmed, string(fenceChar))) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if len(line)-len(trimmed) <= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			c := 0
			for c < len(trimmed) && trimmed[c] == ch {
				c++
			}
			fenceChar, fenceLen = ch, c
			continue
		}
		s, e, ok := findTermInProseLine(line, matchedTerm)
		if !ok {
			continue
		}
		exactCtx := wantCtx != "" && strings.TrimSpace(line) == wantCtx
		dist := 1 << 30
		if lineHint > 0 {
			dist = (i + 1) - lineHint
			if dist < 0 {
				dist = -dist
			}
		}
		cand := &hit{lineIdx: i, start: s, end: e, exactCtx: exactCtx, dist: dist}
		if best == nil ||
			(cand.exactCtx && !best.exactCtx) ||
			(cand.exactCtx == best.exactCtx && cand.dist < best.dist) {
			best = cand
		}
	}
	if best == nil {
		return "", false
	}

	line := lines[best.lineIdx]
	matched := line[best.start:best.end]
	replacement := "[[" + targetTitle + "]]"
	if !strings.EqualFold(matched, targetTitle) {
		replacement = "[[" + targetTitle + "|" + matched + "]]"
	}
	lines[best.lineIdx] = line[:best.start] + replacement + line[best.end:]
	return strings.Join(lines, "\n"), true
}

// findTermInProseLine locates term inside line using UTF-8-safe rune matching
// (never slicing line with strings.ToLower byte offsets), skipping inline code
// spans (`...`), wikilinks ([[...]]), and Markdown links ([...](...)).
func findTermInProseLine(line, term string) (int, int, bool) {
	termRunes := []rune(term)
	if len(termRunes) == 0 || line == "" {
		return 0, 0, false
	}
	masked := proseMaskBytes(line)
	type runePos struct {
		r      rune
		start  int
		end    int
		masked bool
	}
	runes := make([]runePos, 0, utf8.RuneCountInString(line))
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		isMasked := false
		for b := i; b < i+size && b < len(masked); b++ {
			if masked[b] {
				isMasked = true
				break
			}
		}
		runes = append(runes, runePos{r: r, start: i, end: i + size, masked: isMasked})
		i += size
	}
	n := len(termRunes)
	if len(runes) < n {
		return 0, 0, false
	}
	needLeftBound := isASCIIWordRune(termRunes[0])
	needRightBound := isASCIIWordRune(termRunes[n-1])

	for i := 0; i <= len(runes)-n; i++ {
		blocked := false
		for j := 0; j < n; j++ {
			if runes[i+j].masked {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		startByte := runes[i].start
		endByte := runes[i+n-1].end
		if !strings.EqualFold(line[startByte:endByte], term) {
			continue
		}
		if needLeftBound && i > 0 && isMentionWordRune(runes[i-1].r) {
			continue
		}
		if needRightBound && i+n < len(runes) && isMentionWordRune(runes[i+n].r) {
			continue
		}
		return startByte, endByte, true
	}
	return 0, 0, false
}

func proseMaskBytes(line string) []bool {
	masked := make([]bool, len(line))
	// Mask inline code spans (`...`, ``...``, etc.).
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		ticks := 0
		for i+ticks < len(line) && line[i+ticks] == '`' {
			ticks++
		}
		closeIdx := -1
		for j := i + ticks; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			c := 0
			for j+c < len(line) && line[j+c] == '`' {
				c++
			}
			if c == ticks {
				closeIdx = j + c
				break
			}
			j += c
		}
		if closeIdx > 0 {
			for k := i; k < closeIdx; k++ {
				masked[k] = true
			}
			i = closeIdx
		} else {
			i += ticks
		}
	}
	// Mask [[wikilinks]] and [links](url).
	for i := 0; i < len(line); i++ {
		if masked[i] {
			continue
		}
		if i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			if end := strings.Index(line[i+2:], "]]"); end >= 0 {
				closeEnd := i + 2 + end + 2
				for k := i; k < closeEnd; k++ {
					masked[k] = true
				}
				i = closeEnd - 1
				continue
			}
		}
		if line[i] == '[' {
			if mid := strings.Index(line[i+1:], "]("); mid >= 0 {
				if end := strings.IndexByte(line[i+1+mid+2:], ')'); end >= 0 {
					closeEnd := i + 1 + mid + 2 + end + 1
					for k := i; k < closeEnd; k++ {
						masked[k] = true
					}
					i = closeEnd - 1
				}
			}
		}
	}
	return masked
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func isMentionWordRune(r rune) bool {
	return isASCIIWordRune(r) || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func formatTagQueryToken(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	neg := false
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		neg = true
		s = strings.TrimSpace(rest)
	}
	if strings.EqualFold(s, "$tag:none") {
		if neg {
			return "-$tag:none", true
		}
		return "$tag:none", true
	}
	if strings.EqualFold(s, "$tag:any") {
		if neg {
			return "-$tag:any", true
		}
		return "$tag:any", true
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(s), "$tag:"); ok && rest != "" {
		origRest := s[len("$tag:"):]
		if strings.HasPrefix(origRest, "=") {
			if k, ok := tags.Canon(origRest[1:]); ok {
				if neg {
					return "-$tag:=" + k, true
				}
				return "$tag:=" + k, true
			}
			return "", false
		}
		s = origRest
	}
	key, ok := tags.Canon(s)
	if !ok {
		return "", false
	}
	// Frontmatter-only tags (all-digit like 2024, hex like ff00aa, leading '-',
	// or reserved literals) must use explicit $tag: syntax so the query parser
	// never treats them as plain text or negation.
	useExplicit := key == "none" || key == "any" || strings.HasPrefix(key, "-")
	if !useExplicit {
		if _, inlineOK := tags.CanonInline(key); !inlineOK {
			useExplicit = true
		}
	}
	if useExplicit {
		if neg {
			return "-$tag:" + key, true
		}
		return "$tag:" + key, true
	}
	if neg {
		return "-#" + key, true
	}
	return "#" + key, true
}

func queryContainsTagToken(curQuery, token string) bool {
	wantConds := query.Conditions(query.Parse(token))
	if len(wantConds) != 1 {
		return false
	}
	want := wantConds[0]
	wantVal := query.Fold(want.Value)
	if k, ok := tags.Canon(want.Value); ok {
		wantVal = k
	}
	for _, c := range query.Conditions(query.Parse(curQuery)) {
		if c.Key == nil || want.Key == nil || c.Key.Name != want.Key.Name || c.Not != want.Not {
			continue
		}
		gotVal := query.Fold(c.Value)
		if k, ok := tags.Canon(c.Value); ok {
			gotVal = k
		}
		if gotVal == wantVal {
			return true
		}
	}
	return false
}

// followTagClick normalizes tag and opens/filters the Field view with that tag
// (replacing the query when addToQuery is false, or appending without
// duplicates when addToQuery is true).
func (a *AppState) followTagClick(tag string, addToQuery bool) {
	if a == nil || a.Shell == nil {
		return
	}
	token, ok := formatTagQueryToken(tag)
	if !ok {
		return
	}
	next := token
	if addToQuery {
		if cur := strings.TrimSpace(a.Shell.FieldQuery()); cur != "" {
			if queryContainsTagToken(cur, token) {
				next = cur
			} else {
				next = query.And(cur, token)
			}
		}
	}
	if a.Shell.GraphShown() {
		a.Shell.CloseGraph()
	}
	if a.Shell.InfoShown() {
		a.Shell.ToggleInfo()
	}
	a.Shell.SetFieldQuery(next)
	a.Shell.ShowField()
	a.ensureMainWindowVisible()
	a.redraw()
}

func (a *AppState) constellationGraphRev() uint64 {
	if a == nil {
		return 0
	}
	rev := a.vaultRev()
	activePath, _ := a.activeDiskPath()
	h := fnv.New64a()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], rev)
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(activePath))
	return h.Sum64()
}

func (a *AppState) constellationGraphDataFor(q shell.GraphQuery) shell.GraphData {
	scope := strings.ToLower(strings.TrimSpace(q.Scope))
	if scope == "" {
		scope = "global"
	}
	if a == nil || a.vault == nil || a.vault.index == nil {
		return shell.GraphData{
			Rev:   a.constellationGraphRev(),
			Scope: scope,
			Depth: q.Depth,
		}
	}
	activePath := strings.TrimSpace(q.ActiveID)
	if activePath != "" {
		if p, ok := a.diskPathForSheetID(activePath); ok {
			activePath = p
		}
	}
	if activePath == "" {
		activePath, _ = a.activeDiskPath()
	}

	var g vault.Graph
	depth := q.Depth
	if scope == "local" {
		if depth < 1 {
			depth = 1
		}
		if activePath != "" {
			g = a.vault.index.LocalGraphWithQuery(activePath, depth, vault.GraphOptions{
				ActivePath:     activePath,
				ShowTags:       q.ShowTags,
				ShowOrphans:    q.ShowOrphans,
				ShowUnresolved: q.ShowUnresolved,
				Query:          q.Filter,
			})
		}
	} else {
		g = a.vault.index.BuildGraphWithOptions(vault.GraphOptions{
			ActivePath:     activePath,
			ShowTags:       q.ShowTags,
			ShowOrphans:    q.ShowOrphans,
			ShowUnresolved: q.ShowUnresolved,
			Query:          q.Filter,
		})
	}
	out := a.convertGraph(g, activePath)
	out.Rev = a.constellationGraphRev()
	out.Scope = scope
	out.Depth = depth
	return out
}

func (a *AppState) constellationGraphData() shell.GraphData {
	return a.constellationGraphDataFor(shell.GraphQuery{
		Scope:          "global",
		ShowTags:       true,
		ShowOrphans:    true,
		ShowUnresolved: true,
	})
}

func (a *AppState) convertGraph(g vault.Graph, activePath string) shell.GraphData {
	out := shell.GraphData{
		ActiveID: activePath,
		Rev:      a.constellationGraphRev(),
		Nodes:    make([]shell.GraphNode, 0, len(g.Nodes)),
		Edges:    make([]shell.GraphEdge, 0, len(g.Edges)),
	}
	for _, n := range g.Nodes {
		kind := shell.GraphNodeNote
		switch n.Kind {
		case "tag":
			kind = shell.GraphNodeTag
		case "unresolved":
			kind = shell.GraphNodeUnresolved
		default:
			if n.Unresolved {
				kind = shell.GraphNodeUnresolved
			}
		}
		folder := n.Folder
		if n.RelPath != "" {
			if dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(n.RelPath))); dir != "." && dir != "" {
				folder = dir
			}
		}
		out.Nodes = append(out.Nodes, shell.GraphNode{
			ID:         n.ID,
			Path:       n.Path,
			Title:      n.Title,
			Folder:     folder,
			RelPath:    n.RelPath,
			VaultRoot:  n.VaultRoot,
			Kind:       kind,
			Tags:       slices.Clone(n.Tags),
			PrimaryTag: n.PrimaryTag,
			Unresolved: n.Unresolved || kind == shell.GraphNodeUnresolved,
			Degree:     n.Degree,
			InDegree:   n.InDegree,
			OutDegree:  n.OutDegree,
			Orphan:     n.Orphan,
			Active:     n.Active || (activePath != "" && n.Path == activePath),
		})
	}
	for _, e := range g.Edges {
		kind := shell.GraphEdgeLink
		switch e.Kind {
		case "membership":
			kind = shell.GraphEdgeMembership
		case "tag_parent":
			kind = shell.GraphEdgeTagParent
		}
		out.Edges = append(out.Edges, shell.GraphEdge{
			Source: e.Source,
			Target: e.Target,
			Kind:   kind,
			Weight: e.Weight,
		})
	}
	return out
}
