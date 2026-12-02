package ui

import (
	"image"
	"math"
	"path"
	"strings"

	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

const (
	visualImageCacheItems = 64
	visualImageCacheBytes = 384 << 20
	maxVisualImagePixels  = 16 << 20
	visualImageWorkers    = 3
)

type visualImageResource struct {
	bitmap  *mygoui.Bitmap
	natural image.Point
	bytes   int64
	used    uint64
	loading bool
}

type visualImageKey struct {
	vault           *workspace.Vault
	first, fallback string
	sizing          visualImageSizing
}

// The sizing inputs are copied before background decoding. Actual attachment
// layout uses the exact width and drag position, independent of decode buckets.
type visualImageSizing struct {
	width, height, pixelScale, dragWidth float32
	transform                            wysiwyg.ImageTransform
	wikiWidth, wikiHeight                int
	block, transformed                   bool
}

func visualImageSizingFor(picture *wysiwyg.Image, width, pixelScale float32, block bool, resize visualImageResize) visualImageSizing {
	size := visualImageSizing{
		width: width, pixelScale: pixelScale, block: block,
		transform: picture.ImageTransform, transformed: picture.HasTransform(),
		wikiWidth: picture.WikiWidth, wikiHeight: picture.WikiHeight,
	}
	if block && resize.picture == picture && resize.width != resize.original {
		size.dragWidth = resize.width
	}
	return size
}

func visualImageKeyFor(origin previewResourceOrigin, source string, wiki bool, size visualImageSizing) visualImageKey {
	key := visualImageKey{vault: origin.vault}
	if key.vault == nil || source == "" {
		return key
	}
	candidates := origin.imageCandidates(source, wiki)
	if len(candidates) == 0 {
		return key
	}
	key.first = candidates[0]
	if len(candidates) > 1 {
		key.fallback = candidates[1]
	}
	if workspace.IsRasterImagePath(key.first) {
		// Near-identical viewport and drag sizes share a decode.
		const step = 32
		size.width = float32(math.Ceil(float64(size.width)/step) * step)
		size.dragWidth = float32(math.Ceil(float64(size.dragWidth)/step) * step)
		size.pixelScale = float32(math.Ceil(float64(size.pixelScale)*4) / 4)
		key.sizing = size
	}
	// SVG uses the rasterizer's bounded output at any viewport size.
	return key
}

func (size visualImageSizing) shrink(w, h int) float32 {
	naturalW, naturalH := float32(w), float32(h)
	var width, height float32
	switch {
	case size.height > 0:
		width, height = size.width, size.height
	case size.block:
		width, height = size.blockSize(naturalW, naturalH)
	default:
		width, height = size.transformedSize(naturalW, naturalH)
	}
	if size.transform.SwapsAxes() {
		width, height = height, width
	}
	factor := min(width/naturalW, height/naturalH)
	if size.wikiHeight > 0 || (size.block && !size.transformed) {
		// A stretched or cropped image must have enough pixels for both axes.
		factor = max(width/naturalW, height/naturalH)
	}
	factor *= size.pixelScale
	budget := float32(math.Sqrt(float64(maxVisualImagePixels) / (float64(w) * float64(h))))
	return 1 / min(factor, budget)
}

func (key visualImageKey) decode(renderer *workspaceSVGPreview) (*mygoui.Bitmap, image.Point) {
	for _, relative := range [...]string{key.first, key.fallback} {
		if relative == "" {
			continue
		}
		if !workspace.IsRasterImagePath(relative) {
			bitmap, _, err := renderer.load(key.vault, relative, false)
			if err == nil {
				w, h := bitmap.Size()
				return bitmap, image.Pt(w, h)
			}
			continue
		}
		// Local images have no compressed-byte limit. Vault validation still
		// checks the format and source dimensions before we decode.
		data, mime, err := key.vault.ReadPreviewImage(relative, 0)
		if err != nil {
			continue
		}
		var decode func([]byte, int) (image.Image, error)
		switch mime {
		case "image/png":
			decode = decodeVisualPNGPreview
		case "image/jpeg":
			decode = decodeVisualJPEGPreview
		}
		bitmap, natural, err := mygoui.DecodeDisplayBitmap(data, key.sizing.shrink, decode)
		if err == nil {
			return bitmap, natural
		}
	}
	return nil, image.Point{}
}

// The application shares one cache across views. Layout and undo keep only
// dimensions. Cache mutation and publication happen on the UI thread.
type visualImageCache struct {
	images  map[visualImageKey]*visualImageResource
	waiting map[*mygo.Window]struct{}
	bytes   int64
	use     uint64
	active  int
}

func (w *workspaceWYSIWYG) bitmapCache(app *workspaceWindow) *visualImageCache {
	if app.application != nil {
		return &app.application.visualImages
	}
	if w.images == nil {
		w.images = new(visualImageCache)
	}
	return w.images
}

func (cache *visualImageCache) load(app *workspaceWindow, key visualImageKey) *visualImageResource {
	win, renderer := app.win, app.svgPreview
	if key.first == "" || key.vault == nil || (renderer == nil && !workspace.IsRasterImagePath(key.first)) {
		return nil
	}
	cache.use++
	if entry := cache.images[key]; entry != nil {
		entry.used = cache.use
		if entry.loading {
			cache.await(win)
		}
		return entry
	}
	if cache.active >= visualImageWorkers {
		cache.await(win)
		return nil
	}
	cache.trim(visualImageCacheItems - 1)
	if cache.images == nil {
		cache.images = make(map[visualImageKey]*visualImageResource)
	}
	entry := &visualImageResource{used: cache.use, loading: true}
	cache.images[key] = entry
	publish := func(bitmap *mygoui.Bitmap, natural image.Point) {
		if cache.images[key] != entry {
			return
		}
		if bitmap == nil && win != nil && win.IsDestroyed() && !workspace.IsRasterImagePath(key.first) {
			// A different window can retry through its own SVG renderer.
			delete(cache.images, key)
			return
		}
		entry.bitmap, entry.natural, entry.loading = bitmap, natural, false
		if bitmap != nil {
			entry.bytes = visualBitmapBudget(bitmap.Size())
			cache.bytes += entry.bytes
		}
		cache.trim(visualImageCacheItems)
	}
	if win == nil {
		publish(key.decode(renderer))
	} else {
		cache.await(win)
		cache.active++
		go func() {
			bitmap, natural := key.decode(renderer)
			mygo.RunOnMain(func() {
				cache.active--
				publish(bitmap, natural)
				waiting := cache.waiting
				cache.waiting = nil
				for window := range waiting {
					if !window.IsDestroyed() {
						window.Invalidate()
					}
				}
			})
		}()
	}
	return entry
}

// Keep using a previous resolution while a resize or zoom decode is pending.
func (cache *visualImageCache) forDraw(app *workspaceWindow, key visualImageKey) *visualImageResource {
	if entry := cache.load(app, key); entry != nil && !entry.loading {
		return entry
	}
	var best *visualImageResource
	for candidate, entry := range cache.images {
		if candidate.vault == key.vault && candidate.first == key.first && candidate.fallback == key.fallback &&
			entry.bitmap != nil && (best == nil || entry.bytes > best.bytes) {
			best = entry
		}
	}
	if best != nil {
		best.used = cache.use
	}
	return best
}

func (cache *visualImageCache) invalidate(vault *workspace.Vault, changes vaultChanges) bool {
	removed := false
	for key, image := range cache.images {
		if key.vault == vault && (visualImagePathChanged(key.first, changes) || visualImagePathChanged(key.fallback, changes)) {
			cache.bytes -= image.bytes
			delete(cache.images, key)
			removed = true
		}
	}
	return removed
}

func visualImagePathChanged(relative string, changes vaultChanges) bool {
	if relative == "" {
		return false
	}
	if changes.full {
		return true
	}
	for _, file := range changes.paths {
		if strings.EqualFold(relative, file) {
			return true
		}
	}
	for _, dir := range changes.directories {
		if dir == "." {
			return true
		}
		for parent := path.Dir(relative); parent != "." && parent != "/"; parent = path.Dir(parent) {
			if strings.EqualFold(parent, dir) {
				return true
			}
		}
	}
	return false
}

func (cache *visualImageCache) await(win *mygo.Window) {
	if win == nil {
		return
	}
	if cache.waiting == nil {
		cache.waiting = make(map[*mygo.Window]struct{})
	}
	cache.waiting[win] = struct{}{}
}

func (cache *visualImageCache) trim(maxItems int) {
	for len(cache.images) > maxItems || cache.bytes > visualImageCacheBytes {
		var oldest visualImageKey
		var entry *visualImageResource
		for candidate, image := range cache.images {
			if !image.loading && (entry == nil || image.used < entry.used) {
				oldest, entry = candidate, image
			}
		}
		if entry == nil {
			return
		}
		cache.bytes -= entry.bytes
		delete(cache.images, oldest)
	}
}

// Account for the base RGBA bitmap and every mip level MyGo can generate.
func visualBitmapBudget(width, height int) int64 {
	var size int64
	for {
		size += int64(width) * int64(height) * 4
		if width == 1 && height == 1 {
			return size
		}
		width, height = (width+1)/2, (height+1)/2
	}
}
