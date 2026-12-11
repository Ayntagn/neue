package window

import (
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func (a *AppState) renderFloatingBrowser(c *ui.Context, fp *floatingPane, frame shell.PaneFrame) {
	if bp := a.browsers[fp.tab.SheetID]; bp != nil && a.ownsFloating(fp) {
		a.renderBrowserPane(c, bp, columnName(fp.tab.ColumnID), frame)
		if a.bookmarkPopoverOpenFor(fp) {
			a.drawBookmarkPopover(c, frame.Theme, components.MotionEnabled(c, a.Shell.Appearance.Motion))
		}
	}
}

func (a *AppState) reconcileFloatingBrowser(c *ui.Context, fp *floatingPane) {
	bp := a.browsers[fp.tab.SheetID]
	if bp == nil || !a.ownsFloating(fp) {
		return
	}
	hidden := c != nil && c.WindowHidden()
	a.reconcileBrowserSession(c, bp, fp.win, !hidden && !fp.palette && !a.bookmarkPopoverOpenFor(fp))
	a.pollAuthPanelFor(c, fp)
}

func (a *AppState) browserWindow(id workspace.PageID) *mygo.Window {
	if fp := a.floatingForPage(id); fp != nil {
		return fp.win
	}
	return a.mainWindow
}

// The Desk can close while other native windows keep the application alive.
func (a *AppState) closeDeskBrowserHosts(win *mygo.Window) {
	for id, bp := range a.browsers {
		if bp.webSession != nil && bp.hostWindow == win && a.floatingForPage(id) == nil {
			a.floatingBrowserHostChanged(id, nil)
		}
	}
}

func (a *AppState) floatingBrowserHostChanged(id workspace.PageID, win *mygo.Window) {
	bp := a.browsers[id]
	if bp == nil {
		return
	}
	if reader := bp.readerEl; reader != nil {
		reader.RestoreScroll(reader.ScrollY())
	}
	bp.mu.Lock()
	bp.hostGeneration++
	bp.frameRect, bp.drawnRect, bp.drawnClip = ui.Rect{}, ui.Rect{}, ui.Rect{}
	bp.frameSeenGen = 0
	bp.lastActive = time.Now()
	bp.mu.Unlock()
	if bp.webSession != nil {
		bp.bindWebSession(win)
		a.scheduleBrowserIdleSweep()
	}
}

// bindWebSession retires the old window's rectangle and suspends playback until
// the new host measures its own content. It never changes navigation or storage.
func (bp *browserPane) bindWebSession(win *mygo.Window) {
	bp.placeWebSession(webPlacement{})
	var handle uint64
	if win != nil {
		handle = uint64(win.NativeHandle())
	}
	bp.hostWindow = win
	err := bp.webSession.SetHostWindow(handle)
	bp.hostBound = err == nil && (handle != 0 || win == nil && !bp.app.nativeUI.Load())
}

type webPlacement struct {
	rect, clip ui.Rect
	visible    bool
	dark       bool
	bgRGB      uint32
}

// clipBrowserRect maps the painted, ancestor-clipped portion of a host into
// its transformed window coordinates. An as-yet unpainted box uses its bounds.
func clipBrowserRect(bounds, painted, clip ui.Rect) ui.Rect {
	if painted.W <= 0 || painted.H <= 0 {
		return bounds
	}
	left, top := max(clip.X, painted.X), max(clip.Y, painted.Y)
	right, bottom := min(clip.X+clip.W, painted.X+painted.W), min(clip.Y+clip.H, painted.Y+painted.H)
	sx, sy := bounds.W/painted.W, bounds.H/painted.H
	return ui.Rect{X: bounds.X + (left-painted.X)*sx, Y: bounds.Y + (top-painted.Y)*sy,
		W: max(0, right-left) * sx, H: max(0, bottom-top) * sy}
}

func (bp *browserPane) placeWebSession(p webPlacement) {
	if bp.placed && bp.placement == p {
		return
	}
	r, clip := p.rect, p.clip
	ws := bp.webSession
	if err := ws.SetPlacement(float64(r.X), float64(r.Y), float64(r.W), float64(r.H),
		float64(clip.X), float64(clip.Y), float64(clip.W), float64(clip.H), p.visible, p.dark, p.bgRGB); err != nil {
		// Native attachment failed closed. Retry the explicit window on its next frame.
		bp.placed, bp.hostBound = false, false
		bp.placement = webPlacement{}
		return
	}
	if !bp.placed || p.visible != bp.placement.visible {
		_ = ws.SetMediaSuspended(!p.visible)
	}
	bp.placement, bp.placed = p, true
}
