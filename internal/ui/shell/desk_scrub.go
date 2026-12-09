package shell

import (
	"fmt"
	"time"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// The scrubber stands in for the strip's scroll bar: an overview of the
// strip at the desk's foot, at its left, a cell for each column and the
// window's span over them. It shows while the strip moves, and while the
// pointer is on it, and goes a while after the strip rests. A drag on it
// moves the strip under the span as far as it moves, and comes to rest at
// a column as a drag on the strip does; a press goes to the column under
// it. The cells only show the columns: the scrubber takes the pointer
// whole, so a drag may begin anywhere on it.

const (
	// scrubWidth is the most the scrubber takes across, and scrubHeight
	// its cells' height, at the reference type size.
	scrubWidth  = 168
	scrubHeight = 16
	// scrubLinger is how long the scrubber stays once the strip rests.
	scrubLinger = 900 * time.Millisecond
)

// scrubState is what the scrubber keeps between frames: where the strip
// was, and how many times it has moved, the last
// of which its stay counts from.
type scrubState struct {
	x     float32
	moves int
	// drawn is whether the scrubber was drawn in the last frame.
	drawn bool
}

// deskFoot draws the strip's overview over the desk's foot, gutter in
// from its left and bottom, and, as it shows, a fade over the foot of the
// columns under it, so it reads over the pages running on there; both
// come and go together. It is drawn after the strip, as it reads the
// strip's columns as they were laid out.
//
// The Quick Switcher grows the scrubber from that same corner, uncovering
// its body above the overview. The Field uses the same motion without
// the Desk's overview track.
func (s *State) deskFoot(c *ui.Context, semantic theme.Theme, gutter float32, animate bool) {
	spans := s.desk.spans
	if !s.OnDesk() {
		spans = nil
	}
	sw := &s.desk.switcher
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	pad := 4 * k
	inner := theme.Space12.DIPs(scale)
	w, h := c.Size()
	width := min(switchWidth*k, max(0, w-2*gutter))
	footWidth := max(0, components.Within(width, inner))
	track := float32(0)
	var total, f float32
	if len(spans) > 0 {
		total = spans[len(spans)-1].End()
		track = min(scrubWidth*k, float32(len(spans))*scrubHeight*k*2, footWidth)
		f = track / max(total, 1)
	}
	view := max(0, s.desk.viewport.W-2*gutter)
	if s.desk.strip.X != s.desk.scrub.x {
		s.desk.scrub.x = s.desk.strip.X
		s.desk.scrub.moves++
	}
	if len(spans) < 2 && !sw.shown() {
		s.desk.scrub.drawn = false
		return
	}
	bar := ui.Column(c).Key("desk-scrubber").Absolute().Left(gutter).Bottom(gutter).
		Clip().
		Background(semantic.Surface.Elevated).Border(components.Rim, semantic.Border.Default).
		Role(ui.RoleGroup).Label(locales.DeskOverview())
	open := sw.open
	grown := float32(0)
	if open {
		grown = 1
	}
	if animate {
		if !s.desk.scrub.drawn {
			// Even with fewer than two sheets, it starts at the closed size.
			bar.Jump("grown", 0)
		}
		grown = components.Follow(bar, "grown", grown, switchMotion)
	} else {
		bar.Jump("grown", grown)
	}
	s.desk.scrub.drawn = true
	if !open && grown <= 0.001 {
		grown = 0
	}
	sw.grown = grown
	bar.Radius(lerp(6*k, theme.DefaultControls.Scaled(scale).DockRadius, grown))
	switching := sw.shown()
	if switching {
		bar.Label(locales.GoToSheet())
		guard := ui.Box(c).Key("switch-guard").Absolute().Left(0).Right(0).Top(0).Bottom(0).ZIndex(1).
			Background(semantic.Surface.Background.Alpha(guardDim * grown)).Label(locales.CloseSwitcher())
		guard.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				s.closeSwitcher()
				return true
			}
			return ev.Kind == ui.InputPointerUp || ev.Kind == ui.InputPointerMove || ev.Kind == ui.InputScroll
		})
		if open {
			s.updateSwitcher(c, guard)
		}
	} else {
		sw.visibleRows = nil
	}

	// The stay counts from the strip's last move: the value reaches the
	// moves so far scrubLinger after the last.
	rest := bar.AnimateTo("scrub-rest", float32(s.desk.scrub.moves), ui.Animation{Duration: scrubLinger})
	moving := rest != float32(s.desk.scrub.moves)
	availableH := max(0, h-2*gutter)
	closedW := min(width, components.Around(max(track, scrubHeight*k*2), pad))
	closedH := min(availableH, components.Around(scrubHeight*k, pad))
	if animate {
		closedW = min(width, components.Follow(bar, "closed-w", closedW, components.MotionNormal))
	}
	gap := theme.Space08.DIPs(scale)
	foot := lerp(pad, inner, grown)
	list := float32(0)
	if switching {
		chrome := 2*components.Rim + pad + inner + scrubHeight*k + gap + s.switchBodyHeight()
		openH := min(availableH, chrome+sw.list)
		if animate && grown > 0.001 {
			openH = components.Follow(bar, "switch-height", openH, switchMotion)
		} else {
			bar.Jump("switch-height", openH)
		}
		// Banners have their full height even while the top edge moves.
		sw.height = min(availableH, max(chrome, openH))
		list = max(0, sw.height-chrome)
	}
	openH := sw.height
	bar.Width(lerp(closedW, width, grown)).Height(lerp(closedH, openH, grown))
	if !switching {
		if dx, _, ok := bar.Dragged(); ok && dx != 0 && f > 0 {
			s.stripAt(s.desk.strip.X + dx/f)
		}
		if _, _, ok := bar.DragEnded(); ok && f > 0 {
			s.settleStrip(s.desk.strip.X)
		} else if x, _, _ := bar.PointerPosition(); bar.Clicked() && f > 0 {
			s.scrubTo((x - components.Rim - pad) / f)
		}
	}
	target := float32(0)
	if open || moving || bar.Hovered() || bar.Dragging() {
		target = 1
	}
	shown := target
	if animate {
		shown = components.Follow(bar, "scrub-shown", target, components.MotionNormal)
	}
	bar.Opacity(max(shown, grown)).ZIndex(2)
	if shown > 0.001 && !switching {
		depth := closedH + 2*gutter
		ui.Box(c).Key("desk-foot-fade").Absolute().Left(0).Right(0).Bottom(0).Height(depth).
			IgnoreInput(true).Opacity(shown).
			Gradient(semantic.Surface.Background.Alpha(0), semantic.Surface.Background, 180)
	}
	seen := components.Smoothstep((grown - 0.35) / 0.65)
	bar.Children(func() {
		if switching {
			s.switcherView(c, semantic, max(0, components.Within(width, pad)), list, animate).Opacity(seen).
				Absolute().Left(pad).Bottom(foot + scrubHeight*k + gap).IgnoreInput(!open)
		}
		ui.Box(c).Key("scrub-foot").Absolute().Left(foot).Bottom(foot).Width(footWidth).Height(scrubHeight * k).Children(func() {
			start := theme.Space04.DIPs(scale)
			if len(spans) >= 2 {
				s.scrubTrack(c, semantic, track, total, view, f, k)
				start = track + theme.Space08.DIPs(scale)
			}
			if switching && start < footWidth {
				s.switchFooterView(c, semantic).Absolute().Left(start).Right(0).Top(0).Bottom(0).
					Opacity(seen).IgnoreInput(true)
			}
		})
	})
}

// scrubTrack is the overview's cells and the window's span over them,
// track wide at f of the strip.
func (s *State) scrubTrack(c *ui.Context, semantic theme.Theme, track, total, view, f, k float32) {
	spans := s.desk.spans
	sw := &s.desk.switcher
	lit := ""
	if sw.open && sw.at >= 0 && sw.at < len(sw.visibleRows) {
		lit = sw.visibleRows[sw.at].column
	}
	ui.Box(c).Key("scrub-track").Absolute().Left(0).Top(0).Width(track).Height(scrubHeight * k).Children(func() {
		for i, sp := range spans {
			fill := semantic.Element.Hover
			if lit != "" && i < len(s.Open) && s.Open[i].Column == lit {
				fill = semantic.Accent.Muted
			}
			ui.Box(c).Key(fmt.Sprintf("scrub-%d", i)).Absolute().
				Left(sp.X * f).Top(0).Width(max(1, sp.W*f-k)).Height(scrubHeight * k).
				Radius(2 * k).Background(fill)
		}
		ui.Box(c).Key("scrub-span").Absolute().Left(s.desk.strip.X*f).Top(0).
			Width(min(view, total)*f).Height(scrubHeight*k).Radius(2*k).
			Border(1, semantic.Accent.Foreground)
	})
}

// guardDim is how far the guard dims the desk behind the open switcher.
const guardDim = 0.55

const switchWidth = 460
const switchMotion = components.MotionPanel

func lerp(a, b, t float32) float32 { return a + (b-a)*t }

// scrubTo goes to the column at x across the strip's columns.
func (s *State) scrubTo(x float32) {
	if len(s.desk.spans) == 0 {
		return
	}
	at := stageAt(s.desk.spans, x)
	s.desk.strip.ScrollTo(stageRests(s.desk.spans, s.desk.strip.MaxX)[at], 0, deskMotion(true))
}

// settleStrip brings the strip to rest at at, or pinned to a column's
// start near it, as the magnet would (magnet).
func (s *State) settleStrip(at float32) {
	k := s.Settings.UIFontSize / theme.DefaultUIFontSize
	at = max(0, min(at, s.desk.strip.MaxX))
	if rest, ok := stageNearRest(s.desk.spans, s.desk.strip.MaxX, at, magnetReach*k); ok {
		at = rest
	}
	s.desk.armed = false
	s.desk.strip.ScrollTo(at, 0, deskMotion(true))
}
