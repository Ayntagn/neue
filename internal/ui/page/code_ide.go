package page

import (
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// CodeIDEState represents the external IDE synchronization state of a code block.
type CodeIDEState int

const (
	CodeIDEIdle CodeIDEState = iota
	CodeIDEOpening
	CodeIDESynced
	CodeIDESyncing
	CodeIDEBack
	CodeIDEConflict
)

// CodeIDEBadge describes the external IDE status badge and optional pulse on a code block.
type CodeIDEBadge struct {
	State      CodeIDEState
	IDEName    string    // e.g. "Cursor", "VS Code"
	PulseUntil time.Time // optional 600ms Accent outline pulse
}

const (
	partCodeIDEOpen part = "code-ide-open"
	partCodeIDEPill part = "code-ide-pill"

	codeIDEBtnSize  = float32(22)
	codeIDEBtnRad   = float32(5)
	codeIDEBtnGap   = float32(6)
	codeSyncPillH   = float32(20)
	codeSyncPillRad = float32(10)
	codeSyncPillPad = float32(8)
	codePulseDur    = 600 * time.Millisecond
)

// SetCodeIDEBadge updates the external IDE status badge for code block unitID.
// Setting State to CodeIDEIdle with a zero PulseUntil clears the entry.
func (el *Element) SetCodeIDEBadge(unitID doc.ID, badge CodeIDEBadge) {
	if el == nil || unitID == 0 {
		return
	}
	if badge.State == CodeIDEIdle && badge.PulseUntil.IsZero() {
		delete(el.codeIDEBadges, unitID)
	} else {
		if el.codeIDEBadges == nil {
			el.codeIDEBadges = map[doc.ID]CodeIDEBadge{}
		}
		el.codeIDEBadges[unitID] = badge
	}
	if el.Editor != nil {
		if wake := el.Editor.wake(); wake != nil {
			wake()
		}
	}
}

// CodeIDEBadgeOf returns the current external IDE badge for unitID, if any.
func (el *Element) CodeIDEBadgeOf(unitID doc.ID) (CodeIDEBadge, bool) {
	if el == nil || len(el.codeIDEBadges) == 0 {
		return CodeIDEBadge{}, false
	}
	b, ok := el.codeIDEBadges[unitID]
	return b, ok
}

// IsUnitReadOnly reports whether unitID is currently guarded against Desk edits
// because an external IDE session is active on it.
func (el *Element) IsUnitReadOnly(unitID doc.ID) bool {
	if el == nil || unitID == 0 || len(el.codeIDEBadges) == 0 {
		return false
	}
	b, ok := el.codeIDEBadges[unitID]
	if !ok {
		return false
	}
	switch b.State {
	case CodeIDEOpening, CodeIDESynced, CodeIDESyncing, CodeIDEConflict:
		return true
	default:
		return false
	}
}

// selectionTouchesReadOnly reports whether the editor's active selection touches
// any code block guarded by an active external IDE session.
func (el *Element) selectionTouchesReadOnly() bool {
	if el == nil || el.Editor == nil || len(el.codeIDEBadges) == 0 {
		return false
	}
	sel := el.Editor.Selection()
	switch sel.Kind {
	case doc.SelectNode:
		return el.IsUnitReadOnly(sel.Node)
	case doc.SelectText:
		if el.IsUnitReadOnly(sel.Head.Pos.Node) || el.IsUnitReadOnly(sel.Anchor.Pos.Node) {
			return true
		}
		if sel.Head.Pos.Node != sel.Anchor.Pos.Node {
			snap := el.Editor.Engine.Snapshot()
			from, to := sel.Ordered(snap)
			for _, u := range el.Editor.Engine.Units(el.Editor.View) {
				if !el.IsUnitReadOnly(u.ID) {
					continue
				}
				start := doc.CaretAt(doc.Pos{Node: u.ID, Slot: 0, Offset: 0})
				if doc.Compare(snap, from, start) <= 0 && doc.Compare(snap, start, to) <= 0 {
					return true
				}
			}
		}
	}
	return false
}

func isReadOnlySafeIntent(in vocab.Intent) bool {
	switch in.(type) {
	case vocab.Move, vocab.VisualMove, vocab.Place, vocab.SelectLine, vocab.SelectScope,
		vocab.Timer, profile.LookUp, profile.LearnSpelling, profile.IgnoreSpelling,
		profile.SetSuggestion:
		return true
	}
	return false
}

func (el *Element) resolveIntent(in vocab.Intent) vocab.Intent {
	if cmd, ok := in.(vocab.Command); ok && el != nil && el.Editor != nil && el.Editor.Engine != nil {
		if resolved, ok := el.Editor.Engine.Program().Command(cmd.ID); ok && resolved.Intent != nil {
			return resolved.Intent
		}
	}
	return in
}

func (el *Element) isMutatingIntent(in vocab.Intent) bool {
	if in == nil {
		return false
	}
	return !isReadOnlySafeIntent(el.resolveIntent(in))
}

func (el *Element) blockedByReadOnly(in vocab.Intent) bool {
	return el != nil && el.isMutatingIntent(in) && el.selectionTouchesReadOnly()
}

// ActiveCodeBlock returns the code block containing the current caret or node
// selection, along with its language tag and raw text content.
func (el *Element) ActiveCodeBlock() (unitID doc.ID, lang string, code string, ok bool) {
	if el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return 0, "", "", false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return 0, "", "", false
	}
	sel := el.Editor.Selection()
	var id doc.ID
	switch sel.Kind {
	case doc.SelectText:
		id = sel.Head.Pos.Node
	case doc.SelectNode:
		id = sel.Node
	default:
		return 0, "", "", false
	}
	n, found := snap.Node(id)
	if !found || n.Kind() != profile.Code {
		return 0, "", "", false
	}
	lang = profile.CodeLanguage(profile.CodeInfo(n))
	if idx := strings.IndexByte(lang, '{'); idx > 0 {
		lang = lang[:idx]
	}
	if n.NumSlots() > 0 && n.Slot(0).IsInline() {
		code = n.Slot(0).Content().Flat()
	}
	return n.ID(), lang, code, true
}

// ReplaceCodeBlockContent replaces only the inner text content of code block
// unitID as a single discrete undoable edit, preserving surrounding markdown
// and restoring the caret cleanly without stealing scroll position.
func (el *Element) ReplaceCodeBlockContent(unitID doc.ID, newCode string) bool {
	if el == nil || el.Editor == nil || el.Editor.Engine == nil || unitID == 0 {
		return false
	}
	ed := el.Editor
	snap := ed.Engine.Snapshot()
	if snap == nil {
		return false
	}
	n, ok := snap.Node(unitID)
	if !ok || n.Kind() != profile.Code || n.NumSlots() == 0 || !n.Slot(0).IsInline() {
		return false
	}
	newCode = strings.ReplaceAll(newCode, "\r\n", "\n")
	newCode = strings.ReplaceAll(newCode, "\r", "\n")
	curCode := n.Slot(0).Content().Flat()
	if curCode == newCode {
		return true
	}

	now := ed.now()
	prevSel := ed.Selection()
	slot := doc.SlotRef{Node: unitID, Slot: 0}
	startCaret := doc.CaretAt(doc.At(slot, 0))
	endCaret := doc.CaretAt(doc.At(slot, len(curCode)))

	// Select the entire inner content of the code block via Glance (no history, no scroll).
	if len(curCode) > 0 {
		if !ed.Glance(vocab.Input{
			Intent: vocab.Place{Stop: endCaret, Anchor: &startCaret, Extend: true, Clicks: 1},
			At:     now,
		}) {
			return false
		}
	} else {
		if !ed.Glance(vocab.Input{
			Intent: vocab.Place{Stop: startCaret, Clicks: 1},
			At:     now,
		}) {
			return false
		}
	}

	// Replace in a single discrete undoable transaction (OriginPaste never merges with typing).
	var applied bool
	if newCode == "" {
		applied = ed.Glance(vocab.Input{
			Intent: vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward},
			At:     now,
			Class:  doc.OriginPaste,
		})
	} else {
		applied = ed.Glance(vocab.Input{
			Intent: vocab.Paste{Text: newCode},
			At:     now,
			Class:  doc.OriginPaste,
		})
	}
	if !applied {
		return false
	}

	// Restore previous selection cleanly (clamping offset if caret was inside this block).
	switch prevSel.Kind {
	case doc.SelectText:
		if prevSel.Head.Pos.Node == unitID && prevSel.Anchor.Pos.Node == unitID {
			off := min(max(prevSel.Head.Pos.Offset, 0), len(newCode))
			ed.Glance(vocab.Input{
				Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, off)), Clicks: 1},
				At:     now,
			})
		} else if prevSel.Head.Pos.Node != 0 {
			if _, still := ed.Engine.Snapshot().Node(prevSel.Head.Pos.Node); still {
				if prevSel.IsCollapsed() {
					ed.Glance(vocab.Input{
						Intent: vocab.Place{Stop: prevSel.Head, Clicks: 1},
						At:     now,
					})
				} else {
					anchor := prevSel.Anchor
					ed.Glance(vocab.Input{
						Intent: vocab.Place{Stop: prevSel.Head, Anchor: &anchor, Extend: true, Clicks: 1},
						At:     now,
					})
				}
			}
		}
	case doc.SelectNode:
		if _, still := ed.Engine.Snapshot().Node(prevSel.Node); still {
			ed.Glance(vocab.Input{
				Intent: vocab.Place{Node: prevSel.Node, Clicks: 1},
				At:     now,
			})
		}
	}

	if wake := ed.wake(); wake != nil {
		wake()
	}
	return true
}

func isCodeUnit(u *unitLayout) bool {
	if u == nil || u.kind != nil || len(u.surfaces) == 0 || !u.surfaces[0].panel {
		return false
	}
	return u.pres.Group == profile.GroupCode || (u.pres.Node != nil && u.pres.Node.Kind() == profile.Code)
}

func codeSyncPillLabel(b CodeIDEBadge) string {
	ide := strings.TrimSpace(b.IDEName)
	if ide == "" {
		ide = locales.ExternalIDEApp()
	}
	switch b.State {
	case CodeIDEOpening:
		return locales.CodeIDEOpening()
	case CodeIDESynced:
		return locales.CodeIDEEditingSynced(ide)
	case CodeIDESyncing:
		return locales.CodeIDESyncing()
	case CodeIDEBack:
		return locales.CodeIDESyncedBack()
	case CodeIDEConflict:
		return locales.CodeIDEConflict()
	default:
		return ""
	}
}

func (el *Element) codeLangPillWidth(u *unitLayout) float32 {
	if u.codeLang == "" {
		return 0
	}
	if u.langPill == nil {
		sp := ui.Span{Text: u.codeLang, Font: theme.MonoFontFamily, Size: codePillFontSize}
		u.langPill = ui.ShapeRichTextWith([]ui.Span{sp}, ui.Font{Family: theme.MonoFontFamily, Size: codePillFontSize}, ui.TextShape{})
	}
	tw, _ := u.langPill.Size()
	return tw + codePillPadX*2
}

// codeIDEOpenButtonRect returns the page-coordinate rect of the hover ↗ button
// for code unit u, sitting 6 DIP left of the top-right language pill.
func (el *Element) codeIDEOpenButtonRect(u *unitLayout, panelRect ui.Rect) (ui.Rect, bool) {
	langW := el.codeLangPillWidth(u)
	rightEdge := panelRect.X + panelRect.W - codePillInset
	if langW > 0 {
		rightEdge -= langW + codeIDEBtnGap
	}
	x := rightEdge - codeIDEBtnSize
	y := panelRect.Y + codePillInset + (codePillHeight-codeIDEBtnSize)/2
	if x < panelRect.X+codePillInset {
		return ui.Rect{}, false
	}
	return ui.Rect{X: x, Y: y, W: codeIDEBtnSize, H: codeIDEBtnSize}, true
}

// codeSyncPillLayout shapes and measures the active IDE sync pill for b.
func (el *Element) codeSyncPillRect(panelRect ui.Rect, b CodeIDEBadge) (ui.Rect, *ui.TextLayout, bool) {
	label := codeSyncPillLabel(b)
	if label == "" {
		return ui.Rect{}, nil, false
	}
	font := ui.Font{Family: theme.UIFontFamily, Size: codePillFontSize, Weight: 500}
	lay := ui.ShapeRichTextWith([]ui.Span{{Text: label, Font: font.Family, Size: font.Size, Weight: font.Weight}}, font, ui.TextShape{})
	tw, _ := lay.Size()
	dotRoom := float32(0)
	if b.State == CodeIDESynced {
		dotRoom = 10
	}
	w := tw + codeSyncPillPad*2 + dotRoom
	if w+codePillInset*2 > panelRect.W {
		return ui.Rect{}, nil, false
	}
	x := panelRect.X + panelRect.W - codePillInset - w
	y := panelRect.Y + codePillInset
	return ui.Rect{X: x, Y: y, W: w, H: codeSyncPillH}, lay, true
}

// codeIDEControls exposes clickable controls for code blocks:
// - when idle and hovered: the 22×22 ↗ Open-in-IDE button
// - when an IDE session is active: the top-right sync status pill
func (el *Element) codeIDEControls(u *unitLayout) []control {
	if !isCodeUnit(u) {
		return nil
	}
	id := u.pres.Unit
	s := u.surfaces[0]
	panelRect := el.panelArea(s, u.x, u.y)
	badge, hasBadge := el.CodeIDEBadgeOf(id)

	if hasBadge && badge.State != CodeIDEIdle {
		rect, _, ok := el.codeSyncPillRect(panelRect, badge)
		if !ok {
			return nil
		}
		key := controlKey{unit: id, part: partCodeIDEPill}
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
						if el.OnCodeIDEPillClick != nil {
							el.OnCodeIDEPillClick(id)
						}
					},
				}
			},
		}}
	}

	// Idle: expose the ↗ button while hovering the code block (or if OnOpenCodeInIDE is set).
	if !el.pointerIn || el.codeHover != id {
		return nil
	}
	rect, ok := el.codeIDEOpenButtonRect(u, panelRect)
	if !ok {
		return nil
	}
	key := controlKey{unit: id, part: partCodeIDEOpen}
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
					if el.OnOpenCodeInIDE != nil {
						el.OnOpenCodeInIDE(id)
					}
				},
			}
		},
	}}
}

// paintCodeIDEChrome paints the hover ↗ button (when idle), the active sync
// status pill (replacing the language pill), and any active 600ms Accent pulse.
// Returns true when an active sync pill replaced the language pill.
func (el *Element) paintCodeIDEChrome(p *ui.Painter, u *unitLayout, panelRect ui.Rect, now time.Time, animate bool) bool {
	if u == nil {
		return false
	}
	id := u.pres.Unit
	t := el.Theme
	badge, hasBadge := el.CodeIDEBadgeOf(id)

	// Optional 600ms Accent outline pulse on focus return / sync completion.
	if hasBadge && !badge.PulseUntil.IsZero() && now.Before(badge.PulseUntil) {
		rem := badge.PulseUntil.Sub(now)
		alpha := float32(0.85)
		if animate {
			alpha = 0.85 * min(float32(rem)/float32(codePulseDur), 1)
			p.AnimationFrame()
		} else {
			p.After(rem)
		}
		p.Stroke(panelRect, t.Accent.Foreground.Alpha(alpha), panelRadius, 1.5)
	}

	if hasBadge && badge.State != CodeIDEIdle {
		rect, lay, ok := el.codeSyncPillRect(panelRect, badge)
		if !ok {
			return true
		}
		hot := el.hotKey == (controlKey{unit: id, part: partCodeIDEPill})
		bg := t.Surface.Elevated
		if hot {
			bg = t.Element.Hover.Over(t.Surface.Elevated)
		}
		border := t.Border.Default
		ink := t.Text.Muted
		switch badge.State {
		case CodeIDESynced:
			ink = t.Text.Default
		case CodeIDESyncing:
			ink = t.Accent.Foreground
		case CodeIDEBack:
			ink = t.Families[theme.Life].Foreground
		case CodeIDEConflict:
			ink = t.Families[theme.Afterglow].Foreground
			border = t.Families[theme.Afterglow].Foreground.Alpha(0.55)
		}
		p.Fill(rect, bg, codeSyncPillRad)
		p.Stroke(rect, border, codeSyncPillRad, 1)
		tx := rect.X + codeSyncPillPad
		if badge.State == CodeIDESynced {
			dot := ui.Rect{X: tx, Y: rect.Y + (rect.H-6)/2, W: 6, H: 6}
			p.Fill(dot, t.Accent.Foreground, 3)
			tx += 10
		}
		_, th := lay.Size()
		paintText(p, lay, tx, rect.Y+(rect.H-th)/2, ink, el.textMoving)
		return true
	}

	// Idle & hovered: paint the subtle 22×22 ↗ button 6 DIP left of the language pill.
	if el.pointerIn && el.codeHover == id {
		if rect, ok := el.codeIDEOpenButtonRect(u, panelRect); ok {
			hot := el.hotKey == (controlKey{unit: id, part: partCodeIDEOpen})
			bg := t.Surface.Elevated.Alpha(0.85)
			border := t.Border.Variant
			ink := t.Text.Muted
			if hot {
				bg = t.Element.Hover.Over(t.Surface.Elevated)
				border = t.Border.Default
				ink = t.Text.Default
			}
			p.Fill(rect, bg, codeIDEBtnRad)
			p.Stroke(rect, border, codeIDEBtnRad, 1)
			paintExternalArrowIcon(p, rect, ink)
		}
	}
	return false
}

// paintExternalArrowIcon draws a crisp vector ↗ arrow centered in r.
func paintExternalArrowIcon(p *ui.Painter, r ui.Rect, ink ui.Color) {
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	s := float32(3.8)
	// Shaft from bottom-left to top-right (StrokePolyline renders crisp diagonals).
	p.StrokePolyline([][2]float32{
		{cx - s, cy + s},
		{cx + s, cy - s},
	}, 1.35, ink)
	// Arrowhead at top-right.
	head := [][2]float32{
		{cx - 0.5, cy - s},
		{cx + s, cy - s},
		{cx + s, cy + 0.5},
	}
	p.StrokePolyline(head, 1.35, ink)
}
