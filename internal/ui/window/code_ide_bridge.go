package window

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/idebridge"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

const (
	codeIDEPulseDuration = 600 * time.Millisecond
	codeIDEBackDuration  = 1600 * time.Millisecond
)

type ideSessionMeta struct {
	id           idebridge.SessionID
	key          idebridge.BlockKey
	pageID       workspace.PageID
	unitID       doc.ID
	ideName      string
	gen          uint64
	enginePtr    *engine.Engine
	engineGen    uint64
	originCol    workspace.ColumnID
	hasOriginCol bool
	badge        page.CodeIDEBadge
}

type ideEventKind uint8

const (
	ideEventState ideEventKind = iota + 1
	ideEventSync
	ideEventClose
	ideEventClearBack
)

type ideBridgeEvent struct {
	kind        ideEventKind
	id          idebridge.SessionID
	key         idebridge.BlockKey
	info        idebridge.SessionInfo
	code        string
	returnFocus bool
	err         error
	gen         uint64
}

func codeBlockKey(session *sheetSession, unitID doc.ID) idebridge.BlockKey {
	if session == nil {
		return idebridge.BlockKey{}
	}
	return idebridge.BlockKey{
		SheetKey: sheetName(session.page),
		UnitID:   strconv.FormatUint(uint64(unitID), 10),
	}
}

func parseCodeUnitID(raw string) doc.ID {
	v, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return doc.ID(v)
}

func badgeStateForSession(info idebridge.SessionInfo) (page.CodeIDEBadge, bool) {
	var state page.CodeIDEState
	switch info.State {
	case idebridge.StateOpening:
		state = page.CodeIDEOpening
	case idebridge.StateSynced:
		state = page.CodeIDESynced
	case idebridge.StateSyncing:
		state = page.CodeIDESyncing
	case idebridge.StateConflict:
		state = page.CodeIDEConflict
	default:
		return page.CodeIDEBadge{}, false
	}
	return page.CodeIDEBadge{
		State:   state,
		IDEName: info.IDEName,
	}, true
}

func (a *AppState) currentIDEBridge() *idebridge.Manager {
	if a == nil {
		return nil
	}
	a.ideBridgeMu.Lock()
	mgr := a.ideBridge
	a.ideBridgeMu.Unlock()
	return mgr
}

func (a *AppState) ensureIDEBridge() *idebridge.Manager {
	a.ideBridgeMu.Lock()
	defer a.ideBridgeMu.Unlock()
	if a.ideBridge != nil {
		return a.ideBridge
	}
	if a.ideSessions == nil {
		a.ideSessions = map[idebridge.BlockKey]ideSessionMeta{}
	}
	a.ideBridge = idebridge.NewManager(idebridge.Config{
		CacheDir:      a.ideCacheDir,
		PollInterval:  a.idePollInterval,
		DebounceDelay: a.ideDebounceDelay,
		DeferCleanup:  true,
		Callbacks: idebridge.Callbacks{
			OnSync:        a.enqueueIDEBridgeSync,
			OnClose:       a.enqueueIDEBridgeClose,
			OnStateChange: a.enqueueIDEBridgeStateChange,
		},
	})
	return a.ideBridge
}

func (a *AppState) closeIDEBridge() {
	if a == nil {
		return
	}
	a.ideBridgeMu.Lock()
	mgr := a.ideBridge
	timers := a.ideClearTimers
	a.ideClearTimers = nil
	a.ideBridgeMu.Unlock()

	for _, tmr := range timers {
		if tmr != nil {
			tmr.Stop()
		}
	}
	if mgr != nil {
		mgr.CloseAll()
	}
	// Drain queued sync/close events while a.ideBridge is still reachable so
	// FinalizeSession runs after final edits are applied and persisted.
	a.drainIDEEvents()

	a.ideBridgeMu.Lock()
	if a.ideBridge == mgr {
		a.ideBridge = nil
	}
	a.ideSessions = nil
	a.ideEvents = nil
	a.ideBridgeMu.Unlock()
}

func (a *AppState) hasActiveIDESession(session *sheetSession) bool {
	if a == nil || session == nil {
		return false
	}
	sheetKey := sheetName(session.page)
	a.ideBridgeMu.Lock()
	defer a.ideBridgeMu.Unlock()
	for k, m := range a.ideSessions {
		if k.SheetKey == sheetKey || m.pageID == session.page {
			return true
		}
	}
	return false
}

func (a *AppState) pushIDEEvent(ev ideBridgeEvent) {
	if a == nil {
		return
	}
	a.ideBridgeMu.Lock()
	a.ideEvents = append(a.ideEvents, ev)
	a.ideBridgeMu.Unlock()
	a.wakeNonBlocking()
}

func (a *AppState) enqueueIDEBridgeStateChange(info idebridge.SessionInfo) {
	if info.State == idebridge.StateClosed {
		return
	}
	a.pushIDEEvent(ideBridgeEvent{
		kind: ideEventState,
		id:   info.ID,
		key:  info.Key,
		info: info,
	})
}

func (a *AppState) enqueueIDEBridgeSync(id idebridge.SessionID, key idebridge.BlockKey, newCode string) {
	a.pushIDEEvent(ideBridgeEvent{
		kind: ideEventSync,
		id:   id,
		key:  key,
		code: newCode,
	})
}

func (a *AppState) enqueueIDEBridgeClose(id idebridge.SessionID, key idebridge.BlockKey, finalCode string, returnFocus bool, err error) {
	a.pushIDEEvent(ideBridgeEvent{
		kind:        ideEventClose,
		id:          id,
		key:         key,
		code:        finalCode,
		returnFocus: returnFocus,
		err:         err,
	})
}

// drainIDEEvents processes queued external IDE state/sync/close notifications
// safely on the UI thread, preventing shutdown deadlocks and data races.
func (a *AppState) drainIDEEvents() {
	if a == nil {
		return
	}
	a.ideBridgeMu.Lock()
	if len(a.ideEvents) == 0 {
		a.ideBridgeMu.Unlock()
		return
	}
	events := a.ideEvents
	a.ideEvents = nil
	a.ideBridgeMu.Unlock()

	for _, ev := range events {
		switch ev.kind {
		case ideEventState:
			a.applyIDEBridgeStateChange(ev.info)
		case ideEventSync:
			a.applyIDEBridgeSync(ev.id, ev.key, ev.code)
		case ideEventClose:
			a.applyIDEBridgeClose(ev.id, ev.key, ev.code, ev.returnFocus, ev.err)
		case ideEventClearBack:
			a.applyIDEBridgeClearBack(ev.key, ev.gen)
		}
	}
}

func (a *AppState) sessionAndUnitForBlock(key idebridge.BlockKey) (*sheetSession, doc.ID, bool) {
	if a == nil {
		return nil, 0, false
	}
	session, ok := a.sessionOf(key.SheetKey)
	if !ok || session == nil {
		return nil, 0, false
	}
	unitID := parseCodeUnitID(key.UnitID)
	if unitID == 0 {
		return nil, 0, false
	}
	return session, unitID, true
}

func (a *AppState) setSessionCodeBadge(session *sheetSession, unitID doc.ID, badge page.CodeIDEBadge) {
	if session == nil || unitID == 0 {
		return
	}
	key := codeBlockKey(session, unitID)
	a.ideBridgeMu.Lock()
	if meta, ok := a.ideSessions[key]; ok {
		meta.badge = badge
		a.ideSessions[key] = meta
	}
	a.ideBridgeMu.Unlock()

	for _, el := range session.columns {
		if el != nil {
			el.SetCodeIDEBadge(unitID, badge)
		}
	}
}

// syncIDEBadgesToElement applies all active external IDE badges for session onto
// a newly created/split page.Element so read-only locks and status pills stay
// consistent across every split pane.
func (a *AppState) syncIDEBadgesToElement(session *sheetSession, el *page.Element) {
	if a == nil || session == nil || el == nil {
		return
	}
	sheetKey := sheetName(session.page)
	a.ideBridgeMu.Lock()
	mgr := a.ideBridge
	var active []ideSessionMeta
	for k, m := range a.ideSessions {
		if k.SheetKey == sheetKey || m.pageID == session.page {
			active = append(active, m)
		}
	}
	a.ideBridgeMu.Unlock()

	for _, m := range active {
		if m.unitID == 0 {
			continue
		}
		if m.enginePtr != session.engine || m.engineGen != session.engineGen {
			continue
		}
		badge := m.badge
		if mgr != nil {
			if info, ok := mgr.Session(m.id); ok {
				if derived, valid := badgeStateForSession(info); valid {
					badge = derived
				}
			}
		}
		if session.diskMissing || session.diskConflict {
			badge.State = page.CodeIDEConflict
			if badge.IDEName == "" {
				badge.IDEName = m.ideName
			}
		}
		if badge.State != page.CodeIDEIdle || !badge.PulseUntil.IsZero() {
			el.SetCodeIDEBadge(m.unitID, badge)
		}
	}
}

func (a *AppState) firstElementForSession(session *sheetSession) (*page.Element, workspace.ColumnID, bool) {
	if session == nil {
		return nil, 0, false
	}
	if a.Workspace != nil {
		if frontCol, ok := a.Workspace.Front(); ok {
			if el, exists := session.columns[frontCol]; exists && el != nil {
				return el, frontCol, true
			}
		}
	}
	for col, el := range session.columns {
		if el != nil {
			return el, col, true
		}
	}
	return nil, 0, false
}

func (a *AppState) ideMetaForBlock(key idebridge.BlockKey) (ideSessionMeta, bool) {
	a.ideBridgeMu.Lock()
	defer a.ideBridgeMu.Unlock()
	m, ok := a.ideSessions[key]
	return m, ok
}

func engineMatchesIDE(session *sheetSession, meta ideSessionMeta) bool {
	if session == nil || session.engine == nil || meta.enginePtr == nil {
		return false
	}
	return session.engine == meta.enginePtr && session.engineGen == meta.engineGen
}

// replaceCodeBlockInEngine replaces the inner text of code block unitID directly
// on eng when no live page.Element is mounted (e.g. after closing the last tab).
func (a *AppState) replaceCodeBlockInEngine(eng *engine.Engine, unitID doc.ID, newCode string) bool {
	if a == nil || eng == nil || unitID == 0 {
		return false
	}
	snap := eng.Snapshot()
	if snap == nil {
		return false
	}
	n, ok := snap.Node(unitID)
	if !ok || n.Kind() != profile.Code || n.NumSlots() == 0 || !n.Slot(0).IsInline() {
		return false
	}
	newCode = strings.ReplaceAll(newCode, "\r\n", "\n")
	newCode = strings.ReplaceAll(newCode, "\r", "\n")
	curCode := n.Slot(0).Content().Flat()
	if curCode == newCode {
		return true
	}

	a.nextView++
	viewID := a.nextView
	eng.OpenView(viewID)
	defer eng.CloseView(viewID)

	now := time.Now()
	slot := doc.SlotRef{Node: unitID, Slot: 0}
	startCaret := doc.CaretAt(doc.At(slot, 0))
	endCaret := doc.CaretAt(doc.At(slot, len(curCode)))
	if len(curCode) > 0 {
		if _, err := eng.Do(viewID, vocab.Input{
			Intent: vocab.Place{Stop: endCaret, Anchor: &startCaret, Extend: true, Clicks: 1},
			At:     now,
		}); err != nil {
			return false
		}
	} else {
		if _, err := eng.Do(viewID, vocab.Input{
			Intent: vocab.Place{Stop: startCaret, Clicks: 1},
			At:     now,
		}); err != nil {
			return false
		}
	}

	var err error
	if newCode == "" {
		_, err = eng.Do(viewID, vocab.Input{
			Intent: vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward},
			At:     now,
			Class:  doc.OriginPaste,
		})
	} else {
		_, err = eng.Do(viewID, vocab.Input{
			Intent: vocab.Paste{Text: newCode},
			At:     now,
			Class:  doc.OriginPaste,
		})
	}
	return err == nil
}

func (a *AppState) applyCodeBlockEdit(session *sheetSession, el *page.Element, unitID doc.ID, newCode string) bool {
	if el != nil {
		return el.ReplaceCodeBlockContent(unitID, newCode)
	}
	return a.replaceCodeBlockInEngine(session.engine, unitID, newCode)
}

func (a *AppState) authoritativeIDEBadge(mgr *idebridge.Manager, id idebridge.SessionID, fallbackIDEName string, session *sheetSession) (page.CodeIDEBadge, bool) {
	if mgr != nil {
		if info, ok := mgr.Session(id); ok {
			if badge, valid := badgeStateForSession(info); valid {
				if session != nil && (session.diskMissing || session.diskConflict) {
					badge.State = page.CodeIDEConflict
				}
				return badge, true
			}
		}
	}
	if session != nil && (session.diskMissing || session.diskConflict) {
		return page.CodeIDEBadge{
			State:   page.CodeIDEConflict,
			IDEName: fallbackIDEName,
		}, true
	}
	return page.CodeIDEBadge{
		State:   page.CodeIDESynced,
		IDEName: fallbackIDEName,
	}, true
}

func (a *AppState) applyIDEBridgeStateChange(info idebridge.SessionInfo) {
	session, unitID, ok := a.sessionAndUnitForBlock(info.Key)
	if !ok {
		return
	}
	meta, hasMeta := a.ideMetaForBlock(info.Key)
	if hasMeta && meta.id != info.ID {
		return
	}
	mgr := a.currentIDEBridge()
	if mgr != nil {
		if curInfo, exists := mgr.Session(info.ID); exists {
			info = curInfo
		}
	}
	badge, valid := badgeStateForSession(info)
	if !valid {
		return
	}
	if session.diskMissing || session.diskConflict || (hasMeta && !engineMatchesIDE(session, meta)) {
		badge.State = page.CodeIDEConflict
	}
	a.setSessionCodeBadge(session, unitID, badge)
}

func (a *AppState) applyIDEBridgeSync(id idebridge.SessionID, key idebridge.BlockKey, newCode string) {
	mgr := a.currentIDEBridge()
	meta, hasMeta := a.ideMetaForBlock(key)
	if !hasMeta || meta.id != id {
		return
	}
	session, unitID, ok := a.sessionAndUnitForBlock(key)
	if !ok {
		if mgr != nil {
			mgr.KeepTempFile(id)
			mgr.MarkConflict(id)
		}
		return
	}
	if !engineMatchesIDE(session, meta) {
		if mgr != nil {
			mgr.KeepTempFile(id)
			mgr.MarkConflict(id)
		}
		a.setSessionCodeBadge(session, unitID, page.CodeIDEBadge{
			State:   page.CodeIDEConflict,
			IDEName: meta.ideName,
		})
		return
	}
	if session.diskMissing || session.diskConflict {
		if mgr != nil {
			if session.diskMissing {
				mgr.KeepTempFile(id)
			}
			mgr.MarkConflict(id)
		}
	}

	el, _, _ := a.firstElementForSession(session)
	applied := a.applyCodeBlockEdit(session, el, unitID, newCode)
	if !applied {
		if mgr != nil {
			mgr.KeepTempFile(id)
			mgr.MarkConflict(id)
		}
		a.setSessionCodeBadge(session, unitID, page.CodeIDEBadge{
			State:   page.CodeIDEConflict,
			IDEName: meta.ideName,
		})
		return
	}

	a.trackOpenSession(session)
	if a.isDiskSession(session) {
		session.diskDirty = true
		a.markSessionDirty(session)
	}
	a.save()

	if badge, valid := a.authoritativeIDEBadge(mgr, id, meta.ideName, session); valid {
		a.setSessionCodeBadge(session, unitID, badge)
	}
}

func (a *AppState) applyIDEBridgeClose(id idebridge.SessionID, key idebridge.BlockKey, finalCode string, returnFocus bool, closeErr error) {
	mgr := a.currentIDEBridge()
	var (
		meta    ideSessionMeta
		hasMeta bool
	)
	a.ideBridgeMu.Lock()
	if cur, ok := a.ideSessions[key]; ok && cur.id == id {
		meta = cur
		hasMeta = true
		delete(a.ideSessions, key)
	}
	a.ideBridgeMu.Unlock()

	session, unitID, ok := a.sessionAndUnitForBlock(key)
	if !ok || !hasMeta {
		if mgr != nil {
			mgr.KeepTempFile(id)
			_ = mgr.FinalizeSession(id, false)
		}
		return
	}

	// Reject applying edits when the engine was replaced (e.g. Source-mode
	// reparse or external reload) so shifted doc.IDs are never overwritten.
	if !engineMatchesIDE(session, meta) {
		if mgr != nil {
			mgr.KeepTempFile(id)
			_ = mgr.FinalizeSession(id, false)
		}
		a.setSessionCodeBadge(session, unitID, page.CodeIDEBadge{
			State:   page.CodeIDEConflict,
			IDEName: meta.ideName,
		})
		return
	}

	el, fallbackCol, hasFallbackCol := a.firstElementForSession(session)
	persistedOK := false
	if closeErr == nil {
		if a.applyCodeBlockEdit(session, el, unitID, finalCode) {
			a.trackOpenSession(session)
			if a.isDiskSession(session) {
				session.diskDirty = true
				a.markSessionDirty(session)
				if err := a.saveDiskSession(session); err == nil {
					persistedOK = true
				}
			} else {
				a.markSessionDirty(session)
				a.save()
				persistedOK = true
			}
		}
	}

	if mgr != nil {
		if !persistedOK {
			mgr.KeepTempFile(id)
		}
		_ = mgr.FinalizeSession(id, persistedOK)
	}

	// Now that the IDE session has finished and persisted, allow clean closed
	// engines with no open tabs to evict normally.
	if len(session.columns) == 0 && !a.hasActiveIDESession(session) {
		a.save()
		if session.evictEngine() {
			delete(a.openSessions, session.page)
			delete(a.dirtySessions, session.page)
		}
	}

	if !persistedOK {
		a.setSessionCodeBadge(session, unitID, page.CodeIDEBadge{
			State:   page.CodeIDEConflict,
			IDEName: meta.ideName,
		})
		return
	}

	a.setSessionCodeBadge(session, unitID, page.CodeIDEBadge{
		State:      page.CodeIDEBack,
		IDEName:    meta.ideName,
		PulseUntil: time.Now().Add(codeIDEPulseDuration),
	})

	if !a.closing.Load() {
		closedGen := meta.gen
		tmr := time.AfterFunc(codeIDEBackDuration, func() {
			if a.closing.Load() {
				return
			}
			a.pushIDEEvent(ideBridgeEvent{
				kind: ideEventClearBack,
				key:  key,
				gen:  closedGen,
			})
		})
		a.ideBridgeMu.Lock()
		if a.ideClearTimers == nil {
			a.ideClearTimers = map[idebridge.BlockKey]*time.Timer{}
		}
		if prev := a.ideClearTimers[key]; prev != nil {
			prev.Stop()
		}
		a.ideClearTimers[key] = tmr
		a.ideBridgeMu.Unlock()
	}

	if returnFocus && !a.closing.Load() {
		_ = idebridge.ReactivateHostApp()
		if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
			a.mainWindow.Restore()
			a.mainWindow.Focus()
		}
		var (
			targetCol    workspace.ColumnID
			hasTargetCol bool
			targetEl     *page.Element
		)
		if meta.hasOriginCol && a.Workspace != nil {
			if pageID, exists := a.Workspace.ColumnPage(meta.originCol); exists && pageID == session.page {
				targetCol = meta.originCol
				hasTargetCol = true
				targetEl = session.columns[meta.originCol]
			}
		}
		if !hasTargetCol && hasFallbackCol {
			targetCol = fallbackCol
			hasTargetCol = true
			targetEl = el
		}
		if hasTargetCol && a.Workspace != nil {
			_ = a.Workspace.Focus(targetCol)
			if a.Shell != nil {
				a.Shell.ShowDesk()
			}
			a.selectMounted()
		}
		if targetEl == nil && hasTargetCol {
			targetEl = session.columns[targetCol]
		}
		if targetEl != nil {
			targetEl.ScrollToUnit(unitID)
		}
	}
}

func (a *AppState) applyIDEBridgeClearBack(key idebridge.BlockKey, closedGen uint64) {
	a.ideBridgeMu.Lock()
	cur, active := a.ideSessions[key]
	delete(a.ideClearTimers, key)
	a.ideBridgeMu.Unlock()
	if active && cur.gen != closedGen {
		return
	}
	if s, uid, ok := a.sessionAndUnitForBlock(key); ok {
		a.setSessionCodeBadge(s, uid, page.CodeIDEBadge{State: page.CodeIDEIdle})
	}
}

func (a *AppState) activeCodeBlockOnDesk() (*sheetSession, *page.Element, doc.ID, bool) {
	if a == nil || a.Shell == nil || !a.Shell.OnDesk() {
		return nil, nil, 0, false
	}
	sess, _, ok := a.activeSession()
	if !ok || sess == nil {
		return nil, nil, 0, false
	}
	el := a.frontEditor()
	if el == nil {
		return nil, nil, 0, false
	}
	uid, _, _, ok := el.ActiveCodeBlock()
	if !ok {
		return nil, nil, 0, false
	}
	return sess, el, uid, true
}

func extractCodeBlockInfo(session *sheetSession, el *page.Element, unitID doc.ID) (id doc.ID, lang, code string, blockIdx, line int, ok bool) {
	if session == nil || session.engine == nil {
		return 0, "", "", 0, 1, false
	}
	if unitID == 0 {
		if el == nil {
			return 0, "", "", 0, 1, false
		}
		uid, l, c, found := el.ActiveCodeBlock()
		if !found {
			return 0, "", "", 0, 1, false
		}
		unitID, lang, code = uid, l, c
	}
	snap := session.engine.Snapshot()
	if snap == nil {
		return 0, "", "", 0, 1, false
	}
	node, exists := snap.Node(unitID)
	if !exists || node.Kind() != profile.Code {
		return 0, "", "", 0, 1, false
	}
	if lang == "" {
		lang = profile.CodeLanguage(profile.CodeInfo(node))
		if idx := strings.IndexByte(lang, '{'); idx > 0 {
			lang = lang[:idx]
		}
	}
	if code == "" && node.NumSlots() > 0 && node.Slot(0).IsInline() {
		code = node.Slot(0).Content().Flat()
	}

	// Compute 0-based code block index for deterministic temp filenames.
	blockIdx = 0
	if root := snap.Root(); root != nil && root.NumSlots() > 0 {
		for _, ch := range root.Slot(0).Children() {
			if ch == nil || ch.Kind() != profile.Code {
				continue
			}
			if ch.ID() == unitID {
				break
			}
			blockIdx++
		}
	}

	// Compute 1-based caret line within the code block when caret is inside it.
	line = 1
	if el != nil && el.Editor != nil {
		sel := el.Editor.Selection()
		if sel.Kind == doc.SelectText && sel.Head.Pos.Node == unitID {
			off := min(max(sel.Head.Pos.Offset, 0), len(code))
			line = strings.Count(code[:off], "\n") + 1
		}
	}
	return unitID, lang, code, blockIdx, line, true
}

func (a *AppState) originColumnForElement(session *sheetSession, el *page.Element) (workspace.ColumnID, bool) {
	if session == nil {
		return 0, false
	}
	if el != nil {
		for col, cur := range session.columns {
			if cur == el {
				return col, true
			}
		}
	}
	if a != nil && a.Workspace != nil {
		if frontCol, ok := a.Workspace.Front(); ok {
			if pageID, exists := a.Workspace.ColumnPage(frontCol); exists && pageID == session.page {
				return frontCol, true
			}
		}
		for _, c := range a.Workspace.Columns() {
			if c.Page.ID == session.page {
				return c.ID, true
			}
		}
	}
	return 0, false
}

// openCodeBlockInIDE launches the configured external IDE for unitID (or the
// caret's active code block when unitID == 0).
func (a *AppState) openCodeBlockInIDE(session *sheetSession, el *page.Element, unitID doc.ID) error {
	if a == nil || session == nil {
		return nil
	}
	uid, lang, code, blockIdx, line, ok := extractCodeBlockInfo(session, el, unitID)
	if !ok {
		return nil
	}
	cfg := a.Product.ExternalIDE.Normalized()
	_, _, displayName, found := idebridge.DetectCommand(cfg.ExternalIDEPreset, cfg.ExternalIDECommand)
	if !found {
		if a.Notices != nil {
			a.Notices.Post(Notice{
				ID:    "ide.notconfigured",
				Kind:  NoticeWarning,
				Title: locales.CodeIDENotConfigured(),
			})
		}
		return idebridge.ErrCommandNotFound
	}

	key := codeBlockKey(session, uid)
	noteTitle := session.Title()
	if noteTitle == "" && session.diskPath != "" {
		noteTitle = strings.TrimSuffix(filepath.Base(session.diskPath), filepath.Ext(session.diskPath))
	}

	originCol, hasOriginCol := a.originColumnForElement(session, el)
	openingBadge := page.CodeIDEBadge{
		State:   page.CodeIDEOpening,
		IDEName: displayName,
	}
	a.setSessionCodeBadge(session, uid, openingBadge)

	mgr := a.ensureIDEBridge()
	info, err := mgr.Open(idebridge.OpenRequest{
		SheetKey:    key.SheetKey,
		UnitID:      key.UnitID,
		NoteTitle:   noteTitle,
		BlockIndex:  blockIdx,
		Language:    lang,
		Code:        code,
		Line:        line,
		Preset:      cfg.ExternalIDEPreset,
		CustomCmd:   cfg.ExternalIDECommand,
		ReturnFocus: cfg.ExternalIDEReturnFocus,
	})
	if err != nil {
		a.setSessionCodeBadge(session, uid, page.CodeIDEBadge{State: page.CodeIDEIdle})
		if a.Notices != nil {
			if errors.Is(err, idebridge.ErrCommandNotFound) ||
				errors.Is(err, idebridge.ErrInvalidTemplate) ||
				errors.Is(err, idebridge.ErrMissingFilePlaceholder) {
				a.Notices.Post(Notice{
					ID:    "ide.notconfigured",
					Kind:  NoticeWarning,
					Title: locales.CodeIDENotConfigured(),
				})
			} else {
				a.fail(locales.CodeIDENotConfigured(), err)
			}
		}
		return err
	}

	initialBadge := openingBadge
	if derived, valid := badgeStateForSession(info); valid {
		initialBadge = derived
	}
	a.ideBridgeMu.Lock()
	if a.ideSessions == nil {
		a.ideSessions = map[idebridge.BlockKey]ideSessionMeta{}
	}
	if cur, exists := a.ideSessions[key]; !exists || cur.id != info.ID {
		a.ideGen++
		a.ideSessions[key] = ideSessionMeta{
			id:           info.ID,
			key:          key,
			pageID:       session.page,
			unitID:       uid,
			ideName:      info.IDEName,
			gen:          a.ideGen,
			enginePtr:    session.engine,
			engineGen:    session.engineGen,
			originCol:    originCol,
			hasOriginCol: hasOriginCol,
			badge:        initialBadge,
		}
	}
	a.ideBridgeMu.Unlock()
	a.setSessionCodeBadge(session, uid, initialBadge)
	return nil
}

func codeIDEPillMenuItems(mgr *idebridge.Manager, info idebridge.SessionInfo) []*mygo.MenuItem {
	ideName := info.IDEName
	if strings.TrimSpace(ideName) == "" {
		ideName = locales.ExternalIDEApp()
	}
	items := make([]*mygo.MenuItem, 0, 4)
	if strings.TrimSpace(info.MacAppName) != "" {
		items = append(items, &mygo.MenuItem{
			Label: locales.CodeIDEBringForward(ideName),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = mgr.BringIDEForward(info.ID) }()
			},
		})
	}
	items = append(items,
		&mygo.MenuItem{
			Label: locales.CodeIDEPullNow(),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _, _, _ = mgr.PullNow(info.ID) }()
			},
		},
		mygo.Separator(),
		&mygo.MenuItem{
			Label: locales.CodeIDEEndSession(),
			Click: func(*mygo.MenuItem, *mygo.Window) {
				go func() { _ = mgr.EndSession(info.ID) }()
			},
		},
	)
	return items
}

func (a *AppState) handleCodeIDEPillClick(session *sheetSession, unitID doc.ID) {
	if a == nil || session == nil || unitID == 0 {
		return
	}
	mgr := a.currentIDEBridge()
	if mgr == nil {
		return
	}
	key := codeBlockKey(session, unitID)
	info, ok := mgr.SessionForBlock(key)
	if !ok {
		return
	}
	menu := mygo.NewMenu(codeIDEPillMenuItems(mgr, info))
	if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		menu.Popup(a.mainWindow)
	}
}

// markIDEBridgeEngineReplaced marks any active external IDE sessions on session
// whose originating engine no longer matches session.engine as conflicted and
// preserves their temp files for recovery.
func (a *AppState) markIDEBridgeEngineReplaced(session *sheetSession) {
	if a == nil || session == nil {
		return
	}
	a.ideBridgeMu.Lock()
	mgr := a.ideBridge
	if mgr == nil || len(a.ideSessions) == 0 {
		a.ideBridgeMu.Unlock()
		return
	}
	sheetKey := sheetName(session.page)
	var stale []ideSessionMeta
	for k, m := range a.ideSessions {
		if (k.SheetKey == sheetKey || m.pageID == session.page) && !engineMatchesIDE(session, m) {
			stale = append(stale, m)
		}
	}
	a.ideBridgeMu.Unlock()

	for _, m := range stale {
		mgr.KeepTempFile(m.id)
		mgr.MarkConflict(m.id)
	}
}

// notifyIDEBridgeDiskEvent marks active external IDE sessions on session as
// conflicted (and preserves temp files if the host note was deleted).
func (a *AppState) notifyIDEBridgeDiskEvent(session *sheetSession) {
	if a == nil || session == nil {
		return
	}
	a.ideBridgeMu.Lock()
	mgr := a.ideBridge
	if mgr == nil || len(a.ideSessions) == 0 {
		a.ideBridgeMu.Unlock()
		return
	}
	sheetKey := sheetName(session.page)
	var ids []idebridge.SessionID
	for k, m := range a.ideSessions {
		if k.SheetKey == sheetKey {
			ids = append(ids, m.id)
		}
	}
	a.ideBridgeMu.Unlock()

	for _, id := range ids {
		if session.diskMissing {
			mgr.KeepTempFile(id)
			mgr.MarkConflict(id)
		} else if session.diskConflict {
			mgr.MarkConflict(id)
		}
	}
}
