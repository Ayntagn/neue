package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewStaticAssetsServeOnlyImmutableBuildAssets(t *testing.T) {
	send := func(method, path, etag string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, previewStaticScheme+"://localhost"+path, nil)
		req.Header.Set("Origin", "null")
		req.Header.Set("If-None-Match", etag)
		res := httptest.NewRecorder()
		servePreviewStaticAsset(res, req)
		return res
	}
	for name := range previewStaticAssets {
		t.Run(name, func(t *testing.T) {
			url, err := previewStaticURL(name)
			if err != nil {
				t.Fatal(err)
			}
			path := strings.TrimPrefix(url, previewStaticOrigin)
			res := send(http.MethodGet, path, "")
			digest := sha256.Sum256(res.Body.Bytes())
			contentHash := hex.EncodeToString(digest[:])
			if res.Code != http.StatusOK || path != "/"+contentHash+"/"+name ||
				res.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
				res.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" ||
				res.Header().Get("Access-Control-Allow-Origin") != "*" ||
				res.Header().Get("Content-Length") != strconv.Itoa(res.Body.Len()) {
				t.Fatalf("invalid immutable response status %d, headers %v, route %q", res.Code, res.Header(), path)
			}
			head := send(http.MethodHead, path, "")
			warm := send(http.MethodGet, path, res.Header().Get("ETag"))
			if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Length") != res.Header().Get("Content-Length") ||
				warm.Code != http.StatusNotModified || warm.Body.Len() != 0 || warm.Header().Get("ETag") != res.Header().Get("ETag") {
				t.Fatal("metadata-only asset request did not preserve the immutable representation")
			}
			for _, wrong := range []string{"/x/" + name, path + "?private", "/" + contentHash + "/Note.md", "/" + contentHash + "/MapleMono-Regular.ttf"} {
				if response := send(http.MethodGet, wrong, ""); response.Code != http.StatusNotFound {
					t.Fatalf("non-catalog route %q returned %d", wrong, response.Code)
				}
			}
			if response := send(http.MethodPost, path, ""); response.Code != http.StatusNotFound {
				t.Fatal("the public asset channel accepted a write")
			}
		})
	}
}

func TestPreviewLoaderScriptsParseWithoutEvalRetry(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to parse the generated JavaScript")
	}
	const parse = `const vm = require("node:vm"), fs = require("node:fs");
const source = fs.readFileSync(0, "utf8");
try {
  new vm.Script(process.argv[1] === "preload" ? source : "(async () => { return await (\n" + source + "\n); })");
} catch (error) {
  process.stderr.write(error.name + ": " + error.message);
  process.exitCode = 1;
}`
	for name, loader := range map[string]func() (string, error){
		"Mermaid/embedded": mermaidLoader, "Mermaid/protocol": mermaidProtocolLoader,
		"Vega/embedded": vegaLoader, "Vega/protocol": vegaProtocolLoader,
		"Math/embedded": previewMathLoader, "Math/protocol": previewMathProtocolLoader,
		"PDF/embedded": pdfPaperLoader,
		"preload":      func() (string, error) { return workspacePreviewScript, nil },
	} {
		t.Run(name, func(t *testing.T) {
			script, err := loader()
			if err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command(node, "-e", parse, name)
			cmd.Stdin = strings.NewReader(script)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("invalid JavaScript in MyGo's expression wrapping: %v (%s)", err, output)
			}
		})
	}
}

func TestPreviewProtocolLoaderReusesInstalledLibraries(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is needed to evaluate the generated JavaScript")
	}
	script, err := vegaProtocolLoader()
	if err != nil {
		t.Fatal(err)
	}
	const check = `const assert = require("node:assert/strict"), vm = require("node:vm"), fs = require("node:fs");
const source = fs.readFileSync(0, "utf8");
const window = new EventTarget();
const requests = [];
let ready = 0;
window.addEventListener("cyberwriter:vega-ready", () => ready++);
const installs = {
  "vega.min.js": () => { window.vega = { parse() {} }; },
  "vega-lite.min.js": () => { window.vegaLite = { compile() {} }; },
  "vega-embed.min.js": () => { window.vegaEmbed = () => {}; },
  "d3-dsv.min.js": () => { window.d3 = { dsvFormat() {} }; },
};
const document = {
  createElement: () => ({ remove() {} }),
  head: { append(script) {
    const name = script.src.split("/").pop();
    requests.push(name);
    queueMicrotask(() => { installs[name](); script.onload(); });
  } },
};
const context = vm.createContext({ window, document, Event, setTimeout, clearTimeout });
(async () => {
  assert.deepEqual(await Promise.all([
    vm.runInContext(source, context), vm.runInContext(source, context),
  ]), [true, true]);
  assert.deepEqual(requests, Object.keys(installs));
  assert.equal(ready, 2);
  assert.equal(await vm.runInContext(source, context), true);
  assert.equal(requests.length, 4);
  assert.equal(ready, 3);
})().catch(error => { process.stderr.write(String(error)); process.exitCode = 1; });`
	cmd := exec.Command(node, "-e", check)
	cmd.Stdin = strings.NewReader(script)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("protocol loader did not reuse its installed libraries: %v (%s)", err, output)
	}
}

func TestPreviewTabUnlinkAndSourceModeClearDocumentReferences(t *testing.T) {
	tab := &workspaceTab{draft: editor.NewBuffer("draft")}
	key := previewBlockKey{kind: parser.Paragraph, source: "draft"}
	app := workspaceWindow{tabs: []*workspaceTab{tab}, previewPane: workspacePreview{
		tab: tab, draft: tab.draft, parsed: parser.New(livePreviewExtensions), path: "Closed.md", source: "draft",
		spacingCache:   previewSpacingCache{draft: tab.draft},
		codeCopies:     previewCodeCopies{blocks: []string{"draft"}},
		renderCache:    previewRenderCache{blocks: map[previewBlockKey]previewRenderPiece{key: {}}},
		scrollLines:    []int{1},
		localImages:    map[string]previewLocalImage{"image": {}},
		localCharts:    map[previewChartAssetKey]previewChartAsset{{path: "chart"}: {}},
		localPDFEmbeds: make(map[previewPDFEmbedKey]previewPDFEmbedAsset),
		localMedia:     make(map[string]previewMediaAsset),
	}}
	p := &app.previewPane
	p.transport.commit(1, 1, []previewTransportBlock{makePreviewTransportBlock("<p>" + strings.Repeat("draft", minPreviewTransportBytes/5) + "</p>")})
	p.detachMarkdown(true)
	if p.tab != nil || p.draft != nil || p.parsed != nil || p.source != "" || p.path != "" ||
		p.spacingCache.draft != nil || p.codeCopies.blocks != nil || p.renderCache.blocks != nil ||
		p.transport.blocks != nil || p.scrollLines != nil || p.localImages != nil || p.localCharts != nil ||
		p.localPDFEmbeds != nil || p.localMedia != nil {
		t.Fatal("hiding the preview retained document data or private asset routes")
	}
	if p.resumeTab.Value() != tab || p.resumeDraft.Value() != tab.draft {
		t.Fatal("the same buffer should be able to resume its preview position")
	}
	app.unlinkTab(0)
	if p.resumeTab.Value() != nil || p.resumeDraft.Value() != nil {
		t.Fatal("closing the tab kept its preview position")
	}
}

func BenchmarkPreviewMermaidEvalLoader(b *testing.B) {
	script, err := mermaidProtocolLoader()
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := mermaidProtocolLoader(); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportMetric(float64(len(script)), "loader-B")
}
