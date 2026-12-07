package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestStudioIDEShellDefaultWYSIWYGAndExplorerCollapsed(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	src := "# Overview\n\nOpening paragraph.\n\n## Details\n\nSecond paragraph with **bold** text.\n"
	app, tester, filename := snippetsWorkspace(t, "Studio.md", src, wysiwygMode)
	vault, err := workspace.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault, app.root = vault, filepath.Dir(filename)
	app.entries, app.vaultFileCount, err = readWorkspaceEntries(vault, false)
	if err != nil {
		t.Fatal(err)
	}
	tester.SetSize(1280, 820)
	tester.Frame()

	// Default shell: Activity Rail present, Explorer collapsed, Inspector collapsed, WYSIWYG active, Outline tick rail visible.
	if rail, ok := tester.Access("Activity rail"); !ok || rail.Bounds.W != activityRailWidth {
		t.Fatalf("Activity rail = %+v (ok=%v), want width %d", rail, ok, activityRailWidth)
	}
	if app.vaultPanelVisible() {
		t.Fatal("Explorer should default to collapsed")
	}
	if _, ok := tester.Access("Vault sidebar"); ok {
		t.Fatal("Vault sidebar should not render while collapsed")
	}
	if app.inspectorPanelVisible() {
		t.Fatal("Right inspector should default to collapsed")
	}
	if _, ok := tester.Access("Outline rail"); !ok {
		t.Fatal("Tick-wave Outline rail should be visible in WYSIWYG mode when inspector is closed")
	}
	if _, ok := tester.Access("Open Inspector"); !ok {
		t.Fatal("Right inspector peek handle should be visible when inspector is closed")
	}

	// Cmd+Shift+B toggles Explorer open and closed.
	if err := tester.Click("Explorer"); err != nil {
		t.Fatalf("click Explorer: %v", err)
	}
	if !app.vaultPanelVisible() {
		t.Fatal("clicking Explorer did not open Vault sidebar")
	}
	if sidebar, ok := tester.Access("Vault sidebar"); !ok || sidebar.Bounds.W != explorerPanelWidth {
		t.Fatalf("Explorer bounds = %+v (ok=%v), want width %d", sidebar, ok, explorerPanelWidth)
	}
	if err := tester.Click("Close Vault sidebar"); err != nil {
		t.Fatalf("click Close Vault sidebar: %v", err)
	}
	if app.vaultPanelVisible() {
		t.Fatal("Collapse Explorer did not close Vault sidebar")
	}

	// Right Inspector tabs: AI, Outline, Properties, Links, Graph.
	if err := tester.Click("Toggle Inspector"); err != nil {
		t.Fatalf("click Toggle Inspector: %v", err)
	}
	if !app.inspectorPanelVisible() {
		t.Fatal("Toggle Inspector did not open Right Inspector")
	}
	if _, ok := tester.Access("Right inspector"); !ok {
		t.Fatal("Right inspector container not rendered")
	}
	for _, tab := range []struct {
		label string
		want  workspaceInspectorTab
	}{
		{"Inspector Outline", inspectorOutline},
		{"Inspector Properties", inspectorProperties},
		{"Inspector Links", inspectorLinks},
		{"Inspector Graph", inspectorGraph},
		{"Inspector AI", inspectorAI},
	} {
		if err := tester.Click(tab.label); err != nil {
			t.Fatalf("click %s: %v", tab.label, err)
		}
		if app.inspectorTab != tab.want {
			t.Fatalf("after clicking %s, inspectorTab = %d, want %d", tab.label, app.inspectorTab, tab.want)
		}
	}
	if err := tester.Click("Close Inspector"); err != nil {
		t.Fatalf("click Close Inspector: %v", err)
	}
	if app.inspectorPanelVisible() {
		t.Fatal("Close Inspector did not close Right Inspector")
	}

	// Bookmarks shelf toggles from Activity Rail.
	if err := tester.Click("Bookmarks"); err != nil {
		t.Fatalf("click Bookmarks: %v", err)
	}
	if !app.bookmarksDrawerOpen {
		t.Fatal("clicking Bookmarks did not open Bookmarks shelf")
	}
	if _, ok := tester.Access("Bookmarks shelf"); !ok {
		t.Fatal("Bookmarks shelf overlay not rendered")
	}
	if err := tester.Click("Close Bookmarks"); err != nil {
		t.Fatalf("click Close Bookmarks: %v", err)
	}
	if app.bookmarksDrawerOpen {
		t.Fatal("Close Bookmarks did not close Bookmarks shelf")
	}
}

func TestStudioModeTogglePreservesCaretAndFloatingDock(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	src := "# Heading One\n\nFirst paragraph.\n\n## Target Section\n\nNeedle phrase here.\n"
	app, tester, _ := snippetsWorkspace(t, "Continuity.md", src, wysiwygMode)
	tester.SetSize(1280, 820)
	tester.Frame()

	// Floating Writing Dock is hidden by default and toggles via toggleFormatToolbar / Cmd+Alt+T.
	if _, ok := tester.Access("Formatting Toolbar"); ok {
		t.Fatal("Floating Writing Dock should be hidden by default")
	}
	app.toggleFormatToolbar()
	tester.Frame()
	if dock, ok := tester.Access("Formatting Toolbar"); !ok || dock.Bounds.Y < 700 {
		t.Fatalf("Floating Writing Dock should render near bottom center, got %+v (ok=%v)", dock, ok)
	}

	// Position caret on "Needle" in WYSIWYG, press Cmd+\ to toggle to Source, verify caret lands on Needle.
	doc := app.wys.session.Document
	needleVisual := strings.Index(doc.Text().String(), "Needle")
	if needleVisual < 0 {
		t.Fatal("Needle not found in visual text")
	}
	doc.SetSelection(needleVisual, needleVisual)
	tester.Frame()

	tester.Key(mygoui.Cmd, mygoui.KeyBackslash)
	if app.displayedMode() != sourceMode {
		t.Fatalf("Cmd+\\ from WYSIWYG switched to mode %d, want sourceMode", app.displayedMode())
	}
	gotSrc := app.code.Selection().End()
	wantSrc := strings.Index(src, "Needle")
	if gotSrc < wantSrc-2 || gotSrc > wantSrc+8 {
		t.Fatalf("WYSIWYG -> Source caret = %d, want near %d", gotSrc, wantSrc)
	}

	// Press Cmd+\ again to toggle back to WYSIWYG and verify caret returns near Needle.
	tester.Key(mygoui.Cmd, mygoui.KeyBackslash)
	if app.displayedMode() != wysiwygMode {
		t.Fatalf("Cmd+\\ from Source switched to mode %d, want wysiwygMode", app.displayedMode())
	}
	a, _ := app.wys.session.Document.Selection()
	if a < needleVisual-4 || a > needleVisual+8 {
		t.Fatalf("Source -> WYSIWYG caret = %d, want near %d", a, needleVisual)
	}
}

func TestStudioCommandDashboardShortcutAndThemes(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, tester, _ := snippetsWorkspace(t, "Themes.md", "# Studio Themes\n\nBody copy.\n", wysiwygMode)
	tester.SetSize(1280, 820)

	for _, appearance := range []workspaceAppearance{appearanceStudioDark, appearanceStudioLight} {
		app.preferences.Appearance = appearance
		tester.Frame()
		if _, ok := tester.Access("Activity rail"); !ok {
			t.Fatalf("Activity rail missing under %s", appearance)
		}
		// Cmd+K opens Categorized Command Dashboard.
		tester.Key(mygoui.Cmd, mygoui.KeyK)
		if !app.commandPalette.open {
			t.Fatalf("Cmd+K did not open Command Dashboard under %s", appearance)
		}
		if _, ok := tester.AccessByRole(mygoui.RoleDialog, "Command Palette"); !ok {
			t.Fatalf("Command Palette dialog missing under %s", appearance)
		}
		tester.Key(0, mygoui.KeyEscape)
		if app.commandPalette.open {
			t.Fatalf("Escape did not dismiss Command Dashboard under %s", appearance)
		}
	}

	// Accessibility: HighContrast and ReduceTransparency render cleanly without panic.
	tester.SetPreferences(mygoui.Preferences{HighContrast: true, ReduceTransparency: true})
	tester.Frame()
	if _, ok := tester.Access("Activity rail"); !ok {
		t.Fatal("Activity rail missing under HighContrast + ReduceTransparency")
	}
}

func TestStudioPlainTextNeverEntersWYSIWYG(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const original = "team_name = alpha_beta\n"
	app, tester, _ := snippetsWorkspace(t, "notes.md", original, sourceMode)
	app.document.Path = "notes.txt"
	tester.SetSize(1200, 760)
	tester.Frame()

	// Cmd+\ must NOT switch a plain-text file into Markdown WYSIWYG.
	app.togglePreview()
	tester.Frame()
	if app.displayedMode() == wysiwygMode {
		t.Fatal("togglePreview entered WYSIWYG mode on a .txt file")
	}
	app.setMode(wysiwygMode)
	tester.Frame()
	if app.displayedMode() == wysiwygMode {
		t.Fatal("setMode(wysiwygMode) entered WYSIWYG mode on a .txt file")
	}
	if app.draft.String() != original {
		t.Fatalf("plain-text draft mutated to %q, want %q", app.draft.String(), original)
	}
}

func TestStudioNarrowWindowProtectsEditorWidth(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, tester, filename := snippetsWorkspace(t, "Narrow.md", "# Narrow\n\nBody.\n", wysiwygMode)
	vault, err := workspace.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault, app.root = vault, filepath.Dir(filename)
	tester.SetSize(720, 600)
	tester.Frame()

	// Opening Explorer on a narrow 720pt window works, and then opening AI Inspector auto-collapses Explorer
	// so the editor never gets squeezed down to 64pt.
	app.toggleVaultSidebar()
	tester.Frame()
	if !app.vaultPanelVisible() {
		t.Fatal("Explorer did not open at 720pt")
	}
	app.openInspector(inspectorAI)
	tester.Frame()
	if !app.inspectorPanelVisible() {
		t.Fatal("AI Inspector did not open at 720pt")
	}
	if app.vaultPanelVisible() {
		t.Fatal("Explorer stayed open alongside AI Inspector at 720pt, squeezing editor")
	}
	editor, ok := tester.AccessByRole(mygoui.RoleTextField, "WYSIWYG editor")
	if !ok || editor.Bounds.W < 260 {
		t.Fatalf("WYSIWYG editor width at 720pt = %+v (ok=%v), want >= 260pt", editor.Bounds, ok)
	}
}

