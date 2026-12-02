package ui

import (
	"crypto/sha256"
	"slices"
	"strings"
	"time"

	"cyberwriter/internal/core/markdownhighlight"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const (
	// Syntax spans can make even a short source worth updating by block.
	minPreviewBlockSourceBytes = 16 << 10
	maxCachedPreviewBytes      = 2 << 20
	maxCachedFenceBytes        = 8 << 20
)

type previewRenderCache struct {
	blocks             map[previewBlockKey]previewRenderPiece
	fences             map[previewFenceKey]*previewHighlightedFence
	codeTheme          *editor.Theme
	preserveSoftBreaks bool
}

type previewBlockKey struct {
	kind   parser.Kind
	source string
}

type previewRenderPiece struct {
	block previewTransportBlock
	math  bool
}

type livePreviewRender struct {
	html, title         string
	blocks              []previewTransportBlock
	scrollLines         []int
	bytes               int
	math, mermaid, vega bool
	prepare             time.Duration
	rendered, reused    int
	fenceHits           int
}

func (r livePreviewRender) fullHTML() string {
	if r.blocks == nil {
		return r.html
	}
	var out strings.Builder
	out.Grow(r.bytes)
	for _, block := range r.blocks {
		block.writeMarkup(&out)
	}
	return out.String()
}

// renderLive keeps the shared parse tree, then renders independent blocks.
// Raw HTML and snippet templates can span the AST's top-level boundaries,
// so those documents use the original contiguous renderer.
func (m *previewMarkup) renderLive(text, fallbackTitle string, cache *previewRenderCache, measure bool) (result livePreviewRender) {
	var started time.Time
	if measure {
		started = time.Now()
	}
	m.prepare(text, true)
	m.trackScrollLines = true
	m.scrollLines = nil
	if measure {
		result.prepare = time.Since(started)
	}
	next := previewRenderCache{codeTheme: m.codeTheme, preserveSoftBreaks: m.preserveSoftBreaks}
	if cache != nil {
		pass := &previewFencePass{}
		if cache.codeTheme == m.codeTheme {
			pass.previous = cache.fences
		}
		m.fenceHighlights = pass
		// Fences are independent even when raw HTML or the page size
		// prevents sending a DOM patch.
		defer func() {
			next.fences, result.fenceHits = pass.next, pass.hits
			*cache = next
		}()
	}
	if len(text) < minPreviewBlockSourceBytes || len(text) > maxCachedPreviewBytes || !m.hasPreviewBlockBoundaries() {
		m.blocks(0)
		m.writeSnippetHoverTemplates()
		result.html = m.out.String()
		result.title, result.bytes = m.renderedTitle(fallbackTitle), len(result.html)
		result.math = containsPreviewMath(result.html)
		result.mermaid = strings.Contains(result.html, mermaidBlockStart)
		result.vega = strings.Contains(result.html, vegaBlockMarker)
		slices.Sort(m.scrollLines)
		result.scrollLines = slices.Compact(m.scrollLines)
		return result
	}
	var previousBlocks map[previewBlockKey]previewRenderPiece
	if cache != nil {
		next.blocks = make(map[previewBlockKey]previewRenderPiece, len(cache.blocks))
		if cache.preserveSoftBreaks == m.preserveSoftBreaks {
			previousBlocks = cache.blocks
		}
	}
	m.highlights = markdownhighlight.Markers(m.doc)
	source := m.doc.Source()
	result.blocks = make([]previewTransportBlock, 0, m.doc.Len()-1)
	var prior int
	var cachedBlockBytes int
	for i := range m.doc.Children(0) {
		previous := prior
		prior = i
		block := m.doc.Block(i)
		var key previewBlockKey
		var line int
		if cache != nil && (block.Kind == parser.Paragraph || block.Kind == parser.Table) {
			candidate := source[block.Start:block.End]
			// References, includes, figures and author HTML can depend on
			// other blocks, the Vault index, or per-frame asset budgets.
			// A detached wiki marker also depends on the neighboring block.
			if !strings.HasPrefix(candidate, "^") && !strings.ContainsAny(candidate, "[<#") &&
				(block.Kind != parser.Table || m.wikiDetachedAnchorAttribute(block) == "") {
				key = previewBlockKey{kind: block.Kind, source: candidate}
				line = m.sourceLineAt(block.Start)
			}
		}
		piece, reused := next.blocks[key]
		if !reused && key.source != "" && line != 0 {
			piece, reused = previousBlocks[key]
		}
		if reused && line != 0 {
			piece.block = piece.block.withLine(line)
			m.scrollLines = append(m.scrollLines, line)
			if block.Kind == parser.Table && m.standalone == htmlInApp {
				for row := range m.doc.Children(i) {
					m.scrollLines = append(m.scrollLines, m.sourceLineAt(m.doc.Block(row).Start))
				}
			}
			result.reused++
		} else {
			m.out.Reset()
			m.splitHighlightedFence = block.Kind == parser.CodeBlock
			m.writeBlock(0, i, previous)
			fence := m.highlightedFence
			m.splitHighlightedFence, m.highlightedFence = false, nil
			html := m.out.String()
			result.rendered++
			if html == "" {
				continue
			}
			piece = previewRenderPiece{block: makePreviewTransportBlock(html), math: containsPreviewMath(html)}
			piece.block.attachFence(fence)
			result.mermaid = result.mermaid || strings.Contains(html, mermaidBlockStart)
			result.vega = result.vega || strings.Contains(html, vegaBlockMarker)
		}
		if key.source != "" && line != 0 {
			// Budget the blocks we actually retain, even in code-heavy
			// documents whose complete rendered output is much larger.
			if _, exists := next.blocks[key]; !exists {
				size := len(key.source) + piece.block.size()
				if cachedBlockBytes+size <= maxCachedPreviewBytes {
					next.blocks[key] = piece
					cachedBlockBytes += size
				}
			}
		}
		result.blocks = append(result.blocks, piece.block)
		result.bytes += piece.block.size()
		result.math = result.math || piece.math
	}
	if len(m.footnotes) != 0 {
		m.out.Reset()
		m.writeFootnoteSection()
		footer := m.out.String()
		result.blocks = append(result.blocks, makePreviewTransportBlock(footer))
		result.bytes += len(footer)
		result.math = result.math || containsPreviewMath(footer)
		result.mermaid = result.mermaid || strings.Contains(footer, mermaidBlockStart)
		result.vega = result.vega || strings.Contains(footer, vegaBlockMarker)
	}
	result.title = m.renderedTitle(fallbackTitle)
	slices.Sort(m.scrollLines)
	result.scrollLines = slices.Compact(m.scrollLines)
	return result
}

func (m *previewMarkup) hasPreviewBlockBoundaries() bool {
	if len(m.details) != 0 || m.snippets != nil {
		return false
	}
	for i := 1; i < m.doc.Len(); i++ {
		if m.doc.Block(i).Kind == parser.HTMLBlock {
			return false
		}
	}
	return true
}

type previewFenceKey struct{ language, source string }

type previewFencePass struct {
	previous, next map[previewFenceKey]*previewHighlightedFence
	bytes, hits    int
}

// Only reuse the highlighted content. The anchor and clipboard address
// still come from the current preview frame, including after edits above it.
func (m *previewMarkup) writeLiveHighlightedFence(language, anchor, source string) bool {
	pass := m.fenceHighlights
	if pass == nil {
		return m.writeHighlightedFence(language, anchor, source)
	}
	key := previewFenceKey{language, source}
	fence, current := pass.next[key]
	found := current
	if !current {
		fence, found = pass.previous[key]
	}
	if found {
		pass.hits++
	} else {
		fragment := previewMarkup{codeTheme: m.codeTheme}
		if fragment.writeHighlightedFence(language, "", source) {
			tail := strings.TrimPrefix(fragment.out.String(), "<pre")
			fence = &previewHighlightedFence{tail: tail, key: sha256.Sum256([]byte(tail))}
		}
	}
	size := len(language) + len(source)
	if fence != nil {
		size += len(fence.tail) + sha256.Size
	}
	if !current && pass.bytes+size <= maxCachedFenceBytes {
		if pass.next == nil {
			pass.next = make(map[previewFenceKey]*previewHighlightedFence, len(pass.previous))
		}
		pass.next[key] = fence
		pass.bytes += size
	}
	if fence == nil {
		return false
	}
	m.out.WriteString("<pre")
	m.out.WriteString(anchor)
	if m.splitHighlightedFence {
		m.highlightedFence = fence
	} else {
		m.out.WriteString(fence.tail)
	}
	return true
}
