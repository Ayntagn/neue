// spec: EV-MYGO-356

package ui

import (
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestMissingWikiNoteCreatesFileWithoutHeadingSuffix(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	const source = "Reading/Missing cases.md"
	const text = "[[Missing heading#Future topic|带标题]] [[Missing heading#Other topic|同一笔记]] " +
		"[[Future Folder/Future Note#Part#Nested|带目录]] [[./Relative note#Topic|同目录]] [[../Sibling/Future note#Topic|父目录]] " +
		"[[Known#Future topic|已有标题]] [[Known#^sample-block|已有块]]"
	for file, body := range map[string]string{source: text, "Known.md": "## Future topic\n\nA paragraph. ^sample-block\n"} {
		if _, err := vault.CreateTextDocument(file, body); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	render := func(index *vaultindex.Index) (string, map[string]string) {
		origin := previewResourceOrigin{vault: vault, index: index, note: source}
		resources := origin.resources()
		frame := previewMissingWikiNoteFrame{}
		resources.missingWikiNotes = &frame
		body, _ := renderPreviewResources(parser.New(webPreviewExtensions), text, "Links", resources, source, false)
		return body, frame.sources
	}
	body, allowed := render(index)
	for _, link := range []string{
		`href="cyberwriter-note://create?name=Missing+heading%23Future+topic">带标题</a>`,
		`href="cyberwriter-note://create?name=Missing+heading%23Other+topic">同一笔记</a>`,
		`href="cyberwriter-note://create?name=Future+Folder%2FFuture+Note%23Part%23Nested">带目录</a>`,
		`href="cyberwriter-note://open?anchor=future-topic&amp;path=Known.md">已有标题</a>`,
		`href="cyberwriter-note://open?anchor=%5Esample-block&amp;path=Known.md">已有块</a>`,
	} {
		if !strings.Contains(body, link) {
			t.Errorf("missing %s in %s", link, body)
		}
	}
	if len(allowed) != 3 || strings.Count(body, "cyberwriter-note://create?") != 3 {
		t.Errorf("expected only bare and canonical Vault targets to offer creation: %s", body)
	}

	for _, item := range []struct{ target, file, retry, edited string }{
		{"Missing heading#Future topic", "Missing heading.md", "Missing heading#Other topic", "## Future topic\n\n## Other topic\n"},
		{"Future Folder/Future Note#Part#Nested", "Future Folder/Future Note.md", "Future Folder/Future Note.md#Part#Nested", "# Part\n\n## Nested\n"},
	} {
		existing, created, err := findOrCreateMissingWikiNote(vault, index, source, item.target)
		if err != nil || existing != "" || created.Path != item.file || created.Text != "" {
			t.Fatalf("create %q = %q, %q, %q, %v", item.target, existing, created.Path, created.Text, err)
		}
		if stored, err := vault.ReadDocument(item.file); err != nil || stored.Text != "" {
			t.Fatalf("new file %q should be empty: %q, %v", item.file, stored.Text, err)
		}
		if _, err := vault.SaveDocument(created, item.edited); err != nil {
			t.Fatal(err)
		}
		existing, created, err = findOrCreateMissingWikiNote(vault, index, source, item.retry)
		if err != nil || existing != item.file || created.Path != "" {
			t.Fatalf("reopen %q before index refresh = %q, %q, %v", item.retry, existing, created.Path, err)
		}
		if stored, err := vault.ReadDocument(item.file); err != nil || stored.Text != item.edited {
			t.Fatalf("the existing note changed: %q, %v", stored.Text, err)
		}
	}
	latest, err := index.Refresh(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, allowed = render(latest)
	if len(allowed) != 0 || !strings.Contains(body, `anchor=other-topic&amp;path=Missing+heading.md">同一笔记</a>`) ||
		!strings.Contains(body, `anchor=wiki-heading%3Apart%23nested&amp;path=Future+Folder%2FFuture+Note.md">带目录</a>`) {
		t.Errorf("newly existing targets should navigate to the requested headings: %s", body)
	}
	if saved, err := vault.ReadDocument(source); err != nil || saved.Text != text {
		t.Fatalf("the source note changed: %q, %v", saved.Text, err)
	}
}
