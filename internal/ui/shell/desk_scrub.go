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
// it. Beside it sits a compact switcher button that opens the top-center
// Quick Switcher (desk_switch.go).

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
func (s *State) deskFoot(c *ui.Context, semantic theme.Theme, gutter float32, animate bool) {
	s.noteClosed()
	spans := s.desk.spans
	sw := &s.desk.switcher
	k := s.Settings.UIFontSize / theme.DefaultUIFontSize
	pad := 4 * k
	track := float32(0)
	var total, f float32
	if len(spans) > 0 {
		total = spans[len(spans)-1].End()
		track = min(scrubWidth*k, float32(len(spans))*scrubHeight*k*2)
		f = track / max(total, 1)
	}
	view := s.desk.viewport.W - 2*gutter
	if s.desk.strip.X != s.desk.scrub.x {
		s.desk.scrub.x = s.desk.strip.X
		s.desk.scrub.moves++
	}
	if len(spans) < 2 {
		s.desk.scrub.drawn = false
		return
	}
	bar := ui.Column(c).Key("desk-scrubber").Absolute().Left(gutter).Bottom(gutter).
		Clip().Radius(6*k).
		Background(semantic.Surface.Elevated).Border(components.Rim, semantic.Border.Default).
		Role(ui.RoleGroup).Label(locales.DeskOverview())
	s.desk.scrub.drawn = true
	// The stay counts from the strip's last move: the value reaches the
	// moves so far scrubLinger after the last.
	rest := bar.AnimateTo("scrub-rest", float32(s.desk.scrub.moves), ui.Animation{Duration: scrubLinger})
	moving := rest != float32(s.desk.scrub.moves)
	closedW, closedH := components.Around(max(track, scrubHeight*k*2), pad), components.Around(scrubHeight*k, pad)
	if animate {
		closedW = components.Follow(bar, "closed-w", closedW, components.MotionNormal)
	}
	bar.Width(closedW).Height(closedH)
	if !sw.open {
		if dx, _, ok := bar.Dragged(); ok && dx != 0 && f > 0 {
			s.stripAt(s.desk.strip.X + dx/f)
		}
		if _, _, ok := bar.DragEnded(); ok && f > 0 {
			s.settleStrip(s.desk.strip.X)
		} else if x, _, _ := bar.PointerPosition(); bar.Clicked() && f > 0 {
			s.scrubTo((x - components.Rim - pad) / f)
		}
	}
	trigger := ui.ButtonBase(c.Key("desk-switch-trigger")).Absolute().
		Left(gutter+closedW+6*k).Bottom(gutter).Size(closedH, closedH).
		Radius(6*k).AlignItems(ui.Center).Justify(ui.Center).
		Background(semantic.Surface.Elevated).Border(components.Rim, semantic.Border.Default).
		KeepFocus().FocusRing(false).Label(locales.GoToASheet())
	if !sw.open && trigger.Clicked() {
		s.OpenSwitcher()
	}
	target := float32(0)
	if !sw.open && (moving || bar.Hovered() || bar.Dragging() || trigger.Hovered()) {
		target = 1
	}
	shown := target
	if animate {
		shown = components.Follow(bar, "scrub-shown", target, components.MotionNormal)
	}
	bar.Opacity(shown).ZIndex(2).IgnoreInput(sw.open)
	trigger.Opacity(shown).ZIndex(2).IgnoreInput(sw.open)
	trigger.Children(func() {
		ui.Icon(c, components.IconSearch.SVG()).FontSize(12 * k).TextColor(semantic.Icon.Muted)
	})
	if shown > 0.001 {
		depth := closedH + 2*gutter
		ui.Box(c).Key("desk-foot-fade").Absolute().Left(0).Right(0).Bottom(0).Height(depth).
			IgnoreInput(true).Opacity(shown).
			Gradient(semantic.Surface.Background.Alpha(0), semantic.Surface.Background, 180)
	}
	bar.Children(func() {
		ui.Box(c).Key("scrub-foot").Absolute().Left(pad).Bottom(pad).Width(track).Height(scrubHeight * k).Children(func() {
			s.scrubTrack(c, semantic, track, total, view, f, k)
		})
	})
}

// scrubTrack is the overview's cells and the window's span over them,
// track wide at f of the strip.
func (s *State) scrubTrack(c *ui.Context, semantic theme.Theme, track, total, view, f, k float32) {
	spans := s.desk.spans
	ui.Box(c).Key("scrub-track").Absolute().Left(0).Top(0).Width(track).Height(scrubHeight * k).Children(func() {
		for i, sp := range spans {
			fill := semantic.Element.Hover
			if i < len(s.Open) && s.Open[i].Column == s.ActiveColumn {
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
