package ui

import (
	"sort"
	"strconv"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

type nativeMarkdownSpan struct{ start, end int }

type nativeMarkdownEdit struct {
	source, rendered nativeMarkdownSpan
	atomic           bool
}

// Each stage records ordered byte spans in its own input and output.
type nativeMarkdownStage []nativeMarkdownEdit

func (stage *nativeMarkdownStage) record(start, end, renderedStart, renderedEnd int, atomic bool) {
	if stage != nil {
		*stage = append(*stage, nativeMarkdownEdit{
			source: nativeMarkdownSpan{start, end}, rendered: nativeMarkdownSpan{renderedStart, renderedEnd}, atomic: atomic,
		})
	}
}

type nativeMarkdownProjection struct {
	origin           previewResourceOrigin
	extensions       parser.Extensions
	source, rendered string
	stages           [3]nativeMarkdownStage
	anchors          map[string]int
	missingNotes     map[string]string
	disclosure       func(*parser.Document, int) (markdown.Disclosure, bool)
	copy             func(int, int) (int, int, string)
}

type nativeMarkdownReader struct {
	app        *workspaceWindow
	assets     previewResourceOrigin
	options    *markdown.Options
	images     *nativePreviewImages
	projection nativeMarkdownProjection
	noteEmbeds nativeNoteEmbeds
}

func (reader *nativeMarkdownReader) reset(app *workspaceWindow, tab *workspaceTab, assets previewResourceOrigin, options *markdown.Options) {
	*reader = nativeMarkdownReader{app: app, assets: assets, options: options}
	reader.noteEmbeds = nativeNoteEmbeds{app: app, parent: options, svg: app.svgPreview}
	reader.images = assets.enableNativeMarkdownImages(options, app.svgPreview)
	options.AnchorBlock = reader.projection.anchorBlock
	options.AnchorAlign = mygoui.ScrollStart
	options.OnLink = func(destination string) {
		if reader.options == options {
			reader.followLink(app, tab, destination)
		}
	}
}

func (reader *nativeMarkdownReader) draw(c *mygoui.Context, tab *workspaceTab, source string, origin previewResourceOrigin) mygoui.Element {
	options := reader.options
	extensions := options.Extensions
	if extensions == 0 {
		extensions = parser.Default
	}
	state := &reader.projection
	projected := state.source != source || state.origin != origin || state.extensions != extensions
	if projected {
		state.prepare(source, extensions, origin)
	}
	dependencies := reader.noteEmbeds.dependencies
	if projected || dependencies != nil && dependencies.stale {
		reader.noteEmbeds.prepare(state.rendered, state.source, extensions, origin)
	}
	reader.app.observeNativeNoteDependencies(reader.noteEmbeds.dependencies)
	anchor := tab.previewAnchor
	if line := tab.pendingOutlineLine(); line > 0 {
		anchor = previewOutlineAnchorPrefix + strconv.Itoa(line)
		tab.previewOutline = previewOutlineTarget{}
	}
	if anchor != "" {
		options.Anchor = anchor
		options.AnchorVersion++
		tab.previewAnchor = ""
	}
	// Keep the same options and image cache across layout and decode frames.
	options.Disclosure = state.disclosure
	options.ProjectCopy = state.copy
	reader.images.observe(reader.app)
	return markdown.View(c, state.rendered, options)
}

func (state *nativeMarkdownProjection) prepare(source string, extensions parser.Extensions, origin previewResourceOrigin) {
	*state = nativeMarkdownProjection{source: source, extensions: extensions, origin: origin}
	body := rewriteNativeWikilinks(source, extensions, origin, &state.stages[0], state.wikiNoteDestination)
	body = rewritePreviewComments(body, extensions, &state.stages[1])
	body = projectNativeHighlights(body, extensions, &state.stages[2])
	state.rendered, state.disclosure = projectNativeDetails(body, extensions)
	state.rendered, state.anchors = nativeWikiBlockAnchors(state.rendered, extensions)
	if state.rendered != source {
		state.copy = state.originalSelection
	}
}

func (state *nativeMarkdownProjection) originalSelection(start, end int) (int, int, string) {
	if start == 0 && end == len(state.rendered) {
		return start, end, state.source
	}
	if start == end {
		return start, end, ""
	}
	first, textStart := state.originalBoundary(start, false)
	last, textEnd := state.originalBoundary(end, true)
	return first, last, state.source[textStart:textEnd]
}

func (state *nativeMarkdownProjection) originalBoundary(at int, end bool) (int, int) {
	projected := at
	for i := len(state.stages) - 1; i >= 0; i-- {
		original, snapped := state.stages[i].originalOffset(at, end)
		if snapped != at {
			// Balance surrounding Markdown at the outside of the original token.
			projected = snapped
			for _, later := range state.stages[i+1:] {
				projected = later.renderedOffset(projected, end)
			}
		}
		at = original
	}
	return projected, at
}

func (stage nativeMarkdownStage) originalOffset(at int, end bool) (int, int) {
	i := sort.Search(len(stage), func(i int) bool {
		boundary := stage[i].rendered.end
		// At a removed comment, the starting boundary follows it and the
		// ending boundary precedes it.
		return boundary > at || end && boundary == at
	})
	if i == len(stage) || at < stage[i].rendered.start {
		if i == 0 {
			return at, at
		}
		prev := stage[i-1]
		return at + prev.source.end - prev.rendered.end, at
	}
	edit := stage[i]
	if at == edit.rendered.start {
		return edit.source.start, at
	}
	if at == edit.rendered.end {
		return edit.source.end, at
	}
	if end {
		if edit.atomic {
			at = edit.rendered.end
		}
		return edit.source.end, at
	}
	if edit.atomic {
		at = edit.rendered.start
	}
	return edit.source.start, at
}

func (stage nativeMarkdownStage) renderedOffset(at int, end bool) int {
	i := sort.Search(len(stage), func(i int) bool { return stage[i].source.end >= at })
	if i == len(stage) || at < stage[i].source.start {
		if i == 0 {
			return at
		}
		prev := stage[i-1]
		return at + prev.rendered.end - prev.source.end
	}
	edit := stage[i]
	if at == edit.source.start || at < edit.source.end && !end {
		return edit.rendered.start
	}
	return edit.rendered.end
}
