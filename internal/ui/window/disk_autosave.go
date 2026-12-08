package window

import (
	"errors"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/locales"
)

const diskAutosaveDelay = 350 * time.Millisecond

type diskSaveJob struct {
	page      workspace.PageID
	path      string
	snap      *doc.Snapshot
	snapRoot  *doc.Node
	sourceMap *markdown.SourceMap
	rawBytes  []byte
	rawText   string
	opts      vault.SaveOptions
}

type diskSaveOutcome struct {
	page     workspace.PageID
	path     string
	snap     *doc.Snapshot
	snapRoot *doc.Node
	savedRaw bool
	rawText  string
	res      vault.SaveResult
	err      error
}

// isDiskSessionDirty reports whether a disk-backed session has unsaved local
// edits in either its rich document engine or raw source buffer.
func (a *AppState) isDiskSessionDirty(session *sheetSession) bool {
	if !a.isDiskSession(session) {
		return false
	}
	if session.diskDirty || session.sourceDirty || session.sourcePendingFlush {
		return true
	}
	if session.engine != nil && session.handed != nil && session.engine.Snapshot().Root() != session.handed.Root() {
		return true
	}
	return false
}

// scheduleDiskAutosave arms or resets the debounce timer so edits flush off the
// UI render frame after diskAutosaveDelay without blocking typing frames.
func (a *AppState) scheduleDiskAutosave() {
	if a == nil || a.closing.Load() {
		return
	}
	a.diskSaveMu.Lock()
	defer a.diskSaveMu.Unlock()
	if a.diskSaveTimer != nil {
		a.diskSaveTimer.Reset(diskAutosaveDelay)
		return
	}
	a.diskSaveTimer = time.AfterFunc(diskAutosaveDelay, func() {
		if a.closing.Load() {
			return
		}
		a.diskSaveDue.Store(true)
		a.wakeNonBlocking()
	})
}

func (a *AppState) cancelDiskAutosaveTimer() {
	if a == nil {
		return
	}
	a.diskSaveMu.Lock()
	if a.diskSaveTimer != nil {
		a.diskSaveTimer.Stop()
		a.diskSaveTimer = nil
	}
	a.diskSaveMu.Unlock()
	a.diskSaveDue.Store(false)
}

func (a *AppState) waitDiskAutosaves() {
	if a == nil {
		return
	}
	a.cancelDiskAutosaveTimer()
	a.diskSaveWg.Wait()
	a.drainDiskSaveResults()
}

func (a *AppState) buildDiskSaveJob(session *sheetSession, opts vault.SaveOptions) (diskSaveJob, bool) {
	if !a.isDiskSession(session) || session.diskPath == "" {
		return diskSaveJob{}, false
	}
	if session.sourceDirty || (session.sourcePendingFlush && (session.engine == nil || session.engine.Snapshot().Root() == session.sourceSyncRoot)) {
		raw := session.sourceRaw
		return diskSaveJob{
			page:     session.page,
			path:     session.diskPath,
			rawBytes: []byte(raw),
			rawText:  raw,
			opts:     opts,
		}, true
	}
	if session.engine == nil {
		return diskSaveJob{}, false
	}
	snap := session.engine.Snapshot()
	if !opts.Force && !session.diskDirty && session.handed != nil && snap.Root() == session.handed.Root() {
		session.handed = snap
		return diskSaveJob{}, false
	}
	return diskSaveJob{
		page:      session.page,
		path:      session.diskPath,
		snap:      snap,
		snapRoot:  snap.Root(),
		sourceMap: session.sourceMap,
		opts:      opts,
	}, true
}

// startPendingDiskAutosaves snapshots dirty non-conflicted disk sessions and
// executes their checked writes on a background goroutine off the UI frame.
func (a *AppState) startPendingDiskAutosaves() {
	if a == nil || a.vault == nil || a.closing.Load() {
		return
	}
	if !a.diskSaveDue.CompareAndSwap(true, false) {
		return
	}
	if !a.diskSaveInFlight.CompareAndSwap(false, true) {
		// Re-arm flag so the next frame retries once the current worker finishes.
		a.diskSaveDue.Store(true)
		return
	}

	seen := map[workspace.PageID]bool{}
	var jobs []diskSaveJob
	collect := func(m map[workspace.PageID]*sheetSession) {
		for id, sess := range m {
			if seen[id] || !a.isDiskSession(sess) || sess.diskConflict {
				continue
			}
			seen[id] = true
			if !a.isDiskSessionDirty(sess) {
				continue
			}
			opts := vault.SaveOptions{
				ExpectedHash:    sess.diskHash,
				HasExpectedHash: sess.hasDiskHash,
				ExpectedModTime: sess.diskModTime,
			}
			if job, ok := a.buildDiskSaveJob(sess, opts); ok {
				jobs = append(jobs, job)
			}
		}
	}
	collect(a.openSessions)
	collect(a.dirtySessions)

	if len(jobs) == 0 {
		a.diskSaveInFlight.Store(false)
		return
	}

	vb := a.vault
	a.diskSaveWg.Add(1)
	go func() {
		defer a.diskSaveWg.Done()
		defer a.diskSaveInFlight.Store(false)
		outcomes := make([]diskSaveOutcome, 0, len(jobs))
		for _, job := range jobs {
			if a.closing.Load() {
				break
			}
			var (
				res vault.SaveResult
				err error
			)
			if job.rawBytes != nil {
				res, err = vb.mgr.SaveBytesChecked(job.path, job.rawBytes, job.opts)
			} else {
				res, err = vb.mgr.SaveNoteChecked(job.path, job.snap, job.sourceMap, job.opts)
			}
			if err == nil {
				_ = vb.index.IndexFile(job.path)
			}
			outcomes = append(outcomes, diskSaveOutcome{
				page:     job.page,
				path:     job.path,
				snap:     job.snap,
				snapRoot: job.snapRoot,
				savedRaw: job.rawBytes != nil,
				rawText:  job.rawText,
				res:      res,
				err:      err,
			})
		}
		if len(outcomes) > 0 {
			a.diskSaveMu.Lock()
			a.diskSaveResults = append(a.diskSaveResults, outcomes...)
			a.diskSaveMu.Unlock()
			a.wakeNonBlocking()
		}
	}()
}

// drainDiskSaveResults applies completed background disk saves on the UI thread.
func (a *AppState) drainDiskSaveResults() {
	if a == nil {
		return
	}
	a.diskSaveMu.Lock()
	if len(a.diskSaveResults) == 0 {
		a.diskSaveMu.Unlock()
		return
	}
	results := a.diskSaveResults
	a.diskSaveResults = nil
	a.diskSaveMu.Unlock()

	bumped := false
	for _, out := range results {
		sess := a.sessions[out.page]
		if sess == nil || !a.isDiskSession(sess) || sess.diskPath != out.path {
			continue
		}
		if out.err != nil {
			wrapped := a.handleDiskSaveError(sess, out.err)
			var pce *PendingConflictError
			if !errors.As(wrapped, &pce) {
				a.fail(locales.CouldntSaveFile(), wrapped)
			}
			continue
		}
		a.applyDiskSaveSuccess(sess, out)
		bumped = true
	}
	if bumped {
		a.bumpVaultState()
	}
}

func (a *AppState) applyDiskSaveSuccess(session *sheetSession, out diskSaveOutcome) {
	session.diskHash = out.res.Hash
	session.hasDiskHash = true
	session.diskModTime = out.res.Mtime
	session.observedDiskHash = [32]byte{}
	session.hasObservedDiskHash = false
	session.diskConflict = false
	session.diskMissing = false

	stillDirty := false
	if out.savedRaw {
		if session.sourceRaw == out.rawText {
			session.sourcePendingFlush = false
			if session.sourceParseErr == nil {
				session.sourceDirty = false
			}
			if session.engine != nil && session.sourceSyncRoot != nil && session.engine.Snapshot().Root() == session.sourceSyncRoot {
				session.handed = session.engine.Snapshot()
			}
		} else {
			stillDirty = true
		}
	} else {
		session.handed = out.snap
		if session.engine != nil && session.engine.Snapshot().Root() != out.snapRoot {
			stillDirty = true
		}
		if session.sourceDirty || session.sourcePendingFlush {
			stillDirty = true
		}
	}

	session.diskDirty = stillDirty
	if a.vault != nil {
		a.vault.mgr.SetDirty(session.diskPath, stillDirty)
	}
	if !stillDirty {
		delete(a.dirtySessions, session.page)
	} else {
		a.markSessionDirty(session)
		a.scheduleDiskAutosave()
	}
}
