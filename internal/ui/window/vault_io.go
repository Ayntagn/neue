package window

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/themes"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/core/templates"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

const (
	externalOpenDedupWindow = time.Second
	sourceParseNoticeID     = "source.parse"
)

// errPendingConflict signals that a disk-backed sheet has an unresolved external
// modification or deletion conflict and must not be silently overwritten or
// discarded on quit/close.
var errPendingConflict = errors.New("window: unresolved external file conflict")

// PendingConflictError carries the conflicted sheet identity and underlying
// vault conflict or deletion error.
type PendingConflictError struct {
	Path  string
	Page  workspace.PageID
	Cause error
}

func (e *PendingConflictError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("window: unresolved conflict on %s: %v", e.Path, e.Cause)
	}
	return fmt.Sprintf("window: unresolved conflict on %s", e.Path)
}

func (e *PendingConflictError) Unwrap() error { return e.Cause }

func (e *PendingConflictError) Is(target error) bool {
	return target == errPendingConflict
}

func canonicalDiskKey(path string) string {
	if p, err := vault.CanonicalPath(path); err == nil && p != "" {
		return p
	}
	if abs, err := filepath.Abs(path); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(path)
}

func (a *AppState) diskSessionForPath(path string) *sheetSession {
	if a == nil || a.diskSessions == nil || path == "" {
		return nil
	}
	if s := a.diskSessions[canonicalDiskKey(path)]; s != nil {
		return s
	}
	if abs, err := filepath.Abs(path); err == nil {
		return a.diskSessions[filepath.Clean(abs)]
	}
	return a.diskSessions[path]
}

func isMarkdownPath(p string) bool {
	ext := strings.ToLower(filepath.Ext(p))
	return ext == ".md" || ext == ".markdown"
}

// OpenDiskFile opens a local .md file directly onto the Desk (registering it as
// a Loose file if it does not belong to an already-mounted vault).
func (a *AppState) OpenDiskFile(absPath string, alongside bool) (*sheetSession, error) {
	if !alongside {
		return a.openDiskFileWithMode(absPath, openInPlace)
	}
	session, err := a.prepareDiskOpen(absPath)
	if err != nil {
		return nil, err
	}
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil && a.Shell.DeskComposed() {
			a.Workspace.SetTree(shellTree)
		}
	}
	if err := a.Workspace.Open(session.page); err != nil {
		return nil, err
	}
	a.bumpVaultState()
	a.selectMounted()
	if a.Shell != nil {
		if a.Shell.DeskComposed() {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
			a.deskTreeDirty = true
		}
		a.Shell.ShowDesk()
	}
	return session, nil
}

// ensureDiskSession returns or creates the sheetSession backing absPath.
func (a *AppState) ensureDiskSession(absPath string) (*sheetSession, error) {
	vb, err := a.ensureVault()
	if err != nil {
		return nil, err
	}
	norm, err := filepath.Abs(absPath)
	if err != nil {
		return nil, err
	}
	norm = filepath.Clean(norm)
	if existing := a.diskSessionForPath(norm); existing != nil {
		return existing, nil
	}
	key := vb.mgr.PageKeyForPath(norm)
	summary := storage.Summary{Title: strings.TrimSuffix(filepath.Base(norm), filepath.Ext(norm))}
	if meta, ok := vb.index.Note(norm); ok {
		if meta.Title != "" {
			summary.Title = meta.Title
		}
		summary.Words = meta.WordCount
		summary.Excerpt = meta.Excerpt
	}
	id, err := a.Workspace.CreatePageFrom(func(id workspace.PageID) (workspace.Session, error) {
		s := &sheetSession{
			page:     id,
			key:      storage.PageKey(key),
			summary:  summary,
			saved:    true,
			diskPath: norm,
		}
		a.putSession(id, s)
		return s, nil
	})
	if err != nil {
		return nil, err
	}
	return a.sessions[id], nil
}

func (a *AppState) isDiskSession(session *sheetSession) bool {
	return session != nil && (session.diskPath != "" || vault.IsDiskPageKey(vault.PageKey(session.key)))
}

// loadDiskEngine loads a disk-backed Markdown file via vault.LoadNote, retaining
// its *markdown.SourceMap for lossless round-trip saves.
func (a *AppState) loadDiskEngine(session *sheetSession) (*engine.Engine, error) {
	vb, err := a.ensureVault()
	if err != nil {
		return nil, err
	}
	path := session.diskPath
	if path == "" {
		if p, ok := vb.mgr.PathForPageKey(vault.PageKey(session.key)); ok {
			path = p
			session.diskPath = p
		}
	}
	note, err := vb.mgr.LoadNoteWith(path, markdown.Options{
		Picture: func(source string) (profile.Picture, bool) {
			localPath, ok := a.resolveDiskPicturePathForNote(path, source)
			if !ok {
				return profile.Picture{}, false
			}
			raw, rerr := os.ReadFile(localPath)
			if rerr != nil {
				return profile.Picture{Media: source}, true
			}
			cfg, _, derr := image.DecodeConfig(bytes.NewReader(raw))
			if derr != nil || cfg.Width <= 0 || cfg.Height <= 0 {
				return profile.Picture{Media: source}, true
			}
			return profile.Picture{Media: source, Width: cfg.Width, Height: cfg.Height}, true
		},
	})
	if err != nil {
		return nil, err
	}
	session.sourceMap = note.SourceMap
	session.handed = note.Snapshot
	session.diskHash = note.Hash
	session.hasDiskHash = true
	session.diskModTime = note.Mtime
	session.observedDiskHash = [32]byte{}
	session.hasObservedDiskHash = false
	session.diskDirty = false
	session.diskConflict = false
	session.diskMissing = false
	session.diskSaveErr = nil
	resetDiskSaveBackoff(session)
	session.firstDirtyAt = time.Time{}
	session.lastEditAt = time.Time{}
	session.lastEditRoot = note.Snapshot.Root()
	session.lastEditRaw = ""
	session.lastDraftAt = time.Time{}
	session.lastDraftRoot = nil
	session.lastDraftRaw = ""
	session.draftInFlight = false
	session.sourceRaw = ""
	session.sourceSyncRoot = nil // The source buffer has not been serialized yet.
	session.sourceDirty = false
	session.sourcePendingFlush = false
	session.sourceParseErr = nil
	updateSessionTextStats(session, note.Snapshot.Root())

	// Check crash-safe DraftStore for unsaved edits from a previous crash/failure.
	session.clearPendingRecovery()
	if ds := vb.mgr.DraftStore(); ds != nil {
		canon := session.diskCanonicalPath
		if canon == "" {
			canon = canonicalDiskKey(path)
		}
		if draft, ok := ds.LoadDraft(canon); ok && draft != nil {
			if sha256.Sum256(draft.Content) != note.Hash {
				session.draftPending = true
				session.draftContent = string(draft.Content)
				session.draftSavedAt = draft.SavedAt
				if draft.BaseHash != "" {
					if decoded, decErr := hex.DecodeString(strings.TrimSpace(draft.BaseHash)); decErr == nil && len(decoded) == sha256.Size {
						copy(session.draftBaseHash[:], decoded)
						session.hasDraftBaseHash = true
					}
				}
			} else {
				_, _ = a.clearDiskDraft(canon, note.Hash)
			}
		}
	}
	return engine.New(note.Snapshot, a.Product.Program, engine.Options{Fault: func(err error) {
		log.Printf("disk page %s: %v", path, err)
	}}), nil
}

// saveDiskSession writes edits on a disk-backed session back to disk losslessly
// via vault.SaveNoteChecked / SaveBytesChecked using its baseline revision.
// Returns *PendingConflictError if the file has an unresolved conflict or
// diverged/disappeared on disk.
func (a *AppState) saveDiskSession(session *sheetSession) error {
	if !a.isDiskSession(session) || a.vault == nil {
		return nil
	}
	if session.diskConflict {
		// Auto-heal stale conflict flags when the file on disk still exists and
		// matches our expected baseline hash (e.g. after a transient watcher blip).
		healed := false
		if session.hasDiskHash {
			if raw, rerr := os.ReadFile(canonicalDiskKey(session.diskPath)); rerr == nil && sha256.Sum256(raw) == session.diskHash {
				session.diskConflict = false
				session.diskMissing = false
				session.observedDiskHash = [32]byte{}
				session.hasObservedDiskHash = false
				healed = true
			}
		}
		if !healed {
			return &PendingConflictError{
				Path:  session.diskPath,
				Page:  session.page,
				Cause: vault.ErrExternalConflict,
			}
		}
	}
	opts := vault.SaveOptions{
		ExpectedHash:    session.diskHash,
		HasExpectedHash: session.hasDiskHash,
		ExpectedModTime: session.diskModTime,
		Force:           false,
	}
	return a.saveDiskSessionWithOptions(session, opts)
}

func (a *AppState) saveDiskSessionWithOptions(session *sheetSession, opts vault.SaveOptions) error {
	if !a.isDiskSession(session) || a.vault == nil {
		return nil
	}
	job, needed := a.buildDiskSaveJob(session, opts)
	if !needed {
		return nil
	}
	var (
		res vault.SaveResult
		err error
	)
	if job.rawBytes != nil {
		res, err = a.vault.mgr.SaveBytesChecked(job.path, job.rawBytes, job.opts)
	} else {
		res, err = a.vault.mgr.SaveNoteChecked(job.path, job.snap, job.sourceMap, job.opts)
	}
	if err != nil {
		return a.handleDiskSaveError(session, err)
	}
	_ = a.vault.index.IndexFile(job.path)
	a.applyDiskSaveSuccess(session, diskSaveOutcome{
		page:     job.page,
		path:     job.path,
		snap:     job.snap,
		snapRoot: job.snapRoot,
		savedRaw: job.rawBytes != nil,
		rawText:  job.rawText,
		res:      res,
	})
	a.bumpVaultState()
	return nil
}

func (a *AppState) handleDiskSaveError(session *sheetSession, err error) error {
	if session == nil || err == nil {
		return err
	}
	now := time.Now()
	var conflictErr *vault.ExternalConflictError
	if errors.As(err, &conflictErr) {
		session.diskConflict = true
		session.diskMissing = false
		session.diskDirty = true
		session.diskSaveErr = nil
		session.observedDiskHash = conflictErr.DiskHash
		session.hasObservedDiskHash = true
		a.persistDiskDraft(session, now, "conflict", false)
		a.markSessionDirty(session)
		a.sessionsRev++
		return &PendingConflictError{Path: session.diskPath, Page: session.page, Cause: conflictErr}
	}
	var delErr *vault.FileDeletedError
	if errors.As(err, &delErr) {
		session.diskMissing = true
		session.diskConflict = true
		session.diskDirty = true
		session.diskSaveErr = nil
		session.observedDiskHash = [32]byte{}
		session.hasObservedDiskHash = false
		a.persistDiskDraft(session, now, "deleted", false)
		a.markSessionDirty(session)
		a.sessionsRev++
		return &PendingConflictError{Path: session.diskPath, Page: session.page, Cause: delErr}
	}
	session.diskDirty = true
	session.diskSaveErr = err
	session.diskSaveFailures++
	session.diskSaveNextRetry = now.Add(diskSaveRetryBackoff(session.diskSaveFailures))
	if session.firstDirtyAt.IsZero() {
		session.firstDirtyAt = now
		session.lastEditAt = now
	}
	// Snapshot the failed content baseline so unchanged frames don't look like a
	// new user edit and clear the retry backoff.
	if session.sourceDirty || session.sourcePendingFlush {
		session.lastEditRaw = session.sourceRaw
	}
	if session.engine != nil {
		session.lastEditRoot = session.engine.Snapshot().Root()
	}
	if a.diskDraftChanged(session) {
		a.persistDiskDraft(session, now, "write_error", false)
	}
	a.markSessionDirty(session)
	a.sessionsRev++
	return err
}

// KeepRecoveredDraft loads the pending crash-recovery draft into the session's
// editor. If the on-disk file was modified externally after the crash (compared
// against draftBaseHash), it enters conflict resolution instead of silently
// overwriting the external edits and keeps the draft safely persisted.
func (a *AppState) KeepRecoveredDraft(session *sheetSession) error {
	if !a.isDiskSession(session) || !session.draftPending {
		return nil
	}
	content := session.draftContent
	baseHash := session.draftBaseHash
	hasBaseHash := session.hasDraftBaseHash
	externalChanged := hasBaseHash && session.hasDiskHash && baseHash != session.diskHash

	currentDiskHash := session.diskHash
	hasCurrentDiskHash := session.hasDiskHash
	if rawDisk, rerr := os.ReadFile(canonicalDiskKey(session.diskPath)); rerr == nil {
		liveHash := sha256.Sum256(rawDisk)
		if hasCurrentDiskHash && liveHash != currentDiskHash {
			externalChanged = true
		}
		if hasBaseHash && liveHash != baseHash {
			externalChanged = true
		}
		currentDiskHash = liveHash
		hasCurrentDiskHash = true
	}

	if externalChanged {
		// Mark conflict BEFORE syncing so autosave will never silently overwrite
		// external edits made after the crash, and keep the draft persisted.
		session.diskConflict = true
		session.diskMissing = false
		if hasCurrentDiskHash {
			session.observedDiskHash = currentDiskHash
			session.hasObservedDiskHash = true
		}
		if hasBaseHash {
			session.diskHash = baseHash
			session.hasDiskHash = true
		}
	}

	if err := a.syncSourceToEngine(session, content); err != nil {
		if externalChanged {
			a.markSessionDirty(session)
			a.sessionsRev++
		}
		return err
	}
	session.clearPendingRecovery()
	if externalChanged {
		a.markSessionDirty(session)
		a.sessionsRev++
	}
	a.bumpVaultState()
	return nil
}

// DiscardRecoveredDraft deletes the crash-recovery draft and keeps the current
// on-disk content.
func (a *AppState) DiscardRecoveredDraft(session *sheetSession) error {
	if !a.isDiskSession(session) {
		return nil
	}
	canon := session.diskCanonicalPath
	if canon == "" {
		canon = canonicalDiskKey(session.diskPath)
	}
	if clearSeq, err := a.clearDiskDraft(canon); err != nil {
		return err
	} else if clearSeq > session.lastDraftSeq {
		session.lastDraftSeq = clearSeq
	}
	session.clearPendingRecovery()
	a.bumpVaultState()
	return nil
}

func (s *sheetSession) clearPendingRecovery() {
	s.draftPending = false
	s.draftContent = ""
	s.draftSavedAt = time.Time{}
	s.draftBaseHash = [32]byte{}
	s.hasDraftBaseHash = false
}

// CheckDiskSession checks an open disk-backed session against disk:
//   - Clean + changed on disk -> seamless reload!
//   - Dirty + changed on disk -> activates non-blocking 32pt conflict bar!
//   - Deleted on disk -> activates subtle Missing badge!
func (a *AppState) CheckDiskSession(session *sheetSession) (vault.ExternalStatus, error) {
	if !a.isDiskSession(session) || a.vault == nil {
		return vault.ExternalClean, nil
	}
	// Apply any completed background autosave results before comparing hashes so
	// our own recent save is never mistaken for an external modification.
	a.drainDiskSaveResults()
	dirty := a.isDiskSessionDirty(session)
	status, err := a.vault.mgr.CheckExternalDirty(session.diskPath, dirty)
	if err != nil {
		return status, err
	}
	switch status {
	case vault.ExternalReloadable:
		if err := a.ReloadDiskSession(session); err != nil {
			return status, err
		}
	case vault.ExternalConflict:
		if raw, rerr := os.ReadFile(canonicalDiskKey(session.diskPath)); rerr == nil {
			liveHash := sha256.Sum256(raw)
			if session.hasDiskHash && liveHash == session.diskHash {
				session.diskMissing = false
				session.diskConflict = false
				return vault.ExternalClean, nil
			}
			session.observedDiskHash = liveHash
			session.hasObservedDiskHash = true
		}
		session.diskConflict = true
		session.diskMissing = false
		a.markSessionDirty(session)
		a.sessionsRev++
	case vault.ExternalDeleted:
		session.diskMissing = true
		if dirty {
			session.diskConflict = true
			a.markSessionDirty(session)
		}
		a.sessionsRev++
	case vault.ExternalClean:
		if session.diskMissing || session.diskConflict {
			session.diskMissing = false
			session.diskConflict = false
			session.observedDiskHash = [32]byte{}
			session.hasObservedDiskHash = false
			a.sessionsRev++
		}
	}
	return status, nil
}

// ReloadDiskSession reloads a disk-backed session from disk, replacing its
// engine snapshot and clearing conflict/missing flags.
func (a *AppState) ReloadDiskSession(session *sheetSession) error {
	if !a.isDiskSession(session) || a.vault == nil {
		return nil
	}
	canon := session.diskCanonicalPath
	if canon == "" {
		canon = canonicalDiskKey(session.diskPath)
	}
	// An automatic reload of the clean on-disk buffer is not a decision
	// to discard a separate crash recovery. Preserve its prompt and file.
	keepRecovery := session.draftPending
	e, err := a.loadDiskEngine(session)
	if err != nil {
		return err
	}
	var clearErr error
	if !keepRecovery {
		seq, err := a.clearDiskDraft(canon)
		clearErr = err
		if err == nil {
			session.clearPendingRecovery()
			session.lastDraftSeq = max(session.lastDraftSeq, seq)
		}
	}
	a.retireSheetEditors(session)
	session.setEngine(e)
	a.markIDEBridgeEngineReplaced(session)
	session.summarized = nil
	if a.openSessions == nil {
		a.openSessions = map[workspace.PageID]*sheetSession{}
	}
	a.openSessions[session.page] = session
	_ = a.vault.index.IndexFile(session.diskPath)
	a.bumpVaultState()
	return clearErr
}

// KeepDiskSession resolves an external conflict by authorizing a forced save
// against the observed disk revision (preserving a conflict backup copy if
// another writer modified the file before rename). If saving fails, conflict
// state is retained and the error is returned.
func (a *AppState) KeepDiskSession(session *sheetSession) error {
	if !a.isDiskSession(session) || a.vault == nil {
		return nil
	}
	opts := vault.SaveOptions{
		Force:                true,
		PreserveConflictCopy: true,
	}
	if session.hasObservedDiskHash {
		opts.ExpectedHash = session.observedDiskHash
		opts.HasExpectedHash = true
	}
	session.diskDirty = true
	if err := a.saveDiskSessionWithOptions(session, opts); err != nil {
		session.diskConflict = true
		a.markSessionDirty(session)
		a.sessionsRev++
		return err
	}
	return nil
}

// handleVaultDeltas processes batched filesystem events from WatchVault on the
// UI thread: updating the index, Rust backend, and any open disk sessions.
func (a *AppState) handleVaultDeltas(deltas []vault.WatchDelta) {
	if a.vault == nil || len(deltas) == 0 {
		return
	}
	var dirRenames []vault.WatchDelta
	for _, d := range deltas {
		if d.IsDir && d.Op == vault.DeltaRename && d.OldPath != "" && d.Path != "" {
			dirRenames = append(dirRenames, d)
		}
	}
	// Apply outer directory moves before correlated descendants. This gives
	// every moved note its original PageKey before any create/write delta can
	// allocate a new one at the destination.
	slices.SortStableFunc(dirRenames, func(x, y vault.WatchDelta) int { return len(x.OldPath) - len(y.OldPath) })
	var moved []vault.PathPair
	remap := func(path string) string {
		for _, pair := range moved {
			path = rebaseFileTreePath(path, pair.Old, pair.New)
		}
		return path
	}
	for _, d := range dirRenames {
		old := remap(d.OldPath)
		if old == d.Path {
			continue
		}
		if info, err := os.Lstat(d.Path); err != nil || !info.IsDir() {
			continue
		}
		if err := a.vault.mgr.MigratePageKeyPrefix(old, d.Path); err != nil {
			a.fail(locales.FileTreeErrFolderOpFailed(), err)
			return
		}
		a.vault.index.RenameDirPrefix(old, d.Path)
		a.rebindDiskPathPrefix(old, d.Path)
		moved = append(moved, vault.PathPair{Old: old, New: d.Path})
	}
	changed := len(moved) > 0
	for _, d := range deltas {
		if d.OldPath != "" {
			d.OldPath = remap(d.OldPath)
		}
		if d.Op == vault.DeltaAttachment {
			changed = true
			continue
		}
		if d.IsDir {
			switch d.Op {
			case vault.DeltaCreate:
				if info, err := os.Lstat(d.Path); err == nil && info.IsDir() {
					a.vault.index.AddDir(d.Path)
					changed = true
				}
			case vault.DeltaRemove:
				if d.Path != "" && remap(d.Path) == d.Path && a.vault.index.ApplyDirRemoval(d.Path) {
					changed = true
				}
			case vault.DeltaRename:
				if info, err := os.Lstat(d.Path); d.OldPath == "" && err == nil && info.IsDir() {
					a.vault.index.AddDir(d.Path)
					changed = true
				}
			case vault.DeltaRescan:
				if d.VaultRoot != "" {
					_ = a.vault.index.IndexVault(d.VaultRoot)
					changed = true
				}
			}
			continue
		}
		if filepath.Base(d.Path) == themes.FileExtension || filepath.Base(d.OldPath) == themes.FileExtension {
			a.invalidateVaultThemes()
			if a.Shell != nil {
				a.showAppearance()
				a.refreshSettingsData()
			}
			continue
		}
		if !isMarkdownPath(d.Path) && !isMarkdownPath(d.OldPath) {
			continue
		}
		switch d.Op {
		case vault.DeltaRemove:
			if remap(d.Path) != d.Path {
				continue
			}
			// On macOS, atomic save (os.Rename(tmp, target)) commonly emits a
			// FileRemove event for the replaced inode. Verify the path is truly
			// absent on disk before removing from the index or flagging conflict.
			if _, statErr := os.Lstat(d.Path); statErr == nil {
				if isMarkdownPath(d.Path) {
					_ = a.vault.index.IndexFile(d.Path)
					if sess := a.diskSessionForPath(d.Path); sess != nil {
						_, _ = a.CheckDiskSession(sess)
						a.notifyIDEBridgeDiskEvent(sess)
					}
					changed = true
				}
				continue
			}
			a.vault.index.RemoveFile(d.Path)
			if sess := a.diskSessionForPath(d.Path); sess != nil {
				sess.diskMissing = true
				if a.isDiskSessionDirty(sess) {
					sess.diskConflict = true
				}
				a.notifyIDEBridgeDiskEvent(sess)
			}
			changed = true
		case vault.DeltaRename:
			if d.OldPath != "" && d.OldPath != d.Path {
				if isMarkdownPath(d.OldPath) && isMarkdownPath(d.Path) {
					if _, err := a.vault.mgr.MigratePageKey(d.OldPath, d.Path); err != nil {
						a.fail(locales.CouldntRunCommand(), err)
						continue
					}
				}
				_ = a.vault.index.RenamePath(d.OldPath, d.Path)
				if sess := a.diskSessionForPath(d.OldPath); sess != nil {
					if isMarkdownPath(d.Path) {
						a.rebindFileTreeNote(sess.diskCanonicalPath, sess.diskPath, d.Path)
					} else {
						sess.diskMissing = true
						a.notifyIDEBridgeDiskEvent(sess)
					}
				}
			} else if isMarkdownPath(d.Path) {
				_ = a.vault.index.IndexFile(d.Path)
				if sess := a.diskSessionForPath(d.Path); sess != nil {
					_, _ = a.CheckDiskSession(sess)
					a.notifyIDEBridgeDiskEvent(sess)
				}
			}
			changed = true
		case vault.DeltaCreate, vault.DeltaWrite:
			if info, err := os.Stat(d.Path); isMarkdownPath(d.Path) && err == nil && info.Mode().IsRegular() {
				_ = a.vault.index.IndexFile(d.Path)
				if sess := a.diskSessionForPath(d.Path); sess != nil {
					_, _ = a.CheckDiskSession(sess)
					a.notifyIDEBridgeDiskEvent(sess)
				}
				changed = true
			}
		case vault.DeltaRescan:
			if d.VaultRoot != "" {
				_ = a.vault.index.IndexVault(d.VaultRoot)
				changed = true
			}
		}
	}
	if changed {
		a.bumpVaultState()
	}
}

// HandleExternalPaths handles CLI args, OnSecondInstance args, or Finder
// drag-and-drop paths: directories mount as Vaults; .md/.markdown files open
// onto the Desk (or into the Loose group when openOnDesk is false).
func (a *AppState) HandleExternalPaths(paths []string, openOnDesk bool) int {
	return a.HandleExternalPathsFrom(paths, "", openOnDesk)
}

// HandleExternalPathsFrom resolves relative paths against cwd (when non-empty),
// preserves filenames verbatim, and deduplicates recent identical deliveries so
// macOS associated file opens via OnSecondInstance + OnOpenFile open each file
// once in stable order.
func (a *AppState) HandleExternalPathsFrom(paths []string, cwd string, openOnDesk bool) int {
	now := time.Now()
	handled := 0
	for _, raw := range paths {
		p := strings.TrimSpace(raw)
		if p == "" {
			continue
		}
		candidate := p
		if !filepath.IsAbs(candidate) && cwd != "" {
			candidate = filepath.Join(cwd, candidate)
		}
		info, err := os.Stat(candidate)
		if err != nil {
			// Skip CLI flags like --version or -psn_* that are not actual files.
			continue
		}
		norm, absErr := filepath.Abs(candidate)
		if absErr != nil {
			norm = filepath.Clean(candidate)
		} else {
			norm = filepath.Clean(norm)
		}
		dedupKey := canonicalDiskKey(norm)
		if !a.markExternalPathOpened(dedupKey, now) {
			continue
		}
		if info.IsDir() {
			if _, err := a.MountVault(norm); err == nil {
				handled++
			}
			continue
		}
		if !isMarkdownPath(norm) {
			continue
		}
		if openOnDesk {
			if _, err := a.OpenDiskFile(norm, handled > 0); err == nil {
				handled++
			}
		} else {
			vb, err := a.ensureVault()
			if err != nil {
				continue
			}
			if _, inVault := vb.mgr.VaultForPath(norm); !inVault {
				if _, _, err := vb.mgr.OpenLooseFile(norm); err == nil {
					_ = vb.index.IndexFile(norm)
					a.bumpVaultState()
					handled++
				}
			}
		}
	}
	return handled
}

func (a *AppState) markExternalPathOpened(key string, now time.Time) bool {
	if a == nil || key == "" {
		return true
	}
	a.recentOpenMu.Lock()
	defer a.recentOpenMu.Unlock()
	if a.recentOpens == nil {
		a.recentOpens = map[string]time.Time{}
	}
	for k, ts := range a.recentOpens {
		if now.Sub(ts) > externalOpenDedupWindow {
			delete(a.recentOpens, k)
		}
	}
	if prev, ok := a.recentOpens[key]; ok && now.Sub(prev) <= externalOpenDedupWindow {
		return false
	}
	a.recentOpens[key] = now
	return true
}

// openFileDialog opens a native picker for .md/.markdown files (⌘O).
func (a *AppState) openFileDialog() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.mainWindow,
			Title:    locales.OpenMarkdownFileTitle(),
			Multiple: true,
			Filters: []mygo.FileFilter{
				{Name: locales.Markdown(), Extensions: []string{"md", "markdown"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.onUI(func() {
			a.HandleExternalPaths(paths, true)
		})
	}()
}

// openVaultDialog opens a native folder picker to mount a Vault (⌘⇧O).
func (a *AppState) openVaultDialog() {
	a.openVaultDialogFor(a.mainWindow)
}

func (a *AppState) openFileTreeVaultDialog() {
	a.openVaultDialogFor(a.fileTree.win)
}

func (a *AppState) openVaultDialogFor(parent *mygo.Window) {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            parent,
			Title:             locales.OpenVaultFolderTitle(),
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 {
			return
		}
		a.onUI(func() {
			a.HandleExternalPaths(paths, false)
		})
	}()
}

// RevealPathInFinder reveals an arbitrary file or folder path in the OS file
// manager (or invokes showInFolderHook in tests).
func (a *AppState) RevealPathInFinder(absPath string) {
	if a == nil || absPath == "" {
		return
	}
	if a.showInFolderHook != nil {
		a.showInFolderHook(absPath)
		return
	}
	mygo.Shell.ShowItemInFolder(absPath)
}

// showMainWindowWithoutFocus brings the main window visible without stealing
// keyboard focus from the floating File Tree window.
func (a *AppState) showMainWindowWithoutFocus() {
	if a == nil {
		return
	}
	if a.showMainHook != nil || a.running || a.mainWindow != nil {
		a.showMainWithFocus(false)
	}
}

// revealMainWindow ensures the main window is visible, focusing it only when
// makeKey is true.
func (a *AppState) revealMainWindow(makeKey bool) {
	if makeKey {
		a.ensureMainWindowVisible()
		return
	}
	a.showMainWindowWithoutFocus()
}

// revealActiveInFinder reveals the current disk-backed sheet (or vault) in Finder.
func (a *AppState) revealActiveInFinder() {
	if path, ok := a.activeDiskPath(); ok {
		a.RevealPathInFinder(path)
	}
}

func (a *AppState) activeDiskPath() (string, bool) {
	if a.Shell != nil && a.Shell.OnDesk() {
		if session, _, ok := a.activeSession(); ok && a.isDiskSession(session) {
			return session.diskPath, true
		}
	}
	if a.Shell != nil {
		if id, ok := a.Shell.InfoSubject(); ok {
			if path, ok := a.diskPathForSheetID(id); ok {
				return path, true
			}
		}
	}
	return "", false
}

// unmountActiveVault unmounts the currently viewed/active vault (or the most
// recently mounted vault if none is scoped).
func (a *AppState) unmountActiveVault() {
	if a.vault == nil {
		return
	}
	if path, ok := a.activeDiskPath(); ok {
		if v, ok := a.vault.mgr.VaultForPath(path); ok {
			_ = a.UnmountVault(v.Root)
			return
		}
	}
	vaults := a.vault.mgr.Vaults()
	if len(vaults) > 0 {
		_ = a.UnmountVault(vaults[len(vaults)-1].Root)
	}
}

// discoverTemplates returns templates across all mounted vaults' _templates/,
// cached by vaultRevision so idle frames and syncMenu never walk the filesystem.
func (a *AppState) discoverTemplates() []shell.TemplateItem {
	if a.vault == nil {
		return nil
	}
	rev := a.vaultRev()
	if a.templatesHasCache && a.templatesCachedRev == rev {
		return a.templatesCached
	}
	var out []shell.TemplateItem
	for _, v := range a.vault.mgr.Vaults() {
		entries, err := templates.Discover(v.Root)
		if err != nil {
			continue
		}
		for _, e := range entries {
			out = append(out, shell.TemplateItem{
				VaultRoot: v.Root,
				VaultName: v.Name,
				Filename:  e.Filename,
				Title:     e.Title,
			})
		}
	}
	a.templatesCached = out
	a.templatesCachedRev = rev
	a.templatesHasCache = true
	return out
}

// createFromTemplate expands a vault template and creates a new Markdown note.
func (a *AppState) createFromTemplate(item shell.TemplateItem) (*sheetSession, error) {
	dir := filepath.Join(item.VaultRoot, templates.DefaultDir)
	raw, err := templates.Load(dir, item.Filename)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	baseTitle := fmt.Sprintf("%s %s", item.Title, now.Format("2006-01-02"))
	expanded := templates.Expand(raw, templates.Vars{
		Title: baseTitle,
		Now:   now,
	})
	// Pick a unique filename in the vault root.
	safe := strings.NewReplacer("/", "-", ":", "-").Replace(baseTitle)
	target := filepath.Join(item.VaultRoot, safe+".md")
	for n := 2; ; n++ {
		if _, err := os.Stat(target); os.IsNotExist(err) {
			break
		}
		target = filepath.Join(item.VaultRoot, safe+" "+fmt.Sprint(n)+".md")
	}
	if err := os.WriteFile(target, []byte(expanded.Text), 0o644); err != nil {
		return nil, err
	}
	return a.OpenDiskFile(target, false)
}

// refreshSourceFromEngine refreshes session.sourceRaw from the current engine
// snapshot whenever the engine changed since sourceRaw was last built and the
// source buffer has no unapplied dirty draft (P1-5).
func (a *AppState) refreshSourceFromEngine(session *sheetSession) {
	if session == nil || session.sourceDirty {
		return
	}
	if session.engine == nil {
		e, err := a.openEngine(session)
		if err != nil {
			return
		}
		session.setEngine(e)
		a.trackOpenSession(session)
	}
	curRoot := session.engine.Snapshot().Root()
	if session.sourceSyncRoot != curRoot {
		session.sourceRaw = a.serializeSessionRaw(session)
		session.sourceSyncRoot = curRoot
		session.sourcePendingFlush = false
		session.sourceParseErr = nil
	}
}

// syncSourceToEngine parses raw Markdown edited in Source view (⌘E) back into
// the session's engine snapshot and marks the session dirty for lossless save.
// If parsing fails, the raw source draft is preserved (never silently dropped)
// and the error is surfaced via Notices.
func (a *AppState) syncSourceToEngine(session *sheetSession, raw string) error {
	if session == nil {
		return nil
	}
	if session.engine == nil {
		e, err := a.openEngine(session)
		if err != nil {
			return err
		}
		session.setEngine(e)
		a.trackOpenSession(session)
	}
	if raw == session.sourceRaw && !session.sourceDirty && session.sourceParseErr == nil && session.sourceSyncRoot == session.engine.Snapshot().Root() {
		return nil
	}
	session.sourceRaw = raw
	parsed, err := markdown.ParseDocument([]byte(raw))
	if err != nil {
		session.sourceParseErr = err
		session.sourceDirty = true
		session.sourcePendingFlush = true
		if a.isDiskSession(session) {
			session.diskDirty = true
			if a.vault != nil {
				a.vault.mgr.SetDirty(session.diskPath, true)
			}
			a.scheduleDiskAutosave()
		}
		a.markSessionDirty(session)
		if a.Notices != nil {
			a.Notices.Post(Notice{
				ID:          sourceParseNoticeID,
				Kind:        NoticeWarning,
				Title:       locales.MarkdownSource(),
				Description: describeNotice(err),
			})
		}
		return err
	}
	session.sourceParseErr = nil
	if a.Notices != nil {
		a.Notices.Dismiss(sourceParseNoticeID)
	}
	session.sourceMap = parsed.SourceMap
	a.retireSheetEditors(session)
	session.setEngine(engine.New(parsed.Snapshot, a.Product.Program, engine.Options{Fault: func(err error) {
		log.Printf("source sync: %v", err)
	}}))
	a.markIDEBridgeEngineReplaced(session)
	session.summarized = nil
	session.sourceSyncRoot = parsed.Snapshot.Root()
	session.sourceDirty = false
	session.sourcePendingFlush = a.isDiskSession(session)
	if a.isDiskSession(session) {
		session.diskDirty = true
		if !session.diskConflict {
			resetDiskSaveBackoff(session)
		}
		if a.vault != nil {
			a.vault.mgr.SetDirty(session.diskPath, true)
		}
		a.scheduleDiskAutosave()
	}
	a.markSessionDirty(session)
	return nil
}

// A source reparse or external reload replaces the engine. Capture each
// view's own place before releasing its editor; never leave a sheet action
// bound to the engine that was just retired.
func (a *AppState) retireSheetEditors(s *sheetSession) {
	a.captureSessionViews(s)
	if lp := a.linkPopover; lp != nil && lp.session == s {
		a.closeLinkPopover()
	}
	if st := a.imageInspector; st != nil && st.session == s {
		a.closeImageInspector()
	}
	for col := range s.columns {
		if a.seeking && col == a.sought {
			a.seeking = false
		}
		s.closeColumn(col)
	}
}

// serializeSessionRaw produces the current raw Markdown source for a session.
func (a *AppState) serializeSessionRaw(session *sheetSession) string {
	if session == nil {
		return ""
	}
	if session.engine == nil {
		e, err := a.openEngine(session)
		if err != nil {
			return ""
		}
		session.setEngine(e)
		a.trackOpenSession(session)
	}
	snap := session.engine.Snapshot()
	data, err := markdown.SerializeRoundTrip(snap, session.sourceMap, markdown.Options{})
	if err != nil {
		return ""
	}
	return string(data)
}
