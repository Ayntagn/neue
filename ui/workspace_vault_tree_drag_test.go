// spec: FEAT-001 / EV-MYGO-179, EV-MYGO-288, EV-MYGO-421.
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestVaultTreeDragAcrossViewport(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, view := vaultTreeTester(vaultSiblingFixture(80), 480)
	app.root = t.TempDir()
	vault, err := workspace.Open(app.root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault = vault
	view.Frame()

	const source, target = "Note 0002", "Note 0050"
	from := vaultDragRowBounds(t, view, source)
	x, y := from.X+64, from.Y+from.H/2
	view.Press(x, y)
	view.Move(x, y+12)
	view.Scroll(x, 240, 0, 40*vaultFileRowHeight)
	if _, found := view.AccessByRole(mygoui.RoleButton, source); found {
		t.Fatal("drag source remained mounted outside the viewport")
	}
	to := vaultDragRowBounds(t, view, target)
	view.Move(x, to.Y+5)
	view.Release(x, to.Y+5)
	requireVaultDragOrder(t, view, "Note 0049", source, target)
}

func TestVaultTreeDragMovesFolderAfterSourceScrollsOut(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	root := t.TempDir()
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	for i := range 80 {
		if err := vault.CreateFolder(fmt.Sprintf("Folder %02d", i)); err != nil {
			t.Fatal(err)
		}
	}
	const source, target = "Folder 02, 1", "Folder 50, 0"
	const before, after = "Folder 02/Draft.md", "Folder 50/Folder 02/Draft.md"
	if _, err := vault.CreateDocument(before, "# Draft\n"); err != nil {
		t.Fatal(err)
	}
	entries, _, err := readWorkspaceEntries(vault, false)
	if err != nil {
		t.Fatal(err)
	}
	app, view := vaultTreeTester(entries, 480)
	app.vault, app.root = vault, root
	app.setVaultFolderOpen("Folder 02", true)
	view.Frame()
	from := vaultDragRowBounds(t, view, source)
	x, y := from.X+32, from.Y+from.H/2
	view.Press(x, y)
	view.Move(x, y+12)
	view.Scroll(x, 240, 0, 40*vaultFileRowHeight)
	if _, found := view.AccessByRole(mygoui.RoleButton, source); found {
		t.Fatal("drag source remained mounted outside the viewport")
	}
	to := vaultDragRowBounds(t, view, target)
	view.Move(x, to.Y+to.H/2)
	view.Release(x, to.Y+to.H/2)
	if moved, err := vault.ReadDocument(after); err != nil || moved.Text != "# Draft\n" {
		t.Fatalf("drop in the middle of the folder row: moved note = %q, %v", moved.Text, err)
	}
	if _, err := vault.StatEntry("Folder 02"); !os.IsNotExist(err) {
		t.Fatalf("old directory after drop: %v", err)
	}
	requireVaultDragOrder(t, view, "Folder 50, 1", source, "Draft")
}

func TestVaultTreeDragReordersSiblings(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, view, filename := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	root := filepath.Dir(filename)
	if err := os.MkdirAll(filepath.Join(root, "Content", "Sources"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Content/Alpha.md", "Content/Beta.md", "Content/Zulu.md", "Content/Sources/Nested.md", "Outside.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("# Note\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	mountVaultDragTree(t, app, view, vault, root, "Content", "Content/Sources")

	drag := func(source, target string, fraction float32, cancel bool) {
		t.Helper()
		dragVaultTreeRows(t, view, source, target, 32, fraction, cancel)
		if app.document.Path != "Root.md" {
			t.Fatalf("drag switched document to %q", app.document.Path)
		}
	}
	const folder = "Sources, 1"
	requireVaultDragOrder(t, view, folder, "Nested", "Alpha", "Beta", "Zulu")
	drag("Zulu", "Alpha", .25, false)
	requireVaultDragOrder(t, view, folder, "Nested", "Zulu", "Alpha", "Beta")
	drag(folder, "Beta", .75, false)
	requireVaultDragOrder(t, view, "Zulu", "Alpha", "Beta", folder, "Nested")
	drag("Beta", "Zulu", .25, true)
	drag("Alpha", "Outside", .25, false)
	requireVaultDragOrder(t, view, "Zulu", "Alpha", "Beta", folder, "Nested", "Outside")
	if _, err := os.Stat(filepath.Join(root, "Content", "Alpha.md")); err != nil {
		t.Fatalf("dropping onto a file in another folder moved the note: %v", err)
	}
}

func TestVaultTreeDragReordersNestedFolders(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, view, filename := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	root := filepath.Dir(filename)
	files := []string{
		"Other/Archive/Outside.md",
		"Projects/Outline/Draft.md",
		"Projects/References/Sources/Record.md",
	}
	for _, name := range files {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("# "+name+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	expanded := []string{"Other", "Other/Archive", "Projects", "Projects/Outline", "Projects/References", "Projects/References/Sources"}
	mountVaultDragTree(t, app, view, vault, root, expanded...)

	const outline, references, archive = "Outline, 1", "References, 1", "Archive, 1"
	// For the depth-one folder row, x=49 hits the icon and x=66 the name.
	const iconX, nameX = 49, 66
	initial := []string{archive, "Outside", outline, "Draft", references, "Sources, 1", "Record"}
	reordered := []string{archive, "Outside", references, "Sources, 1", "Record", outline, "Draft"}
	requireVaultDragOrder(t, view, initial...)
	dragVaultTreeRows(t, view, references, outline, nameX, .25, false)
	requireVaultDragOrder(t, view, reordered...)
	dragVaultTreeRows(t, view, references, archive, iconX, .75, false)
	requireVaultDragOrder(t, view, reordered...)

	prefs, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	reopened, freshView, _ := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	reopened.preferences = &prefs
	mountVaultDragTree(t, reopened, freshView, vault, root, expanded...)
	requireVaultDragOrder(t, freshView, reordered...)
	dragVaultTreeRows(t, freshView, references, outline, iconX, .75, false)
	requireVaultDragOrder(t, freshView, initial...)
	if app.document.Path != "Root.md" || reopened.document.Path != "Root.md" {
		t.Fatalf("folder drag changed open document to %q or %q", app.document.Path, reopened.document.Path)
	}
	for _, name := range files {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil || string(got) != "# "+name+"\n" {
			t.Fatalf("folder drag changed %q: %q, %v", name, got, err)
		}
	}
}

func TestVaultTreeDragMovesFilesIntoFoldersAndRoot(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, view, filename := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	root := filepath.Dir(filename)
	for _, folder := range []string{"Archive", "Content/Empty"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(folder)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const source, archived, moved = "Content/Draft.md", "Archive/Draft.md", "Content/Empty/Draft.md"
	const draft, archive = "# Working Draft\n", "# Archived Draft\n"
	for path, content := range map[string]string{source: draft, archived: archive} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	mountVaultDragTree(t, app, view, vault, root, "Content")
	checkFile := func(path, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if want == "" && os.IsNotExist(err) {
			return
		}
		if err != nil || want == "" || string(got) != want {
			t.Fatalf("%s = %q, %v; wanted %q (empty means absent)", path, got, err, want)
		}
	}
	dragVaultTreeRows(t, view, "Draft", "Archive, 1", 32, .5, false)
	if app.problem == "" {
		t.Fatal("drop on the folder containing a same-named file did not report a conflict")
	}
	checkFile(source, draft)
	checkFile(archived, archive)
	dragVaultTreeRows(t, view, "Draft", "Empty, 0", 32, .1, false)
	requireVaultDragOrder(t, view, "Draft", "Empty, 0")
	checkFile(source, draft)
	dragVaultTreeRows(t, view, "Draft", "Empty, 0", 32, .5, false)
	checkFile(moved, draft)
	checkFile(source, "")
	requireVaultDragOrder(t, view, "Empty, 1", "Draft")

	from := vaultDragRowBounds(t, view, "Draft")
	heading, found := view.AccessByRole(mygoui.RoleHeading, filepath.Base(root))
	if !found {
		t.Fatal("missing Vault heading")
	}
	x, y := heading.Bounds.X+heading.Bounds.W/2, heading.Bounds.Y+heading.Bounds.H/2
	view.Press(from.X+32, from.Y+from.H/2)
	view.Move(x, y)
	view.Release(x, y)
	checkFile("Draft.md", draft)
	checkFile(moved, "")
	if app.document.Path != "Root.md" {
		t.Fatalf("file drag changed open document to %q", app.document.Path)
	}
}

func TestVaultTreeDragMovesFolderWithOpenDraft(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, view, filename := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	root := filepath.Dir(filename)
	for _, name := range []string{"Collision/Folder", "Destination", "Folder/Child"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const before, after = "Folder/Child/Draft.md", "Destination/Folder/Child/Draft.md"
	const saved, edited = "# Saved\n", "# Edited\n"
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	doc, err := vault.CreateDocument(before, saved)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := vault.CreateDocument("Folder/Child/Zulu.md", "# Zulu\n"); err != nil {
		t.Fatal(err)
	}
	history, err := workspaceVersionHistory()
	if err != nil {
		t.Fatal(err)
	}
	if err := history.Record(filepath.Join(root, filepath.FromSlash(before)), "# Previous version\n"); err != nil {
		t.Fatal(err)
	}
	other := &workspaceWindow{vault: vault, root: root, preferences: app.preferences, workspaceTab: &workspaceTab{mode: splitMode}}
	other.tabs = []*workspaceTab{other.workspaceTab}
	other.setTabDocument(other.workspaceTab, doc)
	other.recordRecent(before)
	buffer := other.draft
	buffer.Set(edited)
	application := &workspaceApplication{windows: []*workspaceWindow{app, other}}
	app.application, other.application = application, application
	app.preferences.VaultFileOrders = map[string]vaultFileOrder{root: {
		Enabled: true, Folders: map[string][]string{"Folder/Child": {"Zulu.md", "Draft.md"}},
	}}
	mountVaultDragTree(t, app, view, vault, root, "Folder", "Folder/Child")
	const folder, child = "Folder, 2", "Child, 2"
	dragVaultTreeRows(t, view, folder, child, 32, .5, false)
	if _, err := vault.ReadDocument(before); err != nil {
		t.Fatalf("drop onto a descendant moved the source: %v", err)
	}
	dragVaultTreeRows(t, view, folder, "Destination, 0", 32, .5, false)
	if moved, err := vault.ReadDocument(after); err != nil || moved.Text != saved {
		t.Fatalf("drop in the middle of a folder row: moved note = %q, %v", moved.Text, err)
	}
	if _, err := vault.StatEntry("Folder"); !os.IsNotExist(err) {
		t.Fatalf("old directory after drop: %v", err)
	}
	if other.document.Path != after || other.draft != buffer || other.draft.String() != edited || !other.dirty() {
		t.Fatalf("open draft after moving its parent: path %q, text %q, dirty %t", other.document.Path, other.draft.String(), other.dirty())
	}
	if snapshot := other.windowSnapshot(); snapshot.Active != after || len(snapshot.Recent) != 1 || snapshot.Recent[0] != after {
		t.Fatalf("paths after moving the parent: %+v", snapshot)
	}
	if versions, err := history.List(filepath.Join(root, filepath.FromSlash(after))); err != nil || len(versions) != 1 {
		t.Fatalf("version history after moving its parent: %v, %v", versions, err)
	}
	requireVaultDragOrder(t, view, "Destination, 2", folder, child, "Zulu", "Draft")
	dragVaultTreeRows(t, view, folder, "Collision, 0", 32, .5, false)
	if app.problem == "" {
		t.Fatal("same-name destination directory did not report a conflict")
	}
	if _, err := vault.ReadDocument(after); err != nil {
		t.Fatalf("conflicting drop modified the source: %v", err)
	}
	if entries, err := vault.TerminalEntries("Collision/Folder", 0); err != nil || len(entries) != 0 {
		t.Fatalf("conflicting drop modified the destination: %v, %v", entries, err)
	}
	if !other.saveTab(other.workspaceTab, nil) {
		t.Fatal(other.problem)
	}
	from := vaultDragRowBounds(t, view, folder)
	heading, found := view.AccessByRole(mygoui.RoleHeading, filepath.Base(root))
	if !found {
		t.Fatal("missing Vault heading")
	}
	x, y := heading.Bounds.X+heading.Bounds.W/2, heading.Bounds.Y+heading.Bounds.H/2
	view.Press(from.X+32, from.Y+from.H/2)
	view.Move(x, y)
	view.Release(x, y)
	if moved, err := vault.ReadDocument(before); err != nil || moved.Text != edited || other.document.Path != before {
		t.Fatalf("after drop at Vault root: saved=%q, open path=%q, err=%v", moved.Text, other.document.Path, err)
	}
	if _, err := vault.StatEntry("Destination/Folder"); !os.IsNotExist(err) {
		t.Fatalf("moved folder is still present at its previous path: %v", err)
	}
}

func mountVaultDragTree(t *testing.T, app *workspaceWindow, view *mygoui.Tester, vault *workspace.Vault, root string, expanded ...string) {
	t.Helper()
	entries, count, err := readWorkspaceEntries(vault, false)
	if err != nil {
		t.Fatal(err)
	}
	app.vault, app.root, app.vaultVisible = vault, root, true
	app.vaultFileCount = count
	for _, folder := range expanded {
		app.setVaultFolderOpen(folder, true)
	}
	app.updateEntries(entries)
	view.Frame()
}

func vaultDragRowBounds(t *testing.T, view *mygoui.Tester, label string) mygoui.Rect {
	t.Helper()
	row, found := view.AccessByRole(mygoui.RoleButton, label)
	if !found {
		t.Fatalf("missing Files row %q", label)
	}
	return row.Bounds
}

func requireVaultDragOrder(t *testing.T, view *mygoui.Tester, labels ...string) {
	t.Helper()
	last := float32(-1)
	for _, label := range labels {
		y := vaultDragRowBounds(t, view, label).Y
		if y <= last {
			t.Fatalf("want Files order %q, got %q at y=%g after y=%g", labels, label, y, last)
		}
		last = y
	}
}

func dragVaultTreeRows(t *testing.T, view *mygoui.Tester, source, target string, xOffset, targetYFraction float32, cancel bool) {
	t.Helper()
	from, to := vaultDragRowBounds(t, view, source), vaultDragRowBounds(t, view, target)
	x, y := to.X+xOffset, to.Y+to.H*targetYFraction
	view.Press(from.X+xOffset, from.Y+from.H/2)
	view.Move(x, y)
	if cancel {
		view.Key(0, mygoui.KeyEscape)
	}
	view.Release(x, y)
}
