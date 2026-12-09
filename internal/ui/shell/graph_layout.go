package shell

import (
	"hash/fnv"
	"math"
	"slices"
	"strings"
	"time"
)

// GraphPoint is one settled node position produced by ComputeGraphLayout.
type GraphPoint struct {
	Node   GraphNode
	X, Y   float32
	Radius float32
}

const (
	graphAlphaStart = 1.0
	graphAlphaMin   = 0.005
	graphAlphaDecay = 0.965
	graphVelDecay   = 0.60
	graphBHTheta    = 0.80
	graphBHMaxDepth = 22
	graphRepulsion  = 1850.0
	graphSoftening  = 36.0
	graphStepBudget = 6 * time.Millisecond
)

type graphSimEdge struct {
	src, dst int
	kind     GraphEdgeKind
	idealLen float64
	strength float64
}

type bhNode struct {
	cx, cy    float64
	half      float64
	comX      float64
	comY      float64
	mass      float64
	body      int
	leafCount int
	isLeaf    bool
	children  [4]int
}

type graphSim struct {
	nodes []GraphNode
	edges []graphSimEdge
	index map[string]int

	x, y       []float64
	vx, vy     []float64
	radius     []float32
	clusterX   []float64
	clusterY   []float64
	clusterKey []string
	pinned     []bool
	inDeg        []int
	outDeg       []int
	linkInDeg    []int
	linkOutDeg   []int
	deg          []int
	adj          [][]int
	tagHubsByDeg []int
	nodesByDeg   []int

	// Reusable Barnes-Hut quadtree pool (zero per-step heap allocations).
	tree []bhNode

	alpha    float64
	activeID int
}

func graphNodeClusterKey(n GraphNode) string {
	if p := strings.TrimSpace(strings.ToLower(n.PrimaryTag)); p != "" {
		return p
	}
	if len(n.Tags) > 0 {
		t := strings.TrimPrefix(strings.TrimSpace(strings.ToLower(n.Tags[0])), "#")
		if idx := strings.IndexByte(t, '/'); idx > 0 {
			t = t[:idx]
		}
		if t != "" {
			return t
		}
	}
	if n.effectiveKind() == GraphNodeTag {
		t := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(n.ID), "tag:"), "#")
		if idx := strings.IndexByte(t, '/'); idx > 0 {
			t = t[:idx]
		}
		if t != "" {
			return t
		}
	}
	return ""
}

func graphNodeRadius(n GraphNode, degree int) float32 {
	if degree < n.Degree {
		degree = n.Degree
	}
	sq := float32(math.Sqrt(float64(max(0, degree))))
	switch n.effectiveKind() {
	case GraphNodeTag:
		return clampF32(5.0+1.4*sq, 5.0, 13.0)
	case GraphNodeUnresolved:
		return clampF32(3.0+0.8*sq, 3.0, 7.0)
	default:
		return clampF32(3.0+1.6*sq, 3.0, 12.0)
	}
}

func graphNodeTagKey(n GraphNode) string {
	if k, ok := strings.CutPrefix(n.ID, "tag:"); ok && k != "" {
		return k
	}
	return strings.TrimPrefix(strings.TrimSpace(n.Title), "#")
}

func hashPair(s string) (float64, float64) {
	h1 := fnv.New32a()
	_, _ = h1.Write([]byte(s))
	v1 := h1.Sum32()

	h2 := fnv.New32a()
	_, _ = h2.Write([]byte(s))
	_, _ = h2.Write([]byte{0x9e, 0x37, 0x79, 0xb9})
	v2 := h2.Sum32()

	return float64(v1%10000) / 10000.0, float64(v2%10000) / 10000.0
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

type clusterDisk struct {
	key    string
	count  int
	x, y   float64
	radius float64
}

// packClusterDisks deterministically packs primary-tag clusters without overlap
// using a golden-angle spiral and collision relaxation.
func packClusterDisks(counts map[string]int) map[string]clusterDisk {
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	// Deterministic order: largest named tag clusters first, untagged ("") last.
	slices.SortFunc(keys, func(a, b string) int {
		if a == "" && b != "" {
			return 1
		}
		if b == "" && a != "" {
			return -1
		}
		if counts[a] != counts[b] {
			if counts[a] > counts[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(a, b)
	})

	disks := make([]clusterDisk, len(keys))
	const goldenAngle = 2.399963229728653
	const gap = 28.0
	const maxExactClusterPack = 128

	var exactOuterR float64
	var cumArea float64

	for i, k := range keys {
		cnt := counts[k]
		r := 28.0 + 24.0*math.Sqrt(float64(max(1, cnt)))
		if i == 0 {
			disks[i] = clusterDisk{key: k, count: cnt, x: 0, y: 0, radius: r}
			exactOuterR = r
			continue
		}
		angle := float64(i) * goldenAngle
		if i >= maxExactClusterPack {
			if i == maxExactClusterPack {
				baseR := exactOuterR + gap
				cumArea = math.Pi * baseR * baseR
			}
			effR := r + gap*0.5
			cumArea += math.Pi * effR * effR * 1.35
			dist := math.Sqrt(cumArea / math.Pi)
			if minDist := exactOuterR + gap + r; dist < minDist {
				dist = minDist
			}
			disks[i] = clusterDisk{
				key:    k,
				count:  cnt,
				x:      math.Cos(angle) * dist,
				y:      math.Sin(angle) * dist,
				radius: r,
			}
			continue
		}
		dist := disks[0].radius + r + gap
		px, py := math.Cos(angle)*dist, math.Sin(angle)*dist
		// Push outward along spiral ray until clear of all placed disks.
		for attempt := 0; attempt < 96; attempt++ {
			overlapped := false
			for j := 0; j < i; j++ {
				dx := px - disks[j].x
				dy := py - disks[j].y
				minD := r + disks[j].radius + gap
				dSq := dx*dx + dy*dy
				if dSq < minD*minD {
					overlapped = true
					d := math.Sqrt(dSq)
					if d < 1e-3 {
						dx, dy, d = math.Cos(angle), math.Sin(angle), 1.0
					}
					push := (minD - d) + 2.0
					px += (dx / d) * push
					py += (dy / d) * push
				}
			}
			if !overlapped {
				break
			}
		}
		disks[i] = clusterDisk{key: k, count: cnt, x: px, y: py, radius: r}
		if outer := math.Hypot(px, py) + r; outer > exactOuterR {
			exactOuterR = outer
		}
	}

	// Re-center cluster disk centroid to (0, 0) weighted by member count.
	if len(disks) > 0 {
		var sumX, sumY, totalW float64
		for _, d := range disks {
			w := float64(max(1, d.count))
			sumX += d.x * w
			sumY += d.y * w
			totalW += w
		}
		if totalW > 0 {
			cx, cy := sumX/totalW, sumY/totalW
			for i := range disks {
				disks[i].x -= cx
				disks[i].y -= cy
			}
		}
	}

	out := make(map[string]clusterDisk, len(disks))
	for _, d := range disks {
		out[d.key] = d
	}
	return out
}

// reset rebuilds simulation topology from g while preserving previous positions
// and pinned states for surviving node IDs.
func (sim *graphSim) reset(g GraphData, prevPos map[string][2]float32, prevPinned map[string]bool) {
	n := len(g.Nodes)
	sim.nodes = g.Nodes
	sim.index = make(map[string]int, n)
	sim.x = make([]float64, n)
	sim.y = make([]float64, n)
	sim.vx = make([]float64, n)
	sim.vy = make([]float64, n)
	sim.radius = make([]float32, n)
	sim.clusterX = make([]float64, n)
	sim.clusterY = make([]float64, n)
	sim.clusterKey = make([]string, n)
	sim.pinned = make([]bool, n)
	sim.inDeg = make([]int, n)
	sim.outDeg = make([]int, n)
	sim.linkInDeg = make([]int, n)
	sim.linkOutDeg = make([]int, n)
	sim.deg = make([]int, n)
	sim.adj = make([][]int, n)
	sim.tagHubsByDeg = sim.tagHubsByDeg[:0]
	sim.nodesByDeg = sim.nodesByDeg[:0]
	sim.edges = sim.edges[:0]
	sim.activeID = -1

	if n == 0 {
		sim.alpha = 0
		return
	}

	counts := make(map[string]int)
	for i, node := range g.Nodes {
		sim.index[node.ID] = i
		ck := graphNodeClusterKey(node)
		sim.clusterKey[i] = ck
		counts[ck]++
		if node.Active || (g.ActiveID != "" && node.ID == g.ActiveID) {
			sim.activeID = i
		}
	}

	// Build adjacency and degree counts first so radii & weighted springs know degrees.
	for _, e := range g.Edges {
		si, okS := sim.index[e.Source]
		ti, okT := sim.index[e.Target]
		if !okS || !okT || si == ti {
			continue
		}
		sim.outDeg[si]++
		sim.inDeg[ti]++
		sim.deg[si]++
		sim.deg[ti]++
		if e.Kind == GraphEdgeLink {
			sim.linkOutDeg[si]++
			sim.linkInDeg[ti]++
		}
		sim.adj[si] = append(sim.adj[si], ti)
		sim.adj[ti] = append(sim.adj[ti], si)
	}

	// Precompute sorted draw-order indices once on topology reset so per-frame
	// label placement requires zero sorting or temporary slice allocations.
	if cap(sim.nodesByDeg) < n {
		sim.nodesByDeg = make([]int, n)
	} else {
		sim.nodesByDeg = sim.nodesByDeg[:n]
	}
	for i, node := range g.Nodes {
		sim.nodesByDeg[i] = i
		if node.effectiveKind() == GraphNodeTag {
			sim.tagHubsByDeg = append(sim.tagHubsByDeg, i)
		}
	}
	cmpByDeg := func(a, b int) int {
		if sim.deg[a] != sim.deg[b] {
			if sim.deg[a] > sim.deg[b] {
				return -1
			}
			return 1
		}
		return strings.Compare(sim.nodes[a].ID, sim.nodes[b].ID)
	}
	slices.SortFunc(sim.nodesByDeg, cmpByDeg)
	slices.SortFunc(sim.tagHubsByDeg, cmpByDeg)
	for i := range sim.adj {
		if len(sim.adj[i]) > 1 {
			slices.SortFunc(sim.adj[i], cmpByDeg)
			sim.adj[i] = slices.Compact(sim.adj[i])
		}
	}

	for i, node := range g.Nodes {
		sim.radius[i] = graphNodeRadius(node, sim.deg[i])
	}

	// Build weighted springs.
	if cap(sim.edges) < len(g.Edges) {
		sim.edges = make([]graphSimEdge, 0, len(g.Edges))
	}
	for _, e := range g.Edges {
		si, okS := sim.index[e.Source]
		ti, okT := sim.index[e.Target]
		if !okS || !okT || si == ti {
			continue
		}
		se := graphSimEdge{src: si, dst: ti, kind: e.Kind}
		switch e.Kind {
		case GraphEdgeMembership:
			tagDeg := sim.deg[ti]
			if g.Nodes[si].effectiveKind() == GraphNodeTag {
				tagDeg = sim.deg[si]
			}
			se.idealLen = 48.0
			se.strength = 0.35 / math.Sqrt(float64(max(1, tagDeg)))
		case GraphEdgeTagParent:
			se.idealLen = 28.0
			se.strength = 0.85
		default:
			minDeg := min(sim.deg[si], sim.deg[ti])
			wBoost := 1.0
			if e.Weight > 1 {
				wBoost += 0.15 * math.Log1p(float64(e.Weight-1))
			}
			se.idealLen = 36.0
			se.strength = min(1.2, (1.0/math.Sqrt(float64(max(1, minDeg))))*wBoost)
		}
		sim.edges = append(sim.edges, se)
	}

	// Deterministic Primary-Tag Circle-Packing Seed.
	disks := packClusterDisks(counts)
	preserved := 0
	for i, node := range g.Nodes {
		d := disks[sim.clusterKey[i]]
		sim.clusterX[i] = d.x
		sim.clusterY[i] = d.y

		if prevPinned != nil && prevPinned[node.ID] {
			sim.pinned[i] = true
		}
		if prevPos != nil {
			if pt, ok := prevPos[node.ID]; ok {
				sim.x[i] = float64(pt[0])
				sim.y[i] = float64(pt[1])
				preserved++
				continue
			}
		}

		// Fresh deterministic seed inside cluster disk.
		if n == 1 {
			sim.x[i], sim.y[i] = 0, 0
			continue
		}
		if n == 2 {
			if i == 0 {
				sim.x[i], sim.y[i] = -32, 0
			} else {
				sim.x[i], sim.y[i] = 32, 0
			}
			continue
		}
		if g.Scope == "local" && i == sim.activeID {
			sim.x[i], sim.y[i] = 0, 0
			continue
		}

		hAngle, hRad := hashPair(node.ID)
		angle := hAngle * 2.0 * math.Pi
		if node.effectiveKind() == GraphNodeTag {
			tagKey := graphNodeTagKey(node)
			if !strings.Contains(tagKey, "/") {
				// Top-level #tag hub sits directly at its cluster center.
				sim.x[i] = d.x + math.Cos(angle)*2.0
				sim.y[i] = d.y + math.Sin(angle)*2.0
			} else {
				// Nested #tag/sub sits on a tight inner ring around the cluster center.
				r := d.radius * (0.22 + 0.16*hRad)
				sim.x[i] = d.x + math.Cos(angle)*r
				sim.y[i] = d.y + math.Sin(angle)*r
			}
			continue
		}

		// Notes & unresolved nodes placed inside their cluster disk via FNV hash.
		r := d.radius * (0.16 + 0.78*math.Sqrt(hRad))
		sim.x[i] = d.x + math.Cos(angle)*r
		sim.y[i] = d.y + math.Sin(angle)*r
	}

	// If most nodes kept their prior positions (e.g., toggle/filter tweak), start
	// with a gentler alpha so the graph adapts smoothly instead of exploding.
	if preserved > 0 && preserved*2 >= n {
		sim.alpha = 0.42
	} else {
		sim.alpha = graphAlphaStart
	}
}

func (sim *graphSim) active() bool {
	return len(sim.nodes) > 1 && sim.alpha > graphAlphaMin
}

func (sim *graphSim) wake(minAlpha float64) {
	if sim.alpha < minAlpha {
		sim.alpha = minAlpha
	}
}

func (sim *graphSim) stepBudget(budget time.Duration, maxIters int) bool {
	if !sim.active() {
		return false
	}
	if maxIters <= 0 {
		maxIters = 1
	}
	start := time.Now()
	for iter := 0; iter < maxIters && sim.active(); iter++ {
		sim.stepOnce()
		if budget > 0 && time.Since(start) >= budget {
			break
		}
	}
	return sim.active()
}

func (sim *graphSim) stepOnce() {
	n := len(sim.nodes)
	if n <= 1 {
		sim.alpha = 0
		return
	}
	alpha := sim.alpha

	// 1. Build Barnes-Hut Quadtree in O(N log N).
	root := sim.buildQuadtree()

	// 2. Barnes-Hut many-body repulsion.
	repScale := graphRepulsion * alpha
	if n > 800 {
		// Slightly temper repulsion on dense graphs so bounds stay calm.
		repScale *= 0.78
	}
	for i := 0; i < n; i++ {
		if sim.pinned[i] {
			continue
		}
		var fx, fy float64
		sim.accumRepulsion(root, i, sim.x[i], sim.y[i], repScale, &fx, &fy)
		sim.vx[i] += fx
		sim.vy[i] += fy
	}

	// 3. Weighted spring forces along edges.
	for _, e := range sim.edges {
		dx := sim.x[e.dst] - sim.x[e.src]
		dy := sim.y[e.dst] - sim.y[e.src]
		distSq := dx*dx + dy*dy
		if distSq < 1e-4 {
			dx = 0.5
			dy = 0.5
			distSq = 0.5
		}
		dist := math.Sqrt(distSq)
		factor := ((dist - e.idealLen) / dist) * e.strength * alpha
		fx := dx * factor
		fy := dy * factor

		pS, pD := sim.pinned[e.src], sim.pinned[e.dst]
		switch {
		case !pS && !pD:
			sim.vx[e.src] += fx * 0.5
			sim.vy[e.src] += fy * 0.5
			sim.vx[e.dst] -= fx * 0.5
			sim.vy[e.dst] -= fy * 0.5
		case pS && !pD:
			sim.vx[e.dst] -= fx
			sim.vy[e.dst] -= fy
		case !pS && pD:
			sim.vx[e.src] += fx
			sim.vy[e.src] += fy
		}
	}

	// 4. Gentle cluster cohesion + global center gravity + velocity Verlet integration.
	maxStep := 48.0 * (0.35 + 0.65*alpha)
	for i := 0; i < n; i++ {
		if sim.pinned[i] {
			sim.vx[i], sim.vy[i] = 0, 0
			continue
		}
		cStr := 0.045
		if sim.clusterKey[i] == "" {
			cStr = 0.018
		}
		sim.vx[i] += (sim.clusterX[i] - sim.x[i]) * cStr * alpha
		sim.vy[i] += (sim.clusterY[i] - sim.y[i]) * cStr * alpha

		// Gentle center gravity toward world origin (0, 0).
		sim.vx[i] += (-sim.x[i]) * 0.015 * alpha
		sim.vy[i] += (-sim.y[i]) * 0.015 * alpha

		sim.vx[i] *= graphVelDecay
		sim.vy[i] *= graphVelDecay

		spdSq := sim.vx[i]*sim.vx[i] + sim.vy[i]*sim.vy[i]
		if spdSq > maxStep*maxStep {
			scale := maxStep / math.Sqrt(spdSq)
			sim.vx[i] *= scale
			sim.vy[i] *= scale
		}

		sim.x[i] += sim.vx[i]
		sim.y[i] += sim.vy[i]
	}

	sim.alpha *= graphAlphaDecay
	if sim.alpha < graphAlphaMin {
		sim.alpha = 0
	}
}

func (sim *graphSim) allocBHNode(cx, cy, half float64) int {
	idx := len(sim.tree)
	sim.tree = append(sim.tree, bhNode{
		cx:       cx,
		cy:       cy,
		half:     half,
		body:     -1,
		isLeaf:   true,
		children: [4]int{-1, -1, -1, -1},
	})
	return idx
}

func (sim *graphSim) buildQuadtree() int {
	n := len(sim.nodes)
	minX, maxX := sim.x[0], sim.x[0]
	minY, maxY := sim.y[0], sim.y[0]
	for i := 1; i < n; i++ {
		if sim.x[i] < minX {
			minX = sim.x[i]
		}
		if sim.x[i] > maxX {
			maxX = sim.x[i]
		}
		if sim.y[i] < minY {
			minY = sim.y[i]
		}
		if sim.y[i] > maxY {
			maxY = sim.y[i]
		}
	}
	cx := (minX + maxX) * 0.5
	cy := (minY + maxY) * 0.5
	half := max((maxX-minX)*0.5, (maxY-minY)*0.5) + 4.0
	if half < 16.0 {
		half = 16.0
	}

	sim.tree = sim.tree[:0]
	if cap(sim.tree) < n*2 {
		sim.tree = make([]bhNode, 0, n*2)
	}
	root := sim.allocBHNode(cx, cy, half)
	for i := 0; i < n; i++ {
		sim.insertBH(root, i, 0)
	}
	return root
}

func bhQuadrant(cx, cy, x, y float64) int {
	q := 0
	if x >= cx {
		q |= 1
	}
	if y >= cy {
		q |= 2
	}
	return q
}

func (sim *graphSim) insertBH(nodeIdx, body, depth int) {
	bx, by := sim.x[body], sim.y[body]
	nd := &sim.tree[nodeIdx]

	// Update aggregate center of mass & mass along insertion path.
	newMass := nd.mass + 1.0
	nd.comX = (nd.comX*nd.mass + bx) / newMass
	nd.comY = (nd.comY*nd.mass + by) / newMass
	nd.mass = newMass

	if nd.isLeaf {
		if nd.leafCount == 0 {
			nd.body = body
			nd.leafCount = 1
			return
		}
		// Guard against coincident positions or extreme depth.
		if depth >= graphBHMaxDepth || nd.half < 1e-2 {
			nd.leafCount++
			return
		}
		// Subdivide leaf into internal node.
		oldBody := nd.body
		nd.isLeaf = false
		nd.body = -1
		nd.leafCount = 0
		sim.insertIntoChild(nodeIdx, oldBody, depth+1)
		sim.insertIntoChild(nodeIdx, body, depth+1)
		return
	}

	sim.insertIntoChild(nodeIdx, body, depth+1)
}

func (sim *graphSim) insertIntoChild(parentIdx, body, depth int) {
	p := sim.tree[parentIdx]
	q := bhQuadrant(p.cx, p.cy, sim.x[body], sim.y[body])
	childIdx := p.children[q]
	if childIdx < 0 {
		qHalf := p.half * 0.5
		qCX := p.cx - qHalf
		if q&1 != 0 {
			qCX = p.cx + qHalf
		}
		qCY := p.cy - qHalf
		if q&2 != 0 {
			qCY = p.cy + qHalf
		}
		childIdx = sim.allocBHNode(qCX, qCY, qHalf)
		sim.tree[parentIdx].children[q] = childIdx
	}
	sim.insertBH(childIdx, body, depth)
}

func (sim *graphSim) accumRepulsion(nodeIdx, body int, bx, by, repScale float64, fx, fy *float64) {
	nd := &sim.tree[nodeIdx]
	if nd.mass == 0 {
		return
	}
	if nd.isLeaf && nd.leafCount == 1 && nd.body == body {
		return
	}
	dx := bx - nd.comX
	dy := by - nd.comY
	distSq := dx*dx + dy*dy

	size := nd.half * 2.0
	if nd.isLeaf || (size*size < graphBHTheta*graphBHTheta*distSq) {
		if distSq < 1e-4 {
			// Deterministic tiny jitter for coincident points.
			angle := float64(body) * 2.399963229728653
			dx = math.Cos(angle) * 0.5
			dy = math.Sin(angle) * 0.5
			distSq = 0.25
		}
		// F = repScale * mass / (distSq + softening) along (dx, dy).
		w := (repScale * nd.mass) / (distSq + graphSoftening)
		*fx += dx * w
		*fy += dy * w
		return
	}

	for _, child := range nd.children {
		if child >= 0 {
			sim.accumRepulsion(child, body, bx, by, repScale, fx, fy)
		}
	}
}

func (sim *graphSim) snapshotPositions(dst map[string][2]float32) map[string][2]float32 {
	if dst == nil {
		dst = make(map[string][2]float32, len(sim.nodes))
	}
	for i, n := range sim.nodes {
		dst[n.ID] = [2]float32{float32(sim.x[i]), float32(sim.y[i])}
	}
	return dst
}

func (sim *graphSim) bounds() (minX, minY, maxX, maxY float32, ok bool) {
	if len(sim.nodes) == 0 {
		return 0, 0, 0, 0, false
	}
	mnX, mxX := sim.x[0]-float64(sim.radius[0]), sim.x[0]+float64(sim.radius[0])
	mnY, mxY := sim.y[0]-float64(sim.radius[0]), sim.y[0]+float64(sim.radius[0])
	for i := 1; i < len(sim.nodes); i++ {
		r := float64(sim.radius[i])
		if sim.x[i]-r < mnX {
			mnX = sim.x[i] - r
		}
		if sim.x[i]+r > mxX {
			mxX = sim.x[i] + r
		}
		if sim.y[i]-r < mnY {
			mnY = sim.y[i] - r
		}
		if sim.y[i]+r > mxY {
			mxY = sim.y[i] + r
		}
	}
	return float32(mnX), float32(mnY), float32(mxX), float32(mxY), true
}

// ComputeGraphLayout computes a deterministic, zero-jitter Barnes-Hut layout
// seeded by primary-tag circle packing for g inside (w, h). Given identical
// graph topology and dimensions, it always produces the exact same settled
// coordinates.
func ComputeGraphLayout(g GraphData, w, h float32) ([]GraphPoint, map[string]int) {
	n := len(g.Nodes)
	if n == 0 || w <= 0 || h <= 0 {
		return nil, nil
	}

	var sim graphSim
	sim.reset(g, nil, nil)

	iters := 64
	switch {
	case n > 3000:
		iters = 8
	case n > 1000:
		iters = 16
	case n > 250:
		iters = 32
	}
	for i := 0; i < iters && sim.active(); i++ {
		sim.stepOnce()
	}

	pts := make([]GraphPoint, n)
	pad := clampF32(min(w, h)*0.11, 14, 48)
	if pad*2 >= w {
		pad = w * 0.1
	}
	if pad*2 >= h {
		pad = h * 0.1
	}
	availW := max(float32(1), w-2*pad)
	availH := max(float32(1), h-2*pad)

	minX, minY, maxX, maxY, _ := sim.bounds()
	spanX := max(float32(1), maxX-minX)
	spanY := max(float32(1), maxY-minY)
	cxWorld := (minX + maxX) * 0.5
	cyWorld := (minY + maxY) * 0.5

	// Preserve aspect ratio while fitting neatly inside (availW, availH).
	scale := min(availW/spanX, availH/spanY)
	if n == 1 {
		scale = 1
	}

	for i, node := range g.Nodes {
		sx := w*0.5 + (float32(sim.x[i])-cxWorld)*scale
		sy := h*0.5 + (float32(sim.y[i])-cyWorld)*scale
		pts[i] = GraphPoint{
			Node:   node,
			X:      clampF32(sx, pad, w-pad),
			Y:      clampF32(sy, pad, h-pad),
			Radius: sim.radius[i],
		}
	}
	return pts, sim.index
}
