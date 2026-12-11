package window

import (
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo/ui"
)

func TestFloatingBrowserPlacementAndIdleIsolation(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			return &mockWebSession{ephemeral: ephemeral}, nil
		},
	}
	a.Shell.ShowDesk()
	open := func() (*browserPane, *mockWebSession) {
		t.Helper()
		id, err := a.OpenBrowser("", true)
		if err != nil {
			t.Fatal(err)
		}
		bp := a.browsers[id]
		bp.setMode(browserModeWeb) // Blank in-memory session; no navigation.
		return bp, bp.webSession.(*mockWebSession)
	}
	main, mainWS := open()
	moving, ws := open()
	var col workspace.ColumnID
	for _, column := range a.Workspace.Columns() {
		if column.Page.ID == moving.pageID {
			col = column.ID
		}
	}
	first := ui.Rect{X: 80, Y: 90, W: 512, H: 256}
	a.frameGen = 10
	main.frameRect, moving.frameRect = first, first
	main.frameSeenGen, moving.frameSeenGen = a.frameGen, a.frameGen
	a.reconcileWebOverlays(nil)
	fp, err := a.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	if moving.webSession != ws || moving.frameRect != (ui.Rect{}) || !ws.mediaSuspended {
		t.Fatal("move must retain the web session but retire the old host's geometry and media")
	}
	second := ui.Rect{X: 5, Y: 75, W: 400, H: 350}
	moving.frameRect = second
	a.reconcileFloatingBrowser(nil, fp)
	if ws.mediaSuspended || len(ws.placements) == 0 || ws.placements[len(ws.placements)-1].w != float64(second.W) {
		t.Fatal("floating view did not use its own geometry")
	}
	placed := len(ws.placements)
	a.Shell.ShowGraph()
	a.frameGen++
	a.reconcileWebOverlays(nil)
	a.reconcileFloatingBrowser(nil, fp)
	if len(ws.placements) != placed || ws.mediaSuspended || !mainWS.mediaSuspended {
		t.Fatal("a main-window overlay or an unchanged float frame disturbed the float")
	}
	a.Shell.CloseGraph()
	main.frameSeenGen = a.frameGen
	a.reconcileWebOverlays(nil)
	if mainWS.mediaSuspended {
		t.Fatal("expected the Desk session to be visible before closing its host")
	}
	a.closeDeskBrowserHosts(nil)
	if !mainWS.mediaSuspended || main.frameRect != (ui.Rect{}) || ws.mediaSuspended || len(ws.placements) != placed {
		t.Fatal("closing the Desk must retire only its own browser hosts")
	}
	now := time.Now().Add(2 * a.browserIdleCutoff())
	a.sweepIdleWebSessions(now)
	if ws.closed || !mainWS.closed {
		t.Fatal("idle sweep must spare only the visible float")
	}
	fp.palette = true
	a.reconcileFloatingBrowser(nil, fp)
	if !ws.mediaSuspended || ws.placements[len(ws.placements)-1].visible {
		t.Fatal("the float's palette must hide and suspend its own browser")
	}
	if err := a.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	moving.frameRect, moving.frameSeenGen = first, a.frameGen
	a.reconcileWebOverlays(nil)
	last := ws.placements[len(ws.placements)-1]
	if ws.closed || ws.mediaSuspended || !last.visible || last.w != float64(first.W) || len(ws.loadedURLs) != 0 || a.browsers[moving.pageID] != moving {
		t.Fatal("docking must restore the same live browser at Desk coordinates without reloading")
	}
}

func TestDirectFloatingLiteBrowserRetainsReaderOnDock(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	front, hadFront := a.Workspace.Front()
	id, err := a.openFloatingBrowser("")
	if err != nil {
		t.Fatal(err)
	}
	fp, bp := a.floatingForPage(id), a.browsers[id]
	if col, ok := a.Workspace.Front(); col != front || ok != hadFront || fp == nil || bp == nil {
		t.Fatal("a directly opened float must not disturb the Desk")
	}
	// In-memory article; no network, persistent browser state or native views.
	bp.page = &litebrowser.Page{Title: "Fixture", Markdown: strings.Repeat("Reader fixture.\n\n", 128)}
	bp.addressInput = "unfinished search"
	frame := shell.PaneFrame{Width: 800, Height: 400, Theme: a.Shell.Settings.Semantic()}
	draw := ui.NewTester(func(c *ui.Context) { a.renderFloatingBrowser(c, fp, frame) }, int(frame.Width), int(frame.Height))
	draw.Frame()
	reader := bp.readerEl
	if reader == nil {
		t.Fatal("float did not render the Lite reader")
	}
	reader.RestoreScroll(160)
	draw.Frame()
	before := reader.ScrollY()
	if before <= 0 {
		t.Fatal("fixture reader was not scrolled")
	}
	if err := a.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	ui.NewTester(func(c *ui.Context) {
		a.browserPaneView(c, shell.Page{ID: sheetName(id), Column: columnName(fp.tab.ColumnID)}, frame)
	}, int(frame.Width), int(frame.Height)).Frame()
	if bp.readerEl != reader || reader.ScrollY() != before || bp.addressInput != "unfinished search" || bp.webSession != nil {
		t.Fatal("docking replaced or reset the Lite reader or the unfinished address")
	}
}

func TestFloatingBrowserPopupPanelAndDraftStayWithOrigin(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	polls := 0
	a.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) { return &mockWebSession{ephemeral: ephemeral}, nil },
		getAuthPanelState: func() (webhost.AuthPanelState, error) {
			polls++
			return webhost.AuthPanelState{}, nil
		},
	}
	id, err := a.openFloatingBrowser("")
	if err != nil {
		t.Fatal(err)
	}
	fp, origin := a.floatingForPage(id), a.browsers[id]
	origin.privateMode = true
	origin.setMode(browserModeWeb)
	ws := origin.webSession.(*mockWebSession)
	const url = "https://fixture.invalid/new-tab"
	ws.popupURL, ws.snap.PendingPopupURL = url, url
	a.reconcileFloatingBrowser(nil, fp)
	var child *browserPane
	for other, bp := range a.browsers {
		if other != id {
			child = bp
		}
	}
	if child == nil || a.floatingForPage(child.pageID) == nil || child.mode != browserModeWeb || !child.privateMode || !child.webSessionEphemeral || child.currentURL() != url {
		t.Fatal("popup did not open directly as a private floating Web session")
	}
	a.openBookmarkPopoverForPane(origin)
	a.bookmarkPopover.title = "unfinished draft"
	a.openBookmarkPopoverForPane(child)
	if !a.bookmarkPopoverOpenFor(fp) || a.bookmarkPopover.title != "unfinished draft" {
		t.Fatal("another browser discarded the origin's bookmark draft")
	}
	origin.waitingAuthPanel, a.authPanelActive, a.authPanelWaitingPane = true, true, id
	a.pollAuthPanel(nil)
	a.reconcileFloatingBrowser(nil, a.floatingForPage(child.pageID))
	if polls != 0 || !origin.waitingAuthPanel {
		t.Fatal("an unrelated window polled the panel")
	}
	a.reconcileFloatingBrowser(nil, fp)
	if polls != 1 || origin.waitingAuthPanel {
		t.Fatal("origin did not finish polling its closed panel without a Desk frame")
	}
}
