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
			_, reserved := w.detached[colID]
			if prev, ok := existing[colID]; ok && prev.SheetID == tab.SheetID && !usedCols[colID] {
				if place == (Place{}) {
					place = prev.Place
				}
			} else if colID == 0 || reserved || usedCols[colID] {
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
	if src.Strip != nil {
		items := make([]*PaneNode, 0, len(src.Strip.Items))
		for _, item := range src.Strip.Items {
			adopted := w.adoptTree(item, existing, usedCols)
			if adopted == nil {
				continue
			}
			if adopted.Strip != nil {
				items = append(items, adopted.Strip.Items...)
			} else {
				items = append(items, adopted)
			}
		}
		if len(items) == 0 {
			return nil
		}
		if len(items) == 1 {
			return items[0]
		}
		id := src.Strip.ID
		if id == "" {
			id = w.nextStripID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Strip: &PaneStrip{
			ID:    id,
			Items: items,
		}}
	}
	return nil
}

// PaneInStrip reports whether paneID is inside any horizontally sliding
// PaneStrip in the workspace tree.
func (w *Workspace) PaneInStrip(paneID PaneID) bool {
	if w == nil || w.root == nil || paneID == "" {
		return false
	}
	cur := paneID
	for {
		parent, ok := w.parentOf(cur)
		if !ok {
			return false
		}
		if parent.Strip != nil {
			return true
		}
		cur = parent.NodeID()
	}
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
// into a flat 1D horizontal sliding strip of single-tab columns while
// preserving tab order, column identities, and the currently active column.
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
	if len(tabs) == 1 {
		w.root = &PaneNode{Leaf: &PaneLeaf{
			ID:        w.nextPaneID(),
			Tabs:      []PaneTab{tabs[0]},
			ActiveTab: 0,
		}}
	} else {
		items := make([]*PaneNode, 0, len(tabs))
		for _, tab := range tabs {
			items = append(items, &PaneNode{Leaf: &PaneLeaf{
				ID:        w.nextPaneID(),
				Tabs:      []PaneTab{tab},
				ActiveTab: 0,
			}})
		}
		w.root = &PaneNode{Strip: &PaneStrip{
			ID:    w.nextStripID(),
			Items: items,
		}}
	}
	w.composed = false
	if !w.hasFront {
		w.front, w.hasFront = tabs[0].ColumnID, true
	} else if leaf, _ := w.findTab(w.front); leaf == nil {
		w.front, w.hasFront = tabs[0].ColumnID, true
	}
	w.layoutRev++
	return true
}

func hasStripNode(n *PaneNode) bool {
	if n == nil {
		return false
	}
	if n.Strip != nil {
		return true
	}
	if n.Split != nil {
		return hasStripNode(n.Split.First) || hasStripNode(n.Split.Second)
	}
	return false
}

func has2DNode(n *PaneNode) bool {
	if n == nil {
		return false
	}
	if n.Leaf != nil {
		return len(n.Leaf.Tabs) > 1
	}
	if n.Strip != nil {
		// A root strip of single-tab leaves is a pure 1D sliding strip;
		// nesting a split or multi-tab leaf inside requires hybrid 2D composition.
		for _, item := range n.Strip.Items {
			if item.IsSplit() || has2DNode(item) {
				return true
			}
		}
		return false
	}
	if n.Split != nil {
		if n.Split.Axis == AxisVertical || n.Split.Ratio != DefaultSplitRatio {
			return true
		}
		if hasStripNode(n.Split.First) || hasStripNode(n.Split.Second) {
			return true
		}
		return has2DNode(n.Split.First) || has2DNode(n.Split.Second)
	}
	return false
}

// MovePane moves leaf pane srcPaneID relative to dstPaneID (which may be a
// leaf or a strip container) according to zone: sliding/reordering
// (ZoneBefore/ZoneAfter), splitting on any of the four edges
// (ZoneSplitLeft/Right/Top/Bottom), or stacking all tabs onto a leaf
// (ZoneStackTab).
func (w *Workspace) MovePane(srcPaneID, dstPaneID PaneID, zone DropZone) bool {
	if w == nil || w.root == nil || srcPaneID == "" || dstPaneID == "" || srcPaneID == dstPaneID || zone == ZoneNone {
		return false
	}
	srcLeaf := w.root.FindLeaf(srcPaneID)
	dstNode := w.root.FindNode(dstPaneID)
	if srcLeaf == nil || dstNode == nil {
		return false
	}
	if zone == ZoneStackTab && dstNode.Leaf == nil {
		return false
	}

	// Fast paths for ZoneBefore / ZoneAfter between direct siblings.
	if zone == ZoneBefore || zone == ZoneAfter {
		if parent, ok := w.parentOf(srcPaneID); ok {
			if parent.Strip != nil {
				srcIdx, dstIdx := -1, -1
				for i, item := range parent.Strip.Items {
					if item.NodeID() == srcPaneID {
						srcIdx = i
					}
					if item.NodeID() == dstPaneID {
						dstIdx = i
					}
				}
				if srcIdx >= 0 && dstIdx >= 0 {
					item := parent.Strip.Items[srcIdx]
					items := slices.Delete(parent.Strip.Items, srcIdx, srcIdx+1)
					if srcIdx < dstIdx {
						dstIdx--
					}
					insertAt := dstIdx
					if zone == ZoneAfter {
						insertAt = dstIdx + 1
					}
					parent.Strip.Items = slices.Insert(items, insertAt, item)
					if active, ok := srcLeaf.Active(); ok {
						w.front, w.hasFront = active.ColumnID, true
					}
					w.layoutRev++
					return true
				}
			}
			if parent.Split != nil {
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
	}

	// If dstPaneID is a PaneStrip that contains srcPaneID and has only 2 items,
	// detaching srcPaneID collapses the strip to its sole remaining item — track
	// that surviving target ID so wrapping still succeeds cleanly.
	effectiveDst := dstPaneID
	if dstNode.Strip != nil && dstNode.FindLeaf(srcPaneID) != nil && len(dstNode.Strip.Items) == 2 {
		for _, item := range dstNode.Strip.Items {
			if item.NodeID() != srcPaneID && item.FindLeaf(srcPaneID) == nil {
				effectiveDst = item.NodeID()
				break
			}
		}
	}

	// Detach srcLeaf from its current place, collapsing its parent split/strip.
	detached, ok := w.detachLeaf(srcPaneID)
	if !ok || detached == nil || detached.Leaf == nil {
		return false
	}
	src := detached.Leaf

	// Re-locate destination after detachment.
	dst := w.root.FindNode(effectiveDst)
	if dst == nil {
		return false
	}

	switch zone {
	case ZoneStackTab:
		if dst.Leaf == nil {
			return false
		}
		base := len(dst.Leaf.Tabs)
		dst.Leaf.Tabs = append(dst.Leaf.Tabs, src.Tabs...)
		activeOffset := src.ActiveTab
		if activeOffset < 0 || activeOffset >= len(src.Tabs) {
			activeOffset = 0
		}
		dst.Leaf.ActiveTab = base + activeOffset
		w.front, w.hasFront = dst.Leaf.Tabs[dst.Leaf.ActiveTab].ColumnID, true
		w.composed = true
		w.layoutRev++
		return true

	case ZoneBefore:
		w.wrapInStrip(effectiveDst, detached, true)
		w.composed = has2DNode(w.root)
	case ZoneAfter:
		w.wrapInStrip(effectiveDst, detached, false)
		w.composed = has2DNode(w.root)
	case ZoneSplitLeft:
		w.wrapLeaf(effectiveDst, AxisHorizontal, detached, true)
		w.composed = true
	case ZoneSplitRight:
		w.wrapLeaf(effectiveDst, AxisHorizontal, detached, false)
		w.composed = true
	case ZoneSplitTop:
		w.wrapLeaf(effectiveDst, AxisVertical, detached, true)
		w.composed = true
	case ZoneSplitBottom:
		w.wrapLeaf(effectiveDst, AxisVertical, detached, false)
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
// new split or local sliding strip; dragging a 1-tab pane delegates to MovePane.
func (w *Workspace) MoveTab(srcPaneID PaneID, tabIdx int, dstPaneID PaneID, zone DropZone) bool {
	if w == nil || w.root == nil || srcPaneID == "" || dstPaneID == "" || zone == ZoneNone {
		return false
	}
	srcLeaf := w.root.FindLeaf(srcPaneID)
	dstNode := w.root.FindNode(dstPaneID)
	if srcLeaf == nil || dstNode == nil || tabIdx < 0 || tabIdx >= len(srcLeaf.Tabs) {
		return false
	}
	if len(srcLeaf.Tabs) == 1 {
		if srcPaneID == dstPaneID {
			return false
		}
		return w.MovePane(srcPaneID, dstPaneID, zone)
	}
	if srcPaneID == dstPaneID && zone == ZoneStackTab {
		return false
	}
	if zone == ZoneStackTab && dstNode.Leaf == nil {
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
		dstNode.Leaf.Tabs = append(dstNode.Leaf.Tabs, tab)
		dstNode.Leaf.ActiveTab = len(dstNode.Leaf.Tabs) - 1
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
	case ZoneBefore:
		w.wrapInStrip(dstPaneID, newLeaf, true)
		w.composed = has2DNode(w.root)
	case ZoneAfter:
		w.wrapInStrip(dstPaneID, newLeaf, false)
		w.composed = has2DNode(w.root)
	case ZoneSplitLeft:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, true)
		w.composed = true
	case ZoneSplitRight:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, false)
		w.composed = true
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
	dst := w.root.FindNode(dstPaneID)
	if dst == nil {
		return false
	}
	if zone == ZoneStackTab {
		if dst.Leaf == nil {
			return false
		}
		dst.Leaf.Tabs = append(dst.Leaf.Tabs, tab)
		dst.Leaf.ActiveTab = len(dst.Leaf.Tabs) - 1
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
	case ZoneBefore:
		w.wrapInStrip(dstPaneID, newLeaf, true)
		w.composed = has2DNode(w.root)
	case ZoneAfter:
		w.wrapInStrip(dstPaneID, newLeaf, false)
		w.composed = has2DNode(w.root)
	case ZoneSplitLeft:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, true)
		w.composed = true
	case ZoneSplitRight:
		w.wrapLeaf(dstPaneID, AxisHorizontal, newLeaf, false)
		w.composed = true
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

// SlideSheet opens sheetKey as a sliding column beside paneID: if paneID is
// already inside a PaneStrip, it inserts beside paneID inside that strip;
// otherwise it wraps paneID into a local PaneStrip without disturbing any
// enclosing 2D splits.
func (w *Workspace) SlideSheet(paneID PaneID, sheetKey PageID, before bool) (PaneID, ColumnID, error) {
	if w == nil || !w.validPage(sheetKey) {
		return "", 0, ErrPageNotFound
	}
	colID := w.newColumn()
	newLeafID := w.nextPaneID()
	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        newLeafID,
		Tabs:      []PaneTab{{SheetID: sheetKey, ColumnID: colID, Place: w.pages[sheetKey].left}},
		ActiveTab: 0,
	}}
	if w.root == nil {
		w.root = newLeaf
		w.front, w.hasFront = colID, true
		w.layoutRev++
		return newLeafID, colID, nil
	}
	if paneID == "" {
		if fp, ok := w.FrontPane(); ok {
			paneID = fp
		} else if leaves := w.root.Leaves(); len(leaves) > 0 {
			paneID = leaves[len(leaves)-1].ID
		}
	}
	if w.root.FindNode(paneID) == nil {
		return "", 0, ErrColumnNotFound
	}
	if !w.wrapInStrip(paneID, newLeaf, before) {
		return "", 0, ErrColumnNotFound
	}
	w.composed = has2DNode(w.root)
	w.front, w.hasFront = colID, true
	w.layoutRev++
	return newLeafID, colID, nil
}

// PinFromStrip extracts paneID out of its enclosing PaneStrip into a fixed
// horizontal split beside the remaining strip, preserving all surrounding 2D
// splits.
func (w *Workspace) PinFromStrip(paneID PaneID) bool {
	if w == nil || w.root == nil || paneID == "" {
		return false
	}
	cur := paneID
	var stripNode *PaneNode
	var itemID PaneID
	for {
		parent, ok := w.parentOf(cur)
		if !ok {
			return false
		}
		if parent.Strip != nil {
			stripNode = parent
			itemID = cur
			break
		}
		cur = parent.NodeID()
	}
	items := stripNode.Strip.Items
	idx := -1
	for i, it := range items {
		if it.NodeID() == itemID {
			idx = i
			break
		}
	}
	if idx < 0 || len(items) < 2 {
		return false
	}
	pinLeft := idx < len(items)-1
	stripID := stripNode.Strip.ID
	var fallbackTarget PaneID
	if len(items) == 2 {
		fallbackTarget = items[1-idx].NodeID()
	}
	detached, ok := w.detachLeaf(itemID)
	if !ok || detached == nil {
		return false
	}
	targetID := stripID
	if w.root.FindNode(targetID) == nil {
		targetID = fallbackTarget
	}
	if !w.wrapLeaf(targetID, AxisHorizontal, detached, pinLeft) {
		return false
	}
	w.composed = true
	w.layoutRev++
	return true
}

// ConvertSplitToStrip converts splitID (a PaneSplit) into a horizontally
// sliding PaneStrip in place, preserving any surrounding 2D splits.
func (w *Workspace) ConvertSplitToStrip(splitID PaneID) bool {
	if w == nil || w.root == nil || splitID == "" {
		return false
	}
	sp := w.root.FindSplit(splitID)
	if sp == nil {
		return false
	}
	var items []*PaneNode
	appendNode := func(n *PaneNode) {
		if n == nil {
			return
		}
		if n.Strip != nil {
			items = append(items, n.Strip.Items...)
		} else {
			items = append(items, n)
		}
	}
	appendNode(sp.First)
	appendNode(sp.Second)
	if len(items) < 2 {
		return false
	}
	strip := &PaneNode{Strip: &PaneStrip{
		ID:    w.nextStripID(),
		Items: items,
	}}
	if !w.replaceNode(splitID, strip) {
		return false
	}
	w.composed = has2DNode(w.root)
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

func (w *Workspace) nextStripID() PaneID {
	w.nextNode++
	return PaneID(fmt.Sprintf("r%d", w.nextNode))
}

func (w *Workspace) noteNodeID(id PaneID) {
	s := string(id)
	s = strings.TrimPrefix(s, "p")
	s = strings.TrimPrefix(s, "s")
	s = strings.TrimPrefix(s, "r")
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
	if cur == nil {
		return nil, false
	}
	if cur.Split != nil {
		if cur.Split.First.NodeID() == targetID || cur.Split.Second.NodeID() == targetID {
			return cur, true
		}
		if p, ok := findParent(cur.Split.First, targetID); ok {
			return p, true
		}
		return findParent(cur.Split.Second, targetID)
	}
	if cur.Strip != nil {
		for _, item := range cur.Strip.Items {
			if item.NodeID() == targetID {
				return cur, true
			}
			if p, ok := findParent(item, targetID); ok {
				return p, true
			}
		}
	}
	return nil, false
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
	if !ok {
		return false
	}
	if parent.Split != nil {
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
	if parent.Strip != nil {
		for i, item := range parent.Strip.Items {
			if item.NodeID() != targetID {
				continue
			}
			if replacement == nil {
				parent.Strip.Items = slices.Delete(parent.Strip.Items, i, i+1)
				if len(parent.Strip.Items) == 0 {
					return w.replaceNode(parent.NodeID(), nil)
				}
				if len(parent.Strip.Items) == 1 {
					return w.replaceNode(parent.NodeID(), parent.Strip.Items[0])
				}
				return true
			}
			if replacement.Strip != nil {
				items := slices.Delete(parent.Strip.Items, i, i+1)
				parent.Strip.Items = slices.Insert(items, i, replacement.Strip.Items...)
				return true
			}
			parent.Strip.Items[i] = replacement
			return true
		}
	}
	return false
}

// wrapInStrip places sibling into a horizontally sliding PaneStrip beside
// targetID (joining targetID's enclosing strip if it is already inside one, or
// wrapping targetID into a new local PaneStrip).
func (w *Workspace) wrapInStrip(targetID PaneID, sibling *PaneNode, siblingFirst bool) bool {
	if w.root == nil || sibling == nil {
		return false
	}
	target := w.root.FindNode(targetID)
	if target == nil {
		return false
	}
	addItems := []*PaneNode{sibling}
	if sibling.Strip != nil {
		addItems = sibling.Strip.Items
	}
	if target.Strip != nil {
		if siblingFirst {
			target.Strip.Items = append(append([]*PaneNode(nil), addItems...), target.Strip.Items...)
		} else {
			target.Strip.Items = append(target.Strip.Items, addItems...)
		}
		return true
	}
	if parent, ok := w.parentOf(targetID); ok && parent.Strip != nil {
		for i, item := range parent.Strip.Items {
			if item.NodeID() == targetID {
				insertAt := i + 1
				if siblingFirst {
					insertAt = i
				}
				parent.Strip.Items = slices.Insert(parent.Strip.Items, insertAt, addItems...)
				return true
			}
		}
	}
	items := make([]*PaneNode, 0, len(addItems)+1)
	if siblingFirst {
		items = append(items, addItems...)
		items = append(items, target)
	} else {
		items = append(items, target)
		items = append(items, addItems...)
	}
	strip := &PaneNode{Strip: &PaneStrip{
		ID:    w.nextStripID(),
		Items: items,
	}}
	return w.replaceNode(targetID, strip)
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
// split or strip (promoting its remaining sibling into the parent's slot).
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
	if !ok {
		return nil, false
	}
	if parent.Split != nil {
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
	if parent.Strip != nil {
		for i, item := range parent.Strip.Items {
			if item.NodeID() != leafID {
				continue
			}
			removed := item
			parent.Strip.Items = slices.Delete(parent.Strip.Items, i, i+1)
			if len(parent.Strip.Items) == 0 {
				w.replaceNode(parent.NodeID(), nil)
			} else if len(parent.Strip.Items) == 1 {
				w.replaceNode(parent.NodeID(), parent.Strip.Items[0])
			}
			return removed, true
		}
	}
	return nil, false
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
	if src.Strip != nil {
		items := make([]*PaneNode, 0, len(src.Strip.Items))
		for _, item := range src.Strip.Items {
			restored := w.restoreTree(item)
			if restored == nil {
				continue
			}
			if restored.Strip != nil {
				items = append(items, restored.Strip.Items...)
			} else {
				items = append(items, restored)
			}
		}
		if len(items) == 0 {
			return nil
		}
		if len(items) == 1 {
			return items[0]
		}
		id := src.Strip.ID
		if id == "" {
			id = w.nextStripID()
		} else {
			w.noteNodeID(id)
		}
		return &PaneNode{Strip: &PaneStrip{
			ID:    id,
			Items: items,
		}}
	}
	return nil
}
