package settings

import (
	"math"
	"strings"
)

// Highlight preset IDs.
const (
	HighlightPresetAfterglow = "afterglow"
	HighlightPresetButter    = "butter"
	HighlightPresetSage      = "sage"
	HighlightPresetSky       = "sky"
	HighlightPresetRose      = "rose"
	HighlightPresetLilac     = "lilac"
	HighlightPresetCustom    = "custom"

	DefaultHighlightPreset = HighlightPresetAfterglow
)

// Inline code preset IDs.
const (
	InlineCodePresetSage    = "sage"
	InlineCodePresetClay    = "clay"
	InlineCodePresetSlate   = "slate"
	InlineCodePresetPlum    = "plum"
	InlineCodePresetNeutral = "neutral"
	InlineCodePresetCustom  = "custom"

	DefaultInlineCodePreset = InlineCodePresetSage
)

// WCAGAAContrast is the WCAG 2.1 AA minimum contrast ratio for normal prose text.
const WCAGAAContrast = 4.5

// DefaultDarkPageBg and DefaultLightPageBg are the standard Incipit page surface
// hex colors used to composite translucent highlight and inline-code colors.
const (
	DefaultDarkPageBg  = "#171716"
	DefaultLightPageBg = "#FAF9F6"
)

// HighlightPresets lists all valid highlight preset IDs in swatch display order.
var HighlightPresets = []string{
	HighlightPresetAfterglow,
	HighlightPresetButter,
	HighlightPresetSage,
	HighlightPresetSky,
	HighlightPresetRose,
	HighlightPresetLilac,
	HighlightPresetCustom,
}

// InlineCodePresets lists all valid inline code preset IDs in swatch display order.
var InlineCodePresets = []string{
	InlineCodePresetSage,
	InlineCodePresetClay,
	InlineCodePresetSlate,
	InlineCodePresetPlum,
	InlineCodePresetNeutral,
	InlineCodePresetCustom,
}

// HighlightColorPair holds foreground and background hex colors for a highlight.
type HighlightColorPair struct {
	Fg string
	Bg string
}

// InlineCodeColorSet holds foreground, background, and border hex colors for inline code.
type InlineCodeColorSet struct {
	Fg     string
	Bg     string
	Border string
}

type highlightPresetSpec struct {
	dark  HighlightColorPair
	light HighlightColorPair
}

type inlineCodePresetSpec struct {
	dark  InlineCodeColorSet
	light InlineCodeColorSet
}

var highlightPresetTable = map[string]highlightPresetSpec{
	HighlightPresetAfterglow: {
		dark:  HighlightColorPair{Fg: "#F2E6D6", Bg: "#41362A"},
		light: HighlightColorPair{Fg: "#242320", Bg: "#F7E6C4"},
	},
	HighlightPresetButter: {
		dark:  HighlightColorPair{Fg: "#F3ECCF", Bg: "#423C22"},
		light: HighlightColorPair{Fg: "#242320", Bg: "#FBF0B8"},
	},
	HighlightPresetSage: {
		dark:  HighlightColorPair{Fg: "#DDEBDF", Bg: "#2A3A30"},
		light: HighlightColorPair{Fg: "#1F2A22", Bg: "#DDEEDD"},
	},
	HighlightPresetSky: {
		dark:  HighlightColorPair{Fg: "#DCE6F4", Bg: "#24344A"},
		light: HighlightColorPair{Fg: "#1E2733", Bg: "#DCEAF7"},
	},
	HighlightPresetRose: {
		dark:  HighlightColorPair{Fg: "#F3DCDF", Bg: "#42282C"},
		light: HighlightColorPair{Fg: "#2E1F21", Bg: "#F8DDE0"},
	},
	HighlightPresetLilac: {
		dark:  HighlightColorPair{Fg: "#E4DFF5", Bg: "#322C46"},
		light: HighlightColorPair{Fg: "#26222F", Bg: "#E8E2F6"},
	},
}

var inlineCodePresetTable = map[string]inlineCodePresetSpec{
	InlineCodePresetSage: {
		dark:  InlineCodeColorSet{Fg: "#A9C7BC", Bg: "#1E2422", Border: "#2E3834"},
		light: InlineCodeColorSet{Fg: "#3F6B5C", Bg: "#EEF2EF", Border: "#D8E1DC"},
	},
	InlineCodePresetClay: {
		dark:  InlineCodeColorSet{Fg: "#E0A48F", Bg: "#251E1B", Border: "#3A2C26"},
		light: InlineCodeColorSet{Fg: "#9A4A32", Bg: "#F6EDE8", Border: "#E8D6CD"},
	},
	InlineCodePresetSlate: {
		dark:  InlineCodeColorSet{Fg: "#B4BCCB", Bg: "#1F2124", Border: "#30333A"},
		light: InlineCodeColorSet{Fg: "#4A5468", Bg: "#EEF0F3", Border: "#DCE0E6"},
	},
	InlineCodePresetPlum: {
		dark:  InlineCodeColorSet{Fg: "#C9A9D6", Bg: "#231E25", Border: "#372D3A"},
		light: InlineCodeColorSet{Fg: "#6F4A80", Bg: "#F3EEF5", Border: "#E2D7E7"},
	},
	InlineCodePresetNeutral: {
		dark:  InlineCodeColorSet{Fg: "#E5E3DD", Bg: "#232320", Border: "#2E2E2A"},
		light: InlineCodeColorSet{Fg: "#242320", Bg: "#F1EFEA", Border: "#E4E1DA"},
	},
}

// ValidHighlightPreset reports whether preset is a recognized highlight preset ID.
func ValidHighlightPreset(preset string) bool {
	if preset == HighlightPresetCustom {
		return true
	}
	_, ok := highlightPresetTable[preset]
	return ok
}

// ValidInlineCodePreset reports whether preset is a recognized inline code preset ID.
func ValidInlineCodePreset(preset string) bool {
	if preset == InlineCodePresetCustom {
		return true
	}
	_, ok := inlineCodePresetTable[preset]
	return ok
}

// HighlightPresetColors returns the built-in fg/bg hex colors for a named highlight preset.
func HighlightPresetColors(preset string, dark bool) (HighlightColorPair, bool) {
	spec, ok := highlightPresetTable[preset]
	if !ok {
		return HighlightColorPair{}, false
	}
	if dark {
		return spec.dark, true
	}
	return spec.light, true
}

// InlineCodePresetColors returns the built-in fg/bg/border hex colors for a named inline code preset.
func InlineCodePresetColors(preset string, dark bool) (InlineCodeColorSet, bool) {
	spec, ok := inlineCodePresetTable[preset]
	if !ok {
		return InlineCodeColorSet{}, false
	}
	if dark {
		return spec.dark, true
	}
	return spec.light, true
}

// ParseHexColor parses a #RRGGBB or #RRGGBBAA hex color string into 8-bit RGBA channels.
// For #RRGGBB inputs, alpha is returned as 255.
func ParseHexColor(s string) (r, g, b, a uint8, ok bool) {
	s = strings.TrimSpace(s)
	if len(s) != 7 && len(s) != 9 {
		return 0, 0, 0, 0, false
	}
	if s[0] != '#' {
		return 0, 0, 0, 0, false
	}
	r, ok = parseHexByte(s[1], s[2])
	if !ok {
		return 0, 0, 0, 0, false
	}
	g, ok = parseHexByte(s[3], s[4])
	if !ok {
		return 0, 0, 0, 0, false
	}
	b, ok = parseHexByte(s[5], s[6])
	if !ok {
		return 0, 0, 0, 0, false
	}
	a = 0xFF
	if len(s) == 9 {
		a, ok = parseHexByte(s[7], s[8])
		if !ok {
			return 0, 0, 0, 0, false
		}
	}
	return r, g, b, a, true
}

// NormalizeHexColor trims and uppercases a valid #RRGGBB or #RRGGBBAA color string.
func NormalizeHexColor(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if _, _, _, _, ok := ParseHexColor(s); !ok {
		return "", false
	}
	return strings.ToUpper(s), true
}

// ContrastRatioOnPage computes the WCAG 2.1 relative luminance contrast ratio
// (L1 + 0.05) / (L2 + 0.05) of fgHex rendered over bgHex on an opaque pageBgHex
// surface. bgHex is first alpha-composited over pageBgHex -> effBg, then fgHex
// is alpha-composited over effBg -> effFg.
func ContrastRatioOnPage(fgHex, bgHex, pageBgHex string) (float64, bool) {
	fr, fg, fb, fa, ok := ParseHexColor(fgHex)
	if !ok {
		return 0, false
	}
	br, bg, bb, ba, ok := ParseHexColor(bgHex)
	if !ok {
		return 0, false
	}
	pr, pg, pb, _, ok := ParseHexColor(pageBgHex)
	if !ok {
		return 0, false
	}

	rPage := float64(pr) / 255.0
	gPage := float64(pg) / 255.0
	bPage := float64(pb) / 255.0

	rBg := float64(br) / 255.0
	gBg := float64(bg) / 255.0
	bBg := float64(bb) / 255.0
	if ba < 0xFF {
		alpha := float64(ba) / 255.0
		rBg = rBg*alpha + rPage*(1.0-alpha)
		gBg = gBg*alpha + gPage*(1.0-alpha)
		bBg = bBg*alpha + bPage*(1.0-alpha)
	}

	rFg := float64(fr) / 255.0
	gFg := float64(fg) / 255.0
	bFg := float64(fb) / 255.0
	if fa < 0xFF {
		alpha := float64(fa) / 255.0
		rFg = rFg*alpha + rBg*(1.0-alpha)
		gFg = gFg*alpha + gBg*(1.0-alpha)
		bFg = bFg*alpha + bBg*(1.0-alpha)
	}

	lFg := relativeLuminance(rFg, gFg, bFg)
	lBg := relativeLuminance(rBg, gBg, bBg)
	l1, l2 := lFg, lBg
	if l2 > l1 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05), true
}

// ContrastRatio computes the WCAG 2.1 relative luminance contrast ratio
// (L1 + 0.05) / (L2 + 0.05) between fgHex and bgHex.
// When bgHex has alpha < 255, it composites against both DefaultDarkPageBg and
// DefaultLightPageBg and returns the conservative lower contrast ratio so
// transparent backgrounds never falsely pass contrast checks; callers that know
// the active page background should prefer ContrastRatioOnPage.
func ContrastRatio(fgHex, bgHex string) (float64, bool) {
	_, _, _, ba, ok := ParseHexColor(bgHex)
	if !ok {
		return 0, false
	}
	if ba == 0xFF {
		return ContrastRatioOnPage(fgHex, bgHex, DefaultDarkPageBg)
	}
	darkRatio, ok := ContrastRatioOnPage(fgHex, bgHex, DefaultDarkPageBg)
	if !ok {
		return 0, false
	}
	lightRatio, ok := ContrastRatioOnPage(fgHex, bgHex, DefaultLightPageBg)
	if !ok {
		return 0, false
	}
	return math.Min(darkRatio, lightRatio), true
}

func relativeLuminance(r, g, b float64) float64 {
	return 0.2126*srgbToLinear(r) + 0.7152*srgbToLinear(g) + 0.0722*srgbToLinear(b)
}

func srgbToLinear(c float64) float64 {
	if c <= 0.04045 {
		return c / 12.92
	}
	return math.Pow((c+0.055)/1.055, 2.4)
}

func parseHexByte(hi, lo byte) (uint8, bool) {
	h, ok := parseHexNibble(hi)
	if !ok {
		return 0, false
	}
	l, ok := parseHexNibble(lo)
	if !ok {
		return 0, false
	}
	return (h << 4) | l, true
}

func parseHexNibble(c byte) (uint8, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	default:
		return 0, false
	}
}

func cleanHexColor(s string) string {
	norm, ok := NormalizeHexColor(s)
	if !ok {
		return ""
	}
	return norm
}
