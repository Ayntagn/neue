// spec: EV-MYGO-373 / EV-OBSIDIAN-011
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
)

func TestWebNoteEmbedsAcrossContexts(t *testing.T) {
	source := "# Host\n\n![[Target]]\n\n" +
		"LEFT ![[Target#^sample]] RIGHT\n\n" +
		"- LIST ![[Target#^sample]]\n\n" +
		"> QUOTE ![[Target#^sample]]\n\n" +
		"| Context |\n| --- |\n| CELL ![[Target#^sample]] |\n\n" +
		"![[Nest]]\n\n![[Icon.svg]]\n\n" +
		strings.Repeat("![[Target#^sample]]\n\n", 10) + "## Wanted section\n\nHOST_HEADING"
	const target = "## Wanted section\n\n" +
		"[[#Wanted section|Child wiki]] and [Child ordinary](#Wanted%20section).\n\n" +
		"**EMBEDDED_BLOCK**. ^sample\n"
	root := t.TempDir()
	for path, body := range map[string]string{
		"Host.md": source, "Target.md": target,
		"Nest.md": "NEST_FIRST\n\n![[Branch]]\n", "Branch.md": "NEST_SECOND\n\n![[Leaf]]\n",
		"Leaf.md":     "NEST_THIRD\n\n![[Nest]]\n",
		"Icon.svg":    `<svg xmlns="http://www.w3.org/2000/svg" width="24" height="12"><rect width="24" height="12"/></svg>`,
		"Icon.svg.md": "WRONG_ATTACHMENT\n",
	} {
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	entries, err := vault.Entries()
	if err != nil {
		t.Fatal(err)
	}
	index, err := vaultindex.Build(vault, entries)
	if err != nil {
		t.Fatal(err)
	}
	origin := previewResourceOrigin{vault: vault, index: index, note: "Host.md"}
	body, _ := renderPreviewResources(parser.New(livePreviewExtensions), source, "Host", origin.resources(), origin.note, true)
	doc, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	contexts := make(map[string]string)
	for node := range doc.Descendants() {
		for _, attr := range node.Attr {
			if attr.Key == "class" && attr.Val == "note-embed" {
				if left := node.PrevSibling; left != nil && left.Type == html.TextNode {
					marker := strings.TrimSpace(left.Data)
					contexts[marker] = node.Parent.Data
					if marker == "LEFT" && (node.NextSibling == nil || strings.TrimSpace(node.NextSibling.Data) != "RIGHT") {
						t.Error("the host paragraph lost the text following its embed")
					}
				}
			}
		}
	}
	for marker, tag := range map[string]string{"LEFT": "p", "QUOTE": "p", "LIST": "li", "CELL": "td"} {
		if contexts[marker] != tag {
			t.Errorf("embed after %s must stay inside <%s>, found <%s>", marker, tag, contexts[marker])
		}
	}
	if got := strings.Count(body, "<strong>EMBEDDED_BLOCK</strong>"); got != 15 {
		t.Errorf("target block appears %d times, want 15", got)
	}
	for _, marker := range []string{"NEST_FIRST", "NEST_SECOND", "NEST_THIRD"} {
		if strings.Count(body, marker) != 1 {
			t.Errorf("expected one rendering of %s in a bounded nested include", marker)
		}
	}
	if !strings.Contains(body, "data:image/svg+xml;base64,") || strings.Contains(body, "WRONG_ATTACHMENT") {
		t.Error("known image attachment did not take precedence over the note name")
	}
	for _, label := range []string{"Child wiki", "Child ordinary"} {
		if !strings.Contains(body, `href="cyberwriter-note://open?anchor=wanted-section&amp;path=Target.md">`+label+`</a>`) {
			t.Errorf("embedded %s must open the target note's heading", label)
		}
	}
}

// EV-OBSIDIAN-012 / EV-MYGO-376: an embed of another section in this note
// resolves against the displayed draft, including nested local excerpts.
func TestWebNoteEmbedUsesItsOwnDraft(t *testing.T) {
	const saved = "# Host\n\n![[#Live section]]\n\n## Live section\n\nSAVED_SECTION\n\n" +
		"![[#^sample]]\n\n## Following section\n\nLOCAL_BLOCK. ^sample\n\nOUTSIDE_EXCERPT\n"
	draft := strings.ReplaceAll(saved, "SAVED_SECTION", "DRAFT_SECTION")
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Host.md"), []byte(saved), 0o600); err != nil {
		t.Fatal(err)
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
	origin := previewResourceOrigin{vault: vault, index: index, note: "Host.md"}
	body, _ := renderPreviewResources(parser.New(livePreviewExtensions), draft, "Host", origin.resources(), origin.note, false)
	if strings.Count(body, "DRAFT_SECTION") != 2 || strings.Count(body, "LOCAL_BLOCK.") != 3 ||
		strings.Count(body, "OUTSIDE_EXCERPT") != 1 || strings.Contains(body, "SAVED_SECTION") {
		t.Fatalf("a same-note embed must use its draft and keep its selected bounds, got %s", body)
	}
}
