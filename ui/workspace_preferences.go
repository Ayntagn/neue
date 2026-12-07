package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/mdshortcuts"
	"cyberwriter/internal/core/vaultcontext"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
)

const (
	windowMaterialFrosted     = "frosted"
	windowMaterialLiquidGlass = "glass"
	windowMaterialClearGlass  = "clear"
	windowMaterialSolid       = "solid"

	uiDensityCompact     = "compact"
	uiDensityComfortable = "comfortable"
	uiDensitySpacious    = "spacious"

	cursorShapeBar       = "bar"
	cursorShapeBlock     = "block"
	cursorShapeUnderline = "underline"
)

type workspaceAppearancePreset struct {
	Name              string              `json:"name"`
	Appearance        workspaceAppearance `json:"appAppearance"`
	PreviewThemeID    string              `json:"selectedThemeId"`
	EditorTheme       string              `json:"editorThemeRawValue,omitempty"`
	AccentColor       string              `json:"accentColor,omitempty"`
	WindowMaterial    string              `json:"windowMaterial,omitempty"`
	UIDensity         string              `json:"uiDensity,omitempty"`
	ShowFormatToolbar bool                `json:"showFormatToolbar,omitempty"`
	HideStatusBar     bool                `json:"hideStatusBar,omitempty"`
	CompactTabBar     bool                `json:"compactTabBar,omitempty"`
	SourceProseWidth  int                 `json:"sourceProseWidth,omitempty"`
	PreviewMaxWidth   int                 `json:"previewMaxWidth,omitempty"`
	PreviewFontSize   int                 `json:"previewFontSize,omitempty"`
}

func normalizedWindowMaterial(material string) string {
	switch material {
	case windowMaterialSolid, windowMaterialFrosted, windowMaterialLiquidGlass, windowMaterialClearGlass:
		return material
	default:
		return windowMaterialFrosted
	}
}

func windowVibrancyForMaterial(material string) mygo.Vibrancy {
	if runtime.GOOS != "darwin" {
		if normalizedWindowMaterial(material) == windowMaterialLiquidGlass && runtime.GOOS == "windows" {
			return mygo.VibrancyGlass
		}
		return mygo.VibrancyNone
	}
	switch normalizedWindowMaterial(material) {
	case windowMaterialSolid:
		return mygo.VibrancyNone
	case windowMaterialLiquidGlass:
		return mygo.VibrancyGlass
	case windowMaterialClearGlass:
		return mygo.VibrancyGlassClear
	default:
		return mygo.VibrancySidebar
	}
}

func normalizedUIDensity(density string) string {
	switch density {
	case uiDensityCompact, uiDensityComfortable, uiDensitySpacious:
		return density
	default:
		return uiDensityComfortable
	}
}

func normalizedCursorShape(shape string) string {
	switch shape {
	case cursorShapeBar, cursorShapeBlock, cursorShapeUnderline:
		return shape
	default:
		return cursorShapeBar
	}
}

type workspacePreferences struct {
	InterfaceLanguage           workspaceLanguage           `json:"interfaceLanguage,omitempty"`
	Appearance                  workspaceAppearance         `json:"appAppearance"`
	AccentColor                 string                      `json:"accentColor,omitempty"`
	WindowMaterial              string                      `json:"windowMaterial,omitempty"`
	UIDensity                   string                      `json:"uiDensity,omitempty"`
	ShowFormatToolbar           bool                        `json:"showFormatToolbar,omitempty"`
	HideStatusBar               bool                        `json:"hideStatusBar,omitempty"`
	CompactTabBar               bool                        `json:"compactTabBar,omitempty"`
	SourceProseWidth            int                         `json:"sourceProseWidth,omitempty"`
	PreviewFontSize             int                         `json:"previewFontSize,omitempty"`
	PreviewMaxWidth             int                         `json:"previewMaxWidth,omitempty"`
	CursorShape                 string                      `json:"cursorShape,omitempty"`
	TabSize                     int                         `json:"tabSize,omitempty"`
	DisableAutoCloseBrackets    bool                        `json:"disableAutoCloseBrackets,omitempty"`
	AppearancePresets           []workspaceAppearancePreset `json:"appearancePresets,omitempty"`
	Keybindings                 map[string]string           `json:"keybindings,omitempty"`
	PreviewThemeID              string                      `json:"selectedThemeId"`
	CalloutStyles               []callout.Style             `json:"calloutStyles,omitempty"`
	UserStylesheetEnabled       bool                        `json:"userStylesheetEnabled,omitempty"`
	LoadObsidianSnippets        bool                        `json:"loadObsidianSnippets,omitempty"`
	NearestPictureFolder        bool                        `json:"nearestPictureFolder,omitempty"`
	Homepage                    string                      `json:"homepage,omitempty"`
	OpenHomepageOnLaunch        bool                        `json:"openHomepageOnLaunch,omitempty"`
	DailyNotesFolder            string                      `json:"dailyNotesFolder,omitempty"`
	Bookmarks                   map[string][]string         `json:"bookmarks,omitempty"`
	LineNumbers                 bool                        `json:"lineNumbers"`
	TypewriterMode              bool                        `json:"typewriterMode"`
	TypewriterPosition          float64                     `json:"typewriterPosition"`
	TypewriterHighlightLine     bool                        `json:"typewriterHighlightLine,omitempty"`
	AutoIndentParagraphs        bool                        `json:"autoIndentParagraphs,omitempty"`
	EasyTypingSpacing           bool                        `json:"easyTypingSpacing,omitempty"`
	MarkdownShortcuts           mdshortcuts.Config          `json:"markdownShortcuts,omitzero"`
	FontSize                    int                         `json:"fontSize"`
	EditorFont                  string                      `json:"editorFontFamily"` // Empty explicitly selects System Mono.
	EditorLineHeight            float64                     `json:"editorLineHeight,omitempty"`
	EditorTheme                 string                      `json:"editorThemeRawValue,omitempty"`
	DisableSyntaxHighlighting   bool                        `json:"debugDisableHighlighting,omitempty"`
	SpellCheckEnabled           bool                        `json:"spellCheckEnabled"`
	CollapseHexColors           bool                        `json:"collapseHexColors,omitempty"`
	PreferredInputDeviceUID     string                      `json:"preferredInputDeviceUID,omitempty"`
	AIStreamIntoEditor          bool                        `json:"aiStreamIntoEditor"`
	AIConnection                workspaceAISavedConnection  `json:"aiConnection,omitzero"`
	AISystemPrompt              *string                     `json:"aiSystemPrompt,omitempty"`
	AIProfiles                  []workspaceAIProfile        `json:"aiProfiles"`
	AIActiveProfile             string                      `json:"aiActiveProfile,omitempty"`
	AIContextLimitPreset        string                      `json:"aiContextLimitPreset,omitempty"`
	AICustomContextLimit        int                         `json:"aiCustomContextLimit,omitempty"`
	AIContextMessageLimit       int                         `json:"aiContextMessageLimit,omitempty"`
	AIChatRawText               bool                        `json:"aiChatRawText,omitempty"`
	AIVaultContextEnabled       bool                        `json:"aiVaultContextEnabled,omitempty"`
	AIVaultContextAutoUpdate    *bool                       `json:"aiVaultContextAutoUpdate,omitempty"`
	AIVaultContextSendStructure bool                        `json:"aiVaultContextSendStructure,omitempty"`
	AIVaultContextDepth         vaultcontext.Depth          `json:"aiVaultContextDepth,omitempty"`
	AIPanelRight                bool                        `json:"aiPanelOnRight,omitempty"`
	ShowWelcomeOnLaunch         bool                        `json:"showWelcomeOnLaunch,omitempty"`
	RecentDocuments             []string                    `json:"recentDocuments,omitempty"`
	ScrollSyncEnabled           bool                        `json:"scrollSyncEnabled"`
	UseLineBasedScrollSync      bool                        `json:"useLineBasedScrollSync"`
	ScrollPastEnd               bool                        `json:"scrollPastEnd"`
	PreviewPreserveSoftBreaks   bool                        `json:"previewPreserveSoftBreaks,omitempty"`
	PDFPreviewGridLayout        bool                        `json:"pdfPreviewGridLayout"`
	NumberFigures               bool                        `json:"numberFigures,omitempty"`
	ShowExtension               bool                        `json:"showExtension"`
	VaultShowAllFiles           bool                        `json:"vaultShowAllFiles,omitempty"`
	VaultFileOrders             map[string]vaultFileOrder   `json:"vaultFileOrders,omitempty"`
	SidebarClickNewWindow       bool                        `json:"sidebarClickNewWindow,omitempty"`
	DrawingsOpenSeparately      bool                        `json:"drawingsOpenSeparately"`
	NewInVault                  bool                        `json:"newInVault"`
	DefaultView                 int                         `json:"defaultView"`
	Graph3D                     bool                        `json:"graphInline3D,omitempty"`
	GraphClustered              bool                        `json:"graphClustered"`
	GraphColorNodesByTag        bool                        `json:"graphColorNodesByTag"`
	GraphShowStats              bool                        `json:"graphShowStats,omitempty"`
	GraphShape                  graphShape                  `json:"graphShape,omitempty"`
	TagsColoredByHash           bool                        `json:"tagsColoredByHash"`
	VaultTagsExpanded           bool                        `json:"vaultTagsExpanded,omitempty"`
	VaultBacklinksExpanded      bool                        `json:"vaultBacklinksExpanded,omitempty"`
	VaultMentionsExpanded       bool                        `json:"vaultMentionsExpanded,omitempty"`
	WindowStates                map[string]mygo.WindowState `json:"windowStates,omitempty"`
	Export                      workspaceExportPreferences  `json:"export"`
	RecentVaults                []string                    `json:"recentVaults,omitempty"`
	APIAllowedHosts             []string                    `json:"apiAllowedHosts,omitempty"`
	Session                     savedSession                `json:"session"`

	VaultEmbeddingsOfferDecisions map[string]string `json:"vaultEmbeddingsOfferDecisions,omitempty"`
}

type savedSession struct {
	Vault string `json:"vault,omitempty"`
	savedWindow
	OtherWindows []savedWindow `json:"otherWindows,omitempty"`
}

type savedWindow struct {
	Notes       []savedTab      `json:"notes,omitempty"`
	Active      string          `json:"active,omitempty"`
	ActiveRoot  string          `json:"activeRoot,omitempty"`
	ActiveTab   int             `json:"activeTab,omitempty"` // One-based position in Notes.
	Recent      []string        `json:"recent,omitempty"`
	PreviewZoom int             `json:"previewZoomLevel,omitempty"`
	MultiFile   *savedMultiFile `json:"multiFile,omitempty"`
}

type savedMultiFile struct {
	Rendered    bool                 `json:"rendered,omitempty"`
	Arrangement multiFileArrangement `json:"arrangement,omitempty"`
}

type savedTab struct {
	Path string `json:"path"`
	Root string `json:"root,omitempty"`
	Mode int    `json:"mode"`
}

func preferenceFile() (string, error) {
	if dir := os.Getenv("CYBERWRITER_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "settings.json"), nil
	}
	dir, err := os.UserConfigDir()
	return filepath.Join(dir, "CyberWriter Workspace", "settings.json"), err
}

func loadWorkspacePreferences() (workspacePreferences, error) {
	defaults := workspacePreferences{
		Appearance: appearanceSystem, WindowMaterial: windowMaterialFrosted, UIDensity: uiDensityComfortable,
		CursorShape: cursorShapeBar, TabSize: 4,
		PreviewThemeID: systemPreviewThemeID,
		DefaultView:    wysiwygMode, EditorTheme: systemSourceThemeID, TypewriterPosition: 0.5,
		EditorFont:        sourceFontDefaultFamily,
		ScrollSyncEnabled: true, ScrollPastEnd: true, AIStreamIntoEditor: true,
		SpellCheckEnabled:      true,
		DrawingsOpenSeparately: true,
		GraphClustered:         true, GraphShape: graphAuto, GraphColorNodesByTag: true, TagsColoredByHash: true,
		Export: workspaceExportPreferences{RememberLocation: true},
	}
	file, err := preferenceFile()
	if err != nil {
		return defaults, err
	}
	data, err := os.ReadFile(file)
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	preferences := defaults
	preferences.Appearance = ""
	legacy := struct {
		*workspacePreferences
		Appearance mygo.ThemeSource `json:"appearance"`
		Blackout   bool             `json:"blackout"`
	}{workspacePreferences: &preferences}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return defaults, err
	}
	switch preferences.Appearance {
	case appearanceStudioDark, appearanceStudioLight, appearanceCyber, appearanceBlackout, appearancePLATO, appearanceLight, appearanceDark, appearanceSystem:
	case "":
		switch {
		case legacy.Blackout:
			preferences.Appearance = appearanceBlackout
		case legacy.Appearance == mygo.ThemeLight:
			preferences.Appearance = appearanceLight
		case legacy.Appearance == mygo.ThemeDark:
			preferences.Appearance = appearanceDark
		case legacy.Appearance == mygo.ThemeSystem:
			preferences.Appearance = appearanceSystem
		default:
			preferences.Appearance = defaults.Appearance
		}
	default:
		preferences.Appearance = defaults.Appearance
	}
	preferences.PreviewThemeID = normalizedPreviewThemeID(preferences.PreviewThemeID)
	styles := preferences.CalloutStyles[:0]
	for _, row := range preferences.CalloutStyles {
		if style, err := callout.Normalize(row); err == nil {
			styles = upsertCalloutStyle(styles, style)
		}
	}
	preferences.CalloutStyles = styles
	if preferences.DefaultView < sourceMode || preferences.DefaultView > wysiwygMode {
		preferences.DefaultView = wysiwygMode
	}
	if preferences.FontSize != 0 {
		preferences.FontSize = min(sourceFontMax, max(sourceFontMin, preferences.FontSize))
	}
	preferences.EditorTheme = sourceThemeForID(preferences.EditorTheme).id
	preferences.WindowMaterial = normalizedWindowMaterial(preferences.WindowMaterial)
	preferences.UIDensity = normalizedUIDensity(preferences.UIDensity)
	preferences.CursorShape = normalizedCursorShape(preferences.CursorShape)
	if preferences.TabSize != 2 && preferences.TabSize != 4 && preferences.TabSize != 8 {
		preferences.TabSize = 4
	}
	if preferences.PreviewFontSize < 0 {
		preferences.PreviewFontSize = 0
	} else if preferences.PreviewFontSize > 0 {
		preferences.PreviewFontSize = min(24, max(12, preferences.PreviewFontSize))
	}
	if preferences.SourceProseWidth != 0 && preferences.SourceProseWidth != 680 && preferences.SourceProseWidth != 760 && preferences.SourceProseWidth != 880 {
		preferences.SourceProseWidth = 0
	}
	if preferences.PreviewMaxWidth != 0 && preferences.PreviewMaxWidth != -1 && preferences.PreviewMaxWidth != 680 && preferences.PreviewMaxWidth != 800 && preferences.PreviewMaxWidth != 960 {
		preferences.PreviewMaxWidth = 0
	}
	if len(preferences.Keybindings) > 0 {
		cleaned := make(map[string]string, len(preferences.Keybindings))
		for id, raw := range preferences.Keybindings {
			if _, known := findKeybindingSpec(id); !known {
				continue
			}
			trimmed := strings.TrimSpace(raw)
			if isValidCustomKeybinding(trimmed) {
				cleaned[id] = trimmed
			}
		}
		if len(cleaned) == 0 {
			preferences.Keybindings = nil
		} else {
			preferences.Keybindings = cleaned
		}
	}
	preferences.GraphShape = preferences.GraphShape.choice().id
	preferences.migrateAIProfiles()
	return preferences, nil
}

func (app *workspaceWindow) writePreferences() {
	if err := app.preferences.write(); err != nil {
		app.problem = fmt.Sprintf("Could not save workspace settings. %v", err)
	}
}

func (a *workspaceApplication) LoadWindowStates() (map[string]mygo.WindowState, error) {
	return maps.Clone(a.preferences.WindowStates), nil
}

func (a *workspaceApplication) SaveWindowStates(states map[string]mygo.WindowState) error {
	a.preferences.WindowStates = states
	return a.preferences.write()
}

func (p workspacePreferences) write() error {
	file, err := preferenceFile()
	if err != nil {
		return err
	}
	dir := filepath.Dir(file)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	pending, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(pending.Name())
	writeErr := json.NewEncoder(pending).Encode(p)
	if err := errors.Join(writeErr, pending.Close()); err != nil {
		return err
	}
	return os.Rename(pending.Name(), file)
}

func (app *workspaceWindow) persistSession() {
	app.preferences.Session = app.sessionSnapshot()
	app.writePreferences()
}

func (app *workspaceWindow) sessionSnapshot() savedSession {
	if app.application != nil {
		if active := app.application.activeWorkspace(); active != nil {
			app = active
		}
	}
	session := savedSession{Vault: app.root, savedWindow: app.windowSnapshot()}
	for _, window := range app.documentWindows() {
		if window != app {
			saved := window.windowSnapshot()
			if len(saved.Notes) != 0 {
				session.OtherWindows = append(session.OtherWindows, saved)
			}
		}
	}
	return session
}

func (app *workspaceWindow) windowSnapshot() savedWindow {
	session := savedWindow{Recent: slices.Clone(app.recentPaths), PreviewZoom: app.previewZoom}
	if app.multiFile.active {
		session.MultiFile = &savedMultiFile{Rendered: app.multiFile.rendered, Arrangement: app.multiFile.layout.arrangement}
	}
	for _, tab := range app.tabs {
		if tab.document.Path == "" {
			continue
		}
		saved := savedTab{Path: tab.document.Path, Root: tab.folderRoot, Mode: tab.mode}
		session.Notes = append(session.Notes, saved)
		if tab == app.workspaceTab {
			session.Active, session.ActiveRoot = saved.Path, saved.Root
			session.ActiveTab = len(session.Notes)
		}
	}
	return session
}

func (app *workspaceWindow) restoreWindow(session savedWindow) {
	app.previewZoom = normalizedPreviewZoom(session.PreviewZoom)
	tabs := make([]*workspaceTab, 0, len(session.Notes))
	var selected *workspaceTab
	for i, saved := range session.Notes {
		first, _, _ := strings.Cut(saved.Path, "/")
		if _, err := filepath.Localize(saved.Path); err != nil || saved.Path == "." || strings.EqualFold(first, workspace.TrashDirectory) {
			continue
		}
		tab := &workspaceTab{document: workspace.Document{Path: saved.Path}, deferred: true, mode: app.preferences.DefaultView}
		if saved.Mode >= sourceMode && saved.Mode <= wysiwygMode {
			tab.mode = saved.Mode
		}
		if saved.Root != app.root {
			tab.folderRoot = saved.Root
		}
		tabs = append(tabs, tab)
		if i+1 == session.ActiveTab || (session.ActiveTab == 0 && saved.Path == session.Active && saved.Root == session.ActiveRoot) {
			selected = tab
		}
	}
	app.recentPaths = slices.Clone(session.Recent)
	app.updateEntries(app.entries)
	if state := session.MultiFile; state != nil {
		app.multiFile.active, app.multiFile.rendered = true, state.Rendered
		app.multiFile.focusReader = state.Rendered
		if state.Arrangement <= multiFileRows {
			app.multiFile.layout.arrangement = state.Arrangement
		}
	}
	if len(tabs) == 0 {
		return
	}
	app.tabs = tabs
	if selected == nil {
		selected = tabs[0]
	}
	problem := app.loadMultiFileTabs()
	if !app.activateTab(selected) {
		problem = app.problem
		app.activateRemainingTab(0)
	}
	if app.multiFile.focusReader {
		app.focusSource = false
	}
	if problem != "" {
		app.problem = problem
	}
}

func (app *workspaceWindow) preferencesChanged() {
	app.writePreferences()
	for _, window := range app.documentWindows() {
		if window.win != nil && !window.win.IsDestroyed() {
			window.win.Invalidate()
		}
		if window.settings != nil && !window.settings.IsDestroyed() {
			window.settings.Invalidate()
		}
		window.invalidateGraphWindow()
	}
}
