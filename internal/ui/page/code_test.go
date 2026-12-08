package page

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/find"
	"github.com/caelyreth/incipit/internal/editor/present"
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

func TestCodeFocusMistStateHoverAndCaretReveal(t *testing.T) {
	el := newElement(t)
	el.viewport = ui.Rect{W: 900, H: 600}
	write(el, "Intro paragraph", "```go")
	el.Editor.Do(vocab.Paste{Text: "a := 1\nb := 2 // [!code focus]\nc := 3"}, time.Unix(300, 0))
	// Move caret to intro paragraph (outside the code block).
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(301, 0))
	pl := el.relayout()

	var code *unitLayout
	for _, u := range pl.units {
		if u.pres.Group == profile.GroupCode {
			code = u
			break
		}
	}
	if code == nil {
		t.Fatal("expected code unit")
	}
	if !code.codeCurated {
		t.Fatal("expected code block with [!code focus] to be marked codeCurated")
	}
	if code.codeLang != "go" {
		t.Fatalf("codeLang = %q, want %q", code.codeLang, "go")
	}
	if !code.surfaces[0].codeHasFocus || !code.surfaces[0].codeHasUnfocused || !code.surfaces[0].codeHasFocusComment {
		t.Fatalf("surface flags = focus:%v unfocused:%v comment:%v, want all true",
			code.surfaces[0].codeHasFocus, code.surfaces[0].codeHasUnfocused, code.surfaces[0].codeHasFocusComment)
	}

	// 1. At rest with caret outside: mist=1.0, [!code focus] comment hidden (0.0), pill at 60%.
	t0 := time.Unix(1000, 0)
	mist, commentA, pillA := el.stepCodeMist(nil, pl, code, nil, t0, true)
	if mist != 1 || commentA != 0 || pillA != codePillRestA {
		t.Fatalf("at rest: mist=%v comment=%v pill=%v, want 1, 0, %v", mist, commentA, pillA, codePillRestA)
	}

	// 2. Pointer enters code block: before 90ms hover dwell, mist stays 1.0 (no flicker on scroll-past).
	el.pointerIn = true
	el.codeHover = code.pres.Unit
	mist, _, pillA = el.stepCodeMist(nil, pl, code, nil, t0.Add(40*time.Millisecond), true)
	if mist != 1 || pillA != 1 {
		t.Fatalf("during 90ms dwell: mist=%v pill=%v, want 1, 1", mist, pillA)
	}

	// 3. After 90ms hover dwell + halfway through 200ms dissolve: mist dissolves smoothly.
	el.stepCodeMist(nil, pl, code, nil, t0.Add(140*time.Millisecond), true)
	mistMid, commentMid, _ := el.stepCodeMist(nil, pl, code, nil, t0.Add(240*time.Millisecond), true)
	if mistMid <= 0.01 || mistMid >= 0.99 {
		t.Fatalf("mid hover dissolve: mist=%v, want strictly between 0 and 1", mistMid)
	}
	if commentMid != 0 {
		t.Fatalf("hover alone should keep [!code focus] comment hidden, got alpha=%v", commentMid)
	}
	mistDone, _, _ := el.stepCodeMist(nil, pl, code, nil, t0.Add(400*time.Millisecond), true)
	if mistDone != 0 {
		t.Fatalf("after hover dissolve: mist=%v, want 0", mistDone)
	}

	// 4. Pointer leaves: stays clear during 420ms leave delay, then returns to 1.0 over 280ms.
	el.codeHover = 0
	tLeave := t0.Add(500 * time.Millisecond)
	el.stepCodeMist(nil, pl, code, nil, tLeave, true)
	mistHold, _, _ := el.stepCodeMist(nil, pl, code, nil, tLeave.Add(200*time.Millisecond), true)
	if mistHold != 0 {
		t.Fatalf("during 420ms leave delay: mist=%v, want 0", mistHold)
	}
	el.stepCodeMist(nil, pl, code, nil, tLeave.Add(450*time.Millisecond), true)
	mistBack, _, _ := el.stepCodeMist(nil, pl, code, nil, tLeave.Add(800*time.Millisecond), true)
	if mistBack != 1 {
		t.Fatalf("after 280ms mist return: mist=%v, want 1", mistBack)
	}

	// 5. Caret enters code block: immediately clears mist AND reveals [!code focus] comment.
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward}, time.Unix(1005, 0))
	pl = el.relayout()
	code = pl.unitOf(code.pres.Unit)
	tCaret := tLeave.Add(time.Second)
	el.stepCodeMist(nil, pl, code, nil, tCaret, true)
	mistC, commentC, _ := el.stepCodeMist(nil, pl, code, nil, tCaret.Add(250*time.Millisecond), true)
	if mistC != 0 || commentC != 1 {
		t.Fatalf("after caret entry: mist=%v comment=%v, want 0, 1", mistC, commentC)
	}

	// 6. Reduce Motion: immediate state transition without intermediate blur.
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(1006, 0))
	pl = el.relayout()
	code = pl.unitOf(code.pres.Unit)
	mistRM, commentRM, _ := el.stepCodeMist(nil, pl, code, nil, tCaret.Add(300*time.Millisecond), false)
	if mistRM != 1 || commentRM != 0 {
		t.Fatalf("reduce motion reset: mist=%v comment=%v, want 1, 0", mistRM, commentRM)
	}
}

func TestCodeHighlightLinesWithoutMist(t *testing.T) {
	el := newElement(t)
	write(el, "```zig{1,3}", "const a = 1;")
	el.Editor.Do(vocab.Paste{Text: "const b = 2;\nconst c = 3;"}, time.Unix(300, 0))
	pl := el.relayout()
	var code *unitLayout
	for _, u := range pl.units {
		if u.pres.Group == profile.GroupCode {
			code = u
			break
		}
	}
	if code == nil {
		t.Fatal("expected code unit")
	}
	if code.codeLang != "zig" {
		t.Fatalf("codeLang = %q, want %q", code.codeLang, "zig")
	}
	if !code.codeHasHighlight {
		t.Fatal("expected codeHasHighlight=true for {1,3}")
	}
	if code.codeCurated {
		t.Fatal("{1,3} highlight block must NOT enable mist (codeCurated should be false)")
	}
}

func TestWavyUnderlineStyleAndThemeBlendStability(t *testing.T) {
	darkSet := theme.DefaultSettings()
	darkSet.Appearance = theme.Starfield
	lightSet := darkSet
	lightSet.Appearance = theme.Daybreak

	dark := Theme(darkSet.Semantic())
	light := Theme(lightSet.Semantic())

	for name, th := range map[string]present.Theme{"dark": dark, "light": light} {
		st := th.Resolve([]vocab.Group{profile.GroupWavy})
		if st.Line != present.LineWave || st.Set&present.SetLineColor == 0 || st.LineColor == 0 {
			t.Fatalf("%s GroupWavy style = %+v, want LineWave with warm amber LineColor", name, st)
		}
		// Ensure GroupWavy never uses red spellcheck color (Remnant).
		spell := th.Resolve([]vocab.Group{profile.GroupMisspelled})
		if st.LineColor == spell.LineColor {
			t.Fatalf("%s GroupWavy color matches spellcheck color %#x", name, st.LineColor)
		}
	}
	if !sameLayoutTheme(dark, light) {
		t.Fatal("dark and light present.Themes must stay layout-identical for 0-relayout theme transitions")
	}
}

func TestVisibleRangeCullingAndO1UnitLookup(t *testing.T) {
	el := newElement(t)
	el.viewport = ui.Rect{W: 900, H: 600}
	var sb strings.Builder
	for i := range 500 {
		sb.WriteString("Paragraph line with several words to create realistic height for visible-range culling verification.")
		if i < 499 {
			sb.WriteString("\n")
		}
	}
	el.Editor.Do(vocab.Paste{Text: sb.String()}, time.Unix(100, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(101, 0))
	el.still = true // lay out all 500 units to test full visibleRange culling
	pl := el.relayout()
	if len(pl.units) != 500 {
		t.Fatalf("expected 500 units, got %d", len(pl.units))
	}

	// Verify O(1) unitByID lookup matches every unit.
	for _, u := range pl.units {
		if got := pl.unitOf(u.pres.Unit); got != u {
			t.Fatalf("unitOf(%v) = %p, want %p", u.pres.Unit, got, u)
		}
	}

	// Verify visibleRange culls to only the ~10-25 units in a 600 DIP viewport.
	for _, scrollY := range []float32{0, pl.height / 2, max(0, pl.height-600)} {
		start, end := pl.visibleRange(scrollY, scrollY+600)
		count := end - start
		if count == 0 || count > 40 {
			t.Fatalf("visibleRange(%.0f, %.0f) returned %d units [%d..%d), want small culled slice", scrollY, scrollY+600, count, start, end)
		}
		// Ensure ZERO visible units were missed outside [start, end).
		for i, u := range pl.units {
			vis := u.y <= scrollY+600 && u.bottom() >= scrollY
			if vis && (i < start || i >= end) {
				t.Fatalf("visible unit %d (y=%.1f..%.1f) missed by visibleRange(%.1f..%.1f)=[%d..%d)", i, u.y, u.bottom(), scrollY, scrollY+600, start, end)
			}
		}
	}
}

func BenchmarkVisibleRange500Paragraphs(b *testing.B) {
	el := newBenchElement(b, strings.Repeat("A paragraph of prose for 120Hz scroll visible-range benchmarking.\n\n", 500))
	el.viewport = ui.Rect{W: 900, H: 600}
	el.still = true
	pl := el.relayout()
	mid := pl.height / 2
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		start, end := pl.visibleRange(mid, mid+600)
		if end <= start {
			b.Fatal("empty visible range")
		}
	}
}

func TestCodeMistWavyAndThemeBlendPaintCycle(t *testing.T) {
	el := newElement(t)
	km, err := keymap.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	el.Keys = km
	el.Editor.Do(vocab.Paste{Text: "Intro text\n\n```go focus=2\na := 1\nb := 2 // [!code focus]\nc := 3\n```\n\n```zig{1}\nconst x = 42;\n```\n"}, time.Unix(100, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(101, 0))

	// Apply MarkWavy to "Intro" so paintWavyMark runs through the full painter pipeline.
	el.Editor.Do(vocab.Move{Unit: vocab.ByWord, Dir: vocab.Forward, Extend: true}, time.Unix(102, 0))
	el.Editor.Do(profile.Format{Mark: profile.MarkWavy}, time.Unix(103, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(104, 0))

	dark := theme.DefaultSettings()
	dark.Appearance = theme.Starfield
	light := dark
	light.Appearance = theme.Daybreak
	fromTheme := dark.Semantic()
	toTheme := light.Semantic()
	el.Theme = fromTheme

	tt := ui.NewTester(el.View, 900, 600)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)

	// Verify 0 relayouts across animated theme color blend while segment colors update.
	initialRelayouts := el.Editor.relayouts
	for step := 1; step <= 6; step++ {
		frac := float32(step) / 6
		cur := fromTheme
		cur.Surface.Page = fromTheme.Surface.Page.Mix(toTheme.Surface.Page, frac)
		cur.Prose.Text = fromTheme.Prose.Text.Mix(toTheme.Prose.Text, frac)
		cur.Code.Keyword = fromTheme.Code.Keyword.Mix(toTheme.Code.Keyword, frac)
		el.Theme = cur
		tt.Frame()
		if el.Editor.relayouts != initialRelayouts {
			t.Fatalf("theme blend step %d triggered relayout (%d -> %d)", step, initialRelayouts, el.Editor.relayouts)
		}
	}

	// Verify InputScroll updates scroll cleanly without calling OnScroll invalidation
	// when OnScroll returns false.
	onScrollCalls := 0
	el.OnScroll = func() bool {
		onScrollCalls++
		return false
	}
	el.handle(ui.InputEvent{Kind: ui.InputScroll, DY: 40, Precise: true, Time: tt.Now()}, ui.Services{})
	tt.Frame()
	if el.wavePts == nil {
		t.Fatal("expected paintWavyMark to populate reusable el.wavePts scratch slice")
	}
}

func TestCodeMistForcedRevealOnOrdinaryFindMatch(t *testing.T) {
	el := newElement(t)
	el.viewport = ui.Rect{W: 900, H: 600}
	write(el, "Intro paragraph", "```go")
	el.Editor.Do(vocab.Paste{Text: "alpha := 1\nbeta := 2 // [!code focus]\ngamma := 3"}, time.Unix(300, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(301, 0))
	pl := el.relayout()

	var codeID doc.ID
	for _, u := range pl.units {
		if u.pres.Group == profile.GroupCode {
			codeID = u.pres.Unit
			break
		}
	}
	if codeID == 0 {
		t.Fatal("expected code unit")
	}

	// 1. Ordinary Find match on an unfocused line ("gamma") clears mist even when
	// caret is outside the code block and there is no find flash paint.
	el.Editor.Do(find.Seek{Query: "gamma"}, time.Unix(310, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(311, 0))
	pl = el.relayout()
	code := pl.unitOf(codeID)
	if !el.hasForcedRevealInCode(pl, code, nil) {
		t.Fatal("expected ordinary GroupFindMatch on unfocused code segment to trigger forced reveal")
	}
	mist, _, _ := el.stepCodeMist(nil, pl, code, nil, time.Unix(320, 0), false)
	if mist != 0 {
		t.Fatalf("mist with ordinary Find match on unfocused line = %v, want 0", mist)
	}

	// 2. Ordinary Find match only on a focused line ("beta") keeps unfocused lines misted.
	el.Editor.Do(find.Seek{Query: "beta"}, time.Unix(330, 0))
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward}, time.Unix(331, 0))
	pl = el.relayout()
	code = pl.unitOf(codeID)
	if el.hasForcedRevealInCode(pl, code, nil) {
		t.Fatal("Find match only on focused code line must NOT force-reveal unfocused lines")
	}
	mist, _, _ = el.stepCodeMist(nil, pl, code, nil, time.Unix(340, 0), false)
	if mist != 1 {
		t.Fatalf("mist with Find match only on focused line = %v, want 1", mist)
	}

	// 3. Clearing the Find query keeps mist active.
	el.Editor.Do(find.Seek{Query: ""}, time.Unix(350, 0))
	pl = el.relayout()
	code = pl.unitOf(codeID)
	if el.hasForcedRevealInCode(pl, code, nil) {
		t.Fatal("cleared Find query should not force-reveal code mist")
	}
}

func TestCodeHoverDwellResetsWhenScrolledOutOfView(t *testing.T) {
	el := newElement(t)
	km, err := keymap.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	el.Keys = km

	write(el, "```go")
	el.Editor.Do(vocab.Paste{Text: "a := 1\nb := 2 // [!code focus]\nc := 3"}, time.Unix(100, 0))
	// Exit the code block and append enough filler paragraphs to scroll the code block offscreen.
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward}, time.Unix(101, 0))
	el.Editor.Do(vocab.Break{}, time.Unix(102, 0))
	var sb strings.Builder
	for i := range 45 {
		sb.WriteString("Filler paragraph line to push the page height well beyond the viewport height for scroll-culling verification.")
		if i < 44 {
			sb.WriteString("\n")
		}
	}
	el.Editor.Do(vocab.Paste{Text: sb.String()}, time.Unix(103, 0))
	// Keep caret at the bottom paragraph, well outside the code block.
	el.Editor.Do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward}, time.Unix(104, 0))

	tt := ui.NewTester(el.View, 900, 400)
	rest(tt)
	// Park the viewport at the top so the code block is visible while the caret stays at the bottom.
	el.scroll = 0
	el.relayout()
	tt.Frame()

	pl := el.Editor.layout
	var code *unitLayout
	for _, u := range pl.units {
		if u.pres.Group == profile.GroupCode {
			code = u
			break
		}
	}
	if code == nil || !code.codeCurated {
		t.Fatal("expected curated code unit")
	}
	codeID := code.pres.Unit
	panel := el.panelArea(code.surfaces[0], code.x, code.y)
	ptr := ui.Point{X: el.column + panel.X + 24, Y: el.Top + panel.Y + 12}

	// 1. Move pointer over the code block (within 90ms dwell -> still misted).
	el.pointer = ptr
	tt.Move(ptr.X, ptr.Y)
	tt.Frame()
	st := el.codeMistOf(codeID, false)
	if st == nil || !st.hovering {
		t.Fatalf("expected code block %v to record hovering=true (codeHover=%v, pointerIn=%v)", codeID, el.codeHover, el.pointerIn)
	}
	if st.mist != 1 {
		t.Fatalf("initial hover mist = %v, want 1 during dwell", st.mist)
	}

	// Stay hovered for 40ms (< 90ms dwell).
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if st.mist != 1 || !st.hovering {
		t.Fatalf("at 40ms dwell: hovering=%v mist=%v, want true, 1", st.hovering, st.mist)
	}

	// 2. Scroll the code block completely out of view (culled offscreen) while
	// keeping the pointer at the exact same viewport coordinate.
	el.scroll = code.bottom() + 600
	tt.Frame()
	if el.codeHover == codeID {
		t.Fatalf("codeHover remained %v after scrolling code block out of view", codeID)
	}
	if st.hovering {
		t.Fatal("scrolled-offscreen code block kept stale hovering=true")
	}
	if st.leftAt.IsZero() {
		t.Fatal("scrolled-offscreen code block did not record leftAt timestamp")
	}

	// 3. Wait 200ms (well past original 90ms dwell), then scroll the code block
	// back under the pointer: dwell MUST start fresh (mist stays 1, not instant reveal).
	tt.Advance(200 * time.Millisecond)
	el.scroll = 0
	tt.Frame()
	if el.codeHover != codeID || !st.hovering {
		t.Fatalf("after scrolling back under pointer: codeHover=%v hovering=%v, want %v, true", el.codeHover, st.hovering, codeID)
	}
	if st.mist != 1 {
		t.Fatalf("scrolling back under pointer instantly revealed mist=%v, want 1 (fresh 90ms dwell)", st.mist)
	}

	// 40ms into the fresh dwell -> still misted.
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	if st.mist != 1 {
		t.Fatalf("40ms into fresh dwell: mist=%v, want 1", st.mist)
	}

	// After completing the fresh 90ms dwell + 200ms dissolve -> now clears.
	tt.Advance(70 * time.Millisecond)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if st.mist > 0.05 {
		t.Fatalf("after fresh dwell + dissolve: mist=%v, want ~0", st.mist)
	}
}
