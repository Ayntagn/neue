package window

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/locales"
)

// 3-tier priority disk persistence schedule (Opus 5.5 §6).
const (
	// Tier P0 (active focused sheet & pinned sheets): 300ms idle debounce with
	// a hard 2s max-wait ceiling from firstDirtyAt so continuous typing or
	// scrolling never starves persistence.
	diskP0IdleDelay   = 300 * time.Millisecond
	diskAutosaveDelay = diskP0IdleDelay
	diskP0MaxWait     = 2 * time.Second
	// Tier P1 (other open dirty background sheets): flush after 5s (or earlier
	// on tab switch / explicit save).
	diskP1Delay = 5 * time.Second
	// Crash-safe recovery draft interval while a disk session is dirty.
	diskDraftInterval = 1 * time.Second
)

type diskSavePriority uint8

const (
	diskPriorityP0Active diskSavePriority = iota
	diskPriorityP0Pinned
	diskPriorityP1Normal
	diskPriorityP2Low
)

type diskSaveJob struct {
	page         workspace.PageID
	path         string
	priority     diskSavePriority
	firstDirtyAt time.Time
	snap         *doc.Snapshot
	snapRoot     *doc.Node
	sourceMap    *markdown.SourceMap
	rawBytes     []byte
	rawText      string
	opts         vault.SaveOptions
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

type diskDraftOutcome struct {
	page    workspace.PageID
	path    string
	seq     uint64
	written bool
	at      time.Time
	root    *doc.Node
	raw     string
	err     error
}

func diskSaveRetryBackoff(failures int) time.Duration {
	switch {
	case failures <= 1:
		return 2 * time.Second
	case failures == 2:
		return 5 * time.Second
	case failures == 3:
		return 15 * time.Second
	default:
		return 30 * time.Second
	}
}

func resetDiskSaveBackoff(session *sheetSession) {
	if session == nil {
		return
	}
	session.diskSaveFailures = 0
	session.diskSaveNextRetry = time.Time{}
	session.diskSaveErrorNotified = false
}

func (a *AppState) nextDraftSeq(canon string) uint64 {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	if a.draftSeq == nil {
		a.draftSeq = map[string]uint64{}
	}
	a.draftSeq[canon]++
	return a.draftSeq[canon]
}

func (a *AppState) draftMutexFor(canon string) *sync.Mutex {
	a.draftMu.Lock()
	defer a.draftMu.Unlock()
	if a.draftPathMu == nil {
		a.draftPathMu = map[string]*sync.Mutex{}
	}
	pmu := a.draftPathMu[canon]
	if pmu == nil {
		pmu = &sync.Mutex{}
		a.draftPathMu[canon] = pmu
	}
	return pmu
}

func (a *AppState) isDraftSeqCurrent(canon string, seq uint64) bool {
	a.draftMu.Lock()
	latest := a.draftSeq[canon]
	a.draftMu.Unlock()
	return seq >= latest
}

func (a *AppState) writeDraftGuarded(ds *vault.DraftStore, canon string, seq uint64, payload []byte, baseHash, reason string) (bool, error) {
	a.draftMu.Lock()
	hook := a.draftBeforeIO
	a.draftMu.Unlock()
	if hook != nil {
		hook(canon, seq)
	}
	pmu := a.draftMutexFor(canon)
	pmu.Lock()
	defer pmu.Unlock()
	if !a.isDraftSeqCurrent(canon, seq) {
		return false, nil
	}
	if err := ds.WriteDraft(canon, payload, baseHash, reason); err != nil {
		return false, err
	}
	return true, nil
}

func (a *AppState) clearDiskDraft(canon string, hashes ...[32]byte) (uint64, error) {
	if a == nil || canon == "" {
		return 0, nil
	}
	seq := a.nextDraftSeq(canon)
	if a.vault == nil || a.vault.mgr == nil || a.vault.mgr.DraftStore() == nil {
		return seq, nil
	}
	ds := a.vault.mgr.DraftStore()
	pmu := a.draftMutexFor(canon)
	pmu.Lock()
	defer pmu.Unlock()
	if !a.isDraftSeqCurrent(canon, seq) {
		return seq, nil
	}
	if len(hashes) != 0 {
		return seq, ds.ClearSavedDraft(canon, hashes...)
	}
	return seq, ds.ClearDraft(canon)
}

func (a *AppState) diskDraftChanged(session *sheetSession) bool {
	if !a.isDiskSession(session) {
		return false
	}
	if session.sourceDirty || session.sourcePendingFlush {
		return session.sourceRaw != session.lastDraftRaw
	}
	if session.engine == nil {
		return false
	}
	curRoot := session.engine.Snapshot().Root()
	return curRoot != nil && curRoot != session.lastDraftRoot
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

// isDiskSheetPinned reports whether session backs a pinned disk note (or sits
// inside a pinned folder/vault), elevating its save priority to Tier P0.
func (a *AppState) isDiskSheetPinned(session *sheetSession) bool {
	if !a.isDiskSession(session) || a.vault == nil || a.vault.mgr == nil || session.diskPath == "" {
		return false
	}
	return a.vault.mgr.IsNotePinned(session.diskPath)
}

func (a *AppState) activePageID() (workspace.PageID, bool) {
	if a == nil || a.Workspace == nil {
		return 0, false
	}
	if fp := a.focusedFloat; fp != nil {
		return fp.tab.SheetID, true
	}
	return a.Workspace.Active()
}

func (a *AppState) diskSessionPriority(session *sheetSession) diskSavePriority {
	if active, ok := a.activePageID(); ok && session != nil && session.page == active {
		return diskPriorityP0Active
	}
	if a.isDiskSheetPinned(session) {
		return diskPriorityP0Pinned
	}
	return diskPriorityP1Normal
}

// diskSessionDueAt returns the wall-clock deadline by which session should be
// flushed to disk according to its priority tier.
func (a *AppState) diskSessionDueAt(session *sheetSession, prio diskSavePriority, now time.Time) time.Time {
	first := session.firstDirtyAt
	if first.IsZero() {
		first = now
	}
	last := session.lastEditAt
	if last.IsZero() {
		last = first
	}
	var due time.Time
	switch prio {
	case diskPriorityP0Active, diskPriorityP0Pinned:
		idleDue := last.Add(diskP0IdleDelay)
		maxDue := first.Add(diskP0MaxWait)
		if maxDue.Before(idleDue) {
			due = maxDue
		} else {
			due = idleDue
		}
	default:
		due = first.Add(diskP1Delay)
	}
	if !session.diskSaveNextRetry.IsZero() && session.diskSaveNextRetry.After(due) {
		return session.diskSaveNextRetry
	}
	return due
}

// recordDiskSessionActivity updates per-session dirty timestamps ONLY when the
// session's actual content changed (preventing unchanged View() frames from
// starving the debounce timer), and periodically writes a crash-safe recovery
// draft into dataDir/drafts/.
func (a *AppState) recordDiskSessionActivity(session *sheetSession, now time.Time) (editChanged bool) {
	if !a.isDiskSession(session) {
		return false
	}
	var curRoot *doc.Node
	if session.engine != nil {
		curRoot = session.engine.Snapshot().Root()
	}
	contentChanged := false
	if session.firstDirtyAt.IsZero() {
		session.firstDirtyAt = now
		session.lastEditAt = now
		editChanged = true
	}
	if session.sourceDirty || session.sourcePendingFlush {
		if session.sourceRaw != session.lastEditRaw {
			session.lastEditRaw = session.sourceRaw
			session.lastEditRoot = curRoot
			session.lastEditAt = now
			editChanged = true
			contentChanged = true
		}
	} else if curRoot != nil && curRoot != session.lastEditRoot {
		session.lastEditRoot = curRoot
		session.lastEditAt = now
		editChanged = true
		contentChanged = true
	}
	if contentChanged && session.diskSaveFailures > 0 {
		resetDiskSaveBackoff(session)
	}

	// Periodically persist a crash-safe recovery draft inside dataDir/drafts/
	// while edits are unsaved (never inside the user's vault).
	a.maybeWriteDiskDraft(session, now, "autosave")
	return editChanged
}

func (a *AppState) maybeWriteDiskDraft(session *sheetSession, now time.Time, reason string) {
	if a == nil || a.vault == nil || a.vault.mgr == nil || !a.isDiskSession(session) {
		return
	}
	ds := a.vault.mgr.DraftStore()
	if ds == nil {
		return
	}
	var curRoot *doc.Node
	if session.engine != nil {
		curRoot = session.engine.Snapshot().Root()
	}
	rawMode := session.sourceDirty || session.sourcePendingFlush
	if !a.diskDraftChanged(session) {
		return
	}
	if session.draftInFlight {
		if rawMode && session.sourceRaw == session.draftInFlightRaw {
			return
		}
		if !rawMode && curRoot != nil && curRoot == session.draftInFlightRoot {
			return
		}
		if !session.draftInFlightAt.IsZero() && now.Sub(session.draftInFlightAt) < diskDraftInterval {
			return
		}
	}
	if !session.lastDraftAt.IsZero() && now.Sub(session.lastDraftAt) < diskDraftInterval {
		return
	}
	a.persistDiskDraft(session, now, reason, true)
}

func (a *AppState) persistDiskDraft(session *sheetSession, now time.Time, reason string, async bool) {
	if a == nil || a.vault == nil || a.vault.mgr == nil || !a.isDiskSession(session) || session.diskPath == "" || session.draftPending {
		return
	}
	ds := a.vault.mgr.DraftStore()
	if ds == nil {
		return
	}
	var raw string
	var curRoot *doc.Node
	if session.engine != nil {
		curRoot = session.engine.Snapshot().Root()
	}
	if session.sourceDirty || session.sourcePendingFlush {
		raw = session.sourceRaw
	} else if session.engine != nil {
		raw = a.serializeSessionRaw(session)
	} else {
		return
	}

	canon := session.diskCanonicalPath
	if canon == "" {
		canon = canonicalDiskKey(session.diskPath)
	}
	baseHash := ""
	if session.hasDiskHash {
		baseHash = hex.EncodeToString(session.diskHash[:])
	}
	payload := []byte(raw)
	seq := a.nextDraftSeq(canon)
	if !async {
		written, err := a.writeDraftGuarded(ds, canon, seq, payload, baseHash, reason)
		if err == nil && written && seq >= session.lastDraftSeq {
			session.lastDraftSeq = seq
			session.lastDraftAt = now
			session.lastDraftRoot = curRoot
			session.lastDraftRaw = raw
		}
		if session.draftInFlight && seq >= session.draftInFlightSeq {
			session.draftInFlight = false
		}
		return
	}
	session.draftInFlight = true
	session.draftInFlightSeq = seq
	session.draftInFlightAt = now
	session.draftInFlightRoot = curRoot
	session.draftInFlightRaw = raw

	pageID := session.page
	diskPath := session.diskPath
	a.diskSaveWg.Add(1)
	go func() {
		defer a.diskSaveWg.Done()
		written, err := a.writeDraftGuarded(ds, canon, seq, payload, baseHash, reason)
		a.draftMu.Lock()
		a.draftResults = append(a.draftResults, diskDraftOutcome{
			page:    pageID,
			path:    diskPath,
			seq:     seq,
			written: written,
			at:      now,
			root:    curRoot,
			raw:     raw,
			err:     err,
		})
		a.draftMu.Unlock()
		a.wakeNonBlocking()
	}()
}

// scheduleDiskAutosave arms the autosave timer for the earliest due dirty disk
// session without resetting an already-earlier deadline.
func (a *AppState) scheduleDiskAutosave() {
	if a == nil || a.closing.Load() {
		return
	}
	a.recomputeDiskAutosaveSchedule(time.Now(), false)
}

// recomputeDiskAutosaveSchedule inspects dirty non-conflicted disk sessions and
// ensures the autosave timer is armed for the earliest due deadline (or sets
// diskSaveDue immediately if any session is already due). When editOccurred is
// false, an already-armed timer is NEVER pushed further into the future.
func (a *AppState) recomputeDiskAutosaveSchedule(now time.Time, editOccurred bool) {
	if a == nil || a.closing.Load() {
		return
	}
	var earliest time.Time
	seen := map[workspace.PageID]bool{}
	inspect := func(m map[workspace.PageID]*sheetSession) {
		for id, sess := range m {
			if seen[id] || !a.isDiskSession(sess) || sess.diskConflict {
				continue
			}
			seen[id] = true
			if !a.isDiskSessionDirty(sess) {
				continue
			}
			due := a.diskSessionDueAt(sess, a.diskSessionPriority(sess), now)
			if earliest.IsZero() || due.Before(earliest) {
				earliest = due
			}
		}
	}
	inspect(a.openSessions)
	inspect(a.dirtySessions)
	if earliest.IsZero() {
		return
	}
	if !earliest.After(now) {
		a.diskSaveDue.Store(true)
		a.diskSaveMu.Lock()
		a.diskSaveDeadline = time.Time{}
		a.diskSaveMu.Unlock()
		return
	}
	a.scheduleDiskAutosaveAt(earliest, now, editOccurred)
}

func (a *AppState) scheduleDiskAutosaveAt(due, now time.Time, allowDefer bool) {
	if a == nil || a.closing.Load() {
		return
	}
	delay := due.Sub(now)
	if delay <= 0 {
		a.diskSaveDue.Store(true)
		a.wakeNonBlocking()
		return
	}
	a.diskSaveMu.Lock()
	defer a.diskSaveMu.Unlock()
	if a.diskSaveTimer != nil && !a.diskSaveDeadline.IsZero() {
		if !allowDefer && !due.Before(a.diskSaveDeadline) {
			// Never push an already-armed timer forward on unchanged View() frames!
			return
		}
		if due.Equal(a.diskSaveDeadline) {
			return
		}
		a.diskSaveTimer.Reset(delay)
		a.diskSaveDeadline = due
		return
	}
	a.diskSaveDeadline = due
	a.diskSaveTimer = time.AfterFunc(delay, func() {
		if a.closing.Load() {
			return
		}
		a.diskSaveMu.Lock()
		a.diskSaveDeadline = time.Time{}
		a.diskSaveMu.Unlock()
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
	a.diskSaveDeadline = time.Time{}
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
	prio := a.diskSessionPriority(session)
	if session.sourceDirty || (session.sourcePendingFlush && (session.engine == nil || session.engine.Snapshot().Root() == session.sourceSyncRoot)) {
		raw := session.sourceRaw
		return diskSaveJob{
			page:         session.page,
			path:         session.diskPath,
			priority:     prio,
			firstDirtyAt: session.firstDirtyAt,
			rawBytes:     []byte(raw),
			rawText:      raw,
			opts:         opts,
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
		page:         session.page,
		path:         session.diskPath,
		priority:     prio,
		firstDirtyAt: session.firstDirtyAt,
		snap:         snap,
		snapRoot:     snap.Root(),
		sourceMap:    session.sourceMap,
		opts:         opts,
	}, true
}

// collectDueDiskSaveJobs gathers dirty non-conflicted disk sessions due by now
// (or all dirty sessions when forceAll is true), sorted strictly by priority
// (P0 active > P0 pinned > P1 background) then oldest firstDirtyAt, and returns
// the earliest remaining future deadline if any lower-priority sessions are
// still waiting.
func (a *AppState) collectDueDiskSaveJobs(now time.Time, forceAll bool) ([]diskSaveJob, time.Time) {
	seen := map[workspace.PageID]bool{}
	var jobs []diskSaveJob
	var nextDue time.Time
	collect := func(m map[workspace.PageID]*sheetSession) {
		for id, sess := range m {
			if seen[id] || !a.isDiskSession(sess) || sess.diskConflict {
				continue
			}
			seen[id] = true
			if !a.isDiskSessionDirty(sess) {
				continue
			}
			if !sess.diskSaveNextRetry.IsZero() && now.Before(sess.diskSaveNextRetry) {
				if nextDue.IsZero() || sess.diskSaveNextRetry.Before(nextDue) {
					nextDue = sess.diskSaveNextRetry
				}
				continue
			}
			prio := a.diskSessionPriority(sess)
			due := a.diskSessionDueAt(sess, prio, now)
			if !forceAll && due.After(now) {
				if nextDue.IsZero() || due.Before(nextDue) {
					nextDue = due
				}
				continue
			}
			opts := vault.SaveOptions{
				ExpectedHash:    sess.diskHash,
				HasExpectedHash: sess.hasDiskHash,
				ExpectedModTime: sess.diskModTime,
			}
			if job, ok := a.buildDiskSaveJob(sess, opts); ok {
				job.priority = prio
				jobs = append(jobs, job)
			}
		}
	}
	collect(a.openSessions)
	collect(a.dirtySessions)

	slices.SortStableFunc(jobs, func(x, y diskSaveJob) int {
		if c := cmp.Compare(x.priority, y.priority); c != 0 {
			return c
		}
		if !x.firstDirtyAt.Equal(y.firstDirtyAt) {
			if x.firstDirtyAt.Before(y.firstDirtyAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(x.page, y.page)
	})
	return jobs, nextDue
}

// startPendingDiskAutosaves snapshots dirty non-conflicted disk sessions that
// are due and executes their checked writes on a background goroutine off the
// UI frame in strict P0 -> P1 priority order.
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
	// Drain any outcomes produced by a previous worker before snapshotting new
	// jobs so every job carries the latest post-save diskHash baseline.
	a.drainDiskSaveResults()

	now := time.Now()
	forceAll := a.diskSaveForceAll.Swap(false)
	jobs, nextDue := a.collectDueDiskSaveJobs(now, forceAll)

	if len(jobs) == 0 {
		a.diskSaveInFlight.Store(false)
		if !nextDue.IsZero() {
			a.scheduleDiskAutosaveAt(nextDue, now, false)
		}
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

	if !nextDue.IsZero() {
		a.scheduleDiskAutosaveAt(nextDue, now, false)
	}
}

// drainDiskDraftResults applies completed background draft writes on the UI thread,
// advancing lastDraftRoot/lastDraftRaw/lastDraftAt only after confirmation.
func (a *AppState) drainDiskDraftResults() {
	if a == nil {
		return
	}
	a.draftMu.Lock()
	if len(a.draftResults) == 0 {
		a.draftMu.Unlock()
		return
	}
	results := a.draftResults
	a.draftResults = nil
	a.draftMu.Unlock()

	for _, out := range results {
		sess := a.sessions[out.page]
		if sess == nil || !a.isDiskSession(sess) || sess.diskPath != out.path {
			continue
		}
		if sess.draftInFlight && out.seq >= sess.draftInFlightSeq {
			sess.draftInFlight = false
		}
		if out.err != nil || !out.written || !a.isDiskSessionDirty(sess) {
			continue
		}
		if out.seq >= sess.lastDraftSeq {
			sess.lastDraftSeq = out.seq
			sess.lastDraftAt = out.at
			sess.lastDraftRoot = out.root
			sess.lastDraftRaw = out.raw
		}
	}
}

// drainDiskSaveResults applies completed background disk saves on the UI thread.
func (a *AppState) drainDiskSaveResults() {
	if a == nil {
		return
	}
	a.drainDiskDraftResults()
	a.diskSaveMu.Lock()
	if len(a.diskSaveResults) == 0 {
		a.diskSaveMu.Unlock()
		return
	}
	results := a.diskSaveResults
	a.diskSaveResults = nil
	a.diskSaveMu.Unlock()

	bumped := false
	needsReschedule := false
	for _, out := range results {
		sess := a.sessions[out.page]
		if sess == nil || !a.isDiskSession(sess) || sess.diskPath != out.path {
			continue
		}
		if out.err != nil {
			wrapped := a.handleDiskSaveError(sess, out.err)
			var pce *PendingConflictError
			if !errors.As(wrapped, &pce) {
				if !sess.diskSaveErrorNotified {
					sess.diskSaveErrorNotified = true
					a.fail(locales.CouldntSaveFile(), wrapped)
				}
				needsReschedule = true
			}
			continue
		}
		a.applyDiskSaveSuccess(sess, out)
		bumped = true
	}
	if bumped {
		a.bumpVaultState()
	}
	if needsReschedule {
		a.recomputeDiskAutosaveSchedule(time.Now(), false)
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
	session.diskSaveErr = nil
	resetDiskSaveBackoff(session)
	if out.savedRaw {
		session.textStats = countTextLinesAndCJK(out.rawText)
		if session.engine != nil {
			session.textStatsRoot = session.engine.Snapshot().Root()
		}
	} else if out.snapRoot != nil && session.textStatsRoot != out.snapRoot {
		updateSessionTextStats(session, out.snapRoot)
	}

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
		retiredHashes := [][32]byte{out.res.Hash}
		if !session.draftPending {
			if !session.lastDraftAt.IsZero() {
				retiredHashes = append(retiredHashes, sha256.Sum256([]byte(session.lastDraftRaw)))
			}
			if session.draftInFlight {
				retiredHashes = append(retiredHashes, sha256.Sum256([]byte(session.draftInFlightRaw)))
			}
		}
		session.firstDirtyAt = time.Time{}
		session.lastEditAt = time.Time{}
		session.lastDraftAt = time.Time{}
		session.lastDraftRoot = nil
		session.lastDraftRaw = ""
		session.draftInFlight = false
		delete(a.dirtySessions, session.page)
		// Clear the crash-safe recovery draft ONLY after atomic target save succeeded.
		canon := session.diskCanonicalPath
		if canon == "" {
			canon = canonicalDiskKey(session.diskPath)
		}
		if clearSeq, _ := a.clearDiskDraft(canon, retiredHashes...); clearSeq > session.lastDraftSeq {
			session.lastDraftSeq = clearSeq
		}
	} else {
		now := time.Now()
		session.firstDirtyAt = now
		session.lastEditAt = now
		a.markSessionDirty(session)
		a.recomputeDiskAutosaveSchedule(now, true)
	}
}

// SaveActiveDiskSheet performs an immediate Tier P0 atomic save of the active
// disk-backed sheet (triggered by explicit ⌘S), records explicitSavedAt for the
// quiet "Saved" title caption fade, and persists desk layout without failing
// because of an unrelated background tab's conflict.
func (a *AppState) SaveActiveDiskSheet() error {
	if a == nil {
		return nil
	}
	if cp, ok := a.activeCodePane(); ok {
		return cp.save()
	}
	if sess, _, ok := a.activeSession(); ok && a.isDiskSession(sess) {
		a.waitDiskAutosaves()
		resetDiskSaveBackoff(sess)
		if err := a.saveDiskSession(sess); err != nil {
			return err
		}
		sess.explicitSavedAt = time.Now()
		a.sessionsRev++
		a.refreshShell()
		_ = a.SavePersistedDeskTree()
		return nil
	}
	return a.FlushPending()
}
