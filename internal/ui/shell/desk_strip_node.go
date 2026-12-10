package shell

import (
	"math"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/motion"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// composeStripState keeps runtime horizontal scroll, overscroll, and magnet
// state for a single DeskPaneStrip embedded inside the 2D composed Desk.
type composeStripState struct {
	scroll     ui.ScrollState
	over       motion.Overscroll
	spans      []stageSpan
	inputs     int
	touching   bool
	still      float32
	armed      bool
	lastActive string
}

func (s *State) composeStrip(id workspace.PaneID) *composeStripState {
	c := &s.desk.compose
	if c.strips == nil {
		c.strips = make(map[workspace.PaneID]*composeStripState)
	}
	ss, ok := c.strips[id]
	if !ok {
		ss = &composeStripState{}
		c.strips[id] = ss
	}
	return ss
}

func (s *State) seedStripScrollFromDesk(stripID workspace.PaneID) {
	if s == nil || stripID == "" {
		return
	}
	c := &s.desk.compose
	if c.strips == nil {
		c.strips = make(map[workspace.PaneID]*composeStripState)
	}
	if _, exists := c.strips[stripID]; exists {
		return
	}
	ss := &composeStripState{}
	ss.scroll.X = s.desk.strip.X
	ss.still = s.desk.strip.X
	c.strips[stripID] = ss
}

func (s *State) pruneUnusedStrips(used map[workspace.PaneID]bool) {
	c := &s.desk.compose
	for id := range c.strips {
		if !used[id] {
			delete(c.strips, id)
		}
	}
}

// stripSlotWidth computes the base slot width for a DeskPaneStrip of width
// inner holding count items. In wide containers it matches stock stagePerWindow
// (2 or 3 columns per view); in narrow split containers it keeps a comfortable
// reading column with a subtle peek of the adjacent sliding item.
func stripSlotWidth(count int, inner, page, k float32) float32 {
	if count <= 1 || inner <= 0 {
		return max(0, inner)
	}
	if inner >= 760*k {
		n := float32(stagePerWindow(count, inner, page, columnGap))
		return stageColumnWidth(inner, n, columnGap)
	}
	peek := 56 * k
	return max(workspace.MinPaneWidth, inner-peek)
}

func intersectRect(a, b ui.Rect) ui.Rect {
	x1 := max(a.X, b.X)
	y1 := max(a.Y, b.Y)
	x2 := min(a.X+a.W, b.X+b.W)
	y2 := min(a.Y+a.H, b.Y+b.H)
	if x2 <= x1 || y2 <= y1 {
		return ui.Rect{}
	}
	return ui.Rect{X: x1, Y: y1, W: x2 - x1, H: y2 - y1}
}

func composeNodeHasColumn(n *DeskPaneNode, col string) bool {
	if n == nil || col == "" {
		return false
	}
	for _, leaf := range n.Leaves() {
		for _, tab := range leaf.Tabs {
			if tab.Column == col {
				return true
			}
		}
	}
	return false
}

// renderComposeStrip renders a horizontally scrollable DeskPaneStrip at
// localRect inside its parent container. Each item may be a DeskPaneLeaf (with
// 1+ tabs) or a nested 2D DeskPaneSplit.
func (s *State) renderComposeStrip(
	c *ui.Context,
	semantic theme.Theme,
	st *DeskPaneStrip,
	localRect ui.Rect,
	deskOrigin ui.Point,
	clip ui.Rect,
	animate bool,
	usedStrips map[workspace.PaneID]bool,
	externalTarget *dropTarget,
) {
	if st == nil || len(st.Items) == 0 || localRect.W <= 0 || localRect.H <= 0 {
		return
	}
	usedStrips[st.ID] = true
	deskRect := ui.Rect{
		X: deskOrigin.X + localRect.X,
		Y: deskOrigin.Y + localRect.Y,
		W: localRect.W,
		H: localRect.H,
	}
	visRect := intersectRect(deskRect, clip)
	if visRect.W > 1 && visRect.H > 1 {
		if s.desk.compose.stripRects == nil {
			s.desk.compose.stripRects = make(map[workspace.PaneID]ui.Rect)
		}
		s.desk.compose.stripRects[st.ID] = visRect
	}

	ss := s.composeStrip(st.ID)
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	page := s.Settings.Prose().Column() + 2*sheetPad*k
	baseW := stripSlotWidth(len(st.Items), localRect.W, page, k)

	ss.spans = ss.spans[:0]
	x := float32(0)
	for i, item := range st.Items {
		iw := max(baseW, item.MinWidth(columnGap))
		ss.spans = append(ss.spans, stageSpan{X: x, W: iw})
		x += iw
		if i < len(st.Items)-1 {
			x += columnGap
		}
	}
	totalW := x
	maxScroll := max(0, totalW-localRect.W)

	// Automatically scroll the active pane into view when focus changes inside this strip.
	if s.ActiveColumn != "" && ss.lastActive != s.ActiveColumn {
		for i, item := range st.Items {
			if composeNodeHasColumn(item, s.ActiveColumn) {
				ss.lastActive = s.ActiveColumn
				sp := ss.spans[i]
				targetX := ss.scroll.X
				if sp.X < targetX {
					targetX = sp.X
				} else if sp.End() > targetX+localRect.W {
					targetX = sp.End() - localRect.W
				}
				targetX = max(0, min(targetX, maxScroll))
				if math.Abs(float64(targetX-ss.scroll.X)) > 0.5 {
					ss.scroll.ScrollTo(targetX, 0, deskMotion(animate))
				}
				break
			}
		}
	}

	wrap := ui.Box(c).Key("pane-strip-wrap-"+string(st.ID)).Absolute().
		Left(localRect.X).Top(localRect.Y).Width(localRect.W).Height(localRect.H).
		Clip().Role(ui.RoleGroup).Label(locales.DeskOverview())

	wrap.Children(func() {
		scrollEl := ui.ScrollHorizontal(c).Key("pane-strip-"+string(st.ID)).
			Width(localRect.W).Height(localRect.H).
			Scrollbars(false).TrackScroll(&ss.scroll)
		scrollEl.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind != ui.InputScroll {
				return false
			}
			ss.inputs++
			ss.armed = true
			ss.touching = motion.Phase(ev.Precise, ev.Momentum) == motion.Direct && (ev.DX != 0 || ev.DY != 0)
			return components.OverscrollPanel.Handle(&ss.over, ev, &ss.scroll, motion.Horizontal, localRect.W, scale)
		})
		s.stripMagnet(scrollEl, ss, maxScroll, k, animate)

		scrollEl.Children(func() {
			flow := ui.Box(c).Key("pane-strip-flow-"+string(st.ID)).
				Width(max(localRect.W, totalW)).Height(localRect.H)
			ss.over.Apply(c, flow, animate)
			overX, _ := ss.over.Offset()
			childOrigin := ui.Point{
				X: deskRect.X - ss.scroll.X + overX,
				Y: deskRect.Y,
			}
			flow.Children(func() {
				for i, item := range st.Items {
					sp := ss.spans[i]
					itemLocal := ui.Rect{X: sp.X, Y: 0, W: sp.W, H: localRect.H}
					s.renderComposeNode(
						c, semantic, item, itemLocal, childOrigin, visRect,
						st.ID, i > 0, i < len(st.Items)-1, animate, usedStrips, externalTarget,
					)
					if i < len(st.Items)-1 {
						ui.Box(c).Key("strip-sep-"+string(st.ID)+"-"+string(item.NodeID())).Absolute().
							Left(sp.End()).Top(0).Width(columnGap).Height(localRect.H).
							Background(semantic.Border.Variant).IgnoreInput(true)
					}
				}
			})
		})

		if maxScroll > 1 {
			s.renderComposeStripPill(c, semantic, st.ID, ss, localRect.W, totalW, maxScroll, k, animate)
		}
	})
}

func (s *State) stripMagnet(el ui.Element, ss *composeStripState, maxScroll, k float32, animate bool) {
	x := ss.scroll.X
	inputs := float32(ss.inputs)
	quiet := el.AnimateTo("strip-magnet-quiet", inputs, ui.Animation{Duration: magnetQuiet}) == inputs
	held := ss.touching && el.AnimateTo("strip-magnet-held", inputs, ui.Animation{Duration: magnetHeld}) != inputs
	moved := x != ss.still
	ss.still = x
	if moved || !ss.armed || !quiet || held || el.Dragging() {
		return
	}
	ss.armed = false
	if rest, ok := stageNearRest(ss.spans, maxScroll, x, magnetReach*k); ok && math.Abs(float64(rest-x)) > 0.5 {
		ss.scroll.ScrollTo(rest, 0, deskMotion(animate))
	}
}

// renderComposeStripPill draws a quiet, interactive horizontal scroll pill at
// the bottom center of a sliding strip so users can see overflow at a glance
// and click or drag to glide across columns.
func (s *State) renderComposeStripPill(
	c *ui.Context,
	semantic theme.Theme,
	stripID workspace.PaneID,
	ss *composeStripState,
	viewW, totalW, maxScroll, k float32,
	animate bool,
) {
	trackW := min(140*k, max(48*k, viewW*0.4))
	hitH := 16 * k
	trackH := 4 * k
	left := (viewW - trackW) / 2

	hit := ui.Box(c).Key("strip-pill-"+string(stripID)).Absolute().
		Left(left).Bottom(6*k).Width(trackW).Height(hitH).
		AlignItems(ui.Center).Justify(ui.Center).
		Cursor(ui.CursorPointer).ZIndex(5).
		Label(locales.DeskOverview())
	s.noteDeskControl(hit.LayoutBounds())

	thumbW := max(24*k, trackW*viewW/max(totalW, 1))
	travel := max(1, trackW-thumbW)
	progress := max(0, min(1, ss.scroll.X/max(maxScroll, 1)))
	thumbX := progress * travel

	dragging := hit.Dragging()
	if dx, _, ok := hit.Dragged(); ok && dx != 0 {
		nextX := max(0, min(maxScroll, ss.scroll.X+dx*(maxScroll/travel)))
		ss.scroll.ScrollTo(nextX, 0, ui.Animation{Duration: 1})
	}
	if hit.Clicked() {
		if px, _, over := hit.PointerPosition(); over {
			target := ((px - thumbW/2) / travel) * maxScroll
			target = max(0, min(maxScroll, target))
			ss.scroll.ScrollTo(target, 0, deskMotion(animate))
		}
	}

	activeTarget := float32(0.32)
	if hit.Hovered() || dragging {
		activeTarget = 0.92
	}
	alpha := activeTarget
	if animate {
		alpha = components.Follow(hit, "strip-pill-alpha", activeTarget, components.MotionQuick)
	}
	thumbInk := semantic.Border.Default
	if dragging || hit.Hovered() {
		thumbInk = semantic.Accent.Foreground
	}

	hit.Children(func() {
		track := ui.Box(c).Key("strip-pill-track-"+string(stripID)).
			Width(trackW).Height(trackH).Radius(trackH / 2).
			Background(semantic.Border.Variant.Alpha(alpha * 0.7)).IgnoreInput(true)
		track.Children(func() {
			ui.Box(c).Key("strip-pill-thumb-"+string(stripID)).Absolute().
				Left(thumbX).Top(0).Width(thumbW).Height(trackH).Radius(trackH / 2).
				Background(thumbInk.Alpha(alpha)).IgnoreInput(true)
		})
	})
}
