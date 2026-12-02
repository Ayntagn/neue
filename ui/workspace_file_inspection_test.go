package ui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
)

func TestInspectFileReleasesPDFPreview(t *testing.T) {
	app, _, filename := snippetsWorkspace(t, "Note.md", "# Note\n", splitMode)
	vault, err := workspace.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault = vault
	previous := app.workspaceTab
	p := &app.pdfPreview
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "preview.pdf"), []byte("cached PDF"), 0o600); err != nil {
		t.Fatal(err)
	}
	loadTimer, debounce, refitTimer := time.NewTimer(time.Hour), time.NewTimer(time.Hour), time.NewTimer(time.Hour)
	for _, timer := range []*time.Timer{loadTimer, debounce, refitTimer} {
		t.Cleanup(func() { timer.Stop() })
	}
	gridContext, gridCancel := context.WithCancel(t.Context())
	t.Cleanup(gridCancel)
	p.enabled, p.returnTab = true, previous
	p.viewer = pdfViewer{
		generation: 1, directory: dir, payload: []byte("cached PDF"),
		loadTimer: loadTimer, debounce: debounce, refitTimer: refitTimer,
		gridContext: gridContext, gridCancel: gridCancel,
	}

	app.showInspectedFile(previous, workspace.FileInspection{Title: "Inspect", Text: "data\n"})
	if p.enabled || p.returnTab != nil || p.viewer.generation != 2 || p.viewer.payload != nil {
		t.Error("inspection retained the previous PDF preview")
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("PDF preview directory remains after inspection: %v", err)
	}
	for _, timer := range []*time.Timer{loadTimer, debounce, refitTimer} {
		if timer.Stop() {
			t.Error("PDF preview timer remained active after inspection")
		}
	}
	if !errors.Is(gridContext.Err(), context.Canceled) {
		t.Error("PDF thumbnail work remained active after inspection")
	}
	if app.workspaceTab == previous || !app.inspection || app.draft.String() != "data\n" {
		t.Fatal("inspection did not activate its result tab")
	}
}
