package shell

import (
	"fmt"
	"hash/fnv"
	"math"
	"runtime"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// GraphPoint is one settled node position produced by ComputeGraphLayout.
type GraphPoint struct {
	Node   GraphNode
	X, Y   float32
	Radius float32
}

type graphLayoutCache struct {
	rev       uint64
	nodeCount int
	edgeCount int
	activeID  string
	w, h      float32
	points    []GraphPoint
	index     map[string]int
}

type graphState struct {
	open      bool
	focus     bool
	handle    ui.Handle
	hoveredID string
	cache     graphLayoutCache
}

// ComputeGraphLayout computes a deterministic, zero-jitter radial/force layout
// for g inside (w, h). Given identical graph topology and dimensions, it always
// produces the exact same settled coordinates in one pass.
func ComputeGraphLayout(g GraphData, w, h float32) ([]GraphPoint, map[string]int) {
	n := len(g.Nodes)
	if n == 0 || w <= 0 || h <= 0 {
		return nil, nil
	}
	pts := make([]GraphPoint, n)
	index := make(map[string]int, n)
	cx, cy := w/2, h/2
	pad := float32(min(w, h) * 0.12)
	if pad < 16 {
		pad = 16
	}
	rx := max(float32(12), cx-pad)
	ry := max(float32(12), cy-pad)

	// 1. Deterministic initial placement: active node at center (if any), others
	// arranged on golden-angle concentric rings seeded by ID hash.
	activeIdx := -1
	for i, node := range g.Nodes {
		index[node.ID] = i
		r := nodeRadius(node.Degree, node.Active || node.ID == g.ActiveID)
		if node.Active || (g.ActiveID != "" && node.ID == g.ActiveID) {
			activeIdx = i
			pts[i] = GraphPoint{Node: node, X: cx, Y: cy, Radius: r}
			continue
		}
		angle := float64(i)*2.399963229728653 + hashFraction(node.ID)*0.15
		ring := math.Sqrt(float64(i+1) / float64(max(1, n)))
		pts[i] = GraphPoint{
			Node:   node,
			X:      cx + float32(math.Cos(angle)*ring)*rx*0.82,
			Y:      cy + float32(math.Sin(angle)*ring)*ry*0.82,
			Radius: r,
		}
	}

	if n <= 2 {
		if n == 2 && activeIdx < 0 {
			pts[0].X, pts[0].Y = cx-rx*0.35, cy
			pts[1].X, pts[1].Y = cx+rx*0.35, cy
		} else if n == 2 {
			other := 1 - activeIdx
			pts[other].X, pts[other].Y = cx+rx*0.45, cy
		}
		return pts, index
	}

	// 2. Deterministic fixed-iteration Fruchterman-Reingold style settling (bounded
	// for performance on large vaults, zero animation jitter after settling).
	iters := 48
	if n > 250 {
		iters = 16
	}
	if n > 1000 {
		iters = 0 // Pure golden-spiral radial layout for instant O(N) settle on 1000+ notes.
	}
	area := float64(max(w, 60) * max(h, 60))
	kDist := math.Sqrt(area / float64(n))
	dispX := make([]float64, n)
	dispY := make([]float64, n)

	for step := 0; step < iters; step++ {
		for i := range n {
			dispX[i], dispY[i] = 0, 0
		}
		// Repulsion between nodes.
		for i := 0; i < n; i++ {
			for j := i + 1; j < n; j++ {
				dx := float64(pts[i].X - pts[j].X)
				dy := float64(pts[i].Y - pts[j].Y)
				distSq := dx*dx + dy*dy
				if distSq < 1 {
					distSq = 1
					dx = 0.7
					dy = 0.7
				}
				dist := math.Sqrt(distSq)
				rep := (kDist * kDist) / dist * 0.18
				fx, fy := (dx/dist)*rep, (dy/dist)*rep
				dispX[i] += fx
				dispY[i] += fy
				dispX[j] -= fx
				dispY[j] -= fy
			}
		}
		// Attraction along edges.
		for _, e := range g.Edges {
			si, okS := index[e.Source]
			ti, okT := index[e.Target]
			if !okS || !okT || si == ti {
				continue
			}
			dx := float64(pts[si].X - pts[ti].X)
			dy := float64(pts[si].Y - pts[ti].Y)
			dist := math.Sqrt(dx*dx + dy*dy)
			if dist < 1 {
				continue
			}
			att := (dist * dist) / max(kDist, 1) * 0.22
			fx, fy := (dx/dist)*att, (dy/dist)*att
			dispX[si] -= fx
			dispY[si] -= fy
			dispX[ti] += fx
			dispY[ti] += fy
		}
		// Gentle center gravity + cooled integration.
		temp := float64(min(w, h)) * 0.08 * (1 - float64(step)/float64(iters+1))
		for i := range n {
			if i == activeIdx {
				pts[i].X, pts[i].Y = cx, cy
				continue
			}
			dispX[i] += (float64(cx) - float64(pts[i].X)) * 0.06
			dispY[i] += (float64(cy) - float64(pts[i].Y)) * 0.06
			mag := math.Sqrt(dispX[i]*dispX[i] + dispY[i]*dispY[i])
			if mag > 0 {
				stepLen := min(mag, temp)
				pts[i].X += float32((dispX[i] / mag) * stepLen)
				pts[i].Y += float32((dispY[i] / mag) * stepLen)
			}
			pts[i].X = clampF32(pts[i].X, pad, w-pad)
			pts[i].Y = clampF32(pts[i].Y, pad, h-pad)
		}
	}
	return pts, index
}

func nodeRadius(degree int, active bool) float32 {
	// 4–8pt diameter => 2–4pt radius.
	r := float32(2.0) + min(float32(degree)*0.35, 2.0)
	if active {
		r = max(r, 3.5)
	}
	return min(r, 4.0)
}

func hashFraction(s string) float64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(s))
	return float64(h.Sum32()%1000) / 1000.0
}

func clampF32(v, lo, hi float32) float32 {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// localGraphView renders the compact 240×160 warm-neutral 1-hop local graph
// inside Sheet Info (⌘I).
func (s *State) localGraphView(c *ui.Context, semantic theme.Theme, g GraphData, k float32) {
	if len(g.Nodes) == 0 {
		return
	}
	w, h := float32(240)*k, float32(160)*k
	pts, idx := ComputeGraphLayout(g, w, h)
	canvas := ui.Box(c).Key("info-local-graph").Width(w).Height(h).Radius(8 * k).Clip().
		Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
		Role(ui.RoleGroup).Label(locales.GraphLocalLabel())

	var hoveredIdx = -1
	if px, py, over := canvas.PointerPosition(); over {
		hoveredIdx = hitGraphNode(pts, px, py, 10*k)
	}
	if canvas.Clicked() && hoveredIdx >= 0 && s.OpenGraphNode != nil {
		node := pts[hoveredIdx].Node
		if !node.Unresolved && node.Path != "" {
			alongside := canvas.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
			s.info.open = false
			s.OpenGraphNode(node.Path, alongside)
		}
	}
	if hoveredIdx >= 0 && !pts[hoveredIdx].Node.Unresolved {
		canvas.Cursor(ui.CursorPointer)
	}

	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		drawGraphCanvas(p, r, semantic, g, pts, idx, hoveredIdx, k, false)
	})
}

// constellationGraphView draws the warm-neutral Constellation Knowledge Graph
// overlay (>Graph / Command Palette & Field toggle).
func (s *State) constellationGraphView(c *ui.Context, semantic theme.Theme, w, h float32, animate bool) {
	if !s.graph.open || s.Graph == nil {
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		s.CloseGraph()
		return
	}
	k := s.Settings.UIFontSize / theme.DefaultUIFontSize
	g := s.Graph()

	overlay := ui.Column(c).Key("constellation-graph").Absolute().Top(0).Left(0).Size(w, h).
		Background(semantic.Surface.Background).Role(ui.RoleDialog).Label(locales.GraphKnowledgeTitle()).
		Bind(&s.graph.handle).Focusable().FocusRing(false)
	if s.graph.focus {
		s.graph.focus = false
		overlay.Focus()
	}
	overlay.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
			s.CloseGraph()
			return true
		}
		return false
	})
	if animate {
		overlay.Transition(ui.ElementTransition{
			Duration: components.MotionQuick,
			Enter:    &ui.Motion{Opacity: 0},
			Exit:     &ui.Motion{Opacity: 0},
		})
	}
	overlay.Children(func() {
		// Quiet header bar with macOS traffic-light safe inset, title, count, and Close button.
		headH := max(float32(44)*k, titleLine(c))
		leadPad := float32(20) * k
		trailPad := float32(20) * k
		if bar := c.TitleBar(); bar.Left > 0 {
			leadPad = max(leadPad, bar.Left+chromeInset)
		}
		if runtime.GOOS == "darwin" {
			leadPad = max(leadPad, 84)
		}
		if bar := c.TitleBar(); bar.Right > 0 {
			trailPad = max(trailPad, bar.Right+chromeInset)
		}
		ui.Row(c).Key("graph-head").WidthPercent(100).Height(headH).Shrink(0).
			Padding(0, trailPad, 0, leadPad).AlignItems(ui.Center).Gap(10 * k).DragWindow().Children(func() {
			ui.Icon(c, components.IconMap.SVG()).FontSize(15 * k).TextColor(semantic.Icon.Muted)
			components.CenteredLabel(c, locales.CommandGraph(), theme.TextDefault, semantic.Text.Heading)
			components.CenteredLabel(c, locales.GraphStats(fmt.Sprint(len(g.Nodes)), fmt.Sprint(len(g.Edges))),
				theme.TextXSmall, semantic.Text.Muted).FontFeatures("tnum")
			ui.Box(c).Grow(1)
			closeBtn := ui.ButtonBase(c.Key("graph-close")).Size(28*k, 28*k).Radius(6*k).
				AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).KeepFocus().Label(locales.GraphClose())
			ch := components.HoverAmount(closeBtn, closeBtn.Hovered(), animate)
			closeBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, ch))
			if closeBtn.Clicked() {
				s.CloseGraph()
			}
			closeBtn.Children(func() {
				ui.Icon(c, components.IconClose.SVG()).FontSize(14 * k).TextColor(semantic.Icon.Muted)
			})
		})

		cw, ch := max(float32(100), w), max(float32(100), h-headH)
		if len(g.Nodes) == 0 {
			ui.Column(c).Key("graph-empty").WidthPercent(100).Grow(1).AlignItems(ui.Center).Justify(ui.Center).Gap(6 * k).Children(func() {
				components.Label(c, locales.GraphEmptyTitle(), theme.TextDefault, semantic.Text.Muted)
				components.Label(c, locales.GraphEmptySubtitle(), theme.TextSmall, semantic.Text.Muted).Opacity(0.75)
			})
			return
		}

		// Recompute layout only when topology or size changes -> zero jitter.
		cache := &s.graph.cache
		if cache.rev != g.Rev || cache.nodeCount != len(g.Nodes) || cache.edgeCount != len(g.Edges) ||
			cache.activeID != g.ActiveID || math.Abs(float64(cache.w-cw)) > 1 || math.Abs(float64(cache.h-ch)) > 1 {
			pts, idx := ComputeGraphLayout(g, cw, ch)
			*cache = graphLayoutCache{
				rev: g.Rev, nodeCount: len(g.Nodes), edgeCount: len(g.Edges),
				activeID: g.ActiveID, w: cw, h: ch, points: pts, index: idx,
			}
		}

		canvas := ui.Box(c).Key("graph-canvas").Width(cw).Height(ch).Grow(1).Clip().
			Background(semantic.Surface.Background).Role(ui.RoleGroup).Label(locales.GraphCanvasLabel())

		hoveredIdx := -1
		if px, py, over := canvas.PointerPosition(); over {
			hoveredIdx = hitGraphNode(cache.points, px, py, 12*k)
		}
		if hoveredIdx >= 0 {
			s.graph.hoveredID = cache.points[hoveredIdx].Node.ID
			if !cache.points[hoveredIdx].Node.Unresolved {
				canvas.Cursor(ui.CursorPointer)
			}
		} else {
			s.graph.hoveredID = ""
		}
		if canvas.Clicked() && hoveredIdx >= 0 && s.OpenGraphNode != nil {
			node := cache.points[hoveredIdx].Node
			if !node.Unresolved && node.Path != "" {
				alongside := canvas.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
				s.CloseGraph()
				s.OpenGraphNode(node.Path, alongside)
			}
		}
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			drawGraphCanvas(p, r, semantic, g, cache.points, cache.index, hoveredIdx, k, true)
		})
	})
}

func hitGraphNode(pts []GraphPoint, px, py, hitPad float32) int {
	best := -1
	bestDist := float32(math.MaxFloat32)
	for i, pt := range pts {
		dx, dy := px-pt.X, py-pt.Y
		d := float32(math.Hypot(float64(dx), float64(dy)))
		if d <= max(pt.Radius+hitPad, hitPad) && d < bestDist {
			best = i
			bestDist = d
		}
	}
	return best
}

func drawGraphCanvas(p *ui.Painter, r ui.Rect, semantic theme.Theme, g GraphData, pts []GraphPoint, idx map[string]int, hoveredIdx int, k float32, showLabels bool) {
	// 0.75pt diagonal edges at 28% muted ink; 75% accent on hovered/connected edges.
	edgeInk := semantic.Text.Muted.Alpha(0.28)
	hoverEdgeInk := semantic.Accent.Foreground.Alpha(0.75)
	hoveredID := ""
	if hoveredIdx >= 0 && hoveredIdx < len(pts) {
		hoveredID = pts[hoveredIdx].Node.ID
	}
	for _, e := range g.Edges {
		si, okS := idx[e.Source]
		ti, okT := idx[e.Target]
		if !okS || !okT {
			continue
		}
		ink := edgeInk
		w := float32(0.75)
		if hoveredID != "" && (e.Source == hoveredID || e.Target == hoveredID) {
			ink = hoverEdgeInk
			w = 1.25
		}
		p.StrokePolyline([][2]float32{
			{r.X + pts[si].X, r.Y + pts[si].Y},
			{r.X + pts[ti].X, r.Y + pts[ti].Y},
		}, w, ink)
	}

	// Nodes: 4–8pt tertiary dots, accent for active/hovered, hollow for unresolved.
	dotInk := semantic.Text.Muted.Alpha(0.75)
	activeInk := semantic.Accent.Foreground
	for i, pt := range pts {
		rad := pt.Radius * k
		if rad < 2 {
			rad = 2
		}
		if rad > 4.5*k {
			rad = 4.5 * k
		}
		box := ui.Rect{
			X: r.X + pt.X - rad,
			Y: r.Y + pt.Y - rad,
			W: rad * 2,
			H: rad * 2,
		}
		isActive := pt.Node.Active || (g.ActiveID != "" && pt.Node.ID == g.ActiveID) || i == hoveredIdx
		switch {
		case pt.Node.Unresolved:
			p.Stroke(box, semantic.Text.Muted.Alpha(0.5), rad, 1)
		case isActive:
			p.Fill(box, activeInk, rad)
		default:
			p.Fill(box, dotInk, rad)
		}
		if showLabels && (isActive || len(pts) <= 28) && pt.Node.Title != "" {
			labelInk := semantic.Text.Muted
			if isActive {
				labelInk = semantic.Text.Heading
			}
			p.Text(r.X+pt.X+rad+4*k, r.Y+pt.Y-5*k, pt.Node.Title, 11*k, labelInk)
		}
	}
}
