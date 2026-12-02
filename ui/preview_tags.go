package ui

import (
	"fmt"
	"html"
	"net/url"
	"strings"

	"cyberwriter/internal/core/vaultindex"
)

const previewTagScheme = "cyberwriter-tag"

func (m *previewMarkup) writePreviewProse(raw string, tags bool) {
	start := 0
	if tags {
		for tag := range vaultindex.InlineTags(raw) {
			name := raw[tag.Start+1 : tag.End]
			location := (&url.URL{
				Scheme: previewTagScheme, Host: "filter", RawQuery: url.Values{"name": {strings.ToLower(name)}}.Encode(),
			}).String()
			m.out.WriteString(html.EscapeString(previewLiteral(raw[start:tag.Start])))
			fmt.Fprintf(&m.out, `<a class="tag" href="%s">%s</a>`, html.EscapeString(location), html.EscapeString(raw[tag.Start:tag.End]))
			start = tag.End
		}
	}
	m.out.WriteString(html.EscapeString(previewLiteral(raw[start:])))
}

func (p *workspacePreview) handleTagNavigation(app *workspaceWindow, view *previewViewport, target string) bool {
	link, err := url.Parse(target)
	if err != nil || link.Scheme != previewTagScheme {
		return false
	}
	if link.Host != "filter" || link.Path != "" || link.User != nil || link.Fragment != "" {
		return true
	}
	name := link.Query().Get("name")
	anchor := "#" + name
	for tag := range vaultindex.InlineTags(anchor) {
		if tag.Start != 0 || tag.End != len(anchor) {
			return true
		}
		vault, tab, document := p.linkVault, p.tab, p.document
		app.win.Update(func() {
			if app.modalOpen || vault == nil || vault != app.vault || view != p.view || !p.ready ||
				p.document != document || app.workspaceTab != tab || !app.permitsActiveDocument() {
				return
			}
			app.sidebarTab = workspaceFilesTab
			app.setVaultPanelVisible(true)
			app.setGraphTag(strings.ToLower(name))
		})
		break
	}
	return true
}
