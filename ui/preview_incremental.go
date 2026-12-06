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
	maxCachedPreviewBytes      = 1 << 20
	maxCachedFenceBytes        = 2 << 20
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
	keySource           string
	block               previewTransportBlock
	scrollLines         []int
	math, mermaid, vega bool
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
	var groups map[int]previewBlockGroup
	independent := len(text) >= minPreviewBlockSourceBytes && len(text) <= maxCachedPreviewBytes
	if independent {
		groups, independent = m.previewBlockGroups()
	}
	if !independent {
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
	for i := 1; i < m.doc.Len(); {
		previous := prior
		prior = i
		block := m.doc.Block(i)
		group, grouped := groups[i]
		end := block.Next
		if grouped {
			end, prior = group.next, group.last
		}
		var key previewBlockKey
		var line int
		if cache != nil {
			candidate := group.source
			if !grouped && m.independentPreviewLeaf(block) {
				candidate = source[block.Start:block.End]
			}
			if candidate != "" {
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
			if grouped {
				shift := line - piece.block.renderedLine
				for _, anchor := range piece.scrollLines {
					m.scrollLines = append(m.scrollLines, anchor+shift)
				}
			} else {
				m.scrollLines = append(m.scrollLines, line)
			}
			if block.Kind == parser.Table && m.standalone == htmlInApp {
				for row := range m.doc.Children(i) {
					m.scrollLines = append(m.scrollLines, m.sourceLineAt(m.doc.Block(row).Start))
				}
			}
			result.reused++
		} else {
			m.out.Reset()
			scrollStart := len(m.scrollLines)
			m.splitHighlightedFence = block.Kind == parser.CodeBlock
			for child := i; child < end; child = m.doc.Block(child).Next {
				m.writeBlock(0, child, previous)
				previous = child
			}
			fence := m.highlightedFence
			m.splitHighlightedFence, m.highlightedFence = false, nil
			html := m.out.String()
			result.rendered++
			if html == "" {
				i = end
				continue
			}
			piece = previewRenderPiece{
				block: makePreviewTransportBlock(html), math: containsPreviewMath(html),
				mermaid: strings.Contains(html, mermaidBlockStart), vega: strings.Contains(html, vegaBlockMarker),
			}
			piece.block.attachFence(fence)
			if grouped && key.source != "" {
				piece.scrollLines = slices.Clone(m.scrollLines[scrollStart:])
			}
		}
		if key.source != "" && line != 0 {
			// Budget the blocks we actually retain, even in code-heavy
			// documents whose complete rendered output is much larger.
			if _, exists := next.blocks[key]; !exists {
				size := len(key.source) + piece.block.size() + 8*len(piece.scrollLines)
				if cachedBlockBytes+size <= maxCachedPreviewBytes {
					if piece.keySource == "" {
						// Detach the cached key from the full document string so
						// previous edit revisions can be garbage-collected.
						piece.keySource = strings.Clone(key.source)
					}
					key.source = piece.keySource
					next.blocks[key] = piece
					cachedBlockBytes += size
				}
			}
		}
		result.blocks = append(result.blocks, piece.block)
		result.bytes += piece.block.size()
		result.math = result.math || piece.math
		result.mermaid = result.mermaid || piece.mermaid
		result.vega = result.vega || piece.vega
		i = end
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

type previewBlockGroup struct {
	last, next int
	source     string
}

func (m *previewMarkup) independentPreviewLeaf(block *parser.Block) bool {
	switch block.Kind {
	case parser.ThematicBreak:
		return true
	case parser.MathBlock:
		return !block.Open
	case parser.Paragraph, parser.Table:
		// References, includes, figures and author HTML can depend on the rest
		// of the document. Detached wiki anchors also look at the next block.
		candidate := m.doc.Source()[block.Start:block.End]
		return !strings.HasPrefix(candidate, "^") && !strings.ContainsAny(candidate, "[<#") &&
			(block.Kind != parser.Table || m.wikiDetachedAnchorAttribute(block) == "")
	default:
		return false
	}
}

// A balanced projected disclosure is one DOM node even when its content
// spans several Markdown blocks. Other raw HTML uses the contiguous path.
func (m *previewMarkup) previewBlockGroups() (map[int]previewBlockGroup, bool) {
	if m.snippets != nil || strings.Contains(m.doc.Source(), "start-multi-column") {
		return nil, false
	}
	var groups map[int]previewBlockGroup
	depth, start, seen := 0, 0, 0
	var source string
	for i := 1; i < m.doc.Len(); i++ {
		block := m.doc.Block(i)
		if block.Kind != parser.HTMLBlock {
			if depth > 0 && source != "" && block.Parent == 0 && !m.independentPreviewLeaf(block) {
				// Preserve heading, figure, code-copy and resource side effects.
				source = ""
			}
			continue
		}
		boundary, ok := m.details[block.Start]
		if !ok || block.Parent != 0 {
			return nil, false
		}
		seen++
		if !boundary.end {
			if depth == 0 {
				start, source = i, boundary.source
			}
			depth++
			continue
		}
		if depth == 0 {
			return nil, false
		}
		depth--
		if depth == 0 {
			if groups == nil {
				groups = make(map[int]previewBlockGroup)
			}
			groups[start] = previewBlockGroup{last: i, next: block.Next, source: source}
		}
	}
	return groups, depth == 0 && seen == len(m.details)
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
			fence = &previewHighlightedFence{tail: tail, key: sha256String(tail)}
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
		// Clone cache keys so they never pin the full document string.
		storeKey := previewFenceKey{language: strings.Clone(language), source: strings.Clone(source)}
		if fence != nil && fence.cacheKey.source != "" {
			storeKey = fence.cacheKey
		} else if fence != nil {
			fence.cacheKey = storeKey
		}
		pass.next[storeKey] = fence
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
