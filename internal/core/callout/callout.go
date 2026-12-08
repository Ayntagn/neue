// Package callout defines Markdown callout headers and document styles.
package callout

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Header struct {
	Kind, Title string
	Fold        byte
	TitleOffset int
}

var headerPattern = regexp.MustCompile(`^\\?\[!([A-Za-z](?:[A-Za-z0-9_-]|\\_)*)\\?\]([+-]?)[\t ]*`)

// ParseHeader reads the first line of a quote after its > prefix.
func ParseHeader(line string) (Header, bool) {
	match := headerPattern.FindStringSubmatchIndex(line)
	if match == nil {
		return Header{}, false
	}
	header := Header{Kind: strings.ReplaceAll(line[match[2]:match[3]], `\_`, "_"), Title: line[match[1]:], TitleOffset: match[1]}
	if match[4] < match[5] {
		header.Fold = line[match[4]]
	}
	return header, true
}

// Tone identifies one of the four warm muted Studio callout tones.
type Tone string

const (
	ToneNote   Tone = "note"
	ToneTip    Tone = "tip"
	ToneWarn   Tone = "warn"
	ToneDanger Tone = "danger"
)

const (
	toneColorNote   = "#696685"
	toneColorTip    = "#4c7663"
	toneColorWarn   = "#8d6135"
	toneColorDanger = "#9a5255"
)

// StudioToneColor returns the default warm muted hex accent for tone.
func StudioToneColor(tone Tone) string {
	switch tone {
	case ToneTip:
		return toneColorTip
	case ToneWarn:
		return toneColorWarn
	case ToneDanger:
		return toneColorDanger
	default:
		return toneColorNote
	}
}

type Style struct {
	Kind  string `json:"kind"`
	Name  string `json:"name,omitempty"`
	Icon  string `json:"icon,omitempty"`
	Color string `json:"color,omitempty"`
	Tone  Tone   `json:"tone,omitempty"`
}

// The first eleven kinds follow the original Alert menu (EV-UI-155).
// All standard Obsidian callout types and theorem environments map cleanly onto
// the four warm muted Studio tones (note, tip, warn, danger).
var presets = [...]Style{
	{"note", "Note", "📝", toneColorNote, ToneNote},
	{"tip", "Tip", "💡", toneColorTip, ToneTip},
	{"info", "Info", "ℹ️", toneColorNote, ToneNote},
	{"warning", "Warning", "⚠️", toneColorWarn, ToneWarn},
	{"danger", "Danger", "🔴", toneColorDanger, ToneDanger},
	{"success", "Success", "✅", toneColorTip, ToneTip},
	{"question", "Question", "❓", toneColorWarn, ToneWarn},
	{"example", "Example", "📋", toneColorNote, ToneNote},
	{"quote", "Quote", "💬", toneColorNote, ToneNote},
	{"bug", "Bug", "🐛", toneColorDanger, ToneDanger},
	{"abstract", "Abstract", "📄", toneColorNote, ToneNote},
	{"important", "Important", "❗", toneColorTip, ToneTip},
	{"todo", "Todo", "☑️", toneColorNote, ToneNote},
	{"failure", "Failure", "❌", toneColorDanger, ToneDanger},
	// LaTeX-like Theorem & Callout Manager presets (after menuPresets to keep default Alert menu order).
	{"def", "Definition", "📖", toneColorTip, ToneTip},
	{"definition", "Definition", "📖", toneColorTip, ToneTip},
	{"theorem", "Theorem", "📐", toneColorNote, ToneNote},
	{"lemma", "Lemma", "🧩", toneColorNote, ToneNote},
	{"proposition", "Proposition", "📌", toneColorNote, ToneNote},
	{"corollary", "Corollary", "🔗", toneColorNote, ToneNote},
	{"axiom", "Axiom", "🏛️", toneColorNote, ToneNote},
	{"proof", "Proof", "∎", toneColorNote, ToneNote},
	{"claim", "Claim", "💬", toneColorTip, ToneTip},
	{"remark", "Remark", "✏️", toneColorNote, ToneNote},
	{"conjecture", "Conjecture", "💭", toneColorWarn, ToneWarn},
	{"exercise", "Exercise", "📝", toneColorTip, ToneTip},
	{"hypothesis", "Hypothesis", "🔬", toneColorNote, ToneNote},
	{"assumption", "Assumption", "⚖️", toneColorWarn, ToneWarn},
}

// IsTheoremKind reports whether kind is a numbered mathematical theorem-like
// callout environment from Obsidian's LaTeX-like Theorem Referencer plugin.
func IsTheoremKind(kind string) bool {
	switch strings.ToLower(kind) {
	case "def", "definition", "theorem", "lemma", "proposition", "corollary",
		"axiom", "claim", "conjecture", "exercise", "hypothesis", "assumption":
		return true
	default:
		return false
	}
}

// ParseObsidianCalloutManager imports custom callouts from Obsidian's
// `.obsidian/plugins/callout-manager/data.json`.
func ParseObsidianCalloutManager(data []byte) []Style {
	var payload struct {
		Callouts struct {
			Custom   []string `json:"custom"`
			Settings map[string][]struct {
				Condition struct {
					ColorScheme string `json:"colorScheme"`
				} `json:"condition"`
				Changes struct {
					Icon  string `json:"icon"`
					Color string `json:"color"`
				} `json:"changes"`
			} `json:"settings"`
		} `json:"callouts"`
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil
	}
	var styles []Style
	for kind, entries := range payload.Callouts.Settings {
		st := Style{Kind: strings.ToLower(strings.TrimSpace(kind))}
		for _, entry := range entries {
			if entry.Changes.Color != "" && st.Color == "" {
				if hexColor, ok := parseObsidianRGB(entry.Changes.Color); ok {
					st.Color = hexColor
				}
			}
			if entry.Changes.Icon != "" && st.Icon == "" {
				st.Icon = mapObsidianCalloutIcon(entry.Changes.Icon)
			}
		}
		if normalized, err := Normalize(st); err == nil {
			styles = append(styles, normalized)
		}
	}
	return styles
}

func parseObsidianRGB(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "#") && len(raw) == 7 {
		return strings.ToLower(raw), true
	}
	parts := strings.Split(raw, ",")
	if len(parts) != 3 {
		return "", false
	}
	var rgb [3]int
	for i, part := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(part))
		if err != nil || n < 0 || n > 255 {
			return "", false
		}
		rgb[i] = n
	}
	return fmt.Sprintf("#%02x%02x%02x", rgb[0], rgb[1], rgb[2]), true
}

func mapObsidianCalloutIcon(icon string) string {
	switch strings.ToLower(strings.TrimSpace(icon)) {
	case "lucide-book-open-text", "book-open-text", "lucide-book-open":
		return "📖"
	case "lucide-sparkles", "sparkles":
		return "✨"
	case "lucide-flame", "flame":
		return "🔥"
	case "lucide-check", "check":
		return "✅"
	case "lucide-alert-triangle", "alert-triangle":
		return "⚠️"
	case "lucide-info", "info":
		return "ℹ️"
	case "lucide-pencil", "pencil":
		return "✏️"
	default:
		if strings.HasPrefix(icon, "lucide-") {
			return ""
		}
		return icon
	}
}

const menuPresets = 11

var aliases = map[string]string{
	"hint": "tip", "warn": "warning", "caution": "warning", "attention": "warning", "error": "danger",
	"check": "success", "done": "success", "help": "question", "faq": "question",
	"cite": "quote", "summary": "abstract", "tldr": "abstract", "fail": "failure", "missing": "failure",
}

// ResolveTone maps any standard Obsidian callout type or alias onto one of the
// four warm muted Studio tones (note, tip, warn, danger). Unknown types default
// to ToneNote.
func ResolveTone(kind string) Tone {
	return Resolve(kind, nil).Tone
}

// Resolve applies the user's style for kind, falling back to the palette of
// its alias or to Note. A custom style can override any of the three fields.
func Resolve(kind string, overrides []Style) Style {
	kind = strings.ToLower(kind)
	if kind == "" {
		kind = "note"
	}
	base := kind
	if alias, ok := aliases[kind]; ok {
		base = alias
	}
	style := presets[0]
	for _, preset := range presets {
		if preset.Kind == base {
			style = preset
			break
		}
	}
	if style.Kind != kind {
		style.Kind = kind
		style.Name = displayName(kind)
	}
	if base != kind {
		style = applyStyle(style, base, overrides)
	}
	return applyStyle(style, kind, overrides)
}

func applyStyle(style Style, kind string, overrides []Style) Style {
	for _, override := range overrides {
		if override.Kind != kind {
			continue
		}
		if override.Name != "" {
			style.Name = override.Name
		}
		if override.Icon != "" {
			style.Icon = override.Icon
		}
		if override.Color != "" {
			style.Color = override.Color
		}
		if override.Tone != "" {
			style.Tone = override.Tone
		}
		break
	}
	return style
}

func displayName(kind string) string {
	words := strings.FieldsFunc(kind, func(r rune) bool { return r == '-' || r == '_' })
	for index, word := range words {
		first, length := utf8.DecodeRuneInString(word)
		words[index] = string(unicode.ToUpper(first)) + word[length:]
	}
	return strings.Join(words, " ")
}

// Menu keeps preset positions and adds any custom types in saved order.
func Menu(overrides []Style) []Style {
	styles := make([]Style, 0, menuPresets+len(overrides))
	shown := make(map[string]bool, cap(styles))
	for _, preset := range presets[:menuPresets] {
		styles = append(styles, Resolve(preset.Kind, overrides))
		shown[preset.Kind] = true
	}
	for _, override := range overrides {
		if !shown[override.Kind] {
			styles = append(styles, Resolve(override.Kind, overrides))
			shown[override.Kind] = true
		}
	}
	return styles
}

var (
	ErrKind   = errors.New("type must start with a letter and contain at most 32 letters, digits, hyphens or underscores")
	ErrName   = errors.New("name must be a single line of up to 64 characters")
	ErrIcon   = errors.New("icon must be a single line of up to 12 characters")
	ErrColor  = errors.New("enter a hex color such as #A9C7FF")
	styleKind = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
)

func Normalize(style Style) (Style, error) {
	style.Kind = strings.ToLower(strings.TrimSpace(style.Kind))
	style.Name = strings.TrimSpace(style.Name)
	style.Icon = strings.TrimSpace(style.Icon)
	style.Color = strings.ToLower(strings.TrimSpace(style.Color))
	style.Tone = Tone(strings.ToLower(strings.TrimSpace(string(style.Tone))))
	if style.Tone != "" && style.Tone != ToneNote && style.Tone != ToneTip && style.Tone != ToneWarn && style.Tone != ToneDanger {
		style.Tone = ""
	}
	if !styleKind.MatchString(style.Kind) {
		return Style{}, ErrKind
	}
	if !plainLabel(style.Name, 64) {
		return Style{}, ErrName
	}
	if !plainLabel(style.Icon, 12) {
		return Style{}, ErrIcon
	}
	if style.Color != "" {
		digits := strings.TrimPrefix(style.Color, "#")
		if _, err := hex.DecodeString(digits); len(digits) != 6 || err != nil {
			return Style{}, ErrColor
		}
		style.Color = "#" + digits
	}
	return style, nil
}

func plainLabel(text string, limit int) bool {
	return utf8.ValidString(text) && utf8.RuneCountInString(text) <= limit && strings.IndexFunc(text, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) < 0
}
