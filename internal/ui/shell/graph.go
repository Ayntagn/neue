package shell

import (
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	graphMinZoom        = float32(0.15)
	graphFitMinZoom     = float32(0.02)
	graphMaxZoom        = float32(4.0)
	graphFilterDebounce = 160 * time.Millisecond
	graphMaxLegendTags  = 9
)

type graphLegendEntry struct {
	tag   string
	count int
}

type localGraphCache struct {
	sheetID   string
	rev       uint64
	nodeCount int
	edgeCount int
	activeID  string
	w, h      float32
	points    []GraphPoint
	index     map[string]int
}

type graphState struct {
	open   bool
	focus  bool
	handle ui.Handle

	scope          string
	localHops      int
	showTags       bool
	colorByTag     bool
	showOrphans    bool
	showUnresolved bool

	filterInput   string
	filterApplied string
	filterPending bool
	filterDue     time.Time
	focusFilter   bool
	filterFocused bool

	needsReload bool
	loadedRev   uint64
	loadedQuery GraphQuery
	data        GraphData
	sim         graphSim
	prevPos     map[string][2]float32
	pinnedIDs   map[string]bool
	legend      []graphLegendEntry
	legendOther int
	legendOpen  bool

	hoveredID    string
	selectedID   string
	spotlightTag string

	camX, camY float32
	zoom       float32
	fitted     bool
	canvasW    float32
	canvasH    float32

	panning         bool
	panStartX       float32
	panStartY       float32
	panCamX         float32
	panCamY         float32
	draggingNode    int
	dragMoved       bool
	dragStartWorldX float64
	dragStartWorldY float64
	grabOffX        float64
	grabOffY        float64
	dragWasPinned   bool
	pressX          float32
	pressY          float32
	pressMods       ui.Modifiers

	// Reusable per-frame draw buffers (zero heap allocations on steady frames).
	focusMask     []bool
	screenX       []float32
	screenY       []float32
	screenR       []float32
	placed        []bool
	labelGridUsed []bool
}

func (g *graphState) ensureDefaults() {
	if g.scope == "" {
		g.scope = "global"
		g.localHops = 1
		g.showTags = true
		g.colorByTag = true
		g.showOrphans = true
		g.showUnresolved = true
		g.zoom = 1.0
		g.draggingNode = -1
		g.legendOpen = true
	}
	if g.localHops < 1 || g.localHops > 3 {
		g.localHops = 1
	}
	if g.zoom <= 0 {
		g.zoom = 1.0
	}
	if g.pinnedIDs == nil {
		g.pinnedIDs = map[string]bool{}
	}
}

func (g *graphState) query(activeID string) GraphQuery {
	g.ensureDefaults()
	return GraphQuery{
		Scope:          g.scope,
		ActiveID:       activeID,
		Depth:          g.localHops,
		ShowTags:       g.showTags,
		ShowOrphans:    g.showOrphans,
		ShowUnresolved: g.showUnresolved,
		Filter:         strings.TrimSpace(g.filterApplied),
	}
}

func (g *graphState) fitToBounds(w, h float32) {
	if w <= 1 || h <= 1 {
		return
	}
	minX, minY, maxX, maxY, ok := g.sim.bounds()
	if !ok {
		g.camX, g.camY, g.zoom = 0, 0, 1.0
		g.fitted = true
		return
	}
	g.camX = (minX + maxX) * 0.5
	g.camY = (minY + maxY) * 0.5
	spanX := max(float32(40), maxX-minX)
	spanY := max(float32(40), maxY-minY)
	pad := clampF32(min(w, h)*0.12, 24, 72)
	availW := max(float32(40), w-2*pad)
	availH := max(float32(40), h-2*pad)
	z := min(availW/spanX, availH/spanY)
	minZoom := max(graphFitMinZoom, min(graphMinZoom, z))
	g.zoom = clampF32(z, minZoom, min(graphMaxZoom, 1.6))
	g.fitted = true
}

func (g *graphState) hasVisibleNode() bool {
	if len(g.sim.nodes) == 0 || g.canvasW <= 1 || g.canvasH <= 1 {
		return false
	}
	for i := range g.sim.nodes {
		sx, sy := g.worldToScreen(float32(g.sim.x[i]), float32(g.sim.y[i]), g.canvasW, g.canvasH)
		if sx >= 0 && sx <= g.canvasW && sy >= 0 && sy <= g.canvasH {
			return true
		}
	}
	return false
}

func (g *graphState) zoomAt(factor, sx, sy float32) {
	if factor <= 0 || g.canvasW <= 1 || g.canvasH <= 1 {
		return
	}
	wx, wy := g.screenToWorld(sx, sy, g.canvasW, g.canvasH)
	minZoom := min(graphMinZoom, max(g.zoom, graphFitMinZoom))
	nextZoom := clampF32(g.zoom*factor, minZoom, graphMaxZoom)
	if math.Abs(float64(nextZoom-g.zoom)) < 1e-5 {
		return
	}
	g.zoom = nextZoom
	// Keep world point (wx, wy) pinned under screen point (sx, sy).
	g.camX = wx - (sx-g.canvasW*0.5)/g.zoom
	g.camY = wy - (sy-g.canvasH*0.5)/g.zoom
}

func (g *graphState) hitNode(sx, sy, k float32) int {
	n := len(g.sim.nodes)
	if n == 0 || g.canvasW <= 1 || g.canvasH <= 1 {
		return -1
	}
	bestIdx := -1
	bestDistSq := float32(math.MaxFloat32)
	for i := 0; i < n; i++ {
		nx, ny := g.worldToScreen(float32(g.sim.x[i]), float32(g.sim.y[i]), g.canvasW, g.canvasH)
		rad := graphVisualRadius(g.sim.radius[i], g.zoom, k)
		hitR := max(rad+6*k, 11*k)
		dx := sx - nx
		dy := sy - ny
		dSq := dx*dx + dy*dy
		if dSq <= hitR*hitR && dSq < bestDistSq {
			bestDistSq = dSq
			bestIdx = i
		}
	}
	return bestIdx
}

func (g *graphState) rebuildLegend() {
	counts := map[string]int{}
	for i, nd := range g.sim.nodes {
		if nd.effectiveKind() == GraphNodeTag {
			continue
		}
		ck := g.sim.clusterKey[i]
		if ck == "" {
			continue
		}
		counts[ck]++
	}
	entries := make([]graphLegendEntry, 0, len(counts))
	for tag, count := range counts {
		entries = append(entries, graphLegendEntry{tag: tag, count: count})
	}
	slices.SortFunc(entries, func(a, b graphLegendEntry) int {
		if a.count != b.count {
			if a.count > b.count {
				return -1
			}
			return 1
		}
		return strings.Compare(a.tag, b.tag)
	})
	other := 0
	if len(entries) > graphMaxLegendTags {
		for _, e := range entries[graphMaxLegendTags:] {
			other += e.count
		}
		entries = entries[:graphMaxLegendTags]
	}
	g.legend = entries
	g.legendOther = other
	if g.spotlightTag != "" {
		found := false
		for _, e := range entries {
			if e.tag == g.spotlightTag {
				found = true
				break
			}
		}
		if !found {
			g.spotlightTag = ""
		}
	}
}

func (s *State) reloadGraphIfNeeded(now time.Time) {
	gs := &s.graph
	gs.ensureDefaults()
	if gs.filterPending && !now.Before(gs.filterDue) {
		gs.filterPending = false
		if gs.filterApplied != gs.filterInput {
			gs.filterApplied = gs.filterInput
			gs.needsReload = true
		}
	}

	var rev uint64
	if s.GraphRev != nil {
		rev = s.GraphRev()
	}
	q := gs.query(s.ActivePage)
	if !gs.needsReload && rev == gs.loadedRev && q == gs.loadedQuery {
		return
	}

	var data GraphData
	if s.GraphDataFor != nil {
		data = s.GraphDataFor(q)
	} else if s.Graph != nil {
		data = s.Graph()
	}

	prevQuery := gs.loadedQuery
	if len(gs.sim.nodes) > 0 {
		gs.prevPos = gs.sim.snapshotPositions(gs.prevPos)
	}
	gs.data = data
	gs.loadedRev = rev
	gs.loadedQuery = q
	gs.needsReload = false
	gs.draggingNode = -1
	gs.panning = false

	gs.sim.reset(data, gs.prevPos, gs.pinnedIDs)
	// Prune stale IDs absent from the unfiltered global graph so deleted notes
	// do not leak memory in prevPos or silently re-pin recreated paths.
	if q.Scope == "global" && q.Filter == "" {
		pruneAbsent := func(id string) bool {
			if _, ok := gs.sim.index[id]; ok {
				return false
			}
			if strings.HasPrefix(id, "tag:") {
				return q.ShowTags
			}
			if strings.HasPrefix(id, "unresolved:") {
				return q.ShowUnresolved
			}
			return q.ShowOrphans
		}
		for id := range gs.prevPos {
			if pruneAbsent(id) {
				delete(gs.prevPos, id)
			}
		}
		for id := range gs.pinnedIDs {
			if pruneAbsent(id) {
				delete(gs.pinnedIDs, id)
			}
		}
	}

	// Run a brief synchronous warmup so the first painted frame already shows
	// cleanly separated clusters instead of stacked points.
	gs.sim.stepBudget(graphStepBudget, 12)
	gs.rebuildLegend()

	if _, ok := gs.sim.index[gs.selectedID]; !ok {
		gs.selectedID = ""
	}
	if _, ok := gs.sim.index[gs.hoveredID]; !ok {
		gs.hoveredID = ""
	}
	queryChanged := prevQuery != q
	if !gs.fitted || gs.scope == "local" || (queryChanged && len(gs.sim.nodes) > 0 && !gs.hasVisibleNode()) {
		if gs.canvasW > 1 && gs.canvasH > 1 {
			gs.fitToBounds(gs.canvasW, gs.canvasH)
		} else {
			gs.fitted = false
		}
	}
}

// localGraphView renders the compact 240×160 warm-neutral 1-hop local graph
// inside Sheet Info (⌘I), caching the settled layout across frames.
func (s *State) localGraphView(c *ui.Context, semantic theme.Theme, g GraphData, k float32) {
	if len(g.Nodes) == 0 {
		return
	}
	w, h := float32(240)*k, float32(160)*k
	cache := &s.info.localCache
	var rev uint64
	if s.GraphRev != nil {
		rev = s.GraphRev()
	} else {
		rev = g.Rev
	}
	sheetID := s.info.sheet.ID
	if cache.sheetID != sheetID || cache.rev != rev ||
		cache.nodeCount != len(g.Nodes) || cache.edgeCount != len(g.Edges) ||
		cache.activeID != g.ActiveID ||
		math.Abs(float64(cache.w-w)) > 1 || math.Abs(float64(cache.h-h)) > 1 {
		pts, idx := ComputeGraphLayout(g, w, h)
		*cache = localGraphCache{
			sheetID:   sheetID,
			rev:       rev,
			nodeCount: len(g.Nodes),
			edgeCount: len(g.Edges),
			activeID:  g.ActiveID,
			w:         w,
			h:         h,
			points:    pts,
			index:     idx,
		}
	}
	pts, idx := cache.points, cache.index

	canvas := ui.Box(c).Key("info-local-graph").Width(w).Height(h).Radius(8 * k).Clip().
		Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
		Role(ui.RoleGroup).Label(locales.GraphLocalLabel())

	hoveredIdx := -1
	if px, py, over := canvas.PointerPosition(); over {
		hoveredIdx = hitGraphPoint(pts, px, py, 10*k)
	}
	if canvas.Clicked() && hoveredIdx >= 0 {
		node := pts[hoveredIdx].Node
		if node.effectiveKind() == GraphNodeTag && s.OnTagClick != nil {
			tagKey := graphNodeTagKey(node)
			if tagKey != "" {
				add := canvas.ClickModifiers()&ui.Alt != 0
				s.info.open = false
				s.OnTagClick(tagKey, add)
			}
		} else if !node.Unresolved && node.Path != "" && s.OpenGraphNode != nil {
			alongside := canvas.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
			s.info.open = false
			s.OpenGraphNode(node.Path, alongside)
		}
	}
	if hoveredIdx >= 0 {
		canvas.Cursor(ui.CursorPointer)
	}
	canvas.Draw(func(p *ui.Painter, r ui.Rect) {
		drawLocalGraphCanvas(p, r, semantic, g, pts, idx, hoveredIdx, k)
	})
}

func hitGraphPoint(pts []GraphPoint, px, py, radius float32) int {
	best := -1
	bestDistSq := radius * radius
	for i, pt := range pts {
		dx := px - pt.X
		dy := py - pt.Y
		dSq := dx*dx + dy*dy
		if dSq <= bestDistSq {
			bestDistSq = dSq
			best = i
		}
	}
	return best
}

// constellationGraphView draws the interactive Constellation Knowledge Graph
// overlay above the workspace (`>Graph`).
func (s *State) constellationGraphView(c *ui.Context, semantic theme.Theme, w, h float32, animate bool) {
	if !s.graph.open {
		return
	}
	gs := &s.graph
	gs.ensureDefaults()
	s.reloadGraphIfNeeded(c.Now())

	if gs.filterPending {
		if wait := time.Until(gs.filterDue); wait > 0 {
			c.After(wait)
		} else {
			c.AnimationFrame()
		}
	}

	// Settle Barnes-Hut physics smoothly within a strict per-frame budget.
	if gs.sim.active() {
		if gs.sim.stepBudget(graphStepBudget, 4) {
			c.AnimationFrame()
		}
	}

	scale := s.Settings.UIFontSize
	if scale <= 0 {
		scale = theme.DefaultUIFontSize
	}
	k := scale / theme.DefaultUIFontSize

	// Global Escape closes graph (or clears selection/filter first when not typing).
	if !gs.filterFocused && c.Shortcut(0, ui.KeyEscape) {
		if gs.selectedID != "" || gs.spotlightTag != "" {
			gs.selectedID = ""
			gs.spotlightTag = ""
		} else if strings.TrimSpace(gs.filterInput) != "" {
			s.SetGraphFilter("")
		} else {
			s.CloseGraph()
		}
		return
	}

	// Single-key graph shortcuts while filter input is not focused.
	if !gs.filterFocused {
		switch {
		case c.Shortcut(ui.Shift, ui.KeyF):
			unpinned := len(gs.pinnedIDs) > 0
			clear(gs.pinnedIDs)
			for i := range gs.sim.pinned {
				if gs.sim.pinned[i] {
					gs.sim.pinned[i] = false
					unpinned = true
				}
			}
			if unpinned {
				gs.sim.wake(0.35)
			}
			gs.fitToBounds(gs.canvasW, gs.canvasH)
		case c.Shortcut(0, ui.KeyF):
			gs.fitToBounds(gs.canvasW, gs.canvasH)
		case c.Shortcut(0, ui.Key0):
			gs.zoom = 1.0
			gs.camX, gs.camY = 0, 0
		case c.Shortcut(0, ui.KeySlash):
			gs.focusFilter = true
		case c.Shortcut(0, ui.KeyT):
			gs.showTags = !gs.showTags
			gs.needsReload = true
		case c.Shortcut(0, ui.KeyC):
			gs.colorByTag = !gs.colorByTag
		case c.Shortcut(0, ui.KeyEnter):
			if idx, ok := gs.sim.index[gs.selectedID]; ok {
				s.activateGraphNode(gs.sim.nodes[idx], false)
			}
		}
	}

	var topInset float32
	if runtime.GOOS == "darwin" {
		if tb := c.TitleBar(); tb.Height > 0 {
			topInset = tb.Height
		} else {
			topInset = 28 * k
		}
	}

	overlay := ui.Column(c).Key("constellation-graph-overlay").
		Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(90).
		Background(semantic.Surface.Background).
		Focusable().Bind(&gs.handle).
		Role(ui.RoleDialog).Label(locales.GraphKnowledgeTitle())
	if gs.focus {
		gs.focus = false
		overlay.Focus()
	}

	overlay.Children(func() {
		s.graphControlStrip(c, semantic, k, topInset, animate)
		components.HorizontalDivider(c, semantic, components.VariantDivider)

		if len(gs.sim.nodes) == 0 {
			ui.Column(c).Key("graph-empty").Grow(1).WidthPercent(100).
				AlignItems(ui.Center).Justify(ui.Center).Gap(8 * k).Children(func() {
				components.Label(c, locales.GraphEmptyTitle(), theme.TextLarge, semantic.Text.Heading)
				components.Label(c, locales.GraphEmptySubtitle(), theme.TextSmall, semantic.Text.Muted)
				if strings.TrimSpace(gs.filterApplied) != "" {
					components.Button{
						Key: "graph-empty-clear", Label: locales.GraphClearFilter(),
						Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
						Action: func() { s.SetGraphFilter("") },
					}.View(c, semantic)
				}
			})
			return
		}

		// Canvas container with interactive viewport + floating legend & inspector card.
		ui.Box(c).Key("graph-stage").WidthPercent(100).Grow(1).MinHeight(0).Clip().Children(func() {
			canvas := ui.Box(c).Key("graph-canvas").Fill().
				Background(semantic.Surface.Background).
				Role(ui.RoleGroup).Label(locales.GraphCanvasLabel())

			bounds := canvas.Bounds()
			if bounds.W > 1 && bounds.H > 1 {
				gs.canvasW, gs.canvasH = bounds.W, bounds.H
				if !gs.fitted {
					gs.fitToBounds(bounds.W, bounds.H)
				}
			}

			// Hover tracking.
			hoveredIdx := -1
			if px, py, over := canvas.PointerPosition(); over {
				if gs.draggingNode >= 0 && gs.draggingNode < len(gs.sim.nodes) {
					hoveredIdx = gs.draggingNode
				} else if !gs.panning {
					hoveredIdx = gs.hitNode(px, py, k)
				}
			}
			if hoveredIdx >= 0 && hoveredIdx < len(gs.sim.nodes) {
				gs.hoveredID = gs.sim.nodes[hoveredIdx].ID
				canvas.Cursor(ui.CursorPointer)
			} else {
				gs.hoveredID = ""
				if gs.panning {
					canvas.Cursor(ui.CursorGrabbing)
				} else {
					canvas.Cursor(ui.CursorGrab)
				}
			}

			canvas.HandleInput(func(ev ui.InputEvent) bool {
				return s.handleGraphCanvasInput(ev, k)
			})

			selectedIdx := -1
			if idx, ok := gs.sim.index[gs.selectedID]; ok {
				selectedIdx = idx
			}
			dp := graphDrawParams{
				semantic:      semantic,
				sim:           &gs.sim,
				camX:          gs.camX,
				camY:          gs.camY,
				zoom:          gs.zoom,
				k:             k,
				colorByTag:    gs.colorByTag,
				hoveredIdx:    hoveredIdx,
				selectedIdx:   selectedIdx,
				spotlightTag:  gs.spotlightTag,
				activeNodeIdx: gs.sim.activeID,
			}
			canvas.Draw(func(p *ui.Painter, r ui.Rect) {
				if r.W > 1 && r.H > 1 {
					gs.canvasW, gs.canvasH = r.W, r.H
				}
				gs.drawConstellationCanvas(p, r, dp)
			})

			// Floating collapsible bottom-left Tag Legend.
			if gs.colorByTag && (len(gs.legend) > 0 || gs.legendOther > 0) {
				s.graphLegendView(c, semantic, k, animate)
			}

			// Floating bottom-right hover/selected metadata card.
			inspectIdx := selectedIdx
			if hoveredIdx >= 0 {
				inspectIdx = hoveredIdx
			}
			if inspectIdx >= 0 && inspectIdx < len(gs.sim.nodes) {
				s.graphInspectorCard(c, semantic, gs.sim.nodes[inspectIdx], inspectIdx, k, animate)
			}
		})
	})
}

func (s *State) handleGraphCanvasInput(ev ui.InputEvent, k float32) bool {
	gs := &s.graph
	switch ev.Kind {
	case ui.InputZoom:
		if ev.Scale > 0 {
			gs.zoomAt(ev.Scale, ev.X, ev.Y)
			return true
		}
	case ui.InputScroll:
		if ev.Precise && ev.Mods&(ui.Cmd|ui.Ctrl) == 0 {
			// Two-finger trackpad scroll pans smoothly.
			gs.camX += ev.DX / max(gs.zoom, graphFitMinZoom)
			gs.camY += ev.DY / max(gs.zoom, graphFitMinZoom)
			return true
		}
		if ev.DY != 0 {
			factor := float32(math.Exp(float64(-ev.DY) * 0.0025))
			gs.zoomAt(factor, ev.X, ev.Y)
			return true
		}
	case ui.InputPointerDown:
		if ev.Button != 0 {
			return false
		}
		gs.pressX, gs.pressY = ev.X, ev.Y
		gs.pressMods = ev.Mods
		gs.dragMoved = false
		hit := gs.hitNode(ev.X, ev.Y, k)
		if hit >= 0 && hit < len(gs.sim.nodes) {
			gs.draggingNode = hit
			gs.panning = false
			gs.selectedID = gs.sim.nodes[hit].ID
			gs.dragStartWorldX = gs.sim.x[hit]
			gs.dragStartWorldY = gs.sim.y[hit]
			wx, wy := gs.screenToWorld(ev.X, ev.Y, gs.canvasW, gs.canvasH)
			gs.grabOffX = gs.sim.x[hit] - float64(wx)
			gs.grabOffY = gs.sim.y[hit] - float64(wy)
			gs.dragWasPinned = gs.sim.pinned[hit]
			return true
		}
		gs.draggingNode = -1
		gs.panning = true
		gs.panStartX, gs.panStartY = ev.X, ev.Y
		gs.panCamX, gs.panCamY = gs.camX, gs.camY
		return true
	case ui.InputPointerMove:
		if gs.draggingNode >= 0 && gs.draggingNode < len(gs.sim.nodes) {
			if !gs.dragMoved {
				dx := ev.X - gs.pressX
				dy := ev.Y - gs.pressY
				if dx*dx+dy*dy <= 16 {
					return true
				}
				gs.dragMoved = true
				gs.sim.pinned[gs.draggingNode] = true
			}
			wx, wy := gs.screenToWorld(ev.X, ev.Y, gs.canvasW, gs.canvasH)
			gs.sim.x[gs.draggingNode] = float64(wx) + gs.grabOffX
			gs.sim.y[gs.draggingNode] = float64(wy) + gs.grabOffY
			gs.sim.vx[gs.draggingNode] = 0
			gs.sim.vy[gs.draggingNode] = 0
			gs.sim.wake(0.28)
			return true
		}
		if gs.panning {
			dx := ev.X - gs.panStartX
			dy := ev.Y - gs.panStartY
			if dx*dx+dy*dy > 9 {
				gs.dragMoved = true
			}
			gs.camX = gs.panCamX - dx/max(gs.zoom, graphFitMinZoom)
			gs.camY = gs.panCamY - dy/max(gs.zoom, graphFitMinZoom)
			return true
		}
	case ui.InputPointerUp:
		if gs.draggingNode >= 0 && gs.draggingNode < len(gs.sim.nodes) {
			idx := gs.draggingNode
			node := gs.sim.nodes[idx]
			gs.draggingNode = -1
			if ev.Canceled {
				gs.sim.x[idx] = gs.dragStartWorldX
				gs.sim.y[idx] = gs.dragStartWorldY
				gs.sim.vx[idx] = 0
				gs.sim.vy[idx] = 0
				gs.sim.pinned[idx] = gs.dragWasPinned
				return true
			}
			if gs.dragMoved {
				gs.pinnedIDs[node.ID] = true
				gs.sim.pinned[idx] = true
			} else {
				gs.sim.pinned[idx] = gs.dragWasPinned
				gs.selectedID = node.ID
				if ev.Clicks >= 2 {
					alongside := (ev.Mods|gs.pressMods)&(ui.Cmd|ui.Super|ui.Alt) != 0
					s.activateGraphNode(node, alongside)
				}
			}
			return true
		}
		if gs.panning {
			gs.panning = false
			if ev.Canceled {
				gs.camX = gs.panCamX
				gs.camY = gs.panCamY
				return true
			}
			if !gs.dragMoved {
				gs.selectedID = ""
				gs.spotlightTag = ""
			}
			return true
		}
	}
	return false
}

func formatGraphTagFilter(raw string) string {
	tag := strings.TrimPrefix(strings.TrimSpace(raw), "#")
	if tag == "" {
		return ""
	}
	lower := strings.ToLower(tag)
	if lower == "none" || lower == "any" || strings.HasPrefix(tag, "-") {
		return "$tag:" + tag
	}
	if _, ok := tags.CanonInline(tag); !ok {
		return "$tag:" + tag
	}
	return "#" + tag
}

func graphNodeLinkCounts(sim *graphSim, node GraphNode, idx int) (inDeg, outDeg int) {
	if node.effectiveKind() == GraphNodeTag {
		if idx >= 0 && idx < len(sim.inDeg) && len(sim.edges) > 0 {
			return sim.inDeg[idx], sim.outDeg[idx]
		}
		return node.InDegree, node.OutDegree
	}
	if idx >= 0 && idx < len(sim.linkInDeg) && len(sim.edges) > 0 {
		return sim.linkInDeg[idx], sim.linkOutDeg[idx]
	}
	return node.InDegree, node.OutDegree
}

func (s *State) activateGraphNode(node GraphNode, alongside bool) {
	if node.effectiveKind() == GraphNodeTag {
		tagKey := graphNodeTagKey(node)
		if tagKey == "" {
			return
		}
		if alongside && s.OnTagClick != nil {
			s.CloseGraph()
			s.OnTagClick(tagKey, false)
			return
		}
		s.SetGraphFilter(formatGraphTagFilter(tagKey))
		return
	}
	if !node.Unresolved && node.Path != "" && s.OpenGraphNode != nil {
		s.CloseGraph()
		s.OpenGraphNode(node.Path, alongside)
	}
}

func (s *State) graphControlStrip(c *ui.Context, semantic theme.Theme, k, topInset float32, animate bool) {
	gs := &s.graph
	noteCount := 0
	for _, nd := range gs.sim.nodes {
		if nd.effectiveKind() != GraphNodeTag {
			noteCount++
		}
	}
	edgeCount := len(gs.sim.edges)

	ui.Row(c).Key("graph-header").WidthPercent(100).
		Padding(max(10*k, topInset+4*k), 16*k, 10*k, 16*k).
		Gap(8*k).AlignItems(ui.Center).Wrap().
		Background(semantic.Surface.Elevated).Children(func() {
		// Title + live stats
		ui.Row(c).Key("graph-title-group").Gap(6 * k).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, components.IconGlobe.SVG()).FontSize(14 * k).TextColor(semantic.Accent.Foreground)
			components.Label(c, locales.GraphKnowledgeTitle(), theme.TextDefault, semantic.Text.Heading).SingleLine()
			components.Label(c, locales.GraphStats(thousands(noteCount), thousands(edgeCount)), theme.TextXSmall, semantic.Text.Muted).
				SingleLine().FontFeatures("tnum")
		})

		// [Global | Local] segmented toggle
		ui.Row(c).Key("graph-scope-seg").Height(26*k).Padding(2*k).Gap(2*k).Radius(6*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).AlignItems(ui.Center).Shrink(0).Children(func() {
			globalStyle, localStyle := components.SubtleButton, components.SubtleButton
			if gs.scope == "local" {
				localStyle = components.PrimaryButton
			} else {
				globalStyle = components.PrimaryButton
			}
			components.Button{
				Key: "graph-scope-global", Label: locales.GraphScopeGlobal(),
				Style: globalStyle, Size: components.CompactButton, Animate: animate,
				Action: func() {
					if gs.scope != "global" {
						gs.scope = "global"
						gs.needsReload = true
						gs.fitted = false
					}
				},
			}.View(c, semantic)
			components.Button{
				Key: "graph-scope-local", Label: locales.GraphScopeLocal(),
				Style: localStyle, Size: components.CompactButton, Animate: animate,
				Action: func() {
					if gs.scope != "local" {
						gs.scope = "local"
						gs.needsReload = true
						gs.fitted = false
					}
				},
			}.View(c, semantic)
		})

		// [1-hop | 2-hop | 3-hop] in local mode
		if gs.scope == "local" {
			ui.Row(c).Key("graph-hops-seg").Height(26*k).Padding(2*k).Gap(2*k).Radius(6*k).
				Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).AlignItems(ui.Center).Shrink(0).Children(func() {
				for _, h := range []int{1, 2, 3} {
					hop := h
					st := components.SubtleButton
					if gs.localHops == hop {
						st = components.PrimaryButton
					}
					components.Button{
						Key: fmt.Sprintf("graph-hop-%d", hop), Label: locales.GraphHopsFormat(fmt.Sprint(hop)),
						Style: st, Size: components.CompactButton, Animate: animate,
						Action: func() {
							if gs.localHops != hop {
								gs.localHops = hop
								gs.needsReload = true
								gs.fitted = false
							}
						},
					}.View(c, semantic)
				}
			})
		}

		// Debounced filter input
		ui.Row(c).Key("graph-filter-box").Width(200*k).Height(26*k).PaddingX(8*k).Gap(4*k).
			Radius(6*k).AlignItems(ui.Center).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Shrink(0).Children(func() {
			before := gs.filterInput
			in := ui.TextInputBase(c.Key("graph-filter-in"), &gs.filterInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.GraphFilterPlaceholder()).
				Label(locales.GraphFilterPlaceholder())
			gs.filterFocused = in.Focused()
			if gs.focusFilter {
				gs.focusFilter = false
				in.Focus()
			}
			if gs.filterInput != before {
				gs.filterPending = true
				gs.filterDue = c.Now().Add(graphFilterDebounce)
				c.After(graphFilterDebounce)
			}
			in.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEscape {
					gs.handle.Focus(c)
					return true
				}
				if key.Key == ui.KeyEnter {
					gs.filterInput = key.Text()
					gs.filterApplied = gs.filterInput
					gs.filterPending = false
					gs.needsReload = true
					return true
				}
				return false
			})
			if strings.TrimSpace(gs.filterInput) != "" {
				clr := ui.ButtonBase(c.Key("graph-filter-clr")).PaddingX(3*k).Radius(4*k).
					FocusRing(false).KeepFocus().Cursor(ui.CursorPointer).Label(locales.GraphClearFilter())
				if clr.Clicked() {
					s.SetGraphFilter("")
				}
				clr.Children(func() {
					components.Label(c, "×", theme.TextSmall, semantic.Text.Muted)
				})
			}
		})

		// Toggle pills
		togglePill := func(key, label string, on bool, onClick func()) {
			st := components.SubtleButton
			if on {
				st = components.PrimaryButton
			}
			components.Button{
				Key: key, Label: label, Style: st, Size: components.CompactButton, Animate: animate, Action: onClick,
			}.View(c, semantic)
		}
		togglePill("graph-tog-tags", locales.GraphToggleTags(), gs.showTags, func() {
			gs.showTags = !gs.showTags
			gs.needsReload = true
		})
		togglePill("graph-tog-color", locales.GraphToggleColorByTag(), gs.colorByTag, func() {
			gs.colorByTag = !gs.colorByTag
		})
		togglePill("graph-tog-orphans", locales.GraphToggleOrphans(), gs.showOrphans, func() {
			gs.showOrphans = !gs.showOrphans
			gs.needsReload = true
		})
		togglePill("graph-tog-unresolved", locales.GraphToggleUnresolved(), gs.showUnresolved, func() {
			gs.showUnresolved = !gs.showUnresolved
			gs.needsReload = true
		})

		ui.Box(c).Grow(1).MinWidth(0)

		components.Button{
			Key: "graph-fit-btn", Label: locales.GraphFitView(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				gs.fitToBounds(gs.canvasW, gs.canvasH)
			},
		}.View(c, semantic)

		components.Button{
			Key: "graph-close-btn", Label: locales.GraphClose(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: s.CloseGraph,
		}.View(c, semantic)
	})
}

func (s *State) graphLegendView(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	gs := &s.graph
	ui.Column(c).Key("graph-legend").Absolute().Left(14*k).Bottom(14*k).ZIndex(10).
		MaxWidth(210*k).Padding(8*k, 10*k, 8*k, 10*k).Gap(4*k).Radius(8*k).
		Background(semantic.Surface.Elevated.Alpha(0.94)).Border(1, semantic.Border.Variant).Children(func() {
		head := ui.ButtonBase(c.Key("graph-legend-toggle")).WidthPercent(100).
			FocusRing(false).KeepFocus().Cursor(ui.CursorPointer).Label(locales.GraphLegendTitle())
		if head.Clicked() {
			gs.legendOpen = !gs.legendOpen
		}
		head.Children(func() {
			ui.Row(c).WidthPercent(100).Gap(6 * k).AlignItems(ui.Center).Children(func() {
				components.Label(c, locales.GraphLegendTitle(), theme.TextXSmall, semantic.Text.Heading).Grow(1).MinWidth(0).SingleLine()
				chev := components.IconChevronDown.SVG()
				if !gs.legendOpen {
					chev = components.IconChevronRight.SVG()
				}
				ui.Icon(c, chev).FontSize(11 * k).TextColor(semantic.Icon.Muted)
			})
		})
		if !gs.legendOpen {
			return
		}
		for _, entry := range gs.legend {
			tag := entry.tag
			active := gs.spotlightTag == tag
			col := graphClusterColor(tag, semantic)
			row := ui.ButtonBase(c.Key("graph-leg-"+tag)).WidthPercent(100).
				Padding(2*k, 4*k, 2*k, 4*k).Radius(4*k).
				FocusRing(false).KeepFocus().Cursor(ui.CursorPointer).Label("#" + tag)
			if active {
				row.Background(semantic.Surface.Inset)
			}
			if row.Clicked() {
				if row.ClickModifiers()&(ui.Cmd|ui.Super) != 0 {
					s.SetGraphFilter(formatGraphTagFilter(tag))
				} else if gs.spotlightTag == tag {
					gs.spotlightTag = ""
				} else {
					gs.spotlightTag = tag
				}
			}
			row.Children(func() {
				ui.Row(c).WidthPercent(100).Gap(6 * k).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(7*k, 7*k).Radius(4 * k).Background(col).Shrink(0)
					components.Label(c, "#"+tag, theme.TextXSmall, semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
					components.Label(c, thousands(entry.count), theme.TextXSmall, semantic.Text.Muted).Shrink(0).SingleLine().FontFeatures("tnum")
				})
			})
		}
		if gs.legendOther > 0 {
			ui.Row(c).WidthPercent(100).Padding(2*k, 4*k, 2*k, 4*k).Gap(6*k).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(7*k, 7*k).Radius(4 * k).Background(semantic.Text.Muted.Alpha(0.55)).Shrink(0)
				components.Label(c, locales.GraphLegendOther(), theme.TextXSmall, semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()
				components.Label(c, thousands(gs.legendOther), theme.TextXSmall, semantic.Text.Muted).Shrink(0).SingleLine().FontFeatures("tnum")
			})
		}
	})
}

func (s *State) graphInspectorCard(c *ui.Context, semantic theme.Theme, node GraphNode, idx int, k float32, animate bool) {
	gs := &s.graph
	inDeg, outDeg := graphNodeLinkCounts(&gs.sim, node, idx)
	folder := strings.TrimSpace(node.Folder)
	if folder == "" && node.RelPath != "" {
		dir := filepath.Dir(node.RelPath)
		if dir != "." && dir != "/" {
			folder = dir
		}
	}

	ui.Column(c).Key("graph-inspector-card").Absolute().Right(14*k).Bottom(14*k).ZIndex(10).
		Width(260*k).Padding(10*k, 12*k, 10*k, 12*k).Gap(6*k).Radius(9*k).
		Background(semantic.Surface.Elevated.Alpha(0.96)).Border(1, semantic.Border.Variant).Children(func() {
		title := node.Title
		if title == "" {
			title = node.ID
		}
		components.Label(c, title, theme.TextSmall, semantic.Text.Heading).SingleLine()
		if folder != "" {
			components.Label(c, folder, theme.TextXSmall, semantic.Text.Muted).SingleLine()
		}
		ui.Row(c).Gap(10 * k).AlignItems(ui.Center).Children(func() {
			components.Label(c, locales.GraphCardBacklinks(thousands(inDeg)), theme.TextXSmall, semantic.Text.Muted).SingleLine().FontFeatures("tnum")
			components.Label(c, locales.GraphCardOutlinks(thousands(outDeg)), theme.TextXSmall, semantic.Text.Muted).SingleLine().FontFeatures("tnum")
		})
		if len(node.Tags) > 0 {
			pad := theme.Space04.DIPs(s.Settings.UIFontSize)
			ui.Row(c).WidthPercent(100).Wrap().Gap(4 * k).AlignItems(ui.Center).Children(func() {
				limit := min(len(node.Tags), 6)
				for _, raw := range node.Tags[:limit] {
					tag := strings.TrimPrefix(strings.TrimSpace(raw), "#")
					if tag == "" {
						continue
					}
					tb := ui.ButtonBase(c.Key("graph-card-tag-"+tag)).Shrink(0).
						Radius(3 * k).FocusRing(false).KeepFocus().Cursor(ui.CursorPointer).Label("#" + tag)
					if tb.Clicked() {
						if tb.ClickModifiers()&(ui.Cmd|ui.Super) != 0 && s.OnTagClick != nil {
							s.CloseGraph()
							s.OnTagClick(tag, tb.ClickModifiers()&ui.Alt != 0)
						} else {
							s.SetGraphFilter(formatGraphTagFilter(tag))
						}
					}
					tb.Children(func() {
						components.TagChip(c, "#"+tag, theme.TextXSmall, pad, 160*k, semantic.Tag.Background, semantic.Tag.Foreground).Shrink(0)
					})
				}
			})
		}
		if node.effectiveKind() != GraphNodeUnresolved && (node.Path != "" || node.effectiveKind() == GraphNodeTag) {
			ui.Row(c).WidthPercent(100).Justify(ui.End).Padding(2*k, 0, 0, 0).Children(func() {
				components.Button{
					Key: "graph-card-open", Label: locales.GraphOpenNote(),
					Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
					Action: func() { s.activateGraphNode(node, false) },
				}.View(c, semantic)
			})
		}
	})
}
