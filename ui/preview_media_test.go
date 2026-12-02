// spec: EV-MYGO-341 / EV-MYGO-369
package ui

import (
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

func TestPreviewWikiMediaEmbedsAndScopedRanges(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "assets"), 0o700); err != nil {
		t.Fatal(err)
	}
	const wav = "RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x44\xAC\x00\x00" +
		"\x88\x58\x01\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x00\x00\x00"
	const mp4 = "\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00isommp42"
	for path, contents := range map[string]string{"assets/Tone.wav": wav, "assets/Clip.mp4": mp4} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(path)), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	entries, err := vault.SidebarEntries(false)
	if err != nil {
		t.Fatal(err)
	}
	const note = "Note.md"
	app := &workspaceWindow{vault: vault, workspaceTab: &workspaceTab{document: workspace.Document{Path: note}}}
	app.updateEntries(entries)

	const source = "![[Tone.wav]]\n\n![[assets/Clip.mp4]]\n\n![[Clip.mp4|180]]\n"
	render := func(frame *previewMediaFrame) string {
		resources := app.previewOrigin().resources()
		resources.media = frame
		markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: resources, relative: note}
		return markup.renderLive(source, note, nil, false).fullHTML()
	}
	frame := &previewMediaFrame{mode: previewMediaDirect}
	body := render(frame)
	const controls = "controls preload=\"metadata\" crossorigin=\"anonymous\""
	if strings.Count(body, "<audio ") != 1 || strings.Count(body, "<video ") != 2 ||
		strings.Count(body, controls) != 3 || strings.Contains(body, "autoplay") {
		t.Fatalf("Wikimedia controls missing or configured incorrectly: %s", body)
	}
	fallback := render(&previewMediaFrame{previous: frame.files})
	if strings.Contains(fallback, "<audio") || strings.Contains(fallback, "<video") ||
		strings.Count(fallback, previewMediaOpenOrigin+"/") != 3 {
		t.Fatalf("missing local open links without inline playback: %s", fallback)
	}
	asset := frame.files["assets/Tone.wav"]
	if asset.route == "" || len(frame.routes) != 2 || !strings.Contains(body, previewMediaOrigin+asset.route) {
		t.Fatalf("expected two scoped routes with the video file shared by two embeds: %s", body)
	}
	page := new(mygo.Page)
	registry := previewMediaRegistry{pages: make(map[*mygo.Page]map[string]previewMediaAsset)}
	registry.publish(page, frame.routes)
	request := func(owner *mygo.Page, origin, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, previewMediaScheme+"://localhost"+asset.route, nil)
		req.Header.Set("Range", byteRange)
		req.Header.Set("Origin", origin)
		response := httptest.NewRecorder()
		registry.serve(response, req, owner)
		return response
	}
	response := request(page, "null", "bytes=8-11")
	if response.Code != http.StatusPartialContent || response.Body.String() != "WAVE" ||
		response.Header().Get("Content-Range") != "bytes 8-11/48" || response.Header().Get("Content-Type") != "audio/wav" ||
		response.Header().Get("Access-Control-Allow-Origin") != "null" {
		t.Fatalf("scoped media range = %d %v %q", response.Code, response.Header(), response.Body.String())
	}
	if request(new(mygo.Page), "null", "bytes=0-1").Code != http.StatusNotFound ||
		request(page, "", "bytes=0-1").Code != http.StatusNotFound {
		t.Fatal("media was exposed outside its page and document origin")
	}
	registry.publish(page, nil)
	if request(page, "null", "bytes=0-1").Code != http.StatusNotFound {
		t.Fatal("media remained readable after preview resource cleanup")
	}
}

func TestPreviewWikiMediaDefersBoundedBlobLoads(t *testing.T) {
	root := t.TempDir()
	const maxFile = 8 << 20
	for name, size := range map[string]int64{"A.wav": maxFile, "B.wav": maxFile, "C.wav": 512, "Oversize.wav": maxFile + 1} {
		file, err := os.Create(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.WriteString("RIFF\x24\x00\x00\x00WAVE"); err != nil {
			t.Fatal(err)
		}
		if err := file.Truncate(size); err != nil {
			t.Fatal(err)
		}
		if err := file.Close(); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	const source = "![[A.wav]]\n\n![[A.wav|Same audio]]\n\n![[Oversize.wav]]\n\n![[B.wav]]\n\n![[C.wav]]\n"
	frame := &previewMediaFrame{mode: previewMediaBlob}
	resources := &previewResources{vault: vault, media: frame}
	markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: resources, relative: "Note.md"}
	body := markup.renderLive(source, "Note.md", nil, false).fullHTML()
	if strings.Count(body, "data-preview-media-load") != 3 || strings.Count(body, previewMediaOpenOrigin+"/") != 5 ||
		strings.Contains(body, "<audio ") || len(frame.routes) != 4 || !strings.Contains(body, "Load Same audio in preview") {
		t.Fatalf("expected deferred controls for A (twice) and B and Open for all files: %s", body)
	}
	page := new(mygo.Page)
	registry := previewMediaRegistry{pages: make(map[*mygo.Page]map[string]previewMediaAsset)}
	registry.publish(page, frame.routes)
	for name, want := range map[string]int{"A.wav": 206, "B.wav": 206, "C.wav": 404, "Oversize.wav": 404} {
		asset := frame.files[name]
		if _, ok := registry.asset(page, asset.route); !ok {
			t.Fatalf("Open route missing for %s", name)
		}
		req := httptest.NewRequest(http.MethodGet, previewMediaScheme+"://localhost"+asset.route, nil)
		req.Header.Set("Range", "bytes=8-11")
		req.Header.Set("Origin", "null")
		response := httptest.NewRecorder()
		registry.serve(response, req, page)
		if response.Code != want {
			t.Errorf("inline response for %s = %d, want %d", name, response.Code, want)
		}
	}
}
