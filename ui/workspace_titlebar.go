package ui

import (
	"runtime"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

type modeControl struct {
	symbol string
	label  string
	name   string
}

var modeControls = [...]modeControl{
	sourceMode:  {symbol: "doc.text", label: "Plain Text Document", name: "Editor Only"},
	splitMode:   {symbol: "rectangle.split.2x1", label: "Rectangle Split Two By One", name: "Split View"},
	previewMode: {symbol: "eye", label: "Show", name: "Preview Only"},
	wysiwygMode: {symbol: "wand.and.stars", label: "Magic Wand With Stars", name: "WYSIWYG"},
}

func (app *workspaceWindow) toolbar(c *mygoui.Context) {
	p := app.studioPalette(c)
	bar := c.TitleBar()
	if app.focusMode {
		height := float32(ideHeaderHeight)
		if runtime.GOOS != "darwin" {
			height = max(height, bar.Height)
		}
		leftPad := max(12, bar.Left+8)
		title := mygoui.Row(c.Key("focus-header")).Height(height).Shrink(0).FillWidth().DragWindow().
			Background(p.Canvas).BorderWidth(0, 0, 1, 0).BorderColor(p.HairlineSubtle).
			AlignItems(mygoui.Center).Padding(0, 12, 0, leftPad).Gap(8).Label("Document title")
		title.Children(func() {
			mygoui.Text(c, app.title()).Grow(1).MinWidth(0).FontSize(12).FontWeight(600).
				TextColor(p.TextHeading).SingleLine().Ellipsis("…").TextAlign(mygoui.Center)
			exitBtn := mygoui.ButtonBase(c.Key("exit-focus")).Height(24).Padding(0, 10).Radius(12).
				Shrink(0).Gap(5).Center().Background(p.Elevated).Border(1, p.Hairline).
				Label("Exit Focus Mode").Tooltip(app.tr("Exit Focus Mode", "退出专注模式")).
				Disabled(app.modalOpen).OnClick(app.toggleFocus)
			if exitBtn.Hovered() {
				exitBtn.Background(p.Page)
			}
			exitBtn.Children(func() {
				chromeIconColor(c, "arrow.up.left.and.arrow.down.right", 11, p.TextMuted)
				mygoui.Text(c, app.tr("Exit Focus", "退出专注")).FontSize(11).TextColor(p.TextPrimary).
					SingleLine().Role(mygoui.RoleNone)
			})
		})
		app.tabDropTarget(c, title, 6)
		return
	}

	leftPad := float32(8)
	if bar.Left > activityRailWidth {
		leftPad = bar.Left - activityRailWidth + 10
	} else if runtime.GOOS == "darwin" && bar.Left > 0 {
		leftPad = max(leftPad, 28)
	}
	rightPad := max(float32(10), bar.Right)

	header := mygoui.Toolbar(c.Key("ide-header-strip"), func() {
		app.ideTabs(c)

		// Frameless drag band spacer & file drop zone.
		dragBand := mygoui.Row(c.Key("workspace-title")).Grow(1).MinWidth(16).Height(ideHeaderHeight).
			AlignItems(mygoui.Center).DragWindow().Label("Document title")
		app.tabDropTarget(c, dragBand, 6)

		// Minimalist inline controls (only 3 quiet items).
		mygoui.Row(c.Key("ide-header-controls")).Shrink(0).Gap(6).AlignItems(mygoui.Center).Children(func() {
			// 1. Compact Mode Pill (WYSIWYG <-> Source)
			modeText, modeIcon := app.activeModePillLabel()
			modeBtn := mygoui.ButtonBase(c.Key("header-mode-pill")).Height(24).Padding(0, 9).
				Radius(12).Gap(5).Center().Shrink(0).
				Background(p.Page).Border(1, p.HairlineSubtle).KeepFocus().
				Label("Toggle Editor Mode").
				Tooltip(app.tr("Toggle WYSIWYG / Source", "切换所见即所得 / 源码") + " (" + commandPaletteShortcut("⌘\\") + ")").
				Disabled(app.draft == nil || app.modalOpen).
				OnClick(app.togglePreview)
			modeInk := p.TextPrimary
			if modeBtn.Hovered() && !modeBtn.IsDisabled() {
				modeBtn.BorderColor(p.Hairline)
				modeInk = p.TextHeading
			}
			modeBtn.Children(func() {
				chromeIconColor(c, modeIcon, 11, p.Accent)
				mygoui.Text(c, modeText).FontSize(11).FontWeight(550).TextColor(modeInk).
					SingleLine().Role(mygoui.RoleNone)
			})

			// 2. Right Inspector Toggle
			inspActive := app.inspectorPanelVisible()
			inspBtn := mygoui.ButtonBase(c.Key("header-inspector-toggle")).Size(26, 24).Center().
				Shrink(0).Radius(7).KeepFocus().
				Label("Toggle Inspector").
				Tooltip(app.tr("Toggle Inspector", "切换检查器") + " (" + app.keybindingDisplay("toggle-properties") + ")").
				AccessSelected(inspActive).Disabled(app.modalOpen).
				OnClick(app.toggleInspectorPanel)
			inspInk := p.TextMuted
			if inspActive {
				inspBtn.Background(p.Page).Border(1, p.HairlineSubtle)
				inspInk = p.TextHeading
			} else if inspBtn.Hovered() {
				inspBtn.Background(p.Page.Alpha(0.6))
				inspInk = p.TextPrimary
			}
			inspBtn.Children(func() {
				chromeIconColor(c, "sidebar.right", 13, inspInk)
			})

			// 3. Overflow Menu (...)
			moreBtn := mygoui.ButtonBase(c.Key("header-more-menu")).Size(26, 24).Center().
				Shrink(0).Radius(7).KeepFocus().
				Label("More actions").Tooltip(app.tr("More actions", "更多操作")).
				Disabled(app.modalOpen).Menu(app.workspaceMoreMenu)
			moreInk := p.TextMuted
			if moreBtn.Hovered() {
				moreBtn.Background(p.Page.Alpha(0.6))
				moreInk = p.TextHeading
			}
			moreBtn.Children(func() {
				chromeIconColor(c, "ellipsis", 14, moreInk)
			})
		})
	}).Height(ideHeaderHeight).Shrink(0).FillWidth().Gap(6).
		Padding(0, rightPad, 0, leftPad).AlignItems(mygoui.Center).
		Background(p.Canvas).BorderWidth(0, 0, 1, 0).BorderColor(p.HairlineSubtle).
		Label("Main toolbar")
	app.tabDropTarget(c, header, 6)
}

func (app *workspaceWindow) activeModePillLabel() (label, icon string) {
	switch app.displayedMode() {
	case wysiwygMode:
		return "WYSIWYG", "wand.and.stars"
	case sourceMode:
		return "Source", "doc.text"
	case splitMode:
		return "Split", "rectangle.split.2x1"
	case previewMode:
		return "Preview", "eye"
	default:
		return "WYSIWYG", "wand.and.stars"
	}
}

func (app *workspaceWindow) workspaceMoreMenu(m *mygoui.Menu) {
	mode := app.displayedMode()
	if m.Item("WYSIWYG").Radio(!app.multiFile.active && mode == wysiwygMode).
		Shortcut(mygoui.Cmd, mygoui.Key4).Disabled(!app.canUseWYSIWYG()).Chosen() {
		app.setMode(wysiwygMode)
	}
	if m.Item("Editor Only").Radio(!app.multiFile.active && mode == sourceMode).
		Shortcut(mygoui.Cmd, mygoui.Key1).Disabled(app.draft == nil).Chosen() {
		app.setMode(sourceMode)
	}
	if m.Item("Split View").Radio(!app.multiFile.active && mode == splitMode).
		Shortcut(mygoui.Cmd, mygoui.Key2).Disabled(app.draft == nil).Chosen() {
		app.setMode(splitMode)
	}
	if m.Item("Preview Only").Radio(!app.multiFile.active && mode == previewMode).
		Shortcut(mygoui.Cmd, mygoui.Key3).Disabled(app.draft == nil).Chosen() {
		app.setMode(previewMode)
	}
	if app.applyMenuKeybinding(m.Item("Multi-file View").Checked(app.multiFile.active).Disabled(!app.canToggleMultiFile()), "toggle-multi-file").Chosen() {
		app.toggleMultiFile()
	}
	if app.multiFile.active {
		m.Submenu("Multi-file Layout", app.multiFileContextMenu)
	}
	if app.applyMenuKeybinding(m.Item("Focus Mode").Checked(app.focusMode).Disabled(app.draft == nil || app.multiFile.active), "toggle-focus-mode").Chosen() {
		app.toggleFocus()
	}
	m.Separator()
	if app.applyMenuKeybinding(m.Item("Formatting Toolbar").Checked(app.preferences.ShowFormatToolbar), "toggle-format-bar").Chosen() {
		app.toggleFormatToolbar()
	}
	if m.Item("Status Bar").Checked(!app.preferences.HideStatusBar).Chosen() {
		app.toggleStatusBar()
	}
	if app.applyMenuKeybinding(m.Item("Line Numbers").Checked(app.preferences.LineNumbers), "toggle-line-numbers").Chosen() {
		app.toggleLineNumbers()
	}
	if m.Item("Syntax Highlighting").Checked(!app.preferences.DisableSyntaxHighlighting).Shortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeyH).Chosen() {
		app.toggleSourceHighlighting()
	}
	if m.Item("Typewriter Mode").Checked(app.preferences.TypewriterMode).Chosen() {
		app.preferences.TypewriterMode = !app.preferences.TypewriterMode
		app.preferencesChanged()
	}
	m.Separator()
	if app.applyMenuKeybinding(m.Item("AI Assistant").Checked(app.inspectorVisible && app.inspectorTab == inspectorAI).Disabled(app.drawing != nil || (app.vault == nil && app.draft == nil)), "toggle-ai").Chosen() {
		app.toggleAIWorkspace()
	}
	if app.applyMenuKeybinding(m.Item("Outline").Checked(app.inspectorVisible && app.inspectorTab == inspectorOutline).Disabled(app.draft == nil), "toggle-outline").Chosen() {
		app.toggleOutline()
	}
	if app.applyMenuKeybinding(m.Item("Properties").Checked(app.inspectorVisible && app.inspectorTab == inspectorProperties).Disabled(app.draft == nil || app.drawing != nil || !app.permitsActiveDocument()), "toggle-properties").Chosen() {
		app.togglePropertiesPanel()
	}
	m.Separator()
	if m.Item("PDF Preview").Checked(app.pdfPreview.enabled).Shortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeyP).
		Disabled(app.draft == nil || app.previewDocumentType() == documentHTML).Chosen() {
		app.togglePDFPreview()
	}
	if m.Item("Export…").Shortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeyE).
		Disabled(app.draft == nil || !app.permitsActiveDocument()).Chosen() {
		app.showExport()
	}
	if m.Item("Version History").Disabled(!app.canBrowseVersions()).Chosen() {
		app.showVersionHistory()
	}
	m.Submenu("Drawing", app.drawingCommands).Disabled(app.multiFile.active)
	m.Submenu("Presentation", app.presentationMenu).Disabled(!app.canPresent())
	m.Separator()
	if m.Item("Scroll Sync").Checked(app.preferences.ScrollSyncEnabled).Chosen() {
		app.toggleScrollSync()
	}
	if app.preferences.ScrollSyncEnabled {
		m.Submenu("Scroll Sync Mode", func(sub *mygoui.Menu) {
			if sub.Item("Smooth Sync").Radio(!app.preferences.UseLineBasedScrollSync).Chosen() {
				if app.preferences.UseLineBasedScrollSync {
					app.preferences.UseLineBasedScrollSync = false
					app.preferencesChanged()
				}
			}
			if sub.Item("Line-based Sync").Radio(app.preferences.UseLineBasedScrollSync).Chosen() {
				if !app.preferences.UseLineBasedScrollSync {
					app.preferences.UseLineBasedScrollSync = true
					app.preferencesChanged()
				}
			}
		})
	}
	m.Separator()
	m.Submenu("Appearance", app.appearanceMenu)
	m.Submenu("Preview Theme", app.previewThemeMenu)
	m.Separator()
	if m.Item(app.tr("Keyboard Shortcuts", "键盘快捷键")).Shortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeySlash).Chosen() {
		app.showShortcuts()
	}
	if m.Item(app.tr("Feature Guide", "功能指南")).Chosen() {
		app.showFeatureGuide()
	}
	if m.Item(app.tr("Settings…", "设置…")).Shortcut(mygoui.Cmd, mygoui.KeyComma).Chosen() {
		app.showSettings()
	}
}

func (app *workspaceWindow) toggleScrollSync() {
	app.preferences.ScrollSyncEnabled = !app.preferences.ScrollSyncEnabled
	app.preferencesChanged()
}

func (app *workspaceWindow) drawingCommands(m *mygoui.Menu) {
	if m.Item("New Drawing").Disabled(app.vault == nil).Chosen() {
		app.newDrawing()
	}
	if m.Item("Open Drawing…").Chosen() {
		app.drawingPicker()
	}
	if m.Item("Map Vault").Disabled(app.vault == nil || app.vaultMapBuilding).Chosen() {
		app.mapVault()
	}
}

func (app *workspaceWindow) showSettings() {
	if app.settings != nil && !app.settings.IsDestroyed() {
		app.settings.Focus()
		return
	}
	if app.settingsTab == "" {
		app.settingsTab = "General"
	}
	if app.settingsTab == "AI" {
		app.prepareAIConnectionSettings()
	}
	app.settings = mygo.NewWindow(mygo.WindowOptions{
		Title: app.settingsWindowTitle(), Width: 880, Height: 892, MinWidth: 500, MinHeight: 300,
		Parent: app.win, DisableMinimize: true, DisableMaximize: true, Vibrancy: windowVibrancyForMaterial(app.preferences.WindowMaterial),
		Content: mygoui.View(app.appearanceSettings),
	})
	app.settings.OnClose(func(e *mygo.CloseEvent) {
		if app.application != nil && !app.application.stylesheet.flush(app) {
			e.PreventDefault()
		}
	})
	app.settings.OnClosed(app.closeAIConnectionSettings)
}

func (app *workspaceWindow) openAISettings() {
	enteringAI := app.settingsTab != "AI"
	app.settingsTab = "AI"
	if app.settings != nil && !app.settings.IsDestroyed() {
		if enteringAI {
			app.prepareAIConnectionSettings()
		}
		app.settings.Invalidate()
	}
	app.showSettings()
}

func (app *workspaceWindow) appearanceSettings(c *mygoui.Context) {
	app.applyAppearance(c)
	p := app.studioPalette(c)
	host := mygoui.Row(c).Fill().AlignItems(mygoui.Stretch).Background(p.Canvas)
	host.Children(func() {
		mygoui.Column(c).Width(176).Shrink(0).Padding(16, 12).Gap(4).
			Background(p.Canvas).BorderWidth(0, 1, 0, 0).BorderColor(p.HairlineSubtle).Children(func() {
			mygoui.Text(c, app.tr("Settings", "设置")).FontSize(16).FontWeight(650).Role(mygoui.RoleHeading).
				TextColor(p.TextHeading).Height(24).Padding(0, 8).Margin(0, 0, 6)
			for _, page := range []struct{ id, chinese, icon string }{
				{"General", "通用", "gearshape"}, {"Themes", "主题", "swatchpalette"}, {"Export", "导出", "square.and.arrow.up"},
				{"AI", "AI", "sparkles"}, {"API", "API", "network"}, {"Shortcuts", "快捷输入", "keyboard"},
			} {
				label := app.tr(page.id, page.chinese)
				active := app.settingsTab == page.id
				item := mygoui.ButtonBase(c.Key(page.id)).Label(label).AccessSelected(active).Height(34).
					FillWidth().AlignItems(mygoui.Center).Justify(mygoui.Start).Gap(10).Padding(0, 12).Radius(8).
					OnClick(func() {
						if app.settingsTab == page.id {
							return
						}
						app.settingsTab = page.id
						if page.id == "AI" {
							app.prepareAIConnectionSettings()
						}
					})
				ink := p.TextMuted
				if active {
					ink = p.TextHeading
					item.Background(p.Page).Border(1, p.HairlineSubtle)
				} else if item.Hovered() {
					ink = p.TextPrimary
					item.Background(p.Page.Alpha(0.6))
				}
				item.Children(func() {
					chromeIconColor(c, page.icon, 15, ink)
					mygoui.Text(c, label).FontSize(13).FontWeight(550).TextColor(ink)
				})
			}
		})
		panel := mygoui.Scroll(c.Key(app.settingsTab)).Grow(1).MinWidth(0).Padding(24, 28).Background(p.Page)
		revealWorkspacePage(c, host, panel, app.settingsTab, p.Page)
		panel.Children(func() {
			mygoui.Column(c).Gap(12).Children(func() {
				switch app.settingsTab {
				case "General":
					app.generalSettings(c)
				case "Themes":
					app.previewThemeSettings(c)
				case "Export":
					app.exportSettings(c)
				case "AI":
					app.aiSettings(c)
				case "API":
					app.apiSettings(c)
				case "Shortcuts":
					app.drawMarkdownShortcutsSettings(c)
				}
			})
		})
	})
}

func (app *workspaceWindow) blackoutGlassActive(c *mygoui.Context) bool {
	if !app.blackout || c == nil || !c.Vibrancy() {
		return false
	}
	prefs := c.Preferences()
	if prefs.ReduceTransparency || prefs.HighContrast {
		return false
	}
	material := app.windowMaterial()
	return material == windowMaterialLiquidGlass || material == windowMaterialClearGlass
}

func (app *workspaceWindow) titleSurface(c *mygoui.Context) mygoui.Color {
	return app.studioPalette(c).Canvas
}

func (app *workspaceWindow) drawDocumentBorder(c *mygoui.Context) func(*mygoui.Painter, mygoui.Rect) {
	p := app.studioPalette(c)
	border := p.HairlineSubtle
	return func(painter *mygoui.Painter, r mygoui.Rect) {
		if r.W > 1 && r.H > 1 {
			painter.Stroke(mygoui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, border, 8, 1)
		}
	}
}
