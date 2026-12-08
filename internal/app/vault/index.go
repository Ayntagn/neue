package vault

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// VaultIndex indexes Markdown files across mounted vaults and loose files for
// fast search, wikilink resolution, backlinks, unlinked mentions, subfolder
// groups, and knowledge graphs.
type VaultIndex struct {
	mu      sync.RWMutex
	mgr     *Manager
	backend FastBackend
	notes   map[string]*NoteMeta // normalized absPath -> meta
}

// NewIndex creates a new VaultIndex associated with mgr (mgr may be nil in
// standalone tests).
func NewIndex(mgr *Manager) *VaultIndex {
	return &VaultIndex{
		mgr:   mgr,
		notes: map[string]*NoteMeta{},
	}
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

	for p, n := range idx.notes {
		relLower := strings.ToLower(n.RelPath)
		relNoExt := strings.TrimSuffix(strings.TrimSuffix(relLower, ".md"), ".markdown")
		titleLower := strings.ToLower(n.Title)

		score := 0
		switch {
		case relLower == tLower || relNoExt == tStemLower:
			score = 100
		case strings.Contains(tStemLower, "/") && strings.HasSuffix(relNoExt, "/"+tStemLower):
			score = 90
		case !strings.Contains(tStemLower, "/") && titleLower == tStemLower:
			score = 80
		default:
			for _, alias := range n.Aliases {
				if strings.ToLower(alias) == tStemLower {
					score = 60
					break
				}
			}
		}
		if score == 0 {
			continue
		}
		// Prefer notes in the same vault and same directory.
		if fromVault != "" && n.VaultRoot == fromVault {
			score += 10
			if fromDir != "" && filepath.ToSlash(filepath.Dir(n.RelPath)) == fromDir {
				score += 5
			}
		}
		if score > best.score || (score == best.score && (best.path == "" || p < best.path)) {
			best = candidate{path: p, score: score}
		}
	}
	if best.path == "" {
		return "", false
	}
	return best.path, true
}

// Search performs ranked search over titles, aliases, tags, headings, paths,
// and body content, merging FastBackend mounted-root hits with Go-indexed
// loose files, fallback vaults, tags, and frontmatter aliases so loose notes
// are never suppressed and unmounted/renamed notes never linger.
func (idx *VaultIndex) Search(query, vaultScope string, limit int) []SearchHit {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	scope := normalizeScope(vaultScope)

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	hitByPath := map[string]SearchHit{}
	backendActive := false
	var lc FastBackendLifecycle
	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		if scope == "" || lc == nil || lc.HasRoot(scope) {
			if bHits, err := backend.Search(q, scope, limit); err == nil {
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

// rebuildDerivedLocked recomputes title collision disambiguations and resolves
// all outgoing wikilinks across the index.
func (idx *VaultIndex) rebuildDerivedLocked() {
	// 1. Group notes by case-insensitive title for collision disambiguation.
	byTitle := map[string][]*NoteMeta{}
	for _, n := range idx.notes {
		n.Disambiguation = ""
		k := strings.ToLower(n.Title)
		byTitle[k] = append(byTitle[k], n)
	}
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

func assignShortestUniqueSuffixes(group []*NoteMeta) {
	// Split each note's parent directory (within its vault) into segments.
	segs := make([][]string, len(group))
	for i, n := range group {
		dir := filepath.ToSlash(filepath.Dir(n.RelPath))
		if dir != "." && dir != "" {
			segs[i] = strings.Split(dir, "/")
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
			unique := true
			for j := range group {
				if i == j {
					continue
				}
				if len(segs[j]) >= depth && strings.Join(segs[j][len(segs[j])-depth:], "/") == cand {
					unique = false
					break
				}
			}
			chosen = cand
			if unique {
				break
			}
		}
		// If still colliding across different vaults, prefix vault folder name.
		stillDup := false
		for j := range group {
			if i != j && len(segs[j]) == len(segs[i]) && strings.Join(segs[j], "/") == chosen {
				stillDup = true
				break
			}
		}
		if stillDup && n.VaultRoot != "" {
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
