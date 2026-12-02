package ui

import (
	"fmt"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	mygoui "github.com/egoist/mygo/ui"
)

func benchmarkGraphFixture() *vaultindex.Graph {
	const count = 4501
	graph := &vaultindex.Graph{
		Notes: make([]vaultindex.GraphNote, count),
		Edges: make([]vaultindex.GraphEdge, 0, count*3),
	}
	for i := range graph.Notes {
		graph.Notes[i].Path = fmt.Sprintf("Notes/Reference %04d.md", i)
		for _, step := range [...]int{1, 13, 97} {
			graph.Edges = append(graph.Edges, vaultindex.GraphEdge{From: i, To: (i + step) % count})
		}
	}
	return graph
}

func BenchmarkGraph4501(b *testing.B) {
	graph := benchmarkGraphFixture()
	for _, scene := range []struct {
		name  string
		globe bool
	}{{"2D", false}, {"3D", true}} {
		b.Run(scene.name, func(b *testing.B) {
			newCanvas := func() (*graphCanvas, *mygoui.Tester) {
				var host workspaceGraph
				canvas := &host.floating
				canvas.zoom, canvas.paused = 1.4, true
				canvas.pan = mygoui.Point{X: 170, Y: 55}
				options := graphCanvasOptions{Globe: scene.globe, Lines: true, Shape: graphSphere, ActivePath: graph.Notes[0].Path}
				view := mygoui.NewTester(func(c *mygoui.Context) {
					canvas.view(c, graph, host.layoutFor(graph), options, nil)
				}, 520, 380)
				return canvas, view
			}
			b.Run("Frame", func(b *testing.B) {
				canvas, view := newCanvas()
				b.ReportAllocs()
				for b.Loop() {
					if scene.globe {
						canvas.yaw += .004
					}
					view.Frame()
				}
			})
			if !scene.globe {
				b.Run("PanFrame", func(b *testing.B) {
					canvas, view := newCanvas()
					b.ReportAllocs()
					for i := 0; b.Loop(); i++ {
						canvas.pan.X = 170 + float32(i%64)
						view.Frame()
					}
				})
			}
			b.Run("Hover", func(b *testing.B) {
				canvas, _ := newCanvas()
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					canvas.setHover(i % len(graph.Notes))
				}
			})
			b.Run("Hit", func(b *testing.B) {
				canvas, _ := newCanvas()
				var points [256]mygoui.Point
				for i := range points {
					points[i] = mygoui.Point{X: float32(i * 59 % 520), Y: float32(i * 113 % 380)}
				}
				b.ReportAllocs()
				for i := 0; b.Loop(); i++ {
					canvas.hit(points[i%len(points)])
				}
			})
		})
	}
}
