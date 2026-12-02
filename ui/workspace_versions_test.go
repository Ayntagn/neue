// spec: FEAT-001 / EV-ARCMD-020
package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestVersionBrowserComparesAndNamesSelectedSnapshot(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	const current = "# Plan\r\nNew line\r\n"
	const historical = "# Plan\r\nOriginal line\r\nA second line\r\n"
	note, err := vault.CreateDocument("Plan.md", current)
	if err != nil {
		t.Fatal(err)
	}
	tab := &workspaceTab{document: note, draft: editor.NewBuffer(current)}
	app := &workspaceWindow{root: vault.RootPath(), vault: vault, workspaceTab: tab, preferences: &workspacePreferences{}}
	browser := &workspaceVersionBrowser{
		app: app, tab: tab, history: workspace.VersionHistory{Directory: t.TempDir()},
		path: filepath.Join(vault.RootPath(), note.Path), openedText: note.Text, current: tab.draft.String(),
	}
	if err := browser.history.Record(browser.path, historical); err != nil {
		t.Fatal(err)
	}
	browser.loadVersions(workspace.NoteVersion{})
	view := mygoui.NewTester(browser.draw, 560, 360)
	click := func(label string) {
		t.Helper()
		if err := view.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("Document version")
	click(browser.labels[1])
	click("Compare with Current")
	if !view.HasText("Restore · +2 / −1 lines") {
		t.Fatal("comparison must describe the changes produced by restoring the selected version")
	}
	click("Save as Milestone…")
	const label = "定稿 👩‍💻"
	view.Type(label)
	view.Key(0, mygoui.KeyEnter)
	click("Milestones only")
	if selected := browser.versions[browser.selection]; selected.Label != label || browser.diff != nil {
		t.Fatalf("milestone should be selected after saving and filtering: %+v", selected)
	}
	if browser.preview != historical {
		t.Fatalf("saved milestone preview = %q, want selected history %q", browser.preview, historical)
	}
	stored, err := vault.ReadDocument(note.Path)
	if err != nil || stored.Text != current || tab.draft.Modified() {
		t.Fatalf("version browsing changed the draft or disk: %q, %v", stored.Text, err)
	}

	click("Document version")
	click("Current Document")
	updated, err := vault.SaveDocument(note, "# Changed outside the browser\r\n")
	if err != nil {
		t.Fatal(err)
	}
	tab.document, tab.draft = updated, editor.NewBuffer(updated.Text)
	click("Save as Milestone…")
	view.Type("Outdated current document")
	view.Key(0, mygoui.KeyEnter)
	versions, err := browser.history.List(browser.path)
	if err != nil || len(versions) != 2 || !strings.Contains(browser.milestoneProblem, "changed on disk") {
		t.Fatalf("the stale current document was not rejected: versions=%+v problem=%q err=%v", versions, browser.milestoneProblem, err)
	}
}

func TestVersionBrowserSettlesAnotherWindowsSaveBeforeNamingCurrentDocument(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Original\n")
	first := windowForSessionTest(vault)
	second := windowForSessionTest(vault)
	application := &workspaceApplication{windows: []*workspaceWindow{first, second}}
	first.application, second.application = application, application
	first.restoreWindow(session)
	second.restoreWindow(session)
	tab := first.workspaceTab
	browser := &workspaceVersionBrowser{
		app: first, tab: tab, history: workspace.VersionHistory{Directory: t.TempDir()},
		path: first.absoluteDocument(tab), openedText: tab.document.Text,
		selection: currentNoteVersion, namingMilestone: true, milestoneName: "Old content",
	}

	other := second.workspaceTab
	other.draft.Set("# Saved from another window\n")
	second.queueAutoSave(other)
	<-other.autoSave.pending.done
	browser.saveMilestone()
	if !strings.Contains(browser.milestoneProblem, "changed on disk") || other.autoSave.pending != nil || other.dirty() {
		t.Fatalf("stale milestone was not rejected after publishing the other save: %q", browser.milestoneProblem)
	}
	versions, err := browser.history.List(browser.path)
	if err != nil || len(versions) != 0 {
		t.Fatalf("stale milestone was recorded: %v (%v)", versions, err)
	}
}
