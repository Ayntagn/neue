package ui

import (
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"weak"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

func inlineImageFixture(t *testing.T, content string, side int, compression png.CompressionLevel) (*workspaceWindow, *mygoui.Tester) {
	t.Helper()
	app, tester, _, note := imageWorkspace(t, content)
	out, err := os.Create(filepath.Join(filepath.Dir(note), "large.png"))
	if err != nil {
		t.Fatal(err)
	}
	encoder := png.Encoder{CompressionLevel: compression}
	img := image.NewGray(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = 165
	}
	if err := encoder.Encode(out, img); err != nil {
		out.Close()
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	return app, tester
}

func evictInlineImageFixture(t *testing.T) (*richtext.Document, weak.Pointer[mygoui.Bitmap]) {
	t.Helper()
	app, _ := inlineImageFixture(t, "A ![large](large.png) image.\n", 2048, png.DefaultCompression)
	cache := app.wys.bitmapCache(app)
	key, resource := findInlineImage(t, cache)
	bitmap := weak.Make(resource.bitmap)
	fillVisualImageCache(app, cache, key)
	if _, retained := cache.images[key]; retained {
		t.Fatal("least recently used bitmap was not evicted")
	}
	return app.wys.session.Document, bitmap
}

func findInlineImage(t *testing.T, cache *visualImageCache) (visualImageKey, *visualImageResource) {
	t.Helper()
	for key, resource := range cache.images {
		if key.first == "large.png" && resource.bitmap != nil {
			return key, resource
		}
	}
	t.Fatal("the inline image did not render")
	return visualImageKey{}, nil
}

func fillVisualImageCache(app *workspaceWindow, cache *visualImageCache, key visualImageKey) {
	for i := range visualImageCacheItems {
		missing := key
		missing.first = fmt.Sprintf("missing-%d.png", i)
		cache.load(app, missing)
	}
}

func TestVisualInlineImageRestoresAfterViewportAndLRUEviction(t *testing.T) {
	app, tester := inlineImageFixture(t, "A ![large](large.png) image.\n"+strings.Repeat("\nMore text.\n", 140), 2048, png.DefaultCompression)
	cache := app.wys.bitmapCache(app)
	key, resource := findInlineImage(t, cache)
	width, height := resource.bitmap.Size()
	if resource.natural != image.Pt(2048, 2048) || width >= 1024 || height != width {
		t.Fatalf("inline image geometry %v, decoded %dx%d", resource.natural, width, height)
	}
	editor, ok := tester.Access("WYSIWYG editor")
	if !ok {
		t.Fatal("missing visual editor")
	}
	doc := app.wys.session.Document
	x, y := editor.Bounds.X+60, editor.Bounds.Y+40
	tester.Scroll(x, y, 0, 3000)
	if paragraphs := doc.VisibleParagraphs(); len(paragraphs) == 0 || paragraphs[0].Start == 0 {
		t.Fatal("the attachment is still in the viewport")
	}
	fillVisualImageCache(app, cache, key)
	tester.Frame()
	if _, has := cache.images[key]; has || len(cache.images) != visualImageCacheItems {
		t.Fatalf("the offscreen asset is resident or the item budget was missed, len = %d", len(cache.images))
	}
	tester.Scroll(x, y, 0, -5000)
	_, reloaded := findInlineImage(t, cache)
	if reloaded.bitmap == resource.bitmap || reloaded.natural != resource.natural {
		t.Fatal("scrolling back did not decode a fresh bitmap with the original dimensions")
	}
}

func TestVisualImageCacheEnforcesByteBudget(t *testing.T) {
	const entryBytes = visualImageCacheBytes/3 - (1 << 20)
	cache := visualImageCache{images: make(map[visualImageKey]*visualImageResource)}
	for i := range 4 {
		key := visualImageKey{first: fmt.Sprintf("test-%d", i)}
		cache.images[key] = &visualImageResource{bytes: entryBytes, used: uint64(i)}
		cache.bytes += entryBytes
	}
	cache.trim(visualImageCacheItems)
	if len(cache.images) != 3 || cache.bytes != 3*entryBytes || cache.images[visualImageKey{first: "test-0"}] != nil {
		t.Fatalf("byte eviction left %d entries and %d bytes", len(cache.images), cache.bytes)
	}
	// A 3 × 5 bitmap can have 2 × 3, 1 × 2 and 1 × 1 mip levels.
	if bytes := visualBitmapBudget(3, 5); bytes != 96 {
		t.Fatalf("bitmap and mip levels cost %d bytes, want 96", bytes)
	}
}

func TestVisualImageUsesReadyResolutionWhileDecodePoolIsBusy(t *testing.T) {
	app, _, _, note := imageWorkspace(t, "Before.\n")
	writeImageFixture(t, filepath.Join(filepath.Dir(note), "example.png"), color.RGBA{60, 90, 160, 255})
	cache := app.wys.bitmapCache(app)
	geometry := visualImageSizing{width: 32, height: 32, pixelScale: 1}
	key := visualImageKeyFor(app.previewOrigin(), "example.png", false, geometry)
	ready := cache.load(app, key)
	if ready == nil || ready.bitmap == nil {
		t.Fatal("the initial resolution did not decode")
	}
	geometry.width, geometry.height = 64, 64
	larger := visualImageKeyFor(app.previewOrigin(), "example.png", false, geometry)
	cache.active = visualImageWorkers
	if resource := cache.forDraw(app, larger); resource == nil || resource.bitmap != ready.bitmap {
		t.Fatal("the visible image lost its pixels while waiting for a larger decode")
	}
	cache.active = 0
	if resource := cache.forDraw(app, larger); resource == nil || resource.bitmap == nil || resource.bitmap == ready.bitmap {
		t.Fatal("the larger decode did not replace the temporary resolution")
	}
}

func TestVisualImageInvalidatesEveryResolutionAndWikiFallback(t *testing.T) {
	app, _, vault, note := imageWorkspace(t, "Before.\n")
	assets := filepath.Join(filepath.Dir(note), "Assets")
	if err := os.Mkdir(assets, 0o700); err != nil {
		t.Fatal(err)
	}
	asset := filepath.Join(assets, "example.png")
	writeImageFixture(t, asset, color.RGBA{60, 90, 160, 255})
	cache := app.wys.bitmapCache(app)
	key := visualImageKey{vault: vault, first: "example.png", fallback: "Assets/example.png",
		sizing: visualImageSizing{width: 64, height: 48, pixelScale: 1}}
	first := cache.load(app, key)
	larger := key
	larger.sizing.width, larger.sizing.height = 128, 96
	second := cache.load(app, larger)
	if first.bitmap == nil || second.bitmap == nil {
		t.Fatal("the Wiki fallback did not load")
	}
	if cache.invalidate(vault, vaultChanges{directories: []string{"Other"}}) {
		t.Fatal("an unrelated watcher hint evicted the image")
	}
	if !cache.invalidate(vault, vaultChanges{directories: []string{"assets"}}) || len(cache.images) != 0 || cache.bytes != 0 {
		t.Fatalf("the fallback's directory hint left %d entries and %d bytes", len(cache.images), cache.bytes)
	}
	if err := os.Remove(asset); err != nil {
		t.Fatal(err)
	}
	if resource := cache.load(app, key); resource.bitmap != nil {
		t.Fatal("the cache returned a stale bitmap after its backing file was removed")
	}
	writeImageFixture(t, filepath.Join(filepath.Dir(note), "example.png"), color.RGBA{30, 100, 200, 255})
	cache.invalidate(vault, vaultChanges{paths: []string{"example.png"}})
	if resource := cache.load(app, key); resource.bitmap == nil {
		t.Fatal("the exact path hint did not invalidate the cached miss")
	}
}

func TestVisualInlineImageReleasesEvictedBitmap(t *testing.T) {
	doc, bitmap := evictInlineImageFixture(t)
	runtime.GC()
	runtime.GC()
	retained := bitmap.Value() != nil
	runtime.KeepAlive(doc)
	if retained {
		t.Fatal("the live RichText attachment kept the evicted bitmap")
	}
}

func TestTransformedVisualInlineImageUsesDisplayPixelsForLargeLocalSource(t *testing.T) {
	const source = "A ![[large.png|Large|160x80]] <!-- object-na-image: scale=1.00 rotate=90 --> image.\n"
	app, tester := inlineImageFixture(t, source, 3600, png.NoCompression)
	file, err := os.Stat(filepath.Join(app.folderRoot, "large.png"))
	if err != nil {
		t.Fatal(err)
	}
	if file.Size() <= 12<<20 {
		t.Fatalf("the fixture is only %d bytes", file.Size())
	}
	picture, ok := tester.AccessByRole(mygoui.RoleImage, "Large")
	if !ok || picture.Bounds.W != 80 || picture.Bounds.H != 160 {
		t.Fatalf("rotated inline image display = %+v, want 80 × 160", picture.Bounds)
	}
	x, y := int(picture.Bounds.X+picture.Bounds.W/2), int(picture.Bounds.Y+picture.Bounds.H/2)
	if ink := tester.Image().RGBAAt(x, y); ink != (color.RGBA{165, 165, 165, 255}) {
		t.Fatalf("the transformed image painted %v at its center", ink)
	}
	_, resource := findInlineImage(t, app.wys.bitmapCache(app))
	if resource.natural != image.Pt(3600, 3600) {
		t.Fatalf("natural size = %v, want (3600,3600)", resource.natural)
	}
	if width, height := resource.bitmap.Size(); width > 161 || height > 161 {
		t.Fatalf("the rotated image retained a %d × %d bitmap for an 80 × 160 frame", width, height)
	}
}
