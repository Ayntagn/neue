// spec: FEAT-NOTE-DROP / EV-MYGO-420.
package ui

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestSourceNoteDropCopiesExternalFileAndInsertsLink(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const original = "Intro.\n\nKeep this.\n"
	const name, duplicate = "说明 #1 (v2) [附].pdf", "说明 #1 (v2) [附]-1.pdf"
	app, view, note := snippetsWorkspace(t, "Drop.md", original, splitMode)
	root := filepath.Dir(note)
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault, app.root = vault, root
	attachments := filepath.Join(root, "attachments")
	if err := os.Mkdir(attachments, 0o700); err != nil {
		t.Fatal(err)
	}
	picked := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(picked, []byte("Incoming document"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(attachments, name), []byte("Existing document"), 0o600); err != nil {
		t.Fatal(err)
	}

	view.Frame()
	editor, ok := view.AccessByRole(mygoui.RoleTextField, "Source editor")
	payload, err := transfer.FileData(picked)
	if !ok || err != nil || !view.DropTransfer(editor.Bounds.X+editor.Bounds.W/2, editor.Bounds.Y+8, payload) {
		t.Fatal("the Source editor did not receive the file")
	}
	requireDroppedFileLink(t, app.draft.String(), name, "attachments/"+duplicate)
	for path, want := range map[string]string{
		picked:                                "Incoming document",
		filepath.Join(attachments, duplicate): "Incoming document",
		filepath.Join(attachments, name):      "Existing document",
		note:                                  original,
	} {
		read, err := os.ReadFile(path)
		if err != nil || string(read) != want {
			t.Fatalf("%q = %q, %v, want %q", path, read, err, want)
		}
	}
	view.Key(mygoui.Cmd, mygoui.KeyZ)
	if app.draft.String() != original || app.draft.CanUndo() {
		t.Fatalf("one undo should restore the original: %q", app.draft.String())
	}
}

func TestVisualNoteDropLinksFileFromVaultSidebar(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const name, original = "Handout #1.pdf", "Target paragraph.\n"
	app, view, note := snippetsWorkspace(t, "Root.md", original, wysiwygMode)
	root := filepath.Dir(note)
	for name, content := range map[string]string{"Notes/Index.md": original, "Refs/" + name: "Existing file"} {
		full := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	mountVaultDragTree(t, app, view, vault, root, "Notes", "Refs")
	app.openNote("Notes/Index.md", true)
	app.mode, app.workspaceTab.mode = wysiwygMode, wysiwygMode
	view.Frame()

	row := vaultDragRowBounds(t, view, name)
	editor, ok := view.AccessByRole(mygoui.RoleTextField, "WYSIWYG editor")
	if !ok {
		t.Fatal("the WYSIWYG editor was unavailable")
	}
	p := app.wys.session.Document.VisibleParagraphs()[0]
	x, y := editor.Bounds.X+12, editor.Bounds.Y+p.Top+p.Height/2
	view.Press(row.X+row.W/2, row.Y+row.H/2)
	view.Move(x, y)
	view.Release(x, y)
	requireDroppedFileLink(t, app.draft.String(), name, "../Refs/"+name)
	if _, err := os.Stat(filepath.Join(root, "Notes", "attachments")); !os.IsNotExist(err) {
		t.Fatalf("a Vault file should be linked in place: %v", err)
	}
	view.Key(mygoui.Cmd, mygoui.KeyZ)
	if app.draft.String() != original {
		t.Fatalf("one undo should restore the visual draft: %q", app.draft.String())
	}
}

func requireDroppedFileLink(t *testing.T, markdown, label, target string) {
	t.Helper()
	doc := parser.New(parser.GFM)
	doc.Set(markdown)
	inlines := doc.Inlines(1)
	for i, inline := range inlines {
		if inline.Kind != parser.Link {
			continue
		}
		address, err := url.Parse(inline.Dest)
		if err == nil && address.Path == target && address.Fragment == "" &&
			parser.PlainText(inlines[i+1:inline.Next]) == label {
			return
		}
	}
	t.Fatalf("missing link to %q at the drop position: %q", target, markdown)
}
