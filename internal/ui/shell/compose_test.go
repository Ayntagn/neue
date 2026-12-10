package shell

import (
	"math"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo/ui"
)

func composeDesk(t *testing.T) (*State, *ui.Tester) {
	t.Helper()
	state, _, tester := onDesk(t)
	state.Sheet = func(c *ui.Context, page Page, _ SheetFrame) {
		ui.Text(c, "Body of "+page.Column)
	}
	settle(tester)
	return state, tester
}

// Rest-state invariant: a leaf with 1 tab renders ZERO tab bar, in both 1D
// rest state and 2D split panes with single tabs.
func TestComposeRestStateZeroTabBarInvariant(t *testing.T) {
	state, tester := composeDesk(t)
	if state.DeskComposed() {
		t.Fatal("single-sheet desk should remain in 1D rest state")
	}
	if _, ok := tester.Find("Pane tabs"); ok {
		t.Fatal("single-tab rest state must render ZERO tab strip")
	}

	// Second sheet renders through composed split layout with interactive divider
	// while still preserving ZERO tab strip.
	joining(state, tester, sheetPage("7", "Chapter"))
	if !state.DeskComposed() {
		t.Fatal("two-sheet horizontal desk should render through composed layout for resizable divider")
	}
	if _, ok := tester.Find("Pane tabs"); ok {
		t.Fatal("two-sheet horizontal desk must render ZERO tab strip")
	}
	splitID := state.DeskPaneTree().Split.ID
	if _, ok := tester.Find("Resize split " + string(splitID)); !ok {
		t.Fatal("two-sheet horizontal desk must render an interactive resizable divider")
	}

	// Even after a vertical split (2D mode), single-tab leaves render ZERO tab strip.
	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	settle(tester)
	if !state.DeskComposed() {
		t.Fatal("vertical split should activate 2D composed desk")
	}
	if _, ok := tester.Find("Pane tabs"); ok {
		t.Fatal("single-tab panes in 2D split must still render ZERO tab strip")
	}
}

func TestStripModeKeepsTwoSheetsInHorizontalSlidingStrip(t *testing.T) {
	state, tester := composeDesk(t)
	state.Appearance.StripMode = true
	settle(tester)

	joining(state, tester, sheetPage("7", "Chapter"))
	if state.DeskComposed() {
		t.Fatal("two-sheet desk with StripMode enabled must remain in 1D sliding strip")
	}
	if state.DeskPaneTree() == nil || !state.DeskPaneTree().IsStrip() || len(state.DeskPaneTree().Leaves()) != 2 {
		t.Fatalf("two-sheet strip should form a 2-item DeskPaneStrip, got %#v", state.DeskPaneTree())
	}
	// Explicit vertical split preserves the sliding strip while splitting inside its slot!
	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	settle(tester)
	if !state.DeskComposed() {
		t.Fatal("explicit vertical split should activate hybrid composed desk even in StripMode")
	}
	if tree := state.DeskPaneTree(); tree == nil || !tree.IsStrip() || len(tree.Strip.Items) != 2 {
		t.Fatalf("vertical split inside sliding strip must keep root DeskPaneStrip intact, got %#v", tree)
	}
}

func TestDragStackedTabToOuterEdgeBecomesSlidingStrip(t *testing.T) {
	state, tester := composeDesk(t)
	paneID := state.DeskPaneTree().Leaf.ID
	if !state.StackPaneSheet(paneID, sheetPage("7", "Chapter")) {
		t.Fatal("StackPaneSheet failed")
	}
	settle(tester)
	if !state.DeskComposed() {
		t.Fatal("stacked tabs should activate composed desk")
	}

	// Verify outer right 12pt edge resolves to ZoneAfter (landing line),
	// while inner right 25% band resolves to ZoneSplitRight (fixed split).
	paneRect := state.desk.compose.leafRects[paneID].Rect
	outerTarget := state.resolveDeskDropTarget(paneID, 1, true, paneRect.X+paneRect.W-4, paneRect.Y+paneRect.H/2)
	if outerTarget.Zone != workspace.ZoneAfter || !outerTarget.IsLine {
		t.Fatalf("outer edge drop target = %+v, want ZoneAfter landing line", outerTarget)
	}
	innerTarget := state.resolveDeskDropTarget(paneID, 1, true, paneRect.X+paneRect.W-80, paneRect.Y+paneRect.H/2)
	if innerTarget.Zone != workspace.ZoneSplitRight || innerTarget.IsLine {
		t.Fatalf("inner right band drop target = %+v, want ZoneSplitRight half preview", innerTarget)
	}

	// Dropping the tab on the outer right edge detaches it into horizontally sliding pages!
	if !state.MoveDeskTab(paneID, 1, paneID, outerTarget.Zone) {
		t.Fatal("MoveDeskTab ZoneAfter failed")
	}
	settle(tester)
	if state.DeskComposed() {
		t.Fatal("detaching a stacked tab to the outer edge should become horizontally sliding strip pages")
	}
	if len(state.Open) != 2 {
		t.Fatalf("expected 2 open sliding columns, got %d", len(state.Open))
	}

	// Re-stacking via StackPaneSheet cleanly re-enters composed mode.
	firstPane := state.DeskPaneTree().Leaves()[0].ID
	if !state.StackPaneSheet(firstPane, sheetPage("8", "Notes")) {
		t.Fatal("re-stacking failed")
	}
	settle(tester)
	if !state.DeskComposed() {
		t.Fatal("stacking a tab should return to composed mode")
	}
}

// 2D H/V split rendering via keyboard shortcuts (⌘⇧\, ⌘\) and spatial focus (⌘⌥←→↑↓).
func TestCompose2DSplitRenderingAndKeyboardShortcuts(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "Alpha")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	// ⌘\ splits right (horizontal), ⌘⇧\ splits down (vertical).
	tester.Key(ui.Cmd, ui.KeyBackslash)
	settle(tester)
	tester.Key(ui.Cmd|ui.Shift, ui.KeyBackslash)
	settle(tester)

	tree := state.DeskPaneTree()
	if tree == nil || !tree.IsSplit() || tree.Split.Axis != workspace.AxisHorizontal {
		t.Fatalf("expected horizontal root split, got %#v", tree)
	}
	if !tree.Split.Second.IsSplit() || tree.Split.Second.Split.Axis != workspace.AxisVertical {
		t.Fatalf("expected vertical split on right branch, got %#v", tree.Split.Second)
	}

	// Verify rendered 2D geometry: left pane fills full height, top-right and bottom-right stack vertically.
	leaves := tree.Leaves()
	if len(leaves) != 3 {
		t.Fatalf("expected 3 leaves, got %d", len(leaves))
	}
	leftRect := state.desk.compose.leafRects[leaves[0].ID].Rect
	topRightRect := state.desk.compose.leafRects[leaves[1].ID].Rect
	bottomRightRect := state.desk.compose.leafRects[leaves[2].ID].Rect
	if abs(leftRect.H-850) > 2 {
		t.Fatalf("left pane should span full height 850, got %+v", leftRect)
	}
	if bottomRightRect.Y <= topRightRect.Y+topRightRect.H-1 {
		t.Fatalf("bottom-right pane %+v should sit below top-right pane %+v", bottomRightRect, topRightRect)
	}

	// Currently focused on bottom-right; ⌃⌘↑ moves to top-right, ⌃⌘← moves to left, ⌃⌘→ moves back right.
	// (⌘⌥↑/↓ stay reserved for editor heading navigation.)
	if state.ActiveColumn != leaves[2].Tabs[0].Column {
		t.Fatalf("expected focus on bottom-right %q, got %q", leaves[2].Tabs[0].Column, state.ActiveColumn)
	}
	tester.Key(ui.Ctrl|ui.Cmd, ui.KeyUp)
	settle(tester)
	if state.ActiveColumn != leaves[1].Tabs[0].Column {
		t.Fatalf("⌃⌘↑ should focus top-right %q, got %q", leaves[1].Tabs[0].Column, state.ActiveColumn)
	}
	tester.Key(ui.Ctrl|ui.Cmd, ui.KeyLeft)
	settle(tester)
	if state.ActiveColumn != leaves[0].Tabs[0].Column {
		t.Fatalf("⌃⌘← should focus left %q, got %q", leaves[0].Tabs[0].Column, state.ActiveColumn)
	}
	tester.Key(ui.Ctrl|ui.Cmd, ui.KeyRight)
	settle(tester)
	if state.ActiveColumn != leaves[1].Tabs[0].Column && state.ActiveColumn != leaves[2].Tabs[0].Column {
		t.Fatalf("⌃⌘→ should focus right branch, got %q", state.ActiveColumn)
	}
}

// Multi-tab strip renders at 28pt when 2+ tabs exist, supports click switch,
// ⌃Tab / ⌃⇧Tab cycling, middle-click close, switcher selection, and restores
// zero-tab-bar invariant when reduced back to 1 tab.
func TestComposeMultiTabStripCyclingAndSwitcher(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "First")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	paneID := state.DeskPaneTree().Leaves()[0].ID
	if !state.StackPaneSheet(paneID, sheetPage("2", "Second")) {
		t.Fatal("StackPaneSheet Second failed")
	}
	if !state.StackPaneSheet(paneID, sheetPage("3", "Third")) {
		t.Fatal("StackPaneSheet Third failed")
	}
	settle(tester)

	tabBar, ok := tester.Find("Pane tabs")
	if !ok {
		t.Fatal("multi-tab pane should render Pane tabs strip")
	}
	if abs(tabBar.H-tabStripHeight) > 2 {
		t.Fatalf("tab strip height = %v, want ~%v", tabBar.H, tabStripHeight)
	}
	if !tester.HasText("Body of 3") {
		t.Fatalf("active tab Third should render its body; texts=%v", tester.Texts())
	}

	// ⌃Tab wraps forward from Third (idx 2) -> First (idx 0).
	tester.Key(ui.Ctrl, ui.KeyTab)
	settle(tester)
	if state.ActiveColumn != "1" || !tester.HasText("Body of 1") {
		t.Fatalf("⌃Tab should cycle to First, active=%q", state.ActiveColumn)
	}

	// ⌃⇧Tab wraps backward from First (idx 0) -> Third (idx 2).
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyTab)
	settle(tester)
	if state.ActiveColumn != "3" {
		t.Fatalf("⌃⇧Tab should cycle back to Third, active=%q", state.ActiveColumn)
	}

	// Click "Second" tab directly.
	if err := tester.Click("Second"); err != nil {
		t.Fatalf("clicking Second tab failed: %v", err)
	}
	settle(tester)
	if state.ActiveColumn != "2" || !tester.HasText("Body of 2") {
		t.Fatalf("clicking Second tab should switch to it, active=%q", state.ActiveColumn)
	}

	// Desk Switcher (⌘P) shows composed tabs and switches to First.
	if !state.OpenSwitcher() {
		t.Fatal("OpenSwitcher failed")
	}
	settle(tester)
	if !tester.HasText("Tab 1/3") {
		t.Fatalf("switcher should show Tab 1/3 metadata; texts=%v", tester.Texts())
	}
	state.switchTo(state.switchRows()[0], false)
	settle(tester)
	if state.ActiveColumn != "1" {
		t.Fatalf("switcher should focus First, got %q", state.ActiveColumn)
	}

	// Middle-click "Third" tab to close it; then close "Second" -> back to 1 tab (ZERO tab strip!).
	thirdRect, ok := tester.Find("Third")
	if !ok {
		t.Fatal("Third tab should be visible")
	}
	tester.PressButton(2, thirdRect.X+thirdRect.W/2, thirdRect.Y+thirdRect.H/2)
	tester.ReleaseButton(2, thirdRect.X+thirdRect.W/2, thirdRect.Y+thirdRect.H/2)
	settle(tester)
	if len(state.DeskPaneTree().Leaves()[0].Tabs) != 2 {
		t.Fatalf("middle-click should close Third tab, got %d tabs", len(state.DeskPaneTree().Leaves()[0].Tabs))
	}
	if !state.CloseDeskTab(paneID, 1) {
		t.Fatal("CloseDeskTab(1) failed")
	}
	settle(tester)
	if _, ok := tester.Find("Pane tabs"); ok {
		t.Fatal("closing back to 1 tab must restore ZERO tab strip")
	}
}

// Dragging a pane title onto target pane center stacks tabs, onto bottom 20%
// splits vertically, onto outer 24pt sibling seam shows 2pt landingLine and
// reorders siblings, and Esc cancels cleanly without mutating layout.
func TestComposeDragToSplitStackReorderAndEscCancel(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "LeftPane"), sheetPage("2", "RightPane")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	// Hover LeftPane so its head is fully visible, then locate its title pill drag handle.
	tester.Move(200, 200)
	settle(tester)
	leftID := state.DeskPaneTree().Leaves()[0].ID
	leftPill, ok := state.desk.compose.titleRects[leftID]
	if !ok || leftPill.W <= 0 {
		t.Fatalf("LeftPane title pill drag handle should be shown; rects=%+v texts=%v", state.desk.compose.titleRects, tester.Texts())
	}

	// 1. Drag LeftPane title pill toward RightPane center, then press Esc -> cancels without mutating!
	sx, sy := leftPill.X+leftPill.W/2, leftPill.Y+leftPill.H/2
	tester.Press(sx, sy)
	tester.Move(950, 425)
	tester.Advance(50 * time.Millisecond)
	tester.Frame()
	if !state.desk.drag.active {
		t.Fatal("dragging pane title pill >=4pt should activate paneDrag")
	}
	if _, ok := tester.Find("Drop highlight"); !ok {
		t.Fatalf("dragging over target pane center should show Drop highlight preview; drag=%+v rects=%+v texts=%v",
			state.desk.drag, state.desk.compose.leafRects, tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(950, 425)
	settle(tester)
	if state.desk.drag.active || len(state.DeskPaneTree().Leaves()) != 2 {
		t.Fatal("Escape during drag should cancel cleanly without mutating layout")
	}

	// 2. Drag LeftPane title pill onto RightPane bottom 25% edge -> splits vertically!
	tester.Move(200, 200)
	settle(tester)
	leftID = state.DeskPaneTree().Leaves()[0].ID
	leftPill = state.desk.compose.titleRects[leftID]
	sx, sy = leftPill.X+leftPill.W/2, leftPill.Y+leftPill.H/2
	tester.Press(sx, sy)
	tester.Move(950, 780) // bottom 25% of RightPane (850px tall -> y=780 is ~92%)
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneSplitBottom {
		t.Fatalf("expected ZoneSplitBottom at (950,780), got %v", state.desk.drag.target.Zone)
	}
	tester.Release(950, 780)
	settle(tester)
	tree := state.DeskPaneTree()
	if !tree.IsSplit() || tree.Split.Axis != workspace.AxisVertical {
		t.Fatalf("dropping LeftPane onto RightPane bottom should produce vertical split, got %#v", tree)
	}

	// 3. Drag top pane title pill onto bottom pane center -> stacks as tabs!
	tester.Move(600, 100)
	settle(tester)
	topID := state.DeskPaneTree().Leaves()[0].ID
	topPill, ok := state.desk.compose.titleRects[topID]
	if !ok || topPill.W <= 0 {
		t.Fatalf("RightPane title pill drag handle should be visible; rects=%+v texts=%v", state.desk.compose.titleRects, tester.Texts())
	}
	tester.Press(topPill.X+topPill.W/2, topPill.Y+topPill.H/2)
	tester.Move(600, 650) // center of bottom pane
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneStackTab {
		t.Fatalf("expected ZoneStackTab over center of bottom pane, got %v", state.desk.drag.target.Zone)
	}
	tester.Release(600, 650)
	settle(tester)
	tree = state.DeskPaneTree()
	if !tree.IsLeaf() || len(tree.Leaf.Tabs) != 2 {
		t.Fatalf("dropping onto center should stack into 1 leaf with 2 tabs, got %#v", tree)
	}

	// 4. Drag a tab title out of the 2-tab pane onto its own right 20% edge -> detaches into horizontal split!
	tabAccess, ok := tester.AccessByRole(ui.RoleTab, "RightPane")
	if !ok {
		t.Fatal("RightPane tab should be shown")
	}
	tabRect := tabAccess.Bounds
	tester.Press(tabRect.X+tabRect.W/2, tabRect.Y+tabRect.H/2)
	tester.Move(1180, 425) // right 20% of 1260px pane
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneSplitRight {
		t.Fatalf("expected ZoneSplitRight detaching tab to right edge, got %v", state.desk.drag.target.Zone)
	}
	tester.Release(1180, 425)
	settle(tester)
	tree = state.DeskPaneTree()
	if !tree.IsSplit() || tree.Split.Axis != workspace.AxisHorizontal {
		t.Fatalf("detaching tab to right edge should create horizontal split, got %#v", tree)
	}

	// 5. Alt-drag right pane onto the outer 24pt seam between siblings -> landingLine + reorder!
	leaves := tree.Leaves()
	firstID, secondID := leaves[0].ID, leaves[1].ID
	tester.HoldModifiers(ui.Alt)
	tester.Press(950, 425)
	tester.Move(626, 425) // within 12pt of seam at x=630
	tester.Frame()
	if !state.desk.drag.active || !state.desk.drag.target.IsLine {
		t.Fatalf("Alt-drag over sibling seam should show landing line, drag=%+v", state.desk.drag)
	}
	line, ok := tester.Find("Drop landing line")
	if !ok || abs(line.W-landingLineWidth) > 0.5 || abs(line.Y-landingLineInset) > 1 {
		t.Fatalf("expected 2pt landing line with 24pt inset, got (%v, %+v)", ok, line)
	}
	tester.Release(626, 425)
	tester.HoldModifiers(0)
	settle(tester)
	// Also test outer left seam reorder to swap order explicitly.
	tester.HoldModifiers(ui.Alt)
	tester.Press(950, 425)
	tester.Move(6, 425) // outer left 12pt edge of first pane -> ZoneBefore firstID
	tester.Frame()
	tester.Release(6, 425)
	tester.HoldModifiers(0)
	settle(tester)
	reordered := state.DeskPaneTree().Leaves()
	if len(reordered) != 2 || reordered[0].ID != secondID || reordered[1].ID != firstID {
		t.Fatalf("expected reordered [%s, %s], got %+v", secondID, firstID, reordered)
	}
}

// Draggable 1pt dividers resize ratios smoothly while enforcing min pane size
// (320×160pt), show resize cursors, and double-click resets ratio to 0.5.
func TestComposeDividerDragClampAndDoubleClickEqualize(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "One"), sheetPage("2", "Two")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	// Enter 2D composed mode with a horizontal split (1260x850) and vertical sub-split.
	tree := state.DeskPaneTree()
	hSplitID := tree.Split.ID
	state.SetDeskSplitRatio(hSplitID, 0.5)
	state.desk.compose.composed = true
	settle(tester)

	divRect, ok := tester.Find("Resize split " + string(hSplitID))
	if !ok {
		t.Fatalf("horizontal split divider handle should exist; texts=%v", tester.Texts())
	}
	if abs(divRect.W-dividerHitSize) > 0.5 {
		t.Fatalf("divider hit zone width = %v, want %v", divRect.W, dividerHitSize)
	}

	// Hover divider -> ResizeEW cursor.
	cx, cy := divRect.X+divRect.W/2, divRect.Y+divRect.H/2
	tester.Move(cx, cy)
	tester.Frame()
	if tester.Cursor() != ui.CursorResizeEW {
		t.Fatalf("cursor over horizontal split divider = %v, want CursorResizeEW", tester.Cursor())
	}

	// Drag divider far left (attempting < 320pt) -> ratio clamps to 320 / 1259 (~0.254).
	tester.Press(cx, cy)
	for i := 1; i <= 10; i++ {
		tester.Move(cx-float32(i)*50, cy)
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	tester.Release(cx-500, cy)
	settle(tester)

	clampedRatio := state.DeskPaneTree().Split.Ratio
	wantMinRatio := workspace.MinPaneWidth / (1260 - columnGap)
	if math.Abs(float64(clampedRatio-wantMinRatio)) > 0.01 {
		t.Fatalf("dragged ratio = %v, want clamped >= min width ratio ~%v", clampedRatio, wantMinRatio)
	}

	// Double-click the moved divider -> EqualizeSplit resets ratio back to 0.5!
	divRect, ok = tester.Find("Resize split " + string(hSplitID))
	if !ok {
		t.Fatal("moved divider should still be present")
	}
	cx, cy = divRect.X+divRect.W/2, divRect.Y+divRect.H/2
	tester.ClickAt(cx, cy)
	tester.Advance(50 * time.Millisecond)
	tester.ClickAt(cx, cy)
	settle(tester)
	if got := state.DeskPaneTree().Split.Ratio; math.Abs(float64(got-workspace.DefaultSplitRatio)) > 0.001 {
		t.Fatalf("double-clicking divider should equalize ratio to 0.5, got %v", got)
	}

	// Verify vertical split divider shows ResizeNS cursor and clamps to MinPaneHeight=160.
	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	settle(tester)
	vSplitID := state.DeskPaneTree().Split.First.Split.ID
	vDiv, ok := tester.Find("Resize split " + string(vSplitID))
	if !ok {
		t.Fatal("vertical split divider handle should exist")
	}
	vcx, vcy := vDiv.X+vDiv.W/2, vDiv.Y+vDiv.H/2
	tester.Move(vcx, vcy)
	tester.Frame()
	if tester.Cursor() != ui.CursorResizeNS {
		t.Fatalf("cursor over vertical split divider = %v, want CursorResizeNS", tester.Cursor())
	}
	tester.Press(vcx, vcy)
	for i := 1; i <= 10; i++ {
		tester.Move(vcx, vcy-float32(i)*40)
		tester.Advance(16 * time.Millisecond)
		tester.Frame()
	}
	tester.Release(vcx, vcy-400)
	settle(tester)
	vRatio := state.DeskPaneTree().Split.First.Split.Ratio
	wantMinV := workspace.MinPaneHeight / (850 - columnGap)
	if math.Abs(float64(vRatio-wantMinV)) > 0.01 {
		t.Fatalf("vertical dragged ratio = %v, want clamped min height ratio ~%v", vRatio, wantMinV)
	}
}

// Dragging the sheet title pill >=4pt or holding it 150ms initiates paneDrag,
// while ordinary primary drags on empty top-bar space do NOT start paneDrag
// (preserving native DragWindow), and ⌥-drag anywhere on the header/pane DOES
// initiate paneDrag.
func TestComposeHoldThresholdAndWindowDragPreserved(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "HoldPane"), sheetPage("2", "OtherPane")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	// 1. Ordinary drag on empty top-bar space -> must NOT start paneDrag (preserves DragWindow).
	tester.Move(200, 200)
	settle(tester)
	tester.Press(350, 20)
	tester.Move(400, 20)
	tester.Frame()
	if state.desk.drag.pending || state.desk.drag.active {
		t.Fatal("dragging empty top-bar space must preserve DragWindow and never start paneDrag")
	}
	tester.Release(400, 20)
	settle(tester)

	// 2. Ordinary primary drag on sheet title pill >=4pt -> DOES start paneDrag!
	holdID := state.DeskPaneTree().Leaves()[0].ID
	pill, ok := state.desk.compose.titleRects[holdID]
	if !ok || pill.W <= 0 {
		t.Fatalf("HoldPane title pill should be shown; rects=%+v", state.desk.compose.titleRects)
	}
	cx, cy := pill.X+pill.W/2, pill.Y+pill.H/2
	tester.Press(cx, cy)
	tester.Move(cx+2, cy) // < 4pt threshold -> stays pending, not active yet
	tester.Frame()
	if state.desk.drag.active {
		t.Fatal("dragging title pill <4pt must not activate paneDrag yet")
	}
	tester.Move(cx+20, cy) // >= 4pt -> active!
	tester.Frame()
	if !state.desk.drag.active {
		t.Fatal("dragging sheet title pill >=4pt should start paneDrag")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(cx+20, cy)
	settle(tester)

	// 3. ⌥-drag (Alt+drag) on the header band DOES start paneDrag!
	tester.HoldModifiers(ui.Alt)
	tester.Press(350, 20)
	tester.Move(410, 40)
	tester.Frame()
	if !state.desk.drag.active {
		t.Fatal("⌥-drag on title bar should start paneDrag")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(410, 40)
	tester.HoldModifiers(0)
	settle(tester)

	// 4. Holding sheet title pill for 150ms without moving >=4pt activates paneDrag.
	pill = state.desk.compose.titleRects[holdID]
	cx, cy = pill.X+pill.W/2, pill.Y+pill.H/2
	tester.Press(cx, cy)
	tester.Advance(80 * time.Millisecond)
	tester.Frame()
	if state.desk.drag.active {
		t.Fatal("paneDrag should not activate before 150ms hold when pointer has not moved 4pt")
	}
	tester.Advance(100 * time.Millisecond)
	tester.Frame()
	if !state.desk.drag.active {
		t.Fatal("paneDrag should activate after 150ms hold on sheet title pill")
	}
	tester.Release(cx, cy)
	settle(tester)
}

// Nested horizontal split on a 1,000pt Desk gives all three leaves >= 320pt,
// and overshooting a divider drag clamps immediately without reverse dead-zone.
func TestComposeNestedHorizontalMinWidthAndClampedDividerDrag(t *testing.T) {
	state := New()
	state.Open = []Page{sheetPage("1", "A"), sheetPage("2", "B"), sheetPage("3", "C")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	state.ShowDesk()
	state.Sheet = func(c *ui.Context, page Page, _ SheetFrame) {
		ui.Text(c, "Body "+page.Title)
	}
	// Build H(H(A, B), C) with 0.5/0.5 ratios.
	state.RestoreDeskTree(&workspace.PaneNode{
		Split: &workspace.PaneSplit{
			ID: "s1", Axis: workspace.AxisHorizontal, Ratio: 0.5,
			First: &workspace.PaneNode{
				Split: &workspace.PaneSplit{
					ID: "s2", Axis: workspace.AxisHorizontal, Ratio: 0.5,
					First:  &workspace.PaneNode{Leaf: &workspace.PaneLeaf{ID: "p1", Tabs: []workspace.PaneTab{{SheetID: 1, ColumnID: 1}}}},
					Second: &workspace.PaneNode{Leaf: &workspace.PaneLeaf{ID: "p2", Tabs: []workspace.PaneTab{{SheetID: 2, ColumnID: 2}}}},
				},
			},
			Second: &workspace.PaneNode{Leaf: &workspace.PaneLeaf{ID: "p3", Tabs: []workspace.PaneTab{{SheetID: 3, ColumnID: 3}}}},
		},
	})
	state.desk.compose.composed = true

	tester := ui.NewTester(state.View, 1000, 800)
	settle(tester)

	for _, id := range []workspace.PaneID{"p1", "p2", "p3"} {
		g, ok := state.desk.compose.leafRects[id]
		if !ok {
			t.Fatalf("missing rendered rect for leaf %s", id)
		}
		if g.Rect.W < workspace.MinPaneWidth-0.5 {
			t.Fatalf("leaf %s rendered width = %v, want >= %v (all=%+v)", id, g.Rect.W, workspace.MinPaneWidth, state.desk.compose.leafRects)
		}
	}

	// Overshoot outer divider left past its clamped minimum, then reverse right by 20pt:
	// divider must move right immediately on the first reverse step (no unclamped overshoot accumulator).
	div, ok := tester.Find("Resize split s1")
	if !ok {
		t.Fatal("missing outer divider s1")
	}
	cx, cy := div.X+div.W/2, div.Y+div.H/2
	tester.Press(cx, cy)
	tester.Move(cx-300, cy)
	tester.Advance(16 * time.Millisecond)
	tester.Frame()
	atMin := state.DeskPaneTree().Split.Ratio

	tester.Move(cx-280, cy) // +20pt reverse movement immediately after overshoot
	tester.Advance(16 * time.Millisecond)
	tester.Frame()
	afterReverse := state.DeskPaneTree().Split.Ratio
	tester.Release(cx-280, cy)
	settle(tester)
	if afterReverse <= atMin+0.005 {
		t.Fatalf("reversing after overshoot should move divider immediately: atMin=%v afterReverse=%v", atMin, afterReverse)
	}
}

// OnTreeChanged fires on splits, swaps, tab stacks, active tab switches, and
// divider ratio changes; RestoreDeskTree restores the exact workspace tree.
func TestComposeOnTreeChangedAndRestoreDeskTree(t *testing.T) {
	state := New()
	state.Open = []Page{
		{ID: "1", Column: "c1", Title: "Alpha"},
		{ID: "2", Column: "c2", Title: "Beta"},
	}
	state.ActivePage, state.ActiveColumn = "1", "c1"
	state.ShowDesk()

	var changes int
	var lastTree *workspace.PaneNode
	state.OnTreeChanged = func(tree *workspace.PaneNode) {
		changes++
		lastTree = tree
	}

	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	if changes != 1 || lastTree == nil || !lastTree.IsSplit() {
		t.Fatalf("split should fire OnTreeChanged, changes=%d tree=%#v", changes, lastTree)
	}
	leaves := state.DeskPaneTree().Leaves()
	if !state.StackPaneSheet(leaves[0].ID, Page{ID: "3", Column: "c3", Title: "Gamma"}) {
		t.Fatal("StackPaneSheet failed")
	}
	if changes != 2 {
		t.Fatalf("stack should fire OnTreeChanged, changes=%d", changes)
	}
	if !state.SelectDeskTab(leaves[0].ID, 0) {
		t.Fatal("SelectDeskTab failed")
	}
	if changes != 3 {
		t.Fatalf("tab switch should fire OnTreeChanged, changes=%d", changes)
	}
	splitID := state.DeskPaneTree().Split.ID
	if !state.SetDeskSplitRatio(splitID, 0.35) {
		t.Fatal("SetDeskSplitRatio failed")
	}
	if changes != 4 || math.Abs(float64(lastTree.Split.Ratio-0.35)) > 1e-4 {
		t.Fatalf("ratio change should fire OnTreeChanged with 0.35, changes=%d tree=%#v", changes, lastTree)
	}

	// Restore into a fresh State from the authoritative *workspace.PaneNode.
	fresh := New()
	fresh.Open = append([]Page(nil), state.Open...)
	fresh.RestoreDeskTree(lastTree)
	restored := fresh.DeskPaneTree()
	if restored == nil || !restored.IsSplit() || math.Abs(float64(restored.Split.Ratio-0.35)) > 1e-4 {
		t.Fatalf("RestoreDeskTree mismatch: %#v", restored)
	}
	if !fresh.DeskComposed() {
		t.Fatal("restored 2D tree should activate DeskComposed")
	}
}

func TestHybrid2DSplitAndSlidingStripFreeComposition(t *testing.T) {
	state, tester := composeDesk(t)
	state.Appearance.StripMode = true
	settle(tester)

	// Open 3 pages in sliding strip mode -> pure 1D DeskPaneStrip.
	joining(state, tester, sheetPage("7", "Beta"))
	joining(state, tester, sheetPage("8", "Gamma"))
	if state.DeskComposed() {
		t.Fatal("3-page pure strip should render on stock 1D sliding strip")
	}
	if tree := state.DeskPaneTree(); tree == nil || !tree.IsStrip() || len(tree.Strip.Items) != 3 {
		t.Fatalf("expected 3-item DeskPaneStrip, got %#v", tree)
	}

	// 1. Vertical split inside sliding strip keeps root DeskPaneStrip + renders vertical divider!
	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	settle(tester)
	if !state.DeskComposed() {
		t.Fatal("hybrid strip with vertical split should render via composed Desk")
	}
	tree := state.DeskPaneTree()
	if tree == nil || !tree.IsStrip() || len(tree.Strip.Items) != 3 {
		t.Fatalf("vertical split inside strip must preserve 3-slot DeskPaneStrip, got %#v", tree)
	}
	if len(state.desk.compose.stripRects) != 1 {
		t.Fatalf("expected 1 rendered stripRect, got %+v", state.desk.compose.stripRects)
	}

	// 2. Pin first column out of the sliding strip -> Split(H, Pinned, Strip[...]) with resizable divider!
	firstCol := state.Open[0].Column
	if !state.PinColumnFromStrip(firstCol) {
		t.Fatal("PinColumnFromStrip failed")
	}
	settle(tester)
	tree = state.DeskPaneTree()
	if tree == nil || !tree.IsSplit() || tree.Split.Axis != workspace.AxisHorizontal || !tree.Split.Second.IsStrip() {
		t.Fatalf("expected Split(H, Pinned, Strip), got %#v", tree)
	}
	if _, ok := tester.Find("Resize split " + string(tree.Split.ID)); !ok {
		t.Fatal("pinned pane beside sliding strip must have an interactive resize divider")
	}

	// 3. Outer bottom 12pt edge of the sliding strip targets the ENTIRE strip container (ZoneSplitBottom).
	stripID := tree.Split.Second.Strip.ID
	stripRect, ok := state.desk.compose.stripRects[stripID]
	if !ok || stripRect.W <= 0 || stripRect.H <= 0 {
		t.Fatalf("missing stripRect for %s: %+v", stripID, state.desk.compose.stripRects)
	}
	bottomTarget := state.resolveDeskDropTarget("", -1, false, stripRect.X+stripRect.W/2, stripRect.Y+stripRect.H-4)
	if bottomTarget.DstPane != stripID || bottomTarget.Zone != workspace.ZoneSplitBottom {
		t.Fatalf("outer bottom edge of strip = %+v, want DstPane=%s ZoneSplitBottom", bottomTarget, stripID)
	}
	if !state.DropDeskSheet("9", bottomTarget.DstPane, bottomTarget.Zone) {
		t.Fatal("DropDeskSheet onto strip outer bottom edge failed")
	}
	settle(tester)
	tree = state.DeskPaneTree()
	if !tree.IsSplit() || !tree.Split.Second.IsSplit() || tree.Split.Second.Split.Axis != workspace.AxisVertical || !tree.Split.Second.Split.First.IsStrip() {
		t.Fatalf("dropping on strip outer bottom should dock fixed pane beneath entire sliding strip, got %#v", tree)
	}

	// 4. Dragging a sheet onto the outer right edge of the pinned left pane turns JUST the left pane into a local strip!
	leftPaneID := tree.Split.First.Leaf.ID
	if !state.DropDeskSheet("10", leftPaneID, workspace.ZoneAfter) {
		t.Fatal("DropDeskSheet ZoneAfter on pinned left pane failed")
	}
	settle(tester)
	tree = state.DeskPaneTree()
	if !tree.IsSplit() || !tree.Split.First.IsStrip() || !tree.Split.Second.IsSplit() || !tree.Split.Second.Split.First.IsStrip() {
		t.Fatalf("expected two independent sliding strips inside 2D split tree, got %#v", tree)
	}
}
