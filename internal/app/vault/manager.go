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
}

// Manager coordinates mounted vaults, loose .md files, stable PageKey mapping,
// disk I/O state, and external modification checks. All metadata is stored
// strictly inside dataDir; nothing is ever written into the user's vaults.
type Manager struct {
	mu            sync.RWMutex
	writeMu       sync.Mutex
	pathLocks     map[string]*sync.Mutex
	dataDir       string
	statePath     string
	nextKey       PageKey
	vaults        []Vault
	looseFiles    []LooseFile
	pathToKey     map[string]PageKey
	keyToPath     map[PageKey]string
	idToPath      map[string]string
	pinnedNotes   map[string]bool
	pinnedFolders map[string]bool
	fileState     map[string]*diskFileState
	inFlightSave  map[string][32]byte
	trashedNotes  map[string]TrashedNote
	watcher       Watcher
	drafts        *DraftStore
	indexes       []*VaultIndex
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
		nextKey:       DiskPageKeyBase + 1,
		pathToKey:     map[string]PageKey{},
		keyToPath:     map[PageKey]string{},
		idToPath:      map[string]string{},
		pinnedNotes:   map[string]bool{},
		pinnedFolders: map[string]bool{},
		fileState:     map[string]*diskFileState{},
		inFlightSave:  map[string][32]byte{},
		trashedNotes:  map[string]TrashedNote{},
		watcher:       mygoWatcher{},
		drafts:        drafts,
	}
	if err := m.loadState(); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return m, nil
}

// DataDir returns the application metadata directory where vaults.json, drafts,
// and trash live (strictly outside user vaults).
func (m *Manager) DataDir() string {
	return m.dataDir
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
	return v, nil
}

// UnmountVault removes root from the mounted vault list without deleting any
// user files on disk.
func (m *Manager) UnmountVault(root string) error {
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

// EnsureNoteKeys allocates and persists PageKeys for all provided paths in a
// single locked batch, calling saveStateLocked at most once instead of N times.
func (m *Manager) EnsureNoteKeys(paths []string) (map[string]PageKey, error) {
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
	if len(added) > 0 {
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
	}
	return result, nil
}

// PageKeyForPath returns (allocating and persisting if needed) the stable
// PageKey associated with absPath.
func (m *Manager) PageKeyForPath(absPath string) PageKey {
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
	_ = m.saveStateLocked()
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
	data, err := os.ReadFile(m.statePath)
	if err != nil {
		return err
	}
	var st persistedState
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("vault: parse state %s: %w", m.statePath, err)
	}
	if st.NextKey > m.nextKey {
		m.nextKey = st.NextKey
	}
	m.vaults = st.Vaults
	m.looseFiles = st.LooseFiles
	if len(st.PathToKey) > 0 {
		m.pathToKey = st.PathToKey
		m.keyToPath = make(map[PageKey]string, len(st.PathToKey))
		for p, k := range st.PathToKey {
			m.keyToPath[k] = p
			if k >= m.nextKey {
				m.nextKey = k + 1
			}
		}
	}
	for p, ok := range st.PinnedNotes {
		if ok {
			m.pinnedNotes[p] = true
		}
	}
	for p, ok := range st.PinnedFolders {
		if ok {
			m.pinnedFolders[p] = true
		}
	}
	return nil
}

func (m *Manager) saveStateLocked() error {
	st := persistedState{
		Version:       1,
		NextKey:       m.nextKey,
		Vaults:        m.vaults,
		LooseFiles:    m.looseFiles,
		PathToKey:     m.pathToKey,
		PinnedNotes:   m.pinnedNotes,
		PinnedFolders: m.pinnedFolders,
	}
	data, err := json.Marshal(st)
	if err != nil {
		return fmt.Errorf("vault: encode state: %w", err)
	}
	data = append(data, '\n')
	return atomicWriteFile(m.statePath, data, 0o644)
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
