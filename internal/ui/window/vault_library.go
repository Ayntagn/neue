package window

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/policies/statistics"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

func vaultGroupID(root string) string { return vaultGroupPrefix + root }

func vaultFolderID(root, folder string) string {
	return shell.VaultFolderGroupID(root, folder)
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
