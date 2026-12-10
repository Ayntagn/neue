package shell

import (
	"slices"

	"github.com/caelyreth/incipit/internal/app/workspace"
)

func (c *deskCompose) findColumn(col string) (*DeskPaneLeaf, int) {
	if c.root == nil || col == "" {
		return nil, -1
	}
	for _, leaf := range c.root.Leaves() {
		for idx, tab := range leaf.Tabs {
			if tab.Column == col {
				return leaf, idx
			}
		}
	}
	return nil, -1
}

func (c *deskCompose) parentOf(targetID workspace.PaneID) (*DeskPaneNode, bool) {
	if c.root == nil || c.root.NodeID() == targetID {
		return nil, false
	}
	return findComposeParent(c.root, targetID)
}

func findComposeParent(cur *DeskPaneNode, targetID workspace.PaneID) (*DeskPaneNode, bool) {
	if cur == nil || cur.Split == nil {
		return nil, false
	}
	if cur.Split.First.NodeID() == targetID || cur.Split.Second.NodeID() == targetID {
		return cur, true
	}
	if p, ok := findComposeParent(cur.Split.First, targetID); ok {
		return p, true
	}
	return findComposeParent(cur.Split.Second, targetID)
}

func (c *deskCompose) replaceNode(targetID workspace.PaneID, replacement *DeskPaneNode) bool {
	if c.root == nil {
		return false
	}
	if c.root.NodeID() == targetID {
		c.root = replacement
		return true
	}
	parent, ok := c.parentOf(targetID)
	if !ok || parent.Split == nil {
		return false
	}
	if parent.Split.First.NodeID() == targetID {
		parent.Split.First = replacement
		return true
	}
	if parent.Split.Second.NodeID() == targetID {
		parent.Split.Second = replacement
		return true
	}
	return false
}

func (c *deskCompose) wrapLeaf(leafID workspace.PaneID, axis workspace.SplitAxis, sibling *DeskPaneNode, siblingFirst bool) bool {
	target := c.root.FindNode(leafID)
	if target == nil {
		return false
	}
	first, second := target, sibling
	if siblingFirst {
		first, second = sibling, target
	}
	split := &DeskPaneNode{Split: &DeskPaneSplit{
		ID:     c.nextSplitID(),
		Axis:   axis,
		Ratio:  workspace.DefaultSplitRatio,
		First:  first,
		Second: second,
	}}
	return c.replaceNode(leafID, split)
}

func (c *deskCompose) detachLeaf(leafID workspace.PaneID) (*DeskPaneNode, bool) {
	if c.root == nil {
		return nil, false
	}
	if c.root.NodeID() == leafID {
		removed := c.root
		c.root = nil
		return removed, true
	}
	parent, ok := c.parentOf(leafID)
	if !ok || parent.Split == nil {
		return nil, false
	}
	var removed, sibling *DeskPaneNode
	if parent.Split.First.NodeID() == leafID {
		removed, sibling = parent.Split.First, parent.Split.Second
	} else {
		removed, sibling = parent.Split.Second, parent.Split.First
	}
	c.replaceNode(parent.NodeID(), sibling)
	return removed, true
}

func (s *State) syncOpenFromTree() {
	c := &s.desk.compose
	if c.root == nil {
		s.Open = nil
		return
	}
	var open []Page
	for _, leaf := range c.root.Leaves() {
		open = append(open, leaf.Tabs...)
	}
	s.Open = open
}

func (s *State) focusDeskPage(page Page) {
	s.ActivePage, s.ActiveColumn = page.ID, page.Column
	s.desk.at = deskColumn{column: page.Column}.key()
	s.desk.front = page.Column
	if !s.Typing() {
		s.desk.claim = page.Column
	}
	if s.SelectColumn != nil {
		s.SelectColumn(page.Column)
	}
}

func (s *State) frontDeskPane() (workspace.PaneID, bool) {
	s.syncCompose()
	if leaf, _ := s.desk.compose.findColumn(s.ActiveColumn); leaf != nil {
		return leaf.ID, true
	}
	if s.desk.compose.root != nil {
		if leaves := s.desk.compose.root.Leaves(); len(leaves) > 0 {
			return leaves[0].ID, true
		}
	}
	return "", false
}

func (s *State) placePageInTree(page Page, dstPane workspace.PaneID, zone workspace.DropZone) bool {
	c := &s.desk.compose
	if c.root == nil {
		c.root = &DeskPaneNode{Leaf: &DeskPaneLeaf{ID: c.nextPaneID(), Tabs: []Page{page}, ActiveTab: 0}}
		return true
	}
	dst := c.root.FindLeaf(dstPane)
	if dst == nil {
		return false
	}
	if zone == workspace.ZoneStackTab {
		dst.Tabs = append(dst.Tabs, page)
		dst.ActiveTab = len(dst.Tabs) - 1
		c.composed = true
		c.preferStrip = false
		return true
	}
	newLeaf := &DeskPaneNode{Leaf: &DeskPaneLeaf{ID: c.nextPaneID(), Tabs: []Page{page}, ActiveTab: 0}}
	switch zone {
	case workspace.ZoneBefore, workspace.ZoneSplitLeft:
		c.wrapLeaf(dstPane, workspace.AxisHorizontal, newLeaf, true)
		if zone == workspace.ZoneSplitLeft {
			c.composed = true
			c.preferStrip = false
		} else if !c.has2DNode(c.root) {
			c.composed = false
			c.preferStrip = true
		}
	case workspace.ZoneAfter, workspace.ZoneSplitRight:
		c.wrapLeaf(dstPane, workspace.AxisHorizontal, newLeaf, false)
		if zone == workspace.ZoneSplitRight {
			c.composed = true
			c.preferStrip = false
		} else if !c.has2DNode(c.root) {
			c.composed = false
			c.preferStrip = true
		}
	case workspace.ZoneSplitTop:
		c.wrapLeaf(dstPane, workspace.AxisVertical, newLeaf, true)
		c.composed = true
		c.preferStrip = false
	case workspace.ZoneSplitBottom:
		c.wrapLeaf(dstPane, workspace.AxisVertical, newLeaf, false)
		c.composed = true
		c.preferStrip = false
	default:
		return false
	}
	return true
}

// SplitPaneVertical splits paneID vertically (down, ⌘⇧\) duplicating its active sheet.
func (s *State) SplitPaneVertical(paneID workspace.PaneID) bool {
	return s.splitDeskPane(paneID, workspace.ZoneSplitBottom)
}

// SplitPaneHorizontal splits paneID horizontally (right, ⌘\) duplicating its active sheet.
func (s *State) SplitPaneHorizontal(paneID workspace.PaneID) bool {
	return s.splitDeskPane(paneID, workspace.ZoneSplitRight)
}

// SplitActiveVertical splits the active pane vertically (down, ⌘⇧\).
func (s *State) SplitActiveVertical() bool {
	paneID, ok := s.frontDeskPane()
	if !ok {
		return false
	}
	return s.SplitPaneVertical(paneID)
}

// SplitActiveHorizontal splits the active pane horizontally (right, ⌘\).
func (s *State) SplitActiveHorizontal() bool {
	paneID, ok := s.frontDeskPane()
	if !ok {
		return false
	}
	return s.SplitPaneHorizontal(paneID)
}

func (s *State) splitDeskPane(paneID workspace.PaneID, zone workspace.DropZone) bool {
	s.syncCompose()
	c := &s.desk.compose
	leaf := c.root.FindLeaf(paneID)
	if leaf == nil {
		return false
	}
	active, ok := leaf.Active()
	if !ok {
		return false
	}
	if s.SplitColumnID != nil {
		c.pending = pendingComposeDrop{active: true, dstPane: paneID, zone: zone, sheetID: active.ID}
		s.SplitColumnID(active.Column)
		s.syncCompose()
		s.notifyTreeChanged()
		return true
	}
	dup := Page{ID: active.ID, Column: c.nextSyntheticColumn(active.ID), Title: active.Title, Kind: active.Kind, Icon: active.Icon}
	if !s.placePageInTree(dup, paneID, zone) {
		return false
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	s.focusDeskPage(dup)
	return true
}

// StackPaneSheet stacks page onto paneID as a new tab and activates it.
func (s *State) StackPaneSheet(paneID workspace.PaneID, page Page) bool {
	s.syncCompose()
	c := &s.desk.compose
	if page.Column == "" {
		page.Column = c.nextSyntheticColumn(page.ID)
	}
	if !s.placePageInTree(page, paneID, workspace.ZoneStackTab) {
		return false
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	s.focusDeskPage(page)
	return true
}

// DropDeskSheet drops sheetID (from Field or Tray) onto dstPane at zone.
func (s *State) DropDeskSheet(sheetID string, dstPane workspace.PaneID, zone workspace.DropZone) bool {
	if sheetID == "" || zone == workspace.ZoneNone {
		return false
	}
	s.syncCompose()
	c := &s.desk.compose
	if s.Library != nil {
		before := len(s.Open)
		c.pending = pendingComposeDrop{active: true, dstPane: dstPane, zone: zone, sheetID: sheetID}
		s.Library.OpenSheet(sheetID, true)
		if len(s.Open) > before {
			s.syncCompose()
			s.syncOpenFromTree()
			s.notifyTreeChanged()
			return true
		}
		// Sheet may already be open in another pane; move/stack it if found.
		c.pending = pendingComposeDrop{}
		for _, leaf := range c.root.Leaves() {
			for idx, tab := range leaf.Tabs {
				if tab.ID == sheetID {
					if leaf.ID == dstPane && len(leaf.Tabs) == 1 {
						return false
					}
					return s.MoveDeskTab(leaf.ID, idx, dstPane, zone)
				}
			}
		}
	}
	title := sheetID
	if sh, ok := s.shownSheet(sheetID); ok {
		title = sheetTitle(sh)
	}
	page := Page{ID: sheetID, Column: c.nextSyntheticColumn(sheetID), Title: title}
	if !s.placePageInTree(page, dstPane, zone) {
		return false
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	s.focusDeskPage(page)
	return true
}

// MoveDeskPane moves srcPane relative to dstPane at zone.
func (s *State) MoveDeskPane(srcPane, dstPane workspace.PaneID, zone workspace.DropZone) bool {
	s.syncCompose()
	c := &s.desk.compose
	if c.root == nil || srcPane == "" || dstPane == "" || srcPane == dstPane || zone == workspace.ZoneNone {
		return false
	}
	srcLeaf := c.root.FindLeaf(srcPane)
	dstLeaf := c.root.FindLeaf(dstPane)
	if srcLeaf == nil || dstLeaf == nil {
		return false
	}
	if zone == workspace.ZoneBefore || zone == workspace.ZoneAfter {
		if parent, ok := c.parentOf(srcPane); ok && parent.Split != nil {
			sp := parent.Split
			direct := (sp.First.NodeID() == srcPane && sp.Second.NodeID() == dstPane) ||
				(sp.Second.NodeID() == srcPane && sp.First.NodeID() == dstPane)
			if direct && sp.Axis == workspace.AxisHorizontal {
				wantFirst := zone == workspace.ZoneBefore
				isFirst := sp.First.NodeID() == srcPane
				if wantFirst != isFirst {
					sp.First, sp.Second = sp.Second, sp.First
					sp.Ratio = workspace.ClampSplitRatio(1-sp.Ratio, 0, 0)
					s.syncOpenFromTree()
					s.notifyTreeChanged()
				}
				if active, ok := srcLeaf.Active(); ok {
					s.focusDeskPage(active)
				}
				return true
			}
		}
	}
	detached, ok := c.detachLeaf(srcPane)
	if !ok || detached == nil || detached.Leaf == nil {
		return false
	}
	src := detached.Leaf
	dst := c.root.FindLeaf(dstPane)
	if dst == nil {
		return false
	}
	switch zone {
	case workspace.ZoneStackTab:
		base := len(dst.Tabs)
		dst.Tabs = append(dst.Tabs, src.Tabs...)
		off := max(0, min(src.ActiveTab, len(src.Tabs)-1))
		dst.ActiveTab = base + off
		c.composed = true
		c.preferStrip = false
		s.syncOpenFromTree()
		s.notifyTreeChanged()
		s.focusDeskPage(dst.Tabs[dst.ActiveTab])
		return true
	case workspace.ZoneBefore, workspace.ZoneSplitLeft:
		c.wrapLeaf(dstPane, workspace.AxisHorizontal, detached, true)
		if zone == workspace.ZoneSplitLeft {
			c.composed = true
			c.preferStrip = false
		}
	case workspace.ZoneAfter, workspace.ZoneSplitRight:
		c.wrapLeaf(dstPane, workspace.AxisHorizontal, detached, false)
		if zone == workspace.ZoneSplitRight {
			c.composed = true
			c.preferStrip = false
		}
	case workspace.ZoneSplitTop:
		c.wrapLeaf(dstPane, workspace.AxisVertical, detached, true)
		c.composed = true
		c.preferStrip = false
	case workspace.ZoneSplitBottom:
		c.wrapLeaf(dstPane, workspace.AxisVertical, detached, false)
		c.composed = true
		c.preferStrip = false
	default:
		return false
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	if active, ok := src.Active(); ok {
		s.focusDeskPage(active)
	}
	return true
}

// MoveDeskTab moves tabIdx from srcPane onto dstPane at zone.
func (s *State) MoveDeskTab(srcPane workspace.PaneID, tabIdx int, dstPane workspace.PaneID, zone workspace.DropZone) bool {
	s.syncCompose()
	c := &s.desk.compose
	if c.root == nil || srcPane == "" || dstPane == "" || zone == workspace.ZoneNone {
		return false
	}
	srcLeaf := c.root.FindLeaf(srcPane)
	dstLeaf := c.root.FindLeaf(dstPane)
	if srcLeaf == nil || dstLeaf == nil || tabIdx < 0 || tabIdx >= len(srcLeaf.Tabs) {
		return false
	}
	if len(srcLeaf.Tabs) == 1 {
		if srcPane == dstPane {
			return false
		}
		return s.MoveDeskPane(srcPane, dstPane, zone)
	}
	if srcPane == dstPane && zone == workspace.ZoneStackTab {
		return false
	}
	tab := srcLeaf.Tabs[tabIdx]
	srcLeaf.Tabs = slices.Delete(srcLeaf.Tabs, tabIdx, tabIdx+1)
	if srcLeaf.ActiveTab >= len(srcLeaf.Tabs) {
		srcLeaf.ActiveTab = len(srcLeaf.Tabs) - 1
	} else if srcLeaf.ActiveTab > tabIdx {
		srcLeaf.ActiveTab--
	}
	if !s.placePageInTree(tab, dstPane, zone) {
		return false
	}
	if zone == workspace.ZoneBefore || zone == workspace.ZoneAfter {
		c.composed = c.has2DNode(c.root)
		c.preferStrip = !c.composed
	} else {
		c.composed = true
		c.preferStrip = false
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	s.focusDeskPage(tab)
	return true
}

// DetachTabToStrip pops tabIdx out of paneID into an adjacent horizontal
// sliding column (and transitions the Desk into horizontally sliding pages if
// no other 2D splits or multi-tab panes remain).
func (s *State) DetachTabToStrip(paneID workspace.PaneID, tabIdx int) bool {
	return s.MoveDeskTab(paneID, tabIdx, paneID, workspace.ZoneAfter)
}

// DetachActiveTabToStrip pops the active tab of the front pane out into a
// side-by-side sliding column when the front pane holds multiple stacked tabs.
func (s *State) DetachActiveTabToStrip() bool {
	paneID, ok := s.frontDeskPane()
	if !ok {
		return false
	}
	leaf := s.desk.compose.root.FindLeaf(paneID)
	if leaf == nil || len(leaf.Tabs) <= 1 {
		return false
	}
	idx := max(0, min(leaf.ActiveTab, len(leaf.Tabs)-1))
	return s.DetachTabToStrip(paneID, idx)
}

// ReorderDeskTab reorders a tab within paneID.
func (s *State) ReorderDeskTab(paneID workspace.PaneID, fromIdx, toIdx int) bool {
	s.syncCompose()
	leaf := s.desk.compose.root.FindLeaf(paneID)
	if leaf == nil || fromIdx < 0 || fromIdx >= len(leaf.Tabs) || toIdx < 0 || toIdx >= len(leaf.Tabs) {
		return false
	}
	if fromIdx == toIdx {
		return true
	}
	tab := leaf.Tabs[fromIdx]
	leaf.Tabs = slices.Delete(leaf.Tabs, fromIdx, fromIdx+1)
	leaf.Tabs = slices.Insert(leaf.Tabs, toIdx, tab)
	switch {
	case leaf.ActiveTab == fromIdx:
		leaf.ActiveTab = toIdx
	case fromIdx < leaf.ActiveTab && leaf.ActiveTab <= toIdx:
		leaf.ActiveTab--
	case toIdx <= leaf.ActiveTab && leaf.ActiveTab < fromIdx:
		leaf.ActiveTab++
	}
	s.syncOpenFromTree()
	s.notifyTreeChanged()
	return true
}

// SelectDeskTab selects tab idx in paneID and brings it in front.
func (s *State) SelectDeskTab(paneID workspace.PaneID, idx int) bool {
	s.syncCompose()
	leaf := s.desk.compose.root.FindLeaf(paneID)
	if leaf == nil || idx < 0 || idx >= len(leaf.Tabs) {
		return false
	}
	changed := leaf.ActiveTab != idx
	leaf.ActiveTab = idx
	if changed {
		s.notifyTreeChanged()
	}
	s.focusDeskPage(leaf.Tabs[idx])
	return true
}

// CycleDeskTab cycles tabs in paneID (or the active pane when paneID is empty).
func (s *State) CycleDeskTab(paneID workspace.PaneID, delta int) bool {
	s.syncCompose()
	if paneID == "" {
		id, ok := s.frontDeskPane()
		if !ok {
			return false
		}
		paneID = id
	}
	leaf := s.desk.compose.root.FindLeaf(paneID)
	if leaf == nil || len(leaf.Tabs) <= 1 {
		return false
	}
	n := len(leaf.Tabs)
	next := ((leaf.ActiveTab+delta)%n + n) % n
	return s.SelectDeskTab(paneID, next)
}

// CloseDeskTab closes tab idx in paneID, collapsing the pane if it was the last tab.
func (s *State) CloseDeskTab(paneID workspace.PaneID, idx int) bool {
	s.syncCompose()
	c := &s.desk.compose
	leaf := c.root.FindLeaf(paneID)
	if leaf == nil || idx < 0 || idx >= len(leaf.Tabs) {
		return false
	}
	tab := leaf.Tabs[idx]
	if s.CloseColumnID != nil {
		s.CloseColumnID(tab.Column)
		s.syncCompose()
		s.notifyTreeChanged()
		return true
	}
	leaf.Tabs = slices.Delete(leaf.Tabs, idx, idx+1)
	if len(leaf.Tabs) == 0 {
		c.detachLeaf(paneID)
	} else if leaf.ActiveTab >= len(leaf.Tabs) {
		leaf.ActiveTab = len(leaf.Tabs) - 1
	} else if leaf.ActiveTab > idx {
		leaf.ActiveTab--
	}
	s.syncOpenFromTree()
	if c.root == nil || (c.root.IsLeaf() && len(c.root.Leaf.Tabs) == 1) {
		c.composed = false
	}
	s.notifyTreeChanged()
	if s.ActiveColumn == tab.Column {
		if len(leaf.Tabs) > 0 {
			s.focusDeskPage(leaf.Tabs[leaf.ActiveTab])
		} else if len(s.Open) > 0 {
			s.focusDeskPage(s.Open[0])
		} else {
			s.ActivePage, s.ActiveColumn = "", ""
		}
	}
	return true
}

// SetDeskSplitRatio updates splitID's ratio, clamped to [0.1, 0.9].
func (s *State) SetDeskSplitRatio(splitID workspace.PaneID, ratio float32) bool {
	return s.SetDeskSplitRatioForExtent(splitID, ratio, 0)
}

// SetDeskSplitRatioForExtent updates splitID's ratio clamped against extent
// and bottom-up subtree minimum extents.
func (s *State) SetDeskSplitRatioForExtent(splitID workspace.PaneID, ratio, extent float32) bool {
	s.syncCompose()
	c := &s.desk.compose
	sp := c.root.FindSplit(splitID)
	if sp == nil {
		return false
	}
	var minFirst, minSecond float32
	if sp.Axis == workspace.AxisVertical {
		minFirst, minSecond = sp.First.MinHeight(columnGap), sp.Second.MinHeight(columnGap)
	} else {
		minFirst, minSecond = sp.First.MinWidth(columnGap), sp.Second.MinWidth(columnGap)
	}
	clamped := workspace.ClampSplitRatioForMins(ratio, extent, minFirst, minSecond)
	changed := sp.Ratio != clamped
	sp.Ratio = clamped
	if clamped != workspace.DefaultSplitRatio {
		c.composed = true
	}
	if changed {
		s.notifyTreeChanged()
	}
	return true
}

// EqualizeDeskSplit resets splitID's ratio to 0.5.
func (s *State) EqualizeDeskSplit(splitID workspace.PaneID) bool {
	s.syncCompose()
	sp := s.desk.compose.root.FindSplit(splitID)
	if sp == nil {
		return false
	}
	changed := sp.Ratio != workspace.DefaultSplitRatio
	sp.Ratio = workspace.DefaultSplitRatio
	if changed {
		s.notifyTreeChanged()
	}
	return true
}

// FocusDeskDirection moves focus spatially to the nearest pane in direction (dx, dy).
func (s *State) FocusDeskDirection(dx, dy int) bool {
	s.syncCompose()
	c := &s.desk.compose
	if c.root == nil || (dx == 0 && dy == 0) {
		return false
	}
	curID, ok := s.frontDeskPane()
	if !ok {
		return false
	}
	rects := composeLayoutRects(c.root, workspace.PaneRect{W: 1, H: 1}, 0)
	from, ok := rects[curID]
	if !ok {
		return false
	}
	var bestID workspace.PaneID
	var bestCost float32
	for _, leaf := range c.root.Leaves() {
		if leaf.ID == curID {
			continue
		}
		r, ok := rects[leaf.ID]
		if !ok {
			continue
		}
		var along, aside, centerDelta float32
		switch {
		case dy > 0:
			along = r.Y - (from.Y + from.H)
			aside = gapBetween(from.X, from.W, r.X, r.W)
			centerDelta = composeAbs((r.X + r.W/2) - (from.X + from.W/2))
		case dy < 0:
			along = from.Y - (r.Y + r.H)
			aside = gapBetween(from.X, from.W, r.X, r.W)
			centerDelta = composeAbs((r.X + r.W/2) - (from.X + from.W/2))
		case dx > 0:
			along = r.X - (from.X + from.W)
			aside = gapBetween(from.Y, from.H, r.Y, r.H)
			centerDelta = composeAbs((r.Y + r.H/2) - (from.Y + from.H/2))
		default:
			along = from.X - (r.X + r.W)
			aside = gapBetween(from.Y, from.H, r.Y, r.H)
			centerDelta = composeAbs((r.Y + r.H/2) - (from.Y + from.H/2))
		}
		if along < -1e-4 {
			continue
		}
		cost := max(along, 0) + 3*aside + 0.5*centerDelta
		if bestID == "" || cost < bestCost {
			bestID, bestCost = leaf.ID, cost
		}
	}
	if bestID == "" {
		return false
	}
	target := c.root.FindLeaf(bestID)
	if target == nil {
		return false
	}
	if active, ok := target.Active(); ok {
		s.focusDeskPage(active)
		return true
	}
	return false
}

func composeLayoutRects(root *DeskPaneNode, bounds workspace.PaneRect, gap float32) map[workspace.PaneID]workspace.PaneRect {
	out := make(map[workspace.PaneID]workspace.PaneRect)
	enforceMins := bounds.W > 1 || bounds.H > 1
	var walk func(n *DeskPaneNode, r workspace.PaneRect)
	walk = func(n *DeskPaneNode, r workspace.PaneRect) {
		if n == nil {
			return
		}
		if id := n.NodeID(); id != "" {
			out[id] = r
		}
		if n.Split == nil {
			return
		}
		sp := n.Split
		if sp.Axis == workspace.AxisVertical {
			avail := max(0, r.H-gap)
			ratio := workspace.ClampSplitRatio(sp.Ratio, 0, 0)
			if enforceMins {
				ratio = workspace.ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinHeight(gap), sp.Second.MinHeight(gap))
			}
			firstH := avail * ratio
			walk(sp.First, workspace.PaneRect{X: r.X, Y: r.Y, W: r.W, H: firstH})
			walk(sp.Second, workspace.PaneRect{X: r.X, Y: r.Y + firstH + gap, W: r.W, H: max(0, avail-firstH)})
			return
		}
		avail := max(0, r.W-gap)
		ratio := workspace.ClampSplitRatio(sp.Ratio, 0, 0)
		if enforceMins {
			ratio = workspace.ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinWidth(gap), sp.Second.MinWidth(gap))
		}
		firstW := avail * ratio
		walk(sp.First, workspace.PaneRect{X: r.X, Y: r.Y, W: firstW, H: r.H})
		walk(sp.Second, workspace.PaneRect{X: r.X + firstW + gap, Y: r.Y, W: max(0, avail-firstW), H: r.H})
	}
	walk(root, bounds)
	return out
}

func composeAbs(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
