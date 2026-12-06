package ui

import (
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"cyberwriter/internal/core/callout"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var calloutOrderedListStart = regexp.MustCompile(`^[0-9]{1,9}[.)]([ \t]|$)`)

// Some Markdown blocks only start after a paragraph has ended. Give the
// affected callout titles an explicit one-line block before parsing the body.
func projectPreviewCalloutHeaders(doc *parser.Document, source string) (string, map[int]callout.Header) {
	if !strings.Contains(source, "[!") {
		return source, nil
	}
	doc.Set(source)
	var projected []byte
	var headers map[int]callout.Header
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if block.Kind != parser.Quote || i+1 >= block.Next {
			continue
		}
		header, titleStart, lineEnd, ok := callout.ReadQuoteHeader(source, block.Start)
		if !ok || !calloutTitleConsumesBody(doc, i, lineEnd) {
			continue
		}
		if projected == nil {
			projected = []byte(source)
			headers = make(map[int]callout.Header)
		}
		// An ATX heading with an explicit closer preserves any literal
		// trailing hashes in the title. Both fit in the original marker.
		start := titleStart - header.TitleOffset
		for j := start; j < titleStart; j++ {
			projected[j] = ' '
		}
		projected[start] = '#'
		copy(projected[titleStart-2:], source[titleStart:lineEnd])
		copy(projected[lineEnd-2:], " #")
		headers[block.Start] = header
	}
	if projected == nil {
		return source, nil
	}
	return string(projected), headers
}

func calloutTitleConsumesBody(doc *parser.Document, quote, lineEnd int) bool {
	first := quote + 1
	block := doc.Block(first)
	if block.Kind == parser.Heading {
		// The title became a level-two Setext heading and consumed `---`.
		return block.Level == 2 && block.Start < lineEnd
	}
	if block.Kind != parser.Paragraph {
		return false
	}
	line := 1
	if block.Start >= lineEnd {
		// The GFM alert parser can already have skipped a bare title.
		line = 0
	}
	if doc.LineCount(first) <= line {
		return false
	}
	body, start := doc.Line(first, line)
	if start <= lineEnd || !calloutOrderedListStart.MatchString(body) {
		return false
	}
	depth := 0
	for parent := quote; parent > 0; parent = doc.Block(parent).Parent {
		if doc.Block(parent).Kind == parser.Quote {
			depth++
		}
	}
	return callout.ExplicitQuoteBreak(doc.Source()[lineEnd:start], depth)
}

func (m *previewMarkup) writeQuote(i int, block *parser.Block) {
	m.quoteDepth++
	defer func() { m.quoteDepth-- }()
	header, titleStart, lineEnd, ok := callout.ReadQuoteHeader(m.doc.Source(), block.Start)
	if projected, found := m.calloutHeaders[block.Start]; found {
		header, ok = projected, true
	}
	anchor := m.lineAttribute(block) + m.wikiDetachedAnchorAttribute(block)
	if !ok {
		fmt.Fprintf(&m.out, "<blockquote%s>", anchor)
		m.blocks(i)
		m.out.WriteString("</blockquote>")
		return
	}
	style := callout.Resolve(header.Kind, m.calloutStyles)
	isTheorem := callout.IsTheoremKind(style.Kind)
	isProof := style.Kind == "proof"
	theoremNum := 0
	if isTheorem {
		if m.theoremCounts == nil {
			m.theoremCounts = make(map[string]int)
		}
		counterKey := style.Kind
		if counterKey == "def" {
			counterKey = "definition"
		}
		m.theoremCounts[counterKey]++
		theoremNum = m.theoremCounts[counterKey]
	}
	tag, heading, open := "aside", "div", ""
	if header.Fold != 0 && (m.figures == nil || !m.figures.pdf) {
		tag, heading = "details", "summary"
		if header.Fold == '+' {
			open = " open"
		}
	}
	extraClass := ""
	if isTheorem {
		extraClass = " callout-theorem"
	} else if isProof {
		extraClass = " callout-proof"
	}
	fmt.Fprintf(&m.out, `<%s class="callout%s" data-callout="%s" style="--callout-accent:%s"%s%s>`,
		tag, extraClass, html.EscapeString(style.Kind), html.EscapeString(style.Color), anchor, open)
	fmt.Fprintf(&m.out, `<%s class="callout-title"><span class="callout-icon" aria-hidden="true">%s</span><span class="callout-label">`,
		heading, html.EscapeString(style.Icon))

	first := i + 1
	var headerBlock *parser.Block
	var lead []parser.Inline
	if first < block.Next && m.doc.Block(first).Start < lineEnd {
		// GFM can already have removed a bare alert marker. A title and
		// body in the same paragraph need separate inline ranges.
		headerBlock = m.doc.Block(first)
		lead = m.doc.Inlines(first)
	}
	title := m.clipQuoteInlines(lead, titleStart, lineEnd)
	if isTheorem && theoremNum > 0 {
		fmt.Fprintf(&m.out, `%s %d`, html.EscapeString(style.Name), theoremNum)
		if len(title) > 0 {
			m.out.WriteString(" · ")
			m.inlines(title, 0, len(title))
		} else if custom := strings.TrimSpace(header.Title); custom != "" {
			fmt.Fprintf(&m.out, " · %s", html.EscapeString(custom))
		}
	} else if len(title) > 0 {
		m.inlines(title, 0, len(title))
	} else {
		label := strings.TrimSpace(header.Title)
		if label == "" {
			label = style.Name
		}
		m.out.WriteString(html.EscapeString(label))
	}
	fmt.Fprintf(&m.out, `</span></%s><div class="callout-content">`, heading)
	if headerBlock != nil {
		if m.doc.LineCount(first) > 1 {
			_, start := m.doc.Line(first, 1)
			body := m.clipQuoteInlines(lead, start, headerBlock.End)
			m.inlineBlockContent("p", body, m.lineAttributeAt(start), false)
		}
		first = headerBlock.Next
	}
	m.blocksFrom(i, first)
	if isProof {
		m.out.WriteString(`<span class="callout-qed" aria-hidden="true">□</span>`)
	}
	fmt.Fprintf(&m.out, "</div></%s>", tag)
}

// clipQuoteInlines keeps the original offsets, links and reference resolution
// while splitting a parser paragraph at the callout's first physical line.
func (m *previewMarkup) clipQuoteInlines(in []parser.Inline, from, to int) []parser.Inline {
	if from >= to {
		return nil
	}
	var kept []parser.Inline
	source := m.doc.Source()
	var appendRange func(int, int)
	appendRange = func(start, end int) {
		for i := start; i < end; i = in[i].Next {
			n := in[i]
			if n.End <= from || n.Start >= to {
				continue
			}
			if n.Start < from || n.End > to {
				n.Start, n.End = max(n.Start, from), min(n.End, to)
				if n.Next == i+1 {
					n.Kind = parser.Text
					n.Text = previewLiteral(source[n.Start:n.End])
				}
			}
			index := len(kept)
			kept = append(kept, n)
			if n.Next > i+1 {
				appendRange(i+1, n.Next)
			}
			kept[index].Next = len(kept)
		}
	}
	appendRange(0, len(in))
	return kept
}

// The PDF preview compares whole document snapshots. Serialize these small,
// immutable preference rows only when they change, keeping that key comparable.
func (p *workspacePreview) snapshotCalloutStyles(styles []callout.Style) string {
	if !slices.Equal(p.exportCallouts, styles) {
		p.exportCallouts = styles
		p.calloutSnapshot = ""
		if len(styles) > 0 {
			data, _ := json.Marshal(styles)
			p.calloutSnapshot = string(data)
		}
	}
	return p.calloutSnapshot
}

func (doc exportDocument) calloutStyles() []callout.Style {
	if doc.calloutStyleSnapshot == "" {
		return nil
	}
	var styles []callout.Style
	if err := json.Unmarshal([]byte(doc.calloutStyleSnapshot), &styles); err != nil {
		return nil
	}
	return styles
}

const previewCalloutCSS = `
  .callout[data-callout] {
    margin-block: var(--doc-paragraph-gap, 16px); padding: 8px 14px;
    border-inline-start: 4px solid var(--callout-accent); border-radius: 6px;
    background: var(--doc-code-background, rgba(127, 127, 127, .08));
    background: color-mix(in srgb, var(--callout-accent) 8%, transparent);
    color: var(--doc-text, CanvasText);
  }
  .callout[data-callout] > .callout-title {
    display: flex; align-items: baseline; gap: .55em; font-size: .95em;
    font-weight: 700; overflow-wrap: anywhere;
  }
  .callout[data-callout] > summary.callout-title { cursor: pointer; list-style: none; }
  .callout[data-callout] > summary.callout-title::-webkit-details-marker { display: none; }
  .callout[data-callout] > summary.callout-title::after {
    content: ""; width: .45em; height: .45em; margin-inline-start: auto;
    align-self: center; border: solid currentColor; border-width: 0 1.5px 1.5px 0;
    transform: rotate(-45deg);
  }
  .callout[data-callout][open] > summary.callout-title::after { transform: rotate(45deg); }
  .callout[data-callout] .callout-icon { flex: 0 0 auto; }
  .callout[data-callout] > .callout-content:not(:empty) { margin-top: 6px; }
  .callout[data-callout] > .callout-content > :first-child { margin-top: 0; }
  .callout[data-callout] > .callout-content > :last-child { margin-bottom: 0; }
  .callout.callout-theorem {
    border: 1px solid color-mix(in srgb, var(--callout-accent) 35%, transparent);
    border-inline-start: 4px solid var(--callout-accent);
  }
  .callout.callout-proof > .callout-content { position: relative; }
  .callout .callout-qed { display: block; text-align: end; font-size: 1em; opacity: .75; margin-top: 4px; }
`
