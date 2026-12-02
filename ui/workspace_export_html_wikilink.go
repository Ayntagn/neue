package ui

import (
	"fmt"
	"html"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/callout"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Standalone HTML keeps links to other notes as relative Markdown URLs.
// The export contains the current note and its own fragment targets.
func (m *previewMarkup) standaloneWikilinkDestination(target string) string {
	name, fragment, _ := strings.Cut(target, "#")
	name, fragment = strings.TrimSpace(name), strings.TrimSpace(fragment)
	root := m.standaloneRoot()
	var destination string
	if name == "" {
		if m.relative != root.relative {
			destination = standaloneRelativeNotePath(root.relative, m.relative)
		}
	} else {
		if standaloneRelativeURL(name) == "" || strings.HasSuffix(name, "/") {
			return ""
		}
		destination = markdownFilename(name)
		if m.resources != nil && m.resources.index != nil && m.relative != "" {
			if relative, ok := m.resources.index.Resolve(m.relative, name); ok {
				if relative == root.relative && fragment != "" {
					destination = ""
				} else if file := standaloneRelativeNotePath(root.relative, relative); file != "" {
					destination = file
				}
			}
		}
	}
	if id, block := strings.CutPrefix(fragment, "^"); block {
		if !validWikiBlockID(id) {
			return ""
		}
	} else if destination == "" && fragment != "" {
		if heading := wikiHeadingBlock(root.doc, fragment); heading != 0 {
			fragment = root.standaloneHeadingID(heading)
		} else if strings.ContainsRune(fragment, '#') {
			return ""
		} else {
			fragment = markdown.Slug(fragment)
		}
	} else {
		fragment = markdown.Slug(fragment)
	}
	link := url.URL{Path: destination, Fragment: fragment}
	return link.String()
}

func (m *previewMarkup) standaloneRoot() *previewMarkup {
	for m.embedParent != nil {
		m = m.embedParent
	}
	return m
}

func standaloneRelativeNotePath(source, target string) string {
	if source == "" || target == "" {
		return ""
	}
	file, err := filepath.Rel(filepath.FromSlash(path.Dir(source)), filepath.FromSlash(target))
	if err != nil {
		return ""
	}
	return filepath.ToSlash(file)
}

func (m *previewMarkup) standaloneMarkdownDestination(raw string) string {
	destination := standaloneRelativeURL(raw)
	if destination == "" || m.embedParent == nil {
		return destination
	}
	link, _ := url.Parse(destination)
	if link.Path == "" && link.Fragment != "" {
		return m.standaloneWikilinkDestination("#" + link.Fragment)
	}
	if m.resources != nil && m.resources.index != nil {
		if relative, ok := m.resources.index.ResolveMarkdown(m.relative, destination); ok {
			root := m.standaloneRoot()
			if relative == root.relative && link.Fragment != "" && link.RawQuery == "" {
				return root.standaloneWikilinkDestination("#" + link.Fragment)
			}
			if file := standaloneRelativeNotePath(root.relative, relative); file != "" {
				link.Path, link.RawPath = file, ""
				return link.String()
			}
		}
	}
	return destination
}

func (m *previewMarkup) writeStandaloneNoteEmbed(target, anchor, body string, inline bool) {
	if inline {
		m.out.WriteString(`<span class="embed-note"><template ` + inlineNoteEmbedMarker + `>`)
	} else {
		fmt.Fprintf(&m.out, `<div class="embed-note"%s>`, anchor)
	}
	m.out.WriteString("<header>")
	label := html.EscapeString(target)
	if dest := m.standaloneWikilinkDestination(target); dest != "" {
		fmt.Fprintf(&m.out, `<a class="wikilink" href="%s">%s</a>`, html.EscapeString(dest), label)
	} else {
		m.out.WriteString(label)
	}
	m.out.WriteString("</header>")
	m.out.WriteString(body)
	if inline {
		m.out.WriteString("</template></span>")
	} else {
		m.out.WriteString("</div>")
	}
}

func reservePreviewHeadingID(used map[string]int, slug string) string {
	id := slug
	for suffix := used[slug]; used[id] > 0; suffix++ {
		id = slug + "-" + strconv.Itoa(suffix)
		used[slug] = suffix + 1
	}
	used[id] = 1
	return id
}

// Plan heading IDs once so forward links and their heading elements use the
// same ID even when earlier headings have the same text or a reserved suffix.
func (m *previewMarkup) standaloneHeadingID(target int) string {
	if target == 0 {
		return ""
	}
	if m.exportHeadingIDs == nil {
		m.exportHeadingIDs = make(map[int]string)
		used := make(map[string]int)
		for i := 1; i < m.doc.Len(); i++ {
			block := m.doc.Block(i)
			if block.Kind != parser.Heading {
				continue
			}
			if quote := m.doc.Block(block.Parent); quote.Kind == parser.Quote && i == block.Parent+1 {
				_, _, end, calloutTitle := callout.ReadQuoteHeader(m.doc.Source(), quote.Start)
				_, projected := m.calloutHeaders[quote.Start]
				if (calloutTitle || projected) && block.Start < end {
					continue // The renderer uses this block as the Callout title.
				}
			}
			slug := markdown.Slug(parser.PlainText(m.doc.Inlines(i)))
			if slug != "" {
				m.exportHeadingIDs[i] = reservePreviewHeadingID(used, slug)
			}
		}
	}
	return m.exportHeadingIDs[target]
}

var exportHashtag = regexp.MustCompile(`#[A-Za-z][A-Za-z0-9_/-]*`)

// EV-UI-137 and EV-UI-140: the export renderer decorates tag text inside a Wiki link.
func standaloneWikilinkLabel(label string) string {
	var markup strings.Builder
	from := 0
	for _, match := range exportHashtag.FindAllStringIndex(label, -1) {
		start, end := match[0], match[1]
		previous, _ := utf8.DecodeLastRuneInString(label[:start])
		if start > 0 && !unicode.IsSpace(previous) {
			continue
		}
		if end < len(label) && (label[end] == ':' || label[end] == ';') {
			continue
		}
		tag := label[start:end]
		if exportHexColor(tag[1:]) {
			continue
		}
		markup.WriteString(html.EscapeString(label[from:start]))
		markup.WriteString(`<span class="tag">`)
		markup.WriteString(tag)
		markup.WriteString(`</span>`)
		from = end
	}
	markup.WriteString(html.EscapeString(label[from:]))
	return markup.String()
}

func exportHexColor(value string) bool {
	switch len(value) {
	case 3, 4, 6, 8:
		_, err := strconv.ParseUint(value, 16, 32)
		return err == nil
	}
	return false
}
