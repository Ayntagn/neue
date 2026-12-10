package shell

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo/ui"
)

// DeskPaneLeaf is a leaf pane in the desk's 2D layout tree holding one or more
// stacked sheet tabs.
type DeskPaneLeaf struct {
	ID        workspace.PaneID
	Tabs      []Page
	ActiveTab int
}

// Active returns the active Page in the leaf, if any.
func (l *DeskPaneLeaf) Active() (Page, bool) {
	if l == nil || len(l.Tabs) == 0 {
		return Page{}, false
	}
	idx := l.ActiveTab
	if idx < 0 || idx >= len(l.Tabs) {
		idx = 0
	}
	return l.Tabs[idx], true
}

// Clone returns a deep copy of the leaf.
func (l *DeskPaneLeaf) Clone() *DeskPaneLeaf {
	if l == nil {
		return nil
	}
	cp := &DeskPaneLeaf{
		ID:        l.ID,
		Tabs:      slices.Clone(l.Tabs),
		ActiveTab: l.ActiveTab,
	}
	return cp
}

// DeskPaneSplit divides space between First and Second along Axis at Ratio.
type DeskPaneSplit struct {
	ID     workspace.PaneID
	Axis   workspace.SplitAxis
	Ratio  float32
	First  *DeskPaneNode
	Second *DeskPaneNode
}

// Clone returns a deep copy of the split subtree.
func (sp *DeskPaneSplit) Clone() *DeskPaneSplit {
	if sp == nil {
		return nil
	}
	return &DeskPaneSplit{
		ID:     sp.ID,
		Axis:   sp.Axis,
		Ratio:  sp.Ratio,
		First:  sp.First.Clone(),
		Second: sp.Second.Clone(),
	}
}

// DeskPaneNode is a recursive node in the desk's 2D composition tree.
type DeskPaneNode struct {
	Leaf  *DeskPaneLeaf
	Split *DeskPaneSplit
}

func (n *DeskPaneNode) IsLeaf() bool  { return n != nil && n.Leaf != nil }
func (n *DeskPaneNode) IsSplit() bool { return n != nil && n.Split != nil }

func (n *DeskPaneNode) NodeID() workspace.PaneID {
	if n == nil {
		return ""
	}
	if n.Leaf != nil {
		return n.Leaf.ID
	}
	if n.Split != nil {
		return n.Split.ID
	}
	return ""
}

func (n *DeskPaneNode) Clone() *DeskPaneNode {
	if n == nil {
		return nil
	}
	return &DeskPaneNode{Leaf: n.Leaf.Clone(), Split: n.Split.Clone()}
}

func (n *DeskPaneNode) FindNode(id workspace.PaneID) *DeskPaneNode {
	if n == nil || id == "" {
		return nil
	}
	if n.NodeID() == id {
		return n
	}
	if n.Split != nil {
		if found := n.Split.First.FindNode(id); found != nil {
			return found
		}
		return n.Split.Second.FindNode(id)
	}
	return nil
}

func (n *DeskPaneNode) FindLeaf(id workspace.PaneID) *DeskPaneLeaf {
	if node := n.FindNode(id); node != nil {
		return node.Leaf
	}
	return nil
}

func (n *DeskPaneNode) FindSplit(id workspace.PaneID) *DeskPaneSplit {
	if node := n.FindNode(id); node != nil {
		return node.Split
	}
	return nil
}

func (n *DeskPaneNode) Leaves() []*DeskPaneLeaf {
	var out []*DeskPaneLeaf
	n.collectLeaves(&out)
	return out
}

func (n *DeskPaneNode) collectLeaves(out *[]*DeskPaneLeaf) {
	if n == nil {
		return
	}
	if n.Leaf != nil {
		*out = append(*out, n.Leaf)
		return
	}
	if n.Split != nil {
		n.Split.First.collectLeaves(out)
		n.Split.Second.collectLeaves(out)
	}
}

// MinWidth computes the bottom-up minimum width in DIPs for the subtree rooted
// at n, accounting for dividerGap between horizontal siblings.
func (n *DeskPaneNode) MinWidth(dividerGap float32) float32 {
	if n == nil {
		return 0
	}
	if n.Leaf != nil {
		return workspace.MinPaneWidth
	}
	if n.Split == nil {
		return 0
	}
	a, b := n.Split.First.MinWidth(dividerGap), n.Split.Second.MinWidth(dividerGap)
	if n.Split.Axis == workspace.AxisHorizontal {
		return a + dividerGap + b
	}
	return max(a, b)
}

// MinHeight computes the bottom-up minimum height in DIPs for the subtree
// rooted at n, accounting for dividerGap between vertical siblings.
func (n *DeskPaneNode) MinHeight(dividerGap float32) float32 {
	if n == nil {
		return 0
	}
	if n.Leaf != nil {
		return workspace.MinPaneHeight
	}
	if n.Split == nil {
		return 0
	}
	a, b := n.Split.First.MinHeight(dividerGap), n.Split.Second.MinHeight(dividerGap)
	if n.Split.Axis == workspace.AxisVertical {
		return a + dividerGap + b
	}
	return max(a, b)
}

type pendingComposeDrop struct {
	active  bool
	dstPane workspace.PaneID
	zone    workspace.DropZone
	sheetID string
}

type deskCompose struct {
	root             *DeskPaneNode
	composed         bool
	preferStrip      bool
	nextNode         int
	nextCol          int
	pending          pendingComposeDrop
	leafRects        map[workspace.PaneID]paneGeometry
	tabRects         map[workspace.PaneID][]ui.Rect
	titleRects       map[workspace.PaneID]ui.Rect
	tabStripRects    map[workspace.PaneID]ui.Rect
	controlRects     []ui.Rect
	windowDragRects  []ui.Rect
	suppressTabClick bool
	resizing         bool
	resizeSplit      workspace.PaneID
	resizeRatio      float32
}

func (c *deskCompose) nextPaneID() workspace.PaneID {
	c.nextNode++
	return workspace.PaneID(fmt.Sprintf("dp%d", c.nextNode))
}

func (c *deskCompose) nextSplitID() workspace.PaneID {
	c.nextNode++
	return workspace.PaneID(fmt.Sprintf("ds%d", c.nextNode))
}

func (c *deskCompose) nextSyntheticColumn(sheetID string) string {
	c.nextCol++
	return fmt.Sprintf("compose-%s-%d", sheetID, c.nextCol)
}

func (c *deskCompose) noteNodeID(id workspace.PaneID) {
	s := strings.TrimPrefix(strings.TrimPrefix(string(id), "dp"), "ds")
	s = strings.TrimPrefix(strings.TrimPrefix(s, "p"), "s")
	if n, err := strconv.Atoi(s); err == nil && n > c.nextNode {
		c.nextNode = n
	}
}

func (c *deskCompose) has2DNode(n *DeskPaneNode) bool {
	if n == nil {
		return false
	}
	if n.Leaf != nil {
		return len(n.Leaf.Tabs) > 1
	}
	if n.Split != nil {
		if n.Split.Axis == workspace.AxisVertical || n.Split.Ratio != workspace.DefaultSplitRatio {
			return true
		}
		return c.has2DNode(n.Split.First) || c.has2DNode(n.Split.Second)
	}
	return false
}

// DeskComposed reports whether the desk is currently rendered through the
// interactive split/tab-stack layout (2-pane horizontal splits with resizable
// dividers, vertical splits, custom ratios, multi-tab stacks, or active 2D
// composition). A single 1-tab pane remains in stock rest state with zero tab
// bar and zero dividers.
func (s *State) DeskComposed() bool {
	if s == nil {
		return false
	}
	c := &s.desk.compose
	if c.root == nil {
		return false
	}
	if c.composed || c.has2DNode(c.root) {
		return true
	}
	if s.Appearance.StripMode || c.preferStrip {
		return false
	}
	return c.root.IsSplit() && c.root.Split.First.IsLeaf() && c.root.Split.Second.IsLeaf()
}

// SetPreferStrip marks whether the current flat horizontal Desk layout should
// render as a horizontally scrolling strip (even with 2 panes) until the user
// explicitly creates a 2D split or tab stack.
func (s *State) SetPreferStrip(on bool) {
	if s == nil {
		return
	}
	s.desk.compose.preferStrip = on
	if on && !s.desk.compose.has2DNode(s.desk.compose.root) {
		s.desk.compose.composed = false
	}
}

// DeskPaneTree returns a deep-copied snapshot of the desk's 2D pane tree.
func (s *State) DeskPaneTree() *DeskPaneNode {
	if s == nil {
		return nil
	}
	s.syncCompose()
	return s.desk.compose.root.Clone()
}

// WorkspaceTree converts the desk's current 2D pane tree into an authoritative
// workspace.PaneNode snapshot suitable for workspace.SetTree or serialization.
func (s *State) WorkspaceTree() *workspace.PaneNode {
	if s == nil || s.desk.compose.root == nil {
		return nil
	}
	return deskNodeToWorkspace(s.desk.compose.root)
}

// RestoreDeskTree rebuilds the desk's 2D pane tree from an authoritative
// workspace.PaneNode loaded from workspace, reconciling tabs against s.Open.
func (s *State) RestoreDeskTree(tree *workspace.PaneNode) {
	if s == nil {
		return
	}
	c := &s.desk.compose
	if tree == nil {
		c.root = nil
		c.composed = false
		return
	}
	byCol := make(map[string]Page, len(s.Open))
	bySheet := make(map[string]Page, len(s.Open))
	for _, p := range s.Open {
		byCol[p.Column] = p
		if _, ok := bySheet[p.ID]; !ok {
			bySheet[p.ID] = p
		}
	}
	c.root = workspaceNodeToDesk(c, tree, byCol, bySheet)
	c.composed = c.root != nil && c.has2DNode(c.root)
	if c.root != nil && len(s.Open) > 0 {
		s.syncOpenFromTree()
	}
}

func (s *State) notifyTreeChanged() {
	if s == nil || s.OnTreeChanged == nil {
		return
	}
	s.OnTreeChanged(s.WorkspaceTree())
}

func deskNodeToWorkspace(n *DeskPaneNode) *workspace.PaneNode {
	if n == nil {
		return nil
	}
	if n.Leaf != nil {
		tabs := make([]workspace.PaneTab, len(n.Leaf.Tabs))
		for i, t := range n.Leaf.Tabs {
			tabs[i] = workspace.PaneTab{
				SheetID:  parseWorkspacePageID(t.ID),
				ColumnID: parseWorkspaceColumnID(t.Column),
			}
		}
		return &workspace.PaneNode{Leaf: &workspace.PaneLeaf{
			ID:        n.Leaf.ID,
			Tabs:      tabs,
			ActiveTab: n.Leaf.ActiveTab,
		}}
	}
	if n.Split != nil {
		return &workspace.PaneNode{Split: &workspace.PaneSplit{
			ID:     n.Split.ID,
			Axis:   n.Split.Axis,
			Ratio:  n.Split.Ratio,
			First:  deskNodeToWorkspace(n.Split.First),
			Second: deskNodeToWorkspace(n.Split.Second),
		}}
	}
	return nil
}

func workspaceNodeToDesk(c *deskCompose, n *workspace.PaneNode, byCol, bySheet map[string]Page) *DeskPaneNode {
	if n == nil {
		return nil
	}
	if n.Leaf != nil {
		tabs := make([]Page, 0, len(n.Leaf.Tabs))
		activeIdx := -1
		for i, t := range n.Leaf.Tabs {
			if i == n.Leaf.ActiveTab {
				activeIdx = len(tabs)
			}
			colName := "c" + strconv.Itoa(int(t.ColumnID))
			rawCol := strconv.Itoa(int(t.ColumnID))
			sheetID := strconv.Itoa(int(t.SheetID))
			var page Page
			switch {
			case byCol[colName].Column != "":
				page = byCol[colName]
			case byCol[rawCol].Column != "":
				page = byCol[rawCol]
			case bySheet[sheetID].ID != "":
				page = bySheet[sheetID]
				page.Column = colName
			default:
				page = Page{ID: sheetID, Column: colName}
			}
			tabs = append(tabs, page)
		}
		if len(tabs) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(tabs) {
			activeIdx = 0
		}
		id := n.Leaf.ID
		if id == "" {
			id = c.nextPaneID()
		} else {
			c.noteNodeID(id)
		}
		return &DeskPaneNode{Leaf: &DeskPaneLeaf{ID: id, Tabs: tabs, ActiveTab: activeIdx}}
	}
	if n.Split != nil {
		first := workspaceNodeToDesk(c, n.Split.First, byCol, bySheet)
		second := workspaceNodeToDesk(c, n.Split.Second, byCol, bySheet)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		id := n.Split.ID
		if id == "" {
			id = c.nextSplitID()
		} else {
			c.noteNodeID(id)
		}
		ratio := workspace.ClampSplitRatio(n.Split.Ratio, 0, 0)
		return &DeskPaneNode{Split: &DeskPaneSplit{
			ID:     id,
			Axis:   n.Split.Axis,
			Ratio:  ratio,
			First:  first,
			Second: second,
		}}
	}
	return nil
}

func parseWorkspacePageID(id string) workspace.PageID {
	if n, err := strconv.Atoi(id); err == nil && n >= 0 {
		return workspace.PageID(n)
	}
	return 0
}

func parseWorkspaceColumnID(col string) workspace.ColumnID {
	s := strings.TrimPrefix(col, "c")
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return workspace.ColumnID(n)
	}
	return 0
}

// syncCompose reconciles the desk's 2D pane tree with s.Open and s.ActiveColumn.
func (s *State) syncCompose() {
	c := &s.desk.compose
	if len(s.Open) == 0 {
		c.root = nil
		c.composed = false
		c.preferStrip = false
		c.pending = pendingComposeDrop{}
		return
	}
	if len(s.Open) == 1 {
		c.preferStrip = false
	}
	byCol := make(map[string]Page, len(s.Open))
	for _, p := range s.Open {
		byCol[p.Column] = p
	}
	// 1. Prune closed columns and refresh titles in existing tree.
	c.root = pruneComposeTree(c.root, byCol)
	// 2. Collect columns already present in tree.
	present := make(map[string]bool, len(s.Open))
	if c.root != nil {
		for _, leaf := range c.root.Leaves() {
			for _, tab := range leaf.Tabs {
				present[tab.Column] = true
			}
		}
	}
	// 3. Insert newly opened columns in s.Open order (respecting any pending drop target).
	for i, page := range s.Open {
		if present[page.Column] {
			continue
		}
		if c.pending.active && (c.pending.sheetID == "" || c.pending.sheetID == page.ID) {
			p := c.pending
			c.pending = pendingComposeDrop{}
			if s.placePageInTree(page, p.dstPane, p.zone) {
				present[page.Column] = true
				continue
			}
		}
		if c.root == nil {
			c.root = &DeskPaneNode{Leaf: &DeskPaneLeaf{
				ID: c.nextPaneID(), Tabs: []Page{page}, ActiveTab: 0,
			}}
			present[page.Column] = true
			continue
		}
		// Place right after its preceding column in s.Open, or at the start.
		newLeaf := &DeskPaneNode{Leaf: &DeskPaneLeaf{
			ID: c.nextPaneID(), Tabs: []Page{page}, ActiveTab: 0,
		}}
		placed := false
		for j := i - 1; j >= 0; j-- {
			if prevLeaf, _ := c.findColumn(s.Open[j].Column); prevLeaf != nil {
				c.wrapLeaf(prevLeaf.ID, workspace.AxisHorizontal, newLeaf, false)
				placed = true
				break
			}
		}
		if !placed {
			leaves := c.root.Leaves()
			if len(leaves) > 0 {
				c.wrapLeaf(leaves[0].ID, workspace.AxisHorizontal, newLeaf, true)
			} else {
				c.root = newLeaf
			}
		}
		present[page.Column] = true
	}
	c.pending = pendingComposeDrop{}
	// 4. Sync ActiveTab with s.ActiveColumn.
	if s.ActiveColumn != "" {
		if leaf, idx := c.findColumn(s.ActiveColumn); leaf != nil {
			leaf.ActiveTab = idx
		}
	}
	// Return to rest-state 1D mode when reduced to a single 1-tab leaf.
	if c.root != nil && c.root.IsLeaf() && len(c.root.Leaf.Tabs) == 1 {
		c.composed = false
	}
}

func (s *State) switchTabInfo(column string) (paneID string, tabIdx, tabCount int) {
	if leaf, idx := s.desk.compose.findColumn(column); leaf != nil {
		return string(leaf.ID), idx, len(leaf.Tabs)
	}
	return "", 0, 1
}

func workspacePaneID(id string) workspace.PaneID { return workspace.PaneID(id) }

func pruneComposeTree(n *DeskPaneNode, byCol map[string]Page) *DeskPaneNode {
	if n == nil {
		return nil
	}
	if n.Leaf != nil {
		var kept []Page
		activeIdx := -1
		for i, tab := range n.Leaf.Tabs {
			updated, ok := byCol[tab.Column]
			if !ok {
				continue
			}
			if i == n.Leaf.ActiveTab {
				activeIdx = len(kept)
			}
			kept = append(kept, updated)
		}
		if len(kept) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(kept) {
			activeIdx = min(n.Leaf.ActiveTab, len(kept)-1)
			if activeIdx < 0 {
				activeIdx = 0
			}
		}
		n.Leaf.Tabs = kept
		n.Leaf.ActiveTab = activeIdx
		return n
	}
	if n.Split != nil {
		first := pruneComposeTree(n.Split.First, byCol)
		second := pruneComposeTree(n.Split.Second, byCol)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		n.Split.First = first
		n.Split.Second = second
		return n
	}
	return nil
}
