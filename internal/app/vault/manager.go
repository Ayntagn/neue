// Package vault manages mounted local Obsidian/Markdown vaults, loose .md
// files, lossless disk I/O, external modification detection, filesystem
// watching, and fast metadata/link/graph indexing.
package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// PageKey is a stable numeric page identity for disk-backed notes.
// Disk keys allocate from DiskPageKeyBase upward so they never collide with
// Incipit's sequential SQLite notebook PageKeys (1, 2, 3, ...).
type PageKey int64

// DiskPageKeyBase is the first PageKey reserved for disk-backed Markdown files.
const DiskPageKeyBase PageKey = 1 << 48

// IsDiskPageKey reports whether k belongs to a disk-backed Markdown file.
func IsDiskPageKey(k PageKey) bool { return k >= DiskPageKeyBase }

// Vault describes a mounted local folder / Obsidian vault.
type Vault struct {
	Root      string    `json:"root"`
	Name      string    `json:"name"`
	MountedAt time.Time `json:"mountedAt"`
	Pinned    bool      `json:"pinned,omitempty"`
}

// MountedVault is an alias for Vault.
type MountedVault = Vault

// LooseFile describes a standalone .md file opened outside a mounted vault.
type LooseFile struct {
	Path     string    `json:"path"`
	Name     string    `json:"name"`
	OpenedAt time.Time `json:"openedAt"`
}

// TrashedNote records metadata for a note moved into dataDir/trash/ so
// RestoreTrashedNote can faithfully restore both the file on disk and any
// Manager state such as loose-file membership.
type TrashedNote struct {
	TrashedPath   string
	OrigPath      string
	WasLoose      bool
	LooseOpenedAt time.Time
	LooseRecord   *LooseFile
	parentPath    string
}

// RecentNoteEntry records a recently opened local note and its last-open timestamp.
type RecentNoteEntry struct {
	Path     string
	OpenedAt time.Time
}

type diskFileState struct {
	Hash  [32]byte
	Mtime time.Time
	Size  int64
	Dirty bool
}

type persistedState struct {
	Version       int                `json:"version"`
	NextKey       PageKey            `json:"nextKey"`
	Vaults        []Vault            `json:"vaults,omitempty"`
	LooseFiles    []LooseFile        `json:"looseFiles,omitempty"`
	PathToKey     map[string]PageKey `json:"pathToKey,omitempty"`
	PinnedNotes   map[string]bool    `json:"pinnedNotes,omitempty"`
	PinnedFolders map[string]bool    `json:"pinnedFolders,omitempty"`
	RecentOpened  map[string]int64   `json:"recentOpened,omitempty"`
}

// Manager coordinates mounted vaults, loose .md files, stable PageKey mapping,
// disk I/O state, and external modification checks. All metadata is stored
// strictly inside dataDir; nothing is ever written into the user's vaults.
type Manager struct {
	mu             sync.RWMutex
	treeMu         sync.RWMutex
	treeGen        uint64 // protected by treeMu
	writeMu        sync.Mutex
	pathLocks      map[string]*sync.Mutex
	dataDir        string
	statePath      string
	stateLockPath  string
	persistKeys    bool
	lastDiskLoaded bool
	lastDiskHash   [32]byte
	lastDiskState  persistedState
	nextKey        PageKey
	vaults         []Vault
	looseFiles     []LooseFile
	pathToKey      map[string]PageKey
	keyToPath      map[PageKey]string
	idToPath       map[string]string
	pinnedNotes    map[string]bool
	pinnedFolders  map[string]bool
	recentOpened   map[string]time.Time
	recentDirty    bool
	fileState      map[string]*diskFileState
	inFlightSave   map[string][32]byte
	trashedNotes   map[string]TrashedNote
	watcher        Watcher
	drafts         *DraftStore
	indexes        []*VaultIndex
}

// NewManager loads or initializes a vault Manager persisting its metadata in
// dataDir/vaults.json.
func NewManager(dataDir string) (*Manager, error) {
	if strings.TrimSpace(dataDir) == "" {
		return nil, errors.New("vault: empty dataDir")
	}
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("vault: resolve dataDir: %w", err)
	}
	if err := os.MkdirAll(absData, 0o755); err != nil {
		return nil, fmt.Errorf("vault: create dataDir: %w", err)
	}
	drafts, err := NewDraftStore(absData)
	if err != nil {
		return nil, err
	}
	m := &Manager{
		pathLocks:     map[string]*sync.Mutex{},
		dataDir:       absData,
		statePath:     filepath.Join(absData, "vaults.json"),
		stateLockPath: filepath.Join(absData, "vaults.json.lock"),
		persistKeys:   true,
		nextKey:       DiskPageKeyBase + 1,
		pathToKey:     map[string]PageKey{},
		keyToPath:     map[PageKey]string{},
		idToPath:      map[string]string{},
		pinnedNotes:   map[string]bool{},
		pinnedFolders: map[string]bool{},
		recentOpened:  map[string]time.Time{},
		fileState:     map[string]*diskFileState{},
		inFlightSave:  map[string][32]byte{},
		trashedNotes:  map[string]TrashedNote{},
		watcher:       mygoWatcher{},
		drafts:        drafts,
	}
	if err := m.loadState(); err != nil {
		return nil, err
	}
	return m, nil
}

// DataDir returns the application metadata directory where vaults.json, drafts,
// and trash live (strictly outside user vaults).
func (m *Manager) DataDir() string {
	return m.dataDir
}

// SetPersistKeys controls whether PageKey allocations (EnsureNoteKeys,
// PageKeyForPath) rewrite vaults.json. Read-only CLI queries should call
// SetPersistKeys(false) so scans never mutate vaults.json on disk.
func (m *Manager) SetPersistKeys(persist bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.persistKeys = persist
	m.mu.Unlock()
}

// PersistKeys reports whether PageKey allocations are persisted to vaults.json.
func (m *Manager) PersistKeys() bool {
	if m == nil {
		return false
	}
	m.mu.RLock()
	v := m.persistKeys
	m.mu.RUnlock()
	return v
}

// DraftStore returns the crash-safe recovery DraftStore managed under dataDir.
func (m *Manager) DraftStore() *DraftStore {
	return m.drafts
}

// AttachIndex registers a VaultIndex so file operations performed via Manager
// (CreateNoteInDir, RenameNote, MoveNote, DuplicateNote, TrashNote,
// RestoreTrashedNote) automatically keep the index and vaultcore in sync.
func (m *Manager) AttachIndex(idx *VaultIndex) {
	if m == nil || idx == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !slices.Contains(m.indexes, idx) {
		m.indexes = append(m.indexes, idx)
	}
}

func (m *Manager) attachedIndexes() []*VaultIndex {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.indexes)
}

// SetWatcher replaces the filesystem watcher implementation (useful for tests).
func (m *Manager) SetWatcher(w Watcher) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if w == nil {
		m.watcher = mygoWatcher{}
		return
	}
	m.watcher = w
}

// MountVault mounts root as a local vault and persists the mount list.
func (m *Manager) MountVault(root string) (Vault, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return Vault{}, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return Vault{}, fmt.Errorf("vault: stat %s: %w", abs, err)
	}
	if !info.IsDir() {
		return Vault{}, fmt.Errorf("vault: %s is not a directory", abs)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	for _, v := range m.vaults {
		if v.Root == abs {
			return v, nil
		}
	}
	v := Vault{
		Root:      abs,
		Name:      filepath.Base(abs),
		MountedAt: time.Now().UTC(),
	}
	m.vaults = append(m.vaults, v)
	if err := m.saveStateLocked(); err != nil {
		m.vaults = m.vaults[:len(m.vaults)-1]
		return Vault{}, err
	}
	m.treeGen++
	return v, nil
}

// UnmountVault removes root from the mounted vault list without deleting any
// user files on disk.
func (m *Manager) UnmountVault(root string) error {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := slices.IndexFunc(m.vaults, func(v Vault) bool { return v.Root == abs })
	if idx < 0 {
		return nil
	}
	prev := slices.Clone(m.vaults)
	m.vaults = slices.Delete(m.vaults, idx, idx+1)
	if err := m.saveStateLocked(); err != nil {
		m.vaults = prev
		return err
	}
	m.treeGen++
	return nil
}

// Vaults returns a snapshot of all mounted vaults, with pinned vaults sorted
// first while preserving mount order within pinned and unpinned groups.
func (m *Manager) Vaults() []Vault {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]Vault, 0, len(m.vaults))
	for _, v := range m.vaults {
		if v.Pinned {
			out = append(out, v)
		}
	}
	for _, v := range m.vaults {
		if !v.Pinned {
			out = append(out, v)
		}
	}
	return out
}

// SetVaultPinned updates and persists the pinned status of a mounted vault.
func (m *Manager) SetVaultPinned(root string, pinned bool) error {
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := slices.IndexFunc(m.vaults, func(v Vault) bool { return v.Root == abs })
	if idx < 0 {
		return fmt.Errorf("vault: %s is not mounted", abs)
	}
	prev := m.vaults[idx].Pinned
	if prev == pinned {
		return nil
	}
	m.vaults[idx].Pinned = pinned
	if err := m.saveStateLocked(); err != nil {
		m.vaults[idx].Pinned = prev
		return err
	}
	return nil
}

// IsVaultPinned reports whether the mounted vault at root is pinned.
func (m *Manager) IsVaultPinned(root string) bool {
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, v := range m.vaults {
		if v.Root == abs {
			return v.Pinned
		}
	}
	return false
}

// SetNotePinned updates and persists the pinned status of a disk note.
func (m *Manager) SetNotePinned(absPath string, pinned bool) error {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.pinnedNotes[abs]
	if prev == pinned {
		return nil
	}
	if pinned {
		m.pinnedNotes[abs] = true
	} else {
		delete(m.pinnedNotes, abs)
	}
	if err := m.saveStateLocked(); err != nil {
		if prev {
			m.pinnedNotes[abs] = true
		} else {
			delete(m.pinnedNotes, abs)
		}
		return err
	}
	return nil
}

// IsNotePinned reports whether the note at absPath is pinned.
func (m *Manager) IsNotePinned(absPath string) bool {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pinnedNotes[abs]
}

// PinnedNotes returns all pinned note paths sorted lexicographically.
func (m *Manager) PinnedNotes() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.pinnedNotes))
	for p, ok := range m.pinnedNotes {
		if ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// SetFolderPinned updates and persists the pinned status of a vault folder.
func (m *Manager) SetFolderPinned(absDir string, pinned bool) error {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.pinnedFolders[abs]
	if prev == pinned {
		return nil
	}
	if pinned {
		m.pinnedFolders[abs] = true
	} else {
		delete(m.pinnedFolders, abs)
	}
	if err := m.saveStateLocked(); err != nil {
		if prev {
			m.pinnedFolders[abs] = true
		} else {
			delete(m.pinnedFolders, abs)
		}
		return err
	}
	return nil
}

// IsFolderPinned reports whether the folder at absDir is pinned.
func (m *Manager) IsFolderPinned(absDir string) bool {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.pinnedFolders[abs]
}

// PinnedFolders returns all pinned folder paths sorted lexicographically.
func (m *Manager) PinnedFolders() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0, len(m.pinnedFolders))
	for p, ok := range m.pinnedFolders {
		if ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

const maxRecentOpenedNotes = 256

// TouchNoteOpened records the last-opened timestamp for absPath in memory so
// recents views (such as QuickLibrary.RecentSheets) can rank recently opened
// vault notes without forcing disk I/O on every note switch.
func (m *Manager) TouchNoteOpened(absPath string, at time.Time) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	} else {
		at = at.UTC()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.recentOpened == nil {
		m.recentOpened = map[string]time.Time{}
	}
	m.recentOpened[abs] = at
	m.recentDirty = true
	if len(m.recentOpened) > maxRecentOpenedNotes {
		// Evict oldest entry to keep map bounded.
		var oldestPath string
		var oldestTime time.Time
		first := true
		for p, ts := range m.recentOpened {
			if first || ts.Before(oldestTime) || (ts.Equal(oldestTime) && p < oldestPath) {
				oldestPath = p
				oldestTime = ts
				first = false
			}
		}
		if oldestPath != "" {
			delete(m.recentOpened, oldestPath)
		}
	}
}

// FlushRecentNotes persists deferred activity before closing the vault.
func (m *Manager) FlushRecentNotes() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.recentDirty {
		return nil
	}
	return m.saveStateLocked()
}

// NoteOpenedAt returns the last recorded open timestamp for absPath, if any.
func (m *Manager) NoteOpenedAt(absPath string) (time.Time, bool) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return time.Time{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	ts, ok := m.recentOpened[abs]
	return ts, ok
}

// RecentOpenedNotes returns recently opened notes sorted most-recent first.
// When limit <= 0, all tracked entries are returned.
func (m *Manager) RecentOpenedNotes(limit int) []RecentNoteEntry {
	m.mu.RLock()
	out := make([]RecentNoteEntry, 0, len(m.recentOpened))
	for p, ts := range m.recentOpened {
		out = append(out, RecentNoteEntry{Path: p, OpenedAt: ts})
	}
	m.mu.RUnlock()
	slices.SortFunc(out, func(a, b RecentNoteEntry) int {
		if !a.OpenedAt.Equal(b.OpenedAt) {
			if a.OpenedAt.After(b.OpenedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Path, b.Path)
	})
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// VaultForPath returns the mounted vault containing absPath, if any.
func (m *Manager) VaultForPath(absPath string) (Vault, bool) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return Vault{}, false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var best Vault
	found := false
	for _, v := range m.vaults {
		if pathWithin(abs, v.Root) && (!found || len(v.Root) > len(best.Root)) {
			best = v
			found = true
		}
	}
	return best, found
}

// OpenLooseFile registers a standalone local .md file and allocates a stable
// PageKey for it.
func (m *Manager) OpenLooseFile(absPath string) (LooseFile, PageKey, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return LooseFile{}, 0, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return LooseFile{}, 0, fmt.Errorf("vault: stat %s: %w", abs, err)
	}
	if info.IsDir() {
		return LooseFile{}, 0, fmt.Errorf("vault: %s is a directory", abs)
	}
	if !info.Mode().IsRegular() {
		return LooseFile{}, 0, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", abs, info.Mode(), ErrNotRegularFile)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	key := m.ensurePageKeyLocked(abs)
	for _, lf := range m.looseFiles {
		if lf.Path == abs {
			_ = m.saveStateLocked()
			return lf, key, nil
		}
	}
	lf := LooseFile{
		Path:     abs,
		Name:     strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs)),
		OpenedAt: time.Now().UTC(),
	}
	m.looseFiles = append(m.looseFiles, lf)
	if err := m.saveStateLocked(); err != nil {
		m.looseFiles = m.looseFiles[:len(m.looseFiles)-1]
		return LooseFile{}, 0, err
	}
	return lf, key, nil
}

// CloseLooseFile removes absPath from the loose files list without deleting
// the file on disk.
func (m *Manager) CloseLooseFile(absPath string) error {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	idx := slices.IndexFunc(m.looseFiles, func(lf LooseFile) bool { return lf.Path == abs })
	if idx < 0 {
		return nil
	}
	prev := slices.Clone(m.looseFiles)
	m.looseFiles = slices.Delete(m.looseFiles, idx, idx+1)
	if err := m.saveStateLocked(); err != nil {
		m.looseFiles = prev
		return err
	}
	return nil
}

// LooseFiles returns all currently open loose .md files.
func (m *Manager) LooseFiles() []LooseFile {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.looseFiles)
}

// TrashedNote returns the recorded trash metadata for trashedPath, if known.
func (m *Manager) TrashedNote(trashedPath string) (TrashedNote, bool) {
	abs, err := normalizeAbsPath(trashedPath)
	if err != nil {
		abs = filepath.Clean(trashedPath)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rec, ok := m.trashedNotes[abs]
	if !ok {
		return TrashedNote{}, false
	}
	if rec.LooseRecord != nil {
		cp := *rec.LooseRecord
		rec.LooseRecord = &cp
	}
	return rec, true
}

// EnsureNoteKeys allocates and (when PersistKeys is true) persists PageKeys for
// all provided paths in a single locked batch, calling saveStateLocked at most
// once instead of N times.
func (m *Manager) EnsureNoteKeys(paths []string) (map[string]PageKey, error) {
	return m.ensureNoteKeys(paths, true)
}

func (m *Manager) ensureNoteKeys(paths []string, allowPersist bool) (map[string]PageKey, error) {
	result := make(map[string]PageKey, len(paths))
	normalized := make([]string, 0, len(paths))
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		var abs string
		if filepath.IsAbs(p) {
			abs = filepath.Clean(p)
		} else if a, err := normalizeAbsPath(p); err == nil {
			abs = a
		} else {
			abs = filepath.Clean(p)
		}
		normalized = append(normalized, abs)
	}
	if len(normalized) == 0 {
		return result, nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prevNext := m.nextKey
	var added []string
	for _, abs := range normalized {
		if key, ok := m.pathToKey[abs]; ok {
			result[abs] = key
			continue
		}
		key := m.ensurePageKeyLocked(abs)
		added = append(added, abs)
		result[abs] = key
	}
	if len(added) > 0 && allowPersist && m.persistKeys {
		if err := m.saveStateLocked(); err != nil {
			// Roll back uncommitted keys on persistence failure.
			for _, abs := range added {
				if key, ok := m.pathToKey[abs]; ok {
					delete(m.pathToKey, abs)
					delete(m.keyToPath, key)
					delete(m.idToPath, stableIDForNormalized(abs))
				}
			}
			m.nextKey = prevNext
			return nil, err
		}
		// Refresh returned keys in case reload-and-merge resolved a concurrent collision.
		for _, abs := range added {
			if key, ok := m.pathToKey[abs]; ok {
				result[abs] = key
			}
		}
	}
	return result, nil
}

// PageKeyForPath returns (allocating and, when PersistKeys is true, persisting
// if needed) the stable PageKey associated with absPath.
func (m *Manager) PageKeyForPath(absPath string) PageKey {
	return m.pageKeyForPath(absPath, true)
}

func (m *Manager) pageKeyForPath(absPath string, allowPersist bool) PageKey {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if key, ok := m.pathToKey[abs]; ok {
		return key
	}
	key := m.ensurePageKeyLocked(abs)
	if allowPersist && m.persistKeys {
		_ = m.saveStateLocked()
		if mergedKey, ok := m.pathToKey[abs]; ok {
			return mergedKey
		}
	}
	return key
}

// PathForPageKey resolves a disk PageKey back to its absolute file path.
func (m *Manager) PathForPageKey(key PageKey) (string, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	p, ok := m.keyToPath[key]
	return p, ok
}

// StableID returns a deterministic, filesystem-safe string identifier for
// absPath (usable as an external sheet ID in search, layouts, and graphs).
func (m *Manager) StableID(absPath string) string {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	id := stableIDForNormalized(abs)
	m.mu.Lock()
	m.idToPath[id] = abs
	m.mu.Unlock()
	return id
}

// PathForID resolves a StableID back to its absolute path if known.
// Falls back to scanning pathToKey on cache miss so idToPath stays sparse
// in RAM instead of eagerly duplicating every path in vaults.json.
func (m *Manager) PathForID(id string) (string, bool) {
	if id == "" {
		return "", false
	}
	m.mu.RLock()
	p, ok := m.idToPath[id]
	m.mu.RUnlock()
	if ok {
		return p, true
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.idToPath[id]; ok {
		return p, true
	}
	for path := range m.pathToKey {
		if stableIDForNormalized(path) == id {
			m.idToPath[id] = path
			return path, true
		}
	}
	return "", false
}

func stableIDForNormalized(abs string) string {
	sum := sha256.Sum256([]byte(abs))
	return "disk:" + hex.EncodeToString(sum[:8])
}

func (m *Manager) ensurePageKeyLocked(abs string) PageKey {
	if key, ok := m.pathToKey[abs]; ok {
		return key
	}
	key := m.nextKey
	m.nextKey++
	m.pathToKey[abs] = key
	m.keyToPath[key] = abs
	return key
}

func (m *Manager) loadState() error {
	unlock, err := lockStateFile(m.folderJournalPath()+".lock", true)
	if err != nil {
		return err
	}
	defer unlock()
	data, err := os.ReadFile(m.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return m.replayFolderIntent()
	}
	if err != nil {
		return err
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("vault: parse state %s: %w", m.statePath, err)
	}
	m.applyPersistedStateLocked(st)
	m.lastDiskHash = sha256.Sum256(data)
	m.lastDiskLoaded = true
	m.lastDiskState = clonePersistedState(st)
	return m.replayFolderIntent()
}

func (m *Manager) applyPersistedStateLocked(st persistedState) {
	if st.NextKey > m.nextKey {
		m.nextKey = st.NextKey
	}
	m.vaults = slices.Clone(st.Vaults)
	m.looseFiles = slices.Clone(st.LooseFiles)
	m.pathToKey = make(map[string]PageKey, len(st.PathToKey))
	m.keyToPath = make(map[PageKey]string, len(st.PathToKey))
	for p, k := range st.PathToKey {
		m.pathToKey[p] = k
		m.keyToPath[k] = p
		if k >= m.nextKey {
			m.nextKey = k + 1
		}
	}
	m.pinnedNotes = make(map[string]bool, len(st.PinnedNotes))
	for p, ok := range st.PinnedNotes {
		if ok {
			m.pinnedNotes[p] = true
		}
	}
	m.pinnedFolders = make(map[string]bool, len(st.PinnedFolders))
	for p, ok := range st.PinnedFolders {
		if ok {
			m.pinnedFolders[p] = true
		}
	}
	m.recentOpened = make(map[string]time.Time, len(st.RecentOpened))
	for p, ns := range st.RecentOpened {
		if ns > 0 {
			m.recentOpened[p] = time.Unix(0, ns).UTC()
		}
	}
}

func (m *Manager) snapshotStateLocked() persistedState {
	var recent map[string]int64
	if len(m.recentOpened) > 0 {
		recent = make(map[string]int64, len(m.recentOpened))
		for p, ts := range m.recentOpened {
			if !ts.IsZero() {
				recent[p] = ts.UTC().UnixNano()
			}
		}
	}
	return persistedState{
		Version:       1,
		NextKey:       m.nextKey,
		Vaults:        slices.Clone(m.vaults),
		LooseFiles:    slices.Clone(m.looseFiles),
		PathToKey:     cloneKeyMap(m.pathToKey),
		PinnedNotes:   cloneBoolMap(m.pinnedNotes),
		PinnedFolders: cloneBoolMap(m.pinnedFolders),
		RecentOpened:  recent,
	}
}

func (m *Manager) saveStateLocked() error {
	unlock, err := lockStateFile(m.stateLockPath, true)
	if err != nil {
		return fmt.Errorf("vault: lock state %s: %w", m.stateLockPath, err)
	}
	defer unlock()

	local := m.snapshotStateLocked()
	merged := local

	if diskBytes, rerr := os.ReadFile(m.statePath); rerr == nil {
		diskHash := sha256.Sum256(diskBytes)
		if !m.lastDiskLoaded || diskHash != m.lastDiskHash {
			var diskSt persistedState
			if uerr := json.Unmarshal(diskBytes, &diskSt); uerr == nil {
				merged = mergePersistedStates(m.lastDiskState, local, diskSt)
			}
		}
	} else if !errors.Is(rerr, os.ErrNotExist) {
		return fmt.Errorf("vault: read state %s: %w", m.statePath, rerr)
	}

	merged.Version = 1
	data, err := json.Marshal(merged)
	if err != nil {
		return fmt.Errorf("vault: encode state: %w", err)
	}
	data = append(data, '\n')
	if err := atomicWriteFile(m.statePath, data, 0o644); err != nil {
		return err
	}

	m.applyPersistedStateLocked(merged)
	m.lastDiskHash = sha256.Sum256(data)
	m.lastDiskLoaded = true
	m.lastDiskState = clonePersistedState(merged)
	m.recentDirty = false
	return nil
}

func clonePersistedState(st persistedState) persistedState {
	return persistedState{
		Version:       st.Version,
		NextKey:       st.NextKey,
		Vaults:        slices.Clone(st.Vaults),
		LooseFiles:    slices.Clone(st.LooseFiles),
		PathToKey:     cloneKeyMap(st.PathToKey),
		PinnedNotes:   cloneBoolMap(st.PinnedNotes),
		PinnedFolders: cloneBoolMap(st.PinnedFolders),
		RecentOpened:  cloneInt64Map(st.RecentOpened),
	}
}

func cloneInt64Map(src map[string]int64) map[string]int64 {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]int64, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneKeyMap(src map[string]PageKey) map[string]PageKey {
	if len(src) == 0 {
		return map[string]PageKey{}
	}
	dst := make(map[string]PageKey, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	if len(src) == 0 {
		return map[string]bool{}
	}
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			dst[k] = true
		}
	}
	return dst
}

// mergePersistedStates performs a 3-way merge of (base, local, disk) so
// concurrent processes writing vaults.json preserve non-conflicting mounts,
// loose files, PageKeys, and pins while honoring intentional removals.
func mergePersistedStates(base, local, disk persistedState) persistedState {
	// 1. Merge Vaults keyed by Root.
	baseVaults := make(map[string]Vault, len(base.Vaults))
	for _, v := range base.Vaults {
		baseVaults[v.Root] = v
	}
	localVaults := make(map[string]Vault, len(local.Vaults))
	for _, v := range local.Vaults {
		localVaults[v.Root] = v
	}
	diskVaults := make(map[string]Vault, len(disk.Vaults))
	for _, v := range disk.Vaults {
		diskVaults[v.Root] = v
	}
	mergedVaults := make([]Vault, 0, len(disk.Vaults)+len(local.Vaults))
	for _, dv := range disk.Vaults {
		if lv, inLocal := localVaults[dv.Root]; inLocal {
			merged := dv
			if bv, inBase := baseVaults[dv.Root]; inBase && lv.Pinned != bv.Pinned {
				merged.Pinned = lv.Pinned
			}
			mergedVaults = append(mergedVaults, merged)
		} else if _, inBase := baseVaults[dv.Root]; !inBase {
			// Mounted externally since base: preserve it.
			mergedVaults = append(mergedVaults, dv)
		}
	}
	for _, lv := range local.Vaults {
		if _, inDisk := diskVaults[lv.Root]; inDisk {
			continue
		}
		if _, inBase := baseVaults[lv.Root]; !inBase {
			// Mounted locally since base: keep it.
			mergedVaults = append(mergedVaults, lv)
		}
	}

	// 2. Merge LooseFiles keyed by Path.
	baseLoose := make(map[string]LooseFile, len(base.LooseFiles))
	for _, lf := range base.LooseFiles {
		baseLoose[lf.Path] = lf
	}
	localLoose := make(map[string]LooseFile, len(local.LooseFiles))
	for _, lf := range local.LooseFiles {
		localLoose[lf.Path] = lf
	}
	diskLoose := make(map[string]LooseFile, len(disk.LooseFiles))
	for _, lf := range disk.LooseFiles {
		diskLoose[lf.Path] = lf
	}
	mergedLoose := make([]LooseFile, 0, len(disk.LooseFiles)+len(local.LooseFiles))
	for _, dlf := range disk.LooseFiles {
		if _, inLocal := localLoose[dlf.Path]; inLocal {
			mergedLoose = append(mergedLoose, dlf)
		} else if _, inBase := baseLoose[dlf.Path]; !inBase {
			mergedLoose = append(mergedLoose, dlf)
		}
	}
	for _, llf := range local.LooseFiles {
		if _, inDisk := diskLoose[llf.Path]; inDisk {
			continue
		}
		if _, inBase := baseLoose[llf.Path]; !inBase {
			mergedLoose = append(mergedLoose, llf)
		}
	}

	// 3. Merge PinnedNotes, PinnedFolders, and RecentOpened.
	mergedPinnedNotes := mergeBoolSets(base.PinnedNotes, local.PinnedNotes, disk.PinnedNotes)
	mergedPinnedFolders := mergeBoolSets(base.PinnedFolders, local.PinnedFolders, disk.PinnedFolders)
	mergedRecentOpened := mergeRecentOpened(base.RecentOpened, local.RecentOpened, disk.RecentOpened)

	// 4. Merge PathToKey and NextKey without key collisions.
	nextKey := max(DiskPageKeyBase+1, max(base.NextKey, max(local.NextKey, disk.NextKey)))
	mergedKeys := make(map[string]PageKey, len(disk.PathToKey)+len(local.PathToKey))
	usedKeys := make(map[PageKey]string, len(disk.PathToKey)+len(local.PathToKey))

	for p, k := range disk.PathToKey {
		if k >= nextKey {
			nextKey = k + 1
		}
		// If local explicitly deleted p (e.g. MigratePageKey removed oldPath) and disk didn't change it, drop it.
		if baseKey, inBase := base.PathToKey[p]; inBase && baseKey == k {
			if _, inLocal := local.PathToKey[p]; !inLocal {
				continue
			}
		}
		mergedKeys[p] = k
		usedKeys[k] = p
	}
	// Apply local additions/updates in deterministic sorted order.
	localPaths := make([]string, 0, len(local.PathToKey))
	for p := range local.PathToKey {
		localPaths = append(localPaths, p)
	}
	slices.Sort(localPaths)
	for _, p := range localPaths {
		lk := local.PathToKey[p]
		if dk, onDisk := mergedKeys[p]; onDisk {
			// If local explicitly migrated/changed key for p, apply if non-colliding;
			// otherwise keep disk's canonical key.
			if bk, inBase := base.PathToKey[p]; inBase && lk != bk && dk == bk {
				if owner, taken := usedKeys[lk]; !taken || owner == p {
					delete(usedKeys, dk)
					mergedKeys[p] = lk
					usedKeys[lk] = p
				}
			}
			continue
		}
		// p is not in mergedKeys. If it was in base and disk deleted it, respect disk's removal.
		if _, inBase := base.PathToKey[p]; inBase {
			if _, stillOnDisk := disk.PathToKey[p]; !stillOnDisk {
				continue
			}
		}
		// Newly added locally: resolve any concurrent key number collision cleanly.
		assigned := lk
		if owner, taken := usedKeys[assigned]; taken && owner != p {
			assigned = nextKey
			nextKey++
		}
		mergedKeys[p] = assigned
		usedKeys[assigned] = p
		if assigned >= nextKey {
			nextKey = assigned + 1
		}
	}

	return persistedState{
		Version:       1,
		NextKey:       nextKey,
		Vaults:        mergedVaults,
		LooseFiles:    mergedLoose,
		PathToKey:     mergedKeys,
		PinnedNotes:   mergedPinnedNotes,
		PinnedFolders: mergedPinnedFolders,
		RecentOpened:  mergedRecentOpened,
	}
}

func mergeRecentOpened(base, local, disk map[string]int64) map[string]int64 {
	if len(base) == 0 && len(local) == 0 && len(disk) == 0 {
		return nil
	}
	out := make(map[string]int64, len(disk)+len(local))
	for k, v := range disk {
		if _, inLocal := local[k]; !inLocal {
			if baseV, inBase := base[k]; inBase && baseV == v {
				continue
			}
		}
		out[k] = v
	}
	for k, v := range local {
		if cur, ok := out[k]; !ok || v > cur {
			out[k] = v
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func mergeBoolSets(base, local, disk map[string]bool) map[string]bool {
	out := cloneBoolMap(disk)
	for k, ok := range base {
		if ok && !local[k] {
			delete(out, k)
		}
	}
	for k, ok := range local {
		if ok && !base[k] {
			out[k] = true
		}
	}
	return out
}

// lockPath serializes disk writes to the same canonical file path.
func (m *Manager) lockPath(canonicalPath string) func() {
	m.writeMu.Lock()
	if m.pathLocks == nil {
		m.pathLocks = map[string]*sync.Mutex{}
	}
	l, ok := m.pathLocks[canonicalPath]
	if !ok {
		l = &sync.Mutex{}
		m.pathLocks[canonicalPath] = l
	}
	m.writeMu.Unlock()

	l.Lock()
	return l.Unlock
}

// CanonicalPath resolves symlinks along path (including a final file symlink
// or dangling symlink) so symlink aliases map to the same canonical target.
func CanonicalPath(p string) (string, error) {
	abs, err := normalizeAbsPath(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Handle dangling file symlink: preserve link target so writing creates the
	// target rather than replacing the symlink itself.
	if info, lerr := os.Lstat(abs); lerr == nil && info.Mode()&os.ModeSymlink != 0 {
		if target, rerr := os.Readlink(abs); rerr == nil {
			baseDir := filepath.Dir(abs)
			if resolvedDir, derr := filepath.EvalSymlinks(baseDir); derr == nil {
				baseDir = resolvedDir
			}
			if !filepath.IsAbs(target) {
				target = filepath.Join(baseDir, target)
			}
			target = filepath.Clean(target)
			if resolvedParent, derr := filepath.EvalSymlinks(filepath.Dir(target)); derr == nil {
				return filepath.Join(resolvedParent, filepath.Base(target)), nil
			}
			return target, nil
		}
	}
	// File does not exist yet: canonicalize its parent directory if possible.
	if resolvedDir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(resolvedDir, filepath.Base(abs)), nil
	}
	return abs, nil
}

func normalizeAbsPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("vault: empty path")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("vault: abs %s: %w", p, err)
	}
	return filepath.Clean(abs), nil
}

func pathWithin(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
