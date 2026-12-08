package page

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/spelling"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func buildRound5Page(t *testing.T, intern *doc.Interner, showNotation bool, children ...*doc.Node) *Element {
	t.Helper()
	if intern == nil {
		intern = doc.NewInterner()
	}
	prog, err := manifest.Compile(nil, showNotation)
	if err != nil {
		t.Fatalf("compile program: %v", err)
	}
	bare, err := doc.NewSnapshot(profile.Schema(), intern, doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 7)
	if err != nil {
		t.Fatalf("new snapshot: %v", err)
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: children}); err != nil {
		t.Fatalf("insert nodes: %v", err)
	}
	snap, err := tx.Commit()
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	ed := NewEditor(engine.New(snap, prog, engine.Options{}), 1)
	el := NewElement(ed)
	s := theme.DefaultSettings()
	s.Appearance = theme.Starfield
	el.Theme = s.Semantic()
	el.Prose = s.Prose()
	return el
}

func TestSurfaceColorsAndDecosCacheByLinkResolveGen(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	wlMark := empty.With(profile.WikilinkMark("MissingNote", "Missing"))
	localMark := empty.With(profile.LinkMark("./missing.md", ""))
	extMark := empty.With(profile.LinkMark("https://go.dev", ""))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("See ", empty),
		doc.TextItem("Missing", wlMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("local", localMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("external", extMark),
	))

	el := buildRound5Page(t, intern, true, para)
	wlResolved := false
	localResolved := false
	wlCalls := 0
	localCalls := 0
	el.ResolveWikilink = func(target string) bool {
		wlCalls++
		return wlResolved
	}
	el.ResolveLocalLink = func(target string) (bool, string) {
		localCalls++
		return localResolved, "notes/" + strings.TrimPrefix(target, "./")
	}

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()
	if wlCalls != 1 {
		t.Fatalf("frame 1: ResolveWikilink called %d times, want 1", wlCalls)
	}
	if localCalls != 1 {
		t.Fatalf("frame 1: ResolveLocalLink called %d times, want 1 (external URL must not call ResolveLocalLink)", localCalls)
	}

	// Verify unresolved ink + dotted underline on both wikilink and unresolved local link.
	pu := el.Editor.layout.units[0]
	s := pu.surfaces[0]
	colors := el.surfaceColors(s)
	foundWL, foundLocal, foundExt := false, false, false
	for i, sg := range s.segs {
		switch sg.text {
		case "Missing":
			foundWL = true
			if colors[i] != el.Theme.Text.Muted || !s.cachedUnresolved[i] {
				t.Fatalf("unresolved wikilink color=%v unresolved=%v, want Muted+true", colors[i], s.cachedUnresolved[i])
			}
		case "local":
			foundLocal = true
			if colors[i] != el.Theme.Text.Muted || !s.cachedUnresolved[i] {
				t.Fatalf("unresolved local link color=%v unresolved=%v, want Muted+true", colors[i], s.cachedUnresolved[i])
			}
		case "external":
			foundExt = true
			if colors[i] != el.Theme.Accent.Foreground || s.cachedUnresolved[i] {
				t.Fatalf("external link color=%v unresolved=%v, want Accent+false", colors[i], s.cachedUnresolved[i])
			}
		}
	}
	if !foundWL || !foundLocal || !foundExt {
		t.Fatalf("missing expected link segments: wl=%v local=%v ext=%v", foundWL, foundLocal, foundExt)
	}
	dottedCount := 0
	for _, sd := range el.decos {
		if sd.look.line == present.LineDotted {
			dottedCount++
		}
	}
	if dottedCount < 2 {
		t.Fatalf("expected at least 2 LineDotted decos (wikilink + unresolved local link), got %d", dottedCount)
	}

	// Repeated frames MUST hit surfaceColors & decos cache with ZERO resolver calls.
	for frame := 0; frame < 5; frame++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if wlCalls != 1 || localCalls != 1 {
		t.Fatalf("cache miss on repeated frames: wlCalls=%d localCalls=%d, want 1 each", wlCalls, localCalls)
	}

	// Flip resolution and bump LinkResolveGen -> resolves ONCE, then caches again.
	wlResolved = true
	localResolved = true
	el.LinkResolveGen++
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if wlCalls != 2 || localCalls != 2 {
		t.Fatalf("after LinkResolveGen bump: wlCalls=%d localCalls=%d, want 2 each", wlCalls, localCalls)
	}
	for frame := 0; frame < 3; frame++ {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	if wlCalls != 2 || localCalls != 2 {
		t.Fatalf("cache miss after bump: wlCalls=%d localCalls=%d, want 2 each", wlCalls, localCalls)
	}
	colors = el.surfaceColors(s)
	for i, sg := range s.segs {
		if sg.text == "Missing" || sg.text == "local" {
			if colors[i] != el.Theme.Accent.Foreground || s.cachedUnresolved[i] {
				t.Fatalf("resolved %q color=%v unresolved=%v, want Accent+false", sg.text, colors[i], s.cachedUnresolved[i])
			}
		}
	}
}

func TestLayoutCacheEvictionReleasesUnitLayouts(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	p1 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("First paragraph", empty)))
	p2 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Second paragraph", empty)))
	el := buildRound5Page(t, intern, true, p1, p2)

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	secondID := rootSlot.Child(1).ID()
	u2 := el.Editor.cache.units[secondID]
	if u2 == nil || len(u2.surfaces) == 0 || !u2.surfaces[0].layout.Shaped() {
		t.Fatal("expected second unit to be shaped in layoutCache")
	}

	// Rebuild with only the first presentation -> evicts u2 and releases its shaped TextLayout immediately.
	pres0 := el.Editor.layout.units[0].pres
	el.Editor.cache.build([]*present.Presentation{pres0}, nil, el.Editor.deco, el.Editor.theme, el.Editor.metrics, nil, el.Editor.Selection(), el.Editor.Engine.Snapshot())
	if _, still := el.Editor.cache.units[secondID]; still {
		t.Fatal("expected second unit to be evicted from lc.units")
	}
	if u2.surfaces[0].layout.Shaped() {
		t.Fatal("expected evicted unit's TextLayout to be released immediately")
	}
}

func TestCodeBlockLineNumbersGeometryFenceExclusionOverridesAndCopy(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Prose untouched by CodeLineNumbers.", empty)))
	codePlain := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem("line1()\nline2()\nline3()", empty)))
	codeForceOn := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go {linenos}")})),
		doc.InlineSlot(doc.TextItem("forced1()\nforced2()", empty)))
	codeForceOff := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go {nolinenos}")})),
		doc.InlineSlot(doc.TextItem("hidden1()\nhidden2()", empty)))
	var manyLines strings.Builder
	for i := 1; i <= 105; i++ {
		if i > 1 {
			manyLines.WriteByte('\n')
		}
		fmt.Fprintf(&manyLines, "val_%03d := %d", i, i)
	}
	code105 := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem(manyLines.String(), empty)))

	// Long single-line code block to verify horizontal scrolling clip with line numbers.
	codeLong := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem(strings.Repeat("x := longIdentifierName + ", 10)+"0", empty)))

	el := buildRound5Page(t, intern, true, para, codePlain, codeForceOn, codeForceOff, code105, codeLong)
	tt := ui.NewTester(el.View, 760, 1200)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	paraID := rootSlot.Child(0).ID()
	plainID := rootSlot.Child(1).ID()
	forceOnID := rootSlot.Child(2).ID()
	forceOffID := rootSlot.Child(3).ID()
	manyID := rootSlot.Child(4).ID()
	longID := rootSlot.Child(5).ID()

	proseBefore := el.Editor.layout.unitOf(paraID)

	// With CodeLineNumbers == false: plain & forceOff have gutterW == 0, while {linenos} forces gutterW > 0!
	if u := el.Editor.layout.unitOf(plainID); u.surfaces[0].gutterW != 0 {
		t.Fatalf("plain code gutterW = %v when CodeLineNumbers=false, want 0", u.surfaces[0].gutterW)
	}
	if u := el.Editor.layout.unitOf(forceOffID); u.surfaces[0].gutterW != 0 {
		t.Fatalf("nolinenos code gutterW = %v, want 0", u.surfaces[0].gutterW)
	}
	uOn := el.Editor.layout.unitOf(forceOnID)
	if uOn.surfaces[0].gutterW <= 0 {
		t.Fatal("expected {linenos} fence override to enable gutterW even when CodeLineNumbers=false")
	}
	if uOn.codeLang != "go" {
		t.Fatalf("uOn.codeLang = %q, want %q", uOn.codeLang, "go")
	}
	if uOn.view != (ui.Rect{X: uOn.surfaces[0].left, W: uOn.surfaces[0].w, H: uOn.h}) {
		t.Fatalf("{linenos} u.view = %v, want {X:%v W:%v H:%v}", uOn.view, uOn.surfaces[0].left, uOn.surfaces[0].w, uOn.h)
	}

	// Enable CodeLineNumbers globally -> prose unit MUST remain cached (pointer equality),
	// plain & 105-line & long code get gutters, {nolinenos} stays 0.
	el.CodeLineNumbers = true
	tt.Frame()

	if el.Editor.layout.unitOf(paraID) != proseBefore {
		t.Fatal("toggling CodeLineNumbers unexpectedly invalidated cached prose paragraph layout")
	}
	if u := el.Editor.layout.unitOf(forceOffID); u.surfaces[0].gutterW != 0 {
		t.Fatalf("{nolinenos} code gutterW = %v when CodeLineNumbers=true, want 0", u.surfaces[0].gutterW)
	}

	uPlain := el.Editor.layout.unitOf(plainID)
	sPlain := uPlain.surfaces[0]
	firstLine, lastLine := codeFenceLineBounds(sPlain)
	if firstLine != 1 || lastLine-firstLine != 3 {
		t.Fatalf("notation-shown fence bounds: first=%d count=%d (total lines=%d), want first=1 count=3",
			firstLine, lastLine-firstLine, len(sPlain.layout.Lines()))
	}
	wantDigitW := monoDigitWidth(sPlain.fontSize * codeLineNumScale)
	wantGutter2 := float32(2)*wantDigitW + 18
	if math.Abs(float64(sPlain.gutterW-wantGutter2)) > 0.01 {
		t.Fatalf("2-digit gutterW = %v, want %v", sPlain.gutterW, wantGutter2)
	}
	// Symmetric-fix check: panelArea AND panelOf compute W = s.w + s.left + s.rightInset == column width!
	colW := el.Editor.metrics.Width
	pArea := el.panelArea(sPlain, uPlain.x, uPlain.y)
	pOf, ok := panelOf(uPlain)
	if !ok {
		t.Fatal("panelOf returned false for code block")
	}
	if math.Abs(float64(pArea.W-colW)) > 0.1 || math.Abs(float64(pOf.W-colW)) > 0.1 {
		t.Fatalf("panelArea.W=%v panelOf.W=%v, want column width %v (NOT s.w + 2*s.left = %v)",
			pArea.W, pOf.W, colW, sPlain.w+2*sPlain.left)
	}
	if uPlain.view.X != sPlain.left || uPlain.view.W != sPlain.w {
		t.Fatalf("uPlain.view = %v, want X=%v W=%v", uPlain.view, sPlain.left, sPlain.w)
	}

	// 105 lines -> 3-digit gutter must be wider by 1 monoCharW than 2-digit gutter.
	u105 := el.Editor.layout.unitOf(manyID)
	s105 := u105.surfaces[0]
	f105, l105 := codeFenceLineBounds(s105)
	if l105-f105 != 105 {
		t.Fatalf("105-line code count = %d, want 105", l105-f105)
	}
	wantGutter3 := float32(3)*wantDigitW + 18
	if math.Abs(float64(s105.gutterW-wantGutter3)) > 0.01 {
		t.Fatalf("3-digit gutterW = %v, want %v", s105.gutterW, wantGutter3)
	}

	// Long code block horizontal scroll: u.view.X stays at s.left while s.x slides left.
	uLong := el.Editor.layout.unitOf(longID)
	if uLong.across <= 0 {
		t.Fatalf("expected long code block to overflow horizontally, across=%v", uLong.across)
	}
	if !el.panCode(uLong, 40) {
		t.Fatal("expected panCode to scroll horizontally")
	}
	if uLong.surfaces[0].x >= uLong.surfaces[0].left {
		t.Fatalf("scrolled s.x = %v, want < s.left (%v)", uLong.surfaces[0].x, uLong.surfaces[0].left)
	}
	if uLong.view.X != uLong.surfaces[0].left {
		t.Fatalf("scrolled u.view.X = %v, want s.left (%v)", uLong.view.X, uLong.surfaces[0].left)
	}

	// Copy from code block MUST NEVER include line numbers.
	slot := doc.SlotRef{Node: plainID, Slot: 0}
	startC := doc.CaretAt(doc.At(slot, 0))
	endC := doc.CaretAt(doc.At(slot, len("line1()\nline2()\nline3()")))
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: endC, Anchor: &startC, Extend: true, Clicks: 1},
		At:     time.Unix(1, 0),
	})
	_, copied := el.Editor.copy()
	if copied != "line1()\nline2()\nline3()" {
		t.Fatalf("copied code = %q, want exact code without line numbers", copied)
	}

	// Switch to Daybreak Light and paint with caret inside plain code block (exercises active caret line + light theme).
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 8)), Clicks: 1},
		At:     time.Unix(2, 0),
	})
	light := theme.DefaultSettings()
	light.Appearance = theme.Daybreak
	el.Theme = light.Semantic()
	tt.Frame()

	// Also verify fence line bounds when inline notation is hidden (block markers still excluded)
	// AND when a code surface has no fence segGhost lines at all!
	codeHidden := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem("a()\nb()\nc()", empty)))
	elHidden := buildRound5Page(t, intern, false, codeHidden)
	elHidden.CodeLineNumbers = true
	ttHidden := ui.NewTester(elHidden.View, 760, 600)
	ttHidden.Frame()
	uH := elHidden.Editor.layout.units[0]
	fh, lh := codeFenceLineBounds(uH.surfaces[0])
	if lh-fh != 3 {
		t.Fatalf("notation-hidden fence bounds: first=%d count=%d, want count=3", fh, lh-fh)
	}
	if uH.surfaces[0].gutterW <= 0 || uH.view.X != uH.surfaces[0].left {
		t.Fatalf("notation-hidden gutter/view invalid: gutterW=%v view=%v left=%v",
			uH.surfaces[0].gutterW, uH.view, uH.surfaces[0].left)
	}
	noFenceLay := ui.ShapeRichTextWith(
		[]ui.Span{{Text: "a()\nb()\nc()", Font: theme.MonoFontFamily, Size: 13}},
		ui.Font{Family: theme.MonoFontFamily, Size: 13},
		ui.TextShape{},
	)
	defer noFenceLay.Release()
	noFenceSurf := &surfaceLayout{
		layout: noFenceLay,
		segs: []seg{
			{kind: segText, u0: 0, u1: 3, text: "a()"},
			{kind: segBreak, u0: 3, u1: 4, text: "\n"},
			{kind: segText, u0: 4, u1: 7, text: "b()"},
			{kind: segBreak, u0: 7, u1: 8, text: "\n"},
			{kind: segText, u0: 8, u1: 11, text: "c()"},
		},
	}
	nfFirst, nfLast := codeFenceLineBounds(noFenceSurf)
	if nfFirst != 0 || nfLast-nfFirst != 3 {
		t.Fatalf("no-fence surface bounds: first=%d count=%d, want first=0 count=3", nfFirst, nfLast-nfFirst)
	}
}

func TestMarkdownLinkCursorHoverTooltipUnresolvedAndCaretPill(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	wlMark := empty.With(profile.WikilinkMark("Target Note#Sec", "See Sec"))
	extMark := empty.With(profile.LinkMarkWithRef("https://go.dev/doc/effective_go", "Effective Go", "go-eff", profile.LinkStyleFull))
	localMark := empty.With(profile.LinkMark("./missing-guide.md", ""))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Open ", empty),
		doc.TextItem("See Sec", wlMark),
		doc.TextItem(" or ", empty),
		doc.TextItem("Go Docs", extMark),
		doc.TextItem(" or ", empty),
		doc.TextItem("Missing", localMark),
	))

	el := buildRound5Page(t, intern, true, para)
	el.ResolveLocalLink = func(target string) (bool, string) {
		return false, ""
	}
	hintCalls := 0
	var lastHintResolved bool
	el.LinkHoverHint = func(click LinkClick, resolved bool) string {
		hintCalls++
		lastHintResolved = resolved
		if !resolved {
			return "missing"
		}
		return "open"
	}
	var edited []LinkClick
	el.OnEditLink = func(c LinkClick) { edited = append(edited, c) }

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	paraID := rootSlot.Child(0).ID()
	pu := el.Editor.layout.unitOf(paraID)
	s := pu.surfaces[0]

	pointOf := func(text string) ui.Point {
		for _, sg := range s.segs {
			if sg.text == text {
				r := s.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})[0]
				return ui.Point{X: pu.x + s.x + r.X + r.W/2, Y: pu.y + s.y + r.Y + r.H/2}
			}
		}
		t.Fatalf("segment %q not found", text)
		return ui.Point{}
	}

	wlPt := pointOf("See Sec")
	extPt := pointOf("Go Docs")
	localPt := pointOf("Missing")

	// --- Cursor accuracy rules ---
	// Wikilink: plain hover -> CursorPointer; Alt hover -> CursorText.
	el.hoverMods = 0
	if cur, ok := el.cursorAt(wlPt.X, wlPt.Y); !ok || cur != ui.CursorPointer {
		t.Fatalf("wikilink plain hover cursor = (%v, %v), want CursorPointer", cur, ok)
	}
	el.hoverMods = ui.Alt
	if cur, ok := el.cursorAt(wlPt.X, wlPt.Y); !ok || cur != ui.CursorText {
		t.Fatalf("wikilink Alt hover cursor = (%v, %v), want CursorText", cur, ok)
	}

	// Markdown link: plain hover & Shift-only -> CursorText (I-beam);
	// primary (Cmd/Super/Ctrl), primary|Shift, primary|Alt -> CursorPointer.
	el.hoverMods = 0
	if cur, ok := el.cursorAt(extPt.X, extPt.Y); !ok || cur != ui.CursorText {
		t.Fatalf("markdown link plain hover cursor = (%v, %v), want CursorText", cur, ok)
	}
	el.hoverMods = ui.Shift
	if cur, ok := el.cursorAt(extPt.X, extPt.Y); !ok || cur != ui.CursorText {
		t.Fatalf("markdown link Shift-only cursor = (%v, %v), want CursorText", cur, ok)
	}
	for _, mod := range []ui.Modifiers{ui.Cmd, ui.Super, ui.Ctrl, ui.Cmd | ui.Shift, ui.Cmd | ui.Alt} {
		el.hoverMods = mod
		if cur, ok := el.cursorAt(extPt.X, extPt.Y); !ok || cur != ui.CursorPointer {
			t.Fatalf("markdown link mod=%v cursor = (%v, %v), want CursorPointer", mod, cur, ok)
		}
	}
	el.hoverMods = ui.Shift
	if cur, ok := el.cursorAt(wlPt.X, wlPt.Y); !ok || cur != ui.CursorText {
		t.Fatalf("wikilink Shift-only cursor = (%v, %v), want CursorText", cur, ok)
	}
	for _, mod := range []ui.Modifiers{ui.Cmd, ui.Cmd | ui.Shift, ui.Cmd | ui.Alt} {
		el.hoverMods = mod
		if cur, ok := el.cursorAt(wlPt.X, wlPt.Y); !ok || cur != ui.CursorPointer {
			t.Fatalf("wikilink mod=%v cursor = (%v, %v), want CursorPointer", mod, cur, ok)
		}
	}

	// KeyDown / KeyUp updates hoverMods live.
	el.handle(ui.InputEvent{Kind: ui.InputKeyDown, Mods: ui.Cmd}, ui.Services{})
	if el.hoverMods != ui.Cmd {
		t.Fatalf("hoverMods after KeyDown = %v, want Cmd", el.hoverMods)
	}
	el.handle(ui.InputEvent{Kind: ui.InputKeyUp, Mods: 0}, ui.Services{})
	if el.hoverMods != 0 {
		t.Fatalf("hoverMods after KeyUp = %v, want 0", el.hoverMods)
	}

	// --- 450ms hover target tooltip state ---
	el.pointerIn = true
	el.pointer = ui.Point{X: localPt.X + el.column, Y: localPt.Y + el.Top - el.offset()}
	hit, ok := el.linkAt(localPt.X, localPt.Y)
	if !ok || !hit.unresolved {
		t.Fatalf("expected unresolved local link hit, got ok=%v hit=%+v", ok, hit)
	}
	t0 := tt.Now()
	el.setHoverLink(hit, t0)
	if el.hoverLinkTooltipActive(t0.Add(200 * time.Millisecond)) {
		t.Fatal("tooltip must NOT be active before 450ms dwell")
	}
	if !el.hoverLinkTooltipActive(t0.Add(450 * time.Millisecond)) {
		t.Fatal("tooltip MUST be active at 450ms continuous dwell")
	}
	// Advance tester clock >= 450ms and paint -> invokes LinkHoverHint and shapes tooltip layout.
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if hintCalls == 0 || lastHintResolved {
		t.Fatalf("expected LinkHoverHint invoked with resolved=false, calls=%d resolved=%v", hintCalls, lastHintResolved)
	}
	if el.linkTooltipLay == nil {
		t.Fatal("expected linkTooltipLay to be shaped after 450ms hover")
	}

	// Middle truncation enforces <= 48 runes.
	longURL := "https://example.com/" + strings.Repeat("segment/", 15) + "target.html"
	trunc := middleTruncate(longURL, linkTooltipMaxRunes)
	if utf8.RuneCountInString(trunc) > linkTooltipMaxRunes || !strings.Contains(trunc, "…") {
		t.Fatalf("middleTruncate(%q) = %q (runes=%d), want <=48 with ellipsis", longURL, trunc, utf8.RuneCountInString(trunc))
	}
	if got := shortenLinkTarget("https://www.example.com/docs/", 28); got != "example.com/docs" {
		t.Fatalf("shortenLinkTarget = %q, want %q", got, "example.com/docs")
	}
	if got := shortenLinkTarget("./notes.md", 28); got != "./notes.md" {
		t.Fatalf("shortenLinkTarget(./notes.md) = %q, want ./notes.md", got)
	}

	// --- ActiveLinkAtCaret() & Caret-Inside Trailing Target Pill ---
	el.pointerIn = false
	el.setHoverLink(nil, tt.Now())

	// Place caret strictly inside "Go Docs" (offset of "Open See Sec or Go Docs" -> "Open " (5) + "See Sec" (7) + " or " (4) = 16).
	slot := doc.SlotRef{Node: paraID, Slot: 0}
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 18)), Clicks: 1},
		At:     tt.Now(),
	})
	tt.Frame()

	active, ok := el.ActiveLinkAtCaret()
	if !ok {
		t.Fatal("ActiveLinkAtCaret returned false inside MarkLink")
	}
	if active.IsWikilink || active.URL != "https://go.dev/doc/effective_go" ||
		active.Title != "Effective Go" || active.Ref != "go-eff" || active.Style != profile.LinkStyleFull ||
		active.Alias != "Go Docs" || active.Unit != paraID ||
		active.Range.Slot != slot || active.Range.From != 16 || active.Range.To != 23 ||
		active.Anchor.W <= 0 || active.Anchor.H <= 0 {
		t.Fatalf("unexpected ActiveLinkAtCaret result: %+v", active)
	}

	// Mid-line link ("Go Docs" followed by " or Missing" on the same line) MUST hide the
	// inline trailing pill so it never paints over adjacent or next-line prose.
	if _, _, _, ok := el.caretLinkPillGeometry(); ok {
		t.Fatal("caretLinkPillGeometry must be hidden for mid-line link with trailing text on the same line")
	}

	// Trailing link at the end of the line ("Missing" -> "./missing-guide.md") has
	// collision-free room to its right -> shows pill and clicking invokes OnEditLink(click)!
	// Offset of "Missing": "Open " (5) + "See Sec" (7) + " or " (4) + "Go Docs" (7) + " or " (4) = 27.
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 29)), Clicks: 1},
		At:     tt.Now(),
	})
	tt.Frame()
	trailingActive, ok := el.ActiveLinkAtCaret()
	if !ok || trailingActive.URL != "./missing-guide.md" {
		t.Fatalf("expected ActiveLinkAtCaret on trailing link, got ok=%v active=%+v", ok, trailingActive)
	}
	_, pillRect, pillLabel, ok := el.caretLinkPillGeometry()
	if !ok {
		t.Fatal("expected caret-inside trailing target pill geometry for trailing link with free room")
	}
	if pillLabel != "./missing-guide.md" {
		t.Fatalf("pillLabel = %q, want %q", pillLabel, "./missing-guide.md")
	}
	cx, cy := pillRect.X+pillRect.W/2, pillRect.Y+pillRect.H/2
	if cur, ok := el.cursorAt(cx, cy); !ok || cur != ui.CursorPointer {
		t.Fatalf("trailing pill hover cursor = (%v, %v), want CursorPointer", cur, ok)
	}
	if !el.pressWithMods(cx, cy, 1, 0, tt.Now()) {
		t.Fatal("expected press on trailing pill to start control drag")
	}
	el.letGo(false, tt.Now())
	if len(edited) != 1 || edited[0].URL != "./missing-guide.md" || edited[0].Range != trailingActive.Range {
		t.Fatalf("expected OnEditLink invoked with active trailing link, got %+v", edited)
	}

	// Move caret outside all links -> ActiveLinkAtCaret returns false and no trailing pill.
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 1)), Clicks: 1},
		At:     tt.Now(),
	})
	if _, ok := el.ActiveLinkAtCaret(); ok {
		t.Fatal("ActiveLinkAtCaret should return false outside any link")
	}
	if _, _, _, ok := el.caretLinkPillGeometry(); ok {
		t.Fatal("caretLinkPillGeometry should return false outside any link")
	}
}

func TestRound5CmdShiftAndCmdAltClickOnMarkdownAndWikilinks(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	wlMark := empty.With(profile.WikilinkMark("Target", "Wiki"))
	mdMark := empty.With(profile.LinkMark("https://example.com/docs", ""))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Start ", empty),
		doc.TextItem("Wiki", wlMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("Docs", mdMark),
	))
	el := buildRound5Page(t, intern, true, para)
	var followed []LinkClick
	el.OnFollowLink = func(c LinkClick) { followed = append(followed, c) }

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	pu := el.Editor.layout.units[0]
	s := pu.surfaces[0]
	centerOf := func(text string) ui.Point {
		for _, sg := range s.segs {
			if sg.text == text {
				r := s.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})[0]
				return ui.Point{X: pu.x + s.x + r.X + r.W/2, Y: pu.y + s.y + r.Y + r.H/2}
			}
		}
		t.Fatalf("segment %q not found", text)
		return ui.Point{}
	}
	wlPt := centerOf("Wiki")
	mdPt := centerOf("Docs")
	clickAt := func(pt ui.Point, mods ui.Modifiers, at time.Time) {
		el.pressWithMods(pt.X, pt.Y, 1, mods, at)
		el.letGo(false, at)
	}

	// MarkLink: Cmd|Shift follows with Mods == Cmd|Shift; Cmd|Alt follows with Mods == Cmd|Alt.
	clickAt(mdPt, ui.Cmd|ui.Shift, time.Unix(1, 0))
	if len(followed) != 1 || followed[0].IsWikilink || followed[0].URL != "https://example.com/docs" || followed[0].Mods != (ui.Cmd|ui.Shift) {
		t.Fatalf("Cmd+Shift click on MarkLink = %+v", followed)
	}
	clickAt(mdPt, ui.Cmd|ui.Alt, time.Unix(2, 0))
	if len(followed) != 2 || followed[1].Mods != (ui.Cmd|ui.Alt) {
		t.Fatalf("Cmd+Alt click on MarkLink = %+v", followed)
	}

	// MarkLink: Shift-only extends selection and must NOT follow!
	slot := doc.SlotRef{Node: pu.pres.Unit, Slot: 0}
	el.Editor.Glance(vocab.Input{Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 0)), Clicks: 1}, At: time.Unix(3, 0)})
	clickAt(mdPt, ui.Shift, time.Unix(4, 0))
	if len(followed) != 2 {
		t.Fatalf("Shift-only click on MarkLink must NOT follow, got %d follows", len(followed))
	}
	if el.Editor.Selection().IsCollapsed() {
		t.Fatal("Shift-only click on MarkLink should extend selection")
	}

	// MarkWikilink: plain, Cmd, Cmd|Shift, Cmd|Alt follow; Shift-only extends selection; Alt-only places caret!
	clickAt(wlPt, 0, time.Unix(5, 0))
	clickAt(wlPt, ui.Cmd|ui.Shift, time.Unix(6, 0))
	clickAt(wlPt, ui.Cmd|ui.Alt, time.Unix(7, 0))
	if len(followed) != 5 || !followed[2].IsWikilink || followed[3].Mods != (ui.Cmd|ui.Shift) || followed[4].Mods != (ui.Cmd|ui.Alt) {
		t.Fatalf("MarkWikilink follow clicks = %+v", followed[2:])
	}
	el.Editor.Glance(vocab.Input{Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 0)), Clicks: 1}, At: time.Unix(8, 0)})
	clickAt(wlPt, ui.Shift, time.Unix(9, 0))
	if len(followed) != 5 || el.Editor.Selection().IsCollapsed() {
		t.Fatalf("Shift-only click on wikilink should extend selection without following; followed=%d sel=%+v", len(followed), el.Editor.Selection())
	}
	clickAt(wlPt, ui.Alt, time.Unix(10, 0))
	if len(followed) != 5 {
		t.Fatalf("Alt-only click on wikilink must NOT follow, got %d follows", len(followed))
	}
	if head := el.Editor.Selection().Head.Pos.Offset; !el.Editor.Selection().IsCollapsed() || head < 6 || head > 10 {
		t.Fatalf("Alt-only click on wikilink should place caret inside Wiki (6..10), got sel=%+v", el.Editor.Selection())
	}
}

func TestRound5WindowSpaceLinkAnchorAndCollisionFreeCaretPill(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	linkMark := empty.With(profile.LinkMark("https://example.com/very/long/path/target", ""))

	// Multi-line paragraph where the link sits near the right margin of line 1,
	// with line 2 of prose directly underneath!
	p1 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Here is enough leading prose to push this link toward the right edge ", empty),
		doc.TextItem("NearEdge", linkMark),
		doc.TextItem(" and continue onto the next line of prose below.", empty),
	))
	p2 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Short ", empty),
		doc.TextItem("TailLink", linkMark),
	))

	el := buildRound5Page(t, intern, true, p1, p2)
	var edited int
	el.OnEditLink = func(LinkClick) { edited++ }

	// Mount Element inside a right-bottom split pane offset at (420, 64).
	const paneX, paneY = float32(420), float32(64)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Key("split-right-bottom").Absolute().Left(paneX).Top(paneY).Size(460, 500).Children(func() {
			el.View(c)
		})
	}, 960, 640)
	tt.Frame()
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	p1ID := rootSlot.Child(0).ID()
	p2ID := rootSlot.Child(1).ID()

	// 1. ToWindowRect and ActiveLinkAtCaret().Anchor / linkAt().Anchor MUST include (paneX, paneY)!
	localRect := ui.Rect{X: 10, Y: 20, W: 50, H: 16}
	winRect := el.ToWindowRect(localRect)
	if math.Abs(float64(winRect.X-(paneX+10))) > 0.5 || math.Abs(float64(winRect.Y-(paneY+20))) > 0.5 {
		t.Fatalf("ToWindowRect(%+v) = %+v, want X=%v Y=%v", localRect, winRect, paneX+10, paneY+20)
	}
	slot2 := doc.SlotRef{Node: p2ID, Slot: 0}
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot2, 8)), Clicks: 1},
		At:     tt.Now(),
	})
	tt.Frame()
	active, ok := el.ActiveLinkAtCaret()
	if !ok {
		t.Fatal("expected ActiveLinkAtCaret inside TailLink")
	}
	if active.Anchor.X < paneX || active.Anchor.Y < paneY {
		t.Fatalf("ActiveLinkAtCaret().Anchor = %+v, expected window-space X>=%v Y>=%v", active.Anchor, paneX, paneY)
	}

	// Trailing link with room to its right shows collision-free pill strictly to the right on the same line.
	_, pillRect, _, ok := el.caretLinkPillGeometry()
	if !ok {
		t.Fatal("expected trailing pill for Short TailLink with open right margin")
	}
	u2 := el.Editor.layout.unitOf(p2ID)
	s2 := u2.surfaces[0]
	var tailBox ui.Rect
	for _, sg := range s2.segs {
		if sg.text == "TailLink" {
			tailBox = s2.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})[0]
			tailBox.X += u2.x + s2.x
			tailBox.Y += u2.y + s2.y
			break
		}
	}
	if pillRect.X < tailBox.X+tailBox.W {
		t.Fatalf("trailing pill X=%v must be strictly right of link right edge %v", pillRect.X, tailBox.X+tailBox.W)
	}
	if pillRect.Y > tailBox.Y+tailBox.H {
		t.Fatalf("trailing pill Y=%v must stay on link line, not below %v", pillRect.Y, tailBox.Y+tailBox.H)
	}

	// 2. Near-edge / mid-line link MUST hide inline pill so clicking the next line of prose NEVER hits OnEditLink!
	slot1 := doc.SlotRef{Node: p1ID, Slot: 0}
	nearOff := strings.Index("Here is enough leading prose to push this link toward the right edge NearEdge", "NearEdge") + 2
	el.Editor.Glance(vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot1, nearOff)), Clicks: 1},
		At:     tt.Now(),
	})
	tt.Frame()
	if _, _, _, ok := el.caretLinkPillGeometry(); ok {
		t.Fatal("near-edge link with no collision-free right room must hide caret link pill")
	}
	u1 := el.Editor.layout.unitOf(p1ID)
	s1 := u1.surfaces[0]
	lines := s1.layout.Lines()
	if len(lines) < 2 {
		t.Fatalf("expected multi-line p1, got %d lines", len(lines))
	}
	// Click directly on line 2 of prose below NearEdge -> places caret in prose, NEVER triggers OnEditLink!
	line2Pt := ui.Point{
		X: u1.x + s1.x + lines[1].Rect.X + min(float32(20), lines[1].Rect.W/2),
		Y: u1.y + s1.y + lines[1].Rect.Y + lines[1].Rect.H/2,
	}
	el.pressWithMods(line2Pt.X, line2Pt.Y, 1, 0, tt.Now())
	el.letGo(false, tt.Now())
	if edited != 0 {
		t.Fatalf("clicking line 2 of prose triggered OnEditLink %d times, want 0", edited)
	}
}

func TestRound5OptionPressDoesNotRevertAutocorrection(t *testing.T) {
	spelling.Use(autocorrects{"tdie": "tide"})
	t.Cleanup(func() { spelling.Use(nil) })
	prog, err := manifest.Compile(policy.Values{spelling.ID + ".correct": true}, true)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := profile.EmptyPage(1, 7, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	el := NewElement(NewEditor(engine.New(snap, prog, engine.Options{}), 1))
	tt := ui.NewTester(el.View, 900, 600)
	tt.Frame()

	now := tt.Now()
	for _, r := range "Low tdie " {
		el.Editor.Do(vocab.Type{Text: string(r)}, now)
	}
	el.relayout()
	tt.Frame()

	ref, _ := vocab.FirstTextSlot(el.Editor.Engine.Snapshot().Root())
	at, size, ok := el.lookUpPlace(profile.LookUpAsk{Slot: ref, From: 4, To: 8})
	if !ok {
		t.Fatal("missing autocorrected word box")
	}
	px, py := el.toPage(at.X+size/2, at.Y-size/3)
	el.hoverMods = ui.Alt
	if cur, has := el.cursorAt(px, py); has && cur == ui.CursorPointer {
		t.Fatal("Alt hover over autocorrected word must NOT show revert CursorPointer")
	}
	if el.pressWithMods(px, py, 1, ui.Alt, tt.Now()) {
		t.Fatal("Option-press over autocorrected word must return false (suppressed for Desk drag)")
	}
	n, _ := el.Editor.Engine.Snapshot().Node(ref.Node)
	if got := n.Slot(ref.Slot).Content().Flat(); got != "Low tide " {
		t.Fatalf("Option-press reverted autocorrection to %q, want %q", got, "Low tide ")
	}
}

func TestRound5FileURLLocalLinkAndHeadingRevisionCacheInvalidation(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	fileMark := empty.With(profile.LinkMark("file:///tmp/missing-report.pdf", ""))
	headingMark := empty.With(profile.LinkMark("#target-heading", ""))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("File ", empty),
		doc.TextItem("Report", fileMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("Jump", headingMark),
	))
	heading := doc.NewNode(profile.Heading, profile.Schema().Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(2)})),
		doc.InlineSlot(doc.TextItem("Target Heading", empty)))

	el := buildRound5Page(t, intern, true, para, heading)
	if !isLocalLinkTarget("file:///tmp/missing-report.pdf") || !isLocalLinkTarget("FILE:///Users/test/a.md") {
		t.Fatal("file:// URLs must be treated as local link targets")
	}

	localCalls := 0
	el.ResolveLocalLink = func(target string) (bool, string) {
		localCalls++
		if strings.HasPrefix(strings.ToLower(target), "file://") {
			return false, ""
		}
		if strings.HasPrefix(target, "#") {
			want := normalizeHeadingKey(strings.TrimPrefix(target, "#"))
			snap := el.Editor.Engine.Snapshot()
			for _, u := range el.Editor.Engine.Units(el.Editor.View) {
				if n, ok := snap.Node(u.ID); ok && n.Kind() == profile.Heading && normalizeHeadingKey(n.Text()) == want {
					return true, target
				}
			}
			return false, ""
		}
		return true, target
	}

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	paraID := rootSlot.Child(0).ID()
	headingID := rootSlot.Child(1).ID()
	s := el.Editor.layout.unitOf(paraID).surfaces[0]

	segUnresolved := func(text string) bool {
		el.ensureSurfaceColors(s)
		for i, sg := range s.segs {
			if sg.text == text {
				return s.cachedUnresolved[i]
			}
		}
		t.Fatalf("segment %q not found", text)
		return false
	}

	// Missing file:// link enters ResolveLocalLink -> unresolved (muted + dotted underline)!
	if !segUnresolved("Report") {
		t.Fatal("missing file:// link must be marked unresolved via ResolveLocalLink")
	}
	// Existing #target-heading resolves cleanly!
	if segUnresolved("Jump") {
		t.Fatal("existing #target-heading link should initially be resolved")
	}

	// Repeated frames without document edits MUST hit cache (zero extra ResolveLocalLink calls).
	callsAfterFrame1 := localCalls
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if localCalls != callsAfterFrame1 {
		t.Fatalf("expected cache hit without doc edit; calls grew %d -> %d", callsAfterFrame1, localCalls)
	}

	// Edit heading in the same note WITHOUT touching para or bumping LinkResolveGen ->
	// snap.Root() pointer changes and immediately invalidates #heading surface cache!
	hSlot := doc.SlotRef{Node: headingID, Slot: 0}
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(hSlot, 0)), Clicks: 1}, tt.Now())
	el.Editor.Do(vocab.Type{Text: "Renamed "}, tt.Now())
	tt.Frame()

	if !segUnresolved("Jump") {
		t.Fatal("renaming same-note heading must immediately invalidate untouched #heading link to unresolved")
	}
	dotted := 0
	for _, sd := range el.decos {
		if sd.look.line == present.LineDotted {
			dotted++
		}
	}
	if dotted < 2 {
		t.Fatalf("expected >=2 LineDotted decos (missing file:// + broken #heading), got %d", dotted)
	}
}

func TestRound5FiveThousandLineCodeBlockViewportBoundedLineNumbers(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()

	var b strings.Builder
	const totalLines = 5000
	for i := 1; i <= totalLines; i++ {
		if i > 1 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "line_%04d := %d", i, i)
	}
	code := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem(b.String(), empty)))

	el := buildRound5Page(t, intern, true, code)
	el.CodeLineNumbers = true
	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	u := el.Editor.layout.units[0]
	s := u.surfaces[0]
	if len(s.lineNums) == 0 {
		t.Fatal("expected visible line numbers to be shaped and cached")
	}
	if len(s.lineNums) > maxCachedLineNums {
		t.Fatalf("initial cached line numbers = %d, exceeds cap %d", len(s.lineNums), maxCachedLineNums)
	}
	if len(s.lineNums) >= 200 {
		t.Fatalf("initial viewport shaped too many line numbers (%d for 600px viewport)", len(s.lineNums))
	}

	// Scroll across the entire 5,000-line code block in 15 jumps -> cache must stay strictly <= maxCachedLineNums!
	maxScroll := max(float32(0), el.Editor.layout.height-600)
	for step := 1; step <= 15; step++ {
		el.RestoreScroll(maxScroll * float32(step) / 15)
		tt.Frame()
		if len(s.lineNums) > maxCachedLineNums {
			t.Fatalf("step %d: cached lineNums = %d, exceeds cap %d", step, len(s.lineNums), maxCachedLineNums)
		}
		if len(s.lineNums) == 0 {
			t.Fatalf("step %d: expected visible line numbers to be cached", step)
		}
	}
}

func TestRound5ReadOnlyReaderSuppressesCaretAndSyntaxGhosts(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()
	hlMark := empty.With(doc.Mark{Kind: profile.MarkHighlight})
	wlMark := empty.With(profile.WikilinkMark("Linked", "Linked"))
	strongMark := empty.With(doc.Mark{Kind: profile.Strong})

	h1 := doc.NewNode(profile.Heading, sc.Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(1)})),
		doc.InlineSlot(doc.TextItem("Reader Title", empty)))
	h2 := doc.NewNode(profile.Heading, sc.Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(2)})),
		doc.InlineSlot(doc.TextItem("Section Two", empty)))
	code := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem("fmt.Println(42)", empty)))
	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Keep ", empty),
		doc.TextItem("lit", hlMark),
		doc.TextItem(" ", empty),
		doc.TextItem("Linked", wlMark),
		doc.TextItem(" ", empty),
		doc.TextItem("bold", strongMark),
	))
	listItem := doc.NewNode(profile.Item, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Bullet entry", empty)), doc.BlockSlot())
	list := doc.NewNode(profile.List, sc.Canonical(profile.List, doc.MakeAttrs(doc.Field{Num: profile.FieldListStyle, Value: doc.Int(int64(profile.Bullet))})),
		doc.BlockSlot(listItem))

	// Use showNotation=true to prove ReadOnlyReader suppresses raw syntax ghosts even when editor notation is enabled!
	el := buildRound5Page(t, intern, true, h1, h2, code, para, list)
	el.ReadOnlyReader = true
	el.Focus()

	tt := ui.NewTester(el.View, 760, 600)
	tt.Frame()

	// Caret must NOT be shown/stepped in ReadOnlyReader mode.
	if el.caret.Shown() {
		t.Fatal("ReadOnlyReader must not show vertical editing caret")
	}

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	h1ID := rootSlot.Child(0).ID()
	h2ID := rootSlot.Child(1).ID()
	codeID := rootSlot.Child(2).ID()
	paraID := rootSlot.Child(3).ID()

	// Move caret inside highlight & wikilink -> ghosts MUST stay suppressed!
	pSlot := doc.SlotRef{Node: paraID, Slot: 0}
	el.Editor.Glance(vocab.Input{Intent: vocab.Place{Stop: doc.CaretAt(doc.At(pSlot, 6)), Clicks: 1}, At: tt.Now()})
	tt.Frame()
	if el.caret.Shown() {
		t.Fatal("ReadOnlyReader must keep caret hidden after selection change")
	}

	assertNoVisibleGhost := func(name string, id doc.ID) {
		t.Helper()
		u := el.Editor.layout.unitOf(id)
		if u == nil || len(u.surfaces) == 0 {
			t.Fatalf("%s: missing layout", name)
		}
		s := u.surfaces[0]
		for _, sg := range s.segs {
			if sg.kind == segGhost && (sg.text != "" || sg.u1 > sg.u0 || sg.segFace != nil) {
				t.Fatalf("%s: unexpected visible syntax ghost %q (u=%d..%d)", name, sg.text, sg.u0, sg.u1)
			}
		}
		if len(s.hints) != 0 {
			t.Fatalf("%s: unexpected hints %d in ReadOnlyReader", name, len(s.hints))
		}
	}
	assertNoVisibleGhost("H1", h1ID)
	assertNoVisibleGhost("H2", h2ID)
	assertNoVisibleGhost("Code", codeID)
	assertNoVisibleGhost("Para", paraID)

	// Fenced code block must have ONLY the 1 real code line (no opening/closing ``` fence lines!).
	uCode := el.Editor.layout.unitOf(codeID)
	if got := len(uCode.surfaces[0].layout.Lines()); got != 1 {
		t.Fatalf("ReadOnlyReader code block line count = %d, want 1 (no raw ``` fences)", got)
	}

	// Bullet list item MUST keep clean typographic bullet ("• ").
	foundBullet := false
	for _, u := range el.Editor.layout.units {
		if u.pres.Context.Marker == nil || len(u.surfaces) == 0 {
			continue
		}
		for _, sg := range u.surfaces[0].segs {
			if sg.kind == segGhost && sg.text == "• " && hasGroup(sg.groups, profile.GroupListMarker) {
				foundBullet = true
			}
		}
	}
	if !foundBullet {
		t.Fatal("ReadOnlyReader should preserve clean typographic bullet marker on list items")
	}
}
