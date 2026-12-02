package ui

import (
	"fmt"
	"slices"
	"strings"

	"cyberwriter/internal/core/markdownhighlight"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const wikiHeadingAnchorPrefix = "wiki-heading:"

type wikiEmbedTarget struct {
	path, fragment string
	hasFragment    bool
}

func noteEmbedTarget(relative, target string) wikiEmbedTarget {
	_, fragment, hasFragment := strings.Cut(target, "#")
	fragment = strings.TrimSpace(fragment)
	if hasFragment && !strings.HasPrefix(fragment, "^") {
		fragment = strings.Join(wikiHeadingPath(fragment), "#")
	}
	return wikiEmbedTarget{path: relative, fragment: fragment, hasFragment: hasFragment}
}

func previewWikiNavigationAnchor(target string) string {
	_, section, _ := strings.Cut(target, "#")
	section = strings.TrimSpace(section)
	if id, ok := strings.CutPrefix(section, "^"); ok && validWikiBlockID(id) {
		return section
	}
	return previewWikiHeadingAnchor(section)
}

func wikiHeadingPath(fragment string) []string {
	parts := strings.Split(fragment, "#")
	for i, part := range parts {
		parts[i] = strings.ToLower(strings.TrimSpace(part))
		if parts[i] == "" {
			return nil
		}
	}
	return parts
}

func wikiHeadingBlock(doc *parser.Document, fragment string) int {
	wanted := wikiHeadingPath(fragment)
	if len(wanted) == 0 {
		return 0
	}
	last := len(wanted) - 1
	var ancestors [6]string
	for i := range doc.Children(0) {
		block := doc.Block(i)
		if block.Kind != parser.Heading {
			continue
		}
		level := block.Level - 1
		clear(ancestors[level+1:])
		ancestors[level] = strings.ToLower(strings.TrimSpace(parser.PlainText(doc.Inlines(i))))
		if ancestors[level] != wanted[last] {
			continue
		}
		// A path may omit intermediate headings but still has to follow
		// the current branch from ancestor to descendant.
		part := last - 1
		for depth := level - 1; depth >= 0 && part >= 0; depth-- {
			if ancestors[depth] == wanted[part] {
				part--
			}
		}
		if part < 0 {
			return i
		}
	}
	return 0
}

// Render excerpts from the complete parse so reference definitions elsewhere
// in the target note still apply. Only the selected blocks produce output.
func (m *previewMarkup) writeWikiNoteExcerpt(fragment string) bool {
	if id, block := strings.CutPrefix(fragment, "^"); block {
		return m.writeWikiBlock(id)
	}
	start := wikiHeadingBlock(m.doc, fragment)
	if start == 0 {
		return false
	}
	headingLevel := m.doc.Block(start).Level
	m.highlights = markdownhighlight.Markers(m.doc)
	var prior, openDetails int
	for i := range m.doc.Children(0) {
		if i < start {
			continue
		}
		block := m.doc.Block(i)
		if i != start && block.Kind == parser.Heading && block.Level <= headingLevel {
			break
		}
		// A section can start or end between the two disclosure boundaries.
		if boundary, ok := m.details[block.Start]; block.Kind == parser.HTMLBlock && ok {
			if boundary.end {
				if openDetails == 0 {
					continue
				}
				openDetails--
			} else {
				openDetails++
			}
		}
		m.writeBlock(0, i, prior)
		prior = i
	}
	if openDetails > 0 {
		tag, _ := m.detailsTags()
		for range openDetails {
			m.out.WriteString("</" + tag + ">")
		}
	}
	return true
}

func (m *previewMarkup) writeWikiBlock(id string) bool {
	block, _ := wikiBlockExcerpt(m.doc, id)
	if block == 0 {
		return false
	}
	m.highlights = markdownhighlight.Markers(m.doc)
	if m.doc.Block(block).Kind == parser.Item {
		m.writeWikiListItem(block)
	} else {
		m.writeBlock(0, block, 0)
	}
	return true
}

// wikiBlockExcerpt returns the paragraph, list item, or prior structural
// block identified by the marker. The marker may follow the selected block.
func wikiBlockExcerpt(doc *parser.Document, id string) (int, wikiBlockMarker) {
	if !validWikiBlockID(id) {
		return 0, wikiBlockMarker{}
	}
	var previousRoot, lastRoot int
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if block.Parent == 0 {
			previousRoot, lastRoot = lastRoot, i
		}
		marker := readWikiBlockMarker(doc, i)
		if marker.id != id {
			continue
		}
		if marker.inline < 0 {
			if !wikiHasDetachedMarker(doc.Block(previousRoot)) {
				continue
			}
			return previousRoot, marker
		}
		if block.Parent > 0 {
			return block.Parent, marker
		}
		return i, marker
	}
	return 0, wikiBlockMarker{}
}

func (m *previewMarkup) writeWikiListItem(item int) {
	list := m.doc.Block(item).Parent
	tag := "ul"
	if block := m.doc.Block(list); block.Ordered {
		tag = "ol"
		number := block.Number
		for sibling := range m.doc.Children(list) {
			if sibling == item {
				break
			}
			number++
		}
		fmt.Fprintf(&m.out, `<ol start="%d">`, number)
	} else {
		m.out.WriteString("<ul>")
	}
	m.writeBlock(list, item, 0)
	m.out.WriteString("</" + tag + ">")
}

type wikiBlockMarker struct {
	id     string
	start  int
	inline int // -1 for a marker in its own paragraph
}

func wikiBlockIDByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-'
}

func validWikiBlockID(id string) bool {
	for i := range len(id) {
		if !wikiBlockIDByte(id[i]) {
			return false
		}
	}
	return id != ""
}

func wikiHasDetachedMarker(block *parser.Block) bool {
	return block.Parent == 0 && (block.Kind == parser.List || block.Kind == parser.Table || block.Kind == parser.Quote)
}

func readWikiBlockMarker(doc *parser.Document, i int) wikiBlockMarker {
	block := doc.Block(i)
	if block.Kind != parser.Paragraph || block.Parent > 0 && doc.Block(block.Parent).Kind != parser.Item {
		return wikiBlockMarker{}
	}
	raw := strings.TrimRight(doc.Source()[block.Start:block.End], " \t")
	start := len(raw)
	for start > 0 && wikiBlockIDByte(raw[start-1]) {
		start--
	}
	if start == len(raw) || start == 0 || raw[start-1] != '^' {
		return wikiBlockMarker{}
	}
	id := raw[start:]
	cursor := start - 1
	if cursor == 0 && block.Parent == 0 {
		return wikiBlockMarker{id: id, start: block.Start, inline: -1}
	}
	if cursor == 0 || strings.IndexByte(" \t\r\n", raw[cursor-1]) < 0 {
		return wikiBlockMarker{}
	}
	markerStart := block.Start + cursor
	for j, n := range doc.Inlines(i) {
		if n.Kind == parser.Text && n.Start <= markerStart && n.End >= block.Start+len(raw) && strings.HasSuffix(n.Text, raw[cursor:]) {
			return wikiBlockMarker{id: id, start: markerStart, inline: j}
		}
	}
	return wikiBlockMarker{}
}

func (marker wikiBlockMarker) trimInline(source string, in []parser.Inline) []parser.Inline {
	// Preserve the full parse and its offsets for the other inlines.
	in = slices.Clone(in)
	n := &in[marker.inline]
	n.Text = strings.TrimRight(n.Text[:len(n.Text)-len(marker.id)-1], " \t")
	n.End = n.Start + len(strings.TrimRight(source[n.Start:marker.start], " \t"))
	return in
}

func (marker wikiBlockMarker) anchorAttribute() string {
	return ` id="^` + marker.id + `"`
}

func (m *previewMarkup) wikiDetachedAnchorAttribute(block *parser.Block) string {
	if m.embedded || !wikiHasDetachedMarker(block) || block.Next >= m.doc.Len() {
		return ""
	}
	marker := readWikiBlockMarker(m.doc, block.Next)
	if marker.id != "" && marker.inline < 0 {
		return marker.anchorAttribute()
	}
	return ""
}
