package ui

import (
	"fmt"
	"html"
	"path"
	"strconv"
	"strings"

	"cyberwriter/internal/core/vaultindex"
)

const wikiPDFEmbedDefaultHeight = 400
const wikiPDFEmbedMaxHeight = 1600

func splitWikiPDFEmbedTarget(target string) (name string, page, height int, ok bool) {
	name, fragment, hasFragment := strings.Cut(target, "#")
	page, height = 1, wikiPDFEmbedDefaultHeight
	if hasFragment {
		var hasPage, hasHeight bool
		for _, parameter := range strings.Split(fragment, "&") {
			key, value, found := strings.Cut(parameter, "=")
			if !found || strings.Trim(value, "0123456789") != "" {
				return "", 0, 0, false
			}
			number, err := strconv.ParseUint(value, 10, 31)
			if err != nil || number == 0 {
				return "", 0, 0, false
			}
			switch {
			case key == "page" && !hasPage:
				page, hasPage = int(number), true
			case key == "height" && !hasHeight:
				height, hasHeight = min(int(number), wikiPDFEmbedMaxHeight), true
			default:
				return "", 0, 0, false
			}
		}
	}
	return strings.TrimSpace(name), page, height, true
}

func (m *previewMarkup) resolveWikiPDFEmbed(target string) (relative string, page, height int, ok bool) {
	res := m.resources
	if res == nil {
		return "", 0, 0, false
	}
	name, page, height, ok := splitWikiPDFEmbedTarget(target)
	if !ok {
		return "", 0, 0, false
	}
	relative, ok = resolveWikiPDFFile(res.vault, res.wikiPDFs, m.relative, name)
	return relative, page, height, ok
}

func (m *previewMarkup) writeWikiPDFEmbed(link vaultindex.Wikilink) bool {
	relative, page, height, ok := m.resolveWikiPDFEmbed(link.Target)
	if !ok {
		return false
	}
	title := link.Label
	if title == link.Target {
		title = path.Base(relative)
	}
	res := m.resources
	if m.printsPDF() {
		if id := m.figures.pdfAttachments.add(res.vault, relative); id != "" {
			_, fragment, _ := strings.Cut(link.Target, "#")
			fmt.Fprintf(&m.out, `<span `+pdfPrintAttachmentMarker+`%s" data-pdf-page="%d"`, id, page)
			if strings.Contains("&"+fragment, "&height=") {
				fmt.Fprintf(&m.out, ` data-pdf-height="%d"`, height)
			}
			fmt.Fprintf(&m.out, ">%s</span>", html.EscapeString(title))
			return true
		}
	}
	if m.standalone == htmlInApp && res.pdfEmbeds != nil {
		if src := res.pdfEmbeds.add(res.vault, relative, page); src != "" {
			fmt.Fprintf(&m.out, `<span class="wiki-pdf-embed"><iframe src="%s" title="%s" width="100%%" height="%d" sandbox="allow-scripts" loading="lazy"></iframe>`,
				html.EscapeString(src), html.EscapeString(title), height)
			m.writeResolvedPDFLink(relative, page, "Open PDF · "+title)
			m.out.WriteString("</span>")
			return true
		}
	}
	m.writeResolvedPDFLink(relative, page, title)
	return true
}

const previewWikiPDFEmbedCSS = `
  .wiki-pdf-embed { display: grid; gap: .35em; margin-block: .5em; }
  .wiki-pdf-embed iframe { display: block; width: 100%; border: 1px solid currentColor; border-color: color-mix(in srgb, currentColor 16%, transparent); border-radius: 6px; box-sizing: border-box; }
  .wiki-pdf-embed > a { justify-self: start; font-size: .9em; text-indent: 0; }
`
