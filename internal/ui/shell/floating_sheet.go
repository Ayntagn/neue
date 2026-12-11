package shell

import (
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// MoveSheetFind moves the find bar, but does not start a new search: the moved
// editor's view already owns its matches and selected result. Native input
// handles belong to their old window and are deliberately not moved.
func (s *State) MoveSheetFind(to *State) {
	if !s.FindOpen() {
		return
	}
	to.finder = findBar{open: true}
	to.FindQuery, to.FindCount, to.FindRequested = s.FindQuery, s.FindCount, true
	s.finder = findBar{}
	s.FindQuery, s.FindCount, s.FindRequested = "", FindCount{}, false
}

// FloatingSheetView uses the Desk's note widgets, without its navigation,
// title bar, or focus routing. finder, when present, belongs to this window.
func (s *State) FloatingSheetView(c *ui.Context, id, column string, frame PaneFrame, prose theme.ProseStyle, finder *State, openBacklink func(string, bool), content func(SheetFrame)) {
	k := frame.UIFontSize / theme.DefaultUIFontSize
	side := sheetPad * k
	width := max(0, frame.Width-2*side)
	f := SheetFrame{Prose: prose, UIFontSize: frame.UIFontSize, LayoutWidth: width, Inset: prose.Inset(width), Top: side, Bottom: side,
		Focus: frame.Focus, Claim: frame.Claim}
	var banner DiskBanner
	if s.DiskStatus != nil {
		banner = s.DiskStatus(id)
	}
	visible, _ := activeDiskBannersWithLimit(banner, bannerMaxVisibleForHeight(frame.Height, side, k), s.desk.bannerCycle[column])
	f.Top = bannerReadingTop(f.Top, side, len(visible), k)
	animate := components.MotionEnabled(c, s.Appearance.Motion)
	ui.Column(c).Key("floating-sheet-"+column).Fill().Clip().Background(frame.Theme.Surface.Page).Children(func() {
		ui.Column(c).WidthPercent(100).Grow(1).MinHeight(0).PaddingX(side).Children(func() {
			content(f)
			s.backlinksFooterForHost(c, frame.Theme, column, id, f.Inset, width, frame.Height, false, k, animate, openBacklink)
		})
		s.diskBannerStack(c, frame.Theme, column, banner, side, prose.Measure(width), frame.Width, frame.Height, k, animate)
		if finder.FindOpen() {
			finder.Settings = s.Settings
			finder.Library = s.Library
			finder.findBarView(c, frame.Theme, animate)
		}
	})
}
