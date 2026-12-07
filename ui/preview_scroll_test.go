// spec: FEAT-001 / EV-UI-009, EV-UI-022, EV-UI-059
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// regression: rendered scroll anchors drifted after properties and skipped visible rows.
func TestLivePreviewAnchorsUsePhysicalSourceLines(t *testing.T) {
	source := "---\ntitle: Test\n---\n\n# Start\n\n- [x] One\n- [ ] Two\n\n" +
		"| Heading |\n| --- |\n| Cell |\n\n$$\nx^2\n$$\n"
	markup := previewMarkup{doc: parser.New(livePreviewExtensions)}
	body := markup.renderLive(source, "Test", nil, false).fullHTML()
	for _, fragment := range []string{
		`<h1 id="start" data-source-line="5"`,
		`<li data-source-line="8"><input`,
		`<tr data-source-line="12"><td>Cell`,
		`<div class="math-display" data-source-line="14"`,
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("missing live scroll anchor %q in %s", fragment, body)
		}
	}
}

func TestScrollSyncControlsSharePreferences(t *testing.T) {
	config := t.TempDir()
	t.Setenv("CYBERWRITER_CONFIG_DIR", config)
	defaults, err := loadWorkspacePreferences()
	if err != nil || !defaults.ScrollSyncEnabled || defaults.UseLineBasedScrollSync || !defaults.ScrollPastEnd {
		t.Fatalf("default scroll settings = %+v, err=%v", defaults, err)
	}
	// A workspace saved before scroll sync settings were introduced.
	if err := os.WriteFile(filepath.Join(config, "settings.json"), []byte(`{"scrollPastEnd":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	app, window, _ := snippetsWorkspace(t, "ScrollStudy.md", "# Opening\n\nA note.\n", splitMode)
	*app.preferences, err = loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	window.Frame()
	// Use the native General content viewport with the new Editor preferences.
	settings := mygoui.NewTester(app.generalSettings, 712, 1600)
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Scroll Sync Mode", "Line-based Sync"); err != nil {
		t.Fatal(err)
	}
	if !app.preferences.UseLineBasedScrollSync {
		t.Fatal("Scroll Sync Mode menu did not switch to line-based sync")
	}
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if err := window.ChooseMenuItem("Scroll Sync"); err != nil {
		t.Fatal(err)
	}
	if app.preferences.ScrollSyncEnabled {
		t.Fatal("Scroll Sync menu item did not disable sync")
	}
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	for _, item := range window.Menu() {
		if item == "Scroll Sync Mode" {
			t.Fatal("Scroll Sync Mode submenu remained visible with sync off")
		}
	}
	settings.Frame()
	if err := settings.Click("Scroll Sync"); err != nil {
		t.Fatal(err)
	}
	window.Frame()
	if err := window.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	foundMode := false
	for _, item := range window.Menu() {
		if item == "Scroll Sync Mode" {
			foundMode = true
			break
		}
	}
	if !foundMode {
		t.Fatal("General did not reenable the Scroll Sync Mode submenu")
	}
	loaded, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if !loaded.ScrollSyncEnabled || !loaded.UseLineBasedScrollSync || loaded.ScrollPastEnd {
		t.Fatalf("saved settings = %+v", loaded)
	}
}
