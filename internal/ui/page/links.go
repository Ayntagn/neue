package page

import (
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// LinkRange identifies the inline slot byte span of a link run in the document.
type LinkRange struct {
	Slot     doc.SlotRef
	From, To int
}

// LinkClick describes a user click or edit action on a wikilink or markdown link in prose.
type LinkClick struct {
	Target     string
	Heading    string // part after # if any
	Alias      string
	IsWikilink bool
	URL        string
	Title      string
	Ref        string
	Style      string
	Unit       doc.ID
	Range      LinkRange
	Anchor     ui.Rect
	Mods       ui.Modifiers
}

type linkHit struct {
	unit                doc.ID
	surface             int
	rg                  ui.TextInputRange
	click               LinkClick
	unresolved          bool
	displayPathResolved bool
	displayPath         string
}

const (
	partLinkEditPill part = "link-edit-pill"

	linkTooltipDelay     = 450 * time.Millisecond
	linkTooltipMaxRunes  = 48
	linkTooltipFontSize  = float32(11)
	linkTooltipPadX      = float32(8)
	linkTooltipPadY      = float32(5)
	linkTooltipRadius    = float32(6)
	linkTooltipGap       = float32(6)
	linkTooltipEdgeInset = float32(8)

	linkCaretPillMaxRunes = 28
	linkCaretPillFontSize = float32(10.5)
	linkCaretPillPadX     = float32(6)
	linkCaretPillPadY     = float32(2)
	linkCaretPillRadius   = float32(5)
	linkCaretPillGap      = float32(6)
	linkCaretPillRestA    = float32(0.42)
	linkCaretPillHoverA   = float32(0.85)
)

func sameLinkHit(a, b *linkHit) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.unit == b.unit && a.surface == b.surface && a.rg == b.rg &&
		a.unresolved == b.unresolved && a.click.URL == b.click.URL &&
		a.click.Target == b.click.Target && a.click.Heading == b.click.Heading
}

func (el *Element) setHoverLink(hit *linkHit, now time.Time) bool {
	if sameLinkHit(el.hoverLink, hit) {
		if hit != nil && el.hoverLink != nil {
			hit.displayPathResolved = el.hoverLink.displayPathResolved
			hit.displayPath = el.hoverLink.displayPath
			el.hoverLink = hit
		}
		return false
	}
	el.hoverLink = hit
	if hit != nil {
		el.hoverLinkSince = now
	} else {
		el.hoverLinkSince = time.Time{}
	}
	return true
}

func isPrimaryMod(mods ui.Modifiers) bool {
	return mods&(ui.Cmd|ui.Super|ui.Ctrl) != 0
}

// shouldFollowLink implements Opus 5.5 §4a click semantics:
//   - Primary modifier (⌘/Ctrl/Super), including ⌘⇧ (copy URL / split right)
//     and ⌘⌥ (reveal), follows both wikilinks and markdown links (Mods passed through)
//   - Plain click on wikilink -> follow; plain click on markdown link -> place caret
//   - Shift-only (without primary) -> extend selection, do NOT follow
//   - Alt-only (without primary) -> do NOT follow (place caret to edit wikilink)
func shouldFollowLink(click LinkClick, mods ui.Modifiers) bool {
	primary := isPrimaryMod(mods)
	if primary {
		return true
	}
	if mods&(ui.Shift|ui.Alt) != 0 {
		return false
	}
	return click.IsWikilink
}

func isExternalURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "//") {
		return true
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ':' {
			return i >= 2
		}
		if i == 0 {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
				return false
			}
		} else {
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.') {
				return false
			}
		}
	}
	return false
}

func isFileURL(raw string) bool {
	s := strings.TrimSpace(raw)
	return len(s) >= len("file://") && strings.EqualFold(s[:len("file://")], "file://")
}

func isLocalLinkTarget(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	if isFileURL(s) {
		return true
	}
	return !isExternalURL(s)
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

func (el *Element) isSegUnresolvedLocalLink(s *surfaceLayout, sg seg) bool {
	if el.ResolveLocalLink == nil || sg.kind != segText || !hasGroup(sg.groups, present.GroupLink) {
		return false
	}
	snap := el.Editor.Engine.Snapshot()
	m, ok := linkMarkAt(snap, s.slot, sg.from)
	if !ok || m.Kind != profile.MarkLink {
		return false
	}
	target := profile.LinkTarget(m)
	if !isLocalLinkTarget(target) {
		return false
	}
	resolved, _ := el.ResolveLocalLink(target)
	return !resolved
}

func (el *Element) isSurfaceSpanUnresolved(s *surfaceLayout, rg ui.TextInputRange) bool {
	if len(s.cachedUnresolved) != len(s.segs) {
		return false
	}
	for i, sg := range s.segs {
		if s.cachedUnresolved[i] && sg.kind == segText && sg.u1 > rg.Start && sg.u0 < rg.End {
			return true
		}
	}
	return false
}

func unionDecoBox(rows []decoRow) (ui.Rect, bool) {
	if len(rows) == 0 {
		return ui.Rect{}, false
	}
	r := rows[0].box
	for _, row := range rows[1:] {
		x0 := min(r.X, row.box.X)
		y0 := min(r.Y, row.box.Y)
		x1 := max(r.X+r.W, row.box.X+row.box.W)
		y1 := max(r.Y+r.H, row.box.Y+row.box.H)
		r = ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	return r, true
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
			fromOff, toOff := sg.from, sg.to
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
				toOff = next.to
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
			if !unresolved && (el.ResolveWikilink != nil || el.ResolveLocalLink != nil) {
				el.ensureSurfaceColors(s)
				unresolved = el.isSurfaceSpanUnresolved(s, rg)
			}
			var anchor ui.Rect
			if box, ok := unionDecoBox(clipped(u, decoRows(s, rg, u.x+s.x, u.y+s.y))); ok {
				anchor = el.ToWindowRect(el.fromPage(box))
			}
			lr := LinkRange{Slot: s.slot, From: fromOff, To: toOff}
			if mark.Kind == profile.MarkWikilink {
				raw := profile.WikilinkTarget(mark)
				if raw == "" {
					raw = textBuf.String()
				}
				target, heading := wikilinkTargetParts(raw)
				alias := profile.WikilinkAlias(mark)
				return &linkHit{
					unit:    u.pres.Unit,
					surface: s.index,
					rg:      rg,
					click: LinkClick{
						Target:     target,
						Heading:    heading,
						Alias:      alias,
						IsWikilink: true,
						Unit:       u.pres.Unit,
						Range:      lr,
						Anchor:     anchor,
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
					Title:      profile.LinkTitle(mark),
					Ref:        profile.LinkRef(mark),
					Style:      profile.LinkStyle(mark),
					Alias:      textBuf.String(),
					IsWikilink: false,
					Unit:       u.pres.Unit,
					Range:      lr,
					Anchor:     anchor,
				},
				unresolved: unresolved,
			}, true
		}
	}
	return nil, false
}

// ActiveLinkAtCaret returns the active wikilink or markdown link containing the
// current caret (with its Unit, Range, and window-space Anchor), or false when
// the caret does not sit inside a link.
func (el *Element) ActiveLinkAtCaret() (LinkClick, bool) {
	click, _, _, _, ok := el.activeLinkDetails()
	return click, ok
}

func (el *Element) activeLinkDetails() (LinkClick, *unitLayout, *surfaceLayout, ui.TextInputRange, bool) {
	if el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}
	sel := el.shownSelection()
	if sel.Kind != doc.SelectText {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}
	from, to := sel.Ordered(snap)
	if from.Pos.Ref() != to.Pos.Ref() {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}
	slot := from.Pos.Ref()
	n, ok := snap.Node(slot.Node)
	if !ok || slot.Slot >= n.NumSlots() || !n.Slot(slot.Slot).IsInline() {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}
	probeOff := from.Pos.Offset
	mark, hasMark := linkMarkAt(snap, slot, probeOff)
	if !hasMark && probeOff > 0 && sel.IsCollapsed() {
		probeOff--
		mark, hasMark = linkMarkAt(snap, slot, probeOff)
	}
	if !hasMark {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}

	// Expand to the full contiguous run sharing this exact link mark.
	content := n.Slot(slot.Slot).Content()
	runFrom, runTo := -1, -1
	var runText strings.Builder
	curStart, curEnd := -1, -1
	var curText strings.Builder
	found := false
	content.Each(func(off int, it doc.Item) bool {
		same := false
		if it.Node == nil && it.Marks != nil {
			if m, ok := it.Marks.Get(mark.Kind); ok && m.Attrs.Equal(mark.Attrs) {
				same = true
			}
		}
		if same {
			if curStart < 0 {
				curStart = off
				curText.Reset()
			}
			curEnd = off + it.Len()
			curText.WriteString(it.Text)
			return true
		}
		if curStart >= 0 {
			if probeOff >= curStart && probeOff < curEnd {
				runFrom, runTo = curStart, curEnd
				runText.WriteString(curText.String())
				found = true
				return false
			}
			curStart, curEnd = -1, -1
			curText.Reset()
		}
		return true
	})
	if !found && curStart >= 0 && probeOff >= curStart && probeOff < curEnd {
		runFrom, runTo = curStart, curEnd
		runText.WriteString(curText.String())
		found = true
	}
	if !found || runTo <= runFrom {
		return LinkClick{}, nil, nil, ui.TextInputRange{}, false
	}

	var u *unitLayout
	var s *surfaceLayout
	var rg ui.TextInputRange
	var anchor ui.Rect
	if r := el.caretInElement(); r.W > 0 || r.H > 0 {
		anchor = el.ToWindowRect(r)
	}
	if pl := el.Editor.layout; pl != nil {
		if ul := pl.unitOf(slot.Node); ul != nil && !ul.sketch {
			u = ul
			for _, sf := range ul.surfaces {
				if sf.slot != slot || !sf.shown || sf.layout == nil {
					continue
				}
				u0, u1 := -1, -1
				for _, sg := range sf.segs {
					if sg.kind != segText || sg.to <= runFrom || sg.from >= runTo {
						continue
					}
					if u0 < 0 {
						u0 = sg.u0
					}
					u1 = sg.u1
				}
				if u0 >= 0 && u1 > u0 {
					s = sf
					rg = ui.TextInputRange{Start: u0, End: u1}
					if box, ok := unionDecoBox(clipped(ul, decoRows(sf, rg, ul.x+sf.x, ul.y+sf.y))); ok {
						anchor = el.ToWindowRect(el.fromPage(box))
					}
				}
				break
			}
		}
	}

	lr := LinkRange{Slot: slot, From: runFrom, To: runTo}
	if mark.Kind == profile.MarkWikilink {
		raw := profile.WikilinkTarget(mark)
		if raw == "" {
			raw = runText.String()
		}
		target, heading := wikilinkTargetParts(raw)
		return LinkClick{
			Target:     target,
			Heading:    heading,
			Alias:      profile.WikilinkAlias(mark),
			IsWikilink: true,
			Unit:       slot.Node,
			Range:      lr,
			Anchor:     anchor,
		}, u, s, rg, true
	}
	return LinkClick{
		URL:        profile.LinkTarget(mark),
		Title:      profile.LinkTitle(mark),
		Ref:        profile.LinkRef(mark),
		Style:      profile.LinkStyle(mark),
		Alias:      runText.String(),
		IsWikilink: false,
		Unit:       slot.Node,
		Range:      lr,
		Anchor:     anchor,
	}, u, s, rg, true
}

// middleTruncate keeps up to maxRunes runes of s, eliding the middle with "…".
func middleTruncate(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	rs := []rune(s)
	if maxRunes == 1 {
		return "…"
	}
	head := (maxRunes - 1) / 2
	tail := maxRunes - 1 - head
	return string(rs[:head]) + "…" + string(rs[len(rs)-tail:])
}

// shortenLinkTarget strips redundant http(s):// and www. prefixes and trims
// a trailing slash before middle-truncating to maxRunes for compact display.
func shortenLinkTarget(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	strippedHTTP := false
	switch {
	case strings.HasPrefix(lower, "https://"):
		s = s[len("https://"):]
		strippedHTTP = true
	case strings.HasPrefix(lower, "http://"):
		s = s[len("http://"):]
		strippedHTTP = true
	}
	if strippedHTTP && strings.HasPrefix(strings.ToLower(s), "www.") {
		s = s[len("www."):]
	}
	if strippedHTTP && len(s) > 1 && strings.HasSuffix(s, "/") {
		s = strings.TrimRight(s, "/")
	}
	return middleTruncate(s, maxRunes)
}

func (el *Element) hoverLinkTooltipActive(now time.Time) bool {
	return el.pointerIn && el.hoverLink != nil && el.drag == nil &&
		!el.hoverLinkSince.IsZero() && now.Sub(el.hoverLinkSince) >= linkTooltipDelay
}

func (el *Element) hoverLinkTargetText(hit *linkHit) string {
	if hit == nil {
		return ""
	}
	if hit.click.IsWikilink {
		t := hit.click.Target
		if hit.click.Heading != "" {
			t += "#" + hit.click.Heading
		}
		return t
	}
	target := hit.click.URL
	if el.ResolveLocalLink != nil && isLocalLinkTarget(target) {
		if !hit.displayPathResolved {
			if resolved, displayPath := el.ResolveLocalLink(target); resolved && displayPath != "" {
				hit.displayPath = displayPath
			}
			hit.displayPathResolved = true
		}
		if hit.displayPath != "" {
			return hit.displayPath
		}
	}
	return target
}

// paintHoverLinkTooltip paints the calm 450ms single-line mono target tooltip pill
// anchored cleanly below (or above if near bottom) the hovered link.
func (el *Element) paintHoverLinkTooltip(p *ui.Painter, pl *pageLayout, view ui.Rect, ox, oy float32, now time.Time) {
	if !el.pointerIn || el.hoverLink == nil || el.drag != nil || pl == nil {
		return
	}
	hit := el.hoverLink
	if el.hoverLinkSince.IsZero() {
		el.hoverLinkSince = now
	}
	elapsed := now.Sub(el.hoverLinkSince)
	if elapsed < linkTooltipDelay {
		p.After(linkTooltipDelay - elapsed)
		return
	}
	u := pl.unitOf(hit.unit)
	if u == nil || u.sketch || hit.surface < 0 || hit.surface >= len(u.surfaces) {
		return
	}
	s := u.surfaces[hit.surface]
	if !s.shown || s.layout == nil {
		return
	}
	rows := clipped(u, decoRows(s, hit.rg, u.x+s.x, u.y+s.y))
	anchor, ok := unionDecoBox(rows)
	if !ok {
		return
	}
	target := middleTruncate(el.hoverLinkTargetText(hit), linkTooltipMaxRunes)
	hint := ""
	if el.LinkHoverHint != nil {
		hint = strings.TrimSpace(el.LinkHoverHint(hit.click, !hit.unresolved))
	}
	if target == "" && hint == "" {
		return
	}

	key := target + "\x00" + hint + "\x00" + strconv.FormatUint(el.themeGen, 10)
	if el.linkTooltipLay == nil || el.linkTooltipKey != key {
		if el.linkTooltipLay != nil {
			el.linkTooltipLay.Release()
		}
		font := ui.Font{Family: theme.MonoFontFamily, Size: linkTooltipFontSize}
		var spans []ui.Span
		if target != "" {
			spans = append(spans, ui.Span{Text: target, Font: theme.MonoFontFamily, Size: linkTooltipFontSize})
		}
		if hint != "" {
			sep := ""
			if target != "" {
				sep = " · "
			}
			spans = append(spans, ui.Span{Text: sep + hint, Font: theme.MonoFontFamily, Size: linkTooltipFontSize})
		}
		el.linkTooltipLay = ui.ShapeRichTextWith(spans, font, ui.TextShape{})
		el.linkTooltipKey = key
	}

	tw, th := el.linkTooltipLay.Size()
	pillW := tw + 2*linkTooltipPadX
	pillH := th + 2*linkTooltipPadY

	ax := ox + anchor.X
	aTop := oy + anchor.Y
	aBot := oy + anchor.Y + anchor.H

	px := ax
	py := aBot + linkTooltipGap
	if view.H > 0 && py+pillH > view.Y+view.H-linkTooltipEdgeInset {
		py = aTop - linkTooltipGap - pillH
	}
	if view.W > 0 {
		minX := view.X + linkTooltipEdgeInset
		maxX := max(minX, view.X+view.W-linkTooltipEdgeInset-pillW)
		px = min(max(px, minX), maxX)
	}
	if view.H > 0 {
		minY := view.Y + linkTooltipEdgeInset
		maxY := max(minY, view.Y+view.H-linkTooltipEdgeInset-pillH)
		py = min(max(py, minY), maxY)
	}

	pillRect := ui.Rect{X: px, Y: py, W: pillW, H: pillH}
	p.Fill(pillRect, el.Theme.Surface.Elevated, linkTooltipRadius)
	p.Stroke(pillRect, el.Theme.Border.Default, linkTooltipRadius, 1)

	targetInk := el.Theme.Text.Default
	if hit.unresolved {
		targetInk = el.Theme.Text.Muted
	}
	var colors []ui.Color
	if target != "" {
		colors = append(colors, targetInk)
	}
	if hint != "" {
		colors = append(colors, el.Theme.Text.Muted)
	}
	paintTextColors(p, el.linkTooltipLay, px+linkTooltipPadX, py+linkTooltipPadY, targetInk, colors, el.textMoving)
}

func (el *Element) caretLinkPillGeometry() (LinkClick, ui.Rect, string, bool) {
	if el == nil || el.ReadOnlyReader || el.Editor == nil || el.Editor.deco.Composition != nil || el.tags.open() || el.tools.shown {
		return LinkClick{}, ui.Rect{}, "", false
	}
	sel := el.shownSelection()
	if sel.Kind != doc.SelectText || !sel.IsCollapsed() {
		return LinkClick{}, ui.Rect{}, "", false
	}
	click, u, s, rg, ok := el.activeLinkDetails()
	if !ok || click.IsWikilink || strings.TrimSpace(click.URL) == "" || u == nil || s == nil || rg.End <= rg.Start {
		return LinkClick{}, ui.Rect{}, "", false
	}
	label := shortenLinkTarget(click.URL, linkCaretPillMaxRunes)
	if label == "" {
		return LinkClick{}, ui.Rect{}, "", false
	}
	if el.linkPillLay == nil || el.linkPillKey != label {
		if el.linkPillLay != nil {
			el.linkPillLay.Release()
		}
		font := ui.Font{Family: theme.MonoFontFamily, Size: linkCaretPillFontSize}
		el.linkPillLay = ui.ShapeRichTextWith([]ui.Span{{Text: label, Font: theme.MonoFontFamily, Size: linkCaretPillFontSize}}, font, ui.TextShape{})
		el.linkPillKey = label
	}
	tw, th := el.linkPillLay.Size()
	pillW := tw + 2*linkCaretPillPadX
	pillH := th + 2*linkCaretPillPadY

	rows := clipped(u, decoRows(s, rg, u.x+s.x, u.y+s.y))
	if len(rows) == 0 {
		return LinkClick{}, ui.Rect{}, "", false
	}
	last := rows[len(rows)-1]
	trailingOnLine := false
	if line, _, n := s.lineOf(rg.End - 1); n > 0 {
		for _, sg := range s.segs {
			if sg.u0 < rg.End || sg.u0 >= line.End {
				continue
			}
			switch sg.kind {
			case segText:
				if strings.TrimSpace(sg.text) != "" {
					trailingOnLine = true
				}
			case segBox, segComposition, segSuggestion:
				trailingOnLine = true
			}
			if trailingOnLine {
				break
			}
		}
	}
	if trailingOnLine {
		return LinkClick{}, ui.Rect{}, "", false
	}
	rightLimit := max(el.Editor.metrics.Width, u.x+s.x+s.w)
	if el.viewport.W > 0 {
		viewRight := el.viewport.W - el.column - 4
		if viewRight < rightLimit {
			rightLimit = viewRight
		}
	}
	px := last.box.X + last.box.W + linkCaretPillGap
	if px+pillW > rightLimit {
		// No collision-free room on the line: hide the inline pill rather than
		// painting over the next line of prose (⌘⇧K and hover tooltip remain available).
		return LinkClick{}, ui.Rect{}, "", false
	}
	py := last.box.Y + (last.box.H-pillH)/2
	return click, ui.Rect{X: px, Y: py, W: pillW, H: pillH}, label, true
}

func (el *Element) linkEditPillControls() []control {
	if !el.focused && !el.focusPending {
		return nil
	}
	click, rect, _, ok := el.caretLinkPillGeometry()
	if !ok {
		return nil
	}
	key := controlKey{unit: click.Unit, part: partLinkEditPill}
	return []control{{
		key:    key,
		rect:   rect,
		cursor: ui.CursorPointer,
		press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
			return &clickControlDrag{
				id:   key,
				rect: rect,
				last: ui.Point{X: x, Y: y},
				action: func(time.Time) {
					if el.OnEditLink != nil {
						el.OnEditLink(click)
					}
				},
			}
		},
	}}
}

// paintCaretLinkPill paints the subtle ~40% opacity trailing target pill when
// the caret sits inside a MarkLink run (hidden when unfocused / modal open or
// while the 450ms hover tooltip is showing for the same link).
func (el *Element) paintCaretLinkPill(p *ui.Painter, pl *pageLayout, view ui.Rect, ox, oy float32, focused bool, now time.Time) {
	if !focused || pl == nil {
		return
	}
	click, pageRect, _, ok := el.caretLinkPillGeometry()
	if !ok || el.linkPillLay == nil {
		return
	}
	if el.hoverLinkTooltipActive(now) && el.hoverLink.unit == click.Unit && el.hoverLink.click.Range == click.Range {
		return
	}
	rect := ui.Rect{X: ox + pageRect.X, Y: oy + pageRect.Y, W: pageRect.W, H: pageRect.H}
	if view.H > 0 && (rect.Y+rect.H < view.Y || rect.Y > view.Y+view.H) {
		return
	}
	alpha := linkCaretPillRestA
	if el.hotKey == (controlKey{unit: click.Unit, part: partLinkEditPill}) {
		alpha = linkCaretPillHoverA
	}
	p.Fill(rect, el.Theme.Surface.Elevated.Alpha(alpha), linkCaretPillRadius)
	p.Stroke(rect, el.Theme.Border.Default.Alpha(alpha), linkCaretPillRadius, 1)
	paintText(p, el.linkPillLay, rect.X+linkCaretPillPadX, rect.Y+linkCaretPillPadY, el.Theme.Text.Muted.Alpha(alpha), el.textMoving)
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
