// spec: EV-MYGO-352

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

func TestMissingWikiNoteCreatesCanonicalVaultPath(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	const source, target = "Reading/Links.md", "Future Folder/Future Note"
	const text = "[[" + target + "|新目录]] [[./Relative/Note|相对路径]] [[Nested/../Other|上级路径]] [[Nested/.Hidden/Note|隐藏目录]]"
	for name, contents := range map[string]string{source: text, "First/Future Note.md": "First", "Second/Future Note.md": "Second"} {
		if _, err := vault.CreateTextDocument(name, contents); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	origin := previewResourceOrigin{vault: vault, index: index, note: source}
	resources := origin.resources()
	resources.missingWikiNotes = &previewMissingWikiNoteFrame{}
	body, _ := renderPreviewResources(parser.New(webPreviewExtensions), text, "Links", resources, source, false)
	const link = `<a class="wikilink is-unresolved" href="cyberwriter-note://create?name=Future+Folder%2FFuture+Note">新目录</a>`
	if !strings.Contains(body, link) || strings.Count(body, "cyberwriter-note://create?") != 1 {
		t.Errorf("only the canonical Vault path should be offered for creation: %s", body)
	}
	const file = target + ".md"
	if _, err := vault.StatEntry(file); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("rendering should leave the target absent: %v", err)
	}
	existing, created, err := findOrCreateMissingWikiNote(vault, index, source, target)
	if err != nil || existing != "" || created.Path != file || created.Text != "" {
		t.Fatalf("create canonical path = %q, %q, %q, %v", existing, created.Path, created.Text, err)
	}
	if stored, err := vault.ReadDocument(file); err != nil || stored.Text != "" {
		t.Fatalf("created file should be empty: %q, %v", stored.Text, err)
	}
	const edited = "New note now has content."
	if _, err := vault.SaveDocument(created, edited); err != nil {
		t.Fatal(err)
	}
	existing, created, err = findOrCreateMissingWikiNote(vault, index, source, target)
	if err != nil || existing != file || created.Path != "" {
		t.Fatalf("repeat before index refresh = %q, %q, %v", existing, created.Path, err)
	}
	if stored, err := vault.ReadDocument(file); err != nil || stored.Text != edited {
		t.Fatalf("the existing note changed: %q, %v", stored.Text, err)
	}
	if stored, err := vault.ReadDocument(source); err != nil || stored.Text != text {
		t.Fatalf("the source note changed: %q, %v", stored.Text, err)
	}
	if _, err := vault.CreateTextDocument(target+".markdown", "A separate note in the same folder."); err != nil {
		t.Fatal(err)
	}
	if existing, created, err := findOrCreateMissingWikiNote(vault, index, source, target); err == nil || existing != "" || created.Path != "" {
		t.Fatalf("ambiguous path without an extension = %q, %q, %v", existing, created.Path, err)
	}
	if existing, created, err := findOrCreateMissingWikiNote(vault, index, source, file); err != nil || existing != file || created.Path != "" {
		t.Fatalf("exact path with an extension = %q, %q, %v", existing, created.Path, err)
	}
	resources.index, err = index.Refresh(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	resources.missingWikiNotes = &previewMissingWikiNoteFrame{}
	body, _ = renderPreviewResources(parser.New(webPreviewExtensions), text, "Links", resources, source, false)
	if strings.Contains(body, "cyberwriter-note://create?") {
		t.Fatalf("the updated index should prevent a create action for an ambiguous path: %s", body)
	}
}
