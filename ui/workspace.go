package ui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"

	"cyberwriter/internal/core/aiworkspace"
	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/editor"
)

const applicationName = "object-N/A"

const (
	sourceMode = iota
	splitMode
	previewMode
	wysiwygMode
)

type workspaceWindow struct {
	application         *workspaceApplication
	win                 *mygo.Window
	menu                *mygo.Menu
	moveTabMenu         *mygo.MenuItem
	settings            *mygo.Window
	settingsTab         string
	shortcutsSheet      *mygo.Window
	preferences         *workspacePreferences
	blackout            bool
	vault               *workspace.Vault
	root                string
	entries             []workspace.Entry
	vaultTreeEntries    *vaultTreeSnapshot // Display order stays separate from the indexed entries.
	vaultTree           vaultTreeState
	vaultFileCount      int
	vaultFileCountCached int
	vaultFileCountText   string
	vaultVisible        bool
	sidebarTab          workspaceSidebarTab
	ai                  workspaceAI
	aiVaultContext      *workspaceAIVaultContext
	aiVaultBuildSheet   *workspaceAIVaultBuildSheet
	aiVaultMapBusy      bool
	aiVaultMapProblem   string
	aiConnectionForm    workspaceAIConnectionForm
	aiSettingsPrepared  bool
	aiServiceRequest    *aiSettingsRequest
	aiServiceResults    []aiworkspace.LocalServiceResult
	aiModelRequest      *aiSettingsRequest
	aiTestRequest       *aiSettingsRequest
	fileSearch          string
	focusVaultSearch    bool
	sidebarSearch       vaultSidebarSearch
	recentPaths         []string
	recentSlots         []*mygo.MenuItem
	sourceHighlightMenu *mygo.MenuItem
	recentsOpen         bool
	index               workspaceIndex
	graph               workspaceGraph
	mentions            workspaceMentions
	glow                workspaceGlow
	vaultMapBuilding    bool
	vaultHealthBuilding bool
	vaultStatsBuilding  bool
	vaultStatsMenuItem  *mygo.MenuItem
	vaultGuideOpen      bool
	vaultSetup          *vaultSetupState

	vaultEmbeddingOfferPath string
	deferredVaultOffers     map[string]bool
	obsidianCalloutRoot     string
	obsidianCalloutStyles   []callout.Style

	*workspaceTab
	tabs            []*workspaceTab
	revealActiveTab bool

	documentEdited          bool
	focusSource             bool
	focusMode               bool
	outlineVisible          bool
	outlineForPreview       bool
	findMode                findMode
	split                   workspaceSplitState
	multiFile               workspaceMultiFile
	previewZoom             int
	previewPane             workspacePreview
	nativeNoteReaders       []*nativePreviewNoteDependencies
	nativeImageReaders      []*nativePreviewImages
	svgPreview              *workspaceSVGPreview
	noteDropDownload        func(context.Context, string) ([]byte, error)
	pdfPreview              workspacePDFPreview
	snippets                workspaceSnippets
	markdownShortcutSession markdownShortcutSession
	sourceFence             sourceFenceCompletion
	templates               workspaceTemplates
	commandPalette          workspaceCommandPalette
	quickSwitcher           workspaceQuickSwitcher
	quickActions            workspaceQuickActions
	quickActionRoute        quickActionDestination
	presentation            *workspacePresentation
	apiHistory              *workspaceAPIHistory

	modalOpen      bool
	tableEditor    *workspaceTableEditor
	tableGrid      workspaceTableGrid
	closeConfirmed bool
	problem        string

	chartSubscriptions map[*vaultChartSubscription]struct{}
}

type workspaceTab struct {
	document              workspace.Document
	deferred              bool // A restored path whose editor has yet to be opened.
	templateTitle         string
	initialEmptyTab       bool
	startTitleFromSource  bool
	inspection            bool
	userGuide             bool
	largePreview          workspaceLargePreview
	storage               *workspace.Vault // An individually opened note outside the Vault.
	folderRoot            string
	draft                 *editor.Buffer
	code                  *editor.State
	text                  string
	textSnapshot          editor.Snapshot
	metricsSnapshot       editor.Snapshot
	metadataVersion       uint64
	metrics               workspace.TextMetrics
	metricsCached         workspace.TextMetrics
	metricsWordsText      string
	metricsCharsText      string
	metricsReadText       string
	sourceThemeFallback   *editor.Theme
	sourceThemeCacheKey   sourceThemeCacheKey
	sourceThemeCache      editor.Theme
	sourceThemeCached     bool
	sourceHex             sourceHexColors
	sourceSpell           *sourceSpellCheck
	mode                  int
	autoSave              workspaceAutoSave
	maximizedPane         paneMaximization
	outlineCache          outlineCache
	wys                   workspaceWYSIWYG
	previewAnchor         string
	previewRevealLine     int
	previewOutline        previewOutlineTarget
	pendingConceptExcerpt string
	previewThemeID        string
	quickPDFStylesheet    string
	quickPDFForm          exportPageForm
	quickPDFNumberFigures bool
	quickPDFFigureCounter int
	documentType          workspaceDocumentType
	drawing               *workspaceDrawing
	drawingVault          bool
	properties            workspaceProperties
	aiContext             *workspaceAIContext
	apiRequests           map[*apiRequestTarget]context.CancelFunc
	externalCode          *externalCodeEdit
}

// Run opens the workspace window and runs the MyGo event loop.
func Run(initialVault string) error {
	if err := registerPreviewStaticProtocol(); err != nil {
		return err
	}
	if err := registerPreviewImageProtocol(); err != nil {
		return err
	}
	if err := registerPreviewPDFEmbedProtocol(); err != nil {
		return err
	}
	if err := registerPreviewMediaProtocol(); err != nil {
		return err
	}
	if err := registerPageAssetProtocol(); err != nil {
		return err
	}
	preferences, preferencesErr := loadWorkspacePreferences()
	application := &workspaceApplication{preferences: preferences}
	mygo.App.SetName(applicationName)
	mygo.App.SetWindowStateStore(application)
	mygo.App.WhenReady(func() {
		setWorkspaceAppIcon()
		mygo.Theme.SetSource(preferences.Appearance.themeSource())
		application.installSessionLifecycle()
		app, opened := application.prepareWorkspace(initialVault, preferences.Session)
		if preferencesErr != nil && app.problem == "" {
			app.problem = fmt.Sprintf("Could not load workspace settings. %v", preferencesErr)
		}
		application.activate(app)
		if opened {
			app.persistSession()
		}
		welcome := func() {
			if application.preferences.ShowWelcomeOnLaunch && !app.win.IsDestroyed() {
				app.showWelcome()
			}
		}
		if preferences.ShowSplashOnLaunch {
			application.playSplash(app.win, true, welcome)
		} else {
			app.win.Show()
			welcome()
		}
	})
	err := mygo.App.Run()
	for _, app := range slices.Clone(application.windows) {
		application.releaseWindow(app)
	}
	return errors.Join(err, application.closeErr)
}

func (app *workspaceWindow) openVault(root string) bool {
	return app.loadVault(root, false)
}

func (app *workspaceWindow) loadVault(root string, restoredExample bool) bool {
	abs, err := filepath.Abs(root)
	if err != nil {
		app.problem = fmt.Sprintf("Could not resolve the Vault directory %q. %v", root, err)
		return false
	}
	if !restoredExample && app.vault != nil && app.root == abs {
		return true
	}
	var vault *workspace.Vault
	if restoredExample {
		vault, err = workspace.Open(abs)
	} else {
		vault, err = app.vaultForFolder(abs)
	}
	if err != nil {
		app.problem = fmt.Sprintf("Could not open Vault %q. %v", abs, err)
		return false
	}
	entries, count, err := readWorkspaceEntries(vault, app.preferences.VaultShowAllFiles)
	if err != nil {
		app.problem = fmt.Sprintf("Could not list Vault %q. %v", abs, errors.Join(err, app.closeUnusedVault(vault)))
		return false
	}
	previous := make(map[*workspace.Vault]bool)
	for _, window := range app.documentWindows() {
		previous[window.vault] = true
		window.applyVault(abs, vault, entries, count, restoredExample)
	}
	for old := range previous {
		if err := app.closeUnusedVault(old); err != nil {
			app.problem = fmt.Sprintf("The new Vault is open. Could not close the previous Vault. %v", err)
		}
	}
	app.rememberVault(abs)
	app.invalidateGlow()
	return true
}

func (app *workspaceWindow) applyVault(abs string, vault *workspace.Vault, entries []workspace.Entry, count int, restoredExample bool) {
	app.wys.sync(app)
	app.waitForTabSaves(app.tabs)
	app.dismissQuickSwitcher()
	previous := app.vault
	previousContextRoot := app.aiVaultContextRoot()
	if restoredExample {
		app.rebindExampleTabs(abs, vault)
	}
	for _, tab := range app.tabs {
		tab.wys.queryResults = nil
		switch {
		case tab.storage == vault:
			tab.storage, tab.folderRoot = nil, ""
		case tab.deferred && tab.folderRoot == abs:
			tab.folderRoot = ""
		case previous != nil && tab.storage == nil && tab.folderRoot == "" && tab.document.Path != "":
			tab.folderRoot = app.root
			if !tab.deferred {
				tab.storage = previous
			}
		}
	}
	app.vault, app.root = vault, abs
	app.vaultEmbeddingOfferPath = normalizedVaultEmbeddingOfferPath(abs)
	if previousContextRoot != app.aiVaultContextRoot() {
		app.ai.vaultContextOverride = nil
		app.detachAIVaultContext(previousContextRoot)
	} else if previous != vault {
		state := app.aiVaultContextState()
		if state.request != nil && (state.request.kind == aiVaultBuild || state.request.kind == aiVaultLoad) {
			state.cancel()
		}
		if state.index == nil && state.request == nil {
			state.loaded = false
		}
	}
	app.vaultFileCount = count
	app.clearUnlinkedMentions()
	app.clearVaultSidebarSearch()
	app.recentPaths = nil
	app.recentsOpen = false
	app.stopVaultWatch()
	app.previewPane.watchChartFiles(app, nil)
	app.index = workspaceIndex{}
	app.vaultMapBuilding = false
	app.vaultHealthBuilding = false
	app.vaultStatsBuilding = false
	app.vaultGuideOpen = false
	app.closeGraphWindow()
	app.graph = workspaceGraph{}
	app.vaultTree = vaultTreeState{}
	app.vaultTreeEntries = nil
	app.updateEntries(entries)
	app.vaultVisible = true
	app.sidebarTab = workspaceFilesTab
	app.fileSearch = ""
	app.problem = ""
	if restoredExample {
		app.activateTab(app.workspaceTab)
	} else if app.folderRoot == "" && app.document.Path != "" {
		app.recordRecent(app.document.Path)
	}
	app.startVaultWatch()
	app.syncAIVaultContext()
	if app.win != nil && !app.win.IsDestroyed() {
		app.win.Invalidate()
	}
}

func (app *workspaceWindow) refreshVault() {
	if app.vault == nil {
		return
	}
	entries, count, err := readWorkspaceEntries(app.vault, app.preferences.VaultShowAllFiles)
	if err != nil {
		app.problem = fmt.Sprintf("Could not refresh Vault %q. %v", app.root, err)
		return
	}
	app.vaultFileCount = count
	app.updateEntries(entries)
	app.requestIndex()
	app.problem = ""
}

// textForSnapshot shares one flat string per draft revision among UI consumers.
func (tab *workspaceTab) textForSnapshot(snapshot editor.Snapshot) string {
	if tab.textSnapshot != snapshot {
		tab.text, tab.textSnapshot = snapshot.String(), snapshot
	}
	return tab.text
}

// Metrics only need the affected lines when the previous revision is known.
type metricDraft struct {
	editor.Snapshot
	flat string
}

func (s metricDraft) Slice(start, end int) string {
	if s.flat != "" {
		return s.flat[start:end]
	}
	return s.Snapshot.Slice(start, end)
}

func (tab *workspaceTab) metricDraft(snapshot editor.Snapshot) metricDraft {
	view := metricDraft{Snapshot: snapshot}
	if tab.textSnapshot == snapshot {
		view.flat = tab.text
	}
	return view
}

func (tab *workspaceTab) refreshDraft(needText bool) editor.Snapshot {
	if tab.draft == nil {
		return tab.textSnapshot
	}
	before := tab.metricDraft(tab.metricsSnapshot)
	snapshot, change, local := tab.draft.SingleChangeSince(before.Version())
	if needText {
		tab.textForSnapshot(snapshot)
	}
	if snapshot != before.Snapshot {
		if local {
			tab.metrics, local = workspace.UpdateTextMetrics(tab.metrics, before, tab.metricDraft(snapshot), change.OldStart, change.OldEnd, change.NewEnd)
		}
		if !local {
			tab.metrics = workspace.MeasureText(tab.textForSnapshot(snapshot))
		}
		tab.metricsSnapshot = snapshot
	}
	return snapshot
}

func (app *workspaceWindow) updateDraftMetadata(snapshot editor.Snapshot) {
	if app.metadataVersion == snapshot.Version() {
		return
	}
	app.metadataVersion = snapshot.Version()
	if app.inspection || workspace.IsDelimitedPreviewPath(app.document.Path) {
		app.largePreview.previewUnits = 0
		if snapshot.Len() > largePreviewLimit {
			app.largePreview.previewUnits = snapshot.UTF16Len()
		}
	}
	if (app.inspection || app.startTitleFromSource) && app.document.Path == "" {
		// Include a complete surrogate pair at the title's 5000-unit boundary.
		source := app.text
		if app.textSnapshot != snapshot {
			source = snapshot.Slice(0, snapshot.FromUTF16(5001))
		}
		title := workspace.FileInspectionTitle(source)
		if app.templateTitle != title {
			app.templateTitle = title
			if app.win != nil {
				app.win.SetTitle(title)
			}
		}
	}
}

func (app *workspaceWindow) workingText() string {
	if app.draft != nil {
		app.updateDraftMetadata(app.refreshDraft(true))
	}
	return app.text
}

func (tab *workspaceTab) dirty() bool {
	if tab.drawing != nil {
		return tab.drawing.dirty()
	}
	return tab.draft != nil && (tab.autoSave.needsSave || tab.draft.Modified() || tab.document.NeedsRecreation() ||
		tab.inspection && tab.document.Path == "")
}

func (app *workspaceWindow) syncDocumentEdited() {
	app.wys.sync(app)
	edited := app.dirty()
	if edited != app.documentEdited {
		if app.win != nil {
			app.win.SetDocumentEdited(edited)
		}
		app.documentEdited = edited
	}
}

func (app *workspaceWindow) save() bool {
	if !app.permitsActiveDocument() {
		return false
	}
	app.wys.flush(app)
	if app.draft != nil && app.document.Path == "" {
		app.saveAs(app.workspaceTab, "", nil)
		return false
	}
	tab := app.workspaceTab
	return app.saveTab(tab, func() { app.offerMissingDocumentSave(tab, nil) })
}

func (app *workspaceWindow) saveTab(tab *workspaceTab, onMissing func()) bool {
	app.waitForTabSave(tab)
	if !tab.dirty() {
		return true
	}
	if tab.drawing != nil {
		if err := tab.drawing.save(); err != nil {
			app.problem = fmt.Sprintf("Could not save %q. %v", tab.document.Path, err)
			return false
		}
		app.syncDocumentEdited()
		app.problem = ""
		return true
	}
	request := app.saveRequest(tab)
	snapshot := tab.draft.Snapshot()
	var result workspaceSaveResult
	if tab.inspection {
		result = request.writeText(tab.inspectionTextForSave())
	} else {
		result = request.writeSnapshot(snapshot)
	}
	if result.err != nil {
		if onMissing != nil && errors.Is(result.err, fs.ErrNotExist) {
			onMissing()
			return false
		}
		app.problem = fmt.Sprintf("Could not save %q. %v", tab.document.Path, result.err)
		return false
	}
	app.problem = ""
	app.publishTabSave(tab, request, result, snapshot.Version())
	return true
}

func (app *workspaceWindow) publishTabSave(tab *workspaceTab, request workspaceSaveRequest, result workspaceSaveResult, version uint64) {
	tab.document = result.document
	current := tab.draft.Snapshot()
	if current.Version() == version || snapshotMatchesSavedText(current, result.document.Text) {
		tab.draft.MarkSaved()
		tab.autoSave = workspaceAutoSave{draft: tab.draft, version: current.Version()}
	} else {
		// Undo can make the buffer match its old save point, even when a
		// different revision has since reached disk.
		tab.autoSave.needsSave, tab.autoSave.immediate = true, true
	}
	app.syncDocumentEdited()
	app.vaultFilesChanged(request.vault, result.document.Path)
	if app.index.watch == nil && tab.storage == nil && (request.previous.NeedsRecreation() || !workspace.IsMarkdownPath(result.document.Path)) {
		app.refreshVault()
	}
	app.reportSaveHistory(tab, result.historyErr)
}

func (app *workspaceWindow) beforeLeavingTabs(tabs []*workspaceTab, next func()) {
	if app.modalOpen {
		return
	}
	app.wys.flush(app)
	app.waitForTabSaves(tabs)
	first := slices.IndexFunc(tabs, (*workspaceTab).dirty)
	if first < 0 {
		next()
		return
	}
	tab := tabs[first]
	const (
		saveChanges = iota
		discardChanges
		cancel
	)
	app.modalOpen = true
	options := mygo.MessageOptions{
		Parent:             app.win,
		Type:               mygo.MessageWarning,
		Title:              "Unsaved changes",
		Message:            fmt.Sprintf("Save changes to %q?", tab.title()),
		Buttons:            []string{"Save", "Discard Changes", "Cancel"},
		DefaultButton:      saveChanges,
		CancelButton:       cancel,
		DestructiveButtons: []int{discardChanges},
	}
	go func() {
		choice, err := mygo.Dialog.Message(options)
		app.win.Update(func() {
			app.modalOpen = false
			if err != nil {
				app.problem = fmt.Sprintf("Could not show the save prompt. %v", err)
				return
			}
			switch choice.Button {
			case saveChanges:
				continueLeaving := func() { app.beforeLeavingTabs(tabs[first+1:], next) }
				if tab.document.Path == "" {
					app.saveAs(tab, "", continueLeaving)
					return
				}
				if app.saveTab(tab, func() { app.offerMissingDocumentSave(tab, continueLeaving) }) {
					continueLeaving()
				}
			case discardChanges:
				app.beforeLeavingTabs(tabs[first+1:], next)
			}
		})
	}()
}

func (app *workspaceWindow) closeRequested(event *mygo.CloseEvent) {
	app.wys.flush(app)
	app.waitForTabSaves(app.tabs)
	if app.closeConfirmed || (!app.modalOpen && !slices.ContainsFunc(app.tabs, (*workspaceTab).dirty)) {
		app.persistSession()
		return
	}
	event.PreventDefault()
	app.beforeLeavingTabs(app.tabs, func() {
		app.closeConfirmed = true
		app.win.Close()
		app.closeConfirmed = false
	})
}
