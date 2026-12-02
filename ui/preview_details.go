package ui

import (
	"fmt"
	"html"
	"sort"

	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/markdowndetails"
)

type previewDetailsBoundary struct {
	summary string
	source  string
	open    bool
	end     bool
}

func (m *previewMarkup) setSource(source string) {
	source = projectPreviewComments(source, m.doc.Extensions())
	projected, blocks := markdowndetails.Project(source, m.doc.Extensions())
	projected, headers := projectPreviewCalloutHeaders(m.doc, projected)
	inserted := setPreviewDocument(m.doc, projected)
	m.calloutHeaders = headers
	if len(inserted) > 0 && len(headers) > 0 {
		m.calloutHeaders = make(map[int]callout.Header, len(headers))
		for start, header := range headers {
			m.calloutHeaders[start+sort.SearchInts(inserted, start)] = header
		}
	}
	m.details = nil
	if len(blocks) == 0 {
		return
	}
	m.details = make(map[int]previewDetailsBoundary, len(blocks)*2)
	for _, block := range blocks {
		// The math normalizer can add a backslash before a false formula.
		start := block.Start + sort.SearchInts(inserted, block.Start)
		end := block.Close + sort.SearchInts(inserted, block.Close)
		m.details[start] = previewDetailsBoundary{summary: block.Summary, source: source[block.Start:block.End], open: block.Open}
		m.details[end] = previewDetailsBoundary{end: true}
	}
}

func (m *previewMarkup) writeDetailsBoundary(at int) bool {
	boundary, ok := m.details[at]
	if !ok {
		return false
	}
	tag, titleTag := m.detailsTags()
	open := ""
	if tag == "details" && boundary.open {
		open = " open"
	}
	if boundary.end {
		fmt.Fprintf(&m.out, "</%s>", tag)
	} else {
		fmt.Fprintf(&m.out, `<%s class="markdown-details"%s%s><%s>%s</%s>`,
			tag, m.lineAttributeAt(at), open, titleTag, html.EscapeString(boundary.summary), titleTag)
	}
	return true
}

func (m *previewMarkup) detailsTags() (tag, title string) {
	if m.figures != nil && m.figures.pdf {
		return "section", "div"
	}
	return "details", "summary"
}
