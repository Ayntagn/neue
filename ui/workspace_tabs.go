package ui

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"time"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func (tab *workspaceTab) title() string {
	if tab.document.Path == "" {
		if tab.templateTitle != "" {
			return tab.templateTitle
		}
		return "Untitled"
	}
	return path.Base(tab.document.Path)
}

func (app *workspaceWindow) blankTab() *workspaceTab {
	return &workspaceTab{
		mode: app.mode,
		wys:  workspaceWYSIWYG{size: app.wys.size, pageWidth: app.wys.pageWidth},
	}
}

func (app *workspaceWindow) setTabDocument(tab *workspaceTab, doc workspace.Document) {
	app.waitForTabSave(tab)
	if !app.multiFile.active || !multiFileTabEligible(tab) || doc.Path == "" || doc.Path != tab.document.Path {
		app.forgetMultiFileTab(tab)
	} else if app.multiFile.editing == tab {
		app.stopMultiFileRenderedEdit()
	}
	app.previewPane.detachTab(tab)
	if app.workspaceTab == tab {
		app.tableGrid = workspaceTableGrid{}
	}
	tab.cancelAPIRequests()
	tab.externalCode = nil
	tab.wys.reset()
	tab.drawing = nil
	tab.document = doc
	tab.deferred = false
	tab.autoSave = workspaceAutoSave{}
	app.reconcileAIContextDocument(tab)
	tab.templateTitle = ""
	tab.initialEmptyTab = false
	tab.startTitleFromSource = false
	tab.inspection = false
	tab.userGuide = false
	tab.largePreview = workspaceLargePreview{}
	tab.draft = editor.NewBuffer(doc.Text)
	tab.code = app.newSourceEditor(tab)
	tab.sourceThemeFallback = nil
	tab.sourceHex = sourceHexColors{}
	tab.textSnapshot = tab.draft.Snapshot()
	tab.text = doc.Text
	if tab.textSnapshot.Len() != len(doc.Text) {
		tab.text = tab.textSnapshot.String()
	}
	tab.metricsSnapshot = tab.textSnapshot
	tab.metadataVersion = tab.textSnapshot.Version()
	if workspace.IsDelimitedPreviewPath(doc.Path) {
		tab.largePreview.measure(doc.Text)
	}
	tab.metrics = workspace.MeasureText(tab.text)
	tab.maximizedPane = paneNotMaximized
	tab.outlineCache = outlineCache{}
	tab.previewAnchor = ""
	tab.previewRevealLine = 0
	tab.previewOutline = previewOutlineTarget{}
	tab.pendingConceptExcerpt = ""
	tab.previewThemeID = normalizedPreviewThemeID(app.preferences.PreviewThemeID)
	tab.quickPDFStylesheet = app.activeCustomStylesheet()
	tab.quickPDFNumberFigures, tab.quickPDFFigureCounter = app.preferences.NumberFigures, 0
	tab.quickPDFForm = exportPageForm{}
	if app.preferences.Export.RememberPDFSettings {
		tab.quickPDFForm = app.preferences.Export.rememberedPDFForm()
	}
	tab.documentType = workspaceDocumentType{}
}

func (app *workspaceWindow) loadDeferredTab(tab *workspaceTab) bool {
	if !tab.deferred {
		return true
	}
	storage := app.vault
	var err error
	if tab.folderRoot != "" {
		storage, err = app.vaultForFolder(tab.folderRoot)
	}
	var doc workspace.Document
	var drawing *workspaceDrawing
	if err == nil {
		switch {
		case storage == nil:
			err = errors.New("choose a Vault folder")
		case isDrawingPath(tab.document.Path):
			drawing, err = loadWorkspaceDrawing(storage, tab.document.Path)
		default:
			doc, err = storage.ReadTextDocument(tab.document.Path)
		}
	}
	if err != nil {
		_ = app.closeUnusedVault(storage)
		app.problem = fmt.Sprintf("Could not open %q. %v", tab.document.Path, err)
		return false
	}
	if storage == app.vault {
		tab.storage, tab.folderRoot = nil, ""
	} else {
		tab.storage = storage
	}
	if drawing != nil {
		app.setTabDrawing(tab, drawing)
	} else {
		app.setTabDocument(tab, doc)
	}
	return true
}

func (app *workspaceWindow) activateTab(tab *workspaceTab) bool {
	app.dismissQuickSwitcher()
	if app.multiFile.active && !multiFileTabCandidate(tab) {
		if index := slices.IndexFunc(app.tabs, multiFileTabEligible); index >= 0 {
			tab = app.tabs[index]
		}
	}
	if !app.loadDeferredTab(tab) {
		return false
	}
	if app.workspaceTab != tab || tab.draft == nil {
		app.closeAIContextReader()
	}
	if app.workspaceTab != tab {
		if app.multiFile.editing != nil {
			app.stopMultiFileRenderedEdit()
		} else {
			app.wys.flush(app)
		}
		app.wys.closeTableControls()
		app.wys.closeBlockControls()
		app.previewPane.detachTab(app.workspaceTab)
		app.pdfPreview.viewer.pauseRender()
		if prev := app.workspaceTab; prev != nil {
			prev.outlineCache = outlineCache{}
			prev.sourceHex = sourceHexColors{}
			prev.wys.images = nil
			prev.wys.queryResults = nil
			if prev.mode != wysiwygMode && prev.wys.session != nil {
				prev.wys.reset()
			}
			if prev.draft != nil && prev.dirty() {
				prev.text = ""
				prev.textSnapshot = editor.Snapshot{}
			}
		}
		app.workspaceTab = tab
		if app.pdfPreview.form.paper != "" {
			app.pdfPreview.form = app.documentPDFForm()
		}
	}
	app.revealActiveTab = true
	app.focusSource = false
	app.focusVaultSearch = false
	app.findMode = findClosed
	app.problem = ""
	app.templates.pendingNotice = ""
	if tab.folderRoot == "" && tab.document.Path != "" {
		app.recordRecent(tab.document.Path)
	}
	app.recordWelcomeDocument(tab)
	if tab.draft != nil {
		app.modeChanged()
	} else {
		app.focusMode = false
	}
	if win := app.win; win != nil {
		win.SetTitle(tab.title())
		win.SetRepresentedFile(app.absoluteDocument(tab))
		app.syncDocumentEdited()
	}
	app.updateMoveTabMenu()
	if item := app.templates.saveMenu; item != nil && item.IsEnabled() != (tab.draft != nil) {
		item.SetEnabled(tab.draft != nil)
	}
	app.invalidateGraphWindow()
	return true
}

func (app *workspaceWindow) updateMoveTabMenu() {
	if item := app.moveTabMenu; item != nil {
		item.SetEnabled(len(app.tabs) > 1)
	}
}

func (app *workspaceWindow) newTab() {
	if app.modalOpen {
		return
	}
	if app.multiFile.active {
		app.newDocument()
		return
	}
	tab := app.blankTab()
	app.setTabDocument(tab, workspace.Document{})
	app.tabs = append(app.tabs, tab)
	app.activateTab(tab)
}

func (app *workspaceWindow) openDocument(relativePath string) {
	app.openNote(relativePath, false)
}

func (app *workspaceWindow) openNote(relativePath string, newTab bool) {
	if app.multiFile.active {
		app.openNoteAt(relativePath, true, "")
		return
	}
	if isDrawingPath(relativePath) {
		app.openDrawing(relativePath, newTab)
		return
	}
	app.openNoteAt(relativePath, newTab, "")
}

func (app *workspaceWindow) openVaultRow(relativePath string, newTab bool) {
	app.openVaultRowFollowing(relativePath, newTab, nil)
}

func (app *workspaceWindow) openVaultRowFollowing(relativePath string, newTab bool, opened func()) {
	if app.modalOpen || app.vault == nil {
		return
	}
	if app.multiFile.active {
		app.openNoteWithFocus(relativePath, true, "", false, opened)
		return
	}
	if workspace.IsPDFPath(relativePath) {
		app.openVaultPDF(relativePath)
		return
	}
	if workspace.IsRasterImagePath(relativePath) {
		app.openVaultImage(relativePath)
		return
	}
	if isDrawingPath(relativePath) {
		app.openNote(relativePath, newTab)
		return
	}
	if workspace.IsMarkdownPath(relativePath) || workspace.IsSourceTextPath(relativePath) {
		keepSearchFocus := !newTab && vaultindex.TrimSidebarSearchQuery(app.fileSearch) != ""
		app.openNoteWithFocus(relativePath, newTab, "", keepSearchFocus, opened)
		return
	}
	app.openVaultFileInDefaultApp(relativePath)
}

func (app *workspaceWindow) openNoteAt(relativePath string, newTab bool, anchor string) {
	app.openNoteWithFocus(relativePath, newTab, anchor, false, nil)
}

func (app *workspaceWindow) openNoteWithFocus(relativePath string, newTab bool, anchor string, keepSearchFocus bool, opened func()) {
	if app.modalOpen || app.vault == nil {
		return
	}
	if app.multiFile.active {
		if !workspace.IsMarkdownPath(relativePath) {
			app.problem = multiFileMarkdownOnly
			return
		}
		newTab = app.draft != nil || app.drawing != nil
	}
	reveal := func() {
		if keepSearchFocus && app.vaultVisible && !app.showingProperties() && vaultindex.TrimSidebarSearchQuery(app.fileSearch) != "" {
			app.focusSource = false
			app.wys.focus = false
			app.focusVaultSearch = true
		}
		app.followPreviewAnchor(anchor)
		if opened != nil {
			opened()
		}
	}
	if tab := app.findVaultTab(relativePath); tab != nil {
		if (tab != app.workspaceTab || tab.deferred) && !app.activateTab(tab) {
			return
		}
		reveal()
		return
	}
	load := func() {
		doc, err := app.vault.ReadTextDocument(relativePath)
		if err != nil {
			app.problem = fmt.Sprintf("Could not open %q. %v", relativePath, err)
			return
		}
		tab := app.workspaceTab
		if newTab {
			tab = app.blankTab()
			app.tabs = append(app.tabs, tab)
		}
		app.releaseTabStorage(tab)
		app.setTabDocument(tab, doc)
		if workspace.IsSourceTextPath(relativePath) {
			tab.mode = splitMode
		}
		app.activateTab(tab)
		reveal()
	}
	if newTab {
		load()
		return
	}
	app.beforeLeavingTabs([]*workspaceTab{app.workspaceTab}, load)
}

func (app *workspaceWindow) closeTab(tab *workspaceTab) {
	if app.modalOpen {
		return
	}
	if !slices.Contains(app.tabs, tab) {
		return
	}
	if len(app.tabs) == 1 {
		app.win.Close()
		return
	}
	if tab.deferred {
		app.removeTab(tab)
		return
	}
	app.beforeLeavingTabs([]*workspaceTab{tab}, func() {
		app.removeTab(tab)
	})
}

func (app *workspaceWindow) removeTab(tab *workspaceTab) {
	index := slices.Index(app.tabs, tab)
	if index < 0 {
		return
	}
	app.waitForTabSave(tab)
	app.unlinkTab(index)
	tab.cancelAPIRequests()
	app.releaseTabStorage(tab)
	// Release heavy per-tab buffers promptly once closed.
	tab.draft = nil
	tab.code = nil
	tab.text = ""
	tab.document.Text = ""
	tab.wys.reset()
	tab.drawing = nil
	tab.outlineCache = outlineCache{}
	tab.sourceHex = sourceHexColors{}
	scheduleMemoryTrim(1 * time.Second)
	if tab == app.workspaceTab || len(app.tabs) == 0 {
		app.activateRemainingTab(index)
	} else {
		app.updateMoveTabMenu()
	}
}

func (app *workspaceWindow) activateRemainingTab(index int) {
	var problem string
	index = min(index, len(app.tabs)-1)
	for offset := range app.tabs {
		tab := app.tabs[(index+offset)%len(app.tabs)]
		if app.multiFile.active && tab.deferred && !multiFileTabCandidate(tab) {
			continue
		}
		if app.activateTab(tab) {
			if problem != "" {
				app.problem = problem
			}
			return
		}
		if problem == "" {
			problem = app.problem
		}
	}
	tab := app.blankTab()
	app.tabs = append(app.tabs, tab)
	app.activateTab(tab)
	if problem != "" {
		app.problem = problem
	}
}

func (app *workspaceWindow) unlinkTab(index int) {
	tab := app.tabs[index]
	app.forgetMultiFileTab(tab)
	app.previewPane.detachTab(tab)
	if tab == app.workspaceTab {
		app.pdfPreview.viewer.pauseRender()
	}
	if app.pdfPreview.returnTab == tab {
		app.pdfPreview.returnTab = nil
	}
	app.tabs = slices.Delete(app.tabs, index, index+1)
}

func (app *workspaceWindow) moveTab(direction int) {
	if app.modalOpen || len(app.tabs) < 2 {
		return
	}
	index := slices.Index(app.tabs, app.workspaceTab)
	var problem string
	for range app.tabs {
		index = (index + direction + len(app.tabs)) % len(app.tabs)
		if !app.multiFile.active || multiFileTabCandidate(app.tabs[index]) {
			if app.activateTab(app.tabs[index]) {
				if problem != "" {
					app.problem = problem
				}
				return
			}
			if problem == "" {
				problem = app.problem
			}
		}
	}
}

const (
	tabBarHeight        = ideTabBarHeight
	tabBarGap           = 0
	compactTabBarHeight = 28
	compactTabBarGap    = 0
)

func (app *workspaceWindow) compactTabBar() bool {
	return app != nil && app.preferences != nil && app.preferences.CompactTabBar
}

func (app *workspaceWindow) tabBarHeight() float32 {
	if app.compactTabBar() {
		return compactTabBarHeight
	}
	return tabBarHeight
}

func (app *workspaceWindow) tabBarGap() float32 {
	if app.compactTabBar() {
		return compactTabBarGap
	}
	return tabBarGap
}

func (app *workspaceWindow) tabBar(c *mygoui.Context) {
	// Tabs are integrated directly into the frameless 36pt IDE header strip.
	app.ideTabs(c)
}

func (app *workspaceWindow) ideTabs(c *mygoui.Context) {
	if len(app.tabs) == 0 || app.focusMode {
		return
	}
	p := app.studioPalette(c)
	current := slices.Index(app.tabs, app.workspaceTab)
	selected := current
	barHeight := app.tabBarHeight()
	itemHeight := barHeight - 6
	if itemHeight < 22 {
		itemHeight = 22
	}

	tabs := mygoui.TabsBase(c, &selected, len(app.tabs))
	tabs.List.Label("tab bar").Height(barHeight).MinWidth(0).Shrink(1).Gap(4).
		AlignItems(mygoui.Center).Children(func() {
		rail := mygoui.ScrollHorizontal(c).Role(mygoui.RoleNone).ScrollbarInsets(0).Scrollbars(false).
			Height(barHeight).MinWidth(0).Shrink(1).Gap(4).AlignItems(mygoui.Center).Clip()
		rail.Children(func() {
			for index, documentTab := range app.tabs {
				isActive := index == current
				slot := mygoui.Row(c.Key(documentTab)).Height(itemHeight).MinWidth(88).MaxWidth(210).Shrink(0)
				if isActive && app.revealActiveTab {
					slot.ScrollIntoView()
				}
				slot.Children(func() {
					item := tabs.Tab(index).Height(itemHeight).MinWidth(88).MaxWidth(210).
						Label(documentTab.title()).
						Disabled(app.modalOpen || app.multiFile.active && !multiFileTabCandidate(documentTab)).
						AlignItems(mygoui.Center).Justify(mygoui.Start).Gap(6).
						Padding(0, 24, 0, 10).Radius(8).ClipX()

					ink := p.TextMuted
					switch {
					case isActive:
						ink = p.TextHeading
						item.Background(p.Page).Border(1, p.HairlineSubtle)
					case item.Hovered():
						ink = p.TextPrimary
						item.Background(p.Page.Alpha(0.55))
					}

					var docTitleState *workspaceDocumentTitle
					var docTitleKey documentTitleIdentity
					canTitleActions := isActive && app.canShowDocumentTitleActions()
					if canTitleActions {
						absolute := app.absoluteDocument(documentTab)
						docTitleKey = documentTitleIdentity{tab: documentTab, path: absolute}
						docTitleState = mygoui.Local(slot, "ide-tab-doc-title", func() workspaceDocumentTitle {
							var st workspaceDocumentTitle
							if documentTitleMetadataSupported {
								st.readMetadata(absolute)
							}
							return st
						})
					}

					item.Children(func() {
						label := mygoui.Text(c, documentTab.title()).FontSize(12).TextColor(ink).
							SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						if isActive {
							label.FontWeight(600)
						}
						if canTitleActions && (item.Hovered() || docTitleState.flyout != nil || docTitleState.inline) {
							chromeIconColor(c, "chevron.down", 9, p.TextDim)
						}
					})

					if canTitleActions && item.Clicked() && !app.modalOpen {
						app.openDocumentTitlePopover(item.Bounds(), docTitleKey, docTitleState)
					}
					if canTitleActions && app.win == nil && docTitleState != nil {
						mygoui.PopoverBase(c, item, &docTitleState.inline, func(panel mygoui.Element) {
							panel.Size(documentTitlePopoverWidth, documentTitlePopoverHeight).
								AttachTo(item, mygoui.AnchorBottom, mygoui.AnchorTop).
								Background(p.Elevated).Border(1, p.Hairline).Radius(12)
							app.documentTitlePanel(c, docTitleKey, docTitleState)
						})
					}

					closeSize := float32(16)
					closeTop := (itemHeight - closeSize) / 2
					closeBtn := mygoui.ButtonBase(c.Key("close-tab")).Label("Close tab").
						Tooltip("Close "+documentTab.title()).
						Absolute().Right(5).Top(closeTop).Size(closeSize, closeSize).
						Center().Radius(5).KeepFocus().Disabled(app.modalOpen).
						OnClick(func() { app.closeTab(documentTab) })
					if closeBtn.Hovered() {
						closeBtn.Background(p.Inset)
					}
					closeBtn.Children(func() {
						switch {
						case item.Hovered() || closeBtn.Hovered() || closeBtn.FocusVisible():
							chromeIconColor(c, "xmark", 9.5, p.TextMuted)
						case documentTab.dirty():
							mygoui.Box(c).Size(6, 6).Radius(3).Background(p.Accent).Role(mygoui.RoleNone)
						}
					})
				})
			}
		})
		addBtn := mygoui.ButtonBase(c.Key("ide-new-tab")).Size(24, 24).Center().Shrink(0).
			Radius(7).Label("new tab").Tooltip(app.tr("New Tab", "新建标签页") + " (⌘T)").
			KeepFocus().Disabled(app.modalOpen).OnClick(app.newTab)
		addInk := p.TextMuted
		if addBtn.Hovered() {
			addBtn.Background(p.Page).Border(1, p.HairlineSubtle)
			addInk = p.TextHeading
		}
		addBtn.Children(func() {
			chromeIconColor(c, "plus", 12, addInk)
		})
	}).OnChange(func() {
		if !app.modalOpen && selected != current && selected >= 0 && selected < len(app.tabs) {
			app.activateTab(app.tabs[selected])
		}
	})
	app.revealActiveTab = false
	app.tabDropTarget(c, tabs.List, 8)
}

func tabWidth(windowWidth float32, count, index int) float32 {
	// EV-UI-037: the second tab starts at the midpoint, with space for the
	// add button deducted at the end. Extra tabs share the available rail.
	if count == 2 {
		if index == 0 {
			return windowWidth/2 - 11
		}
		return windowWidth/2 - 42
	}
	return max(104, (windowWidth-52-float32(count-1))/float32(count))
}
