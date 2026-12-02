// spec: FEAT-001 / EV-MYGO-333
package ui

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewRendersRelativeVaultSVG(t *testing.T) {
	const relative = "数逻/images/九状态 图.svg"
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="815" height="480"><text x="20" y="25">S0</text></svg>`
	const source = `![九状态的 Moore 图](images/九状态%20图.svg)`
	root := t.TempDir()
	filename := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	origin := previewResourceOrigin{vault: vault, note: "数逻/第14章.md"}
	parserForPreview := parser.New(webPreviewExtensions)
	short, _ := renderPreviewDocument(parserForPreview, source, "Note", origin.resources(), origin.note, false, false, &figureRender{})
	dataURL := "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
	if !strings.Contains(short, `<img src="`+dataURL+`" alt="九状态的 Moore 图"`) {
		t.Errorf("short preview should embed the local SVG as an image, got %s", short)
	}

	assets := &previewImageFrame{}
	resources := origin.resources()
	resources.fileImages = assets
	markup := previewMarkup{doc: parserForPreview, resources: resources, relative: origin.note, figures: &figureRender{}}
	text := strings.Repeat("状态转换练习。\n\n", longPreviewBytes/len("状态转换练习。\n\n")+1) + source
	live := markup.renderLive(text, "Note", &previewRenderCache{}, false)
	asset := assets.files[relative]
	if asset.route == "" || live.blocks == nil || !strings.Contains(live.fullHTML(), `src="`+previewImageOrigin+asset.route+`"`) {
		t.Fatal("long preview should reference the local SVG through its image protocol")
	}
	page := new(mygo.Page)
	registry := previewImageRegistry{pages: make(map[*mygo.Page]map[string]previewLocalImage)}
	registry.publish(page, assets.routes)
	request := httptest.NewRequest(http.MethodGet, previewImageScheme+"://localhost"+asset.route, nil)
	response := httptest.NewRecorder()
	registry.serve(response, request, page)
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "image/svg+xml" || response.Body.String() != svg {
		t.Fatal("the SVG route must serve the original bytes with the SVG image MIME type")
	}
}
