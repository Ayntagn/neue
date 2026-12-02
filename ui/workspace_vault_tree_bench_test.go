package ui

import (
	"fmt"
	"runtime"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func vaultSiblingFixture(n int) []workspace.Entry {
	files := make([]workspace.Entry, n)
	for i := range files {
		name := fmt.Sprintf("Note %04d.md", i)
		files[i] = workspace.Entry{Name: name, Path: name}
	}
	return files
}

func vaultTreeTester(entries []workspace.Entry, height int) (*workspaceWindow, *mygoui.Tester) {
	app := &workspaceWindow{workspaceTab: &workspaceTab{}, preferences: &workspacePreferences{}, root: "/vault"}
	app.updateEntries(entries)
	view := mygoui.NewTester(func(c *mygoui.Context) {
		scroll := mygoui.Scroll(c).Width(340).Height(float32(height)).Label("Vault file list")
		scroll.Children(func() { app.drawVaultFileTree(c, scroll, 0) })
	}, 340, height)
	view.Frame()
	return app, view
}

// postGC-B measures the incremental live heap of the fixture, model and
// warmed headless view together. Run each size in isolation for comparisons.
func BenchmarkVaultTreeFrame(b *testing.B) {
	for _, n := range []int{40, 4501} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			app, view := vaultTreeTester(vaultSiblingFixture(n), 480)
			view.Frame()
			b.ReportAllocs()
			for b.Loop() {
				view.Frame()
			}
			runtime.GC()
			runtime.ReadMemStats(&after)
			b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "postGC-B")
			runtime.KeepAlive(app)
			runtime.KeepAlive(view)
		})
	}
}
