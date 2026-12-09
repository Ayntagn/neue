package shell

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	switchFadeDuration = 120 * time.Millisecond
	switchSlideDIPs    = 4
)

// switcherOverlay renders the top-center floating Quick Switcher / Quick Create
// palette over the active stage (Desk or Field) with a full-window backdrop
// dim guard, 120ms ease-out fade + 4px slide, and frame-0 body rendering.
func (s *State) switcherOverlay(c *ui.Context, semantic theme.Theme, w, h float32, animate bool) {
	sw := &s.desk.switcher
	target := float32(0)
	if sw.open {
		target = 1
	}
	if !sw.open && sw.grown <= 0.005 {
		sw.grown = 0
		return
	}

	layer := ui.Box(c).Key("switcher-overlay").Absolute().Top(0).Left(0).Size(w, h).ZIndex(60)
	progress := target
	if animate {
		if sw.seedOpen {
			layer.Jump("switch-open", 0)
		}
		progress = layer.AnimateTo("switch-open", target, ui.Animation{
			Duration: switchFadeDuration,
			Ease:     ui.EaseOut,
		})
	} else {
		layer.Jump("switch-open", target)
	}
	sw.seedOpen = false
	sw.grown = progress
	if !sw.open && progress <= 0.005 {
		sw.grown = 0
		return
	}
	layer.IgnoreInput(!sw.open)

	// Pointer-move hover guard: track real cursor motion over the overlay so
	// rows shifting beneath a stationary cursor never steal selection.
	px, py, over := layer.PointerPosition()
	pt := ui.Point{X: px, Y: py}
	sw.pointed = over && pt != sw.pointer
	sw.pointer = pt

	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	metrics := theme.DefaultControls.Scaled(scale)

	// Geometry: width = clamp(480*k, 0.55*w, 680*k), bounded to viewport margin.
	maxW := max(240*k, w-32*k)
	cardW := min(maxW, max(min(480*k, maxW), min(680*k, w*0.55)))
	cardLeft := max(16*k, (w-cardW)/2)
	cardTop := max(36*k, min(h*0.18, max(36*k, h-200*k)))
	slideY := (1 - progress) * (-switchSlideDIPs * k)

	// Handle query edits, trailing-slash auto-promotion, and 120ms content lane.
	now := c.Now()
	if sw.open {
		s.updateSwitchQuery(sw.query)
		s.updateSwitchContent(c)
	}
	if sw.flashMsg != "" {
		if remaining := sw.flashUntil.Sub(now); remaining > 0 {
			c.After(remaining)
		} else {
			sw.flashMsg = ""
		}
	}

	rows := s.switchRows()
	s.reconcileSwitchSelection(rows)

	// Height: grows instantaneously up to switchMaxVisible rows; on shrink,
	// holds for switchShrinkHold (80ms) before snapping to avoid jitter.
	maxListH := max(120*k, min(h-cardTop-140*k, float32(switchMaxVisible)*metrics.Height*1.5+2*metrics.InlineHeight))
	naturalH := s.switchNaturalListHeight(rows, maxListH)
	listH := naturalH
	if sw.shownHeight == 0 || naturalH >= sw.shownHeight {
		sw.shownHeight = naturalH
		sw.shrinkAt = time.Time{}
	} else {
		if sw.shrinkAt.IsZero() {
			sw.shrinkAt = now
		}
		if wait := switchShrinkHold - now.Sub(sw.shrinkAt); wait > 0 {
			listH = sw.shownHeight
			c.After(wait)
		} else {
			sw.shownHeight = naturalH
			sw.shrinkAt = time.Time{}
			listH = naturalH
		}
	}

	layer.Children(func() {
		// Full-window backdrop guard: dims stage and dismisses on press without
		// letting clicks pass through to the Desk underneath.
		guard := ui.Box(c).Key("switch-guard").Absolute().Top(0).Left(0).Size(w, h).
			Background(semantic.Surface.Background.Alpha(guardDim * progress))
		guard.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				s.closeSwitcher()
				return true
			}
			return ev.Kind == ui.InputPointerUp || ev.Kind == ui.InputPointerMove || ev.Kind == ui.InputScroll
		})

		// Top-center floating palette card (rendered on frame 0).
		inset := theme.Space06.DIPs(scale)
		card := ui.Column(c).Key("switch-card").
			Role(ui.RoleGroup).Label(locales.GoToSheet()).
			Absolute().Left(cardLeft).Top(cardTop+slideY).Width(cardW).
			Opacity(progress).
			Radius(metrics.PanelRadius).
			Background(semantic.Surface.Elevated).
			Border(1, semantic.Border.Variant).
			Shadow(0, 12*k, 32*k, 0, ui.RGBA(0, 0, 0, 0.24)).
			Clip()
		card.Children(func() {
			s.switchHeaderView(c, semantic, animate)
			if sw.mode == switchModePickFolder && strings.TrimSpace(sw.pendingTitle) != "" {
				components.Label(c, locales.SwitcherPickFolderTitle(sw.pendingTitle), theme.RowNote, semantic.Text.Muted).
					Key("switch-pending-title").WidthPercent(100).MinWidth(0).Shrink(0).SingleLine().
					Padding(0, theme.Space12.DIPs(scale), theme.Space08.DIPs(scale))
			}
			ui.Box(c).Key("switch-head-rule").Height(1).WidthPercent(100).Shrink(0).
				Background(semantic.Border.Variant)

			if sw.flashMsg != "" {
				ui.Row(c).Key("switch-flash").WidthPercent(100).Shrink(0).
					PaddingX(theme.Space12.DIPs(scale)).PaddingY(theme.Space04.DIPs(scale)).
					Gap(theme.Space06.DIPs(scale)).AlignItems(ui.Center).
					Background(semantic.Accent.Muted).Children(func() {
					ui.Icon(c, components.IconWarning.SVG()).FontSize(13 * k).
						TextColor(semantic.Accent.Foreground).Shrink(0)
					components.Label(c, sw.flashMsg, theme.RowNote, semantic.Accent.Foreground).
						SingleLine().Grow(1).MinWidth(0)
				})
			}

			ui.Scroll(c).Key("switch-scroll").Height(listH).WidthPercent(100).Shrink(0).Scrollbars(false).Children(func() {
				ui.Column(c).Key("switch-rows").Role(ui.RoleList).Label(locales.Sheets()).
					Padding(inset, inset, inset).Children(func() {
					section := ""
					for i, row := range rows {
						if row.section != section {
							section = row.section
							s.switchSection(c, semantic, section, i)
						}
						s.switchRowView(c, semantic, i, row, animate)
					}
					if len(rows) == 0 {
						components.CenteredLabel(c, locales.NoSheetHolds(), theme.RowNote, semantic.Text.Muted).
							Key("switch-none").Height(metrics.Height * 1.5).PaddingX(theme.Space08.DIPs(scale))
					}
				})
			})
			sw.reveal = false

			ui.Box(c).Key("switch-foot-rule").Height(1).WidthPercent(100).Shrink(0).
				Background(semantic.Border.Variant)
			s.switchFooterView(c, semantic)
		})
	})
}

// switchHeaderView draws the palette's search/create input bar with optional
// inline folder scope chip, IME composition tracking, and clear button.
func (s *State) switchHeaderView(c *ui.Context, semantic theme.Theme, animate bool) {
	sw := &s.desk.switcher
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	metrics := theme.DefaultControls.Scaled(scale)
	text := theme.RowTitle

	icon := components.IconSearch
	placeholder := locales.SwitcherPlaceholder()
	switch sw.mode {
	case switchModeCreate:
		icon = components.IconPlus
		placeholder = locales.SwitcherCreatePlaceholder()
	case switchModePickFolder:
		icon = components.IconFolderSearch
		placeholder = locales.SwitcherPickFolderPlaceholder()
	}

	ui.Row(c).Key("switch-header").WidthPercent(100).Shrink(0).
		Height(metrics.Height + theme.Space08.DIPs(scale)).
		PaddingStart(theme.Space12.DIPs(scale)).PaddingEnd(theme.Space08.DIPs(scale)).
		AlignItems(ui.Center).Gap(theme.Space06.DIPs(scale)).Children(func() {
		ui.Icon(c, icon.SVG()).FontSize(16 * k).TextColor(semantic.Icon.Muted).Shrink(0)

		// Inline folder scope chip (shown in open/create modes when scoped).
		if sw.scope != nil && sw.mode != switchModePickFolder {
			chipLabel := sw.scope.Display
			if chipLabel == "" {
				chipLabel = sw.scope.Name
			}
			if chipLabel == "" {
				chipLabel = locales.FileTreeVaultRoot()
			}
			ui.Row(c).Key("switch-scope-chip").Shrink(0).
				Height(metrics.InlineHeight).
				PaddingStart(theme.Space06.DIPs(scale)).PaddingEnd(theme.Space04.DIPs(scale)).
				Gap(theme.Space04.DIPs(scale)).AlignItems(ui.Center).
				Radius(metrics.InnerRadius).
				Background(semantic.Accent.Muted).Children(func() {
				pickBtn := ui.ButtonBase(c.Key("scope-change")).Label(locales.SwitcherChangeFolder()).
					KeepFocus().FocusRing(false).AlignItems(ui.Center).Gap(theme.Space04.DIPs(scale)).
					Cursor(ui.CursorPointer)
				if pickBtn.Clicked() {
					s.enterPickFolder()
				}
				pickBtn.Children(func() {
					ui.Icon(c, components.IconFolder.SVG()).FontSize(12 * k).
						TextColor(semantic.Accent.Foreground).Shrink(0)
					components.CenteredLabel(c, chipLabel, theme.RowMeta, semantic.Accent.Foreground).SingleLine()
				})
				clearBtn := ui.ButtonBase(c.Key("scope-clear")).Label(locales.SwitcherClearScope()).
					KeepFocus().FocusRing(false).AlignItems(ui.Center).Justify(ui.Center).
					Size(16*k, 16*k).Radius(metrics.InnerRadius).Cursor(ui.CursorPointer)
				if clearBtn.Clicked() {
					sw.scope = nil
					sw.listed = false
					sw.at = 0
					sw.selectedID = ""
					sw.focus = true
					sw.invalidateContent()
				}
				clearBtn.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(11 * k).
						TextColor(semantic.Accent.Foreground)
				})
			})
		}

		input := ui.TextInputBase(c.Key("desk-switch"), &sw.query).
			Grow(1).MinWidth(0).Font(theme.UIFontFamily).
			FontSize(text.Size(scale)).FixedLineHeight(text.LineHeight(scale)).
			TextColor(semantic.Text.Default).
			Placeholder(placeholder).Label(locales.GoToSheet()).Bind(&sw.inputHandle)
		input.OnTextKey(s.switchKey)
		input.ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputCompose:
				sw.composing, sw.liveComposing = ev.Text != "", ev.Text != ""
			case ui.InputText:
				sw.composing, sw.liveComposing = false, false
			}
		})
		if sw.focus && sw.open {
			input.Focus()
		}
		if !input.Focused() {
			sw.composing = false
		}
		sw.liveComposing = input.Composing()
		sw.focus = sw.open && !input.Focused()

		if sw.query != "" {
			components.IconButton{
				Key: "switch-clear", Label: locales.Clear(), Icon: components.IconClose.SVG(),
				Style: components.SubtleButton, Size: components.CompactButton,
				IconColor: semantic.Icon.Muted, Animate: animate,
				Action: func() {
					input.ReplaceText(0, math.MaxInt, "").Focus(ui.FocusOptions{PreventScroll: true})
				},
			}.View(c, semantic)
		}
	})
}

// switchNaturalListHeight computes the un-clamped list height for rows up to maxH.
func (s *State) switchNaturalListHeight(rows []switchRow, maxH float32) float32 {
	metrics := theme.DefaultControls.Scaled(s.Settings.UIFontSize)
	rowH := metrics.Height * 1.5
	total, section := float32(0), ""
	for _, r := range rows {
		if r.section != section {
			section = r.section
			total += metrics.InlineHeight
		}
		total += rowH
	}
	if len(rows) == 0 {
		total = rowH
	}
	pad := 2 * theme.Space06.DIPs(s.Settings.UIFontSize)
	return min(max(total+pad, rowH+pad), maxH)
}

// switchSection draws a section heading row.
func (s *State) switchSection(c *ui.Context, semantic theme.Theme, name string, row int) {
	scale := s.Settings.UIFontSize
	metrics := theme.DefaultControls.Scaled(scale)
	note := ""
	switch name {
	case listOnDesk():
		n := 0
		for _, row := range s.desk.switcher.rows {
			if row.column != "" {
				n++
			}
		}
		if n > 0 {
			note = fmt.Sprint(n)
		}
	case listFound():
		if s.desk.switcher.total > 0 {
			note = fmt.Sprint(s.desk.switcher.total)
		}
	case listFolders():
		if s.desk.switcher.folderTotal > 0 {
			note = fmt.Sprint(s.desk.switcher.folderTotal)
		}
	}
	ui.Row(c).Key(fmt.Sprintf("section-%d-%s", row, name)).Height(metrics.InlineHeight).AlignItems(ui.Center).
		PaddingX(theme.Space08.DIPs(scale)).Gap(theme.Space08.DIPs(scale)).Children(func() {
		components.CenteredLabel(c, name, theme.RowNote, semantic.Text.Muted).Grow(1).MinWidth(0)
		if note != "" {
			components.CenteredLabel(c, note, theme.RowMeta, semantic.Text.Muted).Shrink(0).FontFeatures("tnum")
		}
	})
}

// switchRowView draws a single selectable row in the Quick Switcher.
func (s *State) switchRowView(c *ui.Context, semantic theme.Theme, i int, row switchRow, animate bool) {
	sw := &s.desk.switcher
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	metrics := theme.DefaultControls.Scaled(scale)

	label := switchRowLabel(row)
	item := ui.ButtonBase(c.Key(fmt.Sprintf("row-%d-%s", i, row.id))).
		Role(ui.RoleOption).Label(label).Selected(i == sw.at).
		KeepFocus().FocusRing(false).Height(metrics.Height * 1.5).PaddingX(theme.Space08.DIPs(scale)).
		Gap(theme.Space12.DIPs(scale)).AlignItems(ui.Center).Radius(metrics.Radius)

	// Pointer-move hover guard: only update selection when pointer actually moved.
	if item.Hovered() && sw.pointed {
		sw.at = i
		sw.selectedID = row.id
	}
	at := i == sw.at
	if at && sw.reveal {
		item.ScrollIntoView()
	}
	lit := float32(0)
	if at {
		lit = 1
	}
	if animate {
		lit = components.Follow(item, "lit", lit, components.HoverIn)
	}
	item.Background(semantic.GhostElement.Hover.Alpha(lit))

	if item.Clicked() {
		mods := item.ClickModifiers()
		mode := OpenInPlace
		if mods&(ui.Cmd|ui.Super) != 0 && mods&ui.Alt != 0 {
			mode = OpenBeside
		} else if mods&(ui.Cmd|ui.Super) != 0 {
			mode = OpenNewTab
		}
		s.switchExecute(row, mode)
	}

	side := 24 * k
	item.Children(func() {
		s.switchRowMark(c, semantic, row, at, side, k, metrics)

		titleColor := semantic.Text.Default
		if at {
			titleColor = semantic.Text.Heading
		}
		ui.Column(c).Key("entry").Grow(1).MinWidth(0).Gap(theme.Space02.DIPs(scale)).Children(func() {
			switch row.kind {
			case switchRowSearchField:
				components.Label(c, label, theme.RowTitle, titleColor).SingleLine().WidthPercent(100)
			case switchRowCreate:
				components.Label(c, label, theme.RowTitle, titleColor).SingleLine().WidthPercent(100)
			case switchRowFolder:
				ui.Row(c).Key("folder-title").AlignItems(ui.Center).Gap(4 * k).WidthPercent(100).Children(func() {
					if row.group.Pinned {
						ui.Icon(c, components.IconPin.SVG()).FontSize(10 * k).TextColor(semantic.Text.Muted).Shrink(0)
					}
					components.Label(c, label, theme.RowTitle, titleColor).SingleLine().Grow(1).MinWidth(0)
				})
				if meta := switchFolderMeta(row); meta != "" {
					components.Label(c, meta, theme.RowNote, semantic.Text.Muted).SingleLine().WidthPercent(100)
				}
			default:
				ui.Row(c).Key("sheet-title").AlignItems(ui.Center).Gap(4 * k).WidthPercent(100).Children(func() {
					if row.sheet.Pinned {
						ui.Icon(c, components.IconPin.SVG()).FontSize(10 * k).TextColor(semantic.Text.Muted).Shrink(0)
					}
					components.Label(c, label, theme.RowTitle, titleColor).SingleLine().Grow(1).MinWidth(0)
				})
				components.Label(c, switchMeta(row, c), theme.RowNote, semantic.Text.Muted).SingleLine().WidthPercent(100)
			}
		})

		s.switchRowTrailing(c, semantic, row, at, k, scale)
	})
}

func (s *State) switchRowMark(c *ui.Context, semantic theme.Theme, row switchRow, at bool, side, k float32, metrics theme.ControlMetrics) {
	mark := ui.Box(c).Key("mark").Size(side, side).Shrink(0).Radius(metrics.InnerRadius).
		AlignItems(ui.Center).Justify(ui.Center)
	switch row.kind {
	case switchRowCreate:
		mark.Background(semantic.Accent.Muted).Children(func() {
			ui.Icon(c, components.IconPlus.SVG()).FontSize(metrics.InlineIcon).
				TextColor(semantic.Accent.Foreground)
		})
	case switchRowSearchField:
		mark.Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			ui.Icon(c, components.IconSearch.SVG()).FontSize(metrics.InlineIcon).
				TextColor(semantic.Icon.Muted)
		})
	case switchRowFolder:
		mark.Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			ui.Icon(c, components.IconFolder.SVG()).FontSize(metrics.InlineIcon).
				TextColor(groupInk(semantic, row.group, semantic.Icon.Muted))
		})
	default:
		if row.column != "" {
			face, ink := semantic.Element.Hover, semantic.Text.Muted
			if at {
				face, ink = semantic.Accent.Muted, semantic.Accent.Foreground
			}
			mark.Background(face).Label(locales.ColumnNumber(fmt.Sprint(row.number))).Children(func() {
				components.CenteredLabel(c, fmt.Sprint(row.number), theme.TextXSmall, ink).FontFeatures("tnum")
			})
		} else {
			mark.Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
				ui.Icon(c, groupIcon(row.group).SVG()).FontSize(metrics.InlineIcon).
					TextColor(groupInk(semantic, row.group, semantic.Icon.Muted))
			})
		}
	}
}

func (s *State) switchRowTrailing(c *ui.Context, semantic theme.Theme, row switchRow, at bool, k, scale float32) {
	switch row.kind {
	case switchRowCreate:
		if row.badgeFuzzy {
			components.BadgeFrame(ui.Row(c).Key("fuzzy"), scale).
				Background(semantic.Element.Hover).Children(func() {
				components.CenteredLabel(c, locales.SwitcherBadgeFuzzyFolder(), theme.TextXSmall, semantic.Text.Muted)
			})
		} else if row.badgeNewFolder {
			components.BadgeFrame(ui.Row(c).Key("new-folder"), scale).
				Background(semantic.Accent.Muted).Children(func() {
				components.CenteredLabel(c, locales.SwitcherBadgeNewFolder(), theme.TextXSmall, semantic.Accent.Foreground)
			})
		}
		if at {
			components.Keycaps(c, components.KeycapStyle(semantic, scale, true),
				keymap.Keycaps(keymap.NewChord("enter", keymap.ModifiersNone), keymap.PlatformCurrent), "").Shrink(0)
		}
	case switchRowFolder:
		count := row.group.Count
		if row.folder != nil && row.folder.NoteCount > count {
			count = row.folder.NoteCount
		}
		if count > 0 {
			components.CenteredLabel(c, thousands(count), theme.RowMeta, semantic.Text.Muted).Shrink(0).FontFeatures("tnum")
		}
		ui.Icon(c, components.IconChevronRight.SVG()).FontSize(12 * k).TextColor(semantic.Icon.Muted).Shrink(0)
	case switchRowSearchField:
		if at {
			components.Keycaps(c, components.KeycapStyle(semantic, scale, true),
				keymap.Keycaps(keymap.NewChord("enter", keymap.ModifiersNone), keymap.PlatformCurrent), "").Shrink(0)
		}
	default:
		if row.front {
			components.BadgeFrame(ui.Row(c).Key("front"), scale).
				Background(semantic.Element.Hover).Children(func() {
				components.CenteredLabel(c, locales.InFront(), theme.TextXSmall, semantic.Text.Muted)
			})
		} else if row.openOnDesk && row.column == "" {
			components.BadgeFrame(ui.Row(c).Key("open"), scale).
				Background(semantic.Element.Hover).Children(func() {
				components.CenteredLabel(c, locales.SwitcherBadgeOpen(), theme.TextXSmall, semantic.Text.Muted)
			})
		} else if row.closedNote {
			components.BadgeFrame(ui.Row(c).Key("closed"), scale).
				Background(semantic.Element.Hover).Children(func() {
				components.CenteredLabel(c, locales.SwitcherBadgeClosed(), theme.TextXSmall, semantic.Text.Muted)
			})
		} else if at {
			components.Keycaps(c, components.KeycapStyle(semantic, scale, true),
				keymap.Keycaps(keymap.NewChord("enter", keymap.ModifiersNone), keymap.PlatformCurrent), "").Shrink(0)
		}
	}
}

func (s *State) switchFooterView(c *ui.Context, semantic theme.Theme) {
	sw := &s.desk.switcher
	scale := s.Settings.UIFontSize
	hint := locales.SwitcherHintBar()
	if sw.mode == switchModePickFolder {
		hint = locales.SwitcherHintPickFolder()
	}
	ui.Row(c).Key("switch-footer").WidthPercent(100).Shrink(0).
		PaddingX(theme.Space12.DIPs(scale)).PaddingY(theme.Space06.DIPs(scale)).
		AlignItems(ui.Center).Children(func() {
		components.Label(c, hint, theme.RowMeta, semantic.Text.Muted).SingleLine().Grow(1).MinWidth(0)
	})
}

func switchRowLabel(row switchRow) string {
	switch row.kind {
	case switchRowSearchField:
		return locales.SwitcherSearchInField(row.searchQuery)
	case switchRowCreate:
		folder := row.createTarget.Display
		if folder == "" {
			folder = row.createTarget.Name
		}
		if folder == "" {
			folder = locales.FileTreeVaultRoot()
		}
		return locales.SwitcherCreateIn(row.createTitle, folder)
	case switchRowFolder:
		if row.folder != nil && row.folder.Name != "" {
			return row.folder.Name
		}
		return row.group.Title()
	default:
		return sheetTitle(row.sheet)
	}
}

func switchFolderMeta(row switchRow) string {
	if row.folder != nil && row.folder.Display != "" && row.folder.Display != row.folder.Name {
		return row.folder.Display
	}
	if len(row.path) > 0 {
		return strings.Join(row.path, " › ")
	}
	return ""
}

// switchMeta formats a sheet row's second line.
func switchMeta(row switchRow, c *ui.Context) string {
	if line := strings.TrimSpace(row.line); line != "" {
		return line
	}
	var parts []string
	if row.tabCount > 1 {
		parts = append(parts, locales.SwitcherTabPosition(fmt.Sprint(row.tabIdx+1), fmt.Sprint(row.tabCount)))
	}
	if row.group.Name != "" {
		parts = append(parts, row.group.Title())
	}
	if at := when(row.sheet.Updated, c.Now()); at != "" {
		parts = append(parts, at)
	}
	parts = append(parts, words(row.sheet.Words))
	return strings.Join(parts, " · ")
}
