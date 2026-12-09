package vault

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Typed errors returned by ValidateFolderName and folder filesystem operations
// so UI layers can render localized inline error messages without inspecting
// raw error text.
var (
	ErrFolderNameEmpty   = errors.New("vault: folder name is empty")
	ErrFolderNameHidden  = errors.New("vault: folder name cannot start with a dot")
	ErrFolderNameInvalid = errors.New("vault: folder name contains invalid characters")
	ErrFolderNameTooLong = errors.New("vault: folder name exceeds 255 bytes")
	ErrFolderRootDenied  = errors.New("vault: cannot modify vault root")
	ErrFolderSymlink     = errors.New("vault: symlinked directories are not supported")
	ErrFolderOutsideRoot = errors.New("vault: folder path escapes mounted vault")
	ErrFolderSameTarget  = errors.New("vault: folder is already in destination")
	ErrFolderIntoSelf    = errors.New("vault: cannot move folder into itself or a descendant")
)

// PathPair records a single note's absolute path before and after a folder
// rename, move, trash, or restore operation.
type PathPair struct {
	Old string
	New string
}

// FolderMove summarizes an atomic folder rename, move, or restore for UI
// rebinding.
type FolderMove struct {
	OldDir string
	NewDir string
	Notes  []PathPair
}

// TrashedFolder captures everything needed to restore a trashed folder and all
// of its PageKeys and pin metadata back to OrigDir.
type TrashedFolder struct {
	TrashPath     string
	OrigDir       string
	Notes         []PathPair
	PageKeys      map[string]PageKey // original absPath -> PageKey
	PinnedFolders []string           // original pinned folder absPaths
	PinnedNotes   []string           // original pinned note absPaths
	RecentOpened  map[string]time.Time
	LooseFiles    []LooseFile
	At            time.Time
}

// ValidateFolderName validates a single folder name segment and returns its
// NFC-normalized form. Rejects empty, ".", "..", dot-prefixed hidden names,
// path separators, reserved punctuation, control characters, trailing spaces
// or dots, and names exceeding 255 UTF-8 bytes.
func ValidateFolderName(name string) (string, error) {
	if name == "" {
		return "", ErrFolderNameEmpty
	}
	if !norm.NFC.IsNormalString(name) {
		name = norm.NFC.String(name)
	}
	if strings.TrimSpace(name) == "" {
		return "", ErrFolderNameEmpty
	}
	if name == "." || name == ".." {
		return "", ErrFolderNameInvalid
	}
	if strings.HasPrefix(name, ".") {
		return "", ErrFolderNameHidden
	}
	if strings.HasSuffix(name, " ") || strings.HasSuffix(name, ".") {
		return "", ErrFolderNameInvalid
	}
	if len(name) > 255 {
		return "", ErrFolderNameTooLong
	}
	for _, r := range name {
		if r == 0 || unicode.IsControl(r) {
			return "", ErrFolderNameInvalid
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return "", ErrFolderNameInvalid
		}
	}
	return name, nil
}

// hasPathPrefix reports whether path equals prefix or lies strictly beneath
// prefix on a path-separator boundary ("/a/Proj" does NOT match "/a/Projects").
func hasPathPrefix(path, prefix string) bool {
	if path == prefix {
		return true
	}
	if prefix == "" {
		return false
	}
	sep := string(filepath.Separator)
	if !strings.HasSuffix(prefix, sep) {
		prefix += sep
	}
	return strings.HasPrefix(path, prefix)
}

func replacePathPrefix(path, oldPrefix, newPrefix string) string {
	if path == oldPrefix {
		return newPrefix
	}
	sep := string(filepath.Separator)
	withSep := oldPrefix
	if !strings.HasSuffix(withSep, sep) {
		withSep += sep
	}
	if strings.HasPrefix(path, withSep) {
		return filepath.Join(newPrefix, path[len(withSep):])
	}
	return path
}

// checkDirNameCollision also refuses names equivalent under NFC/case folding,
// even on a filesystem where those spellings could coexist.
func checkDirNameCollision(parent *os.Root, name, allowSame string) error {
	var allowInfo os.FileInfo
	if allowSame != "" {
		allowInfo, _ = parent.Lstat(allowSame)
	}
	if info, err := parent.Lstat(name); err == nil {
		if allowInfo != nil && os.SameFile(allowInfo, info) {
			return nil
		}
		return os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	f, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	if err != nil {
		return err
	}
	nameNFC := norm.NFC.String(name)
	for _, e := range entries {
		if strings.EqualFold(norm.NFC.String(e.Name()), nameNFC) && e.Name() != allowSame {
			return os.ErrExist
		}
	}
	return nil
}

// directoryContains uses physical ancestry so mount points reached through
// aliases (including APFS case aliases) are protected as well.
func directoryContains(info os.FileInfo, path string) bool {
	if physical, err := filepath.EvalSymlinks(path); err == nil {
		path = physical
	}
	for {
		if other, err := os.Stat(path); err == nil && os.SameFile(info, other) {
			return true
		}
		parent := filepath.Dir(path)
		if parent == path {
			return false
		}
		path = parent
	}
}

func (m *Manager) folderSource(dir string) (*os.Root, os.FileInfo, error) {
	mountedVaults := m.Vaults()
	for _, mounted := range mountedVaults {
		if hasPathPrefix(mounted.Root, dir) {
			return nil, nil, ErrFolderRootDenied
		}
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, nil, ErrFolderSymlink
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("vault: %s is not a directory", dir)
	}
	for _, mounted := range mountedVaults {
		if directoryContains(info, mounted.Root) {
			return nil, nil, ErrFolderRootDenied
		}
	}
	v, ok := m.VaultForPath(dir)
	if !ok {
		return nil, nil, ErrFolderOutsideRoot
	}
	parent, err := openFolderPath(v.Root, filepath.Dir(dir), false)
	if err != nil {
		return nil, nil, err
	}
	if actual, err := parent.Lstat(filepath.Base(dir)); err != nil || !os.SameFile(info, actual) {
		parent.Close()
		return nil, nil, fmt.Errorf("vault: source directory changed: %s", dir)
	}
	return parent, info, nil
}

// CreateFolder creates a new subfolder named name directly inside parentDir,
// validates containment inside a mounted vault, rejects case/NFC collisions,
// and registers the directory in all attached VaultIndexes.
func (m *Manager) CreateFolder(parentDir, name string) (string, error) {
	return m.createFolder(parentDir, name, nil)
}

func (m *Manager) createFolder(parentDir, name string, extraIdx *VaultIndex) (string, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	validName, err := ValidateFolderName(name)
	if err != nil {
		return "", err
	}
	parentAbs, err := normalizeAbsPath(parentDir)
	if err != nil {
		return "", err
	}
	v, ok := m.VaultForPath(parentAbs)
	if !ok {
		return "", ErrFolderOutsideRoot
	}
	parent, err := openFolderPath(v.Root, parentAbs, false)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	target := filepath.Join(parentAbs, validName)
	if err := checkDirNameCollision(parent, validName, ""); err != nil {
		return "", err
	}
	if err := parent.Mkdir(validName, 0o755); err != nil {
		return "", err
	}
	m.treeGen++

	for _, idx := range m.collectIndexes(extraIdx) {
		idx.AddDir(target)
	}
	return target, nil
}

// RenameFolder renames dir to newName inside its current parent directory,
// migrating all PageKeys, pins, recents, and fileState under dir atomically
// with disk rollback on state-save failure.
func (m *Manager) RenameFolder(dir, newName string) (FolderMove, error) {
	return m.renameFolder(dir, newName, nil)
}

func (m *Manager) renameFolder(dir, newName string, extraIdx *VaultIndex) (FolderMove, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	validName, err := ValidateFolderName(newName)
	if err != nil {
		return FolderMove{}, err
	}
	oldAbs, err := normalizeAbsPath(dir)
	if err != nil {
		return FolderMove{}, err
	}
	parent, _, err := m.folderSource(oldAbs)
	if err != nil {
		return FolderMove{}, err
	}
	defer parent.Close()
	target := filepath.Join(parent.Name(), validName)
	if target == oldAbs {
		return FolderMove{OldDir: oldAbs, NewDir: oldAbs}, nil
	}
	oldName := filepath.Base(oldAbs)
	if err := checkDirNameCollision(parent, validName, oldName); err != nil {
		return FolderMove{}, err
	}
	return m.relocateFolderLocked(rootedPath{parent, oldName}, rootedPath{parent, validName}, extraIdx)
}

// MoveFolder moves dir into destParent. Rejects moving the vault root, moving
// a folder into itself or a descendant, moving to its current parent, or
// colliding with an existing folder of the same name (folders never merge).
func (m *Manager) MoveFolder(dir, destParent string) (FolderMove, error) {
	return m.moveFolder(dir, destParent, nil)
}

func (m *Manager) moveFolder(dir, destParent string, extraIdx *VaultIndex) (FolderMove, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	oldAbs, err := normalizeAbsPath(dir)
	if err != nil {
		return FolderMove{}, err
	}
	destAbs, err := normalizeAbsPath(destParent)
	if err != nil {
		return FolderMove{}, err
	}
	source, sourceInfo, err := m.folderSource(oldAbs)
	if err != nil {
		return FolderMove{}, err
	}
	defer source.Close()
	destVault, ok := m.VaultForPath(destAbs)
	if !ok {
		return FolderMove{}, ErrFolderOutsideRoot
	}
	dest, err := openFolderPath(destVault.Root, destAbs, false)
	if err != nil {
		return FolderMove{}, err
	}
	defer dest.Close()

	if hasPathPrefix(destAbs, oldAbs) || directoryContains(sourceInfo, destAbs) {
		return FolderMove{}, ErrFolderIntoSelf
	}
	if filepath.Dir(oldAbs) == destAbs {
		return FolderMove{OldDir: oldAbs, NewDir: oldAbs}, ErrFolderSameTarget
	}

	baseName := filepath.Base(oldAbs)
	if err := checkDirNameCollision(dest, baseName, ""); err != nil {
		return FolderMove{}, err
	}
	return m.relocateFolderLocked(rootedPath{source, baseName}, rootedPath{dest, baseName}, extraIdx)
}

// relocateFolderLocked moves the directory and migrates persisted state before
// publishing the new paths to attached indexes. Caller holds the tree lock.
func (m *Manager) relocateFolderLocked(src, dst rootedPath, extraIdx *VaultIndex) (FolderMove, error) {
	oldAbs, target := src.path(), dst.path()
	if err := m.transactFolder(src, dst, folderRelocate, TrashedFolder{}); err != nil {
		return FolderMove{}, fmt.Errorf("vault: move folder %s -> %s: %w", oldAbs, target, err)
	}

	var movedNotes []PathPair
	seenNotes := map[string]struct{}{}
	for _, idx := range m.collectIndexes(extraIdx) {
		pairs := idx.RenameDirPrefix(oldAbs, target)
		for _, p := range pairs {
			if _, ok := seenNotes[p.Old]; !ok {
				seenNotes[p.Old] = struct{}{}
				movedNotes = append(movedNotes, p)
			}
		}
	}

	// Also collect any disk .md files under target that might not have been in an
	// attached index yet so FolderMove.Notes is complete for UI rebinding.
	_ = filepath.WalkDir(target, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != target && ignoreVaultPath(d.Name(), true) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isMarkdownFile(d.Name()) {
			return nil
		}
		newNote := filepath.Clean(p)
		oldNote := replacePathPrefix(newNote, target, oldAbs)
		if _, ok := seenNotes[oldNote]; !ok {
			seenNotes[oldNote] = struct{}{}
			movedNotes = append(movedNotes, PathPair{Old: oldNote, New: newNote})
		}
		return nil
	})
	slices.SortFunc(movedNotes, func(a, b PathPair) int {
		return strings.Compare(a.Old, b.Old)
	})

	return FolderMove{
		OldDir: oldAbs,
		NewDir: target,
		Notes:  movedNotes,
	}, nil
}

// MigratePageKeyPrefix remaps metadata after a folder was moved externally.
func (m *Manager) MigratePageKeyPrefix(oldDir, newDir string) error {
	oldAbs, err := normalizeAbsPath(oldDir)
	if err != nil {
		return err
	}
	newAbs, err := normalizeAbsPath(newDir)
	if err != nil {
		return err
	}
	if oldAbs == newAbs {
		return nil
	}
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	m.treeGen++
	return m.migratePrefixState(oldAbs, newAbs)
}

// migratePrefixState atomically migrates pathToKey, keyToPath, idToPath,
// pinnedNotes, pinnedFolders, recentOpened, and fileState entries under
// oldDir to newDir with full rollback if saveStateLocked fails.
func (m *Manager) migratePrefixState(oldDir, newDir string) error {
	oldCanon, err := CanonicalPath(oldDir)
	if err != nil {
		oldCanon = oldDir
	}
	newCanon, err := CanonicalPath(newDir)
	if err != nil {
		newCanon = newDir
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prevPathToKey := cloneKeyMap(m.pathToKey)
	prevKeyToPath := make(map[PageKey]string, len(m.keyToPath))
	for k, v := range m.keyToPath {
		prevKeyToPath[k] = v
	}
	prevIDToPath := make(map[string]string, len(m.idToPath))
	for k, v := range m.idToPath {
		prevIDToPath[k] = v
	}
	prevPinnedNotes := cloneBoolMap(m.pinnedNotes)
	prevPinnedFolders := cloneBoolMap(m.pinnedFolders)
	prevLoose := slices.Clone(m.looseFiles)
	prevRecent := make(map[string]time.Time, len(m.recentOpened))
	for k, v := range m.recentOpened {
		prevRecent[k] = v
	}
	prevFileState := make(map[string]*diskFileState, len(m.fileState))
	for k, v := range m.fileState {
		prevFileState[k] = v
	}

	changed := false

	// 1. Migrate pathToKey / keyToPath / idToPath.
	type keyMove struct {
		oldPath string
		newPath string
		key     PageKey
	}
	var keyMoves []keyMove
	for p, k := range m.pathToKey {
		if hasPathPrefix(p, oldDir) {
			keyMoves = append(keyMoves, keyMove{
				oldPath: p,
				newPath: replacePathPrefix(p, oldDir, newDir),
				key:     k,
			})
		}
	}
	for _, km := range keyMoves {
		delete(m.pathToKey, km.oldPath)
		delete(m.idToPath, stableIDForNormalized(km.oldPath))
		changed = true
	}
	for _, km := range keyMoves {
		if stale, ok := m.pathToKey[km.newPath]; ok && stale != km.key {
			delete(m.keyToPath, stale)
		}
		m.pathToKey[km.newPath] = km.key
		m.keyToPath[km.key] = km.newPath
		m.idToPath[stableIDForNormalized(km.newPath)] = km.newPath
	}

	// 2. Migrate pinnedNotes.
	var movedPinnedNotes []string
	for p := range m.pinnedNotes {
		if hasPathPrefix(p, oldDir) {
			movedPinnedNotes = append(movedPinnedNotes, p)
		}
	}
	for _, p := range movedPinnedNotes {
		delete(m.pinnedNotes, p)
		changed = true
	}
	for _, p := range movedPinnedNotes {
		m.pinnedNotes[replacePathPrefix(p, oldDir, newDir)] = true
	}

	// 3. Migrate pinnedFolders.
	var movedPinnedFolders []string
	for p := range m.pinnedFolders {
		if hasPathPrefix(p, oldDir) {
			movedPinnedFolders = append(movedPinnedFolders, p)
		}
	}
	for _, p := range movedPinnedFolders {
		delete(m.pinnedFolders, p)
		changed = true
	}
	for _, p := range movedPinnedFolders {
		m.pinnedFolders[replacePathPrefix(p, oldDir, newDir)] = true
	}

	// 4. Migrate recentOpened.
	type recentMove struct {
		oldPath string
		ts      time.Time
	}
	var movedRecents []recentMove
	for p, ts := range m.recentOpened {
		if hasPathPrefix(p, oldDir) {
			movedRecents = append(movedRecents, recentMove{oldPath: p, ts: ts})
		}
	}
	for _, rm := range movedRecents {
		delete(m.recentOpened, rm.oldPath)
		changed = true
	}
	for _, rm := range movedRecents {
		m.recentOpened[replacePathPrefix(rm.oldPath, oldDir, newDir)] = rm.ts
	}
	for i := range m.looseFiles {
		if hasPathPrefix(m.looseFiles[i].Path, oldDir) {
			m.looseFiles[i].Path = replacePathPrefix(m.looseFiles[i].Path, oldDir, newDir)
			changed = true
		}
	}

	// 5. Migrate in-memory fileState.
	type stateMove struct {
		oldKey string
		st     *diskFileState
	}
	var movedStates []stateMove
	for k, st := range m.fileState {
		if hasPathPrefix(k, oldCanon) {
			movedStates = append(movedStates, stateMove{oldKey: k, st: st})
		}
	}
	for _, sm := range movedStates {
		delete(m.fileState, sm.oldKey)
	}
	for _, sm := range movedStates {
		m.fileState[replacePathPrefix(sm.oldKey, oldCanon, newCanon)] = sm.st
	}

	if !changed {
		return nil
	}
	if err := m.saveStateLocked(); err != nil {
		m.pathToKey = prevPathToKey
		m.keyToPath = prevKeyToPath
		m.idToPath = prevIDToPath
		m.pinnedNotes = prevPinnedNotes
		m.pinnedFolders = prevPinnedFolders
		m.recentOpened = prevRecent
		m.looseFiles = prevLoose
		m.fileState = prevFileState
		return err
	}
	return nil
}

// TrashFolder safely moves dir into <dataDir>/trash/<UTC-ts>-<base> (never
// hard-deleting), snapshots PageKeys and pins for Undo restore, updates
// persisted state, and removes the subtree from all attached VaultIndexes.
func (m *Manager) TrashFolder(dir string) (TrashedFolder, error) {
	return m.trashFolder(dir, nil)
}

func (m *Manager) trashFolder(dir string, extraIdx *VaultIndex) (TrashedFolder, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	abs, err := normalizeAbsPath(dir)
	if err != nil {
		return TrashedFolder{}, err
	}
	source, _, err := m.folderSource(abs)
	if err != nil {
		return TrashedFolder{}, err
	}
	defer source.Close()
	trash, err := m.trashParent(filepath.Join(m.dataDir, "trash", "entry"), true)
	if err != nil {
		return TrashedFolder{}, err
	}
	defer trash.Close()
	from := rootedPath{source, filepath.Base(abs)}
	now := time.Now().UTC()
	stamp := now.Format("20060102-150405.000000000")

	// Collect all .md notes before moving so TrashedFolder.Notes is accurate.
	var notePaths []string
	_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			if p != abs && ignoreVaultPath(d.Name(), true) {
				return filepath.SkipDir
			}
			return nil
		}
		if isMarkdownFile(d.Name()) {
			notePaths = append(notePaths, filepath.Clean(p))
		}
		return nil
	})
	slices.Sort(notePaths)

	entry := m.snapshotTrashedFolder(abs, now)
	name, err := withUniqueFilename(stamp+"-"+from.name, "", "-", func(name string) error {
		to := rootedPath{trash, name}
		return m.transactFolder(from, to, folderTrash, entry)
	})
	if err != nil {
		return TrashedFolder{}, fmt.Errorf("vault: trash folder %s: %w", abs, err)
	}
	entry.TrashPath = filepath.Join(trash.Name(), name)
	for _, p := range notePaths {
		entry.Notes = append(entry.Notes, PathPair{Old: p, New: replacePathPrefix(p, abs, entry.TrashPath)})
	}
	for _, idx := range m.collectIndexes(extraIdx) {
		idx.RemoveDirTree(abs)
	}
	return entry, nil
}

func (m *Manager) snapshotTrashedFolder(abs string, at time.Time) TrashedFolder {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t := TrashedFolder{
		OrigDir: abs, At: at, PageKeys: map[string]PageKey{}, RecentOpened: map[string]time.Time{},
	}
	for p, k := range m.pathToKey {
		if hasPathPrefix(p, abs) {
			t.PageKeys[p] = k
		}
	}
	for p := range m.pinnedFolders {
		if hasPathPrefix(p, abs) {
			t.PinnedFolders = append(t.PinnedFolders, p)
		}
	}
	for p := range m.pinnedNotes {
		if hasPathPrefix(p, abs) {
			t.PinnedNotes = append(t.PinnedNotes, p)
		}
	}
	for p, ts := range m.recentOpened {
		if hasPathPrefix(p, abs) {
			t.RecentOpened[p] = ts
		}
	}
	for _, file := range m.looseFiles {
		if hasPathPrefix(file.Path, abs) {
			t.LooseFiles = append(t.LooseFiles, file)
		}
	}
	slices.Sort(t.PinnedFolders)
	slices.Sort(t.PinnedNotes)
	return t
}

// applyFolderIntent updates only the affected prefix. Reapplying a completed
// mutation after a restart produces the same metadata.
func (m *Manager) applyFolderIntent(intent folderIntent) error {
	if intent.Op == folderRelocate {
		return m.migratePrefixState(intent.From, intent.To)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	before := m.snapshotStateLocked()
	t := intent.Trash
	switch intent.Op {
	case folderTrash:
		m.looseFiles = slices.DeleteFunc(m.looseFiles, func(file LooseFile) bool { return hasPathPrefix(file.Path, intent.From) })
		for p := range m.pinnedFolders {
			if hasPathPrefix(p, intent.From) {
				delete(m.pinnedFolders, p)
			}
		}
		for p := range m.pinnedNotes {
			if hasPathPrefix(p, intent.From) {
				delete(m.pinnedNotes, p)
			}
		}
		for p := range m.recentOpened {
			if hasPathPrefix(p, intent.From) {
				delete(m.recentOpened, p)
			}
		}
	case folderRestore:
		for _, file := range t.LooseFiles {
			if hasPathPrefix(file.Path, intent.To) && !slices.ContainsFunc(m.looseFiles, func(other LooseFile) bool { return other.Path == file.Path }) {
				m.looseFiles = append(m.looseFiles, file)
			}
		}
		for p, k := range t.PageKeys {
			if !hasPathPrefix(p, intent.To) || !IsDiskPageKey(k) {
				continue
			}
			if use, taken := m.keyToPath[k]; taken && use != p {
				continue
			}
			m.pathToKey[p] = k
			if k >= m.nextKey {
				m.nextKey = k + 1
			}
		}
		for _, p := range t.PinnedFolders {
			if hasPathPrefix(p, intent.To) {
				m.pinnedFolders[p] = true
			}
		}
		for _, p := range t.PinnedNotes {
			if hasPathPrefix(p, intent.To) {
				m.pinnedNotes[p] = true
			}
		}
		for p, ts := range t.RecentOpened {
			if hasPathPrefix(p, intent.To) && ts.After(m.recentOpened[p]) {
				m.recentOpened[p] = ts
			}
		}
	default:
		return fmt.Errorf("vault: unknown folder operation %q", intent.Op)
	}
	if err := m.saveStateLocked(); err != nil {
		m.nextKey = before.NextKey
		m.applyPersistedStateLocked(before)
		return err
	}
	if intent.Op == folderTrash {
		canon, err := CanonicalPath(intent.From)
		if err == nil {
			for path := range m.fileState {
				if hasPathPrefix(path, canon) {
					delete(m.fileState, path)
				}
			}
		}
	}
	return nil
}

// RestoreTrashedFolder moves a previously trashed folder back to its original
// path (refusing overwrite if OrigDir already exists), restores its PageKeys
// and pins, and re-indexes all restored directories and notes.
func (m *Manager) RestoreTrashedFolder(t TrashedFolder) (FolderMove, error) {
	return m.restoreTrashedFolder(t, nil)
}

func (m *Manager) restoreTrashedFolder(t TrashedFolder, extraIdx *VaultIndex) (FolderMove, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	trashAbs, err := normalizeAbsPath(t.TrashPath)
	if err != nil {
		return FolderMove{}, err
	}
	origAbs, err := normalizeAbsPath(t.OrigDir)
	if err != nil {
		return FolderMove{}, err
	}
	trash, err := m.trashParent(trashAbs, false)
	if err != nil {
		return FolderMove{}, err
	}
	defer trash.Close()
	v, ok := m.VaultForPath(origAbs)
	if !ok {
		return FolderMove{}, ErrFolderOutsideRoot
	}
	if v.Root == origAbs {
		return FolderMove{}, ErrFolderRootDenied
	}
	parent, err := openFolderPath(v.Root, filepath.Dir(origAbs), true)
	if err != nil {
		return FolderMove{}, err
	}
	defer parent.Close()
	if err := checkDirNameCollision(parent, filepath.Base(origAbs), ""); err != nil {
		return FolderMove{}, err
	}
	from, to := rootedPath{trash, filepath.Base(trashAbs)}, rootedPath{parent, filepath.Base(origAbs)}
	if err := m.transactFolder(from, to, folderRestore, t); err != nil {
		return FolderMove{}, fmt.Errorf("vault: restore folder %s -> %s: %w", trashAbs, origAbs, err)
	}

	var restoredDirs []string
	var restoredNotes []string
	restoredDirs = append(restoredDirs, origAbs)
	_ = filepath.WalkDir(origAbs, func(p string, d fs.DirEntry, werr error) error {
		if werr != nil || d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		clean := filepath.Clean(p)
		if d.IsDir() {
			if clean != origAbs {
				if ignoreVaultPath(d.Name(), true) {
					return filepath.SkipDir
				}
				restoredDirs = append(restoredDirs, clean)
			}
			return nil
		}
		if isMarkdownFile(d.Name()) {
			restoredNotes = append(restoredNotes, clean)
		}
		return nil
	})
	slices.Sort(restoredNotes)

	indexes := m.collectIndexes(extraIdx)
	for _, idx := range indexes {
		for _, d := range restoredDirs {
			idx.AddDir(d)
		}
		for _, n := range restoredNotes {
			_ = m.PageKeyForPath(n)
			_ = idx.IndexFile(n)
		}
	}

	pairs := make([]PathPair, 0, len(restoredNotes))
	for _, n := range restoredNotes {
		pairs = append(pairs, PathPair{
			Old: replacePathPrefix(n, origAbs, trashAbs),
			New: n,
		})
	}
	return FolderMove{
		OldDir: trashAbs,
		NewDir: origAbs,
		Notes:  pairs,
	}, nil
}

// --- VaultIndex convenience wrappers for folder operations ---

// CreateFolder creates a subfolder inside parentDir via Manager and updates the index.
func (idx *VaultIndex) CreateFolder(parentDir, name string) (string, error) {
	if idx.mgr == nil {
		return "", errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.createFolder(parentDir, name, idx)
}

// RenameFolder renames dir to newName via Manager and updates the index.
func (idx *VaultIndex) RenameFolder(dir, newName string) (FolderMove, error) {
	if idx.mgr == nil {
		return FolderMove{}, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.renameFolder(dir, newName, idx)
}

// MoveFolder moves dir into destParent via Manager and updates the index.
func (idx *VaultIndex) MoveFolder(dir, destParent string) (FolderMove, error) {
	if idx.mgr == nil {
		return FolderMove{}, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.moveFolder(dir, destParent, idx)
}

// TrashFolder moves dir safely into dataDir/trash/ and updates the index.
func (idx *VaultIndex) TrashFolder(dir string) (TrashedFolder, error) {
	if idx.mgr == nil {
		return TrashedFolder{}, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.trashFolder(dir, idx)
}

// RestoreTrashedFolder restores a trashed folder and re-indexes its subtree.
func (idx *VaultIndex) RestoreTrashedFolder(t TrashedFolder) (FolderMove, error) {
	if idx.mgr == nil {
		return FolderMove{}, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.restoreTrashedFolder(t, idx)
}
