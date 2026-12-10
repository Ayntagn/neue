package workspace

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Root returns a deep copy of the workspace's 2D pane tree, or nil when no
// panes are open.
func (w *Workspace) Root() *PaneNode {
	if w == nil || w.root == nil {
		return nil
	}
	return w.root.Clone()
}

// Tree returns an authoritative deep copy of the workspace's 2D pane tree.
func (w *Workspace) Tree() *PaneNode {
	return w.Root()
}

// DeskTreeSnapshot returns the workspace's authoritative 2D pane tree and
// focused pane identity for persistence or shell synchronization.
func (w *Workspace) DeskTreeSnapshot() DeskTreeSnapshot {
	snap := DeskTreeSnapshot{Tree: w.Tree()}
	if fp, ok := w.FrontPane(); ok {
		snap.FrontPane = fp
	}
	return snap
}

// SetTree replaces the workspace's 2D pane tree with tree, validating pages,
// preserving matching open column identities and places, and collapsing empty
// splits. It bumps LayoutRev and returns true when applied.
func (w *Workspace) SetTree(tree *PaneNode) bool {
	if w == nil {
		return false
	}
	if tree == nil {
		if w.root != nil || w.hasFront || w.composed {
			w.root = nil
			w.hasFront = false
			w.composed = false
			w.layoutRev++
		}
		return true
	}
	existing := make(map[ColumnID]PaneTab)
	for _, tab := range w.allTabs() {
		existing[tab.ColumnID] = tab
	}
	usedCols := make(map[ColumnID]bool)
	restored := w.adoptTree(tree, existing, usedCols)
	w.root = restored
	w.composed = restored != nil && has2DNode(restored)
	if restored == nil {
		w.hasFront = false
		w.layoutRev++
		return true
	}
	if !w.hasFront {
		if leaves := restored.Leaves(); len(leaves) > 0 {
			if active, ok := leaves[0].Active(); ok {
				w.front, w.hasFront = active.ColumnID, true
			}
		}
	} else if leaf, _ := w.findTab(w.front); leaf == nil {
		w.hasFront = false
		if leaves := restored.Leaves(); len(leaves) > 0 {
			if active, ok := leaves[0].Active(); ok {
				w.front, w.hasFront = active.ColumnID, true
			}
		}
	}
	w.layoutRev++
	return true
}

func (w *Workspace) adoptTree(src *PaneNode, existing map[ColumnID]PaneTab, usedCols map[ColumnID]bool) *PaneNode {
	if src == nil {
		return nil
	}
	if src.Leaf != nil {
		var tabs []PaneTab
		activeIdx := -1
		for i, tab := range src.Leaf.Tabs {
			if !w.validPage(tab.SheetID) {
				continue
			}
			if i == src.Leaf.ActiveTab {
				activeIdx = len(tabs)
			}
			colID := tab.ColumnID
			place := tab.Place
			if prev, ok := existing[colID]; ok && prev.SheetID == tab.SheetID && !usedCols[colID] {
				if place == (Place{}) {
					place = prev.Place
				}
			} else if colID == 0 || usedCols[colID] {
				colID = w.newColumn()
				if place == (Place{}) {
					place = w.pages[tab.SheetID].left
				}
			} else if colID >= w.nextColumn {
				w.nextColumn = colID + 1
			}
			usedCols[colID] = true
			tabs = append(tabs, PaneTab{
				SheetID:  tab.SheetID,
				ColumnID: colID,
				Place:    place,
			})
		}
		if len(tabs) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(tabs) {
			activeIdx = 0
		}
		id := src.Leaf.ID
		if id == "" {
			id = w.nextPaneID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Leaf: &PaneLeaf{ID: id, Tabs: tabs, ActiveTab: activeIdx}}
	}
	if src.Split != nil {
		first := w.adoptTree(src.Split.First, existing, usedCols)
		second := w.adoptTree(src.Split.Second, existing, usedCols)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		ratio := src.Split.Ratio
		if ratio <= 0 || ratio >= 1 {
			ratio = DefaultSplitRatio
		} else {
			ratio = ClampSplitRatio(ratio, 0, 0)
		}
		id := src.Split.ID
		if id == "" {
			id = w.nextSplitID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Split: &PaneSplit{
			ID:     id,
			Axis:   src.Split.Axis,
			Ratio:  ratio,
			First:  first,
			Second: second,
		}}
	}
	return nil
}

// FrontPane returns the PaneID of the leaf pane holding the focused tab.
func (w *Workspace) FrontPane() (PaneID, bool) {
	if w == nil || !w.hasFront {
		return "", false
	}
	leaf, _ := w.findTab(w.front)
	if leaf == nil {
		return "", false
	}
	return leaf.ID, true
}

// PaneOfColumn returns the leaf PaneID and tab index holding column id.
func (w *Workspace) PaneOfColumn(id ColumnID) (PaneID, int, bool) {
	if w == nil {
		return "", -1, false
	}
	leaf, idx := w.findTab(id)
	if leaf == nil {
		return "", -1, false
	}
	return leaf.ID, idx, true
}

// Has2DComposition reports whether the workspace uses 2D composition beyond
// stock Incipit's flat 1D horizontal strip: any vertical split, custom split
// ratio, multi-tab stack, or explicit 2D composition action.
func (w *Workspace) Has2DComposition() bool {
	if w == nil || w.root == nil {
		return false
	}
	if w.composed {
		return true
	}
	return has2DNode(w.root)
}

// FlattenToStrip converts any 2D splits, custom ratios, or stacked tab groups
// into a flat 1D horizontal strip of single-tab columns while preserving tab
// order, column identities, and the currently active column.
func (w *Workspace) FlattenToStrip() bool {
	if w == nil || w.root == nil {
		return false
	}
	tabs := w.allTabs()
	if len(tabs) == 0 {
		w.root = nil
		w.hasFront = false
		w.composed = false
		w.layoutRev++
		return true
	}
	var root *PaneNode
	for _, tab := range tabs {
		leaf := &PaneNode{Leaf: &PaneLeaf{
			ID:        w.nextPaneID(),
			Tabs:      []PaneTab{tab},
			ActiveTab: 0,
		}}
		if root == nil {
			root = leaf
		} else {
			root = &PaneNode{Split: &PaneSplit{
				ID:     w.nextSplitID(),
				Axis:   AxisHorizontal,
				Ratio:  DefaultSplitRatio,
				First:  root,
				Second: leaf,
			}}
		}
	}
	w.root = root
	w.composed = false
	if !w.hasFront {
		w.front, w.hasFront = tabs[0].ColumnID, true
	} else if leaf, _ := w.findTab(w.front); leaf == nil {
		w.front, w.hasFront = tabs[0].ColumnID, true
	}
	w.layoutRev++
	return true
}

func has2DNode(n *PaneNode) bool {
	if n == nil {
		return false
	}
	if n.Leaf != nil {
		return len(n.Leaf.Tabs) > 1
	}
	if n.Split != nil {
		if n.Split.Axis == AxisVertical || n.Split.Ratio != DefaultSplitRatio {
			return true
		}
		return has2DNode(n.Split.First) || has2DNode(n.Split.Second)
	}
	return false
}

// MovePane moves leaf pane srcPaneID relative to dstPaneID according to zone:
// reordering siblings (ZoneBefore/ZoneAfter), splitting on any of the four
// edges (ZoneSplitLeft/Right/Top/Bottom), or stacking all tabs onto dstPaneID
// (ZoneStackTab).
func (w *Workspace) MovePane(srcPaneID, dstPaneID PaneID, zone DropZone) bool {
	if w == nil || w.root == nil || srcPaneID == "" || dstPaneID == "" || srcPaneID == dstPaneID || zone == ZoneNone {
		return false
	}
	srcLeaf := w.root.FindLeaf(srcPaneID)
	dstLeaf := w.root.FindLeaf(dstPaneID)
	if srcLeaf == nil || dstLeaf == nil {
		return false
	}

	// Fast path: reordering direct siblings within the same split node.
	if zone == ZoneBefore || zone == ZoneAfter {
		if parent, ok := w.parentOf(srcPaneID); ok && parent.Split != nil {
			sp := parent.Split
			isDirectSibling := (sp.First.NodeID() == srcPaneID && sp.Second.NodeID() == dstPaneID) ||
				(sp.Second.NodeID() == srcPaneID && sp.First.NodeID() == dstPaneID)
			if isDirectSibling && sp.Axis == AxisHorizontal {
				wantSrcFirst := zone == ZoneBefore
				srcIsFirst := sp.First.NodeID() == srcPaneID
				if wantSrcFirst == srcIsFirst {
					return true
				}
				sp.First, sp.Second = sp.Second, sp.First
				sp.Ratio = ClampSplitRatio(1-sp.Ratio, 0, 0)
				if active, ok := srcLeaf.Active(); ok {
					w.front, w.hasFront = active.ColumnID, true
				}
				w.layoutRev++
				return true
			}
		}
	}

	// Detach srcLeaf from its current place, collapsing its parent split.
	detached, ok := w.detachLeaf(srcPaneID)
	if !ok || detached == nil || detached.Leaf == nil {
		return false
	}
	src := detached.Leaf

	// Re-locate dstLeaf after detachment.
	dst := w.root.FindLeaf(dstPaneID)
	if dst == nil {
		return false
	}

	switch zone {
	case ZoneStackTab:
		base := len(dst.Tabs)
		dst.Tabs = append(dst.Tabs, src.Tabs...)
		activeOffset := src.ActiveTab
		if activeOffset < 0 || activeOffset >= len(src.Tabs) {
			activeOffset = 0
		}
		dst.ActiveTab = base + activeOffset
		w.front, w.hasFront = dst.Tabs[dst.ActiveTab].ColumnID, true
		w.composed = true
		w.layoutRev++
		return true

	case ZoneBefore, ZoneSplitLeft:
		w.wrapLeaf(dstPaneID, AxisHorizontal, detached, true)
		if zone == ZoneSplitLeft {
			w.composed = true
		}
	case ZoneAfter, ZoneSplitRight:
		w.wrapLeaf(dstPaneID, AxisHorizontal, detached, false)
		if zone == ZoneSplitRight {
			w.composed = true
		}
	case ZoneSplitTop:
		w.wrapLeaf(dstPaneID, AxisVertical, detached, true)
		w.composed = true
	case ZoneSplitBottom:
		w.wrapLeaf(dstPaneID, AxisVertical, detached, false)
		w.composed = true
	default:
		return false
	}

	if active, ok := src.Active(); ok {
		w.front, w.hasFront = active.ColumnID, true
	}
	w.layoutRev++
	return true
}

// MoveTab moves a single tab at tabIdx from srcPaneID onto dstPaneID at zone.
// Dragging a tab out of a multi-tab pane onto its own edge detaches it into a
// new split; dragging a 1-tab pane delegates to MovePane.
func (w *Workspace) MoveTab(srcPaneID PaneID, tabIdx int, dstPaneID PaneID, zone DropZone) bool {
	if w == nil || w.root == nil || srcPaneID == "" || dstPaneID == "" || zone == ZoneNone {
		return false
	}
	srcLeaf := w.root.FindLeaf(srcPaneID)
	dstLeaf := w.root.FindLeaf(dstPaneID)
	if srcLeaf == nil || dstLeaf == nil || tabIdx < 0 || tabIdx >= len(srcLeaf.Tabs) {
		return false
	}
	if len(srcLeaf.Tabs) == 1 {
		if srcPaneID == dstPaneID {
			return false
		}
		return w.MovePane(srcPaneID, dstPaneID, zone)
	}
	if srcPaneID == dstPaneID && (zone == ZoneStackTab || zone == ZoneBefore || zone == ZoneAfter) {
		return false
	}

	tab := srcLeaf.Tabs[tabIdx]
	srcLeaf.Tabs = slices.Delete(srcLeaf.Tabs, tabIdx, tabIdx+1)
	if srcLeaf.ActiveTab >= len(srcLeaf.Tabs) {
		srcLeaf.ActiveTab = len(srcLeaf.Tabs) - 1
	} else if srcLeaf.ActiveTab > tabIdx {
		srcLeaf.ActiveTab--
	}

	if zone == ZoneStackTab {
		dstLeaf.Tabs = append(dstLeaf.Tabs, tab)
		dstLeaf.ActiveTab = len(dstLeaf.Tabs) - 1
		w.front, w.hasFront = tab.ColumnID, true
		w.composed = true
		w.layoutRev++
		return true
	}

	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        w.nextPaneID(),
		Tabs:      []PaneTab{tab},
		ActiveTab: 0,
	}}
	switch zone {
	case ZoneBefore, ZoneSplitLeft:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, true)
	case ZoneAfter, ZoneSplitRight:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, false)
	case ZoneSplitTop:
		w.wrapLeaf(dstPaneID, AxisVertical, newLeaf, true)
	case ZoneSplitBottom:
		w.wrapLeaf(dstPaneID, AxisVertical, newLeaf, false)
	default:
		return false
	}
	w.front, w.hasFront = tab.ColumnID, true
	w.composed = true
	w.layoutRev++
	return true
}

// ReorderTab moves a tab within paneID from fromIdx to toIdx.
func (w *Workspace) ReorderTab(paneID PaneID, fromIdx, toIdx int) bool {
	if w == nil || w.root == nil {
		return false
	}
	leaf := w.root.FindLeaf(paneID)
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
	w.layoutRev++
	return true
}

// DropSheet drops sheetKey (for example from the Field or Tray) onto dstPaneID
// at zone. If the workspace has no open panes, it opens sheetKey as the root.
func (w *Workspace) DropSheet(sheetKey PageID, dstPaneID PaneID, zone DropZone) bool {
	if w == nil || !w.validPage(sheetKey) || zone == ZoneNone {
		return false
	}
	tab := PaneTab{
		SheetID:  sheetKey,
		ColumnID: w.newColumn(),
		Place:    w.pages[sheetKey].left,
	}
	if w.root == nil {
		w.root = &PaneNode{Leaf: &PaneLeaf{
			ID:        w.nextPaneID(),
			Tabs:      []PaneTab{tab},
			ActiveTab: 0,
		}}
		w.front, w.hasFront = tab.ColumnID, true
		w.layoutRev++
		return true
	}
	dst := w.root.FindLeaf(dstPaneID)
	if dst == nil {
		return false
	}
	if zone == ZoneStackTab {
		dst.Tabs = append(dst.Tabs, tab)
		dst.ActiveTab = len(dst.Tabs) - 1
		w.front, w.hasFront = tab.ColumnID, true
		w.composed = true
		w.layoutRev++
		return true
	}
	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        w.nextPaneID(),
		Tabs:      []PaneTab{tab},
		ActiveTab: 0,
	}}
	switch zone {
	case ZoneBefore, ZoneSplitLeft:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, true)
		if zone == ZoneSplitLeft {
			w.composed = true
		}
	case ZoneAfter, ZoneSplitRight:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, false)
		if zone == ZoneSplitRight {
			w.composed = true
		}
	case ZoneSplitTop:
		w.wrapLeaf(dstPaneID, AxisVertical, newLeaf, true)
		w.composed = true
	case ZoneSplitBottom:
		w.wrapLeaf(dstPaneID, AxisVertical, newLeaf, false)
		w.composed = true
	default:
		return false
	}
	w.front, w.hasFront = tab.ColumnID, true
	w.layoutRev++
	return true
}

// SplitHorizontal splits paneID right (AxisHorizontal) with sheetKey and
// focuses the new pane.
func (w *Workspace) SplitHorizontal(paneID PaneID, sheetKey PageID) (PaneID, ColumnID, error) {
	return w.splitPane(paneID, sheetKey, AxisHorizontal)
}

// SplitVertical splits paneID down (AxisVertical) with sheetKey and focuses
// the new pane.
func (w *Workspace) SplitVertical(paneID PaneID, sheetKey PageID) (PaneID, ColumnID, error) {
	return w.splitPane(paneID, sheetKey, AxisVertical)
}

func (w *Workspace) splitPane(paneID PaneID, sheetKey PageID, axis SplitAxis) (PaneID, ColumnID, error) {
	if w == nil || !w.validPage(sheetKey) {
		return "", 0, ErrPageNotFound
	}
	if w.root == nil {
		return "", 0, ErrColumnNotFound
	}
	target := w.root.FindLeaf(paneID)
	if target == nil {
		return "", 0, ErrColumnNotFound
	}
	place := w.pages[sheetKey].left
	if active, ok := target.Active(); ok && active.SheetID == sheetKey {
		place = active.Place
	}
	colID := w.newColumn()
	newLeafID := w.nextPaneID()
	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        newLeafID,
		Tabs:      []PaneTab{{SheetID: sheetKey, ColumnID: colID, Place: place}},
		ActiveTab: 0,
	}}
	w.wrapLeaf(paneID, axis, newLeaf, false)
	if axis == AxisVertical {
		w.composed = true
	}
	w.front, w.hasFront = colID, true
	w.layoutRev++
	return newLeafID, colID, nil
}

// StackSheet appends sheetKey as a new tab on paneID, activates it, and brings
// it in front.
func (w *Workspace) StackSheet(paneID PaneID, sheetKey PageID) (ColumnID, error) {
	if w == nil || !w.validPage(sheetKey) {
		return 0, ErrPageNotFound
	}
	if w.root == nil {
		return 0, ErrColumnNotFound
	}
	leaf := w.root.FindLeaf(paneID)
	if leaf == nil {
		return 0, ErrColumnNotFound
	}
	colID := w.newColumn()
	leaf.Tabs = append(leaf.Tabs, PaneTab{
		SheetID:  sheetKey,
		ColumnID: colID,
		Place:    w.pages[sheetKey].left,
	})
	leaf.ActiveTab = len(leaf.Tabs) - 1
	w.front, w.hasFront = colID, true
	w.composed = true
	w.layoutRev++
	return colID, nil
}

// SelectTab activates tab idx in paneID and brings it in front.
func (w *Workspace) SelectTab(paneID PaneID, idx int) bool {
	if w == nil || w.root == nil {
		return false
	}
	leaf := w.root.FindLeaf(paneID)
	if leaf == nil || idx < 0 || idx >= len(leaf.Tabs) {
		return false
	}
	colID := leaf.Tabs[idx].ColumnID
	changed := leaf.ActiveTab != idx || !w.hasFront || w.front != colID
	leaf.ActiveTab = idx
	w.front, w.hasFront = colID, true
	if changed {
		w.layoutRev++
	}
	return true
}

// CycleTab cycles the active tab in paneID by delta (wrapping around). When
// paneID is empty, it cycles tabs in the currently focused pane.
func (w *Workspace) CycleTab(paneID PaneID, delta int) bool {
	if w == nil || w.root == nil {
		return false
	}
	if paneID == "" {
		id, ok := w.FrontPane()
		if !ok {
			return false
		}
		paneID = id
	}
	leaf := w.root.FindLeaf(paneID)
	if leaf == nil || len(leaf.Tabs) <= 1 {
		return false
	}
	n := len(leaf.Tabs)
	next := ((leaf.ActiveTab+delta)%n + n) % n
	return w.SelectTab(paneID, next)
}

// CloseTab closes tab idx in paneID. Closing the last tab in a pane removes
// the pane and cleanly collapses its parent split.
func (w *Workspace) CloseTab(paneID PaneID, idx int) bool {
	if w == nil || w.root == nil {
		return false
	}
	leaf := w.root.FindLeaf(paneID)
	if leaf == nil || idx < 0 || idx >= len(leaf.Tabs) {
		return false
	}
	return w.closeTabInLeaf(leaf, idx) == nil
}

// SetSplitRatio updates splitID's ratio, clamped to [MinSplitRatio, MaxSplitRatio].
func (w *Workspace) SetSplitRatio(splitID PaneID, ratio float32) bool {
	return w.SetSplitRatioForExtent(splitID, ratio, 0)
}

// SetSplitRatioForExtent updates splitID's ratio clamped against extent and
// the bottom-up minimum extents of its child subtrees.
func (w *Workspace) SetSplitRatioForExtent(splitID PaneID, ratio, extent float32) bool {
	if w == nil || w.root == nil {
		return false
	}
	sp := w.root.FindSplit(splitID)
	if sp == nil {
		return false
	}
	var minFirst, minSecond float32
	if sp.Axis == AxisVertical {
		minFirst, minSecond = sp.First.MinHeight(1), sp.Second.MinHeight(1)
	} else {
		minFirst, minSecond = sp.First.MinWidth(1), sp.Second.MinWidth(1)
	}
	clamped := ClampSplitRatioForMins(ratio, extent, minFirst, minSecond)
	if sp.Ratio != clamped {
		sp.Ratio = clamped
		if clamped != DefaultSplitRatio {
			w.composed = true
		}
		w.layoutRev++
	}
	return true
}

// EqualizeSplit resets splitID's ratio to DefaultSplitRatio (0.5).
func (w *Workspace) EqualizeSplit(splitID PaneID) bool {
	if w == nil || w.root == nil {
		return false
	}
	sp := w.root.FindSplit(splitID)
	if sp == nil {
		return false
	}
	if sp.Ratio != DefaultSplitRatio {
		sp.Ratio = DefaultSplitRatio
		w.layoutRev++
	}
	return true
}

// FocusDirection moves focus from the current pane to the nearest leaf pane in
// direction (dx, dy), where dx < 0 is left, dx > 0 is right, dy < 0 is up, and
// dy > 0 is down.
func (w *Workspace) FocusDirection(dx, dy int) (PaneID, bool) {
	if w == nil || w.root == nil || (dx == 0 && dy == 0) {
		return "", false
	}
	curID, ok := w.FrontPane()
	if !ok {
		return "", false
	}
	rects := LayoutRects(w.root, PaneRect{X: 0, Y: 0, W: 1, H: 1}, 0)
	from, ok := rects[curID]
	if !ok {
		return "", false
	}
	var bestID PaneID
	var bestCost float32
	for _, leaf := range w.root.Leaves() {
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
			aside = spanGap(from.X, from.W, r.X, r.W)
			centerDelta = absf((r.X + r.W/2) - (from.X + from.W/2))
		case dy < 0:
			along = from.Y - (r.Y + r.H)
			aside = spanGap(from.X, from.W, r.X, r.W)
			centerDelta = absf((r.X + r.W/2) - (from.X + from.W/2))
		case dx > 0:
			along = r.X - (from.X + from.W)
			aside = spanGap(from.Y, from.H, r.Y, r.H)
			centerDelta = absf((r.Y + r.H/2) - (from.Y + from.H/2))
		default:
			along = from.X - (r.X + r.W)
			aside = spanGap(from.Y, from.H, r.Y, r.H)
			centerDelta = absf((r.Y + r.H/2) - (from.Y + from.H/2))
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
		return "", false
	}
	target := w.root.FindLeaf(bestID)
	if target == nil {
		return "", false
	}
	active, ok := target.Active()
	if !ok {
		return "", false
	}
	if err := w.Focus(active.ColumnID); err != nil {
		return "", false
	}
	return bestID, true
}

func spanGap(a, aLen, b, bLen float32) float32 {
	return max(0, max(b-(a+aLen), a-(b+bLen)))
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// --- Internal tree helpers ---

func (w *Workspace) nextPaneID() PaneID {
	w.nextNode++
	return PaneID(fmt.Sprintf("p%d", w.nextNode))
}

func (w *Workspace) nextSplitID() PaneID {
	w.nextNode++
	return PaneID(fmt.Sprintf("s%d", w.nextNode))
}

func (w *Workspace) noteNodeID(id PaneID) {
	s := string(id)
	s = strings.TrimPrefix(s, "p")
	s = strings.TrimPrefix(s, "s")
	if n, err := strconv.Atoi(s); err == nil && n > w.nextNode {
		w.nextNode = n
	}
}

func (w *Workspace) parentOf(targetID PaneID) (*PaneNode, bool) {
	if w.root == nil || w.root.NodeID() == targetID {
		return nil, false
	}
	return findParent(w.root, targetID)
}

func findParent(cur *PaneNode, targetID PaneID) (*PaneNode, bool) {
	if cur == nil || cur.Split == nil {
		return nil, false
	}
	if cur.Split.First.NodeID() == targetID || cur.Split.Second.NodeID() == targetID {
		return cur, true
	}
	if p, ok := findParent(cur.Split.First, targetID); ok {
		return p, true
	}
	return findParent(cur.Split.Second, targetID)
}

func (w *Workspace) replaceNode(targetID PaneID, replacement *PaneNode) bool {
	if w.root == nil {
		return false
	}
	if w.root.NodeID() == targetID {
		w.root = replacement
		return true
	}
	parent, ok := w.parentOf(targetID)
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

// wrapLeaf replaces leafID in place with a new PaneSplit along axis containing
// leafID and sibling (siblingFirst places sibling in First).
func (w *Workspace) wrapLeaf(leafID PaneID, axis SplitAxis, sibling *PaneNode, siblingFirst bool) bool {
	target := w.root.FindNode(leafID)
	if target == nil {
		return false
	}
	first, second := target, sibling
	if siblingFirst {
		first, second = sibling, target
	}
	split := &PaneNode{Split: &PaneSplit{
		ID:     w.nextSplitID(),
		Axis:   axis,
		Ratio:  DefaultSplitRatio,
		First:  first,
		Second: second,
	}}
	return w.replaceNode(leafID, split)
}

// detachLeaf removes leafID from the tree and cleanly collapses its parent
// split (promoting its sibling into the parent's slot).
func (w *Workspace) detachLeaf(leafID PaneID) (*PaneNode, bool) {
	if w.root == nil {
		return nil, false
	}
	if w.root.NodeID() == leafID {
		removed := w.root
		w.root = nil
		return removed, true
	}
	parent, ok := w.parentOf(leafID)
	if !ok || parent.Split == nil {
		return nil, false
	}
	var removed, sibling *PaneNode
	if parent.Split.First.NodeID() == leafID {
		removed = parent.Split.First
		sibling = parent.Split.Second
	} else {
		removed = parent.Split.Second
		sibling = parent.Split.First
	}
	w.replaceNode(parent.NodeID(), sibling)
	return removed, true
}

func (w *Workspace) allTabs() []PaneTab {
	if w == nil || w.root == nil {
		return nil
	}
	var out []PaneTab
	for _, leaf := range w.root.Leaves() {
		out = append(out, leaf.Tabs...)
	}
	return out
}

func (w *Workspace) findTab(col ColumnID) (*PaneLeaf, int) {
	if w == nil || w.root == nil {
		return nil, -1
	}
	for _, leaf := range w.root.Leaves() {
		for idx, tab := range leaf.Tabs {
			if tab.ColumnID == col {
				return leaf, idx
			}
		}
	}
	return nil, -1
}

func (w *Workspace) flatTabIndex(col ColumnID) int {
	if w == nil || w.root == nil {
		return -1
	}
	i := 0
	for _, leaf := range w.root.Leaves() {
		for _, tab := range leaf.Tabs {
			if tab.ColumnID == col {
				return i
			}
			i++
		}
	}
	return -1
}

func (w *Workspace) closeTabInLeaf(leaf *PaneLeaf, idx int) error {
	tab := leaf.Tabs[idx]
	flatAt := w.flatTabIndex(tab.ColumnID)
	w.pages[tab.SheetID].left = tab.Place
	leaf.Tabs = slices.Delete(leaf.Tabs, idx, idx+1)
	if len(leaf.Tabs) == 0 {
		w.detachLeaf(leaf.ID)
	} else if leaf.ActiveTab >= len(leaf.Tabs) {
		leaf.ActiveTab = len(leaf.Tabs) - 1
	} else if leaf.ActiveTab > idx {
		leaf.ActiveTab--
	}
	if w.hasFront && w.front == tab.ColumnID {
		if len(leaf.Tabs) > 0 {
			w.front = leaf.Tabs[leaf.ActiveTab].ColumnID
		} else {
			remaining := w.allTabs()
			w.hasFront = len(remaining) > 0
			if w.hasFront {
				nextCol := remaining[min(flatAt, len(remaining)-1)].ColumnID
				w.front = nextCol
				if nextLeaf, nextIdx := w.findTab(nextCol); nextLeaf != nil {
					nextLeaf.ActiveTab = nextIdx
				}
			}
		}
	}
	if w.root == nil || !has2DNode(w.root) {
		if w.root == nil {
			w.composed = false
		}
	}
	w.layoutRev++
	return nil
}

func (w *Workspace) restoreTree(src *PaneNode) *PaneNode {
	if src == nil {
		return nil
	}
	if src.Leaf != nil {
		var tabs []PaneTab
		activeIdx := -1
		for i, tab := range src.Leaf.Tabs {
			if !w.validPage(tab.SheetID) {
				continue
			}
			if i == src.Leaf.ActiveTab {
				activeIdx = len(tabs)
			}
			tabs = append(tabs, PaneTab{
				SheetID:  tab.SheetID,
				ColumnID: w.newColumn(),
				Place:    tab.Place,
			})
		}
		if len(tabs) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(tabs) {
			activeIdx = 0
		}
		id := src.Leaf.ID
		if id == "" {
			id = w.nextPaneID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Leaf: &PaneLeaf{
			ID:        id,
			Tabs:      tabs,
			ActiveTab: activeIdx,
		}}
	}
	if src.Split != nil {
		first := w.restoreTree(src.Split.First)
		second := w.restoreTree(src.Split.Second)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		ratio := src.Split.Ratio
		if ratio <= 0 || ratio >= 1 {
			ratio = DefaultSplitRatio
		} else {
			ratio = ClampSplitRatio(ratio, 0, 0)
		}
		id := src.Split.ID
		if id == "" {
			id = w.nextSplitID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Split: &PaneSplit{
			ID:     id,
			Axis:   src.Split.Axis,
			Ratio:  ratio,
			First:  first,
			Second: second,
		}}
	}
	return nil
}
