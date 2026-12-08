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
	// pane and tab drags: 6pt movement or 150ms hold.
	paneDragDistance float32 = 6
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
	// splitEdgeBand is the 20% edge band on each side of a target pane.
	splitEdgeBand float32 = 0.20
)

type paneGeometry struct {
	ID              workspace.PaneID
	Rect            ui.Rect
	HasLeftSibling  bool
	HasRightSibling bool
	TabCount        int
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
	pending   bool
	active    bool
	srcPane   workspace.PaneID
	tabIdx    int
	singleTab bool
	startX    float32
	startY    float32
	curX      float32
	curY      float32
	startAt   time.Time
	target    dropTarget
}

func (s *State) beginPaneDrag(srcPane workspace.PaneID, tabIdx int, singleTab bool, x, y float32, at time.Time) {
	s.desk.drag = paneDragState{
		pending:   true,
		srcPane:   srcPane,
		tabIdx:    tabIdx,
		singleTab: singleTab,
		startX:    x,
		startY:    y,
		curX:      x,
		curY:      y,
		startAt:   at,
	}
}

func (s *State) updatePaneDrag(x, y float32, now time.Time) {
	d := &s.desk.drag
	if !d.pending && !d.active {
		return
	}
	d.curX, d.curY = x, y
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
	if !d.pending {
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
	s.desk.drag = paneDragState{}
	return true
}

func (s *State) finishPaneDrag(canceled bool) bool {
	d := s.desk.drag
	s.desk.drag = paneDragState{}
	if !d.active || canceled {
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

	// Outer 24pt edge between sibling panes -> 2pt accent landingLine with 24pt top/bottom insets.
	if !samePane && leafCount > 1 {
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
		if srcPane != "" && !target.HasLeftSibling && px-r.X <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneBefore,
				Preview: ui.Rect{X: r.X + 1, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
		if srcPane != "" && !target.HasRightSibling && (r.X+r.W)-px <= siblingSeamHalf {
			return dropTarget{
				DstPane: target.ID,
				Zone:    workspace.ZoneAfter,
				Preview: ui.Rect{X: r.X + r.W - landingLineWidth - 1, Y: r.Y + landingLineInset, W: landingLineWidth, H: max(0, r.H-2*landingLineInset)},
				IsLine:  true,
			}
		}
	}

	// Target pane 20% Left/Right/Top/Bottom edge bands -> split half preview.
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

	// Center region (including center 40%) -> tab stack.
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
			if ev.Button == 0 && ev.Mods&ui.Alt != 0 && !s.desk.drag.pending && !s.desk.drag.active {
				if g, ok := s.paneAtPoint(ev.X, ev.Y); ok {
					s.beginPaneDrag(g.ID, -1, false, ev.X, ev.Y, ev.Time)
				}
			}
		case ui.InputPointerUp:
			if s.desk.drag.pending || s.desk.drag.active {
				s.updatePaneDrag(ev.X, ev.Y, ev.Time)
				s.finishPaneDrag(ev.Canceled)
			}
		}
	})
}

// deskDropOverlay draws the active drop landingLine (90ms) or dropHighlight (200ms).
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
			Background(semantic.Accent.Hint.Alpha(alpha)).
			Border(1, semantic.Accent.Foreground.Alpha(alpha)).
			IgnoreInput(true).Label(locales.DeskDropHighlight())
	})
}

// deskShortcuts handles 2D desk keyboard shortcuts on the Desk:
// ⌘⇧\ (Split Down), ⌘\ (Split Right), ⌃Tab / ⌃⇧Tab (Cycle Tab Stack),
// and ⌘⌥←→↑↓ (Focus Pane Direction).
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
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyLeft):
		s.FocusDeskDirection(-1, 0)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyRight):
		s.FocusDeskDirection(1, 0)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyUp):
		s.FocusDeskDirection(0, -1)
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyDown):
		s.FocusDeskDirection(0, 1)
	}
}
