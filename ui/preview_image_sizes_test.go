// spec: EV-MYGO-335 / EV-MYGO-357
package ui

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
	"golang.org/x/net/html"
)

func TestPreviewRendersWikiSVGAndObsidianImageDimensions(t *testing.T) {
	const source = `![[Vector.svg]]

![[Vector.svg|90]]

左 ![[Pixel.png|72]] 右

![[Pixel.png|120x48]]

![[Vector.svg|中文别名|120x80]]

![[Vector.svg|120x80]] <!-- object-na-image: scale=1.25 rotate=90 -->

![50x30](Pixel.png)

左 ![70](Pixel.png) 右

| 图 |
| --- |
| ![[Vector.svg\|45]] |
| ![[Vector.svg\|说明\|60x20]] |

![[Pixel.png|真实图注]]
`
	root := t.TempDir()
	for _, folder := range []string{"Notes", "Assets"} {
		if err := os.Mkdir(filepath.Join(root, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const note = "Notes/Media.md"
	if err := os.WriteFile(filepath.Join(root, note), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="120" height="60"><rect width="120" height="60"/></svg>`
	if err := os.WriteFile(filepath.Join(root, "Assets", "Vector.svg"), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	writeImageFixture(t, filepath.Join(root, "Notes", "Pixel.png"), color.RGBA{R: 120, A: 255})
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	entries, err := vault.SidebarEntries(false)
	if err != nil {
		t.Fatal(err)
	}
	app := &workspaceWindow{vault: vault}
	app.updateEntries(entries)
	origin := previewResourceOrigin{vault: vault, note: note, wikiImages: app.index.wikiImages}
	markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: origin.resources(), relative: note, figures: &figureRender{}}
	preview := markup.renderLive(source, "Media", &previewRenderCache{}, false).fullHTML()
	shared, err := renderSharedHTML(exportDocument{source: source, origin: origin, kind: documentMarkdown}, false)
	if err != nil {
		t.Fatal(err)
	}
	type sizedImage struct{ alt, width, height string }
	wantDimensions := []sizedImage{
		{"Vector.svg", "90", ""}, {"Pixel.png", "72", ""}, {"Pixel.png", "120", "48"},
		{"中文别名", "120", "80"}, {"Pixel.png", "50", "30"}, {"Pixel.png", "70", ""},
		{"Vector.svg", "45", ""}, {"说明", "60", "20"},
	}
	for name, body := range map[string]string{"preview": preview, "shared HTML": shared} {
		document, err := html.Parse(strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		var dimensions []sizedImage
		var svgCount int
		for node := range document.Descendants() {
			if node.Type != html.ElementNode || node.Data != "img" {
				continue
			}
			attrs := make(map[string]string)
			for _, attr := range node.Attr {
				attrs[attr.Key] = attr.Val
			}
			if strings.HasPrefix(attrs["src"], "data:image/svg+xml;base64,") {
				svgCount++
			}
			if attrs["width"] != "" {
				dimensions = append(dimensions, sizedImage{attrs["alt"], attrs["width"], attrs["height"]})
			}
		}
		if svgCount != 6 || !slices.Equal(dimensions, wantDimensions) {
			t.Errorf("%s got %d SVGs and dimensions %v, want 6 and %v", name, svgCount, dimensions, wantDimensions)
		}
		if strings.Count(body, "<figcaption>") != 1 || !strings.Contains(body, "真实图注</figcaption>") {
			t.Errorf("%s did not preserve just the real caption", name)
		}
		if !strings.Contains(body, `width:min(100%,100px);height:150px;container-type:inline-size`) || !strings.Contains(body, `rotate(90deg)`) {
			t.Errorf("%s lost the rotated SVG frame based on the authored dimensions", name)
		}
	}
}
