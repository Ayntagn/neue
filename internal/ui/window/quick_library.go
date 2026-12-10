package window

import (
	"errors"
	"math"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

// Compile-time check that *AppState implements shell.QuickLibrary.
var _ shell.QuickLibrary = (*AppState)(nil)

func diskOpenModeFromShell(mode shell.OpenMode) diskOpenMode {
	switch mode {
	case shell.OpenNewTab:
		return openNewTab
	case shell.OpenBeside:
		return openBeside
	default:
		return openInPlace
	}
}

// creationTarget resolves the single unified destination folder for note
// creation across ⌘N, ⌘P, and ⌘⇧N:
//  1. Active Desk pane's vault folder or SQLite group
//  2. Last-used creation folder in this session (if still valid)
//  3. Primary mounted vault root
//  4. SQLite Inbox
func (a *AppState) creationTarget() shell.FolderTarget {
	if a == nil {
		return shell.FolderTarget{GroupID: groupName(library.Inbox), Name: locales.Inbox(), Display: locales.Inbox()}
	}
	// 1. Active Desk pane's vault folder or SQLite group.
	if sess, _, ok := a.activeSession(); ok && sess != nil {
		if a.isDiskSession(sess) && sess.diskPath != "" && a.vault != nil && a.vault.mgr != nil {
			if v, ok := a.vault.mgr.VaultForPath(sess.diskPath); ok {
				rel, err := filepath.Rel(v.Root, filepath.Dir(sess.diskPath))
				if err == nil {
					relSlash := filepath.ToSlash(filepath.Clean(rel))
					if relSlash == "." || relSlash == "/" {
						relSlash = ""
					}
					return a.vaultFolderTarget(v.Root, v.Name, relSlash)
				}
			}
		}
		if a.library != nil && !a.isDiskSession(sess) {
			if sh, ok := a.library.Sheet(library.SheetID(sess.key)); ok && sh.Group != 0 && !a.library.GroupInTrash(sh.Group) {
				if g, ok := a.library.Group(sh.Group); ok {
					return a.sqliteFolderTarget(g)
				}
			}
		}
	}

	// 2. Last-used creation folder (session memory) if still valid.
	if a.isFolderTargetValid(a.lastCreateTarget) {
		t := a.lastCreateTarget
		t.Recent = true
		return t
	}

	// 3. Primary mounted vault root.
	if a.vault != nil && a.vault.mgr != nil {
		if vaults := a.vault.mgr.Vaults(); len(vaults) > 0 {
			return a.vaultFolderTarget(vaults[0].Root, vaults[0].Name, "")
		}
	}

	// 4. SQLite Inbox.
	return shell.FolderTarget{
		GroupID: groupName(library.Inbox),
		Name:    locales.Inbox(),
		Display: locales.Inbox(),
	}
}

func (a *AppState) isFolderTargetValid(t shell.FolderTarget) bool {
	if t.GroupID == "" && t.VaultRoot == "" {
		return false
	}
	if t.VaultRoot != "" {
		if a.vault == nil || a.vault.mgr == nil {
			return false
		}
		if _, ok := a.vault.mgr.VaultForPath(t.VaultRoot); !ok {
			return false
		}
		absDir := t.VaultRoot
		if t.RelPath != "" {
			absDir = filepath.Join(t.VaultRoot, filepath.FromSlash(t.RelPath))
		}
		st, err := os.Stat(absDir)
		return err == nil && st.IsDir()
	}
	if a.library == nil {
		return false
	}
	gid := groupOf(t.GroupID)
	if gid == 0 || a.library.GroupInTrash(gid) {
		return false
	}
	_, ok := a.library.Group(gid)
	return ok
}

func (a *AppState) vaultFolderTarget(vaultRoot, vaultName, relPath string) shell.FolderTarget {
	rel := strings.Trim(filepath.ToSlash(relPath), "/")
	if vaultName == "" {
		vaultName = a.vaultNameForRoot(vaultRoot)
	}
	if vaultName == "" {
		vaultName = filepath.Base(vaultRoot)
	}
	if rel == "" {
		return shell.FolderTarget{
			GroupID:   vaultGroupID(vaultRoot),
			VaultRoot: vaultRoot,
			VaultName: vaultName,
			RelPath:   "",
			Name:      vaultName,
			Display:   vaultName,
		}
	}
	return shell.FolderTarget{
		GroupID:   vaultFolderID(vaultRoot, rel),
		VaultRoot: vaultRoot,
		VaultName: vaultName,
		RelPath:   rel,
		Name:      path.Base(rel),
		Display:   strings.ReplaceAll(rel, "/", " / "),
	}
}

func (a *AppState) sqliteFolderTarget(g library.Group) shell.FolderTarget {
	name := g.Name
	if g.ID == library.Inbox && name == "" {
		name = locales.Inbox()
	}
	return shell.FolderTarget{
		GroupID: groupName(g.ID),
		Name:    name,
		Display: name,
	}
}

// DefaultCreateTarget is part of shell.QuickLibrary.
func (a *AppState) DefaultCreateTarget() shell.FolderTarget {
	return a.creationTarget()
}

// RecentSheets merges Vault notes (with real Updated/Words/Pinned) and SQLite
// sheets ordered by recency (opened-at or updated-at), fixing the Vault blind
// spot in the Desk Quick Switcher.
func (a *AppState) RecentSheets(limit int) []shell.SheetItem {
	if a == nil || limit <= 0 {
		return nil
	}
	type ranked struct {
		item shell.SheetItem
		at   time.Time
	}
	seen := map[string]bool{}
	var all []ranked

	// 1. Vault recently opened + recently modified notes.
	if a.vault != nil && a.vault.index != nil && a.vault.mgr != nil {
		openedAt := map[string]time.Time{}
		for _, rec := range a.vault.mgr.RecentOpenedNotes(limit * 3) {
			openedAt[canonicalDiskKey(rec.Path)] = rec.OpenedAt
		}
		for _, n := range a.vault.index.Notes("") {
			sh := a.vaultNoteToSheetItem(n, false)
			if seen[sh.ID] {
				continue
			}
			seen[sh.ID] = true
			at := sh.Updated
			if o, ok := openedAt[canonicalDiskKey(n.Path)]; ok && o.After(at) {
				at = o
			}
			all = append(all, ranked{item: sh, at: at})
		}
	}

	// 2. SQLite library sheets.
	if a.library != nil {
		for _, sh := range a.sheetItems(a.library.All()) {
			if seen[sh.ID] {
				continue
			}
			seen[sh.ID] = true
			all = append(all, ranked{item: sh, at: sh.Updated})
		}
	}

	slices.SortStableFunc(all, func(x, y ranked) int {
		if cmp := y.at.Compare(x.at); cmp != 0 {
			return cmp
		}
		return strings.Compare(x.item.Title, y.item.Title)
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]shell.SheetItem, len(all))
	for i, r := range all {
		out[i] = r.item
	}
	return out
}

// QuickMatch runs the 0ms synchronous fast lane across Vault paths/titles,
// SQLite titles, #tags, and folders on one unified score scale.
func (a *AppState) QuickMatch(q string, scope *shell.FolderTarget, limit int) []shell.QuickHit {
	if a == nil || limit <= 0 {
		return nil
	}
	q = strings.TrimSpace(q)
	if q == "" {
		return nil
	}

	openIDs := map[string]bool{}
	if a.Shell != nil {
		for _, p := range a.Shell.Open {
			openIDs[p.ID] = true
		}
	}
	activeDir := ""
	if sess, _, ok := a.activeSession(); ok && a.isDiskSession(sess) && sess.diskPath != "" {
		activeDir = canonicalDiskKey(filepath.Dir(sess.diskPath))
	}
	now := time.Now()
	recencyBoost := func(t time.Time) int32 {
		if t.IsZero() {
			return 0
		}
		hours := now.Sub(t).Hours()
		if hours < 0 {
			hours = 0
		}
		return int32(math.Round(80.0 / (1.0 + hours/24.0)))
	}

	// #tag fast-lane filter.
	if strings.HasPrefix(q, "#") {
		rawTag := strings.TrimPrefix(q, "#")
		if canon, ok := tags.Canon(rawTag); ok && a.vault != nil && (scope == nil || scope.VaultRoot != "") {
			vaultScope := ""
			if scope != nil && scope.VaultRoot != "" {
				vaultScope = scope.VaultRoot
			}
			notes := a.vault.index.NotesMatchingTags(vault.TagQuery{All: []string{canon}, VaultRoot: vaultScope})
			var out []shell.QuickHit
			seen := map[string]bool{}
			for _, n := range notes {
				if scope != nil && !noteMatchesFolderScope(n, *scope) {
					continue
				}
				sh := a.vaultNoteToSheetItem(n, false)
				if seen[sh.ID] {
					continue
				}
				seen[sh.ID] = true
				score := int32(700) + recencyBoost(sh.Updated)
				if openIDs[sh.ID] {
					score += 60
				}
				out = append(out, shell.QuickHit{Sheet: sh, Score: score, OpenOnDesk: openIDs[sh.ID]})
			}
			slices.SortStableFunc(out, func(x, y shell.QuickHit) int { return int(y.Score - x.Score) })
			if len(out) > limit {
				out = out[:limit]
			}
			return out
		}
	}

	var hits []shell.QuickHit
	seenSheets := map[string]bool{}
	qLow := strings.ToLower(q)

	// Get candidates from the indexed subtree before ranking or capping hits.
	if a.vault != nil && (scope == nil || scope.VaultRoot != "") {
		vaultRoot := ""
		if scope != nil {
			vaultRoot = scope.VaultRoot
		}
		nativeTitles := map[string]string{}
		if b := a.vault.backend; b != nil {
			for _, v := range a.vault.mgr.Vaults() {
				if vaultRoot != "" && vaultRoot != v.Root {
					continue
				}
				// Native title matching also includes the Markdown heading. Use
				// the corpus size so the scope and deduplication determine which
				// hits count toward the palette limit.
				matches, _ := b.FuzzyPaths(v.Root, q, a.vault.index.NoteCount())
				for _, h := range matches {
					nativeTitles[filepath.Join(v.Root, filepath.FromSlash(h.RelPath))] = h.Title
				}
			}
		}
		for _, n := range a.vault.index.Notes(vaultRoot) {
			if scope != nil && !noteMatchesFolderScope(n, *scope) {
				continue
			}
			score := scoreTitleAndPath(n.Title, n.RelPath, qLow)
			if nativeTitle, ok := nativeTitles[n.Path]; ok {
				score = max(score, scoreTitleAndPath(nativeTitle, "", qLow), 200)
			}
			if score == 0 {
				continue
			}
			sh := a.vaultNoteToSheetItem(n, n.VaultRoot == "")
			if seenSheets[sh.ID] {
				continue
			}
			seenSheets[sh.ID] = true
			score += recencyBoost(sh.Updated)
			if openIDs[sh.ID] {
				score += 60
			}
			if activeDir != "" && canonicalDiskKey(filepath.Dir(n.Path)) == activeDir {
				score += 40
			}
			hits = append(hits, shell.QuickHit{Sheet: sh, Score: score, OpenOnDesk: openIDs[sh.ID]})
		}
	}

	// 2. SQLite library notes.
	if a.library != nil && (scope == nil || scope.VaultRoot == "") {
		scopeGID := library.GroupID(0)
		if scope != nil && scope.GroupID != "" {
			scopeGID = groupOf(scope.GroupID)
		}
		var raw []library.Sheet
		if scopeGID != 0 {
			raw = a.library.Sheets(scopeGID)
		} else {
			raw = a.library.All()
		}
		for _, sh := range a.sheetItems(raw) {
			if seenSheets[sh.ID] {
				continue
			}
			score := scoreTitleAndPath(sh.Title, "", qLow)
			if score == 0 {
				continue
			}
			seenSheets[sh.ID] = true
			score += recencyBoost(sh.Updated)
			if openIDs[sh.ID] {
				score += 60
			}
			hits = append(hits, shell.QuickHit{Sheet: sh, Score: score, OpenOnDesk: openIDs[sh.ID]})
		}
	}

	// 3. Matching folders (on the same score scale, -50 penalty, capped at 3).
	folderHits := 0
	for _, ft := range a.quickFolders(q, scope, 3) {
		if folderHits >= 3 {
			break
		}
		score := scoreTitleAndPath(ft.Name, ft.RelPath, qLow)
		if score == 0 {
			continue
		}
		score = max(int32(50), score-50)
		ftCopy := ft
		hits = append(hits, shell.QuickHit{Folder: &ftCopy, Score: score})
		folderHits++
	}

	slices.SortStableFunc(hits, func(x, y shell.QuickHit) int {
		return int(y.Score - x.Score)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// QuickFolders lists all vault roots, vault subfolders, and SQLite groups,
// fuzzy-filtered by q with the active/recent folder ranked first.
func (a *AppState) QuickFolders(q string, limit int) []shell.FolderTarget {
	return a.quickFolders(q, nil, limit)
}

func (a *AppState) quickFolders(q string, scope *shell.FolderTarget, limit int) []shell.FolderTarget {
	if a == nil || limit <= 0 {
		return nil
	}
	qLow := strings.ToLower(strings.TrimSpace(q))
	def := a.creationTarget()

	type scored struct {
		ft    shell.FolderTarget
		score int32
	}
	var all []scored
	seen := map[string]bool{}
	add := func(ft shell.FolderTarget) {
		if seen[ft.GroupID] || scope != nil && !folderInsideScope(ft, *scope) {
			return
		}
		seen[ft.GroupID] = true
		var sc int32 = 100
		if qLow != "" {
			sc = scoreTitleAndPath(ft.Name, ft.Display, qLow)
			if sc == 0 {
				return
			}
		}
		if ft.GroupID == def.GroupID {
			ft.Recent = true
			sc += 120
		} else if a.lastCreateTarget.GroupID != "" && ft.GroupID == a.lastCreateTarget.GroupID {
			ft.Recent = true
			sc += 80
		}
		all = append(all, scored{ft: ft, score: sc})
	}

	if a.vault != nil && a.vault.mgr != nil && a.vault.index != nil {
		for _, v := range a.vault.mgr.Vaults() {
			nCount, _, _ := a.vault.index.VaultStats(v.Root)
			rootFT := a.vaultFolderTarget(v.Root, v.Name, "")
			rootFT.NoteCount = nCount
			add(rootFT)
			for _, sf := range a.vault.index.AllSubfolders(v.Root) {
				ft := a.vaultFolderTarget(v.Root, v.Name, sf.RelPath)
				ft.NoteCount = sf.NoteCount
				add(ft)
			}
		}
	}
	if a.library != nil {
		for _, g := range a.library.Groups(0) {
			if a.library.GroupInTrash(g.ID) {
				continue
			}
			ft := a.sqliteFolderTarget(g)
			ft.NoteCount = len(a.library.Sheets(g.ID))
			add(ft)
		}
	}

	slices.SortStableFunc(all, func(x, y scored) int {
		if x.score != y.score {
			return int(y.score - x.score)
		}
		return strings.Compare(strings.ToLower(x.ft.Display), strings.ToLower(y.ft.Display))
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]shell.FolderTarget, len(all))
	for i, s := range all {
		out[i] = s.ft
	}
	return out
}

// FolderContents lists direct subfolders and direct notes inside scope.
func (a *AppState) FolderContents(scope shell.FolderTarget, limit int) ([]shell.FolderTarget, []shell.SheetItem) {
	if a == nil || limit <= 0 {
		return nil, nil
	}
	if scope.VaultRoot != "" && a.vault != nil && a.vault.index != nil {
		var folders []shell.FolderTarget
		for _, sf := range a.vault.index.ChildSubfolders(scope.VaultRoot, scope.RelPath) {
			ft := a.vaultFolderTarget(scope.VaultRoot, scope.VaultName, sf.RelPath)
			ft.NoteCount = sf.NoteCount
			folders = append(folders, ft)
			if len(folders) >= limit {
				break
			}
		}
		notes := a.vault.index.DirectNotesMeta(scope.VaultRoot, scope.RelPath)
		slices.SortStableFunc(notes, func(x, y vault.NoteMeta) int { return y.Mtime.Compare(x.Mtime) })
		var sheets []shell.SheetItem
		for _, n := range notes {
			sheets = append(sheets, a.vaultNoteToSheetItem(n, false))
			if len(sheets) >= limit {
				break
			}
		}
		return folders, sheets
	}
	if a.library != nil && scope.GroupID != "" {
		raw := a.library.Sheets(groupOf(scope.GroupID))
		sheets := a.sheetItems(raw)
		if len(sheets) > limit {
			sheets = sheets[:limit]
		}
		return nil, sheets
	}
	return nil, nil
}

// ResolveCreateTarget parses rawQuery (including "folder/title" and leading
// "/title" vault-root syntax) into explicit creation candidates without ever
// performing silent fuzzy creation.
func (a *AppState) ResolveCreateTarget(rawQuery string, scope *shell.FolderTarget) shell.CreateResolution {
	raw := strings.TrimSpace(rawQuery)
	base := a.creationTarget()
	if scope != nil && (scope.GroupID != "" || scope.VaultRoot != "") {
		base = *scope
	}

	slashIdx := strings.LastIndex(raw, "/")
	if slashIdx < 0 {
		res := shell.CreateResolution{
			Title:       raw,
			Target:      base,
			ExactFolder: true,
		}
		res.Existing = a.exactNoteInTarget(base, raw)
		res.Exists = res.Existing != nil
		return res
	}

	dirPart := raw[:slashIdx]
	title := strings.TrimSpace(raw[slashIdx+1:])
	fromRoot := strings.HasPrefix(dirPart, "/")
	cleanDir := strings.Trim(dirPart, "/")

	// Determine target vault root (prefer base's vault, else primary vault).
	vaultRoot, vaultName := base.VaultRoot, base.VaultName
	if vaultRoot == "" && a.vault != nil && a.vault.mgr != nil {
		if vaults := a.vault.mgr.Vaults(); len(vaults) > 0 {
			vaultRoot, vaultName = vaults[0].Root, vaults[0].Name
		}
	}
	if vaultRoot == "" || a.vault == nil || a.vault.index == nil {
		return shell.CreateResolution{Title: title, Target: base, ExactFolder: true}
	}

	// Leading "/" anchors at vault root; otherwise resolve relative to scope if scoped.
	candidateRel := cleanDir
	existingParent := ""
	if !fromRoot && scope != nil && scope.VaultRoot == vaultRoot && scope.RelPath != "" && cleanDir != "" {
		existingParent = scope.RelPath
		candidateRel = existingParent + "/" + cleanDir
	}
	if candidateRel == "" {
		target := a.vaultFolderTarget(vaultRoot, vaultName, "")
		existing := a.exactNoteInTarget(target, title)
		return shell.CreateResolution{
			Title:       title,
			Target:      target,
			ExactFolder: true,
			Exists:      existing != nil,
			Existing:    existing,
		}
	}

	resolvedRel, exact, fuzzyBest := a.vault.index.CanonicalizeDirPath(vaultRoot, candidateRel)
	if exact {
		target := a.vaultFolderTarget(vaultRoot, vaultName, resolvedRel)
		existing := a.exactNoteInTarget(target, title)
		return shell.CreateResolution{
			Title:       title,
			Target:      target,
			ExactFolder: true,
			Exists:      existing != nil,
			Existing:    existing,
		}
	}

	// Not an exact folder: show raw target as NewFolder, plus optional FuzzyTarget.
	rawTarget := a.vaultFolderTarget(vaultRoot, vaultName, candidateRel)
	if existing := a.exactNoteInTarget(rawTarget, title); existing != nil {
		return shell.CreateResolution{Title: title, Target: rawTarget, ExactFolder: true, Exists: true, Existing: existing}
	}
	rawTarget.CreateMissing = true
	rawTarget.ExistingParent = existingParent
	res := shell.CreateResolution{
		Title:       title,
		Target:      rawTarget,
		ExactFolder: false,
		NewFolder:   true,
	}
	if fuzzyBest != "" {
		ft := a.vaultFolderTarget(vaultRoot, vaultName, fuzzyBest)
		res.FuzzyTarget = &ft
	}
	return res
}

func (a *AppState) exactNoteInTarget(target shell.FolderTarget, title string) *shell.SheetItem {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil
	}
	if target.VaultRoot != "" {
		absDir := target.VaultRoot
		if target.RelPath != "" {
			absDir = filepath.Join(target.VaultRoot, filepath.FromSlash(target.RelPath))
		}
		sanitized := vault.SanitizeFilename(title)
		for _, ext := range []string{".md", ".markdown"} {
			abs := filepath.Join(absDir, sanitized+ext)
			if info, err := os.Stat(abs); err == nil && info.Mode().IsRegular() {
				meta, ok := a.vault.index.Note(abs)
				if !ok {
					meta = vault.NoteMeta{Path: abs, Title: sanitized, VaultRoot: target.VaultRoot, Mtime: info.ModTime()}
				}
				item := a.vaultNoteToSheetItem(meta, false)
				return &item
			}
		}
		return nil
	}
	if a.library != nil && target.GroupID != "" {
		for _, sh := range a.sheetItems(a.library.Sheets(groupOf(target.GroupID))) {
			if strings.EqualFold(strings.TrimSpace(sh.Title), title) {
				return &sh
			}
		}
	}
	return nil
}

// CreateNoteAt creates a note inside target and opens it onto the Desk in mode.
func (a *AppState) CreateNoteAt(target shell.FolderTarget, title string, mode shell.OpenMode) (string, error) {
	if a == nil {
		return "", errors.New("window: app state is unavailable")
	}
	if a.stripModeEnabled() && mode == shell.OpenInPlace {
		mode = shell.OpenNewTab
	}
	name := strings.TrimSpace(title)
	if name == "" {
		name = locales.Untitled()
	}
	if target.VaultRoot != "" {
		vb, err := a.ensureVault()
		if err != nil {
			return "", err
		}
		parent, subfolders := target.RelPath, ""
		if target.CreateMissing {
			parent = target.ExistingParent
			subfolders = target.RelPath
			if parent != "" {
				var ok bool
				subfolders, ok = strings.CutPrefix(target.RelPath, parent+"/")
				if !ok {
					return "", vault.ErrFolderOutsideRoot
				}
			}
		}
		createdPath, _, err := vb.mgr.CreateVaultNote(target.VaultRoot, parent, subfolders, name)
		if err != nil {
			return "", err
		}
		if _, err := a.openDiskFileWithMode(createdPath, diskOpenModeFromShell(mode)); err != nil {
			return "", err
		}
		target.CreateMissing = false
		target.ExistingParent = ""
		a.lastCreateTarget = target
		return a.diskSheetID(createdPath), nil
	}

	// SQLite group creation.
	gid := groupOf(target.GroupID)
	if gid == 0 || (a.library != nil && a.library.GroupInTrash(gid)) {
		gid = library.Inbox
	}
	id, err := a.Workspace.CreatePage()
	if err != nil {
		return "", err
	}
	session, ok := a.sessions[id]
	if !ok {
		return "", errors.New("window: new page has no session")
	}
	if err := a.library.AddSheetAt(library.SheetID(session.key), gid, time.Now(), shell.Last); err != nil {
		_ = a.discardUnfiledPage(id, err)
		return "", err
	}
	if name != "" && name != locales.Untitled() && session.engine != nil {
		a.nextView++
		viewID := a.nextView
		session.engine.OpenView(viewID)
		_, _ = session.engine.Do(viewID, vocab.Input{
			Intent: vocab.Paste{Text: "# " + name + "\n\n"},
			At:     time.Now(),
		})
		session.engine.CloseView(viewID)
	}
	a.lastCreateTarget = target
	a.openPageWithMode(id, mode)
	a.libraryChanged()
	return sheetName(id), nil
}

// OpenSheetMode opens an existing disk or SQLite sheet using the unified
// OpenMode matrix, returning false when the note no longer exists on disk.
func (a *AppState) OpenSheetMode(id string, mode shell.OpenMode) bool {
	if a == nil || id == "" {
		return false
	}
	if path, ok := a.diskPathForSheetID(id); ok {
		if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
			if a.vault != nil && a.vault.index != nil {
				a.vault.index.RemoveNote(path)
				a.bumpVaultState()
			}
			return false
		}
		if _, err := a.openDiskFileWithMode(path, diskOpenModeFromShell(mode)); err != nil {
			return false
		}
		return true
	}
	if strings.HasPrefix(id, diskSheetPrefix) {
		return false
	}

	sess, ok := a.sessionOf(id)
	if !ok {
		return false
	}
	return a.openPageWithMode(sess.page, mode)
}

func (a *AppState) openPageWithMode(page workspace.PageID, mode shell.OpenMode) bool {
	if mode == shell.OpenInPlace && a.protectDiskTab(page, openInPlace) == openNewTab {
		mode = shell.OpenNewTab
	}
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil {
			a.Workspace.SetTree(shellTree)
		}
	}
	stripPref := a.stripModeEnabled()
	restoreTree := false
	var err error
	switch mode {
	case shell.OpenNewTab:
		if stripPref {
			if paneID, ok := a.Workspace.FrontPane(); ok && !slices.Contains(a.Workspace.Opened(), page) {
				_, _, err = a.Workspace.SlideSheet(paneID, page, false)
			} else {
				err = a.Workspace.Open(page)
			}
			restoreTree = true
		} else if paneID, ok := a.Workspace.FrontPane(); ok {
			_, err = a.Workspace.StackSheet(paneID, page)
			restoreTree = true
		} else {
			err = a.Workspace.Open(page)
			restoreTree = true
		}
	case shell.OpenBeside:
		if paneID, ok := a.Workspace.FrontPane(); ok {
			if stripPref || a.Workspace.PaneInStrip(paneID) {
				if slices.Contains(a.Workspace.Opened(), page) {
					err = a.Workspace.Open(page)
				} else {
					_, _, err = a.Workspace.SlideSheet(paneID, page, false)
				}
			} else {
				_, _, err = a.Workspace.SplitHorizontal(paneID, page)
			}
			restoreTree = true
		} else {
			err = a.Workspace.Open(page)
			restoreTree = true
		}
	default:
		err = a.Workspace.OpenInPlace(page)
	}
	if err != nil {
		return false
	}
	a.selectMounted()
	if a.Shell != nil {
		if restoreTree || a.Shell.DeskComposed() {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
			a.deskTreeDirty = true
		}
		a.Shell.ShowDesk()
	}
	return true
}

// RevealFolder opens the floating File Tree scrolled to target (or Field for SQLite).
func (a *AppState) RevealFolder(target shell.FolderTarget) {
	if a == nil {
		return
	}
	if target.VaultRoot != "" {
		absDir := target.VaultRoot
		if rel := strings.Trim(target.RelPath, "/"); rel != "" {
			absDir = filepath.Join(target.VaultRoot, filepath.FromSlash(rel))
		}
		a.revealPathInFileTree(absDir)
		return
	}
	if a.Shell != nil {
		a.Shell.ShowField()
		if target.Name != "" {
			a.Shell.SetFieldQuery("$in:" + target.Name)
		}
	}
}

// rebindDiskPathPrefix atomically updates open diskSessions, crash-safe drafts,
// File Tree expansion/selection state, and lastCreateTarget when a directory
// is renamed or moved on disk.
func (a *AppState) rebindDiskPathPrefix(oldDir, newDir string) {
	if a == nil || oldDir == "" || newDir == "" || oldDir == newDir {
		return
	}
	ft := &a.fileTree
	for _, sess := range a.fileTreeSessions(oldDir, true) {
		oldPath, oldCanon := sess.diskPath, sess.diskCanonicalPath
		newPath := rebaseFileTreePath(oldPath, oldDir, newDir)
		a.updateOpenDiskSessionPath(oldCanon, oldPath, newPath)
		a.moveFileTreeDraft(oldCanon, canonicalDiskKey(newPath))
		if ft.lastSyncedNote == oldCanon {
			ft.lastSyncedNote = sess.diskCanonicalPath
		}
	}

	// Closed-note drafts have only canonical paths, so rebase their physical
	// prefix separately from the open sessions' logical paths.
	if a.vault != nil {
		oldCanon := canonicalDiskKey(oldDir)
		drafts, _ := a.vault.mgr.DraftStore().ListDrafts()
		for _, draft := range drafts {
			if next := rebaseFileTreePath(draft.CanonicalPath, oldCanon, newDir); next != draft.CanonicalPath {
				a.moveFileTreeDraft(draft.CanonicalPath, canonicalDiskKey(next))
			}
		}
	}

	if next := rebaseFileTreePath(ft.lastSyncedNote, canonicalDiskKey(oldDir), newDir); next != ft.lastSyncedNote {
		ft.lastSyncedNote = canonicalDiskKey(next)
	}
	if idx := ft.selectedIdx; idx >= 0 && idx < len(ft.rows) && ft.rowsVaultRoot == ft.vaultRoot {
		row := &ft.rows[idx]
		if next := rebaseFileTreePath(row.AbsPath, oldDir, newDir); next != row.AbsPath && fileTreePathWithin(next, ft.vaultRoot) {
			row.AbsPath = next
			row.RelPath, _ = filepath.Rel(ft.vaultRoot, next)
			row.RelPath = filepath.ToSlash(row.RelPath)
		}
	}
	for rel := range ft.expanded {
		abs := filepath.Join(ft.vaultRoot, filepath.FromSlash(rel))
		if next := rebaseFileTreePath(abs, oldDir, newDir); next != abs {
			delete(ft.expanded, rel)
			ft.expandedRev++
			if fileTreePathWithin(next, ft.vaultRoot) {
				if newRel, err := filepath.Rel(ft.vaultRoot, next); err == nil {
					ft.expanded[filepath.ToSlash(newRel)] = true
				}
			}
		}
	}

	if target := a.lastCreateTarget; target.VaultRoot != "" && a.vault != nil {
		abs := filepath.Join(target.VaultRoot, filepath.FromSlash(target.RelPath))
		if next := rebaseFileTreePath(abs, oldDir, newDir); next != abs {
			if v, ok := a.vault.mgr.VaultForPath(next); ok {
				if rel, err := filepath.Rel(v.Root, next); err == nil {
					a.lastCreateTarget = a.vaultFolderTarget(v.Root, v.Name, filepath.ToSlash(rel))
				}
			}
		}
	}
}

func rebaseFileTreePath(path, oldDir, newDir string) string {
	if path == oldDir {
		return newDir
	}
	if rel, ok := strings.CutPrefix(path, oldDir+string(filepath.Separator)); ok {
		return filepath.Join(newDir, rel)
	}
	return path
}

// --- Scoring and scope helpers ---

func scoreTitleAndPath(title, relPath, qLow string) int32 {
	if qLow == "" {
		return 0
	}
	tLow := strings.ToLower(strings.TrimSpace(title))
	if tLow == qLow {
		return 1000
	}
	if strings.HasPrefix(tLow, qLow) {
		return 800
	}
	if matchesWordInitials(tLow, qLow) {
		return 600
	}
	if strings.Contains(tLow, qLow) {
		return 450
	}
	if fuzzySubseq(tLow, qLow) {
		return 400
	}
	if relPath != "" {
		pLow := strings.ToLower(relPath)
		if strings.Contains(pLow, qLow) {
			return 260
		}
		if fuzzySubseq(pLow, qLow) {
			return 200
		}
	}
	return 0
}

func matchesWordInitials(text, q string) bool {
	if len(q) < 2 {
		return false
	}
	var initials []rune
	prevSep := true
	for _, r := range text {
		isSep := unicode.IsSpace(r) || r == '-' || r == '_' || r == '/' || r == '.'
		if !isSep && prevSep {
			initials = append(initials, r)
		}
		prevSep = isSep
	}
	return strings.HasPrefix(string(initials), q)
}

func fuzzySubseq(hay, needle string) bool {
	nr := []rune(needle)
	if len(nr) == 0 {
		return true
	}
	i := 0
	for _, r := range hay {
		if r == nr[i] {
			i++
			if i == len(nr) {
				return true
			}
		}
	}
	return false
}

func noteMatchesFolderScope(n vault.NoteMeta, scope shell.FolderTarget) bool {
	if scope.VaultRoot == "" {
		return true
	}
	if n.VaultRoot != scope.VaultRoot {
		return false
	}
	rel := strings.Trim(scope.RelPath, "/")
	if rel == "" {
		return true
	}
	dir := noteRelDir(n.RelPath)
	return dir == rel || strings.HasPrefix(dir, rel+"/")
}

func folderInsideScope(ft, scope shell.FolderTarget) bool {
	if scope.VaultRoot != "" {
		if ft.VaultRoot != scope.VaultRoot {
			return false
		}
		sRel := strings.Trim(scope.RelPath, "/")
		if sRel == "" {
			return ft.RelPath != ""
		}
		return strings.HasPrefix(ft.RelPath, sRel+"/")
	}
	return ft.GroupID == scope.GroupID
}
