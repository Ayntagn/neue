package ui

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRestoreBackgroundTabsLoadOnDemand(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 4, "# Original\n")
	foreignRoot := t.TempDir()
	session.Notes[2] = savedTab{Path: "External.md", Root: foreignRoot, Mode: previewMode}
	if err := os.WriteFile(filepath.Join(foreignRoot, "External.md"), []byte("# External\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	if len(app.tabs) != len(session.Notes) || app.workspaceTab != app.tabs[3] || app.draft == nil {
		t.Fatalf("restore lost the saved selection or tab order: %+v", app.windowSnapshot())
	}
	for i, tab := range app.tabs[:3] {
		want := session.Notes[i]
		if tab.title() != want.Path || tab.mode != want.Mode || tab.draft != nil || tab.code != nil ||
			tab.document.Text != "" || tab.storage != nil || tab.metricsSnapshot.Len() != 0 {
			t.Fatalf("background tab %d loaded or lost its identity: %q, mode %d", i, tab.title(), tab.mode)
		}
	}
	target := app.tabs[0]
	if err := os.WriteFile(app.absoluteDocument(target), []byte("# Changed before activation\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app.activateTab(target)
	if app.workspaceTab != target || target.draft == nil || target.draft.String() != "# Changed before activation\n" {
		t.Fatal("first activation did not load the current file into the original tab")
	}
	app.persistSession()
	prefs, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prefs.Session.Notes, session.Notes) || prefs.Session.ActiveTab != 1 ||
		app.tabs[1].draft != nil || app.tabs[2].draft != nil {
		t.Fatalf("saving session metadata dropped or loaded background tabs: %+v", prefs.Session.Notes)
	}
	reopened := windowForSessionTest(vault)
	reopened.restoreWindow(prefs.Session.savedWindow)
	if !slices.Equal(reopened.windowSnapshot().Notes, session.Notes) || reopened.workspaceTab != reopened.tabs[0] {
		t.Fatal("the restarted session did not restore the same tabs in order")
	}
	missing := reopened.tabs[2]
	if err := os.Remove(filepath.Join(foreignRoot, "External.md")); err != nil {
		t.Fatal(err)
	}
	reopened.activateTab(missing)
	if reopened.workspaceTab == missing || !strings.Contains(reopened.problem, `Could not open "External.md"`) {
		t.Fatalf("opening a missing tab changed selection or lost the error: %q", reopened.problem)
	}
	reopened.closeTab(missing)
	if slices.Contains(reopened.tabs, missing) || reopened.modalOpen {
		t.Fatal("closing an unloaded tab did not remove it directly")
	}
}

func TestRestoreOnlyVisibleMultiFileTabs(t *testing.T) {
	vault, session := savedTabsFixture(t, 2, "# Text\n")
	root := t.TempDir()
	externalPath := filepath.Join(root, "Table.csv")
	if err := os.WriteFile(externalPath, []byte("item,count\na,2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	drawing, err := vault.CreateDrawing()
	if err != nil {
		t.Fatal(err)
	}
	session.Notes = append(session.Notes, savedTab{Path: "Table.csv", Root: root, Mode: splitMode}, savedTab{Path: drawing.Path})
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	app.toggleMultiFile()
	if !app.multiFile.active || app.tabs[0].draft == nil || app.tabs[2].draft != nil || app.tabs[3].drawing != nil {
		t.Fatal("opening multi-file view did not load exactly the visible Markdown tabs")
	}
	app.setMultiFileRendered(true)
	app.multiFile.layout.arrangement = multiFileRows
	reopened := windowForSessionTest(vault)
	reopened.restoreWindow(app.windowSnapshot())
	if !reopened.multiFile.active || !reopened.multiFile.rendered || reopened.multiFile.layout.arrangement != multiFileRows ||
		reopened.tabs[0].draft == nil || reopened.tabs[1].draft == nil || reopened.tabs[2].draft != nil || reopened.tabs[3].drawing != nil {
		t.Fatal("reopening the saved multi-file view did not match its visible membership")
	}
	reopened.toggleMultiFile()
	external := reopened.tabs[2]
	if reopened.absoluteDocument(external) != externalPath {
		t.Fatal("a deferred external tab lost its folder")
	}
	reopened.activateTab(external)
	if reopened.workspaceTab != external || external.draft == nil || external.draft.String() != "item,count\na,2\n" || external.mode != splitMode {
		t.Fatal("activating an external tab did not load the saved path and mode")
	}
	t.Cleanup(func() { reopened.releaseTabStorage(external) })
	tab := reopened.tabs[3]
	reopened.activateTab(tab)
	if reopened.workspaceTab != tab || tab.drawing == nil || tab.draft != nil {
		t.Fatal("activating a deferred drawing did not open it")
	}
}

func TestRestoreMissingActiveTabKeepsItsIdentity(t *testing.T) {
	vault, session := savedTabsFixture(t, 2, "# Text\n")
	if err := os.Remove(filepath.Join(vault.RootPath(), session.Active)); err != nil {
		t.Fatal(err)
	}
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	if app.workspaceTab != app.tabs[0] || app.draft == nil || !strings.Contains(app.problem, session.Active) ||
		!slices.Equal(app.windowSnapshot().Notes, session.Notes) {
		t.Fatalf("missing active file lost the saved tab, fallback, or error: %q, %+v", app.problem, app.windowSnapshot())
	}
}

func TestDeferredTabsFollowRenameAndFolderMoveAcrossWindows(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 2, "# Text\n")
	if err := vault.CreateFolder("Ready"); err != nil {
		t.Fatal(err)
	}
	app, other := windowForSessionTest(vault), windowForSessionTest(vault)
	application := &workspaceApplication{windows: []*workspaceWindow{app, other}}
	app.application, other.application = application, application
	other.restoreWindow(session)
	tab := other.tabs[0]
	if err := app.moveNote("Note 01.md", "note 01.md"); err != nil {
		t.Fatal(err)
	}
	if err := app.moveVaultEntryToFolder("note 01.md", "Ready", false); err != nil {
		t.Fatal(err)
	}
	if got := other.windowSnapshot().Notes[0].Path; got != "Ready/note 01.md" || tab.draft != nil {
		t.Fatalf("moved background tab has path %q or was loaded", got)
	}
	other.activateTab(tab)
	if other.workspaceTab != tab || other.workingText() != "# Text\n" {
		t.Fatalf("background tab did not load from its moved path: %s", other.problem)
	}
}

func TestFolderMoveRebasesDeferredAliasAndItsMilestone(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Active\n")
	if err := vault.CreateFolder("Project"); err != nil {
		t.Fatal(err)
	}
	if err := vault.CreateFolder("Archive"); err != nil {
		t.Fatal(err)
	}
	const before = "Project/Plan.md"
	const after = "Archive/Project/Plan.md"
	if _, err := vault.CreateDocument(before, "# Plan\n"); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "ProjectAlias")
	if err := os.Symlink(filepath.Join(vault.RootPath(), "Project"), alias); err != nil {
		t.Skipf("could not create a folder alias: %v", err)
	}
	session.Notes = append(session.Notes, savedTab{Path: "Plan.md", Root: alias})
	history, err := workspaceVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if err := history.Record(filepath.Join(vault.RootPath(), before), "previous revision\n"); err != nil {
		t.Fatal(err)
	}
	aliasPath := filepath.Join(alias, "Plan.md")
	if _, err := history.SaveMilestone(aliasPath, "Publication", "milestone text\n"); err != nil {
		t.Fatal(err)
	}
	app, other := windowForSessionTest(vault), windowForSessionTest(vault)
	application := &workspaceApplication{windows: []*workspaceWindow{app, other}}
	app.application, other.application = application, application
	other.restoreWindow(session)
	tab := other.tabs[1]
	if err := app.moveVaultEntryToFolder("Project", "Archive", true); err != nil {
		t.Fatal(err)
	}
	if tab.document.Path != after || tab.folderRoot != "" || tab.draft != nil {
		t.Fatalf("the move loaded the deferred tab or lost its new identity: %+v", other.windowSnapshot().Notes)
	}
	filename := filepath.Join(vault.RootPath(), after)
	versions, err := history.List(filename)
	if err != nil || len(versions) != 2 || versions[0].Label != "Publication" {
		t.Fatalf("the move lost automatic history or the named milestone: %v (%v)", versions, err)
	}
	if text, err := history.Read(filename, versions[0]); err != nil || text != "milestone text\n" {
		t.Fatalf("the moved milestone has text %q (%v)", text, err)
	}
	if !other.activateTab(tab) || tab.draft.String() != "# Plan\n" {
		t.Fatalf("opening the moved tab failed: %s", other.problem)
	}
}

func TestTrashClosesDeferredTabsAcrossWindows(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 2, "# Text\n")
	app, other := windowForSessionTest(vault), windowForSessionTest(vault)
	application := &workspaceApplication{windows: []*workspaceWindow{app, other}}
	app.application, other.application = application, application
	app.restoreWindow(session)
	other.restoreWindow(session)
	first, second := app.tabs[0], other.tabs[0]
	app.trashConfirmedNote("Note 01.md")
	if slices.Contains(app.tabs, first) || slices.Contains(other.tabs, second) || first.draft != nil || second.draft != nil {
		t.Fatal("trashing a note did not close its deferred copies without opening them")
	}
	if _, err := vault.ReadDocument("Note 01.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the note still exists at its original path: %v", err)
	}
}
