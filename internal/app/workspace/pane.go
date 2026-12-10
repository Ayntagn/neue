package workspace

import (
	"encoding/json"
	"fmt"
	"math"
)

// PaneID is a stable identifier for a node (leaf or split) in a workspace's
// 2D pane tree.
type PaneID string

// SplitAxis is the orientation along which a PaneSplit divides space.
type SplitAxis uint8

const (
	// AxisHorizontal divides space left-to-right (First on left, Second on right).
	AxisHorizontal SplitAxis = iota
	// AxisVertical divides space top-to-bottom (First on top, Second on bottom).
	AxisVertical
)

// String returns the canonical string name of the split axis.
func (a SplitAxis) String() string {
	switch a {
	case AxisVertical:
		return "vertical"
	default:
		return "horizontal"
	}
}

// MarshalJSON encodes SplitAxis as "horizontal" or "vertical".
func (a SplitAxis) MarshalJSON() ([]byte, error) {
	return json.Marshal(a.String())
}

// UnmarshalJSON decodes SplitAxis from "horizontal"/"vertical" or numeric values.
func (a *SplitAxis) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		switch s {
		case "", "horizontal":
			*a = AxisHorizontal
			return nil
		case "vertical":
			*a = AxisVertical
			return nil
		default:
			return fmt.Errorf("workspace: unknown split axis %q", s)
		}
	}
	var n uint8
	if err := json.Unmarshal(data, &n); err != nil {
		return err
	}
	if n == uint8(AxisVertical) {
		*a = AxisVertical
	} else {
		*a = AxisHorizontal
	}
	return nil
}

// DropZone identifies where a dragged pane, tab, or sheet lands relative to a
// target pane.
type DropZone uint8

const (
	ZoneNone DropZone = iota
	ZoneBefore
	ZoneAfter
	ZoneSplitLeft
	ZoneSplitRight
	ZoneSplitTop
	ZoneSplitBottom
	ZoneStackTab
)

// String returns a readable name for the drop zone.
func (z DropZone) String() string {
	switch z {
	case ZoneBefore:
		return "before"
	case ZoneAfter:
		return "after"
	case ZoneSplitLeft:
		return "split-left"
	case ZoneSplitRight:
		return "split-right"
	case ZoneSplitTop:
		return "split-top"
	case ZoneSplitBottom:
		return "split-bottom"
	case ZoneStackTab:
		return "stack-tab"
	default:
		return "none"
	}
}

const (
	// DefaultSplitRatio is the balanced 50/50 split ratio.
	DefaultSplitRatio float32 = 0.5
	// MinSplitRatio and MaxSplitRatio bound dimensionless split ratios so
	// neither child collapses completely.
	MinSplitRatio float32 = 0.1
	MaxSplitRatio float32 = 0.9
	// MinPaneWidth and MinPaneHeight are the minimum pane dimensions in DIPs.
	MinPaneWidth  float32 = 320
	MinPaneHeight float32 = 160
)

// ClampSplitRatio clamps ratio within [MinSplitRatio, MaxSplitRatio], and
// further enforces minSize on both sides when extent > 0.
func ClampSplitRatio(ratio, extent, minSize float32) float32 {
	return ClampSplitRatioForMins(ratio, extent, minSize, minSize)
}

// ClampSplitRatioForMins clamps ratio within [MinSplitRatio, MaxSplitRatio],
// and enforces asymmetric subtree minimum sizes minFirst and minSecond when
// avail > 0.
func ClampSplitRatioForMins(ratio, avail, minFirst, minSecond float32) float32 {
	if math.IsNaN(float64(ratio)) || math.IsInf(float64(ratio), 0) {
		ratio = DefaultSplitRatio
	}
	lo, hi := MinSplitRatio, MaxSplitRatio
	if avail > 0 && (minFirst > 0 || minSecond > 0) {
		sum := minFirst + minSecond
		if sum >= avail {
			if sum <= 0 {
				return DefaultSplitRatio
			}
			p := minFirst / sum
			if p < lo {
				return lo
			}
			if p > hi {
				return hi
			}
			return p
		}
		minLo := minFirst / avail
		maxHi := 1 - minSecond/avail
		if minLo > lo {
			lo = minLo
		}
		if maxHi < hi {
			hi = maxHi
		}
		if lo > hi {
			lo, hi = minLo, maxHi
		}
	}
	if lo > hi {
		return DefaultSplitRatio
	}
	if ratio < lo {
		return lo
	}
	if ratio > hi {
		return hi
	}
	return ratio
}

// PaneTab is one sheet open inside a leaf pane, with its own view identity
// (ColumnID) and saved reading place.
type PaneTab struct {
	SheetID  PageID   `json:"sheet_id"`
	ColumnID ColumnID `json:"column_id,omitempty"`
	Place    Place    `json:"place,omitempty"`
}

// PaneLeaf is a leaf node in the 2D split tree holding one or more stacked tabs.
type PaneLeaf struct {
	ID        PaneID    `json:"id"`
	Tabs      []PaneTab `json:"tabs"`
	ActiveTab int       `json:"active_tab"`
}

// Active returns the leaf's active tab, if any.
func (l *PaneLeaf) Active() (PaneTab, bool) {
	if l == nil || len(l.Tabs) == 0 {
		return PaneTab{}, false
	}
	idx := l.ActiveTab
	if idx < 0 || idx >= len(l.Tabs) {
		idx = 0
	}
	return l.Tabs[idx], true
}

// Clone returns a deep copy of the leaf.
func (l *PaneLeaf) Clone() *PaneLeaf {
	if l == nil {
		return nil
	}
	cp := &PaneLeaf{
		ID:        l.ID,
		Tabs:      make([]PaneTab, len(l.Tabs)),
		ActiveTab: l.ActiveTab,
	}
	copy(cp.Tabs, l.Tabs)
	return cp
}

// PaneSplit is an internal node in the 2D split tree dividing space between
// First and Second along Axis at Ratio.
type PaneSplit struct {
	ID     PaneID    `json:"id"`
	Axis   SplitAxis `json:"axis"`
	Ratio  float32   `json:"ratio"`
	First  *PaneNode `json:"first"`
	Second *PaneNode `json:"second"`
}

// Clone returns a deep copy of the split subtree.
func (sp *PaneSplit) Clone() *PaneSplit {
	if sp == nil {
		return nil
	}
	return &PaneSplit{
		ID:     sp.ID,
		Axis:   sp.Axis,
		Ratio:  sp.Ratio,
		First:  sp.First.Clone(),
		Second: sp.Second.Clone(),
	}
}

// PaneStrip is a horizontally scrollable sliding container inside the 2D pane
// tree. Each item can be a PaneLeaf (with one or more tabs) or a nested 2D
// PaneSplit, and a PaneStrip itself can sit at the root or inside any branch
// of a PaneSplit.
type PaneStrip struct {
	ID    PaneID      `json:"id"`
	Items []*PaneNode `json:"items"`
}

// Clone returns a deep copy of the strip subtree.
func (st *PaneStrip) Clone() *PaneStrip {
	if st == nil {
		return nil
	}
	items := make([]*PaneNode, len(st.Items))
	for i, item := range st.Items {
		items[i] = item.Clone()
	}
	return &PaneStrip{
		ID:    st.ID,
		Items: items,
	}
}

// PaneNode is a recursive node in the 2D split/strip tree: a Leaf, a Split,
// or a horizontally sliding Strip.
type PaneNode struct {
	Leaf  *PaneLeaf  `json:"leaf,omitempty"`
	Split *PaneSplit `json:"split,omitempty"`
	Strip *PaneStrip `json:"strip,omitempty"`
}

// IsLeaf reports whether n is a leaf pane.
func (n *PaneNode) IsLeaf() bool { return n != nil && n.Leaf != nil }

// IsSplit reports whether n is an internal split node.
func (n *PaneNode) IsSplit() bool { return n != nil && n.Split != nil }

// IsStrip reports whether n is a horizontally scrollable sliding strip node.
func (n *PaneNode) IsStrip() bool { return n != nil && n.Strip != nil }

// NodeID returns the node's PaneID, or "" when nil.
func (n *PaneNode) NodeID() PaneID {
	if n == nil {
		return ""
	}
	if n.Leaf != nil {
		return n.Leaf.ID
	}
	if n.Split != nil {
		return n.Split.ID
	}
	if n.Strip != nil {
		return n.Strip.ID
	}
	return ""
}

// Clone returns a deep copy of the subtree rooted at n.
func (n *PaneNode) Clone() *PaneNode {
	if n == nil {
		return nil
	}
	return &PaneNode{
		Leaf:  n.Leaf.Clone(),
		Split: n.Split.Clone(),
		Strip: n.Strip.Clone(),
	}
}

// FindNode returns the node with id inside n, or nil.
func (n *PaneNode) FindNode(id PaneID) *PaneNode {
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
	if n.Strip != nil {
		for _, item := range n.Strip.Items {
			if found := item.FindNode(id); found != nil {
				return found
			}
		}
	}
	return nil
}

// FindLeaf returns the leaf with id inside n, or nil.
func (n *PaneNode) FindLeaf(id PaneID) *PaneLeaf {
	node := n.FindNode(id)
	if node == nil {
		return nil
	}
	return node.Leaf
}

// FindSplit returns the split with id inside n, or nil.
func (n *PaneNode) FindSplit(id PaneID) *PaneSplit {
	node := n.FindNode(id)
	if node == nil {
		return nil
	}
	return node.Split
}

// FindStrip returns the strip with id inside n, or nil.
func (n *PaneNode) FindStrip(id PaneID) *PaneStrip {
	node := n.FindNode(id)
	if node == nil {
		return nil
	}
	return node.Strip
}

// Leaves returns all leaf panes in deterministic depth-first order.
func (n *PaneNode) Leaves() []*PaneLeaf {
	var out []*PaneLeaf
	n.collectLeaves(&out)
	return out
}

func (n *PaneNode) collectLeaves(out *[]*PaneLeaf) {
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
		return
	}
	if n.Strip != nil {
		for _, item := range n.Strip.Items {
			item.collectLeaves(out)
		}
	}
}

// MinWidth computes the bottom-up minimum width in DIPs for the subtree rooted
// at n, accounting for dividerGap between horizontal siblings. A PaneStrip
// scrolls horizontally, so it only requires one MinPaneWidth inside an
// enclosing 2D split.
func (n *PaneNode) MinWidth(dividerGap float32) float32 {
	if n == nil {
		return 0
	}
	if n.Leaf != nil || n.Strip != nil {
		return MinPaneWidth
	}
	if n.Split == nil {
		return 0
	}
	a, b := n.Split.First.MinWidth(dividerGap), n.Split.Second.MinWidth(dividerGap)
	if n.Split.Axis == AxisHorizontal {
		return a + dividerGap + b
	}
	return max(a, b)
}

// MinHeight computes the bottom-up minimum height in DIPs for the subtree
// rooted at n, accounting for dividerGap between vertical siblings.
func (n *PaneNode) MinHeight(dividerGap float32) float32 {
	if n == nil {
		return 0
	}
	if n.Leaf != nil {
		return MinPaneHeight
	}
	if n.Strip != nil {
		h := MinPaneHeight
		for _, item := range n.Strip.Items {
			h = max(h, item.MinHeight(dividerGap))
		}
		return h
	}
	if n.Split == nil {
		return 0
	}
	a, b := n.Split.First.MinHeight(dividerGap), n.Split.Second.MinHeight(dividerGap)
	if n.Split.Axis == AxisVertical {
		return a + dividerGap + b
	}
	return max(a, b)
}

// PaneRect is a 2D rectangle used for spatial layout and directional focus.
type PaneRect struct {
	X, Y, W, H float32
}

// LayoutRects computes the bounding rectangle for every node in root within
// bounds. When dividerGap > 0, it reserves dividerGap between split children.
// For DIP bounds (> 1pt), bottom-up subtree minimums are enforced.
func LayoutRects(root *PaneNode, bounds PaneRect, dividerGap float32) map[PaneID]PaneRect {
	out := make(map[PaneID]PaneRect)
	enforceMins := bounds.W > 1 || bounds.H > 1
	layoutNodeRects(root, bounds, dividerGap, enforceMins, out)
	return out
}

func layoutNodeRects(n *PaneNode, r PaneRect, gap float32, enforceMins bool, out map[PaneID]PaneRect) {
	if n == nil {
		return
	}
	if id := n.NodeID(); id != "" {
		out[id] = r
	}
	if n.Strip != nil {
		items := n.Strip.Items
		count := len(items)
		if count == 0 {
			return
		}
		totalGap := gap * float32(count-1)
		slotW := max(0, (r.W-totalGap)/float32(count))
		x := r.X
		for _, item := range items {
			layoutNodeRects(item, PaneRect{X: x, Y: r.Y, W: slotW, H: r.H}, gap, enforceMins, out)
			x += slotW + gap
		}
		return
	}
	if n.Split == nil {
		return
	}
	sp := n.Split
	if sp.Axis == AxisVertical {
		avail := max(0, r.H-gap)
		ratio := ClampSplitRatio(sp.Ratio, 0, 0)
		if enforceMins {
			ratio = ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinHeight(gap), sp.Second.MinHeight(gap))
		}
		firstH := avail * ratio
		secondH := max(0, avail-firstH)
		layoutNodeRects(sp.First, PaneRect{X: r.X, Y: r.Y, W: r.W, H: firstH}, gap, enforceMins, out)
		layoutNodeRects(sp.Second, PaneRect{X: r.X, Y: r.Y + firstH + gap, W: r.W, H: secondH}, gap, enforceMins, out)
		return
	}
	avail := max(0, r.W-gap)
	ratio := ClampSplitRatio(sp.Ratio, 0, 0)
	if enforceMins {
		ratio = ClampSplitRatioForMins(sp.Ratio, avail, sp.First.MinWidth(gap), sp.Second.MinWidth(gap))
	}
	firstW := avail * ratio
	secondW := max(0, avail-firstW)
	layoutNodeRects(sp.First, PaneRect{X: r.X, Y: r.Y, W: firstW, H: r.H}, gap, enforceMins, out)
	layoutNodeRects(sp.Second, PaneRect{X: r.X + firstW + gap, Y: r.Y, W: secondW, H: r.H}, gap, enforceMins, out)
}

// DeskTreeSnapshot is the authoritative serializable snapshot of a workspace's
// 2D pane tree and focused pane identity.
type DeskTreeSnapshot struct {
	Tree      *PaneNode `json:"tree,omitempty"`
	FrontPane PaneID    `json:"front_pane,omitempty"`
}

// MarshalTree serializes a 2D PaneNode tree to JSON.
func MarshalTree(root *PaneNode) ([]byte, error) {
	if root == nil {
		return []byte("null"), nil
	}
	return json.Marshal(root)
}

// UnmarshalTree deserializes a 2D PaneNode tree from JSON.
func UnmarshalTree(data []byte) (*PaneNode, error) {
	if len(data) == 0 || string(data) == "null" {
		return nil, nil
	}
	var root PaneNode
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	if root.Leaf == nil && root.Split == nil && root.Strip == nil {
		return nil, nil
	}
	return &root, nil
}

// MarshalLayoutJSON serializes a workspace Layout to JSON, preserving both
// legacy 1D columns and the 2D split/tab tree.
func MarshalLayoutJSON(layout Layout) ([]byte, error) {
	return json.Marshal(layout)
}

// UnmarshalLayoutJSON deserializes a workspace Layout from JSON, supporting
// both legacy 1D layouts and 2D split/tab tree layouts.
func UnmarshalLayoutJSON(data []byte) (Layout, error) {
	var layout Layout
	if err := json.Unmarshal(data, &layout); err != nil {
		return Layout{}, err
	}
	return layout, nil
}
