package ui

import (
	"fmt"
	"runtime"
	"strings"

	"cyberwriter/internal/core/commandpalette"
	mygoui "github.com/egoist/mygo/ui"
)

type workspaceCommandPalette struct {
	open, focus, reveal bool
	query               string
	scope               string
	selected            int
	scroll              mygoui.ScrollState
	actions             map[commandPaletteKey]func()
}

var commandDashboardScopes = []string{
	"All",
	"View",
	"Formatting",
	"Headings",
	"Insert",
	"Document",
	"Vault",
	"AI",
	"App",
}

func commandDashboardColumns(windowWidth float32) int {
	switch {
	case windowWidth >= 1120:
		return 4
	case windowWidth >= 840:
		return 3
	case windowWidth >= 560:
		return 2
	default:
		return 1
	}
}

func commandPaletteScopeFor(match commandpalette.Match) string {
	switch match.Section {
	case "VIEW":
		return "View"
	case "HEADINGS":
		return "Headings"
	case "FORMATTING", "CSS STYLES", "INDENTATION":
		return "Formatting"
	case "LISTS", "BLOCKS", "LINKS & MEDIA", "TABLES", "DIAGRAMS":
		return "Insert"
	case "TEMPLATES":
		return "Document"
	case "EXPORT":
		switch match.Name {
		case "New Drawing",
			"New Folder",
			"Map Vault",
			"Vault Health Report",
			commandpalette.OpenHomepage,
			commandpalette.OpenDailyNote,
			commandpalette.OpenRandomNote,
			commandpalette.ToggleBookmark,
			commandpalette.ExtractSelectionToNote,
			"Save to Vault":
			return "Vault"
		default:
			return "Document"
		}
	case "AI":
		return "AI"
	case "SETTINGS", "HELP":
		return "App"
	default:
		return "App"
	}
}

func commandPaletteMatches(query, scope string) []commandpalette.Match {
	matches := commandpalette.Search(query)
	if scope == "" || scope == "All" {
		return matches
	}
	filtered := make([]commandpalette.Match, 0, len(matches))
	for _, match := range matches {
		if commandPaletteScopeFor(match) == scope {
			filtered = append(filtered, match)
		}
	}
	return filtered
}

func firstEnabledCommandIndex(matches []commandpalette.Match, actions map[commandPaletteKey]func()) int {
	for i, match := range matches {
		if actions[commandPaletteKey{match.Section, match.Name}] != nil {
			return i
		}
	}
	return 0
}

func (app *workspaceWindow) toggleCommandPalette() {
	if app.modalOpen {
		return
	}
	if app.commandPalette.open {
		app.dismissCommandPalette()
		return
	}
	app.dismissQuickSwitcher()
	focusWorkspaceSurface(app.win)
	actions := app.commandPaletteActions()
	matches := commandPaletteMatches("", "")
	app.commandPalette = workspaceCommandPalette{
		open: true, focus: true,
		selected: firstEnabledCommandIndex(matches, actions),
		actions:  actions,
	}
}

func (app *workspaceWindow) dismissCommandPalette() {
	app.commandPalette = workspaceCommandPalette{}
	if app.workspaceTab == nil {
		return
	}
	switch app.displayedMode() {
	case sourceMode, splitMode:
		app.focusSource = app.draft != nil
	case wysiwygMode:
		app.wys.focus = app.draft != nil
	case previewMode:
		if view := app.previewPane.view; view != nil && !view.IsDestroyed() {
			view.Focus()
		}
	}
}

func (app *workspaceWindow) executePaletteCommand(match commandpalette.Match) {
	action := app.commandPalette.actions[commandPaletteKey{match.Section, match.Name}]
	if action != nil {
		app.dismissCommandPalette()
		action()
	}
}

func (app *workspaceWindow) submitPaletteCommand() {
	palette := &app.commandPalette
	matches := commandPaletteMatches(palette.query, palette.scope)
	if palette.selected >= 0 && palette.selected < len(matches) {
		app.executePaletteCommand(matches[palette.selected])
	}
}

func (palette *workspaceCommandPalette) moveSelection(key mygoui.TextKey) bool {
	if key.Mods != 0 {
		return false
	}
	var delta int
	switch key.Key {
	case mygoui.KeyUp:
		delta = -1
	case mygoui.KeyDown:
		delta = 1
	default:
		return false
	}
	if matches := commandPaletteMatches(key.Text(), palette.scope); len(matches) != 0 {
		palette.selected = max(0, min(palette.selected+delta, len(matches)-1))
		palette.reveal = true
	}
	return true
}

type commandDashboardEntry struct {
	index int
	match commandpalette.Match
}

type commandDashboardSection struct {
	name    string
	entries []commandDashboardEntry
}

func groupCommandDashboardSections(matches []commandpalette.Match) []commandDashboardSection {
	var sections []commandDashboardSection
	for i, match := range matches {
		if len(sections) == 0 || sections[len(sections)-1].name != match.Section {
			sections = append(sections, commandDashboardSection{name: match.Section})
		}
		last := &sections[len(sections)-1]
		last.entries = append(last.entries, commandDashboardEntry{index: i, match: match})
	}
	return sections
}

func distributeCommandDashboardColumns(sections []commandDashboardSection, cols int) [][]commandDashboardSection {
	if len(sections) == 0 {
		return nil
	}
	if cols <= 1 || len(sections) == 1 {
		return [][]commandDashboardSection{sections}
	}
	if cols > len(sections) {
		cols = len(sections)
	}
	columns := make([][]commandDashboardSection, cols)
	weights := make([]int, cols)
	for _, sec := range sections {
		best := 0
		for col := 1; col < cols; col++ {
			if weights[col] < weights[best] {
				best = col
			}
		}
		columns[best] = append(columns[best], sec)
		weights[best] += 2 + len(sec.entries)
	}
	return columns
}

func (app *workspaceWindow) drawCommandPalette(c *mygoui.Context) {
	palette := &app.commandPalette
	if !palette.open {
		return
	}
	windowWidth, windowHeight := c.Size()
	containerWidth := min(windowWidth-96, float32(1100))
	if containerWidth < 280 {
		containerWidth = max(0, windowWidth-24)
	}
	topPad := float32(28)
	bottomPad := float32(20)
	dialogHeight := windowHeight - topPad - bottomPad
	if containerWidth <= 0 || dialogHeight <= 0 {
		return
	}

	p := app.studioPalette(c)
	matches := commandPaletteMatches(palette.query, palette.scope)
	if len(matches) == 0 {
		palette.selected = 0
	} else if palette.selected >= len(matches) {
		palette.selected = len(matches) - 1
	} else if palette.selected < 0 {
		palette.selected = firstEnabledCommandIndex(matches, palette.actions)
	}

	mygoui.Overlay(c, func() {
		mygoui.Box(c.Key("command palette backdrop")).Absolute().Top(0).Left(0).Size(windowWidth, windowHeight).
			Background(p.Canvas.Alpha(0.94)).OnClick(app.dismissCommandPalette).Role(mygoui.RoleNone)

		panel := mygoui.Column(c.Key("command palette")).Absolute().
			Top(topPad).Left((windowWidth - containerWidth) / 2).
			Width(containerWidth).Height(dialogHeight).Gap(14).
			Role(mygoui.RoleDialog).Label("Command Palette")
		if panel.OverlayShortcut(0, mygoui.KeyEscape) {
			app.dismissCommandPalette()
			c.Invalidate()
			return
		}
		panel.Children(func() {
			app.commandDashboardHeader(c, p, containerWidth, len(matches))
			app.commandDashboardScopeChips(c, p)
			app.commandDashboardBody(c, p, windowWidth, matches)
		})
	})
}

func (app *workspaceWindow) commandDashboardHeader(c *mygoui.Context, p studioPalette, containerWidth float32, count int) {
	palette := &app.commandPalette

	drawWordmark := func() {
		mygoui.Text(c, "object-N-A").FontSize(17).FontWeight(700).
			TextColor(p.TextHeading).SingleLine()
	}

	drawSearchPill := func(pillWidth float32) {
		mygoui.Row(c.Key("command dashboard search pill")).Width(pillWidth).Height(40).Shrink(0).
			Radius(20).Background(p.Page).Border(1, p.Accent).Padding(0, 16).Gap(10).
			AlignItems(mygoui.Center).Children(func() {
			mygoui.Text(c, ">").FontSize(15).FontWeight(600).
				TextColor(p.TextMuted).SingleLine().Role(mygoui.RoleNone)
			input := mygoui.TextInputBase(c.Key("command palette query"), &palette.query).
				Grow(1).MinWidth(0).Height(22).FontSize(14).TextColor(p.TextHeading).
				Label("Search commands...").Placeholder("Search commands...").
				OnTextKey(palette.moveSelection).OnSubmit(app.submitPaletteCommand).
				OnChange(func() {
					next := commandPaletteMatches(palette.query, palette.scope)
					palette.selected = firstEnabledCommandIndex(next, palette.actions)
					palette.scroll.Y = 0
				})
			if palette.focus {
				input.Focus()
				palette.focus = false
			}
		})
	}

	drawRightMeta := func() {
		mygoui.Text(c, fmt.Sprintf("%d commands", count)).FontSize(12).
			FontFeatures("tnum").TextColor(p.TextMuted).SingleLine()
		if palette.query != "" || palette.scope != "" {
			clearBtn := mygoui.ButtonBase(c.Key("command dashboard clear")).
				Height(24).Padding(0, 8).Radius(6).Center().Shrink(0).KeepFocus().
				Label("Clear").OnClick(func() {
				palette.query = ""
				palette.scope = ""
				next := commandPaletteMatches(palette.query, palette.scope)
				palette.selected = firstEnabledCommandIndex(next, palette.actions)
				palette.scroll.Y = 0
				palette.focus = true
			})
			if clearBtn.Hovered() {
				clearBtn.Background(p.Afterglow.Surface)
			}
			clearBtn.Children(func() {
				mygoui.Text(c, "Clear").FontSize(12).FontWeight(600).
					TextColor(p.Afterglow.Fg).SingleLine().Role(mygoui.RoleNone)
			})
		}
	}

	if containerWidth >= 720 {
		mygoui.Row(c.Key("command dashboard header")).FillWidth().Height(40).Shrink(0).
			AlignItems(mygoui.Center).Gap(16).Children(func() {
			mygoui.Row(c).Grow(1).MinWidth(0).AlignItems(mygoui.Center).Children(drawWordmark)
			drawSearchPill(440)
			mygoui.Row(c).Grow(1).MinWidth(0).Justify(mygoui.End).
				AlignItems(mygoui.Center).Gap(10).Children(drawRightMeta)
		})
		return
	}

	mygoui.Column(c.Key("command dashboard header compact")).FillWidth().Shrink(0).
		Gap(10).AlignItems(mygoui.Center).Children(func() {
		mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Gap(10).Children(func() {
			drawWordmark()
			mygoui.Spacer(c)
			drawRightMeta()
		})
		drawSearchPill(min(440, containerWidth))
	})
}

func (app *workspaceWindow) commandDashboardScopeChips(c *mygoui.Context, p studioPalette) {
	palette := &app.commandPalette
	mygoui.Row(c.Key("command dashboard scopes")).FillWidth().Shrink(0).
		Justify(mygoui.Center).AlignItems(mygoui.Center).Wrap().Gap(8).Children(func() {
		for _, chip := range commandDashboardScopes {
			active := (chip == "All" && palette.scope == "") || palette.scope == chip
			btn := mygoui.ButtonBase(c.Key("scope:"+chip)).
				Height(28).Padding(0, 12).Radius(14).Center().Shrink(0).KeepFocus().
				Label(chip).AccessSelected(active).OnClick(func() {
				if chip == "All" {
					palette.scope = ""
				} else {
					palette.scope = chip
				}
				next := commandPaletteMatches(palette.query, palette.scope)
				palette.selected = firstEnabledCommandIndex(next, palette.actions)
				palette.scroll.Y = 0
			})
			textColor := p.TextMuted
			weight := 500
			if active {
				btn.Background(p.Halo.Surface).Border(1, p.SelectionBorder)
				textColor = p.Accent
				weight = 600
			} else {
				bg := p.Page
				if btn.Hovered() {
					bg = p.Elevated
					textColor = p.TextPrimary
				}
				btn.Background(bg).Border(1, p.Hairline)
			}
			btn.Children(func() {
				mygoui.Text(c, chip).FontSize(12).FontWeight(weight).
					TextColor(textColor).SingleLine().Role(mygoui.RoleNone)
			})
		}
	})
}

func (app *workspaceWindow) commandDashboardBody(c *mygoui.Context, p studioPalette, windowWidth float32, matches []commandpalette.Match) {
	palette := &app.commandPalette
	mygoui.Column(c.Key("command dashboard body host")).FillWidth().Grow(1).MinHeight(0).Clip().Children(func() {
		mygoui.Scroll(c.Key("command palette results")).FillWidth().Grow(1).MinHeight(0).
			Label("Command results").TrackScroll(&palette.scroll).Children(func() {
			if len(matches) == 0 {
				mygoui.Column(c).FillWidth().Padding(32, 0).AlignItems(mygoui.Center).Children(func() {
					mygoui.Text(c, "No commands found").FontSize(13).TextColor(p.TextMuted)
				})
				return
			}
			if strings.TrimSpace(palette.query) != "" {
				app.commandDashboardSearchList(c, p, matches)
				return
			}
			cols := commandDashboardColumns(windowWidth)
			sections := groupCommandDashboardSections(matches)
			columns := distributeCommandDashboardColumns(sections, cols)
			app.commandDashboardCardGrid(c, p, columns, cols)
		})
		studioEdgeFade(c.Key("command-dashboard-bottom-fade"), p.Canvas, 28, true)
	})
}

func (app *workspaceWindow) commandDashboardCardGrid(c *mygoui.Context, p studioPalette, columns [][]commandDashboardSection, targetCols int) {
	palette := &app.commandPalette
	grid := mygoui.Row(c.Key("command dashboard grid")).FillWidth().Gap(14).AlignItems(mygoui.Start)
	if len(columns) < targetCols {
		if len(columns) == 1 {
			grid.MaxWidth(540)
		} else {
			grid.MaxWidth(float32(len(columns))*360 + float32(len(columns)-1)*14)
		}
	}
	mygoui.Column(c).FillWidth().Padding(2, 0, 20).AlignItems(mygoui.Center).Children(func() {
		grid.Children(func() {
			for colIdx, colSections := range columns {
				mygoui.Column(c.Key(fmt.Sprintf("col:%d", colIdx))).Grow(1).MinWidth(0).Gap(14).Children(func() {
					for _, sec := range colSections {
						mygoui.Column(c.Key("card:"+sec.name)).FillWidth().Radius(12).
							Background(p.Page).Border(1, p.HairlineSubtle).Padding(10, 12).Gap(2).Children(func() {
							mygoui.Row(c.Key("header:"+sec.name)).FillWidth().Height(28).Shrink(0).
								Padding(0, 8).Gap(6).AlignItems(mygoui.Center).Children(func() {
								chromeIconColor(c, commandDashboardSectionSymbol(sec.name), 13, p.TextMuted)
								mygoui.Text(c, commandDashboardSectionTitle(sec.name)).
									Role(mygoui.RoleHeading).FontSize(12).FontWeight(600).
									TextColor(p.TextMuted).SingleLine()
							})
							for _, entry := range sec.entries {
								selected := entry.index == palette.selected
								row := app.commandDashboardCardRow(c, p, entry.match, selected)
								if selected && palette.reveal {
									row.ScrollIntoView()
									palette.reveal = false
								}
							}
						})
					}
				})
			}
		})
	})
}

func (app *workspaceWindow) commandDashboardRowMeta(match commandpalette.Match) (name, description, shortcut, label string, enabled bool) {
	key := commandPaletteKey{match.Section, match.Name}
	enabled = app.commandPalette.actions[key] != nil
	name, description = match.Name, match.Description
	if name == commandpalette.EditCodeInLidelle {
		name = app.editCodeInLidelleLabel()
		description = app.tr(description, "保存并关闭 Lidelle 标签页后同步修改")
	}
	shortcut = app.commandPaletteShortcutFor(match)
	label = name + ", " + description
	if shortcut != "" {
		label += ", " + shortcut
	}
	return name, description, shortcut, label, enabled
}

func (app *workspaceWindow) commandDashboardCardRow(c *mygoui.Context, p studioPalette, match commandpalette.Match, selected bool) mygoui.Element {
	key := commandPaletteKey{match.Section, match.Name}
	name, _, shortcut, label, enabled := app.commandDashboardRowMeta(match)
	row := mygoui.ButtonBase(c.Key(key)).FillWidth().Height(32).Shrink(0).Radius(7).Padding(0, 8).Gap(8).
		Justify(mygoui.Start).AlignItems(mygoui.Center).KeepFocus().
		Label(label).AccessSelected(selected).Disabled(!enabled).
		OnClick(func() { app.executePaletteCommand(match) })
	textColor := p.TextPrimary
	weight := 400
	if selected {
		row.Background(p.Selection)
		textColor = p.TextHeading
		weight = 500
	} else if row.Hovered() {
		row.Background(p.Elevated)
		textColor = p.TextHeading
	}
	return row.Children(func() {
		mygoui.Text(c, name).Grow(1).MinWidth(0).FontSize(13).FontWeight(weight).
			SingleLine().Ellipsis("…").TextColor(textColor).Role(mygoui.RoleNone)
		if shortcut != "" {
			studioKeycaps(c, p, shortcut)
		}
	})
}

func (app *workspaceWindow) commandDashboardSearchList(c *mygoui.Context, p studioPalette, matches []commandpalette.Match) {
	palette := &app.commandPalette
	mygoui.Column(c.Key("command dashboard search list")).FillWidth().Padding(2, 0, 20).
		AlignItems(mygoui.Center).Children(func() {
		mygoui.Column(c).FillWidth().MaxWidth(640).Radius(12).
			Background(p.Page).Border(1, p.HairlineSubtle).Padding(8).Gap(2).Children(func() {
			for i, match := range matches {
				selected := i == palette.selected
				row := app.commandDashboardSearchRow(c, p, match, selected)
				if selected && palette.reveal {
					row.ScrollIntoView()
					palette.reveal = false
				}
			}
		})
	})
}

func (app *workspaceWindow) commandDashboardSearchRow(c *mygoui.Context, p studioPalette, match commandpalette.Match, selected bool) mygoui.Element {
	key := commandPaletteKey{match.Section, match.Name}
	name, description, shortcut, label, enabled := app.commandDashboardRowMeta(match)
	row := mygoui.ButtonBase(c.Key(key)).FillWidth().MinHeight(46).Shrink(0).Radius(8).Padding(8, 10).Gap(10).
		Justify(mygoui.Start).AlignItems(mygoui.Center).KeepFocus().
		Label(label).AccessSelected(selected).Disabled(!enabled).
		OnClick(func() { app.executePaletteCommand(match) })
	titleColor := p.TextPrimary
	iconColor := p.TextMuted
	if selected {
		row.Background(p.Selection)
		titleColor = p.TextHeading
		iconColor = p.Accent
	} else if row.Hovered() {
		row.Background(p.Elevated)
		titleColor = p.TextHeading
	}
	return row.Children(func() {
		chromeIconColor(c, commandPaletteSymbol(match), 15, iconColor)
		mygoui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Gap(8).Children(func() {
				mygoui.Text(c, name).FontSize(13).FontWeight(600).
					SingleLine().Ellipsis("…").TextColor(titleColor).Role(mygoui.RoleNone)
				mygoui.Box(c).Height(18).Padding(0, 6).Radius(5).Center().Shrink(0).
					Background(p.Inset).Border(1, p.HairlineSubtle).Role(mygoui.RoleNone).Children(func() {
					mygoui.Text(c, commandDashboardSectionTitle(match.Section)).FontSize(10).FontWeight(500).
						TextColor(p.TextMuted).SingleLine().Role(mygoui.RoleNone)
				})
			})
			mygoui.Text(c, description).FontSize(11.5).SingleLine().Ellipsis("…").
				TextColor(p.TextMuted).Role(mygoui.RoleNone)
		})
		if shortcut != "" {
			studioKeycaps(c, p, shortcut)
		}
	})
}

func commandDashboardSectionTitle(section string) string {
	switch section {
	case "HEADINGS":
		return "Headings"
	case "FORMATTING":
		return "Formatting"
	case "LISTS":
		return "Lists"
	case "BLOCKS":
		return "Blocks"
	case "LINKS & MEDIA":
		return "Links & Media"
	case "TABLES":
		return "Tables"
	case "DIAGRAMS":
		return "Diagrams"
	case "CSS STYLES":
		return "CSS Styles"
	case "INDENTATION":
		return "Indentation"
	case "TEMPLATES":
		return "Templates"
	case "VIEW":
		return "View"
	case "AI":
		return "AI"
	case "EXPORT":
		return "Export & Vault"
	case "SETTINGS":
		return "Settings"
	case "HELP":
		return "Help"
	default:
		return section
	}
}

func commandDashboardSectionSymbol(section string) string {
	switch section {
	case "HEADINGS", "FORMATTING":
		return "textformat.size"
	case "LISTS":
		return "list.number"
	case "BLOCKS":
		return "chevron.left.forwardslash.chevron.right"
	case "LINKS & MEDIA":
		return "link"
	case "TABLES":
		return "tablecells"
	case "DIAGRAMS":
		return "network"
	case "CSS STYLES":
		return "wand.and.stars"
	case "INDENTATION", "TEMPLATES":
		return "list.clipboard"
	case "VIEW":
		return "rectangle.split.2x1"
	case "AI":
		return "sparkles"
	case "EXPORT":
		return "square.and.arrow.down.on.square"
	case "SETTINGS":
		return "gearshape"
	case "HELP":
		return "questionmark.circle"
	default:
		return "doc.text"
	}
}

var commandPaletteKeybindingIDs = map[commandPaletteKey]string{
	{"VIEW", "Toggle Vault Sidebar"}:      "toggle-sidebar",
	{"AI", "Toggle AI Panel"}:             "toggle-ai",
	{"VIEW", "Toggle Formatting Toolbar"}: "toggle-format-bar",
	{"VIEW", "Toggle Properties"}:         "toggle-properties",
	{"VIEW", "Focus Mode"}:                "toggle-focus-mode",
	{"VIEW", "Toggle Focus Mode"}:         "toggle-focus-mode",
	{"VIEW", "Toggle Outline"}:            "toggle-outline",
	{"SETTINGS", "Toggle Line Numbers"}:   "toggle-line-numbers",
	{"VIEW", "Toggle Multi-file View"}:    "toggle-multi-file",
	{"VIEW", "Toggle Multi-File View"}:    "toggle-multi-file",
	{"FORMATTING", "Strikethrough"}:       "format-strikethrough",
	{"FORMATTING", "Highlight"}:           "format-highlight",
	{"BLOCKS", "Code Block"}:              "insert-code-block",
	{"BLOCKS", "Blockquote"}:              "insert-blockquote",
	{"LISTS", "Bullet List"}:              "insert-bullet-list",
	{"LISTS", "Numbered List"}:            "insert-numbered-list",
	{"LISTS", "Task List"}:                "insert-task-list",
}

func (app *workspaceWindow) commandPaletteShortcutFor(match commandpalette.Match) string {
	if id, ok := commandPaletteKeybindingIDs[commandPaletteKey{match.Section, match.Name}]; ok {
		var prefs *workspacePreferences
		if app != nil {
			prefs = app.preferences
		}
		if display := formatKeybindingDisplay(prefs.keybindingFor(id)); display != "" {
			return display
		}
	}
	if match.Shortcut == "" {
		return ""
	}
	return commandPaletteShortcut(match.Shortcut)
}

var portablePaletteShortcut = strings.NewReplacer("⌘", "Ctrl+", "⌃", "Ctrl+", "⇧", "Shift+", "⌥", "Alt+")

func commandPaletteShortcut(hint string) string {
	if runtime.GOOS != "darwin" {
		return portablePaletteShortcut.Replace(hint)
	}
	return hint
}

func commandPaletteSymbol(match commandpalette.Match) string {
	switch match.Name {
	case "Bold":
		return "bold"
	case "Italic":
		return "italic"
	case "Strikethrough":
		return "strikethrough"
	case "Inline Code", "Code Block":
		return "chevron.left.forwardslash.chevron.right"
	case "Math (inline)", "Math (display)", "Colored Math":
		return "function"
	case "Link":
		return "link"
	case "Query Block":
		return queryMenuSymbol
	case "API Request":
		return "network"
	case "API History":
		return "clock.arrow.circlepath"
	case "Editor Only":
		return "doc.text"
	case "Split View":
		return "rectangle.split.2x1"
	case "Preview Only":
		return "eye"
	case "WYSIWYG":
		return "wand.and.stars"
	case "Keyboard Shortcuts":
		return "keyboard"
	case "Meeting Notes":
		return "person.3"
	case "Blog Post":
		return "newspaper"
	case "Project Plan":
		return "list.clipboard"
	case "Changelog":
		return "clock.arrow.circlepath"
	case "Save as Template":
		return "square.and.arrow.down.on.square"
	}
	switch match.Section {
	case "HEADINGS", "FORMATTING":
		return "textformat.size"
	case "LISTS":
		return "list.number"
	case "TABLES":
		return "tablecells"
	case "BLOCKS":
		if symbol := chartSymbol(match.Name); symbol != "" {
			return symbol
		}
		return "doc.text"
	case "DIAGRAMS":
		return diagramSymbol(match.Name)
	case "AI":
		return "sparkles"
	case "SETTINGS":
		return "gearshape"
	case "HELP":
		return "questionmark.circle"
	default:
		return "doc.text"
	}
}
