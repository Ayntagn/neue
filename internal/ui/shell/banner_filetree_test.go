package shell

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestDiskBannerGeometryAndHelpers(t *testing.T) {
	// Anchor top clears header/traffic lights (52*k) and in-pane tab strip (+28*k).
	if got := bannerAnchorTop(40, 0, 1); got != 52 {
		t.Fatalf("single-tab bannerAnchorTop(40, 0, 1) = %v, want 52", got)
	}
	if got := bannerAnchorTop(44, 0, 1); got != 52 {
		t.Fatalf("single-tab bannerAnchorTop(44, 0, 1) = %v, want 52", got)
	}
	if got := bannerAnchorTop(50, 0, 1); got != 58 {
		t.Fatalf("tall-titlebar bannerAnchorTop(50, 0, 1) = %v, want 58", got)
	}
	if got := bannerAnchorTop(40, tabStripHeight, 1); got != 80 {
		t.Fatalf("multi-tab bannerAnchorTop(40, 28, 1) = %v, want 80", got)
	}
	if got := bannerAnchorTop(40, 0, 1.25); got != 65 {
		t.Fatalf("scaled bannerAnchorTop(40, 0, 1.25) = %v, want 65", got)
	}

	// Card width is min(readingMeasure + 32*k, colWidth - 48*k).
	if got := bannerCardWidth(626, 1200, 1); got != 658 {
		t.Fatalf("wide bannerCardWidth(626, 1200, 1) = %v, want 658", got)
	}
	if got := bannerCardWidth(626, 360, 1); got != 312 {
		t.Fatalf("narrow bannerCardWidth(626, 360, 1) = %v, want 312 (24px margins)", got)
	}

	// Priority order: Save Failed > Conflict > Draft Recovery, capped at 2 visible.
	vis, hidden := activeDiskBanners(DiskBanner{
		SaveFailed:     true,
		Conflict:       true,
		DraftRecovered: true,
	})
	if len(vis) != 2 || vis[0] != diskBannerSaveFailed || vis[1] != diskBannerConflict || hidden != 1 {
		t.Fatalf("activeDiskBanners(all 3) = (%v, %d), want ([SaveFailed Conflict], 1)", vis, hidden)
	}

	// Reading top clearance: >= 104*k for 1 banner, >= 146*k for 2 banners.
	if got := bannerReadingTop(96, 52, 0, 1); got != 96 {
		t.Fatalf("0-banner readingTop = %v, want 96", got)
	}
	if got := bannerReadingTop(96, 52, 1, 1); got != 104 {
		t.Fatalf("1-banner readingTop = %v, want 104", got)
	}
	if got := bannerReadingTop(96, 52, 2, 1); got != 146 {
		t.Fatalf("2-banner readingTop = %v, want 146", got)
	}
	if got := bannerReadingTop(96+28, 80, 1, 1); got != 132 {
		t.Fatalf("multi-tab 1-banner readingTop = %v, want 132", got)
	}
	if got := bannerReadingTop(96+28, 80, 2, 1); got != 174 {
		t.Fatalf("multi-tab 2-banner readingTop = %v, want 174", got)
	}
}

func TestDiskBannerFloatingPlacementPriorityStackingAndFrameClearance(t *testing.T) {
	s := New()
	s.Appearance.Motion = false
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Note"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	var lastFrame SheetFrame
	s.Sheet = func(c *ui.Context, page Page, frame SheetFrame) {
		lastFrame = frame
		ui.Box(c).Key("sheet-body").Grow(1).WidthPercent(100)
	}

	var current DiskBanner
	s.DiskStatus = func(sheetID string) DiskBanner {
		if sheetID == "1" {
			return current
		}
		return DiskBanner{}
	}

	tester := ui.NewTester(s.View, 1200, 800)

	// 1. Single banner (Draft Recovery): pinned at y=52 (never y=0), h=36, frame.Top >= 104.
	var keptDraft, discardedDraft int
	current = DiskBanner{
		DraftRecovered: true,
		DraftSavedAt:   time.Date(2026, 12, 8, 17, 39, 0, 0, time.Local),
		OnKeepDraft:    func() { keptDraft++ },
		OnDiscardDraft: func() { discardedDraft++ },
	}
	settle(tester)

	if lastFrame.Top < 104 {
		t.Fatalf("1-banner frame.Top = %v, want >= 104", lastFrame.Top)
	}
	draftNode, ok := tester.AccessByRole(ui.RoleAlert, "")
	if !ok {
		t.Fatalf("expected RoleAlert for draft recovery banner; texts=%#v", tester.Texts())
	}
	if abs(draftNode.Bounds.Y-52) > 0.5 {
		t.Fatalf("draft banner Y = %v, want 52 (must never sit at y=0)", draftNode.Bounds.Y)
	}
	if abs(draftNode.Bounds.H-bannerCardHeight) > 0.5 {
		t.Fatalf("draft banner H = %v, want %v", draftNode.Bounds.H, bannerCardHeight)
	}
	if draftNode.Bounds.X < bannerEdgeMargin-0.5 || draftNode.Bounds.X+draftNode.Bounds.W > 1200-bannerEdgeMargin+0.5 {
		t.Fatalf("draft banner bounds %+v violate 24px horizontal margins in 1200px viewport", draftNode.Bounds)
	}
	if err := tester.Click(locales.DiskDraftKeep()); err != nil {
		t.Fatalf("clicking Keep draft failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click(locales.DiskDraftDiscard()); err != nil {
		t.Fatalf("clicking Discard draft failed: %v", err)
	}
	tester.Frame()
	if keptDraft != 1 || discardedDraft != 1 {
		t.Fatalf("draft actions = (keep=%d, discard=%d), want (1, 1)", keptDraft, discardedDraft)
	}

	// 2. Two banners (Conflict + Draft Recovery): Conflict above Draft Recovery with 6px gap, frame.Top >= 146.
	var reloaded, keptMine int
	current = DiskBanner{
		Conflict:       true,
		DraftRecovered: true,
		OnReload:       func() { reloaded++ },
		OnKeepMine:     func() { keptMine++ },
	}
	settle(tester)

	if lastFrame.Top < 146 {
		t.Fatalf("2-banner frame.Top = %v, want >= 146", lastFrame.Top)
	}
	conflictNode, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk())
	if !ok {
		t.Fatalf("missing Conflict alert; texts=%#v", tester.Texts())
	}
	draftRecoveredNode, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskDraftRecovered())
	if !ok {
		t.Fatalf("missing Draft Recovery alert; texts=%#v", tester.Texts())
	}
	if abs(conflictNode.Bounds.Y-52) > 0.5 {
		t.Fatalf("first banner (Conflict) Y = %v, want 52", conflictNode.Bounds.Y)
	}
	wantSecondY := float32(52 + bannerCardHeight + bannerStackGap)
	if abs(draftRecoveredNode.Bounds.Y-wantSecondY) > 0.5 {
		t.Fatalf("second banner (Draft) Y = %v, want %v (6px gap)", draftRecoveredNode.Bounds.Y, wantSecondY)
	}
	if err := tester.Click(locales.DiskReload()); err != nil {
		t.Fatalf("clicking Reload failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click(locales.DiskKeepMine()); err != nil {
		t.Fatalf("clicking Keep mine failed: %v", err)
	}
	tester.Frame()
	if reloaded != 1 || keptMine != 1 {
		t.Fatalf("conflict actions = (reload=%d, keepMine=%d), want (1, 1)", reloaded, keptMine)
	}

	// 3. All 3 banners active: Save Failed > Conflict visible, Draft Recovery hidden, "+1 more" chip shown.
	current = DiskBanner{
		SaveFailed:     true,
		Conflict:       true,
		DraftRecovered: true,
	}
	settle(tester)

	if lastFrame.Top < 146 {
		t.Fatalf("3-banner (capped to 2) frame.Top = %v, want >= 146", lastFrame.Top)
	}
	saveFailedNode, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskSaveFailedStrip())
	if !ok {
		t.Fatalf("missing Save Failed alert (highest priority); texts=%#v", tester.Texts())
	}
	conflictNode, ok = tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk())
	if !ok {
		t.Fatalf("missing Conflict alert (second priority); texts=%#v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskDraftRecovered()); ok {
		t.Fatal("third banner (Draft Recovery) must be capped when Save Failed and Conflict are active")
	}
	if abs(saveFailedNode.Bounds.Y-52) > 0.5 {
		t.Fatalf("Save Failed banner Y = %v, want 52", saveFailedNode.Bounds.Y)
	}
	if abs(conflictNode.Bounds.Y-wantSecondY) > 0.5 {
		t.Fatalf("Conflict banner Y = %v, want %v", conflictNode.Bounds.Y, wantSecondY)
	}
	moreLabel := locales.BannerMoreCount("1")
	if !tester.HasText(moreLabel) {
		t.Fatalf("expected overflow chip %q on second banner; texts=%#v", moreLabel, tester.Texts())
	}
}

func TestDiskBannerMultiTabComposedClearance(t *testing.T) {
	s := New()
	s.Appearance.Motion = false
	s.Open = []Page{sheetPage("1", "First")}
	s.ActivePage, s.ActiveColumn = "1", "1"
	s.ShowDesk()

	var lastFrame SheetFrame
	s.Sheet = func(c *ui.Context, page Page, frame SheetFrame) {
		lastFrame = frame
		ui.Box(c).Key("body-" + page.Column).Grow(1).WidthPercent(100)
	}
	var current DiskBanner
	s.DiskStatus = func(string) DiskBanner { return current }

	tester := ui.NewTester(s.View, 1200, 800)
	settle(tester)

	paneID := s.DeskPaneTree().Leaves()[0].ID
	if !s.StackPaneSheet(paneID, sheetPage("2", "Second")) {
		t.Fatal("StackPaneSheet failed")
	}
	current = DiskBanner{Conflict: true}
	settle(tester)

	tabBar, ok := tester.Find(locales.DeskPaneTabs())
	if !ok {
		t.Fatal("expected multi-tab strip")
	}
	alert, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk())
	if !ok {
		t.Fatalf("expected Conflict banner in multi-tab pane; texts=%#v", tester.Texts())
	}
	if alert.Bounds.Y < tabBar.Y+tabBar.H+bannerAnchorGap-0.5 {
		t.Fatalf("multi-tab banner Y=%v collides with tab strip %+v", alert.Bounds.Y, tabBar)
	}
	if abs(alert.Bounds.Y-80) > 0.5 {
		t.Fatalf("multi-tab banner Y = %v, want 80", alert.Bounds.Y)
	}
	if lastFrame.Top < 132 {
		t.Fatalf("multi-tab 1-banner frame.Top = %v, want >= 132", lastFrame.Top)
	}

	current = DiskBanner{SaveFailed: true, Conflict: true}
	settle(tester)
	if lastFrame.Top < 174 {
		t.Fatalf("multi-tab 2-banner frame.Top = %v, want >= 174", lastFrame.Top)
	}
}

func TestDiskBannerShortMultiTabPaneLargeUISizeAndOverflowCycle(t *testing.T) {
	// Helper check for 160 DIP multi-tab pane at 24pt UI size (k=1.5).
	k := float32(24) / 16
	tabExtra := tabStripHeight * k // 42
	paneH := float32(160)
	top := bannerAnchorTopForPane(40, tabExtra, paneH, k)
	cardH := bannerCardHeight * k // 54
	if top < 40+tabExtra {
		t.Fatalf("bannerAnchorTopForPane = %v overlaps tab strip bottom %v", top, 40+tabExtra)
	}
	if top+cardH > paneH {
		t.Fatalf("banner card [%v, %v] clips outside %v DIP pane", top, top+cardH, paneH)
	}
	if maxVis := bannerMaxVisibleForHeight(paneH, top, k); maxVis != 1 {
		t.Fatalf("bannerMaxVisibleForHeight(160, %v, 1.5) = %d, want 1", top, maxVis)
	}

	// Render an actual 160 DIP multi-tab pane at 24pt UI size with 3 active banners.
	s := New()
	s.Appearance.Motion = false
	s.Settings.UIFontSize = 24
	s.Open = []Page{sheetPage("1", "First")}
	s.ActivePage, s.ActiveColumn = "1", "1"
	s.ShowDesk()

	s.Sheet = func(c *ui.Context, page Page, frame SheetFrame) {
		ui.Box(c).Key("body-" + page.Column).Grow(1).WidthPercent(100)
	}
	var reloaded, keptDraft int
	current := DiskBanner{
		SaveFailed:     true,
		Conflict:       true,
		DraftRecovered: true,
		OnReload:       func() { reloaded++ },
		OnKeepDraft:    func() { keptDraft++ },
	}
	s.DiskStatus = func(string) DiskBanner { return current }

	tester := ui.NewTester(s.View, 1200, 160)
	settle(tester)

	paneID := s.DeskPaneTree().Leaves()[0].ID
	if !s.StackPaneSheet(paneID, sheetPage("2", "Second")) {
		t.Fatal("StackPaneSheet failed")
	}
	settle(tester)

	tabBar, ok := tester.Find(locales.DeskPaneTabs())
	if !ok {
		t.Fatal("expected multi-tab strip in short pane")
	}

	// Only 1 card (Save Failed) is visible initially, with a clickable "+2 more" chip.
	alert, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskSaveFailedStrip())
	if !ok {
		t.Fatalf("expected Save Failed banner; texts=%#v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk()); ok {
		t.Fatal("expected max 1 visible banner card in 160 DIP pane at 24pt UI size")
	}
	if alert.Bounds.X < 0 || alert.Bounds.Y < 0 || alert.Bounds.W <= 0 || alert.Bounds.H <= 0 {
		t.Fatalf("banner has invalid/negative bounds: %+v", alert.Bounds)
	}
	if alert.Bounds.Y < tabBar.Y+tabBar.H-0.5 {
		t.Fatalf("banner Y=%v overlaps tab strip %+v", alert.Bounds.Y, tabBar)
	}
	if alert.Bounds.Y+alert.Bounds.H > paneH+0.5 {
		t.Fatalf("banner bottom %v clips outside %v DIP pane (bounds=%+v)", alert.Bounds.Y+alert.Bounds.H, paneH, alert.Bounds)
	}

	moreLabel := locales.BannerMoreCount("2")
	moreBtn, ok := tester.AccessByRole(ui.RoleButton, moreLabel)
	if !ok {
		t.Fatalf("expected clickable %q button; texts=%#v", moreLabel, tester.Texts())
	}
	if moreBtn.Bounds.Y+moreBtn.Bounds.H > paneH+0.5 {
		t.Fatalf("+2 more button clips outside pane: %+v", moreBtn.Bounds)
	}

	// Click "+2 more" to cycle to Conflict banner and trigger its Reload action.
	if err := tester.Click(moreLabel); err != nil {
		t.Fatalf("clicking %q failed: %v", moreLabel, err)
	}
	settle(tester)

	conflictAlert, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskChangedOnDisk())
	if !ok {
		t.Fatalf("expected Conflict banner after cycling; texts=%#v", tester.Texts())
	}
	if conflictAlert.Bounds.Y < tabBar.Y+tabBar.H-0.5 || conflictAlert.Bounds.Y+conflictAlert.Bounds.H > paneH+0.5 {
		t.Fatalf("cycled Conflict banner out of pane bounds: %+v (tabBar=%+v)", conflictAlert.Bounds, tabBar)
	}
	reloadBtn, ok := tester.AccessByRole(ui.RoleButton, locales.DiskReload())
	if !ok {
		t.Fatalf("expected Reload button on cycled Conflict banner; texts=%#v", tester.Texts())
	}
	if reloadBtn.Bounds.Y+reloadBtn.Bounds.H > paneH+0.5 {
		t.Fatalf("Reload button clips outside pane: %+v", reloadBtn.Bounds)
	}
	if err := tester.Click(locales.DiskReload()); err != nil {
		t.Fatalf("clicking Reload failed: %v", err)
	}
	settle(tester)
	if reloaded != 1 {
		t.Fatalf("reloaded = %d, want 1", reloaded)
	}

	// Click "+2 more" again to cycle to Draft Recovery banner and trigger Keep draft.
	if err := tester.Click(moreLabel); err != nil {
		t.Fatalf("second click on %q failed: %v", moreLabel, err)
	}
	settle(tester)

	if _, ok := tester.AccessByRole(ui.RoleAlert, locales.DiskDraftRecovered()); !ok {
		t.Fatalf("expected Draft Recovery banner after second cycle; texts=%#v", tester.Texts())
	}
	if err := tester.Click(locales.DiskDraftKeep()); err != nil {
		t.Fatalf("clicking Keep draft failed: %v", err)
	}
	settle(tester)
	if keptDraft != 1 {
		t.Fatalf("keptDraft = %d, want 1", keptDraft)
	}
}

func TestDeskTitlePillFileTreeToggleAffordance(t *testing.T) {
	s, _ := libraryState()
	s.Appearance.Motion = false
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Alpha"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	tester := ui.NewTester(s.View, 1200, 800)
	settle(tester)

	// Without OnToggleFileTree wired, no File Tree button is added (existing behavior preserved).
	if _, ok := tester.AccessByRole(ui.RoleButton, locales.FileTreeTitle()); ok {
		t.Fatal("File Tree toggle button should not render when OnToggleFileTree is nil")
	}

	// Wire OnToggleFileTree and verify button size, click handler, and FileTreeOpen active state.
	toggles := 0
	s.OnToggleFileTree = func() {
		toggles++
		s.FileTreeOpen = !s.FileTreeOpen
	}
	// Move pointer over column so sheet head is at full visibility.
	tester.Move(300, 200)
	settle(tester)

	btn, ok := tester.AccessByRole(ui.RoleButton, locales.FileTreeTitle())
	if !ok {
		t.Fatalf("expected clickable File Tree toggle button in title pill; texts=%#v", tester.Texts())
	}
	if abs(btn.Bounds.W-22) > 0.5 || abs(btn.Bounds.H-22) > 0.5 {
		t.Fatalf("File Tree button bounds = (%v x %v), want 22 x 22", btn.Bounds.W, btn.Bounds.H)
	}
	if btn.Checked {
		t.Fatal("File Tree button should not be checked while FileTreeOpen is false")
	}

	if err := tester.Click(locales.FileTreeTitle()); err != nil {
		t.Fatalf("clicking File Tree button failed: %v", err)
	}
	settle(tester)
	if toggles != 1 || !s.FileTreeOpen {
		t.Fatalf("after click: toggles=%d FileTreeOpen=%v, want (1, true)", toggles, s.FileTreeOpen)
	}

	btn, ok = tester.AccessByRole(ui.RoleButton, locales.FileTreeTitle())
	if !ok || !btn.Checked {
		t.Fatalf("File Tree button should reflect active FileTreeOpen=true state; ok=%v checked=%v", ok, btn.Checked)
	}

	// Click again to toggle closed; works identically for ungrouped sheets too.
	s.Library = nil
	if err := tester.Click(locales.FileTreeTitle()); err != nil {
		t.Fatalf("second click on File Tree button (ungrouped) failed: %v", err)
	}
	settle(tester)
	if toggles != 2 || s.FileTreeOpen {
		t.Fatalf("after second click: toggles=%d FileTreeOpen=%v, want (2, false)", toggles, s.FileTreeOpen)
	}
	btn, ok = tester.AccessByRole(ui.RoleButton, locales.FileTreeTitle())
	if !ok || btn.Checked {
		t.Fatalf("File Tree button should clear active state when FileTreeOpen=false; ok=%v checked=%v", ok, btn.Checked)
	}
}
