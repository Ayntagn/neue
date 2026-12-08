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
	"time"

	"github.com/caelyreth/incipit/internal/editor/profile"
)

// SubfolderSummary summarizes an immediate child subfolder inside a vault.
type SubfolderSummary struct {
	RelPath     string
	Name        string
	NoteCount   int
	WordCount   int
	HasChildren bool
}

type compactWikilink struct {
	target       string
	heading      string
	alias        string
	resolvedPath string
	line         int32
}

// indexedNote is the slim permanent representation retained in VaultIndex.notes.
// Heavy fields (Excerpt, Properties, Headings, Wikilink Raw/Context, body) are
// omitted from permanent RAM and hydrated on demand via noteDetailCache.
type indexedNote struct {
	path           string
	vaultRoot      string
	relPath        string
	title          string
	disambiguation string
	folder         string
	breadcrumb     string
	aliases        []string
	tags           []string
	wikilinks      []compactWikilink
	mtimeUnixMilli int64
	pageKey        PageKey
	size           int64
	wordCount      int32
}

func (n *indexedNote) mtime() time.Time {
	if n.mtimeUnixMilli == 0 {
		return time.Time{}
	}
	return time.UnixMilli(n.mtimeUnixMilli)
}

func (n *indexedNote) toLeanNoteMeta() NoteMeta {
	var links []WikilinkRef
	if len(n.wikilinks) > 0 {
		links = make([]WikilinkRef, len(n.wikilinks))
		for i, wl := range n.wikilinks {
			links[i] = WikilinkRef{
				Target:       wl.target,
				Heading:      wl.heading,
				Alias:        wl.alias,
				Line:         int(wl.line),
				ResolvedPath: wl.resolvedPath,
			}
		}
	}
	return NoteMeta{
		Path:           n.path,
		VaultRoot:      n.vaultRoot,
		RelPath:        n.relPath,
		PageKey:        n.pageKey,
		Title:          n.title,
		Disambiguation: n.disambiguation,
		Folder:         n.folder,
		Breadcrumb:     n.breadcrumb,
		Aliases:        slices.Clone(n.aliases),
		Tags:           slices.Clone(n.tags),
		Wikilinks:      links,
		Mtime:          n.mtime(),
		Size:           n.size,
		WordCount:      int(n.wordCount),
	}
}

func compactFromNoteMeta(m *NoteMeta) *indexedNote {
	var links []compactWikilink
	if len(m.Wikilinks) > 0 {
		links = make([]compactWikilink, len(m.Wikilinks))
		for i, wl := range m.Wikilinks {
			links[i] = compactWikilink{
				target:       strings.Clone(wl.Target),
				heading:      strings.Clone(wl.Heading),
				alias:        strings.Clone(wl.Alias),
				resolvedPath: strings.Clone(wl.ResolvedPath),
				line:         int32(wl.Line),
			}
		}
	}
	var mtimeMs int64
	if !m.Mtime.IsZero() {
		mtimeMs = m.Mtime.UnixMilli()
	}
	return &indexedNote{
		path:           strings.Clone(m.Path),
		vaultRoot:      strings.Clone(m.VaultRoot),
		relPath:        strings.Clone(m.RelPath),
		title:          strings.Clone(m.Title),
		disambiguation: strings.Clone(m.Disambiguation),
		folder:         strings.Clone(m.Folder),
		breadcrumb:     strings.Clone(m.Breadcrumb),
		aliases:        cloneStrings(m.Aliases),
		tags:           cloneStrings(m.Tags),
		wikilinks:      links,
		mtimeUnixMilli: mtimeMs,
		pageKey:        m.PageKey,
		size:           m.Size,
		wordCount:      int32(m.WordCount),
	}
}

type fallbackNoteData struct {
	headings []HeadingRef
	body     string
}

type vaultDirTree struct {
	totalNotes    int
	totalWords    int
	hasSubfolders bool
	childDirs     map[string][]SubfolderSummary // parentRel ("" = vault root) -> sorted immediate children
	directNotes   map[string][]*indexedNote     // dirRel ("" = vault root) -> sorted direct notes
}

// noteBucket stores 1+ indexedNote pointers without allocating a slice backing
// array for the common single-note case (~99% of keys).
type noteBucket struct {
	first *indexedNote
	rest  []*indexedNote
}

func (b *noteBucket) add(n *indexedNote) {
	if b.first == nil {
		b.first = n
		return
	}
	b.rest = append(b.rest, n)
}

func addToBucketMap(m map[string]noteBucket, key string, n *indexedNote) {
	b := m[key]
	b.add(n)
	m[key] = b
}

type wikilinkLookup struct {
	byRelNoExt   map[string]noteBucket
	bySuffix     map[string]noteBucket
	byTitleLower map[string]noteBucket
	byAliasLower map[string]noteBucket
}

// VaultIndex indexes Markdown files across mounted vaults and loose files for
// fast search, wikilink resolution, backlinks, unlinked mentions, subfolder
// groups, and knowledge graphs.
type VaultIndex struct {
	mu           sync.RWMutex
	mgr          *Manager
	backend      FastBackend
	notes        map[string]*indexedNote     // normalized absPath -> slim indexed metadata
	fallback     map[string]*fallbackNoteData // only for loose / non-backend notes
	links        wikilinkLookup
	trees        map[string]*vaultDirTree // vaultRoot -> precomputed O(1) directory tree
	indexedRoots map[string]bool          // normalized vaultRoot -> initial scan published
	details      *noteDetailCache         // bounded LRU cache for on-demand heavy note details
}

// NewIndex creates a new VaultIndex associated with mgr (mgr may be nil in
// standalone tests).
func NewIndex(mgr *Manager) *VaultIndex {
	idx := &VaultIndex{
		mgr:          mgr,
		notes:        map[string]*indexedNote{},
		indexedRoots: map[string]bool{},
		details:      newNoteDetailCache(defaultNoteDetailCacheCap),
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
	// Remove stale entries belonging to this vault root.
	for p, n := range idx.notes {
		if n.vaultRoot == absRoot {
			delete(idx.notes, p)
			delete(idx.fallback, p)
		}
	}
	for i := range scanned {
		n := &scanned[i]
		if n.Path == "" {
			continue
		}
		idx.notes[n.Path] = compactFromNoteMeta(n)
		if !usedBackend {
			if idx.fallback == nil {
				idx.fallback = map[string]*fallbackNoteData{}
			}
			idx.fallback[n.Path] = &fallbackNoteData{
				headings: n.Headings,
				body:     n.body,
			}
		}
	}
	if idx.indexedRoots == nil {
		idx.indexedRoots = map[string]bool{}
	}
	idx.indexedRoots[absRoot] = true
	idx.rebuildDerivedLocked()
	details := idx.details
	idx.mu.Unlock()
	if details != nil {
		details.invalidateRoot(absRoot)
	}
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
		if n.vaultRoot == absRoot {
			delete(idx.notes, p)
			delete(idx.fallback, p)
			removed = true
		}
	}
	delete(idx.indexedRoots, absRoot)
	if removed {
		idx.rebuildDerivedLocked()
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		details.invalidateRoot(absRoot)
	}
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
	delete(idx.fallback, oldAbs)
	backend := idx.backend
	details := idx.details
	if newMeta != nil {
		cn := compactFromNoteMeta(newMeta)
		idx.notes[newAbs] = cn
		if !idx.isRootCoveredByBackendLocked(newMeta.VaultRoot) {
			if idx.fallback == nil {
				idx.fallback = map[string]*fallbackNoteData{}
			}
			idx.fallback[newAbs] = &fallbackNoteData{
				headings: newMeta.Headings,
				body:     newMeta.body,
			}
		} else {
			delete(idx.fallback, newAbs)
		}
	}
	idx.rebuildDerivedLocked()
	idx.mu.Unlock()

	if details != nil {
		details.invalidate(oldAbs)
		if newMeta != nil {
			details.put(newAbs, detailFromNoteMeta(newMeta))
		} else {
			details.invalidate(newAbs)
		}
	}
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
	idx.notes[abs] = compactFromNoteMeta(&meta)
	if !idx.isRootCoveredByBackendLocked(vaultRoot) {
		if idx.fallback == nil {
			idx.fallback = map[string]*fallbackNoteData{}
		}
		idx.fallback[abs] = &fallbackNoteData{
			headings: meta.Headings,
			body:     meta.body,
		}
	} else {
		delete(idx.fallback, abs)
	}
	idx.rebuildDerivedLocked()
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		details.put(abs, detailFromNoteMeta(&meta))
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.UpdateAbsPath(abs)
	}
	return nil
}

func (idx *VaultIndex) isRootCoveredByBackendLocked(vaultRoot string) bool {
	if idx.backend == nil || vaultRoot == "" {
		return false
	}
	if lc, ok := idx.backend.(FastBackendLifecycle); ok {
		return lc.HasRoot(vaultRoot)
	}
	return true
}

func detailFromNoteMeta(m *NoteMeta) *noteDetail {
	var mtimeMs int64
	if !m.Mtime.IsZero() {
		mtimeMs = m.Mtime.UnixMilli()
	}
	var links []linkDetail
	if len(m.Wikilinks) > 0 {
		links = make([]linkDetail, len(m.Wikilinks))
		for i, wl := range m.Wikilinks {
			links[i] = linkDetail{
				line:    wl.Line,
				target:  strings.Clone(wl.Target),
				heading: strings.Clone(wl.Heading),
				alias:   strings.Clone(wl.Alias),
				raw:     strings.Clone(wl.Raw),
				context: strings.Clone(wl.Context),
			}
		}
	}
	return &noteDetail{
		mtimeUnixMilli: mtimeMs,
		size:           m.Size,
		excerpt:        strings.Clone(m.Excerpt),
		properties:     cloneFrontmatterProps(m.Properties),
		headings:       cloneHeadings(m.Headings),
		links:          links,
	}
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
		delete(idx.fallback, abs)
		idx.rebuildDerivedLocked()
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		details.invalidate(abs)
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		_ = lc.RemoveAbsPath(abs)
	}
}

// Note returns a hydrated copy of the indexed metadata for absPath (filling
// Excerpt, Properties, Headings, and Wikilink Raw/Context via the bounded LRU
// detail cache).
func (idx *VaultIndex) Note(absPath string) (NoteMeta, bool) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	n, ok := idx.notes[abs]
	if !ok {
		idx.mu.RUnlock()
		return NoteMeta{}, false
	}
	meta := n.toLeanNoteMeta()
	mtimeMs, size := n.mtimeUnixMilli, n.size
	idx.mu.RUnlock()

	if d := idx.getOrLoadDetail(meta.Path, mtimeMs, size); d != nil {
		applyDetailToNoteMeta(&meta, d)
	}
	return meta, true
}

// NoteDetail returns the full hydrated NoteMeta for absPath using the bounded
// LRU detail cache.
func (idx *VaultIndex) NoteDetail(absPath string) (NoteMeta, bool) {
	return idx.Note(absPath)
}

// NoteExcerpt returns the plain-text excerpt for absPath via the bounded LRU
// detail cache.
func (idx *VaultIndex) NoteExcerpt(absPath string) string {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	n, ok := idx.notes[abs]
	var mtimeMs, size int64
	if ok {
		mtimeMs, size = n.mtimeUnixMilli, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeMs, size); d != nil {
		return d.excerpt
	}
	return ""
}

// NoteProperties returns frontmatter properties for absPath via the bounded
// LRU detail cache.
func (idx *VaultIndex) NoteProperties(absPath string) []profile.FrontmatterProp {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	n, ok := idx.notes[abs]
	var mtimeMs, size int64
	if ok {
		mtimeMs, size = n.mtimeUnixMilli, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeMs, size); d != nil {
		return slices.Clone(d.properties)
	}
	return nil
}

// NoteHeadings returns parsed headings for absPath via the bounded LRU detail
// cache.
func (idx *VaultIndex) NoteHeadings(absPath string) []HeadingRef {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	n, ok := idx.notes[abs]
	var mtimeMs, size int64
	if ok {
		mtimeMs, size = n.mtimeUnixMilli, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeMs, size); d != nil {
		return slices.Clone(d.headings)
	}
	return nil
}

// PopulateExcerpts fills missing Excerpt fields on notes via the bounded LRU
// detail cache.
func (idx *VaultIndex) PopulateExcerpts(notes []NoteMeta) {
	idx.populateExcerptsBounded(notes, len(notes))
}

func (idx *VaultIndex) populateExcerptsBounded(notes []NoteMeta, maxDiskReads int) {
	if len(notes) == 0 {
		return
	}
	cache := idx.ensureDetailCache()
	reads := 0
	for i := range notes {
		if notes[i].Excerpt != "" || notes[i].Path == "" {
			continue
		}
		var mtimeMs int64
		if !notes[i].Mtime.IsZero() {
			mtimeMs = notes[i].Mtime.UnixMilli()
		}
		if d, ok := cache.get(notes[i].Path, mtimeMs, notes[i].Size); ok {
			notes[i].Excerpt = d.excerpt
			continue
		}
		if reads >= maxDiskReads {
			continue
		}
		reads++
		if d, err := parseNoteDetail(notes[i].Path); err == nil {
			cache.put(notes[i].Path, d)
			notes[i].Excerpt = d.excerpt
		}
	}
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

// VaultIndexed reports whether the initial scan for vaultRoot has completed
// and been published into VaultIndex. When vaultRoot is empty, it reports
// whether at least one vault has finished indexing.
func (idx *VaultIndex) VaultIndexed(vaultRoot string) bool {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	if scope == "" {
		return len(idx.indexedRoots) > 0
	}
	return idx.indexedRoots[scope]
}

// HasIndexedVault is an alias for VaultIndexed.
func (idx *VaultIndex) HasIndexedVault(vaultRoot string) bool {
	return idx.VaultIndexed(vaultRoot)
}

// SetVaultIndexed explicitly marks vaultRoot as indexed (or clears its indexed
// state when ready is false).
func (idx *VaultIndex) SetVaultIndexed(vaultRoot string, ready bool) {
	scope := normalizeScope(vaultRoot)
	if scope == "" {
		return
	}
	idx.mu.Lock()
	if ready {
		if idx.indexedRoots == nil {
			idx.indexedRoots = map[string]bool{}
		}
		idx.indexedRoots[scope] = true
	} else {
		delete(idx.indexedRoots, scope)
	}
	idx.mu.Unlock()
}

// DirectNotesMeta returns the sorted direct notes inside (vaultRoot, folderRel)
// (folderRel == "" for notes directly in the vault root) using only in-memory
// indexedNote metadata with zero disk I/O, zero excerpt hydration, and zero
// detail LRU cache churn.
func (idx *VaultIndex) DirectNotesMeta(vaultRoot, folderRel string) []NoteMeta {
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
		out[i] = n.toLeanNoteMeta()
	}
	return out
}

// DirectNotes returns the sorted direct notes inside (vaultRoot, folderRel)
// (folderRel == "" for notes directly in the vault root) without scanning or
// cloning the rest of the vault. Excerpts are hydrated on demand via the
// bounded LRU cache (capped to 128 uncached disk reads per call).
func (idx *VaultIndex) DirectNotes(vaultRoot, folderRel string) []NoteMeta {
	out := idx.DirectNotesMeta(vaultRoot, folderRel)
	idx.populateExcerptsBounded(out, 128)
	return out
}

// Notes returns all indexed notes (lean metadata), optionally filtered to
// vaultScope (empty means all mounted vaults and loose files).
func (idx *VaultIndex) Notes(vaultScope string) []NoteMeta {
	scope := normalizeScope(vaultScope)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	out := make([]NoteMeta, 0, len(idx.notes))
	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		out = append(out, n.toLeanNoteMeta())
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
		fromVault = fn.vaultRoot
		fromDir = filepath.ToSlash(filepath.Dir(fn.relPath))
	}

	type candidate struct {
		path  string
		score int
	}
	var best candidate
	considerNote := func(n *indexedNote, baseScore int) {
		score := baseScore
		if fromVault != "" && n.vaultRoot == fromVault {
			score += 10
			if fromDir != "" && filepath.ToSlash(filepath.Dir(n.relPath)) == fromDir {
				score += 5
			}
		}
		if score > best.score || (score == best.score && (best.path == "" || n.path < best.path)) {
			best = candidate{path: n.path, score: score}
		}
	}
	consider := func(b noteBucket, baseScore int) {
		if b.first == nil {
			return
		}
		considerNote(b.first, baseScore)
		for _, n := range b.rest {
			considerNote(n, baseScore)
		}
	}

	// Fast O(1) lookup via precomputed compact maps built in rebuildDerivedLocked.
	// Evaluate every matching tier so same-vault (+10) / same-dir (+5) bonuses
	// rank identically to a full scan.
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
					if scope != "" && n.vaultRoot != scope {
						continue
					}
					if prefix != "" && !relInFolderScope(n.relPath, prefix) {
						continue
					}
					h.Path = n.path
					h.VaultRoot = n.vaultRoot
					h.RelPath = n.relPath
					h.PageKey = n.pageKey
					h.Title = n.title
					h.Disambiguation = n.disambiguation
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
	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		if prefix != "" && !relInFolderScope(n.relPath, prefix) {
			continue
		}
		coveredByBackend := backendActive && n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot))
		score := 0.0
		snippet := ""

		if !coveredByBackend {
			titleLower := strings.ToLower(n.title)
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
		for _, a := range n.aliases {
			al := strings.ToLower(a)
			if al == qLower {
				score += 100
			} else if strings.Contains(al, qLower) {
				score += 55
			}
		}

		for _, tag := range n.tags {
			tl := strings.ToLower(tag)
			if tl == tagNeedle || (tagQuery && strings.HasPrefix(tl, tagNeedle+"/")) {
				score += 80
				snippet = "#" + tag
			} else if strings.Contains(tl, tagNeedle) {
				score += 45
			}
		}

		if !coveredByBackend {
			if strings.Contains(strings.ToLower(n.relPath), qLower) {
				score += 35
			}

			if fb := idx.fallback[n.path]; fb != nil {
				for _, h := range fb.headings {
					if strings.Contains(strings.ToLower(h.Text), qLower) {
						score += 40
						snippet = h.Text
						break
					}
				}

				if bodyPos := strings.Index(strings.ToLower(fb.body), qLower); bodyPos >= 0 {
					score += 25
					snippet = extractSnippet(fb.body, bodyPos, len(q))
				}
			}
		}

		if score > 0 {
			hit := SearchHit{
				Path:           n.path,
				VaultRoot:      n.vaultRoot,
				RelPath:        n.relPath,
				PageKey:        n.pageKey,
				Title:          n.title,
				Disambiguation: n.disambiguation,
				Snippet:        snippet,
				Score:          score,
			}
			if existing, dup := hitByPath[n.path]; !dup || hit.Score > existing.Score {
				hitByPath[n.path] = hit
			}
		}
	}
	idx.mu.RUnlock()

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
	// Lazily hydrate excerpt snippets only for final top hits lacking a snippet.
	for i := range hits {
		if hits[i].Snippet == "" {
			hits[i].Snippet = idx.NoteExcerpt(hits[i].Path)
		}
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
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		fg, ok := byFolder[n.folder]
		if !ok {
			fg = &FolderGroup{
				VaultRoot: n.vaultRoot,
				Name:      n.folder,
				Path:      n.folder,
			}
			byFolder[n.folder] = fg
		}
		fg.Notes = append(fg.Notes, FolderNoteEntry{
			Path:           n.path,
			PageKey:        n.pageKey,
			Title:          n.title,
			Disambiguation: n.disambiguation,
			Breadcrumb:     n.breadcrumb,
			RelPath:        n.relPath,
			Mtime:          n.mtime(),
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
		if n.vaultRoot == "" {
			continue
		}
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		if backendActive && (lc == nil || lc.HasRoot(n.vaultRoot)) {
			continue
		}
		rel := n.relPath
		for pos := strings.LastIndexByte(rel, '/'); pos > 0; pos = strings.LastIndexByte(rel, '/') {
			rel = rel[:pos]
			noteCounts[folderKey{vaultRoot: n.vaultRoot, relPath: rel}]++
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
// all outgoing wikilinks across the index while interning repeated folder,
// breadcrumb, vaultRoot, and tag strings.
func (idx *VaultIndex) rebuildDerivedLocked() {
	nCount := len(idx.notes)
	internPool := make(map[string]string, min(nCount, 512))
	intern := func(s string) string {
		if s == "" {
			return ""
		}
		if cached, ok := internPool[s]; ok {
			return cached
		}
		internPool[s] = s
		return s
	}

	byTitle := make(map[string]noteBucket, nCount)
	lk := wikilinkLookup{
		byRelNoExt:   make(map[string]noteBucket, nCount),
		bySuffix:     make(map[string]noteBucket, nCount/2),
		byTitleLower: byTitle,
		byAliasLower: make(map[string]noteBucket),
	}
	for _, n := range idx.notes {
		n.disambiguation = ""
		n.vaultRoot = intern(n.vaultRoot)
		n.folder = intern(n.folder)
		n.breadcrumb = intern(n.breadcrumb)
		for i, t := range n.tags {
			n.tags[i] = intern(t)
		}

		titleKey := strings.ToLower(n.title)
		addToBucketMap(byTitle, titleKey, n)

		relLower := strings.ToLower(filepath.ToSlash(n.relPath))
		relNoExt := strings.TrimSuffix(strings.TrimSuffix(relLower, ".md"), ".markdown")
		if relNoExt != "" {
			addToBucketMap(lk.byRelNoExt, relNoExt, n)
			// Index every trailing "/seg1/seg2..." suffix containing at least one slash.
			for pos := 0; pos < len(relNoExt); {
				slash := strings.IndexByte(relNoExt[pos:], '/')
				if slash < 0 {
					break
				}
				tail := relNoExt[pos+slash+1:]
				if strings.ContainsRune(tail, '/') {
					addToBucketMap(lk.bySuffix, tail, n)
				}
				pos += slash + 1
			}
		}
		for _, alias := range n.aliases {
			if a := strings.ToLower(alias); a != "" {
				addToBucketMap(lk.byAliasLower, a, n)
			}
		}
	}
	idx.links = lk
	idx.trees = buildVaultDirTrees(idx.notes)
	for _, bucket := range byTitle {
		if len(bucket.rest) == 0 {
			continue
		}
		group := make([]*indexedNote, 0, 1+len(bucket.rest))
		group = append(group, bucket.first)
		group = append(group, bucket.rest...)
		assignShortestUniqueSuffixes(group)
	}

	// Resolve wikilinks on every note.
	for _, n := range idx.notes {
		for i := range n.wikilinks {
			wl := &n.wikilinks[i]
			if resolved, ok := idx.resolveWikilinkLocked(n.path, wl.target); ok {
				wl.resolvedPath = resolved
			} else {
				wl.resolvedPath = ""
			}
		}
	}
}

func buildVaultDirTrees(notes map[string]*indexedNote) map[string]*vaultDirTree {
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
					directNotes: map[string][]*indexedNote{},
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
		if n.vaultRoot == "" {
			continue
		}
		b := getBuilder(n.vaultRoot)
		b.tree.totalNotes++
		b.tree.totalWords += int(n.wordCount)

		dir := filepath.ToSlash(filepath.Dir(n.relPath))
		if dir == "." {
			dir = ""
		}
		dir = strings.Trim(dir, "/")
		b.tree.directNotes[dir] = append(b.tree.directNotes[dir], n)
		if dir == "" {
			continue
		}
		b.tree.hasSubfolders = true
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
			childAgg.words += int(n.wordCount)
			cur = child
			rest = next
		}
	}

	trees := make(map[string]*vaultDirTree, len(builders))
	for root, b := range builders {
		for dir, list := range b.tree.directNotes {
			if len(list) > 1 {
				slices.SortFunc(list, func(a, c *indexedNote) int {
					if a.relPath != c.relPath {
						return strings.Compare(a.relPath, c.relPath)
					}
					return strings.Compare(a.path, c.path)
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

func assignShortestUniqueSuffixes(group []*indexedNote) {
	// Split each note's parent directory (within its vault) into segments.
	segs := make([][]string, len(group))
	maxDepth := 0
	for i, n := range group {
		dir := filepath.ToSlash(filepath.Dir(n.relPath))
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
			if n.vaultRoot != "" {
				n.disambiguation = filepath.Base(n.vaultRoot)
			} else {
				n.disambiguation = filepath.Base(filepath.Dir(n.path))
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
		if fullCount[chosen] > 1 && n.vaultRoot != "" {
			chosen = filepath.Base(n.vaultRoot) + "/" + chosen
		}
		n.disambiguation = chosen
	}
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
