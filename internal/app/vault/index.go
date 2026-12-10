package vault

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/text/tags"
)

// SubfolderSummary summarizes a subfolder inside a vault.
type SubfolderSummary struct {
	RelPath     string
	Name        string
	NoteCount   int
	WordCount   int
	HasChildren bool
}

// VaultSubfolder identifies a folder inside a mounted vault for fast in-memory
// pickers (such as ⌘P) without disk I/O.
type VaultSubfolder struct {
	VaultRoot   string
	VaultName   string
	RelPath     string
	AbsPath     string
	Name        string
	Breadcrumb  string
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
	mtimeUnixNano  int64
	pageKey        PageKey
	size           int64
	fileID         fileIdentity
	wordCount      int32
}

func (n *indexedNote) mtime() time.Time {
	if n.mtimeUnixNano == 0 {
		return time.Time{}
	}
	return time.Unix(0, n.mtimeUnixNano)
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
	var mtimeNs int64
	if !m.Mtime.IsZero() {
		mtimeNs = m.Mtime.UnixNano()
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
		mtimeUnixNano:  mtimeNs,
		pageKey:        m.PageKey,
		size:           m.Size,
		fileID:         m.fileID,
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

func (b *noteBucket) remove(n *indexedNote) {
	if b.first == n {
		if len(b.rest) == 0 {
			b.first = nil
			return
		}
		last := len(b.rest) - 1
		b.first = b.rest[last]
		b.rest[last] = nil
		b.rest = b.rest[:last]
		return
	}
	for i, x := range b.rest {
		if x == n {
			last := len(b.rest) - 1
			b.rest[i] = b.rest[last]
			b.rest[last] = nil
			b.rest = b.rest[:last]
			return
		}
	}
}

func (b noteBucket) forEach(fn func(*indexedNote)) {
	if b.first == nil {
		return
	}
	fn(b.first)
	for _, n := range b.rest {
		fn(n)
	}
}

func addToBucketMap(m map[string]noteBucket, key string, n *indexedNote) {
	b := m[key]
	b.add(n)
	m[key] = b
}

func removeFromBucketMap(m map[string]noteBucket, key string, n *indexedNote) {
	b, ok := m[key]
	if !ok {
		return
	}
	b.remove(n)
	if b.first == nil {
		delete(m, key)
	} else {
		m[key] = b
	}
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
	mu            sync.RWMutex
	mgr           *Manager
	backend       FastBackend
	notes         map[string]*indexedNote      // normalized absPath -> slim indexed metadata
	fallback      map[string]*fallbackNoteData // only for loose / non-backend notes
	links         wikilinkLookup
	tagToNotes    map[string]noteBucket          // lowercased tag -> notes carrying that tag
	backlinks     map[string]noteBucket          // target absPath -> unique source notes linking to it
	dirs          map[string]map[string]struct{} // vaultRoot -> set of exact '/'-separated relDirs (excludes "")
	trees         map[string]*vaultDirTree       // vaultRoot -> precomputed O(1) directory tree
	indexedRoots  map[string]bool                // normalized vaultRoot -> initial scan published
	details       *noteDetailCache               // bounded LRU cache for on-demand heavy note details
	tagSnap       atomic.Pointer[TagSnapshot]
	rev           atomic.Uint64
	noPersistKeys bool // when true, scans allocate in-memory keys without rewriting vaults.json
	rebuildCount  int  // incremented on full rebuildDerivedLocked (for tests)
}

// NewIndex creates a new VaultIndex associated with mgr (mgr may be nil in
// standalone tests).
func NewIndex(mgr *Manager) *VaultIndex {
	idx := &VaultIndex{
		mgr:          mgr,
		notes:        map[string]*indexedNote{},
		dirs:         map[string]map[string]struct{}{},
		indexedRoots: map[string]bool{},
		details:      newNoteDetailCache(defaultNoteDetailCacheCap),
	}
	idx.tagSnap.Store(newEmptyTagSnapshot())
	if mgr != nil {
		mgr.AttachIndex(idx)
	}
	return idx
}

// Rev returns the monotonically increasing revision counter bumped whenever the
// indexed notes or directory structure changes.
func (idx *VaultIndex) Rev() uint64 {
	if idx == nil {
		return 0
	}
	return idx.rev.Load()
}

// SetPersistKeys controls whether index scans and single-file updates persist
// newly allocated PageKeys to vaults.json. Read-only CLI commands should call
// SetPersistKeys(false) (or mgr.SetPersistKeys(false)) to avoid rewriting vaults.json.
func (idx *VaultIndex) SetPersistKeys(persist bool) {
	if idx == nil {
		return
	}
	idx.mu.Lock()
	idx.noPersistKeys = !persist
	idx.mu.Unlock()
}

// PersistKeys reports whether this VaultIndex persists newly allocated PageKeys.
func (idx *VaultIndex) PersistKeys() bool {
	if idx == nil {
		return false
	}
	idx.mu.RLock()
	noPersist := idx.noPersistKeys
	idx.mu.RUnlock()
	if noPersist {
		return false
	}
	if idx.mgr != nil && !idx.mgr.PersistKeys() {
		return false
	}
	return true
}

// SetFastBackend attaches an optional native accelerator (e.g., Rust vaultcore).
func (idx *VaultIndex) SetFastBackend(b FastBackend) {
	idx.mu.Lock()
	defer idx.mu.Unlock()
	idx.backend = b
}

// TrimMemory asks an attached native FastBackend (if any) to release unused
// native allocator pages back to the OS.
func (idx *VaultIndex) TrimMemory() error {
	idx.mu.RLock()
	b := idx.backend
	idx.mu.RUnlock()
	if tm, ok := b.(interface{ TrimMemory() error }); ok {
		return tm.TrimMemory()
	}
	return nil
}

// IndexVault scans all Markdown files under root and updates the index.
func (idx *VaultIndex) IndexVault(root string) error {
	return idx.indexVault(root, false)
}

// IndexMountedVault scans a remembered mount, dropping the result when that
// mount was removed while the scan was in progress.
func (idx *VaultIndex) IndexMountedVault(root string) error {
	return idx.indexVault(root, true)
}

func (idx *VaultIndex) indexVault(root string, mountedOnly bool) error {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		return err
	}
	for {
		var gen uint64
		if idx.mgr != nil {
			idx.mgr.treeMu.RLock()
			gen = idx.mgr.treeGen
			v, mounted := idx.mgr.VaultForPath(absRoot)
			idx.mgr.treeMu.RUnlock()
			if mountedOnly && (!mounted || v.Root != absRoot) {
				return nil
			}
		}
		persistKeys := idx.PersistKeys()
		scanned, dirs, finish, usedBackend, err := idx.scanVault(absRoot)
		if idx.mgr != nil {
			idx.mgr.treeMu.RLock()
			if gen != idx.mgr.treeGen {
				idx.mgr.treeMu.RUnlock()
				if finish != nil {
					finish(false)
				}
				continue
			}
		}
		if err == nil {
			idx.publishVaultScan(absRoot, scanned, dirs, usedBackend, persistKeys, finish)
		}
		if idx.mgr != nil {
			idx.mgr.treeMu.RUnlock()
		}
		return err
	}
}

func (idx *VaultIndex) scanVault(absRoot string) ([]NoteMeta, map[string]struct{}, func(bool), bool, error) {
	info, err := os.Stat(absRoot)
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("vault: stat %s: %w", absRoot, err)
	}
	if !info.IsDir() {
		return nil, nil, nil, false, fmt.Errorf("vault: %s is not a directory", absRoot)
	}

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	dataDir := ""
	if idx.mgr != nil && idx.mgr.DataDir() != "" {
		if dd, derr := normalizeAbsPath(idx.mgr.DataDir()); derr == nil {
			dataDir = dd
		}
	}

	var scanned []NoteMeta
	scannedDirs := map[string]struct{}{}
	if backend != nil {
		var finish func(bool)
		var scanErr error
		if native, ok := backend.(*NativeFastBackend); ok {
			scanned, finish, scanErr = native.stageVaultScan(absRoot)
		} else {
			scanned, scanErr = backend.ScanVault(absRoot)
		}
		if scanErr == nil {
			return scanned, scanVaultDirs(absRoot, dataDir), finish, true, nil
		}
	}

	err = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		cleanPath := filepath.Clean(path)
		if dataDir != "" && cleanPath == dataDir {
			if d.IsDir() {
				return filepath.SkipDir
			}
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
		if d.IsDir() {
			if rel != "." && d.Type()&os.ModeSymlink == 0 {
				if normRel := normalizeRelDir(rel); normRel != "" {
					scannedDirs[normRel] = struct{}{}
				}
			}
			return nil
		}
		if !isMarkdownFile(d.Name()) {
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
		return nil, nil, nil, false, err
	}
	return scanned, scannedDirs, nil, false, nil
}

func (idx *VaultIndex) publishVaultScan(absRoot string, scanned []NoteMeta, scannedDirs map[string]struct{}, usedBackend, persistKeys bool, finish func(bool)) {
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
		if keys, kerr := idx.mgr.ensureNoteKeys(missingKeyPaths, persistKeys); kerr == nil {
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
	if finish != nil {
		finish(true)
	}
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
	if idx.dirs == nil {
		idx.dirs = map[string]map[string]struct{}{}
	}
	idx.dirs[absRoot] = scannedDirs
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
	if len(idx.dirs[absRoot]) > 0 {
		removed = true
	}
	delete(idx.dirs, absRoot)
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
			key = idx.mgr.pageKeyForPath(newAbs, idx.PersistKeys())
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
		if cn.vaultRoot != "" {
			if parentRel := normalizeRelDir(filepath.Dir(cn.relPath)); parentRel != "" {
				idx.addDirRelWithAncestorsLocked(cn.vaultRoot, parentRel)
			}
		}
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
// When updating an existing note whose title, aliases, relPath, and vaultRoot
// are unchanged, it performs an O(links + tags + folder_depth) incremental
// patch instead of rebuilding derived structures across the entire vault.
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
		key = idx.mgr.pageKeyForPath(abs, idx.PersistKeys())
	}

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	var meta NoteMeta
	backendUpdated := false
	if updater, ok := backend.(FastBackendNoteUpdater); ok {
		if m, handled, uerr := updater.UpdateAbsPathMeta(abs, key); handled {
			if uerr != nil {
				return uerr
			}
			meta = m
			vaultRoot = m.VaultRoot
			backendUpdated = true
		}
	}
	if !backendUpdated {
		m, serr := scanMarkdownFile(abs, vaultRoot, key)
		if serr != nil {
			return serr
		}
		meta = m
	}

	cn := compactFromNoteMeta(&meta)

	idx.mu.Lock()
	old, existed := idx.notes[abs]
	canIncremental := existed && old != nil &&
		idx.links.byTitleLower != nil &&
		old.vaultRoot == cn.vaultRoot &&
		old.relPath == cn.relPath &&
		old.title == cn.title &&
		slices.Equal(old.aliases, cn.aliases)

	if canIncremental {
		idx.updateNoteIncrementalLocked(old, cn)
	} else {
		idx.notes[abs] = cn
		if cn.vaultRoot != "" {
			if parentRel := normalizeRelDir(filepath.Dir(cn.relPath)); parentRel != "" {
				idx.addDirRelWithAncestorsLocked(cn.vaultRoot, parentRel)
			}
		}
	}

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

	if !canIncremental {
		idx.rebuildDerivedLocked()
	}
	backend = idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		details.put(abs, detailFromNoteMeta(&meta))
	}
	if !backendUpdated {
		if lc, ok := backend.(FastBackendLifecycle); ok {
			_ = lc.UpdateAbsPath(abs)
		}
	}
	return nil
}

// updateNoteIncrementalLocked patches an existing indexedNote in place when its
// identity/title/aliases/path are unchanged, updating only its outgoing
// wikilinks, backlinks delta, tag inverted index delta, and folder tree word
// count delta in O(links + tags + folder_depth).
func (idx *VaultIndex) updateNoteIncrementalLocked(old, updated *indexedNote) {
	oldWordCount := old.wordCount
	oldTags := old.tags
	oldWikilinks := old.wikilinks

	// Update mutable metadata in place so all existing pointers in idx.links,
	// idx.trees, idx.tagToNotes, and idx.backlinks remain valid.
	old.mtimeUnixNano = updated.mtimeUnixNano
	old.size = updated.size
	old.fileID = updated.fileID
	old.wordCount = updated.wordCount
	if updated.pageKey != 0 {
		old.pageKey = updated.pageKey
	}
	old.tags = updated.tags
	old.wikilinks = updated.wikilinks

	// 1. Resolve outgoing wikilinks and intern resolvedPath to target note's path.
	for i := range old.wikilinks {
		wl := &old.wikilinks[i]
		if resolved, ok := idx.resolveWikilinkLocked(old.path, wl.target); ok {
			wl.resolvedPath = resolved
		} else {
			wl.resolvedPath = ""
		}
	}

	// 2. Patch idx.backlinks by diffing old vs new unique non-self resolved targets.
	if idx.backlinks == nil {
		idx.backlinks = map[string]noteBucket{}
	}
	var oldTargets map[string]struct{}
	for _, wl := range oldWikilinks {
		if wl.resolvedPath != "" && wl.resolvedPath != old.path {
			if oldTargets == nil {
				oldTargets = make(map[string]struct{}, len(oldWikilinks))
			}
			oldTargets[wl.resolvedPath] = struct{}{}
		}
	}
	var newTargets map[string]struct{}
	for _, wl := range old.wikilinks {
		if wl.resolvedPath != "" && wl.resolvedPath != old.path {
			if newTargets == nil {
				newTargets = make(map[string]struct{}, len(old.wikilinks))
			}
			newTargets[wl.resolvedPath] = struct{}{}
		}
	}
	for t := range oldTargets {
		if _, kept := newTargets[t]; !kept {
			removeFromBucketMap(idx.backlinks, t, old)
		}
	}
	for t := range newTargets {
		if _, had := oldTargets[t]; !had {
			addToBucketMap(idx.backlinks, t, old)
		}
	}

	// 3. Patch idx.tagToNotes by diffing old vs new canonicalized tags.
	if !slices.Equal(oldTags, old.tags) {
		if idx.tagToNotes == nil {
			idx.tagToNotes = map[string]noteBucket{}
		}
		oldTagCounts := make(map[string]int, len(oldTags))
		for _, t := range oldTags {
			if tl := canonicalTagKeyOrFold(t); tl != "" {
				oldTagCounts[tl]++
			}
		}
		newTagCounts := make(map[string]int, len(old.tags))
		for _, t := range old.tags {
			if tl := canonicalTagKeyOrFold(t); tl != "" {
				newTagCounts[tl]++
			}
		}
		for tl, oldCnt := range oldTagCounts {
			newCnt := newTagCounts[tl]
			for d := oldCnt - newCnt; d > 0; d-- {
				removeFromBucketMap(idx.tagToNotes, tl, old)
			}
		}
		for tl, newCnt := range newTagCounts {
			oldCnt := oldTagCounts[tl]
			for d := newCnt - oldCnt; d > 0; d-- {
				addToBucketMap(idx.tagToNotes, tl, old)
			}
		}
	}

	// 4. Patch vault directory tree word count delta in O(folder_depth).
	wordDelta := int(old.wordCount) - int(oldWordCount)
	if wordDelta != 0 && old.vaultRoot != "" {
		if t := idx.trees[old.vaultRoot]; t != nil {
			t.totalWords += wordDelta
			dir := normalizeRelDir(filepath.Dir(old.relPath))
			if dir != "" {
				cur := ""
				rest := dir
				for rest != "" {
					seg, next, _ := strings.Cut(rest, "/")
					child := seg
					if cur != "" {
						child = cur + "/" + seg
					}
					if children := t.childDirs[cur]; len(children) > 0 {
						for i := range children {
							if children[i].RelPath == child {
								children[i].WordCount += wordDelta
								break
							}
						}
					}
					cur = child
					rest = next
				}
			}
		}
	}

	idx.publishTagSnapshotLocked()
	idx.rev.Add(1)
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
	var mtimeNs int64
	if !m.Mtime.IsZero() {
		mtimeNs = m.Mtime.UnixNano()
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
		mtimeUnixNano: mtimeNs,
		size:          m.Size,
		excerpt:       strings.Clone(m.Excerpt),
		properties:    cloneFrontmatterProps(m.Properties),
		headings:      cloneHeadings(m.Headings),
		links:         links,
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
	mtimeNs, size := n.mtimeUnixNano, n.size
	idx.mu.RUnlock()

	if d := idx.getOrLoadDetail(meta.Path, mtimeNs, size); d != nil {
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
	var mtimeNs, size int64
	if ok {
		mtimeNs, size = n.mtimeUnixNano, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeNs, size); d != nil {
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
	var mtimeNs, size int64
	if ok {
		mtimeNs, size = n.mtimeUnixNano, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeNs, size); d != nil {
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
	var mtimeNs, size int64
	if ok {
		mtimeNs, size = n.mtimeUnixNano, n.size
	}
	idx.mu.RUnlock()
	if d := idx.getOrLoadDetail(abs, mtimeNs, size); d != nil {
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
		var mtimeNs int64
		if !notes[i].Mtime.IsZero() {
			mtimeNs = notes[i].Mtime.UnixNano()
		}
		if d, ok := cache.get(notes[i].Path, mtimeNs, notes[i].Size); ok {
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

// normalizeRelDir normalizes path separators and root markers (".") while
// preserving any leading or trailing whitespace in actual folder names.
func normalizeRelDir(rel string) string {
	if rel == "" {
		return ""
	}
	s := filepath.ToSlash(rel)
	s = strings.TrimPrefix(s, "./")
	s = strings.Trim(s, "/")
	if s == "." {
		return ""
	}
	return s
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

// NoteCount returns the size of the corpus, including loose notes.
func (idx *VaultIndex) NoteCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.notes)
}

// rebuildDerivedLocked recomputes title collision disambiguations, inverted
// wikilink/tag/backlink lookups, and directory trees while interning repeated
// folder, breadcrumb, vaultRoot, and tag strings.
func (idx *VaultIndex) rebuildDerivedLocked() {
	idx.rebuildCount++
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
	tagToNotes := make(map[string]noteBucket, min(nCount, 256))
	for _, n := range idx.notes {
		n.disambiguation = ""
		n.vaultRoot = intern(n.vaultRoot)
		n.folder = intern(n.folder)
		n.breadcrumb = intern(n.breadcrumb)
		for i, t := range n.tags {
			n.tags[i] = intern(t)
			if tl := canonicalTagKeyOrFold(n.tags[i]); tl != "" {
				addToBucketMap(tagToNotes, intern(tl), n)
			}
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
	idx.tagToNotes = tagToNotes
	idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
	for _, bucket := range byTitle {
		if len(bucket.rest) == 0 {
			continue
		}
		group := make([]*indexedNote, 0, 1+len(bucket.rest))
		group = append(group, bucket.first)
		group = append(group, bucket.rest...)
		assignShortestUniqueSuffixes(group)
	}

	// Resolve wikilinks on every note (interning resolvedPath to target note's
	// path string) and populate the inverted backlinks index.
	backlinks := make(map[string]noteBucket, nCount/4)
	for _, n := range idx.notes {
		if len(n.wikilinks) == 0 {
			continue
		}
		var prevTarget string
		var seenTargets map[string]struct{}
		for i := range n.wikilinks {
			wl := &n.wikilinks[i]
			if resolved, ok := idx.resolveWikilinkLocked(n.path, wl.target); ok {
				wl.resolvedPath = resolved
				if resolved != n.path {
					if prevTarget == "" {
						prevTarget = resolved
						addToBucketMap(backlinks, resolved, n)
					} else if resolved != prevTarget {
						if seenTargets == nil {
							seenTargets = map[string]struct{}{prevTarget: {}}
						}
						if _, dup := seenTargets[resolved]; !dup {
							seenTargets[resolved] = struct{}{}
							addToBucketMap(backlinks, resolved, n)
						}
					}
				}
			} else {
				wl.resolvedPath = ""
			}
		}
	}
	idx.backlinks = backlinks
	idx.publishTagSnapshotLocked()
	idx.rev.Add(1)
}

func canonicalTagKeyOrFold(raw string) string {
	if k, ok := tags.Canon(strings.TrimSpace(raw)); ok {
		return k
	}
	return tags.FoldKey(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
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
