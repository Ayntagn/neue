package page

import (
	"sort"
	"strconv"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

const (
	// Code-block mist & focus timing (Opus 5.5 spec).
	codeMistHoverDwell = 90 * time.Millisecond
	codeMistClearDur   = 200 * time.Millisecond
	codeMistLeaveDelay = 420 * time.Millisecond
	codeMistReturnDur  = 280 * time.Millisecond
	codeCommentFadeDur = 200 * time.Millisecond

	// Curated code block left accent bar geometry.
	codeBarWidth  = 2
	codeBarRadius = 1

	// Quiet top-right language pill geometry.
	codePillInset    = 8
	codePillHeight   = 18
	codePillPadX     = 6
	codePillFontSize = 11
	codePillRestA    = float32(0.60)
)

// codeMistState holds per-code-block mist/focus animation state.
type codeMistState struct {
	initialized bool

	// mist is 1.0 (misted at rest) .. 0.0 (crystal clear).
	mist       float32
	mistFrom   float32
	mistTarget float32
	mistStart  time.Time
	mistDur    time.Duration

	// commentAlpha is 0.0 (hidden at rest) .. 1.0 (muted on caret entry).
	commentAlpha  float32
	commentFrom   float32
	commentTarget float32
	commentStart  time.Time
	commentDur    time.Duration

	// Hover dwell & leave delay tracking so scrolling past never flickers.
	hovering   bool
	hoverSince time.Time
	leftAt     time.Time
	wasCleared bool

	// pillAlpha smoothly highlights the language pill from 60% at rest to 100% on hover.
	pillAlpha float32
}

func (el *Element) codeMistOf(id doc.ID, create bool) *codeMistState {
	if !create {
		return recalled[codeMistState](el, id, "code-mist")
	}
	return memo(el, id, "code-mist", func() *codeMistState {
		return &codeMistState{
			mist:       1,
			mistFrom:   1,
			mistTarget: 1,
			pillAlpha:  codePillRestA,
		}
	})
}

// codeBlockAt returns the unit ID of the code block whose panel holds page
// point (x, y), or 0 when none does or the pointer is outside the page.
func (el *Element) codeBlockAt(x, y float32) doc.ID {
	pl := el.Editor.layout
	if pl == nil || !el.pointerIn {
		return 0
	}
	start, end := pl.visibleRange(y-4, y+4)
	for i := end - 1; i >= start; i-- {
		u := pl.units[i]
		if u.kind != nil || len(u.surfaces) == 0 || !u.surfaces[0].panel {
			continue
		}
		if u.pres.Group != profile.GroupCode && (u.pres.Node == nil || u.pres.Node.Kind() != profile.Code) {
			continue
		}
		area := el.panelArea(u.surfaces[0], u.x, u.y)
		if contains(area, x, y) {
			return u.pres.Unit
		}
	}
	return 0
}

// caretInCodeUnit reports whether the active caret or selection touches code unit u.
func (el *Element) caretInCodeUnit(u *unitLayout) bool {
	if u == nil {
		return false
	}
	sel := el.shownSelection()
	id := u.pres.Unit
	if sel.Kind == doc.SelectNode {
		return sel.Node == id
	}
	return sel.Head.Pos.Node == id || sel.Anchor.Pos.Node == id
}

// hasForcedRevealInCode reports whether a find match or non-collapsed selection
// covers any misted (GroupCodeUnfocused) segment in u, forcing mist to clear.
func (el *Element) hasForcedRevealInCode(pl *pageLayout, u *unitLayout, paints []present.Paint) bool {
	if pl == nil || u == nil || len(u.surfaces) == 0 {
		return false
	}
	for _, s := range u.surfaces {
		if !s.codeHasUnfocused {
			continue
		}
		for _, sg := range s.segs {
			if hasGroup(sg.groups, vocab.GroupFindMatch) && hasGroup(sg.groups, profile.GroupCodeUnfocused) {
				return true
			}
		}
	}
	s := u.surfaces[0]
	if !s.codeHasUnfocused {
		return false
	}
	id := u.pres.Unit
	for _, pt := range paints {
		if pt.Group != vocab.GroupFindMatch && pt.Group != vocab.GroupFindFlash && pt.Group != vocab.GroupSelection {
			continue
		}
		for _, cov := range pt.Covers {
			if cov.Unit != id {
				continue
			}
			if cov.Whole {
				return true
			}
			ranges := pl.coverRanges(u, cov)
			rg, ok := ranges[s]
			if !ok || rg.Start == rg.End {
				continue
			}
			for _, sg := range s.segs {
				if sg.u1 <= rg.Start || sg.u0 >= rg.End {
					continue
				}
				if hasGroup(sg.groups, profile.GroupCodeUnfocused) {
					return true
				}
			}
		}
	}
	return false
}

func easeOutCubic(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	inv := 1 - t
	return 1 - inv*inv*inv
}

// syncCodeMistHover records hover leave on any code block (including blocks
// currently culled offscreen) that is no longer the active hovered unit.
func (el *Element) syncCodeMistHover(now time.Time) {
	activeHover := doc.ID(0)
	if el.pointerIn {
		activeHover = el.codeHover
	}
	for k, v := range el.memos {
		if k.name != "code-mist" {
			continue
		}
		st, ok := v.(*codeMistState)
		if !ok || !st.hovering || k.unit == activeHover {
			continue
		}
		st.hovering = false
		st.hoverSince = time.Time{}
		st.leftAt = now
	}
}

// stepCodeMist advances mist, inline-comment reveal, and language-pill opacity
// for code unit u at paint time now, scheduling Painter frames/timers as needed.
func (el *Element) stepCodeMist(p *ui.Painter, pl *pageLayout, u *unitLayout, paints []present.Paint, now time.Time, animate bool) (mist, commentAlpha, pillAlpha float32) {
	if u == nil || (!u.codeCurated && u.codeLang == "") {
		return 0, 0, codePillRestA
	}
	hovered := el.pointerIn && el.codeHover == u.pres.Unit
	if !u.codeCurated {
		if hovered {
			return 0, 0, 1
		}
		return 0, 0, codePillRestA
	}

	st := el.codeMistOf(u.pres.Unit, true)
	caretIn := el.caretInCodeUnit(u)
	forced := el.hasForcedRevealInCode(pl, u, paints)

	// Track hover enter / leave timestamps.
	if caretIn || forced {
		st.leftAt = time.Time{}
	}
	if hovered {
		if !st.hovering {
			if !caretIn && !forced && !st.leftAt.IsZero() && st.wasCleared && now.Sub(st.leftAt) >= codeMistLeaveDelay+codeMistReturnDur {
				st.mist, st.mistFrom, st.mistTarget = 1, 1, 1
				st.wasCleared = false
			}
			st.hovering = true
			st.hoverSince = now
		}
		st.leftAt = time.Time{}
	} else {
		if st.hovering {
			st.hovering = false
			st.hoverSince = time.Time{}
			st.leftAt = now
		} else if !caretIn && !forced && !st.leftAt.IsZero() && st.wasCleared && st.mistTarget == 0 && now.Sub(st.leftAt) >= codeMistLeaveDelay+codeMistReturnDur {
			st.mist, st.mistFrom, st.mistTarget = 1, 1, 1
			st.wasCleared = false
			st.leftAt = time.Time{}
		}
	}

	// Determine target mist state and transition duration.
	wantClear := caretIn || forced
	var wakeIn time.Duration
	if !wantClear {
		if st.hovering {
			elapsed := now.Sub(st.hoverSince)
			if elapsed >= codeMistHoverDwell {
				wantClear = true
			} else {
				wakeIn = codeMistHoverDwell - elapsed
			}
		} else if st.wasCleared && !st.leftAt.IsZero() {
			sinceLeave := now.Sub(st.leftAt)
			if sinceLeave < codeMistLeaveDelay {
				wantClear = true
				wakeIn = codeMistLeaveDelay - sinceLeave
			}
		}
	}

	targetMist := float32(1)
	mistDur := codeMistReturnDur
	if wantClear {
		targetMist = 0
		mistDur = codeMistClearDur
	}
	targetComment := float32(0)
	if caretIn {
		targetComment = 1
	}

	if !st.initialized {
		st.initialized = true
		st.mist, st.mistFrom, st.mistTarget = targetMist, targetMist, targetMist
		st.commentAlpha, st.commentFrom, st.commentTarget = targetComment, targetComment, targetComment
	} else {
		if st.mistTarget != targetMist {
			st.mistFrom = st.mist
			st.mistTarget = targetMist
			st.mistStart = now
			st.mistDur = mistDur
		}
		if st.commentTarget != targetComment {
			st.commentFrom = st.commentAlpha
			st.commentTarget = targetComment
			st.commentStart = now
			st.commentDur = codeCommentFadeDur
		}
	}

	animating := false
	if !animate || now.IsZero() {
		st.mist = st.mistTarget
		st.commentAlpha = st.commentTarget
	} else {
		if st.mist != st.mistTarget {
			if st.mistDur <= 0 {
				st.mist = st.mistTarget
			} else {
				prog := float32(now.Sub(st.mistStart)) / float32(st.mistDur)
				if prog >= 1 {
					st.mist = st.mistTarget
				} else {
					st.mist = st.mistFrom + (st.mistTarget-st.mistFrom)*easeOutCubic(prog)
					animating = true
				}
			}
		}
		if st.commentAlpha != st.commentTarget {
			if st.commentDur <= 0 {
				st.commentAlpha = st.commentTarget
			} else {
				prog := float32(now.Sub(st.commentStart)) / float32(st.commentDur)
				if prog >= 1 {
					st.commentAlpha = st.commentTarget
				} else {
					st.commentAlpha = st.commentFrom + (st.commentTarget-st.commentFrom)*easeOutCubic(prog)
					animating = true
				}
			}
		}
	}

	if st.mistTarget == 0 {
		st.wasCleared = true
	} else if st.mist >= 0.999 {
		st.wasCleared = false
		st.leftAt = time.Time{}
	}

	if hovered {
		st.pillAlpha = 1
	} else {
		st.pillAlpha = codePillRestA
	}

	if p != nil {
		if animating {
			p.AnimationFrame()
		} else if wakeIn > 0 {
			p.After(wakeIn)
		}
	}
	return st.mist, st.commentAlpha, st.pillAlpha
}

// codeFocusBarColor returns the warm Afterglow accent color for a curated code
// block's continuous 2 DIP left bar.
func codeFocusBarColor(t theme.Theme) ui.Color {
	if t.Dark {
		return t.Families[theme.Afterglow].Foreground
	}
	return t.Families[theme.Afterglow].Emphasis
}

// paintCodePanelExtras paints {1,3-5} highlight line bands, the continuous
// 2 DIP warm Afterglow left accent bar on curated code blocks, the hover ↗
// IDE button or active sync pill, and the quiet top-right language pill.
func (el *Element) paintCodePanelExtras(p *ui.Painter, u *unitLayout, s *surfaceLayout, ux, uy, pillAlpha float32, now time.Time, animate bool) {
	if u == nil || s == nil || !s.panel || s.inset <= 0 {
		return
	}
	panelRect := el.panelArea(s, ux, uy)
	t := el.Theme

	// Subtle 7% warm surface tint band across {1,3-5} highlighted lines (no mist).
	if u.codeHasHighlight && s.layout != nil {
		bandColor := t.Families[theme.Afterglow].Foreground.Alpha(0.07)
		p.Clip(panelRect, panelRadius, func() {
			lines := s.layout.Lines()
			lastLine := -1
			for _, sg := range s.segs {
				if !hasGroup(sg.groups, profile.GroupCodeHighlight) || sg.u0 >= sg.u1 {
					continue
				}
				l, idx, n := s.lineOf(sg.u0)
				if n == 0 || idx == lastLine || idx >= len(lines) {
					continue
				}
				lastLine = idx
				band := ui.Rect{
					X: panelRect.X,
					Y: uy + s.y + l.Rect.Y,
					W: panelRect.W,
					H: l.Rect.H,
				}
				p.Fill(band, bandColor, 0)
			}
		})
	}

	// Continuous 2 DIP full-height warm Afterglow left edge bar (radius 1),
	// always at 100% opacity even while mist dissolves.
	if u.codeCurated {
		bar := ui.Rect{
			X: panelRect.X,
			Y: panelRect.Y,
			W: codeBarWidth,
			H: panelRect.H,
		}
		p.Fill(bar, codeFocusBarColor(t), codeBarRadius)
	}

	// External IDE hover ↗ button, active sync status pill, and optional pulse.
	replacedPill := el.paintCodeIDEChrome(p, u, panelRect, now, animate)

	// Top-right quiet language pill (11 DIP muted monospace, 8 DIP inset,
	// 60% opacity at rest, 100% on hover, no fill), hidden while an active IDE
	// sync pill replaces it.
	if !replacedPill && u.codeLang != "" {
		if u.langPill == nil {
			sp := ui.Span{Text: u.codeLang, Font: theme.MonoFontFamily, Size: codePillFontSize}
			u.langPill = ui.ShapeRichTextWith([]ui.Span{sp}, ui.Font{Family: theme.MonoFontFamily, Size: codePillFontSize}, ui.TextShape{})
		}
		tw, th := u.langPill.Size()
		if tw+codePillPadX*2+codePillInset*2 < panelRect.W {
			px := panelRect.X + panelRect.W - codePillInset - codePillPadX - tw
			py := panelRect.Y + codePillInset + (codePillHeight-th)/2
			paintText(p, u.langPill, px, py, t.Text.Muted.Alpha(pillAlpha), el.textMoving)
		}
	}
}

// paintMistedCodeSurface renders a curated code surface with sharp focused lines,
// hidden-at-rest [!code focus] comments, and genuinely soft optically misted
// unfocused lines (or clean opacity dim with zero blur under Reduce Motion).
func (el *Element) paintMistedCodeSurface(p *ui.Painter, s *surfaceLayout, sx, sy float32, baseColors []ui.Color, mist, commentAlpha float32) {
	t := el.Theme
	defaultInk := t.Prose.Text

	colorOf := func(i int) ui.Color {
		if i < len(baseColors) && baseColors[i] != (ui.Color{}) {
			return baseColors[i]
		}
		return defaultInk
	}

	// Reduce Motion: crisp opacity dim with zero blur.
	if !el.animate || mist <= 0.01 {
		el.spanColors = el.spanColors[:0]
		dimTarget := float32(0.45)
		if t.Dark {
			dimTarget = 0.40
		}
		dim := 1 + (dimTarget-1)*mist
		for i, sg := range s.segs {
			switch {
			case sg.kind == segGhost:
				el.spanColors = append(el.spanColors, invisible)
			case hasGroup(sg.groups, profile.GroupCodeFocusComment):
				if commentAlpha <= 0.004 {
					el.spanColors = append(el.spanColors, invisible)
				} else {
					el.spanColors = append(el.spanColors, t.Text.Muted.Alpha(commentAlpha))
				}
			case mist > 0.01 && hasGroup(sg.groups, profile.GroupCodeUnfocused):
				c := colorOf(i)
				el.spanColors = append(el.spanColors, c.Alpha(float32(c.A)/255*dim))
			default:
				el.spanColors = append(el.spanColors, colorOf(i))
			}
		}
		paintTextColors(p, s.layout, sx, sy, defaultInk, el.spanColors, el.textMoving)
		return
	}

	// Normal Motion: soft multi-pass Gaussian optical mist/blur on ONLY
	// unfocused segments, leaving focused segments 100% razor-sharp.
	dimTarget := float32(0.48)
	sigmaScale := float32(1.25)
	if t.Dark {
		dimTarget = 0.44
		sigmaScale = 1.45
	}
	dim := 1 + (dimTarget-1)*mist
	sigma := mist * sigmaScale

	// Inner 4 cardinal halo taps (±1.05*sigma) + outer 4 diagonal skirt taps (±1.35*sigma).
	innerA := dim * 0.16 * mist
	outerA := dim * 0.09 * mist
	el.spanColors = el.spanColors[:0]
	for i, sg := range s.segs {
		if sg.kind != segGhost && hasGroup(sg.groups, profile.GroupCodeUnfocused) && !hasGroup(sg.groups, profile.GroupCodeFocusComment) {
			c := colorOf(i)
			el.spanColors = append(el.spanColors, c.Alpha(float32(c.A)/255*innerA))
		} else {
			el.spanColors = append(el.spanColors, invisible)
		}
	}
	d1 := 1.05 * sigma
	paintTextColors(p, s.layout, sx-d1, sy, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx+d1, sy, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx, sy-d1, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx, sy+d1, invisible, el.spanColors, el.textMoving)

	el.spanColors = el.spanColors[:0]
	for i, sg := range s.segs {
		if sg.kind != segGhost && hasGroup(sg.groups, profile.GroupCodeUnfocused) && !hasGroup(sg.groups, profile.GroupCodeFocusComment) {
			c := colorOf(i)
			el.spanColors = append(el.spanColors, c.Alpha(float32(c.A)/255*outerA))
		} else {
			el.spanColors = append(el.spanColors, invisible)
		}
	}
	d2 := 1.35 * sigma
	paintTextColors(p, s.layout, sx-d2, sy-d2, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx+d2, sy-d2, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx-d2, sy+d2, invisible, el.spanColors, el.textMoving)
	paintTextColors(p, s.layout, sx+d2, sy+d2, invisible, el.spanColors, el.textMoving)

	// Final crisp pass: focused lines 100% sharp, unfocused lines misted core,
	// [!code focus] comments hidden at rest / muted on caret entry.
	coreWeight := dim * (1 - 0.80*mist)
	el.spanColors = el.spanColors[:0]
	for i, sg := range s.segs {
		switch {
		case sg.kind == segGhost:
			el.spanColors = append(el.spanColors, invisible)
		case hasGroup(sg.groups, profile.GroupCodeFocusComment):
			if commentAlpha <= 0.004 {
				el.spanColors = append(el.spanColors, invisible)
			} else {
				el.spanColors = append(el.spanColors, t.Text.Muted.Alpha(commentAlpha))
			}
		case hasGroup(sg.groups, profile.GroupCodeUnfocused):
			c := colorOf(i)
			el.spanColors = append(el.spanColors, c.Alpha(float32(c.A)/255*coreWeight))
		default:
			el.spanColors = append(el.spanColors, colorOf(i))
		}
	}
	paintTextColors(p, s.layout, sx, sy, defaultInk, el.spanColors, el.textMoving)
}

const maxCachedLineNums = 256

// paintCodeLineNumbers paints the sticky opaque line-number gutter on top of
// scrolled code text (inside unitRoom, outside u.view clip) so horizontally
// scrolled code slides cleanly under the line numbers.
func (el *Element) paintCodeLineNumbers(p *ui.Painter, pl *pageLayout, u *unitLayout, s *surfaceLayout, ux, uy, top, bottom, codeMist float32) {
	if u == nil || s == nil || !s.panel || s.inset <= 0 || s.gutterW <= 0 || s.layout == nil {
		return
	}
	panelRect := el.panelArea(s, ux, uy)
	codeRailOffset := float32(0)
	if u.codeCurated {
		codeRailOffset = codeBarWidth
	}
	topIn := s.topInset
	if topIn <= 0 {
		topIn = s.inset
	}
	gutterLeft := panelRect.X + codeRailOffset
	gutterRight := panelRect.X + s.left - 4
	if gutterRight <= gutterLeft {
		return
	}
	gutterTop := panelRect.Y + topIn
	gutterBot := gutterTop + max(panelRect.H-topIn-s.inset, 0)
	if bottom > top {
		gutterTop = max(gutterTop, top)
		gutterBot = min(gutterBot, bottom)
	}
	if gutterBot <= gutterTop {
		return
	}
	gutterRect := ui.Rect{
		X: gutterLeft,
		Y: gutterTop,
		W: gutterRight - gutterLeft,
		H: gutterBot - gutterTop,
	}
	// Opaque panelFill masks horizontally scrolled code sliding under the gutter.
	p.Fill(gutterRect, el.Theme.Surface.Inset, 0)

	lines := s.layout.Lines()
	firstLine, lastLine := codeFenceLineBounds(s)
	if lastLine <= firstLine {
		return
	}

	// Binary search the monotonic line Y range to keep painting O(log N + visible_lines).
	baseY := uy + s.y
	visFirst, visLast := firstLine, lastLine
	if bottom > top {
		visFirst = firstLine + sort.Search(lastLine-firstLine, func(i int) bool {
			l := lines[firstLine+i]
			return baseY+l.Rect.Y+l.Rect.H >= top
		})
		visLast = visFirst + sort.Search(lastLine-visFirst, func(i int) bool {
			l := lines[visFirst+i]
			return baseY+l.Rect.Y > bottom
		})
	}
	visCount := visLast - visFirst
	if visCount <= 0 {
		return
	}

	// Keep {1,3-5} highlight line bands visually continuous across the gutter.
	if u.codeHasHighlight {
		bandColor := el.Theme.Families[theme.Afterglow].Foreground.Alpha(0.07)
		highlighted := make([]bool, visCount)
		for _, sg := range s.segs {
			if !hasGroup(sg.groups, profile.GroupCodeHighlight) || sg.u0 >= sg.u1 {
				continue
			}
			_, idx0, n := s.lineOf(sg.u0)
			if n == 0 {
				continue
			}
			_, idx1, _ := s.lineOf(sg.u1 - 1)
			lo := max(idx0, visFirst)
			hi := min(idx1, visLast-1)
			for idx := lo; idx <= hi; idx++ {
				highlighted[idx-visFirst] = true
			}
		}
		for idx := visFirst; idx < visLast; idx++ {
			if !highlighted[idx-visFirst] {
				continue
			}
			l := lines[idx]
			ly := baseY + l.Rect.Y
			if bottom > top && (ly+l.Rect.H < top || ly > bottom) {
				continue
			}
			p.Fill(ui.Rect{X: gutterRect.X, Y: ly, W: gutterRect.W, H: l.Rect.H}, bandColor, 0)
		}
	}

	// Detect active caret line inside this code block.
	activeLineIdx := -1
	if el.focused && !el.ReadOnlyReader && pl != nil {
		sel := el.shownSelection()
		if sel.Kind == doc.SelectText && sel.Head.Pos.Node == u.pres.Unit {
			if pc, ok := pl.lookup(sel.Head); ok && pc.surface == s {
				if _, idx, n := s.lineOf(pc.stop.u); n > 0 {
					activeLineIdx = idx
				}
			}
		}
	}

	// Derive rest/active gutter colors from Prose.Text / Text.Default so custom themes work automatically.
	baseInk := el.Theme.Prose.Text
	if baseInk == (ui.Color{}) {
		baseInk = el.Theme.Text.Default
	}
	restA, activeA := float32(0.30), float32(0.70)
	if el.Theme.Dark {
		restA, activeA = 0.26, 0.62
	}

	// Multiply each line number's alpha by its line's Code Mist alpha when active.
	mistDim := float32(1)
	var lineUnfocused []bool
	if u.codeCurated && codeMist > 0.01 {
		dimTarget := float32(0.48)
		if !el.animate {
			dimTarget = 0.45
			if el.Theme.Dark {
				dimTarget = 0.40
			}
		} else if el.Theme.Dark {
			dimTarget = 0.44
		}
		mistDim = 1 + (dimTarget-1)*codeMist
		lineUnfocused = make([]bool, visCount)
		for _, sg := range s.segs {
			if sg.kind == segGhost || !hasGroup(sg.groups, profile.GroupCodeUnfocused) || hasGroup(sg.groups, profile.GroupCodeFocus) || sg.u0 >= sg.u1 {
				continue
			}
			_, idx0, n := s.lineOf(sg.u0)
			if n == 0 {
				continue
			}
			_, idx1, _ := s.lineOf(sg.u1 - 1)
			lo := max(idx0, visFirst)
			hi := min(idx1, visLast-1)
			for idx := lo; idx <= hi; idx++ {
				lineUnfocused[idx-visFirst] = true
			}
		}
	}

	fontSize := s.fontSize
	if fontSize <= 0 {
		fontSize = el.Editor.metrics.Body * 0.9
	}
	numFontSize := fontSize * codeLineNumScale
	if s.lineNumFontSize != numFontSize {
		for _, nl := range s.lineNums {
			if nl != nil {
				nl.Release()
			}
		}
		clear(s.lineNums)
		s.lineNumFontSize = numFontSize
	}
	if s.lineNums == nil {
		s.lineNums = make(map[int]*ui.TextLayout, min(visCount, maxCachedLineNums))
	}
	visK0, visK1 := visFirst-firstLine, visLast-firstLine
	evictLineNums := func() {
		for k, nl := range s.lineNums {
			if k < visK0 || k >= visK1 {
				if nl != nil {
					nl.Release()
				}
				delete(s.lineNums, k)
			}
		}
		for k, nl := range s.lineNums {
			if len(s.lineNums) < maxCachedLineNums {
				break
			}
			if nl != nil {
				nl.Release()
			}
			delete(s.lineNums, k)
		}
	}

	numRightX := panelRect.X + s.left - 10
	numFont := ui.Font{Family: theme.MonoFontFamily, Size: numFontSize}
	for idx := visFirst; idx < visLast; idx++ {
		l := lines[idx]
		ly := baseY + l.Rect.Y
		if bottom > top && (ly+l.Rect.H < top || ly > bottom) {
			continue
		}
		k := idx - firstLine
		nl := s.lineNums[k]
		transient := false
		if nl == nil {
			numStr := strconv.Itoa(k + 1)
			nl = ui.ShapeRichTextWith([]ui.Span{{Text: numStr, Font: theme.MonoFontFamily, Size: numFontSize}}, numFont, ui.TextShape{})
			if len(s.lineNums) >= maxCachedLineNums {
				evictLineNums()
			}
			if len(s.lineNums) < maxCachedLineNums {
				s.lineNums[k] = nl
			} else {
				transient = true
			}
		}
		nw, _ := nl.Size()
		nb := float32(0)
		if nls := nl.Lines(); len(nls) > 0 {
			nb = nls[0].Baseline
		}
		alpha := restA
		if idx == activeLineIdx {
			alpha = activeA
		}
		if lineUnfocused != nil && lineUnfocused[idx-visFirst] {
			alpha *= mistDim
		}
		paintText(p, nl, numRightX-nw, baseY+l.Baseline-nb, baseInk.Alpha(alpha), el.textMoving)
		if transient {
			nl.Release()
		}
	}
}
