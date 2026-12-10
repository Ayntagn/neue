package shell

import (
	"math"
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	// paneDragDistance and paneDragHold define the activation threshold for
	// pane and tab drags: 4pt movement or 150ms hold.
	paneDragDistance float32 = 4
	paneDragHold             = 150 * time.Millisecond

	// siblingSeamHalf is half of the 24pt outer edge band between sibling panes
	// that triggers sibling reorder (ZoneBefore / ZoneAfter).
	siblingSeamHalf float32 = 12
	// landingLineWidth and landingLineInset are the 2pt accent landing line
	// width and 24pt top/bottom insets.
	landingLineWidth float32 = 2
	landingLineInset float32 = 24
	// dropHighlightRadius is the corner radius of drop preview highlights.
	dropHighlightRadius float32 = 10
	// splitEdgeBand is the 25% edge band on each side of a target pane
	// (leaving the center 50% for ZoneStackTab).
	splitEdgeBand float32 = 0.25
	// stripContainerEdgeBand is the 12pt outer top/bottom edge band of a
	// DeskPaneStrip container that splits the whole sliding strip vertically.
	stripContainerEdgeBand float32 = 12

	// dragSourceDim is the opacity applied to the source pane/tab while dragging.
	dragSourceDim float32 = 0.55
	// dragGhostOffsetX and dragGhostOffsetY offset the floating drag ghost pill
	// from the pointer cursor.
	dragGhostOffsetX float32 = 12
	dragGhostOffsetY float32 = 8
)

type paneGeometry struct {
	ID              workspace.PaneID
	Rect            ui.Rect
	HasLeftSibling  bool
	HasRightSibling bool
	TabCount        int
	StripID         workspace.PaneID
}

type dropTarget struct {
	DstPane    workspace.PaneID
	Zone       workspace.DropZone
	Preview    ui.Rect
	IsLine     bool
	TabReorder bool
	ReorderTo  int
}

type paneDragState struct {
	pending    bool
	active     bool
	external   bool
	externalID string
	srcPane    workspace.PaneID
	tabIdx     int
	singleTab  bool
	title      string
	icon       components.IconName
	startX     float32
	startY     float32
	curX       float32
	curY       float32
	hasCursor  bool
	startAt    time.Time
	target     dropTarget
}

// DeskDragActive reports whether a Desk pane, tab, or external sheet drag
// session is actively underway.
func (s *State) DeskDragActive() bool {
	return s != nil && s.desk.drag.active
}

func (s *State) noteDeskControl(r ui.Rect) {
	if s == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	s.desk.compose.controlRects = append(s.desk.compose.controlRects, r)
}

func (s *State) isDeskControlAt(x, y float32) bool {
	if s == nil {
		return false
	}
	for _, r := range s.desk.compose.controlRects {
		if pointInRect(x, y, r) {
			return true
		}
	}
	return false
}

func (s *State) noteWindowDragRect(r ui.Rect) {
	if s == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	s.desk.compose.windowDragRects = append(s.desk.compose.windowDragRects, r)
}

func (s *State) beginPaneDrag(srcPane workspace.PaneID, tabIdx int, singleTab bool, x, y float32, at time.Time) {
	title := ""
	icon := components.IconFileText
	if leaf := s.desk.compose.root.FindLeaf(srcPane); leaf != nil {
		var page Page
		var ok bool
		if singleTab && tabIdx >= 0 && tabIdx < len(leaf.Tabs) {
			page, ok = leaf.Tabs[tabIdx], true
		} else {
			page, ok = leaf.Active()
		}
		if ok {
			title = page.Title
			icon = s.pageDragIcon(page)
		}
	}
	s.beginPaneDragWithMeta(srcPane, tabIdx, singleTab, title, icon, x, y, at)
}

func (s *State) beginPaneDragWithMeta(srcPane workspace.PaneID, tabIdx int, singleTab bool, title string, icon components.IconName, x, y float32, at time.Time) {
	if icon == "" {
		icon = components.IconFileText
	}
	s.desk.drag = paneDragState{
		pending:   true,
		srcPane:   srcPane,
		tabIdx:    tabIdx,
		singleTab: singleTab,
		title:     title,
		icon:      icon,
		startX:    x,
		startY:    y,
		curX:      x,
		curY:      y,
		hasCursor: true,
		startAt:   at,
	}
}

func (s *State) updatePaneDrag(x, y float32, now time.Time) {
	d := &s.desk.drag
	if (!d.pending && !d.active) || d.external {
		return
	}
	d.curX, d.curY = x, y
	d.hasCursor = true
	if !d.active {
		dist := float32(math.Hypot(float64(x-d.startX), float64(y-d.startY)))
		if dist >= paneDragDistance || (!d.startAt.IsZero() && now.Sub(d.startAt) >= paneDragHold) {
			d.active = true
		}
	}
	if d.active {
		d.target = s.resolveDeskDropTarget(d.srcPane, d.tabIdx, d.singleTab, x, y)
	}
}

func (s *State) tickPaneDragHold(c *ui.Context) {
	d := &s.desk.drag
	if !d.pending || d.external {
		return
	}
	if !d.active {
		if left := paneDragHold - c.Now().Sub(d.startAt); left > 0 {
			c.After(left)
			return
		}
		d.active = true
	}
	if d.active {
		d.target = s.resolveDeskDropTarget(d.srcPane, d.tabIdx, d.singleTab, d.curX, d.curY)
	}
}

func (s *State) cancelPaneDrag() bool {
	if !s.desk.drag.pending && !s.desk.drag.active {
		return false
	}
	if s.desk.drag.active {
		s.desk.compose.suppressTabClick = true
	}
	s.desk.drag = paneDragState{}
	return true
}

func (s *State) finishPaneDrag(canceled bool) bool {
	d := s.desk.drag
	s.desk.drag = paneDragState{}
	if !d.active {
		return false
	}
	s.desk.compose.suppressTabClick = true
	if canceled {
		return false
	}
	t := d.target
	if t.TabReorder && d.singleTab && d.srcPane == t.DstPane {
		return s.ReorderDeskTab(d.srcPane, d.tabIdx, t.ReorderTo)
	}
	if t.Zone == workspace.ZoneNone || t.DstPane == "" {
		return false
	}
	if d.singleTab {
		return s.MoveDeskTab(d.srcPane, d.tabIdx, t.DstPane, t.Zone)
	}
	return s.MoveDeskPane(d.srcPane, t.DstPane, t.Zone)
}

// BeginExternalSheetDrag starts a cross-window sheet drag (e.g. from the
// Floating File Tree window) that drives the Desk's 5-zone drop overlay and
// floating drag ghost pill.
func (s *State) BeginExternalSheetDrag(sheetID, title string) {
	if s == nil || sheetID == "" {
		return
	}
	if title == "" {
		if sh, ok := s.shownSheet(sheetID); ok {
			title = sheetTitle(sh)
		}
	}
	s.desk.drag = paneDragState{
		active:     true,
		external:   true,
		externalID: sheetID,
		title:      title,
		icon:       components.IconFileText,
	}
}

// UpdateExternalSheetDrag updates the cursor position in Desk coordinates
// during an external sheet drag and computes the exact 5-zone drop target
// (including tab stacking when hovering a pane's title pill or tab strip).
func (s *State) UpdateExternalSheetDrag(deskX, deskY float32) {
	if s == nil || !s.desk.drag.active || !s.desk.drag.external {
		return
	}
	d := &s.desk.drag
	d.curX, d.curY = deskX, deskY
	d.hasCursor = true
	d.target = s.resolveExternalDropTarget(deskX, deskY)
}

// CommitExternalSheetDrag drops the externally dragged sheet into the active
// drop target via DropDeskSheet and clears drag state.
func (s *State) CommitExternalSheetDrag() bool {
	return s.CommitExternalSheetDragResolved(nil)
}

// CommitExternalSheetDragResolved resolves the workspace page ID before using
// it to place the sheet in the pane and zone calculated by the preview.
func (s *State) CommitExternalSheetDragResolved(resolve func(string) string) bool {
	if s == nil || !s.desk.drag.active || !s.desk.drag.external {
		return false
	}
	d := s.desk.drag
	s.desk.drag = paneDragState{}
	if d.target.Zone == workspace.ZoneNone {
		return false
	}
	if resolve != nil {
		d.externalID = resolve(d.externalID)
		if d.externalID == "" {
			return false
		}
	}
	if d.target.DstPane == "" && len(s.Open) == 0 {
		if s.Library != nil {
			s.Library.OpenSheet(d.externalID, false)
			s.ShowDesk()
			return true
		}
		ok := s.DropDeskSheet(d.externalID, "", d.target.Zone)
		if ok {
			s.ShowDesk()
		}
		return ok
	}
	ok := s.DropDeskSheet(d.externalID, d.target.DstPane, d.target.Zone)
	if ok && !s.OnDesk() {
		s.ShowDesk()
	}
	return ok
}

// CancelExternalSheetDrag cancels any active external sheet drag cleanly.
func (s *State) CancelExternalSheetDrag() {
	if s == nil || !s.desk.drag.external {
		return
	}
	s.desk.drag = paneDragState{}
}

func (s *State) resolveExternalDropTarget(px, py float32) dropTarget {
	if len(s.desk.compose.leafRects) == 0 {
		vp := s.desk.viewport
		if vp.W > 0 && vp.H > 0 && pointInRect(px, py, ui.Rect{W: vp.W, H: vp.H}) {
			return dropTarget{
				Zone:    workspace.ZoneStackTab,
				Preview: ui.Rect{W: vp.W, H: vp.H},
			}
		}
		return dropTarget{}
	}
	return s.resolveDeskDropTarget("", -1, false, px, py)
}

func (s *State) paneAtPoint(x, y float32) (paneGeometry, bool) {
	for _, g := range s.desk.compose.leafRects {
		if pointInRect(x, y, g.Rect) {
			return g, true
		}
	}
	return paneGeometry{}, false
}

func pointInRect(x, y float32, r ui.Rect) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

func (s *State) resolveDeskDropTarget(srcPane workspace.PaneID, tabIdx int, singleTab bool, px, py float32) dropTarget {
	// Check intra-pane tab strip reordering first when dragging a single tab.
	if singleTab && srcPane != "" {
		if rects := s.desk.compose.tabRects[srcPane]; len(rects) > 1 {
			for idx, tr := range rects {
				if pointInRect(px, py, tr) && idx != tabIdx {
					lineX := tr.X
					if idx > tabIdx {
						lineX = tr.X + tr.W
					}
					return dropTarget{
						DstPane:    srcPane,
						Zone:       workspace.ZoneBefore,
						Preview:    ui.Rect{X: lineX - landingLineWidth/2, Y: tr.Y + 4, W: landingLineWidth, H: max(0, tr.H-8)},
						IsLine:     true,
						TabReorder: true,
						ReorderTo:  idx,
					}
				}
			}
		}
	}

	// Hovering over another pane's title pill or tab strip stacks directly onto it.
	for id, tr := range s.desk.compose.titleRects {
		if id != srcPane && pointInRect(px, py, tr) {
			if g, ok := s.desk.compose.leafRects[id]; ok {
				return dropTarget{DstPane: id, Zone: workspace.ZoneStackTab, Preview: g.Rect}
			}
		}
	}
	for id, sr := range s.desk.compose.tabStripRects {
		if id != srcPane && pointInRect(px, py, sr) {
			if g, ok := s.desk.compose.leafRects[id]; ok {
				return dropTarget{DstPane: id, Zone: workspace.ZoneStackTab, Preview: g.Rect}
			}
		}
	}

	// Outer top/bottom 12pt edge of a sliding strip splits the entire strip
	// vertically (so users can dock a fixed pane above/below the whole strip
	// without losing horizontal sliding).
	for stripID, sr := range s.desk.compose.stripRects {
		if !pointInRect(px, py, sr) || sr.W <= 2*siblingSeamHalf || sr.H <= 2*stripContainerEdgeBand {
			continue
		}
		if px-sr.X <= siblingSeamHalf || (sr.X+sr.W)-px <= siblingSeamHalf {
			continue
		}
		if py-sr.Y <= stripContainerEdgeBand {
			return dropTarget{
				DstPane: stripID,
				Zone:    workspace.ZoneSplitTop,
				Preview: ui.Rect{X: sr.X, Y: sr.Y, W: sr.W, H: sr.H / 2},
			}
		}
		if (sr.Y+sr.H)-py <= stripContainerEdgeBand {
			return dropTarget{
				DstPane: stripID,
				Zone:    workspace.ZoneSplitBottom,
				Preview: ui.Rect{X: sr.X, Y: sr.Y + sr.H/2, W: sr.W, H: sr.H / 2},
			}
		}
	}

	target, ok := s.paneAtPoint(px, py)
	if !ok {
		return dropTarget{}
	}
	return resolveDropTargetForPane(target, len(s.desk.compose.leafRects), srcPane, singleTab, px, py)
}

func resolveDropTargetForPane(target paneGeometry, leafCount int, srcPane workspace.PaneID, singleTab bool, px, py float32) dropTarget {
	r := target.Rect
	if r.W <= 0 || r.H <= 0 {
		return dropTarget{}
	}
	samePane := srcPane != "" && srcPane == target.ID
	if samePane && (!singleTab || target.TabCount <= 1) {
		return dropTarget{}
	}

	// Outer 12pt edge -> 2pt accent landingLine:
	// - between sibling panes: sibling reorder (ZoneBefore / ZoneAfter)
	// - dragging a tab out of a stacked pane: detach to a sliding column
	// - dragging an external sheet to the outer edge of a single pane: slide in
	if (!samePane && (leafCount > 1 || srcPane == "")) || (samePane && singleTab && target.TabCount > 1) {
		if target.HasLeftSibling && px-r.X <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneBefore,
				Preview: ui.Rect{X: r.X - landingLineWidth/2, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
		if target.HasRightSibling && (r.X+r.W)-px <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneAfter,
				Preview: ui.Rect{X: r.X + r.W - landingLineWidth/2, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
		if !target.HasLeftSibling && px-r.X <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneBefore,
				Preview: ui.Rect{X: r.X + 1, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
		if !target.HasRightSibling && (r.X+r.W)-px <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneAfter,
				Preview: ui.Rect{X: r.X + r.W - landingLineWidth - 1, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
	}

	// Target pane 25% Left/Right/Top/Bottom edge bands -> split half preview.
	u := (px - r.X) / r.W
	v := (py - r.Y) / r.H
	inLeft, inRight := u < splitEdgeBand, u > 1-splitEdgeBand
	inTop, inBottom := v < splitEdgeBand, v > 1-splitEdgeBand
	if inLeft || inRight || inTop || inBottom {
		dxEdge := min(u, 1-u)
		dyEdge := min(v, 1-v)
		if dxEdge <= dyEdge {
			if inLeft {
				return dropTarget{DstPane: target.ID, Zone: workspace.ZoneSplitLeft, Preview: ui.Rect{X: r.X, Y: r.Y, W: r.W / 2, H: r.H}}
			}
			return dropTarget{DstPane: target.ID, Zone: workspace.ZoneSplitRight, Preview: ui.Rect{X: r.X + r.W/2, Y: r.Y, W: r.W / 2, H: r.H}}
		}
		if inTop {
			return dropTarget{DstPane: target.ID, Zone: workspace.ZoneSplitTop, Preview: ui.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H / 2}}
		}
		return dropTarget{DstPane: target.ID, Zone: workspace.ZoneSplitBottom, Preview: ui.Rect{X: r.X, Y: r.Y + r.H/2, W: r.W, H: r.H / 2}}
	}

	// Center 50% region -> tab stack.
	if samePane {
		return dropTarget{}
	}
	return dropTarget{DstPane: target.ID, Zone: workspace.ZoneStackTab, Preview: r}
}

// observeDeskDrag hooks Alt-drag initiation and pointer release across the desk.
func (s *State) observeDeskDrag(area ui.Element) {
	area.ObserveInput(func(ev ui.InputEvent) {
		switch ev.Kind {
		case ui.InputPointerDown:
			if ev.Button == 0 && ev.Mods&ui.Alt != 0 && ev.Mods&(ui.Cmd|ui.Super|ui.Ctrl) == 0 && !s.desk.drag.pending && !s.desk.drag.active && !s.isDeskControlAt(ev.X, ev.Y) {
				if g, ok := s.paneAtPoint(ev.X, ev.Y); ok {
					s.beginPaneDrag(g.ID, -1, false, ev.X, ev.Y, ev.Time)
				}
			}
		case ui.InputPointerMove:
			if (s.desk.drag.pending || s.desk.drag.active) && !s.desk.drag.external {
				s.updatePaneDrag(ev.X, ev.Y, ev.Time)
			}
		case ui.InputPointerUp:
			if (s.desk.drag.pending || s.desk.drag.active) && !s.desk.drag.external {
				s.updatePaneDrag(ev.X, ev.Y, ev.Time)
				s.finishPaneDrag(ev.Canceled)
			}
		}
	})
}

// deskDragCaptureOverlay absorbs pointer events while an internal pane/tab drag
// is active so ⌥-drag never selects editor text underneath and the cursor stays
// CursorGrabbing everywhere over the desk.
func (s *State) deskDragCaptureOverlay(c *ui.Context) {
	if !s.desk.drag.active || s.desk.drag.external {
		return
	}
	cap := ui.Box(c).Key("desk-drag-capture").Absolute().Top(0).Left(0).Right(0).Bottom(0).
		ZIndex(9).Cursor(ui.CursorGrabbing)
	cap.HandleInput(func(ev ui.InputEvent) bool {
		switch ev.Kind {
		case ui.InputPointerDown:
			return true
		case ui.InputPointerMove:
			s.updatePaneDrag(ev.X, ev.Y, ev.Time)
			return true
		case ui.InputPointerUp:
			s.updatePaneDrag(ev.X, ev.Y, ev.Time)
			s.finishPaneDrag(ev.Canceled)
			return true
		}
		return false
	})
}

// deskDragGhost paints the floating drag ghost pill at cursor (+12, +8) DIP,
// clamped inside the desk viewport.
func (s *State) deskDragGhost(c *ui.Context, semantic theme.Theme, w, h, k float32) {
	d := &s.desk.drag
	if !d.active || !d.hasCursor {
		return
	}
	title := d.title
	if title == "" {
		title = locales.Untitled()
	}
	icon := d.icon
	if icon == "" {
		icon = components.IconFileText
	}
	maxW := float32(220) * k
	pillH := float32(30) * k
	margin := float32(8) * k
	x := d.curX + dragGhostOffsetX*k
	y := d.curY + dragGhostOffsetY*k
	if w > 0 {
		x = max(margin, min(x, max(margin, w-maxW-margin)))
	}
	if h > 0 {
		y = max(margin, min(y, max(margin, h-pillH-margin)))
	}
	pill := ui.Row(c).Key("desk-drag-ghost").Absolute().
		Left(x).Top(y).Height(pillH).MaxWidth(maxW).
		PaddingX(10*k).Gap(6*k).AlignItems(ui.Center).
		Radius(8*k).
		Background(semantic.Surface.Elevated).
		Border(1, semantic.Border.Default).
		Shadow(0, 6*k, 18*k, 0, ui.RGBA(0, 0, 0, 0.16)).
		Opacity(0.92).ZIndex(20).IgnoreInput(true).
		Label(title)
	pill.Children(func() {
		ui.Icon(c, icon.SVG()).FontSize(14 * k).TextColor(semantic.Icon.Default).Shrink(0)
		components.CenteredLabel(c, title, theme.TextSmall, semantic.Text.Default).MaxWidth(176 * k)
	})
}

// deskDropOverlay draws the active drop landingLine (90ms) or 5-zone
// dropHighlight (Accent 12% fill + 1.5 DIP Accent border).
func (s *State) deskDropOverlay(c *ui.Context, semantic theme.Theme, target dropTarget, animate bool) {
	shown := float32(0)
	if target.Zone != workspace.ZoneNone && target.Preview.W > 0 && target.Preview.H > 0 {
		shown = 1
	}
	overlay := ui.Box(c).Key("desk-drop-overlay").Absolute().Top(0).Left(0).Right(0).Bottom(0).IgnoreInput(true).ZIndex(10)
	dur := components.MotionNormal
	if target.IsLine {
		dur = components.MotionQuick
	}
	alpha := shown
	if animate {
		alpha = components.Follow(overlay, "drop-alpha", shown, dur)
	}
	if shown <= 0.001 && alpha <= 0.001 {
		return
	}
	r := target.Preview
	overlay.Children(func() {
		if target.IsLine {
			ui.Box(c).Key("desk-landing-line").Absolute().Left(r.X).Top(r.Y).Width(r.W).Height(r.H).
				Radius(r.W / 2).Background(semantic.Accent.Foreground.Alpha(alpha)).
				IgnoreInput(true).Label(locales.DeskDropLandingLine())
			return
		}
		inset := float32(4)
		hr := ui.Rect{
			X: r.X + inset,
			Y: r.Y + inset,
			W: max(0, r.W-2*inset),
			H: max(0, r.H-2*inset),
		}
		ui.Box(c).Key("desk-drop-highlight").Absolute().Left(hr.X).Top(hr.Y).Width(hr.W).Height(hr.H).
			Radius(dropHighlightRadius).
			Background(semantic.Accent.Foreground.Alpha(0.12*alpha)).
			Border(1.5, semantic.Accent.Foreground.Alpha(alpha)).
			IgnoreInput(true).Label(locales.DeskDropHighlight())
	})
}

// deskShortcuts handles 2D desk keyboard shortcuts on the Desk:
// ⌘⇧\ (Split Down), ⌘\ (Split Right), ⌃Tab / ⌃⇧Tab (Cycle Tab Stack),
// and ⌃⌘←→↑↓ (Focus Pane Direction, avoiding collision with editor ⌘⌥↑/↓).
func (s *State) deskShortcuts(c *ui.Context) {
	if !s.OnDesk() || s.Typing() || s.desk.switcher.open {
		return
	}
	switch {
	case c.Shortcut(ui.Cmd|ui.Shift, ui.KeyBackslash):
		s.SplitActiveVertical()
	case c.Shortcut(ui.Cmd, ui.KeyBackslash):
		s.SplitActiveHorizontal()
	case c.Shortcut(ui.Ctrl|ui.Shift, ui.KeyTab):
		s.CycleDeskTab("", -1)
	case c.Shortcut(ui.Ctrl, ui.KeyTab):
		s.CycleDeskTab("", +1)
	case c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyLeft):
		s.FocusDeskDirection(-1, 0)
	case c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyRight):
		s.FocusDeskDirection(1, 0)
	case c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyUp):
		s.FocusDeskDirection(0, -1)
	case c.Shortcut(ui.Ctrl|ui.Cmd, ui.KeyDown):
		s.FocusDeskDirection(0, 1)
	}
}
