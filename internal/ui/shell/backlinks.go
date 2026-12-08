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
	// conflictBarHeight is the non-blocking 32pt slide-down conflict bar height.
	conflictBarHeight float32 = 32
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

type backlinksCacheEntry struct {
	data           BacklinksData
	unlinked       []UnlinkedMentionItem
	unlinkedLoaded bool
	wrote          time.Time
	at             time.Time
}

// diskConflictBar renders the non-blocking 32pt slide-down conflict bar above
// a disk-backed sheet when the file changed on disk while local edits exist.
func (s *State) diskConflictBar(c *ui.Context, semantic theme.Theme, column string, banner DiskBanner, k float32, animate bool) {
	if !banner.Conflict {
		return
	}
	h := conflictBarHeight * k
	bar := ui.Row(c).Key("disk-conflict-"+column).WidthPercent(100).Height(h).Shrink(0).
		PaddingX(16 * k).Gap(10 * k).AlignItems(ui.Center).Justify(ui.Center).
		Background(semantic.Surface.Elevated).
		Role(ui.RoleAlert).Label(locales.DiskChangedOnDisk())
	if animate {
		bar.Transition(ui.ElementTransition{
			Duration: components.MotionQuick,
			Enter:    &ui.Motion{Y: -h, Opacity: 0},
			Exit:     &ui.Motion{Y: -h, Opacity: 0},
		})
	}
	bar.Children(func() {
		ui.Text(c, locales.DiskChangedOnDisk()).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).NoWrap().Shrink(0)
		ui.Text(c, "·").Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Muted).NoWrap().Shrink(0)
		reload := ui.ButtonBase(c.Key("conflict-reload-"+column)).
			PaddingX(8 * k).PaddingY(3 * k).Radius(5 * k).
			FocusRing(false).KeepFocus().Label(locales.DiskReload())
		rh := components.HoverAmount(reload, reload.Hovered(), animate)
		reload.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, rh))
		if reload.Clicked() && banner.OnReload != nil {
			banner.OnReload()
		}
		reload.Children(func() {
			ui.Text(c, locales.DiskReload()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Accent.Foreground).NoWrap()
		})
		ui.Text(c, "·").Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Muted).NoWrap().Shrink(0)
		keep := ui.ButtonBase(c.Key("conflict-keep-"+column)).
			PaddingX(8 * k).PaddingY(3 * k).Radius(5 * k).
			FocusRing(false).KeepFocus().Label(locales.DiskKeepMine())
		kh := components.HoverAmount(keep, keep.Hovered(), animate)
		keep.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, kh))
		if keep.Clicked() && banner.OnKeepMine != nil {
			banner.OnKeepMine()
		}
		keep.Children(func() {
			ui.Text(c, locales.DiskKeepMine()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).NoWrap()
		})
	})
}

// diskDraftRecoveryBar renders the calm 32pt Afterglow-left-bar strip when a
// crash-safe recovery draft exists for an opened disk sheet.
func (s *State) diskDraftRecoveryBar(c *ui.Context, semantic theme.Theme, column string, banner DiskBanner, k float32, animate bool) {
	if !banner.DraftRecovered {
		return
	}
	h := conflictBarHeight * k
	msg := locales.DiskDraftRecovered()
	if !banner.DraftSavedAt.IsZero() {
		ts := i18n.FormatDate(i18n.Locale(), banner.DraftSavedAt.Local(), i18n.DateOptions{Skeleton: "Hm"})
		if ts != "" {
			msg = locales.DiskDraftRecoveredAt(ts)
		}
	}
	bar := ui.Row(c).Key("disk-draft-"+column).WidthPercent(100).Height(h).Shrink(0).
		Background(semantic.Surface.Elevated).AlignItems(ui.Center).
		Role(ui.RoleAlert).Label(msg)
	if animate {
		bar.Transition(ui.ElementTransition{
			Duration: components.MotionQuick,
			Enter:    &ui.Motion{Y: -h, Opacity: 0},
			Exit:     &ui.Motion{Y: -h, Opacity: 0},
		})
	}
	bar.Children(func() {
		// 2 DIP Afterglow left accent bar.
		ui.Box(c).Key("draft-bar-accent").Width(2 * k).FillHeight().Shrink(0).
			Background(semantic.Families[theme.Afterglow].Foreground)
		ui.Row(c).Key("draft-bar-body").Grow(1).FillHeight().PaddingX(14 * k).Gap(10 * k).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, msg).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).NoWrap().Shrink(0)
			ui.Text(c, "·").Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).NoWrap().Shrink(0)
			keep := ui.ButtonBase(c.Key("draft-keep-"+column)).
				PaddingX(8 * k).PaddingY(3 * k).Radius(5 * k).
				FocusRing(false).KeepFocus().Label(locales.DiskDraftKeep())
			kh := components.HoverAmount(keep, keep.Hovered(), animate)
			keep.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, kh))
			if keep.Clicked() && banner.OnKeepDraft != nil {
				banner.OnKeepDraft()
			}
			keep.Children(func() {
				ui.Text(c, locales.DiskDraftKeep()).Font(theme.UIFontFamily).FontSize(12 * k).
					TextColor(semantic.Accent.Foreground).NoWrap()
			})
			ui.Text(c, "·").Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).NoWrap().Shrink(0)
			discard := ui.ButtonBase(c.Key("draft-discard-"+column)).
				PaddingX(8 * k).PaddingY(3 * k).Radius(5 * k).
				FocusRing(false).KeepFocus().Label(locales.DiskDraftDiscard())
			dh := components.HoverAmount(discard, discard.Hovered(), animate)
			discard.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, dh))
			if discard.Clicked() && banner.OnDiscardDraft != nil {
				banner.OnDiscardDraft()
			}
			discard.Children(func() {
				ui.Text(c, locales.DiskDraftDiscard()).Font(theme.UIFontFamily).FontSize(12 * k).
					TextColor(semantic.Text.Muted).NoWrap()
			})
		})
	})
}

// diskSaveFailedBar renders a non-silent 32pt Afterglow-left-bar strip when
// writing a disk-backed note fails and is retrying.
func (s *State) diskSaveFailedBar(c *ui.Context, semantic theme.Theme, column string, banner DiskBanner, k float32, animate bool) {
	if !banner.SaveFailed || banner.Conflict {
		return
	}
	h := conflictBarHeight * k
	msg := locales.DiskSaveFailedStrip()
	bar := ui.Row(c).Key("disk-save-failed-"+column).WidthPercent(100).Height(h).Shrink(0).
		Background(semantic.Surface.Elevated).AlignItems(ui.Center).
		Role(ui.RoleAlert).Label(msg)
	bar.Children(func() {
		ui.Box(c).Key("save-failed-accent").Width(2 * k).FillHeight().Shrink(0).
			Background(semantic.Families[theme.Afterglow].Foreground)
		ui.Row(c).Key("save-failed-body").Grow(1).FillHeight().PaddingX(14 * k).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, msg).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).NoWrap().Shrink(0)
		})
	})
}

// backlinksFooter renders incoming backlinks and collapsed unlinked mentions
// quietly at the end of a Desk sheet, keeping 68pt bottom clearance above the
// floating writing toolbar and compact height in short vertical split panes.
func (s *State) backlinksFooter(c *ui.Context, semantic theme.Theme, column, sheetID string, inset, measure, paneH float32, atBottom bool, k float32, animate bool) {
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
