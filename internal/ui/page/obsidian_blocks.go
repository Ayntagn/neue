package page

import (
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/core/callout"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	calloutBodyIndent float32 = 14
	calloutRuleWidth  float32 = 2
	calloutTintAlpha  float32 = 0.035
	calloutTitleSize  float32 = 13

	disclosureChevronSize   float32 = 10
	disclosureChevronOffset float32 = 16

	fmSummarySize float32 = 13
	fmHeaderH     float32 = 28
	fmRowH        float32 = 24
)

const (
	partCalloutToggle    part = "callout-toggle"
	partDisclosureToggle part = "disclosure-toggle"
	partFrontmatterHead  part = "frontmatter-toggle"
	partFrontmatterBody  part = "frontmatter-body"
)

type obsidianBlockLayout struct {
	title    *ui.TextLayout
	titleH   float32
	rows     []fmRowLayout
	expanded bool
	editing  bool
	badge    *ui.TextLayout
	badgeW   float32
	badgeH   float32
}

type fmRowLayout struct {
	keyLay *ui.TextLayout
	valLay *ui.TextLayout
}

func hasGroup(groups []vocab.Group, target vocab.Group) bool {
	return slices.Contains(groups, target)
}

// caretGhostActive reports whether sel's text caret stands inside or on the
// boundary of the MarkHighlight or MarkWikilink run that a ghost at (from, stopFrom)
// with spelling belongs to.
func caretGhostActive(snap *doc.Snapshot, slot doc.SlotRef, sel doc.Selection, spelling string, from, stopFrom int) bool {
	if sel.Kind != doc.SelectText || snap == nil {
		return false
	}
	head := sel.Head.Pos
	if head.Ref() != slot {
		return false
	}
	n, ok := snap.Node(slot.Node)
	if !ok || slot.Slot >= n.NumSlots() || !n.Slot(slot.Slot).IsInline() {
		return false
	}
	in := n.Slot(slot.Slot).Content()
	// Opening ghosts have stopFrom >= 0 (AttachAfter, attached to text starting at from);
	// closing ghosts have stopFrom < 0 (AttachBefore, attached to text ending at from).
	var markKind doc.MarkKind
	switch spelling {
	case "==":
		markKind = profile.MarkHighlight
	case "[[", "]]":
		markKind = profile.MarkWikilink
	case "":
		return false
	default:
		return true
	}
	probe := from
	if stopFrom < 0 {
		probe = from - 1
	}
	if probe < 0 || probe >= in.Len() {
		return false
	}
	it, start, ok := in.ItemAt(probe)
	if !ok || it.Marks == nil || !it.Marks.Has(markKind) {
		return false
	}
	mark, _ := it.Marks.Get(markKind)
	sameKindMark := func(ms *doc.MarkSet) bool {
		if ms == nil {
			return false
		}
		m, ok := ms.Get(markKind)
		return ok && m.Attrs.Equal(mark.Attrs)
	}
	runStart := start
	for runStart > 0 {
		prev, ps, ok := in.ItemAt(runStart - 1)
		if !ok || prev.Node != nil || !sameKindMark(prev.Marks) {
			break
		}
		runStart = ps
	}
	runEnd := start + it.Len()
	for runEnd < in.Len() {
		next, _, ok := in.ItemAt(runEnd)
		if !ok || next.Node != nil || !sameKindMark(next.Marks) {
			break
		}
		runEnd += next.Len()
	}
	return head.Offset >= runStart && head.Offset <= runEnd
}

// caretGhostKeyOf computes a layout-cache key capturing which GroupCaretGhost
// items in p are revealed by sel, so a unit re-shapes only when the caret
// enters or leaves a highlight or wikilink run.
func caretGhostKeyOf(p *present.Presentation, sel doc.Selection, snap *doc.Snapshot) caretGhostKey {
	if sel.Kind != doc.SelectText || snap == nil || !holdsSlot(p, sel.Head.Pos.Ref()) {
		return caretGhostKey{}
	}
	const offset64, prime64 = 14695981039346656037, 1099511628211
	h := uint64(offset64)
	n := 0
	for si, s := range p.Surfaces {
		if s.Flow.Slot != sel.Head.Pos.Ref() {
			continue
		}
		for ii, it := range s.Flow.Items {
			if it.Kind != present.GhostItem || !hasGroup(it.Groups, notation.GroupCaretGhost) {
				continue
			}
			if caretGhostActive(snap, s.Flow.Slot, sel, string(it.Spelling), it.From, it.StopFrom) {
				n++
				h ^= uint64(si)<<32 | uint64(ii)
				h *= prime64
				h ^= uint64(it.From)
				h *= prime64
			}
		}
	}
	if n == 0 {
		return caretGhostKey{}
	}
	return caretGhostKey{slot: sel.Head.Pos.Ref(), hash: h, n: n}
}

// caretInObsidianGhost reports whether the view's selection head stands inside
// or on the boundary of the MarkHighlight or MarkWikilink run that ghost sg
// belongs to, so == and [[/]] reveal at 35% opacity only when the caret enters.
func (el *Element) caretInObsidianGhost(s *surfaceLayout, sg seg) bool {
	if el.ReadOnlyReader {
		return false
	}
	return caretGhostActive(el.Editor.Engine.Snapshot(), s.slot, el.Editor.Selection(), sg.text, sg.from, sg.stopFrom)
}

// calloutToneColor maps the four warm muted callout tones onto Incipit's
// semantic palette families (zero garish rainbow literals).
func calloutToneColor(t theme.Theme, tone profile.CalloutTone) ui.Color {
	switch tone {
	case profile.CalloutTip:
		return t.Families[theme.Life].Foreground
	case profile.CalloutWarn:
		return t.Families[theme.Afterglow].Foreground
	case profile.CalloutDanger:
		return t.Families[theme.Remnant].Foreground
	default:
		return t.Families[theme.Halo].Foreground
	}
}

func (el *Element) calloutAncestorTone(id doc.ID) (profile.CalloutTone, bool) {
	snap := el.Editor.Engine.Snapshot()
	for _, anc := range doc.Ancestors(snap, id) {
		if n, ok := snap.Node(anc); ok && n.Kind() == profile.KindCallout {
			return profile.CalloutOf(n).Tone, true
		}
	}
	return profile.CalloutNote, false
}

// paintCalloutBackdrop paints the continuous 2pt left rule + 3.5% warm tint
// behind body units enclosed inside a KindCallout.
func (el *Element) paintCalloutBackdrop(p *ui.Painter, u *unitLayout, ox, uy float32) {
	tone, ok := el.calloutAncestorTone(u.pres.Unit)
	if !ok {
		return
	}
	m := el.Editor.metrics
	accent := calloutToneColor(el.Theme, tone)
	cardX := ox + u.x - calloutBodyIndent
	cardW := max(m.Width-(u.x-calloutBodyIndent), m.Body*4)
	topY := uy - m.Gap*0.6
	cardH := u.h + m.Gap*1.2
	p.Fill(ui.Rect{X: cardX, Y: topY, W: cardW, H: cardH}, accent.Alpha(calloutTintAlpha), 0)
	p.Fill(ui.Rect{X: cardX, Y: topY, W: calloutRuleWidth, H: cardH}, accent.Alpha(0.75), 0)
}

// paintChevron draws a crisp 10pt vector disclosure/fold chevron centered in r.
func paintChevron(p *ui.Painter, r ui.Rect, open bool, ink ui.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	s := min(r.W, r.H) * 0.28
	var pts [][2]float32
	if open {
		pts = [][2]float32{
			{cx - s, cy - s*0.5},
			{cx, cy + s*0.6},
			{cx + s, cy - s*0.5},
		}
	} else {
		pts = [][2]float32{
			{cx - s*0.5, cy - s},
			{cx + s*0.6, cy},
			{cx - s*0.5, cy + s},
		}
	}
	p.StrokePolyline(pts, 1.35, ink)
}

// --- KindCallout -------------------------------------------------------------

type calloutKind struct{ baseKind }

func calloutHeaderTitle(spec profile.CalloutSpec) string {
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		kind := spec.RawType
		if kind == "" {
			kind = string(spec.Tone)
		}
		title = callout.Resolve(kind, nil).Name
	}
	return strings.ToUpper(title)
}

func (calloutKind) lay(_ *layoutCache, u *unitLayout, p *present.Presentation, _ *policy.Composition, _ present.Theme, m Metrics, width float32, _ objectIn) {
	spec := profile.CalloutOf(p.Node)
	label := calloutHeaderTitle(spec)
	font := ui.Font{Family: theme.UIFontFamily, Size: calloutTitleSize, Weight: 600}
	sp := ui.Span{Text: label, Font: font.Family, Size: font.Size, Weight: font.Weight}
	lay := ui.ShapeRichTextWith([]ui.Span{sp}, font, ui.TextShape{Width: max(width-calloutBodyIndent-24, 40)})
	_, lh := lay.Size()
	h := max(lh+10, lineHeight(m, calloutTitleSize)+8)
	u.obsidian = &obsidianBlockLayout{title: lay, titleH: lh}
	u.h = h
	u.box = ui.Rect{W: width, H: h}
	u.drawn = u.box
}

func (calloutKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	spec := profile.CalloutOf(u.pres.Node)
	accent := calloutToneColor(el.Theme, spec.Tone)
	rect := ui.Rect{X: ux, Y: uy, W: u.box.W, H: u.h}
	p.Fill(rect, accent.Alpha(calloutTintAlpha), 3)
	p.Fill(ui.Rect{X: ux, Y: uy, W: calloutRuleWidth, H: u.h}, accent.Alpha(0.75), 1)
	tx := ux + calloutBodyIndent
	if spec.Foldable {
		chev := ui.Rect{X: tx, Y: uy + (u.h-disclosureChevronSize)/2, W: disclosureChevronSize, H: disclosureChevronSize}
		paintChevron(p, chev, !spec.Collapsed, accent.Alpha(0.85))
		tx += disclosureChevronSize + 6
	}
	if ob := u.obsidian; ob != nil && ob.title != nil {
		paintText(p, ob.title, tx, uy+(u.h-ob.titleH)/2, accent, el.textMoving)
	}
	return 0
}

func (calloutKind) reach(_ *Element, u *unitLayout) ui.Rect {
	if !profile.CalloutOf(u.pres.Node).Foldable {
		return ui.Rect{}
	}
	return ui.Rect{X: u.x, Y: u.y, W: u.box.W, H: u.h}
}

func (calloutKind) controls(el *Element, u *unitLayout) []control {
	if !profile.CalloutOf(u.pres.Node).Foldable {
		return nil
	}
	rect := ui.Rect{X: u.x, Y: u.y, W: u.box.W, H: u.h}
	key := controlKey{unit: u.pres.Unit, part: partCalloutToggle}
	id := u.pres.Unit
	return []control{{
		key:    key,
		rect:   rect,
		cursor: ui.CursorPointer,
		press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
			return &clickControlDrag{
				id:   key,
				rect: rect,
				last: ui.Point{X: x, Y: y},
				action: func(at time.Time) {
					el.Editor.Glance(vocab.Input{Intent: obsidian.ToggleCallout{ID: id}, At: at})
				},
			}
		},
	}}
}

// --- KindDisclosure ----------------------------------------------------------

type disclosureKind struct{ baseKind }

func (disclosureKind) lay(_ *layoutCache, u *unitLayout, p *present.Presentation, _ *policy.Composition, _ present.Theme, m Metrics, width float32, _ objectIn) {
	spec := profile.DisclosureOf(p.Node)
	label := strings.TrimSpace(spec.Summary)
	if label == "" {
		label = locales.DisclosureDetails()
	}
	font := ui.Font{Family: family(present.FontBody, m), Size: m.Body, Weight: 500}
	sp := ui.Span{Text: label, Font: font.Family, Size: font.Size, Weight: font.Weight}
	lay := ui.ShapeRichTextWith([]ui.Span{sp}, font, ui.TextShape{Width: width})
	_, lh := lay.Size()
	h := max(lh, lineHeight(m, m.Body))
	u.obsidian = &obsidianBlockLayout{title: lay, titleH: lh}
	u.h = h
	u.box = ui.Rect{W: width, H: h}
	u.drawn = u.box
}

func (disclosureKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	spec := profile.DisclosureOf(u.pres.Node)
	// Hang the 10pt chevron in the left gutter so prose alignment never shifts.
	chev := ui.Rect{
		X: ux - disclosureChevronOffset,
		Y: uy + (u.h-disclosureChevronSize)/2,
		W: disclosureChevronSize,
		H: disclosureChevronSize,
	}
	paintChevron(p, chev, spec.Open, el.Theme.Text.Muted)
	if ob := u.obsidian; ob != nil && ob.title != nil {
		paintText(p, ob.title, ux, uy+(u.h-ob.titleH)/2, el.Theme.Prose.Text, el.textMoving)
	}
	return 0
}

func (disclosureKind) reach(_ *Element, u *unitLayout) ui.Rect {
	return ui.Rect{X: u.x - disclosureChevronOffset - 4, Y: u.y, W: u.box.W + disclosureChevronOffset + 4, H: u.h}
}

func (disclosureKind) controls(el *Element, u *unitLayout) []control {
	rect := ui.Rect{X: u.x - disclosureChevronOffset - 4, Y: u.y, W: u.box.W + disclosureChevronOffset + 4, H: u.h}
	key := controlKey{unit: u.pres.Unit, part: partDisclosureToggle}
	id := u.pres.Unit
	return []control{{
		key:    key,
		rect:   rect,
		cursor: ui.CursorPointer,
		press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
			return &clickControlDrag{
				id:   key,
				rect: rect,
				last: ui.Point{X: x, Y: y},
				action: func(at time.Time) {
					el.Editor.Glance(vocab.Input{Intent: obsidian.ToggleDisclosure{ID: id}, At: at})
				},
			}
		},
	}}
}

// --- KindFrontmatter ---------------------------------------------------------

type frontmatterKind struct{ baseKind }

func frontmatterSummary(props []profile.FrontmatterProp) string {
	head := locales.PropertiesCount(len(props))
	var tags []string
	for _, prop := range props {
		if strings.EqualFold(prop.Key, "tags") || strings.EqualFold(prop.Key, "tag") {
			for _, part := range strings.Split(prop.Value, ",") {
				if t := strings.TrimSpace(part); t != "" {
					tags = append(tags, t)
				}
			}
			break
		}
	}
	if len(tags) > 3 {
		tags = tags[:3]
	}
	if len(tags) > 0 {
		return head + " · " + strings.Join(tags, ", ")
	}
	return head
}

func (el *Element) enterFrontmatterEdit(id doc.ID, at time.Time) {
	if el.editingFM == nil {
		el.editingFM = map[doc.ID]bool{}
	}
	el.editingFM[id] = true
	if sel := el.Editor.Selection(); sel.Kind != doc.SelectText || sel.Head.Pos.Node != id {
		el.Editor.Glance(vocab.Input{
			Intent: vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: id, Slot: 0, Offset: 0})},
			At:     at,
		})
	}
}

func (el *Element) handleFrontmatterKey(ev ui.InputEvent, at time.Time) bool {
	if ev.Key != ui.KeyEnter || ev.Mods != 0 {
		return false
	}
	sel := el.Editor.Selection()
	var id doc.ID
	switch sel.Kind {
	case doc.SelectText:
		id = sel.Head.Pos.Node
	case doc.SelectNode:
		id = sel.Node
	default:
		return false
	}
	if el.expandedFM == nil || !el.expandedFM[id] || (el.editingFM != nil && el.editingFM[id]) {
		return false
	}
	if n, ok := el.Editor.Engine.Snapshot().Node(id); !ok || n.Kind() != profile.KindFrontmatter {
		return false
	}
	el.enterFrontmatterEdit(id, at)
	return true
}

func (frontmatterKind) holds(u *unitLayout) int {
	if u.obsidian == nil {
		return 0
	}
	if u.obsidian.editing {
		return 2
	}
	if u.obsidian.expanded {
		return 1
	}
	return 0
}

func (frontmatterKind) step(el *Element, u *unitLayout, in *objectIn) {
	id := u.pres.Unit
	if el.editingFM != nil && el.editingFM[id] {
		sel := el.Editor.Selection()
		if sel.Kind != doc.SelectText || sel.Head.Pos.Node != id {
			delete(el.editingFM, id)
		} else {
			in.fmEditing = true
		}
	}
	if el.expandedFM != nil && el.expandedFM[id] {
		in.fmExpanded = true
	}
}

func (frontmatterKind) lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, in objectIn) {
	lc.layStack(u, p, comp, th, m, width, true)
	props := profile.FrontmatterPropsOf(p.Node)
	editing := in.fmEditing && len(u.surfaces) > 0
	expanded := in.fmExpanded || editing

	sumFont := ui.Font{Family: theme.UIFontFamily, Size: fmSummarySize, Weight: 500}
	sumSpan := ui.Span{Text: frontmatterSummary(props), Font: sumFont.Family, Size: sumFont.Size, Weight: sumFont.Weight}
	sumLay := ui.ShapeRichTextWith([]ui.Span{sumSpan}, sumFont, ui.TextShape{Width: max(width-36, 40)})
	_, sumH := sumLay.Size()

	ob := &obsidianBlockLayout{
		title:    sumLay,
		titleH:   sumH,
		expanded: expanded,
		editing:  editing,
	}

	h := fmHeaderH
	if editing && len(u.surfaces) > 0 {
		s := u.surfaces[0]
		s.shown = true
		s.x, s.y = cardPad(m), fmHeaderH+cardPad(m)*0.5
		h = s.y + s.h + cardPad(m)
	} else {
		if len(u.surfaces) > 0 {
			u.surfaces[0].shown = false
		}
		if expanded && len(props) > 0 {
			keyW := max(width*0.32-16, 48)
			valW := max(width*0.68-20, 60)
			keyFont := ui.Font{Family: theme.UIFontFamily, Size: fmSummarySize, Weight: 500}
			valFont := ui.Font{Family: theme.UIFontFamily, Size: fmSummarySize, Weight: 400}
			ob.rows = make([]fmRowLayout, len(props))
			for i, prop := range props {
				ob.rows[i] = fmRowLayout{
					keyLay: ui.ShapeRichTextWith([]ui.Span{{Text: prop.Key, Font: keyFont.Family, Size: keyFont.Size, Weight: keyFont.Weight}}, keyFont, ui.TextShape{Width: keyW}),
					valLay: ui.ShapeRichTextWith([]ui.Span{{Text: prop.Value, Font: valFont.Family, Size: valFont.Size, Weight: valFont.Weight}}, valFont, ui.TextShape{Width: valW}),
				}
			}
			h += float32(len(props))*fmRowH + 6
		}
	}

	u.obsidian = ob
	u.h = h
	u.box = ui.Rect{W: width, H: h}
	u.drawn = u.box
	u.frame = panelRadius
}

func (frontmatterKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	ob := u.obsidian
	if ob == nil {
		return 0
	}
	t := el.Theme
	card := ui.Rect{X: ux, Y: uy, W: u.box.W, H: u.h}
	p.Fill(card, t.Surface.Inset.Alpha(0.55), panelRadius)
	components.PaintRing(p, card, panelRadius, 0, t.Border.Variant)

	// 1-line 13pt sans summary header.
	chev := ui.Rect{X: ux + 10, Y: uy + (fmHeaderH-disclosureChevronSize)/2, W: disclosureChevronSize, H: disclosureChevronSize}
	paintChevron(p, chev, ob.expanded, t.Text.Muted)
	if ob.title != nil {
		paintText(p, ob.title, ux+26, uy+(fmHeaderH-ob.titleH)/2, t.Text.Muted, el.textMoving)
	}

	if ob.editing {
		return 1
	}
	if ob.expanded && len(ob.rows) > 0 {
		keyColW := u.box.W * 0.32
		ry := uy + fmHeaderH
		for _, row := range ob.rows {
			p.Line(ux+8, ry, ux+u.box.W-8, ry, 1, t.Border.Variant)
			_, kh := row.keyLay.Size()
			_, vh := row.valLay.Size()
			paintText(p, row.keyLay, ux+12, ry+(fmRowH-kh)/2, t.Text.Muted, el.textMoving)
			paintText(p, row.valLay, ux+keyColW+8, ry+(fmRowH-vh)/2, t.Prose.Text, el.textMoving)
			ry += fmRowH
		}
	}
	return 0
}

func (frontmatterKind) reach(_ *Element, u *unitLayout) ui.Rect {
	return ui.Rect{X: u.x, Y: u.y, W: u.box.W, H: u.h}
}

func (frontmatterKind) controls(el *Element, u *unitLayout) []control {
	rect := ui.Rect{X: u.x, Y: u.y, W: u.box.W, H: fmHeaderH}
	id := u.pres.Unit
	key := controlKey{unit: id, part: partFrontmatterHead}
	cs := []control{{
		key:    key,
		rect:   rect,
		cursor: ui.CursorPointer,
		press: func(x, y float32, clicks int, _ bool, _ time.Time) drag {
			return &clickControlDrag{
				id:   key,
				rect: rect,
				last: ui.Point{X: x, Y: y},
				action: func(at time.Time) {
					if clicks >= 2 {
						el.enterFrontmatterEdit(id, at)
						return
					}
					if el.editingFM != nil && el.editingFM[id] {
						delete(el.editingFM, id)
						if el.expandedFM != nil {
							el.expandedFM[id] = false
						}
						return
					}
					if el.expandedFM == nil {
						el.expandedFM = map[doc.ID]bool{}
					}
					el.expandedFM[id] = !el.expandedFM[id]
				},
			}
		},
	}}
	if u.obsidian != nil && u.obsidian.expanded && !u.obsidian.editing && u.h > fmHeaderH {
		bodyRect := ui.Rect{X: u.x, Y: u.y + fmHeaderH, W: u.box.W, H: u.h - fmHeaderH}
		bodyKey := controlKey{unit: id, part: partFrontmatterBody}
		cs = append(cs, control{
			key:    bodyKey,
			rect:   bodyRect,
			cursor: ui.CursorPointer,
			press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
				return &clickControlDrag{
					id:   bodyKey,
					rect: bodyRect,
					last: ui.Point{X: x, Y: y},
					action: func(at time.Time) {
						el.enterFrontmatterEdit(id, at)
					},
				}
			},
		})
	}
	return cs
}

// --- KindRawBlock ------------------------------------------------------------

type rawBlockKind struct{ baseKind }

func (rawBlockKind) lay(lc *layoutCache, u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, _ objectIn) {
	lc.layStack(u, p, comp, th, m, width, true)
	ob := &obsidianBlockLayout{}
	if kind := strings.TrimSpace(profile.RawBlockKindOf(p.Node)); kind != "" {
		font := ui.Font{Family: theme.UIFontFamily, Size: 11, Weight: 600}
		lay := ui.ShapeRichTextWith([]ui.Span{{Text: strings.ToUpper(kind), Font: font.Family, Size: font.Size, Weight: font.Weight}}, font, ui.TextShape{})
		ob.badge = lay
		ob.badgeW, ob.badgeH = lay.Size()
	}
	pad := cardPad(m)
	h := pad * 2
	if len(u.surfaces) > 0 {
		s := u.surfaces[0]
		s.shown = true
		s.x, s.y = pad, pad
		h = s.h + pad*2
	}
	u.obsidian = ob
	u.h = h
	u.box = ui.Rect{W: width, H: h}
	u.drawn = u.box
	u.frame = panelRadius
}

func (rawBlockKind) paint(el *Element, p *ui.Painter, u *unitLayout, ux, uy float32) float32 {
	card := ui.Rect{X: ux, Y: uy, W: u.box.W, H: u.h}
	p.Fill(card, el.Theme.Surface.Inset, panelRadius)
	components.PaintRing(p, card, panelRadius, 0, el.Theme.Border.Variant)
	if ob := u.obsidian; ob != nil && ob.badge != nil {
		paintText(p, ob.badge, ux+u.box.W-ob.badgeW-10, uy+6, el.Theme.Text.Muted.Alpha(0.75), el.textMoving)
	}
	return 0
}
