package ui

import (
	_ "embed"
	"fmt"
	"html"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

func (m *previewMarkup) writeWikiMediaEmbed(link vaultindex.Wikilink) bool {
	res := m.resources
	if m.standalone != htmlInApp || res == nil || res.media == nil || !workspace.IsPreviewMediaPath(link.Target) {
		return false
	}
	for _, relative := range previewWikiAttachmentCandidates(m.relative, link.Target, res.wikiMedia) {
		asset, ok := res.media.add(res.vault, relative)
		if !ok {
			continue
		}
		label := link.Label
		if label == link.Target || parsePreviewImageSize(label).width > 0 {
			label = path.Base(relative)
		}
		label = html.EscapeString(label)
		tag, _, _ := strings.Cut(asset.info.ContentType, "/")
		m.out.WriteString(`<span class="wiki-media"`)
		if asset.mode == previewMediaBlob {
			fmt.Fprintf(&m.out, ` data-preview-media-route="%s" data-preview-media-size="%d" data-preview-media-kind="%s" data-preview-media-label="%s"`,
				asset.route, asset.info.File.Size(), tag, label)
		}
		m.out.WriteByte('>')
		switch asset.mode {
		case previewMediaDirect:
			fmt.Fprintf(&m.out, `<%s src="%s" controls preload="metadata" crossorigin="anonymous" aria-label="%s"></%s>`,
				tag, previewMediaOrigin+asset.route, label, tag)
		case previewMediaBlob:
			fmt.Fprintf(&m.out, `<button type="button" data-preview-media-load aria-label="Load %s in preview">Load in preview</button><small role="status" hidden></small>`, label)
		}
		fmt.Fprintf(&m.out, `<a href="%s">Open %s</a></span>`, previewMediaOpenOrigin+asset.route, label)
		return true
	}
	return false
}

func (p *workspacePreview) handleMediaNavigation(app *workspaceWindow, view *previewViewport, target string) bool {
	route, ok := strings.CutPrefix(target, previewMediaOpenOrigin)
	if !ok || !strings.HasPrefix(route, "/") {
		return false
	}
	win, tab, document := app.win, p.tab, p.document
	win.Update(func() {
		if win.IsDestroyed() || view.IsDestroyed() || p.view != view || !p.ready || p.document != document ||
			app.workspaceTab != tab || p.draft != app.draft || p.path != app.document.Path || app.previewDocumentType() != documentMarkdown {
			return
		}
		asset, ok := livePreviewMedia.asset(view.Page(), route)
		if !ok || app.previewOrigin().vault != asset.vault {
			return
		}
		file := asset.open()
		if file == nil {
			app.problem = fmt.Sprintf("Could not open %q. The media file changed on disk.", asset.relative)
			return
		}
		defer file.Close()
		absolute := filepath.Join(asset.vault.RootPath(), filepath.FromSlash(asset.relative))
		if err := mygo.Shell.OpenPath(absolute); err != nil {
			app.problem = fmt.Sprintf("Could not open %q. %v", asset.relative, err)
		}
	})
	return true
}

const previewWikiMediaCSS = `
  .wiki-media { display: inline-grid; gap: .3em; max-width: 100%; vertical-align: middle; }
  .wiki-media :is(audio, video) { display: block; max-width: 100%; }
`

func previewMediaContentPolicy(policy string) string {
	if runtime.GOOS == "linux" {
		policy = strings.Replace(policy, "media-src data:", "media-src data: blob:", 1)
		return strings.Replace(policy, "connect-src https: http: data:", "connect-src https: http: data: "+previewMediaScheme+":", 1)
	}
	return strings.Replace(policy, "media-src data:", "media-src data: "+previewMediaOrigin, 1)
}

//go:embed preview_media.js
var previewMediaJS string

func previewMediaPreload() string {
	if runtime.GOOS != "linux" {
		return "\n  function syncBufferedPreviewMedia() {}\n"
	}
	return "\n  const previewMediaFetchOrigin = " + strconv.Quote(previewMediaOrigin) + ";\n" + previewMediaJS
}
