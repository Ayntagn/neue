package ui

import (
	mygoui "github.com/egoist/mygo/ui"
)

type workspaceInspectorTab uint8

const (
	inspectorAI workspaceInspectorTab = iota
	inspectorOutline
	inspectorProperties
	inspectorLinks
	inspectorGraph
)

func (app *workspaceWindow) inspectorPanelVisible() bool {
	if !app.inspectorVisible || app.focusMode {
		return false
	}
	if app.draft != nil && app.maximizedPane != paneNotMaximized {
		return app.maximizedPane == previewMaximized && app.outlineVisible &&
			app.outlineForPreview && app.inspectorTab == inspectorOutline && app.hasMarkdownPreviewOutline()
	}
	return true
}

func (app *workspaceWindow) inspectorWidth() float32 {
	base := float32(inspectorPanelWidth)
	if app.inspectorTab == inspectorAI {
		base = max(inspectorPanelWidth, vaultPanelWidth)
	}
	if app.lastWindowWidth > 0 {
		var used float32
		if app.shellRailActive {
			used += activityRailWidth
		}
		if app.vaultPanelVisible() {
			used += explorerPanelWidth
		}
		// Keep at least 260pt for the central document canvas when both side panels are open.
		const minCenterWidth = 260
		avail := app.lastWindowWidth - used - minCenterWidth
		if avail < base {
			return max(200, avail)
		}
	}
	return base
}

func (app *workspaceWindow) openInspector(tab workspaceInspectorTab) {
	if app.modalOpen {
		return
	}
	if app.lastWindowWidth > 0 && app.lastWindowWidth < 940 && app.vaultPanelVisible() {
		app.setVaultPanelVisible(false)
	}
	app.inspectorTab = tab
	app.inspectorVisible = true
	app.outlineVisible = tab == inspectorOutline
	if tab != inspectorOutline {
		app.outlineForPreview = false
	}
	if tab == inspectorGraph {
		app.graph.open = true
	}
}

func (app *workspaceWindow) closeInspector() {
	app.outlineVisible = false
	app.outlineForPreview = false
	if app.inspectorTab == inspectorGraph {
		app.graph.sidebar.cancelTour()
	}
	app.inspectorVisible = false
}

func (app *workspaceWindow) toggleInspector(tab workspaceInspectorTab) {
	if app.modalOpen {
		return
	}
	if app.inspectorVisible && app.inspectorTab == tab {
		app.closeInspector()
		return
	}
	app.openInspector(tab)
}

func (app *workspaceWindow) toggleInspectorPanel() {
	if app.modalOpen {
		return
	}
	if app.inspectorVisible {
		app.closeInspector()
		return
	}
	app.openInspector(app.inspectorTab)
}

func (app *workspaceWindow) drawInspector(c *mygoui.Context) {
	if !app.inspectorPanelVisible() {
		return
	}
	// Sync if the embedded Outline panel closed itself via its Close Outline button.
	if app.inspectorTab == inspectorOutline && !app.outlineVisible {
		app.inspectorVisible = false
		return
	}
	p := app.studioPalette(c)
	width := app.inspectorWidth()

	panel := mygoui.Column(c.Key("right-inspector")).
		Width(width).Shrink(0).MinHeight(0).Clip().
		Background(p.Canvas).
		BorderWidth(0, 0, 0, 1).BorderColor(p.HairlineSubtle).
		Label("Right inspector")

	if app.inspectorTab == inspectorAI && app.drawing == nil {
		composer := app.aiComposerOptions()
		aiReferenceDrop(panel, composer.dropReferences)
	}

	panel.Children(func() {
		app.drawInspectorHeader(c, p)
		body := mygoui.Column(c.Key("inspector-body")).Grow(1).MinHeight(0).FillWidth().Clip()
		body.Children(func() {
			switch app.inspectorTab {
			case inspectorAI:
				if app.drawing != nil || (app.vault == nil && app.draft == nil) {
					app.drawInspectorEmpty(c, p, "sparkles", app.tr("Open a note or vault to chat with AI.", "打开笔记或资料库以使用 AI 助手。"))
					return
				}
				composer := app.aiComposerOptions()
				composer.moveSidebar = nil
				app.ai.draw(c, app.blackout, func() {}, app.openAISettings, nil, composer)

			case inspectorOutline:
				if app.draft == nil {
					app.drawInspectorEmpty(c, p, "list.bullet.indent", app.tr("Open a note to view its outline.", "打开笔记以查看大纲。"))
					return
				}
				mygoui.Column(c.Key("inspector-outline-wrap")).Grow(1).MinHeight(0).FillWidth().
					AlignItems(mygoui.Stretch).Children(func() {
					app.outline(c)
				})

			case inspectorProperties:
				if app.draft == nil || app.drawing != nil || !app.permitsActiveDocument() {
					app.drawInspectorEmpty(c, p, "list.bullet.rectangle", app.tr("No properties for this document.", "当前文档暂无属性。"))
					return
				}
				app.propertiesPanel(c)

			case inspectorLinks:
				if app.vault == nil {
					app.drawInspectorEmpty(c, p, "link", app.tr("Open a vault to inspect backlinks and mentions.", "打开资料库以查看反向链接与提及。"))
					return
				}
				mygoui.Scroll(c.Key("inspector-links-scroll")).Grow(1).MinHeight(0).FillWidth().
					Padding(8, 6).Label("Document links").Children(func() {
					mygoui.Column(c).FillWidth().Gap(8).Children(func() {
						app.drawBacklinks(c)
						app.unlinkedMentions(c)
						hasBacklinks := app.index.data != nil && len(app.index.data.WikiBacklinks(app.currentVaultPath())) > 0
						hasMentions := app.mentions.result.Total > 0
						if !hasBacklinks && !hasMentions {
							app.drawInspectorEmpty(c, p, "link", app.tr("No backlinks or unlinked mentions yet.", "暂无反向链接或未链接提及。"))
						}
					})
				})

			case inspectorGraph:
				if app.vault == nil {
					app.drawInspectorEmpty(c, p, "point.3.connected.trianglepath.dotted", app.tr("Open a vault to explore the graph.", "打开资料库以探索关系图谱。"))
					return
				}
				app.graph.open = true
				mygoui.Scroll(c.Key("inspector-graph-scroll")).Grow(1).MinHeight(0).FillWidth().
					Padding(8, 4).Label("Inspector graph").Children(func() {
					mygoui.Column(c).FillWidth().Gap(8).Children(func() {
						app.graphSection(c)
					})
				})
			}
		})
	})
}

func (app *workspaceWindow) drawInspectorHeader(c *mygoui.Context, p studioPalette) {
	tabs := [...]struct {
		id    workspaceInspectorTab
		icon  string
		label string
		zh    string
	}{
		{inspectorAI, "sparkles", "AI", "AI"},
		{inspectorOutline, "list.bullet.indent", "Outline", "大纲"},
		{inspectorProperties, "list.bullet.rectangle", "Properties", "属性"},
		{inspectorLinks, "link", "Links", "链接"},
		{inspectorGraph, "point.3.connected.trianglepath.dotted", "Graph", "图谱"},
	}
	mygoui.Row(c.Key("inspector-header")).FillWidth().Height(36).Shrink(0).
		Padding(0, 8).Gap(3).AlignItems(mygoui.Center).
		Background(p.Canvas).BorderWidth(0, 0, 1, 0).BorderColor(p.HairlineSubtle).
		Label("Inspector tabs").Children(func() {
		for _, tab := range tabs {
			active := app.inspectorTab == tab.id
			title := app.tr(tab.label, tab.zh)
			btn := mygoui.ButtonBase(c.Key("insp-tab:" + tab.label)).
				Height(24).Padding(0, 7).Radius(7).Gap(4).Center().Shrink(0).
				Label("Inspector " + tab.label).Tooltip(title).
				AccessSelected(active).KeepFocus().Disabled(app.modalOpen).
				OnClick(func() { app.openInspector(tab.id) })
			ink := p.TextMuted
			if active {
				ink = p.TextHeading
				btn.Background(p.Page).Border(1, p.HairlineSubtle)
			} else if btn.Hovered() {
				ink = p.TextPrimary
				btn.Background(p.Page.Alpha(0.6))
			}
			btn.Children(func() {
				chromeIconColor(c, tab.icon, 12, ink)
				if active {
					mygoui.Text(c, title).FontSize(11).FontWeight(600).TextColor(ink).SingleLine().Role(mygoui.RoleNone)
				}
			})
		}
		mygoui.Spacer(c)
		closeBtn := mygoui.ButtonBase(c.Key("close-inspector")).Size(24, 24).Center().Radius(7).
			Label("Close Inspector").Tooltip(app.tr("Close Inspector", "关闭检查器")).
			KeepFocus().Disabled(app.modalOpen).OnClick(app.closeInspector)
		if closeBtn.Hovered() {
			closeBtn.Background(p.Page)
		}
		closeBtn.Children(func() {
			chromeIconColor(c, "xmark", 11, p.TextMuted)
		})
	})
}

func (app *workspaceWindow) drawInspectorEmpty(c *mygoui.Context, p studioPalette, icon, text string) {
	mygoui.Column(c).Grow(1).FillWidth().Padding(24, 18).Gap(8).
		AlignItems(mygoui.Center).Justify(mygoui.Center).Children(func() {
		chromeIconColor(c, icon, 18, p.TextDim)
		mygoui.Text(c, text).FontSize(12).TextColor(p.TextMuted).TextAlign(mygoui.Center)
	})
}

func (app *workspaceWindow) drawInspectorPeekHandle(c *mygoui.Context) {
	if app.inspectorVisible || app.focusMode || app.modalOpen || app.maximizedPane != paneNotMaximized {
		return
	}
	if app.vault == nil && app.draft == nil {
		return
	}
	p := app.studioPalette(c)
	icon := "sidebar.right"
	if app.inspectorTab == inspectorAI {
		icon = "sparkles"
	}
	handle := mygoui.ButtonBase(c.Key("inspector-peek-handle")).
		Absolute().Right(0).Top(56).Size(20, 44).Center().
		Radius(8, 0, 0, 8).
		Background(p.Elevated).
		BorderWidth(1, 0, 1, 1).BorderColor(p.HairlineSubtle).
		KeepFocus().
		Label("Open Inspector").
		Tooltip(app.tr("Open Inspector", "打开检查器") + " (" + app.keybindingDisplay("toggle-properties") + ")").
		OnClick(app.toggleInspectorPanel)
	ink := p.TextMuted
	if handle.Hovered() {
		handle.Background(p.Page).BorderColor(p.Hairline)
		ink = p.TextHeading
	}
	handle.Children(func() {
		chromeIconColor(c, icon, 11, ink)
	})
}
