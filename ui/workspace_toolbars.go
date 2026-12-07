package ui

import (
	"fmt"
	"math"

	"github.com/egoist/mygo/plugins/sfsymbols"
	mygoui "github.com/egoist/mygo/ui"
)

var (
	blackoutToolbarGlyphInk = mygoui.RGB(138, 141, 169)
	blackoutToolbarMenuInk  = mygoui.RGB(222, 222, 222)
)

func (app *workspaceWindow) paneTools(c *mygoui.Context, key, label string, inset float32, build func()) mygoui.Element {
	surface := c.Theme().Surface
	if app.blackout {
		surface = c.Theme().Background
	}
	return mygoui.Toolbar(c.Key(key), build).Height(documentBarHeight).Shrink(0).
		FillWidth().Padding(0, inset).Gap(0).AlignItems(mygoui.Center).
		Background(surface).Label(label)
}

func paneAction(enabled bool, action func()) func() {
	if enabled {
		return action
	}
	return nil
}

func (app *workspaceWindow) toggleFormatToolbar() {
	if app.modalOpen {
		return
	}
	app.preferences.ShowFormatToolbar = !app.preferences.ShowFormatToolbar
	app.preferencesChanged()
}

func (app *workspaceWindow) toggleStatusBar() {
	if app.modalOpen {
		return
	}
	app.preferences.HideStatusBar = !app.preferences.HideStatusBar
	app.preferencesChanged()
}

func (app *workspaceWindow) stepPreviewZoom(delta int) {
	if app.modalOpen || app.draft == nil {
		return
	}
	target := normalizedPreviewZoom(app.previewZoom) + delta
	target = min(previewZoomMax, max(previewZoomMin, target))
	app.setPreviewZoom(target)
}

func (app *workspaceWindow) vaultConsolidatedMenu(m *mygoui.Menu) {
	if m.Item("New Folder…").Disabled(app.vault == nil).Chosen() {
		app.createFolder(".", false)
	}
	if m.Item("New Drawing").Disabled(app.vault == nil).Chosen() {
		app.newDrawing()
	}
	m.Separator()
	m.Submenu("Vault", app.vaultGearMenu)
	m.Separator()
	if m.Item("Rescan vault").Disabled(app.vault == nil).Chosen() {
		app.refreshVault()
	}
	label := "Generate vault stats"
	if app.hasVaultStats() {
		label = "Regenerate vault stats"
	}
	if m.Item(label).Disabled(app.vault == nil || app.vaultStatsBuilding).Chosen() {
		app.generateVaultStats()
	}
	m.Submenu("File Order", app.vaultFileOrderMenu).Disabled(app.vault == nil)
	m.Separator()
	if m.Item("Vault syntax guide").Chosen() {
		app.vaultGuideOpen = true
	}
}

// EV-UI-009: the Vault row has a leading group and a right-aligned group.
func (app *workspaceWindow) vaultToolbar(c *mygoui.Context) {
	if app.showingProperties() {
		app.paneTools(c, "properties-tools", "Vault tabs", 12, func() { app.vaultTabs(c, true) }).
			Padding(4, 12, 0).Background(mygoui.Transparent).
			BorderWidth(0, 0, 1, 0).BorderColor(app.propertyDivider(c))
		return
	}
	bar := app.paneTools(c, "vault-tools", "Vault tools", 16, func() {
		app.vaultTabs(c, false)
		mygoui.Spacer(c)
		ink, menuInk := c.Theme().Text, c.Theme().Text
		if app.blackout && !c.Preferences().HighContrast {
			// EV-UI-265: the enabled buttons and menu icons use different Blackout colors.
			ink, menuInk = blackoutToolbarGlyphInk, blackoutToolbarMenuInk
		}
		chromeButtonIcon(c, "plus.square", "Add", paneAction(!app.modalOpen, app.addVaultNote), 16, ink, "New Note").
			Size(26, 22).MarginEnd(4)
		chromeMenuControl(c, "More", app.vaultConsolidatedMenu).Size(24, 22).MarginEnd(4).
			Tooltip("Vault actions").Disabled(app.modalOpen).
			Children(func() { chromeIconColor(c, "ellipsis", 17, menuInk) })
		chromeButtonIcon(c, "xmark", "Close", paneAction(!app.modalOpen, func() {
			app.setVaultPanelVisible(false)
		}), 16.5, ink).Size(26, 22).Tooltip("Close Vault sidebar")
	})
	if app.blackout {
		bar.Background(mygoui.Transparent)
	} else {
		bar.Background(workspaceChromeSurface(c))
	}
	app.drawVaultGuide(c, bar)
}

func (app *workspaceWindow) showingProperties() bool {
	return app.inspectorVisible && app.inspectorTab == inspectorProperties && app.draft != nil && app.drawing == nil && app.permitsActiveDocument()
}

func (app *workspaceWindow) vaultTabs(c *mygoui.Context, labeled bool) {
	for i, tab := range [...]struct {
		label, icon     string
		width, expanded float32
		action          func()
	}{
		{"Files", "folder", 31.5, 60.5, app.openFilesSidebar},
		{"AI", "sparkles", 28, 43, paneAction(app.drawing == nil, app.openAIWorkspace)},
		{"Properties", "list.bullet.rectangle", 32, 92, paneAction(app.draft != nil && app.permitsActiveDocument(), func() {
			app.vaultGuideOpen = false
			app.sidebarTab = workspacePropertiesTab
			app.leaveVaultFiles()
		})},
	} {
		selected := i == 0 && !labeled && !app.showingAI() || i == 1 && app.showingAI() || i == 2 && labeled
		width := tab.width
		if labeled {
			width = tab.expanded
		}
		control := mygoui.ButtonBase(c.Key(tab.label)).Label(tab.label).Tooltip(tab.label).
			Size(width, 22).Radius(6).Gap(5).Center().Shrink(0).
			AccessSelected(selected).Disabled(tab.action == nil || app.modalOpen)
		ink := c.Theme().Text
		if selected {
			ink = c.Theme().Accent
			control.Background(c.Theme().SurfacePressed)
			if app.blackout {
				ink = blackoutTitleAccent
				control.Background(mygoui.Hex("#151f2b"))
			}
		}
		if tab.action != nil {
			control.OnClick(tab.action)
		}
		control.Children(func() {
			size := float32(15)
			if labeled {
				size = 12
			}
			chromeIconColor(c, tab.icon, size, ink)
			if labeled {
				mygoui.Text(c, tab.label).FontSize(11).FontWeight(600).TextColor(ink).Role(mygoui.RoleNone)
			}
		})
	}
}

// Top 38pt formatToolbar is replaced by the Floating Bottom-Center Writing Dock.
func (app *workspaceWindow) formatToolbar(_ *mygoui.Context) {}

// EV-UI-204/206/210/220: the view toggles keep focus in the editor. In Blackout,
// hover brightens the symbol and selection adds an accent surface.
func (app *workspaceWindow) editorViewToggle(c *mygoui.Context, symbol, label string, action func(), checked bool) mygoui.Element {
	verb := "Show"
	if checked {
		verb = "Hide"
	}
	help := verb + " line numbers"
	if symbol == "list.bullet.indent" {
		help = verb + " outline (" + commandPaletteShortcut("⌘⇧O") + ")"
	}
	button := chromeControl(c, label, action == nil, help).KeepFocus().Checked(checked)
	if action != nil {
		button.OnClick(action)
	}
	if !app.blackout || c.Preferences().HighContrast || action == nil {
		return button.Children(func() {
			sfsymbols.Symbol(c, symbol).Size(chromeIconSize).Natural().Color(c.Theme().Text).
				Fallback(editorViewToggleFallbacks[symbol]).Role(mygoui.RoleNone)
		})
	}
	ink := blackoutToolbarGlyphInk
	if checked {
		ink = mygoui.RGB(169, 199, 255)
		button.Radius(4.5).Background(mygoui.RGB(25, 32, 43))
	} else if paneToolbarFeedback(button) {
		ink = blackoutToolbarHoverInk
	}
	return button.Children(func() {
		editorViewToggleSymbol(c, symbol, ink)
	})
}

func editorViewSymbol(c *mygoui.Context, symbol string, ink mygoui.Color) sfsymbols.SymbolElement {
	// Fit MyGo's SF Symbol rendering to the measured Blackout glyph boxes.
	size, weight := float32(18), sfsymbols.Regular
	if symbol == "xmark" {
		size, weight = 16, sfsymbols.Medium
	}
	glyph := sfsymbols.Symbol(c, symbol).Size(size).Natural().Weight(weight).Color(ink).Fallback(chromeIconFallbacks[symbol])
	glyph.Role(mygoui.RoleNone)
	return glyph
}

// The two toolbar fallbacks retain the stepped bullets and all three numbers.
var editorViewToggleFallbacks = map[string]*mygoui.SVG{
	"list.bullet.indent": editorViewToggleFallback("editor-outline"),
	"list.number":        editorViewToggleFallback("editor-line-numbers"),
}

func editorViewToggleFallback(name string) *mygoui.SVG {
	data, err := chromeIconFiles.ReadFile("chrome_icons/" + name + ".svg")
	if err != nil {
		panic(err)
	}
	return mygoui.MustParseSVG(data)
}

func editorViewToggleSymbol(c *mygoui.Context, symbol string, ink mygoui.Color) {
	slot, size, weight := float32(18), float32(18), sfsymbols.Medium
	numbered := symbol == "list.number"
	if numbered {
		slot, size, weight = 16.5, 16, sfsymbols.Semibold
	}
	mygoui.Box(c).Size(slot, slot).Shrink(0).Role(mygoui.RoleNone).Draw(func(p *mygoui.Painter, r mygoui.Rect) {
		// These bitmap sizes and weights fit MyGo's raster output to the native glyphs.
		pixels := int(math.Ceil(float64(size * 2 * max(1, p.Scale()))))
		if glyph, ok := sfsymbols.Image(symbol, pixels, ink, sfsymbols.Options{Natural: true, Weight: weight}); ok {
			if numbered {
				left := r.X + (r.W-size)/2
				top := r.Y + (r.H-size)/2 + 0.5
				// The number glyph lands on a whole-point X even when Outline shifts the toolbar by a half point.
				r = mygoui.Rect{X: float32(math.Floor(float64(left))), Y: top, W: size, H: size}
			}
			p.Image(glyph, r, mygoui.Contain)
		} else if fallback := editorViewToggleFallbacks[symbol]; fallback != nil {
			p.Icon(fallback, r, ink)
		}
	})
}

// Blackout source menus use a single glyph in the compact slot.
func (app *workspaceWindow) sourceToolbarMenu(c *mygoui.Context, symbol, label string, size float32, ink mygoui.Color, build func(*mygoui.Menu)) mygoui.Element {
	if !app.blackout || c.Preferences().HighContrast {
		return chromeMenu(c, symbol, label, build)
	}
	return chromeMenuControl(c, label, build).Children(func() {
		if label == "AA" {
			mygoui.Text(c, "AA").FontSize(11).FontWeight(600).TextColor(ink).SingleLine().Role(mygoui.RoleNone)
		} else {
			chromeIconColor(c, symbol, size, ink)
		}
	})
}

func (app *workspaceWindow) sourceFormattingMenu(m *mygoui.Menu) {
	for _, command := range formattingCommands {
		if command.label == insertTableLabel {
			if m.Item(command.label).Chosen() {
				app.tableGrid = workspaceTableGrid{open: true, focus: true}
			}
			continue
		}
		item := m.Item(command.label).Disabled(command.format == "")
		if command.key != mygoui.KeyUnknown {
			item.Shortcut(mygoui.Cmd, command.key)
		}
		if item.Chosen() {
			app.applyFormatting(command.format)
		}
	}
}

func (app *workspaceWindow) paneInsertMenus(c *mygoui.Context, trailing float32, canEdit bool) {
	app.sourceToolbarMenu(c, "plus", "Add", 17.5, blackoutToolbarMenuInk, app.insertMenu).Size(22, 16).Disabled(!canEdit)
	app.sourceToolbarMenu(c, "exclamationmark.bubble", "Alert", 17.5, blackoutToolbarMenuInk, app.calloutMenu).Size(25, 18).
		MarginEnd(trailing + 2).Disabled(!app.sourceEditing() && (app.displayedMode() != wysiwygMode || !app.wys.editable(app)))
}

func (app *workspaceWindow) paneFormatButtons(c *mygoui.Context, apply func(markdownFormat) bool, canInsertTable bool) {
	for _, command := range formattingCommands {
		key := c.Key(command.symbol)
		if command.label == insertTableLabel {
			app.tableGridButton(key, command.symbol, canInsertTable).Size(26, 22).MarginEnd(2)
			continue
		}
		action := paneAction(apply != nil && command.format != "", func() { apply(command.format) })
		button := chromeButton(key, command.symbol, command.label, action).Size(26, 22).MarginEnd(2)
		if command.format == highlightFormat && app.displayedMode() == wysiwygMode {
			button.KeepFocus()
		}
	}
}

// EV-UI-049 / EV-UI-235: the scissors reveal the shade without an active fill.
func (app *workspaceWindow) paneSnippetsButton(c *mygoui.Context) {
	button := chromeControl(c, "Snippets", app.modalOpen, "Toggle Snippets").
		AccessSelected(app.snippets.open).OnClick(app.toggleSnippets)
	ink := c.Theme().Text
	if !c.Preferences().HighContrast {
		switch app.appAppearance() {
		case appearanceBlackout:
			ink = blackoutToolbarGlyphInk
			if paneToolbarFeedback(button) {
				ink = blackoutToolbarHoverInk
			}
		case appearanceCyber:
			ink = mygoui.Hex("#8a8da8")
			if button.Hovered() {
				ink = mygoui.Hex("#e8e9f3")
			}
		case appearancePLATO:
			ink = mygoui.Hex("#8f6d40")
			if button.Hovered() {
				ink = mygoui.Hex("#ffd9a0")
			}
		default:
			if !button.Hovered() {
				ink = c.Theme().TextMuted
			}
		}
	}
	button.Children(func() {
		sfsymbols.Symbol(c, "scissors").Size(18).Natural().Weight(sfsymbols.Medium).Color(ink).
			Fallback(chromeIconFallbacks["scissors"]).Role(mygoui.RoleNone)
	})
}

func (app *workspaceWindow) paneEditorEnd(c *mygoui.Context, find func()) {
	mygoui.Spacer(c)
	chromeButtonIcon(c, "sparkles", "Sparkle", paneAction(app.canOpenQuickActions(), app.openQuickActions), 17, c.Theme().Text).
		Size(26, 22).MarginEnd(1).KeepFocus().Tooltip("AI Quick Actions")
	var presentationMenu func(*mygoui.Menu)
	if app.canPresent() {
		presentationMenu = app.presentationMenu
	}
	chromeMenuControl(c, "Slideshow", presentationMenu).Size(26, 16).MarginEnd(1).
		Children(func() { chromeIcon(c, "play.rectangle.fill", 17.5) })
	search := chromeControl(c, "Search", find == nil).Size(26, 22).MarginEnd(2).
		KeyShortcuts(mygoui.Cmd, mygoui.KeyF).OnClick(find)
	ink := c.Theme().Text
	if app.blackout && find != nil && !c.Preferences().HighContrast {
		ink = blackoutToolbarGlyphInk
		if paneToolbarFeedback(search) {
			ink = blackoutToolbarHoverInk
		}
	}
	search.Children(func() { chromeIconColor(c, "magnifyingglass", 16.5, ink) })
	app.paneMaximizeButton(c, editorMaximized, 16.5, c.Theme().Text)
}

func (app *workspaceWindow) paneMaximizeLabel(pane paneMaximization) string {
	name := "editor"
	if pane == previewMaximized {
		name = "preview"
	}
	if app.maximizedPane == pane {
		return "Exit maximized " + name
	}
	return "Maximize " + name
}

func (app *workspaceWindow) paneMaximizeButton(c *mygoui.Context, pane paneMaximization, size float32, ink mygoui.Color) mygoui.Element {
	active := app.maximizedPane == pane
	symbol := "arrow.up.left.and.arrow.down.right"
	if active {
		symbol = "arrow.down.right.and.arrow.up.left"
	}
	return chromeButtonIcon(c, symbol, app.paneMaximizeLabel(pane), paneAction(!app.modalOpen, func() {
		app.togglePaneMaximization(pane)
	}), size, ink).AccessSelected(active)
}

// Top 38pt wysToolbar is replaced by the Floating Bottom-Center Writing Dock.
func (app *workspaceWindow) wysToolbar(_ *mygoui.Context) {}

func (app *workspaceWindow) drawFloatingWritingDock(c *mygoui.Context) {
	if !app.preferences.ShowFormatToolbar || app.focusMode || app.draft == nil ||
		!app.permitsActiveDocument() || app.multiFile.active || app.drawing != nil {
		return
	}
	mode := app.displayedMode()
	if mode != sourceMode && mode != splitMode && mode != wysiwygMode {
		return
	}
	p := app.studioPalette(c)
	isWYSIWYG := mode == wysiwygMode
	canView := !app.modalOpen
	var canEdit, canInsertTable bool
	var format func(markdownFormat) bool
	if isWYSIWYG {
		canEdit = canView && app.wys.editable(app)
		canInsertTable = app.wys.canInsertTable(app)
		if canEdit {
			format = func(command markdownFormat) bool { return app.wys.format(app, command) }
		}
	} else {
		canEdit = canView && app.code != nil && !app.code.ReadOnly
		canInsertTable = canEdit
		if canEdit {
			format = app.applyFormatting
		}
	}

	shadowAlpha := float32(0.08)
	if p.Dark {
		shadowAlpha = 0.28
	}

	dockDivider := func() {
		mygoui.Box(c).Size(1, 16).Shrink(0).Margin(0, 2).Background(p.HairlineSubtle).Role(mygoui.RoleNone)
	}

	mygoui.Row(c.Key("floating-writing-dock-host")).Absolute().Left(0).Right(0).Bottom(14).
		Justify(mygoui.Center).PassThrough().Role(mygoui.RoleNone).Children(func() {
		mygoui.Toolbar(c.Key("writing-dock"), func() {
			// Insert & Callout menus
			insertBtn := mygoui.ButtonBase(c.Key("dock-add")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Add").Tooltip(app.tr("Insert", "插入")).
				Disabled(!(canEdit || canInsertTable)).Menu(app.insertMenu)
			if insertBtn.Hovered() {
				insertBtn.Background(p.Page)
			}
			insertBtn.Children(func() {
				chromeIconColor(c, "plus", 14, p.TextPrimary)
			})

			calloutBtn := mygoui.ButtonBase(c.Key("dock-callout")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Alert").Tooltip(app.tr("Insert Callout", "插入提示块")).
				Disabled(!canEdit).Menu(app.calloutMenu)
			if calloutBtn.Hovered() {
				calloutBtn.Background(p.Page)
			}
			calloutBtn.Children(func() {
				chromeIconColor(c, "exclamationmark.bubble", 14, p.TextPrimary)
			})

			dockDivider()

			// Formatting buttons & Table Grid
			for _, command := range formattingCommands {
				key := c.Key("dock:" + command.symbol)
				if command.label == insertTableLabel {
					app.tableGridButton(key, command.symbol, canInsertTable).Size(26, 26).Radius(7)
					continue
				}
				action := paneAction(format != nil && command.format != "", func() { format(command.format) })
				btn := mygoui.ButtonBase(key).Size(26, 26).Center().Radius(7).KeepFocus().
					Label(command.label).Tooltip(command.label).Disabled(action == nil)
				if action != nil {
					btn.OnClick(action)
				}
				ink := p.TextPrimary
				if action == nil {
					ink = p.TextDim
				} else if btn.Hovered() {
					btn.Background(p.Page)
					ink = p.TextHeading
				}
				btn.Children(func() {
					chromeIconColor(c, command.symbol, 14, ink)
				})
			}

			if isWYSIWYG {
				clearLabel := app.tr("Clear Formatting", "清除格式")
				canClear := app.wys.canClearFormatting(app)
				clearBtn := mygoui.ButtonBase(c.Key("dock-clear-formatting")).Size(26, 26).Center().Radius(7).
					KeepFocus().Label(clearLabel).Tooltip(clearLabel).
					KeyShortcuts(mygoui.Cmd|mygoui.Shift, mygoui.KeyBackslash).
					Disabled(!canClear || format == nil)
				if canClear && format != nil {
					clearBtn.OnClick(func() { format(clearFormattingFormat) })
				}
				ink := p.TextMuted
				if clearBtn.IsDisabled() {
					ink = p.TextDim
				} else if clearBtn.Hovered() {
					clearBtn.Background(p.Page)
					ink = p.TextHeading
				}
				clearBtn.Children(func() {
					chromeIconColor(c, "textformat", 14, ink)
				})
			}

			if !isWYSIWYG {
				dockDivider()
				// Source Typography & Theme quick menus + Line Numbers toggle
				sizeBtn := mygoui.ButtonBase(c.Key("dock-font-size")).Height(26).Padding(0, 6).Center().Radius(7).
					KeepFocus().Label("AA").Tooltip(app.tr("Font Size", "字号")).
					Disabled(!canView).Menu(app.editorFontSizeMenu)
				if sizeBtn.Hovered() {
					sizeBtn.Background(p.Page)
				}
				sizeBtn.Children(func() {
					mygoui.Text(c, "AA").FontSize(11).FontWeight(600).TextColor(p.TextPrimary).SingleLine().Role(mygoui.RoleNone)
				})

				fontBtn := mygoui.ButtonBase(c.Key("dock-font-family")).Size(26, 26).Center().Radius(7).
					KeepFocus().Label("Text Formatting").Tooltip(app.tr("Editor Font", "编辑器字体")).
					Disabled(!canView).Menu(app.editorFontMenu)
				if fontBtn.Hovered() {
					fontBtn.Background(p.Page)
				}
				fontBtn.Children(func() {
					chromeIconColor(c, "textformat", 14, p.TextPrimary)
				})

				themeBtn := mygoui.ButtonBase(c.Key("dock-editor-theme")).Size(26, 26).Center().Radius(7).
					KeepFocus().Label("Editor Theme").Tooltip(app.tr("Editor Color Theme", "编辑器配色主题")).
					Disabled(!canView).Menu(app.sourceThemeMenu)
				if themeBtn.Hovered() {
					themeBtn.Background(p.Page)
				}
				themeBtn.Children(func() {
					chromeIconColor(c, "paintpalette", 14, p.TextPrimary)
				})

				lnActive := app.preferences.LineNumbers
				lnBtn := mygoui.ButtonBase(c.Key("dock-line-numbers")).Size(26, 26).Center().Radius(7).
					KeepFocus().Label("Toggle Line Numbers").Tooltip(app.tr("Toggle Line Numbers", "切换行号")).
					Checked(lnActive).Disabled(!canView).OnClick(app.toggleLineNumbers)
				lnInk := p.TextMuted
				if lnActive {
					lnBtn.Background(p.Selection)
					lnInk = p.Accent
				} else if lnBtn.Hovered() {
					lnBtn.Background(p.Page)
					lnInk = p.TextHeading
				}
				lnBtn.Children(func() {
					chromeIconColor(c, "list.number", 14, lnInk)
				})
			}

			dockDivider()

			// Outline, Snippets, Typewriter, Find
			outlineBtn := mygoui.ButtonBase(c.Key("dock-outline")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Toggle Outline").Tooltip(app.tr("Toggle Outline", "切换大纲") + " (" + app.keybindingDisplay("toggle-outline") + ")").
				Checked(app.outlineVisible).Disabled(!canView).OnClick(app.toggleOutline)
			outlineInk := p.TextMuted
			if app.outlineVisible {
				outlineBtn.Background(p.Selection)
				outlineInk = p.Accent
			} else if outlineBtn.Hovered() {
				outlineBtn.Background(p.Page)
				outlineInk = p.TextHeading
			}
			outlineBtn.Children(func() {
				chromeIconColor(c, "list.bullet.indent", 14, outlineInk)
			})

			snipBtn := mygoui.ButtonBase(c.Key("dock-snippets")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Snippets").Tooltip(app.tr("Snippets", "片段") + " (⌘⌥S)").
				AccessSelected(app.snippets.open).Disabled(!canView).OnClick(app.toggleSnippets)
			snipInk := p.TextMuted
			if app.snippets.open {
				snipBtn.Background(p.Selection)
				snipInk = p.Accent
			} else if snipBtn.Hovered() {
				snipBtn.Background(p.Page)
				snipInk = p.TextHeading
			}
			snipBtn.Children(func() {
				chromeIconColor(c, "scissors", 14, snipInk)
			})

			twActive := app.preferences.TypewriterMode
			twBtn := mygoui.ButtonBase(c.Key("dock-typewriter")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Typewriter Mode").Tooltip(app.tr("Typewriter Mode", "打字机模式")).
				Checked(twActive).Disabled(!canView).OnClick(func() {
				app.preferences.TypewriterMode = !app.preferences.TypewriterMode
				app.preferencesChanged()
			})
			twInk := p.TextMuted
			if twActive {
				twBtn.Background(p.Selection)
				twInk = p.Accent
			} else if twBtn.Hovered() {
				twBtn.Background(p.Page)
				twInk = p.TextHeading
			}
			twBtn.Children(func() {
				chromeIconColor(c, "text.cursor", 14, twInk)
			})

			findBtn := mygoui.ButtonBase(c.Key("dock-find")).Size(26, 26).Center().Radius(7).
				KeepFocus().Label("Search").Tooltip(app.tr("Find", "查找") + " (⌘F)").
				KeyShortcuts(mygoui.Cmd, mygoui.KeyF).Disabled(!canView).
				OnClick(func() { app.showFind(false) })
			findInk := p.TextMuted
			if findBtn.Hovered() {
				findBtn.Background(p.Page)
				findInk = p.TextHeading
			}
			findBtn.Children(func() {
				chromeIconColor(c, "magnifyingglass", 14, findInk)
			})

			dockDivider()

			// Collapse Writing Dock
			closeBtn := mygoui.ButtonBase(c.Key("dock-close")).Size(22, 22).Center().Radius(6).
				KeepFocus().Label("Hide Writing Dock").Tooltip(app.tr("Hide Writing Dock", "隐藏写作工具栏") + " (" + app.keybindingDisplay("toggle-format-bar") + ")").
				Disabled(!canView).OnClick(app.toggleFormatToolbar)
			closeInk := p.TextDim
			if closeBtn.Hovered() {
				closeBtn.Background(p.Page)
				closeInk = p.TextPrimary
			}
			closeBtn.Children(func() {
				chromeIconColor(c, "xmark", 10, closeInk)
			})
		}).Height(36).Shrink(0).Padding(4, 8).Gap(4).AlignItems(mygoui.Center).
			Radius(12).Background(p.Elevated).Border(1, p.Hairline).
			Shadow(0, 4, 14, 0, mygoui.RGBA(0, 0, 0, shadowAlpha)).
			Label("Formatting Toolbar")
	})
}

func (app *workspaceWindow) previewActionsMenu(m *mygoui.Menu) {
	if m.Item("Refresh Preview").Chosen() {
		app.refreshDocumentPreview()
	}
	m.Separator()
	percentage := normalizedPreviewZoom(app.previewZoom)
	if app.applyMenuKeybinding(m.Item("Zoom In").Disabled(percentage >= previewZoomMax), "preview-zoom-in").Chosen() {
		app.stepPreviewZoom(previewZoomStep)
	}
	if app.applyMenuKeybinding(m.Item("Zoom Out").Disabled(percentage <= previewZoomMin), "preview-zoom-out").Chosen() {
		app.stepPreviewZoom(-previewZoomStep)
	}
	if app.applyMenuKeybinding(m.Item(fmt.Sprintf("Reset Zoom (%d%%)", percentage)).Disabled(percentage == previewZoomDefault), "preview-zoom-reset").Chosen() {
		app.setPreviewZoom(previewZoomDefault)
	}
	if app.hasMarkdownPreviewOutline() {
		m.Separator()
		label := "Toggle Outline"
		if app.displayedMode() == splitMode {
			label = "Toggle Preview Outline"
		}
		_, outline := app.visibleSidebars()
		if m.Item(label).Checked(outline).Chosen() {
			app.togglePreviewOutline()
		}
	}
	m.Separator()
	m.Submenu("Share", app.shareMenu)
	m.Separator()
	if app.applyMenuKeybinding(m.Item(app.paneMaximizeLabel(previewMaximized)), "maximize-pane").Chosen() {
		app.togglePaneMaximization(previewMaximized)
	}
}

func (app *workspaceWindow) previewToolbar(c *mygoui.Context) {
	_, previewWidth := app.paneToolWidths(c)
	markdownWidth, pdfWidth := previewLabelWidths(previewWidth)
	kind := app.previewDocumentType()
	typeLabel, typeIcon := documentTypeLabels[kind], documentTypeIcons[kind]
	pdfMode := app.pdfPreview.enabled && kind != documentHTML
	compactPDFType := pdfMode && previewWidth >= pdfToolbarInlineWidth && previewWidth < pdfToolbarTypeWidth
	showEdgeControls := !pdfMode || previewWidth >= 360
	if compactPDFType {
		markdownWidth = 11
	}
	enabled := !app.modalOpen
	labelInk := c.Theme().Text
	iconInk, paneInk := labelInk, labelInk
	blackoutInk := app.blackout && !c.Preferences().HighContrast
	blackoutDocumentTools := blackoutInk && !pdfMode && kind == documentMarkdown
	if blackoutInk {
		labelInk = blackoutPreviewLabelInk
		iconInk = blackoutPreviewIconInk
		paneInk = blackoutPaneToolInk
	}
	bar := app.paneTools(c, "preview-tools", "Preview toolbar", 8, func() {
		if showEdgeControls {
			typeMenu := chromeMenuControl(c, typeLabel, app.documentTypeMenu).
				Size(markdownWidth, 18).Gap(3).Disabled(!enabled).
				Tooltip("Document type (affects preview rendering). Click to override auto-detection.")
			if compactPDFType {
				typeMenu.Children(func() { chromeIconColor(c, typeIcon, 14, iconInk) })
			} else {
				iconSize := float32(15)
				if !pdfMode && kind == documentMarkdown {
					iconSize = 18
				}
				typeMenu.ClipX().Children(func() {
					chromeIconColor(c, typeIcon, iconSize, iconInk)
					mygoui.Text(c, typeLabel).FontSize(11).SingleLine().MinWidth(0).Shrink(1).
						Ellipsis("…").TextColor(labelInk).Role(mygoui.RoleNone)
					chromeIconColor(c, "chevron.down", 9, labelInk)
				})
			}
		}
		if pdfMode {
			app.pdfToolbarLayout(c, previewWidth, enabled, !showEdgeControls, labelInk)
		}
		mygoui.Spacer(c)
		if pdfMode && showEdgeControls {
			target := app.pdfLayoutTarget()
			chromeButtonIcon(c, target.symbol, target.buttonLabel, paneAction(enabled, app.togglePDFGridLayout),
				16, paneInk, target.help).Size(26, 22).MarginEnd(6)
		}
		if pdfMode {
			app.pdfToolbarToggle(c, enabled)
		} else if kind == documentHTML {
			chromeControl(c, "Open in Browser", !enabled).Size(pdfWidth, 23).Gap(4).Padding(0, 4).ClipX().
				Tooltip("Open in default browser for printing or viewing complex HTML").
				OnClick(app.openPreviewInBrowser).Children(func() {
				chromeIconColor(c, "safari", 15, iconInk)
				mygoui.Text(c, "Open in Browser").FontSize(11).SingleLine().MinWidth(0).Shrink(1).
					Ellipsis("…").TextColor(labelInk).Role(mygoui.RoleNone)
			})
		} else {
			pdf := chromeControl(c, "PDF Preview", !enabled).Size(pdfWidth, 23).Gap(4).Padding(0, 4).ClipX().
				AccessSelected(false).OnClick(app.togglePDFPreview)
			pdfInk, pdfIconSize := labelInk, float32(15)
			if app.blackout {
				pdf.Border(1, blackoutPreviewPDFEdge).Radius(6)
				if !pdf.Hovered() && !pdf.Pressed() {
					pdf.Background(blackoutPreviewPDFSurface)
					if blackoutInk {
						pdfInk = blackoutPreviewPDFInk
						if blackoutDocumentTools {
							pdfInk = mygoui.RGB(110, 110, 110)
							pdfIconSize = 16.5
						}
					}
				}
			}
			pdf.Children(func() {
				chromeIconColor(c, "doc", pdfIconSize, pdfInk)
				mygoui.Text(c, "PDF Preview").FontSize(11).SingleLine().MinWidth(0).Shrink(1).
					Ellipsis("…").TextColor(pdfInk).Role(mygoui.RoleNone)
			})
		}
		moreInk := paneInk
		if blackoutDocumentTools {
			moreInk = blackoutToolbarMenuInk
		}
		chromeMenuControl(c, "Preview Actions", app.previewActionsMenu).Size(26, 22).MarginStart(4).
			Tooltip("Preview actions").Disabled(!enabled).
			Children(func() { chromeIconColor(c, "ellipsis", 16, moreInk) })
	})
	if app.displayedMode() == splitMode {
		// The toolbar is inset from the outer pane, whose edges extend beyond
		// the web viewport by half a point on the left and one point on the right.
		bar.Padding(0, 7, 0, 8.5)
	}
}

func (app *workspaceWindow) previewZoomControls(c *mygoui.Context, enabled bool) {
	percentage := normalizedPreviewZoom(app.previewZoom)
	background := c.Theme().Surface
	iconInk, textInk := c.Theme().TextMuted, c.Theme().Text
	if app.blackout {
		background = blackoutPreviewZoomSurface
		if !c.Preferences().HighContrast {
			iconInk, textInk = blackoutPreviewZoomInk, blackoutPreviewZoomInk
		}
	}
	mygoui.Row(c).Height(18).Shrink(0).Padding(0, 5).Gap(6.25).MarginEnd(5).
		AlignItems(mygoui.Center).Radius(5).Background(background).Children(func() {
		previewZoomButton(c, "minus.magnifyingglass", "Zoom Out", "Zoom out (min 25%)",
			paneAction(enabled && percentage > previewZoomMin, func() {
				app.setPreviewZoom(normalizedPreviewZoom(app.previewZoom) - previewZoomStep)
			}), iconInk)
		zoom := fmt.Sprintf("%d%%", percentage)
		chromeControl(c, zoom, !enabled, "Click to reset to 100%").Size(29.5, 13).
			OnClick(func() { app.setPreviewZoom(previewZoomDefault) }).Children(func() {
			mygoui.Text(c, zoom).FontSize(10).TextColor(textInk).FontFeatures("tnum").SingleLine().Shrink(0)
		})
		previewZoomButton(c, "plus.magnifyingglass", "Zoom In", "Zoom in (max 400%)",
			paneAction(enabled && percentage < previewZoomMax, func() {
				app.setPreviewZoom(normalizedPreviewZoom(app.previewZoom) + previewZoomStep)
			}), iconInk)
	})
}

func previewZoomButton(c *mygoui.Context, symbol, label, help string, action func(), ink mygoui.Color) {
	const width, height, symbolSize = 10.5, 11, 15
	chromeControl(c, label, action == nil, help).Size(width, height).OnClick(action).Children(func() {
		// The SF Symbol box includes padding beyond its visible edges.
		chromeIconColor(c, symbol, symbolSize, ink).Translate((width-symbolSize)/2, 0).IgnoreInput(true)
	})
}

// EV-UI-043: use the observed label widths at each nominal preview slot.
// Interpolation keeps the controls resizing with the continuous pane layout.
func previewLabelWidths(paneWidth float32) (markdown, pdf float32) {
	samples := [...]struct{ pane, markdown, pdf float32 }{
		{336, 62, 57.5}, {356, 71.5, 68}, {361, 76.5, 68},
		{366, 77.5, 72}, {371, 82.5, 72}, {376, 81.5, 78},
		{396, 89, 87}, {401, 89, 87}, {406, 89, 93.5},
		{411, 89, 100.5}, {416, 89, 100.5}, {436, 89, 107},
	}
	previous := samples[0]
	for _, next := range samples[1:] {
		if paneWidth <= next.pane {
			fraction := max(0, paneWidth-previous.pane) / (next.pane - previous.pane)
			return previous.markdown + (next.markdown-previous.markdown)*fraction,
				previous.pdf + (next.pdf-previous.pdf)*fraction
		}
		previous = next
	}
	return previous.markdown, previous.pdf
}

func (app *workspaceWindow) paneToolWidths(c *mygoui.Context) (source, preview float32) {
	width, _ := c.Size()
	if app.shellRailActive {
		width -= activityRailWidth
	}
	if app.inspectorPanelVisible() {
		width -= app.inspectorWidth()
	}
	split := app.displayedMode() == splitMode
	vault, _ := app.visibleSidebars()
	if vault {
		width -= explorerPanelWidth
	}
	width = max(0, width)
	panes := app.documentPaneWidths(width, false, false, split)
	if split {
		return panes.source, panes.preview
	}
	width = max(0, width-panes.leading-panes.trailing)
	return width, width
}
