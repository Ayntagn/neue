package page

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/egoist/mygo/ui"
)

// figurePage is "above", a figure of a 400×300 picture, and "below", in
// a window tall enough to show it whole.
func figurePage(t *testing.T) (*Element, *unitLayout) {
	t.Helper()
	el := newElement(t)
	el.viewport.H = 1200
	typeText(el, "above")
	el.Editor.Do(profile.PlaceFigures{Pictures: []profile.Picture{{Media: "m", Width: 400, Height: 300}}}, time.Unix(200, 0))
	el.Editor.Do(vocab.Dismiss{}, time.Unix(201, 0))
	el.Editor.Do(vocab.Break{}, time.Unix(202, 0))
	typeText(el, "below")
	pl := el.relayout()
	if len(pl.units) != 3 || pl.units[1].figure == nil {
		t.Fatalf("units %d, want a figure between two paragraphs", len(pl.units))
	}
	return el, pl.units[1]
}

// A figure keeps its picture's room from its recorded size, centered. An
// empty caption takes no room until the figure is selected; one with text
// keeps its line.
func TestAFigureLaysOutFromItsShape(t *testing.T) {
	el, u := figurePage(t)
	if u.box.W != 400 || u.box.H != 300 {
		t.Fatalf("box %v, want 400×300", u.box)
	}
	width := el.Editor.metrics.Width - u.x
	if d := u.box.X - (width-400)/2; d > 0.5 || d < -0.5 {
		t.Fatalf("box at %v, want centered in %v", u.box.X, width)
	}
	if u.h != u.box.H {
		t.Fatalf("closed caption: height %v, picture %v", u.h, u.box.H)
	}
	el.Editor.Do(vocab.Place{Node: u.pres.Unit}, time.Unix(300, 0))
	el.relayout()
	open := el.Editor.layout.units[1].h
	if open <= u.box.H {
		t.Fatalf("selected: height %v", open)
	}
	el.Editor.Do(vocab.Dismiss{}, time.Unix(301, 0))
	typeText(el, "Dawn")
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(302, 0))
	el.relayout()
	if u = el.Editor.layout.units[1]; u.h != open {
		t.Fatalf("captioned: height %v, open %v", u.h, open)
	}
}

// A click on the picture selects the figure, which opens its caption's
// line; a click there is in the caption.
func TestClicksSelectAFigureOrEnterItsCaption(t *testing.T) {
	el, u := figurePage(t)
	el.Editor.Do(vocab.Place{Node: u.pres.Unit}, time.Unix(300, 0))
	pl := el.relayout()
	u = pl.units[1]
	h, ok := pl.hit(u.x+u.box.X+u.box.W/2, u.y+u.box.H/2)
	if !ok || h.Node != u.pres.Unit {
		t.Fatalf("hit on the picture: node %v", h.Node)
	}
	h, ok = pl.hit(u.x+u.box.X+u.box.W/2, u.y+u.box.H+captionGap(el.Editor.metrics)+2)
	if !ok || h.Node != 0 || h.Stop.Pos.Node != u.pres.Unit {
		t.Fatalf("hit under the picture: %+v", h)
	}
}

// Down passes through a figure row by row: its caption, open as the caret
// arrives, then the text below; Up retraces it.
func TestVerticalMotionPassesThroughAFigure(t *testing.T) {
	for _, caption := range []string{"", "Dawn"} {
		el, u := figurePage(t)
		ed := el.Editor
		if caption != "" {
			ed.Do(vocab.Place{Node: u.pres.Unit}, time.Unix(300, 0))
			ed.Do(vocab.Dismiss{}, time.Unix(301, 0))
			typeText(el, caption)
		}
		ed.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(400, 0))
		el.relayout()
		var down []doc.Caret
		for i := range 5 {
			in, ok := ed.resolve(vocab.VisualMove{Dir: vocab.Down}, 600)
			if !ok || in.Target == (doc.Caret{}) {
				break
			}
			ed.Do(in, time.Unix(int64(401+i), 0))
			el.relayout()
			down = append(down, ed.Selection().Head)
		}
		var path []string
		for _, c := range down {
			n, _ := ed.Engine.Snapshot().Node(c.Pos.Node)
			path = append(path, profile.Schema().KindName(n.Kind()))
		}
		// Text stands on both sides, so the figure has no gaps: its
		// caption, empty or not, is its row.
		want := []string{"figure", "paragraph"}
		if fmt.Sprint(path) != fmt.Sprint(want) {
			t.Fatalf("caption %q: down %v, want %v", caption, path, want)
		}
		for i := len(down) - 2; i >= 0; i-- {
			in, _ := ed.resolve(vocab.VisualMove{Dir: vocab.Up}, 600)
			ed.Do(in, time.Unix(int64(500+i), 0))
			el.relayout()
			if got := ed.Selection().Head; got.Pos.Node != down[i].Pos.Node || got.Pos.Slot != down[i].Pos.Slot {
				t.Fatalf("caption %q: up to %v, want %v", caption, got, down[i])
			}
		}
	}
}

// A resize grows a centered figure from both sides and commits one span.
func TestAResizeCommitsOneSpan(t *testing.T) {
	el, u := figurePage(t)
	el.Editor.Do(vocab.Place{Node: u.pres.Unit}, time.Unix(300, 0))
	el.focused = true
	el.relayout()
	u = el.Editor.layout.units[1]
	grip, ok := gripRect(u, 1)
	if !ok {
		t.Fatal("no grip")
	}
	if !el.press(grip.X+grip.W/2, grip.Y+grip.H/2, 1, false, time.Unix(300, 0)) {
		t.Fatal("the grip took no press")
	}
	if _, ok := el.drag.(*figureResize); !ok {
		t.Fatalf("the grip started %T, not a resize", el.drag)
	}
	el.drag.move(grip.X+grip.W/2+50, grip.Y, time.Unix(300, 0))
	el.letGo(false, time.Unix(301, 0))
	n, _ := el.Editor.Engine.Snapshot().Node(u.pres.Unit)
	width := el.Editor.metrics.Width - u.x
	want := int((400 + 100) / width * profile.SpanFull)
	if got := profile.ShapeOf(n).Span; got < want-2 || got > want+2 {
		t.Fatalf("span %d, want about %d", got, want)
	}
}

// Pictures are sized to read well: small ones at their own pixels, wide
// ones to the column, tall ones narrowed to a bound, long ones cropped
// under it, and a writer's span kept.
func TestFigureSizesReadWell(t *testing.T) {
	m := Metrics{Body: 18, Spacing: 1.6, Window: 1280}
	const col = 640
	tall := float32(1280 * figureTall) // 640, over 6 lines of 28.8
	pic := func(w, h, span int) profile.Shape {
		return profile.Shape{Picture: profile.Picture{Width: w, Height: h}, Span: span}
	}
	near := func(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }
	cases := []struct {
		name        string
		shape       profile.Shape
		w, h, shown float32
	}{
		{"an icon stays its size", pic(16, 16, 0), 16, 16, 1},
		{"a small picture is not scaled up", pic(200, 150, 0), 200, 150, 1},
		{"a wide photo fits the column", pic(4000, 3000, 0), col, 480, 1},
		{"a panorama fits the column", pic(6000, 1000, 0), col, col / 6.0, 1},
		{"a tall photo narrows to the bound", pic(3000, 4000, 0), 480, tall, 1},
		{"a phone screenshot narrows to the bound", pic(1170, 2532, 0), tall * 1170 / 2532, tall, 1},
		{"a taller screenshot narrows, then crops", pic(1170, 4000, 0), col * figureNarrow, tall, tall / (col * figureNarrow * 4000 / 1170)},
		{"a long page is cropped at its top", pic(800, 8000, 0), col * figureNarrow, tall, tall / (col * figureNarrow * 10)},
		{"a span is kept", pic(400, 300, 500), 320, 240, 1},
		{"a span on a tall picture crops", pic(1000, 2000, 1000), col, tall, tall / (col * 2)},
		{"an unknown size takes the column", pic(0, 0, 0), col, col * 9 / 16.0, 1},
	}
	for _, c := range cases {
		got := figureSize(c.shape, col, m)
		if !near(got.w, c.w) || !near(got.h, c.h) || got.shown-c.shown > 0.01 || c.shown-got.shown > 0.01 {
			t.Errorf("%s: got %.1f×%.1f showing %.2f, want %.1f×%.1f showing %.2f", c.name, got.w, got.h, got.shown, c.w, c.h, c.shown)
		}
	}
	// A shorter window caps lower; a page laid out still caps by its
	// column.
	m.Window = 800
	if got := figureSize(pic(4000, 3000, 0), col, m); !near(got.h, 800*figureTall) {
		t.Errorf("a photo in a short window: %.1f tall, want %.1f", got.h, 800*figureTall)
	}
	m.Window = 0
	if got := figureSize(pic(3000, 4000, 0), col, m); !near(got.h, col*figureColumn) {
		t.Errorf("a tall photo laid out still: %.1f tall, want %.1f", got.h, col*figureColumn)
	}
}

// The page's menu offers what the rules offer for what is selected: a
// secondary click on a picture selects the figure and offers its
// commands, and a menu opened from the keyboard offers those where the
// selection is, a figure's as a table's, and in text only Look Up.
func TestMenusOfferWhatIsSelected(t *testing.T) {
	el, u := figurePage(t)
	el.readyMenu(u.x+u.box.X+u.box.W/2, u.y+u.box.Y+u.box.H/2, time.Unix(300, 0))
	if got := el.menuGroups(); len(got) == 0 || got[0][0] != "figures.copy" {
		t.Fatalf("a picture's menu offers %v, want the figure's commands", got)
	}
	if sel := el.Editor.Selection(); sel.Kind != doc.SelectNode || sel.Node != u.pres.Unit {
		t.Fatalf("a secondary click on the picture selects %+v, want the figure", sel)
	}
	el.menuChosen = false
	if got := el.menuGroups(); len(got) == 0 || got[0][0] != "figures.copy" {
		t.Fatalf("the keyboard menu by a selected figure offers %v", got)
	}
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward}, time.Unix(301, 0))
	if got := el.menuGroups(); len(got) != 1 || len(got[0]) != 1 || got[0][0] != profile.LookUpCommand {
		t.Fatalf("the keyboard menu in text offers %v, want Look Up alone", got)
	}

	tel, _ := tablePage(t, 2, 2, "a")
	// On a word in a cell, Look Up first, as in text, then the table's.
	if got := tel.menuGroups(); len(got) < 2 || got[0][0] != profile.LookUpCommand || got[1][0] != "table.row-above" {
		t.Fatalf("the keyboard menu in a cell offers %v, want Look Up, then the table's", got)
	}
}

// The keys that take the caret into an empty caption mark the room under
// the picture its line opens in, not the figure; in the caption, its hint
// stands on the line's baseline, as the text typed will; and the keys that
// take the caret out are gone as it arrives where they pointed.
func TestAnEmptyCaptionsHintsStandWhereTheyAct(t *testing.T) {
	el, _ := figurePage(t)
	tt := ui.NewTester(el.View, 700, 520)
	el.Focus()
	el.Editor.Do(vocab.Move{Unit: vocab.ToSlotEdge, Dir: vocab.Backward}, time.Unix(300, 0))
	tt.Frame()
	tt.Advance(time.Second)
	u := el.Editor.layout.units[1]
	var into *guideShown
	for _, g := range el.shownGuides() {
		if g.offered && g.kind == spotOpening {
			into = g
		}
	}
	if into == nil {
		t.Fatal("no guide marks where the caption opens")
	}
	if bottom := u.y + u.box.Y + u.box.H; into.to.Y != bottom || into.to.X != u.x+u.box.X+u.box.W/2 || into.align != ui.Center {
		t.Fatalf("guide at %v (%v), want under the picture's middle at %v", into.to, into.align, bottom)
	}

	tt.Key(ui.Shift, ui.KeyTab)
	tt.Advance(time.Second)
	u = el.Editor.layout.units[1]
	s := u.surfaces[0]
	if !el.hinted(u) {
		t.Fatal("the caret is not in the empty caption")
	}
	lay, _ := hintOf(u, el.Editor.theme, el.Editor.metrics)
	line, _ := lineAt(s, s.caretRect(0))
	if got := hintTop(s, lay) + lay.Lines()[0].Baseline; got != line.Baseline {
		t.Fatalf("hint's baseline %v, line's %v", got, line.Baseline)
	}
	var out vocab.CommandID
	for id, g := range el.shownGuides() {
		if g.offered && g.kind == spotText {
			out = id
		}
	}
	if out == "" {
		t.Fatal("no guide out of the caption")
	}

	tt.Key(0, ui.KeyTab)
	tt.Frame()
	if a := el.springs.value(guideKey(out, "shown", shareValue)); a != 0 {
		t.Fatalf("the guide out still shows at %v where the caret arrived", a)
	}
}

// A figure selected whole opens its empty caption's line with its hint,
// never a blank line; unheld, the line closes with it.
func TestAnOpenCaptionLineShowsItsHint(t *testing.T) {
	el, u := figurePage(t)
	el.focused = true
	if el.hinted(u) {
		t.Fatal("an unheld figure hints its caption")
	}
	el.Editor.Do(vocab.Place{Node: u.pres.Unit}, time.Unix(300, 0))
	el.relayout()
	u = el.Editor.layout.units[1]
	if !u.surfaces[0].open || !el.hinted(u) {
		t.Fatalf("a selected figure's caption: open %v, hinted %v; want its line open with its hint", u.surfaces[0].open, el.hinted(u))
	}
}

func jpegWithOrientation(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, image.NewGray(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()
	var tiffHdr bytes.Buffer
	tiffHdr.WriteString("II")
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(42))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(8))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(1))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(0x0112))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(3))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(1))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(orientation))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(0))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(0))
	var app1 bytes.Buffer
	app1.Write([]byte{0xff, 0xe1})
	_ = binary.Write(&app1, binary.BigEndian, uint16(2+6+tiffHdr.Len()))
	app1.WriteString("Exif\x00\x00")
	app1.Write(tiffHdr.Bytes())
	var out bytes.Buffer
	out.Write(b[:2])
	out.Write(app1.Bytes())
	out.Write(b[2:])
	return out.Bytes()
}

// Existing notebooks holding un-rotated 400x200 metadata for an EXIF-oriented
// portrait JPEG reconcile cleanly to a portrait layout once decoded (#23).
func TestTransposedStoredFigureReconcilesWithUprightBitmap(t *testing.T) {
	jpg := jpegWithOrientation(t, 400, 200, 6) // upright is 200x400

	// Synchronous decoding (used by Print / still layouts): portrait on first layout.
	el := newElement(t)
	el.viewport.H = 1200
	el.Pictures = &Pictures{
		Sync: true,
		Read: func(string) ([]byte, error) { return jpg, nil },
	}
	el.Editor.Do(profile.PlaceFigures{Pictures: []profile.Picture{{Media: "portrait", Width: 400, Height: 200}}}, time.Unix(200, 0))
	pl := el.relayout()
	u := pl.units[0]
	if !(u.box.H > u.box.W) {
		t.Fatalf("sync layout box = %v, want portrait (H > W)", u.box)
	}

	// Asynchronous decoding + Wake: starts landscape from stored attrs, then flips
	// to portrait as soon as decoding completes without needing doc mutation.
	woke := make(chan struct{}, 2)
	el2 := newElement(t)
	el2.viewport.H = 1200
	el2.Pictures = &Pictures{
		Read: func(string) ([]byte, error) { return jpg, nil },
		Wake: func() {
			select {
			case woke <- struct{}{}:
			default:
			}
		},
	}
	el2.Editor.Do(profile.PlaceFigures{Pictures: []profile.Picture{{Media: "portrait", Width: 400, Height: 200}}}, time.Unix(200, 0))
	pl2 := el2.relayout()
	u2 := pl2.units[0]
	if _, state := el2.Pictures.Picture("portrait", time.Unix(201, 0)); state != PictureReady {
		select {
		case <-woke:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for async picture decode wake")
		}
	}
	pl2 = el2.relayout()
	u2 = pl2.units[0]
	if !(u2.box.H > u2.box.W) {
		t.Fatalf("async layout box after decode = %v, want portrait (H > W)", u2.box)
	}
}

func TestFigureExtendedMetadataLayoutAndSpacing(t *testing.T) {
	m := Metrics{Body: 18, Spacing: 1.6, Window: 1280}
	const col = 640
	near := func(a, b float32) bool { return a-b < 0.5 && b-a < 0.5 }

	// Percentage DisplayWidth ("50%") -> 320×240 for 800×600.
	sPct := profile.Shape{Picture: profile.Picture{Width: 800, Height: 600}, DisplayWidth: "50%"}
	if got := figureSize(sPct, col, m); !near(got.w, 320) || !near(got.h, 240) {
		t.Fatalf("50%% width got %.1f×%.1f, want 320×240", got.w, got.h)
	}

	// Pixel DisplayWidth ("480px") + DisplayHeight ("200") -> explicit 480×200.
	sPx := profile.Shape{Picture: profile.Picture{Width: 800, Height: 600}, DisplayWidth: "480px", DisplayHeight: "200"}
	if got := figureSize(sPx, col, m); !near(got.w, 480) || !near(got.h, 200) {
		t.Fatalf("480px×200 got %.1f×%.1f, want 480×200", got.w, got.h)
	}

	// FloatLeft with no explicit size caps at 50% of column (320) when col >= 380.
	sFloat := profile.Shape{Picture: profile.Picture{Width: 800, Height: 600}, Float: profile.FloatLeft}
	if got := figureSize(sFloat, col, m); !near(got.w, 320) || !near(got.h, 240) {
		t.Fatalf("float left default cap got %.1f×%.1f, want 320×240", got.w, got.h)
	}

	// FloatLeft in narrow column (< 380) falls back to full block width.
	if got := figureSize(sFloat, 340, m); !near(got.w, 340) {
		t.Fatalf("narrow float fallback got w=%.1f, want 340", got.w)
	}

	// Inline image with no explicit size caps height compactly.
	sInline := profile.Shape{Picture: profile.Picture{Width: 1600, Height: 1200}, Inline: true}
	if got := figureSize(sInline, col, m); got.h > m.Body*m.Spacing*4+1 {
		t.Fatalf("inline image height %.1f exceeded compact cap", got.h)
	}

	// Verify VSpace and FloatRight layout placement through UpdateFigureMeta.
	el, u := figurePage(t)
	id := u.pres.Unit
	n, _ := el.Editor.Engine.Snapshot().Node(id)
	shape := profile.ShapeOf(n)
	shape.DisplayWidth = "50%"
	shape.HSpace = 16
	shape.VSpace = 12
	shape.SetAlignMode(profile.ImageAlignFloatRight)
	el.Editor.Do(profile.UpdateFigureMeta{ID: id, Shape: shape, Alt: "Float Demo"}, time.Unix(310, 0))
	pl := el.relayout()
	u = pl.units[1]
	colW := el.Editor.metrics.Width - u.x
	if !near(u.box.W, colW*0.5) {
		t.Fatalf("float-right width = %.1f, want %.1f", u.box.W, colW*0.5)
	}
	if !near(u.box.X, colW-u.box.W) {
		t.Fatalf("float-right X = %.1f, want %.1f", u.box.X, colW-u.box.W)
	}
	if !near(u.box.Y, 12) {
		t.Fatalf("VSpace Y = %.1f, want 12", u.box.Y)
	}
	if u.h < u.box.H+24 {
		t.Fatalf("unit height %.1f did not reserve top+bottom VSpace around %.1f", u.h, u.box.H)
	}
	updatedNode, _ := el.Editor.Engine.Snapshot().Node(id)
	if updatedNode.Text() != "Float Demo" || profile.ShapeOf(updatedNode).Alt != "Float Demo" {
		t.Fatalf("UpdateFigureMeta did not sync alt/caption: text=%q alt=%q", updatedNode.Text(), profile.ShapeOf(updatedNode).Alt)
	}

	// DeleteFigure removes the figure cleanly.
	el.Editor.Do(profile.DeleteFigure{ID: id}, time.Unix(311, 0))
	for _, ch := range el.Editor.Engine.Snapshot().Root().Slot(0).Children() {
		if ch.ID() == id {
			t.Fatal("figure still present after DeleteFigure")
		}
	}
}

func TestQuietFigureEditInvocation(t *testing.T) {
	el, u := figurePage(t)
	id := u.pres.Unit
	el.focused = true

	var asks []profile.PictureAsk
	el.Editor.Effect = func(fx policy.Effect) {
		if fx.Kind == policy.EffectMedia {
			if ask, ok := fx.Data.(profile.PictureAsk); ok {
				asks = append(asks, ask)
			}
		}
	}

	// 1. Idle / hover: ZERO edit chip control.
	el.near = id
	for _, c := range (figureKind{}).controls(el, u) {
		if c.key.part == partFigureEdit {
			t.Fatal("edit chip must NOT appear while idle/hovered")
		}
	}

	// 2. Selected: edit chip appears at top-right; clicking it dispatches PictureEdit.
	el.Editor.Do(vocab.Place{Node: id}, time.Unix(320, 0))
	el.relayout()
	u = el.Editor.layout.units[1]
	chip, ok := figureEditChipRect(u)
	if !ok {
		t.Fatal("expected edit chip rect on selected figure")
	}
	if chip.W != figureEditChipSize || chip.H != figureEditChipSize {
		t.Fatalf("chip size = %.0f×%.0f, want 22×22", chip.W, chip.H)
	}
	if !el.press(chip.X+chip.W/2, chip.Y+chip.H/2, 1, false, time.Unix(321, 0)) {
		t.Fatal("clicking edit chip did not start control drag")
	}
	el.letGo(false, time.Unix(322, 0))
	if len(asks) != 1 || asks[0].Use != profile.PictureEdit || asks[0].Figure != id {
		t.Fatalf("edit chip click effects = %+v, want PictureEdit for %v", asks, id)
	}

	// 3. Double-clicking the figure dispatches PictureEdit.
	asks = nil
	if !el.press(u.x+u.box.X+u.box.W/2, u.y+u.box.Y+u.box.H/2, 2, false, time.Unix(323, 0)) {
		t.Fatal("double-clicking figure was not handled")
	}
	el.letGo(false, time.Unix(324, 0))
	if len(asks) != 1 || asks[0].Use != profile.PictureEdit || asks[0].Figure != id {
		t.Fatalf("double-click effects = %+v, want PictureEdit for %v", asks, id)
	}

	// 4. Pressing Enter while figure object is selected dispatches PictureEdit.
	asks = nil
	if !el.handle(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEnter, Time: time.Unix(325, 0)}, ui.Services{}) {
		t.Fatal("Enter on selected figure was not handled")
	}
	if len(asks) != 1 || asks[0].Use != profile.PictureEdit || asks[0].Figure != id {
		t.Fatalf("Enter key effects = %+v, want PictureEdit for %v", asks, id)
	}
}

func TestFloatLeftAndRightTextWrappingAndHitTesting(t *testing.T) {
	// Build a document with a 50% Float Left image followed by 3 paragraphs
	// and a clearing heading.
	el := newElement(t)
	el.viewport = ui.Rect{W: 960, H: 1200}
	el.Editor.Do(profile.PlaceFigures{Pictures: []profile.Picture{{Media: "float-img", Width: 600, Height: 300}}}, time.Unix(200, 0))
	el.Editor.Do(vocab.Dismiss{}, time.Unix(201, 0))
	el.Editor.Do(vocab.Break{}, time.Unix(202, 0))
	typeText(el, "First wrapped paragraph sitting right beside the floated image with enough prose to wrap cleanly onto multiple lines.")
	el.Editor.Do(vocab.Break{}, time.Unix(203, 0))
	typeText(el, "Second paragraph continuing beside or just below the floated image with additional narrative sentences for layout verification.")
	el.Editor.Do(vocab.Break{}, time.Unix(204, 0))
	typeText(el, "Third paragraph well below the image that should resume full column width with zero horizontal wrap shift.")
	el.Editor.Do(vocab.Break{}, time.Unix(205, 0))
	typeText(el, "# Clearing Heading")

	pl := el.relayout()
	if len(pl.units) < 5 {
		t.Fatalf("expected at least 5 units, got %d", len(pl.units))
	}
	figID := pl.units[0].pres.Unit
	n, _ := el.Editor.Engine.Snapshot().Node(figID)
	shape := profile.ShapeOf(n)
	shape.DisplayWidth = "50%"
	shape.SetAlignMode(profile.ImageAlignFloatLeft)
	el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape}, time.Unix(210, 0))

	pl = el.relayout()
	fig := pl.unitOf(figID)
	p1 := pl.units[1]
	p2 := pl.units[2]
	p3 := pl.units[3]
	colW := el.Editor.metrics.Width

	if fig.floated != profile.FloatLeft {
		t.Fatalf("expected active FloatLeft, got %v (colW=%.1f, box=%v)", fig.floated, colW, fig.box)
	}
	// Paragraph 1 sits at the exact same y as the floated image, shifted past imgW + 20.
	if d := abs32(p1.y - fig.y); d > 0.5 {
		t.Fatalf("p1.y = %.1f, want same y as fig.y = %.1f", p1.y, fig.y)
	}
	if p1.x < fig.box.W+figureFloatGap-0.5 {
		t.Fatalf("p1.x = %.1f, want >= %.1f (imgW=%.1f + gap=%d)", p1.x, fig.box.W+figureFloatGap, fig.box.W, figureFloatGap)
	}
	if p1.surfaces[0].w >= colW-fig.box.W {
		t.Fatalf("p1 width = %.1f, expected narrower than colW-imgW (%.1f)", p1.surfaces[0].w, colW-fig.box.W)
	}
	// Paragraph below the image resumes full column width at x == 0.
	below := p3
	if p2.y >= fig.y+fig.h+fig.floatVSpace {
		below = p2
	}
	if below.x != 0 {
		t.Fatalf("paragraph below float has x = %.1f, want 0 (below.y=%.1f, floatBottom=%.1f)", below.x, below.y, fig.y+fig.h+fig.floatVSpace)
	}
	if abs32(below.surfaces[0].w-colW) > 1 {
		t.Fatalf("paragraph below float width = %.1f, want full column %.1f", below.surfaces[0].w, colW)
	}

	// Hit-testing: clicking the floated image selects the figure; clicking
	// adjacent wrapped prose places the caret in p1!
	hitImg, ok := pl.hit(fig.x+fig.box.X+fig.box.W/2, fig.y+fig.box.Y+fig.box.H/2)
	if !ok || hitImg.Node != figID {
		t.Fatalf("click on floated image hit %+v (ok=%v), want figure node %v", hitImg, ok, figID)
	}
	hitText, ok := pl.hit(p1.x+20, p1.y+10)
	if !ok || hitText.Node != 0 || hitText.Stop.Pos.Node != p1.pres.Unit {
		t.Fatalf("click on wrapped prose beside floated image hit %+v (ok=%v), want p1 %v", hitText, ok, p1.pres.Unit)
	}

	// Test heading clears immediately below a taller floated image.
	elClear := newElement(t)
	elClear.viewport = ui.Rect{W: 960, H: 1200}
	elClear.Editor.Do(profile.PlaceFigures{Pictures: []profile.Picture{{Media: "tall-float", Width: 300, Height: 300}}}, time.Unix(300, 0))
	elClear.Editor.Do(vocab.Dismiss{}, time.Unix(301, 0))
	elClear.Editor.Do(vocab.Break{}, time.Unix(302, 0))
	typeText(elClear, "Short intro line beside image.")
	elClear.Editor.Do(vocab.Break{}, time.Unix(303, 0))
	typeText(elClear, "## Heading After Short Line")
	plClear := elClear.relayout()
	tallID := plClear.units[0].pres.Unit
	tn, _ := elClear.Editor.Engine.Snapshot().Node(tallID)
	tshape := profile.ShapeOf(tn)
	tshape.DisplayWidth = "40%"
	tshape.SetAlignMode(profile.ImageAlignFloatLeft)
	elClear.Editor.Do(profile.UpdateFigureMeta{ID: tallID, Shape: tshape}, time.Unix(305, 0))
	plClear = elClear.relayout()
	tallFig := plClear.unitOf(tallID)
	heading := plClear.units[2]
	wantClearY := tallFig.y + tallFig.h + tallFig.floatVSpace
	if heading.y < wantClearY-0.5 {
		t.Fatalf("heading.y = %.1f did not clear floated figure bottom %.1f", heading.y, wantClearY)
	}
	if heading.x != 0 {
		t.Fatalf("cleared heading.x = %.1f, want 0", heading.x)
	}

	// Test Float Right wrapping & hit-testing.
	shape.SetAlignMode(profile.ImageAlignFloatRight)
	el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape}, time.Unix(320, 0))
	pl = el.relayout()
	fig = pl.unitOf(figID)
	p1 = pl.units[1]
	if fig.floated != profile.FloatRight {
		t.Fatalf("expected active FloatRight, got %v", fig.floated)
	}
	if p1.x != 0 {
		t.Fatalf("FloatRight wrapped p1.x = %.1f, want 0", p1.x)
	}
	if p1.surfaces[0].w > fig.box.X-figureFloatGap+0.5 {
		t.Fatalf("FloatRight wrapped p1 width = %.1f collides with fig.box.X = %.1f", p1.surfaces[0].w, fig.box.X)
	}
	hitImgR, ok := pl.hit(fig.x+fig.box.X+fig.box.W/2, fig.y+fig.box.Y+fig.box.H/2)
	if !ok || hitImgR.Node != figID {
		t.Fatalf("click on FloatRight image hit %+v (ok=%v), want figure %v", hitImgR, ok, figID)
	}
	hitTextR, ok := pl.hit(20, p1.y+10)
	if !ok || hitTextR.Node != 0 || hitTextR.Stop.Pos.Node != p1.pres.Unit {
		t.Fatalf("click on prose left of FloatRight hit %+v (ok=%v), want p1 %v", hitTextR, ok, p1.pres.Unit)
	}

	// Oversized (>70%) figure temporarily falls back to centered block without
	// mutating stored float intent.
	shape.DisplayWidth = "80%"
	el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape}, time.Unix(330, 0))
	pl = el.relayout()
	fig = pl.unitOf(figID)
	if fig.floated != profile.FloatNone {
		t.Fatalf("80%% figure should temporarily fall back to FloatNone, got %v", fig.floated)
	}
	stored, _ := el.Editor.Engine.Snapshot().Node(figID)
	if profile.ShapeOf(stored).Float != profile.FloatRight {
		t.Fatalf("fallback mutated stored float intent to %v, want FloatRight", profile.ShapeOf(stored).Float)
	}
}

func TestFloatIndentedExclusionAndNoOverlap(t *testing.T) {
	schema := profile.Schema()

	t.Run("indented FloatLeft followed by top-level paragraph", func(t *testing.T) {
		el := newElement(t)
		el.viewport = ui.Rect{W: 960, H: 1200}
		figNode := profile.NewFigure(schema, profile.Picture{Media: "indented-left", Width: 600, Height: 400}, "Indented caption")
		quotedFig := doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(
			doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(figNode)),
		))
		paraNode := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Top-level sibling paragraph wrapping beside an indented float left figure with enough words to span multiple lines cleanly.", nil),
		))
		el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: []*doc.Node{quotedFig, paraNode}}}, time.Unix(200, 0))
		pl := el.relayout()

		var fig, para *unitLayout
		for _, u := range pl.units {
			if u.figure != nil && fig == nil {
				fig = u
			} else if u.figure == nil && fig != nil && para == nil {
				para = u
			}
		}
		if fig == nil || para == nil {
			t.Fatalf("expected figure and following paragraph, got %d units", len(pl.units))
		}
		n, _ := el.Editor.Engine.Snapshot().Node(fig.pres.Unit)
		shape := profile.ShapeOf(n)
		shape.DisplayWidth = "200px"
		shape.SetAlignMode(profile.ImageAlignFloatLeft)
		el.Editor.Do(profile.UpdateFigureMeta{ID: fig.pres.Unit, Shape: shape, Alt: "Indented caption"}, time.Unix(201, 0))
		pl = el.relayout()
		fig = pl.unitOf(fig.pres.Unit)
		para = pl.unitOf(para.pres.Unit)

		if fig.floated != profile.FloatLeft {
			t.Fatalf("expected active FloatLeft, got %v", fig.floated)
		}
		if fig.x <= 0 {
			t.Fatalf("expected indented figure with fig.x > 0, got %.1f", fig.x)
		}
		figLeft := fig.x + fig.box.X
		figRight := figLeft + fig.box.W
		wantMinX := figRight + fig.floatHSpace
		if para.x < wantMinX-0.5 {
			t.Fatalf("top-level paragraph x=%.1f overlaps indented FloatLeft [%.1f..%.1f] + gap %.1f (want >= %.1f)",
				para.x, figLeft, figRight, fig.floatHSpace, wantMinX)
		}
		if para.x+para.surfaces[0].w > el.Editor.metrics.Width+0.5 {
			t.Fatalf("wrapped paragraph right edge %.1f exceeds column width %.1f",
				para.x+para.surfaces[0].w, el.Editor.metrics.Width)
		}

		// Clicks inside the figure's page-space rect hit the figure; clicks in
		// the shifted prose column hit the paragraph.
		hitFig, ok := pl.hit(figLeft+fig.box.W/2, fig.y+fig.box.Y+fig.box.H/2)
		if !ok || hitFig.Node != fig.pres.Unit {
			t.Fatalf("click inside indented figure hit %+v (ok=%v), want figure %v", hitFig, ok, fig.pres.Unit)
		}
		hitPara, ok := pl.hit(para.x+16, para.y+8)
		if !ok || hitPara.Node != 0 || hitPara.Stop.Pos.Node != para.pres.Unit {
			t.Fatalf("click inside shifted prose hit %+v (ok=%v), want paragraph %v", hitPara, ok, para.pres.Unit)
		}
	})

	t.Run("deeply indented sibling next to FloatRight clears instead of overlapping", func(t *testing.T) {
		el := newElement(t)
		el.viewport = ui.Rect{W: 960, H: 1200}
		figNode := profile.NewFigure(schema, profile.Picture{Media: "float-right", Width: 600, Height: 400}, "")
		// Lightly indented sibling (1 quote level) should wrap cleanly without overlapping.
		lightQuote := doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(
			doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
				doc.TextItem("Lightly indented quote beside float right.", nil),
			)),
		))
		// Deeply indented sibling (8 quote levels) leaves < 220 DIP and must clear below.
		deepInner := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Deeply indented quote that cannot fit 220 DIP beside float right and must clear below.", nil),
		))
		deepQuote := deepInner
		for range 8 {
			deepQuote = doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(deepQuote))
		}
		el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: []*doc.Node{figNode, lightQuote, deepQuote}}}, time.Unix(210, 0))
		pl := el.relayout()
		if len(pl.units) < 3 {
			t.Fatalf("expected 3 units, got %d", len(pl.units))
		}
		figID := pl.units[0].pres.Unit
		lightID := pl.units[1].pres.Unit
		deepID := pl.units[2].pres.Unit
		n, _ := el.Editor.Engine.Snapshot().Node(figID)
		shape := profile.ShapeOf(n)
		shape.DisplayWidth = "50%"
		shape.SetAlignMode(profile.ImageAlignFloatRight)
		el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape}, time.Unix(211, 0))
		pl = el.relayout()

		fig := pl.unitOf(figID)
		light := pl.unitOf(lightID)
		deep := pl.unitOf(deepID)
		if fig.floated != profile.FloatRight {
			t.Fatalf("expected active FloatRight, got %v", fig.floated)
		}
		figLeft := fig.x + fig.box.X
		// Lightly indented sibling wraps beside the float and stops at figLeft - gap.
		if light.y >= fig.y+fig.h+fig.floatVSpace {
			t.Fatalf("lightly indented sibling unexpectedly cleared: y=%.1f floatBottom=%.1f", light.y, fig.y+fig.h+fig.floatVSpace)
		}
		if lightRight := light.x + light.surfaces[0].w; lightRight > figLeft-fig.floatHSpace+0.5 {
			t.Fatalf("lightly indented sibling right=%.1f overlaps FloatRight figLeft=%.1f (gap=%.1f)",
				lightRight, figLeft, fig.floatHSpace)
		}
		// Deeply indented sibling clears below the float instead of forcing overlap.
		wantClearY := fig.y + fig.h + fig.floatVSpace
		if deep.y < wantClearY-0.5 {
			t.Fatalf("deeply indented sibling y=%.1f did not clear FloatRight bottom %.1f (deep.x=%.1f, deep.w=%.1f, figLeft=%.1f)",
				deep.y, wantClearY, deep.x, deep.surfaces[0].w, figLeft)
		}
		// Clicking inside the figure hits the figure; clicking the wrapped quote hits the quote.
		hitFig, ok := pl.hit(figLeft+fig.box.W/2, fig.y+fig.box.Y+fig.box.H/2)
		if !ok || hitFig.Node != figID {
			t.Fatalf("click inside FloatRight hit %+v (ok=%v), want figure %v", hitFig, ok, figID)
		}
		hitLight, ok := pl.hit(light.x+10, light.y+8)
		if !ok || hitLight.Node != 0 || hitLight.Stop.Pos.Node != lightID {
			t.Fatalf("click inside wrapped quote hit %+v (ok=%v), want light %v", hitLight, ok, lightID)
		}
	})
}

func TestFloatVerticalArrowNavigation(t *testing.T) {
	schema := profile.Schema()
	spotY := func(pl *pageLayout, c doc.Caret) float32 {
		r, _, ok := pl.spot(c)
		if !ok {
			t.Fatalf("spot(%v) not found", c)
		}
		return r.Y + r.H/2
	}

	t.Run("up from first wrapped line beside tall float moves visually up and down is monotonic", func(t *testing.T) {
		el := newElement(t)
		el.viewport = ui.Rect{W: 960, H: 1200}
		aboveNode := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Paragraph sitting cleanly above the tall floated figure across the full column width.", nil),
		))
		figNode := profile.NewFigure(schema, profile.Picture{Media: "tall-nav", Width: 240, Height: 360}, "Figure caption below the tall image")
		p1Node := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("First wrapped paragraph sitting right beside the tall floated image with several lines of prose.", nil),
		))
		p2Node := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Second wrapped paragraph still beside the tall float.", nil),
		))
		belowNode := doc.NewNode(profile.Heading, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Heading below the floated figure once the layout clears.", nil),
		))
		el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: []*doc.Node{aboveNode, figNode, p1Node, p2Node, belowNode}}}, time.Unix(220, 0))
		pl := el.relayout()
		if len(pl.units) != 5 {
			t.Fatalf("expected 5 units, got %d", len(pl.units))
		}
		aboveID := pl.units[0].pres.Unit
		figID := pl.units[1].pres.Unit
		p1ID := pl.units[2].pres.Unit
		belowID := pl.units[4].pres.Unit

		n, _ := el.Editor.Engine.Snapshot().Node(figID)
		shape := profile.ShapeOf(n)
		shape.DisplayWidth = "220px"
		shape.SetAlignMode(profile.ImageAlignFloatLeft)
		el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape, Alt: "Figure caption below the tall image"}, time.Unix(221, 0))
		pl = el.relayout()

		fig := pl.unitOf(figID)
		p1 := pl.unitOf(p1ID)
		below := pl.unitOf(belowID)
		if fig.floated != profile.FloatLeft {
			t.Fatalf("expected FloatLeft, got %v", fig.floated)
		}
		if below.y < fig.bottom() {
			t.Fatalf("expected below unit (y=%.1f) to clear tall float bottom %.1f", below.y, fig.bottom())
		}
		// Ensure caption stands below p1's first line so the bug scenario is exercised.
		p1Start := doc.CaretAt(doc.Pos{Node: p1ID, Offset: 0})
		p1Y := spotY(pl, p1Start)
		capCaret := doc.CaretAt(doc.Pos{Node: figID, Offset: 0})
		capY := spotY(pl, capCaret)
		if capY <= p1Y {
			t.Fatalf("expected figure caption Y (%.1f) below p1 line 1 Y (%.1f)", capY, p1Y)
		}

		// 1. Pressing Up from p1 line 1 MUST move visually UP (to above paragraph, never down to caption).
		goalX := p1.x + 20
		upCaret, ok := pl.vertical(p1Start, goalX, true)
		if !ok {
			t.Fatal("Up from first wrapped line returned false")
		}
		upY := spotY(pl, upCaret)
		if upY >= p1Y {
			t.Fatalf("Up from first wrapped line (Y=%.1f) moved DOWN/stayed at Y=%.1f (caret=%v)", p1Y, upY, upCaret)
		}
		if upCaret.Pos.Node != aboveID {
			t.Fatalf("Up from first wrapped line landed on node %v, want above paragraph %v", upCaret.Pos.Node, aboveID)
		}

		// 2. Pressing Down repeatedly from the top of the page moves strictly downward at every step.
		cur := upCaret
		prevY := spotY(pl, cur)
		steps := 0
		for range 30 {
			next, moved := pl.vertical(cur, goalX, false)
			if !moved {
				break
			}
			nextY := spotY(pl, next)
			if nextY <= prevY {
				t.Fatalf("Down step %d reversed visual direction: prevY=%.1f -> nextY=%.1f (%v -> %v)", steps, prevY, nextY, cur, next)
			}
			cur, prevY = next, nextY
			steps++
		}
		if steps < 4 || cur.Pos.Node != belowID {
			t.Fatalf("Down walk finished after %d steps on node %v, want below paragraph %v", steps, cur.Pos.Node, belowID)
		}

		// 3. Pressing Down from the figure's caption moves strictly downward to belowNode (never up to p1).
		capDown, ok := pl.vertical(capCaret, fig.x+fig.box.X+20, false)
		if !ok {
			t.Fatal("Down from figure caption returned false")
		}
		if capDownY := spotY(pl, capDown); capDownY <= capY {
			t.Fatalf("Down from figure caption (Y=%.1f) jumped UP to Y=%.1f (%v)", capY, capDownY, capDown)
		}
		if capDown.Pos.Node != belowID {
			t.Fatalf("Down from figure caption landed on node %v, want below heading %v", capDown.Pos.Node, belowID)
		}
	})

	t.Run("up from first wrapped line when tall float is first unit on page", func(t *testing.T) {
		el := newElement(t)
		el.viewport = ui.Rect{W: 960, H: 1200}
		figNode := profile.NewFigure(schema, profile.Picture{Media: "first-tall", Width: 240, Height: 360}, "Caption at bottom of figure")
		p1Node := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
			doc.TextItem("Wrapped prose beside the leading tall floated figure.", nil),
		))
		el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: []*doc.Node{figNode, p1Node}}}, time.Unix(230, 0))
		pl := el.relayout()
		figID := pl.units[0].pres.Unit
		p1ID := pl.units[1].pres.Unit

		n, _ := el.Editor.Engine.Snapshot().Node(figID)
		shape := profile.ShapeOf(n)
		shape.DisplayWidth = "220px"
		shape.SetAlignMode(profile.ImageAlignFloatLeft)
		el.Editor.Do(profile.UpdateFigureMeta{ID: figID, Shape: shape, Alt: "Caption at bottom of figure"}, time.Unix(231, 0))
		pl = el.relayout()

		p1 := pl.unitOf(p1ID)
		p1Start := doc.CaretAt(doc.Pos{Node: p1ID, Offset: 0})
		p1Y := spotY(pl, p1Start)

		upCaret, ok := pl.vertical(p1Start, p1.x+20, true)
		if !ok {
			t.Fatal("Up from first wrapped line returned false")
		}
		upY := spotY(pl, upCaret)
		if upY >= p1Y {
			t.Fatalf("Up from first wrapped line (Y=%.1f) jumped down to Y=%.1f (%v)", p1Y, upY, upCaret)
		}
	})
}
