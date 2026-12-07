package ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
)

var builtInAppearancePresets = []workspaceAppearancePreset{
	{
		Name:              "Minimal Glass",
		Appearance:        appearanceDark,
		PreviewThemeID:    systemPreviewThemeID,
		WindowMaterial:    windowMaterialLiquidGlass,
		AccentColor:       "#A78BFA",
		UIDensity:         uiDensityCompact,
		ShowFormatToolbar: false,
		CompactTabBar:     true,
		SourceProseWidth:  760,
	},
	{
		Name:              "Zen Writing",
		Appearance:        appearanceLight,
		PreviewThemeID:    systemPreviewThemeID,
		WindowMaterial:    windowMaterialFrosted,
		AccentColor:       "#10B981",
		UIDensity:         uiDensityComfortable,
		ShowFormatToolbar: false,
		HideStatusBar:     true,
		SourceProseWidth:  680,
		PreviewMaxWidth:   680,
	},
	{
		Name:              "OLED Blackout",
		Appearance:        appearanceBlackout,
		PreviewThemeID:    systemPreviewThemeID,
		WindowMaterial:    windowMaterialSolid,
		AccentColor:       "",
		UIDensity:         uiDensityComfortable,
		ShowFormatToolbar: false,
		SourceProseWidth:  0,
	},
	{
		Name:              "Academic Daylight",
		Appearance:        appearanceLight,
		PreviewThemeID:    "academic",
		WindowMaterial:    windowMaterialFrosted,
		AccentColor:       "#3B82F6",
		UIDensity:         uiDensityComfortable,
		ShowFormatToolbar: true,
		SourceProseWidth:  760,
		PreviewMaxWidth:   800,
	},
}

func (app *workspaceWindow) appearancePresetDisplayName(name string) string {
	switch name {
	case "Minimal Glass":
		return app.tr("Minimal Glass", "极简玻璃")
	case "Zen Writing":
		return app.tr("Zen Writing", "禅意写作")
	case "OLED Blackout":
		return app.tr("OLED Blackout", "OLED 纯黑")
	case "Academic Daylight":
		return app.tr("Academic Daylight", "学术日光")
	default:
		return name
	}
}

func normalizedAppearanceMode(mode workspaceAppearance) workspaceAppearance {
	switch mode {
	case appearanceCyber, appearanceBlackout, appearancePLATO, appearanceLight, appearanceDark, appearanceSystem:
		return mode
	default:
		return appearanceBlackout
	}
}

func normalizedSourceProseWidth(width int) int {
	switch width {
	case 680, 760, 880:
		return width
	default:
		return 0
	}
}

func normalizedPreviewMaxWidth(width int) int {
	switch width {
	case -1, 680, 800, 960:
		return width
	default:
		return 0
	}
}

func normalizedPreviewFontSize(size int) int {
	if size <= 0 {
		return 0
	}
	return min(24, max(12, size))
}

func (app *workspaceWindow) applyAppearancePreset(preset workspaceAppearancePreset) {
	if app == nil || app.preferences == nil {
		return
	}
	p := app.preferences
	mode := normalizedAppearanceMode(preset.Appearance)
	p.Appearance = mode
	for _, window := range app.documentWindows() {
		window.blackout = mode == appearanceBlackout
	}
	if app.win != nil && !app.win.IsDestroyed() {
		mygo.Theme.SetSource(mode.themeSource())
	}

	previewID := normalizedPreviewThemeID(preset.PreviewThemeID)
	p.PreviewThemeID = previewID
	for _, window := range app.documentWindows() {
		for _, tab := range window.tabs {
			if tab != nil {
				tab.previewThemeID = previewID
			}
		}
		if window.workspaceTab != nil {
			window.previewThemeID = previewID
		}
	}
	if preset.EditorTheme != "" {
		p.EditorTheme = sourceThemeForID(preset.EditorTheme).id
	}
	if hex, ok := normalizeHexColor(preset.AccentColor); ok {
		p.AccentColor = hex
	} else {
		p.AccentColor = ""
	}
	p.WindowMaterial = normalizedWindowMaterial(preset.WindowMaterial)
	p.UIDensity = normalizedUIDensity(preset.UIDensity)
	p.ShowFormatToolbar = preset.ShowFormatToolbar
	p.HideStatusBar = preset.HideStatusBar
	p.CompactTabBar = preset.CompactTabBar
	p.SourceProseWidth = normalizedSourceProseWidth(preset.SourceProseWidth)
	p.PreviewMaxWidth = normalizedPreviewMaxWidth(preset.PreviewMaxWidth)
	p.PreviewFontSize = normalizedPreviewFontSize(preset.PreviewFontSize)

	app.invalidatePreviewTheme()
	app.syncWindowVibrancy()
	app.preferencesChanged()
}

func (app *workspaceWindow) saveCurrentAppearancePreset(name string) bool {
	if app == nil || app.preferences == nil {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	p := app.preferences
	accent, _ := normalizeHexColor(p.AccentColor)
	preset := workspaceAppearancePreset{
		Name:              name,
		Appearance:        app.appAppearance(),
		PreviewThemeID:    normalizedPreviewThemeID(p.PreviewThemeID),
		EditorTheme:       sourceThemeForID(p.EditorTheme).id,
		AccentColor:       accent,
		WindowMaterial:    normalizedWindowMaterial(p.WindowMaterial),
		UIDensity:         normalizedUIDensity(p.UIDensity),
		ShowFormatToolbar: p.ShowFormatToolbar,
		HideStatusBar:     p.HideStatusBar,
		CompactTabBar:     p.CompactTabBar,
		SourceProseWidth:  normalizedSourceProseWidth(p.SourceProseWidth),
		PreviewMaxWidth:   normalizedPreviewMaxWidth(p.PreviewMaxWidth),
		PreviewFontSize:   normalizedPreviewFontSize(p.PreviewFontSize),
	}
	replaced := false
	for i := range p.AppearancePresets {
		if strings.EqualFold(p.AppearancePresets[i].Name, name) {
			p.AppearancePresets[i] = preset
			replaced = true
			break
		}
	}
	if !replaced {
		p.AppearancePresets = append(p.AppearancePresets, preset)
	}
	app.preferencesChanged()
	return true
}

func (app *workspaceWindow) deleteAppearancePreset(name string) bool {
	if app == nil || app.preferences == nil {
		return false
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	before := len(app.preferences.AppearancePresets)
	app.preferences.AppearancePresets = slices.DeleteFunc(app.preferences.AppearancePresets, func(preset workspaceAppearancePreset) bool {
		return strings.EqualFold(preset.Name, name)
	})
	if len(app.preferences.AppearancePresets) == before {
		return false
	}
	app.preferencesChanged()
	return true
}

func (app *workspaceWindow) matchesAppearancePreset(preset workspaceAppearancePreset) bool {
	if app == nil || app.preferences == nil {
		return false
	}
	p := app.preferences
	presetAccent, _ := normalizeHexColor(preset.AccentColor)
	currentAccent, _ := normalizeHexColor(p.AccentColor)
	return app.appAppearance() == normalizedAppearanceMode(preset.Appearance) &&
		normalizedPreviewThemeID(p.PreviewThemeID) == normalizedPreviewThemeID(preset.PreviewThemeID) &&
		currentAccent == presetAccent &&
		normalizedWindowMaterial(p.WindowMaterial) == normalizedWindowMaterial(preset.WindowMaterial) &&
		normalizedUIDensity(p.UIDensity) == normalizedUIDensity(preset.UIDensity) &&
		p.ShowFormatToolbar == preset.ShowFormatToolbar &&
		p.HideStatusBar == preset.HideStatusBar &&
		p.CompactTabBar == preset.CompactTabBar &&
		normalizedSourceProseWidth(p.SourceProseWidth) == normalizedSourceProseWidth(preset.SourceProseWidth) &&
		normalizedPreviewMaxWidth(p.PreviewMaxWidth) == normalizedPreviewMaxWidth(preset.PreviewMaxWidth) &&
		normalizedPreviewFontSize(p.PreviewFontSize) == normalizedPreviewFontSize(preset.PreviewFontSize)
}
