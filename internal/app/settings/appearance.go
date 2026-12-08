package settings

import (
	"cmp"
	"math"
	"strings"

	"github.com/caelyreth/incipit/internal/app/fonts"
	"github.com/caelyreth/incipit/internal/app/themes"
)

// ThemeChoice selects the app's appearance mode: dark, light, or following the
// system appearance. Starfield and Daybreak remain the dark and light values.
type ThemeChoice uint8

// System follows the system's appearance: DarkTheme while it is dark,
// LightTheme while it is light.
const (
	Starfield ThemeChoice = iota + 1
	Daybreak
	System
)

func (a ThemeChoice) Valid() bool {
	return a == Starfield || a == Daybreak || a == System
}

// Resolved is the appearance mode shown while the system is dark or not.
func (a ThemeChoice) Resolved(dark bool) ThemeChoice {
	if a != System {
		return a
	}
	if dark {
		return Starfield
	}
	return Daybreak
}

const (
	MinUIFontSize     float32 = 12
	MaxUIFontSize     float32 = 24
	DefaultUIFontSize float32 = 16
	MinProseFontSize  float32 = 15
	MaxProseFontSize  float32 = 26
	DefaultProseSize  float32 = 17
	// Line spacing is a body line's height over its text's size, from
	// compact to loose. The page derives every other room from it: the
	// leading of headings, lists and code, and the gaps between blocks.
	// Below 1.5 a line would be shorter than the prose face's own height,
	// which no row goes below.
	MinLineSpacing     float32 = 1.5
	MaxLineSpacing     float32 = 2.2
	DefaultLineSpacing float32 = 1.8
	LineSpacingStep    float32 = 0.1
)

// AppearanceSettings is app-wide product display state, independent of MyGo.
type AppearanceSettings struct {
	Appearance ThemeChoice
	// DarkTheme and LightTheme select the color scheme ID used when the
	// resolved appearance is dark or light. Empty means the built-in default
	// (Starfield / Daybreak). Unknown custom IDs are preserved here and fall
	// back to the default when rendered so syncing across machines never
	// resets preferences.
	DarkTheme     string
	LightTheme    string
	UIFontSize    float32
	ProseFontSize float32
	LineSpacing   float32
	// Typeface is the prose's style, Serif or Sans: sets the system generic
	// fallback and pairs downloadable Noto faces.
	Typeface fonts.Style
	// ProseFont is the user-chosen primary prose font family (any installed
	// system font or downloaded face); empty uses the system generic family
	// matching Typeface ("serif" or "sans-serif").
	ProseFont string
	// CJKForms is the language (internal/app/fonts) whose glyph forms Chinese and
	// Japanese are drawn in, by its face in Typeface once kept; empty, the
	// system's fonts draw them.
	CJKForms string
	// DrawnMenus has the app draw its popup menus itself on macOS, as it
	// always does on Windows and Linux; off, the default, macOS draws them.
	DrawnMenus bool

	// Prose colors (highlight and inline code) and paragraph first-line indent.
	HighlightPreset       string
	HighlightDarkFg       string
	HighlightDarkBg       string
	HighlightLightFg      string
	HighlightLightBg      string
	InlineCodePreset      string
	InlineCodeDarkFg      string
	InlineCodeDarkBg      string
	InlineCodeDarkBorder  string
	InlineCodeLightFg     string
	InlineCodeLightBg     string
	InlineCodeLightBorder string
	ParagraphIndent       bool
}

// ThemeNumber returns the stable one-based number of the appearance shown
// while the system is dark or not, for the declarative settings view.
func (s AppearanceSettings) ThemeNumber(dark bool) uint8 {
	return uint8(s.Appearance.Resolved(dark))
}

// ResolvedDarkTheme returns the selected dark color scheme ID, defaulting to Starfield.
func (s AppearanceSettings) ResolvedDarkTheme() string {
	return cmp.Or(s.DarkTheme, themes.DefaultDarkID)
}

// ResolvedLightTheme returns the selected light color scheme ID, defaulting to Daybreak.
func (s AppearanceSettings) ResolvedLightTheme() string {
	return cmp.Or(s.LightTheme, themes.DefaultLightID)
}

// ResolvedThemeID returns the active color scheme ID for the resolved appearance.
func (s AppearanceSettings) ResolvedThemeID(dark bool) string {
	if s.Appearance.Resolved(dark) == Daybreak {
		return s.ResolvedLightTheme()
	}
	return s.ResolvedDarkTheme()
}

func DefaultAppearance() AppearanceSettings {
	return AppearanceSettings{
		Appearance:       Starfield,
		UIFontSize:       DefaultUIFontSize,
		ProseFontSize:    DefaultProseSize,
		LineSpacing:      DefaultLineSpacing,
		HighlightPreset:  DefaultHighlightPreset,
		InlineCodePreset: DefaultInlineCodePreset,
	}
}

// ResolvedHighlightColors returns the effective fg and bg hex colors for highlights
// under the requested dark/light theme.
func (s AppearanceSettings) ResolvedHighlightColors(dark bool) (fg, bg string) {
	preset := strings.ToLower(strings.TrimSpace(s.HighlightPreset))
	if !ValidHighlightPreset(preset) {
		preset = DefaultHighlightPreset
	}
	base, ok := HighlightPresetColors(preset, dark)
	if !ok {
		base, _ = HighlightPresetColors(DefaultHighlightPreset, dark)
	}
	if preset != HighlightPresetCustom {
		return base.Fg, base.Bg
	}
	var customFg, customBg string
	if dark {
		customFg, customBg = cleanHexColor(s.HighlightDarkFg), cleanHexColor(s.HighlightDarkBg)
	} else {
		customFg, customBg = cleanHexColor(s.HighlightLightFg), cleanHexColor(s.HighlightLightBg)
	}
	return cmp.Or(customFg, base.Fg), cmp.Or(customBg, base.Bg)
}

// ResolvedInlineCodeColors returns the effective fg, bg, and border hex colors for
// inline code under the requested dark/light theme.
func (s AppearanceSettings) ResolvedInlineCodeColors(dark bool) (fg, bg, border string) {
	preset := strings.ToLower(strings.TrimSpace(s.InlineCodePreset))
	if !ValidInlineCodePreset(preset) {
		preset = DefaultInlineCodePreset
	}
	base, ok := InlineCodePresetColors(preset, dark)
	if !ok {
		base, _ = InlineCodePresetColors(DefaultInlineCodePreset, dark)
	}
	if preset != InlineCodePresetCustom {
		return base.Fg, base.Bg, base.Border
	}
	var customFg, customBg, customBorder string
	if dark {
		customFg = cleanHexColor(s.InlineCodeDarkFg)
		customBg = cleanHexColor(s.InlineCodeDarkBg)
		customBorder = cleanHexColor(s.InlineCodeDarkBorder)
	} else {
		customFg = cleanHexColor(s.InlineCodeLightFg)
		customBg = cleanHexColor(s.InlineCodeLightBg)
		customBorder = cleanHexColor(s.InlineCodeLightBorder)
	}
	return cmp.Or(customFg, base.Fg), cmp.Or(customBg, base.Bg), cmp.Or(customBorder, base.Border)
}

func (s AppearanceSettings) Normalized() AppearanceSettings {
	if !s.Appearance.Valid() {
		s.Appearance = Starfield
	}
	s.DarkTheme = cleanThemeID(s.DarkTheme, themes.DefaultDarkID)
	s.LightTheme = cleanThemeID(s.LightTheme, themes.DefaultLightID)
	s.UIFontSize = clampFloat(s.UIFontSize, MinUIFontSize, MaxUIFontSize)
	s.ProseFontSize = clampFloat(s.ProseFontSize, MinProseFontSize, MaxProseFontSize)
	s.LineSpacing = clampFloat(s.LineSpacing, MinLineSpacing, MaxLineSpacing)
	if !s.Typeface.Valid() {
		s.Typeface = fonts.Serif
	}
	s.ProseFont = cleanFontName(s.ProseFont)
	if _, ok := fonts.Find(fonts.Serif, s.CJKForms); !ok || s.CJKForms == fonts.FormsLatin {
		s.CJKForms = ""
	}
	s.HighlightPreset = strings.ToLower(strings.TrimSpace(s.HighlightPreset))
	if !ValidHighlightPreset(s.HighlightPreset) {
		s.HighlightPreset = DefaultHighlightPreset
	}
	s.HighlightDarkFg = cleanHexColor(s.HighlightDarkFg)
	s.HighlightDarkBg = cleanHexColor(s.HighlightDarkBg)
	s.HighlightLightFg = cleanHexColor(s.HighlightLightFg)
	s.HighlightLightBg = cleanHexColor(s.HighlightLightBg)
	s.InlineCodePreset = strings.ToLower(strings.TrimSpace(s.InlineCodePreset))
	if !ValidInlineCodePreset(s.InlineCodePreset) {
		s.InlineCodePreset = DefaultInlineCodePreset
	}
	s.InlineCodeDarkFg = cleanHexColor(s.InlineCodeDarkFg)
	s.InlineCodeDarkBg = cleanHexColor(s.InlineCodeDarkBg)
	s.InlineCodeDarkBorder = cleanHexColor(s.InlineCodeDarkBorder)
	s.InlineCodeLightFg = cleanHexColor(s.InlineCodeLightFg)
	s.InlineCodeLightBg = cleanHexColor(s.InlineCodeLightBg)
	s.InlineCodeLightBorder = cleanHexColor(s.InlineCodeLightBorder)
	return s
}

// Apply mutates a candidate and reports whether the request was valid.
func (s *AppearanceSettings) Apply(change AppearanceChange) bool {
	if s == nil {
		return false
	}
	switch change.Kind {
	case SetTheme:
		appearance := ThemeChoice(change.Theme)
		if !appearance.Valid() {
			return false
		}
		s.Appearance = appearance
	case SetDarkTheme:
		id, ok := parseThemeID(change.ThemeID, themes.DefaultDarkID)
		if !ok {
			return false
		}
		s.DarkTheme = id
	case SetLightTheme:
		id, ok := parseThemeID(change.ThemeID, themes.DefaultLightID)
		if !ok {
			return false
		}
		s.LightTheme = id
	case SetUIFontSize:
		if change.FontSize != change.FontSize {
			return false
		}
		s.UIFontSize = clampFloat(change.FontSize, MinUIFontSize, MaxUIFontSize)
	case SetProseFontSize:
		if change.FontSize != change.FontSize {
			return false
		}
		s.ProseFontSize = clampFloat(change.FontSize, MinProseFontSize, MaxProseFontSize)
	case SetLineSpacing:
		if change.Spacing != change.Spacing {
			return false
		}
		// Spacing moves in steps, kept exact as they add up.
		steps := float32(math.Round(float64(change.Spacing / LineSpacingStep)))
		s.LineSpacing = clampFloat(steps*LineSpacingStep, MinLineSpacing, MaxLineSpacing)
	case SetTypeface:
		if !change.Typeface.Valid() {
			return false
		}
		s.Typeface = change.Typeface
	case SetProseFont:
		font, ok := parseFontName(change.Font)
		if !ok {
			return false
		}
		s.ProseFont = font
	case SetCJKForms:
		if change.Forms == fonts.FormsLatin {
			return false
		}
		if _, ok := fonts.Find(fonts.Serif, change.Forms); !ok && change.Forms != "" {
			return false
		}
		s.CJKForms = change.Forms
	case SetDrawnMenus:
		s.DrawnMenus = change.Drawn
	case SetHighlightPreset:
		preset := strings.ToLower(strings.TrimSpace(change.Preset))
		if !ValidHighlightPreset(preset) {
			return false
		}
		s.HighlightPreset = preset
	case SetHighlightColors:
		if change.Fg == "" && change.Bg == "" {
			return false
		}
		var fg, bg string
		if change.Fg != "" {
			var ok bool
			if fg, ok = NormalizeHexColor(change.Fg); !ok {
				return false
			}
		}
		if change.Bg != "" {
			var ok bool
			if bg, ok = NormalizeHexColor(change.Bg); !ok {
				return false
			}
		}
		s.HighlightPreset = HighlightPresetCustom
		if change.Dark {
			if fg != "" {
				s.HighlightDarkFg = fg
			}
			if bg != "" {
				s.HighlightDarkBg = bg
			}
		} else {
			if fg != "" {
				s.HighlightLightFg = fg
			}
			if bg != "" {
				s.HighlightLightBg = bg
			}
		}
	case ResetHighlight:
		s.HighlightPreset = DefaultHighlightPreset
		s.HighlightDarkFg = ""
		s.HighlightDarkBg = ""
		s.HighlightLightFg = ""
		s.HighlightLightBg = ""
	case SetInlineCodePreset:
		preset := strings.ToLower(strings.TrimSpace(change.Preset))
		if !ValidInlineCodePreset(preset) {
			return false
		}
		s.InlineCodePreset = preset
	case SetInlineCodeColors:
		if change.Fg == "" && change.Bg == "" && change.Border == "" {
			return false
		}
		var fg, bg, border string
		if change.Fg != "" {
			var ok bool
			if fg, ok = NormalizeHexColor(change.Fg); !ok {
				return false
			}
		}
		if change.Bg != "" {
			var ok bool
			if bg, ok = NormalizeHexColor(change.Bg); !ok {
				return false
			}
		}
		if change.Border != "" {
			var ok bool
			if border, ok = NormalizeHexColor(change.Border); !ok {
				return false
			}
		}
		s.InlineCodePreset = InlineCodePresetCustom
		if change.Dark {
			if fg != "" {
				s.InlineCodeDarkFg = fg
			}
			if bg != "" {
				s.InlineCodeDarkBg = bg
			}
			if border != "" {
				s.InlineCodeDarkBorder = border
			}
		} else {
			if fg != "" {
				s.InlineCodeLightFg = fg
			}
			if bg != "" {
				s.InlineCodeLightBg = bg
			}
			if border != "" {
				s.InlineCodeLightBorder = border
			}
		}
	case ResetInlineCode:
		s.InlineCodePreset = DefaultInlineCodePreset
		s.InlineCodeDarkFg = ""
		s.InlineCodeDarkBg = ""
		s.InlineCodeDarkBorder = ""
		s.InlineCodeLightFg = ""
		s.InlineCodeLightBg = ""
		s.InlineCodeLightBorder = ""
	case SetParagraphIndent:
		s.ParagraphIndent = change.ParagraphIndent
	default:
		return false
	}
	return true
}

func clampFloat(value, low, high float32) float32 {
	return max(low, min(value, high))
}

func parseThemeID(raw, defaultID string) (string, bool) {
	id := strings.TrimSpace(raw)
	if id == "" || id == defaultID {
		return "", true
	}
	if !themes.ValidID(id) {
		return "", false
	}
	return id, true
}

func cleanThemeID(raw, defaultID string) string {
	id, ok := parseThemeID(raw, defaultID)
	if !ok {
		return ""
	}
	return id
}

func parseFontName(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if strings.ContainsAny(name, ",\r\n") {
		return "", false
	}
	return name, true
}

func cleanFontName(name string) string {
	cleaned, ok := parseFontName(name)
	if !ok {
		return ""
	}
	return cleaned
}
