package themes

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	// DefaultHighlightPresetID is the default ==highlight== color preset.
	DefaultHighlightPresetID = "afterglow"

	// DefaultInlineCodePresetID is the default `inline code` color preset.
	DefaultInlineCodePresetID = "sage"
)

// ProseHighlightColors holds foreground and background colors for ==highlight==.
type ProseHighlightColors struct {
	Fg Color
	Bg Color
}

// ProseInlineCodeColors holds foreground, background, and 1px hairline border
// colors for `inline code`.
type ProseInlineCodeColors struct {
	Fg     Color
	Bg     Color
	Border Color
}

// HighlightPreset is a named built-in ==highlight== color preset.
type HighlightPreset struct {
	ID    string
	Name  string
	Dark  ProseHighlightColors
	Light ProseHighlightColors
}

// InlineCodePreset is a named built-in `inline code` color preset.
type InlineCodePreset struct {
	ID    string
	Name  string
	Dark  ProseInlineCodeColors
	Light ProseInlineCodeColors
}

var highlightPresets = []HighlightPreset{
	{
		ID:    "afterglow",
		Name:  "Afterglow",
		Dark:  ProseHighlightColors{Fg: RGB(0xFF, 0xF3, 0xD6), Bg: RGB(0x59, 0x43, 0x1A)},
		Light: ProseHighlightColors{Fg: RGB(0x24, 0x20, 0x16), Bg: RGB(0xFC, 0xE4, 0x9C)},
	},
	{
		ID:    "butter",
		Name:  "Butter",
		Dark:  ProseHighlightColors{Fg: RGB(0xF3, 0xEC, 0xCF), Bg: RGB(0x42, 0x3C, 0x22)},
		Light: ProseHighlightColors{Fg: RGB(0x24, 0x23, 0x20), Bg: RGB(0xFB, 0xF0, 0xB8)},
	},
	{
		ID:    "sage",
		Name:  "Sage",
		Dark:  ProseHighlightColors{Fg: RGB(0xDD, 0xEB, 0xDF), Bg: RGB(0x2A, 0x3A, 0x30)},
		Light: ProseHighlightColors{Fg: RGB(0x1F, 0x2A, 0x22), Bg: RGB(0xDD, 0xEE, 0xDD)},
	},
	{
		ID:    "sky",
		Name:  "Sky",
		Dark:  ProseHighlightColors{Fg: RGB(0xDC, 0xE6, 0xF4), Bg: RGB(0x24, 0x34, 0x4A)},
		Light: ProseHighlightColors{Fg: RGB(0x1E, 0x27, 0x33), Bg: RGB(0xDC, 0xEA, 0xF7)},
	},
	{
		ID:    "rose",
		Name:  "Rose",
		Dark:  ProseHighlightColors{Fg: RGB(0xF3, 0xDC, 0xDF), Bg: RGB(0x42, 0x28, 0x2C)},
		Light: ProseHighlightColors{Fg: RGB(0x2E, 0x1F, 0x21), Bg: RGB(0xF8, 0xDD, 0xE0)},
	},
	{
		ID:    "lilac",
		Name:  "Lilac",
		Dark:  ProseHighlightColors{Fg: RGB(0xE4, 0xDF, 0xF5), Bg: RGB(0x32, 0x2C, 0x46)},
		Light: ProseHighlightColors{Fg: RGB(0x26, 0x22, 0x2F), Bg: RGB(0xE8, 0xE2, 0xF6)},
	},
}

var inlineCodePresets = []InlineCodePreset{
	{
		ID:    "sage",
		Name:  "Sage",
		Dark:  ProseInlineCodeColors{Fg: RGB(0xA9, 0xC7, 0xBC), Bg: RGB(0x1E, 0x25, 0x23), Border: RGB(0x32, 0x40, 0x3B)},
		Light: ProseInlineCodeColors{Fg: RGB(0x2F, 0x61, 0x50), Bg: RGB(0xEB, 0xF2, 0xEE), Border: RGB(0xC9, 0xD8, 0xD0)},
	},
	{
		ID:    "clay",
		Name:  "Clay",
		Dark:  ProseInlineCodeColors{Fg: RGB(0xE0, 0xA4, 0x8F), Bg: RGB(0x25, 0x1E, 0x1B), Border: RGB(0x3A, 0x2C, 0x26)},
		Light: ProseInlineCodeColors{Fg: RGB(0x9A, 0x4A, 0x32), Bg: RGB(0xF6, 0xED, 0xE8), Border: RGB(0xE8, 0xD6, 0xCD)},
	},
	{
		ID:    "slate",
		Name:  "Slate",
		Dark:  ProseInlineCodeColors{Fg: RGB(0xB4, 0xBC, 0xCB), Bg: RGB(0x1F, 0x21, 0x24), Border: RGB(0x30, 0x33, 0x3A)},
		Light: ProseInlineCodeColors{Fg: RGB(0x4A, 0x54, 0x68), Bg: RGB(0xEE, 0xF0, 0xF3), Border: RGB(0xDC, 0xE0, 0xE6)},
	},
	{
		ID:    "plum",
		Name:  "Plum",
		Dark:  ProseInlineCodeColors{Fg: RGB(0xC9, 0xA9, 0xD6), Bg: RGB(0x23, 0x1E, 0x25), Border: RGB(0x37, 0x2D, 0x3A)},
		Light: ProseInlineCodeColors{Fg: RGB(0x6F, 0x4A, 0x80), Bg: RGB(0xF3, 0xEE, 0xF5), Border: RGB(0xE2, 0xD7, 0xE7)},
	},
	{
		ID:    "neutral",
		Name:  "Neutral",
		Dark:  ProseInlineCodeColors{Fg: RGB(0xE5, 0xE3, 0xDD), Bg: RGB(0x23, 0x23, 0x20), Border: RGB(0x2E, 0x2E, 0x2A)},
		Light: ProseInlineCodeColors{Fg: RGB(0x24, 0x23, 0x20), Bg: RGB(0xF1, 0xEF, 0xEA), Border: RGB(0xE4, 0xE1, 0xDA)},
	},
}

// HighlightPresets returns all built-in highlight presets in display order.
func HighlightPresets() []HighlightPreset {
	return slices.Clone(highlightPresets)
}

// InlineCodePresets returns all built-in inline code presets in display order.
func InlineCodePresets() []InlineCodePreset {
	return slices.Clone(inlineCodePresets)
}

// HighlightPresetByID looks up a built-in highlight preset by id (case-insensitive).
func HighlightPresetByID(id string) (HighlightPreset, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, p := range highlightPresets {
		if p.ID == want {
			return p, true
		}
	}
	return HighlightPreset{}, false
}

// InlineCodePresetByID looks up a built-in inline code preset by id (case-insensitive).
func InlineCodePresetByID(id string) (InlineCodePreset, bool) {
	want := strings.ToLower(strings.TrimSpace(id))
	for _, p := range inlineCodePresets {
		if p.ID == want {
			return p, true
		}
	}
	return InlineCodePreset{}, false
}

// DefaultHighlightColors returns the default Afterglow highlight colors for dark or light polarity.
func DefaultHighlightColors(dark bool) ProseHighlightColors {
	if dark {
		return highlightPresets[0].Dark
	}
	return highlightPresets[0].Light
}

// DefaultInlineCodeColors returns the default Sage inline code colors for dark or light polarity.
func DefaultInlineCodeColors(dark bool) ProseInlineCodeColors {
	if dark {
		return inlineCodePresets[0].Dark
	}
	return inlineCodePresets[0].Light
}

// ParseHexColor parses a #RRGGBB or #RRGGBBAA hex color string.
func ParseHexColor(raw string) (Color, error) {
	return parseHex(raw, true)
}

// FormatHex formats c as #RRGGBB when opaque or #RRGGBBAA when translucent.
func FormatHex(c Color) string {
	if c.A == 255 {
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A)
}

// --- JSON schema types for prose highlight / inlineCode / paragraphIndent ---

// ProseColorPairSpec represents dark/light fg/bg hex overrides for highlight.
type ProseColorPairSpec struct {
	Fg         string `json:"fg,omitempty"`
	Bg         string `json:"bg,omitempty"`
	Foreground string `json:"foreground,omitempty"`
	Background string `json:"background,omitempty"`
}

// ProseHighlightSpec supports both the nested preset+dark/light form and the
// flat foreground/background form in overrides.prose.highlight.
type ProseHighlightSpec struct {
	Preset     string              `json:"preset,omitempty"`
	Dark       *ProseColorPairSpec `json:"dark,omitempty"`
	Light      *ProseColorPairSpec `json:"light,omitempty"`
	Fg         string              `json:"fg,omitempty"`
	Bg         string              `json:"bg,omitempty"`
	Foreground string              `json:"foreground,omitempty"`
	Background string              `json:"background,omitempty"`
}

// ProseCodeColorSpec represents dark/light fg/bg/border hex overrides for inlineCode.
type ProseCodeColorSpec struct {
	Fg         string `json:"fg,omitempty"`
	Bg         string `json:"bg,omitempty"`
	Border     string `json:"border,omitempty"`
	Foreground string `json:"foreground,omitempty"`
	Background string `json:"background,omitempty"`
}

// ProseInlineCodeSpec supports both the nested preset+dark/light form and the
// flat foreground/background/border form in overrides.prose.inlineCode.
type ProseInlineCodeSpec struct {
	Preset     string              `json:"preset,omitempty"`
	Dark       *ProseCodeColorSpec `json:"dark,omitempty"`
	Light      *ProseCodeColorSpec `json:"light,omitempty"`
	Fg         string              `json:"fg,omitempty"`
	Bg         string              `json:"bg,omitempty"`
	Border     string              `json:"border,omitempty"`
	Foreground string              `json:"foreground,omitempty"`
	Background string              `json:"background,omitempty"`
}

// --- Resolved layered prose overrides ---

// ProseColorOverride is an optional resolved color field.
type ProseColorOverride struct {
	Set   bool
	Color Color
}

// ProseHighlightOverride holds parsed highlight overrides from one layer
// (theme file, app settings, or vault .incipit-theme.json).
type ProseHighlightOverride struct {
	Preset  string
	Fg      ProseColorOverride
	Bg      ProseColorOverride
	DarkFg  ProseColorOverride
	DarkBg  ProseColorOverride
	LightFg ProseColorOverride
	LightBg ProseColorOverride
}

// Empty reports whether no highlight override fields are set.
func (o ProseHighlightOverride) Empty() bool {
	return o.Preset == "" && !o.Fg.Set && !o.Bg.Set && !o.DarkFg.Set && !o.DarkBg.Set && !o.LightFg.Set && !o.LightBg.Set
}

// ProseInlineCodeOverride holds parsed inline code overrides from one layer.
type ProseInlineCodeOverride struct {
	Preset      string
	Fg          ProseColorOverride
	Bg          ProseColorOverride
	Border      ProseColorOverride
	DarkFg      ProseColorOverride
	DarkBg      ProseColorOverride
	DarkBorder  ProseColorOverride
	LightFg     ProseColorOverride
	LightBg     ProseColorOverride
	LightBorder ProseColorOverride
}

// Empty reports whether no inline code override fields are set.
func (o ProseInlineCodeOverride) Empty() bool {
	return o.Preset == "" &&
		!o.Fg.Set && !o.Bg.Set && !o.Border.Set &&
		!o.DarkFg.Set && !o.DarkBg.Set && !o.DarkBorder.Set &&
		!o.LightFg.Set && !o.LightBg.Set && !o.LightBorder.Set
}

// ProseOverrides holds layered prose appearance overrides.
type ProseOverrides struct {
	Highlight          ProseHighlightOverride
	InlineCode         ProseInlineCodeOverride
	HasParagraphIndent bool
	ParagraphIndent    bool
}

// Empty reports whether no prose overrides are set.
func (o ProseOverrides) Empty() bool {
	return o.Highlight.Empty() && o.InlineCode.Empty() && !o.HasParagraphIndent
}

// ApplyHighlight merges o onto base for the given polarity. Within a layer,
// Preset is applied first, then flat fg/bg, then polarity-specific fg/bg.
func (o ProseHighlightOverride) Apply(base ProseHighlightColors, dark bool) ProseHighlightColors {
	out := base
	if o.Preset != "" {
		if preset, ok := HighlightPresetByID(o.Preset); ok {
			if dark {
				out = preset.Dark
			} else {
				out = preset.Light
			}
		}
	}
	if o.Fg.Set {
		out.Fg = o.Fg.Color
	}
	if o.Bg.Set {
		out.Bg = o.Bg.Color
	}
	if dark {
		if o.DarkFg.Set {
			out.Fg = o.DarkFg.Color
		}
		if o.DarkBg.Set {
			out.Bg = o.DarkBg.Color
		}
	} else {
		if o.LightFg.Set {
			out.Fg = o.LightFg.Color
		}
		if o.LightBg.Set {
			out.Bg = o.LightBg.Color
		}
	}
	return out
}

// Apply merges o onto base for the given polarity. Within a layer,
// Preset is applied first, then flat fg/bg/border, then polarity-specific fields.
func (o ProseInlineCodeOverride) Apply(base ProseInlineCodeColors, dark bool) ProseInlineCodeColors {
	out := base
	if o.Preset != "" {
		if preset, ok := InlineCodePresetByID(o.Preset); ok {
			if dark {
				out = preset.Dark
			} else {
				out = preset.Light
			}
		}
	}
	if o.Fg.Set {
		out.Fg = o.Fg.Color
	}
	if o.Bg.Set {
		out.Bg = o.Bg.Color
	}
	if o.Border.Set {
		out.Border = o.Border.Color
	}
	if dark {
		if o.DarkFg.Set {
			out.Fg = o.DarkFg.Color
		}
		if o.DarkBg.Set {
			out.Bg = o.DarkBg.Color
		}
		if o.DarkBorder.Set {
			out.Border = o.DarkBorder.Color
		}
	} else {
		if o.LightFg.Set {
			out.Fg = o.LightFg.Color
		}
		if o.LightBg.Set {
			out.Bg = o.LightBg.Color
		}
		if o.LightBorder.Set {
			out.Border = o.LightBorder.Color
		}
	}
	return out
}

// ResolveProseHighlight applies layers in order (later wins, field by field) onto base.
func ResolveProseHighlight(base ProseHighlightColors, dark bool, layers ...*ProseOverrides) ProseHighlightColors {
	out := base
	for _, layer := range layers {
		if layer != nil && !layer.Highlight.Empty() {
			out = layer.Highlight.Apply(out, dark)
		}
	}
	return out
}

// ResolveProseInlineCode applies layers in order (later wins, field by field) onto base.
func ResolveProseInlineCode(base ProseInlineCodeColors, dark bool, layers ...*ProseOverrides) ProseInlineCodeColors {
	out := base
	for _, layer := range layers {
		if layer != nil && !layer.InlineCode.Empty() {
			out = layer.InlineCode.Apply(out, dark)
		}
	}
	return out
}

// ResolveParagraphIndent applies layers in order (later wins) onto base.
func ResolveParagraphIndent(base bool, layers ...*ProseOverrides) bool {
	out := base
	for _, layer := range layers {
		if layer != nil && layer.HasParagraphIndent {
			out = layer.ParagraphIndent
		}
	}
	return out
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func parseLenientHex(field, raw string, warnings *[]string) ProseColorOverride {
	if strings.TrimSpace(raw) == "" {
		return ProseColorOverride{}
	}
	c, err := parseHex(raw, true)
	if err != nil {
		msg := fmt.Sprintf("themes: ignoring invalid %s %q: %v", field, raw, err)
		log.Print(msg)
		if warnings != nil {
			*warnings = append(*warnings, msg)
		}
		return ProseColorOverride{}
	}
	return ProseColorOverride{Set: true, Color: c}
}

// ParseProseOverridesSpec parses overrides.prose leniently: invalid hex strings
// or unknown preset/indent values drop only that field and log a warning.
func ParseProseOverridesSpec(spec *ProseOverridesSpec) (ProseOverrides, []string) {
	if spec == nil {
		return ProseOverrides{}, nil
	}
	var out ProseOverrides
	var warnings []string

	if hl := spec.Highlight; hl != nil {
		if preset := strings.ToLower(strings.TrimSpace(hl.Preset)); preset != "" {
			if _, ok := HighlightPresetByID(preset); ok {
				out.Highlight.Preset = preset
			} else if preset != "custom" {
				msg := fmt.Sprintf("themes: ignoring unknown overrides.prose.highlight.preset %q", hl.Preset)
				log.Print(msg)
				warnings = append(warnings, msg)
			}
		}
		out.Highlight.Fg = parseLenientHex("overrides.prose.highlight.fg", firstNonEmpty(hl.Fg, hl.Foreground), &warnings)
		out.Highlight.Bg = parseLenientHex("overrides.prose.highlight.bg", firstNonEmpty(hl.Bg, hl.Background), &warnings)
		if hl.Dark != nil {
			out.Highlight.DarkFg = parseLenientHex("overrides.prose.highlight.dark.fg", firstNonEmpty(hl.Dark.Fg, hl.Dark.Foreground), &warnings)
			out.Highlight.DarkBg = parseLenientHex("overrides.prose.highlight.dark.bg", firstNonEmpty(hl.Dark.Bg, hl.Dark.Background), &warnings)
		}
		if hl.Light != nil {
			out.Highlight.LightFg = parseLenientHex("overrides.prose.highlight.light.fg", firstNonEmpty(hl.Light.Fg, hl.Light.Foreground), &warnings)
			out.Highlight.LightBg = parseLenientHex("overrides.prose.highlight.light.bg", firstNonEmpty(hl.Light.Bg, hl.Light.Background), &warnings)
		}
	}

	if ic := spec.InlineCode; ic != nil {
		if preset := strings.ToLower(strings.TrimSpace(ic.Preset)); preset != "" {
			if _, ok := InlineCodePresetByID(preset); ok {
				out.InlineCode.Preset = preset
			} else if preset != "custom" {
				msg := fmt.Sprintf("themes: ignoring unknown overrides.prose.inlineCode.preset %q", ic.Preset)
				log.Print(msg)
				warnings = append(warnings, msg)
			}
		}
		out.InlineCode.Fg = parseLenientHex("overrides.prose.inlineCode.fg", firstNonEmpty(ic.Fg, ic.Foreground), &warnings)
		out.InlineCode.Bg = parseLenientHex("overrides.prose.inlineCode.bg", firstNonEmpty(ic.Bg, ic.Background), &warnings)
		out.InlineCode.Border = parseLenientHex("overrides.prose.inlineCode.border", ic.Border, &warnings)
		if ic.Dark != nil {
			out.InlineCode.DarkFg = parseLenientHex("overrides.prose.inlineCode.dark.fg", firstNonEmpty(ic.Dark.Fg, ic.Dark.Foreground), &warnings)
			out.InlineCode.DarkBg = parseLenientHex("overrides.prose.inlineCode.dark.bg", firstNonEmpty(ic.Dark.Bg, ic.Dark.Background), &warnings)
			out.InlineCode.DarkBorder = parseLenientHex("overrides.prose.inlineCode.dark.border", ic.Dark.Border, &warnings)
		}
		if ic.Light != nil {
			out.InlineCode.LightFg = parseLenientHex("overrides.prose.inlineCode.light.fg", firstNonEmpty(ic.Light.Fg, ic.Light.Foreground), &warnings)
			out.InlineCode.LightBg = parseLenientHex("overrides.prose.inlineCode.light.bg", firstNonEmpty(ic.Light.Bg, ic.Light.Background), &warnings)
			out.InlineCode.LightBorder = parseLenientHex("overrides.prose.inlineCode.light.border", ic.Light.Border, &warnings)
		}
	}

	if rawIndent := strings.ToLower(strings.TrimSpace(spec.ParagraphIndent)); rawIndent != "" {
		switch rawIndent {
		case "off":
			out.HasParagraphIndent = true
			out.ParagraphIndent = false
		case "2em":
			out.HasParagraphIndent = true
			out.ParagraphIndent = true
		default:
			msg := fmt.Sprintf("themes: ignoring unknown overrides.prose.paragraphIndent %q (expected \"off\" or \"2em\")", spec.ParagraphIndent)
			log.Print(msg)
			warnings = append(warnings, msg)
		}
	}

	return out, warnings
}

// VaultTheme holds the prose overrides loaded from <vaultRoot>/.incipit-theme.json.
type VaultTheme struct {
	Exists   bool
	Path     string
	Prose    ProseOverrides
	Warnings []string
}

type vaultThemeDoc struct {
	Overrides *OverridesSpec `json:"overrides,omitempty"`
}

// ParseVaultTheme parses a vault .incipit-theme.json document (which may hold
// only {"overrides": {"prose": ...}} or a full ThemeSpec). Invalid hex values
// drop only the offending field and are recorded in Warnings.
func ParseVaultTheme(data []byte) (VaultTheme, error) {
	var doc vaultThemeDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return VaultTheme{Exists: true}, fmt.Errorf("%w: %v", ErrInvalidFormat, err)
	}
	vt := VaultTheme{Exists: true}
	if doc.Overrides != nil && doc.Overrides.Prose != nil {
		vt.Prose, vt.Warnings = ParseProseOverridesSpec(doc.Overrides.Prose)
	}
	return vt, nil
}

// LoadVaultTheme reads and parses <vaultRoot>/.incipit-theme.json.
// When the file does not exist, Exists is false and err is nil.
func LoadVaultTheme(vaultRoot string) (VaultTheme, error) {
	if strings.TrimSpace(vaultRoot) == "" {
		return VaultTheme{}, nil
	}
	path := filepath.Join(vaultRoot, FileExtension)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return VaultTheme{Path: path}, nil
		}
		return VaultTheme{Path: path}, err
	}
	vt, err := ParseVaultTheme(data)
	vt.Path = path
	return vt, err
}
