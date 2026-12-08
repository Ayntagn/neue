package shell

import (
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// The strip holds a column for each open sheet, each a page written in
// where it stands. The sheet in front is the one the writing actions act
// on; the pointer coming onto another, or writing in it, brings it in
// front (desk_front.go), and the strip goes as far as brings one that
// comes in front otherwise into view.

// sheetPad is the room beside a sheet's page in its column and below it
// past the writing dock, at the reference type size.
const sheetPad = 16

// openColumn is an open sheet's column, w wide: its page, set at reading
// measure in the width settled the column comes to and centered in the
// column, so as the column opens out or closes up its text moves with it,
// set once, and its head (sheetHead) over it.
func (s *State) openColumn(c *ui.Context, semantic theme.Theme, page Page, w, settled, origin float32, enter, animate bool) {
	size := components.UIFontSize(c)
	k := size / theme.DefaultUIFontSize
	col, front, shown := s.column(c, deskColumn{sheet: page.ID, column: page.Column}, w, settled, origin, enter, animate)
	col.Role(ui.RoleGroup).Label(page.Title).Clip().Background(semantic.Surface.Page)
	if s.deskColumnCulled(col, page.Column, shown) {
		return
	}
	// The keyboard comes to it as the pointer does (desk_front.go).
	claim := !s.ModalOpen && s.desk.claim == page.Column
	if claim {
		s.desk.claim = ""
	}
	// Its head floats over the page's reading margin (headShown).
	lead, trail := clearOfControls(c, shown)
	head := s.headShown(c, col)
	if animate {
		head = components.Follow(col, "head-shown", head, components.MotionNormal)
	} else {
		col.Jump("head-shown", head)
	}
	side := sheetPad * k
	prose := s.Settings.Prose()
	width := max(0, settled-2*side)
	dock := theme.DefaultLayout.DockClearance() * k
	frame := SheetFrame{
		Prose: prose, UIFontSize: s.Settings.UIFontSize, LayoutWidth: width, Inset: prose.Inset(width),
		Top:    theme.DefaultLayout.ReadingTop * k * 3 / 2,
		Bottom: dock + side, Dock: dock,
		Focus: s.OnDesk() && page.Column == s.ActiveColumn && !s.ModalOpen, Claim: claim && s.OnDesk() && !s.ModalOpen,
	}
	colH := s.desk.viewport.H
	if colH <= 0 {
		_, colH = c.Size()
	}
	var paneID workspace.PaneID
	var paneRect ui.Rect
	if leaf, _ := s.desk.compose.findColumn(page.Column); leaf != nil {
		paneID = leaf.ID
		paneRect = ui.Rect{X: shown.X, Y: 0, W: shown.W, H: colH}
		if paneRect.W <= 0 {
			paneRect.W = w
		}
		if s.desk.compose.leafRects == nil {
			s.desk.compose.leafRects = make(map[workspace.PaneID]paneGeometry)
		}
		idx := s.columnIndex(deskColumn{column: page.Column}.key())
		s.desk.compose.leafRects[paneID] = paneGeometry{
			ID:              paneID,
			Rect:            paneRect,
			HasLeftSibling:  idx > 0,
			HasRightSibling: idx >= 0 && idx < len(s.desk.columns)-1,
			TabCount:        len(leaf.Tabs),
		}
		if over, dropped, droppedOK := dragOn(col, takes{sheets: true}); over || droppedOK {
			px, py, _ := col.PointerPosition()
			target := resolveDropTargetForPane(s.desk.compose.leafRects[paneID], len(s.desk.columns), "", false, paneRect.X+px, paneRect.Y+py)
			if over {
				s.desk.externalDrop = target
			}
			if droppedOK && target.Zone != workspace.ZoneNone {
				for _, id := range s.carried(dropped) {
					s.DropDeskSheet(id, paneID, target.Zone)
				}
				s.delivered(dropped)
			}
		}
	}
	var banner DiskBanner
	if s.DiskStatus != nil {
		banner = s.DiskStatus(page.ID)
	}
	bannerTop := bannerAnchorTopForPane(titleLine(c), 0, colH, k)
	maxVisBanners := bannerMaxVisibleForHeight(colH, bannerTop, k)
	bannerOffset := 0
	if s.desk.bannerCycle != nil {
		bannerOffset = s.desk.bannerCycle[page.Column]
	}
	visibleBanners, _ := activeDiskBannersWithLimit(banner, maxVisBanners, bannerOffset)
	targetTop := bannerReadingTop(frame.Top, bannerTop, len(visibleBanners), k)
	if animate {
		frame.Top = col.AnimateTo("banner-reading-top", targetTop, ui.Animation{Duration: bannerShiftDuration, Ease: ui.EaseOut})
	} else {
		col.Jump("banner-reading-top", targetTop)
		frame.Top = targetTop
	}
	colW := settled
	if colW <= 0 {
		colW, _ = c.Size()
	}
	readingMeasure := prose.Measure(max(0, colW-2*side))
	col.Children(func() {
		ui.Column(c).Key("sheet-page").Width(settled).Shrink(0).AlignSelf(ui.Center).Grow(1).MinHeight(0).PaddingX(side).
			Opacity(s.columnShows(col, front, animate)).Children(func() {
			if s.Sheet != nil {
				s.Sheet(c, page, frame)
			}
			s.backlinksFooter(c, semantic, page.Column, page.ID, frame.Inset, width, colH, true, k, animate)
		})
		if s.OnDesk() && front && page.Column == s.ActiveColumn {
			s.pageRail(c, semantic, page.Column, settled, side+frame.Inset, frame.Top, colH-frame.Dock-16*k, k, animate)
		}
		s.diskBannerStack(c, semantic, page.Column, banner, bannerTop, readingMeasure, colW, colH, k, animate)
		s.sheetHeadForPane(c, semantic, paneID, page, paneRect, k, lead, trail, head, animate)
	})
}

// headRest is how much of a column's head shows at rest, the pointer off
// it: enough to find the way back to the field, quiet enough to write
// beside. headQuiet is how long after the last input the heads come back.
const (
	headRest  = 0.35
	headQuiet = 2 * time.Second
)

// headShown is how much of col's head shows: whole while the pointer is
// on the column, at rest dimmed, and none while the writer writes, on any
// sheet, until headQuiet after.
func (s *State) headShown(c *ui.Context, col ui.Element) float32 {
	if s.Wrote != nil {
		// The page tells when on its own clock; the head goes by the
		// frame's, from the frame that first saw the page written.
		if wrote := s.Wrote(); !wrote.Equal(s.desk.wrote) {
			s.desk.wrote, s.desk.wroteAt = wrote, c.Now()
		}
		if since := c.Now().Sub(s.desk.wroteAt); !s.desk.wroteAt.IsZero() && since < headQuiet {
			c.After(headQuiet - since)
			return 0
		}
	}
	if col.Hovered() {
		return 1
	}
	return headRest
}

// sheetHead is a sheet's head (columnHead): its group's mark and its
// title, and what closes it, at the type's size k.
func (s *State) sheetHead(c *ui.Context, semantic theme.Theme, page Page, k, lead, trail, shown float32, animate bool) ui.Element {
	return s.sheetHeadForPane(c, semantic, "", page, ui.Rect{}, k, lead, trail, shown, animate)
}

func (s *State) sheetHeadForPane(c *ui.Context, semantic theme.Theme, paneID workspace.PaneID, page Page,
	paneRect ui.Rect, k, lead, trail, shown float32, animate bool) ui.Element {
	group, grouped := s.groupOf(page.ID)
	ink, muted := groupInk(semantic, group, semantic.Icon.Muted), semantic.Text.Muted
	info := func() {
		row := ui.Row(c).Key("sheet-info").AlignItems(ui.Center).Gap(6 * k).PaddingX(10 * k)
		row.Children(func() {
			if paneID != "" {
				grip := ui.Row(c).Key("pane-drag-handle-"+string(paneID)).
					Size(18*k, 20*k).Radius(4*k).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
					Cursor(ui.CursorGrab).Label(locales.OffersMove())
				gb := grip.LayoutBounds()
				grip.HandleInput(func(ev ui.InputEvent) bool {
					switch ev.Kind {
					case ui.InputPointerDown:
						if ev.Button == 0 {
							s.beginPaneDrag(paneID, -1, false, gb.X+ev.X, gb.Y+ev.Y, ev.Time)
							return true
						}
					case ui.InputPointerMove:
						if s.desk.drag.pending || s.desk.drag.active {
							s.updatePaneDrag(gb.X+ev.X, gb.Y+ev.Y, ev.Time)
							return true
						}
					case ui.InputPointerUp:
						if s.desk.drag.pending || s.desk.drag.active {
							s.updatePaneDrag(gb.X+ev.X, gb.Y+ev.Y, ev.Time)
							s.finishPaneDrag(ev.Canceled)
							return true
						}
					}
					return false
				})
				gh := components.HoverAmount(grip, grip.Hovered(), animate)
				gripInk := components.Blend(semantic.Icon.Muted.Alpha(0.55), semantic.Icon.Default, gh)
				grip.Children(func() {
					ui.Icon(c, components.IconGrip.SVG()).FontSize(12 * k).TextColor(gripInk)
				})
			}
			if s.OnToggleFileTree != nil {
				icon := components.IconFolder
				if grouped {
					icon = groupIcon(group)
				}
				iconInk := ink
				if s.FileTreeOpen {
					iconInk = semantic.Accent.Foreground
				}
				treeBtn := ui.ButtonBase(c.Key("sheet-file-tree-"+page.Column)).
					Size(22*k, 22*k).Radius(5*k).Shrink(0).
					AlignItems(ui.Center).Justify(ui.Center).
					FocusRing(false).KeepFocus().Checked(s.FileTreeOpen).
					Label(locales.FileTreeTitle())
				fh := components.HoverAmount(treeBtn, treeBtn.Hovered(), animate)
				treeBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, fh))
				components.Hint(c, semantic, treeBtn, locales.FileTreeTooltip(), "", components.HintBelow)
				if treeBtn.Clicked() {
					s.OnToggleFileTree()
				}
				treeBtn.Children(func() {
					ic := ui.Icon(c, icon.SVG()).FontSize(14 * k).Shrink(0).TextColor(iconInk)
					if s.FileTreeOpen {
						ic.Translate(0, -1.5*k)
						ui.Row(c).Key("sheet-file-tree-dot-row-"+page.Column).Absolute().
							Bottom(0.5*k).Left(0).Right(0).Justify(ui.Center).IgnoreInput(true).Children(func() {
							ui.Box(c).Key("sheet-file-tree-dot-"+page.Column).
								Size(4*k, 4*k).Radius(2*k).
								Background(semantic.Accent.Foreground).IgnoreInput(true)
						})
					}
				})
			} else if grouped {
				ui.Icon(c, groupIcon(group).SVG()).FontSize(14 * k).Shrink(0).TextColor(ink)
			}
			components.CenteredLabel(c, page.Title, theme.TextSmall, muted).MaxWidth(240 * k)
			if s.IsSourceMode(page.Column) {
				ui.Box(c).Key("source-tag-"+page.Column).PaddingX(5*k).PaddingY(1.5*k).Radius(4*k).
					Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Shrink(0).Children(func() {
					ui.Text(c, locales.SheetTagSource()).Font(theme.UIFontFamily).FontSize(11 * k).
						TextColor(semantic.Text.Muted).NoWrap()
				})
			}
			if s.DiskStatus != nil {
				st := s.DiskStatus(page.ID)
				if st.Missing {
					ui.Box(c).Key("missing-tag-"+page.Column).PaddingX(5*k).PaddingY(1.5*k).Radius(4*k).
						Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Shrink(0).Children(func() {
						ui.Text(c, locales.SheetTagMissing()).Font(theme.UIFontFamily).FontSize(11 * k).
							TextColor(semantic.Text.Muted).NoWrap()
					})
				}
				if op := savedCaptionOpacity(st.SavedAt, c.Now()); op > 0 {
					c.AnimationFrame()
					components.CenteredLabel(c, locales.SheetSaved(), theme.TextXSmall, semantic.Text.Muted).
						Key("saved-caption-"+page.Column).Opacity(op).Shrink(0)
				}
			}
		})
	}
	// It names its sheet, which its tooltip need not.
	band := s.columnHead(c, semantic, "sheet-head", lead, trail, shown, info, chromeButton{
		key: "sheet-close-" + page.Column, label: locales.CloseNamed(page.Title), tooltip: locales.CloseSheet(),
		binding: s.binding("page.close"), side: components.HintBelow,
		action: func() { s.CloseColumn(page.Column) },
	}, s.deskMenu(page), animate)
	// Let ordinary drags on the title bar reach native DragWindow(); only
	// Alt-drag (⌥-drag) anywhere on the title bar initiates pane movement.
	if paneID != "" {
		bb := band.LayoutBounds()
		band.HandleInput(func(ev ui.InputEvent) bool {
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button == 0 && ev.Mods&ui.Alt != 0 {
					s.beginPaneDrag(paneID, -1, false, bb.X+ev.X, bb.Y+ev.Y, ev.Time)
					return true
				}
			case ui.InputPointerMove:
				if s.desk.drag.pending || s.desk.drag.active {
					s.updatePaneDrag(bb.X+ev.X, bb.Y+ev.Y, ev.Time)
					return true
				}
			case ui.InputPointerUp:
				if s.desk.drag.pending || s.desk.drag.active {
					s.updatePaneDrag(bb.X+ev.X, bb.Y+ev.Y, ev.Time)
					s.finishPaneDrag(ev.Canceled)
					return true
				}
			}
			return false
		})
	}
	return band
}

// savedCaptionOpacity computes the quiet 90ms fade-in, 900ms hold, 280ms
// fade-out opacity for the explicit-save ("Saved") title caption.
func savedCaptionOpacity(savedAt, now time.Time) float32 {
	if savedAt.IsZero() {
		return 0
	}
	const (
		fadeIn  = 90 * time.Millisecond
		hold    = 900 * time.Millisecond
		fadeOut = 280 * time.Millisecond
		total   = fadeIn + hold + fadeOut
	)
	elapsed := now.Sub(savedAt)
	if elapsed < 0 || elapsed >= total {
		return 0
	}
	switch {
	case elapsed < fadeIn:
		return float32(elapsed) / float32(fadeIn)
	case elapsed < fadeIn+hold:
		return 1
	default:
		return 1 - float32(elapsed-fadeIn-hold)/float32(fadeOut)
	}
}

// deskColumnCulled reports whether an off-viewport sheet column can skip
// building its page editor subtree while preserving its column slot width:
// on the desk, one a view or more out of it; away from it, any out of it.
// Which rule holds changes with the desk being left or come to, never on
// the way: the desk is one picture then (leanDesk), drawn again whole
// whenever what it holds changes, so a change in its last frames would
// stall it just short of its place.
func (s *State) deskColumnCulled(col ui.Element, column string, shown ui.Rect) bool {
	if shown.W <= 0 || s.desk.viewport.W <= 0 || column == s.ActiveColumn || col.FocusWithin() {
		return false
	}
	vw := s.desk.viewport.W
	if !s.OnDesk() {
		return shown.X+shown.W <= 0 || shown.X >= vw
	}
	return shown.X+shown.W < -vw || shown.X > 2*vw
}

// groupOf is the group a sheet is filed in.
func (s *State) groupOf(sheet string) (GroupItem, bool) {
	if s.Library == nil {
		return GroupItem{}, false
	}
	id := s.Library.SheetGroup(sheet)
	if id == "" {
		return GroupItem{}, false
	}
	return s.Library.Group(id)
}

// openPage is the open sheet id, or one of that id alone.
func (s *State) openPage(id string) Page {
	for _, page := range s.Open {
		if page.ID == id {
			return page
		}
	}
	return Page{ID: id}
}

// isOpen reports whether a sheet is open.
func (s *State) isOpen(id string) bool {
	for _, page := range s.Open {
		if page.ID == id {
			return true
		}
	}
	return false
}
