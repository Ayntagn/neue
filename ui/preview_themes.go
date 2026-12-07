package ui

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const systemPreviewThemeID = "system"

type documentPreviewTheme struct {
	ID, DisplayName                                   string
	BackgroundColor, BodyTextColor, HeadingColor      string
	LinkColor, LinkHoverColor                         string
	CodeBackgroundColor, CodeTextColor                string
	BlockquoteBorderColor, BlockquoteTextColor        string
	TableBorderColor, TableHeaderBackground           string
	BodyFontFamily, HeadingFontFamily, CodeFontFamily string
	BaseFontSize, ParagraphSpacing, HeadingSpacing    int
	LineHeight                                        float64
	editorFont                                        *documentEditorFont
	accentOverride                                    string
	fontSizeOverride                                  int
	maxWidthOverride                                  int
}

func (theme documentPreviewTheme) withEditorFont(preference string) documentPreviewTheme {
	font := resolveDocumentEditorFont(preference)
	theme.editorFont = font
	theme.BodyFontFamily, theme.HeadingFontFamily, theme.CodeFontFamily = font.cssFamily, font.cssFamily, font.cssFamily
	return theme
}

func (theme documentPreviewTheme) withPreviewOverrides(accent string, fontSize, maxWidth int) documentPreviewTheme {
	if hex, ok := normalizeHexColor(accent); ok {
		theme.accentOverride = hex
	} else {
		theme.accentOverride = ""
	}
	theme.fontSizeOverride = normalizedPreviewFontSize(fontSize)
	theme.maxWidthOverride = normalizedPreviewMaxWidth(maxWidth)
	return theme
}

// The palette data comes from re/ui/design-tokens.json (EV-UI-063).
//
//go:embed themes/preview.json
var previewThemeData []byte

var previewThemes = func() []documentPreviewTheme {
	var themes []documentPreviewTheme
	if err := json.Unmarshal(previewThemeData, &themes); err != nil {
		panic(err)
	}
	return themes
}()

func findPreviewTheme(id string) (documentPreviewTheme, bool) {
	for _, theme := range previewThemes {
		if theme.ID == id {
			return theme, true
		}
	}
	return documentPreviewTheme{}, false
}

func normalizedPreviewThemeID(id string) string {
	if id == "" || id == systemPreviewThemeID {
		return systemPreviewThemeID
	}
	if _, ok := findPreviewTheme(id); ok {
		return id
	}
	return "synthetic-editorial"
}

func (theme documentPreviewTheme) dark() bool {
	switch theme.ID {
	case "synthetic-editorial", "synthetic-editorial-black", "night", "plato":
		return true
	default:
		return false
	}
}

func (app *workspaceWindow) resolvePreviewTheme(id string) documentPreviewTheme {
	id = normalizedPreviewThemeID(id)
	if id == systemPreviewThemeID {
		switch app.appAppearance() {
		case appearanceBlackout:
			id = "synthetic-editorial-black"
		case appearancePLATO:
			id = "plato"
		case appearanceLight, appearanceStudioLight:
			id = "modern"
		case appearanceCyber, appearanceDark, appearanceStudioDark:
			id = "synthetic-editorial"
		default:
			id = "modern"
			if app.win != nil && !app.win.IsDestroyed() && mygo.Theme.IsDark() {
				id = "synthetic-editorial"
			}
		}
	}
	theme, _ := findPreviewTheme(id)
	if app != nil && app.preferences != nil {
		theme = theme.withPreviewOverrides(
			app.preferences.AccentColor,
			app.preferences.PreviewFontSize,
			app.preferences.PreviewMaxWidth,
		)
	}
	return theme
}

func (app *workspaceWindow) invalidatePreviewTheme() {
	if app == nil {
		return
	}
	for _, window := range app.documentWindows() {
		window.previewPane.theme = ""
	}
}

func (app *workspaceWindow) previewThemeSelection() string {
	if app.workspaceTab != nil && app.previewThemeID != "" {
		return app.previewThemeID
	}
	return normalizedPreviewThemeID(app.preferences.PreviewThemeID)
}

func (app *workspaceWindow) previewThemeLabel() string {
	if id := app.previewThemeSelection(); id != systemPreviewThemeID {
		return app.resolvePreviewTheme(id).DisplayName
	}
	return "System"
}

func (app *workspaceWindow) previewThemeButton(c *mygoui.Context) mygoui.Element {
	ink := c.Theme().TextMuted
	if app.blackout {
		ink = blackoutTitleInk
	}
	return chromeMenuControl(c, "Preview Theme", app.previewThemeMenu).Tooltip("Preview Theme · " + app.previewThemeLabel()).Children(func() {
		chromeIconColor(c, "swatchpalette", 20, ink)
	})
}

func (app *workspaceWindow) previewThemeMenu(m *mygoui.Menu) {
	current := app.previewThemeSelection()
	choose := func(id, label string, colorTheme documentPreviewTheme) {
		if m.Item(label).Icon(previewThemeMenuIcons()[colorTheme.ID]).Checked(current == id).Chosen() && !app.modalOpen {
			if app.draft != nil {
				app.previewThemeID = id
			}
			app.preferences.PreviewThemeID = id
			app.preferencesChanged()
		}
	}
	choose(systemPreviewThemeID, "System", app.resolvePreviewTheme(systemPreviewThemeID))
	for _, theme := range previewThemes {
		choose(theme.ID, theme.DisplayName, theme)
	}
	m.Separator()
	if m.Item("Custom Theme...").Icon(customPreviewThemeIcon()).Chosen() {
		app.settingsTab = "Themes"
		if app.settings != nil && !app.settings.IsDestroyed() {
			app.settings.Invalidate()
		}
		app.showSettings()
	}
}

var customPreviewThemeIcon = sync.OnceValue(func() mygoui.MenuIcon {
	if pngData := nativeMenuSymbol("plus.circle"); len(pngData) != 0 {
		if icon, err := mygo.NewMenuIcon(pngData, true); err == nil {
			return icon
		}
	}
	icon, _ := mygo.NewMenuIconSVG(chromeIconFallbacks["plus.circle"], true)
	return icon
})

var previewThemeMenuIcons = sync.OnceValue(func() map[string]mygoui.MenuIcon {
	icons := make(map[string]mygoui.MenuIcon, len(previewThemes))
	for _, theme := range previewThemes {
		fill := mygoui.Hex(theme.BackgroundColor)
		stroke := fill.Mix(mygoui.Hex(theme.BodyTextColor), 0.28)
		dot := image.NewNRGBA(image.Rect(0, 0, 32, 32))
		for y := range 32 {
			for x := range 32 {
				distance := math.Hypot(float64(x)-15.5, float64(y)-15.5)
				if distance >= 12.5 {
					continue
				}
				ink := fill.Mix(stroke, float32(min(1, max(0, distance-10))))
				alpha := uint8(math.Round(255 * min(1, 12.5-distance)))
				dot.SetNRGBA(x, y, color.NRGBA{R: ink.R, G: ink.G, B: ink.B, A: alpha})
			}
		}
		var pngData bytes.Buffer
		if png.Encode(&pngData, dot) == nil {
			if icon, err := mygo.NewMenuIcon(pngData.Bytes(), false); err == nil {
				icons[theme.ID] = icon
			}
		}
	}
	return icons
})

func (app *workspaceWindow) previewThemeSettings(c *mygoui.Context) {
	current := normalizedPreviewThemeID(app.preferences.PreviewThemeID)
	tr := app.tr
	mygoui.Column(c).FillWidth().Gap(20).Children(func() {
		app.settingsSection(c, tr("App Appearance", "应用外观"), "paintpalette", func() {
			app.settingsCard(c).Gap(7).Children(func() {
				app.appearanceChoices(c)
				mygoui.Text(c, tr("System follows macOS Light/Dark using Studio Light (warm paper) and Studio Dark (warm charcoal). "+
					"Cyber, Blackout, PLATO, System Light, and System Dark remain available. "+
					"Document themes (Preview / PDF) are independent of this setting.",
					"跟随系统会自动使用 Studio 浅色（暖纸白）和 Studio 深色（暖炭灰）匹配 macOS 外观。"+
						"同时保留 Cyber、Blackout、PLATO、系统浅色与系统深色主题。文档预览和 PDF 主题可单独设置。")).
					FontSize(11).TextColor(c.Theme().TextMuted)
			})
		})
		app.settingsSection(c, tr("Preview Theme", "预览主题"), "doc.richtext", func() {
			app.settingsCard(c).Gap(10).Children(func() {
				app.previewThemeGrid(c, current)
			})
		})
		app.settingsSection(c, tr("Live Preview", "实时预览"), "eye", func() {
			app.settingsCard(c).Children(func() {
				app.previewThemeSample(c, app.resolvePreviewTheme(current))
			})
		})
		app.settingsSection(c, tr("Sidebar Appearance", "侧栏外观"), "sidebar.left", func() {
			app.settingsCard(c).Padding(8, 16).Children(func() {
				app.settingsSwitch(c, tr("Color Tags by Category", "按类别为标签着色"), tr("Give each tag a hue based on its name", "根据标签名称分配颜色"),
					"paintpalette.fill", 48, &app.preferences.TagsColoredByHash)
				app.settingsSwitch(c, tr("Color Graph by Tag", "按标签为图谱着色"), tr("Tint knowledge-graph nodes by their primary tag", "按主要标签为知识图谱节点着色"),
					"point.3.connected.trianglepath.dotted", 48, &app.preferences.GraphColorNodesByTag)
			})
		})
		app.calloutStyleSettings(c)
		app.customStylesheetSettings(c)
		app.appearancePresetSettings(c)
		app.accentColorSettings(c)
		app.windowMaterialChromeSettings(c)
		app.previewTypographySettings(c)
	})
}

func (app *workspaceWindow) appearancePresetSettings(c *mygoui.Context) {
	tr := app.tr
	colors := c.Theme()
	accent := colors.Accent
	if app.blackout && !c.Preferences().HighContrast && app.preferences.AccentColor == "" {
		accent = blackoutSettingsAccent
	}
	draft := mygoui.Local(c.Root(), "appearance preset name draft", func() string { return "" })
	app.settingsSection(c, tr("One-Click Presets", "一键预设"), "sparkles", func() {
		app.settingsCard(c).Gap(10).Children(func() {
			mygoui.Row(c.Key("built-in presets")).FillWidth().Wrap().Gap(8).Children(func() {
				for _, preset := range builtInAppearancePresets {
					p := preset
					label := app.appearancePresetDisplayName(p.Name)
					active := app.matchesAppearancePreset(p)
					btn := mygoui.ButtonBase(c.Key("preset:"+p.Name)).Height(32).Padding(0, 12).Gap(7).
						AlignItems(mygoui.Center).Radius(7).Label(label).AccessSelected(active).
						Border(1, colors.Border).Background(colors.Background).OnClick(func() {
						app.applyAppearancePreset(p)
					})
					if active {
						btn.Background(accent.Alpha(0.14)).Border(1.5, accent)
					} else if btn.Hovered() {
						btn.Background(colors.SurfaceHover)
					}
					btn.Children(func() {
						dotColor := colors.TextMuted
						if hex, ok := normalizeHexColor(p.AccentColor); ok {
							dotColor = mygoui.Hex(hex)
						} else if p.Appearance == appearanceBlackout {
							dotColor = mygoui.RGB(20, 20, 24)
						}
						mygoui.Box(c).Size(9, 9).Radius(4.5).Shrink(0).Background(dotColor).Border(1, colors.Border).Role(mygoui.RoleNone)
						mygoui.Text(c, label).FontSize(12).FontWeight(600).SingleLine().Role(mygoui.RoleNone)
					})
				}
			})
			if len(app.preferences.AppearancePresets) > 0 {
				mygoui.Row(c.Key("custom presets")).FillWidth().Wrap().Gap(8).Children(func() {
					for _, preset := range app.preferences.AppearancePresets {
						p := preset
						active := app.matchesAppearancePreset(p)
						chip := mygoui.Row(c.Key("custom-preset:"+p.Name)).Height(30).AlignItems(mygoui.Center).
							Radius(7).Border(1, colors.Border).Background(colors.Background)
						if active {
							chip.Background(accent.Alpha(0.14)).Border(1.5, accent)
						}
						chip.Children(func() {
							applyBtn := mygoui.ButtonBase(c.Key("apply:"+p.Name)).Height(28).Padding(0, 10).Gap(6).
								AlignItems(mygoui.Center).Label(p.Name).AccessSelected(active).OnClick(func() {
								app.applyAppearancePreset(p)
							})
							applyBtn.Children(func() {
								if hex, ok := normalizeHexColor(p.AccentColor); ok {
									mygoui.Box(c).Size(8, 8).Radius(4).Shrink(0).Background(mygoui.Hex(hex)).Role(mygoui.RoleNone)
								}
								mygoui.Text(c, p.Name).FontSize(12).FontWeight(600).SingleLine().Role(mygoui.RoleNone)
							})
							delLabel := fmt.Sprintf(tr("Delete preset %s", "删除预设 %s"), p.Name)
							mygoui.ButtonBase(c.Key("delete:"+p.Name)).Size(24, 28).Center().Label(delLabel).Tooltip(delLabel).
								OnClick(func() { app.deleteAppearancePreset(p.Name) }).Children(func() {
								chromeIconColor(c, "xmark", 10, colors.TextMuted)
							})
						})
					}
				})
			}
			savePreset := func() {
				if app.saveCurrentAppearancePreset(*draft) {
					*draft = ""
				}
			}
			mygoui.Row(c.Key("save current preset")).FillWidth().AlignItems(mygoui.Center).Gap(8).Children(func() {
				mygoui.TextInputBase(c.Key("preset name input"), draft).Grow(1).MinWidth(140).Height(28).
					Padding(0, 10).FontSize(12).Radius(6).Background(colors.Background).Border(1, colors.Border).
					Label(tr("Preset Name", "预设名称")).Placeholder(tr("Save current setup as preset…", "将当前外观保存为预设…")).
					OnSubmit(savePreset)
				mygoui.Button(c, tr("Save Current…", "保存当前…")).Height(28).Shrink(0).KeepFocus().
					Disabled(strings.TrimSpace(*draft) == "").OnClick(savePreset)
			})
		})
	})
}

func (app *workspaceWindow) accentColorSettings(c *mygoui.Context) {
	tr := app.tr
	colors := c.Theme()
	currentHex, _ := normalizeHexColor(app.preferences.AccentColor)
	type accentDraft struct {
		text, synced string
		invalid      bool
	}
	draft := mygoui.Local(c.Root(), "accent hex draft", func() accentDraft {
		return accentDraft{text: currentHex, synced: currentHex}
	})
	if draft.synced != currentHex {
		draft.text, draft.synced, draft.invalid = currentHex, currentHex, false
	}
	setAccent := func(hex string) {
		app.preferences.AccentColor = hex
		app.invalidatePreviewTheme()
		app.preferencesChanged()
	}
	app.settingsSection(c, tr("Accent Color", "强调色"), "paintbrush", func() {
		app.settingsCard(c).Gap(12).Children(func() {
			mygoui.Row(c.Key("accent swatches")).FillWidth().Wrap().Gap(8).Children(func() {
				for _, preset := range accentColorPresets {
					p := preset
					label := tr(p.name, p.zhName)
					selected := currentHex == p.hex
					pill := mygoui.ButtonBase(c.Key("accent:"+p.name)).Height(30).Padding(0, 10).Gap(7).
						AlignItems(mygoui.Center).Radius(15).Label(label).Tooltip(label).AccessSelected(selected).
						Border(1, colors.Border).Background(colors.Background).OnClick(func() {
						setAccent(p.hex)
					})
					if selected {
						ring := colors.Accent
						if p.hex != "" {
							ring = mygoui.Hex(p.hex)
						}
						pill.Border(2, ring).Background(ring.Alpha(0.14))
					} else if pill.Hovered() {
						pill.Background(colors.SurfaceHover)
					}
					pill.Children(func() {
						swatch := mygoui.Box(c).Size(14, 14).Radius(7).Shrink(0).Role(mygoui.RoleNone)
						if p.hex == "" {
							swatch.Background(colors.SurfaceHover).Border(1, colors.TextMuted)
						} else {
							swatch.Background(mygoui.Hex(p.hex)).Border(1, colors.Border)
						}
						mygoui.Text(c, label).FontSize(12).FontWeight(500).SingleLine().Role(mygoui.RoleNone)
					})
				}
			})
			applyCustom := func() {
				trimmed := strings.TrimSpace(draft.text)
				if trimmed == "" {
					draft.invalid = false
					setAccent("")
					return
				}
				if normalized, ok := normalizeHexColor(trimmed); ok {
					draft.text, draft.synced, draft.invalid = normalized, normalized, false
					setAccent(normalized)
				} else {
					draft.invalid = true
				}
			}
			mygoui.Row(c.Key("custom accent hex")).FillWidth().AlignItems(mygoui.Center).Gap(8).Children(func() {
				mygoui.Text(c, tr("Custom Hex", "自定义色值")).FontSize(12).FontWeight(600).Shrink(0)
				mygoui.TextInputBase(c.Key("custom accent input"), &draft.text).Width(120).Height(28).
					Padding(0, 8).Font("monospace").FontSize(12).Radius(6).Background(colors.Background).
					Border(1, colors.Border).Label(tr("Custom Accent Hex", "自定义强调色")).Placeholder("#3B82F6").
					OnChange(func() { draft.invalid = false }).OnSubmit(applyCustom)
				mygoui.Button(c, tr("Apply", "应用")).Height(28).Shrink(0).KeepFocus().OnClick(applyCustom)
				mygoui.Button(c, tr("Reset", "重置")).Height(28).Shrink(0).KeepFocus().
					Disabled(currentHex == "").OnClick(func() {
					draft.text, draft.synced, draft.invalid = "", "", false
					setAccent("")
				})
				if draft.invalid {
					mygoui.Text(c, tr("Use 6-digit hex (e.g. #3B82F6)", "请输入 6 位十六进制色值（如 #3B82F6）")).
						FontSize(11).TextColor(colors.Danger).Role(mygoui.RoleAlert)
				}
			})
		})
	})
}

func (app *workspaceWindow) windowMaterialChromeSettings(c *mygoui.Context) {
	p := app.preferences
	tr := app.tr
	materials := []string{windowMaterialSolid, windowMaterialFrosted, windowMaterialLiquidGlass, windowMaterialClearGlass}
	materialLabels := []string{tr("Solid", "纯色"), tr("Frosted", "磨砂"), tr("Liquid Glass", "液态玻璃"), tr("Clear Glass", "透明玻璃")}
	materialIndex := 1
	currentMaterial := normalizedWindowMaterial(p.WindowMaterial)
	for i, m := range materials {
		if m == currentMaterial {
			materialIndex = i
			break
		}
	}
	densities := []string{uiDensityCompact, uiDensityComfortable, uiDensitySpacious}
	densityLabels := []string{tr("Compact", "紧凑"), tr("Comfortable", "舒适"), tr("Spacious", "宽松")}
	densityIndex := 1
	currentDensity := normalizedUIDensity(p.UIDensity)
	for i, d := range densities {
		if d == currentDensity {
			densityIndex = i
			break
		}
	}
	app.settingsSection(c, tr("Window Material & Chrome", "窗口材质与界面"), "square.3.layers.3d", func() {
		app.settingsCard(c).Padding(10, 16).Gap(4).Children(func() {
			settingsRow(c, tr("Window Material", "窗口材质"), tr("Control background vibrancy and glass translucency", "控制窗口背景毛玻璃与透明质感"), "square.3.layers.3d", 52, func() {
				app.settingsSegments(c, tr("Window Material", "窗口材质"), materialLabels, 336, materialIndex, func(value int) {
					p.WindowMaterial = materials[value]
					app.syncWindowVibrancy()
					app.preferencesChanged()
				})
			})
			settingsRow(c, tr("UI Density", "界面密度"), tr("Adjust spacing across controls and panels", "调整控件与面板的紧凑程度"), "slider.horizontal.3", 52, func() {
				app.settingsSegments(c, tr("UI Density", "界面密度"), densityLabels, 252, densityIndex, func(value int) {
					p.UIDensity = densities[value]
					app.preferencesChanged()
				})
			})
			app.settingsSwitch(c, tr("Show Formatting Toolbar", "显示格式工具栏"),
				tr("Keep Markdown formatting buttons visible above the editor", "在编辑器上方常驻显示 Markdown 格式工具栏"),
				"bold", 48, &p.ShowFormatToolbar)
			app.settingsSwitch(c, tr("Hide Status Bar", "隐藏状态栏"),
				tr("Hide the bottom document status bar", "隐藏底部的文档状态栏"),
				"rectangle.grid.1x2", 48, &p.HideStatusBar)
			app.settingsSwitch(c, tr("Compact Tab Bar", "紧凑标签栏"),
				tr("Use a slimmer document tab bar", "使用更窄的文档标签栏以节省空间"),
				"rectangle.split.2x1", 48, &p.CompactTabBar)
		})
	})
}

func (app *workspaceWindow) previewTypographySettings(c *mygoui.Context) {
	p := app.preferences
	tr := app.tr
	fontSizeLabel := tr("Theme Default", "主题默认")
	if p.PreviewFontSize > 0 {
		fontSizeLabel = fmt.Sprintf("%d px", normalizedPreviewFontSize(p.PreviewFontSize))
	}
	widths := []int{0, 680, 800, 960, -1}
	widthLabels := []string{tr("Default", "默认"), "680px", "800px", "960px", tr("Full", "全宽")}
	widthIndex := 0
	currentWidth := normalizedPreviewMaxWidth(p.PreviewMaxWidth)
	for i, w := range widths {
		if w == currentWidth {
			widthIndex = i
			break
		}
	}
	app.settingsSection(c, tr("Reading & Preview Typography", "阅读与预览排版"), "textformat.size", func() {
		app.settingsCard(c).Padding(10, 16).Gap(4).Children(func() {
			settingsMenuRowWithDetail(c, tr("Preview Font Size", "预览字号"), fontSizeLabel,
				tr("Override the preview theme base text size", "覆盖预览主题的默认正文字号"), "textformat.size", func(menu *mygoui.Menu) {
					if menu.Item(tr("Theme Default", "主题默认")).Checked(p.PreviewFontSize == 0).Chosen() {
						p.PreviewFontSize = 0
						app.invalidatePreviewTheme()
						app.preferencesChanged()
					}
					menu.Separator()
					for _, size := range []int{13, 14, 15, 16, 17, 18, 20, 22} {
						s := size
						if menu.Item(fmt.Sprintf("%d px", s)).Checked(p.PreviewFontSize == s).Chosen() {
							p.PreviewFontSize = s
							app.invalidatePreviewTheme()
							app.preferencesChanged()
						}
					}
				})
			settingsRow(c, tr("Preview Width", "预览宽度"), tr("Maximum reading column width in Markdown preview", "Markdown 预览正文的最大阅读宽度"), "rectangle.landscape", 52, func() {
				app.settingsSegments(c, tr("Preview Width", "预览宽度"), widthLabels, 320, widthIndex, func(value int) {
					p.PreviewMaxWidth = widths[value]
					app.invalidatePreviewTheme()
					app.preferencesChanged()
				})
			})
		})
	})
}

func (app *workspaceWindow) previewThemeGrid(c *mygoui.Context, current string) {
	columns := 3
	width, _ := c.Size()
	if width < 700 {
		columns = 2
	}
	for first := 0; first <= len(previewThemes); first += columns {
		mygoui.Row(c.Key(fmt.Sprint(first))).FillWidth().Gap(6).Children(func() {
			for index := first; index < first+columns; index++ {
				if index > len(previewThemes) {
					mygoui.Spacer(c).Basis(0).Grow(1)
					continue
				}
				id, label, theme := systemPreviewThemeID, app.tr("System", "系统"), app.resolvePreviewTheme(systemPreviewThemeID)
				if index > 0 {
					theme = previewThemes[index-1]
					id, label = theme.ID, theme.DisplayName
				}
				app.previewThemeCard(c, id, label, theme, current == id)
			}
		})
	}
}

func (app *workspaceWindow) previewThemeSample(c *mygoui.Context, theme documentPreviewTheme) {
	tr := app.tr
	mygoui.Column(c).FillWidth().MinHeight(136).Padding(16).Gap(7).Radius(8).
		Border(1, mygoui.Hex(theme.TableBorderColor)).Background(mygoui.Hex(theme.BackgroundColor)).
		Children(func() {
			mygoui.Text(c, tr("Heading", "标题")).FontSize(13).Bold().TextColor(mygoui.Hex(theme.HeadingColor))
			sample := tr("Body text with **bold** and *italic* formatting.", "正文可以使用 **粗体** 和 *斜体*。")
			style := theme.markdownTheme(100, 0)
			theme.colorPreviewEmphasis(c, style)
			markdown.View(c, sample, &markdown.Options{Theme: style})
			linkColor := theme.LinkColor
			if hex, ok := normalizeHexColor(theme.accentOverride); ok {
				linkColor = hex
			}
			mygoui.Text(c, tr("Link text", "链接文字")).FontSize(13).TextColor(mygoui.Hex(linkColor))
			mygoui.Row(c).Children(func() {
				mygoui.Text(c, tr("Code block", "代码块")).Font("monospace").FontSize(12).Padding(7, 8).Radius(5).
					TextColor(mygoui.Hex(theme.CodeTextColor)).Background(mygoui.Hex(theme.CodeBackgroundColor))
			})
		})
}

func (app *workspaceWindow) previewThemeCard(c *mygoui.Context, id, label string, theme documentPreviewTheme, selected bool) {
	kind, help := app.tr("Light", "浅色"), app.tr("Light preview theme", "浅色预览主题")
	if theme.dark() {
		kind, help = app.tr("Dark", "深色"), app.tr("Dark preview theme", "深色预览主题")
	}
	colors := c.Theme()
	accent := colors.Accent
	if app.blackout && !c.Preferences().HighContrast && app.preferences.AccentColor == "" {
		accent = blackoutSettingsAccent
	}
	card := mygoui.ButtonBase(c.Key(id)).Basis(0).Grow(1).MinWidth(0).Height(54).
		Padding(0, 10).Gap(10).AlignItems(mygoui.Center).Justify(mygoui.Start).Radius(8).
		Label(label).Tooltip(help).AccessSelected(selected).OnClick(func() {
		app.preferences.PreviewThemeID = id
		app.preferencesChanged()
	})
	if selected {
		card.Background(accent.Alpha(0.14)).Border(2, accent)
	} else if card.Hovered() {
		card.Background(colors.SurfaceHover)
	}
	card.Children(func() {
		mygoui.Box(c).Size(32, 32).Shrink(0).Center().Radius(6).
			Border(1, mygoui.Hex(theme.TableBorderColor)).Background(mygoui.Hex(theme.BackgroundColor)).
			Role(mygoui.RoleNone).Children(func() {
			mygoui.Text(c, "Aa").FontSize(12).Bold().TextColor(mygoui.Hex(theme.BodyTextColor)).Role(mygoui.RoleNone)
		})
		mygoui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			mygoui.Text(c, label).FontSize(12).FontWeight(600).SingleLine().Ellipsis("…").Role(mygoui.RoleNone)
			mygoui.Text(c, kind).FontSize(10).TextColor(colors.TextMuted).Role(mygoui.RoleNone)
		})
		if selected {
			chromeIconColor(c, "checkmark.circle.fill", 13, accent).Shrink(0)
		}
	})
}

func (theme documentPreviewTheme) markdownTheme(zoom int, spacing float64) *markdown.Theme {
	if spacing <= 0 {
		spacing = theme.LineHeight
	}
	codeBackground := mygoui.Hex(theme.CodeBackgroundColor)
	fontSize := float32(theme.BaseFontSize) * 4 / 3 * float32(zoom) / 100
	if theme.fontSizeOverride > 0 {
		fontSize = float32(normalizedPreviewFontSize(theme.fontSizeOverride)) * float32(zoom) / 100
	}
	linkColor := mygoui.Hex(theme.LinkColor)
	quoteBar := mygoui.Hex(theme.BlockquoteBorderColor)
	if hex, ok := normalizeHexColor(theme.accentOverride); ok {
		override := mygoui.Hex(hex)
		linkColor = override
		quoteBar = override
	}
	style := &markdown.Theme{
		FontSize:   fontSize,
		LineHeight: float32(spacing), Text: mygoui.Hex(theme.BodyTextColor), Link: linkColor,
		Code: mygoui.Hex(theme.CodeTextColor), CodeBackground: codeBackground, CodeBlockBackground: codeBackground,
		QuoteBar: quoteBar, QuoteText: mygoui.Hex(theme.BlockquoteTextColor),
		TableBorder: mygoui.Hex(theme.TableBorderColor), TableHeader: mygoui.Hex(theme.TableHeaderBackground),
	}
	if theme.editorFont != nil {
		theme.editorFont.applyNative(style)
	} else if font, _, _ := strings.Cut(theme.BodyFontFamily, ","); !strings.HasPrefix(font, "-") {
		style.Font = strings.Trim(font, `"' `)
	}
	for i := range style.Headings {
		style.Headings[i].Color = mygoui.Hex(theme.HeadingColor)
	}
	return style
}

func (font *documentEditorFont) applyNative(style *markdown.Theme) {
	style.Font, style.CodeFont = font.nativeFamily, font.nativeFamily
}

func (theme documentPreviewTheme) colorPreviewEmphasis(c *mygoui.Context, style *markdown.Theme) {
	if !c.Preferences().HighContrast {
		italic, bold := theme.emphasisColors()
		style.EmphasisItalic, style.EmphasisBold = mygoui.Hex(italic), mygoui.Hex(bold)
	}
}
