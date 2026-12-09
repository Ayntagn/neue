package window

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestRound7FileTreeRecoveryDraftsGuardTrash(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Box/Closed.md": "# Saved\n", "Open.md": "# Saved\n"}, nil)
	for _, tc := range []struct {
		note, target string
		kind         fileTreeRowKind
	}{
		{"Box/Closed.md", "Box", fileTreeRowFolder}, {"Open.md", "Open.md", fileTreeRowNote},
	} {
		path := filepath.Join(root, tc.note)
		ds := app.vault.mgr.DraftStore()
		if err := ds.WriteDraft(path, []byte("# Recovered\n"), "", "test"); err != nil {
			t.Fatal(err)
		}
		if tc.kind == fileTreeRowNote {
			sess, err := app.OpenDiskFile(path, false)
			if err != nil {
				t.Fatalf("opening recovery draft: %v", err)
			}
			if _, err := app.openEngine(sess); err != nil || !sess.draftPending {
				t.Fatalf("loading recovery draft: %v", err)
			}
		}
		app.trashFileTreeRow(fileTreeRow{Kind: tc.kind, AbsPath: filepath.Join(root, tc.target), Name: tc.target})
		round7RequireFile(t, path, true)
		if draft, ok := ds.LoadDraft(path); !ok || string(draft.Content) != "# Recovered\n" {
			t.Fatalf("recovery content lost for %s", tc.note)
		}
		if got := app.fileTree.toast; got == nil || got.kind != fileTreeToastError {
			t.Fatalf("trash did not show a recovery warning for %s", tc.note)
		}
	}
}

func TestRound7QuickCreateRejectsSymlinkAndStaleFolder(t *testing.T) {
	app, root := setupRound6TagVault(t, nil, nil)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(root, "Link")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	res := app.ResolveCreateTarget("/Link/Child/Title", nil)
	if _, err := app.CreateNoteAt(res.Target, res.Title, shell.OpenInPlace); !errors.Is(err, vault.ErrFolderSymlink) {
		t.Fatalf("create through directory symlink: %v", err)
	}
	round7RequireFile(t, filepath.Join(outside, "Child"), false)
	if _, err := app.vault.mgr.CreateFolder(root, "Selected"); err != nil {
		t.Fatal(err)
	}
	chip := app.vaultFolderTarget(root, "", "Selected")
	if err := os.Remove(filepath.Join(root, chip.RelPath)); err != nil {
		t.Fatal(err)
	}
	if _, err := app.CreateNoteAt(chip, "Title", shell.OpenInPlace); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("create in stale folder: %v", err)
	}
	round7RequireFile(t, filepath.Join(root, chip.RelPath), false)
}

func TestRound7FileTreeKeepsSelectionAndBlocksMenuWhileEditing(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"B.md": "# B\n", "C.md": "# C\n"}, nil)
	app.fileTree.focused = true
	if !app.selectFileTreePath(filepath.Join(root, "C.md")) {
		t.Fatal("select C")
	}
	if _, _, err := app.vault.mgr.CreateNoteInDir(root, "A", "# A\n"); err != nil {
		t.Fatal(err)
	}
	app.bumpVaultState()
	row, ok := app.selectedFileTreeRow()
	if !ok || row.Name != "C" {
		t.Fatalf("selected row after insertion: %+v", row)
	}
	app.startFileTreeRename(row)
	for _, cmd := range []keymap.CommandID{keymap.Trash, keymap.Rename, keymap.Duplicate, keymap.NewPage, keymap.NewPageInFolder} {
		if app.fileTreeCommandState(cmd, "").Enabled || app.handleFileTreeMenuCommand(cmd, nil) {
			t.Fatalf("mutation command %v bypassed inline edit", cmd)
		}
	}
}

func TestRound7FileTreeUndoUsesEntryAndArtifactIdentity(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"A.md": "# A\n", "B.md": "# B\n", "C.md": "# C\n"}, nil)
	trash := func(name string) *fileTreeToast {
		app.trashFileTreeRow(fileTreeRow{Kind: fileTreeRowNote, Name: name, AbsPath: filepath.Join(root, name+".md")})
		toast := app.fileTree.toast
		if toast == nil || toast.undoID == 0 {
			t.Fatalf("trash %s did not produce a bound Undo toast", name)
		}
		return toast
	}
	aToast := trash("A")
	trash("B")
	app.fileTree.toast = aToast
	tester := ui.NewTester(app.fileTreeView, 300, 440)
	round7Click(t, tester, locales.Undo())
	round7RequireFile(t, filepath.Join(root, "A.md"), true)
	round7RequireFile(t, filepath.Join(root, "B.md"), false)

	trash("C")
	bad := app.fileTree.undoStack[len(app.fileTree.undoStack)-1]
	if err := os.Rename(bad.newPath, bad.newPath+".kept"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad.newPath, []byte("# Replacement\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.undoFileTreeOp()
	round7RequireFile(t, filepath.Join(root, "B.md"), true)
	round7RequireFile(t, filepath.Join(root, "C.md"), false)
	if body, err := os.ReadFile(bad.newPath); err != nil || string(body) != "# Replacement\n" || len(app.fileTree.undoStack) != 0 {
		t.Fatalf("stale Undo changed replacement or blocked prior Undo: %q (%v)", body, err)
	}
}

func TestRound7FileTreeConfirmationRejectsReplacementDirectory(t *testing.T) {
	files := map[string]string{}
	for i := range fileTreeBulkTrashThreshold {
		files[fmt.Sprintf("Bulk/Note-%d.md", i)] = "# Note\n"
	}
	app, root := setupRound6TagVault(t, files, nil)
	dir := filepath.Join(root, "Bulk")
	app.requestFileTreeTrash(fileTreeRow{Kind: fileTreeRowFolder, Name: "Bulk", RelPath: "Bulk", AbsPath: dir})
	if app.fileTree.confirmTrash == nil {
		t.Fatal("expected bulk trash confirmation")
	}
	if err := os.Rename(dir, filepath.Join(root, "Moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	app.confirmFileTreeTrash()
	round7RequireFile(t, dir, true)
	if len(app.fileTree.undoStack) != 0 {
		t.Fatal("confirmation trashed a replacement folder")
	}
}

func TestRound7ExternalFolderRenameKeepsPageIdentity(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Old/Sub/Note.md": "# Note\n"}, nil)
	from, to := filepath.Join(root, "Old"), filepath.Join(root, "New")
	old, next := filepath.Join(from, "Sub", "Note.md"), filepath.Join(to, "Sub", "Note.md")
	sess, err := app.OpenDiskFile(old, false)
	if err != nil {
		t.Fatal(err)
	}
	mgr := app.vault.mgr
	if err := mgr.SetNotePinned(old, true); err != nil {
		t.Fatal(err)
	}
	at, _ := mgr.NoteOpenedAt(old)
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	app.handleVaultDeltas([]vault.WatchDelta{
		{Path: next, Op: vault.DeltaCreate},
		{OldPath: filepath.Dir(old), Path: filepath.Dir(next), Op: vault.DeltaRename, IsDir: true},
		{OldPath: old, Path: next, Op: vault.DeltaRename},
		{OldPath: from, Path: to, Op: vault.DeltaRename, IsDir: true},
		{Path: to, Op: vault.DeltaRemove, IsDir: true},
	})
	if n, ok := app.vault.index.Note(next); !ok || n.PageKey != vault.PageKey(sess.key) || sess.diskPath != next {
		t.Fatalf("external rename changed identity: %+v, session path=%q", n, sess.diskPath)
	}
	if got, _ := mgr.NoteOpenedAt(next); !got.Equal(at) || !mgr.IsNotePinned(next) || mgr.IsNotePinned(old) {
		t.Fatalf("external rename lost metadata: recent=%v, pinned=%t", got, mgr.IsNotePinned(next))
	}
}

func TestRound7FileTreeSymlinkSessionFollowsLogicalFolder(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Old/Anchor.md": "# Anchor\n", "Target.md": "# Target\n"}, nil)
	oldDir := filepath.Join(root, "Old")
	oldAlias := filepath.Join(oldDir, "Link.md")
	if err := os.Symlink(filepath.Join(root, "Target.md"), oldAlias); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	sess, err := app.OpenDiskFile(oldAlias, false)
	if err != nil {
		t.Fatal(err)
	}
	sess.diskConflict = true
	edit := &fileTreeEdit{original: oldDir, initial: "Old", kind: fileTreeRowFolder}
	if _, err := app.renameFileTreeItem(edit, "New"); !errors.Is(err, vault.ErrExternalConflict) {
		t.Fatalf("folder rename missed conflicted alias: %v", err)
	}
	sess.diskConflict = false
	path, err := app.renameFileTreeItem(edit, "New")
	if err != nil || sess.diskPath != filepath.Join(path, "Link.md") || sess.diskCanonicalPath != canonicalDiskKey(filepath.Join(root, "Target.md")) {
		t.Fatalf("alias session after rename: %v (%q, %q)", err, sess.diskPath, sess.diskCanonicalPath)
	}
}

func TestRound7FileTreeOpenPreservesRecoveryAndDiscardedPageStaysGone(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Open.md": "# Open\n", "Other.md": "# Other\n"}, nil)
	old, other := filepath.Join(root, "Open.md"), filepath.Join(root, "Other.md")
	sess, err := app.OpenDiskFile(old, false)
	if err != nil {
		t.Fatal(err)
	}
	sess.draftPending, sess.draftContent = true, "# Pending\n"
	app.fileTreeOpenRow(fileTreeRow{Kind: fileTreeRowNote, AbsPath: other}, openInPlace, false)
	if leaf := app.Workspace.Tree().Leaves()[0]; len(leaf.Tabs) != 2 || leaf.Tabs[0].SheetID != sess.page {
		t.Fatalf("open displaced the recovery tab: %+v", leaf.Tabs)
	}
	app.fileTreeOpenRow(fileTreeRow{Kind: fileTreeRowNote, AbsPath: old}, openInPlace, false)
	sess.draftPending = false
	app.trashFileTreeRow(fileTreeRow{Kind: fileTreeRowNote, Name: "Open", AbsPath: old})
	if _, ok := app.Workspace.Page(sess.page); ok {
		t.Fatal("trashed note still has a workspace page")
	}
	if err := app.SavePersistedDeskTree(); err != nil {
		t.Fatal(err)
	}
	for _, leaf := range app.Workspace.Tree().Leaves() {
		for _, tab := range leaf.Tabs {
			if tab.SheetID == sess.page {
				t.Fatal("persisting the Desk resurrected a trashed tab")
			}
		}
	}
}

func TestRound7FileTreeDropsUnopenedNoteIntoPreviewedZone(t *testing.T) {
	for _, tc := range []struct {
		name string
		x, y float32
		axis workspace.SplitAxis
	}{
		{"top", 0.5, 0.12, workspace.AxisVertical},
		{"center", 0.5, 0.5, 0},
		{"left", 0.12, 0.5, workspace.AxisHorizontal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, root := setupRound6TagVault(t, map[string]string{"Existing.md": "# Existing\n", "Dragged.md": "# Dragged\n"}, nil)
			prev, err := app.OpenDiskFile(filepath.Join(root, "Existing.md"), false)
			if err != nil {
				t.Fatal(err)
			}
			desk := ui.NewTester(app.View, 1200, 800)
			desk.Advance(time.Second)
			pane, ok := desk.AccessByRole(ui.RoleGroup, "Existing")
			if !ok {
				t.Fatal("existing Desk pane has no bounds")
			}
			path := filepath.Join(root, "Dragged.md")
			if app.diskSessionForPath(path) != nil {
				t.Fatal("test requires an unopened note")
			}
			app.beginFileTreeNoteDrag(path, "Dragged")
			app.updateFileTreeNoteDrag(pane.Bounds.X+pane.Bounds.W*tc.x, pane.Bounds.Y+pane.Bounds.H*tc.y)
			if !app.commitFileTreeNoteDrag() {
				t.Fatal("Desk drop was rejected")
			}
			got := app.Workspace.Tree()
			moved := app.diskSessionForPath(path)
			if moved == nil {
				t.Fatal("dropped note has no session")
			}
			if tc.name == "center" {
				if leaf := got.Leaf; leaf == nil || len(leaf.Tabs) != 2 || leaf.Tabs[0].SheetID != prev.page || leaf.Tabs[1].SheetID != moved.page {
					t.Fatalf("center drop did not stack in the destination: %+v", got)
				}
			} else if split := got.Split; split == nil || split.Axis != tc.axis || split.First.Leaf.Tabs[0].SheetID != moved.page || split.Second.Leaf.Tabs[0].SheetID != prev.page {
				t.Fatalf("drop did not put the new note in the first pane on axis %v: %+v", tc.axis, got)
			}
		})
	}
}

func TestRound7FileTreeCommands(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Box/Report.md": "# Report\n"}, nil)
	app.fileTree.focused = true
	revealed := ""
	app.showInFolderHook = func(path string) { revealed = path }
	var madeKey bool
	app.showMainHook = func(makeKey bool) { madeKey = makeKey }

	mounted := []keymap.CommandID{keymap.NewPage, keymap.NewPageInFolder, keymap.RevealInFinder}
	always := []keymap.CommandID{keymap.FindInSheet, keymap.ClosePage, keymap.ToggleFileTree, keymap.QuickOpen}
	for _, id := range append(mounted, always...) {
		if !app.commandState(id, string(id)).Enabled {
			t.Errorf("command %q disabled with a mounted vault", id)
		}
	}
	for _, id := range []keymap.CommandID{keymap.NewGroup, keymap.Pin, keymap.SplitPage, keymap.ToggleSource, keymap.ShowGraph, keymap.Settings} {
		state := app.commandState(id, string(id))
		if state.Enabled || state.Label != string(id) || app.handleFileTreeMenuCommand(id, nil) {
			t.Errorf("unsupported command %q escaped File Tree routing: %+v", id, state)
		}
	}
	if !app.commandState(keymap.Rename, "").Enabled || !app.commandState(keymap.Trash, "").Enabled || app.commandState(keymap.Duplicate, "").Enabled {
		t.Fatal("folder selection should allow Rename and Trash, with Duplicate disabled")
	}
	if !app.handleFileTreeMenuCommand(keymap.NewPage, nil) || app.fileTree.edit == nil || app.fileTree.edit.kind != fileTreeRowNote {
		t.Fatal("New Page did not open inline note editing")
	}
	app.cancelFileTreeEdit()
	if !app.handleFileTreeMenuCommand(keymap.NewPageInFolder, nil) || app.fileTree.edit == nil || app.fileTree.edit.kind != fileTreeRowFolder {
		t.Fatal("New Page in Folder did not open inline folder editing")
	}
	app.cancelFileTreeEdit()
	app.setFileTreeFolderExpanded("Box", true)
	app.fileTree.selectedIdx = 1
	if !app.commandState(keymap.Duplicate, "").Enabled {
		t.Fatal("note selection should allow Duplicate")
	}
	if !app.handleFileTreeMenuCommand(keymap.RevealInFinder, nil) || revealed != filepath.Join(root, "Box", "Report.md") {
		t.Fatalf("Reveal in Finder targeted %q", revealed)
	}
	app.setFileTreeMode(fileTreeModeTags)
	for _, id := range []keymap.CommandID{keymap.Rename, keymap.Duplicate, keymap.Trash} {
		if app.commandState(id, "").Enabled || app.handleFileTreeMenuCommand(id, nil) {
			t.Errorf("command %q should be disabled on Tags", id)
		}
	}
	if !app.handleFileTreeMenuCommand(keymap.RevealInFinder, nil) || revealed != root {
		t.Fatalf("Reveal in Finder from Tags targeted %q", revealed)
	}
	if !app.handleFileTreeMenuCommand(keymap.QuickOpen, nil) || !app.Shell.SwitcherOpen() || !madeKey {
		t.Fatal("Quick Open did not forward to the Desk switcher")
	}
	if !app.handleFileTreeMenuCommand(keymap.ToggleFileTree, nil) || app.isFileTreeFocused() {
		t.Fatal("Toggle File Tree did not close the focused tree")
	}

	empty, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = empty.Close() })
	empty.fileTree.focused = true
	for _, id := range mounted {
		if empty.commandState(id, "").Enabled || empty.handleFileTreeMenuCommand(id, nil) {
			t.Errorf("command %q should require a mounted vault", id)
		}
	}
	for _, id := range always {
		if !empty.commandState(id, "").Enabled {
			t.Errorf("command %q should be available before mounting a vault", id)
		}
	}
}

func TestRound7QuickLibraryAndSmartNewSheet(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Work/Field.md": "# Field Report\n\nField findings #project\n",
		"Work/Map.md":   "# Survey Map\n",
	}, nil)
	if _, err := app.vault.mgr.CreateFolder(root, "Empty"); err != nil {
		t.Fatal(err)
	}
	app.bumpVaultState()
	app.NewSheet("", shell.Last)
	notebook := activeSession(t, app)
	field := filepath.Join(root, "Work", "Field.md")
	mapPath := filepath.Join(root, "Work", "Map.md")

	var foundVault, foundNotebook bool
	for _, note := range app.RecentSheets(10) {
		foundVault = foundVault || note.ID == app.diskSheetID(field) && note.Words > 0 && !note.Updated.IsZero()
		foundNotebook = foundNotebook || note.ID == sheetName(notebook.page)
	}
	if !foundVault || !foundNotebook {
		t.Fatalf("RecentSheets missed a source: %+v", app.RecentSheets(10))
	}

	folders := app.QuickFolders("", 20)
	for _, name := range []string{"Empty", "Work"} {
		if !slices.ContainsFunc(folders, func(folder shell.FolderTarget) bool { return folder.RelPath == name && folder.VaultRoot == root }) {
			t.Fatalf("QuickFolders missed %q: %+v", name, folders)
		}
	}
	scope := app.vaultFolderTarget(root, "", "Work")
	for _, term := range []string{"field report", "#project"} {
		hits := app.QuickMatch(term, &scope, 10)
		if len(hits) != 1 || hits[0].Sheet.ID != app.diskSheetID(field) {
			t.Fatalf("QuickMatch %q returned %+v", term, hits)
		}
	}
	if !app.OpenSheetMode(app.diskSheetID(field), shell.OpenInPlace) {
		t.Fatal("could not open the vault result")
	}
	first := activeSession(t, app)
	if first.diskPath != field || app.DefaultCreateTarget().RelPath != "Work" {
		t.Fatalf("unexpected active note or create target: %q %+v", first.diskPath, app.DefaultCreateTarget())
	}

	if err := app.routeCommand(keymap.NewPage); err != nil {
		t.Fatal(err)
	}
	second := activeSession(t, app)
	front, _ := app.Workspace.FrontPane()
	leaf := app.Workspace.Tree().FindLeaf(front)
	if first == second || len(leaf.Tabs) != 2 || leaf.Tabs[0].SheetID != first.page || filepath.Dir(second.diskPath) != filepath.Dir(field) {
		t.Fatalf("smart New Sheet replaced the active tab or chose the wrong folder: %+v, %s", leaf.Tabs, second.diskPath)
	}
	panes := len(app.Workspace.Tree().Leaves())
	if !app.OpenSheetMode(app.diskSheetID(mapPath), shell.OpenBeside) || len(app.Workspace.Tree().Leaves()) != panes+1 {
		t.Fatal("OpenSheetMode did not open the note beside the tab stack")
	}
	id, err := app.CreateNoteAt(app.vaultFolderTarget(root, "", "Empty"), "Trip Plan", shell.OpenNewTab)
	if err != nil {
		t.Fatal(err)
	}
	if got := activeSession(t, app); got.diskPath != filepath.Join(root, "Empty", "Trip Plan.md") || sheetName(got.page) != id {
		t.Fatalf("CreateNoteAt opened %q with id %q", got.diskPath, id)
	}
}

func TestRound7RebindDiskPathPrefix(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Old/Sub/Open.md":   "# Open\n",
		"Old/Sub/Closed.md": "# Closed\n",
		"Oldish/Keep.md":    "# Keep\n",
	}, nil)
	dir := filepath.Join(root, "Old")
	old := filepath.Join(dir, "Sub", "Open.md")
	if _, err := app.OpenDiskFile(old, false); err != nil {
		t.Fatal(err)
	}
	session := activeSession(t, app)
	oldKey := session.key
	app.fileTree.vaultRoot = root
	app.fileTree.expanded = map[string]bool{"Old": true, "Old/Sub": true, "Oldish": true}
	app.fileTree.lastSyncedNote = canonicalDiskKey(old)
	app.lastCreateTarget = app.vaultFolderTarget(root, "", "Old/Sub")
	ds := app.vault.mgr.DraftStore()
	for _, name := range []string{"Open.md", "Closed.md"} {
		if err := ds.WriteDraft(filepath.Join(dir, "Sub", name), []byte(name), "hash", "test"); err != nil {
			t.Fatal(err)
		}
	}
	move, err := app.vault.mgr.RenameFolder(dir, "New")
	if err != nil {
		t.Fatal(err)
	}
	app.rebindDiskPathPrefix(move.OldDir, move.NewDir)
	next := filepath.Join(move.NewDir, "Sub", "Open.md")
	if session.diskPath != next || app.diskSessionForPath(next) != session || app.diskSessionForPath(old) != nil || session.key != oldKey {
		t.Fatalf("session was not rebound in place: %s %+v", session.diskPath, app.diskSessions)
	}
	for _, name := range []string{"Open.md", "Closed.md"} {
		draft, ok := ds.LoadDraft(filepath.Join(move.NewDir, "Sub", name))
		if !ok || string(draft.Content) != name || ds.HasDraft(filepath.Join(dir, "Sub", name)) {
			t.Fatalf("draft %s was not migrated: %+v", name, draft)
		}
	}
	if expanded := app.fileTree.expanded; expanded["Old"] || expanded["Old/Sub"] || !expanded["New"] || !expanded["New/Sub"] || !expanded["Oldish"] {
		t.Fatalf("expanded folder paths after rename: %v", expanded)
	}
	if app.lastCreateTarget.RelPath != "New/Sub" || app.fileTree.lastSyncedNote != canonicalDiskKey(next) {
		t.Fatalf("creation target or active note retained the old prefix: %+v, %s", app.lastCreateTarget, app.fileTree.lastSyncedNote)
	}
}

func round7Click(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
}

func round7Key(tester *ui.Tester, mods ui.Modifiers, key ui.Key) {
	tester.Key(mods, key)
	tester.Frame()
}

func round7Row(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	rect, ok := tester.Find(label)
	if !ok {
		t.Fatalf("%q is not visible. UI shows %v", label, tester.Texts())
	}
	return rect
}

func round7RequireFile(t *testing.T, path string, exists bool) {
	t.Helper()
	_, err := os.Stat(path)
	if exists && err != nil || !exists && !os.IsNotExist(err) {
		t.Fatalf("expected path %q exists=%t, stat returned %v", path, exists, err)
	}
}

func TestRound7FileTreeOpeningAndFocus(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"One.md": "# One\n", "Two.md": "# Two\n", "Three.md": "# Three\n", "Four.md": "# Four\n",
	}, nil)
	var focus []bool
	app.showMainHook = func(makeKey bool) { focus = append(focus, makeKey) }
	tester := ui.NewTester(app.fileTreeView, 300, 450)
	primary := fileTreePrimaryModifier()
	round7Click(t, tester, "One")
	if got := activeSession(t, app).diskPath; got != filepath.Join(root, "One.md") {
		t.Fatalf("single click opened %q", got)
	}
	round7Click(t, tester, "One")
	if err := tester.RightClick("Two"); err != nil {
		t.Fatal(err)
	}
	if row, ok := app.selectedFileTreeRow(); !ok || row.RelPath != "Two.md" || activeSession(t, app).diskPath != filepath.Join(root, "One.md") {
		t.Fatal("secondary click did not select the row independently of opening it")
	}
	tester.CloseMenu()
	app.selectFileTreePath(filepath.Join(root, "One.md"))
	round7Key(tester, 0, ui.KeyEnter)
	round7Key(tester, 0, ui.KeySpace)

	if err := tester.ClickWith(primary, "Two"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if got := len(app.Workspace.Tree().Leaves()[0].Tabs); got != 2 {
		t.Fatalf("Command-click opened a pane with %d tabs", got)
	}
	if err := tester.ClickWith(primary|ui.Alt, "Three"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if got := len(app.Workspace.Tree().Leaves()); got != 2 {
		t.Fatalf("Command-Option-click left %d panes", got)
	}
	if !app.selectFileTreePath(filepath.Join(root, "Four.md")) {
		t.Fatal("could not select the fourth note")
	}
	round7Key(tester, primary, ui.KeyEnter)
	if got := activeSession(t, app).diskPath; got != filepath.Join(root, "Four.md") {
		t.Fatalf("Command-Enter opened %q", got)
	}
	round7Key(tester, primary|ui.Alt, ui.KeyEnter)
	if want := []bool{false, true, true, false, false, false, false, false}; !slices.Equal(focus, want) {
		t.Fatalf("makeKey values %v, want %v", focus, want)
	}
}

func TestRound7FileTreeInlineEditingAndCaseRename(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Folder/Existing.md": "# Existing title\n"}, nil)
	tester := ui.NewTester(app.fileTreeView, 300, 420)
	primary := fileTreePrimaryModifier()
	if !app.selectFileTreePath(filepath.Join(root, "Folder")) {
		t.Fatal("missing folder")
	}
	app.fileTree.filterInput = "existing"
	app.fileTree.filterApplied = "existing"
	tester.Frame()
	round7Key(tester, primary, ui.KeyN)
	if edit := app.fileTree.edit; edit == nil || edit.kind != fileTreeRowNote || edit.parent != "Folder" || app.fileTree.filterInput != "" {
		t.Fatalf("New Note did not create an inline row in the selected folder: %+v", edit)
	}
	rows, layout := app.fileTreeListRows(1)
	if i := layout.inline; i < 1 || rows[i].Kind != fileTreeRowCreate || rows[i-1].RelPath != "Folder" {
		t.Fatalf("new row was not the first child: %d %+v", layout.inline, rows)
	}
	for _, bad := range []struct{ text, message string }{
		{"Existing", locales.FileTreeErrExists()},
		{"Bad/Name", locales.FileTreeErrInvalidChars()},
		{".Hidden", locales.FileTreeErrHidden()},
		{strings.Repeat("x", 253), locales.FileTreeErrTooLong()},
	} {
		round7Key(tester, primary, ui.KeyA)
		tester.Type(bad.text)
		tester.Frame()
		if !tester.HasText(bad.message) {
			t.Fatalf("validation for %q did not show %q. UI shows %v", bad.text, bad.message, tester.Texts())
		}
		round7Key(tester, 0, ui.KeyEnter)
		if app.fileTree.edit == nil {
			t.Fatalf("invalid name %q ended the edit", bad.text)
		}
	}
	round7Key(tester, primary, ui.KeyA)
	tester.Type("New note")
	round7Key(tester, 0, ui.KeyEnter)
	note := filepath.Join(root, "Folder", "New note.md")
	round7RequireFile(t, note, true)

	round7Key(tester, primary|ui.Shift, ui.KeyN)
	tester.Type("Nested")
	round7Click(t, tester, locales.FileTreeFilterPlaceholder()) // blur commits the valid folder name
	child := filepath.Join(root, "Folder", "Nested")
	round7RequireFile(t, child, true)

	round7Key(tester, 0, ui.KeyEscape) // leave the empty filter
	if !app.selectFileTreePath(note) {
		t.Fatal("new note was not indexed")
	}
	app.fileTree.filterInput, app.fileTree.filterApplied = "New note", "New note"
	app.fileTree.selectedIdx = 0
	tester.Frame()
	round7Key(tester, 0, ui.KeyF2)
	if edit := app.fileTree.edit; edit == nil || edit.text != "New note" || app.fileTree.filterApplied != "New note" {
		t.Fatalf("rename did not prefill the filesystem stem: %+v", edit)
	}
	opened := activeSession(t, app)
	opened.diskConflict = true
	tester.Type("new note") // replaces the selected stem
	round7Key(tester, 0, ui.KeyEnter)
	if app.fileTree.edit == nil || !tester.HasText(locales.FileTreeErrConflict()) {
		t.Fatal("rename did not leave the conflicting note open with an error")
	}
	opened.diskConflict = false
	opened.sourceRaw, opened.sourceDirty = "# Saved before rename\n", true
	round7Key(tester, 0, ui.KeyEnter)
	renamed := filepath.Join(root, "Folder", "new note.md")
	entries, err := os.ReadDir(filepath.Dir(renamed))
	if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "new note.md" }) {
		t.Fatalf("case-only note rename did not change the directory entry: %v, %v", entries, err)
	}
	if activeSession(t, app).diskPath != renamed {
		t.Fatal("case-only note rename did not rebind its open session")
	}
	if raw, err := os.ReadFile(renamed); err != nil || string(raw) != "# Saved before rename\n" {
		t.Fatalf("rename did not flush dirty edits: %q, %v", raw, err)
	}

	if !app.selectFileTreePath(child) {
		t.Fatal("new folder was not indexed")
	}
	round7Key(tester, primary, ui.KeyR)
	tester.Type("nested")
	round7Key(tester, 0, ui.KeyEnter)
	entries, err = os.ReadDir(filepath.Dir(child))
	if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "nested" }) {
		t.Fatalf("case-only folder rename did not change the directory entry: %v, %v", entries, err)
	}
	round7Key(tester, primary, ui.KeyZ)
	round7Key(tester, primary, ui.KeyZ)
	entries, err = os.ReadDir(filepath.Dir(child))
	if err != nil || !slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "Nested" }) ||
		!slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() == "New note.md" }) {
		t.Fatalf("rename undo did not restore both names: %v, %v", entries, err)
	}

	round7Key(tester, 0, ui.KeyF2)
	tester.Type("Canceled")
	round7Key(tester, 0, ui.KeyEscape)
	round7RequireFile(t, filepath.Join(root, "Folder", "Canceled.md"), false)
	if app.fileTree.edit != nil {
		t.Fatal("Escape left inline rename open")
	}
}

func round7Menu(t *testing.T, tester *ui.Tester, row string, path ...string) {
	t.Helper()
	if err := tester.RightClick(row); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem(path...); err != nil {
		t.Fatalf("%v in %v: %v", path, tester.Menu(), err)
	}
	tester.Frame()
}

func TestRound7FileTreeMenusAndToolbar(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Outer/Inner/Guide.md": "---\ntitle: Display title\n---\n# Body\n",
		"Landing.md":           "# Landing\n",
	}, nil)
	path := filepath.Join(root, "Outer", "Inner", "Guide.md")
	if _, err := app.OpenDiskFile(path, false); err != nil {
		t.Fatal(err)
	}
	var copied string
	app.clipboardWriteHook = func(s string) { copied = s }
	tester := ui.NewTester(app.fileTreeView, 300, 540)
	round7Click(t, tester, locales.FileTreeCollapseAll())
	if len(app.fileTree.expanded) != 0 || tester.HasText("Guide") {
		t.Fatal("Collapse All left the active note's ancestors expanded")
	}
	other, err := app.MountVault(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app.setFileTreeVault(other.Root)
	tester.Frame()
	round7Click(t, tester, locales.FileTreeLocateActive())
	if row, ok := app.selectedFileTreeRow(); !ok || row.AbsPath != path || app.fileTree.vaultRoot != root || !tester.HasText("Guide") {
		t.Fatalf("Locate Active did not select the note: %+v", row)
	}
	round7Menu(t, tester, "Guide", locales.FileTreeCopyWikilink())
	if copied != "[[Guide]]" || !tester.HasText(locales.FileTreeCopiedWikilink()) {
		t.Fatalf("Copy Wikilink produced %q or omitted the toast", copied)
	}
	round7Menu(t, tester, "Guide", locales.FileTreePin())
	if !app.vault.mgr.IsNotePinned(path) {
		t.Fatal("note pin was not saved")
	}
	round7Menu(t, tester, "Guide", locales.FileTreeUnpin())
	if app.vault.mgr.IsNotePinned(path) {
		t.Fatal("Unpin left the note pinned")
	}
	round7Menu(t, tester, "Inner", locales.FileTreePin())
	if !app.vault.mgr.IsFolderPinned(filepath.Dir(path)) || activeSession(t, app).diskPath != path {
		t.Fatal("folder pin did not persist or right-click changed the active note")
	}
	round7Menu(t, tester, "Inner", locales.FileTreeSearchInFolder())
	if app.Shell.OnDesk() || app.Shell.FieldQuery() != "$in:"+app.vaultNameForRoot(root)+"/Outer/Inner" {
		t.Fatalf("unexpected folder search %q", app.Shell.FieldQuery())
	}
	if !app.selectFileTreePath(path) {
		t.Fatal("could not select note for duplicate")
	}
	round7Key(tester, fileTreePrimaryModifier(), ui.KeyD)
	row, ok := app.selectedFileTreeRow()
	if !ok || row.AbsPath == path || !strings.Contains(row.RelPath, "Copy") {
		t.Fatalf("Duplicate did not select the copy: %+v", row)
	}
	round7RequireFile(t, row.AbsPath, true)
	round7Menu(t, tester, "Inner", locales.FileTreeCollapseChildren())
	round7Menu(t, tester, "Guide", locales.FileTreeMoveTo(), locales.FileTreeVaultRoot())
	moved := filepath.Join(root, "Guide.md")
	round7RequireFile(t, moved, true)
	round7RequireFile(t, path, false)

	tester.RightClickAt(20, 480)
	if got := tester.Menu(); !slices.Contains(got, locales.FileTreeSwitchVault()) {
		t.Fatalf("empty area did not open the vault context menu: %v", got)
	}
}

func round7Drag(from, to ui.Rect, tester *ui.Tester) {
	tester.Press(from.X+from.W/2, from.Y+from.H/2)
	tester.Move(to.X+to.W/2, to.Y+to.H/2)
	tester.Release(to.X+to.W/2, to.Y+to.H/2)
	tester.Frame()
}

func TestRound7FileTreeDragSpringAndMoves(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"A/Child/Note.md": "# Source\n",
		"B/Deep/Note.md":  "# Destination occupant\n",
		"C/Marker.md":     "# Marker\n",
	}, nil)
	source := filepath.Join(root, "A", "Child", "Note.md")
	if _, err := app.OpenDiskFile(source, false); err != nil {
		t.Fatal(err)
	}
	session := activeSession(t, app)
	tester := ui.NewTester(app.fileTreeView, 300, 520)
	src := round7Row(t, tester, "Note")
	b := round7Row(t, tester, "B")
	tester.Press(src.X+src.W/2, src.Y+src.H/2)
	tester.Move(b.X+b.W/2, b.Y+b.H/2)
	tester.Advance(499 * time.Millisecond)
	if app.fileTree.expanded["B"] {
		t.Fatal("folder spring opened before 500ms")
	}
	tester.Advance(time.Millisecond)
	if !app.fileTree.expanded["B"] || !tester.HasText("Deep") {
		t.Fatal("holding the drag over a collapsed folder did not expand it")
	}
	c := round7Row(t, tester, "C")
	tester.Move(c.X+c.W/2, c.Y+c.H/2)
	tester.Release(c.X+c.W/2, c.Y+c.H/2)
	tester.Frame()
	round7RequireFile(t, filepath.Join(root, "C", "Note.md"), true)
	if app.fileTree.expanded["B"] || session.diskPath != filepath.Join(root, "C", "Note.md") {
		t.Fatalf("move left a spring-open folder or a stale session: %v, %s", app.fileTree.expanded, session.diskPath)
	}
	round7Click(t, tester, locales.Undo())
	round7RequireFile(t, source, true)

	a := round7Row(t, tester, "A")
	child := round7Row(t, tester, "Child")
	round7Drag(a, child, tester)
	if len(app.fileTree.undoStack) != 0 {
		t.Fatal("a folder drop into its descendant was accepted")
	}
	round7RequireFile(t, source, true)

	// Spring-open a folder and drop into its descendant, which already has a
	// same-named note. Undo must restore the original filename in one operation.
	b = round7Row(t, tester, "B")
	src = round7Row(t, tester, "Note")
	tester.Press(src.X+src.W/2, src.Y+src.H/2)
	tester.Move(b.X+b.W/2, b.Y+b.H/2)
	tester.Advance(fileTreeSpringDelay)
	deep := round7Row(t, tester, "Deep")
	tester.Move(deep.X+deep.W/2, deep.Y+deep.H/2)
	tester.Release(deep.X+deep.W/2, deep.Y+deep.H/2)
	tester.Frame()
	if session.diskPath == filepath.Join(root, "B", "Deep", "Note.md") || filepath.Dir(session.diskPath) != filepath.Join(root, "B", "Deep") ||
		!app.fileTree.expanded["B"] {
		t.Fatalf("drop did not preserve the collided note or the destination's ancestor: %q, %v", session.diskPath, app.fileTree.expanded)
	}
	moved := session.diskPath
	round7Key(tester, fileTreePrimaryModifier(), ui.KeyZ)
	round7RequireFile(t, moved, false)
	round7RequireFile(t, source, true)

	a = round7Row(t, tester, "A")
	c = round7Row(t, tester, "C")
	round7Drag(a, c, tester)
	folderNote := filepath.Join(root, "C", "A", "Child", "Note.md")
	round7RequireFile(t, folderNote, true)
	if session.diskPath != folderNote || !tester.HasText(locales.FileTreeMovedTo("C")) {
		t.Fatalf("folder move did not rebind the session or show its toast: %q", session.diskPath)
	}
	round7Key(tester, fileTreePrimaryModifier(), ui.KeyZ)
	if session.diskPath != source {
		t.Fatalf("folder move undo left its session bound to %q", session.diskPath)
	}
}

func TestRound7FileTreeDragEdgeScrollAndDeskHandoff(t *testing.T) {
	files := map[string]string{"00-Desk.md": "# Desk note\n", "01-Dragged.md": "# Dragged note\n"}
	for i := range 45 {
		files[fmt.Sprintf("row-%02d.md", i)] = fmt.Sprintf("# row-%02d\n", i)
	}
	app, root := setupRound6TagVault(t, files, nil)
	if _, err := app.OpenDiskFile(filepath.Join(root, "00-Desk.md"), false); err != nil {
		t.Fatal(err)
	}
	desk := ui.NewTester(app.View, 1200, 800)
	desk.Frame()
	app.fileTree.winBoundsHook = func() (float32, float32, float32, float32, bool) { return 100, 100, 300, 360, true }
	app.fileTree.mainBoundsHook = func() (float32, float32, float32, float32, bool) { return 0, 0, 1200, 800, true }
	var ctx *ui.Context
	tree := ui.NewTester(func(c *ui.Context) {
		ctx = c
		app.fileTreeView(c)
	}, 300, 360)
	row := round7Row(t, tree, "01-Dragged")
	tree.Press(row.X+row.W/2, row.Y+row.H/2)
	tree.Move(row.X+row.W/2+3, row.Y+row.H/2)
	if app.fileTree.drag == nil || app.fileTree.drag.active {
		t.Fatal("drag started before the 4-point threshold")
	}
	viewport := app.fileTree.scroll.Bounds(ctx)
	tree.Move(160, viewport.Y+viewport.H-3)
	tree.Advance(750 * time.Millisecond)
	if app.fileTree.scroll.Y < 50 || app.fileTree.drag == nil || !app.fileTree.drag.active {
		t.Fatalf("edge scroll did not move the list while preserving capture: y=%f max=%f viewport=%+v drag=%+v", app.fileTree.scroll.Y, app.fileTree.scroll.MaxY, viewport, app.fileTree.drag)
	}
	tree.Move(1000, 300)
	if !app.Shell.DeskDragActive() {
		t.Fatal("note drag outside the tree was not handed off to the Desk")
	}
	tree.Move(145, 150)
	tree.Release(145, 150)
	tree.Frame()
	if app.Shell.DeskDragActive() || len(app.Workspace.Tree().Leaves()) != 1 {
		t.Fatal("re-entering the tree left a Desk drop active")
	}
	app.fileTree.scroll.Y = 0
	tree.Frame()
	row = round7Row(t, tree, "01-Dragged")
	tree.Press(row.X+row.W/2, row.Y+row.H/2)
	tree.Move(1000, 300)
	desk.Frame()
	tree.Release(1000, 300)
	tree.Frame()
	if app.Shell.DeskDragActive() || len(app.Workspace.Tree().Leaves()) != 2 {
		t.Fatal("releasing the note on the Desk did not commit a split")
	}
	round7RequireFile(t, filepath.Join(root, "01-Dragged.md"), true)
}

func TestRound7FileTreeTrashConfirmationAndUndo(t *testing.T) {
	files := make(map[string]string, fileTreeBulkTrashThreshold)
	for i := range fileTreeBulkTrashThreshold {
		files[fmt.Sprintf("Bulk/Nested/Note-%02d.md", i)] = fmt.Sprintf("# Note-%02d\n", i)
	}
	files["Single.md"] = "# Single\n"
	app, root := setupRound6TagVault(t, files, nil)
	single := filepath.Join(root, "Single.md")
	if _, err := app.OpenDiskFile(single, false); err != nil {
		t.Fatal(err)
	}
	note := activeSession(t, app)
	note.diskConflict = true
	tree := ui.NewTester(app.fileTreeView, 300, 480)
	primary := fileTreePrimaryModifier()
	if !app.selectFileTreePath(single) {
		t.Fatal("missing Single note")
	}
	round7Key(tree, primary, ui.KeyBackspace)
	if !tree.HasText(locales.FileTreeErrConflict()) || len(app.fileTree.undoStack) != 0 {
		t.Fatal("a conflicting note could be trashed")
	}
	round7RequireFile(t, single, true)

	note.diskConflict = false
	note.sourceRaw, note.sourceDirty = "# Local edits\n", true
	ds := app.vault.mgr.DraftStore()
	if err := ds.WriteDraft(single, []byte(note.sourceRaw), "", "test"); err != nil {
		t.Fatal(err)
	}
	round7Key(tree, primary, ui.KeyBackspace)
	round7RequireFile(t, single, false)
	if app.diskSessionForPath(single) != nil || ds.HasDraft(single) || !tree.HasText(locales.FileTreeTrashedNote("Single")) {
		t.Fatal("trash left the note session or draft active, or failed to show its toast")
	}
	round7Click(t, tree, locales.Undo())
	if raw, err := os.ReadFile(single); err != nil || string(raw) != "# Local edits\n" {
		t.Fatalf("undo did not recover the flushed edits: %q, %v", raw, err)
	}

	bulk := filepath.Join(root, "Bulk")
	subnote := filepath.Join(bulk, "Nested", "Note-00.md")
	if _, err := app.OpenDiskFile(subnote, false); err != nil {
		t.Fatal(err)
	}
	sub := activeSession(t, app)
	if !app.selectFileTreePath(bulk) {
		t.Fatal("missing bulk folder")
	}
	round7Key(tree, primary, ui.KeyBackspace)
	if !tree.HasText(locales.FileTreeTrashFolderConfirm(fileTreeBulkTrashThreshold)) {
		t.Fatal("50 notes did not trigger inline confirmation")
	}
	round7RequireFile(t, bulk, true)
	round7Key(tree, 0, ui.KeyEscape)
	if app.fileTree.confirmTrash != nil {
		t.Fatal("Escape did not cancel confirmation")
	}
	sub.diskConflict = true
	round7Key(tree, primary, ui.KeyBackspace)
	round7Key(tree, 0, ui.KeyEnter)
	if !tree.HasText(locales.FileTreeErrConflict()) || len(app.fileTree.undoStack) != 0 {
		t.Fatal("confirmation bypassed a nested note's disk conflict")
	}
	round7RequireFile(t, bulk, true)

	sub.diskConflict = false
	sub.sourceRaw, sub.sourceDirty = "# Edited bulk note\n", true
	round7Key(tree, primary, ui.KeyBackspace)
	round7Key(tree, 0, ui.KeyEnter)
	round7RequireFile(t, bulk, false)
	if !tree.HasText(locales.FileTreeTrashedFolder("Bulk")) || app.diskSessionForPath(subnote) != nil {
		t.Fatal("confirmed trash did not close the folder's affected session")
	}
	round7Key(tree, primary, ui.KeyZ)
	if raw, err := os.ReadFile(subnote); err != nil || string(raw) != "# Edited bulk note\n" {
		t.Fatalf("undo did not restore the trashed folder and its flushed edits: %q, %v", raw, err)
	}
	if len(app.fileTree.undoStack) != 0 || !tree.HasText(locales.FileTreeRestored("Bulk")) {
		t.Fatal("undo did not pop the folder operation and show its toast")
	}
}

func TestRound7FileTreeToastPausesUnderPointer(t *testing.T) {
	app, _ := setupRound6TagVault(t, nil, nil)
	tree := ui.NewTester(app.fileTreeView, 300, 400)
	for _, tc := range []struct {
		kind fileTreeToastKind
		time time.Duration
	}{
		{fileTreeToastUndo, 6 * time.Second},
		{fileTreeToastInfo, 6 * time.Second},
		{fileTreeToastError, 8 * time.Second},
	} {
		tree.Move(160, 20)
		app.postFileTreeToast(locales.FileTreeErrConflict(), tc.kind)
		tree.Frame()
		tree.Advance(2 * time.Second)
		toast := round7Row(t, tree, locales.FileTreeErrConflict())
		tree.Move(toast.X+toast.W/2, toast.Y+toast.H/2)
		tree.Advance(10 * time.Second)
		if app.fileTree.toast == nil || !app.fileTree.toast.hovered {
			t.Fatalf("hovered toast of kind %d expired or never registered hover", tc.kind)
		}
		tree.Move(160, 20)
		tree.Advance(tc.time - 2*time.Second - time.Millisecond)
		if app.fileTree.toast == nil {
			t.Fatalf("toast expired before its remaining time elapsed for kind %d", tc.kind)
		}
		tree.Advance(time.Millisecond)
		if app.fileTree.toast != nil {
			t.Fatalf("toast did not expire when its remaining time elapsed for kind %d", tc.kind)
		}
	}
}

func TestRound7FileTreeFilterArrowVisibility(t *testing.T) {
	files := map[string]string{}
	for i := range 35 {
		files[fmt.Sprintf("Item-%02d.md", i)] = fmt.Sprintf("# Item-%02d\n\n#topic-%02d\n", i, i)
	}
	app, _ := setupRound6TagVault(t, files, nil)
	var ctx *ui.Context
	tree := ui.NewTester(func(c *ui.Context) {
		ctx = c
		app.fileTreeView(c)
	}, 300, 360)
	ft := &app.fileTree
	primary := fileTreePrimaryModifier()
	for _, tc := range []struct {
		mode     fileTreeMode
		typed    string
		input    *string
		selected *int
		scroll   *ui.ScrollState
		label    func(int) string
	}{
		{fileTreeModeFiles, "Item", &ft.filterInput, &ft.selectedIdx, &ft.scroll, func(i int) string { return app.materializeFileTreeRows()[i].Name }},
		{fileTreeModeTags, "topic", &ft.tagFilterInput, &ft.tagSelectedIdx, &ft.tagScroll, func(i int) string { return "#" + app.materializeFileTreeTagRows()[i].Label }},
	} {
		app.setFileTreeMode(tc.mode)
		tree.Frame()
		tree.Type(tc.typed)
		tree.Advance(fileTreeFilterDebounce)
		if *tc.input != tc.typed || !ft.filterField.Focused(ctx) {
			t.Fatalf("typing in the list did not append text and focus the filter in mode %d: %q", tc.mode, *tc.input)
		}
		round7Key(tree, primary, ui.KeyF)
		for range 22 {
			round7Key(tree, 0, ui.KeyDown)
		}
		if *tc.selected != 22 || tc.scroll.Y <= 0 {
			t.Fatalf("Down did not scroll the focused filter's selection in mode %d: index=%d scroll=%f", tc.mode, *tc.selected, tc.scroll.Y)
		}
		for range 22 {
			round7Key(tree, 0, ui.KeyUp)
		}
		if *tc.selected != 0 || tc.scroll.Y > 6 {
			t.Fatalf("Up did not return to the top in mode %d: index=%d scroll=%f", tc.mode, *tc.selected, tc.scroll.Y)
		}
		label := tc.label(*tc.selected)
		row := round7Row(t, tree, label)
		view := tc.scroll.Bounds(ctx)
		if row.Y < view.Y-1 || row.Y+row.H > view.Y+view.H+1 {
			t.Fatalf("selected %q is clipped: row=%+v viewport=%+v", label, row, view)
		}
		round7Key(tree, 0, ui.KeyEscape)
		round7Key(tree, 0, ui.KeyEscape)
		round7Key(tree, 0, ui.KeyDown)
		if *tc.selected != 1 {
			t.Fatalf("list Down did not move selection in mode %d: %d", tc.mode, *tc.selected)
		}
	}
	if app.activeDiskNotePath() != "" {
		t.Fatal("arrow navigation opened a note")
	}
}

func TestRound7ScopedSwitcherLanesFilterBeforeLimiting(t *testing.T) {
	files := map[string]string{
		"Work/Inside.md":    "# Needle\n\nCrosslane text.\n",
		"Work/Second.md":    "# Second\n\nCrosslane text.\n",
		"Work/Sub/Third.md": "# Third\n\nCrosslane text.\n",
	}
	for i := range 50 {
		files[fmt.Sprintf("Outside/Needle-%02d.md", i)] = "# Needle\n\nCrosslane text.\n"
	}
	app, root := setupRound6TagVault(t, files, nil)
	scope := app.vaultFolderTarget(root, "", "Work")
	inside := filepath.Join(root, "Work", "Inside.md")
	hits := app.QuickMatch("needle", &scope, 1)
	if len(hits) != 1 || hits[0].Sheet.DiskPath != inside {
		t.Fatalf("fast lane missed its scoped hit: %+v", hits)
	}
	excluded := []shell.SheetItem{{ID: app.diskSheetID(inside), DiskPath: inside}}
	search, _ := app.PrepareQuickContent("crosslane", &scope, excluded, 2)
	if search == nil {
		t.Fatal("content lane unavailable")
	}
	content := search()
	if len(content) != 2 || content[0].DiskPath == inside || content[1].DiskPath == inside ||
		!fileTreePathWithin(content[0].DiskPath, filepath.Join(root, "Work")) ||
		!fileTreePathWithin(content[1].DiskPath, filepath.Join(root, "Work")) {
		t.Fatalf("content lane was capped before scope or deduplication: %+v", content)
	}
}

func TestRound7SwitcherOpensExactClosedPathAndRejectsMissingSession(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Plan.md": "# Plan\n"}, nil)
	path := filepath.Join(root, "Plan.md")
	app.Shell.OpenSwitcher()
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Type("/Plan")
	tester.Key(0, ui.KeyEnter)
	sess := app.diskSessionForPath(path)
	if sess == nil || app.Shell.SwitcherOpen() {
		t.Fatal("Enter did not open the exact closed note")
	}
	round7RequireFile(t, filepath.Join(root, "Plan 2.md"), false)
	if err := app.Workspace.ClosePage(sess.page); err != nil {
		t.Fatal(err)
	}
	app.selectMounted()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if app.OpenSheetMode(sheetName(sess.page), shell.OpenInPlace) {
		t.Fatal("a missing file opened through its numeric session ID")
	}
}

func TestRound7FieldFindAndEmptyDeskCreateRouting(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Shell.ShowField()
	win := ui.NewTester(app.View, 1200, 800)
	if err := app.routeCommand(keymap.FindInSheet); err != nil {
		t.Fatal(err)
	}
	win.Frame()
	if app.Shell.SwitcherOpen() || !win.Focused(locales.Search()) {
		t.Fatal("Field Find did not focus the search pill")
	}
	if !app.commandState(keymap.NewGroup, "").Enabled || app.commandState(keymap.NewPageInFolder, "").Enabled {
		t.Fatal("Field did not own its contextual create shortcut")
	}
	app.Workspace.SetTree(nil)
	app.selectMounted()
	app.Shell.ToggleField()
	win.Advance(time.Second)
	if len(app.Shell.Open) != 0 || !app.commandState(keymap.NewPageInFolder, "").Enabled || app.commandState(keymap.NewGroup, "").Enabled {
		t.Fatalf("empty Desk did not own its contextual create shortcut: onDesk=%v, open=%d, newPage=%v, newGroup=%v", app.Shell.OnDesk(), len(app.Shell.Open), app.commandState(keymap.NewPageInFolder, "").Enabled, app.commandState(keymap.NewGroup, "").Enabled)
	}
	primary := fileTreePrimaryModifier()
	win.Key(primary|ui.Shift, ui.KeyN)
	if !app.Shell.SwitcherOpen() {
		t.Fatal("the empty Desk create shortcut did not show the palette")
	}
}

func TestRound7FileTreeToolbarDropDoesNotMoveToRoot(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Box/Note.md": "# Note\n"}, nil)
	app.ensureFileTreeVault()
	app.setFileTreeFolderExpanded("Box", true)
	tester := ui.NewTester(app.fileTreeView, 300, 440)
	row := round7Row(t, tester, "Note")
	tester.Press(row.X+row.W/2, row.Y+row.H/2)
	tester.Move(150, 22)
	tester.Release(150, 22)
	round7RequireFile(t, filepath.Join(root, "Box", "Note.md"), true)
	round7RequireFile(t, filepath.Join(root, "Note.md"), false)
}

func TestRound7DeskRestoreKeepsPersistedRecency(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"Note.md": "# Note\n"}, nil)
	path := filepath.Join(root, "Note.md")
	if _, err := app.OpenDiskFile(path, false); err != nil {
		t.Fatal(err)
	}
	at, ok := app.vault.mgr.NoteOpenedAt(path)
	if !ok || at.IsZero() {
		t.Fatal("ordinary opens must update recency")
	}
	dataDir := app.vault.mgr.DataDir()
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = next.Close() })
	if err := next.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if got, ok := next.vault.mgr.NoteOpenedAt(path); !ok || !got.Equal(at) || next.diskSessionForPath(path) == nil {
		t.Fatalf("reopening the Desk did not preserve recency: got=%v want=%v", got, at)
	}
}
