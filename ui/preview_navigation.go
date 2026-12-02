package ui

import (
	"encoding/base64"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"path"
	"strconv"
	"strings"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	previewNoteScheme = "cyberwriter-note"
	previewPDFScheme  = "cyberwriter-pdf"
)

func previewNoteURL(source, target, anchor string) string {
	return previewNoteDestination(source, target, anchor, false)
}

func previewNoteDestination(source, target, anchor string, currentTab bool) string {
	if target == source {
		return (&url.URL{Fragment: anchor}).String()
	}
	query := url.Values{"path": {target}}
	if anchor != "" {
		query.Set("anchor", anchor)
	}
	if currentTab {
		query.Set("tab", "current")
	}
	return (&url.URL{Scheme: previewNoteScheme, Host: "open", RawQuery: query.Encode()}).String()
}

func previewNoteNavigation(raw string) (relative, anchor string, currentTab, ok bool) {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != previewNoteScheme || link.Host != "open" || link.User != nil {
		return "", "", false, false
	}
	query := link.Query()
	relative = query.Get("path")
	if !fs.ValidPath(relative) || !workspace.IsMarkdownPath(relative) {
		return "", "", false, false
	}
	return relative, query.Get("anchor"), query.Get("tab") == "current", true
}

func previewPDFDestination(relative string, page int) string {
	query := url.Values{"path": {relative}}
	if page > 0 {
		query.Set("page", strconv.Itoa(page))
	}
	return (&url.URL{Scheme: previewPDFScheme, Host: "open", RawQuery: query.Encode()}).String()
}

func previewPDFNavigation(raw string) (relative string, page int, ok bool) {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != previewPDFScheme || link.Host != "open" || link.User != nil ||
		link.Path != "" && link.Path != "/" || link.Fragment != "" {
		return "", 0, false
	}
	query, err := url.ParseQuery(link.RawQuery)
	relative = query.Get("path")
	if err != nil || len(query["path"]) != 1 || !fs.ValidPath(relative) ||
		strings.ContainsAny(relative, "\\\x00\r\n") || !workspace.IsPDFPath(relative) {
		return "", 0, false
	}
	if pages := query["page"]; len(pages) != 0 {
		page, err = strconv.Atoi(pages[0])
		if len(pages) != 1 || err != nil || page < 1 {
			return "", 0, false
		}
	}
	return relative, page, true
}

func (app *workspaceWindow) followPreviewAnchor(anchor string) {
	if anchor == "" {
		return
	}
	if !app.multiFile.active && (app.mode == sourceMode || app.mode == wysiwygMode) {
		app.setMode(splitMode)
	}
	app.previewAnchor = anchor
}

type previewResources struct {
	index               *vaultindex.Index
	vault               *workspace.Vault
	wikiImages          *wikiAttachmentNames
	wikiPDFs            *wikiPDFIndex
	wikiMedia           *wikiAttachmentNames
	resolveReportNote   func(string) (string, bool)
	images              map[string]string
	fileImages          *previewImageFrame
	inlineImageVersions *previewImageDependencies
	pdfEmbeds           *previewPDFEmbedFrame
	media               *previewMediaFrame
	chartBytesRemaining int64
	embeds              int
	chartFiles          *previewChartFiles
	previousChartFiles  *previewChartFiles
	embeddedNotes       map[string]previewEmbeddedNote
	noteDependencies    *previewNoteDependencies
	chartContents       map[string]string
	chartAssets         *previewChartAssetFrame
	missingWikiNotes    *previewMissingWikiNoteFrame
}

type previewResourceOrigin struct {
	vault      *workspace.Vault
	index      *vaultindex.Index
	wikiImages *wikiAttachmentNames
	wikiPDFs   *wikiPDFIndex
	wikiMedia  *wikiAttachmentNames
	note       string
}

func (app *workspaceWindow) previewOrigin() previewResourceOrigin {
	return app.tabPreviewOrigin(app.workspaceTab)
}

func (app *workspaceWindow) tabPreviewOrigin(tab *workspaceTab) previewResourceOrigin {
	if tab.storage != nil {
		return previewResourceOrigin{vault: tab.storage, note: tab.document.Path}
	}
	return previewResourceOrigin{vault: app.vault, index: app.index.data, wikiImages: app.index.wikiImages,
		wikiPDFs: app.index.wikiPDFs, wikiMedia: app.index.wikiMedia, note: tab.document.Path}
}

func (origin previewResourceOrigin) resources() *previewResources {
	if origin.vault == nil || origin.note == "" {
		return nil
	}
	return &previewResources{vault: origin.vault, index: origin.index, wikiImages: origin.wikiImages, wikiPDFs: origin.wikiPDFs,
		wikiMedia: origin.wikiMedia, chartBytesRemaining: 12 << 20, images: make(map[string]string)}
}

// wikiAttachmentNames becomes immutable when published. An empty value
// identifies a name shared by more than one attachment.
type wikiAttachmentNames map[string]string

func (names wikiAttachmentNames) add(entry workspace.Entry) {
	if _, exists := names[entry.Name]; exists {
		names[entry.Name] = ""
	} else {
		names[entry.Name] = entry.Path
	}
}

func (origin previewResourceOrigin) previewWikiImageCandidates(target string) []string {
	if !workspace.IsPreviewImagePath(target) {
		return nil
	}
	return previewWikiAttachmentCandidates(origin.note, target, origin.wikiImages)
}

func previewWikiAttachmentCandidates(note, target string, names *wikiAttachmentNames) []string {
	if strings.HasPrefix(target, "/") || strings.ContainsAny(target, "\\\x00") {
		return nil
	}
	nearby := path.Join(path.Dir(note), target)
	first, second := nearby, ""
	switch {
	case strings.HasPrefix(target, "./"), strings.HasPrefix(target, "../"):
	case strings.ContainsRune(target, '/'):
		// Match an explicit Vault path first, keeping the earlier same-note-folder fallback.
		first, second = target, nearby
	case names != nil:
		second = (*names)[target]
	default:
		second = target
	}
	var candidates []string
	if fs.ValidPath(first) {
		candidates = append(candidates, first)
	}
	if second != first && fs.ValidPath(second) {
		candidates = append(candidates, second)
	}
	return candidates
}

func (m *previewMarkup) rawInline(n parser.Inline) string {
	source := m.doc.Source()
	if n.Start >= 0 && n.End <= len(source) && n.End > n.Start {
		return source[n.Start:n.End]
	}
	return ""
}

func (m *previewMarkup) prose(n parser.Inline) {
	tags := !m.inLink && m.standalone == htmlInApp && m.resources != nil && m.resources.index != nil && strings.ContainsRune(n.Text, '#')
	wiki := !m.inLink && (m.resources != nil || m.standalone != htmlInApp || m.snippets != nil) && strings.Contains(n.Text, "[[")
	if !tags && !wiki {
		m.out.WriteString(html.EscapeString(n.Text))
		return
	}
	raw := m.rawInline(n)
	var links []vaultindex.Wikilink
	if wiki {
		links = vaultindex.Wikilinks(raw)
	}
	if len(links) == 0 {
		if tags {
			m.writePreviewProse(raw, true)
		} else {
			m.out.WriteString(html.EscapeString(n.Text))
		}
		return
	}
	start := 0
	for _, link := range links {
		m.writePreviewProse(raw[start:link.Start], tags)
		if !m.wikilink(link, n.Start+link.End) {
			m.out.WriteString(html.EscapeString(previewLiteral(raw[link.Start:link.End])))
		}
		start = link.End
	}
	m.writePreviewProse(raw[start:], tags)
}

// Preserve the Markdown parser's handling of escapes and entities on either
// side of a Wikilink. A Text inline has no nested emphasis or links.
func previewLiteral(raw string) string {
	var text strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] == '&' {
			if n, entity := parser.Entity(raw[i:]); n > 0 {
				text.WriteString(entity)
				i += n - 1
				continue
			}
		}
		if raw[i] == '\\' && i+1 < len(raw) && strings.ContainsRune(`!"#$%&'()*+,-./:;<=>?@[\]^_`+"\x60"+`{|}~`, rune(raw[i+1])) {
			i++
		}
		text.WriteByte(raw[i])
	}
	return text.String()
}

func previewWikiHeadingAnchor(section string) string {
	if strings.ContainsRune(section, '#') {
		if parts := wikiHeadingPath(section); len(parts) > 1 {
			return wikiHeadingAnchorPrefix + strings.Join(parts, "#")
		}
	}
	return markdown.Slug(section)
}

func (m *previewMarkup) wikilink(link vaultindex.Wikilink, tokenEnd int) bool {
	if m.writeSnippetLink(link) {
		return true
	}
	if name, _, _ := strings.Cut(link.Target, "#"); workspace.IsPDFPath(strings.TrimSpace(name)) {
		if !link.Embed {
			return m.writePDFWikilink(link)
		}
		if m.writeWikiPDFEmbed(link) {
			return true
		}
	}
	if link.Embed {
		if m.writeWikiMediaEmbed(link) {
			return true
		}
		if src := m.imageSource(link.Target, true); src != "" {
			alt, width, height := workspace.ParseWikiImageLabel(link.Label)
			if alt == "" || width == 0 && m.standalone != htmlInApp {
				alt = link.Target
			}
			size := previewImageSize{width, height}
			if transform, _, ok := wysiwyg.ReadInlineImageTransform(m.doc.Source(), tokenEnd); ok {
				m.writeTransformedInlineImage(src, alt, "", transform, size)
			} else {
				m.writeSizedImage(src, alt, "", size)
			}
			return true
		}
	}
	if m.standalone != htmlInApp {
		if link.Embed {
			relative, ok := m.resolveWikiNote(link.Target)
			if !ok {
				return false
			}
			if m.writeNoteEmbed(link, relative, "", true) {
				return true
			}
		}
		if dest := m.standaloneWikilinkDestination(link.Target); dest != "" {
			fmt.Fprintf(&m.out, `<a class="wikilink" href="%s">%s</a>`, html.EscapeString(dest), standaloneWikilinkLabel(link.Label))
			return true
		}
		return false
	}
	if m.resources == nil {
		return false
	}
	var relative string
	var resolved bool
	fromHealthReport := m.resources.resolveReportNote != nil && m.relative == workspace.VaultHealthFile && !link.Embed
	if fromHealthReport {
		relative, resolved = m.resources.resolveReportNote(link.Target)
	}
	if !resolved {
		relative, resolved = m.resolveWikiNote(link.Target)
	}
	if resolved {
		if link.Embed && m.writeNoteEmbed(link, relative, "", true) {
			return true
		}
		m.writeResolvedWikiNoteLink(link, relative, fromHealthReport)
		return true
	}
	return !fromHealthReport && m.writeMissingWikiNote(link)
}

func (m *previewMarkup) resolveWikiNote(target string) (string, bool) {
	if strings.HasPrefix(target, "#") && (m.relative != "" || m.standalone != htmlInApp || m.printsPDF()) {
		return m.relative, true
	}
	if m.resources != nil && m.resources.index != nil {
		return m.resources.index.Resolve(m.relative, target)
	}
	return "", false
}

func (m *previewMarkup) noteDestination(relative, anchor string, currentTab bool) string {
	source := m.relative
	if m.embedParent != nil {
		// Fragments in an embed belong to its source note, outside this page.
		source = ""
	}
	return previewNoteDestination(source, relative, anchor, currentTab)
}

func (m *previewMarkup) writeResolvedWikiNoteLink(link vaultindex.Wikilink, relative string, currentTab bool) {
	var dest string
	if m.printsPDF() {
		_, fragment, _ := strings.Cut(link.Target, "#")
		dest = m.pdfNoteAnchor(relative, fragment)
		if dest == "" {
			m.out.WriteString(html.EscapeString(link.Label))
			return
		}
	} else {
		dest = m.noteDestination(relative, previewWikiNavigationAnchor(link.Target), currentTab)
		if dest == "" {
			dest = "#"
		}
	}
	fmt.Fprintf(&m.out, `<a class="wikilink" href="%s">%s</a>`, html.EscapeString(dest), html.EscapeString(link.Label))
}

func (m *previewMarkup) writePDFWikilink(link vaultindex.Wikilink) bool {
	relative, page, ok := m.resources.resolveWikiPDF(m.relative, link.Target)
	if !ok {
		return false
	}
	m.writeResolvedPDFLink(relative, page, link.Label)
	return true
}

func (m *previewMarkup) writeResolvedPDFLink(relative string, page int, label string) {
	label = html.EscapeString(label)
	if m.figures != nil && m.figures.pdf {
		// Printed PDFs use the alias as text. The export has no Vault opener.
		m.out.WriteString(label)
		return
	}
	var dest string
	if m.standalone == htmlInApp {
		dest = previewPDFDestination(relative, page)
	} else {
		target := url.URL{Path: relative}
		if page > 0 {
			target.Fragment = "page=" + strconv.Itoa(page)
		}
		dest = target.String()
	}
	fmt.Fprintf(&m.out, `<a class="wikilink" href="%s">%s</a>`, html.EscapeString(dest), label)
}

func (m *previewMarkup) embedParagraph(in []parser.Inline, anchor string) bool {
	if len(in) != 1 || in[0].Kind != parser.Text {
		return false
	}
	raw := strings.TrimSpace(m.rawInline(in[0]))
	links := vaultindex.Wikilinks(raw)
	if len(links) != 1 || !links[0].Embed || links[0].Start != 0 || links[0].End != len(raw) {
		return false
	}
	link := links[0]
	if _, _, _, found := m.resolveWikiPDFEmbed(link.Target); found {
		return false
	}
	if workspace.IsPreviewImagePath(link.Target) && m.imageSource(link.Target, true) != "" {
		return false
	}
	if m.standalone == htmlInApp && workspace.IsPreviewMediaPath(link.Target) {
		// The inline renderer checks the authorized attachment before resolving a note.
		return false
	}
	relative, ok := m.resolveWikiNote(link.Target)
	return ok && m.writeNoteEmbed(link, relative, anchor, false)
}

const (
	maxWebNoteEmbeds      = 32
	maxWebNoteEmbedDepth  = 5
	maxExportNoteEmbeds   = 8
	inlineNoteEmbedMarker = "data-cw-note-embed"
)

func (m *previewMarkup) writeNoteEmbed(link vaultindex.Wikilink, relative, anchor string, inline bool) bool {
	res := m.resources
	limit := maxWebNoteEmbeds
	if m.standalone != htmlInApp {
		limit = maxExportNoteEmbeds
	}
	if res.embeds >= limit {
		return false
	}
	target := noteEmbedTarget(relative, link.Target)
	var source string
	fromAncestor := false
	depth := 0
	for note := m; note != nil; note = note.embedParent {
		if note.embedTarget == target || depth >= maxWebNoteEmbedDepth {
			return false
		}
		if note.relative == relative {
			source, fromAncestor = note.noteSource, true
		}
		depth++
	}
	if !fromAncestor {
		var err error
		source, err = res.embeddedNoteSource(relative)
		if err != nil {
			return false
		}
	}
	res.embeds++
	child := previewMarkup{doc: parser.New(m.doc.Extensions()), resources: res, relative: relative, embedded: true, embedParent: m,
		charts: m.charts, figures: m.figures, standalone: m.standalone, codeTheme: m.codeTheme,
		codeCopies: m.codeCopies, calloutStyles: m.calloutStyles, footnoteEmbedNumber: res.embeds,
		preserveSoftBreaks: m.preserveSoftBreaks, embedTarget: target}
	child.prepare(source, m.standalone != htmlInApp)
	if _, fragment, hasFragment := strings.Cut(link.Target, "#"); hasFragment {
		if !child.writeWikiNoteExcerpt(strings.TrimSpace(fragment)) {
			return false
		}
		child.writeFootnoteSection()
	} else {
		child.blocks(0)
	}
	body := child.out.String()
	if m.standalone != htmlInApp {
		m.writeStandaloneNoteEmbed(link.Target, anchor, child.fillWikiFigures(body), inline)
		return true
	}
	if inline {
		m.out.WriteString(`<span class="note-embed"><template ` + inlineNoteEmbedMarker + `>`)
	} else {
		fmt.Fprintf(&m.out, `<aside class="note-embed"%s>`, anchor)
	}
	m.writeResolvedWikiNoteLink(link, relative, false)
	m.out.WriteString(body)
	if inline {
		m.out.WriteString("</template></span>")
	} else {
		m.out.WriteString("</aside>")
	}
	return true
}

func (m *previewMarkup) imageSource(destination string, wiki bool) string {
	res := m.resources
	if res == nil {
		return ""
	}
	var candidates []string
	if wiki {
		origin := previewResourceOrigin{note: m.relative, wikiImages: res.wikiImages}
		candidates = origin.previewWikiImageCandidates(destination)
	} else {
		relative, ok := workspace.ResolvePreviewImagePath(m.relative, destination)
		if !ok {
			return ""
		}
		candidates = append(candidates, relative)
	}
	for _, relative := range candidates {
		if cached, exists := res.images[relative]; exists {
			if cached != "" {
				return cached
			}
			continue
		}
		if res.fileImages != nil {
			// Scoped resources keep image bytes out of the preview frame.
			asset, ok := res.fileImages.add(res.vault, relative)
			if !ok {
				res.images[relative] = ""
				continue
			}
			src := previewImageOrigin + asset.route
			res.images[relative] = src
			return src
		}
		image, mime, err := res.readInlineImage(relative)
		if err != nil {
			res.images[relative] = ""
			continue
		}
		src := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(image)
		res.images[relative] = src
		return src
	}
	return ""
}
