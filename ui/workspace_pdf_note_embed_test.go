// spec: EV-MYGO-381 / U116
package ui

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/exportdoc"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"golang.org/x/net/html"
)

func TestPDFPrintDocumentStagesEachEmbeddedAttachmentOnce(t *testing.T) {
	const pdf = "%PDF-1.4\n%%EOF\n"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Pages.pdf"), []byte(pdf), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	doc := exportDocument{
		source: "![[Pages.pdf#page=2&height=250]]\n\n![[Pages.pdf#page=3]]\n", name: "Export", kind: documentMarkdown,
		layout: exportdoc.DefaultLayout(), origin: previewResourceOrigin{vault: vault, note: "Note.md"},
	}
	var attachments pdfPrintAttachments
	document, body := renderPDFHTMLWithFigures(doc, nil, &attachments)
	for _, marker := range []string{
		`data-cw-print-pdf="cw-print-pdf-0" data-pdf-page="2" data-pdf-height="250"`,
		`data-cw-print-pdf="cw-print-pdf-0" data-pdf-page="3"`,
	} {
		if !strings.Contains(body, marker) {
			t.Errorf("missing attachment placeholder %q", marker)
		}
	}
	filename := filepath.Join(t.TempDir(), "document.html")
	if err := writePDFPrintDocument(t.Context(), filename, document, attachments); err != nil {
		t.Fatal(err)
	}
	staged, err := os.ReadFile(filename)
	if err != nil {
		t.Fatal(err)
	}
	blob := `<script type="application/octet-stream" id="cw-print-pdf-0">` +
		base64.StdEncoding.EncodeToString([]byte(pdf)) + `</script>`
	if strings.Count(string(staged), blob) != 1 {
		t.Error("the two placeholders should share one staged PDF blob")
	}
}

func TestPDFHTMLNoteEmbedsUseDraftAndOriginalAnchors(t *testing.T) {
	const note = "Work/Host.md"
	const draft = "# Export\n\n![[#Beta#Review]]\n\nLOCAL_LEFT ![[#^local-block]] LOCAL_RIGHT\n\n" +
		"FOREIGN_LEFT ![[Target/Child#Selected]] FOREIGN_RIGHT\n\n" +
		"| Text | Other |\n| --- | --- |\n| CELL_LEFT ![[Target/Child#^foreign-block]] CELL_RIGHT | NEIGHBOR |\n\n" +
		"## Alpha\n\n### Review\n\nALPHA_ONLY\n\n" +
		"## Beta\n\n### Review\n\nDRAFT_HEADING [Original paragraph](#%5Elocal-block) and [Exact ID](#CaseSensitive).\n\n![[#^local-block]]\n\n" +
		"### Cutoff\n\nCUTOFF_ONLY\n\nDRAFT_BLOCK. ^local-block\n\n<div id=\"CaseSensitive\">AUTHORED_ANCHOR</div>\n"
	const child = "# Child\n\n## Selected\n\nFOREIGN_INCLUDED [[Work/Host#Beta#Review|Wiki back]] " +
		"[Markdown back](../Work/Host.md#review-1) [Child fragment](#Selected) and [External](https://example.invalid/proof).\n\n" +
		"## Unexpected\n\nFOREIGN_EXCLUDED\n\nFOREIGN_BLOCK. ^foreign-block\n"
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	saved := strings.ReplaceAll(draft, "DRAFT_", "SAVED_")
	for path, text := range map[string]string{note: saved, "Target/Child.md": child} {
		if _, err := vault.CreateTextDocument(path, text); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := exportDocument{source: draft, name: "Export", kind: documentMarkdown, theme: "modern",
		layout: exportdoc.DefaultLayout(), origin: previewResourceOrigin{vault: vault, index: index, note: note}}
	_, body := renderPDFHTML(doc)
	for _, fragment := range []string{
		`href="#review-1">#Beta#Review</a>`, `href="#%5Elocal-block">#^local-block</a>`,
		`href="#%5Elocal-block">Original paragraph</a>`, `href="#review-1">Wiki back</a>`,
		`href="#review-1">Markdown back</a>`, `href="https://example.invalid/proof">External</a>`,
		`href="#CaseSensitive">Exact ID</a>`, `Child fragment and`,
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("missing printed destination or label %q", fragment)
		}
	}
	if strings.Contains(body, "cyberwriter-note:") || strings.Contains(body, "SAVED_") || strings.Contains(body, "FOREIGN_EXCLUDED") {
		t.Error("PDF exposed an application link, stale saved copy, or an out-of-scope subsection")
	}
	for _, id := range []string{"review", "review-1", "^local-block"} {
		if strings.Count(body, `id="`+id+`"`) != 1 {
			t.Errorf("printed original anchor %q is not unique", id)
		}
	}
	tree, err := html.Parse(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	contexts := map[string]string{}
	for node := range tree.Descendants() {
		for _, attr := range node.Attr {
			if attr.Key != "class" || attr.Val != "note-embed" || node.PrevSibling == nil || node.NextSibling == nil {
				continue
			}
			left, right := strings.TrimSpace(node.PrevSibling.Data), strings.TrimSpace(node.NextSibling.Data)
			if key, ok := strings.CutSuffix(left, "_LEFT"); ok && right == key+"_RIGHT" {
				contexts[key] = node.Parent.Data
			}
		}
	}
	for name, tag := range map[string]string{"LOCAL": "p", "FOREIGN": "p", "CELL": "td"} {
		if contexts[name] != tag {
			t.Errorf("%s embed lost its <%s> and adjacent text", name, tag)
		}
	}
	if strings.Count(body, "DRAFT_BLOCK.") != 4 || !strings.Contains(body, "FOREIGN_INCLUDED") || !strings.Contains(body, "FOREIGN_BLOCK.") {
		t.Error("PDF did not use the selected, nested draft content")
	}
}
