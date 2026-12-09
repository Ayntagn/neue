package vault

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/doc"
)

var (
	// ErrExternalConflict is returned by checked saves when the file on disk
	// diverged from the caller's baseline revision.
	ErrExternalConflict = errors.New("vault: external modification conflict")
	// ErrFileDeleted is returned by checked saves when the target file no
	// longer exists on disk and Force is false.
	ErrFileDeleted = errors.New("vault: file deleted on disk")
)

// ExternalConflictError describes a detected external modification conflict
// returned by SaveNoteChecked / SaveNoteIfUnchanged / SaveBytesChecked.
type ExternalConflictError struct {
	Path         string
	ExpectedHash [32]byte
	DiskHash     [32]byte
	DiskMtime    time.Time
	DiskSize     int64
}

func (e *ExternalConflictError) Error() string {
	return fmt.Sprintf("vault: external conflict on %s (disk mtime %s, size %d)", e.Path, e.DiskMtime.UTC().Format(time.RFC3339Nano), e.DiskSize)
}

func (e *ExternalConflictError) Unwrap() error { return ErrExternalConflict }

// FileDeletedError reports that a checked save found the file missing on disk.
type FileDeletedError struct {
	Path string
}

func (e *FileDeletedError) Error() string {
	return fmt.Sprintf("vault: file deleted on disk: %s", e.Path)
}

func (e *FileDeletedError) Unwrap() error { return ErrFileDeleted }

// SaveOptions controls conflict checking and recovery behavior for checked saves.
type SaveOptions struct {
	Markdown             markdown.Options
	ExpectedHash         [32]byte
	HasExpectedHash      bool
	ExpectedModTime      time.Time
	Force                bool
	PreserveConflictCopy bool
}

func (o SaveOptions) hasBaseline() bool {
	return o.HasExpectedHash || o.ExpectedHash != ([32]byte{})
}

// DiskNote is a local .md file loaded into an Incipit Snapshot along with its
// lossless SourceMap and on-disk integrity metadata.
type DiskNote struct {
	Path      string
	PageKey   PageKey
	StableID  string
	Snapshot  *doc.Snapshot
	SourceMap *markdown.SourceMap
	Hash      [32]byte
	Mtime     time.Time
	Size      int64
}

// SaveResult reports the post-write metadata of a saved local .md file.
type SaveResult struct {
	Path             string
	CanonicalPath    string
	Hash             [32]byte
	Mtime            time.Time
	Size             int64
	Bytes            int
	ConflictCopyPath string
}

// ExternalStatus classifies how the file on disk relates to the last loaded or
// saved snapshot in the editor.
type ExternalStatus uint8

const (
	// ExternalClean means the file on disk matches our last known content.
	ExternalClean ExternalStatus = iota
	// ExternalReloadable means the file changed externally while the buffer is clean.
	ExternalReloadable
	// ExternalConflict means the file changed externally while the buffer has unsaved edits.
	ExternalConflict
	// ExternalDeleted means the file no longer exists on disk.
	ExternalDeleted
)

func (s ExternalStatus) String() string {
	switch s {
	case ExternalClean:
		return "clean"
	case ExternalReloadable:
		return "reloadable"
	case ExternalConflict:
		return "conflict"
	case ExternalDeleted:
		return "deleted"
	default:
		return "unknown"
	}
}

// LoadNote reads absPath from disk, parses it losslessly into an Incipit
// Snapshot + SourceMap, and records its SHA-256 and mtime baseline.
func (m *Manager) LoadNote(absPath string) (*DiskNote, error) {
	return m.LoadNoteWith(absPath, markdown.Options{})
}

// LoadNoteWith reads absPath using custom markdown.Options.
func (m *Manager) LoadNoteWith(absPath string, opts markdown.Options) (*DiskNote, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return nil, err
	}
	target, err := CanonicalPath(abs)
	if err != nil {
		target = abs
	}
	raw, info, err := readRegularFile(target)
	if err != nil {
		return nil, fmt.Errorf("vault: read %s: %w", abs, err)
	}
	parsed, err := markdown.ParseDocumentWith(raw, opts)
	if err != nil {
		return nil, fmt.Errorf("vault: parse %s: %w", abs, err)
	}
	hash := sha256.Sum256(raw)
	key := m.PageKeyForPath(abs)
	id := m.StableID(abs)

	m.mu.Lock()
	m.fileState[target] = &diskFileState{
		Hash:  hash,
		Mtime: info.ModTime(),
		Size:  int64(len(raw)),
		Dirty: false,
	}
	m.mu.Unlock()

	return &DiskNote{
		Path:      abs,
		PageKey:   key,
		StableID:  id,
		Snapshot:  parsed.Snapshot,
		SourceMap: parsed.SourceMap,
		Hash:      hash,
		Mtime:     info.ModTime(),
		Size:      int64(len(raw)),
	}, nil
}

// SaveNote serializes d losslessly using sourceMap and writes absPath
// atomically via a temp file + rename, updating tracked SHA-256 and mtime.
func (m *Manager) SaveNote(absPath string, d doc.Reader, sourceMap *markdown.SourceMap) (SaveResult, error) {
	return m.SaveNoteWith(absPath, d, sourceMap, markdown.Options{})
}

// SaveNoteWith serializes d using custom markdown.Options and saves atomically.
func (m *Manager) SaveNoteWith(absPath string, d doc.Reader, sourceMap *markdown.SourceMap, opts markdown.Options) (SaveResult, error) {
	return m.SaveNoteChecked(absPath, d, sourceMap, SaveOptions{Markdown: opts})
}

// SaveNoteIfUnchanged serializes d and writes absPath only if the target file
// still exists and matches expectedHash.
func (m *Manager) SaveNoteIfUnchanged(absPath string, d doc.Reader, sourceMap *markdown.SourceMap, expectedHash [32]byte, expectedModTime time.Time) (SaveResult, error) {
	return m.SaveNoteChecked(absPath, d, sourceMap, SaveOptions{
		ExpectedHash:    expectedHash,
		HasExpectedHash: true,
		ExpectedModTime: expectedModTime,
	})
}

// SaveNoteChecked serializes d and writes absPath under a per-canonical-path
// lock, enforcing baseline revision preconditions and symlink preservation.
func (m *Manager) SaveNoteChecked(absPath string, d doc.Reader, sourceMap *markdown.SourceMap, opts SaveOptions) (SaveResult, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return SaveResult{}, err
	}
	data, err := markdown.SerializeRoundTrip(d, sourceMap, opts.Markdown)
	if err != nil {
		return SaveResult{}, fmt.Errorf("vault: serialize %s: %w", abs, err)
	}
	return m.SaveBytesChecked(abs, data, opts)
}

// SaveBytesChecked writes raw Markdown bytes to absPath under a per-canonical-path
// lock, resolving symlinks so atomic replacement updates the target rather than
// replacing the symlink, and enforcing baseline revision checks.
func (m *Manager) SaveBytesChecked(absPath string, data []byte, opts SaveOptions) (SaveResult, error) {
	m.treeMu.RLock()
	defer m.treeMu.RUnlock()

	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return SaveResult{}, err
	}
	target, err := CanonicalPath(abs)
	if err != nil {
		return SaveResult{}, err
	}

	unlock := m.lockPath(target)
	defer func() {
		if unlock != nil {
			unlock()
		}
	}()

	// Re-resolve inside the lock in case symlink state changed while waiting.
	if resolved, rerr := CanonicalPath(abs); rerr == nil && resolved != target {
		unlock()
		unlock = nil
		target = resolved
		unlock = m.lockPath(target)
	}

	checkBaseline := opts.hasBaseline()
	mode := os.FileMode(0o644)
	var conflictCopyPath string

	// Check whether the logical path (including symlink itself) or target disappeared.
	_, lstatErr := os.Lstat(abs)
	targetInfo, statErr := os.Stat(target)
	exists := lstatErr == nil && statErr == nil

	if !exists {
		if checkBaseline && !opts.Force {
			if errors.Is(lstatErr, os.ErrNotExist) || errors.Is(statErr, os.ErrNotExist) {
				return SaveResult{}, &FileDeletedError{Path: abs}
			}
		}
		if lstatErr != nil && !errors.Is(lstatErr, os.ErrNotExist) {
			return SaveResult{}, fmt.Errorf("vault: lstat %s: %w", abs, lstatErr)
		}
		if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
			return SaveResult{}, fmt.Errorf("vault: stat %s: %w", target, statErr)
		}
	} else {
		if !targetInfo.Mode().IsRegular() {
			return SaveResult{}, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", target, targetInfo.Mode(), ErrNotRegularFile)
		}
		mode = targetInfo.Mode().Perm()
		if checkBaseline || (opts.Force && opts.PreserveConflictCopy) {
			diskRaw, _, readErr := readRegularFile(target)
			if readErr != nil {
				if errors.Is(readErr, os.ErrNotExist) && checkBaseline && !opts.Force {
					return SaveResult{}, &FileDeletedError{Path: abs}
				}
				return SaveResult{}, fmt.Errorf("vault: read %s: %w", target, readErr)
			}
			diskHash := sha256.Sum256(diskRaw)
			if checkBaseline && diskHash != opts.ExpectedHash {
				if !opts.Force {
					return SaveResult{}, &ExternalConflictError{
						Path:         abs,
						ExpectedHash: opts.ExpectedHash,
						DiskHash:     diskHash,
						DiskMtime:    targetInfo.ModTime(),
						DiskSize:     int64(len(diskRaw)),
					}
				}
				copyPath, copyErr := writeConflictBackup(target, diskRaw, mode)
				if copyErr != nil {
					return SaveResult{}, fmt.Errorf("vault: write conflict backup for %s: %w", abs, copyErr)
				}
				conflictCopyPath = copyPath
			} else if !checkBaseline && opts.Force && opts.PreserveConflictCopy && diskHash != sha256.Sum256(data) {
				copyPath, copyErr := writeConflictBackup(target, diskRaw, mode)
				if copyErr != nil {
					return SaveResult{}, fmt.Errorf("vault: write conflict backup for %s: %w", abs, copyErr)
				}
				conflictCopyPath = copyPath
			}
		}
	}

	hash := sha256.Sum256(data)
	m.mu.Lock()
	if m.inFlightSave == nil {
		m.inFlightSave = map[string][32]byte{}
	}
	m.inFlightSave[target] = hash
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if cur, ok := m.inFlightSave[target]; ok && cur == hash {
			delete(m.inFlightSave, target)
		}
		m.mu.Unlock()
	}()

	if err := atomicWriteFile(target, data, mode); err != nil {
		return SaveResult{}, fmt.Errorf("vault: save %s: %w", abs, err)
	}
	info, err := os.Stat(target)
	if err != nil {
		return SaveResult{}, fmt.Errorf("vault: stat after save %s: %w", abs, err)
	}
	_ = m.PageKeyForPath(abs)

	m.mu.Lock()
	m.fileState[target] = &diskFileState{
		Hash:  hash,
		Mtime: info.ModTime(),
		Size:  info.Size(),
		Dirty: false,
	}
	m.mu.Unlock()

	return SaveResult{
		Path:             abs,
		CanonicalPath:    target,
		Hash:             hash,
		Mtime:            info.ModTime(),
		Size:             info.Size(),
		Bytes:            len(data),
		ConflictCopyPath: conflictCopyPath,
	}, nil
}

func writeConflictBackup(target string, diskRaw []byte, perm os.FileMode) (string, error) {
	dir := filepath.Dir(target)
	base := filepath.Base(target)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if ext == "" {
		ext = ".md"
	}
	ts := time.Now().UTC().Format("20060102-150405")
	candidate := filepath.Join(dir, fmt.Sprintf("%s.conflict-%s%s", stem, ts, ext))
	for i := 1; ; i++ {
		if _, err := os.Lstat(candidate); errors.Is(err, os.ErrNotExist) {
			break
		}
		candidate = filepath.Join(dir, fmt.Sprintf("%s.conflict-%s-%d%s", stem, ts, i, ext))
	}
	if err := atomicWriteFile(candidate, diskRaw, perm); err != nil {
		return "", err
	}
	return candidate, nil
}

// SetDirty updates whether absPath currently has unsaved in-memory edits.
func (m *Manager) SetDirty(absPath string, dirty bool) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return
	}
	key, err := CanonicalPath(abs)
	if err != nil {
		key = abs
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, ok := m.fileState[key]
	if !ok {
		st = &diskFileState{}
		m.fileState[key] = st
	}
	st.Dirty = dirty
}

// CheckExternal compares absPath on disk against the last loaded/saved state
// using the manager's tracked dirty flag.
func (m *Manager) CheckExternal(absPath string) (ExternalStatus, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return ExternalClean, err
	}
	key, err := CanonicalPath(abs)
	if err != nil {
		key = abs
	}
	m.mu.RLock()
	st, ok := m.fileState[key]
	var dirty bool
	if ok {
		dirty = st.Dirty
	}
	m.mu.RUnlock()
	return m.CheckExternalDirty(abs, dirty)
}

// CheckExternalDirty compares absPath on disk against the last loaded/saved
// state with an explicit dirty flag.
func (m *Manager) CheckExternalDirty(absPath string, dirty bool) (ExternalStatus, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return ExternalClean, err
	}
	key, err := CanonicalPath(abs)
	if err != nil {
		key = abs
	}
	m.mu.RLock()
	st, tracked := m.fileState[key]
	var prevHash [32]byte
	var prevMtime time.Time
	var prevSize int64
	if tracked {
		prevHash = st.Hash
		prevMtime = st.Mtime
		prevSize = st.Size
	}
	m.mu.RUnlock()

	if _, lerr := os.Lstat(abs); lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return ExternalDeleted, nil
		}
		return ExternalClean, fmt.Errorf("vault: lstat %s: %w", abs, lerr)
	}
	info, err := os.Stat(abs)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ExternalDeleted, nil
		}
		return ExternalClean, fmt.Errorf("vault: stat %s: %w", abs, err)
	}
	if !info.Mode().IsRegular() {
		return ExternalClean, fmt.Errorf("vault: %s is not a regular file (mode %s): %w", abs, info.Mode(), ErrNotRegularFile)
	}
	if !tracked {
		return ExternalClean, nil
	}
	// Fast path: identical size and nanosecond mtime.
	if info.Size() == prevSize && info.ModTime().Equal(prevMtime) {
		return ExternalClean, nil
	}
	raw, finfo, err := readRegularFile(key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ExternalDeleted, nil
		}
		return ExternalClean, fmt.Errorf("vault: read %s: %w", abs, err)
	}
	info = finfo
	curHash := sha256.Sum256(raw)
	if curHash == prevHash {
		// Content unchanged even though mtime was touched; refresh cached mtime.
		m.mu.Lock()
		if cur, ok := m.fileState[key]; ok && cur.Hash == prevHash {
			cur.Mtime = info.ModTime()
			cur.Size = info.Size()
		}
		m.mu.Unlock()
		return ExternalClean, nil
	}
	// Re-check latest tracked and in-flight self-save hash so our own atomic
	// write is never mistaken for an external modification by a concurrent watcher.
	m.mu.RLock()
	if latest, ok := m.fileState[key]; ok && latest.Hash == curHash {
		m.mu.RUnlock()
		return ExternalClean, nil
	}
	if pending, ok := m.inFlightSave[key]; ok && pending == curHash {
		m.mu.RUnlock()
		return ExternalClean, nil
	}
	m.mu.RUnlock()
	if dirty {
		return ExternalConflict, nil
	}
	return ExternalReloadable, nil
}

// atomicWriteFile writes data to a temporary file in target's directory,
// fsyncs it, and atomically renames it over target. On any failure the temp
// file is removed so no orphan files are left behind.
func atomicWriteFile(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return syncDir(dir)
}

// syncDir fsyncs a directory so preceding renames/unlinks are crash-durable,
// ignoring harmless EINVAL/EBADF/ENOTSUP errors on filesystems that do not
// support directory fsync.
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return nil
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil {
		if errors.Is(syncErr, syscall.EINVAL) ||
			errors.Is(syncErr, syscall.EBADF) ||
			errors.Is(syncErr, syscall.EPERM) ||
			errors.Is(syncErr, syscall.EROFS) ||
			errors.Is(syncErr, syscall.ENOTSUP) {
			return nil
		}
		return syncErr
	}
	if closeErr != nil && !errors.Is(closeErr, syscall.EINVAL) && !errors.Is(closeErr, syscall.EBADF) {
		return closeErr
	}
	return nil
}

// moveFileNoReplace moves src to dst without ever overwriting an existing file
// at dst. On Unix/macOS it uses os.Link(src, dst) + os.Remove(src) which is
// atomic no-replace at the kernel level (returning os.ErrExist if dst already
// exists). When hard links are unsupported or src and dst are on different
// volumes, it falls back to exclusive creation (O_CREATE|O_EXCL, or os.Symlink
// for symlinks) + fsync + unlink, and fsyncs both parent directories.
func moveFileNoReplace(src, dst string) error {
	srcDir := filepath.Dir(src)
	dstDir := filepath.Dir(dst)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		_ = syncDir(dstDir)
		if rmErr := os.Remove(src); rmErr != nil {
			_ = os.Remove(dst)
			return rmErr
		}
		_ = syncDir(srcDir)
		return nil
	} else {
		if errors.Is(err, os.ErrExist) {
			return err
		}
		if !shouldFallbackExclusiveCopy(err) {
			return err
		}
	}
	return copyFileExclusiveAndRemove(src, dst)
}

func shouldFallbackExclusiveCopy(err error) bool {
	return errors.Is(err, syscall.EXDEV) ||
		errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) ||
		errors.Is(err, syscall.ENOSYS) ||
		errors.Is(err, syscall.EMLINK) ||
		errors.Is(err, syscall.EPERM)
}

func copyFileExclusiveAndRemove(src, dst string) error {
	srcDir := filepath.Dir(src)
	dstDir := filepath.Dir(dst)
	linfo, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if linfo.Mode()&os.ModeSymlink != 0 {
		target, rerr := os.Readlink(src)
		if rerr != nil {
			return rerr
		}
		if serr := os.Symlink(target, dst); serr != nil {
			return serr
		}
		_ = syncDir(dstDir)
		if rmErr := os.Remove(src); rmErr != nil {
			_ = os.Remove(dst)
			return rmErr
		}
		_ = syncDir(srcDir)
		return nil
	}
	data, _, err := readRegularFile(src)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, linfo.Mode().Perm())
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(dst)
	}
	if _, err := f.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := f.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	_ = syncDir(dstDir)
	if rmErr := os.Remove(src); rmErr != nil {
		_ = os.Remove(dst)
		return rmErr
	}
	_ = syncDir(srcDir)
	return nil
}
