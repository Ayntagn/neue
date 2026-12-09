package shell

import (
	"errors"
	"os"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// The Desk Quick Switcher (⌘P) and Quick Create in Folder (⌘⇧N) share a single
// top-center floating palette. It renders on frame 0 with a 120ms ease-out
// fade + 4px downward slide, runs a 0ms synchronous fast lane for title/path/
// folder matches + creation targets, and appends a 120ms debounced "In text"
// content lane strictly below fast-lane rows so late results never shift the
// highlighted row.

const (
	switchClosed       = 3
	switchNear         = 3
	switchSheets       = 8
	switchFound        = 12
	switchFolders      = 3
	switchOnDeskLimit  = 5
	switchRecentLimit  = 8
	switchContentLimit = 6
	switchRecalled     = 8
	switchMaxVisible   = 9
	switchContentPause = 120 * time.Millisecond
	switchShrinkHold   = 80 * time.Millisecond
	switchFlashTTL     = 2500 * time.Millisecond
)

type switchMode uint8

const (
	switchModeOpen switchMode = iota
	switchModeCreate
	switchModePickFolder
)

type switchRowKind uint8

const (
	switchRowSheet switchRowKind = iota
	switchRowFolder
	switchRowCreate
	switchRowSearchField
)

// The switcher's localized section titles.
var (
	listOnDesk  = locales.SwitchOnDesk
	listClosed  = locales.SwitchClosed
	listChanged = locales.SwitchChanged
	listFound   = locales.SwitchFound
	listFolders = locales.SwitcherSectionFolders
	listRecent  = locales.SwitcherSectionRecent
	listInText  = locales.SwitcherSectionInText
)

// switchState holds the Desk switcher's state between frames.
type switchState struct {
	open          bool
	focus         bool
	composing     bool
	liveComposing bool
	committed     bool

	mode         switchMode
	prevMode     switchMode
	scope        *FolderTarget
	pendingQuery string
	pendingTitle string

	// grown is 0..1 open progress as last drawn (drives backdrop & dock fade).
	grown    float32
	seedOpen bool

	// shownHeight is the rendered list height; shrinkAt holds the taller height
	// for switchShrinkHold before snapping down to avoid jitter.
	shownHeight float32
	shrinkAt    time.Time

	query         string
	lastQuery     string
	skipSlashOnce string
	inputHandle   ui.Handle

	at         int
	selectedID string
	reveal     bool

	// pointer tracks cursor motion over the palette so hover only updates
	// selection on genuine pointer movement, never when rows shift.
	pointer ui.Point
	pointed bool

	// Fast-lane cached rows.
	rows        []switchRow
	rowsFor     string
	rowsAt      uint64
	listed      bool
	total       int
	folderTotal int

	// Append-only debounced content lane ("In text").
	contentGen    uint64
	contentQuery  string
	contentRev    uint64
	contentScope  *FolderTarget
	contentTyped  time.Time
	contentReady  bool
	contentRows   []switchRow
	contentResult <-chan switchContentResult

	// Stale-note flash notice when a chosen file disappeared from disk.
	flashMsg   string
	flashUntil time.Time

	// seen / closed track sheets that left the desk during this session.
	seen, closed []string
}

// switchRow represents one selectable row in the Quick Switcher.
type switchRow struct {
	id         string
	kind       switchRowKind
	section    string
	column     string
	paneID     string
	tabIdx     int
	tabCount   int
	number     int
	sheet      SheetItem
	group      GroupItem
	folder     *FolderTarget
	titleSpans []query.Span
	line       string
	path       []string
	front      bool
	openOnDesk bool
	closedNote bool

	// Create-row fields.
	createTitle    string
	createTarget   FolderTarget
	badgeNewFolder bool
	badgeFuzzy     bool

	// Escape-hatch search query for Field.
	searchQuery string
}

// OpenSwitcher opens the Desk Quick Switcher (⌘P) over the Desk (even when
// empty) or from the Field, selecting the first column other than the one in
// front when multiple sheets are open.
func (s *State) OpenSwitcher() bool {
	if s == nil {
		return false
	}
	sw := &s.desk.switcher
	sw.open = true
	sw.focus = true
	sw.composing = false
	sw.liveComposing = false
	sw.committed = false
	sw.mode = switchModeOpen
	sw.prevMode = switchModeOpen
	sw.scope = nil
	sw.pendingQuery, sw.pendingTitle = "", ""
	sw.grown, sw.seedOpen = 0, true
	sw.query = ""
	sw.lastQuery = ""
	sw.skipSlashOnce = ""
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.shownHeight = 0
	sw.shrinkAt = time.Time{}
	sw.listed = false
	sw.invalidateContent()
	sw.flashMsg = ""
	sw.flashUntil = time.Time{}

	rows := s.switchRows()
	for i, row := range rows {
		if !row.front {
			sw.at = i
			sw.selectedID = row.id
			break
		}
	}
	if sw.selectedID == "" && len(rows) > 0 {
		sw.selectedID = rows[0].id
	}
	return true
}

// OpenQuickCreate opens the Quick Switcher in create mode (⌘⇧N) with the
// target folder chip pre-filled and the Create row pinned at the top.
func (s *State) OpenQuickCreate() bool {
	if s == nil {
		return false
	}
	sw := &s.desk.switcher
	sw.open = true
	sw.focus = true
	sw.composing = false
	sw.liveComposing = false
	sw.committed = false
	sw.mode = switchModeCreate
	sw.prevMode = switchModeCreate
	sw.pendingQuery, sw.pendingTitle = "", ""
	sw.grown, sw.seedOpen = 0, true
	sw.query = ""
	sw.lastQuery = ""
	sw.skipSlashOnce = ""
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.shownHeight = 0
	sw.shrinkAt = time.Time{}
	sw.listed = false
	sw.invalidateContent()
	sw.flashMsg = ""
	sw.flashUntil = time.Time{}

	sw.scope = nil
	if ql := s.quickLib(); ql != nil {
		target := ql.DefaultCreateTarget()
		if target.GroupID != "" || target.Display != "" || target.VaultRoot != "" {
			tCopy := target
			sw.scope = &tCopy
		}
	}
	rows := s.switchRows()
	if len(rows) > 0 {
		sw.at = 0
		sw.selectedID = rows[0].id
	}
	return true
}

// CloseSwitcher dismisses the switcher if it is open.
func (s *State) CloseSwitcher() {
	s.closeSwitcher()
}

// closeSwitcher puts the switcher away and restores keyboard focus to the
// front sheet when on the desk.
func (s *State) closeSwitcher() {
	if s == nil || !s.desk.switcher.open {
		return
	}
	sw := &s.desk.switcher
	sw.open = false
	sw.composing = false
	sw.liveComposing = false
	sw.invalidateContent()
	sw.flashMsg = ""
	if s.OnDesk() {
		s.desk.claim = s.ActiveColumn
	}
}

// switchEscape handles Escape while the switcher is open: steps back from
// folder-picker mode without dismissing the palette, or closes the palette.
func (s *State) switchEscape() {
	sw := &s.desk.switcher
	if !sw.open || sw.composing || sw.liveComposing {
		return
	}
	if sw.mode == switchModePickFolder {
		sw.mode = sw.prevMode
		sw.query, sw.lastQuery = sw.pendingQuery, sw.pendingQuery
		sw.pendingQuery, sw.pendingTitle = "", ""
		sw.invalidateContent()
		sw.listed = false
		sw.focus = true
		sw.reveal = true
		sw.at = 0
		sw.selectedID = ""
		return
	}
	s.closeSwitcher()
}

// noteClosed records sheets that left the desk since the last frame.
func (s *State) noteClosed() {
	sw := &s.desk.switcher
	if slices.EqualFunc(sw.seen, s.Open, func(id string, p Page) bool { return id == p.ID }) {
		return
	}
	for _, id := range sw.seen {
		if !slices.ContainsFunc(s.Open, func(p Page) bool { return p.ID == id }) {
			sw.closed = slices.DeleteFunc(sw.closed, func(c string) bool { return c == id })
			sw.closed = slices.Insert(sw.closed, 0, id)
		}
	}
	sw.closed = sw.closed[:min(len(sw.closed), switchRecalled)]
	sw.seen = sw.seen[:0]
	for _, p := range s.Open {
		sw.seen = append(sw.seen, p.ID)
	}
}

// enterPickFolder switches the palette into folder-picker mode while
// preserving the user's pending note title.
func (s *State) enterPickFolder() {
	sw := &s.desk.switcher
	if sw.mode == switchModePickFolder {
		return
	}
	sw.prevMode = sw.mode
	sw.pendingQuery = sw.query
	sw.pendingTitle = sw.pendingQuery
	if ql := s.quickLib(); ql != nil {
		sw.pendingTitle = ql.ResolveCreateTarget(sw.pendingQuery, sw.scope).Title
	}
	sw.mode = switchModePickFolder
	sw.query = ""
	sw.lastQuery = ""
	sw.listed = false
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.focus = true
	sw.invalidateContent()
}

// applyPickedFolder commits a folder selected in folder-picker mode and
// returns to the previous mode with the pending title intact.
func (s *State) applyPickedFolder(target FolderTarget) {
	sw := &s.desk.switcher
	tCopy := target
	sw.scope = &tCopy
	sw.mode = sw.prevMode
	sw.query, sw.lastQuery = sw.pendingTitle, sw.pendingTitle
	sw.pendingQuery, sw.pendingTitle = "", ""
	sw.listed = false
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.focus = true
	sw.invalidateContent()
}

// setScopeFolder scopes the switcher to target and clears the query input.
func (s *State) setScopeFolder(target FolderTarget) {
	sw := &s.desk.switcher
	tCopy := target
	sw.scope = &tCopy
	sw.query = ""
	sw.lastQuery = ""
	sw.listed = false
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.focus = true
	sw.invalidateContent()
}

// popScopeParent moves the active folder scope up one directory level, or
// clears the scope chip when already at a vault root or SQLite group.
func (s *State) popScopeParent() bool {
	sw := &s.desk.switcher
	if sw.scope == nil {
		return false
	}
	cur := *sw.scope
	rel := strings.Trim(cur.RelPath, "/")
	if rel != "" && cur.VaultRoot != "" {
		parentRel := path.Dir(rel)
		if parentRel == "." || parentRel == "/" {
			parentRel = ""
		}
		next := FolderTarget{
			VaultRoot: cur.VaultRoot,
			VaultName: cur.VaultName,
			RelPath:   parentRel,
		}
		if parentRel == "" {
			next.GroupID = VaultFolderGroupID(cur.VaultRoot, "")
			next.Name = cur.VaultName
			if next.Name == "" {
				next.Name = locales.FileTreeVaultRoot()
			}
			next.Display = next.Name
		} else {
			next.GroupID = VaultFolderGroupID(cur.VaultRoot, parentRel)
			next.Name = path.Base(parentRel)
			next.Display = strings.ReplaceAll(parentRel, "/", " / ")
		}
		sw.scope = &next
	} else {
		sw.scope = nil
	}
	sw.listed = false
	sw.at = 0
	sw.selectedID = ""
	sw.reveal = true
	sw.invalidateContent()
	return true
}

// tryPromoteTrailingSlash checks whether the user just typed a trailing "/"
// after an exact existing folder prefix and promotes it to the active chip.
func (s *State) tryPromoteTrailingSlash() {
	sw := &s.desk.switcher
	if sw.mode == switchModePickFolder || !strings.HasSuffix(sw.query, "/") {
		return
	}
	trimmed := strings.TrimSpace(sw.query)
	if trimmed == "" || trimmed == "/" || strings.HasPrefix(trimmed, "$") || strings.HasPrefix(trimmed, "#") {
		return
	}
	if sw.skipSlashOnce == sw.query {
		return
	}
	ql := s.quickLib()
	if ql == nil {
		return
	}
	// Resolve with a dummy leaf title to check if the folder prefix is exact.
	res := ql.ResolveCreateTarget(trimmed+"_", sw.scope)
	if res.ExactFolder && !res.NewFolder && (res.Target.GroupID != "" || res.Target.Display != "") {
		tCopy := res.Target
		sw.scope = &tCopy
		sw.query = ""
		sw.lastQuery = ""
		sw.listed = false
		sw.at = 0
		sw.selectedID = ""
		sw.reveal = true
		sw.invalidateContent()
	}
}

// switchTo is kept as a thin compatibility wrapper around switchExecute.
func (s *State) switchTo(row switchRow, beside bool) {
	mode := OpenInPlace
	if beside {
		mode = OpenBeside
	}
	s.switchExecute(row, mode)
}

// switchExecute performs the chosen row's action with the requested open mode.
func (s *State) switchExecute(row switchRow, mode OpenMode) {
	sw := &s.desk.switcher
	if !sw.open || sw.committed {
		return
	}
	ql := s.quickLib()

	switch row.kind {
	case switchRowSearchField:
		sw.committed = true
		q := row.searchQuery
		s.closeSwitcher()
		s.ShowField()
		s.SetFieldQuery(q)
		return

	case switchRowFolder:
		if sw.mode == switchModePickFolder {
			if row.folder != nil {
				s.applyPickedFolder(*row.folder)
			}
			return
		}
		if mode == OpenNewTab && ql != nil && row.folder != nil {
			sw.committed = true
			ql.RevealFolder(*row.folder)
			s.closeSwitcher()
			return
		}
		if row.folder != nil {
			s.setScopeFolder(*row.folder)
			return
		}
		// Fallback when QuickLibrary is absent (legacy mock Library).
		sw.committed = true
		s.closeSwitcher()
		s.ShowField()
		s.SetFieldQuery((&query.Condition{Key: mustKey("in"), Value: row.group.ScopeValue()}).String())
		return

	case switchRowCreate:
		if ql == nil {
			return
		}
		sw.committed = true
		title := strings.TrimSpace(row.createTitle)
		if title == "" {
			title = locales.Untitled()
		}
		if _, err := ql.CreateNoteAt(row.createTarget, title, mode); err != nil {
			sw.committed = false
			sw.flashMsg = switchCreateError(err)
			sw.flashUntil = time.Now().Add(switchFlashTTL)
			return
		}
		s.closeSwitcher()
		s.ShowDesk()
		return

	case switchRowSheet:
		sw.committed = true
		// If already open on the Desk, handle pane/tab focus or split directly.
		if row.column != "" {
			switch mode {
			case OpenBeside:
				if s.SplitColumnID != nil {
					s.SplitColumnID(row.column)
				}
			default:
				if row.paneID != "" && row.tabCount > 1 {
					if leaf := s.desk.compose.root.FindLeaf(workspacePaneID(row.paneID)); leaf != nil && row.tabIdx >= 0 && row.tabIdx < len(leaf.Tabs) {
						leaf.ActiveTab = row.tabIdx
						s.notifyTreeChanged()
					}
				}
				if s.SelectColumn != nil {
					s.SelectColumn(row.column)
				} else {
					for _, p := range s.Open {
						if p.Column == row.column {
							s.focusDeskPage(p)
							break
						}
					}
				}
			}
			s.closeSwitcher()
			s.ShowDesk()
			return
		}
		// Not currently open on the Desk: open via QuickLibrary (or fallback).
		if ql != nil {
			if ok := ql.OpenSheetMode(row.sheet.ID, mode); !ok {
				// Stale/deleted file: flash localized warning and refresh list.
				sw.committed = false
				sw.flashMsg = locales.SwitcherRowGone()
				sw.flashUntil = time.Now().Add(switchFlashTTL)
				sw.listed = false
				sw.invalidateContent()
				return
			}
			s.closeSwitcher()
			s.ShowDesk()
			return
		}
		if s.Library != nil {
			s.Library.OpenSheet(row.sheet.ID, mode == OpenBeside)
		}
		s.closeSwitcher()
		s.ShowDesk()
	}
}

// switchForceCreate handles ⇧Enter: creates a note immediately even when
// matching notes exist.
func (s *State) switchForceCreate(mode OpenMode) {
	sw := &s.desk.switcher
	if !sw.open || sw.committed {
		return
	}
	ql := s.quickLib()
	if ql == nil {
		return
	}
	raw := strings.TrimSpace(sw.query)
	res := ql.ResolveCreateTarget(raw, sw.scope)
	title := strings.TrimSpace(res.Title)
	if title == "" {
		title = locales.Untitled()
	}
	target := res.Target
	if target.GroupID == "" && target.Display == "" && target.VaultRoot == "" {
		target = ql.DefaultCreateTarget()
	}
	sw.committed = true
	if _, err := ql.CreateNoteAt(target, title, mode); err != nil {
		sw.committed = false
		sw.flashMsg = switchCreateError(err)
		sw.flashUntil = time.Now().Add(switchFlashTTL)
		return
	}
	s.closeSwitcher()
	s.ShowDesk()
}

func switchCreateError(err error) string {
	switch {
	case errors.Is(err, os.ErrExist):
		return locales.FileTreeErrExists()
	case errors.Is(err, vault.ErrFolderNameHidden):
		return locales.FileTreeErrHidden()
	case errors.Is(err, vault.ErrFolderNameTooLong):
		return locales.FileTreeErrTooLong()
	case errors.Is(err, vault.ErrFolderNameEmpty), errors.Is(err, vault.ErrFolderNameInvalid):
		return locales.FileTreeErrInvalidChars()
	case errors.Is(err, os.ErrNotExist), errors.Is(err, vault.ErrFolderSymlink), errors.Is(err, vault.ErrFolderOutsideRoot):
		return locales.FileTreeErrFolderOpFailed()
	default:
		return locales.CouldntCreateSheet()
	}
}

func (sw *switchState) invalidateContent() {
	sw.contentGen++
	sw.contentQuery = ""
	sw.contentTyped = time.Time{}
	sw.contentReady = false
	sw.contentRows = nil
	sw.contentResult = nil
}

func (s *State) updateSwitchQuery(text string) {
	sw := &s.desk.switcher
	sw.query = text
	if sw.lastQuery == text {
		return
	}
	sw.lastQuery = text
	sw.selectedID, sw.at = "", 0
	sw.reveal, sw.listed = true, false
	sw.invalidateContent()
	s.tryPromoteTrailingSlash()
}

// switchKey handles keyboard navigation and execution inside the switcher's
// text input, respecting IME composition and preventing double-commits.
func (s *State) switchKey(k ui.TextKey) bool {
	sw := &s.desk.switcher
	if sw.composing || sw.liveComposing {
		return false
	}
	if sw.committed {
		return k.Key == ui.KeyEnter || k.Key == ui.KeyTab
	}
	if !sw.open {
		return false
	}
	live := k.Text()
	s.updateSwitchQuery(live)
	defer func() {
		if sw.query != live {
			k.SetText(sw.query)
		}
	}()
	rows := s.switchRows()
	s.reconcileSwitchSelection(rows)

	switch {
	case k.Key == ui.KeyEscape && k.Mods == 0:
		s.switchEscape()
		return true
	case (k.Key == ui.KeyDown || k.Key == ui.KeyUp) && k.Mods == 0:
		if len(rows) > 0 {
			step := 1
			if k.Key == ui.KeyUp {
				step = -1
			}
			sw.at = (sw.at + step + len(rows)) % len(rows)
			sw.selectedID = rows[sw.at].id
			sw.reveal = true
		}
		return true

	case k.Key == ui.KeyBackspace && k.Mods == 0 && sw.query == "" && sw.scope != nil && sw.mode != switchModePickFolder:
		return s.popScopeParent()

	case k.Key == ui.KeyTab && k.Mods == 0:
		if sw.mode == switchModePickFolder {
			if sw.at >= 0 && sw.at < len(rows) && rows[sw.at].folder != nil {
				s.applyPickedFolder(*rows[sw.at].folder)
			}
			return true
		}
		if sw.at >= 0 && sw.at < len(rows) {
			row := rows[sw.at]
			switch row.kind {
			case switchRowFolder:
				if row.folder != nil {
					s.setScopeFolder(*row.folder)
					return true
				}
			case switchRowCreate:
				s.enterPickFolder()
				return true
			case switchRowSheet:
				if sw.mode == switchModeCreate {
					s.enterPickFolder()
					return true
				}
				if ft, ok := s.folderTargetForSheet(row); ok {
					s.setScopeFolder(ft)
					return true
				}
			}
		}
		if s.quickLib() != nil {
			s.enterPickFolder()
			return true
		}
		return true

	case k.Key == ui.KeyEnter:
		if sw.mode == switchModePickFolder {
			if sw.at >= 0 && sw.at < len(rows) && rows[sw.at].folder != nil {
				s.applyPickedFolder(*rows[sw.at].folder)
			}
			return true
		}
		if k.Mods == ui.Shift {
			s.switchForceCreate(OpenInPlace)
			return true
		}
		if k.Mods&(ui.Cmd|ui.Super) != 0 && k.Mods&ui.Alt != 0 {
			if sw.at >= 0 && sw.at < len(rows) {
				s.switchExecute(rows[sw.at], OpenBeside)
			}
			return true
		}
		if k.Mods&(ui.Cmd|ui.Super) != 0 && k.Mods&ui.Shift == 0 {
			if sw.at >= 0 && sw.at < len(rows) {
				s.switchExecute(rows[sw.at], OpenNewTab)
			}
			return true
		}
		if k.Mods == 0 {
			if sw.at >= 0 && sw.at < len(rows) {
				s.switchExecute(rows[sw.at], OpenInPlace)
			}
			return true
		}
	}
	return false
}

// folderTargetForSheet derives a FolderTarget for a sheet row's parent folder
// when Tab is pressed on a note row in ⌘P.
func (s *State) folderTargetForSheet(row switchRow) (FolderTarget, bool) {
	if row.folder != nil {
		return *row.folder, true
	}
	if s.Library == nil {
		return FolderTarget{}, false
	}
	gid := row.group.ID
	if gid == "" && row.sheet.ID != "" {
		gid = s.Library.SheetGroup(row.sheet.ID)
	}
	if gid == "" {
		return FolderTarget{}, false
	}
	g := row.group
	if g.ID == "" {
		var ok bool
		g, ok = s.Library.Group(gid)
		if !ok {
			return FolderTarget{}, false
		}
	}
	ft := FolderTarget{
		GroupID:   g.ID,
		VaultRoot: g.VaultRoot,
		VaultName: g.VaultName,
		RelPath:   g.RelPath,
		Name:      g.Title(),
		Display:   g.Title(),
		NoteCount: g.Count,
	}
	if g.VaultRoot != "" && g.RelPath != "" {
		ft.Display = strings.ReplaceAll(g.RelPath, "/", " / ")
	}
	return ft, true
}
