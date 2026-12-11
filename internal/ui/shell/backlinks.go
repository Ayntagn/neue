package shell

import (
	"fmt"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

const (
	// Top-of-sheet floating banner geometry (Opus 5.5 §3).
	bannerHeaderBottom  float32 = 44
	bannerAnchorGap     float32 = 8
	bannerCardHeight    float32 = 36
	bannerCardRadius    float32 = 8
	bannerStackGap      float32 = 6
	bannerReadingGap    float32 = 16
	bannerMaxVisible            = 2
	bannerEdgeMargin    float32 = 24
	bannerMeasurePad    float32 = 32
	bannerAccentWidth   float32 = 3
	bannerFadeMaskH     float32 = 12
	bannerEnterDuration         = 160 * time.Millisecond
	bannerShiftDuration         = 180 * time.Millisecond

	// backlinksGap is the quiet gap above the end-of-sheet backlinks divider.
	backlinksGap float32 = 32
	// backlinksCompactGap is used inside short vertical split panes.
	backlinksCompactGap float32 = 16
	// backlinksBottomClearance keeps rows above the floating writing toolbar.
	backlinksBottomClearance float32 = 68
	// backlinksHairlineW is the centered 24pt hairline separating prose from backlinks.
	backlinksHairlineW float32 = 24
	// backlinksCacheTTL throttles unrevisioned backlinks lookups on idle frames.
	backlinksCacheTTL = 500 * time.Millisecond
)

type diskBannerKind uint8

const (
	diskBannerSaveFailed diskBannerKind = iota + 1
	diskBannerConflict
	diskBannerDraftRecovery
)

// activeDiskBanners returns up to bannerMaxVisible active banners ordered by
// priority (Save Failed > Conflict > Draft Recovery) and the count of any
// remaining hidden banners.
func activeDiskBanners(banner DiskBanner) (visible []diskBannerKind, hidden int) {
	return activeDiskBannersWithLimit(banner, bannerMaxVisible, 0)
}

// activeDiskBannersWithLimit returns up to maxVisible active banners (rotated
// by offset when overflowing) and the count of remaining hidden banners.
func activeDiskBannersWithLimit(banner DiskBanner, maxVisible, offset int) (visible []diskBannerKind, hidden int) {
	var all []diskBannerKind
	if banner.SaveFailed {
		all = append(all, diskBannerSaveFailed)
	}
	if banner.Conflict {
		all = append(all, diskBannerConflict)
	}
	if banner.DraftRecovered {
		all = append(all, diskBannerDraftRecovery)
	}
	if maxVisible <= 0 {
		maxVisible = bannerMaxVisible
	}
	if len(all) <= maxVisible {
		return all, 0
	}
	start := ((offset % len(all)) + len(all)) % len(all)
	visible = make([]diskBannerKind, 0, maxVisible)
	for i := 0; i < maxVisible; i++ {
		visible = append(visible, all[(start+i)%len(all)])
	}
	return visible, len(all) - maxVisible
}

// bannerAnchorTop computes the page-local Y coordinate for the pinned banner
// stack so it clears both the header/traffic lights and any in-pane tab strip.
func bannerAnchorTop(titleLineH, tabExtra, k float32) float32 {
	headerBottom := max(bannerHeaderBottom*k, titleLineH)
	return headerBottom + tabExtra + bannerAnchorGap*k
}

// bannerAnchorTopForPane computes the page-local Y coordinate for the pinned
// banner stack within a pane of height paneH. When paneH has room, it matches
// bannerAnchorTop; in short panes it tightens excess slack so the banner card
// fits inside paneH without overlapping the header or tab strip.
func bannerAnchorTopForPane(titleLineH, tabExtra, paneH, k float32) float32 {
	nominal := bannerAnchorTop(titleLineH, tabExtra, k)
	if paneH <= 0 {
		return nominal
	}
	cardH := bannerCardHeight * k
	chromeBottom := titleLineH + tabExtra
	minGap := min(bannerAnchorGap*k, float32(6))
	minTop := min(nominal, chromeBottom+minGap)
	bottomMargin := min(bannerAnchorGap*k, float32(8))
	if nominal+cardH+bottomMargin <= paneH {
		return nominal
	}
	maxTopForOne := paneH - cardH - bottomMargin
	return max(minTop, min(nominal, maxTopForOne))
}

// bannerMaxVisibleForHeight returns the maximum number of simultaneously
// visible banner cards (1 or 2) that fit comfortably inside paneH below
// bannerTop with 24*k bottom clearance.
func bannerMaxVisibleForHeight(paneH, bannerTop, k float32) int {
	if paneH <= 0 {
		return bannerMaxVisible
	}
	twoCardsH := 2*bannerCardHeight*k + bannerStackGap*k
	avail := paneH - bannerTop - bannerEdgeMargin*k
	if avail < twoCardsH {
		return 1
	}
	return bannerMaxVisible
}

// bannerCardWidth computes the centered floating banner card width:
// min(readingMeasure + 32*k, colWidth - 48*k), keeping >= 24*k side margins.
func bannerCardWidth(readingMeasure, colWidth, k float32) float32 {
	maxW := max(0, colWidth-2*bannerEdgeMargin*k)
	if maxW <= 0 {
		return max(0, colWidth)
	}
	return min(readingMeasure+bannerMeasurePad*k, maxW)
}

// bannerStackBottom returns the page-local bottom Y coordinate of the visible
// banner stack, or 0 when no banner is visible.
func bannerStackBottom(bannerTop float32, visibleCount int, k float32) float32 {
	if visibleCount <= 0 {
		return 0
	}
	h := float32(visibleCount)*bannerCardHeight*k + float32(visibleCount-1)*bannerStackGap*k
	return bannerTop + h
}

// bannerReadingTop returns the sheet reading top clearance so the first line
// of prose never hides behind the pinned floating banner stack.
func bannerReadingTop(baseTop, bannerTop float32, visibleCount int, k float32) float32 {
	if visibleCount <= 0 {
		return baseTop
	}
	return max(baseTop, bannerStackBottom(bannerTop, visibleCount, k)+bannerReadingGap*k)
}

func bannerAccentColor(semantic theme.Theme, kind diskBannerKind) ui.Color {
	switch kind {
	case diskBannerSaveFailed:
		if semantic.Dark {
			return ui.RGBA(0xE0, 0x7A, 0x6B, 1)
		}
		return ui.RGBA(0xB4, 0x44, 0x2F, 1)
	case diskBannerConflict:
		return semantic.Families[theme.Afterglow].Foreground
	default:
		return semantic.Accent.Foreground
	}
}

type backlinksCacheEntry struct {
	data           BacklinksData
	unlinked       []UnlinkedMentionItem
	unlinkedLoaded bool
	wrote          time.Time
	at             time.Time
}

// diskBannerStack renders up to 2 prioritized floating banner cards (or 1 in
// short panes) pinned below the sheet header (and multi-tab strip, if present),
// with a pointer-passing outer wrapper so document content scrolls cleanly
// beneath them.
func (s *State) diskBannerStack(c *ui.Context, semantic theme.Theme, column string, banner DiskBanner,
	bannerTop, readingMeasure, colWidth, paneH, k float32, animate bool) {
	maxVis := bannerMaxVisibleForHeight(paneH, bannerTop, k)
	offset := 0
	if s.desk.bannerCycle != nil {
		offset = s.desk.bannerCycle[column]
	}
	visible, hidden := activeDiskBannersWithLimit(banner, maxVis, offset)
	if hidden == 0 && s.desk.bannerCycle != nil {
		delete(s.desk.bannerCycle, column)
	}
	if len(visible) == 0 {
		return
	}
	cardW := bannerCardWidth(readingMeasure, colWidth, k)
	if cardW <= 0 {
		return
	}
	stack := ui.Column(c).Key("disk-banner-stack-"+column).Absolute().
		Top(bannerTop).Left(0).Right(0).AlignItems(ui.Center).PassThrough()
	stack.Children(func() {
		cards := ui.Column(c).Key("disk-banner-cards-"+column).Width(cardW).Gap(bannerStackGap * k).PassThrough()
		cards.Children(func() {
			for i, kind := range visible {
				moreCount := 0
				if i == len(visible)-1 && hidden > 0 {
					moreCount = hidden
				}
				s.diskBannerCard(c, semantic, column, kind, banner, moreCount, k, animate)
			}
		})
		// Quiet 12 DIP fade mask below the pinned stack as prose scrolls beneath.
		fadeH := bannerFadeMaskH * k
		if paneH > 0 {
			stackBottom := bannerStackBottom(bannerTop, len(visible), k)
			fadeH = min(fadeH, max(0, paneH-stackBottom))
		}
		if fadeH > 0 {
			ui.Box(c).Key("disk-banner-fade-"+column).WidthPercent(100).Height(fadeH).
				Gradient(semantic.Surface.Page, semantic.Surface.Page.Alpha(0), 180).IgnoreInput(true)
		}
	})
}

func (s *State) diskBannerCard(c *ui.Context, semantic theme.Theme, column string, kind diskBannerKind,
	banner DiskBanner, moreCount int, k float32, animate bool) {
	var (
		cardKey string
		msg     string
		icon    components.IconName
	)
	switch kind {
	case diskBannerSaveFailed:
		cardKey = "disk-save-failed-" + column
		msg = locales.DiskSaveFailedStrip()
		icon = components.IconError
	case diskBannerConflict:
		cardKey = "disk-conflict-" + column
		msg = locales.DiskChangedOnDisk()
		icon = components.IconWarning
	case diskBannerDraftRecovery:
		cardKey = "disk-draft-" + column
		msg = locales.DiskDraftRecovered()
		if !banner.DraftSavedAt.IsZero() {
			ts := i18n.FormatDate(i18n.Locale(), banner.DraftSavedAt.Local(), i18n.DateOptions{Skeleton: "Hm"})
			if ts != "" {
				msg = locales.DiskDraftRecoveredAt(ts)
			}
		}
		icon = components.IconUndo
	default:
		return
	}

	accent := bannerAccentColor(semantic, kind)
	h := bannerCardHeight * k
	radius := bannerCardRadius * k
	shell := ui.Box(c).Key(cardKey+"-shadow").WidthPercent(100).MinHeight(h).Height(h).Shrink(0).Radius(radius)
	if semantic.Dark {
		shell.Shadow(0, 4*k, 12*k, 0, ui.RGBA(0, 0, 0, 0.28))
	} else {
		shell.Shadow(0, 2*k, 8*k, 0, ui.RGBA(36, 35, 32, 0.06))
	}
	if animate {
		shell.Transition(ui.ElementTransition{
			Duration: bannerEnterDuration,
			Enter:    &ui.Motion{Y: -4 * k, Opacity: 0},
			Exit:     &ui.Motion{Y: -4 * k, Opacity: 0},
		})
	}
	shell.Children(func() {
		card := ui.Row(c).Key(cardKey).WidthPercent(100).FillHeight().
			Radius(radius).Clip().
			Background(semantic.Surface.Elevated).
			Border(components.Rim, semantic.Border.Default).
			AlignItems(ui.Center).
			Role(ui.RoleAlert).Label(msg)
		card.Children(func() {
			// 3pt full-height left accent bar, cleanly clipped by the card's 8pt radius.
			ui.Box(c).Key(cardKey + "-accent").Width(bannerAccentWidth * k).FillHeight().Shrink(0).
				Background(accent)
			ui.Row(c).Key(cardKey+"-body").Grow(1).MinWidth(0).FillHeight().
				Padding(0, 10*k, 0, 11*k).Gap(8*k).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icon.SVG()).FontSize(14 * k).Shrink(0).TextColor(accent)
				ui.Text(c, msg).Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Default).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				switch kind {
				case diskBannerConflict:
					s.diskBannerActionButton(c, semantic, "conflict-reload-"+column, locales.DiskReload(), true, banner.OnReload, k, animate)
					s.diskBannerActionButton(c, semantic, "conflict-keep-"+column, locales.DiskKeepMine(), false, banner.OnKeepMine, k, animate)
				case diskBannerDraftRecovery:
					s.diskBannerActionButton(c, semantic, "draft-keep-"+column, locales.DiskDraftKeep(), true, banner.OnKeepDraft, k, animate)
					s.diskBannerActionButton(c, semantic, "draft-discard-"+column, locales.DiskDraftDiscard(), false, banner.OnDiscardDraft, k, animate)
				}
				if moreCount > 0 {
					moreText := locales.BannerMoreCount(fmt.Sprint(moreCount))
					moreBtn := ui.ButtonBase(c.Key(cardKey+"-more")).
						Height(22*k).PaddingX(7*k).Radius(5*k).Shrink(0).
						AlignItems(ui.Center).Justify(ui.Center).
						FocusRing(false).KeepFocus().Label(moreText)
					mh := components.HoverAmount(moreBtn, moreBtn.Hovered(), animate)
					moreBtn.Background(components.Blend(semantic.Surface.Inset, semantic.GhostElement.Hover, mh)).
						Border(1, semantic.Border.Variant)
					if moreBtn.Clicked() {
						if s.desk.bannerCycle == nil {
							s.desk.bannerCycle = map[string]int{}
						}
						s.desk.bannerCycle[column]++
					}
					moreBtn.Children(func() {
						ui.Text(c, moreText).Font(theme.UIFontFamily).FontSize(11.5 * k).
							TextColor(semantic.Text.Muted).NoWrap()
					})
				}
			})
		})
	})
}

func (s *State) diskBannerActionButton(c *ui.Context, semantic theme.Theme, key, label string,
	primary bool, onClick func(), k float32, animate bool) {
	btn := ui.ButtonBase(c.Key(key)).
		Height(24 * k).PaddingX(10 * k).Radius(6 * k).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		FocusRing(false).KeepFocus().Label(label)
	h := components.HoverAmount(btn, btn.Hovered(), animate)
	btn.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, h))
	if btn.Clicked() && onClick != nil {
		onClick()
	}
	ink := semantic.Text.Muted
	if primary {
		ink = semantic.Accent.Foreground
	}
	btn.Children(func() {
		txt := ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
			TextColor(ink).NoWrap()
		if primary {
			txt.FontWeight(500)
		}
	})
}

// backlinksFooter renders incoming backlinks and collapsed unlinked mentions
// quietly at the end of a Desk sheet, keeping 68pt bottom clearance above the
// floating writing toolbar and compact height in short vertical split panes.
func (s *State) backlinksFooter(c *ui.Context, semantic theme.Theme, column, sheetID string, inset, measure, paneH float32, atBottom bool, k float32, animate bool) {
	s.backlinksFooterForHost(c, semantic, column, sheetID, inset, measure, paneH, atBottom, k, animate, nil)
}

func (s *State) backlinksFooterForHost(c *ui.Context, semantic theme.Theme, column, sheetID string, inset, measure, paneH float32, atBottom bool, k float32, animate bool, open func(string, bool)) {
	if (s.Backlinks == nil && s.BacklinksFor == nil) || sheetID == "" {
		return
	}
	if s.desk.unlinkedOpen == nil {
		s.desk.unlinkedOpen = map[string]bool{}
	}
	if s.desk.backlinksCache == nil {
		s.desk.backlinksCache = map[string]backlinksCacheEntry{}
	}
	showUnlinked := s.desk.unlinkedOpen[sheetID]

	var wrote time.Time
	if s.Wrote != nil {
		wrote = s.Wrote()
	}
	now := c.Now()
	entry, ok := s.desk.backlinksCache[sheetID]
	// When the host provides revisioned vault backlinks (Rev > 0), cache stays
	// valid across keystrokes and scrolls until InvalidateBacklinksCache() is
	// called on vault state change. Only unrevisioned callbacks re-check on
	// wrote/TTL.
	stale := !ok || (entry.data.Rev == 0 && (!entry.wrote.Equal(wrote) || now.Sub(entry.at) >= backlinksCacheTTL))
	if !stale && showUnlinked && !entry.unlinkedLoaded && s.BacklinksFor != nil {
		stale = true
	}
	if stale {
		var data BacklinksData
		if s.BacklinksFor != nil {
			data = s.BacklinksFor(sheetID, showUnlinked)
		} else {
			data = s.Backlinks(sheetID)
		}
		entry = backlinksCacheEntry{
			data:           data,
			unlinked:       data.Unlinked,
			unlinkedLoaded: data.LoadUnlinked == nil && (s.BacklinksFor == nil || showUnlinked),
			wrote:          wrote,
			at:             now,
		}
		s.desk.backlinksCache[sheetID] = entry
	}
	data := entry.data
	if open != nil {
		data.OnOpen = open
	}
	if showUnlinked && !entry.unlinkedLoaded && data.LoadUnlinked != nil {
		entry.unlinked = data.LoadUnlinked()
		entry.unlinkedLoaded = true
		s.desk.backlinksCache[sheetID] = entry
	}
	unlinked := entry.unlinked
	hasUnlinkedSection := len(unlinked) > 0 || (data.LoadUnlinked != nil && !entry.unlinkedLoaded) || (s.BacklinksFor != nil && !showUnlinked)
	if len(data.Incoming) == 0 && len(unlinked) == 0 && data.LoadUnlinked == nil {
		return
	}

	scrollMaxH := float32(180) * k
	topGap := backlinksGap * k
	if paneH > 0 && paneH < 560*k {
		scrollMaxH = min(scrollMaxH, max(88*k, paneH*0.26))
		topGap = backlinksCompactGap * k
	}
	bottomPad := float32(12) * k
	if atBottom {
		bottomPad = backlinksBottomClearance * k
	}

	ui.Column(c).Key("backlinks-outer-"+column).WidthPercent(100).Shrink(0).
		Padding(0, 0, bottomPad, 0).Children(func() {
		wrap := ui.Scroll(c).Key("backlinks-footer-"+column).WidthPercent(100).MaxHeight(scrollMaxH).Shrink(0).
			Scrollbars(false).Role(ui.RoleRegion).Label(locales.Backlinks())
		wrap.Children(func() {
			ui.Column(c).Key("backlinks-inner-"+column).WidthPercent(100).
				Padding(topGap, inset, 12*k, inset).
				Gap(10 * k).Children(func() {
				// 24pt centered hairline.
				ui.Row(c).Key("backlinks-rule-row").WidthPercent(100).Justify(ui.Center).Children(func() {
					ui.Box(c).Key("backlinks-rule").Width(backlinksHairlineW * k).Height(1).
						Background(semantic.Border.Variant)
				})

				if len(data.Incoming) > 0 {
					// 13pt small-caps heading: REFERENCED BY · N
					ui.Text(c, locales.BacklinksReferencedBy(fmt.Sprint(len(data.Incoming)))).
						Font(theme.UIFontFamily).FontSize(13 * k).
						TextColor(semantic.Text.Muted).FontFeatures("smcp, c2sc, tnum").
						NoWrap()

					ui.Column(c).Key("backlinks-list").WidthPercent(100).Gap(4 * k).Children(func() {
						for i, bl := range data.Incoming {
							row := ui.ButtonBase(c.Key(fmt.Sprintf("backlink-%s-%d", column, i))).
								WidthPercent(100).PaddingX(8 * k).PaddingY(6 * k).Radius(6 * k).
								Column().AlignItems(ui.Start).Gap(2 * k).
								FocusRing(false).KeepFocus().Label(locales.BacklinkFromNamed(bl.SourceTitle))
							hover := components.HoverAmount(row, row.Hovered(), animate)
							row.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, hover))
							if row.Clicked() && data.OnOpen != nil {
								alongside := row.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
								data.OnOpen(bl.SourcePath, alongside)
							}
							row.Children(func() {
								ui.Row(c).WidthPercent(100).AlignItems(ui.Center).Gap(6 * k).Children(func() {
									ui.Text(c, bl.SourceTitle).Font(theme.UIFontFamily).FontSize(13 * k).
										TextColor(semantic.Text.Default).SingleLine().Grow(1).MinWidth(0)
									if bl.SourceRel != "" && bl.SourceRel != bl.SourceTitle+".md" {
										ui.Text(c, bl.SourceRel).Font(theme.UIFontFamily).FontSize(11 * k).
											TextColor(semantic.Text.Muted).SingleLine().Shrink(0).Opacity(0.7)
									}
								})
								if ctx := strings.TrimSpace(bl.Context); ctx != "" {
									ui.Text(c, ctx).Font(theme.UIFontFamily).FontSize(12 * k).
										TextColor(semantic.Text.Muted).MaxLines(2).WidthPercent(100)
								}
							})
						}
					})
				}

				if hasUnlinkedSection {
					countLabel := fmt.Sprint(len(unlinked))
					if !entry.unlinkedLoaded && len(unlinked) == 0 {
						countLabel = "…"
					}
					toggle := ui.ButtonBase(c.Key("unlinked-toggle-"+column)).
						PaddingX(6 * k).PaddingY(4 * k).Radius(5 * k).
						AlignItems(ui.Center).Gap(6 * k).
						FocusRing(false).KeepFocus().Label(locales.BacklinksUnlinkedMentionsLabel(countLabel))
					th := components.HoverAmount(toggle, toggle.Hovered(), animate)
					toggle.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, th))
					if toggle.Clicked() {
						s.desk.unlinkedOpen[sheetID] = !showUnlinked
						showUnlinked = !showUnlinked
						if showUnlinked && !entry.unlinkedLoaded && data.LoadUnlinked != nil {
							entry.unlinked = data.LoadUnlinked()
							entry.unlinkedLoaded = true
							s.desk.backlinksCache[sheetID] = entry
							unlinked = entry.unlinked
						}
					}
					toggle.Children(func() {
						chev := components.IconChevronRight
						if showUnlinked {
							chev = components.IconChevronDown
						}
						ui.Icon(c, chev.SVG()).FontSize(12 * k).TextColor(semantic.Icon.Muted)
						ui.Text(c, locales.BacklinksUnlinkedMentionsHeading(countLabel)).
							Font(theme.UIFontFamily).FontSize(12 * k).
							TextColor(semantic.Text.Muted).FontFeatures("smcp, c2sc, tnum").NoWrap()
					})

					if showUnlinked && len(unlinked) > 0 {
						ui.Column(c).Key("unlinked-list").WidthPercent(100).Gap(4 * k).Children(func() {
							for i, um := range unlinked {
								row := ui.Row(c).Key(fmt.Sprintf("unlinked-%s-%d", column, i)).
									WidthPercent(100).PaddingX(8 * k).PaddingY(6 * k).Radius(6 * k).
									AlignItems(ui.Center).Gap(8 * k)
								hovered := row.Hovered()
								hover := components.HoverAmount(row, hovered, animate)
								row.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, hover))
								row.Children(func() {
									openBtn := ui.ButtonBase(c.Key(fmt.Sprintf("unlinked-open-%s-%d", column, i))).
										Grow(1).MinWidth(0).Column().AlignItems(ui.Start).Gap(2 * k).
										FocusRing(false).KeepFocus().Label(locales.BacklinksMentionInNamed(um.SourceTitle))
									if openBtn.Clicked() && data.OnOpen != nil {
										alongside := openBtn.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0
										data.OnOpen(um.SourcePath, alongside)
									}
									openBtn.Children(func() {
										ui.Text(c, um.SourceTitle).Font(theme.UIFontFamily).FontSize(13 * k).
											TextColor(semantic.Text.Default).SingleLine()
										if ctx := strings.TrimSpace(um.Context); ctx != "" {
											ui.Text(c, ctx).Font(theme.UIFontFamily).FontSize(12 * k).
												TextColor(semantic.Text.Muted).MaxLines(2).WidthPercent(100)
										}
									})
									linkBtn := ui.ButtonBase(c.Key(fmt.Sprintf("unlinked-link-%s-%d", column, i))).
										PaddingX(8 * k).PaddingY(3 * k).Radius(5 * k).Shrink(0).
										FocusRing(false).KeepFocus().Label(locales.BacklinksLinkMentionInNamed(um.SourceTitle))
									if !hovered && !linkBtn.Hovered() {
										linkBtn.Opacity(0.55)
									}
									lh := components.HoverAmount(linkBtn, linkBtn.Hovered(), animate)
									linkBtn.Background(components.Blend(semantic.Surface.Elevated, semantic.Accent.Tint, lh)).
										Border(1, semantic.Border.Variant)
									if linkBtn.Clicked() && data.OnLink != nil {
										delete(s.desk.backlinksCache, sheetID)
										data.OnLink(um)
									}
									linkBtn.Children(func() {
										ui.Text(c, locales.BacklinksLinkAction()).Font(theme.UIFontFamily).FontSize(11 * k).
											TextColor(semantic.Accent.Foreground).NoWrap()
									})
								})
							}
						})
					}
				}
			})
		})
	})
}
