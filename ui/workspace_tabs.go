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
	tabBarHeight        = 28
	tabBarGap           = 8
	compactTabBarHeight = 24
	compactTabBarGap    = 4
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
	if len(app.tabs) < 2 || app.focusMode {
		return
	}
	current := slices.Index(app.tabs, app.workspaceTab)
	selected := current
	theme := c.Theme()
	highContrast := c.Preferences().HighContrast
	useTranslucent := app.glassEnabled(c)
	dark := app.isDarkGlass(c)
	track, active, add, edge, inactiveText := theme.Surface, theme.SurfacePressed, theme.SurfaceHover, theme.Border, theme.TextMuted
	if app.blackout && !highContrast {
		// The dark archive supplies the tab colors. The regular, legible
		// navigation surface also works when native transparency is unavailable.
		track = mygoui.RGB(59, 59, 62)
		active = mygoui.RGB(48, 48, 51)
		add = mygoui.RGB(33, 33, 33)
		edge = mygoui.RGB(58, 58, 62)
		inactiveText = mygoui.RGB(174, 174, 178)
	} else if !dark && !highContrast {
		// Light mode: airy soft translucent rail with high-contrast inactive labels
		// and a crisp elevated white active pill (zero persistent OpEffect).
		track = theme.Text.Alpha(0.055)
		active = mygoui.RGBA(255, 255, 255, 0.92)
		add = theme.Text.Alpha(0.055)
		edge = theme.Border.Alpha(0.6)
		inactiveText = theme.Text.Alpha(0.72)
	}
	compact := app.compactTabBar()
	barHeight := app.tabBarHeight()
	barGap := app.tabBarGap()
	itemHeight := barHeight - 4
	railRadius := barHeight / 2
	itemRadius := itemHeight / 2
	closeSize, closeTop := float32(18), float32(3)
	addSize, addIcon := float32(30), float32(17)
	if compact {
		closeSize, closeTop = 16, 2
		addSize, addIcon = 24, 14
	}
	windowWidth, _ := c.Size()
	var totalTabWidth float32
	for index := range app.tabs {
		totalTabWidth += tabWidth(windowWidth, len(app.tabs), index)
	}
	if len(app.tabs) > 1 {
		totalTabWidth += float32(len(app.tabs) - 1)
	}
	availableRailWidth := windowWidth - 15 - 3 - addSize - 4
	overflowing := availableRailWidth > 0 && totalTabWidth > availableRailWidth

	mygoui.Column(c.Key("tab strip")).Height(barHeight + barGap).FillWidth().Shrink(0).Children(func() {
		tabs := mygoui.TabsBase(c, &selected, len(app.tabs))
		tabs.List.Label("tab bar").Height(barHeight).FillWidth().Gap(3).
			Padding(0, 7, 0, 8).AlignItems(mygoui.Center).Children(func() {
			rail := mygoui.ScrollHorizontal(c).Role(mygoui.RoleNone).ScrollbarInsets(0).Scrollbars(false).
				Height(barHeight).Grow(1).MinWidth(0).Padding(2).Gap(1).
				AlignItems(mygoui.Center).Radius(railRadius).Clip()
			switch {
			case highContrast:
				rail.Background(track).Border(1, edge)
			case dark && useTranslucent:
				rail.Background(track.Alpha(0.55)).
					Border(1, mygoui.RGBA(255, 255, 255, 0.08)).
					InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.08))
			case dark:
				rail.Background(track).Border(1, edge)
			default:
				rail.Background(track).Border(1, edge)
			}
			if overflowing && !highContrast {
				opaque := mygoui.RGB(0, 0, 0)
				rail.MaskLinearGradient(mygoui.LinearGradient{
					Angle: 90,
					Stops: []mygoui.GradientStop{
						{Color: mygoui.Transparent, At: 0},
						{Color: opaque, At: 0.03},
						{Color: opaque, At: 0.97},
						{Color: mygoui.Transparent, At: 1},
					},
				})
			}
			rail.Children(func() {
				for index, documentTab := range app.tabs {
					width := tabWidth(windowWidth, len(app.tabs), index)
					slot := mygoui.Row(c.Key(documentTab)).Size(width, itemHeight).Shrink(0)
					if index == current && app.revealActiveTab {
						slot.ScrollIntoView()
					}
					slot.Children(func() {
						item := tabs.Tab(index).Height(itemHeight).FillWidth().Label(documentTab.title()).
							Disabled(app.modalOpen || app.multiFile.active && !multiFileTabCandidate(documentTab)).
							AlignItems(mygoui.Center).Justify(mygoui.Center).
							Padding(0, 24).Radius(itemRadius).ClipX()
						ink := inactiveText
						if index == current {
							ink = theme.Text
							switch {
							case highContrast:
								item.Background(active).Border(1, edge)
							case dark && useTranslucent:
								item.Background(active.Alpha(0.88)).
									Border(1, mygoui.RGBA(255, 255, 255, 0.14)).
									InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.14))
							case dark:
								item.Background(active).Border(1, edge)
							default:
								item.Background(active).
									Border(1, mygoui.RGBA(0, 0, 0, 0.08)).
									Shadow(0, 1, 3, 0, mygoui.RGBA(0, 0, 0, 0.08)).
									InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.85))
							}
						} else if item.Hovered() {
							switch {
							case highContrast:
								item.Background(active)
							case dark:
								item.Background(active.Alpha(0.55))
							default:
								item.Background(mygoui.RGBA(255, 255, 255, 0.5))
							}
						}
						item.Children(func() {
							mygoui.Text(c, documentTab.title()).FontSize(11).TextColor(ink).
								SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
						})
						close := chromeControl(c, "Close tab", app.modalOpen).
							Tooltip("Close "+documentTab.title()).Absolute().Left(4).Top(closeTop).
							Size(closeSize, closeSize).KeepFocus().OnClick(func() { app.closeTab(documentTab) })
						close.Children(func() {
							switch {
							case item.Hovered() || close.Hovered() || close.FocusVisible() || highContrast:
								chromeIcon(c, "xmark", 11)
							case documentTab.dirty():
								mygoui.Box(c).Size(6, 6).Radius(3).Background(ink)
							}
						})
					})
				}
			})
			addBtn := chromeButtonIcon(c, "plus", "new tab", paneAction(!app.modalOpen, app.newTab), addIcon, theme.Text).
				Size(addSize, addSize).Radius(addSize / 2).Tooltip("New Tab")
			switch {
			case highContrast:
				addBtn.Background(add).Border(1, edge)
			case dark && useTranslucent:
				addBtn.Background(add.Alpha(0.72)).
					Border(1, mygoui.RGBA(255, 255, 255, 0.1)).
					InsetShadow(0, 1, 0, 0, mygoui.RGBA(255, 255, 255, 0.1))
			case dark:
				addBtn.Background(add).Border(1, edge)
			default:
				bg := add
				if addBtn.Hovered() {
					bg = theme.Text.Alpha(0.1)
				}
				addBtn.Background(bg).Border(1, edge)
			}
		}).OnChange(func() {
			if !app.modalOpen && selected != current && selected >= 0 && selected < len(app.tabs) {
				app.activateTab(app.tabs[selected])
			}
		})
		app.revealActiveTab = false
		app.tabDropTarget(c, tabs.List, railRadius)
	})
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
