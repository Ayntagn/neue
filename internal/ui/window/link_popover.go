package window

import (
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

type linkPopoverState struct {
	open       bool
	insertMode bool
	insertSel  doc.Selection
	session    *sheetSession
	el         *page.Element
	click      page.LinkClick
	target     string
	focusInput bool
}

func (a *AppState) linkPopoverOpen() bool {
	return a != nil && a.linkPopover != nil && a.linkPopover.open
}

func linkClickTargetText(click page.LinkClick) string {
	if click.IsWikilink {
		t := strings.TrimSpace(click.Target)
		if h := strings.TrimSpace(click.Heading); h != "" {
			return t + "#" + h
		}
		return t
	}
	if u := strings.TrimSpace(click.URL); u != "" {
		return u
	}
	return strings.TrimSpace(click.Target)
}

func (a *AppState) openLinkPopover(session *sheetSession, el *page.Element, click page.LinkClick) bool {
	if a == nil || session == nil || el == nil {
		return false
	}
	a.linkPopover = &linkPopoverState{
		open:       true,
		session:    session,
		el:         el,
		click:      click,
		target:     linkClickTargetText(click),
		focusInput: true,
	}
	a.markMenuDirty()
	a.redraw()
	return true
}

func (a *AppState) closeLinkPopover() {
	if a == nil || a.linkPopover == nil {
		return
	}
	el := a.linkPopover.el
	a.linkPopover = nil
	if el != nil {
		el.Focus()
	}
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) activeLinkOnDesk() (*sheetSession, *page.Element, page.LinkClick, bool) {
	if a == nil || a.Shell == nil || !a.Shell.OnDesk() {
		return nil, nil, page.LinkClick{}, false
	}
	sess, _, ok := a.activeSession()
	if !ok || sess == nil {
		return nil, nil, page.LinkClick{}, false
	}
	el := a.frontEditor()
	if el == nil {
		return nil, nil, page.LinkClick{}, false
	}
	click, has := el.ActiveLinkAtCaret()
	if !has {
		return nil, nil, page.LinkClick{}, false
	}
	return sess, el, click, true
}

func (a *AppState) activeEditablePageOnDesk() (*sheetSession, *page.Element, bool) {
	if a == nil || a.Shell == nil || !a.Shell.OnDesk() {
		return nil, nil, false
	}
	if a.Shell.IsSourceMode(a.Shell.ActiveColumn) {
		return nil, nil, false
	}
	sess, _, ok := a.activeSession()
	if !ok || sess == nil {
		return nil, nil, false
	}
	el := a.frontEditor()
	if el == nil || el.ReadOnlyReader || el.Editor == nil || el.Editor.Engine == nil {
		return nil, nil, false
	}
	return sess, el, true
}

func (a *AppState) openLinkPopoverInsert(session *sheetSession, el *page.Element) bool {
	if a == nil || session == nil || el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false
	}
	sel := el.Editor.Selection()
	anchor := el.ToWindowRect(ui.Rect{X: el.Inset, Y: el.Top + 32, W: 2, H: 20})
	a.linkPopover = &linkPopoverState{
		open:       true,
		insertMode: true,
		insertSel:  sel,
		session:    session,
		el:         el,
		click:      page.LinkClick{Anchor: anchor},
		target:     "",
		focusInput: true,
	}
	a.markMenuDirty()
	a.redraw()
	return true
}

func (a *AppState) editActiveLink() bool {
	if sess, el, click, ok := a.activeLinkOnDesk(); ok {
		return a.openLinkPopover(sess, el, click)
	}
	if sess, el, ok := a.activeEditablePageOnDesk(); ok {
		return a.openLinkPopoverInsert(sess, el)
	}
	return false
}

func (a *AppState) unlinkActiveLink() bool {
	sess, el, click, ok := a.activeLinkOnDesk()
	if !ok {
		return false
	}
	return a.unlinkClick(sess, el, click)
}

// unlinkClick strips only the outer MarkLink or MarkWikilink over click.Range
// while preserving inner formatting marks and undo history.
func (a *AppState) unlinkClick(session *sheetSession, el *page.Element, click page.LinkClick) bool {
	if a == nil || el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false
	}
	if click.Range.To <= click.Range.From {
		return false
	}
	now := time.Now()
	slot := click.Range.Slot
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot, click.Range.From))}, now) {
		return false
	}
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot, click.Range.To)), Extend: true}, now) {
		return false
	}
	kind := profile.MarkLink
	if click.IsWikilink {
		kind = profile.MarkWikilink
	}
	ok := el.Editor.Do(profile.Format{Mark: kind}, now)
	_ = el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot, click.Range.To))}, now)
	if ok {
		a.markSessionDirty(session)
		a.refreshEditorChrome()
	}
	return ok
}

// applyLinkTarget updates the edited link target in-place, updating refdefs
// verbatim via markdown.UpdateRefDef when click.Ref != "".
func (a *AppState) applyLinkTarget(session *sheetSession, el *page.Element, click page.LinkClick, newTarget string) bool {
	if a == nil || session == nil || el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false
	}
	newTarget = strings.TrimSpace(newTarget)
	if newTarget == "" {
		return a.unlinkClick(session, el, click)
	}

	// Reference-style link: update the effective refdef raw block AND all
	// MarkLink spans sharing NormalizeRefLabel(click.Ref) in ONE single
	// undoable transaction on session.engine (preserving Undo/Redo history!).
	if !click.IsWikilink && click.Ref != "" {
		if a.applyRefLinkTargetTx(session, el, click, newTarget) {
			return true
		}
	}

	if click.Range.To <= click.Range.From {
		return false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return false
	}
	slot := click.Range.Slot
	node, exists := snap.Node(slot.Node)
	if !exists || slot.Slot < 0 || slot.Slot >= node.NumSlots() || !node.Slot(slot.Slot).IsInline() {
		return false
	}
	items := node.Slot(slot.Slot).Content().Slice(click.Range.From, click.Range.To)
	if len(items) == 0 {
		return false
	}

	var replacement doc.Mark
	oldKind := profile.MarkLink
	if click.IsWikilink {
		oldKind = profile.MarkWikilink
		replacement = profile.WikilinkMark(newTarget, click.Alias)
	} else {
		replacement = profile.LinkMarkWithRef(newTarget, click.Title, "", "")
	}

	updated := make([]doc.Item, len(items))
	for i, it := range items {
		marks := it.Marks
		if marks == nil {
			marks = snap.Marks().Empty()
		}
		marks = marks.Without(oldKind)
		marks = vocab.WithMark(snap.Schema(), marks, replacement)
		it.Marks = marks
		if it.Node != nil {
			it.Node = vocab.Fresh(it.Node)
		}
		updated[i] = it
	}

	now := time.Now()
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot, click.Range.From))}, now) {
		return false
	}
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot, click.Range.To)), Extend: true}, now) {
		return false
	}
	ok := el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Inline: updated}}, now)
	if ok {
		a.markSessionDirty(session)
		a.refreshEditorChrome()
	}
	return ok
}

func (a *AppState) commitLinkPopover() bool {
	if !a.linkPopoverOpen() {
		return false
	}
	lp := a.linkPopover
	var ok bool
	if lp.insertMode {
		ok = a.insertLinkAtSelection(lp.session, lp.el, lp.insertSel, lp.target)
	} else {
		ok = a.applyLinkTarget(lp.session, lp.el, lp.click, lp.target)
	}
	a.closeLinkPopover()
	return ok
}

// applyRefLinkTargetTx rewrites the first matching KindRawBlock("refdef", ...)
// via markdown.UpdateRefDef AND updates every MarkLink sharing
// markdown.NormalizeRefLabel(click.Ref) in ONE undoable vocab.Paste transaction
// on the existing engine, preserving full Undo/Redo history.
func (a *AppState) applyRefLinkTargetTx(session *sheetSession, el *page.Element, click page.LinkClick, newTarget string) bool {
	if a == nil || session == nil || el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil || snap.Root() == nil || snap.Root().NumSlots() == 0 {
		return false
	}
	root := snap.Root()
	children := root.Slot(0).Children()
	if len(children) == 0 {
		return false
	}

	wantRef := markdown.NormalizeRefLabel(click.Ref)
	if wantRef == "" {
		return false
	}
	refDefUpdated := false
	minIdx, maxIdx := -1, -1
	rewritten := make([]*doc.Node, len(children))

	var rewriteNode func(n *doc.Node) (*doc.Node, bool)
	rewriteNode = func(n *doc.Node) (*doc.Node, bool) {
		if n == nil {
			return nil, false
		}
		if n.Kind() == profile.KindRawBlock && profile.RawBlockKindOf(n) == "refdef" {
			if !refDefUpdated {
				if updatedRaw, ok := markdown.UpdateRefDef(n.Text(), click.Ref, newTarget); ok {
					refDefUpdated = true
					return profile.NewRawBlock("refdef", updatedRaw), true
				}
			}
			return vocab.Fresh(n), false
		}
		changed := false
		slots := make([]doc.Slot, n.NumSlots())
		for i, s := range n.Slots() {
			if s.IsInline() {
				items := s.Content().Slice(0, s.Len())
				outItems := make([]doc.Item, len(items))
				for j, it := range items {
					if it.Node != nil {
						childNode, childChanged := rewriteNode(it.Node)
						if childChanged {
							changed = true
						}
						it.Node = childNode
					}
					if it.Marks != nil {
						if lm, has := it.Marks.Get(profile.MarkLink); has && markdown.NormalizeRefLabel(profile.LinkRef(lm)) == wantRef {
							repl := profile.LinkMarkWithRef(newTarget, profile.LinkTitle(lm), profile.LinkRef(lm), profile.LinkStyle(lm))
							marks := it.Marks.Without(profile.MarkLink)
							it.Marks = vocab.WithMark(snap.Schema(), marks, repl)
							changed = true
						}
					}
					outItems[j] = it
				}
				slots[i] = doc.InlineSlot(outItems...)
				continue
			}
			kids := s.Children()
			outKids := make([]*doc.Node, len(kids))
			for j, kid := range kids {
				rk, kidChanged := rewriteNode(kid)
				if kidChanged {
					changed = true
				}
				outKids[j] = rk
			}
			slots[i] = doc.BlockSlot(outKids...)
		}
		return doc.NewNode(n.Kind(), n.Attrs(), slots...), changed
	}

	for i, ch := range children {
		rn, changed := rewriteNode(ch)
		rewritten[i] = rn
		if changed {
			if minIdx < 0 {
				minIdx = i
			}
			maxIdx = i
		}
	}
	if !refDefUpdated || minIdx < 0 {
		return false
	}

	now := time.Now()
	rootSlot := doc.SlotRef{Node: root.ID(), Slot: 0}
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(rootSlot, minIdx))}, now) {
		return false
	}
	if !el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(rootSlot, maxIdx+1)), Extend: true}, now) {
		return false
	}
	ok := el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: rewritten[minIdx : maxIdx+1]}}, now)
	if ok {
		a.markSessionDirty(session)
		a.refreshEditorChrome()
	}
	return ok
}

// insertLinkAtSelection applies profile.LinkMark(target, "") onto the active
// plain-text selection, or inserts target as a linked text span when the caret
// is collapsed, in a single undoable transaction.
func (a *AppState) insertLinkAtSelection(session *sheetSession, el *page.Element, sel doc.Selection, rawTarget string) bool {
	if a == nil || session == nil || el == nil || el.Editor == nil || el.Editor.Engine == nil {
		return false
	}
	target := strings.TrimSpace(rawTarget)
	if target == "" {
		return false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return false
	}
	if sel.Kind != doc.SelectText {
		sel = el.Editor.Selection()
	}
	if sel.Kind != doc.SelectText {
		return false
	}
	from, to := sel.Ordered(snap)
	if from.Pos.Ref() != to.Pos.Ref() {
		return false
	}
	slot := from.Pos.Ref()
	node, exists := snap.Node(slot.Node)
	if !exists || slot.Slot < 0 || slot.Slot >= node.NumSlots() || !node.Slot(slot.Slot).IsInline() {
		return false
	}
	linkMark := profile.LinkMark(target, "")
	now := time.Now()

	if to.Pos.Offset > from.Pos.Offset {
		items := node.Slot(slot.Slot).Content().Slice(from.Pos.Offset, to.Pos.Offset)
		if len(items) == 0 {
			return false
		}
		updated := make([]doc.Item, len(items))
		for i, it := range items {
			marks := it.Marks
			if marks == nil {
				marks = snap.Marks().Empty()
			}
			marks = marks.Without(profile.MarkLink).Without(profile.MarkWikilink)
			marks = vocab.WithMark(snap.Schema(), marks, linkMark)
			it.Marks = marks
			if it.Node != nil {
				it.Node = vocab.Fresh(it.Node)
			}
			updated[i] = it
		}
		if !el.Editor.Do(vocab.Place{Stop: from}, now) {
			return false
		}
		if !el.Editor.Do(vocab.Place{Stop: to, Extend: true}, now) {
			return false
		}
		ok := el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Inline: updated}}, now)
		if ok {
			a.markSessionDirty(session)
			a.refreshEditorChrome()
		}
		return ok
	}

	// Collapsed caret: insert target text carrying LinkMark(target, "").
	marks := vocab.InheritedMarks(snap.Schema(), node.Slot(slot.Slot).Content(), from.Pos.Offset)
	if marks == nil {
		marks = snap.Marks().Empty()
	}
	marks = marks.Without(profile.MarkLink).Without(profile.MarkWikilink)
	marks = vocab.WithMark(snap.Schema(), marks, linkMark)
	item := doc.TextItem(target, marks)
	if !el.Editor.Do(vocab.Place{Stop: from}, now) {
		return false
	}
	ok := el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Inline: []doc.Item{item}}, Text: target}, now)
	if ok {
		a.markSessionDirty(session)
		a.refreshEditorChrome()
	}
	return ok
}

func (a *AppState) linkPopoverView(c *ui.Context, semantic theme.Theme, animate bool) {
	if !a.linkPopoverOpen() {
		return
	}
	lp := a.linkPopover
	winW, winH := c.Size()
	scale := components.UIFontSize(c)
	k := scale / theme.DefaultUIFontSize
	if k <= 0 {
		k = 1
	}

	popW := min(float32(360)*k, max(float32(260)*k, winW-32*k))
	popH := float32(114) * k
	margin := float32(12) * k

	x := lp.click.Anchor.X
	y := lp.click.Anchor.Y + lp.click.Anchor.H + 8*k
	if lp.click.Anchor.W == 0 && lp.click.Anchor.H == 0 {
		x = (winW - popW) / 2
		y = max(margin+48*k, winH*0.28)
	}
	if winW > 0 {
		x = max(margin, min(x, winW-popW-margin))
	}
	if winH > 0 {
		if y+popH+margin > winH && lp.click.Anchor.Y-popH-8*k >= margin {
			y = lp.click.Anchor.Y - popH - 8*k
		}
		y = max(margin, min(y, winH-popH-margin))
	}

	backdrop := ui.Box(c.Key("link-popover-backdrop")).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(40)
	backdrop.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			a.closeLinkPopover()
			return true
		}
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
			a.closeLinkPopover()
			return true
		}
		return false
	})
	backdrop.Children(func() {
		card := ui.Column(c.Key("link-popover-card")).Absolute().Left(x).Top(y).Width(popW).
			Padding(12*k).Gap(8*k).Radius(10*k).
			Background(semantic.Surface.Elevated).
			Border(1, semantic.Border.Default).
			Shadow(0, 10*k, 28*k, 0, ui.RGBA(0, 0, 0, 0.20)).
			ZIndex(41)
		card.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				return true
			}
			if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
				a.closeLinkPopover()
				return true
			}
			return false
		})
		card.Children(func() {
			ui.Text(c, locales.LinkPopoverTitle()).Font(theme.UIFontFamily).
				FontSize(12 * k).FontWeight(600).TextColor(semantic.Text.Muted).SingleLine()

			ui.Row(c.Key("link-popover-input-wrap")).WidthPercent(100).Height(30*k).
				PaddingX(8*k).AlignItems(ui.Center).Radius(6*k).
				Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
				in := ui.TextInputBase(c.Key("link-popover-input"), &lp.target).
					Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12.5 * k).
					TextColor(semantic.Text.Default).
					Placeholder(locales.LinkTargetPlaceholder()).
					Label(locales.LinkTargetPlaceholder())
				in.OnTextKey(func(key ui.TextKey) bool {
					switch key.Key {
					case ui.KeyEscape:
						a.closeLinkPopover()
						return true
					case ui.KeyEnter:
						lp.target = key.Text()
						a.commitLinkPopover()
						return true
					}
					return false
				})
				if in.Submitted() {
					a.commitLinkPopover()
				}
				if lp.focusInput {
					lp.focusInput = false
					in.Focus()
				}
			})

			ui.Row(c.Key("link-popover-actions")).WidthPercent(100).Gap(6*k).AlignItems(ui.Center).Children(func() {
				components.Button{
					Key: "link-pop-open", Label: locales.LinkOpen(),
					Style: components.SubtleButton, Size: components.CompactButton,
					Animate: animate, Action: func() {
						click := lp.click
						if click.IsWikilink {
							t, h, _ := strings.Cut(strings.TrimSpace(lp.target), "#")
							click.Target, click.Heading = t, h
						} else {
							click.URL = strings.TrimSpace(lp.target)
						}
						sess, el := lp.session, lp.el
						a.closeLinkPopover()
						a.followLinkForSession(sess, el, click)
					},
				}.View(c, semantic)

				components.Button{
					Key: "link-pop-copy", Label: locales.LinkCopy(),
					Style: components.SubtleButton, Size: components.CompactButton,
					Animate: animate, Action: func() {
						a.writeClipboardText(strings.TrimSpace(lp.target))
						if a.Notices != nil {
							a.Notices.Post(Notice{
								ID:      "link.copied",
								Kind:    NoticeInfo,
								Title:   locales.LinkCopiedNotice(),
								Timeout: 3 * time.Second,
							})
						}
						a.closeLinkPopover()
					},
				}.View(c, semantic)

				if !lp.insertMode {
					components.Button{
						Key: "link-pop-unlink", Label: locales.LinkUnlink(),
						Style: components.SubtleButton, Size: components.CompactButton,
						Animate: animate, Action: func() {
							sess, el, click := lp.session, lp.el, lp.click
							a.closeLinkPopover()
							a.unlinkClick(sess, el, click)
						},
					}.View(c, semantic)
				}

				ui.Box(c).Grow(1)

				components.Button{
					Key: "link-pop-apply", Label: locales.LinkApply(),
					Style: components.PrimaryButton, Size: components.CompactButton,
					Animate: animate, Action: func() {
						a.commitLinkPopover()
					},
				}.View(c, semantic)
			})
		})
	})
}
