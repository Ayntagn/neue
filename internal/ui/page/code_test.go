package page

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// write types lines, each ended with Return.
func write(el *Element, lines ...string) {
	for _, l := range lines {
		typeText(el, l)
		el.Editor.Do(vocab.Break{}, time.Unix(200, 0))
	}
	el.relayout()
}

// shoot keeps the tester's picture in INCIPIT_SHOTS, when set, to look at.
func shoot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("INCIPIT_SHOTS")
	if dir == "" {
		return
	}
	tt.Frame()
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

// TestACodeBlockShowsItsFences lays out a code block after a paragraph:
// its fences are lines of their own, on its panel.
func TestACodeBlockShowsItsFences(t *testing.T) {
	el := newElement(t)
	write(el, "A paragraph before the code.", "```go")
	el.Editor.Do(vocab.Paste{Text: "// Greet says hello.\nfunc Greet(name string) string {\n\treturn \"hello, \" + name + 42\n}"}, time.Unix(300, 0))
	el.relayout()
	tt := ui.NewTester(el.View, 900, 600)
	tt.Frame()
	tt.Advance(time.Second)
	shoot(t, tt, "code")
	var code *unitLayout
	for _, u := range el.Editor.layout.units {
		if u.pres.Group == profile.GroupCode {
			code = u
			break
		}
	}
	if code == nil {
		t.Fatal("no code unit laid out")
	}
	s := code.surfaces[0]
	if !s.panel || s.inset == 0 {
		t.Fatalf("code surface panel %v inset %v, want on a panel", s.panel, s.inset)
	}
	if n := len(s.layout.Lines()); n != 6 {
		t.Fatalf("code lays out %d lines, want 6: four of code and two fences: %q", n, s.text)
	}
}

// TestACodeBlockSelectedWholeIsRinged selects a code block whole: its
// paint is a ring on its panel, as a figure's, no wash over its rows.
func TestACodeBlockSelectedWholeIsRinged(t *testing.T) {
	el := newElement(t)
	write(el, "```go", "x := 1")
	typeText(el, "y := 2")
	el.Editor.Do(vocab.SelectScope{}, time.Unix(300, 0))
	el.Editor.Do(vocab.SelectScope{}, time.Unix(301, 0))
	tt := ui.NewTester(el.View, 900, 300)
	tt.Frame()
	tt.Advance(time.Second)
	shoot(t, tt, "code-held")
	pl := el.Editor.layout
	var code *unitLayout
	for _, u := range pl.units {
		if u.pres.Group == profile.GroupCode {
			code = u
		}
	}
	for _, pt := range el.shownPaints(pl) {
		if pt.Group != vocab.GroupSelection {
			continue
		}
		pcs := pl.pieces(code, pt.Covers[0])
		if len(pcs) != 1 || pcs[0].surface != -1 || len(pcs[0].rows) != 1 || !pcs[0].rows[0].object {
			t.Fatalf("pieces %+v, want one ring", pcs)
		}
		return
	}
	t.Fatal("no selection paint")
}

// Moving the caret in code presents the block as it was: what a guide
// tries out, as Tab indenting the line, does not take the block's place in
// the view's memo, so a move lays nothing out anew.
func TestACaretMoveInCodeKeepsItsPresentation(t *testing.T) {
	el := newElement(t)
	write(el, "```go", "x := 1")
	typeText(el, "y := 2")
	code := func() *unitLayout {
		for _, u := range el.Editor.layout.units {
			if u.pres.Group == profile.GroupCode {
				return u
			}
		}
		t.Fatal("no code unit")
		return nil
	}
	for i := range 3 {
		before := code()
		el.Editor.Do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}, time.Unix(int64(400+i), 0))
		el.relayout()
		if after := code(); after.pres != before.pres || after != before {
			t.Fatalf("move %d presented or laid the code anew", i)
		}
	}
}

// A code block keeps its lines whole: a line wider than its panel runs
// past it, the sideways wheel scrolls the block across within the panel,
// its text and its caret with it, and the caret moved past what it shows
// glides it into view.
func TestACodeBlockScrollsAcrossItsLongLines(t *testing.T) {
	el := newElement(t)
	long := "x := []string{" + strings.Repeat(`"word", `, 30) + "}"
	write(el, "```go", long)
	typeText(el, "y := 2")
	code := func() *unitLayout {
		for _, u := range el.Editor.layout.units {
			if u.pres.Group == profile.GroupCode {
				return u
			}
		}
		t.Fatal("no code unit")
		return nil
	}
	u := code()
	s := u.surfaces[0]
	if n := len(s.layout.Lines()); n != 4 {
		t.Fatalf("the code lays out %d lines, want its 4 unwrapped", n)
	}
	if u.across <= 0 || u.view.W <= 0 {
		t.Fatalf("a long line runs %v past a view %v", u.across, u.view)
	}
	left := s.x
	el.pointer = ui.Point{X: el.column + u.x + 20, Y: el.Top + u.y + 10}
	el.handle(ui.InputEvent{Kind: ui.InputScroll, DX: 120, Precise: true, Time: time.Unix(9100, 0)}, ui.Services{})
	if x := code().surfaces[0].x; x != left-120 {
		t.Fatalf("a sideways scroll left the code's text at %v, from %v", x, left)
	}
	if el.ScrollY() != 0 {
		t.Fatalf("a sideways scroll moved the page to %v", el.ScrollY())
	}
	// Back at the start of the long line, the caret glides the code back;
	// at its end, along to it.
	ed := el.Editor
	ed.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(9200, 0))
	for i, dir := range []vocab.VisualDirection{vocab.Down, vocab.LineEnd} {
		in, ok := ed.resolve(vocab.VisualMove{Dir: dir}, 600)
		if !ok {
			t.Fatalf("no move %v", dir)
		}
		ed.Do(in, time.Unix(int64(9201+i), 0))
		el.relayout()
	}
	if ed.Selection().Head.Offset != len(long) {
		t.Fatalf("the caret went to %v, not the long line's end", ed.Selection().Head)
	}
	ed.reveal = true
	el.follow(el.relayout(), time.Unix(9300, 0))
	el.paintNow, el.animate = time.Unix(9400, 0), false
	el.springs.now, el.springs.animate = el.paintNow, false
	el.settle(ed.layout, true)
	r, _ := ed.layout.caretBox(ed.Selection().Head, ed.metrics)
	u = code()
	if r.X < u.x+u.view.X || r.X > u.x+u.view.X+u.view.W {
		t.Fatalf("the caret at the line's end stands at %v, out of the view %v", r.X, u.view)
	}
	if code().surfaces[0].x >= left {
		t.Fatal("the caret at the line's end did not glide the code along")
	}
}

// A double click in a code block's opening fence selects the fence's run
// it lands in, its backticks or its info string, not the code below; typed
// text then takes the selected info string's place.
func TestADoubleClickInAFenceSelectsItsRun(t *testing.T) {
	el := newElement(t)
	write(el, "```go", "x := 1")
	typeText(el, "y := 2")
	code := func() (*unitLayout, *surfaceLayout) {
		for _, u := range el.Editor.layout.units {
			if u.pres.Group == profile.GroupCode {
				return u, u.surfaces[0]
			}
		}
		t.Fatal("no code unit")
		return nil, nil
	}
	// The fence's stops at the code's start: before its backticks (-6),
	// after them (-3), and at its line's end (-1).
	between := func(a, b int) (float32, float32) {
		u, s := code()
		ra, rb := s.caretRect(s.u16Of(0, a)), s.caretRect(s.u16Of(0, b))
		x, y := u.origin(s)
		return (ra.X+rb.X)/2 + x + el.column, ra.Y + y + ra.H/2 + el.Top - el.offset()
	}
	at := time.Unix(1000, 0)
	doubleClick := func(x, y float32) doc.Selection {
		for clicks := 1; clicks <= 2; clicks++ {
			for _, kind := range []ui.InputKind{ui.InputPointerDown, ui.InputPointerUp} {
				at = at.Add(time.Millisecond)
				el.handle(ui.InputEvent{Kind: kind, X: x, Y: y, Clicks: clicks, Time: at}, ui.Services{})
			}
		}
		return el.Editor.Selection()
	}
	if s := doubleClick(between(-6, -5)); s.Anchor.Stop != -6 || s.Head.Stop != -3 || s.Head.Offset != 0 {
		t.Fatalf("a double click on the backticks selected %v..%v", s.Anchor, s.Head)
	}
	if s := doubleClick(between(-3, -2)); s.Anchor.Stop != -3 || s.Head.Stop != -1 || s.Head.Offset != 0 {
		t.Fatalf("a double click on the info string selected %v..%v", s.Anchor, s.Head)
	}
	typeText(el, "rust")
	s := el.Editor.Selection()
	n, _ := el.Editor.Engine.Snapshot().Node(s.Head.Pos.Node)
	if info := profile.CodeInfo(n); info != "rust" || s.Head.Stop != -1 {
		t.Fatalf("typing over the selected info string left %q, the caret at stop %d", info, s.Head.Stop)
	}
	// The fence's stops now run from -8: its backticks to -5, "rust" to -1.
	doubleClick(between(-5, -4))
	el.Editor.Do(vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward}, at.Add(time.Millisecond))
	s = el.Editor.Selection()
	n, _ = el.Editor.Engine.Snapshot().Node(s.Head.Pos.Node)
	if info := profile.CodeInfo(n); info != "" || n.Kind() != profile.Code {
		t.Fatalf("deleting the selected info string left %q in a %v", info, n.Kind())
	}
}

// TestAnUnlabeledCodeBlockShowsAVirtualLanguageHint verifies that an unlabeled
// code block lays out a virtual detected-language hint beside its opening fence
// without adding stops, and drops the hint once an explicit language is typed.
func TestAnUnlabeledCodeBlockShowsAVirtualLanguageHint(t *testing.T) {
	render := func(name string, app theme.Appearance) {
		el := newElement(t)
		settings := theme.DefaultSettings()
		settings.Appearance = app
		el.Theme = settings.Semantic()
		write(el, "```")
		el.Editor.Do(vocab.Paste{Text: "package main\nfunc main() {\n    return\n}"}, time.Unix(300, 0))
		// Add a second explicitly labeled code block for visual comparison.
		el.Editor.Do(vocab.Break{}, time.Unix(301, 0))
		el.Editor.Do(vocab.Break{}, time.Unix(302, 0))
		el.Editor.Do(vocab.Break{}, time.Unix(303, 0))
		write(el, "```go")
		el.Editor.Do(vocab.Paste{Text: "package main\nfunc main() {\n    return\n}"}, time.Unix(304, 0))
		el.relayout()
		tt := ui.NewTester(func(c *ui.Context) {
			ui.Box(c).Fill().Background(el.Theme.Surface.Page).Children(func() { el.View(c) })
		}, 900, 460)
		el.Focus()
		tt.Frame()
		tt.Advance(time.Second)
		shoot(t, tt, name)

		var unlabeled, labeled *unitLayout
		for _, u := range el.Editor.layout.units {
			if u.pres.Group != profile.GroupCode {
				continue
			}
			if unlabeled == nil {
				unlabeled = u
			} else {
				labeled = u
			}
		}
		if unlabeled == nil || labeled == nil {
			t.Fatalf("expected two code units, got unlabeled=%v labeled=%v", unlabeled != nil, labeled != nil)
		}
		s := unlabeled.surfaces[0]
		if len(s.hints) != 1 {
			t.Fatalf("unlabeled code surface has %d hints, want 1", len(s.hints))
		}
		if s.hints[0].u != 3 {
			t.Fatalf("virtual hint anchored at u=%d, want 3 (after ```)", s.hints[0].u)
		}
		if len(labeled.surfaces[0].hints) != 0 {
			t.Fatalf("explicitly labeled code surface has %d hints, want 0", len(labeled.surfaces[0].hints))
		}
		// Typing an explicit language into the opening fence replaces the virtual hint.
		el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(305, 0))
		for range 3 {
			el.Editor.Do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Forward}, time.Unix(306, 0))
		}
		typeText(el, "ts")
		el.relayout()
		for _, u := range el.Editor.layout.units {
			if u.pres.Unit == unlabeled.pres.Unit && len(u.surfaces[0].hints) != 0 {
				t.Fatalf("after writing explicit info, virtual hints = %d, want 0", len(u.surfaces[0].hints))
			}
		}
	}
	render("code-virtual-hint-dark", theme.Starfield)
	render("code-virtual-hint-light", theme.Daybreak)
}

func scrolledCodePage(t *testing.T, fence, text string) (*Element, *ui.Tester, func() *unitLayout) {
	t.Helper()
	el := newElement(t)
	write(el, fence)
	el.Editor.Do(vocab.Paste{Text: text}, time.Unix(300, 0))
	tt := ui.NewTester(el.View, 900, 360)
	el.Focus()
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	code := func() *unitLayout {
		for _, u := range el.Editor.layout.units {
			if u.pres.Group == profile.GroupCode {
				return u
			}
		}
		t.Fatal("no code unit")
		return nil
	}
	return el, tt, code
}

func TestDragSelectionPastCodeBlockEdgeScrollsAcross(t *testing.T) {
	longLine := `RUN --mount=type=cache,target=/cache <<EOF echo "hello $USER" && cat /etc/os-release && echo "trailing-long-segment-to-scroll-far-right-1234567890"`
	el, tt, code := scrolledCodePage(t, "```", longLine)

	u := code()
	sc := el.codeScroll(u, false)
	if sc == nil || sc.X <= 0 {
		t.Fatalf("after paste, code scroll = %+v, want scrolled right", sc)
	}
	scrolledRight := sc.X
	s := u.surfaces[0]
	line2 := s.layout.Lines()[1]
	yLine2 := el.Top + u.y + s.y + line2.Rect.Y + line2.Rect.H/2
	xStart := el.column + u.x + u.view.X + 220
	xPastLeft := el.column + u.x + u.view.X - 60

	el.handle(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: xStart, Y: yLine2, Clicks: 1, Time: tt.Now()}, ui.Services{})
	el.handle(ui.InputEvent{Kind: ui.InputPointerMove, X: xPastLeft, Y: yLine2, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	for range 80 {
		tt.Advance(20 * time.Millisecond)
		if el.codeScroll(code(), false).X == 0 {
			break
		}
	}
	tt.Advance(time.Second)
	if got := el.codeScroll(code(), false).X; got != 0 {
		t.Fatalf("after dragging past left edge, code scroll = %v, want 0 (started at %v)", got, scrolledRight)
	}
	if tt.FramePending() {
		t.Fatal("drag auto-scroll kept requesting frames after reaching left bound")
	}
	// Dragging past the right edge while still held scrolls back right.
	xPastRight := el.column + u.x + u.view.X + u.view.W + 60
	el.handle(ui.InputEvent{Kind: ui.InputPointerMove, X: xPastRight, Y: yLine2, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	for range 80 {
		tt.Advance(20 * time.Millisecond)
	}
	if got := el.codeScroll(code(), false).X; got <= 0 {
		t.Fatalf("after dragging past right edge, code scroll = %v, want > 0", got)
	}
	el.handle(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: xPastRight, Y: yLine2, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	tt.Advance(time.Second)
	if sel := el.Editor.Selection(); sel.IsCollapsed() || sel.Head.Pos.Offset <= sel.Anchor.Pos.Offset {
		t.Fatalf("selection after bidirectional edge drag = %+v, want head past anchor", sel)
	}
}

func TestDragOntoShorterLineRevealsHeadAcross(t *testing.T) {
	longLine := `RUN --mount=type=cache,target=/cache <<EOF echo "hello $USER" && cat /etc/os-release && echo "trailing-long-segment-1234567890"`
	el, tt, code := scrolledCodePage(t, "```", longLine)

	u := code()
	sc := el.codeScroll(u, false)
	if sc == nil || sc.X <= 0 {
		t.Fatalf("code scroll = %+v, want > 0", sc)
	}
	// Plain click near the end should not reveal horizontally (Glance stays put).
	s := u.surfaces[0]
	ox, oy := u.origin(s)
	rEnd := s.caretRect(s.u16Of(len(longLine)-5, 0))
	clickX, clickY := el.column+ox+rEnd.X, el.Top+oy+rEnd.Y+rEnd.H/2
	scrolledBeforeClick := sc.X
	el.handle(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: clickX, Y: clickY, Clicks: 1, Time: tt.Now()}, ui.Services{})
	el.handle(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: clickX, Y: clickY, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	tt.Advance(time.Second)
	if got := el.codeScroll(code(), false).X; got != scrolledBeforeClick {
		t.Fatalf("plain click changed code scroll from %v to %v", scrolledBeforeClick, got)
	}

	// Drag onto the shorter line 1 (opening fence, whose end is off-screen left)
	// and release immediately without dwelling past the edge: release reveals head.
	line1 := s.layout.Lines()[0]
	yLine1 := el.Top + u.y + s.y + line1.Rect.Y + line1.Rect.H/2
	xInView := el.column + u.x + u.view.X + 80
	el.handle(ui.InputEvent{Kind: ui.InputPointerDown, Button: 0, X: xInView, Y: clickY, Clicks: 1, Time: tt.Now()}, ui.Services{})
	el.handle(ui.InputEvent{Kind: ui.InputPointerMove, X: xInView, Y: yLine1, Time: tt.Now()}, ui.Services{})
	el.handle(ui.InputEvent{Kind: ui.InputPointerUp, Button: 0, X: xInView, Y: yLine1, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if got := el.codeScroll(code(), false).X; got != 0 {
		t.Fatalf("drag release onto off-screen fence left code scroll = %v, want 0", got)
	}
}

func TestCodeRevealAcrossUsesViewCoordinatesAndWholeSelectionPanelWidth(t *testing.T) {
	longLine := strings.Repeat("abcdefghij", 15)
	el, _, codeFn := scrolledCodePage(t, "```go", longLine)

	code := codeFn()
	sc := el.codeScroll(code, true)
	panelRect, ok := panelOf(code)
	wantW := code.surfaces[0].w + 2*code.surfaces[0].left
	if !ok || panelRect.W != wantW {
		t.Fatalf("scrolled panelOf = %v (ok=%v), want full panel width %v", panelRect, ok, wantW)
	}

	// With scroll at 0 and caret inside u.view.W - 2*Body - margin, revealAcross
	// must not trigger a premature scroll just because s.left was added.
	sc.X = 0
	sc.Glide.Cancel()
	placeAcross(code, 0)
	s := code.surfaces[0]
	room := el.Editor.metrics.Body * 2
	const margin = 8
	chosenOff := -1
	for off := 1; off <= len(longLine); off++ {
		cr := s.caretRect(s.u16Of(off, 0))
		if cr.X+room+margin <= code.view.W && s.left+cr.X+room+margin > code.view.W {
			chosenOff = off
			break
		}
	}
	if chosenOff < 0 {
		t.Fatal("could not find offset in the s.left boundary band")
	}
	pos := el.Editor.Selection().Head.Pos
	pos.Offset = chosenOff
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(pos)}, time.Unix(400, 0))
	el.follow(el.relayout(), time.Unix(401, 0))
	if sc.Glide.Moving() || sc.X != 0 {
		t.Fatalf("revealAcross scrolled at offset %d inside view.W=%v: sc.X=%v moving=%v", chosenOff, code.view.W, sc.X, sc.Glide.Moving())
	}
}

func TestSelectionToolsFollowHorizontalScroll(t *testing.T) {
	longLine := strings.Repeat("token ", 30)
	el, tt, code := scrolledCodePage(t, "```", longLine)

	for range 50 {
		el.Editor.Do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}, tt.Now())
		tt.Frame()
	}
	for range 8 {
		el.Editor.Do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward, Extend: true}, tt.Now())
		tt.Frame()
	}
	rest(tt)
	strongBefore, ok := tt.Find("Strong")
	if !ok {
		t.Fatalf("selection tools did not appear: %v", tt.Texts())
	}
	sc := el.codeScroll(code(), true)
	sc.Glide.To(sc.X, max(0, sc.X-120), tt.Now())
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	strongAfter, ok := tt.Find("Strong")
	if !ok {
		t.Fatal("selection tools disappeared after horizontal glide")
	}
	if strongAfter.X <= strongBefore.X {
		t.Fatalf("selection tools X stayed at %v (before %v) after gliding left", strongAfter.X, strongBefore.X)
	}
}
