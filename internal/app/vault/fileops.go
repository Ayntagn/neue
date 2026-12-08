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
	if err := os.MkdirAll(absDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("vault: create dir %s: %w", absDir, err)
	}

	stem := SanitizeFilename(title)
	target := uniquePathInDir(absDir, stem, ".md", "")
	data := []byte(initialContent)

	if err := atomicWriteFile(target, data, 0o644); err != nil {
		return "", 0, fmt.Errorf("vault: create note %s: %w", target, err)
	}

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
	oldAbs, err := normalizeAbsPath(oldPath)
	if err != nil {
		return "", 0, err
	}

	unlock := m.lockPath(oldAbs)
	defer unlock()

	oldInfo, err := os.Lstat(oldAbs)
	if err != nil {
		return "", 0, fmt.Errorf("vault: stat %s: %w", oldAbs, err)
	}

	dir := filepath.Dir(oldAbs)
	ext := filepath.Ext(oldAbs)
	if ext == "" || (!strings.EqualFold(ext, ".md") && !strings.EqualFold(ext, ".markdown")) {
		ext = ".md"
	}
	stem := SanitizeFilename(newTitle)
	target := filepath.Join(dir, stem+ext)
	if target == oldAbs {
		key := m.PageKeyForPath(oldAbs)
		return oldAbs, key, nil
	}

	// Verify via os.SameFile whether target refers to the exact same inode as
	// oldAbs (case-only rename on a case-insensitive filesystem such as APFS).
	// If another distinct file already exists at target (including on a
	// case-sensitive filesystem where Note.md and note.md coexist), return a
	// collision error instead of overwriting it.
	sameFile := false
	if destInfo, destErr := os.Lstat(target); destErr == nil {
		if os.SameFile(oldInfo, destInfo) {
			sameFile = true
		} else {
			return "", 0, fmt.Errorf("vault: rename destination already exists: %s: %w", target, os.ErrExist)
		}
	} else if !errors.Is(destErr, os.ErrNotExist) {
		return "", 0, fmt.Errorf("vault: stat %s: %w", target, destErr)
	}

	if sameFile {
		if err := os.Rename(oldAbs, target); err != nil {
			return "", 0, fmt.Errorf("vault: rename %s -> %s: %w", oldAbs, target, err)
		}
		_ = syncDir(dir)
	} else {
		if err := moveFileNoReplace(oldAbs, target); err != nil {
			return "", 0, fmt.Errorf("vault: rename %s -> %s: %w", oldAbs, target, err)
		}
	}

	key, err := m.MigratePageKey(oldAbs, target)
	if err != nil {
		var rbErr error
		if sameFile {
			rbErr = os.Rename(target, oldAbs)
			if rbErr == nil {
				_ = syncDir(dir)
			}
		} else {
			rbErr = moveFileNoReplace(target, oldAbs)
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
	if err := os.MkdirAll(absDestDir, 0o755); err != nil {
		return "", 0, fmt.Errorf("vault: create destDir %s: %w", absDestDir, err)
	}

	base := filepath.Base(oldAbs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".md"
	}

	var target string
	var moveErr error
	for attempt := 0; attempt < 64; attempt++ {
		target = uniquePathInDir(absDestDir, stem, ext, "")
		moveErr = moveFileNoReplace(oldAbs, target)
		if moveErr == nil || !errors.Is(moveErr, os.ErrExist) {
			break
		}
	}
	if moveErr != nil {
		return "", 0, fmt.Errorf("vault: move %s -> %s: %w", oldAbs, target, moveErr)
	}

	key, err := m.MigratePageKey(oldAbs, target)
	if err != nil {
		if rbErr := moveFileNoReplace(target, oldAbs); rbErr != nil {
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
	srcAbs, err := normalizeAbsPath(srcPath)
	if err != nil {
		return "", 0, err
	}
	info, err := os.Stat(srcAbs)
	if err != nil {
		return "", 0, fmt.Errorf("vault: stat %s: %w", srcAbs, err)
	}
	data, err := os.ReadFile(srcAbs)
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

	target := uniqueCopyPathInDir(dir, stem, ext)
	if err := atomicWriteFile(target, data, info.Mode().Perm()); err != nil {
		return "", 0, fmt.Errorf("vault: duplicate %s -> %s: %w", srcAbs, target, err)
	}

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
	abs, err := normalizeAbsPath(path)
	if err != nil {
		return "", err
	}

	unlock := m.lockPath(abs)
	defer unlock()

	if _, err := os.Lstat(abs); err != nil {
		return "", fmt.Errorf("vault: stat %s: %w", abs, err)
	}

	trashDir := filepath.Join(m.dataDir, "trash")
	if err := os.MkdirAll(trashDir, 0o755); err != nil {
		return "", fmt.Errorf("vault: create trash dir: %w", err)
	}

	base := filepath.Base(abs)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	ts := time.Now().UTC().Format("20060102-150405.000000000")

	var trashedPath string
	var moveErr error
	for attempt := 0; attempt < 64; attempt++ {
		trashedPath = uniquePathInDir(trashDir, fmt.Sprintf("%s-%s", ts, stem), ext, "")
		moveErr = moveFileNoReplace(abs, trashedPath)
		if moveErr == nil || !errors.Is(moveErr, os.ErrExist) {
			break
		}
	}
	if moveErr != nil {
		return "", fmt.Errorf("vault: trash %s: %w", abs, moveErr)
	}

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
			if rbErr := moveFileNoReplace(trashedPath, abs); rbErr != nil {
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
	}
	if wasLoose {
		rec.LooseOpenedAt = looseRec.OpenedAt
		cp := looseRec
		rec.LooseRecord = &cp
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

	if _, err := os.Lstat(trashAbs); err != nil {
		return fmt.Errorf("vault: stat trashed %s: %w", trashAbs, err)
	}
	if _, err := os.Lstat(origAbs); err == nil {
		return fmt.Errorf("vault: restore destination already exists: %s: %w", origAbs, os.ErrExist)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("vault: check restore destination %s: %w", origAbs, err)
	}

	if err := moveFileNoReplace(trashAbs, origAbs); err != nil {
		return fmt.Errorf("vault: restore %s -> %s: %w", trashAbs, origAbs, err)
	}

	m.mu.Lock()
	rec, hasRec := m.trashedNotes[trashAbs]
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
				if rbErr := moveFileNoReplace(origAbs, trashAbs); rbErr != nil {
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

func uniquePathInDir(dir, stem, ext, allowSame string) string {
	cand := filepath.Join(dir, stem+ext)
	if cand == allowSame {
		return cand
	}
	if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	for i := 2; ; i++ {
		cand = filepath.Join(dir, fmt.Sprintf("%s %d%s", stem, i, ext))
		if cand == allowSame {
			return cand
		}
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
}

func uniqueCopyPathInDir(dir, stem, ext string) string {
	cand := filepath.Join(dir, stem+" Copy"+ext)
	if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
		return cand
	}
	for i := 2; ; i++ {
		cand = filepath.Join(dir, fmt.Sprintf("%s Copy %d%s", stem, i, ext))
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand
		}
	}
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
