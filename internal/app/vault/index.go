package vault

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// SubfolderSummary summarizes an immediate child subfolder inside a vault.
type SubfolderSummary struct {
	RelPath     string
	Name        string
	NoteCount   int
	WordCount   int
	HasChildren bool
}

type vaultDirTree struct {
	totalNotes    int
	totalWords    int
	hasSubfolders bool
	childDirs     map[string][]SubfolderSummary // parentRel ("" = vault root) -> sorted immediate children
	directNotes   map[string][]*NoteMeta        // dirRel ("" = vault root) -> sorted direct notes
}

type wikilinkLookup struct {
	byRelLower    map[string][]*NoteMeta
	byRelNoExt    map[string][]*NoteMeta
	bySuffix      map[string][]*NoteMeta
	byTitleLower  map[string][]*NoteMeta
	byAliasLower  map[string][]*NoteMeta
}

// VaultIndex indexes Markdown files across mounted vaults and loose files for
// fast search, wikilink resolution, backlinks, unlinked mentions, subfolder
// groups, and knowledge graphs.
type VaultIndex struct {
	mu      sync.RWMutex
	mgr     *Manager
	backend FastBackend
	notes   map[string]*NoteMeta // normalized absPath -> meta
	links   wikilinkLookup
	trees   map[string]*vaultDirTree // vaultRoot -> precomputed O(1) directory tree
}

// NewIndex creates a new VaultIndex associated with mgr (mgr may be nil in
// standalone tests).
func NewIndex(mgr *Manager) *VaultIndex {
	idx := &VaultIndex{
		mgr:   mgr,
		notes: map[string]*NoteMeta{},
	}
	if mgr != nil {
		mgr.AttachIndex(idx)
	}
	return idx
}

// SetFastBackend attaches an optional native accelerator (e.g., Rust vaultcore).
func (idx *VaultIndex) SetFastBackend(b FastBackend) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.backend = b
}

// IndexVault scans all Markdown files under root and updates the index.
func (idx *VaultIndex) IndexVault(root string) error {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		return err
	}
	info, err := os.Stat(absRoot)
	if err != nil {
		return fmt.Errorf("vault: stat %s: %w", absRoot, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("vault: %s is not a directory", absRoot)
	}

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	var scanned []NoteMeta
	usedBackend := false
	if backend != nil {
		res, scanErr := backend.ScanVault(absRoot)
		if scanErr == nil {
			scanned = res
			usedBackend = true
		}
		// Any recoverable backend scan error falls back cleanly to the Go walker.
	}

	if !usedBackend {
		err := filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			rel, relErr := filepath.Rel(absRoot, path)
			if relErr != nil {
				return nil
			}
			if rel != "." && ignoreVaultPath(rel, d.IsDir()) {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if d.IsDir() || !isMarkdownFile(d.Name()) {
				return nil
			}
			meta, err := scanMarkdownFile(path, absRoot, 0)
			if err != nil {
				return nil
			}
			scanned = append(scanned, meta)
			return nil
		})
		if err != nil {
			return err
		}
	}

	// Normalize paths and batch-allocate any missing PageKeys in one persistence flush.
	var missingKeyPaths []string
	for i := range scanned {
		if scanned[i].Path == "" {
			continue
		}
		if norm, nerr := normalizeAbsPath(scanned[i].Path); nerr == nil {
			scanned[i].Path = norm
		}
		scanned[i].VaultRoot = absRoot
		if scanned[i].PageKey == 0 && idx.mgr != nil {
			missingKeyPaths = append(missingKeyPaths, scanned[i].Path)
		}
	}
	if len(missingKeyPaths) > 0 && idx.mgr != nil {
		if keys, kerr := idx.mgr.EnsureNoteKeys(missingKeyPaths); kerr == nil {
			for i := range scanned {
				if scanned[i].PageKey == 0 {
					if k, ok := keys[scanned[i].Path]; ok {
						scanned[i].PageKey = k
					}
				}
			}
		}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	// Remove stale entries belonging to this vault root.
	for p, n := range idx.notes {
		if n.VaultRoot == absRoot {
			delete(idx.notes, p)
		}
	}
	for i := range scanned {
		n := scanned[i]
		if n.Path == "" {
			continue
		}
		cp := n
		idx.notes[n.Path] = &cp
	}
	idx.rebuildDerivedLocked()
	return nil
}

// UnmountRoot removes every note belonging to root from both the Go index and
// any attached stateful FastBackend so unmounted notes never linger in search.
func (idx *VaultIndex) UnmountRoot(root string) {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		absRoot = filepath.Clean(root)
	}
	idx.mu.Lock()
	removed := false
	for p, n := range idx.notes {
		if n.VaultRoot == absRoot {
			delete(idx.notes, p)
			removed = true
		}
	}
	if removed {
		idx.rebuildDerivedLocked()
	}
	backend := idx.backend
	idx.mu.Unlock()

	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.UnmountRoot(absRoot)
	}
}

// RenamePath updates both the Go index and any attached stateful FastBackend
// when a note is renamed or moved on disk.
func (idx *VaultIndex) RenamePath(oldPath, newPath string) error {
	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		oldAbs = filepath.Clean(oldPath)
	}
	newAbs, err := normalizeAbsPath(newPath)
	if err != nil {
		return err
	}

	var newMeta *NoteMeta
	if isMarkdownFile(filepath.Base(newAbs)) {
		vaultRoot := ""
		var key PageKey
		if idx.mgr != nil {
			if v, ok := idx.mgr.VaultForPath(newAbs); ok {
				vaultRoot = v.Root
			}
			key = idx.mgr.PageKeyForPath(newAbs)
		}
		meta, serr := scanMarkdownFile(newAbs, vaultRoot, key)
		if serr != nil && !os.IsNotExist(serr) {
			return serr
		}
		if serr == nil {
			newMeta = &meta
		}
	}

	idx.mu.Lock()
	delete(idx.notes, oldAbs)
	if newMeta != nil {
		idx.notes[newAbs] = newMeta
	}
	idx.rebuildDerivedLocked()
	backend := idx.backend
	idx.mu.Unlock()

	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.RenamePath(oldAbs, newAbs)
	}
	return nil
}

// IndexNote is an alias for IndexFile.
func (idx *VaultIndex) IndexNote(absPath string) error {
	return idx.IndexFile(absPath)
}

// IndexFile indexes or refreshes a single local Markdown file (vault or loose).
func (idx *VaultIndex) IndexFile(absPath string) error {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return err
	}
	vaultRoot := ""
	var key PageKey
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(abs); ok {
			vaultRoot = v.Root
		}
		key = idx.mgr.PageKeyForPath(abs)
	}
	meta, err := scanMarkdownFile(abs, vaultRoot, key)
	if err != nil {
		return err
	}
	idx.mu.Lock()
	idx.notes[abs] = &meta
	idx.rebuildDerivedLocked()
	backend := idx.backend
	idx.mu.Unlock()

	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.UpdateAbsPath(abs)
	}
	return nil
}

// RemoveNote is an alias for RemoveFile.
func (idx *VaultIndex) RemoveNote(absPath string) {
	idx.RemoveFile(absPath)
}

// RemoveFile removes absPath from the index and recomputes derived links.
func (idx *VaultIndex) RemoveFile(absPath string) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.Lock()
	if _, ok := idx.notes[abs]; ok {
		delete(idx.notes, abs)
		idx.rebuildDerivedLocked()
	}
	backend := idx.backend
	idx.mu.Unlock()

	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.RemoveAbsPath(abs)
	}
}

// Note returns a copy of the indexed metadata for absPath.
func (idx *VaultIndex) Note(absPath string) (NoteMeta, bool) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	n, ok := idx.notes[abs]
	if !ok {
		return NoteMeta{}, false
	}
	return cloneNoteMeta(n), true
}

// VaultStats returns the total note count, total word count, and whether the
// vault contains any nested subfolders in O(1) without cloning or sorting notes.
// Passing an empty vaultRoot returns totals across all indexed vaults.
func (idx *VaultIndex) VaultStats(vaultRoot string) (noteCount, wordCount int, hasSubfolders bool) {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if scope != "" {
		if t := idx.trees[scope]; t != nil {
			return t.totalNotes, t.totalWords, t.hasSubfolders
		}
		return 0, 0, false
	}
	for _, t := range idx.trees {
		noteCount += t.totalNotes
		wordCount += t.totalWords
		if t.hasSubfolders {
			hasSubfolders = true
		}
	}
	return noteCount, wordCount, hasSubfolders
}

// ChildSubfolders returns the precomputed immediate child subfolders under
// (vaultRoot, parentRel) in O(immediate children) without scanning all notes.
func (idx *VaultIndex) ChildSubfolders(vaultRoot, parentRel string) []SubfolderSummary {
	scope := normalizeScope(vaultRoot)
	parent := strings.Trim(filepath.ToSlash(strings.TrimSpace(parentRel)), "/")
	if parent == "." {
		parent = ""
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	children := t.childDirs[parent]
	if len(children) == 0 {
		return nil
	}
	return slices.Clone(children)
}

// DirectNotes returns the sorted direct notes inside (vaultRoot, folderRel)
// (folderRel == "" for notes directly in the vault root) without scanning or
// cloning the rest of the vault.
func (idx *VaultIndex) DirectNotes(vaultRoot, folderRel string) []NoteMeta {
	scope := normalizeScope(vaultRoot)
	dir := strings.Trim(filepath.ToSlash(strings.TrimSpace(folderRel)), "/")
	if dir == "." {
		dir = ""
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	direct := t.directNotes[dir]
	if len(direct) == 0 {
		return nil
	}
	out := make([]NoteMeta, len(direct))
	for i, n := range direct {
		out[i] = cloneNoteMeta(n)
	}
	return out
}

// Notes returns all indexed notes, optionally filtered to vaultScope (empty
// means all mounted vaults and loose files).
func (idx *VaultIndex) Notes(vaultScope string) []NoteMeta {
	scope := normalizeScope(vaultScope)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	var out []NoteMeta
	for _, n := range idx.notes {
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		out = append(out, cloneNoteMeta(n))
	}
	slices.SortFunc(out, func(a, b NoteMeta) int {
		if a.RelPath != b.RelPath {
			return strings.Compare(a.RelPath, b.RelPath)
		}
		return strings.Compare(a.Path, b.Path)
	})
	return out
}

// ResolveWikilink resolves an Obsidian [[target]] link from fromPath using
// Obsidian's shortest-path, relative, stem, and alias rules.
func (idx *VaultIndex) ResolveWikilink(fromPath, target string) (string, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.resolveWikilinkLocked(fromPath, target)
}

func (idx *VaultIndex) resolveWikilinkLocked(fromPath, rawTarget string) (string, bool) {
	t := strings.TrimSpace(rawTarget)
	if pipe := strings.IndexByte(t, '|'); pipe >= 0 {
		t = strings.TrimSpace(t[:pipe])
	}
	if hash := strings.IndexByte(t, '#'); hash >= 0 {
		t = strings.TrimSpace(t[:hash])
	}
	if t == "" {
		// Same-note heading link [[#Heading]].
		if fromPath != "" {
			if abs, err := normalizeAbsPath(fromPath); err == nil {
				if _, ok := idx.notes[abs]; ok {
					return abs, true
				}
			}
		}
		return "", false
	}

	t = filepath.ToSlash(strings.TrimPrefix(t, "./"))
	tLower := strings.ToLower(t)
	tStemLower := strings.TrimSuffix(tLower, ".md")
	tStemLower = strings.TrimSuffix(tStemLower, ".markdown")

	fromAbs, _ := normalizeAbsPath(fromPath)
	fromVault := ""
	fromDir := ""
	if fn, ok := idx.notes[fromAbs]; ok {
		fromVault = fn.VaultRoot
		fromDir = filepath.ToSlash(filepath.Dir(fn.RelPath))
	}

	type candidate struct {
		path  string
		score int
	}
	var best candidate
	consider := func(cands []*NoteMeta, baseScore int) {
		for _, n := range cands {
			score := baseScore
			if fromVault != "" && n.VaultRoot == fromVault {
				score += 10
				if fromDir != "" && filepath.ToSlash(filepath.Dir(n.RelPath)) == fromDir {
					score += 5
				}
			}
			if score > best.score || (score == best.score && (best.path == "" || n.Path < best.path)) {
				best = candidate{path: n.Path, score: score}
			}
		}
	}

	// Fast O(1) lookup via precomputed maps built in rebuildDerivedLocked.
	// Evaluate every matching tier so same-vault (+10) / same-dir (+5) bonuses
	// rank identically to a full scan.
	consider(idx.links.byRelLower[tLower], 100)
	consider(idx.links.byRelNoExt[tStemLower], 100)
	if strings.Contains(tStemLower, "/") {
		consider(idx.links.bySuffix[tStemLower], 90)
	} else {
		consider(idx.links.byTitleLower[tStemLower], 80)
	}
	consider(idx.links.byAliasLower[tStemLower], 60)
	if best.path == "" {
		return "", false
	}
	return best.path, true
}

func normalizeFolderPrefix(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		return ""
	}
	p = strings.Trim(filepath.ToSlash(p), "/")
	return strings.ToLower(p)
}

func relInFolderScope(relPath, lowerPrefix string) bool {
	if lowerPrefix == "" {
		return true
	}
	rel := strings.Trim(filepath.ToSlash(relPath), "/")
	return strings.HasPrefix(strings.ToLower(rel), lowerPrefix+"/")
}

// Search performs ranked search over titles, aliases, tags, headings, paths,
// and body content, merging FastBackend mounted-root hits with Go-indexed
// loose files, fallback vaults, tags, and frontmatter aliases so loose notes
// are never suppressed and unmounted/renamed notes never linger.
func (idx *VaultIndex) Search(query, vaultScope string, limit int) []SearchHit {
	return idx.SearchWithFolderScope(query, vaultScope, "", limit)
}

// SearchInScope is an alias for SearchWithFolderScope.
func (idx *VaultIndex) SearchInScope(query, vaultScope, folderPrefix string, limit int) []SearchHit {
	return idx.SearchWithFolderScope(query, vaultScope, folderPrefix, limit)
}

// SearchWithFolderScope performs ranked search scoped to vaultScope and/or
// subtree folderPrefix, applying both filters BEFORE truncating to limit.
func (idx *VaultIndex) SearchWithFolderScope(query, vaultScope, folderPrefix string, limit int) []SearchHit {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	scope := normalizeScope(vaultScope)
	prefix := normalizeFolderPrefix(folderPrefix)

	idx.mu.RLock()
	backend := idx.backend
	totalNotes := len(idx.notes)
	idx.mu.RUnlock()

	backendLimit := limit
	if prefix != "" {
		backendLimit = max(totalNotes, limit)
	}

	hitByPath := map[string]SearchHit{}
	backendActive := false
	var lc FastBackendLifecycle
	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		if scope == "" || lc == nil || lc.HasRoot(scope) {
			if bHits, err := backend.Search(q, scope, backendLimit); err == nil {
				backendActive = true
				idx.mu.RLock()
				for _, h := range bHits {
					norm := h.Path
					if p, perr := normalizeAbsPath(h.Path); perr == nil {
						norm = p
					}
					n, ok := idx.notes[norm]
					if !ok {
						// Ignore stale entries from unmounted/renamed notes.
						continue
					}
					if scope != "" && n.VaultRoot != scope {
						continue
					}
					if prefix != "" && !relInFolderScope(n.RelPath, prefix) {
						continue
					}
					h.Path = n.Path
					h.VaultRoot = n.VaultRoot
					h.RelPath = n.RelPath
					h.PageKey = n.PageKey
					h.Title = n.Title
					h.Disambiguation = n.Disambiguation
					if existing, dup := hitByPath[norm]; !dup || h.Score > existing.Score {
						hitByPath[norm] = h
					}
				}
				idx.mu.RUnlock()
			}
		}
	}

	qLower := strings.ToLower(q)
	tagQuery := strings.HasPrefix(qLower, "#")
	tagNeedle := strings.TrimPrefix(qLower, "#")

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	for _, n := range idx.notes {
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		if prefix != "" && !relInFolderScope(n.RelPath, prefix) {
			continue
		}
		coveredByBackend := backendActive && n.VaultRoot != "" && (lc == nil || lc.HasRoot(n.VaultRoot))
		score := 0.0
		snippet := n.Excerpt

		if !coveredByBackend {
			titleLower := strings.ToLower(n.Title)
			switch {
			case titleLower == qLower:
				score += 120
			case strings.HasPrefix(titleLower, qLower):
				score += 90
			case strings.Contains(titleLower, qLower):
				score += 65
			}
		}

		// Always evaluate frontmatter aliases and tags (including nested #a/b tags)
		// because native body search does not index frontmatter aliases or stripped tags.
		for _, a := range n.Aliases {
			al := strings.ToLower(a)
			if al == qLower {
				score += 100
			} else if strings.Contains(al, qLower) {
				score += 55
			}
		}

		for _, tag := range n.Tags {
			tl := strings.ToLower(tag)
			if tl == tagNeedle || (tagQuery && strings.HasPrefix(tl, tagNeedle+"/")) {
				score += 80
				snippet = "#" + tag
			} else if strings.Contains(tl, tagNeedle) {
				score += 45
			}
		}

		if !coveredByBackend {
			if strings.Contains(strings.ToLower(n.RelPath), qLower) {
				score += 35
			}

			for _, h := range n.Headings {
				if strings.Contains(strings.ToLower(h.Text), qLower) {
					score += 40
					snippet = h.Text
					break
				}
			}

			if bodyPos := strings.Index(strings.ToLower(n.body), qLower); bodyPos >= 0 {
				score += 25
				snippet = extractSnippet(n.body, bodyPos, len(q))
			}
		}

		if score > 0 {
			hit := SearchHit{
				Path:           n.Path,
				VaultRoot:      n.VaultRoot,
				RelPath:        n.RelPath,
				PageKey:        n.PageKey,
				Title:          n.Title,
				Disambiguation: n.Disambiguation,
				Snippet:        snippet,
				Score:          score,
			}
			if existing, dup := hitByPath[n.Path]; !dup || hit.Score > existing.Score {
				hitByPath[n.Path] = hit
			}
		}
	}

	hits := make([]SearchHit, 0, len(hitByPath))
	for _, h := range hitByPath {
		hits = append(hits, h)
	}
	slices.SortFunc(hits, func(a, b SearchHit) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// SubfolderGroups maps top-level folders of vaultRoot to Incipit Field groups
// with per-note hover breadcrumb paths and collision disambiguations.
func (idx *VaultIndex) SubfolderGroups(vaultRoot string) []FolderGroup {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	byFolder := map[string]*FolderGroup{}
	for _, n := range idx.notes {
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		fg, ok := byFolder[n.Folder]
		if !ok {
			fg = &FolderGroup{
				VaultRoot: n.VaultRoot,
				Name:      n.Folder,
				Path:      n.Folder,
			}
			byFolder[n.Folder] = fg
		}
		fg.Notes = append(fg.Notes, FolderNoteEntry{
			Path:           n.Path,
			PageKey:        n.PageKey,
			Title:          n.Title,
			Disambiguation: n.Disambiguation,
			Breadcrumb:     n.Breadcrumb,
			RelPath:        n.RelPath,
			Mtime:          n.Mtime,
		})
	}

	groups := make([]FolderGroup, 0, len(byFolder))
	for _, fg := range byFolder {
		slices.SortFunc(fg.Notes, func(a, b FolderNoteEntry) int {
			if a.Title != b.Title {
				return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
			}
			return strings.Compare(a.RelPath, b.RelPath)
		})
		groups = append(groups, *fg)
	}
	slices.SortFunc(groups, func(a, b FolderGroup) int {
		// Root group ("") first, then alphabetical top-level folders.
		if a.Name == "" && b.Name != "" {
			return -1
		}
		if b.Name == "" && a.Name != "" {
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return groups
}

// SearchFolders searches all nested directories containing Markdown notes
// across all indexed vaults, ranking exact name > prefix > path-segment
// sequence (e.g. "work/q4" -> "Work/2026/Q4") > substring > fuzzy, tie-broken
// by recursive NoteCount.
func (idx *VaultIndex) SearchFolders(query string, limit int) []FolderHit {
	return idx.SearchFoldersInScope(query, "", "", limit)
}

// SearchFoldersInVault searches nested Markdown folders scoped to vaultScope
// (empty means all indexed vaults).
func (idx *VaultIndex) SearchFoldersInVault(query, vaultScope string, limit int) []FolderHit {
	return idx.SearchFoldersInScope(query, vaultScope, "", limit)
}

// SearchFoldersInScope searches nested Markdown folders scoped to vaultScope
// and/or subtree folderPrefix, applying both filters BEFORE applying limit.
func (idx *VaultIndex) SearchFoldersInScope(query, vaultScope, folderPrefix string, limit int) []FolderHit {
	if limit <= 0 {
		limit = 20
	}
	scope := normalizeScope(vaultScope)
	prefix := normalizeFolderPrefix(folderPrefix)

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	hitByAbs := map[string]FolderHit{}
	var lc FastBackendLifecycle
	backendActive := false

	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		if scope == "" || lc == nil || lc.HasRoot(scope) {
			if sfsb, ok := backend.(FastBackendScopedFolderSearch); ok {
				if bHits, err := sfsb.SearchFoldersInScope(query, scope, folderPrefix, limit); err == nil {
					backendActive = true
					for _, h := range bHits {
						if scope != "" && h.VaultRoot != scope {
							continue
						}
						if prefix != "" && !relInFolderScope(h.RelPath, prefix) {
							continue
						}
						if idx.mgr != nil {
							h.Pinned = idx.mgr.IsFolderPinned(h.AbsPath)
						}
						if prev, dup := hitByAbs[h.AbsPath]; !dup || h.Score > prev.Score {
							hitByAbs[h.AbsPath] = h
						}
					}
				}
			} else if fsb, ok := backend.(FastBackendFolderSearch); ok {
				fetchLimit := limit * 2
				if scope != "" || prefix != "" {
					fetchLimit = math.MaxInt32
				}
				if bHits, err := fsb.SearchAllFolders(query, fetchLimit); err == nil {
					backendActive = true
					for _, h := range bHits {
						if scope != "" && h.VaultRoot != scope {
							continue
						}
						if prefix != "" && !relInFolderScope(h.RelPath, prefix) {
							continue
						}
						if idx.mgr != nil {
							h.Pinned = idx.mgr.IsFolderPinned(h.AbsPath)
						}
						if prev, dup := hitByAbs[h.AbsPath]; !dup || h.Score > prev.Score {
							hitByAbs[h.AbsPath] = h
						}
					}
				}
			}
		}
	}

	// Build folder counts for any vaults not covered by the native backend.
	type folderKey struct {
		vaultRoot string
		relPath   string
	}
	noteCounts := map[folderKey]int32{}
	idx.mu.RLock()
	for _, n := range idx.notes {
		if n.VaultRoot == "" {
			continue
		}
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		if backendActive && (lc == nil || lc.HasRoot(n.VaultRoot)) {
			continue
		}
		rel := n.RelPath
		for pos := strings.LastIndexByte(rel, '/'); pos > 0; pos = strings.LastIndexByte(rel, '/') {
			rel = rel[:pos]
			noteCounts[folderKey{vaultRoot: n.VaultRoot, relPath: rel}]++
		}
	}
	idx.mu.RUnlock()

	if len(noteCounts) > 0 {
		subCounts := map[folderKey]int32{}
		for fk := range noteCounts {
			cur := fk.relPath
			for pos := strings.LastIndexByte(cur, '/'); pos > 0; pos = strings.LastIndexByte(cur, '/') {
				cur = cur[:pos]
				subCounts[folderKey{vaultRoot: fk.vaultRoot, relPath: cur}]++
			}
		}

		q := strings.TrimSpace(query)
		qLower := strings.ToLower(q)
		qRunes := []rune(qLower)
		var qSegs []string
		for _, s := range strings.Split(qLower, "/") {
			if s != "" {
				qSegs = append(qSegs, s)
			}
		}

		for fk, count := range noteCounts {
			if prefix != "" && !relInFolderScope(fk.relPath, prefix) {
				continue
			}
			name := fk.relPath
			breadcrumb := ""
			if slash := strings.LastIndexByte(fk.relPath, '/'); slash >= 0 {
				name = fk.relPath[slash+1:]
				breadcrumb = strings.Join(strings.Split(fk.relPath[:slash], "/"), " / ")
			}
			score := 0
			if qLower != "" {
				s, ok := scoreFolderCandidate(strings.ToLower(fk.relPath), strings.ToLower(name), qLower, qRunes, qSegs)
				if !ok {
					continue
				}
				score = s
			}
			absDir := filepath.Join(fk.vaultRoot, filepath.FromSlash(fk.relPath))
			pinned := false
			if idx.mgr != nil {
				pinned = idx.mgr.IsFolderPinned(absDir)
			}
			hitByAbs[absDir] = FolderHit{
				VaultRoot:      fk.vaultRoot,
				VaultName:      filepath.Base(fk.vaultRoot),
				RelPath:        fk.relPath,
				AbsPath:        absDir,
				Name:           name,
				Breadcrumb:     breadcrumb,
				NoteCount:      count,
				SubfolderCount: subCounts[fk],
				Score:          float64(score),
				Pinned:         pinned,
			}
		}
	}

	hits := make([]FolderHit, 0, len(hitByAbs))
	for _, h := range hitByAbs {
		hits = append(hits, h)
	}
	slices.SortFunc(hits, func(a, b FolderHit) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		if a.NoteCount != b.NoteCount {
			if a.NoteCount > b.NoteCount {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func scoreFolderCandidate(lowerPath, lowerName, qLower string, qRunes []rune, qSegs []string) (int, bool) {
	best := 0
	found := false
	consider := func(s int) {
		if !found || s > best {
			best = s
			found = true
		}
	}

	if lowerName == qLower {
		consider(1000)
	} else if strings.HasPrefix(lowerName, qLower) {
		extra := min(len(lowerName)-len(qLower), 100)
		consider(850 - extra)
	} else if pos := strings.Index(lowerName, qLower); pos >= 0 {
		penalty := min(pos+len(lowerName), 100)
		consider(600 - penalty)
	}

	if lowerPath == qLower {
		consider(950)
	} else if strings.HasPrefix(lowerPath, qLower) {
		extra := min(len(lowerPath)-len(qLower), 100)
		consider(720 - extra)
	} else if pos := strings.Index(lowerPath, qLower); pos >= 0 {
		penalty := min(pos+len(lowerPath), 100)
		consider(420 - penalty)
	}

	if len(qSegs) >= 2 {
		pSegs := strings.Split(lowerPath, "/")
		if len(pSegs) >= len(qSegs) {
			pi := 0
			score := 560
			matchedLastExact := false
			matchedLast := false
			allMatched := true
			for qi, qseg := range qSegs {
				segOK := false
				for pi < len(pSegs) {
					pseg := pSegs[pi]
					pi++
					if pseg == qseg {
						score += 80
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
							matchedLastExact = true
						}
						break
					} else if strings.HasPrefix(pseg, qseg) {
						score += 40
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
						}
						break
					} else if strings.Contains(pseg, qseg) {
						score += 20
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
						}
						break
					}
				}
				if !segOK {
					allMatched = false
					break
				}
			}
			if allMatched {
				if matchedLastExact {
					score += 100
				} else if matchedLast {
					score += 40
				}
				score -= (len(pSegs) - len(qSegs)) * 5
				consider(score)
			}
		}
	}

	if !found {
		if fs, ok := fuzzyScoreFolder(qRunes, lowerName); ok {
			consider(max(200+fs, 20))
		}
		if fs, ok := fuzzyScoreFolder(qRunes, lowerPath); ok {
			consider(max(140+fs, 10))
		}
	}
	return best, found
}

func fuzzyScoreFolder(query []rune, target string) (int, bool) {
	if len(query) == 0 {
		return 0, true
	}
	qi := 0
	score := 0
	prevMatch := -1
	var prevCh rune
	hasPrev := false
	targetLen := 0
	for idx, ch := range []rune(target) {
		targetLen = idx + 1
		if qi < len(query) && ch == query[qi] {
			score += 10
			if prevMatch < 0 && idx == 0 {
				score += 25
			}
			if prevMatch >= 0 && idx == prevMatch+1 {
				score += 15
			}
			if idx == 0 || (hasPrev && (prevCh == '/' || prevCh == '-' || prevCh == '_' || prevCh == ' ' || prevCh == '.')) {
				score += 20
			}
			prevMatch = idx
			qi++
		}
		prevCh = ch
		hasPrev = true
	}
	if qi != len(query) {
		return 0, false
	}
	if targetLen == len(query) {
		score += 100
	}
	return score - targetLen, true
}

// rebuildDerivedLocked recomputes title collision disambiguations and resolves
// all outgoing wikilinks across the index.
func (idx *VaultIndex) rebuildDerivedLocked() {
	// 1. Group notes by case-insensitive title for collision disambiguation
	//    and build O(1) wikilink resolution lookup tables in a single pass.
	nCount := len(idx.notes)
	byTitle := make(map[string][]*NoteMeta, nCount)
	lk := wikilinkLookup{
		byRelLower:   make(map[string][]*NoteMeta, nCount),
		byRelNoExt:   make(map[string][]*NoteMeta, nCount),
		bySuffix:     make(map[string][]*NoteMeta, nCount),
		byTitleLower: byTitle,
		byAliasLower: make(map[string][]*NoteMeta),
	}
	for _, n := range idx.notes {
		n.Disambiguation = ""
		titleKey := strings.ToLower(n.Title)
		byTitle[titleKey] = append(byTitle[titleKey], n)

		relLower := strings.ToLower(filepath.ToSlash(n.RelPath))
		relNoExt := strings.TrimSuffix(strings.TrimSuffix(relLower, ".md"), ".markdown")
		if relLower != "" {
			lk.byRelLower[relLower] = append(lk.byRelLower[relLower], n)
		}
		if relNoExt != "" {
			lk.byRelNoExt[relNoExt] = append(lk.byRelNoExt[relNoExt], n)
			// Index every trailing "/seg1/seg2..." suffix containing at least one slash.
			for pos := 0; pos < len(relNoExt); {
				slash := strings.IndexByte(relNoExt[pos:], '/')
				if slash < 0 {
					break
				}
				tail := relNoExt[pos+slash+1:]
				if strings.ContainsRune(tail, '/') {
					lk.bySuffix[tail] = append(lk.bySuffix[tail], n)
				}
				pos += slash + 1
			}
		}
		for _, alias := range n.Aliases {
			if a := strings.ToLower(alias); a != "" {
				lk.byAliasLower[a] = append(lk.byAliasLower[a], n)
			}
		}
	}
	idx.links = lk
	idx.trees = buildVaultDirTrees(idx.notes)
	for _, group := range byTitle {
		if len(group) <= 1 {
			continue
		}
		assignShortestUniqueSuffixes(group)
	}

	// 2. Resolve wikilinks on every note.
	for _, n := range idx.notes {
		for i := range n.Wikilinks {
			wl := &n.Wikilinks[i]
			if resolved, ok := idx.resolveWikilinkLocked(n.Path, wl.Target); ok {
				wl.ResolvedPath = resolved
			} else {
				wl.ResolvedPath = ""
			}
		}
	}
}

func buildVaultDirTrees(notes map[string]*NoteMeta) map[string]*vaultDirTree {
	type dirAgg struct {
		notes       int
		words       int
		hasChildren bool
		children    map[string]struct{}
	}
	type builder struct {
		tree *vaultDirTree
		dirs map[string]*dirAgg
	}
	builders := map[string]*builder{}
	getBuilder := func(root string) *builder {
		b, ok := builders[root]
		if !ok {
			b = &builder{
				tree: &vaultDirTree{
					childDirs:   map[string][]SubfolderSummary{},
					directNotes: map[string][]*NoteMeta{},
				},
				dirs: map[string]*dirAgg{},
			}
			builders[root] = b
		}
		return b
	}
	getDir := func(b *builder, rel string) *dirAgg {
		d, ok := b.dirs[rel]
		if !ok {
			d = &dirAgg{children: map[string]struct{}{}}
			b.dirs[rel] = d
		}
		return d
	}

	for _, n := range notes {
		if n.VaultRoot == "" {
			continue
		}
		b := getBuilder(n.VaultRoot)
		b.tree.totalNotes++
		b.tree.totalWords += n.WordCount

		dir := filepath.ToSlash(filepath.Dir(n.RelPath))
		if dir == "." {
			dir = ""
		}
		dir = strings.Trim(dir, "/")
		b.tree.directNotes[dir] = append(b.tree.directNotes[dir], n)
		if dir == "" {
			continue
		}
		b.tree.hasSubfolders = true
		// Walk each ancestor prefix of dir to accumulate recursive note/word counts
		// and parent -> child edges in O(depth).
		cur := ""
		rest := dir
		for rest != "" {
			seg, next, _ := strings.Cut(rest, "/")
			child := seg
			if cur != "" {
				child = cur + "/" + seg
			}
			parentAgg := getDir(b, cur)
			parentAgg.children[child] = struct{}{}
			if cur != "" {
				parentAgg.hasChildren = true
			}
			childAgg := getDir(b, child)
			childAgg.notes++
			childAgg.words += n.WordCount
			cur = child
			rest = next
		}
	}

	trees := make(map[string]*vaultDirTree, len(builders))
	for root, b := range builders {
		for dir, list := range b.tree.directNotes {
			if len(list) > 1 {
				slices.SortFunc(list, func(a, c *NoteMeta) int {
					if a.RelPath != c.RelPath {
						return strings.Compare(a.RelPath, c.RelPath)
					}
					return strings.Compare(a.Path, c.Path)
				})
				b.tree.directNotes[dir] = list
			}
		}
		for parent, agg := range b.dirs {
			if len(agg.children) == 0 {
				continue
			}
			out := make([]SubfolderSummary, 0, len(agg.children))
			for childRel := range agg.children {
				cAgg := b.dirs[childRel]
				name := childRel
				if slash := strings.LastIndexByte(childRel, '/'); slash >= 0 {
					name = childRel[slash+1:]
				}
				out = append(out, SubfolderSummary{
					RelPath:     childRel,
					Name:        name,
					NoteCount:   cAgg.notes,
					WordCount:   cAgg.words,
					HasChildren: cAgg.hasChildren,
				})
			}
			slices.SortFunc(out, func(a, c SubfolderSummary) int {
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name))
			})
			b.tree.childDirs[parent] = out
		}
		trees[root] = b.tree
	}
	return trees
}

func assignShortestUniqueSuffixes(group []*NoteMeta) {
	// Split each note's parent directory (within its vault) into segments.
	segs := make([][]string, len(group))
	maxDepth := 0
	for i, n := range group {
		dir := filepath.ToSlash(filepath.Dir(n.RelPath))
		if dir != "." && dir != "" {
			segs[i] = strings.Split(dir, "/")
			if len(segs[i]) > maxDepth {
				maxDepth = len(segs[i])
			}
		}
	}
	// Precompute suffix frequencies per depth and full-path frequencies in O(G * maxDepth)
	// instead of O(G^2 * maxDepth) for vaults with hundreds of identically named notes.
	suffixCount := make([]map[string]int, maxDepth+1)
	fullCount := make(map[string]int, len(group))
	for depth := 1; depth <= maxDepth; depth++ {
		suffixCount[depth] = make(map[string]int, len(group))
	}
	for i := range group {
		s := segs[i]
		if len(s) == 0 {
			continue
		}
		for depth := 1; depth <= len(s); depth++ {
			cand := strings.Join(s[len(s)-depth:], "/")
			suffixCount[depth][cand]++
			if depth == len(s) {
				fullCount[cand]++
			}
		}
	}
	for i, n := range group {
		if len(segs[i]) == 0 {
			if n.VaultRoot != "" {
				n.Disambiguation = filepath.Base(n.VaultRoot)
			} else {
				n.Disambiguation = filepath.Base(filepath.Dir(n.Path))
			}
			continue
		}
		chosen := ""
		for depth := 1; depth <= len(segs[i]); depth++ {
			cand := strings.Join(segs[i][len(segs[i])-depth:], "/")
			chosen = cand
			if suffixCount[depth][cand] == 1 {
				break
			}
		}
		// If still colliding across different vaults, prefix vault folder name.
		if fullCount[chosen] > 1 && n.VaultRoot != "" {
			chosen = filepath.Base(n.VaultRoot) + "/" + chosen
		}
		n.Disambiguation = chosen
	}
}

func cloneNoteMeta(n *NoteMeta) NoteMeta {
	cp := *n
	cp.Properties = slices.Clone(n.Properties)
	cp.Aliases = slices.Clone(n.Aliases)
	cp.Tags = slices.Clone(n.Tags)
	cp.Wikilinks = slices.Clone(n.Wikilinks)
	cp.Headings = slices.Clone(n.Headings)
	return cp
}

func normalizeScope(vaultScope string) string {
	if strings.TrimSpace(vaultScope) == "" {
		return ""
	}
	if abs, err := normalizeAbsPath(vaultScope); err == nil {
		return abs
	}
	return filepath.Clean(vaultScope)
}

func extractSnippet(body string, pos, matchLen int) string {
	if pos < 0 {
		pos = 0
	}
	if pos > len(body) {
		pos = len(body)
	}
	start := strings.LastIndexByte(body[:pos], '\n')
	if start < 0 {
		start = 0
	} else {
		start++
	}
	tailStart := min(pos+max(matchLen, 0), len(body))
	end := strings.IndexByte(body[tailStart:], '\n')
	if end < 0 {
		end = len(body)
	} else {
		end += tailStart
	}
	line := strings.TrimSpace(body[start:end])
	return truncateUTF8(line, 160)
}
