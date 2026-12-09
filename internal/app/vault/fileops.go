package vault

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// SanitizeFilename converts a user-facing note title into a safe single-segment
// filename stem (without extension), stripping illegal filesystem characters
// and control characters.
func SanitizeFilename(title string) string {
	s := strings.TrimSpace(title)
	// Strip known markdown extension if the caller passed one.
	ext := strings.ToLower(filepath.Ext(s))
	if ext == ".md" || ext == ".markdown" {
		s = strings.TrimSpace(s[:len(s)-len(ext)])
	}

	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			continue
		}
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		case '\t', '\n', '\r', ' ':
			if !prevSpace && b.Len() > 0 {
				b.WriteByte(' ')
				prevSpace = true
			}
		default:
			b.WriteRune(r)
			prevSpace = false
		}
	}
	clean := strings.TrimSpace(b.String())
	clean = strings.Trim(clean, ".")
	clean = strings.TrimSpace(clean)
	if clean == "" {
		return "Untitled"
	}
	return clean
}

// MigratePageKey migrates the existing PageKey (plus pin, loose-file, and disk
// state metadata) from oldPath to newPath in-place without leaking stale keys.
func (m *Manager) MigratePageKey(oldPath, newPath string) (PageKey, error) {
	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		return 0, err
	}
	newAbs, err := normalizeAbsPath(newPath)
	if err != nil {
		return 0, err
	}
	oldCanon, err := CanonicalPath(oldAbs)
	if err != nil {
		oldCanon = oldAbs
	}
	newCanon, err := CanonicalPath(newAbs)
	if err != nil {
		newCanon = newAbs
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if oldAbs == newAbs {
		key := m.ensurePageKeyLocked(oldAbs)
		return key, nil
	}

	oldID := stableIDForNormalized(oldAbs)
	newID := stableIDForNormalized(newAbs)

	// Snapshot every piece of mutable Manager state so we can roll back
	// completely if persisting vaults.json fails.
	prevNextKey := m.nextKey
	prevOldKey, hadOldKey := m.pathToKey[oldAbs]
	prevNewKey, hadNewKey := m.pathToKey[newAbs]
	var prevOldKeyPath string
	hadOldKeyPath := false
	if hadOldKey {
		prevOldKeyPath, hadOldKeyPath = m.keyToPath[prevOldKey]
	}
	var prevNewKeyPath string
	hadNewKeyPath := false
	if hadNewKey {
		prevNewKeyPath, hadNewKeyPath = m.keyToPath[prevNewKey]
	}
	prevOldIDPath, hadOldID := m.idToPath[oldID]
	prevNewIDPath, hadNewID := m.idToPath[newID]
	prevOldPinned, hadOldPinned := m.pinnedNotes[oldAbs]
	prevNewPinned, hadNewPinned := m.pinnedNotes[newAbs]
	prevOldRecent, hadOldRecent := m.recentOpened[oldAbs]
	prevNewRecent, hadNewRecent := m.recentOpened[newAbs]
	prevOldState, hadOldState := m.fileState[oldCanon]
	prevNewState, hadNewState := m.fileState[newCanon]
	prevLoose := slices.Clone(m.looseFiles)

	key, existed := m.pathToKey[oldAbs]
	if existed {
		delete(m.pathToKey, oldAbs)
		delete(m.idToPath, oldID)
	} else if existingNew, ok := m.pathToKey[newAbs]; ok {
		key = existingNew
	} else {
		key = m.nextKey
		m.nextKey++
	}

	// If another stale key was previously registered for newAbs, remove its reverse mapping.
	if hadNewKey && prevNewKey != key {
		delete(m.keyToPath, prevNewKey)
	}

	m.pathToKey[newAbs] = key
	m.keyToPath[key] = newAbs
	m.idToPath[newID] = newAbs

	if m.pinnedNotes[oldAbs] {
		delete(m.pinnedNotes, oldAbs)
		m.pinnedNotes[newAbs] = true
	}

	if ts, ok := m.recentOpened[oldAbs]; ok {
		delete(m.recentOpened, oldAbs)
		if m.recentOpened == nil {
			m.recentOpened = map[string]time.Time{}
		}
		m.recentOpened[newAbs] = ts
	}

	if st, ok := m.fileState[oldCanon]; ok {
		delete(m.fileState, oldCanon)
		m.fileState[newCanon] = st
	}

	for i := range m.looseFiles {
		if m.looseFiles[i].Path == oldAbs {
			m.looseFiles[i].Path = newAbs
			m.looseFiles[i].Name = strings.TrimSuffix(filepath.Base(newAbs), filepath.Ext(newAbs))
		}
	}

	if err := m.saveStateLocked(); err != nil {
		m.nextKey = prevNextKey
		delete(m.keyToPath, key)
		if hadOldKey {
			m.pathToKey[oldAbs] = prevOldKey
			if hadOldKeyPath {
				m.keyToPath[prevOldKey] = prevOldKeyPath
			} else {
				delete(m.keyToPath, prevOldKey)
			}
		} else {
			delete(m.pathToKey, oldAbs)
		}
		if hadNewKey {
			m.pathToKey[newAbs] = prevNewKey
			if hadNewKeyPath {
				m.keyToPath[prevNewKey] = prevNewKeyPath
			} else {
				delete(m.keyToPath, prevNewKey)
			}
		} else {
			delete(m.pathToKey, newAbs)
		}
		if hadOldID {
			m.idToPath[oldID] = prevOldIDPath
		} else {
			delete(m.idToPath, oldID)
		}
		if hadNewID {
			m.idToPath[newID] = prevNewIDPath
		} else {
			delete(m.idToPath, newID)
		}
		if hadOldPinned {
			m.pinnedNotes[oldAbs] = prevOldPinned
		} else {
			delete(m.pinnedNotes, oldAbs)
		}
		if hadNewPinned {
			m.pinnedNotes[newAbs] = prevNewPinned
		} else {
			delete(m.pinnedNotes, newAbs)
		}
		if hadOldRecent {
			m.recentOpened[oldAbs] = prevOldRecent
		} else {
			delete(m.recentOpened, oldAbs)
		}
		if hadNewRecent {
			m.recentOpened[newAbs] = prevNewRecent
		} else {
			delete(m.recentOpened, newAbs)
		}
		if hadOldState {
			m.fileState[oldCanon] = prevOldState
		} else {
			delete(m.fileState, oldCanon)
		}
		if hadNewState {
			m.fileState[newCanon] = prevNewState
		} else {
			delete(m.fileState, newCanon)
		}
		m.looseFiles = prevLoose
		return 0, err
	}
	return key, nil
}

// CreateNoteInDir creates a new Markdown note inside dir using a sanitized,
// collision-free filename, writes initialContent atomically, allocates a stable
// PageKey, and indexes the note in all attached VaultIndexes.
func (m *Manager) CreateNoteInDir(dir, title, initialContent string) (string, PageKey, error) {
	return m.createNoteInDir(dir, title, initialContent, nil)
}

func (m *Manager) createNoteInDir(dir, title, initialContent string, extraIdx *VaultIndex) (string, PageKey, error) {
	absDir, err := normalizeAbsPath(dir)
	if err != nil {
		return "", 0, err
	}
	return m.createNoteAtPath("", "", absDir, title, initialContent, extraIdx)
}

// CreateVaultNote creates a note relative to its owning mount. A selected
// folder must still exist. Only an explicit new-folder target may make parents.
func (m *Manager) CreateVaultNote(root, existingRel, newRel, title string) (string, PageKey, error) {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		return "", 0, err
	}
	for _, rel := range []string{existingRel, newRel} {
		if rel != "" && !filepath.IsLocal(filepath.FromSlash(rel)) {
			return "", 0, ErrFolderOutsideRoot
		}
	}
	if newRel != "" {
		for _, name := range strings.Split(newRel, "/") {
			if _, err := ValidateFolderName(name); err != nil {
				return "", 0, err
			}
		}
	}
	return m.createNoteAtPath(absRoot, filepath.Join(absRoot, filepath.FromSlash(existingRel)), filepath.FromSlash(newRel), title, "", nil)
}

func (m *Manager) createNoteAtPath(vaultRoot, existingParent, dirPath, title, initialContent string, extraIdx *VaultIndex) (string, PageKey, error) {
	stem := SanitizeFilename(title)
	if len(stem)+len(" 2.md") > maxComponentBytes {
		return "", 0, ErrFolderNameTooLong
	}

	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	var dir *os.Root
	var err error
	if vaultRoot != "" {
		if v, ok := m.VaultForPath(vaultRoot); !ok || v.Root != vaultRoot {
			return "", 0, ErrFolderOutsideRoot
		}
		dir, err = openFolderPath(vaultRoot, existingParent, false)
		if err == nil {
			dir, err = walkOpenedFolders(dir, dirPath, true)
		}
	} else if v, ok := m.VaultForPath(dirPath); ok {
		dir, err = openFolderPath(v.Root, dirPath, true)
	} else {
		if err := os.MkdirAll(dirPath, 0o755); err != nil {
			return "", 0, err
		}
		dir, err = os.OpenRoot(dirPath)
	}
	if err != nil {
		return "", 0, err
	}
	defer dir.Close()
	absDir := dir.Name()
	data := []byte(initialContent)
	name, err := withUniqueFilename(stem, ".md", " ", func(name string) error {
		return createNoteExclusive(dir, name, data, 0o644)
	})
	if err != nil {
		return "", 0, fmt.Errorf("vault: create note in %s: %w", absDir, err)
	}
	target := filepath.Join(absDir, name)
	m.treeGen++

	key := m.PageKeyForPath(target)
	if info, serr := os.Stat(target); serr == nil {
		canon, cerr := CanonicalPath(target)
		if cerr != nil {
			canon = target
		}
		m.mu.Lock()
		m.fileState[canon] = &diskFileState{
			Hash:  sha256.Sum256(data),
			Mtime: info.ModTime(),
			Size:  info.Size(),
			Dirty: false,
		}
		m.mu.Unlock()
	}

	for _, idx := range m.collectIndexes(extraIdx) {
		_ = idx.IndexFile(target)
	}
	return target, key, nil
}

// RenameNote renames oldPath on disk to a sanitized filename derived from
// newTitle, migrating its existing PageKey in-place without leaking stale keys
// and updating all attached VaultIndexes & vaultcore handles.
func (m *Manager) RenameNote(oldPath, newTitle string) (string, PageKey, error) {
	return m.renameNote(oldPath, newTitle, nil)
}

func (m *Manager) renameNote(oldPath, newTitle string, extraIdx *VaultIndex) (string, PageKey, error) {
	m.treeMu.RLock()
	defer m.treeMu.RUnlock()

	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		return "", 0, err
	}

	unlock := m.lockPath(oldAbs)
	defer unlock()

	dir := filepath.Dir(oldAbs)
	ext := filepath.Ext(oldAbs)
	if ext == "" || (!strings.EqualFold(ext, ".md") && !strings.EqualFold(ext, ".markdown")) {
		ext = ".md"
	}
	stem := SanitizeFilename(newTitle)
	target := filepath.Join(dir, stem+ext)
	return m.relocateNoteToPathLocked(oldAbs, target, extraIdx)
}

// MoveNoteToPath relocates a note to an exact path, preserving its PageKey
// and refusing to replace another file. Undo uses this to restore the original
// filename even when MoveNote chose a unique name in the destination folder.
func (m *Manager) MoveNoteToPath(oldPath, newPath string) error {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()
	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		return err
	}
	newAbs, err := normalizeAbsPath(newPath)
	if err != nil {
		return err
	}
	unlock := m.lockPath(oldAbs)
	defer unlock()
	_, _, err = m.relocateNoteToPathLocked(oldAbs, newAbs, nil)
	if err == nil && oldAbs != newAbs {
		m.treeGen++
	}
	return err
}

func (m *Manager) relocateNoteToPathLocked(oldAbs, target string, extraIdx *VaultIndex) (string, PageKey, error) {
	fromDir, err := m.openNoteParent(oldAbs, false)
	if err != nil {
		return "", 0, err
	}
	defer fromDir.Close()
	from := rootedPath{fromDir, filepath.Base(oldAbs)}
	oldInfo, err := from.dir.Lstat(from.name)
	if err != nil {
		return "", 0, fmt.Errorf("vault: stat %s: %w", oldAbs, err)
	}
	if target == oldAbs {
		key := m.PageKeyForPath(oldAbs)
		return oldAbs, key, nil
	}
	if _, mounted := m.VaultForPath(oldAbs); mounted {
		if _, inVault := m.VaultForPath(target); !inVault {
			return "", 0, ErrFolderOutsideRoot
		}
	}
	toDir, err := m.openNoteParent(target, true)
	if err != nil {
		return "", 0, err
	}
	defer toDir.Close()
	to := rootedPath{toDir, filepath.Base(target)}

	// Verify via os.SameFile whether target refers to the exact same inode as
	// oldAbs (case-only rename on a case-insensitive filesystem such as APFS).
	// If another distinct file already exists at target (including on a
	// case-sensitive filesystem where Note.md and note.md coexist), return a
	// collision error instead of overwriting it.
	sameFile := false
	if destInfo, destErr := to.dir.Lstat(to.name); destErr == nil {
		if os.SameFile(oldInfo, destInfo) {
			sameFile = true
		} else {
			return "", 0, fmt.Errorf("vault: rename destination already exists: %s: %w", target, os.ErrExist)
		}
	} else if !errors.Is(destErr, os.ErrNotExist) {
		return "", 0, fmt.Errorf("vault: stat %s: %w", target, destErr)
	}

	if sameFile {
		if from.dir.Name() != to.dir.Name() {
			return "", 0, os.ErrExist
		}
		if err := from.dir.Rename(from.name, to.name); err != nil {
			return "", 0, fmt.Errorf("vault: rename %s -> %s: %w", oldAbs, target, err)
		}
		_ = syncDir(filepath.Dir(oldAbs))
	} else {
		if err := moveRootedNote(from, to); err != nil {
			return "", 0, fmt.Errorf("vault: rename %s -> %s: %w", oldAbs, target, err)
		}
	}

	key, err := m.MigratePageKey(oldAbs, target)
	if err != nil {
		var rbErr error
		if sameFile {
			rbErr = from.dir.Rename(to.name, from.name)
			if rbErr == nil {
				_ = syncDir(filepath.Dir(oldAbs))
			}
		} else {
			rbErr = moveRootedNote(to, from)
		}
		if rbErr != nil {
			return "", 0, fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		return "", 0, err
	}

	for _, idx := range m.collectIndexes(extraIdx) {
		_ = idx.RenamePath(oldAbs, target)
	}
	return target, key, nil
}

// MoveNote moves oldPath into destDir atomically, preserving its PageKey and
// updating all attached VaultIndexes & vaultcore handles.
func (m *Manager) MoveNote(oldPath, destDir string) (string, PageKey, error) {
	return m.moveNote(oldPath, destDir, nil)
}

func (m *Manager) moveNote(oldPath, destDir string, extraIdx *VaultIndex) (string, PageKey, error) {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		return "", 0, err
	}
	absDestDir, err := normalizeAbsPath(destDir)
	if err != nil {
		return "", 0, err
	}

	unlock := m.lockPath(oldAbs)
	defer unlock()

	if _, err := os.Lstat(oldAbs); err != nil {
		return "", 0, fmt.Errorf("vault: stat %s: %w", oldAbs, err)
	}
	if filepath.Dir(oldAbs) == absDestDir {
		key := m.PageKeyForPath(oldAbs)
		return oldAbs, key, nil
	}
	fromDir, err := m.openNoteParent(oldAbs, false)
	if err != nil {
		return "", 0, err
	}
	defer fromDir.Close()
	toDir, err := m.openNoteParent(filepath.Join(absDestDir, filepath.Base(oldAbs)), true)
	if err != nil {
		return "", 0, err
	}
	defer toDir.Close()

	base := filepath.Base(oldAbs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".md"
	}

	from := rootedPath{fromDir, base}
	name, moveErr := withUniqueFilename(stem, ext, " ", func(name string) error {
		return moveRootedNote(from, rootedPath{toDir, name})
	})
	target := filepath.Join(absDestDir, name)
	if moveErr != nil {
		return "", 0, fmt.Errorf("vault: move %s -> %s: %w", oldAbs, target, moveErr)
	}
	m.treeGen++

	key, err := m.MigratePageKey(oldAbs, target)
	if err != nil {
		if rbErr := moveRootedNote(rootedPath{toDir, name}, from); rbErr != nil {
			return "", 0, fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
		}
		return "", 0, err
	}

	for _, idx := range m.collectIndexes(extraIdx) {
		_ = idx.RenamePath(oldAbs, target)
	}
	return target, key, nil
}

// DuplicateNote atomically copies srcPath to `<stem> Copy.md` (avoiding
// collisions), allocates a new PageKey, and indexes the copy.
func (m *Manager) DuplicateNote(srcPath string) (string, PageKey, error) {
	return m.duplicateNote(srcPath, nil)
}

func (m *Manager) duplicateNote(srcPath string, extraIdx *VaultIndex) (string, PageKey, error) {
	m.treeMu.RLock()
	defer m.treeMu.RUnlock()

	srcAbs, err := normalizeAbsPath(srcPath)
	if err != nil {
		return "", 0, err
	}
	data, info, err := readRegularFile(srcAbs)
	if err != nil {
		return "", 0, fmt.Errorf("vault: read %s: %w", srcAbs, err)
	}

	dir := filepath.Dir(srcAbs)
	base := filepath.Base(srcAbs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".md"
	}

	parent, err := m.openNoteParent(srcAbs, false)
	if err != nil {
		return "", 0, err
	}
	defer parent.Close()
	name, err := withUniqueFilename(stem+" Copy", ext, " ", func(name string) error {
		return createNoteExclusive(parent, name, data, info.Mode().Perm())
	})
	if err != nil {
		return "", 0, fmt.Errorf("vault: duplicate %s: %w", srcAbs, err)
	}
	target := filepath.Join(dir, name)

	key := m.PageKeyForPath(target)
	for _, idx := range m.collectIndexes(extraIdx) {
		_ = idx.IndexFile(target)
	}
	return target, key, nil
}

// TrashNote moves path safely into dataDir/trash/ (never permanently deleting
// user data) and removes it from all attached VaultIndexes & vaultcore handles.
// The returned trashedPath can be passed to RestoreTrashedNote for exact Undo.
func (m *Manager) TrashNote(path string) (string, error) {
	return m.trashNote(path, nil)
}

func (m *Manager) trashNote(path string, extraIdx *VaultIndex) (string, error) {
	m.treeMu.RLock()
	defer m.treeMu.RUnlock()

	abs, err := normalizeAbsPath(path)
	if err != nil {
		return "", err
	}

	unlock := m.lockPath(abs)
	defer unlock()

	if _, err := os.Lstat(abs); err != nil {
		return "", fmt.Errorf("vault: stat %s: %w", abs, err)
	}

	source, err := m.openNoteParent(abs, false)
	if err != nil {
		return "", err
	}
	defer source.Close()
	trash, err := m.trashParent(filepath.Join(m.dataDir, "trash", "entry"), true)
	if err != nil {
		return "", err
	}
	defer trash.Close()

	base := filepath.Base(abs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	ts := time.Now().UTC().Format("20060102-150405.000000000")

	from := rootedPath{source, base}
	name, moveErr := withUniqueFilename(ts+"-"+stem, ext, "-", func(name string) error {
		return moveRootedNote(from, rootedPath{trash, name})
	})
	if moveErr != nil {
		return "", fmt.Errorf("vault: trash %s: %w", abs, moveErr)
	}
	to := rootedPath{trash, name}
	trashedPath := to.path()

	m.mu.Lock()
	var wasLoose bool
	var looseRec LooseFile
	if idx := slices.IndexFunc(m.looseFiles, func(lf LooseFile) bool { return lf.Path == abs }); idx >= 0 {
		wasLoose = true
		looseRec = m.looseFiles[idx]
		prevLoose := slices.Clone(m.looseFiles)
		m.looseFiles = slices.Delete(m.looseFiles, idx, idx+1)
		if err := m.saveStateLocked(); err != nil {
			m.looseFiles = prevLoose
			m.mu.Unlock()
			if rbErr := moveRootedNote(to, from); rbErr != nil {
				return "", fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
			}
			return "", err
		}
	}
	if m.trashedNotes == nil {
		m.trashedNotes = map[string]TrashedNote{}
	}
	rec := TrashedNote{
		TrashedPath: trashedPath,
		OrigPath:    abs,
		WasLoose:    wasLoose,
		parentPath:  source.Name(),
	}
	if wasLoose {
		rec.LooseOpenedAt = looseRec.OpenedAt
		cp := looseRec
		rec.LooseRecord = &cp
	}
	if _, tracked := m.recentOpened[abs]; tracked {
		delete(m.recentOpened, abs)
		m.recentDirty = true
	}
	m.trashedNotes[trashedPath] = rec
	m.mu.Unlock()

	for _, idx := range m.collectIndexes(extraIdx) {
		idx.RemoveFile(abs)
	}
	return trashedPath, nil
}

// RestoreTrashedNote moves trashedPath back to origPath atomically and
// re-indexes it in all attached VaultIndexes & vaultcore handles.
func (m *Manager) RestoreTrashedNote(trashedPath, origPath string) error {
	return m.restoreTrashedNote(trashedPath, origPath, nil)
}

func (m *Manager) restoreTrashedNote(trashedPath, origPath string, extraIdx *VaultIndex) error {
	m.treeMu.Lock()
	defer m.treeMu.Unlock()

	trashAbs, err := normalizeAbsPath(trashedPath)
	if err != nil {
		return err
	}
	origAbs, err := normalizeAbsPath(origPath)
	if err != nil {
		return err
	}

	unlock := m.lockPath(origAbs)
	defer unlock()

	trash, err := m.trashParent(trashAbs, false)
	if err != nil {
		return err
	}
	defer trash.Close()
	if _, err := os.Lstat(origAbs); err == nil {
		return fmt.Errorf("vault: restore destination already exists: %s: %w", origAbs, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: check restore destination %s: %w", origAbs, err)
	}

	rec, hasRec := m.TrashedNote(trashAbs)
	if hasRec && rec.OrigPath != origAbs {
		return ErrFolderOutsideRoot
	}
	var orig *os.Root
	if v, ok := m.VaultForPath(origAbs); ok {
		orig, err = openFolderPath(v.Root, filepath.Dir(origAbs), true)
	} else if hasRec {
		// A loose note can only return to the physical parent recorded at trash time.
		if parent, err := filepath.EvalSymlinks(filepath.Dir(origAbs)); err != nil || parent != rec.parentPath {
			return ErrFolderOutsideRoot
		}
		orig, err = openFolderPath(rec.parentPath, rec.parentPath, false)
	} else {
		return ErrFolderOutsideRoot
	}
	if err != nil {
		return err
	}
	defer orig.Close()
	from, to := rootedPath{trash, filepath.Base(trashAbs)}, rootedPath{orig, filepath.Base(origAbs)}
	if err := moveRootedNote(from, to); err != nil {
		return fmt.Errorf("vault: restore %s -> %s: %w", trashAbs, origAbs, err)
	}
	m.treeGen++

	m.mu.Lock()
	if hasRec && rec.WasLoose {
		if !slices.ContainsFunc(m.looseFiles, func(lf LooseFile) bool { return lf.Path == origAbs }) {
			lf := LooseFile{
				Path:     origAbs,
				Name:     strings.TrimSuffix(filepath.Base(origAbs), filepath.Ext(origAbs)),
				OpenedAt: rec.LooseOpenedAt,
			}
			if rec.LooseRecord != nil {
				lf = *rec.LooseRecord
				lf.Path = origAbs
				lf.Name = strings.TrimSuffix(filepath.Base(origAbs), filepath.Ext(origAbs))
			}
			if lf.OpenedAt.IsZero() {
				lf.OpenedAt = time.Now().UTC()
			}
			prevLoose := slices.Clone(m.looseFiles)
			m.looseFiles = append(m.looseFiles, lf)
			if err := m.saveStateLocked(); err != nil {
				m.looseFiles = prevLoose
				m.mu.Unlock()
				if rbErr := moveRootedNote(to, from); rbErr != nil {
					return fmt.Errorf("%w (rollback failed: %v)", err, rbErr)
				}
				return err
			}
		}
	}
	delete(m.trashedNotes, trashAbs)
	m.mu.Unlock()

	_ = m.PageKeyForPath(origAbs)
	for _, idx := range m.collectIndexes(extraIdx) {
		idx.AddDir(filepath.Dir(origAbs))
		_ = idx.IndexFile(origAbs)
	}
	return nil
}

func (m *Manager) collectIndexes(extra *VaultIndex) []*VaultIndex {
	list := m.attachedIndexes()
	if extra == nil {
		return list
	}
	for _, x := range list {
		if x == extra {
			return list
		}
	}
	return append(list, extra)
}

func (m *Manager) openNoteParent(path string, create bool) (*os.Root, error) {
	parent := filepath.Dir(path)
	if v, ok := m.VaultForPath(path); ok {
		return openFolderPath(v.Root, parent, create)
	}
	physical, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return nil, err
	}
	return openFolderPath(physical, physical, false)
}

// --- VaultIndex convenience wrappers delegating to Manager + keeping index synced ---

// CreateNoteInDir creates a note in dir via the index's Manager and indexes it.
func (idx *VaultIndex) CreateNoteInDir(dir, title, initialContent string) (string, PageKey, error) {
	if idx.mgr == nil {
		return "", 0, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.createNoteInDir(dir, title, initialContent, idx)
}

// RenameNote renames oldPath to newTitle via the index's Manager, migrating
// its PageKey in-place and updating the index & vaultcore.
func (idx *VaultIndex) RenameNote(oldPath, newTitle string) (string, PageKey, error) {
	if idx.mgr == nil {
		return "", 0, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.renameNote(oldPath, newTitle, idx)
}

// MoveNote moves oldPath into destDir via the index's Manager, preserving its
// PageKey and updating the index & vaultcore.
func (idx *VaultIndex) MoveNote(oldPath, destDir string) (string, PageKey, error) {
	if idx.mgr == nil {
		return "", 0, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.moveNote(oldPath, destDir, idx)
}

// DuplicateNote duplicates srcPath via the index's Manager and indexes the copy.
func (idx *VaultIndex) DuplicateNote(srcPath string) (string, PageKey, error) {
	if idx.mgr == nil {
		return "", 0, errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.duplicateNote(srcPath, idx)
}

// TrashNote safely moves path into dataDir/trash/ and removes it from the index.
func (idx *VaultIndex) TrashNote(path string) (string, error) {
	if idx.mgr == nil {
		return "", errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.trashNote(path, idx)
}

// RestoreTrashedNote restores trashedPath back to origPath and re-indexes it.
func (idx *VaultIndex) RestoreTrashedNote(trashedPath, origPath string) error {
	if idx.mgr == nil {
		return errors.New("vault: VaultIndex has no Manager")
	}
	return idx.mgr.restoreTrashedNote(trashedPath, origPath, idx)
}
