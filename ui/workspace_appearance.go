package ui

import (
	_ "embed"
	"encoding/json"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

type workspaceAppearance string

const (
	appearanceStudioDark  workspaceAppearance = "studioDark"
	appearanceStudioLight workspaceAppearance = "studioLight"
	appearanceCyber       workspaceAppearance = "cyber"
	appearanceBlackout    workspaceAppearance = "blackout"
	appearancePLATO       workspaceAppearance = "plato"
	appearanceLight       workspaceAppearance = "systemLight"
	appearanceDark        workspaceAppearance = "systemDark"
	appearanceSystem      workspaceAppearance = "system" // Follows macOS Light/Dark into Studio Light/Dark.
)

type appearanceOption struct {
	mode          workspaceAppearance
	label, symbol string
}

// EV-UI-022, EV-UI-063: the toolbar menu and Settings share the appearance modes.
var appearanceOptions = [...]appearanceOption{
	{appearanceSystem, "System", "circle.righthalf.filled"},
	{appearanceStudioLight, "Studio Light", "sun.max"},
	{appearanceStudioDark, "Studio Dark", "moon"},
	{appearanceCyber, "Cyber", "circle.lefthalf.filled"},
	{appearanceBlackout, "Blackout", "circle"},
	{appearancePLATO, "PLATO", "smallcircle.filled.circle"},
	{appearanceLight, "System Light", "sun.max.fill"},
	{appearanceDark, "System Dark", "moon.fill"},
}

func (mode workspaceAppearance) themeSource() mygo.ThemeSource {
	switch mode {
	case appearanceLight, appearanceStudioLight:
		return mygo.ThemeLight
	case appearanceStudioDark, appearanceCyber, appearanceBlackout, appearancePLATO, appearanceDark:
		return mygo.ThemeDark
	default:
		return mygo.ThemeSystem
	}
}

func (app *workspaceWindow) appAppearance() workspaceAppearance {
	if app == nil {
		return appearanceSystem
	}
	if app.blackout {
		return appearanceBlackout
	}
	if app.preferences == nil || app.preferences.Appearance == "" {
		return appearanceSystem
	}
	return app.preferences.Appearance
}

func (app *workspaceWindow) setAppAppearance(mode workspaceAppearance) {
	app.preferences.Appearance = mode
	for _, window := range app.documentWindows() {
		window.blackout = mode == appearanceBlackout
	}
	if app.win != nil && !app.win.IsDestroyed() {
		mygo.Theme.SetSource(mode.themeSource())
	}
	app.preferencesChanged()
}

func (app *workspaceWindow) appearanceButton(c *mygoui.Context) mygoui.Element {
	mode := app.appAppearance()
	symbol, help := "circle", "App Appearance"
	for _, option := range appearanceOptions {
		if option.mode == mode {
			symbol, help = option.symbol, "App Appearance · "+option.label
			break
		}
	}
	ink := c.Theme().Text
	if app.blackout {
		ink = blackoutTitleInk
	}
	if style, ok := appearancePalettes[mode]; ok {
		ink = style.muted
	}
	return chromeMenuControl(c, "Appearance", app.appearanceMenu).Tooltip(help).Children(func() {
		chromeIconColor(c, symbol, 20, ink)
	})
}

func (app *workspaceWindow) appearanceMenu(m *mygoui.Menu) {
	for i, option := range appearanceOptions {
		if i == 3 {
			m.Separator()
		}
		if m.Item(option.label).Checked(option.mode == app.appAppearance()).Chosen() {
			app.setAppAppearance(option.mode)
		}
	}
}

func (app *workspaceWindow) appearanceChoices(c *mygoui.Context) {
	selected := -1
	labels := make([]string, len(appearanceOptions))
	for i, option := range appearanceOptions {
		labels[i] = option.label
		switch option.mode {
		case appearanceSystem:
			labels[i] = app.tr(option.label, "跟随系统")
		case appearanceStudioLight:
			labels[i] = app.tr(option.label, "Studio 浅色")
		case appearanceStudioDark:
			labels[i] = app.tr(option.label, "Studio 深色")
		case appearanceLight:
			labels[i] = app.tr(option.label, "系统浅色")
		case appearanceDark:
			labels[i] = app.tr(option.label, "系统深色")
		}
		if option.mode == app.appAppearance() {
			selected = i
		}
	}
	theme := c.Theme()
	accent, accentText := theme.Accent, theme.AccentText
	if app.blackout && !c.Preferences().HighContrast && app.preferences.AccentColor == "" {
		accent, accentText = blackoutSettingsAccent, mygoui.RGB(0, 0, 0)
	}
	mygoui.RadioGroup(c.Key("App Appearance"), func() {
		for index, value := range labels {
			active := index == selected
			pill := mygoui.RadioBase(c.Key(value), &selected, index).Height(28).Padding(0, 11).
				Center().Radius(7).Label(value).Border(1, theme.Border).Background(theme.Background).
				OnChange(func() { app.setAppAppearance(appearanceOptions[selected].mode) })
			textColor := theme.Text
			if active {
				pill.Background(accent).Border(1, accent)
				textColor = accentText
			} else if pill.Hovered() {
				pill.Background(theme.SurfaceHover)
			}
			pill.Children(func() {
				mygoui.Text(c, value).FontSize(12).FontWeight(500).SingleLine().TextColor(textColor).
					Role(mygoui.RoleNone)
			})
		}
	}).Row().FillWidth().Wrap().Gap(6).Label(app.tr("App Appearance", "应用外观"))
}

type appearancePalette struct {
	background, sidebar, text, muted, border, accent mygoui.Color
}

// EV-UI-063: normalized colors from the MainWindowView and Vault call sites.
//
//go:embed themes/appearance.json
var appearancePaletteData []byte

var appearancePalettes = func() map[workspaceAppearance]appearancePalette {
	var data map[workspaceAppearance]struct {
		Background, Sidebar, Text, Muted, Border, Accent string
		BorderOpacity                                    float32
	}
	if err := json.Unmarshal(appearancePaletteData, &data); err != nil {
		panic(err)
	}
	palettes := make(map[workspaceAppearance]appearancePalette, len(data))
	for mode, palette := range data {
		palettes[mode] = appearancePalette{
			background: mygoui.Hex(palette.Background), sidebar: mygoui.Hex(palette.Sidebar),
			text: mygoui.Hex(palette.Text), muted: mygoui.Hex(palette.Muted),
			border: mygoui.Hex(palette.Border).Alpha(palette.BorderOpacity), accent: mygoui.Hex(palette.Accent),
		}
	}
	return palettes
}()

func (app *workspaceWindow) applyAppearance(c *mygoui.Context) {
	material := windowMaterialFrosted
	density := uiDensityComfortable
	accentHex := ""
	if app != nil && app.preferences != nil {
		material = normalizedWindowMaterial(app.preferences.WindowMaterial)
		density = normalizedUIDensity(app.preferences.UIDensity)
		accentHex = app.preferences.AccentColor
	}
	prefs := c.Preferences()
	glassActive := material != windowMaterialSolid && c.Vibrancy() && !prefs.ReduceTransparency && !prefs.HighContrast

	chromeState := mygoui.Local(c.Root(), "workspace chrome surface state", func() workspaceChromeSurfaceState {
		return workspaceChromeSurfaceState{}
	})
	*chromeState = workspaceChromeSurfaceState{solid: material == windowMaterialSolid}

	applyWorkspaceTheme(c)
	theme := *c.Theme()
	rootBackground := theme.Background
	rootTransparent := false

	mode := app.appAppearance()
	if app.blackout || mode == appearanceBlackout {
		// EV-UI-036 uses the archived dark sample's color-managed surfaces.
		theme.Background = mygoui.RGB(0, 0, 0)
		theme.Surface = blackoutSidebarFill
		theme.SurfaceHover = mygoui.RGB(34, 36, 40)
		theme.SurfacePressed = mygoui.RGB(36, 36, 36)
		theme.Border = blackoutSidebarEdge
		theme.Text = mygoui.Hex(blackoutTextCSS)
		rootBackground = theme.Background
		if glassActive && (material == windowMaterialLiquidGlass || material == windowMaterialClearGlass) {
			alpha := float32(0.72)
			if material == windowMaterialClearGlass {
				alpha = 0.52
			}
			chromeState.hasCustomTint = true
			chromeState.tint = blackoutSidebarFill.Alpha(alpha)
			rootTransparent = true
		} else {
			chromeState.solid = true
		}
	} else if palette, ok := appearancePalettes[mode]; ok {
		theme.Dark = true
		theme.Background, theme.Surface = palette.background, palette.sidebar
		theme.SurfaceHover = palette.sidebar.Mix(palette.text, 0.08)
		theme.SurfacePressed = palette.sidebar.Mix(palette.text, 0.14)
		theme.Text, theme.TextMuted, theme.Border = palette.text, palette.muted, palette.border
		theme.Accent, theme.Focus = palette.accent, palette.accent
		theme.AccentText = palette.background
		theme.AccentHover = palette.accent.Mix(theme.Text, 0.2)
		theme.AccentPressed = palette.accent.Mix(palette.background, 0.15)
		theme.Selection = palette.accent.Alpha(0.4)
		rootBackground = theme.Background
		if glassActive {
			alpha := float32(0.76)
			switch material {
			case windowMaterialLiquidGlass:
				alpha = 0.58
			case windowMaterialClearGlass:
				alpha = 0.42
			}
			chromeState.hasCustomTint = true
			chromeState.tint = palette.sidebar.Alpha(alpha)
			rootTransparent = true
		}
	} else if mode == appearanceStudioDark || mode == appearanceStudioLight || mode == appearanceSystem || mode == "" {
		dark := theme.Dark
		if mode == appearanceStudioDark {
			dark = true
		} else if mode == appearanceStudioLight {
			dark = false
		}
		p := studioLightPalette()
		if dark {
			p = studioDarkPalette()
		}
		applyStudioTheme(&theme, p)
		rootBackground = theme.Background
		if glassActive && (material == windowMaterialLiquidGlass || material == windowMaterialClearGlass) {
			alpha := float32(0.76)
			if material == windowMaterialClearGlass {
				alpha = 0.54
			}
			chromeState.hasCustomTint = true
			chromeState.tint = p.Canvas.Alpha(alpha)
			rootTransparent = true
		} else {
			chromeState.solid = true
		}
	} else {
		rootBackground = theme.Background
		if glassActive {
			rootTransparent = true
		}
	}

	if !prefs.HighContrast {
		applyAccentColor(&theme, accentHex)
	}
	theme.Spacing = uiDensitySpacing(density)

	c.SetTheme(&theme)
	if rootTransparent {
		c.Root().Background(mygoui.Transparent)
	} else {
		c.Root().Background(rootBackground)
	}
}
