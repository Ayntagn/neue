// spec: FEAT-001 / EV-UI-009 / EV-UI-194 / EV-UI-197
package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestVaultTreeVirtualizesRowsAndRevealsKeyboardFocus(t *testing.T) {
	const count, viewport = 4501, 480
	files := vaultSiblingFixture(count)
	files[count-1] = workspace.Entry{Name: "Zulu.md", Path: "Zulu.md"}
	_, view := vaultTreeTester(files, viewport)
	assertFocused := func(index int) {
		t.Helper()
		label := fmt.Sprintf("Note %04d", index)
		if index == count-1 {
			label = "Zulu"
		}
		row, found := view.AccessByRole(mygoui.RoleButton, label)
		if !found || !row.Focused || row.Offscreen || row.Bounds.H != 24 || row.PosInSet != index+1 || row.SetSize != count {
			t.Fatalf("focus did not reveal row %d: %+v, found = %v", index, row, found)
		}
	}
	assertAbsent := func(label string) {
		t.Helper()
		if _, found := view.AccessByRole(mygoui.RoleButton, label); found {
			t.Fatalf("%q appears in the accessibility tree outside the virtual window", label)
		}
		if _, found := view.Find(label); found {
			t.Fatalf("%q has a control outside the virtual window", label)
		}
	}
	assertAbsent("Zulu")
	if err := view.Click("Note 0019"); err != nil {
		t.Fatal(err)
	}
	view.Key(0, mygoui.KeyDown)
	assertFocused(20)
	view.Key(0, mygoui.KeyEnd)
	assertFocused(4500)
	assertAbsent("Note 0000")
	if row := vaultDragRowBounds(t, view, "Zulu"); row.Y+row.H != viewport {
		t.Fatalf("last row ends at %g, want exact viewport end %d", row.Y+row.H, viewport)
	}
	view.Key(0, mygoui.KeyHome)
	assertFocused(0)
	view.Scroll(180, 240, 0, 2000*24+13)
	assertAbsent("Note 0000")
	// Wheel scrolling unmounts the focused row. The next arrow starts from
	// its logical position and scrolls the destination into view.
	if row := vaultDragRowBounds(t, view, "Note 2001"); row.Y != 11 || row.H != 24 {
		t.Fatalf("row after a large scroll jump = %+v, want y = 11 and height = 24", row)
	}
	view.Key(0, mygoui.KeyDown)
	assertFocused(1)
	view.Key(0, mygoui.KeyZ)
	assertFocused(count - 1)
}

func TestVaultTreeViewportResizesWithRecents(t *testing.T) {
	app := &workspaceWindow{workspaceTab: &workspaceTab{}, preferences: &workspacePreferences{}, root: "/vault"}
	app.updateEntries(vaultSiblingFixture(60))
	app.recentPaths = []string{"Note 0000.md", "Note 0001.md"}
	view := mygoui.NewTester(func(c *mygoui.Context) {
		mygoui.Column(c).Fill().Children(func() {
			scroll := mygoui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Padding(4, 0, 0)
			scroll.Children(func() {
				mygoui.Column(c).FillWidth().Shrink(0).Children(func() {
					app.recentRows(c)
					app.drawVaultFileTree(c, scroll, 2*vaultRecentRowHeight)
				})
			})
		})
	}, 340, 100)
	if row := vaultDragRowBounds(t, view, "Note 0000"); row.Y != 82 {
		t.Fatalf("first Vault row starts at %g, want it after the Recents rows and padding at 82", row.Y)
	}
	if _, found := view.AccessByRole(mygoui.RoleButton, "Note 0001"); found {
		t.Fatal("clipped row has an accessibility node")
	}
	view.SetSize(340, 480)
	if row := vaultDragRowBounds(t, view, "Note 0015"); row.Y != 442 {
		t.Fatalf("expected the enlarged viewport to display row 15 at y = 442, got %+v", row)
	}
	view.Scroll(180, 240, 0, 82+20*24+13)
	if row := vaultDragRowBounds(t, view, "Note 0021"); row.Y != 11 || row.H != 24 {
		t.Fatalf("row after scrolling past Recents = %+v, want y = 11 and height = 24", row)
	}
}

func TestVaultTreeFolderAndFileRows(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, tester, original := snippetsWorkspace(t, "Root.md", "# Root\n", splitMode)
	root := filepath.Dir(original)
	if err := os.MkdirAll(filepath.Join(root, "Content", "Nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, relative := range []string{
		"Content/Alpha Body.md",
		"Content/CwNeedle File And Body.md",
		"Content/cwneedle File Only.md",
		"Content/Nested/Beta.md",
		"Content/Zulu Body.md",
	} {
		if err := os.WriteFile(filepath.Join(root, relative), []byte("# Note\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	entries, count, err := readWorkspaceEntries(vault, false)
	if err != nil {
		t.Fatal(err)
	}
	app.vault, app.root, app.vaultVisible = vault, root, true
	app.vaultFileCount = count
	app.updateEntries(entries)
	tester.Frame()

	const content = "Content, 5"
	folder, found := tester.AccessByRole(mygoui.RoleButton, content)
	if !found || folder.Expanded || folder.Bounds.W != explorerPanelWidth-8 || folder.Bounds.H != 24 {
		t.Fatalf("collapsed folder row = %+v, found = %v", folder, found)
	}
	if err := tester.Click(content); err != nil {
		t.Fatal(err)
	}
	folder, found = tester.AccessByRole(mygoui.RoleButton, content)
	if !found || !folder.Expanded {
		t.Fatalf("expanded folder row = %+v, found = %v", folder, found)
	}
	if _, found := tester.AccessByRole(mygoui.RoleButton, "Nested, 1"); !found {
		t.Fatal("nested folder is missing")
	}
	var order []string
	for _, label := range []string{"Nested, 1", "Alpha Body", "CwNeedle File And Body", "cwneedle File Only", "Zulu Body"} {
		row, found := tester.AccessByRole(mygoui.RoleButton, label)
		if !found || row.PosInSet != len(order)+2 {
			t.Fatalf("sidebar rows %v → %q at %d, found = %v", order, label, row.PosInSet, found)
		}
		order = append(order, label)
	}
	if err := tester.RightClick(content); err != nil {
		t.Fatal(err)
	}
	if menu := tester.Menu(); !slices.Contains(menu, "New Folder…") || !slices.Contains(menu, "New Document Here…") {
		t.Fatalf("folder menu = %v", menu)
	}
	tester.CloseMenu()
	tester.Key(0, mygoui.KeyLeft)
	if _, found := tester.AccessByRole(mygoui.RoleButton, "Alpha Body"); found {
		t.Fatal("Left left the folder expanded")
	}
	tester.Key(0, mygoui.KeyRight)
	leaf, found := tester.AccessByRole(mygoui.RoleButton, "Alpha Body")
	if !found || leaf.Bounds.W != explorerPanelWidth-8 || leaf.Bounds.H != 24 {
		t.Fatalf("reopened file row = %+v, found = %v", leaf, found)
	}
	if err := tester.RightClick("Alpha Body"); err != nil {
		t.Fatal(err)
	}
	if menu := tester.Menu(); !slices.Contains(menu, "Open in New Tab") {
		t.Fatalf("file menu = %v", menu)
	}
	tester.CloseMenu()
	if err := tester.Click("Alpha Body"); err != nil {
		t.Fatal(err)
	}
	if app.document.Path != "Content/Alpha Body.md" {
		t.Fatalf("opened %q", app.document.Path)
	}
	// MyGo exposes AccessSelected as Checked on an AX button.
	if leaf, found := tester.AccessByRole(mygoui.RoleButton, "Alpha Body"); !found || !leaf.Checked {
		t.Fatalf("active file row = %+v, found = %v", leaf, found)
	}
}
