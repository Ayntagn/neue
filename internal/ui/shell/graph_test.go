package shell

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestComputeGraphLayoutDeterministicAndClustered(t *testing.T) {
	g := GraphData{
		ActiveID: "n1",
		Nodes: []GraphNode{
			{ID: "tag:arch", Title: "#arch", Kind: GraphNodeTag, PrimaryTag: "arch", Degree: 3},
			{ID: "n1", Title: "Design", Kind: GraphNodeNote, PrimaryTag: "arch", Tags: []string{"arch"}, Active: true, Degree: 2},
			{ID: "n2", Title: "API", Kind: GraphNodeNote, PrimaryTag: "arch", Tags: []string{"arch"}, Degree: 2},
			{ID: "tag:ml", Title: "#ml", Kind: GraphNodeTag, PrimaryTag: "ml", Degree: 2},
			{ID: "n3", Title: "Training", Kind: GraphNodeNote, PrimaryTag: "ml", Tags: []string{"ml"}, Degree: 1},
			{ID: "ghost:missing", Title: "Missing", Kind: GraphNodeUnresolved, Unresolved: true},
		},
		Edges: []GraphEdge{
			{Source: "n1", Target: "n2", Kind: GraphEdgeLink, Weight: 2},
			{Source: "n1", Target: "tag:arch", Kind: GraphEdgeMembership},
			{Source: "n2", Target: "tag:arch", Kind: GraphEdgeMembership},
			{Source: "n3", Target: "tag:ml", Kind: GraphEdgeMembership},
		},
	}

	pts1, idx1 := ComputeGraphLayout(g, 800, 600)
	pts2, idx2 := ComputeGraphLayout(g, 800, 600)
	if len(pts1) != len(g.Nodes) || len(pts2) != len(g.Nodes) {
		t.Fatalf("expected %d points, got %d and %d", len(g.Nodes), len(pts1), len(pts2))
	}
	if len(idx1) != len(g.Nodes) || len(idx2) != len(g.Nodes) {
		t.Fatalf("expected index size %d", len(g.Nodes))
	}
	for i := range pts1 {
		if pts1[i].X != pts2[i].X || pts1[i].Y != pts2[i].Y {
			t.Fatalf("non-deterministic layout at %d: (%v,%v) vs (%v,%v)", i, pts1[i].X, pts1[i].Y, pts2[i].X, pts2[i].Y)
		}
		if math.IsNaN(float64(pts1[i].X)) || math.IsNaN(float64(pts1[i].Y)) {
			t.Fatalf("NaN coordinate at %d", i)
		}
	}
}

func TestGraphBarnesHutLargeVaultSettlesFast(t *testing.T) {
	const count = 1200
	nodes := make([]GraphNode, count)
	edges := make([]GraphEdge, 0, count)
	tags := []string{"arch", "rust", "go", "design", "notes"}
	for i := range count {
		tg := tags[i%len(tags)]
		nodes[i] = GraphNode{
			ID:         fmt.Sprintf("n%d", i),
			Title:      fmt.Sprintf("Note %d", i),
			Kind:       GraphNodeNote,
			PrimaryTag: tg,
			Tags:       []string{tg},
		}
		if i > 0 {
			edges = append(edges, GraphEdge{
				Source: fmt.Sprintf("n%d", i),
				Target: fmt.Sprintf("n%d", i/2),
				Kind:   GraphEdgeLink,
			})
		}
	}
	start := time.Now()
	var sim graphSim
	sim.reset(GraphData{Nodes: nodes, Edges: edges}, nil, nil)
	sim.stepBudget(20*time.Millisecond, 6)
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("Barnes-Hut 1200-node setup+step too slow: %v", elapsed)
	}
	for i := range count {
		if math.IsNaN(sim.x[i]) || math.IsNaN(sim.y[i]) || math.IsInf(sim.x[i], 0) || math.IsInf(sim.y[i], 0) {
			t.Fatalf("invalid coordinate at %d: (%v, %v)", i, sim.x[i], sim.y[i])
		}
	}
}

func TestGraphReloadCachingAndZoomAroundPointer(t *testing.T) {
	s := New()
	var rev uint64 = 1
	calls := 0
	s.GraphRev = func() uint64 { return rev }
	s.GraphDataFor = func(q GraphQuery) GraphData {
		calls++
		return GraphData{
			Rev:   rev,
			Scope: q.Scope,
			Depth: q.Depth,
			Nodes: []GraphNode{
				{ID: "a", Title: "Alpha", PrimaryTag: "work", Tags: []string{"work"}},
				{ID: "b", Title: "Beta", PrimaryTag: "work", Tags: []string{"work"}},
			},
			Edges: []GraphEdge{{Source: "a", Target: "b", Kind: GraphEdgeLink}},
		}
	}

	s.ShowGraph()
	now := time.Now()
	s.reloadGraphIfNeeded(now)
	if calls != 1 {
		t.Fatalf("expected 1 initial load, got %d", calls)
	}
	// Repeated frames with unchanged rev & query must NOT rebuild graph data.
	s.reloadGraphIfNeeded(now.Add(16 * time.Millisecond))
	s.reloadGraphIfNeeded(now.Add(32 * time.Millisecond))
	if calls != 1 {
		t.Fatalf("expected cached graph (1 call), got %d", calls)
	}

	// Bumping revision reloads once.
	rev = 2
	s.reloadGraphIfNeeded(now.Add(48 * time.Millisecond))
	if calls != 2 {
		t.Fatalf("expected reload on rev change (2 calls), got %d", calls)
	}

	// Zoom around pointer keeps the world point under cursor invariant.
	s.graph.canvasW, s.graph.canvasH = 800, 600
	s.graph.camX, s.graph.camY, s.graph.zoom = 10, -20, 1.0
	cursorX, cursorY := float32(620), float32(180)
	wxBefore, wyBefore := s.graph.screenToWorld(cursorX, cursorY, 800, 600)
	s.graph.zoomAt(2.0, cursorX, cursorY)
	wxAfter, wyAfter := s.graph.screenToWorld(cursorX, cursorY, 800, 600)
	if math.Abs(float64(wxAfter-wxBefore)) > 1e-3 || math.Abs(float64(wyAfter-wyBefore)) > 1e-3 {
		t.Fatalf("zoomAt shifted cursor world point: before=(%v,%v) after=(%v,%v)", wxBefore, wyBefore, wxAfter, wyAfter)
	}
	if s.graph.zoom != 2.0 {
		t.Fatalf("expected zoom 2.0, got %v", s.graph.zoom)
	}
}

func TestWebOverlayOccludedStates(t *testing.T) {
	s := New()
	s.Open = []Page{{ID: "1", Column: "c1"}}
	s.ShowDesk()
	if s.WebOverlayOccluded() {
		t.Fatal("expected clean Desk not to occlude Web overlays")
	}
	s.ShowGraph()
	if !s.WebOverlayOccluded() {
		t.Fatal("expected open Graph to occlude Web overlays")
	}
	s.CloseGraph()
	s.ModalOpen = true
	if !s.WebOverlayOccluded() {
		t.Fatal("expected ModalOpen to occlude Web overlays")
	}
	s.ModalOpen = false
	s.ShowField()
	if !s.WebOverlayOccluded() {
		t.Fatal("expected Field view to occlude Web overlays")
	}
	// Returning to Desk while Settings condition remains on Field must NOT occlude Web overlays.
	s.field.conditions = []string{"$settings"}
	s.ShowDesk()
	if s.WebOverlayOccluded() {
		t.Fatal("expected Desk return with lingering $settings condition not to occlude Web overlays")
	}
}

func TestGraphCanvasInputPanAndZoom(t *testing.T) {
	s := New()
	s.GraphDataFor = func(q GraphQuery) GraphData {
		return GraphData{
			Nodes: []GraphNode{{ID: "a", Title: "Alpha"}},
		}
	}
	s.ShowGraph()
	s.reloadGraphIfNeeded(time.Now())
	s.graph.canvasW, s.graph.canvasH = 800, 600
	s.graph.camX, s.graph.camY, s.graph.zoom = 0, 0, 1.0

	if !s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputZoom, Scale: 1.5, X: 400, Y: 300}, 1.0) {
		t.Fatal("expected InputZoom handled")
	}
	if math.Abs(float64(s.graph.zoom-1.5)) > 1e-4 {
		t.Fatalf("expected zoom 1.5, got %v", s.graph.zoom)
	}
	if !s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputScroll, Precise: true, DX: 30, DY: -15, X: 400, Y: 300}, 1.0) {
		t.Fatal("expected precise InputScroll pan handled")
	}
	if math.Abs(float64(s.graph.camX-20)) > 1e-3 || math.Abs(float64(s.graph.camY+10)) > 1e-3 {
		t.Fatalf("unexpected pan camera: (%v, %v)", s.graph.camX, s.graph.camY)
	}
}

func TestGraphPackClusterDisksLargeFastAndPreSortedIndices(t *testing.T) {
	const numClusters = 2500
	counts := make(map[string]int, numClusters+1)
	for i := 0; i < numClusters; i++ {
		counts[fmt.Sprintf("tag%04d", i)] = 1 + (i % 7)
	}
	counts[""] = 12

	start := time.Now()
	d1 := packClusterDisks(counts)
	elapsed := time.Since(start)
	if elapsed > 50*time.Millisecond {
		t.Fatalf("packClusterDisks(%d clusters) took %v, want < 50ms", numClusters, elapsed)
	}
	if len(d1) != len(counts) {
		t.Fatalf("expected %d disks, got %d", len(counts), len(d1))
	}
	d2 := packClusterDisks(counts)
	for k, disk := range d1 {
		if math.IsNaN(disk.x) || math.IsNaN(disk.y) || math.IsInf(disk.x, 0) || math.IsInf(disk.y, 0) {
			t.Fatalf("invalid coordinates for cluster %q: (%v, %v)", k, disk.x, disk.y)
		}
		if d2[k] != disk {
			t.Fatalf("non-deterministic disk for cluster %q: %+v vs %+v", k, disk, d2[k])
		}
	}

	// Verify sim.reset precomputes sorted tagHubsByDeg, nodesByDeg, and adj.
	var sim graphSim
	sim.reset(GraphData{
		Nodes: []GraphNode{
			{ID: "n-low", Title: "Low", Kind: GraphNodeNote},
			{ID: "n-high", Title: "High", Kind: GraphNodeNote},
			{ID: "tag:small", Title: "#small", Kind: GraphNodeTag},
			{ID: "tag:big", Title: "#big", Kind: GraphNodeTag},
		},
		Edges: []GraphEdge{
			{Source: "n-high", Target: "n-low", Kind: GraphEdgeLink},
			{Source: "n-high", Target: "tag:big", Kind: GraphEdgeMembership},
			{Source: "n-low", Target: "tag:big", Kind: GraphEdgeMembership},
			{Source: "n-high", Target: "tag:small", Kind: GraphEdgeMembership},
		},
	}, nil, nil)

	if len(sim.tagHubsByDeg) != 2 || sim.nodes[sim.tagHubsByDeg[0]].ID != "tag:big" || sim.nodes[sim.tagHubsByDeg[1]].ID != "tag:small" {
		t.Fatalf("unexpected tagHubsByDeg order: %v", sim.tagHubsByDeg)
	}
	if len(sim.nodesByDeg) != 4 || sim.nodes[sim.nodesByDeg[0]].ID != "n-high" {
		t.Fatalf("expected n-high first in nodesByDeg, got %q", sim.nodes[sim.nodesByDeg[0]].ID)
	}
	highIdx := sim.index["n-high"]
	if len(sim.adj[highIdx]) != 3 {
		t.Fatalf("expected 3 neighbors for n-high, got %d", len(sim.adj[highIdx]))
	}
	// Neighbors of n-high: n-low (deg 2), tag:big (deg 2), tag:small (deg 1) -> tiebreak by ID asc: n-low, tag:big, tag:small.
	gotAdj := []string{
		sim.nodes[sim.adj[highIdx][0]].ID,
		sim.nodes[sim.adj[highIdx][1]].ID,
		sim.nodes[sim.adj[highIdx][2]].ID,
	}
	if gotAdj[0] != "n-low" || gotAdj[1] != "tag:big" || gotAdj[2] != "tag:small" {
		t.Fatalf("unexpected sorted adj order: %v", gotAdj)
	}
}

func TestGraphDragThresholdGrabOffsetAndCancel(t *testing.T) {
	s := New()
	s.GraphDataFor = func(q GraphQuery) GraphData {
		return GraphData{
			Nodes: []GraphNode{
				{ID: "a", Title: "Alpha"},
				{ID: "b", Title: "Beta"},
			},
			Edges: []GraphEdge{{Source: "a", Target: "b", Kind: GraphEdgeLink}},
		}
	}
	s.ShowGraph()
	s.reloadGraphIfNeeded(time.Now())
	gs := &s.graph
	gs.canvasW, gs.canvasH = 800, 600
	gs.camX, gs.camY, gs.zoom = 0, 0, 1.0
	gs.sim.x[0], gs.sim.y[0] = 100, 50
	gs.sim.x[1], gs.sim.y[1] = -200, -150
	gs.sim.alpha = 0 // settled

	// Node 0 screen pos is (500, 350). Grab 3pt right, 2pt down from node center -> (503, 352).
	if !s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 503, Y: 352}, 1.0) {
		t.Fatal("expected pointer down on node 0 to be handled")
	}
	if gs.draggingNode != 0 {
		t.Fatalf("expected draggingNode 0, got %d", gs.draggingNode)
	}

	// Sub-threshold move (dx=2, dy=2 -> d^2=8 <= 16) must NOT move node or wake sim.
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 505, Y: 354}, 1.0)
	if gs.sim.x[0] != 100 || gs.sim.y[0] != 50 {
		t.Fatalf("sub-threshold move shifted node to (%v, %v), want (100, 50)", gs.sim.x[0], gs.sim.y[0])
	}
	if gs.sim.alpha != 0 {
		t.Fatalf("sub-threshold move woke simulation: alpha=%v", gs.sim.alpha)
	}
	if gs.sim.pinned[0] {
		t.Fatal("sub-threshold move should not pin node")
	}

	// Beyond-threshold move (+20, +10 from press point -> (523, 362)) preserves grab offset (-3, -2).
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 523, Y: 362}, 1.0)
	if math.Abs(gs.sim.x[0]-120) > 1e-4 || math.Abs(gs.sim.y[0]-60) > 1e-4 {
		t.Fatalf("drag did not preserve grab offset: got (%v, %v), want (120, 60)", gs.sim.x[0], gs.sim.y[0])
	}
	if !gs.sim.pinned[0] || !gs.sim.active() {
		t.Fatalf("expected node pinned and sim woken during active drag")
	}

	// Canceled pointer up restores original coordinates and pinned state.
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 523, Y: 362, Canceled: true}, 1.0)
	if gs.sim.x[0] != 100 || gs.sim.y[0] != 50 {
		t.Fatalf("canceled drag did not restore coordinates: got (%v, %v), want (100, 50)", gs.sim.x[0], gs.sim.y[0])
	}
	if gs.sim.pinned[0] || gs.pinnedIDs["a"] {
		t.Fatal("canceled drag left node pinned")
	}

	// Non-canceled drag pins the node.
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 503, Y: 352}, 1.0)
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 533, Y: 362}, 1.0)
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 533, Y: 362}, 1.0)
	if !gs.sim.pinned[0] || !gs.pinnedIDs["a"] {
		t.Fatal("expected completed drag to pin node")
	}
	if math.Abs(gs.sim.x[0]-130) > 1e-4 || math.Abs(gs.sim.y[0]-60) > 1e-4 {
		t.Fatalf("completed drag position = (%v, %v), want (130, 60)", gs.sim.x[0], gs.sim.y[0])
	}

	// Canceled pan restores original camera.
	gs.camX, gs.camY = 12, -8
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: 50, Y: 50}, 1.0)
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerMove, X: 150, Y: 100}, 1.0)
	if gs.camX == 12 && gs.camY == -8 {
		t.Fatal("expected pan move to shift camera")
	}
	s.handleGraphCanvasInput(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: 150, Y: 100, Canceled: true}, 1.0)
	if gs.camX != 12 || gs.camY != -8 {
		t.Fatalf("canceled pan did not restore camera: got (%v, %v), want (12, -8)", gs.camX, gs.camY)
	}
}

func TestGraphFitPreservesPinsFitsWideBoundsRefitPruneAndMetadata(t *testing.T) {
	s := New()
	var rev uint64 = 1
	includeB := true
	s.GraphRev = func() uint64 { return rev }
	s.GraphDataFor = func(q GraphQuery) GraphData {
		if q.Filter == "#only-far" {
			return GraphData{
				Rev:   rev,
				Scope: q.Scope,
				Nodes: []GraphNode{{ID: "far", Title: "Far Away"}},
			}
		}
		nodes := []GraphNode{
			{ID: "a", Title: "Alpha", Kind: GraphNodeNote, OutDegree: 2},
			{ID: "tag:work", Title: "#work", Kind: GraphNodeTag},
		}
		edges := []GraphEdge{
			{Source: "a", Target: "tag:work", Kind: GraphEdgeMembership},
		}
		if includeB {
			nodes = append(nodes, GraphNode{ID: "b", Title: "Beta", Kind: GraphNodeNote})
			edges = append(edges, GraphEdge{Source: "a", Target: "b", Kind: GraphEdgeLink})
		}
		if !q.ShowTags {
			nodes = append([]GraphNode{nodes[0]}, nodes[2:]...)
			edges = edges[1:]
		}
		return GraphData{Rev: rev, Scope: q.Scope, Nodes: nodes, Edges: edges}
	}

	s.ShowGraph()
	gs := &s.graph
	gs.canvasW, gs.canvasH = 800, 600
	now := time.Now()
	s.reloadGraphIfNeeded(now)

	// 1. Wikilink-only link counts stay identical regardless of Tag Hubs toggle.
	aIdx := gs.sim.index["a"]
	inWithTags, outWithTags := graphNodeLinkCounts(&gs.sim, gs.sim.nodes[aIdx], aIdx)
	if inWithTags != 0 || outWithTags != 1 {
		t.Fatalf("with tags: got (in=%d, out=%d), want (0, 1)", inWithTags, outWithTags)
	}
	gs.showTags = false
	gs.needsReload = true
	s.reloadGraphIfNeeded(now.Add(time.Millisecond))
	aIdx = gs.sim.index["a"]
	inNoTags, outNoTags := graphNodeLinkCounts(&gs.sim, gs.sim.nodes[aIdx], aIdx)
	if inNoTags != inWithTags || outNoTags != outWithTags {
		t.Fatalf("toggling tags changed link counts: (%d,%d) vs (%d,%d)", inWithTags, outWithTags, inNoTags, outNoTags)
	}
	gs.showTags = true
	gs.needsReload = true
	s.reloadGraphIfNeeded(now.Add(2 * time.Millisecond))

	// 2. Wide bounds fit below graphMinZoom (0.15) down to 0.02, and Fit preserves manual pins.
	gs.pinnedIDs["a"] = true
	gs.sim.pinned[gs.sim.index["a"]] = true
	gs.sim.x[0], gs.sim.y[0] = -8000, -4000
	gs.sim.x[1], gs.sim.y[1] = 8000, 4000
	gs.fitToBounds(800, 600)
	if gs.zoom >= graphMinZoom || gs.zoom < graphFitMinZoom {
		t.Fatalf("expected wide-bounds fit zoom in [%v, %v), got %v", graphFitMinZoom, graphMinZoom, gs.zoom)
	}
	if !gs.pinnedIDs["a"] || !gs.sim.pinned[gs.sim.index["a"]] {
		t.Fatal("fitToBounds must preserve manual pins")
	}
	// zoomAt while zoomed below graphMinZoom must NOT snap upward to graphMinZoom on zoom-out.
	fitZ := gs.zoom
	gs.zoomAt(0.5, 400, 300)
	if math.Abs(float64(gs.zoom-fitZ)) > 1e-4 {
		t.Fatalf("zoomAt snapped zoom from %v to %v", fitZ, gs.zoom)
	}
	gs.zoomAt(1.25, 400, 300)
	if math.Abs(float64(gs.zoom-fitZ*1.25)) > 1e-4 {
		t.Fatalf("zoomAt in from fit zoom = %v, want %v", gs.zoom, fitZ*1.25)
	}

	// 3. Filtering to an offscreen node auto-refits so it falls inside viewport.
	gs.camX, gs.camY, gs.zoom = 50000, 50000, 1.0
	gs.prevPos = map[string][2]float32{"far": {-5000, -5000}}
	s.SetGraphFilter("#only-far")
	s.reloadGraphIfNeeded(now.Add(3 * time.Millisecond))
	if !gs.hasVisibleNode() {
		t.Fatalf("expected filter reload to auto-refit offscreen result; cam=(%v,%v) zoom=%v", gs.camX, gs.camY, gs.zoom)
	}
	// While filter is active, deleted/filtered-out pins must NOT be pruned.
	if !gs.pinnedIDs["a"] {
		t.Fatal("expected pinnedIDs preserved while filter is active")
	}

	// 4. Clearing filter + deleting note "b" prunes "b" from prevPos and pinnedIDs.
	gs.pinnedIDs["b"] = true
	gs.prevPos["b"] = [2]float32{10, 20}
	includeB = false
	rev = 2
	s.SetGraphFilter("")
	s.reloadGraphIfNeeded(now.Add(4 * time.Millisecond))
	if gs.pinnedIDs["b"] {
		t.Fatal("expected deleted note 'b' pruned from pinnedIDs on unfiltered global reload")
	}
	if _, exists := gs.prevPos["b"]; exists {
		t.Fatal("expected deleted note 'b' pruned from prevPos on unfiltered global reload")
	}

	// 5. Safe tag filter formatting for reserved/non-inline tags.
	cases := []struct {
		in, want string
	}{
		{"work", "#work"},
		{"project/arch", "#project/arch"},
		{"架构/设计", "#架构/设计"},
		{"none", "$tag:none"},
		{"None", "$tag:None"},
		{"any", "$tag:any"},
		{"-draft", "$tag:-draft"},
		{"2024", "$tag:2024"},
		{"ff00aa", "$tag:ff00aa"},
	}
	for _, tc := range cases {
		if got := formatGraphTagFilter(tc.in); got != tc.want {
			t.Errorf("formatGraphTagFilter(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
