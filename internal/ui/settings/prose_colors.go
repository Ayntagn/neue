package settings

import (
	"fmt"
	"strings"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/themes"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

type proseColorsState struct {
	hlEditDark     bool
	hlEditDarkInit bool
	hlFgBuf        string
	hlBgBuf        string
	hlSynced       bool
	hlSyncedDark   bool
	hlSyncedFg     string
	hlSyncedBg     string

	icEditDark     bool
	icEditDarkInit bool
	icFgBuf        string
	icBgBuf        string
	icBorderBuf    string
	icSynced       bool
	icSyncedDark   bool
	icSyncedFg     string
	icSyncedBg     string
	icSyncedBorder string
}

type swatchSpec struct {
	id    string
	label string
}

func highlightSwatches() []swatchSpec {
	return []swatchSpec{
		{appsettings.HighlightPresetAfterglow, locales.ColorPresetAfterglow()},
		{appsettings.HighlightPresetButter, locales.ColorPresetButter()},
		{appsettings.HighlightPresetSage, locales.ColorPresetSage()},
		{appsettings.HighlightPresetSky, locales.ColorPresetSky()},
		{appsettings.HighlightPresetRose, locales.ColorPresetRose()},
		{appsettings.HighlightPresetLilac, locales.ColorPresetLilac()},
	}
}

func inlineCodeSwatches() []swatchSpec {
	return []swatchSpec{
		{appsettings.InlineCodePresetSage, locales.ColorPresetSage()},
		{appsettings.InlineCodePresetClay, locales.ColorPresetClay()},
		{appsettings.InlineCodePresetSlate, locales.ColorPresetSlate()},
		{appsettings.InlineCodePresetPlum, locales.ColorPresetPlum()},
		{appsettings.InlineCodePresetNeutral, locales.ColorPresetNeutral()},
	}
}

func (s *State) proseColorsInfo() sectionInfo {
	words := strings.Join([]string{
		locales.ProseColorsSection(),
		locales.HighlightColor(),
		locales.InlineCodeColor(),
		locales.ColorPresetAfterglow(),
		locales.ColorPresetButter(),
		locales.ColorPresetSage(),
		locales.ColorPresetSky(),
		locales.ColorPresetRose(),
		locales.ColorPresetLilac(),
		locales.ColorPresetClay(),
		locales.ColorPresetSlate(),
		locales.ColorPresetPlum(),
		locales.ColorPresetNeutral(),
		locales.ColorPresetCustom(),
		locales.VaultThemeOverrideBadge(),
	}, " ")
	return sectionInfo{
		key:   proseColorsKey,
		title: locales.ProseColorsSection(),
		words: words,
	}
}

func (s *State) paragraphIndentRow(c *ui.Context, semantic theme.Theme, last bool) {
	indent := s.Data.AppearanceValues.ParagraphIndent
	components.SettingRow{
		Label: locales.ParagraphIndent(),
		Last:  last,
		Control: func() {
			options := []components.SegmentOption{
				{
					Key:      "paragraph-indent-off",
					Label:    locales.ParagraphIndentOff(),
					Selected: !indent,
					Action: func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind:            appsettings.SetParagraphIndent,
							ParagraphIndent: false,
						}))
					},
				},
				{
					Key:      "paragraph-indent-2em",
					Label:    locales.ParagraphIndentTwoEm(),
					Selected: indent,
					Action: func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind:            appsettings.SetParagraphIndent,
							ParagraphIndent: true,
						}))
					},
				},
			}
			components.Segmented{
				Key:     "paragraph-indent-choice",
				Label:   locales.ParagraphIndent(),
				Options: options,
				Animate: s.motion(c),
			}.View(c, semantic)
		},
	}.View(c, semantic)
}

func (s *State) proseColorsSection(c *ui.Context, semantic theme.Theme, sec Section) {
	s.section(c, semantic, sec, func() {
		if s.VaultThemeOverridePath != "" {
			s.vaultThemeOverrideRow(c, semantic)
		}
		s.highlightColorRow(c, semantic)
		s.inlineCodeColorRow(c, semantic)
		s.proseColorPreviewRow(c, semantic)
	})
}

func (s *State) vaultThemeOverrideRow(c *ui.Context, semantic theme.Theme) {
	scale := s.Theme.UIFontSize
	inset := theme.Space16.DIPs(scale)
	ui.Column(c).Key("vault-theme-override").WidthPercent(100).MinWidth(0).Children(func() {
		ui.Row(c).WidthPercent(100).MinWidth(0).AlignItems(ui.Center).
			Justify(ui.SpaceBetween).Wrap().Gap(theme.Space08.DIPs(scale)).
			Padding(theme.Space08.DIPs(scale), inset, theme.Space08.DIPs(scale), inset).
			Children(func() {
				components.BadgeFrame(ui.Box(c).Background(semantic.Tag.Background), scale).
					AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					components.CenteredLabel(c, locales.VaultThemeOverrideBadge(), theme.TextXSmall, semantic.Tag.Foreground)
				})
				components.Button{
					Key:      "vault-theme-edit",
					Label:    locales.VaultThemeEditFile(),
					Style:    components.SubtleButton,
					Size:     components.CompactButton,
					Disabled: s.OnOpenVaultThemeFile == nil,
					Animate:  s.motion(c),
					Action:   s.OnOpenVaultThemeFile,
				}.View(c, semantic)
			})
		ui.Row(c).WidthPercent(100).PaddingStart(inset).Children(func() {
			components.HorizontalDivider(c, semantic, components.VariantDivider)
		})
	})
}

func (s *State) highlightColorRow(c *ui.Context, semantic theme.Theme) {
	scale := s.Theme.UIFontSize
	k := scale / theme.DefaultUIFontSize
	animate := s.motion(c)
	preset := normalizedHighlightPreset(s.Data.AppearanceValues.HighlightPreset)
	isDefault := preset == appsettings.DefaultHighlightPreset

	components.SettingRow{
		Label: locales.HighlightColor(),
		Control: func() {
			ui.Row(c).Key("hl-swatches-wrap").AlignItems(ui.Center).Wrap().
				Gap(theme.Space08.DIPs(scale)).Children(func() {
				ui.Row(c).Key("hl-swatches").Role(ui.RoleRadioGroup).Label(locales.HighlightColor()).
					AlignItems(ui.Center).Gap(0).Children(func() {
					for _, sw := range highlightSwatches() {
						sw := sw
						fill, ringBorder := highlightSwatchVisual(sw.id, semantic.Dark)
						s.colorSwatch(c, semantic, k, "hl-swatch-"+sw.id, sw.label, fill, ringBorder, ui.Color{}, preset == sw.id, func() {
							s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
								Kind:   appsettings.SetHighlightPreset,
								Preset: sw.id,
							}))
						})
					}
					s.customSwatch(c, semantic, k, "hl-swatch-custom", locales.ColorPresetCustom(), preset == appsettings.HighlightPresetCustom, func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind:   appsettings.SetHighlightPreset,
							Preset: appsettings.HighlightPresetCustom,
						}))
					})
				})
				if !isDefault {
					s.resetTextButton(c, semantic, "hl-reset", animate, func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind: appsettings.ResetHighlight,
						}))
					})
				}
			})
		},
		Footer: func() {
			if preset != appsettings.HighlightPresetCustom {
				s.proseColors.hlSynced = false
				return
			}
			s.highlightCustomEditor(c, semantic)
		},
	}.View(c, semantic)
}

func (s *State) inlineCodeColorRow(c *ui.Context, semantic theme.Theme) {
	scale := s.Theme.UIFontSize
	k := scale / theme.DefaultUIFontSize
	animate := s.motion(c)
	preset := normalizedInlineCodePreset(s.Data.AppearanceValues.InlineCodePreset)
	isDefault := preset == appsettings.DefaultInlineCodePreset

	components.SettingRow{
		Label: locales.InlineCodeColor(),
		Control: func() {
			ui.Row(c).Key("ic-swatches-wrap").AlignItems(ui.Center).Wrap().
				Gap(theme.Space08.DIPs(scale)).Children(func() {
				ui.Row(c).Key("ic-swatches").Role(ui.RoleRadioGroup).Label(locales.InlineCodeColor()).
					AlignItems(ui.Center).Gap(0).Children(func() {
					for _, sw := range inlineCodeSwatches() {
						sw := sw
						fill, border, dot := inlineCodeSwatchVisual(sw.id, semantic.Dark)
						s.colorSwatch(c, semantic, k, "ic-swatch-"+sw.id, sw.label, fill, border, dot, preset == sw.id, func() {
							s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
								Kind:   appsettings.SetInlineCodePreset,
								Preset: sw.id,
							}))
						})
					}
					s.customSwatch(c, semantic, k, "ic-swatch-custom", locales.ColorPresetCustom(), preset == appsettings.InlineCodePresetCustom, func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind:   appsettings.SetInlineCodePreset,
							Preset: appsettings.InlineCodePresetCustom,
						}))
					})
				})
				if !isDefault {
					s.resetTextButton(c, semantic, "ic-reset", animate, func() {
						s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
							Kind: appsettings.ResetInlineCode,
						}))
					})
				}
			})
		},
		Footer: func() {
			if preset != appsettings.InlineCodePresetCustom {
				s.proseColors.icSynced = false
				return
			}
			s.inlineCodeCustomEditor(c, semantic)
		},
	}.View(c, semantic)
}

func (s *State) colorSwatch(
	c *ui.Context,
	semantic theme.Theme,
	k float32,
	key, label string,
	fill, border, innerDot ui.Color,
	selected bool,
	onClick func(),
) {
	outer := 30 * k
	inner := 22 * k
	ringColor := ui.Transparent
	if selected {
		ringColor = semantic.Accent.Foreground
	}
	btn := ui.ButtonBase(c.Key(key)).
		Role(ui.RoleRadio).Label(label).Checked(selected).KeepFocus().
		Size(outer, outer).Shrink(0).Radius(outer/2).
		AlignItems(ui.Center).Justify(ui.Center).
		Border(2*k, ringColor)
	components.Hint(c, semantic, btn, label, "", components.HintAbove)
	components.PressSink(btn, s.motion(c))
	btn.Children(func() {
		circle := ui.Box(c.Key(key+"-fill")).
			Size(inner, inner).Radius(inner/2).
			Background(fill).
			Border(components.Rim, border).
			AlignItems(ui.Center).Justify(ui.Center)
		if innerDot != (ui.Color{}) {
			circle.Children(func() {
				dot := 8 * k
				ui.Box(c.Key(key+"-dot")).Size(dot, dot).Radius(dot / 2).Background(innerDot)
			})
		}
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func (s *State) customSwatch(
	c *ui.Context,
	semantic theme.Theme,
	k float32,
	key, label string,
	selected bool,
	onClick func(),
) {
	outer := 30 * k
	inner := 22 * k
	ringColor := ui.Transparent
	if selected {
		ringColor = semantic.Accent.Foreground
	}
	btn := ui.ButtonBase(c.Key(key)).
		Role(ui.RoleRadio).Label(label).Checked(selected).KeepFocus().
		Size(outer, outer).Shrink(0).Radius(outer/2).
		AlignItems(ui.Center).Justify(ui.Center).
		Border(2*k, ringColor)
	components.Hint(c, semantic, btn, label, "", components.HintAbove)
	components.PressSink(btn, s.motion(c))
	dashColor := semantic.Text.Muted
	iconColor := semantic.Text.Muted
	if selected || btn.Hovered() {
		dashColor = semantic.Text.Default
		iconColor = semantic.Text.Default
	}
	btn.Children(func() {
		ui.Box(c.Key(key+"-circle")).
			Size(inner, inner).Radius(inner/2).
			AlignItems(ui.Center).Justify(ui.Center).
			Draw(func(p *ui.Painter, r ui.Rect) {
				components.DashedOutline(p, r, r.W/2, 1, dashColor)
			}).
			Children(func() {
				ui.Icon(c, components.IconPlus.SVG()).FontSize(12 * k).TextColor(iconColor)
			})
	})
	if btn.Clicked() && onClick != nil {
		onClick()
	}
}

func (s *State) resetTextButton(c *ui.Context, semantic theme.Theme, key string, animate bool, action func()) {
	scale := s.Theme.UIFontSize
	btn := ui.ButtonBase(c.Key(key)).Label(locales.ColorResetDefault()).KeepFocus().
		Height(theme.DefaultControls.Scaled(scale).InlineHeight).
		PaddingX(theme.Space06.DIPs(scale)).
		Radius(theme.DefaultControls.Scaled(scale).InnerRadius).
		AlignItems(ui.Center).Justify(ui.Center)
	hover := components.HoverAmount(btn, btn.Hovered(), animate)
	btn.Background(semantic.GhostElement.Hover.Alpha(hover))
	ink := semantic.Text.Muted
	if btn.Hovered() {
		ink = semantic.Text.Default
	}
	btn.Children(func() {
		components.CenteredLabel(c, locales.ColorResetDefault(), theme.TextXSmall, ink)
	})
	if btn.Clicked() && action != nil {
		action()
	}
}

func (s *State) highlightCustomEditor(c *ui.Context, semantic theme.Theme) {
	st := &s.proseColors
	if !st.hlEditDarkInit {
		st.hlEditDark = semantic.Dark
		st.hlEditDarkInit = true
	}
	dark := st.hlEditDark
	eff := s.resolvedHighlight(dark, false)
	effFg := themes.FormatHex(eff.Fg)
	effBg := themes.FormatHex(eff.Bg)

	if !st.hlSynced || st.hlSyncedDark != dark {
		st.hlFgBuf = effFg
		st.hlBgBuf = effBg
		st.hlSynced = true
		st.hlSyncedDark = dark
		st.hlSyncedFg = effFg
		st.hlSyncedBg = effBg
	} else {
		if st.hlSyncedFg != effFg {
			if !strings.EqualFold(strings.TrimSpace(st.hlFgBuf), effFg) {
				st.hlFgBuf = effFg
			}
			st.hlSyncedFg = effFg
		}
		if st.hlSyncedBg != effBg {
			if !strings.EqualFold(strings.TrimSpace(st.hlBgBuf), effBg) {
				st.hlBgBuf = effBg
			}
			st.hlSyncedBg = effBg
		}
	}

	scale := s.Theme.UIFontSize
	k := scale / theme.DefaultUIFontSize
	inset := theme.Space16.DIPs(scale)
	ui.Column(c).Key("hl-custom-editor").WidthPercent(100).MinWidth(0).
		Padding(0, inset, theme.Space12.DIPs(scale), inset).
		Gap(theme.Space08.DIPs(scale)).Children(func() {
		s.polarityToggle(c, semantic, "hl-polarity", dark, func(d bool) {
			st.hlEditDark = d
		})
		ui.Row(c).WidthPercent(100).MinWidth(0).Wrap().
			AlignItems(ui.Center).Gap(theme.Space12.DIPs(scale)).Children(func() {
			s.hexColorField(c, semantic, k, "hl-fg", locales.ColorFieldForeground(), &st.hlFgBuf, themesToUIColor(eff.Fg), func(hex string) {
				s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
					Kind: appsettings.SetHighlightColors,
					Dark: dark,
					Fg:   hex,
				}))
			})
			s.hexColorField(c, semantic, k, "hl-bg", locales.ColorFieldBackground(), &st.hlBgBuf, themesToUIColor(eff.Bg), func(hex string) {
				s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
					Kind: appsettings.SetHighlightColors,
					Dark: dark,
					Bg:   hex,
				}))
			})
		})

		fgCheck := validOrFallbackHex(st.hlFgBuf, effFg)
		bgCheck := validOrFallbackHex(st.hlBgBuf, effBg)
		pageBg := appsettings.DefaultLightPageBg
		if dark {
			pageBg = appsettings.DefaultDarkPageBg
		}
		if ratio, ok := appsettings.ContrastRatioOnPage(fgCheck, bgCheck, pageBg); ok && ratio < appsettings.WCAGAAContrast {
			components.Label(c, locales.ColorLowContrast(fmt.Sprintf("%.1f", ratio)), theme.TextXSmall, semantic.Status.Warning.Foreground)
		}
	})
}

func (s *State) inlineCodeCustomEditor(c *ui.Context, semantic theme.Theme) {
	st := &s.proseColors
	if !st.icEditDarkInit {
		st.icEditDark = semantic.Dark
		st.icEditDarkInit = true
	}
	dark := st.icEditDark
	eff := s.resolvedInlineCode(dark, false)
	effFg := themes.FormatHex(eff.Fg)
	effBg := themes.FormatHex(eff.Bg)
	effBorder := themes.FormatHex(eff.Border)

	if !st.icSynced || st.icSyncedDark != dark {
		st.icFgBuf = effFg
		st.icBgBuf = effBg
		st.icBorderBuf = effBorder
		st.icSynced = true
		st.icSyncedDark = dark
		st.icSyncedFg = effFg
		st.icSyncedBg = effBg
		st.icSyncedBorder = effBorder
	} else {
		if st.icSyncedFg != effFg {
			if !strings.EqualFold(strings.TrimSpace(st.icFgBuf), effFg) {
				st.icFgBuf = effFg
			}
			st.icSyncedFg = effFg
		}
		if st.icSyncedBg != effBg {
			if !strings.EqualFold(strings.TrimSpace(st.icBgBuf), effBg) {
				st.icBgBuf = effBg
			}
			st.icSyncedBg = effBg
		}
		if st.icSyncedBorder != effBorder {
			if !strings.EqualFold(strings.TrimSpace(st.icBorderBuf), effBorder) {
				st.icBorderBuf = effBorder
			}
			st.icSyncedBorder = effBorder
		}
	}

	scale := s.Theme.UIFontSize
	k := scale / theme.DefaultUIFontSize
	inset := theme.Space16.DIPs(scale)
	ui.Column(c).Key("ic-custom-editor").WidthPercent(100).MinWidth(0).
		Padding(0, inset, theme.Space12.DIPs(scale), inset).
		Gap(theme.Space08.DIPs(scale)).Children(func() {
		s.polarityToggle(c, semantic, "ic-polarity", dark, func(d bool) {
			st.icEditDark = d
		})
		ui.Row(c).WidthPercent(100).MinWidth(0).Wrap().
			AlignItems(ui.Center).Gap(theme.Space12.DIPs(scale)).Children(func() {
			s.hexColorField(c, semantic, k, "ic-fg", locales.ColorFieldForeground(), &st.icFgBuf, themesToUIColor(eff.Fg), func(hex string) {
				s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
					Kind: appsettings.SetInlineCodeColors,
					Dark: dark,
					Fg:   hex,
				}))
			})
			s.hexColorField(c, semantic, k, "ic-bg", locales.ColorFieldBackground(), &st.icBgBuf, themesToUIColor(eff.Bg), func(hex string) {
				s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
					Kind: appsettings.SetInlineCodeColors,
					Dark: dark,
					Bg:   hex,
				}))
			})
			s.hexColorField(c, semantic, k, "ic-border", locales.ColorFieldBorder(), &st.icBorderBuf, themesToUIColor(eff.Border), func(hex string) {
				s.apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
					Kind:   appsettings.SetInlineCodeColors,
					Dark:   dark,
					Border: hex,
				}))
			})
		})

		fgCheck := validOrFallbackHex(st.icFgBuf, effFg)
		bgCheck := validOrFallbackHex(st.icBgBuf, effBg)
		pageBg := appsettings.DefaultLightPageBg
		if dark {
			pageBg = appsettings.DefaultDarkPageBg
		}
		if ratio, ok := appsettings.ContrastRatioOnPage(fgCheck, bgCheck, pageBg); ok && ratio < appsettings.WCAGAAContrast {
			components.Label(c, locales.ColorLowContrast(fmt.Sprintf("%.1f", ratio)), theme.TextXSmall, semantic.Status.Warning.Foreground)
		}
	})
}

func (s *State) polarityToggle(c *ui.Context, semantic theme.Theme, key string, dark bool, onChange func(bool)) {
	components.Segmented{
		Key:     key,
		Label:   locales.Theme(),
		Animate: s.motion(c),
		Options: []components.SegmentOption{
			{
				Key:      key + "-dark",
				Label:    locales.ColorPreviewDark(),
				Selected: dark,
				Action:   func() { onChange(true) },
			},
			{
				Key:      key + "-light",
				Label:    locales.ColorPreviewLight(),
				Selected: !dark,
				Action:   func() { onChange(false) },
			},
		},
	}.View(c, semantic)
}

func (s *State) hexColorField(
	c *ui.Context,
	semantic theme.Theme,
	k float32,
	key, label string,
	value *string,
	fallbackColor ui.Color,
	onValid func(hex string),
) {
	scale := s.Theme.UIFontSize
	raw := ""
	if value != nil {
		raw = *value
	}
	r, g, b, a, valid := appsettings.ParseHexColor(raw)
	chipColor := fallbackColor
	if valid {
		chipColor = ui.Color{R: r, G: g, B: b, A: a}
	}
	invalid := !valid

	ui.Row(c).Key(key+"-field").AlignItems(ui.Center).Gap(6 * k).Shrink(0).Children(func() {
		components.Label(c, label, theme.TextXSmall, semantic.Text.Muted).SingleLine()
		borderColor := semantic.Border.Variant
		if invalid {
			borderColor = semantic.Status.Danger.Foreground
		}
		var input ui.Element
		box := ui.Row(c.Key(key+"-box")).
			Height(28*k).Width(104*k).Shrink(0).
			AlignItems(ui.Center).Gap(6*k).
			Padding(0, 6*k, 0, 6*k).
			Radius(6*k).
			Border(1, borderColor).
			Background(semantic.Surface.Inset).
			Cursor(ui.CursorText)
		box.Children(func() {
			ui.Box(c.Key(key+"-chip")).
				Size(14*k, 14*k).Shrink(0).Radius(3*k).
				Background(chipColor).
				Border(components.Rim, semantic.Border.Default)
			input = ui.TextInputBase(c.Key(key), value).
				Grow(1).MinWidth(0).
				Font(theme.MonoFontFamily).
				FontSize(theme.TextXSmall.Size(scale)).
				FixedLineHeight(theme.TextXSmall.LineHeight(scale)).
				TextColor(semantic.Text.Default).
				Placeholder("#RRGGBB").
				Label(label)
			if input.Changed() || input.Submitted() {
				if norm, ok := appsettings.NormalizeHexColor(*value); ok && onValid != nil {
					onValid(norm)
				}
			}
		})
		if !invalid && input.Focused() {
			box.Border(1, semantic.Border.Focused)
		}
	})
}

func (s *State) proseColorPreviewRow(c *ui.Context, semantic theme.Theme) {
	scale := s.Theme.UIFontSize
	k := scale / theme.DefaultUIFontSize
	inset := theme.Space16.DIPs(scale)

	darkHL := s.resolvedHighlight(true, true)
	darkIC := s.resolvedInlineCode(true, true)
	lightHL := s.resolvedHighlight(false, true)
	lightIC := s.resolvedInlineCode(false, true)

	ui.Row(c).Key("prose-color-preview-wrap").WidthPercent(100).MinWidth(0).
		Padding(theme.Space12.DIPs(scale), inset, theme.Space16.DIPs(scale), inset).
		Children(func() {
			ui.Row(c).Key("prose-color-preview").WidthPercent(100).MinWidth(0).
				MinHeight(64*k).Radius(8*k).
				Border(1, semantic.Border.Variant).Clip().
				Children(func() {
					s.previewHalf(c, k, scale, "preview-dark",
						ui.RGB(0x17, 0x17, 0x16), ui.RGB(0xE5, 0xE3, 0xDD),
						darkHL, darkIC)
					ui.Box(c).Width(1).HeightPercent(100).Shrink(0).Background(semantic.Border.Variant)
					s.previewHalf(c, k, scale, "preview-light",
						ui.RGB(0xFA, 0xF9, 0xF6), ui.RGB(0x24, 0x23, 0x20),
						lightHL, lightIC)
				})
		})
}

func (s *State) previewHalf(
	c *ui.Context,
	k, scale float32,
	key string,
	bg, ink ui.Color,
	hl themes.ProseHighlightColors,
	ic themes.ProseInlineCodeColors,
) {
	proseFamily := s.Theme.Prose().Family
	fontSize := theme.TextSmall.Size(scale)
	lineHeight := theme.TextSmall.LineHeight(scale)

	ui.Row(c).Key(key).Grow(1).MinWidth(0).MinHeight(64*k).
		Background(bg).
		Padding(theme.Space12.DIPs(scale), theme.Space12.DIPs(scale)).
		AlignItems(ui.Center).
		Children(func() {
			ui.Row(c).WidthPercent(100).MinWidth(0).Wrap().AlignItems(ui.Center).Children(func() {
				ui.Text(c, locales.ColorPreviewSampleBefore()).
					Font(proseFamily).FontSize(fontSize).FixedLineHeight(lineHeight).TextColor(ink)
				ui.Box(c.Key(key+"-hl")).
					Padding(0, 2*k, 0, 2*k).Radius(3 * k).
					Background(themesToUIColor(hl.Bg)).
					Children(func() {
						ui.Text(c, locales.ColorPreviewSampleHighlight()).
							Font(proseFamily).FontSize(fontSize).FixedLineHeight(lineHeight).
							TextColor(themesToUIColor(hl.Fg))
					})
				ui.Text(c, locales.ColorPreviewSampleMid()).
					Font(proseFamily).FontSize(fontSize).FixedLineHeight(lineHeight).TextColor(ink)
				ui.Box(c.Key(key+"-ic")).
					Padding(1*k, 4*k, 1*k, 4*k).Radius(4*k).
					Background(themesToUIColor(ic.Bg)).
					Border(1, themesToUIColor(ic.Border)).
					Children(func() {
						ui.Text(c, locales.ColorPreviewSampleCode()).
							Font(theme.MonoFontFamily).FontSize(fontSize*0.9).FixedLineHeight(lineHeight).
							TextColor(themesToUIColor(ic.Fg))
					})
				ui.Text(c, locales.ColorPreviewSampleAfter()).
					Font(proseFamily).FontSize(fontSize).FixedLineHeight(lineHeight).TextColor(ink)
			})
		})
}

func (s *State) resolvedHighlight(dark, includeVault bool) themes.ProseHighlightColors {
	base := themes.DefaultHighlightColors(dark)
	appOv := appHighlightOverride(s.Data.AppearanceValues)
	if includeVault && s.Theme.VaultProseOverrides != nil {
		return themes.ResolveProseHighlight(base, dark, &themes.ProseOverrides{Highlight: appOv}, s.Theme.VaultProseOverrides)
	}
	return appOv.Apply(base, dark)
}

func (s *State) resolvedInlineCode(dark, includeVault bool) themes.ProseInlineCodeColors {
	base := themes.DefaultInlineCodeColors(dark)
	appOv := appInlineCodeOverride(s.Data.AppearanceValues)
	if includeVault && s.Theme.VaultProseOverrides != nil {
		return themes.ResolveProseInlineCode(base, dark, &themes.ProseOverrides{InlineCode: appOv}, s.Theme.VaultProseOverrides)
	}
	return appOv.Apply(base, dark)
}

func appHighlightOverride(v appsettings.AppearanceSettings) themes.ProseHighlightOverride {
	preset := normalizedHighlightPreset(v.HighlightPreset)
	var ov themes.ProseHighlightOverride
	if preset != appsettings.HighlightPresetCustom {
		ov.Preset = preset
		return ov
	}
	ov.DarkFg = parseThemeOverrideColor(v.HighlightDarkFg)
	ov.DarkBg = parseThemeOverrideColor(v.HighlightDarkBg)
	ov.LightFg = parseThemeOverrideColor(v.HighlightLightFg)
	ov.LightBg = parseThemeOverrideColor(v.HighlightLightBg)
	return ov
}

func appInlineCodeOverride(v appsettings.AppearanceSettings) themes.ProseInlineCodeOverride {
	preset := normalizedInlineCodePreset(v.InlineCodePreset)
	var ov themes.ProseInlineCodeOverride
	if preset != appsettings.InlineCodePresetCustom {
		ov.Preset = preset
		return ov
	}
	ov.DarkFg = parseThemeOverrideColor(v.InlineCodeDarkFg)
	ov.DarkBg = parseThemeOverrideColor(v.InlineCodeDarkBg)
	ov.DarkBorder = parseThemeOverrideColor(v.InlineCodeDarkBorder)
	ov.LightFg = parseThemeOverrideColor(v.InlineCodeLightFg)
	ov.LightBg = parseThemeOverrideColor(v.InlineCodeLightBg)
	ov.LightBorder = parseThemeOverrideColor(v.InlineCodeLightBorder)
	return ov
}

func parseThemeOverrideColor(raw string) themes.ProseColorOverride {
	r, g, b, a, ok := appsettings.ParseHexColor(raw)
	if !ok {
		return themes.ProseColorOverride{}
	}
	return themes.ProseColorOverride{
		Set:   true,
		Color: themes.Color{R: r, G: g, B: b, A: a},
	}
}

func normalizedHighlightPreset(raw string) string {
	preset := strings.ToLower(strings.TrimSpace(raw))
	if !appsettings.ValidHighlightPreset(preset) {
		return appsettings.DefaultHighlightPreset
	}
	return preset
}

func normalizedInlineCodePreset(raw string) string {
	preset := strings.ToLower(strings.TrimSpace(raw))
	if !appsettings.ValidInlineCodePreset(preset) {
		return appsettings.DefaultInlineCodePreset
	}
	return preset
}

func highlightSwatchVisual(id string, dark bool) (fill, border ui.Color) {
	preset, ok := themes.HighlightPresetByID(id)
	var c themes.ProseHighlightColors
	if ok {
		if dark {
			c = preset.Dark
		} else {
			c = preset.Light
		}
	} else {
		c = themes.DefaultHighlightColors(dark)
	}
	fill = themesToUIColor(c.Bg)
	border = themesToUIColor(c.Fg).Alpha(0.28)
	return fill, border
}

func inlineCodeSwatchVisual(id string, dark bool) (fill, border, dot ui.Color) {
	preset, ok := themes.InlineCodePresetByID(id)
	var c themes.ProseInlineCodeColors
	if ok {
		if dark {
			c = preset.Dark
		} else {
			c = preset.Light
		}
	} else {
		c = themes.DefaultInlineCodeColors(dark)
	}
	return themesToUIColor(c.Bg), themesToUIColor(c.Border), themesToUIColor(c.Fg)
}

func themesToUIColor(c themes.Color) ui.Color {
	return ui.Color{R: c.R, G: c.G, B: c.B, A: c.A}
}

func validOrFallbackHex(buf, fallback string) string {
	if norm, ok := appsettings.NormalizeHexColor(buf); ok {
		return norm
	}
	return fallback
}
