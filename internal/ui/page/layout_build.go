package page

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func keyMetrics(p *present.Presentation, m Metrics) Metrics {
	if !p.Object || !kindOf(p).margins() {
		m.Reach = 0
	}
	// Only a figure reads the window's height: resizing the window lays
	// out again no text.
	if p.Node == nil || p.Node.Kind() != profile.Figure {
		m.Window = 0
	}
	// Only top-level prose paragraphs read ParagraphIndent.
	if p.Object || p.Kind != profile.Paragraph || p.Group != vocab.GroupText ||
		p.Context.Quotes > 0 || p.Context.Depth > 0 || p.Context.Indent > 0 || p.Context.Marker != nil || p.Callout > 0 {
		m.ParagraphIndent = false
	}
	// Only fenced code blocks read CodeLineNumbers.
	if p.Object || (p.Group != profile.GroupCode && (p.Node == nil || p.Node.Kind() != profile.Code)) {
		m.CodeLineNumbers = false
	}
	return m
}

// shouldIndentParagraph reports whether surface s of unit p is a normal prose
// paragraph eligible for 2em first-line auto-indent (excluding headings, lists,
// quotes, callouts, disclosures, tables, code, math, frontmatter, source mode,
// and image-only or embed-only paragraphs).
func shouldIndentParagraph(p *present.Presentation, s present.Surface, snap *doc.Snapshot, panel bool) bool {
	if p == nil || p.Object || panel || s.Card || s.Flow.Literal {
		return false
	}
	if p.Kind != profile.Paragraph || p.Group != vocab.GroupText {
		return false
	}
	if p.Context.Quotes > 0 || p.Context.Depth > 0 || p.Context.Indent > 0 || p.Context.Marker != nil || p.Callout > 0 {
		return false
	}
	if snap != nil {
		for _, anc := range doc.Ancestors(snap, p.Unit) {
			if n, ok := snap.Node(anc); ok {
				switch n.Kind() {
				case profile.KindCallout, profile.KindDisclosure, profile.Quote, profile.List, profile.Item, profile.Table:
					return false
				}
			}
		}
	}
	hasNonSpaceText := false
	hasBox := false
	var plain strings.Builder
	for _, it := range s.Flow.Items {
		switch it.Kind {
		case present.TextRun:
			plain.WriteString(it.Text)
			if strings.TrimSpace(it.Text) != "" {
				hasNonSpaceText = true
			}
		case present.BoxItem:
			hasBox = true
		}
	}
	if hasBox && !hasNonSpaceText {
		return false
	}
	trimmed := strings.TrimSpace(plain.String())
	if trimmed != "" && !hasBox && isImageOrEmbedOnly(trimmed) {
		return false
	}
	return true
}

// isImageOrEmbedOnly reports whether trimmed contains solely a single image or
// embed token (![[...]], ![alt](dest), or <img ...>) with no surrounding or
// trailing non-whitespace prose.
func isImageOrEmbedOnly(s string) bool {
	if s == "" || strings.Contains(s, "\n") {
		return false
	}
	// Wiki-embed: ![[target]]
	if strings.HasPrefix(s, "![[") {
		end := strings.Index(s[3:], "]]")
		return end > 0 && 3+end+2 == len(s)
	}
	// Markdown image: ![alt](dest)
	if strings.HasPrefix(s, "![") {
		i := 2
		depth := 1
		for i < len(s) && depth > 0 {
			if s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			switch s[i] {
			case '[':
				depth++
			case ']':
				depth--
			}
			i++
		}
		if depth != 0 || i >= len(s) || s[i] != '(' {
			return false
		}
		i++
		parenDepth := 1
		var quote byte
		for i < len(s) && parenDepth > 0 {
			if s[i] == '\\' && i+1 < len(s) {
				i += 2
				continue
			}
			if quote != 0 {
				if s[i] == quote {
					quote = 0
				}
				i++
				continue
			}
			switch s[i] {
			case '"', '\'':
				quote = s[i]
			case '(':
				parenDepth++
			case ')':
				parenDepth--
			}
			i++
		}
		return parenDepth == 0 && i == len(s)
	}
	// HTML image: <img ...>
	if len(s) >= 5 && strings.EqualFold(s[:4], "<img") {
		c := s[4]
		if c != ' ' && c != '\t' && c != '/' && c != '>' {
			return false
		}
		i := 4
		var quote byte
		for i < len(s) {
			if quote != 0 {
				if s[i] == quote {
					quote = 0
				}
				i++
				continue
			}
			switch s[i] {
			case '"', '\'':
				quote = s[i]
			case '>':
				return i+1 == len(s)
			}
			i++
		}
	}
	return false
}

// sweepSketches is how many builds go by between lettings go of the
// sketches of units no longer in the page.
const sweepSketches = 64

// activeFloat tracks a floated figure's exclusion zone in page-space X/Y during layoutCache.build.
type activeFloat struct {
	active   bool
	side     profile.FloatMode
	figLeft  float32
	figRight float32
	gap      float32
	top      float32
	bottom   float32
}

// canWrapBesideFloat reports whether p is an eligible prose sibling that wraps
// beside an active floated figure rather than clearing below it.
func canWrapBesideFloat(p *present.Presentation, th present.Theme) bool {
	if p == nil || p.Object || p.Callout > 0 {
		return false
	}
	switch p.Kind {
	case profile.Paragraph, profile.Item, profile.Quote:
		return !th.Resolve([]vocab.Group{p.Group}).Panel
	}
	return false
}

// build lays the presentations out. Units whose presentation, metrics and
// composition are unchanged keep their shaped text.
//
// hint, when given, is the layout before, unit for unit: a sketch standing
// where it stood there is taken from it rather than looked up.
func (lc *layoutCache) build(pres []*present.Presentation, hint []*unitLayout, deco present.Decorations, th present.Theme, m Metrics, ins map[doc.ID]objectIn, sel doc.Selection, snap *doc.Snapshot) *pageLayout {
	lc.sugg, lc.sel, lc.snap = deco.Suggestion, sel, snap
	defer func() { lc.sugg, lc.sel, lc.snap = nil, doc.Selection{}, nil }()
	pl := &pageLayout{
		slots:    map[doc.SlotRef]*unitLayout{},
		gaps:     map[doc.Caret]place{},
		unitByID: make(map[doc.ID]*unitLayout, len(pres)),
	}
	lc.gen++
	if from := (sketchedAt{m, lc.themeID}); lc.sketchedAt != from {
		// Sketches are placed again at the measures and theme they are
		// drawn at now, and the gaps between units resolved again.
		lc.sketchedAt = from
		clear(lc.sketches)
		clear(lc.gapOf)
	}
	y := float32(0)
	var prev *present.Presentation
	var af activeFloat
	justFloated := false
	pl.units = make([]*unitLayout, 0, len(pres))
	for i, p := range pres {
		if p == nil {
			continue
		}
		if p.Sketch && !af.active && i < len(hint) && hint[i].sketch && hint[i].pres == p && lc.sketchedAt == hint[i].placedAt {
			// A sketch as it was: only its place is new.
			u := hint[i]
			u.gen = lc.gen
			if prev != nil {
				if u.gapFrom[0] != prev {
					u.gap, u.gapFrom = lc.gapBetween(prev, p, th), [2]*present.Presentation{prev, p}
				}
				y += m.Gap * u.gap
			}
			prev = p
			u.y, u.top = y, y
			y += u.h
			pl.units = append(pl.units, u)
			pl.unitByID[p.Unit] = u
			continue
		}
		var caretGhosts caretGhostKey
		if !m.ReadOnlyReader {
			caretGhosts = caretGhostKeyOf(p, sel, snap)
		}
		key := layoutKey{pres: p, metrics: keyMetrics(p, m), theme: lc.themeID, caretGhosts: caretGhosts, in: objectIn{span: -1}}
		if in, ok := ins[p.Unit]; ok {
			key.in = in
		}
		gap := float32(0)
		gapH := float32(0)
		if prev != nil && !justFloated {
			gap = lc.gapBetween(prev, p, th)
			g := gap
			if key.in.size != 0 {
				g = key.in.gap
			}
			gapH = m.Gap * g
		}
		if af.active {
			if !canWrapBesideFloat(p, th) {
				y = max(y+gapH, af.bottom)
				gapH = 0
				af.active = false
				justFloated = false
			} else if y+gapH >= af.bottom {
				af.active = false
				justFloated = false
			} else {
				blockLeft := indentOf(p.Context, m) + float32(p.Callout)*calloutBodyIndent
				blockRight := m.Width
				var shift, rem float32
				if af.side == profile.FloatLeft {
					exclLeft := af.figRight + af.gap
					visualLeft := blockLeft
					if p.Context.Quotes > 0 {
						if barLeft := listIndent(p.Context.Indent, m); barLeft >= af.figLeft {
							visualLeft = barLeft
						}
					}
					if exclLeft > visualLeft {
						shift = exclLeft - visualLeft
					}
					rem = blockRight - (blockLeft + shift)
				} else {
					rem = (af.figLeft - af.gap) - blockLeft
				}
				if rem < figureFloatMinText {
					y = max(y+gapH, af.bottom)
					gapH = 0
					af.active = false
					justFloated = false
				} else {
					key.in.wrapShift = shift
					key.in.wrapWidth = rem
				}
			}
		}
		if p.Node != nil && p.Node.Kind() == profile.Figure && lc.pictures != nil {
			shape := profile.ShapeOf(p.Node)
			if bw, bh, ok := lc.pictures.Size(shape.Media); ok &&
				shape.Width > 0 && shape.Height > 0 && bw != bh && shape.Width != shape.Height &&
				(bw > bh) != (shape.Width > shape.Height) {
				key.in.picW, key.in.picH = shape.Height, shape.Width
			}
		}
		if c := deco.Composition; c != nil && holdsSlot(p, c.At.Ref()) {
			key.comp = fmt.Sprintf("%v|%s|%v", c.At, c.Text, c.Selected)
		}
		if s := deco.Suggestion; s != nil && deco.Composition == nil && holdsSlot(p, s.At.Ref()) {
			key.sugg = fmt.Sprintf("%v|%s", s.At, s.Text)
		}
		size := float32(0)
		if !p.Object && len(p.Surfaces) > 0 {
			size = th.Resolve([]vocab.Group{p.Surfaces[0].Group}).Size
		}
		u, ok := lc.units[p.Unit]
		switch {
		case p.Sketch:
			u = lc.sketchOf(p, th, m)
		case !ok || u.key != key:
			if ok && size != 0 && u.size != 0 && size != u.size {
				lc.resizedFrom(p.Unit, u)
			}
			lm := m
			if key.in.size != 0 && size != 0 {
				lm.Body = m.Body * key.in.size / size
			}
			u = lc.layUnit(p, deco.Composition, th, lm, key.in)
			if u.drawn == (ui.Rect{}) {
				u.drawn = u.box
			}
			u.key, u.size = key, size
			lc.units[p.Unit] = u
			lc.measured[p.Unit] = measured{node: p.Node, metrics: key.metrics, theme: lc.themeID, h: u.h, shape: shapeOf(u)}
			delete(lc.estimates, p.Unit)
			if _, was := lc.sketches[p.Unit]; was {
				if pl.unsketched == nil {
					pl.unsketched = map[doc.ID]bool{}
				}
				pl.unsketched[p.Unit] = true
				delete(lc.sketches, p.Unit)
			}
		}
		u.gen = lc.gen
		u.gap, u.gapFrom = gap, [2]*present.Presentation{prev, p}
		y += gapH
		prev = p
		u.y, u.top, u.shown, u.fade = y, y, u.h, 1
		if !u.sketch && u.floated != profile.FloatNone {
			figLeft := u.x + u.box.X
			af = activeFloat{
				active:   true,
				side:     u.floated,
				figLeft:  figLeft,
				figRight: figLeft + u.box.W,
				gap:      u.floatHSpace,
				top:      y,
				bottom:   y + u.h + u.floatVSpace,
			}
			justFloated = true
		} else {
			y += u.h
			justFloated = false
		}
		// Index the unit's slots, and its gaps in page order: a gap two
		// objects share is the first's.
		for i, sf := range p.Surfaces {
			if i < len(u.surfaces) {
				pl.slots[sf.Flow.Slot] = u
			}
		}
		for _, g := range u.gaps {
			if g == nil {
				continue
			}
			if _, dup := pl.gaps[g.caret()]; !dup {
				pl.gaps[g.caret()] = place{unit: u, stop: g}
			}
		}
		pl.units = append(pl.units, u)
		pl.unitByID[p.Unit] = u
	}
	if af.active {
		y = max(y, af.bottom)
	}
	for _, u := range pl.units {
		if st, ok := edgeStop(u, false); ok {
			pl.first = st.stop
			break
		}
	}
	for i := len(pl.units) - 1; i >= 0; i-- {
		if st, ok := edgeStop(pl.units[i], true); ok {
			pl.last = st.stop
			break
		}
	}
	pl.height, pl.rest = y, y
	pl.updateBounds()
	for id, u := range lc.units {
		if u.gen != lc.gen {
			releaseUnitLayouts(u)
			delete(lc.units, id)
		}
	}
	if lc.gen%sweepSketches == 0 {
		// Sketches of units gone are let go now and then, not at every
		// build: a long page holds thousands.
		for id, u := range lc.sketches {
			if u.gen != lc.gen {
				delete(lc.sketches, id)
			}
		}
	}
	if len(lc.measured) > len(lc.units)+len(lc.sketches) {
		for id := range lc.measured {
			if lc.units[id] == nil && lc.sketches[id] == nil {
				delete(lc.measured, id)
				delete(lc.estimates, id)
			}
		}
	}
	return pl
}

// sketchedAt is what sketches were placed at: the measures and theme.
type sketchedAt struct {
	m     Metrics
	theme uintptr
}

// gapKey is what the gap between two units is resolved from.
type gapKey struct {
	above, below vocab.Group
	marked       bool
}

// gapBetween is gapBetween as the cache resolved it last for the same
// looks, at the theme sketches were placed at.
func (lc *layoutCache) gapBetween(above, p *present.Presentation, th present.Theme) float32 {
	k := gapKey{above.Group, p.Group, p.Context.Marker != nil}
	if g, ok := lc.gapOf[k]; ok {
		return g
	}
	g := gapBetween(above, p, th)
	lc.gapOf[k] = g
	return g
}

// sketchOf is the layout of a unit sketched far from the window: only its
// place, at its height as last laid out or an estimate (window.go). It is
// the one last made while its stand-in is the same and the unit was not
// laid out since, at the same measures and theme.
func (lc *layoutCache) sketchOf(p *present.Presentation, th present.Theme, m Metrics) *unitLayout {
	if u, ok := lc.sketches[p.Unit]; ok && u.pres == p {
		return u
	}
	h, _ := lc.heightOf(p, th, m)
	shape := -1
	if ms, ok := lc.measured[p.Unit]; ok && ms.node == p.Node {
		shape = ms.shape
	}
	u := &unitLayout{pres: p, sketch: true, shape: shape, x: indentOf(p.Context, m) + float32(p.Callout)*calloutBodyIndent, h: h, shown: h, fade: 1, placedAt: lc.sketchedAt}
	lc.sketches[p.Unit] = u
	return u
}

type surfStop struct {
	surface *surfaceLayout
	stop    *stopAt
}

// orderedStops are a unit's stops in the presentation's order, which puts
// a card's stops inside its box and an object's gaps around its surfaces.
func orderedStops(u *unitLayout) []surfStop {
	var out []surfStop
	next := make([]int, len(u.surfaces))
	for _, st := range u.pres.Stops {
		if st.Surface < 0 {
			for _, g := range u.gaps {
				if g != nil && g.caret() == st.Caret {
					out = append(out, surfStop{nil, g})
				}
			}
			continue
		}
		if int(st.Surface) >= len(u.surfaces) {
			continue
		}
		s := u.surfaces[st.Surface]
		i := next[st.Surface]
		if i < len(s.stops) && s.stops[i].caret() == st.Caret {
			out = append(out, surfStop{s, &s.stops[i]})
			next[st.Surface]++
		}
	}
	return out
}

// edgeStop is the first of orderedStops, or the last, found without the
// others: the first stop, from that edge, that its surface holds at its own
// edge.
func edgeStop(u *unitLayout, last bool) (surfStop, bool) {
	stops := u.pres.Stops
	for k := range stops {
		st := stops[k]
		if last {
			st = stops[len(stops)-1-k]
		}
		if st.Surface < 0 {
			for j := range u.gaps {
				g := u.gaps[j]
				if last {
					g = u.gaps[len(u.gaps)-1-j]
				}
				if g != nil && g.caret() == st.Caret {
					return surfStop{nil, g}, true
				}
			}
			continue
		}
		if int(st.Surface) >= len(u.surfaces) {
			continue
		}
		s := u.surfaces[st.Surface]
		i := 0
		if last {
			i = len(s.stops) - 1
		}
		if i >= 0 && i < len(s.stops) && s.stops[i].caret() == st.Caret {
			return surfStop{s, &s.stops[i]}, true
		}
	}
	return surfStop{}, false
}

// gapBetween is the room between two units, in gaps: the larger of what
// the upper keeps after it and the lower before it, its group's, or tight
// under the one before for a unit carrying an item's marker.
func gapBetween(above, p *present.Presentation, th present.Theme) float32 {
	before := float32(1)
	if st := th.Resolve([]vocab.Group{p.Group}); st.Set&present.SetSpace != 0 {
		before = st.Space
	} else if p.Context.Marker != nil {
		before = 0.35
	}
	if st := th.Resolve([]vocab.Group{above.Group}); st.Set&present.SetAfter != 0 {
		return max(before, st.After)
	}
	return before
}

// holdsSlot reports whether a presentation shows a slot.
func holdsSlot(p *present.Presentation, ref doc.SlotRef) bool {
	for _, s := range p.Surfaces {
		if s.Flow.Slot == ref {
			return true
		}
	}
	return false
}

func lineHeight(m Metrics, size float32) float32 {
	return float32(math.Round(float64(size * m.Spacing)))
}

// listIndent is how far list levels of nesting indent: the first its own
// short step, each deeper one a full one.
func listIndent(levels int, m Metrics) float32 {
	if levels <= 0 {
		return 0
	}
	return m.ListIndent + float32(levels-1)*m.Indent
}

// indentOf is how far a unit in c stands in from the column: its lists'
// indentation and a step for each quote.
func indentOf(c present.Context, m Metrics) float32 {
	return listIndent(c.Indent, m) + float32(c.Quotes)*m.Indent
}

// layUnit shapes a unit's surfaces, an object's as in asks.
func (lc *layoutCache) layUnit(p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, in objectIn) *unitLayout {
	u := &unitLayout{pres: p}
	indent := indentOf(p.Context, m) + float32(p.Callout)*calloutBodyIndent
	u.x = indent + in.wrapShift
	width := max(m.Width-indent, m.Body*4)
	if in.wrapWidth > 0 {
		width = in.wrapWidth
	}
	if p.Object || p.Kind == profile.KindCallout || p.Kind == profile.KindDisclosure {
		for i, st := range p.Stops {
			if st.Surface < 0 {
				side := 0
				if p.Gap != nil && st.Caret.Pos != *p.Gap {
					side = 1
				}
				u.gaps[side] = &stopAt{pres: p, i: int32(i)}
			}
		}
		// Its kind's renderer lays it out; the text it holds is its
		// surfaces.
		u.kind = kindOf(p)
		u.kind.lay(lc, u, p, comp, th, m, width, in)
		return u
	}
	lc.layStack(u, p, comp, th, m, width, th.Resolve([]vocab.Group{p.Group}).Panel)
	if p.Group == profile.GroupCode || (p.Node != nil && p.Node.Kind() == profile.Code) {
		if p.Node != nil {
			langName := profile.CodeLanguage(profile.CodeInfo(p.Node))
			if idx := strings.IndexByte(langName, '{'); idx >= 0 {
				langName = langName[:idx]
			}
			u.codeLang = langName
		}
		for _, s := range u.surfaces {
			if s.codeHasFocus || s.codeHasUnfocused {
				u.codeCurated = true
			}
			if s.codeHasHighlight {
				u.codeHasHighlight = true
			}
		}
	}
	return u
}

// layStack lays out u's surfaces one under another: its main text, then
// each open card under it, fitted to its text under its formula; a closed
// card takes no room. With panel, every surface but a card stands inset on
// a panel, as a math block's source does.
func (lc *layoutCache) layStack(u *unitLayout, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, width float32, panel bool) {
	isCode := !p.Object && (p.Group == profile.GroupCode || (p.Node != nil && p.Node.Kind() == profile.Code))
	lineNos := isCode && codeLineNumbersEnabled(p, m.CodeLineNumbers)
	rightInset := float32(0)
	if panel && !p.Object {
		rightInset = panelInset(m) * panelAcross
	}
	for i, s := range p.Surfaces {
		w := width
		switch {
		case panel && !p.Object && !s.Card:
			w = width - 2*rightInset
		case s.Card || panel:
			w = width - 2*cardPad(m)
		}
		var formulaNode *doc.Node
		if s.Card {
			formulaNode = inlineFormulaNode(u, s.Anchor)
			if formulaNode != nil {
				w = max(w-cardPillRoom(m), m.Body*4)
			}
		}
		shape := ui.TextShape{Width: w}
		// A text unit on a panel, as a code block, keeps its lines whole:
		// they run past the panel, which scrolls across them.
		unwrapped := panel && !p.Object && !s.Card
		if unwrapped {
			shape.Width = 0
		}
		if m.ParagraphIndent && !unwrapped && shouldIndentParagraph(p, s, lc.snap, panel) {
			shape.Indent = 2 * m.Body
		}
		sl := lc.laySurface(i, s, p, comp, th, m, shape)
		sl.panel = panel && !s.Card
		if unwrapped {
			var gutterW float32
			if lineNos && i == 0 {
				firstLine, lastLine := codeFenceLineBounds(sl)
				codeLineCount := max(1, lastLine-firstLine)
				digits := max(2, len(strconv.Itoa(codeLineCount)))
				fontSize := sl.fontSize
				if fontSize <= 0 {
					fontSize = m.Body * 0.9
				}
				monoCharW := monoDigitWidth(fontSize * codeLineNumScale)
				if monoCharW <= 0 {
					monoCharW = fontSize * codeLineNumScale * 0.6
				}
				gutterW = float32(digits)*monoCharW + codeGutterPad
			}
			sl.rightInset = rightInset
			sl.gutterW = gutterW
			sl.left = rightInset + gutterW
			sl.w = max(width-(sl.left+rightInset), 0)
			for _, l := range sl.layout.Lines() {
				u.across = max(u.across, l.Rect.X+l.Rect.W-sl.w)
			}
		}
		if formulaNode != nil {
			sl.cardFormula = formulaNode.ID()
			sl.cardDialect = profile.MathDialectOf(formulaNode)
		}
		u.surfaces = append(u.surfaces, sl)
	}
	y := float32(0)
	// A text unit on a panel, as a code block, stands inset on it, the
	// panel as wide as the column. Fenced code blocks reserve a compact top
	// header clearance so line 1 never overlaps the top-right language pill,
	// hover ↗ IDE button, or active sync status pill.
	inset := float32(0)
	topInset := float32(0)
	if panel && !p.Object {
		inset = panelInset(m)
		topInset = inset
		if isCode {
			topInset = max(inset, codePanelTopInset)
		}
		y = topInset
	}
	for _, s := range u.surfaces {
		if s.card {
			if !s.shown {
				continue
			}
			reserve := float32(0)
			if s.cardFormula != 0 {
				reserve = cardPillRoom(m)
			}
			fitCard(s, u.surfaces[0], m, width, reserve)
			y += cardPad(m) / 2
			s.y = y + cardPad(m)/2
			y += s.h + cardPad(m)*1.5
			continue
		}
		if panel && !p.Object {
			if s.rightInset <= 0 {
				s.rightInset = rightInset
			}
			if s.left <= 0 {
				s.left = s.rightInset + s.gutterW
			}
			s.x, s.y, s.inset, s.topInset = s.left, y, inset, topInset
		} else {
			s.x, s.y, s.inset, s.topInset, s.left, s.rightInset = 0, y, 0, 0, 0, 0
		}
		y += s.h
	}
	u.h = y + inset
	if len(u.surfaces) > 0 && panel && !p.Object && (u.surfaces[0].gutterW > 0 || u.across > 0) {
		// What it shows is its panel's inside (right of any line-number gutter),
		// the panel standing whole around it.
		s0 := u.surfaces[0]
		u.view = ui.Rect{X: s0.left, W: s0.w, H: u.h}
	}
}

const (
	codeLineNumScale = float32(0.85)
	codeGutterPad    = float32(18) // 8 DIP left + 10 DIP right
)

// codeFenceLineNosOverride parses optional {linenos} / {nolinenos} overrides
// from a fenced code block's info string.
func codeFenceLineNosOverride(info string) (override, enabled bool) {
	for {
		open := strings.IndexByte(info, '{')
		if open < 0 {
			return override, enabled
		}
		rest := info[open+1:]
		closeIdx := strings.IndexByte(rest, '}')
		if closeIdx < 0 {
			return override, enabled
		}
		body := rest[:closeIdx]
		info = rest[closeIdx+1:]
		for _, tok := range strings.FieldsFunc(body, func(r rune) bool {
			return r == ',' || r == ' ' || r == '\t'
		}) {
			switch strings.ToLower(tok) {
			case "linenos":
				override, enabled = true, true
			case "nolinenos":
				override, enabled = true, false
			}
		}
	}
}

// codeLineNumbersEnabled reports whether line numbers should render for code
// presentation p given the global CodeLineNumbers setting.
func codeLineNumbersEnabled(p *present.Presentation, defaultOn bool) bool {
	if p == nil || p.Object {
		return false
	}
	if p.Group != profile.GroupCode && (p.Node == nil || p.Node.Kind() != profile.Code) {
		return false
	}
	if p.Node != nil {
		if override, enabled := codeFenceLineNosOverride(profile.CodeInfo(p.Node)); override {
			return enabled
		}
	}
	return defaultOn
}

// codeFenceLineBounds returns [first, last) line indices in s.layout.Lines()
// that belong to real code content, excluding leading/trailing fence segGhost
// lines (works identically whether notation is shown or hidden).
func codeFenceLineBounds(s *surfaceLayout) (first, last int) {
	if s == nil || s.layout == nil {
		return 0, 0
	}
	lines := s.layout.Lines()
	first, last = 0, len(lines)
	if last == 0 {
		return 0, 0
	}
	for _, sg := range s.segs {
		if sg.u0 >= sg.u1 {
			continue
		}
		if sg.kind == segGhost && sg.from == 0 && strings.HasSuffix(sg.text, "\n") {
			first++
			break
		}
		if sg.kind != segGhost && sg.kind != segComposition {
			break
		}
	}
	for i := len(s.segs) - 1; i >= 0; i-- {
		sg := s.segs[i]
		if sg.u0 >= sg.u1 {
			continue
		}
		if sg.kind == segGhost && strings.HasPrefix(sg.text, "\n") {
			if last > first {
				last--
			}
			break
		}
		if sg.kind != segGhost && sg.kind != segComposition {
			break
		}
	}
	return first, last
}

// monoDigitWidth measures the advance width of one tabular monospace digit at size.
func monoDigitWidth(size float32) float32 {
	if size <= 0 {
		return 0
	}
	sp := ui.Span{Text: "0", Font: theme.MonoFontFamily, Size: size}
	lay := ui.ShapeRichTextWith([]ui.Span{sp}, ui.Font{Family: theme.MonoFontFamily, Size: size}, ui.TextShape{})
	w, _ := lay.Size()
	lay.Release()
	return w
}

// panelInset is how far a text unit's text stands in from the panel it
// stands on, above and below; across it stands panelAcross times as far.
func panelInset(m Metrics) float32 { return m.Body * 0.55 }

// codePanelTopInset reserves vertical clearance above line 1 of fenced code
// panels for the top-right language pill, hover ↗ IDE button, and active IDE
// sync pill (which span y = 6..28 DIP from the panel top).
const codePanelTopInset = float32(30)

const panelAcross = 1.6

// cardMin is the least a card's text is given, in body sizes.
const cardMin = 8

// fitCard sizes an open card to its text, with room to type on and any
// trailing pill room, and puts it under its box, kept inside the column
// (§14.1's card host).
func fitCard(s, main *surfaceLayout, m Metrics, width, reserve float32) {
	natural := float32(0)
	for _, l := range s.layout.Lines() {
		natural = max(natural, l.Rect.W)
	}
	s.w = min(max(natural+m.Body+reserve, m.Body*cardMin), width-2*cardPad(m))
	x := cardPad(m)
	for i, sg := range main.segs {
		if sg.kind == segBox && sg.node != nil && sg.node.ID() == s.anchor {
			if r, ok := main.objectRect(i); ok {
				x = main.x + r.X
			}
			break
		}
	}
	s.x = max(min(x, width-s.w-cardPad(m)), cardPad(m))
}

// boxPad is the room either side of a box's text.
const boxPad = 3

func cardPad(m Metrics) float32 { return m.Body * 0.6 }

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// laySurface shapes one surface's flow as shape sets it, and maps its
// stops.
func (lc *layoutCache) laySurface(index int, s present.Surface, p *present.Presentation, comp *policy.Composition, th present.Theme, m Metrics, shape ui.TextShape) *surfaceLayout {
	sl := &surfaceLayout{index: index, card: s.Card, unit: p.Unit, anchor: s.Anchor, slot: s.Flow.Slot, w: shape.Width, open: s.Open, shown: s.Open}
	base := th.Resolve([]vocab.Group{s.Group})
	var spans []ui.Span
	var text strings.Builder
	var hlDecos, codeDecos, otherDecos []decoSpec
	inlineCodeGroups := []vocab.Group{profile.GroupCodeMark}
	inlineCodeHash := groupsHash(inlineCodeGroups)
	highlightGroups := []vocab.Group{present.GroupHighlight}
	highlightHash := groupsHash(highlightGroups)
	u := 0
	add := func(sg seg, sp ui.Span, st present.Style, groups []vocab.Group) {
		sg.u0 = u
		u += utf16Len(sp.Text)
		sg.u1 = u
		if sg.groups == nil {
			sg.groups = groups
		}
		for _, g := range sg.groups {
			switch g {
			case profile.GroupCodeFocus:
				sl.codeHasFocus = true
			case profile.GroupCodeUnfocused:
				sl.codeHasUnfocused = true
			case profile.GroupCodeFocusComment:
				sl.codeHasFocusComment = true
			case profile.GroupCodeHighlight:
				sl.codeHasHighlight = true
			}
		}
		if hasDecoStyle(st) && sg.u1 > sg.u0 {
			rg := ui.TextInputRange{Start: sg.u0, End: sg.u1}
			isCode := hasGroup(groups, profile.GroupCodeMark)
			isHL := hasGroup(groups, present.GroupHighlight)
			if isHL {
				if n := len(hlDecos); n > 0 && hlDecos[n-1].rg.End == rg.Start {
					hlDecos[n-1].rg.End = rg.End
				} else {
					hlDecos = append(hlDecos, decoSpec{
						rg:        rg,
						groups:    highlightGroups,
						hash:      highlightHash,
						highlight: true,
					})
				}
			}
			if isCode {
				if n := len(codeDecos); n > 0 && codeDecos[n-1].rg.End == rg.Start && codeDecos[n-1].highlight == isHL {
					codeDecos[n-1].rg.End = rg.End
				} else {
					codeDecos = append(codeDecos, decoSpec{
						rg:         rg,
						groups:     inlineCodeGroups,
						hash:       inlineCodeHash,
						inlineCode: true,
						highlight:  isHL,
					})
				}
			}
			if !isCode && !isHL {
				if n := len(otherDecos); n > 0 && otherDecos[n-1].rg.End == rg.Start && slices.Equal(otherDecos[n-1].groups, groups) {
					otherDecos[n-1].rg.End = rg.End
				} else {
					otherDecos = append(otherDecos, decoSpec{
						rg:       rg,
						groups:   groups,
						hash:     groupsHash(groups),
						wavyMark: hasGroup(groups, profile.GroupWavy),
					})
				}
			} else {
				rest := make([]vocab.Group, 0, len(groups))
				for _, g := range groups {
					if g == profile.GroupCodeMark || g == present.GroupHighlight {
						continue
					}
					// Never paint spelling/grammar squiggles on inline code spans.
					if isCode && (g == profile.GroupMisspelled || g == profile.GroupGrammar) {
						continue
					}
					rest = append(rest, g)
				}
				if hasDecoStyle(resolveGroups(th, rest)) {
					if n := len(otherDecos); n > 0 && otherDecos[n-1].rg.End == rg.Start && slices.Equal(otherDecos[n-1].groups, rest) {
						otherDecos[n-1].rg.End = rg.End
					} else {
						otherDecos = append(otherDecos, decoSpec{
							rg:       rg,
							groups:   rest,
							hash:     groupsHash(rest),
							wavyMark: hasGroup(rest, profile.GroupWavy),
						})
					}
				}
			}
		}
		sl.segs = append(sl.segs, sg)
		spans = append(spans, sp)
		text.WriteString(sp.Text)
	}
	// The composition stands where the caret at its stop is drawn: a
	// ghost at its offset holding the stop, its edges included, holds it,
	// before the ghost, among its glyphs or after it; else it stands in
	// the text at its offset.
	compAt, compStop, compGhost := -1, 0, false
	if comp != nil && comp.At.Ref() == s.Flow.Slot {
		compAt, compStop = comp.At.Offset, comp.At.Stop
		for _, it := range s.Flow.Items {
			if it.Kind == present.GhostItem && it.From == compAt && it.StopFrom <= compStop && compStop <= it.StopTo {
				compGhost = true
				break
			}
		}
	}
	addComp := func(groups []vocab.Group) {
		if compAt < 0 {
			return
		}
		compGroups := append(slices.Clone(groups), vocab.GroupComposition)
		cs := th.Resolve(compGroups)
		start := u
		add(seg{kind: segComposition, from: compAt, to: compAt}, span(comp.Text, cs, m), cs, compGroups)
		sl.marked = ui.TextInputRange{Start: start, End: u}
		sl.hasMarked = true
		sl.compSel = start + utf16Len(comp.Text[:min(max(comp.Selected[1], 0), len(comp.Text))])
		compAt = -1
	}
	suggAt := -1
	var suggText string
	if lc.sugg != nil && comp == nil && lc.sugg.At.Ref() == s.Flow.Slot && lc.sugg.Text != "" {
		suggAt = lc.sugg.At.Offset
		suggText = lc.sugg.Text
	}
	addSugg := func(groups []vocab.Group) {
		if suggAt < 0 {
			return
		}
		suggGroups := append(slices.Clone(groups), profile.GroupSuggestion)
		ss := th.Resolve(suggGroups)
		sp := span(suggText, ss, m)
		face := sp
		lay := ui.ShapeRichTextWith([]ui.Span{face}, ui.Font{Family: face.Font, Size: face.Size, Weight: face.Weight, Italic: face.Italic}, ui.TextShape{})
		add(seg{kind: segSuggestion, from: suggAt, to: suggAt, text: suggText, segFace: &segFace{face: face, shaped: lay}}, sp, ss, suggGroups)
		sl.suggEnd = u
		sl.hasSugg = true
		suggAt = -1
	}
	// addGhost adds a ghost's spelling, or the part of it holding stops
	// stopFrom to stopFrom+stops where the composition cuts it.
	addGhost := func(it present.Item, spelling string, stopFrom, stops int, style present.Style) {
		// A ghost takes its room in the line and is drawn on its own,
		// in its group's ink resolved at paint time.
		// TODO(ghosts): a setting to draw ghosts over the text, without
		// taking room, once the page can keep their stops visible.
		// A line break in its spelling breaks the line, and each line
		// of it is drawn where the line puts it.
		sp := span(spelling, style, m)
		var sf *segFace
		if spelling != "" {
			first, rest, broken := strings.Cut(spelling, "\n")
			face := span(first, style, m)
			shape := func(text string) *ui.TextLayout {
				f := face
				f.Text = text
				return ui.ShapeRichTextWith([]ui.Span{f}, ui.Font{Family: f.Font, Size: f.Size, Weight: f.Weight, Italic: f.Italic}, ui.TextShape{})
			}
			sf = &segFace{face: face, shaped: shape(first)}
			for at := u + utf16Len(first) + 1; broken; {
				var line string
				line, rest, broken = strings.Cut(rest, "\n")
				if line != "" {
					sf.lines = append(sf.lines, ghostLine{u: at, shaped: shape(line)})
				}
				at += utf16Len(line) + 1
			}
		}
		sp.Color = invisible
		add(seg{kind: segGhost, from: it.From, to: it.From, text: spelling, stopFrom: stopFrom, stops: stops,
			segFace: sf}, sp, style, it.Groups)
	}
	// A segment per item, and one more where the composition or suggestion cuts one.
	sl.segs = make([]seg, 0, len(s.Flow.Items)+1)
	for _, it := range s.Flow.Items {
		style := resolveGroups(th, it.Groups)
		switch it.Kind {
		case present.TextRun:
			// A composition at a run's end stands with it, before what
			// follows, as a mark's closing spelling: what it commits joins
			// the text before it.
			if !compGhost && compAt >= it.From && compAt <= it.To {
				cut := compAt - it.From
				if cut > 0 {
					add(seg{kind: segText, from: it.From, to: compAt, text: it.Text[:cut]}, span(it.Text[:cut], style, m), style, it.Groups)
				}
				addComp(it.Groups)
				if cut < len(it.Text) {
					add(seg{kind: segText, from: it.From + cut, to: it.To, text: it.Text[cut:]}, span(it.Text[cut:], style, m), style, it.Groups)
				}
				continue
			}
			if suggAt >= it.From && suggAt < it.To {
				cut := suggAt - it.From
				if cut > 0 {
					add(seg{kind: segText, from: it.From, to: suggAt, text: it.Text[:cut]}, span(it.Text[:cut], style, m), style, it.Groups)
				}
				addSugg(it.Groups)
				add(seg{kind: segText, from: it.From + cut, to: it.To, text: it.Text[cut:]}, span(it.Text[cut:], style, m), style, it.Groups)
				continue
			}
			add(seg{kind: segText, from: it.From, to: it.To, text: it.Text}, span(it.Text, style, m), style, it.Groups)
		case present.BreakItem:
			if !compGhost && compAt == it.From {
				addComp(it.Groups)
			}
			if suggAt == it.From {
				addSugg(it.Groups)
			}
			add(seg{kind: segBreak, from: it.From, to: it.To, text: "\n"}, span("\n", style, m), style, it.Groups)
		case present.GhostItem:
			spelling := string(it.Spelling)
			if m.ReadOnlyReader {
				if markerText, ok := readOnlyReaderListMarker(p, it); ok {
					spelling = markerText
					if !hasGroup(it.Groups, profile.GroupListMarker) {
						it.Groups = append(slices.Clone(it.Groups), profile.GroupListMarker)
						style = resolveGroups(th, it.Groups)
					}
				} else {
					spelling = ""
				}
			} else if hasGroup(it.Groups, notation.GroupCaretGhost) &&
				!caretGhostActive(lc.snap, s.Flow.Slot, lc.sel, spelling, it.From, it.StopFrom) {
				spelling = ""
			}
			k := compStop - it.StopFrom
			if !compGhost || compAt != it.From || k < 0 || k > it.StopTo-it.StopFrom {
				addGhost(it, spelling, it.StopFrom, it.StopTo-it.StopFrom, style)
				continue
			}
			cut := graphemeOffset(spelling, k)
			if cut > 0 {
				addGhost(it, spelling[:cut], it.StopFrom, k, style)
			}
			addComp(it.Groups)
			if cut < len(spelling) {
				addGhost(it, spelling[cut:], compStop, it.StopTo-compStop, style)
			}
		case present.HintItem:
			if !m.ReadOnlyReader {
				if n := len(sl.segs); n > 0 && sl.segs[n-1].kind == segGhost && strings.HasSuffix(sl.segs[n-1].text, "\n") {
					face := span(string(it.Spelling), style, m)
					shaped := ui.ShapeRichTextWith([]ui.Span{face}, ui.Font{Family: face.Font, Size: face.Size, Weight: face.Weight, Italic: face.Italic}, ui.TextShape{})
					sl.hints = append(sl.hints, surfaceHint{u: sl.segs[n-1].u1 - 1, shaped: shaped, groups: it.Groups})
				}
			}
		case present.BoxItem:
			if !compGhost && compAt == it.From {
				addComp(it.Groups)
			}
			if suggAt == it.From {
				addSugg(it.Groups)
			}
			if k, ok := inlineKinds[it.Node.Kind()]; ok {
				sg, sp := k.lay(lc, seg{kind: segBox, from: it.From, to: it.To, node: it.Node, card: it.Surface, open: cardOpen(p, it.Surface), inline: k}, style, m)
				add(sg, sp, style, it.Groups)
				continue
			}
			src := boxText(it.Node)
			faceGroups := append(slices.Clone(it.Groups), it.Face)
			bs := th.Resolve(faceGroups)
			face := span(src, bs, m)
			lay := ui.ShapeRichTextWith([]ui.Span{face}, ui.Font{Family: face.Font, Size: face.Size}, ui.TextShape{})
			w, h := lay.Size()
			sp := span("\uFFFC", style, m)
			sp.ObjectWidth, sp.ObjectHeight = max(w, m.Body*0.6)+boxPad*2, max(h*0.8, m.Body)
			add(seg{kind: segBox, from: it.From, to: it.To, text: src, node: it.Node, card: it.Surface, open: cardOpen(p, it.Surface), segFace: &segFace{face: face, shaped: lay}, groups: faceGroups}, sp, style, it.Groups)
		}
	}
	addComp([]vocab.Group{s.Group})
	addSugg([]vocab.Group{s.Group})
	if total := len(hlDecos) + len(codeDecos) + len(otherDecos); total > 0 {
		sl.decos = make([]decoSpec, 0, total)
		sl.decos = append(sl.decos, hlDecos...)
		sl.decos = append(sl.decos, codeDecos...)
		sl.decos = append(sl.decos, otherDecos...)
	}
	sl.text = text.String()
	font := ui.Font{Family: family(base.Font, m), Size: m.Body * base.Size, Weight: base.Weight, Italic: base.Italic, LineHeight: m.Spacing}
	if len(spans) == 0 {
		// An empty surface lays out a line of nothing, for the caret.
		spans = []ui.Span{span("", base, m)}
	}
	sl.layout = ui.ShapeRichTextWith(spans, font, shape)
	sl.fontSize = font.Size
	_, sl.h = sl.layout.Size()
	sl.h = max(sl.h, lineHeight(m, m.Body*base.Size))
	for _, line := range sl.layout.Lines() {
		sl.reach = max(sl.reach, line.Rect.X+line.Rect.W)
	}
	n := 0
	for _, st := range p.Stops {
		if int(st.Surface) == index {
			n++
		}
	}
	sl.stops = make([]stopAt, 0, n)
	at := newU16Cursor(sl)
	for i, st := range p.Stops {
		if int(st.Surface) != index {
			continue
		}
		sl.stops = append(sl.stops, stopAt{pres: p, i: int32(i), u: at.of(st.Offset(), st.Caret.Stop)})
	}
	return sl
}

// readOnlyReaderListMarker reports whether a GhostItem is a list item's
// bullet/ordered/task prefix that should remain visible in ReadOnlyReader mode,
// returning its clean typographic spelling.
func readOnlyReaderListMarker(p *present.Presentation, it present.Item) (string, bool) {
	if hasGroup(it.Groups, profile.GroupListMarker) {
		return string(it.Spelling), true
	}
	if p == nil || p.Context.Marker == nil || it.From != 0 || it.StopFrom >= 0 {
		return "", false
	}
	mk, ok := p.Context.Marker.Data.(profile.Marker)
	if !ok || mk.Kind != profile.Item {
		return "", false
	}
	if it.Spelling != mk.Spelling() && it.Spelling != mk.TypographicSpelling() {
		return "", false
	}
	return string(mk.TypographicSpelling()), true
}

// boxText is what a closed inline node shows: its source text.
func boxText(n *doc.Node) string {
	if t := n.Text(); t != "" {
		return t
	}
	return "□"
}

// u16Of is the UTF-16 index of a slot offset and the stop chosen there:
// a ghost's stops stand before each of its glyphs and at its end (a
// marker's separator is a gap, not a stop, so its end is past it); a stop
// no ghost holds is the text's.
