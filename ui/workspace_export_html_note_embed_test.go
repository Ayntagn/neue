// spec: EV-MYGO-379 / EV-OBSIDIAN-012
package ui

import (
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"golang.org/x/net/html"
)

func TestStandaloneHTMLEmbedsFromCurrentDraft(t *testing.T) {
	const note = "Work/Host.md"
	const draft = "# Export\n\n![[#Beta#Review]]\n\n![[#^local-block]]\n\nLEFT ![[#^local-block]] RIGHT\n\n" +
		"![[Target/Child#Remote heading]]\n\n![[Logo.svg]]\n\n" +
		"## Alpha\n\n### Review\n\nFIRST_ONLY\n\n" +
		"## Beta\n\n### Review\n\nDRAFT_HEADING [[#Beta#Review|Wiki original]] [Markdown original](#review-1)\n\n" +
		"![[#^local-block]]\n\n![[#Beta#Review]]\n\n" +
		"### Next\n\nAFTER_EXCERPT\n\nDRAFT_BLOCK. ^local-block\n"
	const child = "## Remote heading\n\n[[#Remote heading|Child original]] [Peer relative](Peer.markdown#Peer%20heading) " +
		"[[Peer#Peer heading|Peer wiki]] [[Work/Host#Beta#Review|Back to export]]\n"
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	saved := strings.NewReplacer("DRAFT_HEADING", "SAVED_HEADING", "DRAFT_BLOCK", "SAVED_BLOCK").Replace(draft)
	for name, text := range map[string]string{
		note: saved, "Target/Child.md": child, "Target/Peer.markdown": "# Peer heading\n",
		"Work/Logo.svg.md": "WRONG_ATTACHMENT\n",
		"Work/Logo.svg":    `<svg xmlns="http://www.w3.org/2000/svg" width="32" height="16"><rect width="32" height="16"/></svg>`,
	} {
		if _, err := vault.CreateTextDocument(name, text); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := exportDocument{source: draft, name: "Export", kind: documentMarkdown, theme: "modern",
		origin: previewResourceOrigin{note: note, vault: vault, index: index}}
	for _, route := range []struct {
		name   string
		render func(exportDocument) (string, error)
	}{
		{"Share", func(d exportDocument) (string, error) { return renderSharedHTML(d, false) }},
		{"Page setup", func(d exportDocument) (string, error) { return renderExportHTML(d, nil) }},
	} {
		t.Run(route.name, func(t *testing.T) {
			page, err := route.render(doc)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{
				`href="#review-1">#Beta#Review</a>`, `href="#%5Elocal-block">#^local-block</a>`,
				`href="#review-1">Wiki original</a>`, `href="#review-1">Markdown original</a>`,
				`href="../Target/Child.md#remote-heading">Child original</a>`,
				`href="../Target/Peer.markdown#Peer%20heading">Peer relative</a>`,
				`href="../Target/Peer.markdown#peer-heading">Peer wiki</a>`, `href="#review-1">Back to export</a>`,
				`data:image/svg+xml;base64,`,
			} {
				if !strings.Contains(page, want) {
					t.Errorf("missing %s", want)
				}
			}
			if strings.Contains(page, "SAVED_HEADING") || strings.Contains(page, "SAVED_BLOCK") || strings.Contains(page, "WRONG_ATTACHMENT") {
				t.Error("embedding the current draft read the saved copy or displaced an attachment")
			}
			for _, id := range []string{"review", "review-1", "^local-block"} {
				if strings.Count(page, `id="`+id+`"`) != 1 {
					t.Errorf("original anchor %q is not unique", id)
				}
			}
			tree, err := html.Parse(strings.NewReader(page))
			if err != nil {
				t.Fatal(err)
			}
			var headingCopy, blockCopy, inlineCopy bool
			for node := range tree.Descendants() {
				for _, attr := range node.Attr {
					if attr.Key != "class" || attr.Val != "embed-note" {
						continue
					}
					var content strings.Builder
					for child := range node.Descendants() {
						if child.Type == html.TextNode {
							content.WriteString(child.Data)
						}
					}
					text := content.String()
					if strings.Contains(text, "FIRST_ONLY") || strings.Contains(text, "AFTER_EXCERPT") {
						t.Error("heading or block embed crossed its requested bounds")
					}
					headingCopy = headingCopy || strings.Contains(text, "DRAFT_HEADING") && strings.Contains(text, "DRAFT_BLOCK")
					blockCopy = blockCopy || !strings.Contains(text, "DRAFT_HEADING") && strings.Contains(text, "DRAFT_BLOCK")
					inlineCopy = inlineCopy || node.Parent.Data == "p" && node.PrevSibling != nil && node.NextSibling != nil &&
						strings.TrimSpace(node.PrevSibling.Data) == "LEFT" && strings.TrimSpace(node.NextSibling.Data) == "RIGHT"
				}
			}
			if !headingCopy || !blockCopy || !inlineCopy {
				t.Errorf("expected heading with nested block, independent block and mixed prose embeds, got %t/%t/%t", headingCopy, blockCopy, inlineCopy)
			}
		})
	}
}
