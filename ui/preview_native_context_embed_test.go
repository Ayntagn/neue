// spec: EV-OBSIDIAN-011 / EV-MYGO-375. Native reading keeps context and selection around note embeds.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestNativeReadersTranscludeMixedNoteEmbeds(t *testing.T) {
	const paragraph = "LEFT *outside* ![[Target#^prose]] RIGHT **outside**."
	source := "# Host heading\n\n" + paragraph + "\n\n" +
		"- LIST_LEFT ![[Target#^list]] LIST_RIGHT\n\n" +
		"> QUOTE_LEFT ![[Target#^quote]] QUOTE_RIGHT\n\n" +
		"| Body | Other column |\n| --- | --- |\n" +
		"| CELL_LEFT ![[Target#^cell\\|Excerpt]] CELL_RIGHT | ADJACENT_CELL |\n\n" +
		"![[Nest]]\n\n" +
		"`![[Target#^cell]]` inside code\n\n" +
		strings.Repeat("![[Target#^repeat]]\n\n", 10) +
		"![[#Local excerpt]]\n\n## Local excerpt\n\nLOCAL_DRAFT.\n\n" +
		"![[#^picked]]\n\n## Beyond the excerpt\n\nPICKED_DRAFT. ^picked\n"
	const target = "PROSE_CHILD **formatted**. ^prose\n\n" +
		"LIST_CHILD. ^list\n\nQUOTE_CHILD. ^quote\n\nCELL_CHILD. ^cell\n\nREPEATED_CHILD. ^repeat\n"
	root := t.TempDir()
	for name, body := range map[string]string{
		"Host.md": strings.ReplaceAll(source, "_DRAFT", "_SAVED"), "Target.md": target,
		"Nest.md":   "NEST_FIRST\n\n![[Branch]]\n",
		"Branch.md": "NEST_SECOND\n\n![[Leaf]]\n",
		"Leaf.md":   "NEST_THIRD\n\n![[Nest|Cycle back]]\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"multi-file", "split fallback", "WYS read-only"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
			tab := &workspaceTab{mode: splitMode}
			app := &workspaceWindow{root: root, vault: vault, workspaceTab: tab,
				tabs: []*workspaceTab{tab}, preferences: &workspacePreferences{}}
			app.index.data = index
			app.multiFile.active = mode == "multi-file"
			app.setTabDocument(tab, workspace.Document{Path: "Host.md", Text: source})
			if mode == "WYS read-only" {
				app.wys.openSession(app)
			}
			width := 660
			if mode == "WYS read-only" {
				width = 410
			}
			reader := mygoui.NewTester(func(c *mygoui.Context) {
				switch mode {
				case "multi-file":
					app.drawMultiFileMarkdown(c, tab, nil)
				case "split fallback":
					app.previewPane.draw(c, app)
				case "WYS read-only":
					app.wys.readOnly(c, app, 16)
				}
			}, width, 1850)
			rendered := strings.Join(reader.Texts(), "\n")
			t.Logf("native reading order: %q", rendered)
			for _, triplet := range [][3]string{
				{"LEFT outside", "PROSE_CHILD formatted.", "RIGHT outside."},
				{"LIST_LEFT", "LIST_CHILD.", "LIST_RIGHT"},
				{"QUOTE_LEFT", "QUOTE_CHILD.", "QUOTE_RIGHT"},
				{"CELL_LEFT", "CELL_CHILD.", "CELL_RIGHT"},
				{"NEST_FIRST", "NEST_SECOND", "NEST_THIRD"},
			} {
				a := strings.Index(rendered, triplet[0])
				b := strings.Index(rendered, triplet[1])
				c := strings.Index(rendered, triplet[2])
				if a < 0 || a >= b || b >= c {
					t.Errorf("reading order should contain %q between %q and %q", triplet[1], triplet[0], triplet[2])
				}
			}
			if strings.Count(rendered, "NEST_FIRST") != 1 || strings.Count(rendered, "REPEATED_CHILD.") != 10 {
				t.Error("cycle suppression or repeated independent embeds failed")
			}
			if strings.Count(rendered, "LOCAL_DRAFT.") != 2 || strings.Count(rendered, "PICKED_DRAFT.") != 3 ||
				strings.Count(rendered, "Beyond the excerpt") != 1 || strings.Contains(rendered, "_SAVED") {
				t.Error("same-note heading and block excerpts should use the displayed draft")
			}
			if _, ok := reader.AccessByRole(mygoui.RoleLink, "Cycle back"); !ok {
				t.Error("an ancestor reference should remain navigable")
			}
			if _, ok := reader.AccessByRole(mygoui.RoleTable, ""); !ok || !reader.HasText("ADJACENT_CELL") {
				t.Error("the table and its neighboring cell should remain available")
			}
			if t.Failed() {
				return
			}
			cell, ok := reader.AccessByRole(mygoui.RoleCell, "")
			cellChild := nativeEmbedTextBounds(t, reader, "CELL_CHILD.")
			cellNeighbor := nativeEmbedTextBounds(t, reader, "ADJACENT_CELL")
			if !ok || cellChild.X < cell.Bounds.X || cellChild.X+cellChild.W > cell.Bounds.X+cell.Bounds.W+1 ||
				cellNeighbor.X < cell.Bounds.X+cell.Bounds.W {
				t.Errorf("embedded text does not fit its own cell: cell=%+v, child=%+v, neighbor=%+v", cell.Bounds, cellChild, cellNeighbor)
			}
			t.Logf("table cell=%+v embeds=%+v adjacent=%+v", cell.Bounds, cellChild, cellNeighbor)
			first := nativeEmbedTextBounds(t, reader, "LEFT outside")
			last := nativeEmbedTextBounds(t, reader, "RIGHT outside.")
			reader.Press(first.X+1, first.Y+first.H/2)
			reader.Move(last.X+last.W-1, last.Y+last.H/2)
			reader.Release(last.X+last.W-1, last.Y+last.H/2)
			reader.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyC)
			if got := reader.Clipboard(); got != paragraph {
				t.Errorf("selection across embedded content copied %q", got)
			}
			child := nativeEmbedTextBounds(t, reader, "PROSE_CHILD formatted.")
			reader.Press(child.X+1, child.Y+child.H/2)
			reader.Move(child.X+child.W-1, child.Y+child.H/2)
			reader.Release(child.X+child.W-1, child.Y+child.H/2)
			reader.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyC)
			if got := reader.Clipboard(); got != "PROSE_CHILD **formatted**." || tab.draft.String() != source {
				t.Errorf("selection inside embedded note copied %q or changed its host", got)
			}
		})
	}
}

func nativeEmbedTextBounds(t *testing.T, reader *mygoui.Tester, text string) mygoui.Rect {
	t.Helper()
	for _, label := range reader.Texts() {
		if strings.TrimSpace(label) == text {
			if bounds, ok := reader.Find(label); ok {
				return bounds
			}
		}
	}
	t.Fatalf("could not find selectable text %q", text)
	return mygoui.Rect{}
}
