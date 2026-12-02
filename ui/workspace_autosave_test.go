// spec: EV-UI-255, document auto-save.
package ui

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func blockVaultWriter(t *testing.T, vault *workspace.Vault) func() {
	t.Helper()
	file, err := vault.CreateDocument("Block.md", "# Block\n")
	if err != nil {
		t.Fatal(err)
	}
	info, err := vault.StatEntry(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	locked, release, released := make(chan struct{}), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(released)
		_ = vault.TrashAttachment(file.Path, info, func(string) error {
			close(locked)
			<-release
			return errors.New("leave the fixture in place")
		})
	}()
	select {
	case <-locked:
	case <-released:
		t.Fatal("the fixture did not acquire the Vault writer")
	}
	var once sync.Once
	unblock := func() {
		once.Do(func() { close(release) })
		<-released
	}
	t.Cleanup(unblock)
	return unblock
}

func TestAutoSaveFrameReturnsBeforeVaultWrite(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const original = "# Original\n"
	vault, session := savedTabsFixture(t, 1, original)
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("# Updated\n")
	tester.Frame()
	returned := make(chan struct{})
	go func() {
		tester.Advance(documentAutoSaveDelay)
		close(returned)
	}()
	select {
	case <-returned:
		if saved, err := vault.ReadDocument(tab.document.Path); err != nil || saved.Text != original {
			t.Errorf("a blocked writer unexpectedly published %q (%v)", saved.Text, err)
		}
	case <-time.After(time.Second):
		t.Error("the UI frame waited for a blocked Vault writer")
	}
	unblock()
	<-returned
	if !app.saveTab(tab, nil) {
		t.Fatal(app.problem)
	}
	if saved, err := vault.ReadDocument(tab.document.Path); err != nil || saved.Text != "# Updated\n" {
		t.Fatalf("the explicit save did not settle the pending write: %q (%v)", saved.Text, err)
	}
}

func TestAutoSaveDebouncesAndRefusesExternalRevision(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	store, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	const original = "# Draft\n"
	doc, err := store.CreateDocument("Draft.md", original)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, doc.Path)
	tab := &workspaceTab{document: doc, draft: editor.NewBuffer(doc.Text), storage: store, folderRoot: root}
	app := &workspaceWindow{workspaceTab: tab, tabs: []*workspaceTab{tab}}
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	appendText := func(text string) {
		end := tab.draft.Len()
		tab.draft.Edit(editor.Edit{Start: end, End: end, Text: text})
		tester.Frame()
	}
	checkDisk := func(want string) {
		t.Helper()
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("disk contains %q; want %q (%v)", got, want, err)
		}
	}

	appendText("First\n")
	tester.Advance(7 * time.Second)
	appendText("Second\n")
	tester.Advance(8 * time.Second)
	checkDisk(original)
	tester.Advance(7 * time.Second)
	app.waitForTabSave(tab)
	const saved = original + "First\nSecond\n"
	checkDisk(saved)
	if tab.draft.Modified() {
		t.Fatal("successful auto-save left the draft marked edited")
	}

	appendText("Still in the editor\n")
	const external = "# Changed outside the editor\n"
	if err := os.WriteFile(path, []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	tester.Advance(15 * time.Second)
	app.waitForTabSave(tab)
	checkDisk(external)
	if !strings.Contains(app.problem, workspace.ErrChangedOnDisk.Error()) ||
		tab.draft.String() != saved+"Still in the editor\n" || !tab.draft.Modified() {
		t.Fatalf("conflicting auto-save changed the draft or hid the error: %q", app.problem)
	}

	if err := os.WriteFile(path, []byte(saved), 0o600); err != nil {
		t.Fatal(err)
	}
	tester.Advance(30 * time.Second)
	checkDisk(saved)
}

func TestAutoSaveCommitsSnapshotsAndKeepsNewerUndoDirty(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const original = "# Original\r\n"
	vault, session := savedTabsFixture(t, 1, original)
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("# First\n")
	tester.Frame()
	tester.Advance(documentAutoSaveDelay)
	if !tab.draft.Undo() || tab.draft.Modified() {
		t.Fatal("undo did not return to the original saved text")
	}
	unblock()
	app.waitForTabSave(tab)
	first, err := vault.ReadDocument(tab.document.Path)
	if err != nil || first.Text != "# First\r\n" || !tab.dirty() {
		t.Fatalf("the queued snapshot lost CRLF or marked the subsequent undo clean: %q (%v)", first.Text, err)
	}
	tester.Frame()
	app.waitForTabSave(tab)
	current, err := vault.ReadDocument(tab.document.Path)
	if err != nil || current.Text != original || tab.dirty() {
		t.Fatalf("the follow-up did not save and clean the current draft: %q (%v)", current.Text, err)
	}
	history, err := workspaceVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	absolute := app.absoluteDocument(tab)
	versions, err := history.List(absolute)
	if err != nil || len(versions) != 2 {
		t.Fatalf("expected two committed versions: %v (%v)", versions, err)
	}
	for i, want := range []string{"# First\r\n", original} {
		if got, err := history.Read(absolute, versions[i]); err != nil || got != want {
			t.Fatalf("history revision %d is %q (%v), want %q", i, got, err, want)
		}
	}
}

func TestAutoSaveRevalidatesWhenWriterBecomesAvailable(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Original\n")
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("# Local draft\n")
	tester.Frame()
	tester.Advance(documentAutoSaveDelay)
	const external = "# External\n"
	if err := os.WriteFile(app.absoluteDocument(tab), []byte(external), 0o600); err != nil {
		t.Fatal(err)
	}
	unblock()
	app.waitForTabSave(tab)
	disk, err := vault.ReadDocument(tab.document.Path)
	if err != nil || disk.Text != external || tab.draft.String() != "# Local draft\n" || !tab.dirty() ||
		!strings.Contains(app.problem, workspace.ErrChangedOnDisk.Error()) {
		t.Fatalf("the conflict changed the disk or draft, or did not surface the error: %q (%v), %q", disk.Text, err, app.problem)
	}
	history, err := workspaceVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if versions, err := history.List(app.absoluteDocument(tab)); err != nil || len(versions) != 0 {
		t.Fatalf("the refused commit wrote a version: %v (%v)", versions, err)
	}
}

func TestAutoSaveUndoToCommittedSnapshotStaysClean(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Original\r\n")
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	const committed = "# Updated\n"
	tab.draft.Set(committed)
	app.queueAutoSave(tab)
	tab.draft.Edit(editor.Edit{Start: len(committed), End: len(committed), Text: "temporary edit\n"})
	if !tab.draft.Undo() || tab.draft.String() != committed {
		t.Fatal("undo did not return to the queued snapshot text")
	}
	unblock()
	app.waitForTabSave(tab)
	saved, err := vault.ReadDocument(tab.document.Path)
	if err != nil || saved.Text != "# Updated\r\n" {
		t.Fatalf("saved snapshot = %q (%v)", saved.Text, err)
	}
	if tab.dirty() || tab.autoSave.immediate {
		t.Fatal("the editor still asks to save after undo returned to the committed snapshot")
	}
}

func TestAutoSavePublishesCommittedRevisionAsFileDelta(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "#original\n")
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	application, tasks, started, _ := testVaultWatchApplication(t)
	app.application = application
	application.vaultObservers.attachWindow(app)
	t.Cleanup(app.stopVaultWatch)
	observer := app.index.watch
	emit := waitVaultWatchTest(t, started)
	emit(vaultChanges{full: true})
	waitVaultPublication(t, tasks, func() bool { return app.index.data != nil && !observer.building })
	if _, err := vault.CreateDocument("Unannounced.md", "#unannounced\n"); err != nil {
		t.Fatal(err)
	}
	unblock := blockVaultWriter(t, vault)
	tab := app.workspaceTab
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("#committed\n")
	tester.Frame()
	tester.Advance(documentAutoSaveDelay)
	tab.draft.Set("#unsaved\n")
	unblock()
	app.waitForTabSave(tab)
	if !tab.dirty() || tab.draft.String() != "#unsaved\n" {
		t.Fatal("committing a snapshot changed the newer draft")
	}
	if !observer.building {
		t.Fatal("committing a snapshot did not request an index refresh")
	}
	waitVaultPublication(t, tasks, func() bool { return !observer.building })
	if tags := app.index.data.Tags(tab.document.Path); len(tags) != 1 || tags[0] != "committed" {
		t.Fatalf("the Vault index has tags %v, want the committed revision", tags)
	}
	if len(app.index.data.Tags("Unannounced.md")) != 0 {
		t.Fatal("auto-save scanned unrelated files")
	}
}

func TestCloseWaitsForBackgroundSave(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Original\n")
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("# Pending\n")
	tester.Frame()
	tester.Advance(documentAutoSaveDelay)
	closing, finished := make(chan struct{}), make(chan struct{})
	event := new(mygo.CloseEvent)
	go func() {
		close(closing)
		app.closeRequested(event)
		close(finished)
	}()
	<-closing
	select {
	case <-finished:
		t.Error("window close returned with a save still in flight")
	case <-time.After(25 * time.Millisecond):
	}
	unblock()
	<-finished
	doc, err := vault.ReadDocument(tab.document.Path)
	if err != nil || doc.Text != "# Pending\n" || event.DefaultPrevented() || tab.dirty() || app.modalOpen {
		t.Fatalf("the completed save did not let the clean window close: %q (%v)", doc.Text, err)
	}
}

func TestExplicitSaveWaitsAndWritesLatestDraft(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	vault, session := savedTabsFixture(t, 1, "# Original\n")
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	unblock := blockVaultWriter(t, vault)
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	tab.draft.Set("# Background\n")
	tester.Frame()
	tester.Advance(documentAutoSaveDelay)
	tab.draft.Set("# Latest\n")
	unblock()
	if !app.save() || tab.dirty() || tab.autoSave.pending != nil {
		t.Fatalf("explicit Save did not settle the background write and mark the latest revision: %q", app.problem)
	}
	saved, err := vault.ReadDocument(tab.document.Path)
	if err != nil || saved.Text != "# Latest\n" {
		t.Fatalf("explicit Save wrote %q (%v), want the latest revision", saved.Text, err)
	}
}
