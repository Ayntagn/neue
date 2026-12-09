package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/text/tags"
	"golang.org/x/text/unicode/norm"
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

// scanVaultDirs collects all non-ignored, non-symlink subdirectories under
// absRoot as exact '/'-separated relative paths (excluding root "").
func scanVaultDirs(absRoot, dataDir string) map[string]struct{} {
	dirs := map[string]struct{}{}
	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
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
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil || rel == "." {
			return nil
		}
		if ignoreVaultPath(rel, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if normRel := normalizeRelDir(rel); normRel != "" {
				dirs[normRel] = struct{}{}
			}
		}
		return nil
	})
	return dirs
}

func (idx *VaultIndex) addDirRelWithAncestorsLocked(vaultRoot, relDir string) bool {
	if vaultRoot == "" {
		return false
	}
	dir := normalizeRelDir(relDir)
	if dir == "" || dir == ".." || strings.HasPrefix(dir, "../") || ignoreVaultPath(dir, true) {
		return false
	}
	if idx.dirs == nil {
		idx.dirs = map[string]map[string]struct{}{}
	}
	set := idx.dirs[vaultRoot]
	if set == nil {
		set = map[string]struct{}{}
		idx.dirs[vaultRoot] = set
	}
	added := false
	cur := ""
	rest := dir
	for rest != "" {
		seg, next, _ := strings.Cut(rest, "/")
		if seg == "" {
			rest = next
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if _, ok := set[cur]; !ok {
			set[cur] = struct{}{}
			added = true
		}
		rest = next
	}
	return added
}

func (idx *VaultIndex) vaultRootForAbs(absPath string) string {
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(absPath); ok {
			return v.Root
		}
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.vaultRootForAbsLocked(absPath)
}

func (idx *VaultIndex) vaultRootForAbsLocked(absPath string) string {
	best := ""
	consider := func(root string) {
		if root != "" && pathWithin(absPath, root) && len(root) > len(best) {
			best = root
		}
	}
	for r := range idx.indexedRoots {
		consider(r)
	}
	for r := range idx.dirs {
		consider(r)
	}
	for r := range idx.trees {
		consider(r)
	}
	return best
}

// AddDir registers absDir and any missing ancestor directories under its
// mounted vault root, refreshing directory trees and bumping Rev.
func (idx *VaultIndex) AddDir(absDir string) {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		return
	}
	vaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(abs); ok {
			vaultRoot = v.Root
		}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	if vaultRoot == "" {
		vaultRoot = idx.vaultRootForAbsLocked(abs)
	}
	if vaultRoot == "" {
		return
	}
	rel, err := filepath.Rel(vaultRoot, abs)
	if err != nil {
		return
	}
	normRel := normalizeRelDir(rel)
	if normRel == "" || normRel == ".." || strings.HasPrefix(normRel, "../") || ignoreVaultPath(normRel, true) {
		return
	}
	added := idx.addDirRelWithAncestorsLocked(vaultRoot, normRel)
	if added || idx.trees[vaultRoot] == nil {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
}

// ApplyDirRemoval discards delayed removal hints for a path that is present
// again and fences scans that started before a real removal.
func (idx *VaultIndex) ApplyDirRemoval(absDir string) bool {
	if idx.mgr != nil {
		idx.mgr.treeMu.Lock()
		defer idx.mgr.treeMu.Unlock()
	}
	info, err := os.Stat(absDir)
	if err == nil && info.IsDir() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if idx.mgr != nil {
		idx.mgr.treeGen++
	}
	idx.RemoveDirTree(absDir)
	return true
}

// RemoveDirTree removes absDir and all descendant directories and notes using
// strict path-boundary matching, refreshing trees, bumping Rev, and removing
// descendant notes from any attached FastBackend.
func (idx *VaultIndex) RemoveDirTree(absDir string) {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		abs = filepath.Clean(absDir)
	}
	vaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(abs); ok {
			vaultRoot = v.Root
		}
	}

	idx.mu.Lock()
	if vaultRoot == "" {
		vaultRoot = idx.vaultRootForAbsLocked(abs)
	}
	rel := ""
	if vaultRoot != "" {
		if r, rerr := filepath.Rel(vaultRoot, abs); rerr == nil {
			rel = normalizeRelDir(r)
		}
	}

	dirsRemoved := false
	if vaultRoot != "" && rel != "" && rel != ".." && !strings.HasPrefix(rel, "../") {
		if set := idx.dirs[vaultRoot]; len(set) > 0 {
			relPrefix := rel + "/"
			for d := range set {
				if d == rel || strings.HasPrefix(d, relPrefix) {
					delete(set, d)
					dirsRemoved = true
				}
			}
		}
	}

	var removedNotes []string
	for p := range idx.notes {
		if hasPathPrefix(p, abs) {
			delete(idx.notes, p)
			delete(idx.fallback, p)
			removedNotes = append(removedNotes, p)
		}
	}

	if len(removedNotes) > 0 {
		idx.rebuildDerivedLocked()
	} else if dirsRemoved {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		for _, p := range removedNotes {
			details.invalidate(p)
		}
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		for _, p := range removedNotes {
			_ = lc.RemoveAbsPath(p)
		}
	}
}

// RenameDirPrefix updates all tracked directories and notes under oldAbsDir to
// newAbsDir using strict path-boundary matching, refreshes derived structures
// and any attached FastBackend, and returns the moved note path pairs.
func (idx *VaultIndex) RenameDirPrefix(oldAbsDir, newAbsDir string) []PathPair {
	oldAbs, err := normalizeAbsPath(oldAbsDir)
	if err != nil {
		oldAbs = filepath.Clean(oldAbsDir)
	}
	newAbs, err := normalizeAbsPath(newAbsDir)
	if err != nil {
		newAbs = filepath.Clean(newAbsDir)
	}
	if oldAbs == newAbs {
		return nil
	}

	oldVaultRoot := ""
	newVaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(oldAbs); ok {
			oldVaultRoot = v.Root
		}
		if v, ok := idx.mgr.VaultForPath(newAbs); ok {
			newVaultRoot = v.Root
		}
	}

	oldPrefix := oldAbs + string(filepath.Separator)

	idx.mu.Lock()
	if oldVaultRoot == "" {
		oldVaultRoot = idx.vaultRootForAbsLocked(oldAbs)
	}
	if newVaultRoot == "" {
		newVaultRoot = idx.vaultRootForAbsLocked(newAbs)
	}

	oldRel := ""
	if oldVaultRoot != "" {
		if r, rerr := filepath.Rel(oldVaultRoot, oldAbs); rerr == nil {
			oldRel = normalizeRelDir(r)
		}
	}
	newRel := ""
	if newVaultRoot != "" {
		if r, rerr := filepath.Rel(newVaultRoot, newAbs); rerr == nil {
			newRel = normalizeRelDir(r)
		}
	}

	dirsChanged := false
	if oldVaultRoot != "" && oldRel != "" && oldRel != ".." && !strings.HasPrefix(oldRel, "../") {
		if set := idx.dirs[oldVaultRoot]; len(set) > 0 {
			oldRelPrefix := oldRel + "/"
			var matched []string
			for d := range set {
				if d == oldRel || strings.HasPrefix(d, oldRelPrefix) {
					matched = append(matched, d)
				}
			}
			for _, d := range matched {
				delete(set, d)
				dirsChanged = true
			}
			if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
				if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
					dirsChanged = true
				}
				for _, d := range matched {
					tail := strings.TrimPrefix(d, oldRel)
					if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel+tail) {
						dirsChanged = true
					}
				}
			}
		} else if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
			if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
				dirsChanged = true
			}
		}
	} else if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
		if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
			dirsChanged = true
		}
	}

	type movedNote struct {
		oldPath string
		newPath string
		note    *indexedNote
		fb      *fallbackNoteData
	}
	var toMove []movedNote
	for p, n := range idx.notes {
		if !strings.HasPrefix(p, oldPrefix) {
			continue
		}
		tail := p[len(oldPrefix):]
		newNotePath := filepath.Join(newAbs, tail)
		toMove = append(toMove, movedNote{
			oldPath: p,
			newPath: newNotePath,
			note:    n,
			fb:      idx.fallback[p],
		})
	}
	for _, mv := range toMove {
		delete(idx.notes, mv.oldPath)
		delete(idx.fallback, mv.oldPath)
	}
	moved := make([]PathPair, 0, len(toMove))
	for _, mv := range toMove {
		n := mv.note
		n.path = mv.newPath
		n.vaultRoot = newVaultRoot
		if newVaultRoot != "" {
			if r, rerr := filepath.Rel(newVaultRoot, mv.newPath); rerr == nil {
				n.relPath = filepath.ToSlash(r)
				dir := filepath.ToSlash(filepath.Dir(r))
				if dir != "." && dir != "" {
					parts := strings.Split(dir, "/")
					n.folder = parts[0]
					n.breadcrumb = strings.Join(parts, " / ")
					idx.addDirRelWithAncestorsLocked(newVaultRoot, dir)
				} else {
					n.folder = ""
					n.breadcrumb = ""
				}
			} else {
				n.relPath = filepath.Base(mv.newPath)
				n.folder = ""
				n.breadcrumb = ""
			}
		} else {
			n.relPath = filepath.Base(mv.newPath)
			n.folder = ""
			n.breadcrumb = ""
		}
		idx.notes[mv.newPath] = n
		if mv.fb != nil {
			if idx.fallback == nil {
				idx.fallback = map[string]*fallbackNoteData{}
			}
			idx.fallback[mv.newPath] = mv.fb
		}
		moved = append(moved, PathPair{Old: mv.oldPath, New: mv.newPath})
	}
	slices.SortFunc(moved, func(a, b PathPair) int {
		return strings.Compare(a.Old, b.Old)
	})

	if len(moved) > 0 {
		idx.rebuildDerivedLocked()
	} else if dirsChanged {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		for _, pair := range moved {
			details.invalidate(pair.Old)
			details.invalidate(pair.New)
		}
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		for _, pair := range moved {
			_ = lc.RenamePath(pair.Old, pair.New)
		}
	}
	return moved
}

// AllSubfolders returns all known subfolders in vaultRoot (or across all
// indexed vaults when vaultRoot == ""), sorted by case-folded relative path.
func (idx *VaultIndex) AllSubfolders(vaultRoot string) []SubfolderSummary {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	var out []SubfolderSummary
	collectTree := func(t *vaultDirTree) {
		if t == nil {
			return
		}
		for _, list := range t.childDirs {
			out = append(out, list...)
		}
	}
	if scope != "" {
		collectTree(idx.trees[scope])
	} else {
		for _, t := range idx.trees {
			collectTree(t)
		}
	}
	slices.SortFunc(out, func(a, b SubfolderSummary) int {
		al, bl := strings.ToLower(a.RelPath), strings.ToLower(b.RelPath)
		if al != bl {
			return strings.Compare(al, bl)
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out
}

// AllVaultSubfolders returns every known folder across all indexed vaults in
// memory (0 disk I/O) with vault attribution for fast pickers such as ⌘P.
func (idx *VaultIndex) AllVaultSubfolders() []VaultSubfolder {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	var out []VaultSubfolder
	for root, t := range idx.trees {
		if t == nil || root == "" {
			continue
		}
		vaultName := filepath.Base(root)
		for _, list := range t.childDirs {
			for _, sub := range list {
				breadcrumb := ""
				if slash := strings.LastIndexByte(sub.RelPath, '/'); slash >= 0 {
					breadcrumb = strings.Join(strings.Split(sub.RelPath[:slash], "/"), " / ")
				}
				out = append(out, VaultSubfolder{
					VaultRoot:   root,
					VaultName:   vaultName,
					RelPath:     sub.RelPath,
					AbsPath:     filepath.Join(root, filepath.FromSlash(sub.RelPath)),
					Name:        sub.Name,
					Breadcrumb:  breadcrumb,
					NoteCount:   sub.NoteCount,
					WordCount:   sub.WordCount,
					HasChildren: sub.HasChildren,
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b VaultSubfolder) int {
		av, bv := strings.ToLower(a.VaultName), strings.ToLower(b.VaultName)
		if av != bv {
			return strings.Compare(av, bv)
		}
		if a.VaultRoot != b.VaultRoot {
			return strings.Compare(a.VaultRoot, b.VaultRoot)
		}
		ar, br := strings.ToLower(a.RelPath), strings.ToLower(b.RelPath)
		if ar != br {
			return strings.Compare(ar, br)
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out
}

// CanonicalizeDirPath resolves relDir segment-by-segment against indexed
// directories in vaultRoot using NFC normalization and case-insensitive
// matching (strings.EqualFold). When every segment matches an existing folder,
// it returns (realDiskCasingRel, true, ""). Otherwise it returns ("", false,
// fuzzyBest), where fuzzyBest is the closest existing folder in vaultRoot (or
// "" if none matches well).
func (idx *VaultIndex) CanonicalizeDirPath(vaultRoot, relDir string) (resolvedRel string, exact bool, fuzzyBest string) {
	scope := normalizeScope(vaultRoot)
	target := normalizeRelDir(relDir)
	if target == "" {
		return "", true, ""
	}

	idx.mu.RLock()
	t := idx.trees[scope]
	if t == nil {
		idx.mu.RUnlock()
		return "", false, ""
	}

	// 1. Segment-by-segment NFC + case-insensitive exact match.
	segs := strings.Split(target, "/")
	cur := ""
	allMatched := true
	for _, seg := range segs {
		children := t.childDirs[cur]
		if len(children) == 0 {
			allMatched = false
			break
		}
		matchedRel := ""
		exactCase := false
		for _, child := range children {
			if child.Name == seg {
				matchedRel = child.RelPath
				break
			}
			cName := child.Name
			if !norm.NFC.IsNormalString(cName) {
				cName = norm.NFC.String(cName)
			}
			if cName == norm.NFC.String(seg) {
				matchedRel = child.RelPath
				exactCase = true
				continue
			}
			if strings.EqualFold(cName, norm.NFC.String(seg)) && !exactCase {
				if matchedRel == "" || child.RelPath < matchedRel {
					matchedRel = child.RelPath
				}
			}
		}
		if matchedRel == "" {
			allMatched = false
			break
		}
		cur = matchedRel
	}
	if allMatched {
		idx.mu.RUnlock()
		return cur, true, ""
	}

	// 2. Collect all candidate folders in this vault for fuzzy matching.
	var candidates []SubfolderSummary
	for _, list := range t.childDirs {
		candidates = append(candidates, list...)
	}
	idx.mu.RUnlock()

	if len(candidates) == 0 {
		return "", false, ""
	}

	qLower := strings.ToLower(target)
	qRunes := []rune(qLower)
	var qSegs []string
	for _, s := range strings.Split(qLower, "/") {
		if s != "" {
			qSegs = append(qSegs, s)
		}
	}

	bestRel := ""
	bestScore := 0
	for _, c := range candidates {
		cRelNFC := norm.NFC.String(c.RelPath)
		cNameNFC := norm.NFC.String(c.Name)
		cRelLower := strings.ToLower(cRelNFC)
		cNameLower := strings.ToLower(cNameNFC)

		score := 0
		if s, ok := scoreFolderCandidate(cRelLower, cNameLower, qLower, qRunes, qSegs); ok {
			// Reject weak accidental 1-char or low-signal subsequence noise.
			if s >= 300 || (len(qRunes) >= 2 && s >= 160) {
				score = s
			}
		}

		// Also evaluate Damerau-Levenshtein typo similarity on path and leaf name.
		if len(qRunes) >= 3 {
			if simScore := typoMatchScore(qRunes, []rune(cRelLower)); simScore > score {
				score = simScore
			}
			if !strings.ContainsRune(qLower, '/') {
				if simScore := typoMatchScore(qRunes, []rune(cNameLower)); simScore > score {
					score = simScore
				}
			}
		}

		if score > bestScore || (score > 0 && score == bestScore && (bestRel == "" || c.RelPath < bestRel)) {
			bestScore = score
			bestRel = c.RelPath
		}
	}

	return "", false, bestRel
}

func typoMatchScore(query, cand []rune) int {
	maxLen := max(len(query), len(cand))
	minLen := min(len(query), len(cand))
	if maxLen == 0 || minLen < 3 {
		return 0
	}
	maxDist := max(1, minLen/3)
	if len(query)-len(cand) > maxDist || len(cand)-len(query) > maxDist {
		return 0
	}
	dist := damerauLevenshtein(query, cand)
	if dist > maxDist {
		return 0
	}
	// Similarity in [0.6, 1.0) maps to scores [260, 520].
	sim := float64(maxLen-dist) / float64(maxLen)
	if sim < 0.6 {
		return 0
	}
	return 200 + int(sim*320) - dist*25
}

func damerauLevenshtein(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := min(d[i-1][j]+1, min(d[i][j-1]+1, d[i-1][j-1]+cost))
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				if tr := d[i-2][j-2] + 1; tr < m {
					m = tr
				}
			}
			d[i][j] = m
		}
	}
	return d[la][lb]
}

// subtreeDirs returns the set of absolute directory paths currently known in
// VaultIndex under (vaultRoot, relDir). When relDir == "", all subdirectories
// in vaultRoot (excluding root itself) are returned.
func (idx *VaultIndex) subtreeDirs(vaultRoot, relDir string) map[string]struct{} {
	scope := normalizeScope(vaultRoot)
	dir := normalizeRelDir(relDir)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	out := map[string]struct{}{}
	if dir == "" {
		for _, list := range t.childDirs {
			for _, sub := range list {
				out[filepath.Join(scope, filepath.FromSlash(sub.RelPath))] = struct{}{}
			}
		}
		return out
	}

	// Include dir itself if known, plus all descendants under dir.
	if set := idx.dirs[scope]; set != nil {
		if _, ok := set[dir]; ok {
			out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
		}
	}
	if _, ok := t.childDirs[dir]; ok {
		out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
	}
	if _, ok := t.directNotes[dir]; ok {
		out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
	}
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, sub := range t.childDirs[cur] {
			out[filepath.Join(scope, filepath.FromSlash(sub.RelPath))] = struct{}{}
			queue = append(queue, sub.RelPath)
		}
	}
	return out
}

// ChildSubfolders returns the precomputed immediate child subfolders under
// (vaultRoot, parentRel) in O(immediate children) without scanning all notes.
func (idx *VaultIndex) ChildSubfolders(vaultRoot, parentRel string) []SubfolderSummary {
	scope := normalizeScope(vaultRoot)
	parent := normalizeRelDir(parentRel)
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

// subtreeNoteStamps returns (absPath -> noteStamp) for every indexed note in
// vaultRoot under relDir ("" or "." for the entire vault). Uses the precomputed
// vaultDirTree so subdirectory hints only touch notes inside that subtree.
func (idx *VaultIndex) subtreeNoteStamps(vaultRoot, relDir string) map[string]noteStamp {
	scope := normalizeScope(vaultRoot)
	dir := normalizeRelDir(relDir)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	if dir == "" {
		out := make(map[string]noteStamp, t.totalNotes)
		for _, list := range t.directNotes {
			for _, n := range list {
				out[n.path] = noteStamp{
					mtimeUnixNano: n.mtimeUnixNano,
					size:          n.size,
					id:            n.fileID,
				}
			}
		}
		return out
	}

	out := map[string]noteStamp{}
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range t.directNotes[cur] {
			out[n.path] = noteStamp{
				mtimeUnixNano: n.mtimeUnixNano,
				size:          n.size,
				id:            n.fileID,
			}
		}
		for _, sub := range t.childDirs[cur] {
			queue = append(queue, sub.RelPath)
		}
	}
	return out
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
	dir := normalizeRelDir(folderRel)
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

// NoteCount returns the size of the corpus, including loose notes.
func (idx *VaultIndex) NoteCount() int {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return len(idx.notes)
}

// ResolveWikilink resolves an Obsidian [[target]] link from fromPath using
// Obsidian's shortest-path, relative, stem, and alias rules.
func (idx *VaultIndex) ResolveWikilink(fromPath, target string) (string, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.resolveWikilinkLocked(fromPath, target)
}

// WikilinkTarget returns a short stem when it identifies a single indexed
// note, and the vault-relative path otherwise.
func (idx *VaultIndex) WikilinkTarget(absPath string) string {
	stem := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	n := idx.notes[absPath]
	if n == nil {
		return stem
	}
	key := strings.ToLower(stem)
	unique := true
	for _, bucket := range []noteBucket{idx.links.byRelNoExt[key], idx.links.byTitleLower[key], idx.links.byAliasLower[key]} {
		bucket.forEach(func(other *indexedNote) { unique = unique && other.path == absPath })
	}
	if resolved, ok := idx.resolveWikilinkLocked("", stem); unique && ok && resolved == absPath {
		return stem
	}
	return strings.TrimSuffix(n.relPath, filepath.Ext(n.relPath))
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
				if tn, ok := idx.notes[abs]; ok {
					return tn.path, true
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
	p := normalizeRelDir(prefix)
	if p == "" {
		return ""
	}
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
	tagQuery := strings.HasPrefix(q, "#")
	tagNeedle := canonicalTagKeyOrFold(q)

	type goHitAccum struct {
		score          float64
		snippet        string
		tagSnippetKey  string
		tagSnippetRank int
	}
	inScope := func(n *indexedNote) bool {
		if scope != "" && n.vaultRoot != scope {
			return false
		}
		if prefix != "" && !relInFolderScope(n.relPath, prefix) {
			return false
		}
		return true
	}

	idx.mu.RLock()
	var metaScores map[*indexedNote]*goHitAccum
	getAccum := func(n *indexedNote) *goHitAccum {
		if metaScores == nil {
			metaScores = map[*indexedNote]*goHitAccum{}
		}
		acc := metaScores[n]
		if acc == nil {
			acc = &goHitAccum{}
			metaScores[n] = acc
		}
		return acc
	}

	// 1. Evaluate frontmatter aliases via pre-lowercased inverted alias map
	//    (O(unique aliases), zero per-note strings.ToLower allocations).
	for al, bucket := range idx.links.byAliasLower {
		isExact := al == qLower
		if !isExact && !strings.Contains(al, qLower) {
			continue
		}
		bucket.forEach(func(n *indexedNote) {
			if !inScope(n) {
				return
			}
			acc := getAccum(n)
			if isExact {
				acc.score += 100
			} else {
				acc.score += 55
			}
		})
	}

	// 2. Evaluate tags (including nested #a/b tags) via pre-lowercased inverted
	//    tag map (O(unique tags), zero per-note strings.ToLower allocations).
	//    Prefer exact tag matches over nested child tags and tie-break
	//    deterministically (lexicographically smallest tag) instead of map order.
	for tl, bucket := range idx.tagToNotes {
		isExact := tl == tagNeedle
		isExactOrPrefix := isExact || (tagQuery && tags.MatchesPrefix(tl, tagNeedle))
		if !isExactOrPrefix && !strings.Contains(tl, tagNeedle) {
			continue
		}
		rank := 1
		if isExact {
			rank = 2
		}
		bucket.forEach(func(n *indexedNote) {
			if !inScope(n) {
				return
			}
			acc := getAccum(n)
			if isExactOrPrefix {
				acc.score += 80
				if rank > acc.tagSnippetRank || (rank == acc.tagSnippetRank && (acc.tagSnippetKey == "" || tl < acc.tagSnippetKey)) {
					for _, origTag := range n.tags {
						if canonicalTagKeyOrFold(origTag) == tl {
							acc.snippet = "#" + origTag
							acc.tagSnippetKey = tl
							acc.tagSnippetRank = rank
							break
						}
					}
				}
			} else {
				acc.score += 45
			}
		})
	}

	// 3. Evaluate title, relPath, headings, and body ONLY for notes not covered
	//    by the native backend (loose files or fallback-only vaults).
	scoreUncovered := func(n *indexedNote, fb *fallbackNoteData) {
		var score float64
		var snippet string

		titleLower := strings.ToLower(n.title)
		switch {
		case titleLower == qLower:
			score += 120
		case strings.HasPrefix(titleLower, qLower):
			score += 90
		case strings.Contains(titleLower, qLower):
			score += 65
		}
		if strings.Contains(strings.ToLower(n.relPath), qLower) {
			score += 35
		}
		if fb != nil {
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
		if score > 0 {
			acc := getAccum(n)
			acc.score += score
			if snippet != "" && (!tagQuery || acc.tagSnippetRank == 0) {
				acc.snippet = snippet
			}
		}
	}

	allVaultsCovered := backendActive
	if allVaultsCovered && lc != nil {
		for root := range idx.trees {
			if !lc.HasRoot(root) {
				allVaultsCovered = false
				break
			}
		}
	}
	if allVaultsCovered {
		for p, fb := range idx.fallback {
			n := idx.notes[p]
			if n == nil || !inScope(n) {
				continue
			}
			if n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot)) {
				continue
			}
			scoreUncovered(n, fb)
		}
	} else {
		for _, n := range idx.notes {
			if !inScope(n) {
				continue
			}
			if backendActive && n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot)) {
				continue
			}
			scoreUncovered(n, idx.fallback[n.path])
		}
	}

	for n, acc := range metaScores {
		if acc.score <= 0 {
			continue
		}
		hit := SearchHit{
			Path:           n.path,
			VaultRoot:      n.vaultRoot,
			RelPath:        n.relPath,
			PageKey:        n.pageKey,
			Title:          n.title,
			Disambiguation: n.disambiguation,
			Snippet:        acc.snippet,
			Score:          acc.score,
		}
		if existing, dup := hitByPath[n.path]; !dup || hit.Score > existing.Score {
			hitByPath[n.path] = hit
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

	// Build folder counts for any vaults not covered by the native backend,
	// plus any empty folders tracked in idx.dirs (which native backends omit).
	type folderKey struct {
		vaultRoot string
		relPath   string
	}
	noteCounts := map[folderKey]int32{}
	idx.mu.RLock()
	for root, t := range idx.trees {
		if root == "" || t == nil {
			continue
		}
		if scope != "" && root != scope {
			continue
		}
		coveredByBackend := backendActive && (lc == nil || lc.HasRoot(root))
		for _, list := range t.childDirs {
			for _, sub := range list {
				if coveredByBackend && sub.NoteCount > 0 {
					continue
				}
				noteCounts[folderKey{vaultRoot: root, relPath: sub.RelPath}] = int32(sub.NoteCount)
			}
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

func buildVaultDirTrees(notes map[string]*indexedNote, dirs map[string]map[string]struct{}) map[string]*vaultDirTree {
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

		dir := normalizeRelDir(filepath.Dir(n.relPath))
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

	// Union every tracked empty/non-empty directory (and its ancestor chain) so
	// folder trees and ChildSubfolders include empty directories with NoteCount: 0.
	for root, dirSet := range dirs {
		if root == "" {
			continue
		}
		if len(dirSet) == 0 {
			continue
		}
		b := getBuilder(root)
		for rawDir := range dirSet {
			dir := normalizeRelDir(rawDir)
			if dir == "" {
				continue
			}
			b.tree.hasSubfolders = true
			cur := ""
			rest := dir
			for rest != "" {
				seg, next, _ := strings.Cut(rest, "/")
				if seg == "" {
					rest = next
					continue
				}
				child := seg
				if cur != "" {
					child = cur + "/" + seg
				}
				parentAgg := getDir(b, cur)
				parentAgg.children[child] = struct{}{}
				if cur != "" {
					parentAgg.hasChildren = true
				}
				_ = getDir(b, child)
				cur = child
				rest = next
			}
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
