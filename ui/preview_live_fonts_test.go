// spec: FEAT-001. Live Preview reads its bundled editor font without exposing document assets.
package ui

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/egoist/mygo"
)

func TestPreviewFontAssetsRequireGrantForCurrentPage(t *testing.T) {
	owner, other := &mygo.Page{}, &mygo.Page{}
	data, err := bundledSourceFont("MapleMono-Regular")
	if err != nil {
		t.Fatal(err)
	}
	token, ok := previewFontAssets.AddBytes(owner, previewFontAssetMIME, data)
	if !ok {
		t.Fatal("register bundled font bytes")
	}
	fonts := previewLiveFonts{page: owner, grants: []string{token}}
	defer fonts.clear()
	call := func(page *mygo.Page, path, origin, method string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, localAssetOrigin+path, nil)
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		serveLocalAsset(rec, req, page)
		return rec
	}
	path := previewFontAssetPath + token
	got := call(owner, path, "", http.MethodGet)
	if got.Code != http.StatusOK || got.Header().Get("Content-Type") != previewFontAssetMIME ||
		got.Header().Get("Access-Control-Allow-Origin") != "null" || !bytes.Equal(got.Body.Bytes(), data) {
		t.Fatalf("WKWebView font request = %d, %d bytes", got.Code, got.Body.Len())
	}
	for _, denied := range []*httptest.ResponseRecorder{
		call(other, path, "", http.MethodGet),
		call(owner, path, "https://example.invalid", http.MethodGet),
		call(owner, path, "", http.MethodPost),
		call(owner, "/"+token, "null", http.MethodGet),
	} {
		if denied.Code != http.StatusNotFound {
			t.Fatalf("unexpected font access = %d", denied.Code)
		}
	}
	fonts.clear()
	if got := call(owner, path, "", http.MethodGet); got.Code != http.StatusNotFound {
		t.Fatalf("font outlived its theme or page = %d", got.Code)
	}
}
