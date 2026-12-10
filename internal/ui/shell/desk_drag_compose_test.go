package shell

import (
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/spelling"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestRound5TitlePillDragThresholdControlsAndTopEdgeWindowDrag(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "Alpha"), sheetPage("2", "Beta")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	var treeToggled, closedCount int
	state.OnToggleFileTree = func() { treeToggled++ }
	state.CloseColumnID = func(col string) { closedCount++ }
	settle(tester)

	// Old invisible grip handle must be completely gone.
	if _, ok := tester.Find(locales.OffersMove()); ok {
		t.Fatal("legacy pane-drag-handle grip must be removed")
	}

	// Hover Alpha pane so header is fully shown, then hover title pill -> CursorGrab.
	tester.Move(200, 200)
	settle(tester)
	alphaID := state.DeskPaneTree().Leaves()[0].ID
	pill, ok := state.desk.compose.titleRects[alphaID]
	if !ok || pill.W <= 0 {
		t.Fatalf("Alpha title pill rect missing: %+v", state.desk.compose.titleRects)
	}
	px, py := pill.X+pill.W/2, pill.Y+pill.H/2
	tester.Move(px, py)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorGrab {
		t.Fatalf("cursor over title pill = %v, want CursorGrab", got)
	}

	// Dragging < 4 DIP must NOT activate pane drag; >= 4 DIP activates with CursorGrabbing + DeskDragActive().
	tester.Press(px, py)
	tester.Move(px+3, py)
	tester.Frame()
	if state.DeskDragActive() {
		t.Fatal("dragging title pill 3 DIP (<4 DIP threshold) must not activate drag")
	}
	tester.Move(px+10, py)
	tester.Frame()
	if !state.DeskDragActive() {
		t.Fatal("dragging title pill 10 DIP (>=4 DIP threshold) must activate drag")
	}
	if got := tester.Cursor(); got != ui.CursorGrabbing {
		t.Fatalf("cursor while actively dragging = %v, want CursorGrabbing", got)
	}
	// Cancel via Escape cleanly.
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(px+10, py)
	settle(tester)
	if state.DeskDragActive() {
		t.Fatal("Escape must cancel active drag")
	}

	// Nudging or clicking control buttons (× Close, File Tree) must NEVER start pane drag.
	treeBtn, ok := tester.Find(locales.FileTreeTitle())
	if !ok {
		t.Fatalf("expected File Tree button; texts=%v", tester.Texts())
	}
	tester.Press(treeBtn.X+treeBtn.W/2, treeBtn.Y+treeBtn.H/2)
	tester.Move(treeBtn.X+treeBtn.W/2+3, treeBtn.Y+treeBtn.H/2)
	tester.Frame()
	if state.desk.drag.pending || state.DeskDragActive() {
		t.Fatal("nudging File Tree button must NEVER start pane drag")
	}
	tester.Release(treeBtn.X+treeBtn.W/2+3, treeBtn.Y+treeBtn.H/2)
	settle(tester)
	if treeToggled != 1 {
		t.Fatalf("File Tree button click count = %d, want 1", treeToggled)
	}

	closeBtn, ok := tester.Find(locales.CloseNamed("Alpha"))
	if !ok {
		t.Fatalf("expected Close Alpha button; texts=%v", tester.Texts())
	}
	tester.Press(closeBtn.X+closeBtn.W/2, closeBtn.Y+closeBtn.H/2)
	tester.Move(closeBtn.X+closeBtn.W/2+2, closeBtn.Y+closeBtn.H/2)
	tester.Frame()
	if state.desk.drag.pending || state.DeskDragActive() {
		t.Fatal("nudging Close button must NEVER start pane drag")
	}
	tester.Release(closeBtn.X+closeBtn.W/2+2, closeBtn.Y+closeBtn.H/2)
	settle(tester)
	if closedCount != 1 {
		t.Fatalf("Close Alpha button click count = %d, want 1", closedCount)
	}

	// Split vertically so there is a bottom-half pane (r.Y > 1):
	// DragWindow() must ONLY attach to top-edge empty header bands, NEVER to title pills,
	// control buttons, or lower vertical split panes!
	if !state.SplitActiveVertical() {
		t.Fatal("SplitActiveVertical failed")
	}
	settle(tester)
	var bottomRect ui.Rect
	for _, g := range state.desk.compose.leafRects {
		if g.Rect.Y > 1 {
			bottomRect = g.Rect
		}
	}
	if bottomRect.H <= 0 {
		t.Fatalf("expected lower vertical split pane rect, got %+v", state.desk.compose.leafRects)
	}
	if len(state.desk.compose.windowDragRects) == 0 {
		t.Fatal("expected top-edge panes to register DragWindow regions")
	}
	for _, dr := range state.desk.compose.windowDragRects {
		if dr.Y > 1 {
			t.Fatalf("DragWindow region %+v must NOT be attached to lower vertical split pane (Y=%v)", dr, bottomRect.Y)
		}
		for _, tr := range state.desk.compose.titleRects {
			if rectsOverlap(dr, tr) {
				t.Fatalf("DragWindow region %+v overlaps title pill %+v", dr, tr)
			}
		}
		for _, cr := range state.desk.compose.controlRects {
			if rectsOverlap(dr, cr) {
				t.Fatalf("DragWindow region %+v overlaps control button %+v", dr, cr)
			}
		}
	}
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.W > 0 && a.H > 0 && b.W > 0 && b.H > 0 &&
		a.X < b.X+b.W-0.5 && a.X+a.W > b.X+0.5 &&
		a.Y < b.Y+b.H-0.5 && a.Y+a.H > b.Y+0.5
}

func TestRound5NotifyTreeChangedBeforeFocusDeskPagePreventsSnapBack(t *testing.T) {
	state := New()
	state.Open = []Page{
		{ID: "1", Column: "c1", Title: "Alpha"},
		{ID: "2", Column: "c2", Title: "Beta"},
	}
	state.ActivePage, state.ActiveColumn = "1", "c1"
	state.ShowDesk()
	state.syncCompose()

	// Simulate AppState: workspace stores last committed tree; SelectColumn triggers
	// refreshShell() which rebuilds state.Open from the committed tree!
	committedOrder := []string{"c1", "c2"}
	byCol := map[string]Page{
		"c1": {ID: "1", Column: "c1", Title: "Alpha"},
		"c2": {ID: "2", Column: "c2", Title: "Beta"},
		"c3": {ID: "3", Column: "c3", Title: "Gamma"},
		"c4": {ID: "4", Column: "c4", Title: "Delta"},
	}
	var events []string
	state.OnTreeChanged = func(tree *workspace.PaneNode) {
		events = append(events, "tree")
		var order []string
		if tree != nil {
			for _, leaf := range tree.Leaves() {
				for _, tab := range leaf.Tabs {
					col := "c" + itoa(int(tab.ColumnID))
					order = append(order, col)
				}
			}
		}
		committedOrder = order
	}
	state.SelectColumn = func(col string) {
		events = append(events, "focus:"+col)
		// Simulate AppState.refreshShell() overwriting state.Open from workspace!
		var rebuilt []Page
		for _, c := range committedOrder {
			if p, ok := byCol[c]; ok {
				rebuilt = append(rebuilt, p)
			}
		}
		if len(rebuilt) > 0 {
			state.Open = rebuilt
		}
		state.ActiveColumn = col
		if p, ok := byCol[col]; ok {
			state.ActivePage = p.ID
		}
	}

	leaves := state.DeskPaneTree().Leaves()
	p1, p2 := leaves[0].ID, leaves[1].ID

	// 1. MoveDeskPane sibling reorder (ZoneBefore): OnTreeChanged MUST fire before SelectColumn!
	events = nil
	if !state.MoveDeskPane(p2, p1, workspace.ZoneBefore) {
		t.Fatal("MoveDeskPane ZoneBefore failed")
	}
	if len(events) < 2 || events[0] != "tree" || events[1] != "focus:c2" {
		t.Fatalf("MoveDeskPane ZoneBefore callback order = %v, want [tree focus:c2]", events)
	}
	if got := []string{state.Open[0].Column, state.Open[1].Column}; !slices.Equal(got, []string{"c2", "c1"}) {
		t.Fatalf("state.Open snapped back after sibling reorder: got %v, want [c2 c1]", got)
	}

	// 2. MoveDeskPane split bottom (general move path): OnTreeChanged MUST fire before SelectColumn!
	events = nil
	if !state.MoveDeskPane(p1, p2, workspace.ZoneSplitBottom) {
		t.Fatal("MoveDeskPane ZoneSplitBottom failed")
	}
	if len(events) < 2 || events[0] != "tree" {
		t.Fatalf("MoveDeskPane ZoneSplitBottom callback order = %v, want tree first", events)
	}

	// 3. StackPaneSheet: OnTreeChanged MUST fire before SelectColumn!
	events = nil
	if !state.StackPaneSheet(p2, byCol["c3"]) {
		t.Fatal("StackPaneSheet failed")
	}
	if len(events) < 2 || events[0] != "tree" || events[1] != "focus:c3" {
		t.Fatalf("StackPaneSheet callback order = %v, want [tree focus:c3]", events)
	}
	if len(state.Open) != 3 {
		t.Fatalf("StackPaneSheet snapped back: len(Open)=%d, want 3", len(state.Open))
	}

	// 4. MoveDeskTab: OnTreeChanged MUST fire before SelectColumn!
	events = nil
	if !state.MoveDeskTab(p2, 1, p1, workspace.ZoneSplitRight) {
		t.Fatal("MoveDeskTab failed")
	}
	if len(events) < 2 || events[0] != "tree" || events[1] != "focus:c3" {
		t.Fatalf("MoveDeskTab callback order = %v, want [tree focus:c3]", events)
	}
	if !slices.Equal(committedOrder, []string{"c2", "c1", "c3"}) {
		t.Fatalf("MoveDeskTab committed order = %v, want [c2 c1 c3]", committedOrder)
	}

	// 5. DropDeskSheet (without Library): OnTreeChanged MUST fire before SelectColumn!
	events = nil
	byCol["compose-4-1"] = Page{ID: "4", Column: "compose-4-1", Title: "Delta"}
	if !state.DropDeskSheet("4", p1, workspace.ZoneStackTab) {
		t.Fatal("DropDeskSheet failed")
	}
	if len(events) < 2 || events[0] != "tree" {
		t.Fatalf("DropDeskSheet callback order = %v, want tree first", events)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestRound5TwoPaneHorizontalAlwaysHasResizableDividerAndDoubleClickEqualize(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "Left"), sheetPage("2", "Right")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	var lastTree *workspace.PaneNode
	state.OnTreeChanged = func(tree *workspace.PaneNode) { lastTree = tree }
	settle(tester)

	// Pure 2-pane horizontal Desk (ratio 0.5, single-tab leaves) MUST immediately
	// render an interactive resizable divider without needing a vertical split first!
	if !state.DeskComposed() {
		t.Fatal("2-pane horizontal Desk must render via composed split layout")
	}
	splitID := state.DeskPaneTree().Split.ID
	div, ok := tester.Find("Resize split " + string(splitID))
	if !ok {
		t.Fatalf("expected interactive divider for 2-pane horizontal Desk; texts=%v", tester.Texts())
	}
	cx, cy := div.X+div.W/2, div.Y+div.H/2
	tester.Move(cx, cy)
	tester.Frame()
	if got := tester.Cursor(); got != ui.CursorResizeEW {
		t.Fatalf("cursor over 2-pane horizontal divider = %v, want CursorResizeEW", got)
	}

	// Drag divider right by 120pt -> ratio updates & persists via OnTreeChanged!
	tester.Press(cx, cy)
	tester.Move(cx+120, cy)
	tester.Advance(16 * time.Millisecond)
	tester.Frame()
	tester.Release(cx+120, cy)
	settle(tester)

	resized := state.DeskPaneTree().Split.Ratio
	if resized <= 0.55 {
		t.Fatalf("dragging 2-pane divider right should increase ratio >0.55, got %v", resized)
	}
	if lastTree == nil || math.Abs(float64(lastTree.Split.Ratio-resized)) > 1e-4 {
		t.Fatalf("resized ratio %v was not persisted to OnTreeChanged (%#v)", resized, lastTree)
	}

	// Double-click equalizes back to 0.5!
	div, _ = tester.Find("Resize split " + string(splitID))
	cx, cy = div.X+div.W/2, div.Y+div.H/2
	tester.ClickAt(cx, cy)
	tester.Advance(50 * time.Millisecond)
	tester.ClickAt(cx, cy)
	settle(tester)
	if got := state.DeskPaneTree().Split.Ratio; math.Abs(float64(got-workspace.DefaultSplitRatio)) > 0.001 {
		t.Fatalf("double-clicking 2-pane divider should equalize ratio to 0.5, got %v", got)
	}

	// Reducing back to 1 pane restores clean stock rest state (zero tab bar, zero dividers).
	state.Open = []Page{sheetPage("1", "Left")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)
	if state.DeskComposed() {
		t.Fatal("single-pane Desk must return to clean rest state")
	}
	if _, ok := tester.Find("Resize split " + string(splitID)); ok {
		t.Fatal("single-pane Desk must render zero dividers")
	}
	if _, ok := tester.Find("Pane tabs"); ok {
		t.Fatal("single-pane Desk must render zero tab bar")
	}
}

func TestRound5AltDragNoEditorLeakAndMultiTabCloseReleaseSafety(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "First")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	var editorMovesDuringDrag int
	state.Sheet = func(c *ui.Context, page Page, _ SheetFrame) {
		box := ui.Box(c).Key("editor-probe-" + page.Column).Grow(1).WidthPercent(100)
		box.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerMove && state.DeskDragActive() {
				editorMovesDuringDrag++
			}
			return false
		})
		ui.Text(c, "Body of "+page.Column)
	}
	settle(tester)

	paneID := state.DeskPaneTree().Leaves()[0].ID
	if !state.StackPaneSheet(paneID, sheetPage("2", "Second")) {
		t.Fatal("StackPaneSheet Second failed")
	}
	if !state.StackPaneSheet(paneID, sheetPage("3", "Third")) {
		t.Fatal("StackPaneSheet Third failed")
	}
	settle(tester)

	// 1. Alt-drag over pane activates DeskDragActive() and captures pointer moves so editor sees zero moves!
	tester.HoldModifiers(ui.Alt)
	tester.Press(300, 300)
	tester.Move(350, 340)
	tester.Frame()
	if !state.DeskDragActive() {
		t.Fatal("Alt-drag should activate DeskDragActive()")
	}
	tester.Move(420, 400)
	tester.Frame()
	if editorMovesDuringDrag != 0 {
		t.Fatalf("editor received %d pointer moves during active Alt-drag; capture overlay must block selection leak", editorMovesDuringDrag)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(420, 400)
	tester.HoldModifiers(0)
	settle(tester)

	// 2. Clicking tab × close button must close the tab without starting a drag!
	thirdTab, ok := tester.AccessByRole(ui.RoleTab, "Third")
	if !ok {
		t.Fatal("Third tab should be visible")
	}
	tester.Move(thirdTab.Bounds.X+thirdTab.Bounds.W/2, thirdTab.Bounds.Y+thirdTab.Bounds.H/2)
	settle(tester)
	closeThird, ok := tester.Find(locales.DeskCloseTabNamed("Third"))
	if !ok {
		t.Fatalf("expected close button for Third tab; texts=%v", tester.Texts())
	}
	tester.Press(closeThird.X+closeThird.W/2, closeThird.Y+closeThird.H/2)
	tester.Move(closeThird.X+closeThird.W/2+2, closeThird.Y+closeThird.H/2)
	tester.Frame()
	if state.desk.drag.pending || state.DeskDragActive() {
		t.Fatal("pressing tab × close button must NEVER start tab drag")
	}
	tester.Release(closeThird.X+closeThird.W/2+2, closeThird.Y+closeThird.H/2)
	settle(tester)
	if len(state.DeskPaneTree().Leaves()[0].Tabs) != 2 {
		t.Fatalf("expected 2 tabs remaining after closing Third, got %d", len(state.DeskPaneTree().Leaves()[0].Tabs))
	}

	// 3. Dragging "Second" tab out to right 25% edge splits cleanly and NEVER fires stale SelectDeskTab!
	secondTab, ok := tester.AccessByRole(ui.RoleTab, "Second")
	if !ok {
		t.Fatal("Second tab should be visible")
	}
	tester.Press(secondTab.Bounds.X+secondTab.Bounds.W/2, secondTab.Bounds.Y+secondTab.Bounds.H/2)
	tester.Move(1180, 425) // right 25% edge
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneSplitRight {
		t.Fatalf("expected ZoneSplitRight, got %v", state.desk.drag.target.Zone)
	}
	tester.Release(1180, 425)
	settle(tester)
	tree := state.DeskPaneTree()
	if !tree.IsSplit() || len(tree.Leaves()) != 2 {
		t.Fatalf("dragging Second tab to right edge should split into 2 leaves, got %#v", tree)
	}
	if state.ActiveColumn != "2" {
		t.Fatalf("released dragged tab should stay focused on column 2, got %q", state.ActiveColumn)
	}
}

func TestRound5ExternalSheetDragToDeskSplitAndTitlePillStack(t *testing.T) {
	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "NoteOne")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	settle(tester)

	// 1. Begin external drag, hover over NoteOne's title pill -> ZoneStackTab + Drop highlight!
	tester.Move(200, 200)
	settle(tester)
	p1 := state.DeskPaneTree().Leaves()[0].ID
	titleRect, ok := state.desk.compose.titleRects[p1]
	if !ok || titleRect.W <= 0 {
		t.Fatalf("NoteOne title pill rect missing: %+v", state.desk.compose.titleRects)
	}
	state.BeginExternalSheetDrag("9", "FromTree")
	if !state.DeskDragActive() {
		t.Fatal("BeginExternalSheetDrag must activate DeskDragActive()")
	}
	state.UpdateExternalSheetDrag(titleRect.X+titleRect.W/2, titleRect.Y+titleRect.H/2)
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneStackTab || state.desk.drag.target.DstPane != p1 {
		t.Fatalf("hovering title pill during external drag should target ZoneStackTab on %s, got %+v", p1, state.desk.drag.target)
	}
	if _, ok := tester.Find("Drop highlight"); !ok {
		t.Fatal("external drag over title pill should render Drop highlight")
	}
	if !tester.HasText("FromTree") {
		t.Fatalf("external drag should render floating drag ghost pill with sheet title; texts=%v", tester.Texts())
	}
	if !state.CommitExternalSheetDrag() {
		t.Fatal("CommitExternalSheetDrag should succeed")
	}
	settle(tester)
	if state.DeskDragActive() {
		t.Fatal("CommitExternalSheetDrag must clear drag state")
	}
	if leaves := state.DeskPaneTree().Leaves(); len(leaves) != 1 || len(leaves[0].Tabs) != 2 {
		t.Fatalf("committing external drag over title pill should stack 2 tabs, got %+v", leaves)
	}

	// 2. External drag onto bottom 25% edge -> ZoneSplitBottom!
	state.BeginExternalSheetDrag("10", "BottomSheet")
	state.UpdateExternalSheetDrag(630, 760) // y=760/850 = 89% (inside bottom 25% edge)
	tester.Frame()
	if state.desk.drag.target.Zone != workspace.ZoneSplitBottom {
		t.Fatalf("expected ZoneSplitBottom on bottom 25%% edge, got %+v", state.desk.drag.target)
	}
	if !state.CommitExternalSheetDrag() {
		t.Fatal("CommitExternalSheetDrag bottom split failed")
	}
	settle(tester)
	tree := state.DeskPaneTree()
	if !tree.IsSplit() || tree.Split.Axis != workspace.AxisVertical {
		t.Fatalf("expected vertical split after external drag to bottom edge, got %#v", tree)
	}

	// 3. CancelExternalSheetDrag clears cleanly without mutating layout.
	state.BeginExternalSheetDrag("11", "Canceled")
	state.UpdateExternalSheetDrag(630, 100)
	tester.Frame()
	state.CancelExternalSheetDrag()
	tester.Frame()
	if state.DeskDragActive() || len(state.DeskPaneTree().Leaves()) != 2 {
		t.Fatal("CancelExternalSheetDrag must cancel cleanly without mutating layout")
	}
}

func TestRound5CustomPaneHostIn2DSplitAndTabs(t *testing.T) {
	state, tester := composeDesk(t)
	termPage := Page{ID: "term-1", Column: "term-1", Title: "zsh", Kind: "terminal", Icon: components.IconTerminal}
	browserPage := Page{ID: "web-1", Column: "web-1", Title: "Docs", Kind: "browser", Icon: components.IconGlobe}
	notePage := sheetPage("1", "Notes")
	state.Open = []Page{notePage, termPage}
	state.ActivePage, state.ActiveColumn = "term-1", "term-1"
	state.Statistics = "42 words"

	var customRendered []string
	var customFrame PaneFrame
	var markdownCalledForCustom bool
	state.Sheet = func(c *ui.Context, page Page, _ SheetFrame) {
		if page.Kind != "" {
			markdownCalledForCustom = true
		}
		ui.Text(c, "Note body")
	}
	state.CustomPaneView = func(c *ui.Context, page Page, frame PaneFrame) bool {
		customRendered = append(customRendered, page.Kind+":"+page.Title)
		customFrame = frame
		ui.Text(c, "Custom:"+page.Kind)
		return true
	}
	state.Backlinks = func(sheetID string) BacklinksData {
		return BacklinksData{
			TargetPath:  "/vault/x.md",
			TargetTitle: "x",
			Incoming:    []BacklinkItem{{SourcePath: "/vault/y.md", SourceTitle: "Y", Context: "[[x]]"}},
		}
	}
	state.DiskStatus = func(sheetID string) DiskBanner {
		if sheetID == "term-1" || sheetID == "web-1" {
			return DiskBanner{Conflict: true}
		}
		return DiskBanner{}
	}
	settle(tester)

	if markdownCalledForCustom {
		t.Fatal("Markdown Sheet callback must not be invoked for custom panes")
	}
	if !tester.HasText("Custom:terminal") {
		t.Fatalf("expected CustomPaneView terminal output; texts=%v", tester.Texts())
	}
	if customFrame.Width <= 0 || customFrame.Height <= 0 || customFrame.Top <= 0 {
		t.Fatalf("unexpected custom PaneFrame geometry: %+v", customFrame)
	}
	// Custom panes must skip Markdown disk-conflict banners and prose statistics.
	if _, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk()); ok {
		t.Fatal("custom pane must skip Markdown disk-conflict banners")
	}
	if tester.HasText("42 words") {
		t.Fatal("active custom pane must skip Markdown prose statistics")
	}

	// Stack browser custom pane as a tab onto the terminal pane -> tab strip + CustomPaneView!
	termPaneID := state.DeskPaneTree().Leaves()[1].ID
	if !state.StackPaneSheet(termPaneID, browserPage) {
		t.Fatal("StackPaneSheet browserPage failed")
	}
	settle(tester)
	if !tester.HasText("Custom:browser") {
		t.Fatalf("expected stacked browser custom pane to render; texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("Pane tabs"); !ok {
		t.Fatal("stacked custom panes must show multi-tab strip")
	}
	// Title pill drag handle and close button remain available on custom panes!
	if _, ok := state.desk.compose.titleRects[termPaneID]; !ok {
		t.Fatal("custom pane must still expose draggable title pill")
	}
	if _, ok := tester.Find(locales.CloseNamed("Docs")); !ok {
		t.Fatal("custom pane must still expose close button")
	}
}

func TestRound5ToolkitSettingsCategoryIcon(t *testing.T) {
	if got := settingsCategoryIcon("toolkit"); got != components.IconShapes {
		t.Fatalf("settingsCategoryIcon(toolkit) = %q, want %q", got, components.IconShapes)
	}
	if got := settingsCategoryIcon("Toolkit"); got != components.IconShapes {
		t.Fatalf("settingsCategoryIcon(Toolkit) = %q, want %q", got, components.IconShapes)
	}
}

type round5ShellAutocorrect map[string]string

func (a round5ShellAutocorrect) Check(text string, _ bool) []spelling.Issue {
	var out []spelling.Issue
	for w := range a {
		for at := 0; ; {
			i := strings.Index(text[at:], w)
			if i < 0 {
				break
			}
			out = append(out, spelling.Issue{From: at + i, To: at + i + len(w)})
			at += i + len(w)
		}
	}
	return out
}

func (a round5ShellAutocorrect) Correction(text string, from, to int) string {
	if from < 0 || to > len(text) || from >= to {
		return ""
	}
	return a[text[from:to]]
}

func TestRound5OptionDragSuppressesCorrectionRevertWhileWikilinkAltClickPlacesCaret(t *testing.T) {
	spelling.Use(round5ShellAutocorrect{"tdie": "tide"})
	t.Cleanup(func() { spelling.Use(nil) })

	prog, err := manifest.Compile(policy.Values{spelling.ID + ".correct": true}, true)
	if err != nil {
		t.Fatalf("compile program: %v", err)
	}
	intern := doc.NewInterner()
	empty := intern.Empty()
	wlMark := empty.With(profile.WikilinkMark("TargetNote", "WikiTarget"))
	bare, err := doc.NewSnapshot(profile.Schema(), intern, doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 7)
	if err != nil {
		t.Fatalf("new snapshot: %v", err)
	}
	p1 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("", empty)))
	p2 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("See ", empty),
		doc.TextItem("WikiTarget", wlMark),
	))
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: []*doc.Node{p1, p2}}); err != nil {
		t.Fatalf("insert nodes: %v", err)
	}
	snap, err := tx.Commit()
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	ed := page.NewEditor(engine.New(snap, prog, engine.Options{}), 1)
	el := page.NewElement(ed)
	settings := theme.DefaultSettings()
	el.Theme = settings.Semantic()
	el.Prose = settings.Prose()
	el.Top = 64
	var followed []page.LinkClick
	el.OnFollowLink = func(c page.LinkClick) { followed = append(followed, c) }

	state, tester := composeDesk(t)
	state.Open = []Page{sheetPage("1", "Alpha"), sheetPage("2", "Beta")}
	state.ActivePage, state.ActiveColumn = "1", "1"
	state.Sheet = func(c *ui.Context, p Page, frame SheetFrame) {
		if p.Column == "1" {
			el.Top = frame.Top
			el.LayoutWidth = frame.LayoutWidth
			el.Inset = frame.Inset
			el.View(c)
			return
		}
		ui.Text(c, "Body of "+p.Column)
	}
	settle(tester)

	// Type an autocorrected word into paragraph 1 ("Low tdie " -> "Low tide ").
	rootSlot := ed.Engine.Snapshot().Root().Slot(0)
	p1ID := rootSlot.Child(0).ID()
	p2ID := rootSlot.Child(1).ID()
	slot1 := doc.SlotRef{Node: p1ID, Slot: 0}
	slot2 := doc.SlotRef{Node: p2ID, Slot: 0}
	now := tester.Now()
	ed.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot1, 0)), Clicks: 1}, now)
	for _, r := range "Low tdie " {
		ed.Do(vocab.Type{Text: string(r)}, now)
	}
	settle(tester)

	n1, _ := ed.Engine.Snapshot().Node(p1ID)
	if got := n1.Slot(0).Content().Flat(); got != "Low tide " {
		t.Fatalf("expected autocorrected text %q, got %q", "Low tide ", got)
	}
	selBefore := ed.Selection()

	// Locate the window-space point of the autocorrected word "tide" inside pane 1.
	alphaRect := state.desk.compose.leafRects[state.DeskPaneTree().Leaves()[0].ID].Rect
	corrX := alphaRect.X + 75
	corrY := alphaRect.Y + el.Top + 12

	// 1. Option-drag starting directly over the autocorrected word in pane 1:
	// MUST activate DeskDragActive() without reverting "tide" -> "tdie" or moving selection!
	tester.HoldModifiers(ui.Alt)
	tester.Press(corrX, corrY)
	tester.Move(corrX+40, corrY+20)
	tester.Frame()
	if !state.DeskDragActive() {
		t.Fatal("Option-drag over pane prose must activate DeskDragActive()")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Release(corrX+40, corrY+20)
	tester.HoldModifiers(0)
	settle(tester)

	n1, _ = ed.Engine.Snapshot().Node(p1ID)
	if got := n1.Slot(0).Content().Flat(); got != "Low tide " {
		t.Fatalf("Option-drag reverted autocorrection to %q, want %q", got, "Low tide ")
	}
	if ed.Selection() != selBefore {
		t.Fatalf("Option-drag altered editor selection: got %+v, want %+v", ed.Selection(), selBefore)
	}

	// 2. Cmd+Alt-click (⌘⌥ reveal) MUST NOT arm Desk drag pending/active!
	tester.HoldModifiers(ui.Cmd | ui.Alt)
	tester.Press(corrX, corrY)
	tester.Frame()
	if state.desk.drag.pending || state.DeskDragActive() {
		t.Fatal("Cmd+Alt press must NOT start Desk drag")
	}
	tester.Release(corrX, corrY)
	tester.HoldModifiers(0)
	settle(tester)

	// 3. Alt-click (press + release, no drag) on the wikilink in paragraph 2:
	// MUST place the caret inside the wikilink without following it or activating Desk drag!
	ed.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot2, 6)), Clicks: 1}, tester.Now())
	settle(tester)
	wlInfo, ok := el.ActiveLinkAtCaret()
	if !ok || !wlInfo.IsWikilink || wlInfo.Anchor.W <= 0 {
		t.Fatalf("failed to locate wikilink window-space Anchor: ok=%v info=%+v", ok, wlInfo)
	}
	// Move caret back to paragraph 1, then Option-click the wikilink!
	ed.Do(vocab.Place{Stop: doc.CaretAt(doc.At(slot1, 0)), Clicks: 1}, tester.Now())
	settle(tester)

	wlX := wlInfo.Anchor.X + wlInfo.Anchor.W/2
	wlY := wlInfo.Anchor.Y + wlInfo.Anchor.H/2
	tester.HoldModifiers(ui.Alt)
	tester.Press(wlX, wlY)
	tester.Frame()
	tester.Release(wlX, wlY)
	tester.HoldModifiers(0)
	settle(tester)

	if state.DeskDragActive() {
		t.Fatal("Option-click on wikilink must not leave DeskDragActive()")
	}
	if len(followed) != 0 {
		t.Fatalf("Option-click on wikilink must place caret without following, got %+v", followed)
	}
	if sel := ed.Selection(); sel.Kind != doc.SelectText || !sel.IsCollapsed() || sel.Head.Pos.Node != p2ID || sel.Head.Pos.Offset < 4 {
		t.Fatalf("Option-click on wikilink should place caret inside WikiTarget (p2 offset >= 4), got %+v", sel)
	}
}
