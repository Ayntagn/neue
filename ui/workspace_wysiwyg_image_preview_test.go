// spec: FEAT-WYS-IMAGE / EV-MYGO-164 / EV-MYGO-315 / EV-MYGO-317
package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
)

func TestVisualImagePreviewUsesUprightJPEGSize(t *testing.T) {
	app, _, _, note := imageWorkspace(t, "![Photo](photo.jpg)\n")
	const width, height = 257, 129
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewGray(image.Rect(0, 0, width, height)), nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte{
		0xff, 0xd8, 0xff, 0xe1, 0, 34, 'E', 'x', 'i', 'f', 0, 0,
		'I', 'I', 42, 0, 8, 0, 0, 0, 1, 0,
		0x12, 0x01, 3, 0, 1, 0, 0, 0, 6, 0, 0, 0, 0, 0, 0, 0,
	}
	data := append(exif, encoded.Bytes()[2:]...)
	if err := os.WriteFile(filepath.Join(filepath.Dir(note), "photo.jpg"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var cache visualImageCache
	key := visualImageKeyFor(app.previewOrigin(), "photo.jpg", false,
		visualImageSizing{width: 33, height: 65, pixelScale: 1})
	resource := cache.load(app, key)
	if resource == nil || resource.bitmap == nil {
		t.Fatal("WYSIWYG did not decode the display-sized JPEG")
	}
	if resource.natural != image.Pt(height, width) {
		t.Fatalf("natural size = %v, want %dx%d", resource.natural, height, width)
	}
	if w, h := resource.bitmap.Size(); w != 33 || h != 65 {
		t.Fatalf("display bitmap = %dx%d, want 33x65", w, h)
	}
}

func TestVisualPNGPreviewUsesRounded16BitTarget(t *testing.T) {
	var encoded bytes.Buffer
	img := image.NewGray16(image.Rect(0, 0, 161, 129))
	img.Pix[1] = 1
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	preview, err := decodeVisualPNGPreview(encoded.Bytes(), 4)
	if err != nil {
		t.Fatal(err)
	}
	scaled, ok := preview.(*image.RGBA64)
	if !ok || scaled.Bounds() != image.Rect(0, 0, 41, 33) {
		t.Fatalf("expected a 41x33 16-bit preview, got %T", preview)
	}
}

func TestVisualRasterizedSVGKeepsPixelsForAnotherRenderer(t *testing.T) {
	const gray = 165
	img := image.NewGray(image.Rect(0, 0, 16, 16))
	for i := range img.Pix {
		img.Pix[i] = gray
	}
	var data bytes.Buffer
	if err := png.Encode(&data, img); err != nil {
		t.Fatal(err)
	}
	bitmap, err := decodeSVGPreview("data:image/png;base64," + base64.StdEncoding.EncodeToString(data.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	view := func(c *mygoui.Context) { mygoui.Image(c, bitmap).Fill() }
	for _, side := range []int{4, 32} {
		tester := mygoui.NewTester(view, side, side)
		if ink := tester.Image().RGBAAt(side/2, side/2); ink != (color.RGBA{gray, gray, gray, 255}) {
			t.Fatalf("SVG raster rendered %v in a %d × %d surface", ink, side, side)
		}
		bitmap.ReleasePixels()
	}
}
