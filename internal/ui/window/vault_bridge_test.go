package window

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/egoist/mygo/ui"
)

func TestVaultMountLooseFileAndLosslessRoundTrip(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}

	// Create a local vault with YAML frontmatter, raw HTML, and wikilinks.
	vaultDir := filepath.Join(t.TempDir(), "MyVault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "Research"), 0o755); err != nil {
		t.Fatal(err)
	}
	noteA := filepath.Join(vaultDir, "Research", "Alpha.md")
	original := "---\ntitle: Alpha Study\ntags: [science, ml]\ncustom_meta: 42\n---\n\n# Alpha Study\n\nFirst paragraph.\n\n<div class=\"keep-me\">Untouched HTML</div>\n\nLinks to [[Beta]].\n"
	if err := os.WriteFile(noteA, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}
	noteB := filepath.Join(vaultDir, "Beta.md")
	if err := os.WriteFile(noteB, []byte("# Beta\n\nReferencing [[Alpha]] here.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Mount vault and verify Field group + search integration.
	v, err := app.MountVault(vaultDir)
	if err != nil {
		t.Fatalf("MountVault failed: %v", err)
	}
	groups := app.Groups("")
	foundVault := false
	for _, g := range groups {
		if g.VaultRoot == v.Root && g.Name == "MyVault" {
			foundVault = true
		}
	}
	if !foundVault {
		t.Fatalf("mounted vault missing from Field groups: %#v", groups)
	}
	found := app.Search("Alpha")
	if len(found.Sheets) == 0 {
		t.Fatalf("expected vault search hit for Alpha, got none")
	}

	// Open a loose .md file outside the vault.
	loosePath := filepath.Join(t.TempDir(), "Scratch.md")
	looseRaw := "---\nauthor: Alice\n---\n\n# Scratch\n\nHello world.\n\n<span data-x=\"1\">raw</span>\n"
	if err := os.WriteFile(loosePath, []byte(looseRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(loosePath, false)
	if err != nil {
		t.Fatalf("OpenDiskFile failed: %v", err)
	}
	if _, ok := app.Group(looseGroupID); !ok {
		t.Fatal("Loose group should exist after opening loose .md file")
	}

	// Render frame to load engine, edit text, save, and verify untouched YAML + HTML survive byte-for-byte.
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	el := app.frontEditor()
	if el == nil {
		t.Fatal("expected active editor for loose disk file")
	}
	tester.Type("Edited ")
	tester.Frame()
	sess.diskDirty = true
	if err := app.FlushPending(); err != nil {
		t.Fatalf("FlushPending failed: %v", err)
	}
	savedBytes, err := os.ReadFile(loosePath)
	if err != nil {
		t.Fatal(err)
	}
	saved := string(savedBytes)
	if !strings.Contains(saved, "author: Alice") {
		t.Fatalf("YAML frontmatter was lost:\n%s", saved)
	}
	if !strings.Contains(saved, `<span data-x="1">raw</span>`) {
		t.Fatalf("raw HTML was altered:\n%s", saved)
	}
	if !strings.Contains(saved, "Edited") {
		t.Fatalf("user edit was not written to disk:\n%s", saved)
	}

	// Verify backlinks & SheetInfo for Alpha.md.
	sessA, err := app.OpenDiskFile(noteA, true)
	if err != nil {
		t.Fatal(err)
	}
	bl := app.backlinksDataFor(sheetName(sessA.page))
	if len(bl.Incoming) != 1 || bl.Incoming[0].SourceTitle != "Beta" {
		t.Fatalf("unexpected backlinks for Alpha: %#v", bl.Incoming)
	}
	info, ok := app.SheetInfo(sheetName(sessA.page))
	if !ok || info.VaultName != "MyVault" || info.BacklinkCount != 1 || len(info.LocalGraph.Nodes) < 2 {
		t.Fatalf("unexpected vault SheetInfo: ok=%v info=%#v", ok, info)
	}
}

func TestExternalDiskModificationCleanReloadAndDirtyConflict(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	path := filepath.Join(t.TempDir(), "Watched.md")
	if err := os.WriteFile(path, []byte("# Original\n\nBody v1.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// 1. Clean buffer + external edit => seamless reload.
	if err := os.WriteFile(path, []byte("# Original\n\nBody v2 from disk.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, err := app.CheckDiskSession(sess)
	if err != nil || status != vault.ExternalReloadable {
		t.Fatalf("status=%v err=%v, want ExternalReloadable", status, err)
	}
	if sess.diskConflict {
		t.Fatal("clean external modification should reload without conflict")
	}
	raw := app.serializeSessionRaw(sess)
	if !strings.Contains(raw, "Body v2 from disk") {
		t.Fatalf("expected reloaded content, got:\n%s", raw)
	}

	// 2. Dirty buffer + external edit => non-blocking 32pt conflict bar!
	sess.diskDirty = true
	if err := os.WriteFile(path, []byte("# Original\n\nBody v3 conflicting.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	status, err = app.CheckDiskSession(sess)
	if err != nil || status != vault.ExternalConflict {
		t.Fatalf("status=%v err=%v, want ExternalConflict", status, err)
	}
	if !sess.diskConflict {
		t.Fatal("expected diskConflict flag to be set")
	}
	tester.Frame()
	if !tester.HasText("Changed on disk") || !tester.HasText("Reload") || !tester.HasText("Keep mine") {
		t.Fatalf("expected non-blocking conflict bar, got texts: %#v", tester.Texts())
	}

	// Resolving via Reload clears conflict and brings v3 in.
	banner := app.diskBannerFor(sheetName(sess.page))
	banner.OnReload()
	if sess.diskConflict {
		t.Fatal("conflict should clear after Reload")
	}
	if !strings.Contains(app.serializeSessionRaw(sess), "Body v3 conflicting") {
		t.Fatal("Reload did not load v3 from disk")
	}
}

func TestHotPathSyncMenuGatingAndClosedSessionEviction(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()

	app.MainMenu()
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	afterFirst := app.menuSyncCount

	// Repeated idle frames MUST NOT rebuild menus!
	for range 10 {
		tester.Frame()
	}
	if app.menuSyncCount != afterFirst {
		t.Fatalf("syncMenu ran on idle frames: count went from %d to %d", afterFirst, app.menuSyncCount)
	}

	// State change (toggling Graph overlay) triggers exactly one menu sync.
	if err := app.routeCommand(keymap.ShowGraph); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.menuSyncCount != afterFirst+1 {
		t.Fatalf("expected menu sync on state change: got %d, want %d", app.menuSyncCount, afterFirst+1)
	}

	// Open a disk file, ensure its engine is live, then close its column and verify eviction.
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "EvictMe.md")
	if err := os.WriteFile(p, []byte("# Evict\n\nClean content.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(p, true)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if sess.engine == nil {
		t.Fatal("expected live engine while open")
	}
	app.closeColumn(sheetColumn(t, app, sheetName(sess.page)))
	tester.Frame()
	if sess.engine != nil {
		t.Fatal("closed clean disk session engine should be evicted to keep RAM low")
	}
}

func TestSourceViewToggleCommandAndTemplates(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()

	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := filepath.Join(t.TempDir(), "Notes")
	if err := os.MkdirAll(filepath.Join(vaultDir, "_templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "_templates", "Daily.md"), []byte("# {{title}}\n\nDate: {{date}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	tmpls := app.discoverTemplates()
	if len(tmpls) != 1 || tmpls[0].Filename != "Daily.md" {
		t.Fatalf("unexpected templates: %#v", tmpls)
	}
	sess, err := app.createFromTemplate(tmpls[0])
	if err != nil {
		t.Fatalf("createFromTemplate failed: %v", err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	if !strings.Contains(app.serializeSessionRaw(sess), "Date: ") {
		t.Fatalf("template did not expand")
	}

	// Toggle per-pane Source view via ⌘E command routing.
	if err := app.routeCommand(keymap.ToggleSource); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !app.Shell.IsSourceMode(app.Shell.ActiveColumn) {
		t.Fatal("ToggleSource command did not enable Source mode on active pane")
	}
	_ = shell.TemplateItem{}
}
