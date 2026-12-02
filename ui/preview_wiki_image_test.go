// spec: FEAT-WYS-IMAGE / EV-MYGO-289
package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestWikiImageEmbedsResolveVaultPaths(t *testing.T) {
	const note = "Notes/Draft.md"
	const source = "![[Pasted image 20261010225632.png]]\n\n![[Assets/笔记 图片.png]]\n\n![[duplicate.png]]\n\n![[ambiguous.png]]"
	root := t.TempDir()
	files := map[string]string{}
	for i, relative := range []string{
		"Screenshots/Pasted image 20261010225632.png",
		"Assets/笔记 图片.png", "Notes/Assets/笔记 图片.png",
		"Notes/duplicate.png", "Other/duplicate.png",
		"Assets/ambiguous.png", "Other/ambiguous.png",
	} {
		full := filepath.Join(root, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		data := writeImageFixture(t, full, color.RGBA{R: uint8(20 + 30*i), A: 255})
		files[relative] = "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	}
	for name, text := range map[string]string{
		note: source,
		"Notes/Pasted image 20261010225632.png.md": "Misleading note with a matching stem.",
	} {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(name)), []byte(text), 0o600); err != nil {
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
	document, err := vault.ReadDocument(note)
	if err != nil {
		t.Fatal(err)
	}
	app := &workspaceWindow{vault: vault, workspaceTab: &workspaceTab{document: document}}
	app.updateEntries(entries)
	app.index.data, err = vaultindex.Build(vault, entries)
	if err != nil {
		t.Fatal(err)
	}
	origin := app.previewOrigin()
	preview, _ := renderPreviewResources(parser.New(webPreviewExtensions), document.Text, "Draft", origin.resources(), note, false)
	export := exportDocument{kind: documentMarkdown, source: document.Text, name: "Draft", origin: origin}
	html, err := renderExportHTML(export, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, pdfBody := renderPDFHTML(export)
	for name, body := range map[string]string{"preview": preview, "HTML": html, "PDF markup": pdfBody} {
		if strings.Count(body, `<img src="data:image/png;base64,`) != 3 {
			t.Errorf("%s did not render exactly the three resolved images", name)
		}
		for _, relative := range []string{"Screenshots/Pasted image 20261010225632.png", "Assets/笔记 图片.png", "Notes/duplicate.png"} {
			if !strings.Contains(body, files[relative]) {
				t.Errorf("%s did not embed bytes from %s", name, relative)
			}
		}
		if !strings.Contains(body, "![[ambiguous.png]]") || strings.Contains(body, "Misleading note with a matching stem.") {
			t.Errorf("%s incorrectly resolved an ambiguous link or chose a note over the image", name)
		}
	}

	native := parser.New(parser.GFM)
	native.Set(projectNativeWikiAssets(document.Text+"\n\n`![[duplicate.png]]`", parser.GFM, origin))
	first := native.Inlines(1)[0]
	if first.Kind != parser.Image || !strings.Contains(native.Source(), "`![[duplicate.png]]`") {
		t.Fatalf("native Markdown failed to project the image or changed literal code")
	}
	if _, err := origin.loadMarkdownImage(first.Dest, nil, nil); err != nil {
		t.Fatalf("native bitmap did not load: %v", err)
	}
}

// EV-PREVIEW-227-001 / EV-IMAGE-228-002: a dropped image above 4 MiB must
// remain visible even when several other large local images precede it.
func TestLargeLocalWikiImagesRender(t *testing.T) {
	const note = "数逻/测试.md"
	const dropped = "数逻/images/截屏2026-11-28 17.40.47.png"
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "数逻", "images"), 0o700); err != nil {
		t.Fatal(err)
	}
	var pngData bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&pngData, image.NewGray(image.Rect(0, 0, 1830, 1830))); err != nil {
		t.Fatal(err)
	}
	var droppedPNG bytes.Buffer
	if err := encoder.Encode(&droppedPNG, image.NewGray(image.Rect(0, 0, 2300, 2300))); err != nil {
		t.Fatal(err)
	}
	if droppedPNG.Len() <= 4<<20 {
		t.Fatal("the new attachment must exceed the former size limit")
	}
	var source strings.Builder
	for _, relative := range []string{"数逻/images/前图一.png", "数逻/images/前图二.png", "数逻/images/前图三.png", dropped} {
		data := pngData.Bytes()
		if relative == dropped {
			data = droppedPNG.Bytes()
		}
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(relative)), data, 0o600); err != nil {
			t.Fatal(err)
		}
		source.WriteString("![[" + relative + "]]\n\n")
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	origin := previewResourceOrigin{vault: vault, note: note}
	for name, prefix := range map[string]string{"complete frame": "", "incremental frame": strings.Repeat("A paragraph.\n\n", 1500)} {
		t.Run(name, func(t *testing.T) {
			res := origin.resources()
			assets := &previewImageFrame{}
			res.fileImages = assets
			markup := previewMarkup{doc: parser.New(livePreviewExtensions), resources: res, relative: note}
			frame := markup.renderLive(prefix+source.String(), "Fixture", nil, false)
			body := frame.fullHTML()
			if strings.Count(body, "<img ") != 4 || strings.Contains(body, "![["+dropped+"]]") {
				t.Fatalf("rendered %d images for four supported attachments", strings.Count(body, "<img "))
			}
			if file := assets.files[dropped]; file.route == "" || !strings.Contains(body, previewImageOrigin+file.route) {
				t.Fatal("the dropped image is missing its page resource")
			}
		})
	}
	t.Run("native bitmap", func(t *testing.T) {
		data, _, version, err := readNativePreviewImage(vault, dropped, true)
		if err != nil || !bytes.Equal(data, droppedPNG.Bytes()) || !vault.PreviewImageMatches(dropped, version.previewImageVersion.size, version.digest) {
			t.Fatalf("native preview could not read or revalidate the large local image: %v", err)
		}
	})
	t.Run("inline document", func(t *testing.T) {
		body, _ := renderPreviewDocument(parser.New(webPreviewExtensions), source.String(), "Fixture",
			origin.resources(), note, false, false, &figureRender{})
		if count := strings.Count(body, `src="data:image/png;base64,`); count != 4 {
			t.Fatalf("inline document retained %d of the four local images", count)
		}
	})
}
