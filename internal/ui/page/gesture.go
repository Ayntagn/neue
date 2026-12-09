package page

import (
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/egoist/mygo/ui"
)

// gesture is a press on the text, which no control took: the page's drag
// until release. The engine sees one Place intent for it; the selection
// drawn while it is held is only a renderer preview.
type gesture struct {
	el *Element
	// hit is what the pointer is on, as the place a click sends.
	hit       vocab.Place
	anchor    doc.Caret
	clicks    int
	extend    bool
	mods      ui.Modifiers
	moved     bool
	dragged   bool
	startX    float32
	startY    float32
	x, y      float32
	ex, ey    float32
	at        time.Time
	scrolled  time.Time
	dirty     bool
	selection doc.Selection
	valid     bool
}

const (
	dragScrollEdge  = float32(4)
	dragScrollBase  = float32(160)
	dragScrollGain  = float32(6)
	dragScrollMax   = float32(1600)
	dragScrollMaxDT = float32(0.05)
)

func dragScrollSpeed(past float32) float32 {
	if past == 0 {
		return 0
	}
	mag := min(dragScrollBase+dragScrollGain*abs32(past), dragScrollMax)
	if past < 0 {
		return -mag
	}
	return mag
}

func overshoot(v, lo, hi float32) float32 {
	if lo > hi {
		return 0
	}
	if v < lo {
		return v - lo
	}
	if v > hi {
		return v - hi
	}
	return 0
}

func (g *gesture) syncPage() {
	g.x, g.y = g.el.toPage(g.ex, g.ey)
	g.dirty = true
}

func (g *gesture) intent() vocab.Place {
	in := g.hit
	in.Clicks = g.clicks
	if g.moved || g.extend {
		in.Extend = true
		in.Anchor = &g.anchor
	}
	return in
}

// beginGesture records a press and computes its first preview.
func (el *Element) beginGesture(x, y float32, clicks int, mods ui.Modifiers, at time.Time) bool {
	pl := el.Editor.layout
	if pl == nil {
		return false
	}
	hit, ok := pl.hit(x, y)
	if !ok {
		return false
	}
	extend := mods&ui.Shift != 0 && !isPrimaryMod(mods)
	stop := hit.Stop
	g := &gesture{
		el: el, hit: hit, clicks: max(clicks, 1),
		extend: extend, mods: mods, startX: x, startY: y, x: x, y: y, ex: x + el.column, ey: y + el.Top - el.offset(), at: at, dirty: true,
	}
	if extend {
		if sel := el.Editor.Selection(); sel.Kind == doc.SelectText {
			g.anchor = sel.Anchor
		} else {
			g.anchor = stop
		}
	} else {
		g.anchor = stop
	}
	el.drag = g
	el.previewGesture(pl)
	if !g.valid {
		el.drag = nil
	}
	return g.valid
}

// textGesture is the press on the text the page holds, if any.
func (el *Element) textGesture() *gesture {
	g, _ := el.drag.(*gesture)
	return g
}

func (g *gesture) key() controlKey   { return controlKey{} }
func (g *gesture) cursor() ui.Cursor { return 0 }

// move records the newest pointer place. It does not publish it; the
// next paint resolves one preview for the frame.
func (g *gesture) move(x, y float32, at time.Time) {
	g.x, g.y, g.at = x, y, at
	g.ex, g.ey = x+g.el.column, y+g.el.Top-g.el.offset()
	if abs32(x-g.startX) > 3 || abs32(y-g.startY) > 3 {
		g.dragged = true
		if g.mods&ui.Alt != 0 && !isPrimaryMod(g.mods) {
			g.el.letGo(true, at)
			return
		}
	}
	g.moved = true
	g.dirty = true
}

// stepGestureScroll auto-scrolls horizontally inside overflowing units
// and vertically in the page viewport while a pointer drag holds past an edge.
func (el *Element) stepGestureScroll(pl *pageLayout, now time.Time) bool {
	g := el.textGesture()
	if g == nil || !g.moved || pl == nil {
		return false
	}
	stop := func() bool {
		g.scrolled = time.Time{}
		return false
	}
	_, py := el.toPage(g.ex, g.ey)
	var pastX, pastY float32
	u, _ := pl.unitAtY(py)
	if u != nil && u.view.W > 0 {
		leftEdge := el.column + u.x + u.view.X
		rightEdge := leftEdge + u.view.W
		if el.viewport.W > 0 {
			leftEdge = max(leftEdge, el.viewport.X+dragScrollEdge)
			rightEdge = min(rightEdge, el.viewport.X+el.viewport.W-dragScrollEdge)
		}
		pastX = overshoot(g.ex, leftEdge, rightEdge)
	}
	if el.viewport.H > 0 {
		pastY = overshoot(g.ey, el.viewport.Y+dragScrollEdge, el.viewport.Y+el.viewport.H-dragScrollEdge)
	}
	if pastX == 0 && pastY == 0 {
		return stop()
	}
	canX := pastX != 0 && u != nil && el.canPanAcross(u, pastX)
	canY := pastY != 0 && el.canPanVertical(pl, pastY)
	if !canX && !canY {
		return stop()
	}
	if g.scrolled.IsZero() {
		g.scrolled = now
		return true
	}
	dt := float32(now.Sub(g.scrolled).Seconds())
	if dt <= 0 {
		return true
	}
	dt = min(dt, dragScrollMaxDT)
	g.scrolled = now
	var panned bool
	if canX && el.panAcross(u, dragScrollSpeed(pastX)*dt) {
		panned = true
	}
	if canY && el.panVertical(pl, dragScrollSpeed(pastY)*dt) {
		panned = true
	}
	if !panned {
		return stop()
	}
	g.syncPage()
	if !el.canPanAcross(u, pastX) && !el.canPanVertical(pl, pastY) {
		return stop()
	}
	return true
}

// previewGesture resolves the latest pointer place through the same Place
// intent the release will publish. It runs at most once per paint.
func (el *Element) previewGesture(pl *pageLayout) {
	g := el.textGesture()
	if g == nil || pl == nil || !g.dirty {
		return
	}
	g.dirty = false
	hit, ok := pl.hit(g.x, g.y)
	if !ok {
		return
	}
	g.hit = hit
	out, err := el.Editor.Engine.Preview(el.Editor.View, vocab.Input{Intent: g.intent(), At: g.at})
	if err != nil {
		return
	}
	g.selection, g.valid = out.Selection, true
}

// finish publishes one Place intent, or drops it when the system canceled
// the press.
func (g *gesture) finish(canceled bool, at time.Time) {
	el := g.el
	if canceled {
		return
	}
	if !g.dragged && g.clicks == 1 {
		if hit, ok := el.linkAt(g.startX, g.startY); ok {
			if el.OnFollowLink != nil && shouldFollowLink(hit.click, g.mods) {
				click := hit.click
				click.Mods = g.mods
				el.OnFollowLink(click)
				return
			}
		} else if el.OnTagClick != nil && el.shouldFollowInlineTag(g.mods) {
			if tagHit, ok := el.tagAt(g.startX, g.startY); ok {
				el.OnTagClick(tagHit.key, g.mods&ui.Alt != 0)
				return
			}
		}
	}
	if g.moved {
		g.syncPage()
	}
	if g.dirty {
		el.drag = g
		el.previewGesture(el.Editor.layout)
		el.drag = nil
	}
	el.Editor.Glance(vocab.Input{Intent: g.intent(), At: at})
	if g.moved {
		el.revealSelectionAcross(el.Editor.layout, el.frameTime())
	}
}

// shownSelection is the selection the renderer draws: the gesture's
// preview while a press is held, otherwise the engine's published view.
func (el *Element) shownSelection() doc.Selection {
	if g := el.textGesture(); g != nil && g.valid {
		return g.selection
	}
	return el.Editor.Selection()
}
