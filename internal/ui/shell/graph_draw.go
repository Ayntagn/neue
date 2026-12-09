package shell

import (
	"hash/fnv"
	"math"
	"strings"

	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// 9 muted, harmonious cluster hues tuned for warm paper (light) and deep slate (dark).
var (
	graphTagPaletteLight = [9]ui.Color{
		ui.RGB(78, 128, 102), // sage
		ui.RGB(74, 114, 152), // slate blue
		ui.RGB(174, 98, 76),  // warm terracotta
		ui.RGB(132, 92, 148), // soft plum
		ui.RGB(164, 124, 54), // muted ochre
		ui.RGB(62, 134, 136), // dusty teal
		ui.RGB(166, 88, 112), // rose clay
		ui.RGB(116, 132, 64), // olive moss
		ui.RGB(94, 102, 166), // indigo mist
	}
	graphTagPaletteDark = [9]ui.Color{
		ui.RGB(118, 186, 148), // sage
		ui.RGB(114, 164, 212), // slate blue
		ui.RGB(218, 136, 112), // warm terracotta
		ui.RGB(178, 136, 198), // soft plum
		ui.RGB(214, 174, 98),  // muted ochre
		ui.RGB(102, 186, 188), // dusty teal
		ui.RGB(214, 130, 156), // rose clay
		ui.RGB(162, 182, 104), // olive moss
		ui.RGB(142, 152, 222), // indigo mist
	}
)

// graphClusterColor returns the deterministic muted cluster color for a
// primary tag key (or neutral muted ink when untagged).
func graphClusterColor(primaryTag string, semantic theme.Theme) ui.Color {
	key := strings.TrimSpace(strings.ToLower(primaryTag))
	if key == "" {
		return semantic.Text.Muted.Alpha(0.76)
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	idx := int(h.Sum32() % uint32(len(graphTagPaletteLight)))
	if semantic.Dark {
		return graphTagPaletteDark[idx]
	}
	return graphTagPaletteLight[idx]
}

// drawGraphDiamond paints a crisp rotated-square diamond for #tag hub nodes:
// a 1.5pt outer ring and an inner filled core.
func drawGraphDiamond(p *ui.Painter, cx, cy, r float32, core, ring ui.Color, ringW float32) {
	var outer ui.Path
	outer.MoveTo(cx, cy-r)
	outer.LineTo(cx+r, cy)
	outer.LineTo(cx, cy+r)
	outer.LineTo(cx-r, cy)
	outer.Close()

	ir := r * 0.56
	var inner ui.Path
	inner.MoveTo(cx, cy-ir)
	inner.LineTo(cx+ir, cy)
	inner.LineTo(cx, cy+ir)
	inner.LineTo(cx-ir, cy)
	inner.Close()

	p.FillPath(&inner, core)
	p.StrokePath(&outer, ringW, ring)
}

func truncateGraphLabel(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

// labelGrid tracks 8px screen-space occupancy cells for O(1) non-overlapping label placement.
type labelGrid struct {
	originX, originY float32
	cell             float32
	cols, rows       int
	used             []bool
}

func newLabelGrid(r ui.Rect, cell float32, reuse []bool) labelGrid {
	if cell < 4 {
		cell = 4
	}
	cols := int(math.Ceil(float64(max(1, r.W)/cell))) + 1
	rows := int(math.Ceil(float64(max(1, r.H)/cell))) + 1
	// Cap grid size defensively on huge displays.
	if cols > 1024 {
		cols = 1024
		cell = max(cell, r.W/float32(cols))
	}
	if rows > 1024 {
		rows = 1024
		cell = max(cell, r.H/float32(rows))
	}
	need := cols * rows
	var used []bool
	if cap(reuse) >= need {
		used = reuse[:need]
		clear(used)
	} else {
		used = make([]bool, need)
	}
	return labelGrid{
		originX: r.X,
		originY: r.Y,
		cell:    cell,
		cols:    cols,
		rows:    rows,
		used:    used,
	}
}

func (g *labelGrid) tryPlace(x, y, w, h float32) bool {
	c0 := int((x - g.originX) / g.cell)
	r0 := int((y - g.originY) / g.cell)
	c1 := int((x + w - g.originX) / g.cell)
	r1 := int((y + h - g.originY) / g.cell)
	if c0 < 0 || r0 < 0 || c1 >= g.cols || r1 >= g.rows {
		return false
	}
	for row := r0; row <= r1; row++ {
		base := row * g.cols
		for col := c0; col <= c1; col++ {
			if g.used[base+col] {
				return false
			}
		}
	}
	for row := r0; row <= r1; row++ {
		base := row * g.cols
		for col := c0; col <= c1; col++ {
			g.used[base+col] = true
		}
	}
	return true
}

type graphDrawParams struct {
	semantic      theme.Theme
	sim           *graphSim
	camX, camY    float32
	zoom          float32
	k             float32
	colorByTag    bool
	hoveredIdx    int
	selectedIdx   int
	spotlightTag  string
	activeNodeIdx int
}

func (s *graphState) worldToScreen(wx, wy, canvasW, canvasH float32) (float32, float32) {
	sx := (wx-s.camX)*s.zoom + canvasW*0.5
	sy := (wy-s.camY)*s.zoom + canvasH*0.5
	return sx, sy
}

func (s *graphState) screenToWorld(sx, sy, canvasW, canvasH float32) (float32, float32) {
	wx := (sx-canvasW*0.5)/max(s.zoom, 0.01) + s.camX
	wy := (sy-canvasH*0.5)/max(s.zoom, 0.01) + s.camY
	return wx, wy
}

func graphVisualRadius(baseR, zoom, k float32) float32 {
	// Gently scale node radii with sqrt(zoom) so hubs stay legible zoomed out
	// and never bloat into giant blobs at 4x zoom.
	zScale := clampF32(float32(math.Sqrt(float64(max(zoom, 0.1)))), 0.65, 1.75)
	return clampF32(baseR*zScale*k, 2.2*k, 16*k)
}

func (s *graphState) drawConstellationCanvas(p *ui.Painter, r ui.Rect, dp graphDrawParams) {
	sim := dp.sim
	n := len(sim.nodes)
	if n == 0 {
		return
	}

	// Build O(1) spotlight membership mask when hovering/selecting a node or tag cluster.
	focusIdx := dp.hoveredIdx
	if focusIdx < 0 {
		focusIdx = dp.selectedIdx
	}
	spotlightActive := focusIdx >= 0 || dp.spotlightTag != ""
	if cap(s.focusMask) < n {
		s.focusMask = make([]bool, n)
	} else {
		s.focusMask = s.focusMask[:n]
		clear(s.focusMask)
	}
	if focusIdx >= 0 && focusIdx < n {
		s.focusMask[focusIdx] = true
		for _, nb := range sim.adj[focusIdx] {
			if nb >= 0 && nb < n {
				s.focusMask[nb] = true
			}
		}
	} else if dp.spotlightTag != "" {
		for i := 0; i < n; i++ {
			if sim.clusterKey[i] == dp.spotlightTag {
				s.focusMask[i] = true
			}
		}
	}

	// Project world positions into screen coordinates once for edges, nodes, and labels.
	if cap(s.screenX) < n {
		s.screenX = make([]float32, n)
		s.screenY = make([]float32, n)
		s.screenR = make([]float32, n)
	} else {
		s.screenX = s.screenX[:n]
		s.screenY = s.screenY[:n]
		s.screenR = s.screenR[:n]
	}
	for i := 0; i < n; i++ {
		sx, sy := s.worldToScreen(float32(sim.x[i]), float32(sim.y[i]), r.W, r.H)
		s.screenX[i] = r.X + sx
		s.screenY[i] = r.Y + sy
		s.screenR[i] = graphVisualRadius(sim.radius[i], dp.zoom, dp.k)
	}

	// 1. Edges pass (cull completely offscreen segments; dim non-incident edges to ~4%).
	baseLinkInk := dp.semantic.Text.Muted.Alpha(0.24)
	baseMemberInk := dp.semantic.Text.Muted.Alpha(0.15)
	baseParentInk := dp.semantic.Text.Muted.Alpha(0.32)
	dimEdgeInk := dp.semantic.Text.Muted.Alpha(0.04)
	hiLinkInk := dp.semantic.Accent.Foreground.Alpha(0.78)
	minX, maxX := r.X-24, r.X+r.W+24
	minY, maxY := r.Y-24, r.Y+r.H+24

	for _, e := range sim.edges {
		x0, y0 := s.screenX[e.src], s.screenY[e.src]
		x1, y1 := s.screenX[e.dst], s.screenY[e.dst]
		if (x0 < minX && x1 < minX) || (x0 > maxX && x1 > maxX) ||
			(y0 < minY && y1 < minY) || (y0 > maxY && y1 > maxY) {
			continue
		}

		incident := false
		if focusIdx >= 0 {
			incident = e.src == focusIdx || e.dst == focusIdx
		} else if dp.spotlightTag != "" {
			incident = s.focusMask[e.src] && s.focusMask[e.dst]
		}

		var ink ui.Color
		w := float32(0.85) * dp.k
		if spotlightActive && !incident {
			ink = dimEdgeInk
			w = 0.65 * dp.k
		} else if incident {
			if e.kind == GraphEdgeMembership && dp.colorByTag {
				ck := sim.clusterKey[e.dst]
				if ck == "" {
					ck = sim.clusterKey[e.src]
				}
				ink = graphClusterColor(ck, dp.semantic).Alpha(0.72)
			} else {
				ink = hiLinkInk
			}
			w = 1.35 * dp.k
		} else {
			switch e.kind {
			case GraphEdgeMembership:
				w = 0.65 * dp.k
				if dp.colorByTag {
					ck := sim.clusterKey[e.dst]
					if ck == "" {
						ck = sim.clusterKey[e.src]
					}
					ink = graphClusterColor(ck, dp.semantic).Alpha(0.18)
				} else {
					ink = baseMemberInk
				}
			case GraphEdgeTagParent:
				w = 1.1 * dp.k
				if dp.colorByTag {
					ink = graphClusterColor(sim.clusterKey[e.src], dp.semantic).Alpha(0.36)
				} else {
					ink = baseParentInk
				}
			default:
				ink = baseLinkInk
			}
		}

		p.StrokePolyline([][2]float32{{x0, y0}, {x1, y1}}, w, ink)
	}

	// 2. Nodes pass (notes = circles, #tag hubs = crisp diamonds, unresolved = hollow rings).
	neutralDot := dp.semantic.Text.Muted.Alpha(0.76)
	accent := dp.semantic.Accent.Foreground
	bg := dp.semantic.Surface.Background

	for i, nd := range sim.nodes {
		cx, cy := s.screenX[i], s.screenY[i]
		rad := s.screenR[i]
		if cx+rad+8 < r.X || cx-rad-8 > r.X+r.W || cy+rad+8 < r.Y || cy-rad-8 > r.Y+r.H {
			continue
		}

		dimmed := spotlightActive && !s.focusMask[i]
		isHovered := i == dp.hoveredIdx
		isSelected := i == dp.selectedIdx
		isActive := i == dp.activeNodeIdx

		col := neutralDot
		if dp.colorByTag {
			col = graphClusterColor(sim.clusterKey[i], dp.semantic)
		}
		if isActive && !dp.colorByTag {
			col = accent
		}
		if dimmed {
			col = col.Alpha(0.16)
		}

		switch nd.effectiveKind() {
		case GraphNodeTag:
			// Crisp diamond with 1.5pt outer ring + inner core.
			ringCol := col
			coreCol := col.Alpha(0.88)
			if dimmed {
				coreCol = col.Alpha(0.16)
			}
			if isHovered || isSelected {
				ringCol = accent
				coreCol = col
			}
			// Clear backdrop behind diamond so edges don't visually clutter the ring.
			if !dimmed {
				var clearDiamond ui.Path
				clearDiamond.MoveTo(cx, cy-rad)
				clearDiamond.LineTo(cx+rad, cy)
				clearDiamond.LineTo(cx, cy+rad)
				clearDiamond.LineTo(cx-rad, cy)
				clearDiamond.Close()
				p.FillPath(&clearDiamond, bg)
			}
			drawGraphDiamond(p, cx, cy, rad, coreCol, ringCol, 1.5*dp.k)

		case GraphNodeUnresolved:
			box := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			strokeCol := dp.semantic.Text.Muted.Alpha(0.55)
			if dimmed {
				strokeCol = dp.semantic.Text.Muted.Alpha(0.14)
			} else if isHovered || isSelected {
				strokeCol = accent
			}
			p.Fill(box, bg, rad)
			p.Stroke(box, strokeCol, rad, 1.25*dp.k)

		default:
			// Filled circle note node.
			box := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			p.Fill(box, col, rad)
			if isActive || isSelected || isHovered {
				ringR := rad + 2.5*dp.k
				ringBox := ui.Rect{X: cx - ringR, Y: cy - ringR, W: ringR * 2, H: ringR * 2}
				ringInk := accent
				if dimmed {
					ringInk = accent.Alpha(0.25)
				}
				p.Stroke(ringBox, ringInk, ringR, 1.5*dp.k)
			}
		}

		// Subtle pin indicator dot on manually dragged/pinned nodes.
		if sim.pinned[i] {
			pr := max(float32(2.0), 2.2*dp.k)
			pinCol := dp.semantic.Text.Heading
			if dimmed {
				pinCol = pinCol.Alpha(0.22)
			}
			p.Fill(ui.Rect{X: cx + rad*0.55 - pr, Y: cy - rad*0.75 - pr, W: pr * 2, H: pr * 2}, pinCol, pr)
		}
	}

	// 3. Smart Non-Overlapping Labels (8px occupancy grid, strict priority order).
	grid := newLabelGrid(r, 8*dp.k, s.labelGridUsed)
	s.labelGridUsed = grid.used
	if cap(s.placed) < n {
		s.placed = make([]bool, n)
	} else {
		s.placed = s.placed[:n]
		clear(s.placed)
	}
	placed := s.placed

	// Reserve node discs for hovered/selected so labels don't draw over them.
	drawLabelFor := func(i int, emphasized bool) {
		if i < 0 || i >= n || placed[i] {
			return
		}
		title := strings.TrimSpace(sim.nodes[i].Title)
		if title == "" {
			return
		}
		cx, cy := s.screenX[i], s.screenY[i]
		rad := s.screenR[i]
		if cx < r.X+4 || cx > r.X+r.W-4 || cy < r.Y+4 || cy > r.Y+r.H-4 {
			return
		}
		dimmed := spotlightActive && !s.focusMask[i]
		if dimmed && !emphasized {
			return
		}

		label := truncateGraphLabel(title, 28)
		fontSize := float32(10.5) * dp.k
		if emphasized || sim.nodes[i].effectiveKind() == GraphNodeTag {
			fontSize = 11.2 * dp.k
		}
		tw, th := p.MeasureText(0, ui.Span{Text: label, Font: theme.UIFontFamily, Size: fontSize})
		if tw <= 0 {
			tw = float32(len([]rune(label))) * fontSize * 0.56
		}
		if th <= 0 {
			th = fontSize * 1.25
		}

		lx := cx + rad + 5*dp.k
		ly := cy - th*0.5
		// If placing on the right clips out of canvas, flip to left of node.
		if lx+tw+4*dp.k > r.X+r.W {
			lx = cx - rad - 5*dp.k - tw
		}
		if !grid.tryPlace(lx-2*dp.k, ly-1*dp.k, tw+4*dp.k, th+2*dp.k) {
			return
		}
		placed[i] = true

		ink := dp.semantic.Text.Muted
		if emphasized {
			ink = dp.semantic.Text.Heading
		} else if sim.nodes[i].effectiveKind() == GraphNodeTag {
			if dp.colorByTag {
				ink = graphClusterColor(sim.clusterKey[i], dp.semantic)
			} else {
				ink = dp.semantic.Text.Default
			}
		} else if spotlightActive && s.focusMask[i] {
			ink = dp.semantic.Text.Default
		}

		// Subtle translucent pill backdrop behind emphasized or tag labels for legibility.
		if emphasized {
			pill := ui.Rect{X: lx - 3 * dp.k, Y: ly - 1 * dp.k, W: tw + 6 * dp.k, H: th + 2 * dp.k}
			p.Fill(pill, dp.semantic.Surface.Background.Alpha(0.84), 3*dp.k)
		}
		p.Text(lx, ly, label, fontSize, ink)
	}

	// Priority 1: Hovered node.
	if dp.hoveredIdx >= 0 {
		drawLabelFor(dp.hoveredIdx, true)
	}
	// Priority 2: Selected node.
	if dp.selectedIdx >= 0 {
		drawLabelFor(dp.selectedIdx, true)
	}
	// Priority 3: Hovered / selected 1-hop neighbors (pre-sorted highest degree first).
	if focusIdx >= 0 && focusIdx < n {
		for _, nb := range sim.adj[focusIdx] {
			drawLabelFor(nb, false)
		}
	}
	// Priority 4: #tag hub nodes (pre-sorted highest degree first).
	for _, ti := range sim.tagHubsByDeg {
		drawLabelFor(ti, false)
	}
	// Priority 5: Active note.
	if dp.activeNodeIdx >= 0 {
		drawLabelFor(dp.activeNodeIdx, true)
	}
	// Priority 6: Top-K remaining nodes by degree (pre-sorted), scaling with zoom^2.
	topK := int(24.0 * dp.zoom * dp.zoom)
	if topK < 8 {
		topK = 8
	}
	if topK > 180 {
		topK = 180
	}
	if dp.spotlightTag != "" {
		topK = max(topK, 48)
	}
	considered := 0
	for _, idx := range sim.nodesByDeg {
		if placed[idx] {
			continue
		}
		if spotlightActive && !s.focusMask[idx] {
			continue
		}
		drawLabelFor(idx, false)
		considered++
		if considered >= topK {
			break
		}
	}
}

// drawLocalGraphCanvas paints the compact 240×160 local graph inside Sheet Info (⌘I).
func drawLocalGraphCanvas(p *ui.Painter, r ui.Rect, semantic theme.Theme, g GraphData, pts []GraphPoint, idx map[string]int, hoveredIdx int, k float32) {
	hoveredID := ""
	if hoveredIdx >= 0 && hoveredIdx < len(pts) {
		hoveredID = pts[hoveredIdx].Node.ID
	}
	edgeInk := semantic.Text.Muted.Alpha(0.26)
	hoverEdgeInk := semantic.Accent.Foreground.Alpha(0.76)
	dimEdgeInk := semantic.Text.Muted.Alpha(0.06)

	for _, e := range g.Edges {
		si, okS := idx[e.Source]
		ti, okT := idx[e.Target]
		if !okS || !okT {
			continue
		}
		ink := edgeInk
		w := float32(0.8)
		if hoveredID != "" {
			if e.Source == hoveredID || e.Target == hoveredID {
				ink = hoverEdgeInk
				w = 1.25
			} else {
				ink = dimEdgeInk
			}
		}
		p.StrokePolyline([][2]float32{
			{r.X + pts[si].X, r.Y + pts[si].Y},
			{r.X + pts[ti].X, r.Y + pts[ti].Y},
		}, w, ink)
	}

	accent := semantic.Accent.Foreground
	bg := semantic.Surface.Inset
	for i, pt := range pts {
		rad := clampF32(pt.Radius*0.55*k, 2.5*k, 6.0*k)
		cx, cy := r.X+pt.X, r.Y+pt.Y
		isActive := pt.Node.Active || (g.ActiveID != "" && pt.Node.ID == g.ActiveID)
		isHovered := i == hoveredIdx

		col := graphClusterColor(graphNodeClusterKey(pt.Node), semantic)
		if isActive {
			col = accent
		}
		switch pt.Node.effectiveKind() {
		case GraphNodeTag:
			drawGraphDiamond(p, cx, cy, rad, col.Alpha(0.88), col, 1.3*k)
		case GraphNodeUnresolved:
			box := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			p.Fill(box, bg, rad)
			p.Stroke(box, semantic.Text.Muted.Alpha(0.55), rad, 1.1*k)
		default:
			box := ui.Rect{X: cx - rad, Y: cy - rad, W: rad * 2, H: rad * 2}
			p.Fill(box, col, rad)
			if isActive || isHovered {
				rr := rad + 2*k
				p.Stroke(ui.Rect{X: cx - rr, Y: cy - rr, W: rr * 2, H: rr * 2}, accent, rr, 1.25*k)
			}
		}
	}

	// Show label for hovered node (or active node if none hovered).
	labelIdx := hoveredIdx
	if labelIdx < 0 {
		for i, pt := range pts {
			if pt.Node.Active || (g.ActiveID != "" && pt.Node.ID == g.ActiveID) {
				labelIdx = i
				break
			}
		}
	}
	if labelIdx >= 0 && labelIdx < len(pts) && pts[labelIdx].Node.Title != "" {
		pt := pts[labelIdx]
		lbl := truncateGraphLabel(pt.Node.Title, 22)
		fontSize := 10.5 * k
		tw, th := p.MeasureText(0, ui.Span{Text: lbl, Font: theme.UIFontFamily, Size: fontSize})
		lx := r.X + pt.X + 7*k
		ly := r.Y + pt.Y - th*0.5
		if lx+tw+4*k > r.X+r.W {
			lx = r.X + pt.X - 7*k - tw
		}
		lx = clampF32(lx, r.X+4*k, max(r.X+4*k, r.X+r.W-tw-4*k))
		ly = clampF32(ly, r.Y+4*k, max(r.Y+4*k, r.Y+r.H-th-4*k))
		p.Fill(ui.Rect{X: lx - 3 * k, Y: ly - 1 * k, W: tw + 6 * k, H: th + 2 * k}, bg.Alpha(0.88), 3*k)
		p.Text(lx, ly, lbl, fontSize, semantic.Text.Heading)
	}
}
