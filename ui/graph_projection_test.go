package ui

import (
	"cmp"
	"math"
	"slices"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	mygoui "github.com/egoist/mygo/ui"
)

func TestGraphHitMatchesPresentedProjection(t *testing.T) {
	for _, scene := range []struct {
		name  string
		globe bool
	}{{"2D", false}, {"3D", true}} {
		t.Run(scene.name, func(t *testing.T) {
			graph := benchmarkGraphFixture()
			var host workspaceGraph
			canvas := &host.floating
			canvas.paused = true
			options := graphCanvasOptions{
				Globe: scene.globe, Shape: graphSphere, ActivePath: graph.Notes[919].Path,
				Highlight: map[string]float64{graph.Notes[12].Path: 1, graph.Notes[300].Path: .8},
			}
			view := mygoui.NewTester(func(c *mygoui.Context) {
				canvas.view(c, graph, host.layoutFor(graph), options, nil)
			}, 320, 240)
			check := func(at mygoui.Point) {
				t.Helper()
				if got, want := canvas.hit(at), exhaustiveGraphHit(canvas.projected, at); got != want {
					t.Fatalf("zoom %g, pan %+v: hit at %+v = %d, exhaustive hit selected %d", canvas.zoom, canvas.pan, at, got, want)
				}
			}
			for _, zoom := range []float64{1, 2.7, .6} {
				canvas.zoom, canvas.pan = zoom, mygoui.Point{X: 91, Y: -34}
				canvas.yaw, canvas.pitch = zoom, -.17
				view.Frame()
				for y := float32(-4); y <= 244; y += 7 {
					for x := float32(-4); x <= 324; x += 7 {
						check(mygoui.Point{X: x, Y: y})
					}
				}
				for i := 0; i < len(canvas.projected); i += 103 {
					note := canvas.projected[i]
					check(note.point)
					reach := max(9, note.radius+4)
					check(mygoui.Point{X: note.point.X + reach, Y: note.point.Y})
					check(mygoui.Point{X: note.point.X, Y: note.point.Y - reach})
				}
			}
		})
	}
}

func exhaustiveGraphHit(projected []graphProjectedNote, at mygoui.Point) int {
	best, distance, depth := -1, float32(math.Inf(1)), math.Inf(-1)
	for i, note := range projected {
		if note.radius == 0 {
			continue
		}
		dx, dy := at.X-note.point.X, at.Y-note.point.Y
		d := dx*dx + dy*dy
		reach := max(9, note.radius+4)
		if d <= reach*reach && (d < distance || d == distance && note.depth > depth) {
			best, distance, depth = i, d, note.depth
		}
	}
	return best
}

func TestGraphHitDepthAndStableTies(t *testing.T) {
	graph := &vaultindex.Graph{Notes: []vaultindex.GraphNote{{Path: "Back.md"}, {Path: "Front.md"}, {Path: "Front tie.md"}}}
	var host workspaceGraph
	canvas := &host.floating
	canvas.paused = true
	options := graphCanvasOptions{Shape: graphSphere}
	var opened string
	view := mygoui.NewTester(func(c *mygoui.Context) {
		canvas.view(c, graph, host.layoutFor(graph), options, func(path string) { opened = path })
	}, 320, 240)
	for i := range canvas.flat {
		canvas.flat[i] = graphPosition{}
	}
	canvas.spatial[0] = graphPosition{z: -.5}
	canvas.spatial[1], canvas.spatial[2] = graphPosition{z: .5}, graphPosition{z: .5}
	canvas.reset()
	for _, tt := range []struct {
		globe bool
		want  int
	}{{false, 0}, {true, 1}, {false, 0}} {
		options.Globe = tt.globe
		view.Frame()
		view.Move(160, 120)
		view.ClickAt(160, 120)
		if canvas.hover != tt.want || opened != graph.Notes[tt.want].Path {
			t.Errorf("globe=%t: hovered %d and opened %q, want %d and %q", tt.globe, canvas.hover, opened, tt.want, graph.Notes[tt.want].Path)
		}
	}
}

func TestGraphFrameCullsNodesBeforeDepthSort(t *testing.T) {
	graph := &vaultindex.Graph{Notes: []vaultindex.GraphNote{{Path: "Visible.md"}, {Path: "Offscreen.md"}, {Path: "Clipped.md"}}}
	var host workspaceGraph
	canvas := &host.floating
	canvas.paused = true
	options := graphCanvasOptions{Globe: true, Shape: graphSphere}
	view := mygoui.NewTester(func(c *mygoui.Context) {
		canvas.view(c, graph, host.layoutFor(graph), options, nil)
	}, 320, 240)
	canvas.spatial[0] = graphPosition{}
	canvas.spatial[1] = graphPosition{x: 4}
	canvas.spatial[2] = graphPosition{z: 2.5}
	view.Frame()
	if got := canvas.drawOrder; len(got) != 1 || got[0] != 0 {
		t.Fatalf("depth sort includes nodes outside the viewport: %v", got)
	}
}

func TestGraphFramePreservesEqualDepthDrawOrder(t *testing.T) {
	var canvas graphCanvas
	canvas.projected = make([]graphProjectedNote, 13)
	fullOrder := make([]int, len(canvas.projected))
	for i := range canvas.projected {
		fullOrder[i] = i
		canvas.projected[i] = graphProjectedNote{
			point: mygoui.Point{X: 120, Y: 30}, depth: float64(i % 5), radius: 7,
		}
	}
	canvas.projected[0].point.X = 40
	canvas.projected[10].point.X = 40
	// Ties in the original full depth sort can reverse when only the visible
	// subset is sorted. Compare the painter order with the full sort.
	slices.SortFunc(fullOrder, func(a, b int) int { return cmp.Compare(canvas.projected[a].depth, canvas.projected[b].depth) })
	want := slices.DeleteFunc(fullOrder, func(i int) bool { return i != 0 && i != 10 })
	canvas.collectDrawOrder(80, 60, true)
	if !slices.Equal(canvas.drawOrder, want) {
		t.Fatalf("visible equal-depth order = %v, want %v", canvas.drawOrder, want)
	}
}

func TestGraphFlatHitTracksPinnedPositionAndCancel(t *testing.T) {
	graph := &vaultindex.Graph{Notes: []vaultindex.GraphNote{{Path: "Draggable.md"}}}
	var host workspaceGraph
	canvas := &host.floating
	view := mygoui.NewTester(func(c *mygoui.Context) {
		canvas.view(c, graph, host.layoutFor(graph), graphCanvasOptions{}, nil)
	}, 320, 240)
	before := canvas.projected[0].point
	after := mygoui.Point{X: before.X - 90, Y: before.Y + 30}
	view.Press(before.X, before.Y)
	view.Move(after.X, after.Y)
	if canvas.hit(after) != 0 || canvas.hit(before) != -1 {
		t.Fatal("dragged note should be hittable at the pinned position")
	}
	view.CancelPress()
	if canvas.hit(before) != 0 || canvas.hit(after) != -1 {
		t.Fatal("canceling the drag should restore the original hit position")
	}
}

func TestGraphFlatHitRetainsOffscreenNodeMargin(t *testing.T) {
	graph := &vaultindex.Graph{Notes: []vaultindex.GraphNote{{Path: "Search.md"}}}
	var host workspaceGraph
	canvas := &host.floating
	options := graphCanvasOptions{Highlight: map[string]float64{"Search.md": 3}}
	view := mygoui.NewTester(func(c *mygoui.Context) {
		canvas.view(c, graph, host.layoutFor(graph), options, nil)
	}, 320, 240)
	canvas.flat[0] = graphPosition{x: -180 / graphFlatScale(canvas.size, false)}
	canvas.reset()
	view.Frame()
	if len(canvas.drawOrder) != 0 {
		t.Fatalf("offscreen note was queued to draw: %+v", canvas.projected[0])
	}
	if canvas.hit(mygoui.Point{X: 2, Y: 120}) != 0 || canvas.hit(mygoui.Point{X: 3, Y: 120}) != -1 {
		t.Fatalf("offscreen note must keep its exact hit margin: %+v", canvas.projected[0])
	}
}

func TestGraphEdgeCullKeepsCrossingAndGrazingSegments(t *testing.T) {
	for _, tt := range []struct {
		name string
		a, b mygoui.Point
		want bool
	}{
		{"cross", mygoui.Point{X: -20, Y: 30}, mygoui.Point{X: 30, Y: -20}, true},
		{"graze", mygoui.Point{X: -11, Y: 10.5}, mygoui.Point{X: 10.5, Y: -11}, true},
		{"stroke at edge", mygoui.Point{X: -.4, Y: 20}, mygoui.Point{X: -.4, Y: 40}, true},
		{"miss corner", mygoui.Point{X: -20, Y: 10}, mygoui.Point{X: 10, Y: -20}, false},
		{"miss side", mygoui.Point{X: -4, Y: 20}, mygoui.Point{X: -4, Y: 40}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := graphEdgeVisible(tt.a, tt.b, 80, 60); got != tt.want {
				t.Errorf("edge visible = %t, want %t", got, tt.want)
			}
		})
	}
}
