package window

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestFloatingSheetRetainsSplitEditorAndFind(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	s := activeSession(t, a)
	first := a.pageElement()
	first.Editor.Do(vocab.Paste{Text: "one two one"}, time.Now())
	a.splitActive()
	col := frontColumn(t, a)
	second := a.pageElement()
	selectPageText(t, second, 0, 3)
	a.findInSheet()
	selection := second.Editor.Selection()
	second.RestoreScroll(52)
	fp, err := a.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	a.closeColumns()
	a.endFind()
	if s.columns[col] != second || first == second || first.Editor.Engine != second.Editor.Engine || second.Editor.Selection() != selection || second.ScrollY() != 52 {
		t.Fatal("floating the split replaced its editor or changed its reading place")
	}
	if n := findCount(second.Editor).Total; n != 2 {
		t.Fatalf("ending Desk find cleared float matches: got %d, want 2", n)
	}
	// Edits in the detached window are live in the Desk's other view.
	second.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward}, time.Now())
	second.Editor.Do(vocab.Paste{Text: " more"}, time.Now())
	if got := storage.Summarize(first.Editor.Engine.Snapshot().Root()).Words; got != 4 {
		t.Fatalf("Desk view didn't receive the floating edit: %d words", got)
	}
	if err := a.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	if a.pageElement() != second || !a.Shell.FindOpen() || !strings.Contains(a.Shell.FindQuery, "one") {
		t.Fatal("docking failed to restore the split's editor and local find")
	}
}

func TestFloatingDiskSheetSourceSaveAndConflict(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	if err := a.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "draft.md")
	if err := os.WriteFile(path, []byte("# Original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := a.OpenDiskFile(path, true)
	if err != nil {
		t.Fatal(err)
	}
	col := frontColumn(t, a)
	a.Shell.SetSourceMode(columnName(col), true)
	fp, err := a.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	if !fp.sheet.source {
		t.Fatal("detaching a source view discarded its mode")
	}
	body := "# Changed from the float\n\n<!-- retain this -->\n"
	if err := a.syncSourceToEngine(s, body); err != nil {
		t.Fatal(err)
	}
	a.floatingSheetCommand(fp, floatingSave)
	if b, err := os.ReadFile(path); err != nil || string(b) != body {
		t.Fatalf("wrong saved Markdown: %q (%v)", b, err)
	}
	if err := a.syncSourceToEngine(s, body+"local\n"); err != nil {
		t.Fatal(err)
	}
	const external = "# Independent edit\n"
	if err := os.WriteFile(path, []byte(external), 0600); err != nil {
		t.Fatal(err)
	}
	if a.canCloseFloatingSheet(fp) || !s.diskConflict {
		t.Fatal("closed the only view despite a conflicting edit")
	}
	tester := ui.NewTester(func(c *ui.Context) {
		a.renderFloatingSheet(c, fp, shell.PaneFrame{Width: 700, Height: 520, UIFontSize: a.Shell.Settings.UIFontSize})
	}, 700, 520)
	tester.Frame()
	if !tester.HasText(locales.DiskReload()) || !tester.HasText(locales.DiskKeepMine()) {
		t.Fatal("floated note did not present conflict resolution actions")
	}
	a.diskBannerFor(sheetName(s.page)).OnReload()
	if !a.canCloseFloatingSheet(fp) || !strings.Contains(a.serializeSessionRaw(s), "Independent edit") {
		t.Fatal("reload did not resolve the conflict on the floating session")
	}
}

func TestFloatingSheetFrameAutosavesWithoutDesk(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	s := activeSession(t, a)
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	el := a.columnElement(s, fp.tab.ColumnID)
	el.Editor.Do(vocab.Type{Text: "native float edit"}, time.Now())
	ui.NewTester(func(c *ui.Context) { a.floatingView(c, fp) }, 720, 500).Frame()
	// Wait only for the existing SQLite saver; don't collect any edits here.
	if err := a.notebook.saver.Flush(); err != nil {
		t.Fatal(err)
	}
	snap, err := a.notebook.store.LoadPage(s.key, profile.Schema(), doc.NewInterner())
	if err != nil || snap == nil {
		t.Fatalf("floating editor was not persisted: %v", err)
	}
	if got := storage.Summarize(snap.Root()).Words; got != 3 {
		t.Fatalf("persisted %d words, want the float's three", got)
	}
}

func TestFloatingDiskRecoverySurvivesExternalReload(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	if err := a.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "note.md")
	if err := os.WriteFile(path, []byte("# Saved\n"), 0600); err != nil {
		t.Fatal(err)
	}
	const recovery = "# Unsaved recovery\n"
	if err := a.vault.mgr.DraftStore().WriteDraft(path, []byte(recovery), "", "autosave"); err != nil {
		t.Fatal(err)
	}
	s, err := a.OpenDiskFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	a.requestFloatingClose(fp)
	if err := os.WriteFile(path, []byte("# External edit\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := a.CheckDiskSession(s); err != nil {
		t.Fatal(err)
	}
	a.requestFloatingClose(fp)
	if !a.ownsFloating(fp) || !s.draftPending || s.draftContent != recovery || !a.vault.mgr.DraftStore().HasDraft(path) {
		t.Fatal("closing or reloading silently discarded a pending recovery choice")
	}
	a.diskBannerFor(sheetName(s.page)).OnDiscardDraft()
	a.requestFloatingClose(fp)
	if a.ownsFloating(fp) {
		t.Fatal("resolved note remained open")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "# External edit\n" {
		t.Fatalf("discarding a recovery changed the note: %q (%v)", b, err)
	}
}

func TestFloatingDiskEditorAutosavesWithoutDeskFrame(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	if err := a.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "float.md")
	if err := os.WriteFile(path, []byte("original\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, err := a.OpenDiskFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	el := a.columnElement(s, fp.tab.ColumnID)
	el.Editor.Do(vocab.Paste{Text: "floating edit "}, time.Now())
	tester := ui.NewTester(func(c *ui.Context) { a.floatingView(c, fp) }, 720, 500)
	tester.Frame()
	if s.firstDirtyAt.IsZero() {
		t.Fatal("editing a float did not start the disk autosave deadline")
	}
	// Model the maximum debounce interval passing; no explicit save and no
	// main-window frame may be necessary to start the checked disk write.
	s.firstDirtyAt = time.Now().Add(-diskP0MaxWait - diskP1Delay)
	tester.Frame()
	a.waitDiskAutosaves()
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), "floating edit") || !strings.Contains(string(b), "original") {
		t.Fatalf("background save of the floating note: %q (%v)", b, err)
	}
}

func TestFloatingNoteLinkDoesNotReplaceDesk(t *testing.T) {
	a, root := setupRound6TagVault(t, map[string]string{
		"desk.md": "# Desk\n", "source.md": "# Source\n", "target.md": "# Target\n",
	}, nil)
	desk, err := a.OpenDiskFile(filepath.Join(root, "desk.md"), false)
	if err != nil {
		t.Fatal(err)
	}
	deskCol := frontColumn(t, a)
	s, err := a.prepareDiskOpen(filepath.Join(root, "source.md"))
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.floatNewPage(s.page)
	if err != nil {
		t.Fatal(err)
	}
	el := a.columnElement(s, fp.tab.ColumnID)
	for range 2 {
		el.OnFollowLink(page.LinkClick{URL: "target.md#Target", Mods: ui.Cmd})
	}
	if got, ok := a.Workspace.ColumnPage(deskCol); !ok || got != desk.page || frontColumn(t, a) != deskCol {
		t.Fatal("following a link in a float replaced the Desk's active note")
	}
	target := a.diskSessionForPath(filepath.Join(root, "target.md"))
	if target == nil || a.floatingForPage(target.page) == nil || len(a.floating) != 2 {
		t.Fatal("following the note link did not reuse its floating target")
	}
}

func TestFloatingEmptyRecoveryReplacesRichNote(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	if err := a.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "recovery.md")
	if err := os.WriteFile(path, []byte("# Old content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := a.vault.mgr.DraftStore().WriteDraft(path, nil, "", "autosave"); err != nil {
		t.Fatal(err)
	}
	s, err := a.OpenDiskFile(path, false)
	if err != nil {
		t.Fatal(err)
	}
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	a.diskBannerFor(sheetName(s.page)).OnKeepDraft()
	if !a.emptyPage(s.page) || s.draftPending {
		t.Fatal("keeping a zero-byte draft left the previous rich document intact")
	}
	a.requestFloatingClose(fp)
	if a.ownsFloating(fp) {
		t.Fatal("closing after accepting an empty recovery draft failed")
	}
	if b, err := os.ReadFile(path); err != nil || len(b) != 0 {
		t.Fatalf("recovered file is %q, want an existing zero-byte file: %v", b, err)
	}
}

func TestLastFloatingBlankSheetIsDiscarded(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	a.NewSheet(a.Shell.CurrentGroup(), shell.Last)
	s := activeSession(t, a)
	deskCol := frontColumn(t, a)
	a.splitActive()
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	a.requestFloatingClose(fp)
	if a.sessions[s.page] != s || !a.fresh[s.page] {
		t.Fatal("closing the duplicate discarded the fresh sheet still on the Desk")
	}
	fp, err = a.floatColumn(deskCol)
	if err != nil {
		t.Fatal(err)
	}
	a.requestFloatingClose(fp)
	if a.sessions[s.page] != nil || a.fresh[s.page] {
		t.Fatal("closing the last blank sheet left an Untitled note behind")
	}
}

func TestRetiredFloatingNoteDismissesLinkDialog(t *testing.T) {
	a, root := setupRound6TagVault(t, map[string]string{"retiring.md": "# Note\n"}, nil)
	s, err := a.OpenDiskFile(filepath.Join(root, "retiring.md"), false)
	if err != nil {
		t.Fatal(err)
	}
	el := a.pageElement()
	fp, err := a.floatColumn(frontColumn(t, a))
	if err != nil {
		t.Fatal(err)
	}
	if !a.openLinkPopoverInsert(s, el) || !a.floatingSheetModal(fp) {
		t.Fatal("link dialog did not open in the floating editor")
	}
	a.discardTrashedDiskSessions([]*sheetSession{s})
	if a.ownsFloating(fp) || a.floatingSheetModal(nil) || a.linkPopoverOpen() {
		t.Fatal("retiring the note moved its dialog to the Desk")
	}
}

func TestRehostedSourceKeepsBackwardSelectionAndReadingPosition(t *testing.T) {
	a := openNotebookApp(t, t.TempDir())
	s, col := activeSession(t, a), frontColumn(t, a)
	if err := a.syncSourceToEngine(s, strings.Repeat("a source line\n\n", 250)); err != nil {
		t.Fatal(err)
	}
	selectBackwards := true
	view := func(c *ui.Context) {
		ui.Column(c).Width(480).Height(240).Children(func() {
			a.sourceView(c, a.Shell.Settings.Semantic(), s, col, shell.SheetFrame{}, false)
			if selectBackwards {
				c.Resolve(s.sourceViews[col].inner.Handle).SetTextSelection(8, 1)
				selectBackwards = false
			}
		})
	}
	desk := ui.NewTester(view, 480, 240)
	desk.Frame()
	v := s.sourceViews[col]
	v.outer.Y, v.inner.Y = min(v.outer.MaxY, 120), min(v.inner.MaxY, 120)
	desk.Frame()
	outer, inner := v.outer.Y, v.inner.Y
	if outer == 0 && inner == 0 {
		t.Fatal("source editor never scrolled away from its selection")
	}
	a.Shell.SetSourceMode(columnName(col), true)
	fp, err := a.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	ui.NewTester(view, 480, 240).Frame()
	if v.anchor != 8 || v.caret != 1 || v.inner.Y != inner || v.outer.Y != outer {
		t.Fatalf("float restored selection %d→%d, scroll %v/%v; want 8→1, %v/%v", v.anchor, v.caret, v.outer.Y, v.inner.Y, outer, inner)
	}
	if err := a.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	desk.Frame()
	if v.anchor != 8 || v.caret != 1 || v.inner.Y != inner || v.outer.Y != outer {
		t.Fatalf("dock restored selection %d→%d, scroll %v/%v; want 8→1, %v/%v", v.anchor, v.caret, v.outer.Y, v.inner.Y, outer, inner)
	}
}
