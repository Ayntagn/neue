// spec: FEAT-001 / EV-MYGO-339
package ui

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewWikiPDFEmbedSelectsPage(t *testing.T) {
	const source = "![[Pages.pdf#page=2&height=250]]\n"
	const note = "Note.md"
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "Pages.pdf"), []byte("%PDF-1.4\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })

	origin := previewResourceOrigin{vault: vault, note: note}
	frame := &previewPDFEmbedFrame{}
	resources := origin.resources()
	resources.pdfEmbeds = frame
	markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: resources, relative: note}
	body := markup.renderLive(source, "PDF embed", nil, false).fullHTML()
	dest := html.EscapeString(previewPDFDestination("Pages.pdf", 2))
	if !strings.Contains(body, `href="`+dest+`"`) {
		t.Errorf("PDF embed lacks the open-at-page link: %s", body)
	}
	asset := frame.files[previewPDFEmbedKey{vault, "Pages.pdf", 2}]
	if asset.route == "" || !strings.Contains(body, `src="`+previewPDFEmbedOrigin+asset.route+`"`) ||
		!strings.Contains(body, `height="250" sandbox="allow-scripts"`) {
		t.Fatalf("PDF embed lacks its scoped viewer or requested height: %s", body)
	}
	owner := new(mygo.Page)
	registry := previewPDFEmbedRegistry{pages: make(map[*mygo.Page]map[string]previewPDFEmbedAsset)}
	registry.publish(owner, frame.routes)
	request := httptest.NewRequest(http.MethodGet, previewPDFEmbedScheme+"://localhost"+asset.route, nil)
	allowed, denied := httptest.NewRecorder(), httptest.NewRecorder()
	registry.serve(allowed, request, owner)
	registry.serve(denied, request, new(mygo.Page))
	if allowed.Code != http.StatusOK || !strings.Contains(allowed.Body.String(), `data-start-page="2"`) {
		t.Errorf("scoped viewer did not receive the requested page: status %d", allowed.Code)
	}
	if denied.Code != http.StatusNotFound {
		t.Errorf("viewer was exposed to another tab: status %d", denied.Code)
	}
	exported, err := renderExportHTML(exportDocument{kind: documentMarkdown, source: source, origin: origin}, nil)
	if err != nil {
		t.Fatal(err)
	}
	relative := url.URL{Path: "Pages.pdf", Fragment: "page=2"}
	if !strings.Contains(exported, `href="`+relative.String()+`"`) || strings.Contains(exported, previewPDFEmbedOrigin) {
		t.Errorf("PDF embed lacks a portable open-at-page link")
	}
}
