package ui

import (
	_ "embed"
	"encoding/json"
	"maps"
	"net/url"
	"path"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

const vegaBlockMarker = " data-vega-preview>"
const vegaScriptHashes = "'sha256-Rj89tqQLIOl0e07TjzftCt1QiDj5FBsc+DZnhLB7MMg=' " +
	"'sha256-WMJzWOJvLTGc9i9FvBekyDYvCGRQAd8uyNNB7uQJfH8=' " +
	"'sha256-EtAqz74+xZ75o33UgiouBOKWG1u7Zxu+Zh0iIXFbmdo=' " +
	"'sha256-IrzYc2a3nTkfvgAyowm/WKmIGdVCMCcccPtz+Y2y6VI='"

//go:embed webassets/vega/vega.min.js.gz
var vegaBundle []byte

//go:embed webassets/vega/vega-lite.min.js.gz
var vegaLiteBundle []byte

//go:embed webassets/vega/vega-embed.min.js.gz
var vegaEmbedBundle []byte

//go:embed webassets/vega/d3-dsv.min.js.gz
var dsvBundle []byte

//go:embed preview_vega.js
var previewVegaJS string

const previewVegaCSS = `
  [data-vega-preview] { width: 100%; overflow-x: auto; }
  [data-vega-preview] > .vega-stage { display: block; width: 100%; }
  .vega-source { display: block; white-space: pre-wrap; }
  :is([data-vega-done="rendered"], [data-vega-done="error"]) > .vega-source { display: none; }
  pre.vega-error { color: #e06c75; white-space: pre-wrap; font-size: .85em; margin: 0; padding: 0; background: transparent; }
`

const vegaPresent = `typeof window.vegaEmbed === "function" && typeof window.vega?.parse === "function" && typeof window.vegaLite?.compile === "function" && typeof window.d3?.dsvFormat === "function"`
const vegaReadyEvent = "cyberwriter:vega-ready"

var vegaLoader = previewAssetLoader(vegaPresent, vegaReadyEvent, vegaBundle, vegaLiteBundle, vegaEmbedBundle, dsvBundle)

func vegaProtocolLoader() (string, error) {
	return previewProtocolLoader(vegaPresent, vegaReadyEvent, "", "vega.min.js", "vega-lite.min.js", "vega-embed.min.js", "d3-dsv.min.js")
}

type chartDataReference struct {
	note string
	path string
}

type chartDataBinding struct {
	workspace.ChartDataFile
	aliases []string
}

type previewChartFiles struct {
	vault      *workspace.Vault
	references map[chartDataReference]chartDataBinding
	versions   map[string]string
}

func (files *previewChartFiles) changed() bool {
	if files != nil {
		for reference, file := range files.references {
			if files.vault.ChartDataChanged(file.ChartDataFile, reference.note, reference.path) {
				return true
			}
		}
		for path, version := range files.versions {
			if version != files.vault.IndexedTextVersion(path) {
				return true
			}
		}
	}
	return false
}

func (files *previewChartFiles) affected(changes vaultChanges) bool {
	if files == nil || len(files.references) == 0 {
		return false
	}
	if changes.full {
		return true
	}
	for reference, file := range files.references {
		for _, changed := range changes.paths {
			if workspace.ChartDataAffected(reference.note, reference.path, file.Path, changed, false, file.aliases...) {
				return true
			}
		}
		for _, changed := range changes.directories {
			if workspace.ChartDataAffected(reference.note, reference.path, file.Path, changed, true, file.aliases...) {
				return true
			}
		}
		if changes.poll && files.vault.ChartDataVersionChanged(file.ChartDataFile, reference.note, reference.path) {
			return true
		}
		// A chained alias can be retargeted by an event at an intermediate
		// path, and a missing alias may become resolvable on a directory event.
		if changes.hasPaths() && (len(file.aliases) != 0 || file.Path == "" && len(changes.directories) != 0) &&
			!slices.Equal(file.aliases, files.vault.ChartDataWatchAliases(reference.note, reference.path)) {
			return true
		}
	}
	if changes.poll {
		for path, version := range files.versions {
			if version != files.vault.IndexedTextVersion(path) {
				return true
			}
		}
	}
	return false
}

// The two preview surfaces share the Vault's stream, including for documents
// opened individually outside the mounted sidebar.
type vaultChartSubscription struct {
	group    *vaultWatchGroup
	owner    *workspaceWindow
	vault    *workspace.Vault
	onChange func(vaultChanges)
}

func (app *workspaceWindow) subscribeToVaultCharts(vault *workspace.Vault, onChange func(vaultChanges)) *vaultChartSubscription {
	if app.application == nil || vault == nil {
		return nil
	}
	root := normalizedVaultEmbeddingOfferPath(vault.RootPath())
	identity, err := vault.RootInfo()
	if root == "" || err != nil {
		return nil
	}
	group := app.application.vaultObservers.retain(root, identity)
	sub := &vaultChartSubscription{group: group, owner: app, vault: vault, onChange: onChange}
	group.charts[sub] = struct{}{}
	if app.chartSubscriptions == nil {
		app.chartSubscriptions = make(map[*vaultChartSubscription]struct{})
	}
	app.chartSubscriptions[sub] = struct{}{}
	return sub
}

func (sub *vaultChartSubscription) close() {
	if sub == nil || sub.group == nil {
		return
	}
	delete(sub.owner.chartSubscriptions, sub)
	delete(sub.group.charts, sub)
	sub.group.release()
	*sub = vaultChartSubscription{}
}

func (app *workspaceWindow) closeVaultChartSubscriptions() {
	for sub := range app.chartSubscriptions {
		sub.close()
	}
}

func (group *vaultWatchGroup) notifyCharts(changes vaultChanges) {
	if changes.empty() {
		return
	}
	for sub := range group.charts {
		sub.onChange(changes)
	}
}

func (p *workspacePreview) watchChartFiles(app *workspaceWindow, files *previewChartFiles) {
	p.chartFiles = files
	if p.chartWatch != nil && (files == nil || p.chartWatch.vault != files.vault) {
		p.chartWatch.close()
		p.chartWatch = nil
	}
	if files != nil && p.chartWatch == nil {
		p.chartWatch = app.subscribeToVaultCharts(files.vault, func(changes vaultChanges) {
			if !p.chartFiles.affected(changes) {
				return
			}
			p.chartFiles = nil
			p.refreshPending = true
			if app.win != nil && !app.win.IsDestroyed() && p.tab == app.workspaceTab && p.path == app.document.Path {
				app.win.Invalidate()
			}
		})
	}
}

type previewChartAssetKey struct{ path, kind, property string }
type previewChartAsset struct{ source, token string }

type previewChartAssetFrame struct {
	page              *mygo.Page
	previous, current map[previewChartAssetKey]previewChartAsset
}

func (frame *previewChartAssetFrame) reuse(key previewChartAssetKey, source string) string {
	if asset, ok := frame.current[key]; ok {
		return asset.token
	}
	if asset, ok := frame.previous[key]; ok && asset.source == source {
		frame.keep(key, asset)
		return asset.token
	}
	return ""
}

func (frame *previewChartAssetFrame) add(key previewChartAssetKey, source, text, mime string) string {
	if token, ok := pageLocalAssets.AddText(frame.page, mime, text); ok {
		frame.keep(key, previewChartAsset{source: source, token: token})
		return token
	}
	return ""
}

func (frame *previewChartAssetFrame) keep(key previewChartAssetKey, asset previewChartAsset) {
	if frame.current == nil {
		frame.current = make(map[previewChartAssetKey]previewChartAsset)
	}
	frame.current[key] = asset
}

func (frame *previewChartAssetFrame) publish() map[previewChartAssetKey]previewChartAsset {
	for key, prev := range frame.previous {
		if frame.current[key].token != prev.token {
			pageLocalAssets.Revoke(frame.page, prev.token)
		}
	}
	return frame.current
}

// Vega receives a prepared copy of the spec. The source buffer and file stay intact.
func (m *previewMarkup) preparedVega(source, mode string) string {
	if m.resources == nil || !strings.Contains(source, `"url"`) {
		return source
	}
	spec, ok := decodeVegaJSON(source).(map[string]any)
	if !ok {
		return source
	}
	schema, _ := spec["$schema"].(string)
	switch {
	case strings.Contains(schema, "vega-lite"):
		mode = "vega-lite"
	case strings.Contains(schema, "/vega/"):
		mode = "vega"
	}
	if m.prepareVegaSources(spec, mode == "vega-lite") {
		if prepared, err := json.Marshal(spec); err == nil {
			return string(prepared)
		}
	}
	return source
}

func decodeVegaJSON(source string) any {
	if !json.Valid([]byte(source)) {
		return nil
	}
	decoder := json.NewDecoder(strings.NewReader(source))
	decoder.UseNumber()
	var value any
	_ = decoder.Decode(&value)
	return value
}

func (m *previewMarkup) prepareVegaSources(value any, lite bool) bool {
	changed := false
	switch value := value.(type) {
	case map[string]any:
		for _, key := range slices.Sorted(maps.Keys(value)) {
			child := value[key]
			if key == "values" {
				continue
			}
			if key == "data" {
				switch datasets := child.(type) {
				case map[string]any:
					changed = m.prepareVegaFile(datasets, lite) || changed
				case []any:
					for _, item := range datasets {
						if data, ok := item.(map[string]any); ok {
							changed = m.prepareVegaFile(data, lite) || changed
						}
					}
				}
			}
			changed = m.prepareVegaSources(child, lite) || changed
		}
	case []any:
		for _, child := range value {
			changed = m.prepareVegaSources(child, lite) || changed
		}
	}
	return changed
}

func (m *previewMarkup) prepareVegaFile(data map[string]any, lite bool) bool {
	raw, ok := data["url"].(string)
	if !ok {
		return false
	}
	target, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || target.Scheme != "" || target.Host != "" || target.Path == "" || path.IsAbs(target.Path) {
		return false
	}
	res := m.resources
	if res.chartFiles == nil {
		res.chartFiles = &previewChartFiles{vault: res.vault, references: make(map[chartDataReference]chartDataBinding)}
		res.chartContents = make(map[string]string)
	}
	reference := chartDataReference{note: m.relative, path: target.Path}
	binding, known := res.chartFiles.references[reference]
	if !known && res.previousChartFiles != nil && res.previousChartFiles.vault == res.vault {
		binding, known = res.previousChartFiles.references[reference]
	}
	if !known {
		binding = chartDataBinding{
			ChartDataFile: res.vault.FindChartData(reference.note, reference.path),
			aliases:       res.vault.ChartDataWatchAliases(reference.note, reference.path),
		}
	}
	res.chartFiles.references[reference] = binding
	file := binding.ChartDataFile
	if file.Path == "" {
		return false
	}
	format, _ := data["format"].(map[string]any)
	kind, _ := format["type"].(string)
	if kind == "" {
		kind = strings.TrimPrefix(path.Ext(file.Path), ".")
	}
	kind = strings.ToLower(kind)
	if kind != "" && kind != "json" && kind != "csv" && kind != "tsv" {
		return false
	}
	text, cached := res.chartContents[file.Path]
	if !cached {
		if version := res.vault.IndexedTextVersion(file.Path); version != "" {
			if res.chartFiles.versions == nil {
				res.chartFiles.versions = make(map[string]string)
			}
			res.chartFiles.versions[file.Path] = version
		}
		text, err = res.vault.ReadChartData(file, min(res.chartBytesRemaining, 4<<20))
		if err != nil {
			return false
		}
		res.chartBytesRemaining -= int64(len(text))
		res.chartContents[file.Path] = text
	}
	delimited := kind == "csv" || kind == "tsv"
	property, _ := format["property"].(string)
	key := previewChartAssetKey{path: file.Path, kind: kind}
	if !delimited {
		key.property = property
	}
	var token string
	scoped := res.chartAssets != nil && len(text) >= localAssetThreshold
	if scoped {
		token = res.chartAssets.reuse(key, text)
	}
	var value any = text
	if token == "" && !delimited {
		value = decodeVegaJSON(text)
		if property != "" {
			object, _ := value.(map[string]any)
			value = object[property]
		}
		if value == nil {
			return false
		}
	}
	if scoped && token == "" {
		if delimited {
			token = res.chartAssets.add(key, text, text, "text/plain; charset=utf-8")
		} else if encoded, err := json.Marshal(value); err == nil && len(encoded) >= localAssetThreshold {
			token = res.chartAssets.add(key, text, string(encoded), "application/json")
		}
	}
	if delimited {
		if format == nil {
			format = map[string]any{"type": kind}
			if lite {
				format["parse"] = "auto"
			}
		}
		data["format"] = format
	} else {
		delete(data, "format")
	}
	if token != "" {
		data["url"] = localAssetOrigin + "/" + token
		delete(data, "values")
	} else {
		data["values"] = value
		delete(data, "url")
	}
	return true
}
