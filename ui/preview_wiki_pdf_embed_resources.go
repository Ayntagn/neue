package ui

import (
	"crypto/rand"
	"net/http"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

const previewPDFEmbedScheme = "cyberwriter-pdf-embed"
const previewPDFEmbedBytes = 64 << 20
const previewPDFEmbedCount = 4

var previewPDFEmbedOrigin = func() string {
	if runtime.GOOS == "windows" {
		return "http://" + previewPDFEmbedScheme + ".localhost"
	}
	return previewPDFEmbedScheme + "://localhost"
}()

type previewPDFEmbedKey struct {
	vault    *workspace.Vault
	relative string
	page     int
}

type previewPDFEmbedAsset struct {
	key   previewPDFEmbedKey
	info  os.FileInfo
	route string
}

type previewPDFEmbedFrame struct {
	previous map[previewPDFEmbedKey]previewPDFEmbedAsset
	files    map[previewPDFEmbedKey]previewPDFEmbedAsset
	routes   map[string]previewPDFEmbedAsset
	bytes    int64
	count    int
}

func (frame *previewPDFEmbedFrame) add(vault *workspace.Vault, relative string, page int) string {
	if frame.count >= previewPDFEmbedCount {
		return ""
	}
	key := previewPDFEmbedKey{vault, relative, page}
	asset, exists := frame.files[key]
	if !exists {
		info, err := vault.StatEntry(relative)
		if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > previewPDFEmbedBytes-frame.bytes {
			return ""
		}
		asset = frame.previous[key]
		if asset.route == "" || asset.info.Size() != info.Size() || !asset.info.ModTime().Equal(info.ModTime()) || !os.SameFile(asset.info, info) {
			asset = previewPDFEmbedAsset{key: key, info: info, route: "/" + rand.Text()}
		}
	}
	if asset.info.Size() > previewPDFEmbedBytes-frame.bytes {
		return ""
	}
	if frame.files == nil {
		frame.files = make(map[previewPDFEmbedKey]previewPDFEmbedAsset)
		frame.routes = make(map[string]previewPDFEmbedAsset)
	}
	frame.files[key] = asset
	frame.routes[asset.route] = asset
	frame.bytes += asset.info.Size()
	frame.count++
	return previewPDFEmbedOrigin + asset.route
}

type previewPDFEmbedRegistry struct {
	mu    sync.RWMutex
	pages map[*mygo.Page]map[string]previewPDFEmbedAsset
}

var livePreviewPDFEmbeds = previewPDFEmbedRegistry{pages: make(map[*mygo.Page]map[string]previewPDFEmbedAsset)}

func registerPreviewPDFEmbedProtocol() error {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return mygo.Protocol.HandleFunc(previewPDFEmbedScheme, func(w http.ResponseWriter, r *http.Request) {
			livePreviewPDFEmbeds.serve(w, r, mygo.CallerPage(r.Context()))
		})
	default:
		return nil
	}
}

func (registry *previewPDFEmbedRegistry) publish(page *mygo.Page, routes map[string]previewPDFEmbedAsset) {
	registry.mu.Lock()
	defer registry.mu.Unlock()
	if len(routes) == 0 {
		delete(registry.pages, page)
	} else {
		registry.pages[page] = routes
	}
}

func (registry *previewPDFEmbedRegistry) asset(owner *mygo.Page, route string) (previewPDFEmbedAsset, bool) {
	registry.mu.RLock()
	defer registry.mu.RUnlock()
	asset, ok := registry.pages[owner][route]
	return asset, ok
}

func (registry *previewPDFEmbedRegistry) allowLegacyFrameNavigation(owner *mygo.Page, raw string) bool {
	// Older WebKitGTK versions report subframe navigations as main-frame
	// navigations. Only an already-authorized embed URL can pass that check.
	if runtime.GOOS != "linux" {
		return false
	}
	route, ok := strings.CutPrefix(raw, previewPDFEmbedOrigin)
	if !ok {
		return false
	}
	_, ok = registry.asset(owner, route)
	return ok
}

func (registry *previewPDFEmbedRegistry) serve(w http.ResponseWriter, r *http.Request, owner *mygo.Page) {
	if owner == nil || r.Method != http.MethodGet || r.URL.Host != "localhost" || r.URL.RawQuery != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	asset, ok := registry.asset(owner, r.URL.Path)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	key := asset.key
	data, err := key.vault.ReadVaultPDFLimit(key.relative, asset.info.Size())
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_ = writeWorkspacePDFPage(r.Context(), w, path.Base(key.relative), data, key.page)
}

func (p *workspacePreview) clearWikiPDFEmbeds() {
	if p.localPDFEmbeds != nil {
		p.localPDFEmbeds = nil
		if p.view != nil {
			livePreviewPDFEmbeds.publish(p.view.Page(), nil)
		}
	}
}
