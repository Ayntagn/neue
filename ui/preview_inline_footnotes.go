package ui

import (
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

type previewFootnote struct {
	inlines    []parser.Inline
	start, end int
	definition int
	references int
}

func (m *previewMarkup) numberedFootnotes() bool {
	return m.standalone == htmlInApp && (m.figures == nil || !m.figures.pdf)
}

func footnoteID(label string) string { return "footnote-" + parser.NormalizeLabel(label) }

func (m *previewMarkup) writeNamedFootnote(label string) {
	if !m.numberedFootnotes() {
		if m.inLink {
			fmt.Fprintf(&m.out, "<sup>[%s]</sup>", html.EscapeString(label))
		} else {
			fmt.Fprintf(&m.out, `<sup><a href="#%s">[%s]</a></sup>`,
				html.EscapeString(url.PathEscape(footnoteID(label))), html.EscapeString(label))
		}
		return
	}
	definition, ok := m.doc.Footnote(label)
	if !ok {
		fmt.Fprintf(&m.out, "[^%s]", html.EscapeString(label))
		return
	}
	number := m.footnoteNumbers[definition]
	if number == 0 {
		m.footnotes = append(m.footnotes, previewFootnote{definition: definition})
		number = len(m.footnotes)
		if m.footnoteNumbers == nil {
			m.footnoteNumbers = make(map[int]int)
		}
		m.footnoteNumbers[definition] = number
	}
	m.writeFootnoteReference(number)
}

func (m *previewMarkup) writeInlineFootnote(in []parser.Inline, start, end int) {
	m.footnotes = append(m.footnotes, previewFootnote{inlines: in, start: start, end: end})
	m.writeFootnoteReference(len(m.footnotes))
}

func (m *previewMarkup) writeFootnoteReference(number int) {
	note := &m.footnotes[number-1]
	occurrence := note.references
	note.references++
	label := strconv.Itoa(number)
	if occurrence > 0 {
		label += "-" + strconv.Itoa(occurrence)
	}
	definition, reference := m.footnoteIDs(number, occurrence)
	fmt.Fprintf(&m.out, `<sup class="footnote-ref" id="%s">`, reference)
	if m.inLink {
		fmt.Fprintf(&m.out, "[%s]", label)
	} else {
		fmt.Fprintf(&m.out, `<a href="#%s">[%s]</a>`, definition, label)
	}
	m.out.WriteString("</sup>")
}

func (m *previewMarkup) footnoteIDs(number, occurrence int) (definition, reference string) {
	prefix := "inline-footnote-"
	if m.footnotes[number-1].definition != 0 {
		prefix = "numbered-footnote-"
	}
	suffix := strconv.Itoa(number)
	if m.footnoteEmbedNumber != 0 {
		suffix = "e" + strconv.Itoa(m.footnoteEmbedNumber) + "-" + suffix
	}
	definition, reference = prefix+suffix, prefix+"ref-"+suffix
	if occurrence > 0 {
		reference += "-" + strconv.Itoa(occurrence)
	}
	return definition, reference
}

func (m *previewMarkup) writeFootnoteSection() {
	if len(m.footnotes) == 0 {
		return
	}
	// A definition may contain its own references. Render every body first
	// so each entry can link back to references in later footnotes as well.
	start := m.out.Len()
	ends := make([]int, 0, len(m.footnotes))
	lineStarts := m.lineStarts
	m.lineStarts = nil // Definitions moved to the footer are outside source scroll order.
	for i := 0; i < len(m.footnotes); i++ {
		note := m.footnotes[i]
		if note.definition != 0 {
			m.blocks(note.definition)
		} else {
			m.inlines(note.inlines, note.start, note.end)
		}
		ends = append(ends, m.out.Len())
	}
	m.lineStarts = lineStarts
	withBodies := m.out.String()
	m.out.Reset()
	m.out.Grow(len(withBodies))
	m.out.WriteString(withBodies[:start])
	m.out.WriteString(`<section class="footnotes" data-footnotes><ol>`)
	for i, end := range ends {
		definition, _ := m.footnoteIDs(i+1, 0)
		fmt.Fprintf(&m.out, `<li id="%s">`, definition)
		body, endsInParagraph := strings.CutSuffix(withBodies[start:end], "</p>")
		m.out.WriteString(body)
		for occurrence := range m.footnotes[i].references {
			_, reference := m.footnoteIDs(i+1, occurrence)
			fmt.Fprintf(&m.out, ` <a href="#%s" class="footnote-backref" aria-label="Back to reference">↩</a>`, reference)
		}
		if endsInParagraph {
			m.out.WriteString("</p>")
		}
		m.out.WriteString("</li>")
		start = end
	}
	m.out.WriteString("</ol></section>")
}
