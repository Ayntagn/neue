package page

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/motion"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

// A figure is drawn as its picture, at its span of the column or its own
// size, over its caption. The layout keeps the picture's room from its
// recorded size, so a figure takes its place before its picture is read:
// its place shows first, as quiet as an inset, and the picture fades in
// over it once decoded, with a hairline keeping a picture as light as the
// page from bleeding into it.
//
// The caption is the figure's text, under the picture. An empty one is
// presented only while the figure is selected or the caret is in it, so a
// figure without one takes no room for it; its line opens as the figure is
// selected, the page below gliding down, Escape or a click there writes
// one, and it closes again once neither holds and it is still empty.
//
// Held whole by the selection, a figure wears the ring every object does
// (objects.go), never a wash over its picture; selected alone, or under
// the pointer, it shows the grips it resizes from. A resize is the
// renderer's until release, when it commits as one ResizeFigure.

const (
	// gapBarRoom sets an object's gap carets off what it draws, beyond
	// the outline drawn around it (paints.go).
	gapBarRoom = objectOutset + 3
	// figureMin is the narrowest a figure is drawn.
	figureMin = 48
	// gripWidth and gripInset shape and place a resize grip.
	gripWidth, gripInset = 6, 8
	// figureFloatMinColumn is the minimum column width before floats fall back to block.
	figureFloatMinColumn = 380
	// figureFloatDefaultMargin is the default horizontal margin for floated figures.
	figureFloatDefaultMargin = 16
	// figureFloatGap, figureFloatVSpace, figureFloatMinWidth, figureFloatMaxShare,
	// and figureFloatMinText govern true CSS-style float wrapping beside prose.
	figureFloatGap      = 20
	figureFloatVSpace   = 12
	figureFloatMinWidth = 120
	figureFloatMaxShare = 0.70
	figureFloatMinText  = 220
	// figureEditChipSize and figureEditChipInset size and place the selected-figure edit chip.
	figureEditChipSize  = 22
	figureEditChipInset = 8
)

// captionGap is the room between a picture and its caption.
func captionGap(m Metrics) float32 { return m.Body * 0.5 }

// figureRadius rounds a picture's corners.
func figureRadius(m Metrics) float32 { return m.Body * 0.35 }

// A picture is drawn as large as reads well, never more:
//
//   - at its own size, a pixel to a DIP, at most the column: a small or
//     low-resolution picture is never scaled up past its pixels, so it
//     stays sharp, and keeps a least width only if it has that many;
//   - no taller than figureTall of the window's height (at least
//     figureTallLines lines of body text; figureColumn of the column on a
//     page laid out still, with no window), so one picture never takes the
//     window: a tall one narrows to fit, down to figureNarrow of the
//     column;
//   - a picture still taller at that width, a long screenshot or a scroll
//     of a page, shows its top at that height, fading out below to say
//     there is more;
//   - a span the writer set by resizing is kept as set, a long picture
//     cropped as above, so a resize only ever changes the width;
//   - a picture whose size is unknown takes the column at sixteen by nine.

const (
	figureTall      = 0.5
	figureTallLines = 6
	figureColumn    = 0.9
	figureNarrow    = 0.35
	// figureFadeRoom is how much of a cropped picture's height fades out.
	figureFadeRoom = 0.18
)

// figureFit is how a picture is drawn: its box, and the share of its
// height the box shows from its top (1 for all of it).
type figureFit struct {
	w, h, shown float32
}

// parseFigureLength parses a CSS/HTML length string ("50%", "480", "480px")
// against column width. Empty and "auto" return (0, false).
func parseFigureLength(raw string, column float32) (float32, bool) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "auto" {
		return 0, false
	}
	if strings.HasSuffix(s, "%") {
		v, err := strconv.ParseFloat(strings.TrimSpace(strings.TrimSuffix(s, "%")), 64)
		if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return 0, false
		}
		return column * float32(v) / 100, true
	}
	s = strings.TrimSpace(strings.TrimSuffix(s, "px"))
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || v <= 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return float32(v), true
}

// effectiveFigureFloat returns the active float mode for shape in a column of
// width DIPs, falling back to FloatNone for inline images or narrow panes.
func effectiveFigureFloat(shape profile.Shape, width float32) profile.FloatMode {
	if shape.Inline || width < figureFloatMinColumn {
		return profile.FloatNone
	}
	return shape.Float
}

// figureFloatActive reports whether a figure with fitted width fitW can actively
// float beside sibling prose without violating the minimum text column or size
// bounds. Stored float intent is never mutated when temporarily falling back.
func figureFloatActive(shape profile.Shape, width, fitW float32) (profile.FloatMode, float32) {
	eff := effectiveFigureFloat(shape, width)
	if eff == profile.FloatNone {
		return profile.FloatNone, 0
	}
	hspace := max(float32(shape.HSpace), figureFloatGap)
	if fitW > width*figureFloatMaxShare || fitW < figureFloatMinWidth || (width-fitW-hspace) < figureFloatMinText {
		return profile.FloatNone, 0
	}
	return eff, hspace
}

// figureSize fits a figure's picture to a column width wide.
func figureSize(shape profile.Shape, width float32, m Metrics) figureFit {
	pw, ph := float32(shape.Width), float32(shape.Height)
	unknownSize := pw <= 0 || ph <= 0
	if unknownSize {
		pw, ph = width, width*9/16
	}
	tall := width * figureColumn
	if m.Window > 0 {
		tall = m.Window * figureTall
	}
	tall = max(tall, m.Body*m.Spacing*figureTallLines)
	least := min(float32(figureMin), pw)

	effFloat := effectiveFigureFloat(shape, width)
	maxW := width
	if shape.Inline {
		if shape.HSpace > 0 {
			maxW = max(width-2*float32(shape.HSpace), least)
		}
	} else if effFloat != profile.FloatNone {
		margin := float32(shape.HSpace)
		if margin <= 0 {
			margin = figureFloatDefaultMargin
		}
		maxW = max(width-margin, least)
	} else if shape.HSpace > 0 {
		if shape.Align == profile.AlignCenter {
			maxW = max(width-2*float32(shape.HSpace), least)
		} else {
			maxW = max(width-float32(shape.HSpace), least)
		}
	}

	dw, hasDW := parseFigureLength(shape.DisplayWidth, width)
	dh, hasDH := parseFigureLength(shape.DisplayHeight, width)

	if hasDW || hasDH {
		var w, h float32
		switch {
		case hasDW && hasDH:
			w = min(max(dw, least), maxW)
			h = max(dh, 16)
			return figureFit{w: w, h: h, shown: 1}
		case hasDW:
			w = min(max(dw, least), maxW)
			h = w * ph / pw
		default: // hasDH only
			h = max(dh, 16)
			w = h * pw / ph
			if w > maxW {
				w = maxW
				h = w * ph / pw
			} else if w < least {
				w = least
				h = w * ph / pw
			}
			return figureFit{w: w, h: h, shown: 1}
		}
		fit := figureFit{w: w, h: h, shown: 1}
		if fit.h > tall {
			fit.shown, fit.h = tall/fit.h, tall
		}
		return fit
	}

	var w float32
	if shape.Span > 0 {
		w = width * float32(shape.Span) / profile.SpanFull
	} else {
		capW := maxW
		if effFloat != profile.FloatNone {
			capW = min(maxW, width*0.5)
		} else if shape.Inline {
			tall = min(tall, max(m.Body*m.Spacing*4, 96))
			if unknownSize {
				capW = min(maxW, min(width*0.4, 240))
			}
		}
		w = min(pw, capW)
		if h := w * ph / pw; h > tall {
			// Narrow a tall picture to fit, but not to a sliver.
			w = max(tall*pw/ph, min(capW*figureNarrow, w))
		}
	}
	w = min(max(w, least), maxW)
	fit := figureFit{w: w, h: w * ph / pw, shown: 1}
	if fit.h > tall {
		fit.shown, fit.h = tall/fit.h, tall
	}
	return fit
}

// layFigure lays a figure out: its picture's box, and its caption under it
// in the picture's alignment.
func (lc *layoutCache) layFigure(u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, in objectIn) {
	shape := profile.ShapeOf(p.Node)
	if in.span >= 0 {
		shape.Span = in.span
	}
	if in.picW > 0 && in.picH > 0 {
		shape.Width, shape.Height = in.picW, in.picH
	}
	u.figure = &shape
	fit := figureSize(shape, width, m)
	w, h := fit.w, fit.h
	u.crop = fit.shown
	x := float32(0)
	align := ui.Start
	effFloat, floatHSpace := figureFloatActive(shape, width, w)
	u.floated = effFloat
	u.floatHSpace = floatHSpace
	u.floatVSpace = max(float32(shape.VSpace), figureFloatVSpace)
	switch {
	case shape.Inline:
		x = min(float32(shape.HSpace), max(width-w, 0))
		align = ui.Start
	case effFloat == profile.FloatLeft:
		x, align = 0, ui.Start
	case effFloat == profile.FloatRight:
		x, align = max(width-w, 0), ui.End
	case shape.Float != profile.FloatNone:
		// Stored float intent temporarily falls back to centered block when
		// the column or image width cannot satisfy float wrapping rules.
		x, align = (width-w)/2, ui.Center
	default:
		switch shape.Align {
		case profile.AlignCenter:
			x, align = (width-w)/2, ui.Center
		case profile.AlignEnd:
			x, align = max(width-w-float32(shape.HSpace), 0), ui.End
		default:
			x, align = min(float32(shape.HSpace), max(width-w, 0)), ui.Start
		}
	}
	vspaceTop := float32(shape.VSpace)
	vspaceBot := float32(shape.VSpace)
	if effFloat != profile.FloatNone {
		// Align the floated picture's top smoothly with the first wrapped
		// prose line's cap height when no larger explicit VSpace is set.
		capOffset := float32(math.Round(float64(m.Body*(m.Spacing-1)/2 + m.Body*0.08)))
		if vspaceTop < capOffset {
			vspaceTop = capOffset
		}
	}
	u.box = ui.Rect{X: x, Y: vspaceTop, W: w, H: h}
	u.h = vspaceTop + h + vspaceBot
	capW := width
	capX := float32(0)
	capGap := captionGap(m)
	if effFloat != profile.FloatNone {
		capW = max(w, figureMin)
		capX = x
		capGap = 6
	}
	for i, s := range p.Surfaces {
		sl := lc.laySurface(i, s, p, comp, th, m, ui.TextShape{Width: capW, Align: align})
		sl.x = capX
		sl.y = u.box.Y + u.box.H + capGap
		u.surfaces = append(u.surfaces, sl)
		// A caption with text shows; an empty one only while the figure
		// is held, to write in, and takes no room otherwise.
		sl.shown = sl.open || sl.text != ""
		if sl.shown {
			u.h = sl.y + sl.h + vspaceBot
		}
	}
}

// figureResize is a resize from a figure's grip, the page's drag until
// release: the figure, the grip's side, where the press started and the
// span it previews.
type figureResize struct {
	el     *Element
	node   doc.ID
	side   float32 // -1 for the start side's grip, 1 for the end's
	x0, w0 float32
	both   bool // a centered figure grows from both sides
	width  float32
	span   int
}

// spanAt is the span a resize previews with the pointer at x.
func (r *figureResize) spanAt(x float32) int {
	d := (x - r.x0) * r.side
	if r.both {
		d *= 2
	}
	w := min(max(r.w0+d, figureMin), r.width)
	return int(math.Round(float64(w / r.width * profile.SpanFull)))
}

// label names the span a resize previews.
func (r *figureResize) label() string {
	if r.span >= profile.SpanFull {
		return locales.FullWidth()
	}
	return fmt.Sprintf("%d%%", (r.span+5)/10)
}

func (r *figureResize) key() controlKey {
	return controlKey{unit: r.node, part: partFigureGrip, at: int(r.side)}
}
func (r *figureResize) cursor() ui.Cursor { return ui.CursorResizeEW }

func (r *figureResize) move(x, _ float32, _ time.Time) { r.span = r.spanAt(x) }

// finish commits the span as one intent, unless canceled.
func (r *figureResize) finish(canceled bool, at time.Time) {
	if !canceled {
		r.el.Editor.Glance(vocab.Input{Intent: profile.ResizeFigure{ID: r.node, Span: r.span}, At: at})
	}
}

// ask previews the span in the figure's layout.
func (r *figureResize) ask(asks map[doc.ID]objectIn) {
	a := askOf(asks, r.node)
	a.span = r.span
	asks[r.node] = a
}

// partFigure is a figure's picture, partFigureGrip its grip, at its side,
// and partFigureEdit its quiet edit chip shown only while selected.
const (
	partFigure     part = "figure"
	partFigureGrip part = "figure-grip"
	partFigureEdit part = "figure-edit"
)

// figureSelected reports whether u is selected whole as the active figure object.
func (el *Element) figureSelected(u *unitLayout) bool {
	if r, ok := el.drag.(*figureResize); ok && r.node == u.pres.Unit {
		return false
	}
	sel := el.shownSelection()
	return el.focused && sel.Kind == doc.SelectNode && sel.Node == u.pres.Unit
}

// figureEditChipRect is the 22×22 edit button chip at the top-right corner of u.box.
func figureEditChipRect(u *unitLayout) (ui.Rect, bool) {
	box := u.box
	if box.W < figureEditChipSize+figureEditChipInset*2 || box.H < figureEditChipSize+figureEditChipInset*2 {
		return ui.Rect{}, false
	}
	return ui.Rect{
		X: u.x + box.X + box.W - figureEditChipInset - figureEditChipSize,
		Y: u.y + box.Y + figureEditChipInset,
		W: figureEditChipSize,
		H: figureEditChipSize,
	}, true
}

// handleFigureKey opens the image metadata editor on Enter when a figure object is selected.
func (el *Element) handleFigureKey(ev ui.InputEvent, at time.Time) bool {
	if ev.Key != ui.KeyEnter || ev.Mods != 0 {
		return false
	}
	sel := el.Editor.Selection()
	if sel.Kind != doc.SelectNode {
		return false
	}
	n, ok := el.Editor.Engine.Snapshot().Node(sel.Node)
	if !ok || n.Kind() != profile.Figure {
		return false
	}
	return el.Editor.Glance(vocab.Input{Intent: profile.UsePicture{Use: profile.PictureEdit}, At: at})
}

// controls are a figure's picture, whose menu selects the figure for
// what the rules offer it, its grips while it shows them, each resizing
// it from its side, and its quiet edit chip while selected.
func (figureKind) controls(el *Element, u *unitLayout) []control {
	// The picture offers the figure's commands, selecting it as a click on
	// it does; double-clicking opens its metadata editor.
	id := u.pres.Unit
	figRect := ui.Rect{X: u.x + u.box.X, Y: u.y + u.box.Y, W: u.box.W, H: u.box.H}
	figKey := controlKey{unit: id, part: partFigure}
	out := []control{{
		key:    figKey,
		rect:   figRect,
		cursor: ui.CursorDefault,
		press: func(x, y float32, clicks int, extend bool, _ time.Time) drag {
			if clicks < 2 || extend {
				return nil
			}
			return &clickControlDrag{
				id:   figKey,
				rect: figRect,
				last: ui.Point{X: x, Y: y},
				action: func(at time.Time) {
					if sel := el.Editor.Selection(); sel.Kind != doc.SelectNode || sel.Node != id {
						el.Editor.Glance(vocab.Input{Intent: vocab.Place{Node: id}, At: at})
					}
					el.Editor.Glance(vocab.Input{Intent: profile.UsePicture{Use: profile.PictureEdit}, At: at})
				},
			}
		},
		menu: func(_, _ float32, at time.Time) {
			el.Editor.Glance(vocab.Input{Intent: vocab.Place{Node: id}, At: at})
		},
	}}
	if el.gripsShown(u) {
		for _, side := range grips(u) {
			r, ok := gripRect(u, side)
			if !ok {
				continue
			}
			out = append(out, control{
				key:    controlKey{unit: u.pres.Unit, part: partFigureGrip, at: int(side)},
				rect:   grown(r, 4, 4),
				cursor: ui.CursorResizeEW,
				press: func(x, _ float32, _ int, _ bool, _ time.Time) drag {
					d := &figureResize{el: el, node: u.pres.Unit, side: side, x0: x, w0: u.box.W,
						both: u.figure.Align == profile.AlignCenter && u.figure.Float == profile.FloatNone && !u.figure.Inline, width: max(el.Editor.metrics.Width-u.x, 1)}
					d.span = d.spanAt(x)
					return d
				},
			})
		}
	}
	if el.figureSelected(u) {
		if er, ok := figureEditChipRect(u); ok {
			editKey := controlKey{unit: id, part: partFigureEdit}
			out = append(out, control{
				key:    editKey,
				rect:   er,
				cursor: ui.CursorPointer,
				press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
					return &clickControlDrag{
						id:   editKey,
						rect: er,
						last: ui.Point{X: x, Y: y},
						action: func(at time.Time) {
							el.Editor.Glance(vocab.Input{Intent: profile.UsePicture{Use: profile.PictureEdit}, At: at})
						},
					}
				},
			})
		}
	}
	return out
}

// grips are the sides a figure resizes from: both of a centered one, the
// end of one at the start, the start of one at the end.
func grips(u *unitLayout) []float32 {
	if u.figure.Inline {
		return []float32{1}
	}
	switch u.figure.Float {
	case profile.FloatLeft:
		return []float32{1}
	case profile.FloatRight:
		return []float32{-1}
	}
	switch u.figure.Align {
	case profile.AlignCenter:
		return []float32{-1, 1}
	case profile.AlignEnd:
		return []float32{-1}
	}
	return []float32{1}
}

// gripRect is a grip's rectangle in page coordinates.
func gripRect(u *unitLayout, side float32) (ui.Rect, bool) {
	box := u.box
	h := min(36, box.H*0.4)
	if h < 12 || box.W < 3*gripInset {
		return ui.Rect{}, false
	}
	x := u.x + box.X + gripInset
	if side > 0 {
		x = u.x + box.X + box.W - gripInset - gripWidth
	}
	return ui.Rect{X: x, Y: u.y + box.Y + (box.H-h)/2, W: gripWidth, H: h}, true
}

// gripsShown reports whether a figure shows its grips: selected alone
// while the page has the keys, under the pointer, or being resized.
func (el *Element) gripsShown(u *unitLayout) bool {
	if r, ok := el.drag.(*figureResize); ok {
		return r.node == u.pres.Unit
	}
	sel := el.shownSelection()
	return sel.Kind == doc.SelectNode && sel.Node == u.pres.Unit && el.focused || el.near == u.pres.Unit
}

// reach is a figure's picture and its grips either side.
func (figureKind) reach(_ *Element, u *unitLayout) ui.Rect {
	box := u.box
	box.X += u.x
	box.Y += u.y
	return grown(box, gripWidth, 0)
}

// figureSpring is the key of one of a figure's shares.
func figureSpring(id doc.ID, name string) springKey {
	return springKey{unit: id, name: name, of: shareValue}
}

// step moves a figure's shares on: its picture fading in as it arrives,
// its grips as it shows them, its caption's hint. A picture is asked for
// only as it is drawn; one that arrived before it was drawn again shows at
// once.
func (figureKind) step(el *Element, u *unitLayout, _ *objectIn) {
	shown, grip, edit, hint := float32(0), float32(0), float32(0), float32(0)
	state := el.Pictures.State(u.figure.Media)
	if state == PictureReady {
		shown = 1
	}
	if el.gripsShown(u) && state != PictureMissing {
		grip = 1
	}
	if el.figureSelected(u) {
		edit = 1
	}
	if el.hinted(u) {
		hint = 1
	}
	id := u.pres.Unit
	el.springs.follow(figureSpring(id, "picture"), shown, layoutSettle)
	el.springs.follow(figureSpring(id, "grips"), grip, chromeFollow)
	el.springs.follow(figureSpring(id, "edit"), edit, chromeFollow)
	if len(u.surfaces) > 0 && u.surfaces[0].text != "" {
		// Text typed takes the hint's place at once: a hint fading out
		// would stand over the text, where the caption now starts.
		el.springs.jump(figureSpring(id, "hint"), 0)
		return
	}
	el.springs.follow(figureSpring(id, "hint"), hint, chromeFollow)
}

// paintFigure draws a figure's picture, its place while the picture is on
// its way, its grips, and its quiet edit chip while selected; the caption is
// drawn as text with the rest.
func (el *Element) paintFigure(p *ui.Painter, u *unitLayout, ux, uy float32, now time.Time, animate bool) {
	t := el.Theme
	m := el.Editor.metrics
	box := u.box
	box.X += ux
	box.Y += uy
	radius := figureRadius(m)
	bitmap, state := el.Pictures.Picture(u.figure.Media, now)
	id := u.pres.Unit
	alpha := el.springs.value(figureSpring(id, "picture"))
	gripsShown := el.springs.value(figureSpring(id, "grips"))
	editShown := el.springs.value(figureSpring(id, "edit"))
	hinted := el.springs.value(figureSpring(id, "hint"))

	if alpha < 1 {
		p.Fill(box, t.Surface.Inset.Alpha(1-alpha), radius)
	}
	if state == PictureMissing {
		p.Fill(box, t.Surface.Inset, radius)
		components.DashedOutline(p, box, radius, 1, t.Status.Danger.Foreground.Alpha(0.6))
		size := min(box.W, box.H, m.Body*1.4)
		alt := ""
		if u.figure != nil {
			alt = u.figure.Alt
		}
		if alt == "" && u.pres != nil && u.pres.Node != nil {
			alt = u.pres.Node.Text()
		}
		if alt != "" && box.H >= size+m.Body*1.6 && box.W >= m.Body*3 {
			sp := ui.Span{Text: alt, Font: theme.UIFontFamily, Size: m.Body * 0.78, Color: t.Text.Muted}
			maxW := max(box.W-16, 16)
			tw, th := p.MeasureText(maxW, sp)
			gap := float32(6)
			totalH := size + gap + th
			top := box.Y + (box.H-totalH)/2
			icon := ui.Rect{X: box.X + (box.W-size)/2, Y: top, W: size, H: size}
			p.Icon(components.IconImageOff.SVG(), icon, t.Text.Muted)
			p.Clip(box, radius, func() {
				p.RichText(box.X+(box.W-min(tw, maxW))/2, top+size+gap, maxW, sp)
			})
		} else {
			icon := ui.Rect{X: box.X + (box.W-size)/2, Y: box.Y + (box.H-size)/2, W: size, H: size}
			p.Icon(components.IconImageOff.SVG(), icon, t.Text.Muted)
		}
	} else if bitmap != nil && alpha > 0 {
		var src ui.Rect
		if u.crop < 1 {
			// A long picture shows its top, its region kept in proportion.
			bw, bh := bitmap.Size()
			src = ui.Rect{W: float32(bw), H: float32(bh) * u.crop}
		}
		p.Clip(box, radius, func() {
			p.ImageRegion(bitmap, src, box, ui.ImageOptions{Tint: ui.Color{R: 255, G: 255, B: 255, A: 255}.Alpha(alpha)})
		})
		p.Stroke(box, t.Prose.Subtle.Alpha(alpha), radius, 1)
		if u.crop < 1 {
			// It fades into the page below, saying there is more.
			fade := box.H * figureFadeRoom
			band := ui.Rect{X: box.X - 1, Y: box.Y + box.H - fade, W: box.W + 2, H: fade + 1}
			page := t.Surface.Page
			p.FillGradient(band, ui.LinearGradient{From: page.Alpha(0), To: page.Alpha(alpha), Angle: 180}, 0)
		}
	}
	if a := gripsShown; a > 0.001 {
		for _, side := range grips(u) {
			r, ok := gripRect(u, side)
			if !ok {
				continue
			}
			r.X += ux - u.x
			r.Y += uy - u.y
			// It lights under the pointer as every control does.
			hover := el.lit(controlKey{unit: id, part: partFigureGrip, at: int(side)})
			p.Shadow(r, gripWidth/2, 0, 1, 4, 0, ui.Color{A: 255}.Alpha(0.3*a))
			p.Fill(r, components.Blend(t.Surface.Elevated, t.Accent.Foreground, hover).Alpha(a), gripWidth/2)
			p.Stroke(r, components.Blend(t.Border.Default, t.Accent.Foreground, hover).Alpha(a), gripWidth/2, 1)
		}
	}
	if a := editShown; a > 0.001 {
		if er, ok := figureEditChipRect(u); ok {
			er.X += ux - u.x
			er.Y += uy - u.y
			hover := el.lit(controlKey{unit: id, part: partFigureEdit})
			p.Fill(er, t.Surface.Elevated.Alpha(0.95*a), 6)
			p.Stroke(er, components.Blend(t.Border.Variant, t.Accent.Foreground, hover).Alpha(a), 6, 1)
			iconSize := float32(12)
			ir := ui.Rect{
				X: er.X + (er.W-iconSize)/2,
				Y: er.Y + (er.H-iconSize)/2,
				W: iconSize,
				H: iconSize,
			}
			p.Icon(components.IconPen.SVG(), ir, components.Blend(t.Text.Muted, t.Text.Default, hover).Alpha(a))
		}
	}
	if r, ok := el.drag.(*figureResize); ok && r.node == u.pres.Unit {
		if u.floated != profile.FloatNone && u.floatHSpace > 0 {
			gapRect := ui.Rect{Y: box.Y, W: u.floatHSpace, H: box.H}
			if u.floated == profile.FloatLeft {
				gapRect.X = box.X + box.W
			} else {
				gapRect.X = box.X - u.floatHSpace
			}
			p.Fill(gapRect, t.Families[t.AccentFamily].Muted.Alpha(0.08), 2)
		}
		el.paintResizeLabel(p, box, r.label())
	}
	if a := hinted * el.captionRoom(u); a > 0.001 {
		s := u.surfaces[0]
		lay, x := hintOf(u, el.Editor.theme, m)
		paintText(p, lay, ux+s.x+x, uy+s.y+hintTop(s, lay), t.Text.Muted.Alpha(0.65*a), el.textMoving)
	}
}

// captionRoom is how far a figure's caption line stands open as drawn: 1
// once open, on its way while its room springs open or closed, and 0 while
// it takes no room. What is drawn in the line shows only as far, so
// nothing of it stands over the line below gliding into the room it
// leaves.
func (el *Element) captionRoom(u *unitLayout) float32 {
	if len(u.surfaces) == 0 {
		return 0
	}
	if u.surfaces[0].shown {
		return el.opened(u)
	}
	if prev, a := el.closing(u); prev != nil && len(prev.surfaces) > 0 && prev.surfaces[0].shown {
		return a
	}
	return 0
}

// hintOf is an empty caption's hint and where it starts in its surface:
// in the caption's alignment, the caret standing at its start as an empty
// field's stands at its placeholder's. It has no color of its own but the
// ink it is painted in: a span's color faded to nothing reads as none, and
// would paint in the ink at full strength.
func hintOf(u *unitLayout, th present.Theme, m Metrics) (*ui.TextLayout, float32) {
	span := span(locales.CaptionHint(), th.Resolve([]vocab.Group{u.pres.Group}), m)
	span.Color = ui.Color{}
	lay := ui.ShapeRichTextWith([]ui.Span{span}, ui.Font{Family: span.Font, Size: span.Size, Weight: span.Weight, Italic: span.Italic}, ui.TextShape{})
	w, _ := lay.Size()
	x := u.surfaces[0].caretRect(0).X
	switch u.figure.Align {
	case profile.AlignCenter:
		x -= w / 2
	case profile.AlignEnd:
		x -= w
	}
	return lay, x
}

// hintTop is where a hint's layout stands in an empty surface: its
// baseline on the line's, where the caret and the text typed stand.
func hintTop(s *surfaceLayout, lay *ui.TextLayout) float32 {
	line, ok := lineAt(s, s.caretRect(0))
	hint := lay.Lines()
	if !ok || len(hint) == 0 {
		return 0
	}
	return line.Baseline - hint[0].Baseline
}

// captionOpening is where a figure's closed caption opens, in page
// coordinates: the band under the picture, at the caption's caret, and the
// caption's alignment.
func (el *Element) captionOpening(u *unitLayout) (ui.Rect, ui.Align) {
	s := u.surfaces[0]
	align := ui.Start
	switch u.figure.Align {
	case profile.AlignCenter:
		align = ui.Center
	case profile.AlignEnd:
		align = ui.End
	}
	return ui.Rect{X: u.x + s.x + s.caretRect(0).X, Y: u.y + u.box.Y + u.box.H, H: el.Editor.metrics.Gap}, align
}

// hinted reports whether a figure's caption shows its hint: it is empty
// and its line open, the figure held while the page has the keys, so an
// open line never stands blank.
func (el *Element) hinted(u *unitLayout) bool {
	return len(u.surfaces) > 0 && u.surfaces[0].text == "" && u.surfaces[0].open && el.focused
}

// paintResizeLabel names the span a resize previews, on a chip at the top
// of the picture.
func (el *Element) paintResizeLabel(p *ui.Painter, box ui.Rect, label string) {
	el.paintChip(p, label, func(chip ui.Rect) (ui.Rect, bool) {
		chip.X, chip.Y = box.X+(box.W-chip.W)/2, box.Y+chip.H*0.75
		return chip, chip.W <= box.W && chip.H*2 <= box.H
	})
}

// paintChip names what a drag sets on a chip, which place puts where it
// goes, or nowhere.
func (el *Element) paintChip(p *ui.Painter, label string, place func(chip ui.Rect) (ui.Rect, bool)) {
	size := el.Editor.metrics.Body * 0.8
	span := ui.Span{Text: label, Size: size, Color: el.Theme.Text.Default}
	w, h := p.MeasureText(0, span)
	padX, padY := size*0.75, size*0.3
	chip, ok := place(ui.Rect{W: w + 2*padX, H: h + 2*padY})
	if !ok {
		return
	}
	p.Fill(chip, el.Theme.Surface.Elevated.Alpha(0.94), chip.H/2)
	p.RichText(chip.X+padX, chip.Y+padY, 0, span)
}

// While pictures are dragged over the page, a line between its blocks
// shows where they would go: before the block under the pointer, or after
// it from its lower half. It fades in where it first shows, glides as the
// pointer moves from block to block, and fades out as the drag leaves or
// lands.

const (
	dropWeight = 2
)

type dropLine struct {
	y       motion.Spring
	shown   motion.Fade
	known   bool
	target  float32
	showing bool
}

// takeDrops makes the page take pictures dragged onto it.
func (el *Element) takeDrops(box ui.Element) {
	if el.Editor.Keep == nil {
		return
	}
	options := transfer.DropOptions{Formats: pictureFormats}
	_, over := ui.DataDragOver(box, options)
	el.drop.showing = false
	if over {
		if x, y, inside := box.PointerPosition(); inside {
			px, py := el.toPage(x, y)
			if at, line, ok := el.dropPlace(px, py); ok {
				el.dropAt, el.drop.target, el.drop.showing = &at, line, true
			}
		}
	}
	if drop, ok := ui.DropData(box, options); ok {
		el.drop.showing = false
		if pictures := picturesOf(drop.Data, drop.Data.Formats()); len(pictures) > 0 {
			el.Editor.PlacePictures(pictures, el.dropAt)
		}
	}
}

// dropPlace is where pictures dropped at a page point go, and the page y
// of the line showing it.
func (el *Element) dropPlace(x, y float32) (doc.Caret, float32, bool) {
	pl := el.Editor.layout
	if pl == nil || len(pl.units) == 0 {
		return doc.Caret{}, 0, false
	}
	u := pl.units[len(pl.units)-1]
	for _, cand := range pl.units {
		if y < cand.bottom() {
			u = cand
			break
		}
	}
	after := y >= u.y+u.h/2
	gap := el.Editor.metrics.Gap / 2
	line := u.y - gap
	if after {
		line = u.bottom() + gap
	}
	switch {
	case u.kind != nil && u.pres.Gap != nil:
		return u.beside(after), line, true
	case len(u.surfaces) > 0 && len(u.surfaces[0].stops) > 0:
		stops := u.surfaces[0].stops
		at := stops[0].caret()
		if after {
			at = stops[len(stops)-1].caret()
		}
		return doc.CaretAt(at.Pos), line, true
	}
	return doc.Caret{}, 0, false
}

// paintDrop draws the drop line, and reports whether it still moves.
func (el *Element) paintDrop(p *ui.Painter, ox, oy float32, m Metrics, now time.Time, animate bool) bool {
	d := &el.drop
	if !d.known || !animate || d.shown.Gone() && d.showing {
		d.y = motion.NewSpring(d.target, now)
		d.known = true
	}
	if d.showing {
		d.y.Step(d.target, now, carryPart)
	}
	a := d.shown.Step(d.showing, now, animate)
	if a > 0.001 {
		y := oy + d.y.Value() - dropWeight/2
		p.Fill(ui.Rect{X: ox, Y: y, W: m.Width, H: dropWeight}, el.Theme.Accent.Foreground.Alpha(a), dropWeight/2)
	}
	return animate && (d.y.Moving() || d.shown.Moving())
}
