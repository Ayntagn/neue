package workspace

import (
	"encoding/json"
	"math"
	"slices"
	"testing"
)

func TestCompose1DBackwardCompat(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	if w.Has2DComposition() {
		t.Fatal("single page workspace should not report 2D composition")
	}
	second, err := w.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	if w.Has2DComposition() {
		t.Fatal("standard 1D horizontal open should not report 2D composition")
	}
	if got := pagesOf(w); !slices.Equal(got, []PageID{0, second}) {
		t.Fatalf("columns = %v, want [0 1]", got)
	}
	root := w.Root()
	if root == nil || !root.IsSplit() || root.Split.Axis != AxisHorizontal || root.Split.Ratio != DefaultSplitRatio {
		t.Fatalf("unexpected root for 1D pair: %#v", root)
	}
	leaves := root.Leaves()
	if len(leaves) != 2 || len(leaves[0].Tabs) != 1 || len(leaves[1].Tabs) != 1 {
		t.Fatalf("expected two 1-tab leaves, got %#v", leaves)
	}
}

func TestComposeNestedHorizontalAndVerticalSplits(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()
	p3, _ := w.CreatePage()

	rootPane, ok := w.FrontPane()
	if !ok {
		t.Fatal("expected initial front pane")
	}
	rightPane, _, err := w.SplitHorizontal(rootPane, p1)
	if err != nil {
		t.Fatal(err)
	}
	bottomRightPane, _, err := w.SplitVertical(rightPane, p2)
	if err != nil {
		t.Fatal(err)
	}
	bottomLeftPane, _, err := w.SplitVertical(rootPane, p3)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Has2DComposition() {
		t.Fatal("vertical splits should mark workspace as 2D composed")
	}

	// Verify 2x2 grid structure: root H split -> Left V(0, p3), Right V(p1, p2).
	root := w.Root()
	if root == nil || !root.IsSplit() || root.Split.Axis != AxisHorizontal {
		t.Fatalf("root should be horizontal split, got %#v", root)
	}
	if !root.Split.First.IsSplit() || root.Split.First.Split.Axis != AxisVertical {
		t.Fatalf("left branch should be vertical split, got %#v", root.Split.First)
	}
	if !root.Split.Second.IsSplit() || root.Split.Second.Split.Axis != AxisVertical {
		t.Fatalf("right branch should be vertical split, got %#v", root.Split.Second)
	}
	if got := pagesOf(w); !slices.Equal(got, []PageID{0, p3, p1, p2}) {
		t.Fatalf("DFS pages = %v, want [0 %d %d %d]", got, p3, p1, p2)
	}

	// Spatial directional navigation around the 2x2 grid.
	// Currently focused on bottomLeftPane.
	if fp, _ := w.FrontPane(); fp != bottomLeftPane {
		t.Fatalf("front pane = %q, want %q", fp, bottomLeftPane)
	}
	if got, ok := w.FocusDirection(0, -1); !ok || got != rootPane {
		t.Fatalf("up from bottom-left = (%q, %v), want %q", got, ok, rootPane)
	}
	if got, ok := w.FocusDirection(1, 0); !ok || got != rightPane {
		t.Fatalf("right from top-left = (%q, %v), want %q", got, ok, rightPane)
	}
	if got, ok := w.FocusDirection(0, 1); !ok || got != bottomRightPane {
		t.Fatalf("down from top-right = (%q, %v), want %q", got, ok, bottomRightPane)
	}
	if got, ok := w.FocusDirection(-1, 0); !ok || got != bottomLeftPane {
		t.Fatalf("left from bottom-right = (%q, %v), want %q", got, ok, bottomLeftPane)
	}
	if _, ok := w.FocusDirection(-1, 0); ok {
		t.Fatal("left from leftmost pane should not move focus")
	}
}

func TestComposeTabStackingCyclingReorderingAndUnstacking(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()

	paneID, _ := w.FrontPane()
	col1, err := w.StackSheet(paneID, p1)
	if err != nil {
		t.Fatal(err)
	}
	col2, err := w.StackSheet(paneID, p2)
	if err != nil {
		t.Fatal(err)
	}
	if !w.Has2DComposition() {
		t.Fatal("stacked tabs should report 2D composition")
	}
	w.SetScroll(col1, ScrollPosition{Y: 75})
	w.SetScroll(col2, ScrollPosition{Y: 140})

	leaf := w.Root().FindLeaf(paneID)
	if len(leaf.Tabs) != 3 || leaf.ActiveTab != 2 {
		t.Fatalf("tabs = %#v active=%d", leaf.Tabs, leaf.ActiveTab)
	}
	if active, _ := w.Active(); active != p2 {
		t.Fatalf("active page = %d, want %d", active, p2)
	}

	// CycleTab forward wraps from index 2 -> 0.
	if !w.CycleTab(paneID, +1) {
		t.Fatal("CycleTab(+1) failed")
	}
	if active, _ := w.Active(); active != 0 {
		t.Fatalf("after CycleTab(+1) active = %d, want 0", active)
	}
	// CycleTab backward wraps from index 0 -> 2.
	if !w.CycleTab("", -1) {
		t.Fatal("CycleTab(-1) on front pane failed")
	}
	if active, _ := w.Active(); active != p2 {
		t.Fatalf("after CycleTab(-1) active = %d, want %d", active, p2)
	}
	// SelectTab middle tab.
	if !w.SelectTab(paneID, 1) {
		t.Fatal("SelectTab(1) failed")
	}
	if active, _ := w.Active(); active != p1 {
		t.Fatalf("after SelectTab(1) active = %d, want %d", active, p1)
	}

	// ReorderTab moves index 2 (p2) to index 0, keeping active tab on p1 (now index 2).
	if !w.ReorderTab(paneID, 2, 0) {
		t.Fatal("ReorderTab failed")
	}
	leaf = w.Root().FindLeaf(paneID)
	if leaf.Tabs[0].SheetID != p2 || leaf.Tabs[1].SheetID != 0 || leaf.Tabs[2].SheetID != p1 || leaf.ActiveTab != 2 {
		t.Fatalf("after reorder: tabs=%+v active=%d", leaf.Tabs, leaf.ActiveTab)
	}

	// Detach (unstack) tab 0 (p2) onto the right edge of the same pane.
	if !w.MoveTab(paneID, 0, paneID, ZoneSplitRight) {
		t.Fatal("MoveTab detach split right failed")
	}
	root := w.Root()
	if !root.IsSplit() || root.Split.Axis != AxisHorizontal {
		t.Fatalf("expected horizontal split after detaching tab, got %#v", root)
	}
	if len(root.Split.First.Leaf.Tabs) != 2 || len(root.Split.Second.Leaf.Tabs) != 1 {
		t.Fatalf("unexpected tab counts after detach: first=%d second=%d",
			len(root.Split.First.Leaf.Tabs), len(root.Split.Second.Leaf.Tabs))
	}
	// Detached tab preserved its scroll position!
	if place, ok := w.Place(col2); !ok || place.Scroll.Y != 140 {
		t.Fatalf("detached tab lost scroll position: %+v (%v)", place, ok)
	}
}

func TestComposeMovePaneAndDropSheet(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()
	p3, _ := w.CreatePage()

	pane0, _ := w.FrontPane()
	if !w.DropSheet(p1, pane0, ZoneSplitRight) {
		t.Fatal("DropSheet split right failed")
	}
	pane1, _ := w.FrontPane()
	if !w.DropSheet(p2, pane1, ZoneSplitBottom) {
		t.Fatal("DropSheet split bottom failed")
	}
	pane2, _ := w.FrontPane()

	// Invalid drops leave layout unchanged.
	revBefore := w.LayoutRev()
	if w.MovePane(pane0, pane0, ZoneSplitLeft) {
		t.Fatal("moving pane onto itself should fail")
	}
	if w.MovePane(pane0, "missing", ZoneSplitRight) {
		t.Fatal("moving onto missing pane should fail")
	}
	if w.DropSheet(PageID(99), pane0, ZoneStackTab) {
		t.Fatal("dropping invalid page should fail")
	}
	if w.LayoutRev() != revBefore {
		t.Fatal("failed operations must not bump layoutRev")
	}

	// Drop sheet p3 stacked onto pane0.
	if !w.DropSheet(p3, pane0, ZoneStackTab) {
		t.Fatal("DropSheet stack tab failed")
	}
	if leaf := w.Root().FindLeaf(pane0); len(leaf.Tabs) != 2 || leaf.Tabs[1].SheetID != p3 {
		t.Fatalf("pane0 should hold stacked [0, p3], got %+v", leaf)
	}

	// Move pane2 (bottom-right) before pane0 (leftmost) -> collapses right vertical split cleanly.
	if !w.MovePane(pane2, pane0, ZoneBefore) {
		t.Fatal("MovePane ZoneBefore failed")
	}
	leaves := w.Root().Leaves()
	if len(leaves) != 3 || leaves[0].ID != pane2 || leaves[1].ID != pane0 || leaves[2].ID != pane1 {
		t.Fatalf("unexpected leaf order after ZoneBefore: %+v", leaves)
	}

	// Reorder direct horizontal siblings pane2 and pane0 -> ZoneAfter swaps them.
	if !w.MovePane(pane2, pane0, ZoneAfter) {
		t.Fatal("MovePane ZoneAfter sibling reorder failed")
	}
	leaves = w.Root().Leaves()
	if leaves[0].ID != pane0 || leaves[1].ID != pane2 {
		t.Fatalf("expected [pane0, pane2], got [%s, %s]", leaves[0].ID, leaves[1].ID)
	}

	// Stack pane2 onto pane1 -> collapses split cleanly leaving 2 leaves.
	if !w.MovePane(pane2, pane1, ZoneStackTab) {
		t.Fatal("MovePane ZoneStackTab failed")
	}
	leaves = w.Root().Leaves()
	if len(leaves) != 2 || len(leaves[1].Tabs) != 2 {
		t.Fatalf("expected 2 leaves with 2 tabs on second, got %+v", leaves)
	}
}

func TestComposeResizeClampAndEqualize(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	pane0, _ := w.FrontPane()
	if _, _, err := w.SplitHorizontal(pane0, p1); err != nil {
		t.Fatal(err)
	}
	splitID := w.Root().Split.ID

	// Dimensionless clamping to [0.1, 0.9].
	if !w.SetSplitRatio(splitID, 0.01) {
		t.Fatal("SetSplitRatio failed")
	}
	if got := w.Root().Split.Ratio; got != MinSplitRatio {
		t.Fatalf("ratio = %v, want %v", got, MinSplitRatio)
	}
	if !w.SetSplitRatio(splitID, 0.99) {
		t.Fatal("SetSplitRatio failed")
	}
	if got := w.Root().Split.Ratio; got != MaxSplitRatio {
		t.Fatalf("ratio = %v, want %v", got, MaxSplitRatio)
	}

	// Extent-aware clamping for MinPaneWidth = 320 on a 1000px container -> [0.32, 0.68].
	if !w.SetSplitRatioForExtent(splitID, 0.2, 1000) {
		t.Fatal("SetSplitRatioForExtent failed")
	}
	if got := w.Root().Split.Ratio; math.Abs(float64(got-0.32)) > 1e-4 {
		t.Fatalf("clamped ratio = %v, want 0.32", got)
	}
	if !w.SetSplitRatioForExtent(splitID, 0.85, 1000) {
		t.Fatal("SetSplitRatioForExtent failed")
	}
	if got := w.Root().Split.Ratio; math.Abs(float64(got-0.68)) > 1e-4 {
		t.Fatalf("clamped ratio = %v, want 0.68", got)
	}

	// Narrow container <= 2*MinPaneWidth pins to 0.5.
	if got := ClampSplitRatio(0.2, 600, MinPaneWidth); got != DefaultSplitRatio {
		t.Fatalf("narrow container clamp = %v, want 0.5", got)
	}
	if got := ClampSplitRatio(float32(math.NaN()), 1000, MinPaneWidth); got != DefaultSplitRatio {
		t.Fatalf("NaN clamp = %v, want 0.5", got)
	}

	// EqualizeSplit resets to 0.5.
	if !w.EqualizeSplit(splitID) {
		t.Fatal("EqualizeSplit failed")
	}
	if got := w.Root().Split.Ratio; got != DefaultSplitRatio {
		t.Fatalf("after EqualizeSplit ratio = %v, want 0.5", got)
	}
}

func TestComposeCloseTabCollapsesParentSplitCleanly(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()

	pane0, _ := w.FrontPane()
	pane1, _, _ := w.SplitHorizontal(pane0, p1)
	col2, _ := w.StackSheet(pane1, p2)
	w.SetScroll(col2, ScrollPosition{Y: 55})

	// Closing top tab in pane1 keeps pane1 alive with p1.
	if !w.CloseTab(pane1, 1) {
		t.Fatal("CloseTab(pane1, 1) failed")
	}
	if leaf := w.Root().FindLeaf(pane1); leaf == nil || len(leaf.Tabs) != 1 || leaf.Tabs[0].SheetID != p1 {
		t.Fatalf("pane1 after closing second tab = %#v", leaf)
	}
	// Closing last tab in pane1 collapses the split back to single leaf pane0!
	if !w.CloseTab(pane1, 0) {
		t.Fatal("CloseTab(pane1, 0) failed")
	}
	root := w.Root()
	if root == nil || !root.IsLeaf() || root.Leaf.ID != pane0 {
		t.Fatalf("closing last tab should collapse parent split to pane0, got %#v", root)
	}
	if active, ok := w.Active(); !ok || active != 0 {
		t.Fatalf("focus should return to page 0, got (%d, %v)", active, ok)
	}

	// Closing the final remaining tab leaves root == nil, and DropSheet can reopen on empty desk.
	if !w.CloseTab(pane0, 0) {
		t.Fatal("CloseTab(pane0, 0) failed")
	}
	if w.Root() != nil {
		t.Fatalf("expected nil root after closing last tab, got %#v", w.Root())
	}
	if !w.DropSheet(p2, "", ZoneStackTab) {
		t.Fatal("DropSheet on empty desk failed")
	}
	if place, _ := w.Place(front(t, w)); place.Scroll.Y != 55 {
		t.Fatalf("reopened sheet should preserve closed tab's scroll 55, got %+v", place)
	}
}

func TestComposeLayoutJSONRoundTripAndBackwardCompat(t *testing.T) {
	t.Parallel()
	sessions := []Session{
		newTestSession(0, "zero"),
		newTestSession(1, "one"),
		newTestSession(2, "two"),
		newTestSession(3, "three"),
	}
	create := func(id PageID) (Session, error) { return newTestSession(id, ""), nil }

	// 1. Legacy 1D JSON (no "tree" field) restores cleanly.
	legacyJSON := `{"columns":[{"page":2,"place":{"Scroll":{"Y":42}}},{"page":0}],"front":0,"has_front":true}`
	legacyLayout, err := UnmarshalLayoutJSON([]byte(legacyJSON))
	if err != nil {
		t.Fatal(err)
	}
	wLegacy, err := Restore(sessions, legacyLayout, create)
	if err != nil {
		t.Fatal(err)
	}
	if got := pagesOf(wLegacy); !slices.Equal(got, []PageID{2, 0}) {
		t.Fatalf("legacy pages = %v, want [2 0]", got)
	}
	if active, ok := wLegacy.Active(); !ok || active != 2 {
		t.Fatalf("legacy active = (%d, %v), want 2", active, ok)
	}
	if place, _ := wLegacy.Place(front(t, wLegacy)); place.Scroll.Y != 42 {
		t.Fatalf("legacy scroll = %+v, want Y=42", place)
	}

	// 2. Full 2D split + tab stack + custom ratio round-trips via JSON.
	w, err := New(sessions[0], create)
	if err != nil {
		t.Fatal(err)
	}
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()
	p3, _ := w.CreatePage()

	pane0, _ := w.FrontPane()
	rightPane, _, _ := w.SplitHorizontal(pane0, p1)
	w.SetSplitRatio(w.Root().Split.ID, 0.35)
	bottomRight, _, _ := w.SplitVertical(rightPane, p2)
	col3, _ := w.StackSheet(bottomRight, p3)
	w.SetScroll(col3, ScrollPosition{Y: 120})
	w.SelectTab(bottomRight, 1)

	raw, err := MarshalLayoutJSON(w.Layout())
	if err != nil {
		t.Fatal(err)
	}
	// Verify JSON contains readable axis names ("horizontal", "vertical").
	var rawMap map[string]any
	if err := json.Unmarshal(raw, &rawMap); err != nil {
		t.Fatal(err)
	}
	if rawMap["tree"] == nil {
		t.Fatalf("expected tree in serialized JSON: %s", string(raw))
	}

	decoded, err := UnmarshalLayoutJSON(raw)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Restore(sessions, decoded, create)
	if err != nil {
		t.Fatal(err)
	}
	if !restored.Has2DComposition() {
		t.Fatal("restored 2D layout should report Has2DComposition() == true")
	}
	rRoot := restored.Root()
	if rRoot == nil || !rRoot.IsSplit() || rRoot.Split.Axis != AxisHorizontal || math.Abs(float64(rRoot.Split.Ratio-0.35)) > 1e-4 {
		t.Fatalf("restored root mismatch: %#v", rRoot)
	}
	if !rRoot.Split.Second.IsSplit() || rRoot.Split.Second.Split.Axis != AxisVertical {
		t.Fatalf("restored right branch should be vertical split: %#v", rRoot.Split.Second)
	}
	brLeaf := rRoot.Split.Second.Split.Second.Leaf
	if brLeaf == nil || len(brLeaf.Tabs) != 2 || brLeaf.Tabs[0].SheetID != p2 || brLeaf.Tabs[1].SheetID != p3 || brLeaf.ActiveTab != 1 {
		t.Fatalf("restored stacked tabs mismatch: %#v", brLeaf)
	}
	if active, ok := restored.Active(); !ok || active != p3 {
		t.Fatalf("restored active = (%d, %v), want %d", active, ok, p3)
	}
	if place, _ := restored.Place(front(t, restored)); place.Scroll.Y != 120 {
		t.Fatalf("restored active tab scroll = %+v, want Y=120", place)
	}

	// 3. Stale pages in a 2D tree are pruned cleanly on Restore without leaving empty splits.
	staleSessions := sessions[:2] // only pages 0 and 1 exist
	pruned, err := Restore(staleSessions, decoded, create)
	if err != nil {
		t.Fatal(err)
	}
	if got := pagesOf(pruned); !slices.Equal(got, []PageID{0, 1}) {
		t.Fatalf("pruned 2D pages = %v, want [0 1]", got)
	}
	if !pruned.Root().IsSplit() || !pruned.Root().Split.Second.IsLeaf() {
		t.Fatalf("stale vertical split should collapse cleanly to leaf, got %#v", pruned.Root())
	}
}

func TestComposeTreeSnapshotMarshalAndSetTree(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()

	pane0, _ := w.FrontPane()
	rightPane, _, err := w.SplitHorizontal(pane0, p1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.StackSheet(rightPane, p2); err != nil {
		t.Fatal(err)
	}
	w.SetSplitRatio(w.Tree().Split.ID, 0.4)

	snap := w.DeskTreeSnapshot()
	if snap.Tree == nil || snap.FrontPane != rightPane {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	raw, err := MarshalTree(snap.Tree)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := UnmarshalTree(raw)
	if err != nil {
		t.Fatal(err)
	}
	if decoded == nil || !decoded.IsSplit() || math.Abs(float64(decoded.Split.Ratio-0.4)) > 1e-4 {
		t.Fatalf("decoded tree mismatch: %#v", decoded)
	}

	// Mutate decoded tree to vertical split with active tab 0, apply via SetTree.
	decoded.Split.Axis = AxisVertical
	decoded.Split.Second.Leaf.ActiveTab = 0
	revBefore := w.LayoutRev()
	if !w.SetTree(decoded) {
		t.Fatal("SetTree failed")
	}
	if w.LayoutRev() <= revBefore {
		t.Fatal("SetTree should bump layoutRev")
	}
	got := w.Tree()
	if got == nil || !got.IsSplit() || got.Split.Axis != AxisVertical || got.Split.Second.Leaf.ActiveTab != 0 {
		t.Fatalf("after SetTree got %#v", got)
	}
}

func TestComposeNestedHorizontalSplitSubtreeMinExtents(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()

	paneA, _ := w.FrontPane()
	paneC, _, _ := w.SplitHorizontal(paneA, p2)
	paneB, _, _ := w.SplitHorizontal(paneA, p1)
	_ = paneB

	// Tree is H(H(A, B), C) with default 0.5/0.5 ratios on a 1000pt wide Desk.
	root := w.Tree()
	if got := root.MinWidth(1); got != 3*MinPaneWidth+2 {
		t.Fatalf("MinWidth(1) = %v, want %v", got, 3*MinPaneWidth+2)
	}
	rects := LayoutRects(root, PaneRect{X: 0, Y: 0, W: 1000, H: 800}, 1)
	leaves := root.Leaves()
	if len(leaves) != 3 {
		t.Fatalf("expected 3 leaves, got %d", len(leaves))
	}
	for _, leaf := range leaves {
		r := rects[leaf.ID]
		if r.W < MinPaneWidth-0.01 {
			t.Fatalf("leaf %s width = %v, want >= %v (all=%+v)", leaf.ID, r.W, MinPaneWidth, rects)
		}
	}
	if rects[paneC].W < MinPaneWidth-0.01 {
		t.Fatalf("rightmost leaf width = %v, want >= %v", rects[paneC].W, MinPaneWidth)
	}

	// Clamping outer split at 1000pt must prevent shrinking H(A,B) below 641pt.
	w.SetSplitRatioForExtent(root.Split.ID, 0.2, 999)
	if got := w.Tree().Split.Ratio * 999; got < 2*MinPaneWidth+1-0.5 {
		t.Fatalf("outer first branch width = %v, want >= %v", got, 2*MinPaneWidth+1)
	}
}

func TestComposeHybridSplitAndStripOperationsAndJSONRoundTrip(t *testing.T) {
	t.Parallel()
	w, _ := newWorkspace(t, nil)
	p1, _ := w.CreatePage()
	p2, _ := w.CreatePage()
	p3, _ := w.CreatePage()
	p4, _ := w.CreatePage()

	pane0, _ := w.FrontPane()
	pane1, _, err := w.SlideSheet(pane0, p1, false)
	if err != nil {
		t.Fatalf("SlideSheet p1: %v", err)
	}
	pane2, _, err := w.SlideSheet(pane1, p2, false)
	if err != nil {
		t.Fatalf("SlideSheet p2: %v", err)
	}
	// Pure root sliding strip of 1-tab leaves is 1D (not 2D composed).
	if w.Has2DComposition() {
		t.Fatal("pure root PaneStrip of 1-tab leaves should not report Has2DComposition")
	}
	if root := w.Tree(); root == nil || !root.IsStrip() || len(root.Strip.Items) != 3 {
		t.Fatalf("expected 3-item root PaneStrip, got %#v", root)
	}

	// Pin pane0 out of the strip -> Split(H, pane0, Strip[pane1, pane2]).
	if !w.PinFromStrip(pane0) {
		t.Fatal("PinFromStrip failed")
	}
	if !w.Has2DComposition() {
		t.Fatal("Split containing PaneStrip must report Has2DComposition")
	}
	root := w.Tree()
	if !root.IsSplit() || root.Split.Axis != AxisHorizontal || !root.Split.Second.IsStrip() || len(root.Split.Second.Strip.Items) != 2 {
		t.Fatalf("expected Split(H, Leaf, Strip[2]), got %#v", root)
	}
	// Enclosing split only requires 2*MinPaneWidth+gap (Strip scrolls horizontally!).
	if got := root.MinWidth(1); got != 2*MinPaneWidth+1 {
		t.Fatalf("hybrid Split+Strip MinWidth(1) = %v, want %v", got, 2*MinPaneWidth+1)
	}

	// Split vertically inside the right sliding strip -> Split(H, pane0, Strip[Split(V, pane1, pane3), pane2]).
	pane3, _, err := w.SplitVertical(pane1, p3)
	if err != nil {
		t.Fatalf("SplitVertical inside strip: %v", err)
	}
	_ = pane3
	root = w.Tree()
	if !root.IsSplit() || !root.Split.Second.IsStrip() || !root.Split.Second.Strip.Items[0].IsSplit() {
		t.Fatalf("vertical split inside strip should remain nested inside the strip, got %#v", root)
	}

	// Drop p4 onto the whole right strip's bottom edge -> wraps the entire strip in a vertical split!
	stripID := root.Split.Second.Strip.ID
	if !w.DropSheet(p4, stripID, ZoneSplitBottom) {
		t.Fatal("DropSheet onto strip bottom edge failed")
	}
	root = w.Tree()
	if !root.IsSplit() || !root.Split.Second.IsSplit() || root.Split.Second.Split.Axis != AxisVertical || !root.Split.Second.Split.First.IsStrip() {
		t.Fatalf("dropping on strip bottom should wrap entire strip vertically, got %#v", root)
	}

	// JSON round-trip preserves exact hybrid Split+Strip hierarchy.
	raw, err := MarshalLayoutJSON(w.Layout())
	if err != nil {
		t.Fatalf("MarshalLayoutJSON: %v", err)
	}
	decoded, err := UnmarshalLayoutJSON(raw)
	if err != nil {
		t.Fatalf("UnmarshalLayoutJSON: %v", err)
	}
	if decoded.Tree == nil || !decoded.Tree.IsSplit() || !decoded.Tree.Split.Second.Split.First.IsStrip() {
		t.Fatalf("hybrid Strip did not survive JSON round-trip: %#v", decoded.Tree)
	}

	// ConvertSplitToStrip converts a split node into a sliding strip in place.
	if !w.ConvertSplitToStrip(root.Split.ID) {
		t.Fatal("ConvertSplitToStrip failed")
	}
	if got := w.Tree(); got == nil || !got.IsStrip() {
		t.Fatalf("ConvertSplitToStrip should replace root split with Strip, got %#v", got)
	}
	_ = pane2
}
