package ui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"image/png"
	"strconv"
	"strings"
	"sync"
	"time"
	"weak"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

const svgPreviewMaxSide = 2048
const svgPreviewMaxPixels = 2 << 20
const svgPreviewMaxPNG = 12 << 20
const svgPreviewIdle = 2 * time.Second

var errSVGPreviewUnavailable = errors.New("SVG preview requires an available WebView")

// Each workspace shares one serial SVG renderer among its native views. The
// page closes between bursts, and only views that use a bitmap keep it alive.
type workspaceSVGPreview struct {
	parent *mygo.Window
	ctx    context.Context
	cancel context.CancelFunc
	start  sync.Once
	jobs   chan svgPreviewJob
}

type svgPreviewJob struct {
	vault    *workspace.Vault
	relative string
	track    bool
	done     chan svgPreviewResult
}

type svgPreviewResult struct {
	bitmap  *mygoui.Bitmap
	version nativeImageVersion
	err     error
}

type svgPreviewCacheEntry struct {
	bitmap weak.Pointer[mygoui.Bitmap]
	used   uint64
}

func newWorkspaceSVGPreview(parent *mygo.Window) *workspaceSVGPreview {
	ctx, cancel := context.WithCancel(context.Background())
	return &workspaceSVGPreview{parent: parent, ctx: ctx, cancel: cancel, jobs: make(chan svgPreviewJob)}
}

func (r *workspaceSVGPreview) load(vault *workspace.Vault, relative string, track bool) (*mygoui.Bitmap, nativeImageVersion, error) {
	if r == nil || r.parent.IsDestroyed() {
		var version nativeImageVersion
		if track {
			version = nativeImageStatus(vault, relative)
		}
		return nil, version, errSVGPreviewUnavailable
	}
	r.start.Do(func() { go r.run() })
	job := svgPreviewJob{vault: vault, relative: relative, track: track, done: make(chan svgPreviewResult, 1)}
	select {
	case <-r.ctx.Done():
		return nil, nativeImageVersion{}, r.ctx.Err()
	case r.jobs <- job:
	}
	select {
	case <-r.ctx.Done():
		return nil, nativeImageVersion{}, r.ctx.Err()
	case result := <-job.done:
		return result.bitmap, result.version, result.err
	}
}

func (r *workspaceSVGPreview) run() {
	var window *mygo.Window
	closePage := func() {
		if window != nil {
			window.Destroy()
			window = nil
		}
	}
	defer closePage()
	idle := time.NewTimer(svgPreviewIdle)
	defer idle.Stop()
	cache := make(map[[sha256.Size]byte]svgPreviewCacheEntry)
	var use uint64
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-idle.C:
			closePage()
		case job := <-r.jobs:
			if r.ctx.Err() != nil {
				return
			}
			data, mime, version, err := readNativePreviewImage(job.vault, job.relative, job.track)
			if err == nil && mime != "image/svg+xml" {
				err = errors.New("preview file is not SVG")
			}
			if err != nil {
				job.done <- svgPreviewResult{version: version, err: err}
				continue
			}
			use++
			key := version.digest
			entry := cache[key]
			if bitmap := entry.bitmap.Value(); bitmap != nil {
				entry.used = use
				cache[key] = entry
				job.done <- svgPreviewResult{bitmap: bitmap, version: version}
				continue
			}
			bitmap, err := r.rasterize(&window, data)
			if err != nil {
				closePage()
				job.done <- svgPreviewResult{version: version, err: err}
				continue
			}
			cache[key] = svgPreviewCacheEntry{bitmap: weak.Make(bitmap), used: use}
			if len(cache) > 64 {
				var oldest [sha256.Size]byte
				minimum := use + 1
				for candidate, cached := range cache {
					if cached.used < minimum {
						oldest, minimum = candidate, cached.used
					}
				}
				delete(cache, oldest)
			}
			idle.Reset(svgPreviewIdle)
			job.done <- svgPreviewResult{bitmap: bitmap, version: version}
		}
	}
}

func (r *workspaceSVGPreview) rasterize(window **mygo.Window, data []byte) (*mygoui.Bitmap, error) {
	ctx, cancel := context.WithTimeout(r.ctx, 6*time.Second)
	defer cancel()
	if *window == nil || (*window).IsDestroyed() {
		if r.parent.IsDestroyed() || !mygo.WebViewAvailable() {
			return nil, errSVGPreviewUnavailable
		}
		*window = mygo.NewWindow(mygo.WindowOptions{
			Title: "SVG renderer", Parent: r.parent, Hidden: true, SkipTaskbar: true, Frameless: true,
			UseContentSize: true, Width: 100, Height: 100,
			Page: mygo.PageOptions{Session: mygo.NewEphemeralSession(), Untrusted: true,
				DevTools: mygo.DevToolsDisabled, BackgroundThrottling: mygo.ThrottlingOff},
		})
		select {
		case ready := <-loadWorkspaceRendererPage(*window, svgPreviewPage):
			if !ready {
				return nil, errSVGPreviewUnavailable
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	value, err := (*window).Page().EvalContext(ctx, svgPreviewScript(data))
	if err != nil {
		return nil, err
	}
	return decodeSVGPreview(value)
}

func decodeSVGPreview(value any) (*mygoui.Bitmap, error) {
	address, _ := value.(string)
	encoded, pngData := strings.CutPrefix(address, "data:image/png;base64,")
	if !pngData || len(encoded) > base64.StdEncoding.EncodedLen(svgPreviewMaxPNG) {
		return nil, errors.New("invalid SVG preview PNG")
	}
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > svgPreviewMaxSide ||
		config.Height > svgPreviewMaxSide || config.Width*config.Height > svgPreviewMaxPixels {
		return nil, errors.New("invalid SVG preview dimensions")
	}
	bitmap, _, err := mygoui.DecodeDisplayBitmap(data, nil, nil)
	return bitmap, err
}

const svgPreviewPage = `<!doctype html><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; base-uri 'none'; form-action 'none'">`

func svgPreviewScript(data []byte) string {
	return `const image = new Image();
image.src = "data:image/svg+xml;base64,` + base64.StdEncoding.EncodeToString(data) + `";
await image.decode();
const width = image.naturalWidth, height = image.naturalHeight;
if (!(width > 0 && height > 0)) throw new Error("SVG image has no dimensions");
const side = ` + strconv.Itoa(svgPreviewMaxSide) + `, pixels = ` + strconv.Itoa(svgPreviewMaxPixels) + `;
const scale = Math.min(1, side / width, side / height, Math.sqrt(pixels / (width * height)));
const canvas = document.createElement("canvas");
canvas.width = Math.max(1, Math.floor(width * scale));
canvas.height = Math.max(1, Math.floor(height * scale));
canvas.getContext("2d").drawImage(image, 0, 0, canvas.width, canvas.height);
return canvas.toDataURL("image/png");`
}
