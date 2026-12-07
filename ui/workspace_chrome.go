package ui

import (
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/sfsymbols"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (app *workspaceWindow) view(c *mygoui.Context) {
	app.previewPane.scrollPage = nil
	app.previewPane.drawn = false
	app.pdfPreview.drawn = false
	defer func() {
		if !app.previewPane.drawn {
			app.previewPane.detachMarkdown(true)
		}
		if !app.pdfPreview.drawn {
			app.pdfPreview.viewer.pauseRender()
		}
	}()
	clear(app.nativeNoteReaders)
	app.nativeNoteReaders = app.nativeNoteReaders[:0]
	clear(app.nativeImageReaders)
	app.nativeImageReaders = app.nativeImageReaders[:0]
	app.applyAppearance(c)
	app.syncMenuKeybindings(c)
	app.syncDocumentEdited()
	app.observeAutoSave(c)
	if p := app.presentation; p != nil {
		if p.tab == app.workspaceTab && p.origin.note == app.document.Path {
			app.previewPane.stopSourceScroll()
			p.draw(c, app)
			return
		}
		app.closePresentation()
	}
	if app.draft != nil && app.permitsActiveDocument() {
		app.updateDraftMetadata(app.draft.Snapshot())
	}
	if app.draft != nil && !app.modalOpen && app.permitsActiveDocument() {
		app.observeDocumentType(c)
		if !app.commandPalette.open && !app.quickSwitcher.open && !app.quickActions.open {
			app.registerEditorShortcuts(c)
		}
	}
	if !app.modalOpen && !app.quickActions.open {
		c.OnWindowShortcut(mygoui.Cmd, mygoui.KeySlash, app.toggleCommandPalette)
		c.OnWindowShortcut(mygoui.Cmd, mygoui.KeyK, app.toggleCommandPalette)
		if app.drawing == nil {
			c.OnWindowShortcut(mygoui.Cmd, mygoui.KeyP, app.toggleQuickSwitcher)
		}
		if !app.commandPalette.open && !app.quickSwitcher.open {
			if app.draft != nil {
				c.OnWindowShortcut(mygoui.Cmd, mygoui.KeyBackslash, app.togglePreview)
			}
			if app.vault != nil {
				c.OnWindowShortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeyG, func() { app.toggleInspector(inspectorGraph) })
			}
			app.registerMultiFileShortcuts(c)
			app.registerWorkspaceShortcuts(c)
			c.OnWindowShortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeySlash, app.showShortcuts)
			c.OnWindowShortcut(mygoui.Cmd|mygoui.Alt, mygoui.KeyS, app.toggleSnippets)
			if app.canOpenQuickActions() {
				c.OnWindowShortcut(mygoui.Cmd, mygoui.KeyJ, app.openQuickActions)
			}
		}
		app.drawSnippets(c)
	}
	p := app.studioPalette(c)
	rootBg := p.Canvas
	if c.Preferences().HighContrast || app.blackout {
		rootBg = c.Theme().Background
	}
	app.shellRailActive = !app.focusMode
	defer func() { app.shellRailActive = false }()
	if winW, _ := c.Size(); winW > 0 {
		app.lastWindowWidth = winW
	}
	mygoui.Row(c.Key("studio-shell")).Fill().AlignItems(mygoui.Stretch).Background(rootBg).Children(func() {
		app.drawActivityRail(c)
		mygoui.Column(c.Key("studio-main")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(mygoui.Stretch).Children(func() {
			app.toolbar(c)
			if app.problem != "" {
				mygoui.Text(c, app.problem).Role(mygoui.RoleAlert).Padding(6, 12).
					TextColor(c.Theme().Danger)
			}
			if app.vault == nil && app.draft == nil && app.drawing == nil {
				mygoui.Column(c).Grow(1).Gap(12).Padding(32, 28).Center().Background(p.Page).Children(func() {
					mygoui.Text(c, applicationName).Role(mygoui.RoleHeading).Level(1).FontSize(22).FontWeight(650).
						TextColor(p.TextHeading)
					mygoui.Text(c, app.tr("No Vault Open", "尚未打开资料库")).FontSize(13).TextColor(p.TextMuted)
					mygoui.Row(c).Gap(10).Margin(6, 0, 0).Children(func() {
						mygoui.Button(c, "Open Vault").OnClick(app.chooseVault).Disabled(app.modalOpen)
						mygoui.Button(c, "Create Vault").OnClick(app.createVault).Disabled(app.modalOpen)
						mygoui.Button(c, "New Document").OnClick(app.newDocument).Disabled(app.modalOpen)
					})
				})
				return
			}
			body := mygoui.Row(c.Key("workspace body")).Grow(1).MinHeight(0).AlignItems(mygoui.Stretch)
			if app.focusMode {
				body.Padding(0, 0, 2)
			}
			body.Children(func() {
				if app.vaultPanelVisible() {
					app.sidebar(c)
				}
				app.workspaceDocumentArea(c)
				app.drawInspector(c)
			})
			if app.draft != nil && !app.focusMode && !app.preferences.HideStatusBar && app.permitsActiveDocument() {
				app.statusBar(c)
			}
		})
	})
	if !app.modalOpen {
		app.drawBookmarksDrawer(c)
		app.drawExplorerPeek(c)
	}
	app.drawVaultSetup(c)
	app.drawTemplateNotice(c)
	app.drawAIVaultBuildSheet(c)
	if !app.modalOpen {
		app.drawCommandPalette(c)
		app.drawQuickSwitcher(c)
		app.drawQuickActions(c)
	}
	width, _ := c.Size()
	app.previewPane.syncSource(c, app, width)
	app.previewPane.revealOutlineHeading(app)
}

func (app *workspaceWindow) workspaceDocumentArea(c *mygoui.Context) {
	p := app.studioPalette(c)
	mygoui.Column(c.Key("workspace document area")).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
		panes := mygoui.Row(c.Key("workspace panes")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(mygoui.Stretch)
		panes.Children(func() {
			if app.multiFile.active {
				app.drawMultiFileWorkspace(c)
				return
			}
			if app.drawing != nil {
				app.drawingPane(c)
				return
			}
			if app.draft == nil {
				mygoui.Column(c).Grow(1).Center().Gap(8).Background(p.Page).Children(func() {
					mygoui.Text(c, app.tr("Choose a Markdown file from the Vault.", "从资料库中选择一篇 Markdown 文档。")).
						FontSize(13).TextColor(p.TextMuted).Padding(18, 16)
				})
				return
			}
			app.documentPanes(c)
		})
		app.drawOutlineRail(c)
		app.drawInspectorPeekHandle(c)
		app.drawFloatingWritingDock(c)
	})
}

func (app *workspaceWindow) vaultPanelVisible() bool {
	if app.draft != nil && app.maximizedPane != paneNotMaximized {
		return false
	}
	if app.drawing != nil {
		return app.vault != nil && app.drawingVault
	}
	return app.vaultVisible && app.vault != nil
}

func (app *workspaceWindow) setVaultPanelVisible(visible bool) {
	if !visible {
		app.vaultGuideOpen = false
		app.graph.sidebar.cancelTour()
		app.leaveVaultFiles()
	}
	if app.drawing != nil {
		app.drawingVault = visible
	} else {
		app.vaultVisible = visible
	}
}

type workspaceSidebarTab uint8

const (
	workspaceFilesTab workspaceSidebarTab = iota
	workspaceAITab
	workspacePropertiesTab
)

func (app *workspaceWindow) showingAI() bool {
	return app.inspectorVisible && app.inspectorTab == inspectorAI && app.drawing == nil
}

func (app *workspaceWindow) openFilesSidebar() {
	if app.vault == nil {
		app.chooseVault()
		return
	}
	app.sidebarTab = workspaceFilesTab
	app.setVaultPanelVisible(true)
}

func (app *workspaceWindow) openAIWorkspace() {
	if app.modalOpen || app.drawing != nil || (app.vault == nil && app.draft == nil) {
		return
	}
	app.sidebarTab = workspaceAITab
	app.openInspector(inspectorAI)
}

// EV-UI-225: reactivating the AI title control closes the inspector when AI is active.
func (app *workspaceWindow) toggleAIWorkspace() {
	if app.inspectorVisible && app.inspectorTab == inspectorAI {
		app.closeInspector()
		app.sidebarTab = workspaceFilesTab
		return
	}
	app.openAIWorkspace()
}

func (app *workspaceWindow) toggleVaultSidebar() {
	if app.modalOpen {
		return
	}
	if app.vault == nil {
		app.chooseVault()
		return
	}
	app.sidebarTab = workspaceFilesTab
	next := !app.vaultPanelVisible()
	if next && app.lastWindowWidth > 0 && app.lastWindowWidth < 940 && app.inspectorVisible {
		app.closeInspector()
	}
	app.setVaultPanelVisible(next)
}

func (app *workspaceWindow) togglePropertiesPanel() {
	if app.modalOpen || app.draft == nil || app.drawing != nil || !app.permitsActiveDocument() {
		return
	}
	if app.inspectorVisible && app.inspectorTab == inspectorProperties {
		app.closeInspector()
		return
	}
	app.openInspector(inspectorProperties)
}

func (app *workspaceWindow) focusVaultSearchField() {
	if app.modalOpen || app.vault == nil {
		return
	}
	app.openFilesSidebar()
	app.focusVaultSearch = true
}

func (app *workspaceWindow) toggleActivePaneMaximization() {
	app.toggleActivePaneMaximizationFor(editorMaximized)
}

func (app *workspaceWindow) toggleActivePaneMaximizationFor(activePane paneMaximization) {
	if app.modalOpen || app.draft == nil || app.multiFile.active {
		return
	}
	if app.maximizedPane != paneNotMaximized {
		app.togglePaneMaximization(app.maximizedPane)
		return
	}
	if app.displayedMode() == previewMode {
		app.togglePaneMaximization(previewMaximized)
		return
	}
	if app.displayedMode() == splitMode && activePane == previewMaximized {
		app.togglePaneMaximization(previewMaximized)
		return
	}
	app.togglePaneMaximization(editorMaximized)
}

func (app *workspaceWindow) registerWorkspaceShortcuts(c *mygoui.Context) {
	activePane := mygoui.Local(c.Root(), "last active split pane", func() paneMaximization { return editorMaximized })
	app.registerCustomWindowShortcut(c, "toggle-sidebar", app.toggleVaultSidebar)
	if app.drawing == nil && (app.vault != nil || app.draft != nil) {
		app.registerCustomWindowShortcut(c, "toggle-ai", app.toggleAIWorkspace)
	}
	app.registerCustomWindowShortcut(c, "toggle-format-bar", app.toggleFormatToolbar)
	if app.draft != nil && app.drawing == nil && app.permitsActiveDocument() {
		app.registerCustomWindowShortcut(c, "toggle-properties", app.togglePropertiesPanel)
	}
	if app.vault != nil {
		app.registerCustomWindowShortcut(c, "focus-vault-search", app.focusVaultSearchField)
	}
	if app.draft != nil && app.permitsActiveDocument() {
		app.registerCustomWindowShortcut(c, "toggle-outline", app.toggleOutline)
	}
	if app.draft != nil && !app.multiFile.active {
		app.registerCustomWindowShortcut(c, "toggle-focus-mode", app.toggleFocus)
		app.registerCustomWindowShortcut(c, "maximize-pane", func() { app.toggleActivePaneMaximizationFor(*activePane) })
	}
	app.registerCustomWindowShortcut(c, "toggle-line-numbers", app.toggleLineNumbers)
	if app.canToggleMultiFile() {
		app.registerCustomWindowShortcut(c, "toggle-multi-file", app.toggleMultiFile)
	}
	app.registerCustomWindowShortcut(c, "prev-tab", func() { app.moveTab(-1) })
	app.registerCustomWindowShortcut(c, "next-tab", func() { app.moveTab(1) })
	if app.draft != nil {
		app.registerCustomWindowShortcut(c, "preview-zoom-in", func() { app.stepPreviewZoom(previewZoomStep) })
		app.registerCustomWindowShortcut(c, "preview-zoom-out", func() { app.stepPreviewZoom(-previewZoomStep) })
		app.registerCustomWindowShortcut(c, "preview-zoom-reset", func() { app.setPreviewZoom(previewZoomDefault) })
	}
	if app.canFormatActiveDocument() {
		app.registerCustomWindowShortcut(c, "format-strikethrough", func() { app.applyActiveFormatting(strikethroughFormat) })
		app.registerCustomWindowShortcut(c, "format-highlight", func() { app.applyActiveFormatting(highlightFormat) })
		app.registerCustomWindowShortcut(c, "insert-code-block", app.insertCodeBlock)
		app.registerCustomWindowShortcut(c, "insert-blockquote", app.toggleBlockquote)
		app.registerCustomWindowShortcut(c, "insert-bullet-list", app.bulletList)
		app.registerCustomWindowShortcut(c, "insert-numbered-list", app.numberedList)
		app.registerCustomWindowShortcut(c, "insert-task-list", app.taskList)
	}
}

func (app *workspaceWindow) documentPanes(c *mygoui.Context) {
	mode := app.displayedMode()
	if mode != splitMode {
		app.split.drag = workspaceSplitDrag{}
	}
	p := app.studioPalette(c)
	pageBg := p.Page
	if c.Preferences().HighContrast || app.blackout {
		pageBg = c.Theme().Background
	}
	if mode == wysiwygMode {
		mygoui.Column(c.Key("wysiwyg-pane")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(mygoui.Stretch).
			Background(pageBg).
			Children(func() {
				mygoui.Column(c).Grow(1).MinHeight(0).
					Children(func() { app.wys.draw(c, app) })
			})
		return
	}
	width, _ := c.Size()
	stageWidth := width
	if app.shellRailActive {
		stageWidth -= activityRailWidth
	}
	if app.vaultPanelVisible() {
		stageWidth -= explorerPanelWidth
	}
	if app.inspectorPanelVisible() {
		stageWidth -= app.inspectorWidth()
	}
	stageWidth = max(0, stageWidth)
	panes := app.documentPaneWidths(stageWidth, false, false, mode == splitMode)
	document := mygoui.Row(c.Key("document")).Grow(1).MinWidth(0).MinHeight(0).AlignItems(mygoui.Stretch).
		Padding(0, panes.trailing, 0, panes.leading).Gap(panes.gap).Background(pageBg)
	activePane := mygoui.Local(c.Root(), "last active split pane", func() paneMaximization { return editorMaximized })
	document.Children(func() {
		if mode != previewMode {
			source := mygoui.Column(c.Key("source-pane")).MinHeight(0).MinWidth(0).AlignItems(mygoui.Stretch)
			if mode == splitMode {
				source.Width(panes.source).Shrink(0)
			} else {
				source.Grow(1)
			}
			source.DrawOver(app.drawDocumentBorder(c)).Children(func() { app.source(c) })
			if mode == splitMode && source.FocusWithin() {
				*activePane = editorMaximized
			}
		}
		if mode != sourceMode {
			previewPane := mygoui.Column(c.Key("preview-pane")).Grow(1).MinWidth(0).MinHeight(0).
				AlignItems(mygoui.Stretch).DrawOver(app.drawDocumentBorder(c))
			previewPane.Children(func() { app.preview(c) })
			if mode == splitMode && previewPane.FocusWithin() {
				*activePane = previewMaximized
			}
		}
		if mode == splitMode {
			app.drawSplitDivider(c, document, panes.divider, stageWidth)
		}
	})
}

func (app *workspaceWindow) sidebar(c *mygoui.Context) {
	p := app.studioPalette(c)
	sidebarBg := p.Canvas
	borderColor := p.HairlineSubtle
	if c.Preferences().HighContrast {
		sidebarBg = c.Theme().Surface
		borderColor = c.Theme().Border
	}
	sidebar := mygoui.Column(c.Key("vault")).Width(explorerPanelWidth).Shrink(0).MinHeight(0).Label("Vault sidebar").Clip().
		Background(sidebarBg).BorderWidth(0, 1, 0, 0).BorderColor(borderColor)
	if app.blackout && !c.Preferences().HighContrast {
		if app.blackoutGlassActive(c) {
			sidebar.Background(workspaceChromeSurface(c))
		} else {
			sidebar.Background(c.Theme().Background).BorderColor(mygoui.Transparent).Draw(func(painter *mygoui.Painter, r mygoui.Rect) {
				frame := mygoui.Rect{X: r.X + 4, Y: r.Y + 4, W: r.W - 8, H: r.H - 4}
				painter.Fill(frame, blackoutSidebarFill, 8)
				painter.Stroke(frame, blackoutSidebarEdge, 8, 1)
			})
		}
	} else if _, ok := appearancePalettes[app.appAppearance()]; ok && !c.Preferences().HighContrast {
		sidebar.Background(c.Theme().Surface)
	}
	sidebar.Children(func() {
		// Compact Explorer header with vault name, + New Note, actions menu, and collapse toggle.
		header := mygoui.Row(c.Key("explorer-header")).FillWidth().Height(36).Shrink(0).
			Padding(0, 10, 0, 12).Gap(6).AlignItems(mygoui.Center).
			BorderWidth(0, 0, 1, 0).BorderColor(p.HairlineSubtle)
		app.vaultTreeRootDrop(c, header)
		header.Children(func() {
			chromeIconColor(c, "folder", 13, p.TextMuted)
			mygoui.Text(c, filepath.Base(app.root)).Role(mygoui.RoleHeading).Level(2).
				FontSize(13).FontWeight(650).TextColor(p.TextHeading).Grow(1).MinWidth(0).
				SingleLine().Ellipsis("…")
			moreBtn := chromeMenuControl(c, "More", app.vaultConsolidatedMenu).Size(24, 24).Radius(6).
				Tooltip(app.tr("Vault actions", "资料库操作")).Disabled(app.modalOpen).
				Children(func() { chromeIconColor(c, "ellipsis", 14, p.TextMuted) })
			if moreBtn.Hovered() {
				moreBtn.Background(p.Page)
			}
			closeBtn := mygoui.ButtonBase(c.Key("close-explorer")).Size(24, 24).Center().Radius(6).
				Label("Close Vault sidebar").Tooltip(app.tr("Collapse Explorer", "收起文件树")).
				Disabled(app.modalOpen).OnClick(func() { app.setVaultPanelVisible(false) })
			if closeBtn.Hovered() {
				closeBtn.Background(p.Page)
			}
			closeBtn.Children(func() { chromeIconColor(c, "xmark", 11, p.TextMuted) })
		})
		app.drawVaultGuide(c, header)

		mygoui.Column(c).Padding(8, 10, 6).Gap(6).Shrink(0).Children(func() {
			// Incipit-style dashed "+ New Note" quick action card.
			newCard := mygoui.ButtonBase(c.Key("explorer-new-note")).FillWidth().Height(30).
				Radius(8).Gap(6).Center().Label("Add").Tooltip(app.tr("New Note", "新建笔记")).
				Disabled(app.modalOpen).Background(p.Page).Border(1, p.Hairline).
				OnClick(app.addVaultNote)
			newInk := p.TextMuted
			if newCard.Hovered() && !app.modalOpen {
				newCard.Background(p.Elevated).BorderColor(p.Accent)
				newInk = p.TextHeading
			}
			newCard.Children(func() {
				chromeIconColor(c, "plus", 12, p.Accent)
				mygoui.Text(c, app.tr("New Note", "新建笔记")).FontSize(12).FontWeight(550).
					TextColor(newInk).SingleLine().Role(mygoui.RoleNone)
			})
			app.vaultSearchField(c)
			app.vaultTagFilter(c)
		})
		tagged := app.index.data.GraphTagFiles(app.graph.tag)
		filtering := app.fileSearch != "" || app.graph.tag != ""
		app.drawVaultEmbeddingOffer(c)
		showRecents := !filtering && len(app.recentPaths) > 0
		if showRecents {
			app.recentHeader(c)
		}
		files := mygoui.Scroll(c.Key(app.root)).Grow(1).MinHeight(0).Margin(0, 3, 0, 4).Padding(4, 0, 0).Label("Vault file list")
		if data := app.graphData(); app.preferences.VaultTagsExpanded && data != nil && len(data.Tags) > 0 {
			files.Basis(48).MinHeight(vaultFileRowHeight + 4).Shrink(.125)
		}
		files.Children(func() {
			mygoui.Column(c).FillWidth().Shrink(0).Children(func() {
				var leading float32
				if showRecents && app.recentsOpen {
					app.recentRows(c)
					leading = float32(len(app.recentPaths)) * vaultRecentRowHeight
				}
				if filtering {
					app.searchVault(c, tagged)
				} else {
					app.drawVaultFileTree(c, files, leading)
				}
			})
		})
		app.vaultTags(c)
		app.vaultFileCountFooter(c)
	})
}

func (app *workspaceWindow) updateEntries(entries []workspace.Entry) {
	if app.vaultTreeEntries == nil || !sameVaultTreeStructure(app.entries, entries) {
		app.vaultTreeEntries = newVaultTreeSnapshot(entries)
		app.vaultTree.ordered, app.vaultTree.visible = nil, nil
	}
	app.entries = entries
	if app.quickSwitcher.open {
		app.refreshQuickSwitcherFiles()
	}
	present := make(map[string]bool, len(app.recentPaths))
	images := make(wikiAttachmentNames)
	media := make(wikiAttachmentNames)
	pdfs := wikiPDFIndex{paths: make(map[string]bool), byName: make(map[string]string)}
	var scan func([]workspace.Entry)
	scan = func(entries []workspace.Entry) {
		for _, entry := range entries {
			if entry.IsDir {
				scan(entry.Children)
				continue
			}
			if slices.Contains(app.recentPaths, entry.Path) {
				present[entry.Path] = true
			}
			if workspace.IsPreviewImagePath(entry.Name) {
				images.add(entry)
			}
			if workspace.IsPDFPath(entry.Name) {
				pdfs.add(entry)
			}
			if workspace.IsPreviewMediaPath(entry.Name) {
				media.add(entry)
			}
		}
	}
	scan(entries)
	if app.index.wikiImages == nil || !maps.Equal(*app.index.wikiImages, images) {
		app.index.wikiImages = &images
	}
	if old := app.index.wikiPDFs; old == nil || !maps.Equal(old.paths, pdfs.paths) {
		app.index.wikiPDFs = &pdfs
		app.previewPane.refreshPending = true
	}
	if app.index.wikiMedia == nil || !maps.Equal(*app.index.wikiMedia, media) {
		app.index.wikiMedia = &media
		app.previewPane.refreshPending = true
	}
	app.recentPaths = slices.DeleteFunc(app.recentPaths, func(relative string) bool { return !present[relative] })
	app.updateRecentMenu()
	app.updateVaultStatsMenu()
}

func (app *workspaceWindow) vaultFileCountFooter(c *mygoui.Context) {
	colors := app.vaultSectionColors(c)
	if app.vaultFileCountText == "" || app.vaultFileCountCached != app.vaultFileCount {
		app.vaultFileCountCached = app.vaultFileCount
		app.vaultFileCountText = strconv.Itoa(app.vaultFileCount) + " files"
	}
	mygoui.Row(c.Key("Vault file count")).Margin(0, 3, 0, 4).Height(22).Shrink(0).
		Padding(4, 12).AlignItems(mygoui.Center).Background(colors.headerFill).Children(func() {
		mygoui.Text(c, app.vaultFileCountText).Font("monospace").FontSize(11).
			TextColor(c.Theme().Text.Alpha(.75)).FixedLineHeight(14).SingleLine()
	})
}

func (app *workspaceWindow) recordRecent(relative string) {
	app.recentPaths = slices.DeleteFunc(app.recentPaths, func(existing string) bool { return existing == relative })
	app.recentPaths = slices.Insert(app.recentPaths, 0, relative)
	if len(app.recentPaths) > maxRecent {
		app.recentPaths = slices.Delete(app.recentPaths, maxRecent, len(app.recentPaths))
	}
	app.updateRecentMenu()
}

func (app *workspaceWindow) recentHeader(c *mygoui.Context) {
	count := strconv.Itoa(len(app.recentPaths))
	disclosure := "▸"
	if app.recentsOpen {
		disclosure = "▾"
	}
	button := mygoui.ButtonBase(c.Key("recents")).Height(27).Margin(0, 3, 0, 4).Padding(0, 12).
		Gap(6).Justify(mygoui.Start).Label("Recents, " + count).Expanded(app.recentsOpen).
		Disabled(app.modalOpen).OnClick(func() { app.recentsOpen = !app.recentsOpen })
	if app.blackout {
		button.Background(mygoui.RGB(17, 17, 19))
	}
	if button.Hovered() {
		button.Background(c.Theme().SurfaceHover).Radius(5)
	}
	button.Children(func() {
		mygoui.Text(c, disclosure).FontSize(12).TextColor(c.Theme().TextMuted)
		if app.blackout {
			chromeIconColor(c, "clock", 13, blackoutTitleInk)
		}
		mygoui.Text(c, "Recents").FontSize(12).Bold()
		mygoui.Spacer(c)
		mygoui.Text(c, count).FontSize(11).TextColor(c.Theme().TextMuted)
	})
}

const vaultRecentRowHeight = 39

func (app *workspaceWindow) recentRows(c *mygoui.Context) {
	for _, relative := range app.recentPaths {
		parent := path.Base(path.Dir(relative))
		if parent == "." {
			parent = filepath.Base(app.root)
		}
		title := app.noteLabel(path.Base(relative))
		button := mygoui.ButtonBase(c.Key("recent:"+relative)).Height(vaultRecentRowHeight).Shrink(0).MarginStart(2).
			Padding(0, 10).Justify(mygoui.Start).Label(title + ", " + parent).Tooltip(relative).
			Disabled(app.modalOpen).OnClick(func() { app.openVaultRow(relative, false) }).
			ContextMenu(func(menu *mygoui.Menu) { app.vaultFileMenu(menu, relative) })
		if button.Hovered() {
			button.Background(c.Theme().SurfaceHover).Radius(5)
		}
		button.Children(func() {
			mygoui.Column(c).Grow(1).MinWidth(0).Children(func() {
				mygoui.Text(c, title).FontSize(12).SingleLine().Ellipsis("…")
				mygoui.Text(c, parent).FontSize(11).SingleLine().Ellipsis("…").TextColor(c.Theme().TextMuted)
			})
		})
	}
}

func noteName(name string) string { return strings.TrimSuffix(name, path.Ext(name)) }

func (app *workspaceWindow) noteLabel(name string) string {
	if app.preferences.ShowExtension || !workspace.IsMarkdownPath(name) {
		return name
	}
	return noteName(name)
}

func (app *workspaceWindow) statusBar(c *mygoui.Context) {
	app.refreshDraft(false)
	p := app.studioPalette(c)
	bg, border := p.Canvas, p.HairlineSubtle
	if c.Preferences().HighContrast || app.blackout {
		bg, border = app.titleSurface(c), c.Theme().Border
	}
	mygoui.Toolbar(c, func() {
		mygoui.ScrollHorizontal(c.Key("breadcrumbs")).Grow(1).MinWidth(0).Height(18).Padding(0, 4).Gap(7.5).
			AlignItems(mygoui.Center).Label("Document path").Children(func() {
			parts, collapsed := app.documentBreadcrumbs()
			if len(parts) == 0 && collapsed == "" {
				mygoui.Text(c, app.title()).FontSize(11).TextColor(p.TextMuted).SingleLine()
				return
			}
			if collapsed != "" {
				mygoui.Text(c, "…").FontSize(11).FixedLineHeight(14).Size(9, 14).Shrink(0).
					TextColor(p.TextMuted).Tooltip(collapsed)
			}
			for index, part := range parts {
				if index > 0 || collapsed != "" {
					breadcrumbSeparator(c)
				}
				app.breadcrumb(c, part)
			}
		})
		// Subtle quiet command pill trigger (Incipit bottom search bar cue).
		cmdPill := mygoui.ButtonBase(c.Key("status-command-pill")).Height(20).Padding(0, 8).Radius(10).
			Gap(5).Center().Shrink(0).KeepFocus().
			Background(p.Page).Border(1, p.HairlineSubtle).
			Label("Open Command Dashboard").
			Tooltip(app.tr("Command Dashboard", "命令面板") + " (" + commandPaletteShortcut("⌘K") + ")").
			Disabled(app.modalOpen).OnClick(app.toggleCommandPalette)
		if cmdPill.Hovered() && !app.modalOpen {
			cmdPill.Background(p.Elevated).BorderColor(p.Hairline)
		}
		cmdPill.Children(func() {
			chromeIconColor(c, "magnifyingglass", 9, p.TextDim)
			mygoui.Text(c, applicationName).FontSize(10).FontWeight(550).TextColor(p.TextMuted).SingleLine().Role(mygoui.RoleNone)
			mygoui.Text(c, commandPaletteShortcut("⌘K")).FontSize(9).TextColor(p.TextDim).SingleLine().Role(mygoui.RoleNone)
		})
		if app.dirty() {
			mygoui.Text(c, "Unsaved changes").FontSize(11).TextColor(p.Regolith.Fg).Role(mygoui.RoleStatus)
		}
		tab := app.workspaceTab
		if tab.metricsWordsText == "" || tab.metricsCached != tab.metrics {
			tab.metricsCached = tab.metrics
			tab.metricsWordsText = strconv.Itoa(tab.metrics.Words)
			tab.metricsCharsText = strconv.Itoa(tab.metrics.Characters)
			tab.metricsReadText = strconv.Itoa(tab.metrics.ReadingMinutes) + " min"
		}
		statusCount(c, tab.metricsWordsText, "words")
		statusCount(c, tab.metricsCharsText, "chars")
		statusCount(c, tab.metricsReadText, "read")
	}).Height(statusBarHeight).Shrink(0).AlignItems(mygoui.Center).Padding(0, 12).
		Background(bg).BorderWidth(1, 0, 0, 0).BorderColor(border).
		Gap(10).Label("Document status")
}

func breadcrumbSeparator(c *mygoui.Context) {
	mygoui.Box(c).Size(4.5, 7.5).Center().Shrink(0).Role(mygoui.RoleImage).Label("Forward").
		Children(func() { chromeIconColor(c, "chevron.right", 9, c.Theme().TextMuted) })
}

func (app *workspaceWindow) breadcrumb(c *mygoui.Context, part workspaceBreadcrumb) {
	theme := c.Theme()
	symbol, ink := "folder", theme.TextMuted
	if part.file {
		symbol, ink = "doc.text", theme.Accent
	}
	if app.blackout && !c.Preferences().HighContrast {
		ink = blackoutTitleInk
		if part.file {
			ink = blackoutSourceHead
		}
	}
	mygoui.ButtonBase(c.Key(part.target)).Height(14).Shrink(0).Gap(4).KeepFocus().
		Label(part.label).Tooltip(part.target).Disabled(app.modalOpen || part.target == "").
		OnClick(func() { mygo.Shell.ShowItemInFolder(part.target) }).Children(func() {
		if part.home {
			sfsymbols.Symbol(c, "house").Size(10).Natural().Color(ink).
				Fallback(chromeIconFallbacks["folder"]).Role(mygoui.RoleNone).Margin(0, 1)
		} else {
			icon := chromeIconColor(c, symbol, 10, ink)
			if !part.file {
				icon.Margin(0, 1)
			}
		}
		mygoui.Text(c, part.label).FontSize(11).FixedLineHeight(14).SingleLine().Role(mygoui.RoleNone)
	})
}

func statusCount(c *mygoui.Context, count, unit string) {
	mygoui.Row(c).Gap(3).Shrink(0).AlignItems(mygoui.Center).Children(func() {
		mygoui.Text(c, count).FontSize(11).FontFeatures("tnum").SingleLine()
		mygoui.Text(c, unit).FontSize(11).SingleLine().TextColor(c.Theme().TextMuted)
	})
}

func (app *workspaceWindow) preview(c *mygoui.Context) {
	if !app.focusMode {
		app.previewToolbar(c)
	}
	if app.largePreviewPaused(c) {
		return
	}
	if app.pdfPreview.enabled && app.previewDocumentType() != documentHTML {
		app.pdfPreview.draw(c, app)
	} else if app.showsStartPage() {
		_, width := app.paneToolWidths(c)
		app.drawStartPreview(c, width)
	} else {
		app.previewPane.draw(c, app)
	}
}

func (app *workspaceWindow) modeChanged() {
	app.tableGrid = workspaceTableGrid{}
	app.wys.closeTableControls()
	app.wys.closeBlockControls()
	mode := app.displayedMode()
	app.focusSource = mode == sourceMode || mode == splitMode
	if mode == wysiwygMode {
		app.wys.queryResults = nil
		app.wys.focus = true
	} else if app.wys.images != nil || app.wys.queryResults != nil {
		app.wys.images = nil
		app.wys.queryResults = nil
		scheduleMemoryTrim(1500 * time.Millisecond)
	}
}

func (app *workspaceWindow) canUseWYSIWYG() bool {
	if app.draft == nil {
		return false
	}
	if app.document.Path == "" {
		return true
	}
	return workspace.IsMarkdownPath(app.document.Path)
}

func (app *workspaceWindow) setMode(mode int) {
	if app.draft == nil || app.modalOpen {
		return
	}
	if mode == wysiwygMode && !app.canUseWYSIWYG() {
		mode = sourceMode
	}
	previous := app.displayedMode()
	remountSource := !app.multiFile.active && (previous == previewMode || previous == wysiwygMode) && (mode == sourceMode || mode == splitMode)
	returnToSource := app.mode == previewMode && mode == sourceMode && app.maximizedPane == paneNotMaximized

	var wysiwygSourceOffset int
	var hasWYSIWYGOffset bool
	if previous == wysiwygMode && (mode == sourceMode || mode == splitMode) {
		wysiwygSourceOffset, hasWYSIWYGOffset = app.wys.sourceOffsetForCaret(app.draft)
	}
	var sourceCaretOffset int
	var hasSourceCaret bool
	if (previous == sourceMode || previous == splitMode) && mode == wysiwygMode && app.code != nil {
		sourceCaretOffset = app.code.Selection().End()
		hasSourceCaret = true
	}

	app.wys.flush(app)
	app.multiFile.active = false
	app.multiFile.editing = nil
	app.mode = mode
	app.maximizedPane = paneNotMaximized
	app.modeChanged()
	if remountSource {
		// EV-UI-325. Restore the initial Source position in the existing editor.
		if returnToSource && app.pendingConceptExcerpt == "" && app.code != nil {
			app.code.Select(0, 0)
			app.code.SetScrollY(0)
			app.focusVaultSearch = false
		} else if hasWYSIWYGOffset && app.pendingConceptExcerpt == "" && app.code != nil {
			clamped := min(max(0, wysiwygSourceOffset), app.draft.Len())
			app.code.Select(clamped, clamped)
			app.code.GoTo(app.draft.Pos(clamped))
		}
		app.revealPendingVaultConceptSource()
	} else if hasSourceCaret && mode == wysiwygMode {
		app.wys.focusSourceOffset(app, sourceCaretOffset)
	}
}

func (app *workspaceWindow) toggleFocus() {
	if app.draft != nil && !app.multiFile.active {
		app.tableGrid = workspaceTableGrid{}
		app.focusMode = !app.focusMode
	}
}

func (app *workspaceWindow) toggleOutline() {
	if app.draft == nil || app.modalOpen {
		return
	}
	if app.displayedMode() == previewMode && app.hasMarkdownPreviewOutline() {
		app.togglePreviewOutline()
		return
	}
	app.toggleInspector(inspectorOutline)
}

func (app *workspaceWindow) hasMarkdownPreviewOutline() bool {
	return app.draft != nil && !app.multiFile.active && !app.pdfPreview.enabled &&
		!app.showsStartPage() && app.previewDocumentType() == documentMarkdown
}

func (app *workspaceWindow) togglePreviewOutline() {
	if app.inspectorVisible && app.inspectorTab == inspectorOutline && app.outlineVisible {
		app.closeInspector()
		return
	}
	app.openInspector(inspectorOutline)
	app.outlineForPreview = true
}

func (app *workspaceWindow) togglePreview() {
	if app.multiFile.active {
		app.setMultiFileRendered(!app.multiFile.rendered)
		return
	}
	if !app.canUseWYSIWYG() {
		if app.displayedMode() == sourceMode {
			app.setMode(previewMode)
		} else {
			app.setMode(sourceMode)
		}
		return
	}
	if app.displayedMode() == wysiwygMode {
		app.setMode(sourceMode)
		return
	}
	app.setMode(wysiwygMode)
}

func (app *workspaceWindow) rebuildMenus() {
	for _, window := range app.documentWindows() {
		if window.win != nil && !window.win.IsDestroyed() {
			window.buildMenu()
		}
	}
}

type menuKeybindingSnapshot struct {
	initialized bool
	bindings    map[string]string
}

func (app *workspaceWindow) syncMenuKeybindings(c *mygoui.Context) {
	if app.preferences == nil {
		return
	}
	snap := mygoui.Local(c.Root(), "menu keybindings snapshot", func() menuKeybindingSnapshot {
		return menuKeybindingSnapshot{}
	})
	if !snap.initialized {
		snap.initialized = true
		snap.bindings = maps.Clone(app.preferences.Keybindings)
		return
	}
	if !maps.Equal(snap.bindings, app.preferences.Keybindings) {
		snap.bindings = maps.Clone(app.preferences.Keybindings)
		if app.win != nil && !app.win.IsDestroyed() {
			app.buildMenu()
		}
	}
}

func (app *workspaceWindow) buildMenu() {
	command := app.menuCommand
	recent := app.recentMenuItems()
	app.sourceHighlightMenu = &mygo.MenuItem{
		Label: app.sourceHighlightMenuLabel(), Accelerator: "CmdOrCtrl+Shift+H", Click: command(app.toggleSourceHighlighting),
	}
	app.moveTabMenu = &mygo.MenuItem{
		Label: "Move Tab to New Window", Disabled: len(app.tabs) < 2, Click: command(app.moveTabToNewWindow),
	}
	app.templates.saveMenu = &mygo.MenuItem{
		Label: "Save as Template...", Disabled: app.draft == nil, Click: command(app.saveAsTemplate),
	}
	app.menu = mygo.NewMenu([]*mygo.MenuItem{
		{Role: mygo.RoleAppMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleAbout},
			{Label: app.tr("Settings…", "设置…"), Accelerator: "CmdOrCtrl+,", Click: command(app.showSettings)},
			mygo.Separator(), {Role: mygo.RoleServices},
			mygo.Separator(), {Role: mygo.RoleHide}, {Role: mygo.RoleHideOthers}, {Role: mygo.RoleUnhide},
			mygo.Separator(), {Role: mygo.RoleQuit},
		}},
		{Label: "File", Submenu: []*mygo.MenuItem{
			{Label: "New Document", Accelerator: "CmdOrCtrl+N", Click: command(app.newDocument)},
			{Label: "New Tab", Accelerator: "CmdOrCtrl+T", Click: command(app.newTab)},
			{Label: "New Drawing", Click: command(app.newDrawing)},
			{Label: "New from Template", Submenu: app.templateMenuItems()},
			app.templates.saveMenu,
			mygo.Separator(),
			{Label: "Open…", Accelerator: "CmdOrCtrl+O", Click: command(app.filePicker)},
			{Label: "Open Recent", Submenu: recent},
			{Label: "Open Vault…", Click: command(app.chooseVault)},
			{Label: "Create Vault…", Click: command(app.createVault)},
			mygo.Separator(),
			{Label: "Save", Accelerator: "CmdOrCtrl+S", Click: app.saveFromMenu},
			{Label: "Save As…", Accelerator: "CmdOrCtrl+Alt+Shift+S", Click: command(func() {
				if app.permitsActiveDocument() {
					app.saveAs(app.workspaceTab, "", nil)
				}
			})},
			{Label: "Duplicate", Accelerator: "CmdOrCtrl+Shift+S", Click: command(func() {
				if relative := app.currentVaultPath(); relative != "" {
					app.duplicateNote(relative)
				}
			})},
			{Label: "Rename…", Click: command(func() {
				if relative := app.currentVaultPath(); relative != "" {
					app.renameNote(relative)
				}
			})},
			{Label: "Move To…", Click: command(func() {
				if relative := app.currentVaultPath(); relative != "" {
					app.chooseMoveFolder(relative)
				}
			})},
			{Label: "Revert to Saved…", Click: command(app.reloadNote)},
			{Label: "Browse Versions…", Click: command(app.showVersionHistory)},
			mygo.Separator(),
			{Label: "Quick Export PDF", Accelerator: "CmdOrCtrl+E", Click: command(app.quickExportPDF)},
			{Label: "Export…", Accelerator: "CmdOrCtrl+Shift+E", Click: command(app.showExport)},
			mygo.Separator(),
			{Label: "Close", Accelerator: "CmdOrCtrl+W", Click: app.closeWorkspaceCommand},
			{Label: "Close All", Accelerator: "CmdOrCtrl+Alt+W", Click: command(app.win.Close)},
		}},
		{Label: "Edit", Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleUndo}, {Role: mygo.RoleRedo}, mygo.Separator(),
			{Role: mygo.RoleCut}, {Role: mygo.RoleCopy}, {Role: mygo.RolePaste}, {Role: mygo.RoleSelectAll},
			mygo.Separator(),
			{Label: "Find…", Accelerator: "CmdOrCtrl+F", Click: command(func() { app.showFind(false) })},
			{Label: "Find and Replace…", Accelerator: "CmdOrCtrl+Alt+F", Click: command(func() { app.showFind(true) })},
			{Label: app.editCodeInLidelleLabel(), Click: command(func() {
				if action := app.editCodeInLidelleAction(); action != nil {
					action()
				}
			})},
			{Label: "Fold Selection", Accelerator: "CmdOrCtrl+.", Click: command(func() {
				if app.sourceEditing() {
					app.code.Run(editor.ToggleFold)
				}
			})},
		}},
		{Label: "Format", Submenu: []*mygo.MenuItem{
			{Label: "Increase Font Size", Accelerator: "CmdOrCtrl+Plus", Click: command(func() { app.changeFontSize(1) })},
			{Label: "Decrease Font Size", Accelerator: "CmdOrCtrl+-", Click: command(func() { app.changeFontSize(-1) })},
			{Label: "Reset Font Size", Accelerator: "CmdOrCtrl+0", Click: command(func() { app.changeFontSize(0) })},
		}},
		{Label: "View", Submenu: []*mygo.MenuItem{
			{Label: "Editor Only", Accelerator: "CmdOrCtrl+1", Click: command(func() { app.setMode(sourceMode) })},
			{Label: "Split View", Accelerator: "CmdOrCtrl+2", Click: command(func() { app.setMode(splitMode) })},
			{Label: "Preview Only", Accelerator: "CmdOrCtrl+3", Click: command(func() { app.setMode(previewMode) })},
			{Label: "WYSIWYG", Accelerator: "CmdOrCtrl+4", Click: command(func() { app.setMode(wysiwygMode) })},
			{Label: "Multi-file View", Click: command(app.toggleMultiFile)},
			mygo.Separator(),
			{Label: "Toggle Preview", Accelerator: "CmdOrCtrl+\\", Click: command(app.togglePreview)},
			{Label: "Toggle PDF Preview", Accelerator: "CmdOrCtrl+Shift+P", Click: command(app.togglePDFPreview)},
			{Label: "Toggle Vault Sidebar", Accelerator: app.preferences.menuAcceleratorFor("toggle-sidebar"), Click: command(app.toggleVaultSidebar)},
			{Label: "Toggle AI Panel", Accelerator: app.preferences.menuAcceleratorFor("toggle-ai"), Click: command(app.toggleAIWorkspace)},
			{Label: "Toggle Formatting Toolbar", Accelerator: app.preferences.menuAcceleratorFor("toggle-format-bar"), Click: command(app.toggleFormatToolbar)},
			{Label: "Toggle Properties", Accelerator: app.preferences.menuAcceleratorFor("toggle-properties"), Click: command(app.togglePropertiesPanel)},
			{Label: "Toggle Status Bar", Click: command(app.toggleStatusBar)},
			{Label: "Toggle Snippets", Accelerator: "CmdOrCtrl+Alt+S", Click: command(app.toggleSnippets)},
			{Label: "Toggle Outline", Accelerator: app.preferences.menuAcceleratorFor("toggle-outline"), Click: command(app.toggleOutline)},
			{Label: "Toggle Focus Mode", Accelerator: app.preferences.menuAcceleratorFor("toggle-focus-mode"), Click: command(app.toggleFocus)},
			app.sourceHighlightMenu,
			{Role: mygo.RoleToggleFullScreen},
		}},
		{Label: "Insert", Submenu: app.nativeInsertMenu()},
		{Label: "Vault", Submenu: []*mygo.MenuItem{
			{Label: "New Folder…", Click: command(func() { app.createFolder(".", false) })},
			app.installVaultStatsMenu(),
			{Label: "Restore Example Vault", Click: command(app.restoreExampleVault)},
			{Label: "Refresh Vault", Click: command(app.refreshVault)},
			{Label: "Reveal Vault in File Manager", Click: command(app.revealVault)},
			{Label: "Open Vault Trash", Click: command(app.openVaultTrash)},
			{Label: "Graph", Click: command(func() {
				if app.vault != nil {
					app.toggleGraph()
				}
			})},
		}},
		{Role: mygo.RoleWindowMenu, Submenu: []*mygo.MenuItem{
			{Role: mygo.RoleMinimize}, {Role: mygo.RoleZoom},
			mygo.Separator(),
			{Label: "Show Previous Tab", Accelerator: "Ctrl+Shift+Tab", Click: command(func() { app.moveTab(-1) })},
			{Label: "Show Next Tab", Accelerator: "Ctrl+Tab", Click: command(func() { app.moveTab(1) })},
			app.moveTabMenu,
			mygo.Separator(), {Role: mygo.RoleFront},
		}},
		{Label: app.tr("Help", "帮助"), Submenu: []*mygo.MenuItem{
			{Label: applicationName + " " + app.tr("Help", "帮助"), Click: command(app.showFeatureGuide)},
			{Label: app.userGuideTitle(), Click: command(func() { app.openUserGuide(0, false) })},
			markdownSyntaxGuideMenuItem(app.interfaceLanguage()),
			mygo.Separator(),
			{Label: app.tr("Keyboard Shortcuts", "键盘快捷键"), Accelerator: "CmdOrCtrl+Shift+/", Click: command(app.showShortcuts)},
			{Label: app.tr("Show Welcome", "显示欢迎页"), Click: command(app.showWelcome)},
		}},
	})
	app.win.SetMenu(app.menu)
	app.updateRecentMenu()
	app.updateVaultStatsMenu()
}
