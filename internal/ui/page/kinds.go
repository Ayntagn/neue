package page

import (
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// Each kind of object the page draws is one renderer, looked up by its
// kind: the page's loops call it and nothing outside it names the kind or
// reads what it keeps on its unit or segment. A kind without a renderer
// of its own stacks its surfaces, or is a rule when it has none.

// objectKind lays out and draws one kind of block object.
type objectKind interface {
	// lay lays u out at width: its surfaces placed, its height, box,
	// drawn and frame, as in asks.
	lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, in objectIn)
	// paint draws the object beneath its surfaces' panels, and gives how
	// strongly its panel surfaces show.
	paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32
	// holds is what it holds open besides its surfaces, which its room
	// springs on.
	holds(u *unitLayout) int
	// caretX is where a caret in surface s stands across, in the page,
	// when the object places it itself.
	caretX(el *Element, u *unitLayout, s *surfaceLayout) (float32, bool)
	// over draws what the object shows over its surfaces' text.
	over(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32)
	// cover is the box surface s stands in, in its unit, when the object
	// sets its surfaces in boxes, as a table its cells: a point in it is
	// in the surface, and what covers all of the surface fills it.
	cover(u *unitLayout, s *surfaceLayout) (ui.Rect, bool)
	// reach is where in the page the pointer is by it, as its controls
	// follow the pointer; empty where it calls up nothing (controls.go).
	reach(el *Element, u *unitLayout) ui.Rect
	// controls are what it offers the pointer over it, bottom to top
	// (controls.go).
	controls(el *Element, u *unitLayout) []control
	// step moves what it moves on to the paint's time, before the page is
	// laid out, and sets what it asks of its own layout (springs.go).
	step(el *Element, u *unitLayout, in *objectIn)
	// follow follows the pointer as the page is built, by what the last
	// layout set out (controls.go).
	follow(el *Element, c components.Clock, u *unitLayout)
	// settle sets its layout as the page remembers it, as it is laid out
	// and, stepping it on to the paint's time, as it is painted (frame); it
	// reports whether it still moves.
	settle(el *Element, u *unitLayout, frame bool) bool
	// chrome draws its controls over the page, at the paint's time; it
	// reports whether they still move besides their springs.
	chrome(el *Element, p *ui.Painter, u *unitLayout, ox, oy float32) bool
	// wheel scrolls it by dx across at the page point x, y, by hand, and
	// reports whether it took the wheel.
	wheel(el *Element, u *unitLayout, x, y float32, ev ui.InputEvent, dx float32) bool
	// canPan reports whether u can scroll further across in dir.
	canPan(el *Element, u *unitLayout, dir float32) bool
	// pan shifts u's horizontal scroll directly by dx and reports whether
	// the scroll changed.
	pan(el *Element, u *unitLayout, dx float32) bool
	// reveal brings the caret, at pc in it, into view within it.
	reveal(el *Element, pc place, now time.Time)
	// revealCells brings a cell selection's head into view within u.
	revealCells(el *Element, u *unitLayout, cells doc.CellRange, now time.Time)
	// anchor is how far the place it holds under the pointer moved from
	// was, drawn at wasY, to u, as the page is laid out again: the page
	// scrolls by it, so the place stays put.
	anchor(el *Element, was *unitLayout, wasY float32, u *unitLayout) (float32, bool)
	// margins is whether its layout reads the page's margins (Metrics.Reach):
	// only what does is laid out again as the margins change.
	margins() bool
}

// baseKind is what a kind does where it does nothing of its own: it holds
// nothing open, places no caret, draws nothing over its text, sets its
// surfaces in no boxes, has no reach and offers no controls, moves nothing,
// follows and draws nothing over the page, scrolls nothing within it,
// holds no place and reads no margins.
type baseKind struct{}

func (baseKind) holds(*unitLayout) int                                        { return 0 }
func (baseKind) caretX(*Element, *unitLayout, *surfaceLayout) (float32, bool) { return 0, false }
func (baseKind) over(*Element, *ui.Painter, *unitLayout, float32, float32)    {}
func (baseKind) cover(*unitLayout, *surfaceLayout) (ui.Rect, bool)            { return ui.Rect{}, false }
func (baseKind) reach(*Element, *unitLayout) ui.Rect                          { return ui.Rect{} }
func (baseKind) controls(*Element, *unitLayout) []control                     { return nil }
func (baseKind) step(*Element, *unitLayout, *objectIn)                        {}
func (baseKind) follow(*Element, components.Clock, *unitLayout)               {}
func (baseKind) settle(*Element, *unitLayout, bool) bool                      { return false }
func (baseKind) chrome(*Element, *ui.Painter, *unitLayout, float32, float32) bool {
	return false
}
func (baseKind) wheel(*Element, *unitLayout, float32, float32, ui.InputEvent, float32) bool {
	return false
}
func (baseKind) canPan(*Element, *unitLayout, float32) bool                  { return false }
func (baseKind) pan(*Element, *unitLayout, float32) bool                     { return false }
func (baseKind) reveal(*Element, place, time.Time)                           {}
func (baseKind) revealCells(*Element, *unitLayout, doc.CellRange, time.Time) {}
func (baseKind) anchor(*Element, *unitLayout, float32, *unitLayout) (float32, bool) {
	return 0, false
}
func (baseKind) margins() bool { return false }

// inlineKind lays out and draws one kind of inline object in its line.
type inlineKind interface {
	// lay completes the object's segment and gives the span its box
	// takes in the line.
	lay(lc *layoutCache, sg seg, style present.Style, m Metrics) (seg, ui.Span)
	// paint draws the object in its box o.
	paint(el *Element, p *ui.Painter, sg seg, o ui.Rect)
	// step moves what it moves on to the paint's time, before the page is
	// laid out.
	step(el *Element, sg seg)
}

var (
	objectKinds = map[doc.Kind]objectKind{
		profile.Figure:          figureKind{},
		profile.Math:            mathKind{},
		profile.Table:           tableKind{},
		profile.KindCallout:     calloutKind{},
		profile.KindDisclosure:  disclosureKind{},
		profile.KindFrontmatter: frontmatterKind{},
		profile.KindRawBlock:    rawBlockKind{},
	}
	inlineKinds = map[doc.Kind]inlineKind{profile.Formula: formulaKind{}}
)

// kindOf is the renderer of an object presentation.
func kindOf(p *present.Presentation) objectKind {
	if k, ok := objectKinds[p.Kind]; ok {
		return k
	}
	if len(p.Surfaces) > 0 {
		return stackKind{}
	}
	return ruleKind{}
}

// stackKind stacks an object's surfaces, as text units stand.
type stackKind struct{ baseKind }

func (stackKind) lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, _ objectIn) {
	lc.layStack(u, p, comp, th, m, width, false)
	u.box = ui.Rect{W: width, H: u.h}
}
func (stackKind) paint(*Element, *ui.Painter, *unitLayout, float32, float32) float32 { return 0 }

// ruleKind draws an object with no text as a rule across its column.
type ruleKind struct{ baseKind }

func (ruleKind) lay(_ *layoutCache, u *unitLayout, _ *present.Presentation, _ *policy.Composition, _ present.Theme, m Metrics, width float32, _ objectIn) {
	u.h = lineHeight(m, m.Body)
	u.box = ui.Rect{W: width, H: u.h}
}
func (ruleKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	mid := uy + u.h/2
	p.Line(ux, mid, ux+u.box.W, mid, 1, el.Theme.Prose.Subtle)
	return 0
}

// figureKind draws a figure: its picture over its caption.
type figureKind struct{ baseKind }

func (figureKind) lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, in objectIn) {
	lc.layFigure(u, p, comp, th, m, width, in)
}
func (figureKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	el.paintFigure(p, u, ux, uy, el.paintNow, el.animate)
	return 0
}

// caretX stands a caret in an empty caption at its hint's start.
func (figureKind) caretX(el *Element, u *unitLayout, s *surfaceLayout) (float32, bool) {
	if !el.hinted(u) {
		return 0, false
	}
	_, x := hintOf(u, el.Editor.theme, el.Editor.metrics)
	return u.x + s.x + x, true
}

// mathKind draws a math block: its display over its source, a panel.
type mathKind struct{ baseKind }

func (mathKind) lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, _ objectIn) {
	lc.layStack(u, p, comp, th, m, width, true)
	layMath(u, lc, m, width)
}
func (mathKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	return el.paintMath(p, u, ux, uy)
}

func (mathKind) reach(_ *Element, u *unitLayout) ui.Rect {
	if u.math == nil || !u.math.open {
		return ui.Rect{}
	}
	return frameOf(u, u.x, u.y)
}

func (mathKind) controls(el *Element, u *unitLayout) []control {
	if u.math == nil || !u.math.open {
		return nil
	}
	rect := el.dialectPillRect(frameOf(u, u.x, u.y), u.math.dialect, true)
	key := controlKey{unit: u.pres.Unit, part: partDialect}
	return []control{el.dialectControl(u.pres.Unit, key, rect, u.math.dialect)}
}

// holds is its panel open and its display set.

func (mathKind) step(el *Element, u *unitLayout, _ *objectIn) {
	if u.math != nil {
		el.stepMath(u.pres.Unit, u.math.mathSet, u.math.open)
	}
}

func (mathKind) holds(u *unitLayout) int {
	n := 0
	if u.math.open {
		n++
	}
	if u.math.box != nil {
		n += 2
	}
	return n
}

// formulaKind draws an inline formula as its math, on the baseline.
type formulaKind struct{}

func (formulaKind) lay(lc *layoutCache, sg seg, style present.Style, m Metrics) (seg, ui.Span) {
	ms := lc.typeset(sg.node.ID(), sg.node.Text(), profile.MathDialectOf(sg.node), false, m.Body*style.Size, 0)
	sp := span("￼", style, m)
	sg.text, sg.math = sg.node.Text(), ms
	sg.segFace = &segFace{face: span(locales.FormulaHint(), style, m)}
	sg.face.Italic = true
	if ms.box != nil {
		sp.ObjectWidth = ms.to - ms.from + mathPad*2
		sp.ObjectHeight, sp.ObjectDescent = ms.ascent, ms.descent
	} else {
		// No math yet: the formula stands as its hint, shaped once here.
		lay := ui.ShapeRichTextWith([]ui.Span{sg.face}, ui.Font{Family: sg.face.Font, Size: sg.face.Size, Italic: true}, ui.TextShape{})
		sg.shaped = lay
		w, _ := lay.Size()
		sp.ObjectWidth = w + mathPad*2
		sp.ObjectHeight, sp.ObjectDescent = sg.face.Size*0.75, sg.face.Size*0.25
	}
	return sg, sp
}
func (formulaKind) paint(el *Element, p *ui.Painter, sg seg, o ui.Rect) { el.paintInline(p, sg, o) }
func (formulaKind) step(el *Element, sg seg)                            { el.stepMath(sg.node.ID(), sg.math, sg.open) }
