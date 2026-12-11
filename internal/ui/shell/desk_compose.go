package shell

import (
	"fmt"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	// tabStripHeight is the quiet 28pt tab strip height for multi-tab panes.
	tabStripHeight float32 = 28
	// tabLabelSize is the 13pt sans label size in the tab strip.
	tabLabelSize float32 = 13
	// tabUnderlineW and tabUnderlineH form the crisp 1.5pt bottom accent indicator.
	tabUnderlineW float32 = 16
	tabUnderlineH float32 = 1.5
	// dividerHitSize is the 9pt invisible hit zone centered on the 1pt divider.
	dividerHitSize float32 = 9
	// dividerGripLong and dividerGripShort are the 3×24pt / 24×3pt hover grip pill.
	dividerGripLong  float32 = 24
	dividerGripShort float32 = 3
)

func (s *State) deskComposedView(c *ui.Context, semantic theme.Theme, w, h float32, animate bool) dropTarget {
	comp := &s.desk.compose
	if comp.leafRects == nil {
		comp.leafRects = make(map[workspace.PaneID]paneGeometry)
	} else {
		clear(comp.leafRects)
	}
	if comp.tabRects == nil {
		comp.tabRects = make(map[workspace.PaneID][]ui.Rect)
	} else {
		clear(comp.tabRects)
	}
	if comp.titleRects == nil {
		comp.titleRects = make(map[workspace.PaneID]ui.Rect)
	} else {
		clear(comp.titleRects)
	}
	if comp.tabStripRects == nil {
		comp.tabStripRects = make(map[workspace.PaneID]ui.Rect)
	} else {
		clear(comp.tabStripRects)
	}
	if comp.stripRects == nil {
		comp.stripRects = make(map[workspace.PaneID]ui.Rect)
	} else {
		clear(comp.stripRects)
	}
	s.desk.spans = s.desk.spans[:0]
	s.desk.holding = ""
	s.desk.viewport = ui.Rect{W: w, H: h}
	s.deskColumns()

	var externalTarget dropTarget
	usedStrips := make(map[workspace.PaneID]bool)
	rootRect := ui.Rect{X: 0, Y: 0, W: w, H: h}
	rootBox := ui.Box(c).Key("desk-composed").Grow(1).MinHeight(0).WidthPercent(100)
	rootBox.Children(func() {
		if comp.root != nil {
			s.renderComposeNode(c, semantic, comp.root, rootRect, ui.Point{}, rootRect, "", false, false, animate, usedStrips, &externalTarget)
		}
		s.keyboardMoved()
	})
	s.pruneUnusedStrips(usedStrips)
	comp.suppressTabClick = false
	return externalTarget
}

func (s *State) renderComposeNode(
	c *ui.Context,
	semantic theme.Theme,
	node *DeskPaneNode,
	r ui.Rect,
	deskOrigin ui.Point,
	clip ui.Rect,
	enclosingStrip workspace.PaneID,
	hasLeft, hasRight, animate bool,
	usedStrips map[workspace.PaneID]bool,
	externalTarget *dropTarget,
) {
	if node == nil || r.W <= 0 || r.H <= 0 {
		return
	}
	if node.Leaf != nil {
		s.renderComposeLeaf(c, semantic, node.Leaf, r, deskOrigin, clip, enclosingStrip, hasLeft, hasRight, animate, externalTarget)
		return
	}
	if node.Strip != nil {
		s.renderComposeStrip(c, semantic, node.Strip, r, deskOrigin, clip, animate, usedStrips, externalTarget)
		return
	}
	sp := node.Split
	if sp == nil {
		return
	}
	if sp.Axis == workspace.AxisVertical {
		avail := max(0, r.H-columnGap)
		ratio := workspace.ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinHeight(columnGap), sp.Second.MinHeight(columnGap))
		firstH := avail * ratio
		secondH := max(0, avail-firstH)
		firstRect := ui.Rect{X: r.X, Y: r.Y, W: r.W, H: firstH}
		secondRect := ui.Rect{X: r.X, Y: r.Y + firstH + columnGap, W: r.W, H: secondH}
		s.renderComposeNode(c, semantic, sp.First, firstRect, deskOrigin, clip, enclosingStrip, hasLeft, hasRight, animate, usedStrips, externalTarget)
		s.renderComposeNode(c, semantic, sp.Second, secondRect, deskOrigin, clip, enclosingStrip, hasLeft, hasRight, animate, usedStrips, externalTarget)
		s.renderComposeDivider(c, semantic, sp, ui.Rect{X: r.X, Y: r.Y + firstH, W: r.W, H: columnGap}, avail, ratio, animate)
		return
	}
	avail := max(0, r.W-columnGap)
	ratio := workspace.ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinWidth(columnGap), sp.Second.MinWidth(columnGap))
	firstW := avail * ratio
	secondW := max(0, avail-firstW)
	firstRect := ui.Rect{X: r.X, Y: r.Y, W: firstW, H: r.H}
	secondRect := ui.Rect{X: r.X + firstW + columnGap, Y: r.Y, W: secondW, H: r.H}
	s.renderComposeNode(c, semantic, sp.First, firstRect, deskOrigin, clip, enclosingStrip, hasLeft, true, animate, usedStrips, externalTarget)
	s.renderComposeNode(c, semantic, sp.Second, secondRect, deskOrigin, clip, enclosingStrip, true, hasRight, animate, usedStrips, externalTarget)
	s.renderComposeDivider(c, semantic, sp, ui.Rect{X: r.X + firstW, Y: r.Y, W: columnGap, H: r.H}, avail, ratio, animate)
}

func (s *State) renderComposeDivider(c *ui.Context, semantic theme.Theme, sp *DeskPaneSplit, line ui.Rect, avail, renderedRatio float32, animate bool) {
	// 1pt Incipit hairline divider.
	ui.Box(c).Key("divider-line-"+string(sp.ID)).Absolute().
		Left(line.X).Top(line.Y).Width(line.W).Height(line.H).
		Background(semantic.Border.Variant).IgnoreInput(true)

	// 9pt invisible hit zone centered on the 1pt hairline.
	half := (dividerHitSize - columnGap) / 2
	hit := ui.Box(c).Key("divider-hit-"+string(sp.ID)).Absolute().ZIndex(4).
		Role(ui.RoleSeparator).Label(locales.DeskResizeSplit(string(sp.ID))).
		AlignItems(ui.Center).Justify(ui.Center)
	if sp.Axis == workspace.AxisVertical {
		hit.Left(line.X).Top(line.Y - half).Width(line.W).Height(dividerHitSize).Cursor(ui.CursorResizeNS)
	} else {
		hit.Left(line.X - half).Top(line.Y).Width(dividerHitSize).Height(line.H).Cursor(ui.CursorResizeEW)
	}

	if hit.DoubleClicked() {
		s.EqualizeDeskSplit(sp.ID)
	}
	dragging := hit.Dragging()
	if dx, dy, ok := hit.Dragged(); ok {
		comp := &s.desk.compose
		if !comp.resizing || comp.resizeSplit != sp.ID {
			comp.resizing, comp.resizeSplit, comp.resizeRatio = true, sp.ID, renderedRatio
		}
		delta := dx
		if sp.Axis == workspace.AxisVertical {
			delta = dy
		}
		if avail > 0 && delta != 0 {
			nextRatio := comp.resizeRatio + delta/avail
			s.SetDeskSplitRatioForExtent(sp.ID, nextRatio, avail)
			comp.resizeRatio = sp.Ratio
		}
	}
	if _, _, ended := hit.DragEnded(); ended || (!dragging && s.desk.compose.resizing && s.desk.compose.resizeSplit == sp.ID) {
		s.desk.compose.resizing = false
		s.desk.compose.resizeSplit = ""
	}

	hoverTarget := float32(0)
	if hit.Hovered() || dragging {
		hoverTarget = 1
	}
	hover := hoverTarget
	if animate {
		hover = components.Follow(hit, "divider-grip", hoverTarget, components.MotionQuick)
	}
	if hover > 0.001 {
		pillInk := semantic.Border.Default
		if dragging {
			pillInk = semantic.Accent.Foreground
		}
		hit.Children(func() {
			pill := ui.Box(c).Key("divider-pill-"+string(sp.ID)).
				Background(pillInk.Alpha(hover)).IgnoreInput(true)
			if sp.Axis == workspace.AxisVertical {
				pill.Width(dividerGripLong).Height(dividerGripShort).Radius(dividerGripShort / 2)
			} else {
				pill.Width(dividerGripShort).Height(dividerGripLong).Radius(dividerGripShort / 2)
			}
		})
	}
}

func (s *State) renderComposeLeaf(
	c *ui.Context,
	semantic theme.Theme,
	leaf *DeskPaneLeaf,
	r ui.Rect,
	deskOrigin ui.Point,
	clip ui.Rect,
	enclosingStrip workspace.PaneID,
	hasLeft, hasRight, animate bool,
	externalTarget *dropTarget,
) {
	page, ok := leaf.Active()
	if !ok {
		return
	}
	deskRect := ui.Rect{X: deskOrigin.X + r.X, Y: deskOrigin.Y + r.Y, W: r.W, H: r.H}
	visRect := intersectRect(deskRect, clip)
	if visRect.W > 1 && visRect.H > 1 {
		s.desk.compose.leafRects[leaf.ID] = paneGeometry{
			ID:              leaf.ID,
			Rect:            visRect,
			HasLeftSibling:  hasLeft,
			HasRightSibling: hasRight,
			TabCount:        len(leaf.Tabs),
			StripID:         enclosingStrip,
		}
	}
	s.desk.spans = append(s.desk.spans, stageSpan{X: deskRect.X, W: deskRect.W})

	size := components.UIFontSize(c)
	k := size / theme.DefaultUIFontSize
	of := deskColumn{sheet: page.ID, column: page.Column}
	pane := ui.Column(c).Key("pane-"+string(leaf.ID)).Absolute().
		Left(r.X).Top(r.Y).Width(r.W).Height(r.H).
		Role(ui.RoleGroup).Label(page.Title).Clip().Background(semantic.Surface.Page)
	if s.desk.drag.active && !s.desk.drag.external && !s.desk.drag.singleTab && s.desk.drag.srcPane == leaf.ID {
		pane.Opacity(dragSourceDim)
	}

	front := s.inFront(pane, of)

	// Skip building off-screen panes inside a scrolled strip (except the active
	// column) so hidden editors and native WebKit overlays stay culled.
	if enclosingStrip != "" && visRect.W <= 0 && page.Column != s.ActiveColumn && !pane.FocusWithin() {
		return
	}

	// Accept sheets/tray dragged from Field/Tray onto this pane.
	if visRect.W > 1 && visRect.H > 1 {
		if over, dropped, droppedOK := dragOn(pane, takes{sheets: true}); over || droppedOK {
			px, py, _ := pane.PointerPosition()
			deskX, deskY := deskRect.X+px, deskRect.Y+py
			target := resolveDropTargetForPane(s.desk.compose.leafRects[leaf.ID], len(s.desk.compose.leafRects), "", false, deskX, deskY)
			if over {
				*externalTarget = target
			}
			if droppedOK && target.Zone != workspace.ZoneNone {
				for _, id := range s.carried(dropped) {
					s.DropDeskSheet(id, leaf.ID, target.Zone)
				}
				s.delivered(dropped)
			}
		}
	}

	claim := !s.ModalOpen && !s.desk.drag.active && s.desk.claim == page.Column
	if claim {
		s.desk.claim = ""
	}
	lead, trail := float32(0), float32(0)
	if deskRect.Y <= 1 {
		lead, trail = clearOfControls(c, deskRect)
	}
	head := s.headShown(c, pane)
	if animate {
		head = components.Follow(pane, "head-shown", head, components.MotionNormal)
	} else {
		pane.Jump("head-shown", head)
	}

	multiTab := len(leaf.Tabs) >= 2
	tabExtra := float32(0)
	if multiTab {
		tabExtra = tabStripHeight * k
	}
	side := sheetPad * k
	prose := s.Settings.Prose()
	width := max(0, r.W-2*side)
	dock := theme.DefaultLayout.DockClearance() * k
	frame := SheetFrame{
		Prose: prose, UIFontSize: s.Settings.UIFontSize, LayoutWidth: width, Inset: prose.Inset(width),
		Top:    theme.DefaultLayout.ReadingTop*k*3/2 + tabExtra,
		Bottom: dock + side, Dock: dock,
		Focus: s.OnDesk() && page.Column == s.ActiveColumn && !s.ModalOpen && !s.desk.drag.active,
		Claim: claim && s.OnDesk() && !s.ModalOpen && !s.desk.drag.active,
	}

	custom := isCustomPane(page) && s.CustomPaneView != nil
	var banner DiskBanner
	var bannerTop float32
	if !custom {
		if s.DiskStatus != nil {
			banner = s.DiskStatus(page.ID)
		}
		bannerTop = bannerAnchorTopForPane(titleLine(c), tabExtra, r.H, k)
		maxVisBanners := bannerMaxVisibleForHeight(r.H, bannerTop, k)
		bannerOffset := 0
		if s.desk.bannerCycle != nil {
			bannerOffset = s.desk.bannerCycle[page.Column]
		}
		visibleBanners, _ := activeDiskBannersWithLimit(banner, maxVisBanners, bannerOffset)
		targetTop := bannerReadingTop(frame.Top, bannerTop, len(visibleBanners), k)
		if animate {
			frame.Top = pane.AnimateTo("banner-reading-top", targetTop, ui.Animation{Duration: bannerShiftDuration, Ease: ui.EaseOut})
		} else {
			pane.Jump("banner-reading-top", targetTop)
			frame.Top = targetTop
		}
	}
	scrollShiftX := float32(0)
	if pb := pane.LayoutBounds(); pb.W > 0 {
		scrollShiftX = deskRect.X - pb.X
	}
	headerTop := titleLine(c) + tabExtra
	pane.Children(func() {
		if custom {
			ui.Column(c).Key("custom-pane-"+page.Column).Width(r.W).Shrink(0).Grow(1).MinHeight(0).
				Padding(headerTop, 0, 0, 0).
				Opacity(s.columnShows(pane, front, animate)).
				IgnoreInput(s.desk.drag.active).Children(func() {
				s.CustomPaneView(c, page, PaneFrame{
					Width:      r.W,
					Height:     max(0, r.H-headerTop),
					Top:        headerTop,
					Bottom:     0,
					UIFontSize: s.Settings.UIFontSize,
					Theme:      semantic,
					Focus:      frame.Focus,
					Claim:      frame.Claim,
				})
			})
		} else {
			ui.Column(c).Key("sheet-page-"+page.Column).Width(r.W).Shrink(0).AlignSelf(ui.Center).Grow(1).MinHeight(0).PaddingX(side).
				Opacity(s.columnShows(pane, front, animate)).
				IgnoreInput(s.desk.drag.active).Children(func() {
				if s.Sheet != nil {
					s.Sheet(c, page, frame)
				}
				atBottom := s.desk.viewport.H <= 0 || deskRect.Y+deskRect.H >= s.desk.viewport.H-40*k
				s.backlinksFooter(c, semantic, page.Column, page.ID, frame.Inset, width, r.H, atBottom, k, animate)
			})
			if s.OnDesk() && front && page.Column == s.ActiveColumn {
				s.pageRail(c, semantic, page.Column, r.W, side+frame.Inset, frame.Top, r.H-frame.Dock-16*k, k, animate)
			}
			s.diskBannerStack(c, semantic, page.Column, banner, bannerTop, prose.Measure(width), r.W, r.H, k, animate)
		}
		s.sheetHeadForPane(c, semantic, leaf.ID, page, deskRect, scrollShiftX, clip, k, lead, trail, head, animate)
		if multiTab {
			s.paneTabStrip(c, semantic, leaf, deskRect, scrollShiftX, clip, k, animate)
		}
	})
}

func (s *State) paneTabStrip(c *ui.Context, semantic theme.Theme, leaf *DeskPaneLeaf, paneRect ui.Rect, scrollShiftX float32, clip ui.Rect, k float32, animate bool) {
	stripH := tabStripHeight * k
	top := titleLine(c)
	bar := ui.Box(c).Key("pane-tabs-"+string(leaf.ID)).Absolute().
		Top(top).Left(0).Right(0).Height(stripH).
		Background(semantic.Surface.Page).
		Role(ui.RoleTabList).Label(locales.DeskPaneTabs())
	if s.desk.compose.tabStripRects == nil {
		s.desk.compose.tabStripRects = make(map[workspace.PaneID]ui.Rect)
	}
	if vis := intersectRect(ui.Rect{X: paneRect.X, Y: paneRect.Y + top, W: paneRect.W, H: stripH}, clip); vis.W > 1 && vis.H > 1 {
		s.desk.compose.tabStripRects[leaf.ID] = vis
	}

	rects := make([]ui.Rect, len(leaf.Tabs))
	bar.Children(func() {
		ui.ScrollHorizontal(c).Key("pane-tabs-scroll-"+string(leaf.ID)).
			WidthPercent(100).Height(stripH).Scrollbars(false).Children(func() {
			ui.Row(c).Key("pane-tabs-row-"+string(leaf.ID)).Height(stripH).AlignItems(ui.Center).
				PaddingX(10 * k).Gap(4 * k).Children(func() {
				for idx, tab := range leaf.Tabs {
					rects[idx] = s.paneTabItem(c, semantic, leaf.ID, idx, tab, idx == leaf.ActiveTab, paneRect, scrollShiftX, clip, stripH, k, animate)
				}
			})
		})
		// Right fade overflow gradient.
		ui.Box(c).Key("pane-tabs-fade-"+string(leaf.ID)).Absolute().
			Top(0).Right(0).Width(24*k).Height(stripH).IgnoreInput(true).
			Gradient(semantic.Surface.Page.Alpha(0), semantic.Surface.Page, 90)
		// Quiet bottom hairline.
		ui.Box(c).Key("pane-tabs-rule-"+string(leaf.ID)).Absolute().
			Bottom(0).Left(0).Right(0).Height(1).Background(semantic.Border.Variant).IgnoreInput(true)
	})
	s.desk.compose.tabRects[leaf.ID] = rects
}

func (s *State) paneTabItem(c *ui.Context, semantic theme.Theme, paneID workspace.PaneID, idx int, tab Page,
	active bool, paneRect ui.Rect, scrollShiftX float32, clip ui.Rect, stripH, k float32, animate bool) ui.Rect {
	label := tab.Title
	if label == "" {
		label = tab.ID
	}
	isDraggingThis := s.desk.drag.active && !s.desk.drag.external && s.desk.drag.singleTab && s.desk.drag.srcPane == paneID && s.desk.drag.tabIdx == idx
	row := ui.Row(c).Key(fmt.Sprintf("pane-tab-row-%s-%d-%s", paneID, idx, tab.Column)).
		Height(stripH).Shrink(0).PaddingX(4 * k).Gap(2 * k).
		AlignItems(ui.Center).Justify(ui.Center).Radius(5 * k)
	if isDraggingThis {
		row.Opacity(dragSourceDim)
	}
	hovered := row.Hovered()
	hoverAmt := components.HoverAmount(row, hovered, animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, hoverAmt)
	ink := components.Blend(semantic.Text.Muted, semantic.Text.Default, hoverAmt)
	if active {
		bg = semantic.Surface.Elevated
		ink = semantic.Text.Default
	}
	row.Background(bg)

	tabIcon, hasTabIcon := pageIcon(tab, false, GroupItem{})
	dragIcon := s.pageDragIcon(tab)
	rowBounds := row.LayoutBounds()
	rowBounds.X += scrollShiftX
	if clip.W > 0 && clip.H > 0 {
		rowBounds = intersectRect(rowBounds, clip)
	}
	row.Children(func() {
		btn := ui.ButtonBase(c.Key(fmt.Sprintf("pane-tab-%s-%d-%s", paneID, idx, tab.Column))).
			FillHeight().Shrink(0).PaddingX(4 * k).Gap(4 * k).
			AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).KeepFocus().Role(ui.RoleTab).Label(label).Selected(active)
		if isDraggingThis {
			btn.Cursor(ui.CursorGrabbing)
		} else {
			btn.Cursor(ui.CursorGrab)
		}
		bounds := btn.LayoutBounds()
		bounds.X += scrollShiftX
		btn.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button == 2 {
					s.CloseDeskTab(paneID, idx)
					return true
				}
				if ev.Button == 0 {
					s.beginPaneDragWithMeta(paneID, idx, true, label, dragIcon, bounds.X+ev.X, bounds.Y+ev.Y, ev.Time)
				}
			case ui.InputPointerMove:
				if (s.desk.drag.pending || s.desk.drag.active) && !s.desk.drag.external {
					s.updatePaneDrag(bounds.X+ev.X, bounds.Y+ev.Y, ev.Time)
					return s.desk.drag.active
				}
			case ui.InputPointerUp:
				if s.desk.drag.active && !s.desk.drag.external {
					s.updatePaneDrag(bounds.X+ev.X, bounds.Y+ev.Y, ev.Time)
					s.finishPaneDrag(ev.Canceled)
					return true
				}
				if !s.desk.drag.external {
					s.cancelPaneDrag()
				}
			}
			return false
		})
		if btn.Clicked() && !s.desk.compose.suppressTabClick && !s.desk.drag.active {
			s.SelectDeskTab(paneID, idx)
		}
		btn.ContextMenu(func(m *ui.Menu) {
			s.floatMenuItem(m, tab.Column)
			if m.Item(locales.CommandDetachTabToStrip()).Chosen() {
				s.DetachTabToStrip(paneID, idx)
			}
			m.Separator()
			if m.Item(locales.Close()).Chosen() {
				s.CloseDeskTab(paneID, idx)
			}
		})
		btn.Children(func() {
			if hasTabIcon {
				ui.Icon(c, tabIcon.SVG()).FontSize(13 * k).TextColor(ink).Shrink(0)
			}
			ui.Text(c, label).Font(theme.UIFontFamily).FontSize(tabLabelSize * k).
				TextColor(ink).SingleLine().MaxWidth(180 * k)
		})
		if hovered && !s.desk.drag.active && s.FloatColumnID != nil {
			s.floatButton(c, semantic, tab.Column, scrollShiftX, k, animate)
		}
		// Close button is a sibling of btn so clicking or nudging × NEVER starts a tab drag.
		if hovered || active {
			closeVis := hoverAmt
			closeBtn := ui.ButtonBase(c.Key(fmt.Sprintf("pane-tab-close-%s-%d", paneID, idx))).
				Size(16*k, 16*k).Radius(3*k).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label(locales.DeskCloseTabNamed(label)).Opacity(closeVis)
			cb := closeBtn.LayoutBounds()
			cb.X += scrollShiftX
			s.noteDeskControl(cb)
			if closeBtn.Clicked() {
				s.cancelPaneDrag()
				s.CloseDeskTab(paneID, idx)
			}
			closeBtn.Children(func() {
				ui.Icon(c, components.IconClose.SVG()).FontSize(10 * k).TextColor(semantic.Icon.Muted)
			})
		}
		if active {
			ui.Box(c).Key("pane-tab-underline").Absolute().
				Bottom(0).Left(6*k).Right(6*k).Height(tabUnderlineH).
				Background(semantic.Accent.Foreground).IgnoreInput(true)
		}
	})
	return rowBounds
}
