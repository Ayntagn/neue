package ui

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path"
	"runtime"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
)

const previewStaticScheme = "cyberwriter-preview-static"

var previewStaticOrigin = func() string {
	if runtime.GOOS == "windows" {
		// WebView2 handles MyGo protocols at their mapped localhost origins.
		return "http://" + previewStaticScheme + ".localhost"
	}
	return previewStaticScheme + "://localhost"
}()

type previewStaticLocation struct {
	path, etag string
	size       int64
}

type previewStaticAsset struct {
	open     func() (io.ReadCloser, error)
	location func() (previewStaticLocation, error)
}

func newPreviewStaticAsset(name string, open func() (io.ReadCloser, error)) previewStaticAsset {
	return previewStaticAsset{open: open, location: sync.OnceValues(func() (previewStaticLocation, error) {
		reader, err := open()
		if err != nil {
			return previewStaticLocation{}, err
		}
		defer reader.Close()
		hash := sha256.New()
		size, err := io.Copy(hash, reader)
		if err != nil {
			return previewStaticLocation{}, err
		}
		digest := hex.EncodeToString(hash.Sum(nil))
		return previewStaticLocation{path: "/" + digest + "/" + name, etag: `"` + digest + `"`, size: size}, nil
	})}
}

// Only script digests and lengths are cached. Fonts use the existing preview
// font delivery, and private document resources retain their page grants.
var previewStaticAssets = func() map[string]previewStaticAsset {
	assets := make(map[string]previewStaticAsset)
	for name, bundle := range map[string][]byte{
		"mermaid.min.js": mermaidBundle, "vega.min.js": vegaBundle, "vega-lite.min.js": vegaLiteBundle,
		"vega-embed.min.js": vegaEmbedBundle, "d3-dsv.min.js": dsvBundle,
	} {
		assets[name] = newPreviewStaticAsset(name, func() (io.ReadCloser, error) {
			return gzip.NewReader(bytes.NewReader(bundle))
		})
	}
	assets["katex.min.js"] = newPreviewStaticAsset("katex.min.js", func() (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(katexJS)), nil
	})
	return assets
}()

func registerPreviewStaticProtocol() error {
	switch runtime.GOOS {
	case "darwin", "linux", "windows":
		return mygo.Protocol.HandleFunc(previewStaticScheme, servePreviewStaticAsset)
	default:
		return nil
	}
}

func previewStaticURL(name string) (string, error) {
	asset, ok := previewStaticAssets[name]
	if !ok {
		return "", fmt.Errorf("unknown preview script %q", name)
	}
	location, err := asset.location()
	if err != nil {
		return "", err
	}
	return previewStaticOrigin + location.path, nil
}

func servePreviewStaticAsset(w http.ResponseWriter, r *http.Request) {
	u := r.URL
	if (r.Method != http.MethodGet && r.Method != http.MethodHead) || u.Scheme != previewStaticScheme ||
		u.Host != "localhost" || u.User != nil || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	asset, ok := previewStaticAssets[path.Base(u.Path)]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	location, err := asset.location()
	if err != nil || u.Path != location.path {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	header := w.Header()
	header.Set("Content-Type", "text/javascript; charset=utf-8")
	header.Set("Cache-Control", "public, max-age=31536000, immutable")
	header.Set("ETag", location.etag)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Access-Control-Allow-Origin", "*")
	if r.Header.Get("If-None-Match") == location.etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	if r.Method == http.MethodHead {
		header.Set("Content-Length", strconv.FormatInt(location.size, 10))
		w.WriteHeader(http.StatusOK)
		return
	}
	reader, err := asset.open()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer reader.Close()
	header.Set("Content-Length", strconv.FormatInt(location.size, 10))
	_, _ = io.Copy(w, reader)
}

func previewStaticScriptPolicy(policy string) string {
	return strings.Replace(policy, "script-src ", "script-src "+previewStaticOrigin+" ", 1)
}
