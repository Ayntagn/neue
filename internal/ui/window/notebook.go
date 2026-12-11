package window

import (
	"time"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/workspace"
)

// notebook ties the workspace's pages to their store. Memory stays the
// truth: each frame hands the saver the pages and layout that changed, and
// the saver writes them off the UI thread.
type notebook struct {
	store *storage.Store
	saver *storage.Saver
	// layout is the last layout handed to the saver, at layoutRev.
	layout    storage.Layout
	layoutRev uint64
	hasLayout bool
	closed    bool
}

// openNotebook builds the pages' sessions and their layout: those the store
// holds, or one empty page for a new notebook or one held in memory.
func (a *AppState) openNotebook(store *storage.Store) ([]workspace.Session, workspace.Layout, error) {
	if store == nil {
		a.library = library.New()
		return a.firstPage()
	}
	contents, err := store.Load()
	if err != nil {
		return nil, workspace.Layout{}, err
	}
	a.notebook = &notebook{store: store}
	a.nextKey = contents.NextKey
	a.written = written{days: contents.Written}
	a.library = library.Restore(contents.Library)
	ids := make(map[storage.PageKey]workspace.PageID, len(contents.Pages))
	sessions := make([]workspace.Session, 0, len(contents.Pages))
	for _, page := range contents.Pages {
		id := workspace.PageID(len(sessions))
		session := &sheetSession{page: id, key: page.Key, summary: page.Summary, viewed: page.Viewed, saved: true}
		if _, ok := a.library.Sheet(library.SheetID(page.Key)); !ok {
			_ = a.library.AddSheet(library.SheetID(page.Key), library.Inbox, page.Created)
		}
		a.putSession(id, session)
		sessions = append(sessions, session)
		ids[page.Key] = id
	}
	a.notebook.saver = store.Autosave()
	a.watchSaving(a.notebook.saver)
	if notice, ok := recovered(store); ok {
		a.Notices.Post(notice)
	}
	// Pages filed just now, as those the library did not know, are kept so.
	a.notebook.saver.Library(a.library.Records())
	if len(sessions) == 0 {
		return a.firstPage()
	}
	if !contents.HasLayout {
		// No layout was saved: show the newest page.
		newest := workspace.LayoutColumn{Page: workspace.PageID(len(sessions) - 1)}
		return sessions, workspace.Layout{Columns: []workspace.LayoutColumn{newest}, HasFront: true}, nil
	}
	layout := contents.Layout
	if key, ok := lastOpening(store.Root()); ok {
		a.leftClosedKey = key
		layout = withoutPage(layout, key)
		a.Notices.Post(leftClosed(contents.Pages, key))
	}
	return sessions, workspaceLayout(layout, ids), nil
}

// firstPage is a notebook's one empty page, open in front.
func (a *AppState) firstPage() ([]workspace.Session, workspace.Layout, error) {
	session := a.newSession(0, storage.Summary{})
	_ = a.library.AddSheet(library.SheetID(session.key), library.Inbox, time.Now())
	return []workspace.Session{session}, workspace.Layout{Columns: []workspace.LayoutColumn{{Page: 0}}, HasFront: true}, nil
}

// createPage is the workspace's factory: an empty page.
func (a *AppState) createPage(id workspace.PageID) (workspace.Session, error) {
	return a.newSession(id, storage.Summary{}), nil
}

// newSession is a new page with a key no page has had, which the notebook
// saves at once so that its row has a page to name.
func (a *AppState) newSession(id workspace.PageID, summary storage.Summary) *sheetSession {
	session := &sheetSession{page: id, key: a.nextKey, summary: summary}
	a.nextKey++
	a.putSession(id, session)
	return session
}

// save hands the saver whatever changed since the last frame: pages not
// yet on disk, and the layout. Scans only open/dirty sessions rather than
// iterating every sheet in a large library or vault. Disk-backed Markdown
// saves are debounced off the synchronous render frame (P2-7).
func (a *AppState) save() {
	if a == nil {
		return
	}
	// Mark dirty disk sessions and advance the 3-tier priority autosave schedule
	// WITHOUT resetting debounce timers on unchanged View() frames.
	now := time.Now()
	anyEditChanged := false
	hasDirtyDisk := false
	if activeID, ok := a.activePageID(); ok {
		if a.lastActiveDiskPage != 0 && a.lastActiveDiskPage != activeID {
			if prev := a.sessions[a.lastActiveDiskPage]; a.isDiskSession(prev) && !prev.diskConflict && a.isDiskSessionDirty(prev) && (prev.diskSaveNextRetry.IsZero() || !now.Before(prev.diskSaveNextRetry)) {
				// Switching away from a dirty disk sheet flushes background changes promptly.
				a.diskSaveForceAll.Store(true)
				a.diskSaveDue.Store(true)
			}
		}
		if cur := a.sessions[activeID]; a.isDiskSession(cur) {
			a.lastActiveDiskPage = activeID
		} else {
			a.lastActiveDiskPage = 0
		}
	}
	checkDisk := func(id workspace.PageID, session *sheetSession) {
		if !a.isDiskSession(session) {
			return
		}
		if !session.sourceDirty && session.sourceRaw != "" && session.engine != nil && session.engine.Snapshot().Root() != session.sourceSyncRoot {
			session.sourcePendingFlush = false
			a.refreshSourceFromEngine(session)
		}
		if a.isDiskSessionDirty(session) {
			session.diskDirty = true
			a.markSessionDirty(session)
			if a.vault != nil {
				a.vault.mgr.SetDirty(session.diskPath, true)
			}
			if a.recordDiskSessionActivity(session, now) {
				anyEditChanged = true
			}
			if !session.diskConflict {
				hasDirtyDisk = true
			}
			return
		}
		delete(a.dirtySessions, id)
		if a.sheetIdle(session) && session.evictEngine() {
			delete(a.openSessions, id)
		}
	}
	for id, session := range a.openSessions {
		checkDisk(id, session)
	}
	for id, session := range a.dirtySessions {
		checkDisk(id, session)
	}
	if hasDirtyDisk {
		a.recomputeDiskAutosaveSchedule(now, anyEditChanged)
	}
	a.startPendingDiskAutosaves()
	a.saveDeskTreeIfDirty()
	if a.notebook == nil || a.notebook.closed {
		return
	}
	a.fileUnfiled()
	for id, session := range a.openSessions {
		if a.isDiskSession(session) {
			continue
		}
		a.savePage(session)
		if a.sheetIdle(session) && session.evictEngine() {
			delete(a.openSessions, id)
			delete(a.dirtySessions, id)
		}
	}
	for id, session := range a.dirtySessions {
		if a.isDiskSession(session) {
			continue
		}
		a.savePage(session)
		if session.saved && (session.engine == nil || session.engine.Snapshot() == session.handed) {
			delete(a.dirtySessions, id)
		}
	}
	a.saveSettings()
	a.saveWritten()
	a.captureViews()
	a.saveLayout()
}

func (a *AppState) savePage(session *sheetSession) {
	if a.isDiskSession(session) {
		_ = a.saveDiskSession(session)
		return
	}
	// A page whose editor holds a snapshot not yet handed over saves its
	// content with its record.
	if session.engine != nil {
		snap := session.engine.Snapshot()
		if session.handed != nil && snap.Root() == session.handed.Root() {
			// Moving the caret takes the page to a new snapshot of the same
			// content: there is nothing to save, and it was not edited.
			session.handed = snap
		}
		if snap != session.handed {
			a.notebook.saver.Content(session.key, session.summary, snap)
			session.handed = snap
			if session.saved {
				a.library.Touch(library.SheetID(session.key), time.Now())
			}
			session.saved = true
		}
	}
	if session.saved {
		return
	}
	a.notebook.saver.Page(session.key, session.summary)
	session.saved = true
	a.library.Touch(library.SheetID(session.key), time.Now())
}

// summarize names and describes each open page as it is written: its
// first heading titles its tab and its row, which show its excerpt and
// words too. What a reading after the page's first changes of its words
// is written today.
func (a *AppState) summarize() {
	sharedChanged := false
	changed := false
	for _, session := range a.openSessions {
		if session.engine == nil {
			continue
		}
		snap := session.engine.Snapshot()
		if snap == session.summarized {
			continue
		}
		first := session.summarized == nil
		if (first || session.summarized.Root() != snap.Root()) && a.floatingForPage(session.page) != nil {
			sharedChanged = true
		}
		session.summarized = snap
		if summary := session.summarizer.Summarize(snap.Root()); !summary.Equal(session.summary) {
			if !first {
				a.written.add(time.Now(), summary.Words-session.summary.Words)
			}
			session.summary, changed = summary, true
			if !a.isDiskSession(session) {
				a.library.SetTasks(library.SheetID(session.key), summary.Tasks)
			}
			a.sessionsRev++
		}
	}
	if changed {
		a.refreshShell()
	}
	if sharedChanged {
		a.redraw()
	}
}

func (a *AppState) saveLayout() {
	if a == nil || a.notebook == nil || a.notebook.closed {
		return
	}
	rev := a.Workspace.LayoutRev()
	if a.notebook.hasLayout && a.notebook.layoutRev == rev {
		return
	}
	stored := a.storedLayout(a.Workspace.Layout())
	a.notebook.layoutRev = rev
	a.notebook.hasLayout = true
	if stored.Equal(a.notebook.layout) {
		return
	}
	a.notebook.layout = stored
	a.notebook.saver.Layout(stored)
}

// workspaceLayout is a stored layout as the workspace takes it: its pages
// by their keys, ids, where each was found; a column of a page not found
// is dropped, and Restore gives the front to the first column then.
func workspaceLayout(stored storage.Layout, ids map[storage.PageKey]workspace.PageID) workspace.Layout {
	layout := workspace.Layout{HasFront: stored.HasFront, Front: -1, Left: map[workspace.PageID]workspace.Place{}}
	for index, col := range stored.Columns {
		id, ok := ids[col.Page]
		if !ok {
			continue
		}
		if index == stored.Front {
			layout.Front = len(layout.Columns)
		}
		layout.Columns = append(layout.Columns, workspace.LayoutColumn{Page: id, Place: workspace.Place{
			Scroll: workspace.ScrollPosition{Y: col.Scroll}, View: workspaceView(col.View),
		}})
	}
	for key, y := range stored.Scroll {
		if id, ok := ids[key]; ok {
			left := layout.Left[id]
			left.Scroll.Y = y
			layout.Left[id] = left
		}
	}
	for key, view := range stored.Views {
		if id, ok := ids[key]; ok {
			left := layout.Left[id]
			left.View = workspaceView(view)
			layout.Left[id] = left
		}
	}
	return layout
}

// storedLayout is the workspace's layout as the notebook keeps it, its
// pages by their keys.
func (a *AppState) storedLayout(layout workspace.Layout) storage.Layout {
	stored := storage.Layout{
		HasFront: layout.HasFront,
		Scroll:   map[storage.PageKey]float32{},
		Views:    map[storage.PageKey]storage.ViewState{},
	}
	for index, col := range layout.Columns {
		session, ok := a.sessions[col.Page]
		if !ok || a.isDiskSession(session) {
			continue
		}
		if index == layout.Front {
			stored.Front = len(stored.Columns)
		}
		stored.Columns = append(stored.Columns, storage.Column{
			Page: session.key, Scroll: col.Place.Scroll.Y, View: storageView(col.Place.View),
		})
	}
	for id, left := range layout.Left {
		session, ok := a.sessions[id]
		if !ok || a.isDiskSession(session) {
			continue
		}
		if left.Scroll.Y != 0 {
			stored.Scroll[session.key] = left.Scroll.Y
		}
		if left.View.Valid() {
			stored.Views[session.key] = storageView(left.View)
		}
	}
	return stored
}

func workspaceView(view storage.ViewState) workspace.ViewState {
	return workspace.ViewState{
		Kind: workspace.SelectionKind(view.Kind),
		Anchor: workspace.Caret{
			Node: view.Anchor.Node, Slot: view.Anchor.Slot,
			Offset: view.Anchor.Offset, Stop: view.Anchor.Stop,
		},
		Head: workspace.Caret{
			Node: view.Head.Node, Slot: view.Head.Slot,
			Offset: view.Head.Offset, Stop: view.Head.Stop,
		},
		Node: view.Node,
	}
}

func storageView(view workspace.ViewState) storage.ViewState {
	return storage.ViewState{
		Kind: uint8(view.Kind),
		Anchor: storage.ViewCaret{
			Node: view.Anchor.Node, Slot: view.Anchor.Slot,
			Offset: view.Anchor.Offset, Stop: view.Anchor.Stop,
		},
		Head: storage.ViewCaret{
			Node: view.Head.Node, Slot: view.Head.Slot,
			Offset: view.Head.Offset, Stop: view.Head.Stop,
		},
		Node: view.Node,
	}
}

// FlushPending writes all unsaved edits, settings, and layout to disk now
// without closing the notebook.
func (a *AppState) FlushPending() error {
	if a == nil {
		return nil
	}
	a.drainVaultEvents()
	a.drainIDEEvents()
	a.waitDiskAutosaves()
	seen := map[workspace.PageID]bool{}
	flushDisk := func(m map[workspace.PageID]*sheetSession) error {
		for id, session := range m {
			if seen[id] || !a.isDiskSession(session) {
				continue
			}
			seen[id] = true
			if err := a.saveDiskSession(session); err != nil {
				return err
			}
		}
		return nil
	}
	if err := flushDisk(a.openSessions); err != nil {
		return err
	}
	if err := flushDisk(a.dirtySessions); err != nil {
		return err
	}
	_ = a.SavePersistedDeskTree()
	if a.notebook == nil || a.notebook.closed {
		return nil
	}
	a.fileUnfiled()
	a.summarize()
	for _, session := range a.openSessions {
		if !a.isDiskSession(session) {
			a.savePage(session)
		}
	}
	for _, session := range a.dirtySessions {
		if !a.isDiskSession(session) {
			a.savePage(session)
		}
	}
	a.saveSettings()
	a.saveWritten()
	a.captureViews()
	a.saveLayout()
	if a.notebook.saver == nil {
		return nil
	}
	return a.notebook.saver.Flush()
}

// Close saves everything still pending and lets go of the notebook. It is
// safe to call more than once.
func (a *AppState) Close() error {
	if a == nil {
		return nil
	}
	a.closing.Store(true)
	a.cancelPendingIPCRequests()
	a.closeIDEBridge()
	a.waitDiskAutosaves()
	var diskErr error
	seen := map[workspace.PageID]bool{}
	closeDisk := func(m map[workspace.PageID]*sheetSession) {
		for id, session := range m {
			if seen[id] || !a.isDiskSession(session) {
				continue
			}
			seen[id] = true
			if err := a.saveDiskSession(session); err != nil && diskErr == nil {
				diskErr = err
			}
		}
	}
	closeDisk(a.openSessions)
	closeDisk(a.dirtySessions)
	_ = a.SavePersistedDeskTree()
	a.CloseFileTree()
	a.shutdownFloatingWindows()
	a.closeTerminals()
	a.closeBrowsers()
	a.closeCodes()
	a.stopIPCServer()
	a.mainWindowPtr.Store(nil)
	a.closeVault()
	// The index reads from the store: it stops first, and catches up on
	// what it missed at the next launch.
	a.closeFinder()
	a.closeUpdater()
	a.backupsWg.Wait()
	if a.notebook == nil || a.notebook.closed {
		return diskErr
	}
	a.summarize()
	for _, session := range a.openSessions {
		if !a.isDiskSession(session) {
			a.savePage(session)
		}
	}
	for _, session := range a.dirtySessions {
		if !a.isDiskSession(session) {
			a.savePage(session)
		}
	}
	a.saveSettings()
	a.saveWritten()
	a.captureViews()
	a.saveLayout()
	a.noteViewed(time.Now(), false)
	// Quitting whole, the app lived through every opening.
	a.openingDrawn()
	a.notebook.closed = true
	err := a.notebook.saver.Close()
	if closeErr := a.notebook.store.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = diskErr
	}
	return err
}
