package window

import (
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/policies/find"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Only window-local presentation lives here. The note, editor, caret, rich
// scroll position and autosaver remain owned by their original session/column.
type floatingSheetState struct {
	source         bool
	finder         *shell.State
	findView       uint64
	findKey        chromeKey
	pendingHeading string
	saveErr        error // SQLite; disk-backed sheets have their own banner
}

func (a *AppState) sheetColumnLive(s *sheetSession, col workspace.ColumnID) bool {
	if fp := a.floating[col]; fp != nil {
		return fp.tab.SheetID == s.page
	}
	id, ok := a.Workspace.ColumnPage(col)
	return ok && id == s.page
}

func (a *AppState) sheetIdle(s *sheetSession) bool {
	return len(s.columns) == 0 && len(s.sourceViews) == 0 && a.floatingForPage(s.page) == nil && !a.hasActiveIDESession(s)
}

func (a *AppState) hasFloatingSource(id workspace.PageID) bool {
	for _, fp := range a.floating {
		if fp.tab.SheetID == id && fp.sheet.source {
			return true
		}
	}
	return false
}

func (a *AppState) prepareFloatingSheet(fp *floatingPane) {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return
	}
	col := fp.tab.ColumnID
	fp.sheet.source = a.Shell.IsSourceMode(columnName(col))
	s.sourceViews[col].rehost()
	if el := s.columns[col]; el != nil {
		// Resizing the editor in its new host must not reveal the caret
		// over an intentionally scrolled reading position.
		el.RestoreScroll(el.ScrollY())
	}
	if a.Shell.FindOpen() && a.Shell.ActiveColumn == columnName(col) {
		a.clearDeskFindExcept(s.columns[col])
		a.Shell.MoveSheetFind(a.floatingFinder(fp, s))
		if el := s.columns[col]; el != nil {
			fp.sheet.findView = el.Editor.View
		}
		a.seeking = false
	}
	if a.pendingHeadingCol == col {
		fp.sheet.pendingHeading = a.pendingHeading
		a.pendingHeading, a.pendingHeadingCol = "", 0
	}
}

func (a *AppState) dockFloatingSheet(fp *floatingPane) {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return
	}
	col := fp.tab.ColumnID
	a.Shell.SetSourceMode(columnName(col), fp.sheet.source)
	s.sourceViews[col].rehost()
	if el := s.columns[col]; el != nil {
		el.RestoreScroll(el.ScrollY())
		if view, ok := savedView(el.Editor.Selection()); ok {
			a.Workspace.SetView(col, view)
		}
		a.Workspace.SetScroll(col, workspace.ScrollPosition{Y: el.ScrollY()})
	}
	if fp.sheet.finder.FindOpen() {
		if a.Shell.FindOpen() {
			a.clearDeskFindExcept(s.columns[col])
		}
		fp.sheet.finder.MoveSheetFind(a.Shell)
		a.sought, a.seeking = col, true
	}
	if fp.sheet.pendingHeading != "" {
		a.pendingHeadingCol, a.pendingHeading = col, fp.sheet.pendingHeading
	}
}

func (a *AppState) renderFloatingSheet(c *ui.Context, fp *floatingPane, frame shell.PaneFrame) {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return
	}
	col := fp.tab.ColumnID
	id := sheetName(s.page)
	semantic, moving := a.sheetTheme(s, id, c.Now())
	if moving {
		c.AnimationFrame()
	}
	frame.Theme = semantic
	finder := fp.sheet.finder
	if fp.sheet.source {
		finder = nil
	} else if finder.FindOpen() {
		if el := a.columnElement(s, col); el != nil {
			ed := el.Editor
			if fp.sheet.findView != ed.View {
				finder.Find(finder.FindText())
			}
			view, _ := ed.Engine.View(ed.View)
			key := chromeKey{snap: ed.Engine.Snapshot(), sel: view.Selection, find: view.Modes.Of(find.ID)}
			if key != fp.sheet.findKey {
				finder.FindCount, fp.sheet.findKey = findCount(ed), key
			}
		}
	}
	prose := a.sheetThemeSettings(s, id).Prose()
	a.Shell.FloatingSheetView(c, id, columnName(col), frame, prose, finder, a.openFloatingBacklink, func(f shell.SheetFrame) {
		err := s.sourceParseErr
		if err == nil {
			err = fp.sheet.saveErr
		}
		if err != nil {
			ui.Text(c, locales.CouldntSaveFile()+": "+err.Error()).Role(ui.RoleAlert).WidthPercent(100).TextColor(semantic.Status.Danger.Foreground)
		}
		a.renderSheetColumn(c, s, col, semantic, f, fp.sheet.source, !a.floatingSheetModal(fp) && !finder.FindOpen() && (f.Claim || f.Focus && !c.FocusTakesText()))
	})
	if fp.sheet.pendingHeading != "" && !fp.sheet.source {
		a.scrollFloatingNoteToHeading(fp, s, fp.sheet.pendingHeading)
		if fp.sheet.pendingHeading != "" {
			c.AnimationFrame()
		}
	}
	a.sheetOverlaysFor(c, semantic, components.MotionEnabled(c, a.Product.Presentation.Motion), fp)
}

func (a *AppState) openFloatingBacklink(path string, alongside bool) {
	a.deferWindowAction(func() {
		mode := openLinkedFloat
		if alongside {
			mode = openBeside
			a.ensureMainWindowVisible()
		}
		if err := a.openLinkedNote(path, "", mode); err != nil {
			a.fail(locales.CouldntOpenNote(), err)
		}
	})
}

func (a *AppState) scrollFloatingNoteToHeading(fp *floatingPane, s *sheetSession, heading string) {
	if fp == nil || s == nil || heading == "" || fp.tab.SheetID != s.page {
		return
	}
	el := a.columnElement(s, fp.tab.ColumnID)
	if el == nil {
		return
	}
	fp.sheet.pendingHeading = ""
	found, scrolled := el.ScrollToHeadingStatus(heading)
	if !found {
		a.Notices.Post(Notice{ID: "wikilink.heading", Kind: NoticeInfo, Title: locales.WikilinkHeadingNotFound()})
	} else if !scrolled || fp.sheet.source {
		fp.sheet.pendingHeading = heading
	}
}

func (a *AppState) floatingFinder(fp *floatingPane, s *sheetSession) *shell.State {
	if fp.sheet.finder != nil {
		return fp.sheet.finder
	}
	col := fp.tab.ColumnID
	f := &shell.State{}
	f.Find = func(text string) {
		if el := a.columnElement(s, col); el != nil {
			el.Editor.Do(find.Seek{Query: text}, time.Now())
			fp.sheet.findView = el.Editor.View
		}
	}
	f.FindStep = func(forward bool) {
		if el := s.columns[col]; el != nil {
			dir := vocab.Forward
			if !forward {
				dir = vocab.Backward
			}
			el.Editor.Do(find.Step{Dir: dir}, time.Now())
		}
	}
	f.EndFind = func() {
		if el := s.columns[col]; el != nil {
			el.Editor.Do(find.Seek{}, time.Now())
			el.Focus()
		}
		fp.sheet.findKey = chromeKey{}
	}
	fp.sheet.finder = f
	return f
}

func (a *AppState) floatingSheetCommand(fp *floatingPane, id keymap.CommandID) bool {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return false
	}
	switch id {
	case keymap.ToggleSource:
		if fp.sheet.source {
			if s.sourceDirty && a.syncSourceToEngine(s, s.sourceRaw) != nil {
				return true // Leave the failed parse visible and editable.
			}
		} else {
			a.refreshSourceFromEngine(s)
		}
		fp.sheet.source = !fp.sheet.source
		a.markMenuDirty()
	case keymap.FindInSheet, keymap.FormatTools:
		if fp.sheet.source {
			return false
		}
		el := a.columnElement(s, fp.tab.ColumnID)
		if el == nil {
			return false
		}
		if id == keymap.FormatTools {
			el.ToggleSelectionTools()
		} else {
			f := a.floatingFinder(fp, s)
			text := f.FindQuery
			if words, ok := selectedWords(el.Editor); ok {
				text = query.Literal(words)
			}
			f.StartFind(text)
		}
	case floatingSave:
		if err := a.persistFloatingSheet(fp, s); err != nil {
			a.fail(locales.CouldntSaveFile(), err)
		} else if a.isDiskSession(s) {
			s.explicitSavedAt = time.Now()
			a.sessionsRev++
		}
	default:
		return false
	}
	a.redraw()
	return true
}

func (a *AppState) persistFloatingSheet(fp *floatingPane, s *sheetSession) error {
	err := a.flushFloatingSheet(s)
	if !a.isDiskSession(s) && s.sourceParseErr == nil {
		fp.sheet.saveErr = err
	}
	return err
}

// flushFloatingSheet persists this note only, independent of which page is
// active on the Desk or whether another disk note has a pending conflict.
func (a *AppState) flushFloatingSheet(s *sheetSession) error {
	if s.sourceParseErr != nil {
		return s.sourceParseErr
	}
	if a.isDiskSession(s) {
		a.waitDiskAutosaves()
		defer a.scheduleDiskAutosave()
		if s.draftPending || s.diskConflict {
			return &PendingConflictError{Path: s.diskPath, Page: s.page}
		}
		return a.saveDiskSession(s)
	}
	if a.notebook != nil && !a.notebook.closed {
		a.summarize()
		a.savePage(s)
		return a.notebook.saver.Flush()
	}
	return nil
}

func (a *AppState) canCloseFloatingSheet(fp *floatingPane) bool {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return true
	}
	a.captureSessionViews(s)
	if a.hasOtherView(s.page, fp.tab.ColumnID) {
		return true
	}
	if s.diskConflict || s.draftPending || s.sourceParseErr != nil || s.diskSaveErr != nil {
		return false
	}
	if err := a.persistFloatingSheet(fp, s); err != nil {
		a.fail(locales.CouldntCloseSheet(), err)
		return false
	}
	return true
}

func (a *AppState) finishFloatingSheet(fp *floatingPane) {
	if s := a.sessions[fp.tab.SheetID]; s != nil {
		col := fp.tab.ColumnID
		a.dismissSheetOverlays(fp)
		a.Shell.SetSourceMode(columnName(col), false)
		delete(s.sourceViews, col)
		s.closeColumn(col)
		if !a.hasOtherView(s.page, col) {
			a.finishLastSheetView(s.page)
		}
		a.evictClosedSessions()
	}
}

func (a *AppState) dismissSheetOverlays(fp *floatingPane) {
	s := a.sessions[fp.tab.SheetID]
	if s == nil {
		return
	}
	el := s.columns[fp.tab.ColumnID]
	// Explicit removal can close every editor before retiring the host. In
	// that case all overlays on this session have lost their owner.
	retired := len(s.columns) == 0
	if lp := a.linkPopover; lp != nil && lp.session == s && (retired || lp.el == el) {
		a.closeLinkPopover()
	}
	if st := a.imageInspector; st != nil && st.session == s && (retired || el != nil && st.ed == el.Editor) {
		a.closeImageInspector()
	}
}

// Overlay ownership follows the editor, not the page: a split note can be
// open in both windows. nil denotes the Desk.
func (a *AppState) floatForEditor(s *sheetSession, ed *page.Editor) *floatingPane {
	if s != nil && ed != nil {
		for col, el := range s.columns {
			if el.Editor == ed {
				return a.floating[col]
			}
		}
	}
	return nil
}

func (a *AppState) editorWindow(s *sheetSession, ed *page.Editor) *mygo.Window {
	if fp := a.floatForEditor(s, ed); fp != nil {
		return fp.win
	}
	return a.mainWindow
}

func (a *AppState) imageInspectorFor(fp *floatingPane) bool {
	st := a.imageInspector
	return st != nil && st.open && a.floatForEditor(st.session, st.ed) == fp
}

func (a *AppState) linkPopoverFor(fp *floatingPane) bool {
	lp := a.linkPopover
	return lp != nil && lp.open && a.floatForEditor(lp.session, lp.el.Editor) == fp
}

func (a *AppState) floatingSheetModal(fp *floatingPane) bool {
	return a.imageInspectorFor(fp) || a.linkPopoverFor(fp)
}

func (a *AppState) sheetOverlaysFor(c *ui.Context, semantic theme.Theme, animate bool, fp *floatingPane) {
	if a.imageInspectorFor(fp) {
		a.imageInspectorView(c, semantic, animate)
	}
	if a.linkPopoverFor(fp) {
		a.linkPopoverView(c, semantic, animate)
	}
}
