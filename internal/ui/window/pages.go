package window

import (
	"log"
	"math/rand/v2"
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

// pageRoot is the id of every page's root node; ids are per page.
const pageRoot doc.ID = 1

// pageElement is the editor of the column in front (columnElement).
func (a *AppState) pageElement() *page.Element {
	col, ok := a.Workspace.Front()
	if !ok {
		return nil
	}
	session, _, ok := a.activeSession()
	if !ok {
		return nil
	}
	return a.columnElement(session, col)
}

// frontEditor is the editor of the column in front once it is open, nil
// before: what reads the page in front without opening it.
func (a *AppState) frontEditor() *page.Element {
	col, ok := a.Workspace.Front()
	if !ok {
		return nil
	}
	session, _, ok := a.activeSession()
	if !ok {
		return nil
	}
	return session.columns[col]
}

// columnElement is a page's editor in one column, opened the first time
// the column shows: a view of the page's engine, itself opened the first
// time the page shows, its content loaded from the notebook or an empty
// page.
func (a *AppState) columnElement(session *sheetSession, col workspace.ColumnID) *page.Element {
	if el, ok := session.columns[col]; ok {
		return el
	}
	a.markOpening(session.key)
	if session.engine == nil {
		e, err := a.openEngine(session)
		if err != nil {
			a.fail(locales.CouldntOpenPage(), err)
			return nil
		}
		session.setEngine(e)
	}
	a.trackOpenSession(session)
	el := a.openEditor(session, col)
	if session.columns == nil {
		session.columns = map[workspace.ColumnID]*page.Element{}
	}
	session.columns[col] = el
	a.syncIDEBadgesToElement(session, el)
	a.refreshEditorChrome()
	return el
}

// openEngine builds a page's engine around its content.
func (a *AppState) openEngine(session *sheetSession) (*engine.Engine, error) {
	if a.isDiskSession(session) {
		return a.loadDiskEngine(session)
	}
	marks := doc.NewInterner()
	var snap *doc.Snapshot
	if a.notebook != nil {
		loaded, err := a.notebook.store.LoadPage(session.key, profile.Schema(), marks)
		if err != nil {
			return nil, err
		}
		if loaded != nil {
			snap = loaded
			a.notebook.saver.Loaded(session.key, loaded)
			session.handed = loaded
		}
	}
	if snap == nil {
		empty, err := profile.EmptyPage(pageRoot, rand.Uint64(), marks)
		if err != nil {
			return nil, err
		}
		snap = empty
	}
	// A rule that breaks fails its own transaction, disabling a command or
	// a key, and is logged; the page and the app go on.
	return engine.New(snap, a.Product.Program, engine.Options{Fault: func(err error) {
		log.Printf("page %d: %v", session.key, err)
	}}), nil
}

// openEditor opens a view of a page's engine for one column, at the
// column's place.
func (a *AppState) openEditor(session *sheetSession, col workspace.ColumnID) *page.Element {
	a.nextView++
	ed := page.NewEditor(session.engine, a.nextView)
	ed.Effect = func(fx policy.Effect) {
		switch fx.Kind {
		case policy.EffectBeep:
			mygo.Shell.Beep()
		case policy.EffectMedia:
			if ask, ok := fx.Data.(profile.PictureAsk); ok {
				a.pictureAskedFor(session, ed, ask)
			}
		case policy.EffectLearnWord:
			if ask, ok := fx.Data.(profile.LearnWord); ok {
				mygo.Spelling.Learn(ask.Word)
			}
		}
	}
	if a.isDiskSession(session) {
		ed.Keep = func(pictures []page.Incoming, then func([]profile.Picture)) {
			a.keepDiskPictures(session, pictures, then)
		}
	} else {
		ed.Keep = a.keep
	}
	ed.Tags = func(writing string) []string { return a.notebookTags(session, writing) }
	ed.Guesses = spellingGuesses
	ed.Predict = spellingPredict
	el := page.NewElement(ed)
	el.ParagraphIndent = a.paragraphIndentFor(session)
	el.CodeLineNumbers = a.Product.CodeLineNumbers
	el.LinkResolveGen = a.vaultRev()
	el.ResolveWikilink = func(target string) bool {
		_, ok := a.resolveWikilinkForSession(session, target)
		return ok
	}
	el.ResolveLocalLink = func(target string) (bool, string) {
		_, _, _, exists, display := a.resolveLocalLinkForSession(session, target)
		return exists, display
	}
	el.LinkHoverHint = func(click page.LinkClick, resolved bool) string {
		return a.linkHoverHintFor(click, resolved)
	}
	el.OnFollowLink = func(click page.LinkClick) {
		if fp := a.floating[col]; fp != nil {
			a.deferWindowAction(func() {
				if a.ownsFloating(fp) && session.columns[col] == el {
					a.followLinkForSession(session, el, click)
				}
			})
			return
		}
		a.followLinkForSession(session, el, click)
	}
	el.OnTagClick = func(tag string, addToQuery bool) {
		a.followTagClick(tag, addToQuery)
	}
	el.OnEditLink = func(click page.LinkClick) {
		a.openLinkPopover(session, el, click)
	}
	el.OnOpenCodeInIDE = func(unitID doc.ID) {
		_ = a.openCodeBlockInIDE(session, el, unitID)
	}
	el.OnCodeIDEPillClick = func(unitID doc.ID) {
		a.handleCodeIDEPillClick(session, unitID)
	}
	if a.isDiskSession(session) {
		el.Pictures = a.diskPictures(session)
	} else {
		el.Pictures = a.pictures()
	}
	el.OnScroll = func() bool {
		if a.frontEditor() != el || len(a.Shell.Outline) < 2 {
			return false
		}
		return a.activeOutline(el) != a.Shell.OutlineCurrent
	}
	place, ok := a.Workspace.Place(col)
	if fp := a.floating[col]; !ok && fp != nil {
		place, ok = fp.tab.Place, true
	}
	if ok {
		el.RestoreScroll(place.Scroll.Y)
		restoreView(place.View, el)
	}
	ed.CancelReveal()
	return el
}

const fieldInactiveTrimDelay = 5 * time.Second

// visibleDeskColumns returns the set of ColumnIDs currently displayed as the
// active tab in any Desk leaf pane. Hidden stacked tabs are excluded so their
// cached shaped text layouts can be released immediately.
func (a *AppState) visibleDeskColumns() map[workspace.ColumnID]bool {
	visible := map[workspace.ColumnID]bool{}
	if a == nil || a.Workspace == nil {
		return visible
	}
	var tree *workspace.PaneNode
	if a.Shell != nil && a.Shell.DeskComposed() {
		tree = a.Shell.WorkspaceTree()
	}
	if tree == nil {
		tree = a.Workspace.Tree()
	}
	if tree != nil {
		for _, leaf := range tree.Leaves() {
			if active, ok := leaf.Active(); ok {
				visible[active.ColumnID] = true
			}
		}
		return visible
	}
	for _, col := range a.Workspace.Columns() {
		visible[col.ID] = true
	}
	return visible
}

// trimInactiveElements releases cached layout/glyph memory on hidden Desk tabs
// immediately, and on all Desk editors after remaining off-Desk (on Field) for
// >5 seconds. Also drops cached sourceRaw buffers on sheets not in Source mode.
func (a *AppState) trimInactiveElements(now time.Time) {
	if a == nil || a.Shell == nil {
		return
	}
	if a.Shell.OnDesk() {
		a.leftDeskAt = time.Time{}
		a.fieldTrimmed = false
		visible := a.visibleDeskColumns()
		sourcePages := map[workspace.PageID]bool{}
		for col, fp := range a.floating {
			visible[col] = true
			if fp.sheet.source {
				sourcePages[fp.tab.SheetID] = true
			}
		}
		if a.Workspace != nil {
			for _, c := range a.Workspace.Columns() {
				if a.Shell.IsSourceMode(columnName(c.ID)) {
					sourcePages[c.Page.ID] = true
				}
			}
		}
		for _, session := range a.openSessions {
			for col, el := range session.columns {
				if el != nil && !visible[col] {
					el.ReleaseInactive()
				}
			}
			if !sourcePages[session.page] && !session.sourceDirty && !session.sourcePendingFlush && session.sourceRaw != "" {
				session.sourceRaw = ""
				session.sourceSyncRoot = nil
			}
		}
		return
	}

	if a.leftDeskAt.IsZero() {
		a.leftDeskAt = now
		return
	}
	if a.fieldTrimmed || now.Sub(a.leftDeskAt) < fieldInactiveTrimDelay {
		return
	}
	a.fieldTrimmed = true
	for _, session := range a.openSessions {
		for col, el := range session.columns {
			if el != nil && a.floating[col] == nil {
				el.ReleaseInactive()
			}
		}
		if !session.sourceDirty && !session.sourcePendingFlush && session.sourceRaw != "" && !a.hasFloatingSource(session.page) {
			session.sourceRaw = ""
			session.sourceSyncRoot = nil
		}
	}
}

// closeColumns lets go of the editors of columns no longer open, and evicts
// closed clean engines to keep memory usage bounded on large vaults.
func (a *AppState) closeColumns() {
	for id, session := range a.openSessions {
		for col := range session.sourceViews {
			if !a.sheetColumnLive(session, col) {
				delete(session.sourceViews, col)
			}
		}
		for col := range session.columns {
			if !a.sheetColumnLive(session, col) {
				session.closeColumn(col)
			}
		}
		if a.sheetIdle(session) {
			if session.evictEngine() {
				delete(a.openSessions, id)
				delete(a.dirtySessions, id)
			} else if session.engine == nil {
				delete(a.openSessions, id)
			}
		}
	}
}

// evictClosedSessions sweeps openSessions and evicts any closed, clean engine.
func (a *AppState) evictClosedSessions() int {
	evicted := 0
	for id, session := range a.openSessions {
		if a.sheetIdle(session) && session.evictEngine() {
			delete(a.openSessions, id)
			delete(a.dirtySessions, id)
			evicted++
		}
	}
	return evicted
}

// applyPolicy gives every open page the program the policy values compile
// to.
func (a *AppState) applyPolicy() {
	for _, session := range a.openSessions {
		if session.engine != nil {
			session.engine.SetProgram(a.Product.Program)
		}
	}
	if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		a.mainWindow.Invalidate()
	}
	a.chrome = chromeKey{}
}
