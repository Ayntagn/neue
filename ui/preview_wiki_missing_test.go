// spec: EV-MYGO-346

package ui

import (
	"errors"
	"io/fs"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewWikiMissingNoteUsesAliasAndCreateLink(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	const source = "[[Does Not Exist|缺少目标]]。 [[Common|同名]] [[./Folder/Missing|相对路径]] [[Unwritten#^block|块]] [[Absent.png|图片]]"
	for name, body := range map[string]string{"Host.md": source, "One/Common.md": "A", "Two/Common.md": "B"} {
		if _, err := vault.CreateTextDocument(name, body); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	origin := previewResourceOrigin{vault: vault, index: index, note: "Host.md"}
	render := func(origin previewResourceOrigin) string {
		resources := origin.resources()
		resources.missingWikiNotes = &previewMissingWikiNoteFrame{}
		body, _ := renderPreviewResources(parser.New(webPreviewExtensions), source, "Host", resources, origin.note, false)
		return body
	}
	body := render(origin)
	const missing = `<a class="wikilink is-unresolved" href="cyberwriter-note://create?name=Does+Not+Exist">缺少目标</a>`
	if !strings.Contains(body, missing) || strings.Count(body, `cyberwriter-note://create?`) != 1 {
		t.Errorf("Only a clear missing note should show a create link, got %s", body)
	}
	origin.index = nil
	if body := render(origin); strings.Contains(body, `is-unresolved`) || strings.Contains(body, `cyberwriter-note://create?`) {
		t.Errorf("The preview cannot detect missing notes without an index: %s", body)
	}
}

func TestMissingWikiNoteCreatesBlankRootNoteAndRechecksNames(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	const source, name, target = "Reading/Links.md", "Missing Peer", "Missing Peer.md"
	const body = "[[Missing Peer|显示别名]]"
	if _, err := vault.CreateTextDocument(source, body); err != nil {
		t.Fatal(err)
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	existing, doc, err := findOrCreateMissingWikiNote(vault, index, source, name)
	if err != nil || existing != "" || doc.Path != target || doc.Text != "" {
		t.Fatalf("create missing note = %q, %q, %q, %v", existing, doc.Path, doc.Text, err)
	}
	if saved, err := vault.ReadDocument(target); err != nil || saved.Text != "" {
		t.Fatalf("new Vault note should be empty: %q, %v", saved.Text, err)
	}
	const update = "The newly created note has content."
	if _, err := vault.SaveDocument(doc, update); err != nil {
		t.Fatal(err)
	}
	existing, doc, err = findOrCreateMissingWikiNote(vault, index, source, name)
	if err != nil || existing != target || doc.Path != "" {
		t.Fatalf("repeat from a stale index = %q, %q, %v", existing, doc.Path, err)
	}
	if saved, err := vault.ReadDocument(target); err != nil || saved.Text != update {
		t.Fatalf("existing note was overwritten: %q, %v", saved.Text, err)
	}
	if saved, err := vault.ReadDocument(source); err != nil || saved.Text != body {
		t.Fatalf("the source note changed: %q, %v", saved.Text, err)
	}
	for _, relative := range []string{"First/Collision.md", "Second/Collision.markdown"} {
		if _, err := vault.CreateTextDocument(relative, "An existing note."); err != nil {
			t.Fatal(err)
		}
	}
	if existing, doc, err := findOrCreateMissingWikiNote(vault, index, source, "Collision"); err == nil || existing != "" || doc.Path != "" {
		t.Fatalf("ambiguous name from a stale index = %q, %q, %v", existing, doc.Path, err)
	}
	if _, err := vault.StatEntry("Collision.md"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an ambiguous link created a root note: %v", err)
	}
}
