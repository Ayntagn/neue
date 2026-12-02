package ui

import (
	"crypto/rand"
	"io"
	"net/http"
	"os"
	"runtime"
	"sync"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

const previewMediaScheme = "cyberwriter-preview-media"
const previewMediaOpenOrigin = "cyberwriter-open-media://attachment"

// WebView2 buffers responses from MyGo's intercepted localhost protocol.
const maxBufferedPreviewMediaBytes = 64 << 20

const (
	maxPreviewMediaBlobBytes  = 8 << 20
	maxPreviewMediaFrameBytes = 16 << 20
)

var previewMediaOrigin = func() string {
	if runtime.GOOS == "windows" {
		return "http://" + previewMediaScheme + ".localhost"
	}
	return previewMediaScheme + "://localhost"
}()

type previewMediaMode uint8

const (
	previewMediaOpenOnly previewMediaMode = iota
	previewMediaDirect
	previewMediaBlob
)

type previewMediaAsset struct {
	vault    *workspace.Vault
	relative string
	route    string
	info     workspace.PreviewMediaInfo
	mode     previewMediaMode
}

type previewMediaFrame struct {
	mode      previewMediaMode
	blobBytes int64
	previous  map[string]previewMediaAsset
	files     map[string]previewMediaAsset
	routes    map[string]previewMediaAsset
}

func newPreviewMediaFrame(previous map[string]previewMediaAsset) previewMediaFrame {
	frame := previewMediaFrame{previous: previous}
	if mygo.Protocol.IsHandled(previewMediaScheme) {
		frame.mode = previewMediaDirect
		if runtime.GOOS == "linux" {
			frame.mode = previewMediaBlob
		}
	}
	return frame
}

func (frame *previewMediaFrame) add(vault *workspace.Vault, relative string) (previewMediaAsset, bool) {
	if asset, ok := frame.files[relative]; ok {
		return asset, true
	}
	file, info, err := vault.OpenPreviewMedia(relative)
	if err != nil {
		return previewMediaAsset{}, false
	}
	file.Close()
	asset := frame.previous[relative]
	if asset.vault != vault || !asset.info.Same(info) {
		asset = previewMediaAsset{vault: vault, relative: relative, route: "/" + rand.Text(), info: info}
	}
	asset.mode = frame.admit(info.File.Size())
	if frame.files == nil {
		frame.files = make(map[string]previewMediaAsset)
		frame.routes = make(map[string]previewMediaAsset)
	}
	frame.files[relative] = asset
	frame.routes[asset.route] = asset
	return asset, true
}

func (frame *previewMediaFrame) admit(size int64) previewMediaMode {
	switch frame.mode {
	case previewMediaDirect:
		if runtime.GOOS != "windows" || size <= maxBufferedPreviewMediaBytes {
			return previewMediaDirect
		}
	case previewMediaBlob:
		if size > 0 && size <= maxPreviewMediaBlobBytes && size <= maxPreviewMediaFrameBytes-frame.blobBytes {
			frame.blobBytes += size
			return previewMediaBlob
		}
	}
	return previewMediaOpenOnly
}

func (asset previewMediaAsset) open() *os.File {
	file, info, err := asset.vault.OpenPreviewMedia(asset.relative)
	if err != nil {
		return nil
	}
	if !asset.info.Same(info) {
		file.Close()
		return nil
	}
	return file
}

type previewMediaRegistry struct {
	mu    sync.RWMutex
	pages map[*mygo.Page]map[string]previewMediaAsset
}

var livePreviewMedia = previewMediaRegistry{pages: make(map[*mygo.Page]map[string]previewMediaAsset)}

func registerPreviewMediaProtocol() error {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return mygo.Protocol.HandleFunc(previewMediaScheme, func(w http.ResponseWriter, r *http.Request) {
			livePreviewMedia.serve(w, r, mygo.CallerPage(r.Context()))
		})
	default:
		return nil
	}
}

func (registry *previewMediaRegistry) publish(page *mygo.Page, routes map[string]previewMediaAsset) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(routes) == 0 {
		delete(registry.pages, page)
	} else {
		registry.pages[page] = routes
	}
}

func (registry *previewMediaRegistry) asset(page *mygo.Page, route string) (previewMediaAsset, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	asset, ok := registry.pages[page][route]
	return asset, ok
}

func (registry *previewMediaRegistry) serve(w http.ResponseWriter, r *http.Request, page *mygo.Page) {
	origin := r.Header.Get("Origin")
	if page == nil || r.Method != http.MethodGet && r.Method != http.MethodHead ||
		r.URL.Scheme != previewMediaScheme || r.URL.Host != "localhost" || r.URL.User != nil ||
		r.URL.RawPath != "" || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.Fragment != "" ||
		origin != "null" && origin != "file://" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	asset, ok := registry.asset(page, r.URL.Path)
	if !ok || asset.mode == previewMediaOpenOnly {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	file := asset.open()
	if file == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	defer file.Close()
	info := asset.info.File
	w.Header().Set("Content-Type", asset.info.ContentType)
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Add("Vary", "Origin")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, info.Name(), info.ModTime(), io.NewSectionReader(file, 0, info.Size()))
}

func (p *workspacePreview) clearMediaResources() {
	if p.localMedia == nil {
		return
	}
	p.localMedia = nil
	if p.view != nil {
		livePreviewMedia.publish(p.view.Page(), nil)
	}
}
