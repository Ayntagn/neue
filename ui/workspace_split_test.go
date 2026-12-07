// spec: EV-UI-232 / EV-UI-233
package ui

import (
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestWorkspaceSplitDividerDrag(t *testing.T) {
	app, tester, path := snippetsWorkspace(t, "Split.md", "# Heading\n\nDocument body.\n", splitMode)
	vault, err := workspace.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vault.Close() })
	app.vault, app.vaultVisible = vault, true
	app.code.Select(2, 9)
	selection := app.code.Selection()
	tester.SetSize(1294, 1080)
	tester.SetScale(2)
	tester.Frame()
	readPanes := func() (mygoui.AccessInfo, mygoui.AccessInfo) {
		t.Helper()
		source, sourceOK := tester.AccessByRole(mygoui.RoleTextField, "Source editor")
		preview, previewOK := tester.AccessByRole(mygoui.RoleScroll, "Markdown Preview")
		if !sourceOK || !previewOK || !source.Focused {
			t.Fatalf("panes = source %+v, preview %+v; expected both visible with source focus", source, preview)
		}
		return source, preview
	}
	source0, preview0 := readPanes()
	if source0.Bounds.X != activityRailWidth+explorerPanelWidth+8 ||
		source0.Bounds.W != 476.5 || preview0.Bounds.W != 476 ||
		preview0.Bounds.X-source0.Bounds.X-source0.Bounds.W != 16.5 {
		t.Fatalf("initial split panes = source %+v, preview %+v", source0.Bounds, preview0.Bounds)
	}
	divider, ok := tester.AccessByRole(mygoui.RoleSplitter, "Resize source and preview")
	if !ok || divider.Bounds.W != 9 {
		t.Fatalf("expected nine-point splitter, got %+v", divider)
	}
	x, y := divider.Bounds.X+divider.Bounds.W/2, divider.Bounds.Y+divider.Bounds.H/2
	tester.Move(x, y)
	if got := tester.Cursor(); got != mygoui.CursorResizeEW {
		t.Fatalf("splitter cursor = %v", got)
	}
	tester.Press(x, y)
	tester.Move(x+0.5, y)
	if s, p := readPanes(); s.Bounds.W != source0.Bounds.W || p.Bounds.W != preview0.Bounds.W {
		t.Fatalf("sub-threshold move changed panes: %+v / %+v", s.Bounds, p.Bounds)
	}
	tester.Move(x+40, y)
	sourceDragged, previewDragged := readPanes()
	if sourceDragged.Bounds.W <= source0.Bounds.W || previewDragged.Bounds.W >= preview0.Bounds.W {
		t.Fatalf("dragging right did not widen source: %+v / %+v", sourceDragged.Bounds, previewDragged.Bounds)
	}
	tester.Move(x+240, y)
	if _, p := readPanes(); p.Bounds.W < 420 {
		t.Fatalf("preview shrank below minimum: %+v", p.Bounds)
	}
	tester.Move(x-260, y)
	if s, _ := readPanes(); s.Bounds.W < 393 {
		t.Fatalf("source shrank below minimum: %+v", s.Bounds)
	}
	tester.Move(x+40, y)
	tester.Release(x+40, y)
	if s, p := readPanes(); s.Bounds.W != sourceDragged.Bounds.W || p.Bounds.W != previewDragged.Bounds.W {
		t.Fatalf("release changed panes: %+v / %+v", s.Bounds, p.Bounds)
	}
	if app.split.drag.held || app.split.drag.moved || app.code.Selection() != selection || app.draft.Modified() {
		t.Fatal("divider release changed the editor selection, document or drag state")
	}
	app.setMode(sourceMode)
	tester.Frame()
	if _, ok := tester.AccessByRole(mygoui.RoleSplitter, "Resize source and preview"); ok {
		t.Fatal("splitter remained in the source-only layout")
	}
	app.setMode(splitMode)
	tester.Frame()
	if s, p := readPanes(); s.Bounds.W != sourceDragged.Bounds.W || p.Bounds.W != previewDragged.Bounds.W {
		t.Fatalf("re-entering split mode lost ratio: %+v / %+v", s.Bounds, p.Bounds)
	}
	tester.SetSize(1210, 1080)
	if s, p := readPanes(); s.Bounds.W >= sourceDragged.Bounds.W || p.Bounds.W < 420 {
		t.Fatalf("narrow window did not clamp panes: %+v / %+v", s.Bounds, p.Bounds)
	}
	tester.SetSize(1294, 1080)
	if s, p := readPanes(); s.Bounds.W != sourceDragged.Bounds.W || p.Bounds.W != previewDragged.Bounds.W {
		t.Fatalf("widening window did not restore ratio: %+v / %+v", s.Bounds, p.Bounds)
	}
}
