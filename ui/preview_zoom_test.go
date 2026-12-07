// spec: FEAT-001 / EV-UI-009, EV-UI-043, EV-UI-060
package ui

import (
	"testing"

	"cyberwriter/internal/core/workspace"
)

func TestPreviewZoomToolbar(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, window, _ := snippetsWorkspace(t, "Viewport.md", "# Preview viewport\n\nA note.\n", splitMode)
	choose := func(item string) {
		t.Helper()
		if err := window.Click("Preview Actions"); err != nil {
			t.Fatal(err)
		}
		if err := window.ChooseMenuItem(item); err != nil {
			t.Fatal(err)
		}
	}
	checkZoom := func(want int) {
		t.Helper()
		if app.previewZoom != want {
			t.Fatalf("preview zoom = %d, want %d", app.previewZoom, want)
		}
	}
	choose("Zoom Out")
	checkZoom(75)
	choose("Zoom Out")
	choose("Zoom Out")
	checkZoom(25)
	if err := window.Click("Preview Actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Zoom Out"); err == nil {
		t.Fatal("Zoom Out available at 25%")
	}
	choose("Reset Zoom (25%)")
	checkZoom(100)
	choose("Zoom In")
	checkZoom(125)
	firstTab := app.workspaceTab
	secondTab := &workspaceTab{mode: splitMode}
	app.setTabDocument(secondTab, workspace.Document{Path: "Second.md", Text: "# Another note\n"})
	app.tabs = append(app.tabs, secondTab)
	app.activateTab(secondTab)
	window.Frame()
	checkZoom(125)
	app.activateTab(firstTab)
	window.Frame()
	checkZoom(125)
	for step := 125; step < 400; step += 25 {
		choose("Zoom In")
	}
	checkZoom(400)
	if err := window.Click("Preview Actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Zoom In"); err == nil {
		t.Fatal("Zoom In available at 400%")
	}
	saved, err := loadWorkspacePreferences()
	if err != nil || saved.Session.PreviewZoom != 400 {
		t.Fatalf("saved scene zoom = %d, err=%v", saved.Session.PreviewZoom, err)
	}
	app.setMode(previewMode)
	window.Frame()
	checkZoom(400)
	choose("Reset Zoom (400%)")
	checkZoom(100)
	if err := window.Click("Preview Actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Refresh Preview"); err != nil {
		t.Fatalf("Refresh Preview missing from Preview Actions: %v", err)
	}
}
