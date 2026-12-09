package page

import (
	"fmt"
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
	"github.com/caelyreth/incipit/internal/text/tags"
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

	fmSummarySize   float32 = 13
	fmHeaderH       float32 = 28
	fmRowH          float32 = 24
	fmChipFontSize  float32 = 11.5
	fmChipPadX      float32 = 6
	fmChipPadY      float32 = 2
	fmChipRadius    float32 = 4
	fmChipGapX      float32 = 5
	fmChipGapY      float32 = 4
	fmRowPadY       float32 = 4
	fmHeaderMaxTags         = 3
)

const (
	partCalloutToggle    part = "callout-toggle"
	partDisclosureToggle part = "disclosure-toggle"
	partFrontmatterHead  part = "frontmatter-toggle"
	partFrontmatterBody  part = "frontmatter-body"
	partFrontmatterTag   part = "frontmatter-tag"
)

type fmTagChipLayout struct {
	key     string
	display string
	lay     *ui.TextLayout
	textW   float32
	textH   float32
	rect    ui.Rect // unit-local rect relative to (u.x, u.y)
}

type obsidianBlockLayout struct {
	title       *ui.TextLayout
	titleW      float32
	titleH      float32
	headerChips []fmTagChipLayout
	headerMore  *ui.TextLayout
	headerMoreX float32
	headerMoreH float32
	rows        []fmRowLayout
	expanded    bool
	editing     bool
	badge       *ui.TextLayout
	badgeW      float32
	badgeH      float32
}

type fmRowLayout struct {
	keyLay *ui.TextLayout
	valLay *ui.TextLayout
	chips  []fmTagChipLayout
	y      float32
	h      float32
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

type fmTagItem struct {
	key     string
	display string
}

func isFrontmatterTagKey(key string) bool {
	return strings.EqualFold(key, "tags") || strings.EqualFold(key, "tag")
}

func frontmatterTagItemsFromValue(raw string) []fmTagItem {
	disp := tags.SplitFrontmatterDisplay(raw)
	if len(disp) == 0 {
		return nil
	}
	out := make([]fmTagItem, 0, len(disp))
	for _, d := range disp {
		if k, ok := tags.Canon(d); ok {
			out = append(out, fmTagItem{key: k, display: d})
		}
	}
	return out
}

func frontmatterTagItemsFromNode(node *doc.Node) []fmTagItem {
	if node == nil {
		return nil
	}
	keys, disp := tags.ExtractFrontmatterTags(node.Text(), string(profile.FrontmatterFormatOf(node)))
	if len(keys) == 0 {
		return nil
	}
	out := make([]fmTagItem, 0, len(keys))
	for i, k := range keys {
		d := k
		if i < len(disp) && disp[i] != "" {
			d = disp[i]
		}
		out = append(out, fmTagItem{key: k, display: d})
	}
	return out
}

func frontmatterRowTagItems(node *doc.Node, propValue string) []fmTagItem {
	if items := frontmatterTagItemsFromValue(propValue); len(items) > 0 {
		return items
	}
	if strings.TrimSpace(propValue) == "" {
		return frontmatterTagItemsFromNode(node)
	}
	return nil
}

func frontmatterAllTagItems(node *doc.Node, props []profile.FrontmatterProp) []fmTagItem {
	var out []fmTagItem
	seen := map[string]struct{}{}
	add := func(items []fmTagItem) {
		for _, it := range items {
			if _, dup := seen[it.key]; dup {
				continue
			}
			seen[it.key] = struct{}{}
			out = append(out, it)
		}
	}
	for _, prop := range props {
		if isFrontmatterTagKey(prop.Key) {
			add(frontmatterRowTagItems(node, prop.Value))
		}
	}
	if len(out) == 0 {
		add(frontmatterTagItemsFromNode(node))
	}
	return out
}

func shapeFrontmatterTagChip(item fmTagItem, maxChipW float32) fmTagChipLayout {
	label := "#" + item.display
	font := ui.Font{Family: theme.UIFontFamily, Size: fmChipFontSize, Weight: 500}
	lay := ui.ShapeRichTextWith([]ui.Span{{Text: label, Font: font.Family, Size: font.Size, Weight: font.Weight}}, font, ui.TextShape{})
	tw, th := lay.Size()
	pillW := tw + 2*fmChipPadX
	if maxChipW > 2*fmChipPadX && pillW > maxChipW {
		lay.Release()
		maxRunes := max(int((maxChipW-2*fmChipPadX)/(fmChipFontSize*0.62)), 4)
		short := middleTruncate(label, maxRunes)
		lay = ui.ShapeRichTextWith([]ui.Span{{Text: short, Font: font.Family, Size: font.Size, Weight: font.Weight}}, font, ui.TextShape{})
		tw, th = lay.Size()
		pillW = min(tw+2*fmChipPadX, maxChipW)
	}
	pillH := max(th+2*fmChipPadY, 18)
	return fmTagChipLayout{
		key:     item.key,
		display: item.display,
		lay:     lay,
		textW:   tw,
		textH:   th,
		rect:    ui.Rect{W: pillW, H: pillH},
	}
}

func frontmatterSummary(props []profile.FrontmatterProp) string {
	head := locales.PropertiesCount(len(props))
	var tagLabels []string
	for _, prop := range props {
		if isFrontmatterTagKey(prop.Key) {
			tagLabels = append(tagLabels, tags.SplitFrontmatterDisplay(prop.Value)...)
			break
		}
	}
	if len(tagLabels) > fmHeaderMaxTags {
		tagLabels = tagLabels[:fmHeaderMaxTags]
	}
	if len(tagLabels) > 0 {
		return head + " · " + strings.Join(tagLabels, ", ")
	}
	return head
}

func (el *Element) enterFrontmatterEdit(id doc.ID, at time.Time) {
	if el.ReadOnlyReader {
		return
	}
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
	if el.ReadOnlyReader || ev.Key != ui.KeyEnter || ev.Mods != 0 {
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
	allTags := frontmatterAllTagItems(p.Node, props)
	headText := locales.PropertiesCount(len(props))
	sumSpan := ui.Span{Text: headText, Font: sumFont.Family, Size: sumFont.Size, Weight: sumFont.Weight}
	sumLay := ui.ShapeRichTextWith([]ui.Span{sumSpan}, sumFont, ui.TextShape{Width: max(width-36, 40)})
	sumW, sumH := sumLay.Size()

	ob := &obsidianBlockLayout{
		title:    sumLay,
		titleW:   sumW,
		titleH:   sumH,
		expanded: expanded,
		editing:  editing,
	}

	// When collapsed at rest, render up to fmHeaderMaxTags individual clickable
	// tag chips cleanly beside the property count in the 1-line header bar.
	if !expanded && !editing && len(allTags) > 0 {
		cx := float32(26) + sumW + 10
		rightLimit := width - 10
		const moreReserve float32 = 30
		maxShow := min(len(allTags), fmHeaderMaxTags)
		for i := 0; i < maxShow; i++ {
			avail := rightLimit - cx
			if i+1 < len(allTags) {
				avail -= moreReserve
			}
			if avail < 36 {
				break
			}
			chip := shapeFrontmatterTagChip(allTags[i], avail)
			if cx+chip.rect.W > rightLimit {
				chip.lay.Release()
				break
			}
			chip.rect.X = cx
			chip.rect.Y = (fmHeaderH - chip.rect.H) / 2
			ob.headerChips = append(ob.headerChips, chip)
			cx += chip.rect.W + fmChipGapX
		}
		if hidden := len(allTags) - len(ob.headerChips); hidden > 0 && cx < rightLimit-16 {
			moreFont := ui.Font{Family: theme.UIFontFamily, Size: fmChipFontSize, Weight: 500}
			moreLay := ui.ShapeRichTextWith([]ui.Span{{
				Text:   fmt.Sprintf("+%d", hidden),
				Font:   moreFont.Family,
				Size:   moreFont.Size,
				Weight: moreFont.Weight,
			}}, moreFont, ui.TextShape{})
			_, mh := moreLay.Size()
			ob.headerMore = moreLay
			ob.headerMoreX = cx + 2
			ob.headerMoreH = mh
		}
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
			keyColW := width * 0.32
			keyW := max(keyColW-16, 48)
			valX := keyColW + 8
			valW := max(width-valX-8, 60)
			keyFont := ui.Font{Family: theme.UIFontFamily, Size: fmSummarySize, Weight: 500}
			valFont := ui.Font{Family: theme.UIFontFamily, Size: fmSummarySize, Weight: 400}
			ob.rows = make([]fmRowLayout, len(props))
			ry := fmHeaderH
			for i, prop := range props {
				row := fmRowLayout{
					keyLay: ui.ShapeRichTextWith([]ui.Span{{Text: prop.Key, Font: keyFont.Family, Size: keyFont.Size, Weight: keyFont.Weight}}, keyFont, ui.TextShape{Width: keyW}),
					y:      ry,
					h:      fmRowH,
				}
				var tagItems []fmTagItem
				if isFrontmatterTagKey(prop.Key) {
					tagItems = frontmatterRowTagItems(p.Node, prop.Value)
				}
				if len(tagItems) > 0 {
					cx := valX
					cy := ry + fmRowPadY
					lineH := float32(0)
					wrapped := false
					row.chips = make([]fmTagChipLayout, 0, len(tagItems))
					for _, item := range tagItems {
						chip := shapeFrontmatterTagChip(item, valW)
						if cx > valX && cx+chip.rect.W > valX+valW {
							cx = valX
							cy += lineH + fmChipGapY
							lineH = 0
							wrapped = true
						}
						chip.rect.X = cx
						chip.rect.Y = cy
						lineH = max(lineH, chip.rect.H)
						cx += chip.rect.W + fmChipGapX
						row.chips = append(row.chips, chip)
					}
					row.h = max(fmRowH, (cy+lineH+fmRowPadY)-ry)
					if !wrapped {
						for j := range row.chips {
							row.chips[j].rect.Y = ry + (row.h-row.chips[j].rect.H)/2
						}
					}
				} else {
					row.valLay = ui.ShapeRichTextWith([]ui.Span{{Text: prop.Value, Font: valFont.Family, Size: valFont.Size, Weight: valFont.Weight}}, valFont, ui.TextShape{Width: valW})
				}
				ob.rows[i] = row
				ry += row.h
			}
			h = ry + 6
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

	paintChip := func(chipIdx int, chip fmTagChipLayout) {
		chipKey := controlKey{unit: u.pres.Unit, part: partFrontmatterTag, at: chipIdx}
		hot := el.lit(chipKey)
		pill := ui.Rect{
			X: ux + chip.rect.X,
			Y: uy + chip.rect.Y,
			W: chip.rect.W,
			H: chip.rect.H,
		}
		fill := t.Tag.Background.Mix(t.Accent.Tint, hot)
		p.Fill(pill, fill, fmChipRadius)
		if hot > 0.01 {
			p.Stroke(pill, t.Accent.Foreground.Alpha(0.28*hot), fmChipRadius, 1)
		}
		ink := t.Tag.Foreground.Mix(t.Accent.Foreground, hot)
		if chip.lay != nil {
			paintText(p, chip.lay, pill.X+(pill.W-chip.textW)/2, pill.Y+(pill.H-chip.textH)/2, ink, el.textMoving)
		}
	}

	// 1-line 13pt sans summary header.
	chev := ui.Rect{X: ux + 10, Y: uy + (fmHeaderH-disclosureChevronSize)/2, W: disclosureChevronSize, H: disclosureChevronSize}
	paintChevron(p, chev, ob.expanded, t.Text.Muted)
	if ob.title != nil {
		paintText(p, ob.title, ux+26, uy+(fmHeaderH-ob.titleH)/2, t.Text.Muted, el.textMoving)
	}
	if !ob.expanded && !ob.editing {
		for i, chip := range ob.headerChips {
			paintChip(i, chip)
		}
		if ob.headerMore != nil {
			paintText(p, ob.headerMore, ux+ob.headerMoreX, uy+(fmHeaderH-ob.headerMoreH)/2, t.Text.Muted, el.textMoving)
		}
	}

	if ob.editing {
		return 1
	}
	if ob.expanded && len(ob.rows) > 0 {
		keyColW := u.box.W * 0.32
		chipIdx := 0
		for _, row := range ob.rows {
			ry := uy + row.y
			p.Line(ux+8, ry, ux+u.box.W-8, ry, 1, t.Border.Variant)
			if row.keyLay != nil {
				_, kh := row.keyLay.Size()
				paintText(p, row.keyLay, ux+12, ry+(fmRowH-kh)/2, t.Text.Muted, el.textMoving)
			}
			if len(row.chips) > 0 {
				for _, chip := range row.chips {
					paintChip(chipIdx, chip)
					chipIdx++
				}
			} else if row.valLay != nil {
				_, vh := row.valLay.Size()
				paintText(p, row.valLay, ux+keyColW+8, ry+(fmRowH-vh)/2, t.Prose.Text, el.textMoving)
			}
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
					if clicks >= 2 && !el.ReadOnlyReader {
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
	ob := u.obsidian
	if ob == nil || ob.editing {
		return cs
	}
	if ob.expanded && u.h > fmHeaderH && !el.ReadOnlyReader {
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

	addChipControl := func(chipIdx int, chip fmTagChipLayout) {
		chipRect := ui.Rect{
			X: u.x + chip.rect.X,
			Y: u.y + chip.rect.Y,
			W: chip.rect.W,
			H: chip.rect.H,
		}
		chipKey := controlKey{unit: id, part: partFrontmatterTag, at: chipIdx}
		tagKey := chip.key
		cs = append(cs, control{
			key:        chipKey,
			rect:       chipRect,
			cursor:     ui.CursorPointer,
			acceptsAlt: true,
			press: func(x, y float32, _ int, _ bool, _ time.Time) drag {
				addToQuery := el.hoverMods&ui.Alt != 0
				return &clickControlDrag{
					id:   chipKey,
					rect: chipRect,
					last: ui.Point{X: x, Y: y},
					action: func(time.Time) {
						if el.OnTagClick != nil {
							el.OnTagClick(tagKey, addToQuery)
						}
					},
				}
			},
		})
	}

	if !ob.expanded {
		for i, chip := range ob.headerChips {
			addChipControl(i, chip)
		}
	} else {
		chipIdx := 0
		for _, row := range ob.rows {
			for _, chip := range row.chips {
				addChipControl(chipIdx, chip)
				chipIdx++
			}
		}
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
