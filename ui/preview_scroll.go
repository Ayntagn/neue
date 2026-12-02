package ui

import (
	_ "embed"
	"log"
	"sort"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
)

const previewScrollEvent = "cyberwriter:preview-scroll"
const previewPaddingEvent = "cyberwriter:preview-padding"
const previewOutlineAnchorPrefix = "outline-heading:"

var previewScrolled = mygo.NewEvent[previewScrollTarget](previewScrollEvent)
var previewPaddingChanged = mygo.NewEvent[bool](previewPaddingEvent)

type previewScrollTarget struct {
	Document   uint64  `json:"document"`
	Revision   uint64  `json:"revision"`
	Percentage float64 `json:"percentage"`
	Line       int     `json:"line,omitempty"`
	Heading    int     `json:"heading,omitempty"`
	Position   float64 `json:"position,omitempty"`
	Lines      int     `json:"lines,omitempty"`
	Passive    bool    `json:"passive,omitempty"`
	Disabled   bool    `json:"disabled,omitempty"`
}

type previewOutlineTarget struct {
	line    int
	version uint64
}

func (tab *workspaceTab) pendingOutlineLine() int {
	if tab == nil || tab.draft == nil || tab.previewOutline.line == 0 {
		return 0
	}
	if tab.previewOutline.version != tab.draft.Version() {
		tab.previewOutline = previewOutlineTarget{}
	}
	return tab.previewOutline.line
}

func (p *workspacePreview) revealOutlineHeading(app *workspaceWindow) {
	line := app.workspaceTab.pendingOutlineLine()
	if line == 0 {
		return
	}
	mode := app.displayedMode()
	if !app.hasMarkdownPreviewOutline() || (mode != previewMode && mode != splitMode) ||
		!p.ready || p.view == nil || p.view.IsDestroyed() || p.revision == 0 || p.refreshPending ||
		p.tab != app.workspaceTab || p.draft != app.draft || p.path != app.document.Path || p.sourceVersion != app.draft.Version() ||
		p.kind != documentMarkdown {
		return
	}
	// Follow any source sync event from this frame. The clicked heading wins
	// over the source pane's proportional scroll target.
	target := previewScrollTarget{Document: p.document, Revision: p.revision, Heading: line}
	if err := previewScrolled.EmitPage(p.view.Page(), target); err != nil {
		log.Printf("Reveal preview outline heading: %v", err)
		return
	}
	app.previewOutline = previewOutlineTarget{}
}

type sourceScrollPosition struct {
	editor        *editor.State
	page          *mygo.Page
	document      uint64
	revision      uint64
	width         float32
	height, y     float64
	lineBased     bool
	scrollPastEnd bool
}

// EV-UI-059: the main window routes source motion to the mounted preview.
func (p *workspacePreview) syncSource(app *workspaceWindow, width float32) {
	if app.multiFile.active || app.workspaceTab == nil || app.code == nil || app.draft == nil || app.drawing != nil ||
		app.displayedMode() != splitMode || !app.preferences.ScrollSyncEnabled || p.scrollPage == nil {
		p.stopSourceScroll()
		return
	}
	kind := app.previewDocumentType()
	if kind != documentHTML && (p.tab != app.workspaceTab || p.draft != app.draft ||
		p.path != app.document.Path || p.kind != kind || p.sourceVersion != app.draft.Version() || p.refreshPending) {
		// A throttled preview still has the line map for the previous draft.
		return
	}
	vault, outline := app.visibleSidebars()
	sourceWidth := app.documentPaneWidths(width, vault, outline, true).source
	prefs := app.preferences
	current := sourceScrollPosition{
		editor: app.code, page: p.scrollPage, document: p.document, revision: p.revision,
		width: sourceWidth, height: app.code.ViewportHeight(), y: app.code.ScrollY(),
		lineBased: prefs.UseLineBasedScrollSync, scrollPastEnd: prefs.ScrollPastEnd,
	}
	target, moved := p.sourceScroll.observe(current, kind == documentMarkdown, p.scrollLines)
	if moved {
		if err := previewScrolled.EmitPage(current.page, target); err != nil {
			log.Printf("Scroll document preview: %v", err)
		}
	}
}

func (p *workspacePreview) stopSourceScroll() {
	last := p.sourceScroll
	p.sourceScroll = sourceScrollPosition{}
	if last.page != nil {
		revision := last.revision
		if last.document == p.document {
			revision = max(revision, p.revision)
		}
		_ = previewScrolled.EmitPage(last.page, previewScrollTarget{
			Document: last.document, Revision: revision, Disabled: true,
		})
	}
}

func (previous *sourceScrollPosition) observe(current sourceScrollPosition, anchored bool, anchors []int) (previewScrollTarget, bool) {
	if current.height <= 0 {
		return previewScrollTarget{}, false
	}
	last := *previous
	*previous = current
	fresh := last.editor != current.editor || last.page != current.page || last.document != current.document
	if last == current || (fresh && current.y == 0) {
		return previewScrollTarget{}, false
	}
	source := current.editor
	lines := source.Buffer.LineCount()
	target := previewScrollTarget{
		Document: current.document, Revision: current.revision,
		Passive: !fresh && current.y == last.y && current.lineBased == last.lineBased,
	}
	extent := source.LineTop(lines) - current.height
	if extent > 0 {
		target.Percentage = min(1, max(0, current.y/extent))
	}
	if (anchored && current.y == 0) || (!current.lineBased && !anchored) || lines == 0 {
		return target, true
	}
	line := max(1, sort.Search(lines, func(i int) bool { return source.LineTop(i) > current.y }))
	if current.lineBased {
		target.Line = line
		if anchored {
			target.Lines = lines
		}
	} else {
		target.Position = interpolatedSourceLine(source, current.y, line, lines, anchors)
		target.Lines = lines
	}
	return target, true
}

// Project the actual wrapped source height between the same two lines used by
// the preview. A short blank line should not weigh as much as a wrapped paragraph.
func interpolatedSourceLine(source *editor.State, y float64, line, lines int, anchors []int) float64 {
	next := sort.SearchInts(anchors, line+1)
	start, end := 1, lines+1
	if next > 0 {
		start = anchors[next-1]
	}
	if next < len(anchors) {
		end = anchors[next]
	}
	top, bottom := source.LineTop(start-1), source.LineTop(end-1)
	if bottom <= top {
		return float64(start)
	}
	progress := min(1, max(0, (y-top)/(bottom-top)))
	return float64(start) + progress*float64(end-start)
}

//go:embed preview_scroll.js
var previewScrollJS string

const previewScrollCSS = `
html[data-cw-scroll-past-end] body::after { content: ""; display: block; height: 70vh; }
`

func htmlPreviewScrollScript() string {
	return `(() => {` + previewScrollJS + `
window.mygo.on("` + previewScrollEvent + `", scrollPreview);
window.mygo.on("` + previewPaddingEvent + `", setPreviewScrollPadding);
})();`
}
