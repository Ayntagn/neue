package ui

import (
	"path"
	"path/filepath"
	"runtime"
	"slices"

	mygoui "github.com/egoist/mygo/ui"
)

func (app *workspaceWindow) drawActivityRail(c *mygoui.Context) {
	if app.focusMode {
		return
	}
	p := app.studioPalette(c)
	topClearance := float32(12)
	if runtime.GOOS == "darwin" {
		topClearance = 46
	}
	rail := mygoui.Column(c.Key("activity-rail")).
		Width(activityRailWidth).Shrink(0).MinHeight(0).
		AlignItems(mygoui.Center).
		Background(p.Canvas).
		Label("Activity rail")
	if !app.vaultPanelVisible() {
		rail.BorderWidth(0, 1, 0, 0).BorderColor(p.HairlineSubtle)
	}
	rail.Children(func() {
		// Top clearance below macOS traffic lights acts as part of the window drag band.
		mygoui.Box(c.Key("rail-top-drag")).FillWidth().Height(topClearance).Shrink(0).
			DragWindow().Role(mygoui.RoleNone)

		mygoui.Column(c.Key("rail-primary")).Gap(8).AlignItems(mygoui.Center).Shrink(0).Children(func() {
			explorerActive := app.vaultPanelVisible()
			explorerBtn := studioRailCircleButton(
				c.Key("rail-explorer"), p, "folder", "Explorer",
				app.tr("Explorer", "文件树")+" ("+app.keybindingDisplay("toggle-sidebar")+")",
				explorerActive, app.modalOpen,
				func() {
					app.explorerPeek = false
					app.toggleVaultSidebar()
				},
			)
			triggerHovered := mygoui.Local(c.Root(), "explorer-peek-trigger", func() bool { return false })
			*triggerHovered = explorerBtn.Hovered()
			if *triggerHovered && !app.vaultPanelVisible() && app.vault != nil && !app.modalOpen {
				app.explorerPeek = true
			}

			searchActive := app.vaultPanelVisible() && app.fileSearch != ""
			studioRailCircleButton(
				c.Key("rail-search"), p, "magnifyingglass", "Search Vault",
				app.tr("Search Vault", "搜索资料库")+" ("+app.keybindingDisplay("focus-vault-search")+")",
				searchActive, app.modalOpen || app.vault == nil,
				app.focusVaultSearchField,
			)

			graphActive := app.inspectorVisible && app.inspectorTab == inspectorGraph
			graphBtn := studioRailCircleButton(
				c.Key("rail-graph"), p, "point.3.connected.trianglepath.dotted", "Graph",
				app.tr("Graph", "关系图谱")+" ("+commandPaletteShortcut("⌘⇧G")+")",
				graphActive, app.modalOpen || app.vault == nil,
				func() { app.toggleInspector(inspectorGraph) },
			)
			if app.vault != nil && !app.modalOpen {
				graphBtn.ContextMenu(func(m *mygoui.Menu) {
					if m.Item(app.tr("Open Graph in Inspector", "在检查器中打开图谱")).Chosen() {
						app.openInspector(inspectorGraph)
					}
					if m.Item(app.tr("Open Graph in Window", "在独立窗口打开图谱")).Chosen() {
						app.showGraphWindow()
					}
				})
			}

			aiActive := app.inspectorVisible && app.inspectorTab == inspectorAI
			aiDisabled := app.modalOpen || app.drawing != nil || (app.vault == nil && app.draft == nil)
			studioRailCircleButton(
				c.Key("rail-ai"), p, "sparkles", "AI Assistant",
				app.tr("AI Assistant", "AI 助手")+" ("+app.keybindingDisplay("toggle-ai")+")",
				aiActive, aiDisabled,
				app.toggleAIWorkspace,
			)
		})

		mygoui.Spacer(c).MinHeight(8)

		// Lower-left Bookmarks peeking shelf trigger + bottom Settings anchor.
		mygoui.Column(c.Key("rail-bottom")).Gap(8).AlignItems(mygoui.Center).Margin(0, 0, 12).Shrink(0).Children(func() {
			bookmarkIcon := "bookmark"
			if app.bookmarksDrawerOpen || len(app.vaultBookmarks()) > 0 {
				bookmarkIcon = "bookmark.fill"
			}
			studioRailCircleButton(
				c.Key("rail-bookmarks"), p, bookmarkIcon, "Bookmarks",
				app.tr("Bookmarks & Quick Notes", "书签与快捷笔记"),
				app.bookmarksDrawerOpen, app.modalOpen || app.vault == nil,
				func() { app.bookmarksDrawerOpen = !app.bookmarksDrawerOpen },
			)
			studioRailCircleButton(
				c.Key("rail-settings"), p, "gearshape", "Settings",
				app.tr("Settings", "设置")+" ("+commandPaletteShortcut("⌘,")+")",
				false, app.modalOpen,
				app.showSettings,
			)
		})
	})
}

func (app *workspaceWindow) drawBookmarksDrawer(c *mygoui.Context) {
	if !app.bookmarksDrawerOpen || app.focusMode || app.modalOpen || app.vault == nil {
		return
	}
	p := app.studioPalette(c)
	// Backdrop to dismiss on outside click.
	mygoui.Box(c.Key("bookmarks-backdrop")).Absolute().Left(activityRailWidth).Top(0).Right(0).Bottom(0).
		Role(mygoui.RoleNone).OnClick(func() { app.bookmarksDrawerOpen = false })

	card := studioCard(c.Key("bookmarks-drawer"), p, 12).
		Absolute().Left(activityRailWidth + 8).Bottom(56).Width(256).MaxHeight(400).
		Padding(10).Gap(6).Label("Bookmarks shelf")
	card.Children(func() {
		// Notched-ribbon header
		mygoui.Row(c).FillWidth().Height(24).AlignItems(mygoui.Center).Gap(6).Padding(0, 4).Shrink(0).Children(func() {
			chromeIconColor(c, "bookmark.fill", 13, p.Regolith.Fg)
			mygoui.Text(c, app.tr("Bookmarks Shelf", "书签架")).FontSize(12).FontWeight(650).
				TextColor(p.TextHeading).Grow(1).SingleLine()
			closeBtn := mygoui.ButtonBase(c.Key("close-bookmarks")).Size(20, 20).Center().Radius(10).
				Label("Close Bookmarks").OnClick(func() { app.bookmarksDrawerOpen = false })
			if closeBtn.Hovered() {
				closeBtn.Background(p.Page)
			}
			closeBtn.Children(func() {
				chromeIconColor(c, "xmark", 10, p.TextMuted)
			})
		})

		// Quick navigation shelf items: Daily Note, Homepage, Random Note
		mygoui.Column(c.Key("bookmarks-quick-actions")).FillWidth().Gap(2).Shrink(0).Children(func() {
			app.bookmarkQuickRow(c, p, "calendar", app.tr("Daily Note", "今日日记"), func() {
				app.bookmarksDrawerOpen = false
				app.openDailyNote()
			})
			app.bookmarkQuickRow(c, p, "house", app.tr("Homepage", "主页笔记"), func() {
				app.bookmarksDrawerOpen = false
				app.openVaultHomepage()
			})
			app.bookmarkQuickRow(c, p, "shuffle", app.tr("Random Note", "随机笔记"), func() {
				app.bookmarksDrawerOpen = false
				app.openRandomNote()
			})
			if cur := app.currentVaultPath(); cur != "" {
				bookmarked := app.isBookmarked(cur)
				label := app.tr("Bookmark Current Note", "收藏当前笔记")
				icon := "bookmark"
				if bookmarked {
					label = app.tr("Remove Current Bookmark", "取消当前收藏")
					icon = "bookmark.slash"
				}
				app.bookmarkQuickRow(c, p, icon, label, func() {
					app.toggleCurrentBookmark()
				})
			}
		})

		mygoui.Box(c).FillWidth().Height(1).Shrink(0).Background(p.HairlineSubtle).Role(mygoui.RoleNone)

		bookmarks := app.vaultBookmarks()
		if len(bookmarks) == 0 {
			mygoui.Box(c).FillWidth().Padding(10, 6).Center().Children(func() {
				mygoui.Text(c, app.tr("No bookmarked notes yet.", "暂无收藏的笔记。")).
					FontSize(11).TextColor(p.TextDim).SingleLine()
			})
			return
		}
		mygoui.Scroll(c.Key("bookmarks-list")).FillWidth().MaxHeight(200).Label("Vault bookmarks").Children(func() {
			mygoui.Column(c).FillWidth().Gap(2).Children(func() {
				for _, rel := range bookmarks {
					title := app.noteLabel(path.Base(rel))
					folder := path.Dir(rel)
					row := mygoui.Row(c.Key("bm:" + rel)).FillWidth().Height(28).AlignItems(mygoui.Center).
						Padding(0, 4).Gap(4).Radius(7)
					if row.Hovered() {
						row.Background(p.Page)
					}
					row.Children(func() {
						openBtn := mygoui.ButtonBase(c.Key("open:" + rel)).Grow(1).MinWidth(0).Height(26).
							AlignItems(mygoui.Center).Justify(mygoui.Start).Gap(6).Padding(0, 4).
							Label(title).Tooltip(rel).OnClick(func() {
							app.bookmarksDrawerOpen = false
							app.openVaultRow(rel, false)
						})
						openBtn.Children(func() {
							chromeIconColor(c, "doc.text", 12, p.Accent)
							mygoui.Text(c, title).FontSize(12).TextColor(p.TextPrimary).
								SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
							if folder != "." {
								mygoui.Text(c, folder).FontSize(10).TextColor(p.TextDim).
									SingleLine().Ellipsis("…").Shrink(1)
							}
						})
						removeBtn := mygoui.ButtonBase(c.Key("rm:" + rel)).Size(18, 18).Center().Radius(9).
							Label("Unbookmark " + title).Tooltip(app.tr("Remove bookmark", "移除书签")).
							OnClick(func() { app.removeVaultBookmark(rel) })
						if removeBtn.Hovered() {
							removeBtn.Background(p.Inset)
						}
						removeBtn.Children(func() {
							chromeIconColor(c, "xmark", 9, p.TextDim)
						})
					})
				}
			})
		})
	})
}

func (app *workspaceWindow) bookmarkQuickRow(c *mygoui.Context, p studioPalette, icon, label string, onClick func()) {
	btn := mygoui.ButtonBase(c.Key("bm-quick:" + label)).FillWidth().Height(28).Padding(0, 8).
		Radius(7).Gap(8).AlignItems(mygoui.Center).Justify(mygoui.Start).
		Label(label).OnClick(onClick)
	if btn.Hovered() {
		btn.Background(p.Page)
	}
	btn.Children(func() {
		chromeIconColor(c, icon, 13, p.TextMuted)
		mygoui.Text(c, label).FontSize(12).TextColor(p.TextPrimary).SingleLine().Role(mygoui.RoleNone)
	})
}

func (app *workspaceWindow) removeVaultBookmark(relative string) {
	if app.preferences == nil || app.root == "" {
		return
	}
	list := slices.Clone(app.preferences.Bookmarks[app.root])
	idx := slices.Index(list, relative)
	if idx < 0 {
		return
	}
	list = slices.Delete(list, idx, idx+1)
	if len(list) == 0 {
		delete(app.preferences.Bookmarks, app.root)
	} else {
		app.preferences.Bookmarks[app.root] = list
	}
	app.preferencesChanged()
}

func (app *workspaceWindow) drawExplorerPeek(c *mygoui.Context) {
	if !app.explorerPeek || app.vaultPanelVisible() || app.vault == nil || app.focusMode || app.modalOpen {
		app.explorerPeek = false
		return
	}
	p := app.studioPalette(c)
	peek := studioCard(c.Key("explorer-peek"), p, 12).
		Absolute().Left(activityRailWidth + 6).Top(ideHeaderHeight + 6).Bottom(statusBarHeight + 12).
		Width(explorerPanelWidth).Padding(8).Gap(6).Clip().Label("Explorer peek")
	peek.Children(func() {
		mygoui.Row(c).FillWidth().Height(26).AlignItems(mygoui.Center).Gap(6).Padding(0, 4).Shrink(0).Children(func() {
			chromeIconColor(c, "folder", 13, p.TextMuted)
			mygoui.Text(c, filepath.Base(app.root)).FontSize(12).FontWeight(650).
				TextColor(p.TextHeading).Grow(1).MinWidth(0).SingleLine().Ellipsis("…")
			pinBtn := mygoui.ButtonBase(c.Key("peek-pin")).Height(22).Padding(0, 8).Radius(6).
				Background(p.Page).Border(1, p.HairlineSubtle).Label("Pin Explorer").
				OnClick(func() {
					app.explorerPeek = false
					app.openFilesSidebar()
				})
			pinBtn.Children(func() {
				mygoui.Text(c, app.tr("Pin", "固定")).FontSize(11).TextColor(p.TextPrimary).SingleLine().Role(mygoui.RoleNone)
			})
		})
		files := mygoui.Scroll(c.Key("peek-files:" + app.root)).Grow(1).MinHeight(0).Label("Peek vault file list")
		files.Children(func() {
			mygoui.Column(c).FillWidth().Shrink(0).Children(func() {
				app.drawVaultFileTree(c, files, 0)
			})
		})
	})
	triggerHovered := mygoui.Local(c.Root(), "explorer-peek-trigger", func() bool { return false })
	if !*triggerHovered && !peek.Hovered() {
		app.explorerPeek = false
	}
}
