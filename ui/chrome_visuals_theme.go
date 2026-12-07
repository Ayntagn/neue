package ui

import (
	"math"
	"runtime"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

const (
	blackoutTextCSS   = "#ecebef"
	blackoutAccentCSS = "#a9c7ff"
)

// EV-UI-036, sampled in the archived dark window after ICC conversion.
var (
	blackoutSidebarFill = mygoui.RGB(6, 6, 8)
	blackoutSidebarEdge = mygoui.RGB(26, 27, 30)
	blackoutSearchFill  = mygoui.RGB(21, 21, 24)
	blackoutPaneEdge    = mygoui.RGB(22, 23, 24)
	blackoutTitleRule   = mygoui.RGB(34, 36, 47)
	blackoutTitleInk    = mygoui.RGB(158, 168, 196)
	blackoutTitleAccent = mygoui.Hex(blackoutAccentCSS)
	blackoutSourceHead  = mygoui.RGB(255, 170, 247)
)

// EV-UI-038: colors fitted to the visible toolbar in the archived dark window.
var (
	blackoutPaneToolInk        = mygoui.RGB(145, 147, 175)
	blackoutPreviewLabelInk    = mygoui.RGB(228, 228, 228)
	blackoutPreviewIconInk     = mygoui.RGB(202, 202, 202)
	blackoutPreviewZoomSurface = mygoui.RGB(11, 11, 11)
	blackoutPreviewZoomInk     = mygoui.RGB(150, 150, 150)
	blackoutPreviewPDFSurface  = mygoui.RGB(32, 32, 32)
	blackoutPreviewPDFEdge     = mygoui.RGB(56, 56, 56)
	blackoutPreviewPDFInk      = mygoui.RGB(102, 102, 102)
)

var workspaceThemeCache struct {
	mu      sync.Mutex
	entries [2]struct {
		base    *mygoui.Theme
		derived mygoui.Theme
	}
}

func applyWorkspaceTheme(c *mygoui.Context) {
	base := c.Theme()
	slot := 0
	if base.Dark {
		slot = 1
	}
	workspaceThemeCache.mu.Lock()
	entry := &workspaceThemeCache.entries[slot]
	if entry.base != base {
		theme := *base
		black, white := mygoui.RGB(0, 0, 0), mygoui.RGB(255, 255, 255)
		// Round the sRGB AccentColor renditions to MyGo's 8-bit channels (EV-UI-003).
		if theme.Dark {
			theme.Accent = mygoui.RGB(64, 149, 250)
			theme.AccentHover = theme.Accent.Mix(white, 0.2)
			theme.AccentPressed = theme.Accent.Mix(black, 0.15)
			theme.AccentText = black
			theme.Selection = theme.Accent.Alpha(0.4)
		} else {
			theme.Accent = mygoui.RGB(0, 112, 221)
			theme.AccentHover = theme.Accent.Mix(black, 0.12)
			theme.AccentPressed = theme.Accent.Mix(black, 0.25)
			theme.AccentText = white
			theme.Selection = theme.Accent.Alpha(0.25)
		}
		theme.Focus = theme.Accent
		entry.base = base
		entry.derived = theme
	}
	resolved := &entry.derived
	workspaceThemeCache.mu.Unlock()
	c.SetTheme(resolved)
	if workspaceChromeSurface(c) == mygoui.Transparent {
		c.Root().Background(mygoui.Transparent)
	}
}

func applyStudioTheme(theme *mygoui.Theme, p studioPalette) {
	theme.Dark = p.Dark
	theme.Background = p.Canvas
	theme.Surface = p.Page
	theme.SurfaceHover = p.Page.Mix(p.TextHeading, 0.06)
	theme.SurfacePressed = p.Elevated
	theme.Border = p.Hairline
	theme.Text = p.TextPrimary
	theme.TextMuted = p.TextMuted
	theme.Accent = p.Accent
	theme.AccentText = p.OnInverse
	if p.Dark {
		theme.AccentHover = p.Accent.Mix(p.TextHeading, 0.16)
		theme.AccentPressed = p.Accent.Mix(p.Canvas, 0.16)
	} else {
		theme.AccentHover = p.Accent.Mix(p.TextHeading, 0.14)
		theme.AccentPressed = p.Accent.Mix(p.TextHeading, 0.24)
	}
	theme.Selection = p.Selection
	theme.Focus = p.Accent
	theme.Danger = p.Afterglow.Fg
	theme.Warning = p.Regolith.Fg
	theme.Success = p.Life.Fg
	theme.Inverse = p.InverseFill
	theme.InverseText = p.OnInverse
}

type accentColorPreset struct {
	name   string
	zhName string
	hex    string
}

var accentColorPresets = []accentColorPreset{
	{name: "System Default", zhName: "系统默认", hex: ""},
	{name: "Ocean Blue", zhName: "海洋蓝", hex: "#3B82F6"},
	{name: "Lavender", zhName: "薰衣草", hex: "#A78BFA"},
	{name: "Emerald", zhName: "翡翠绿", hex: "#10B981"},
	{name: "Amber", zhName: "琥珀黄", hex: "#F59E0B"},
	{name: "Rose", zhName: "玫瑰红", hex: "#F43F5E"},
	{name: "Cyan", zhName: "青空蓝", hex: "#06B6D4"},
	{name: "Graphite", zhName: "石墨灰", hex: "#64748B"},
}

func normalizeHexColor(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 {
		return "", false
	}
	for i := 0; i < len(s); i++ {
		ch := s[i]
		isDigit := ch >= '0' && ch <= '9'
		isLower := ch >= 'a' && ch <= 'f'
		isUpper := ch >= 'A' && ch <= 'F'
		if !isDigit && !isLower && !isUpper {
			return "", false
		}
	}
	return "#" + strings.ToUpper(s), true
}

func srgbChannelLuminance(c uint8) float64 {
	v := float64(c) / 255.0
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func relativeLuminance(c mygoui.Color) float64 {
	return 0.2126*srgbChannelLuminance(c.R) +
		0.7152*srgbChannelLuminance(c.G) +
		0.0722*srgbChannelLuminance(c.B)
}

func contrastRatio(a, b mygoui.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func contrastingAccentText(accent mygoui.Color) mygoui.Color {
	if relativeLuminance(accent) > 0.179 {
		return mygoui.RGB(0, 0, 0)
	}
	return mygoui.RGB(255, 255, 255)
}

func applyAccentColor(theme *mygoui.Theme, rawHex string) bool {
	hex, ok := normalizeHexColor(rawHex)
	if !ok {
		return false
	}
	accent := mygoui.Hex(hex)
	black, white := mygoui.RGB(0, 0, 0), mygoui.RGB(255, 255, 255)
	theme.Accent = accent
	theme.Focus = accent
	theme.AccentText = contrastingAccentText(accent)
	if theme.Dark {
		theme.AccentHover = accent.Mix(white, 0.18)
		theme.AccentPressed = accent.Mix(black, 0.16)
		theme.Selection = accent.Alpha(0.32)
	} else {
		theme.AccentHover = accent.Mix(black, 0.12)
		theme.AccentPressed = accent.Mix(black, 0.24)
		theme.Selection = accent.Alpha(0.22)
	}
	return true
}

func uiDensitySpacing(density string) float32 {
	switch normalizedUIDensity(density) {
	case uiDensityCompact:
		return 3
	case uiDensitySpacious:
		return 5
	default:
		return 4
	}
}

type workspaceChromeSurfaceState struct {
	solid         bool
	hasCustomTint bool
	tint          mygoui.Color
}

func workspaceVibrancy() mygo.Vibrancy {
	// Sidebar material is provisional while the original AppKit material is unknown.
	if runtime.GOOS == "darwin" {
		return mygo.VibrancySidebar
	}
	return mygo.VibrancyNone
}

func workspaceChromeSurface(c *mygoui.Context) mygoui.Color {
	state := mygoui.Local(c.Root(), "workspace chrome surface state", func() workspaceChromeSurfaceState {
		return workspaceChromeSurfaceState{}
	})
	prefs := c.Preferences()
	if state.solid || !c.Vibrancy() || prefs.ReduceTransparency || prefs.HighContrast {
		return c.Theme().Surface
	}
	if state.hasCustomTint {
		return state.tint
	}
	return mygoui.Transparent
}
