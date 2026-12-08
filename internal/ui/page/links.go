package page

import (
	"strings"
	"time"
	"unicode"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// LinkClick describes a user click on a wikilink or markdown link in prose.
type LinkClick struct {
	Target     string
	Heading    string // part after # if any
	Alias      string
	IsWikilink bool
	URL        string
	Mods       ui.Modifiers
}

type linkHit struct {
	unit       doc.ID
	surface    int
	rg         ui.TextInputRange
	click      LinkClick
	unresolved bool
}

func sameLinkHit(a, b *linkHit) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.unit == b.unit && a.surface == b.surface && a.rg == b.rg && a.unresolved == b.unresolved
}

// shouldFollowLink implements Opus 5.5 §4a click semantics:
//   - Plain click on wikilink -> follow
//   - ⌥-click (Alt without primary modifier) -> do NOT follow (place caret to edit)
//   - ⌘-click / ⌘⌥-click on wikilink or markdown link -> follow (Mods passed through)
//   - Shift-click -> extend selection, do NOT follow
func shouldFollowLink(click LinkClick, mods ui.Modifiers) bool {
	if mods&ui.Shift != 0 {
		return false
	}
	primary := mods&(ui.Super|ui.Ctrl) != 0
	altOnly := mods&ui.Alt != 0 && !primary
	if altOnly {
		return false
	}
	if click.IsWikilink {
		return true
	}
	return primary
}

func linkMarkAt(snap *doc.Snapshot, slot doc.SlotRef, off int) (doc.Mark, bool) {
	if snap == nil || off < 0 {
		return doc.Mark{}, false
	}
	n, ok := snap.Node(slot.Node)
	if !ok || slot.Slot >= n.NumSlots() || !n.Slot(slot.Slot).IsInline() {
		return doc.Mark{}, false
	}
	content := n.Slot(slot.Slot).Content()
	if off >= content.Len() {
		return doc.Mark{}, false
	}
	it, _, ok := content.ItemAt(off)
	if !ok || it.Node != nil || it.Marks == nil {
		return doc.Mark{}, false
	}
	if m, ok := it.Marks.Get(profile.MarkWikilink); ok {
		return m, true
	}
	if m, ok := it.Marks.Get(profile.MarkLink); ok {
		return m, true
	}
	return doc.Mark{}, false
}

func wikilinkTargetParts(raw string) (target, heading string) {
	t, h, _ := strings.Cut(raw, "#")
	return strings.TrimSpace(t), strings.TrimSpace(h)
}

func (el *Element) isWikilinkTargetUnresolved(target string) bool {
	if el.ResolveWikilink == nil {
		return false
	}
	// Same-note heading links ([[#Heading]]) resolve inside the current note.
	if target == "" {
		return false
	}
	return !el.ResolveWikilink(target)
}

func (el *Element) isSegUnresolvedWikilink(s *surfaceLayout, sg seg) bool {
	if el.ResolveWikilink == nil || sg.kind != segText || !hasGroup(sg.groups, present.GroupWikilink) {
		return false
	}
	snap := el.Editor.Engine.Snapshot()
	m, ok := linkMarkAt(snap, s.slot, sg.from)
	if !ok || m.Kind != profile.MarkWikilink {
		return false
	}
	raw := profile.WikilinkTarget(m)
	if raw == "" {
		raw = sg.text
	}
	target, _ := wikilinkTargetParts(raw)
	return el.isWikilinkTargetUnresolved(target)
}

func (el *Element) isSurfaceSpanUnresolvedWikilink(s *surfaceLayout, rg ui.TextInputRange) bool {
	if el.ResolveWikilink == nil {
		return false
	}
	for _, sg := range s.segs {
		if sg.kind == segText && sg.u1 > rg.Start && sg.u0 < rg.End && hasGroup(sg.groups, present.GroupWikilink) {
			return el.isSegUnresolvedWikilink(s, sg)
		}
	}
	return false
}

// linkAt hit-tests page point (x, y) against wikilink and markdown link runs.
func (el *Element) linkAt(x, y float32) (*linkHit, bool) {
	if el == nil || el.Editor == nil || el.Editor.layout == nil {
		return nil, false
	}
	pl := el.Editor.layout
	snap := el.Editor.Engine.Snapshot()
	u, _ := pl.unitAt(x, y)
	if u == nil || u.sketch || len(u.surfaces) == 0 {
		return nil, false
	}
	for _, s := range u.surfaces {
		if !s.shown || s.layout == nil {
			continue
		}
		ox, oy := u.origin(s)
		if x < ox || x >= ox+s.w || y < oy || y >= oy+s.h {
			continue
		}
		lx, ly := x-ox, y-oy
		for i := 0; i < len(s.segs); i++ {
			sg := s.segs[i]
			if sg.kind != segText || sg.u0 >= sg.u1 {
				continue
			}
			isWL := hasGroup(sg.groups, present.GroupWikilink)
			isLK := hasGroup(sg.groups, present.GroupLink)
			if !isWL && !isLK {
				continue
			}
			mark, hasMark := linkMarkAt(snap, s.slot, sg.from)
			if !hasMark {
				continue
			}
			// Merge contiguous segments sharing the exact same link mark.
			u0, u1 := sg.u0, sg.u1
			var textBuf strings.Builder
			textBuf.WriteString(sg.text)
			unresolved := hasGroup(sg.groups, obsidian.GroupWikilinkUnresolved)
			j := i
			for j+1 < len(s.segs) {
				next := s.segs[j+1]
				if next.kind != segText {
					break
				}
				nm, ok := linkMarkAt(snap, s.slot, next.from)
				if !ok || nm.Kind != mark.Kind || !nm.Attrs.Equal(mark.Attrs) {
					break
				}
				u1 = next.u1
				textBuf.WriteString(next.text)
				if hasGroup(next.groups, obsidian.GroupWikilinkUnresolved) {
					unresolved = true
				}
				j++
			}
			i = j

			rg := ui.TextInputRange{Start: u0, End: u1}
			hit := false
			for _, r := range s.layout.SelectionRects(rg) {
				box := glyphBox(s, r)
				// Include the 2 DIP underline offset beneath the baseline.
				box.H += 4
				if contains(box, lx, ly) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
			if mark.Kind == profile.MarkWikilink {
				raw := profile.WikilinkTarget(mark)
				if raw == "" {
					raw = textBuf.String()
				}
				target, heading := wikilinkTargetParts(raw)
				alias := profile.WikilinkAlias(mark)
				if !unresolved && el.isWikilinkTargetUnresolved(target) {
					unresolved = true
				}
				return &linkHit{
					unit:    u.pres.Unit,
					surface: s.index,
					rg:      rg,
					click: LinkClick{
						Target:     target,
						Heading:    heading,
						Alias:      alias,
						IsWikilink: true,
					},
					unresolved: unresolved,
				}, true
			}
			return &linkHit{
				unit:    u.pres.Unit,
				surface: s.index,
				rg:      rg,
				click: LinkClick{
					URL:        profile.LinkTarget(mark),
					IsWikilink: false,
				},
			}, true
		}
	}
	return nil, false
}

// paintHoverLink paints the crisp 1px hover underline at 2 DIP offset
// (Accent at 60%, or muted dashed underline for unresolved wikilinks).
func (el *Element) paintHoverLink(p *ui.Painter, pl *pageLayout, ox, oy float32) {
	if !el.pointerIn || el.hoverLink == nil || pl == nil {
		return
	}
	hit := el.hoverLink
	u := pl.unitOf(hit.unit)
	if u == nil || u.sketch || hit.surface < 0 || hit.surface >= len(u.surfaces) {
		return
	}
	s := u.surfaces[hit.surface]
	if !s.shown || s.layout == nil {
		return
	}
	rows := clipped(u, decoRows(s, hit.rg, u.x+s.x, u.y+s.y))
	for _, row := range rows {
		if row.object || row.box.W <= 0 {
			continue
		}
		x, w := ox+row.box.X, row.box.W
		ly := oy + row.base + 2
		if hit.unresolved {
			paintDashed(p, x, ly, w, el.Theme.Text.Muted.Alpha(0.85))
		} else {
			p.Line(x, ly, x+w, ly, 1, el.Theme.Accent.Foreground.Alpha(0.60))
		}
	}
}

// --- Heading Scroll + 900ms Afterglow Highlight Flash ------------------------

const (
	headingScrollPadding = float32(24)
	headingFlashDuration = 900 * time.Millisecond
	headingFlashPeakA    = float32(0.18)
)

func normalizeHeadingKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == '-' || r == '_' || unicode.IsSpace(r) {
			if b.Len() > 0 && !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
			continue
		}
		b.WriteRune(r)
		prevSpace = false
	}
	return strings.TrimSpace(b.String())
}

// ViewportReady reports whether the element has a measured viewport and layout
// ready to execute scroll commands (such as ScrollToHeading).
func (el *Element) ViewportReady() bool {
	return el != nil && el.Editor != nil && el.Editor.layout != nil && el.viewport.H > 0
}

// ScrollToHeadingStatus finds the heading matching heading (case-insensitive
// trimmed text match, normalizing spaces and hyphens).
//   - If the heading does not exist in the document, it returns (false, false).
//   - If the heading exists but the viewport/layout is not yet measured, it
//     returns (true, false) without starting the 900ms highlight flash so the
//     caller can retry once ViewportReady() becomes true.
//   - If the heading exists and the viewport is measured, it scrolls smoothly
//     to readingTop + 24, starts the 900ms Afterglow highlight flash, and
//     returns (true, true).
func (el *Element) ScrollToHeadingStatus(heading string) (found bool, scrolled bool) {
	if el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false, false
	}
	rawWant := strings.TrimSpace(heading)
	normWant := normalizeHeadingKey(rawWant)
	if normWant == "" {
		return false, false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return false, false
	}
	units := el.Editor.Engine.Units(el.Editor.View)
	var exactID, normID doc.ID
	for _, u := range units {
		n, ok := snap.Node(u.ID)
		if !ok || n.Kind() != profile.Heading {
			continue
		}
		text := strings.TrimSpace(n.Text())
		if strings.EqualFold(text, rawWant) {
			exactID = u.ID
			break
		}
		if normID == 0 && normalizeHeadingKey(text) == normWant {
			normID = u.ID
		}
	}
	targetID := exactID
	if targetID == 0 {
		targetID = normID
	}
	if targetID == 0 {
		return false, false
	}

	if el.viewport.H <= 0 {
		return true, false
	}
	pl := el.Editor.layout
	if pl == nil {
		pl = el.relayout()
	}
	if pl == nil || pl.unitOf(targetID) == nil {
		return true, false
	}

	// An explicit heading jump supersedes any pending saved scroll restoration.
	el.restoreScroll = nil
	now := el.frameTime()
	el.scrollOffset = headingScrollPadding
	if !el.scrollToUnit(pl, targetID, now) {
		el.scrollOffset = 0
		return true, false
	}
	el.headingFlashID = targetID
	el.headingFlashStart = now
	if wake := el.Editor.wake(); wake != nil {
		wake()
	}
	return true, true
}

// ScrollToHeading finds the heading matching heading (case-insensitive trimmed
// text match, normalizing spaces and hyphens), scrolls it smoothly to
// readingTop + 24, and triggers a 900ms Afterglow highlight flash (18% opacity
// fading out smoothly) on that heading unit. It returns true only when the
// heading was found and scrolled.
func (el *Element) ScrollToHeading(heading string) bool {
	found, scrolled := el.ScrollToHeadingStatus(heading)
	return found && scrolled
}

func (el *Element) paintHeadingFlash(p *ui.Painter, u *unitLayout, ux, uy float32, now time.Time, animate bool) {
	if el.headingFlashID == 0 || el.headingFlashID != u.pres.Unit || el.headingFlashStart.IsZero() {
		return
	}
	elapsed := now.Sub(el.headingFlashStart)
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= headingFlashDuration {
		el.headingFlashID = 0
		el.headingFlashStart = time.Time{}
		return
	}
	alpha := headingFlashPeakA
	if animate {
		t := float32(elapsed) / float32(headingFlashDuration)
		alpha = headingFlashPeakA * (1 - easeOutCubic(t))
	}
	m := el.Editor.metrics
	box := ui.Rect{
		X: ux - 6,
		Y: uy - 2,
		W: max(m.Width-u.x, m.Body*4) + 12,
		H: u.h + 4,
	}
	p.Fill(box, el.Theme.Families[theme.Afterglow].Foreground.Alpha(alpha), 4)
	if animate {
		p.AnimationFrame()
	} else {
		p.After(headingFlashDuration - elapsed)
	}
}
