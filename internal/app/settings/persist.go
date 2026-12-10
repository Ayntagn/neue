package settings

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"

	"github.com/caelyreth/incipit/internal/app/fonts"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/migrate"
	"github.com/caelyreth/incipit/internal/editor/policy"
)

// ErrNewerVersion reports a settings record created by a newer build whose
// schema version is higher than persistedVersion.
var ErrNewerVersion = migrate.ErrNewerVersion

// persistedVersion is the current settings record format. Older versions are
// upgraded by internal/app/migrate; newer versions return ErrNewerVersion.
const persistedVersion = migrate.SettingsVersion

// persisted is the settings record as it lives beside the notebook.
// Appearance and writing modes are stored by name, not by enum number, so
// inserting a new mode cannot silently change an old preference.
type persisted struct {
	Version                int                        `json:"version"`
	Motion                 bool                       `json:"motion"`
	Typewriter             bool                       `json:"typewriter"`
	StripMode              bool                       `json:"stripMode,omitempty"`
	Appearance             string                     `json:"appearance"`
	DarkTheme              string                     `json:"darkTheme,omitempty"`
	LightTheme             string                     `json:"lightTheme,omitempty"`
	UIFontSize             float32                    `json:"uiFontSize"`
	ProseSize              float32                    `json:"proseFontSize"`
	LineSpacing            float32                    `json:"lineSpacing"`
	Typeface               string                     `json:"typeface,omitempty"`
	ProseFont              string                     `json:"proseFont,omitempty"`
	CJKForms               string                     `json:"cjkForms,omitempty"`
	Menus                  string                     `json:"menus,omitempty"`
	HighlightPreset        string                     `json:"highlightPreset,omitempty"`
	HighlightDarkFg        string                     `json:"highlightDarkFg,omitempty"`
	HighlightDarkBg        string                     `json:"highlightDarkBg,omitempty"`
	HighlightLightFg       string                     `json:"highlightLightFg,omitempty"`
	HighlightLightBg       string                     `json:"highlightLightBg,omitempty"`
	InlineCodePreset       string                     `json:"inlineCodePreset,omitempty"`
	InlineCodeDarkFg       string                     `json:"inlineCodeDarkFg,omitempty"`
	InlineCodeDarkBg       string                     `json:"inlineCodeDarkBg,omitempty"`
	InlineCodeDarkBorder   string                     `json:"inlineCodeDarkBorder,omitempty"`
	InlineCodeLightFg      string                     `json:"inlineCodeLightFg,omitempty"`
	InlineCodeLightBg      string                     `json:"inlineCodeLightBg,omitempty"`
	InlineCodeLightBorder  string                     `json:"inlineCodeLightBorder,omitempty"`
	ParagraphIndent        bool                       `json:"paragraphIndent,omitempty"`
	CodeLineNumbers        bool                       `json:"codeLineNumbers,omitempty"`
	ExternalIDEPreset      string                     `json:"externalIDEPreset,omitempty"`
	ExternalIDECommand     string                     `json:"externalIDECommand,omitempty"`
	ExternalIDEReturnFocus *bool                      `json:"externalIDEReturnFocus,omitempty"`
	Toolkit                *persistedToolkit          `json:"toolkit,omitempty"`
	Keymap                 map[string]*persistedChord `json:"keymap,omitempty"`
	PolicyValues           map[string]json.RawMessage `json:"policy,omitempty"`
}

type persistedToolkit struct {
	Terminal *persistedTerminal `json:"terminal,omitempty"`
	Browser  *persistedBrowser  `json:"browser,omitempty"`
}

type persistedTerminal struct {
	Enabled      *bool  `json:"enabled,omitempty"`
	Shell        string `json:"shell,omitempty"`
	LoginShell   *bool  `json:"loginShell,omitempty"`
	StartDir     string `json:"startDir,omitempty"`
	FontSize     int    `json:"fontSize,omitempty"`
	Scrollback   int    `json:"scrollback,omitempty"`
	CursorStyle  string `json:"cursorStyle,omitempty"`
	OptionAsMeta bool   `json:"optionAsMeta,omitempty"`
	ConfirmClose *bool  `json:"confirmClose,omitempty"`
}

type persistedBrowser struct {
	Enabled              *bool             `json:"enabled,omitempty"`
	NoteLinkTarget       string            `json:"noteLinkTarget,omitempty"`
	WebEscalation        string            `json:"webEscalation,omitempty"`
	SuggestWebForJS      *bool             `json:"suggestWebForJS,omitempty"`
	PreferMarkdown       *bool             `json:"preferMarkdown,omitempty"`
	Images               string            `json:"images,omitempty"`
	IdleUnloadMinutes    int               `json:"idleUnloadMinutes,omitempty"`
	SearchEngine         string            `json:"searchEngine,omitempty"`
	CustomSearchURL      string            `json:"customSearchURL,omitempty"`
	ClipFolder           string            `json:"clipFolder,omitempty"`
	RememberLogins       *bool             `json:"remember_logins,omitempty"`
	ShareCookiesWithLite *bool             `json:"share_cookies_with_lite,omitempty"`
	ShowBookmarksBar     *bool             `json:"show_bookmarks_bar,omitempty"`
	Bookmarks            []BrowserBookmark `json:"bookmarks,omitempty"`
}

type persistedChord struct {
	Key       string `json:"key"`
	Modifiers uint8  `json:"modifiers"`
}

// Encode writes every setting the app keeps between launches.
func (s State) Encode() ([]byte, error) {
	values, err := json.Marshal(s.Policy)
	if err != nil {
		return nil, fmt.Errorf("settings: encode policy values: %w", err)
	}
	var policyValues map[string]json.RawMessage
	if err := json.Unmarshal(values, &policyValues); err != nil {
		return nil, fmt.Errorf("settings: encode policy values: %w", err)
	}
	appearance := s.Appearance.Normalized()
	externalIDE := s.ExternalIDE.Normalized()
	toolkit := s.Toolkit.Normalized()
	returnFocus := externalIDE.ExternalIDEReturnFocus
	record := persisted{
		Version:                persistedVersion,
		Motion:                 s.Presentation.Motion,
		Typewriter:             s.Presentation.Typewriter,
		StripMode:              s.Presentation.StripMode,
		Appearance:             appearanceName(appearance.Appearance),
		DarkTheme:              appearance.DarkTheme,
		LightTheme:             appearance.LightTheme,
		UIFontSize:             appearance.UIFontSize,
		ProseSize:              appearance.ProseFontSize,
		LineSpacing:            appearance.LineSpacing,
		Typeface:               strings.ToLower(appearance.Typeface.String()),
		ProseFont:              appearance.ProseFont,
		CJKForms:               appearance.CJKForms,
		Menus:                  menusName(appearance.DrawnMenus),
		HighlightPreset:        appearance.HighlightPreset,
		HighlightDarkFg:        appearance.HighlightDarkFg,
		HighlightDarkBg:        appearance.HighlightDarkBg,
		HighlightLightFg:       appearance.HighlightLightFg,
		HighlightLightBg:       appearance.HighlightLightBg,
		InlineCodePreset:       appearance.InlineCodePreset,
		InlineCodeDarkFg:       appearance.InlineCodeDarkFg,
		InlineCodeDarkBg:       appearance.InlineCodeDarkBg,
		InlineCodeDarkBorder:   appearance.InlineCodeDarkBorder,
		InlineCodeLightFg:      appearance.InlineCodeLightFg,
		InlineCodeLightBg:      appearance.InlineCodeLightBg,
		InlineCodeLightBorder:  appearance.InlineCodeLightBorder,
		ParagraphIndent:        appearance.ParagraphIndent,
		CodeLineNumbers:        s.CodeLineNumbers,
		ExternalIDEPreset:      externalIDE.ExternalIDEPreset,
		ExternalIDECommand:     externalIDE.ExternalIDECommand,
		ExternalIDEReturnFocus: &returnFocus,
		Toolkit:                encodePersistedToolkit(toolkit),
		Keymap:                 persistedOverrides(s.Keymap),
		PolicyValues:           policyValues,
	}
	return json.Marshal(record)
}

// Decode replaces s with the recorded settings. A record that cannot be
// read or compiled leaves s unchanged; the caller may then keep defaults
// and tell the person that the preferences were reset. Pages are never
// touched by this reset.
func (s *State) Decode(data []byte) error {
	if s == nil {
		return ErrInvalidChange
	}
	data, err := migrate.Settings(data)
	if err != nil {
		return err
	}
	var record persisted
	if err := json.Unmarshal(data, &record); err != nil {
		return fmt.Errorf("settings: decode: %w", err)
	}
	theme, ok := parseAppearance(record.Appearance)
	if !ok {
		return ErrInvalidAppearance
	}
	values, err := parsePolicyValues(record.PolicyValues)
	if err != nil {
		return err
	}
	prog, err := compileProgram(values)
	if err != nil {
		return fmt.Errorf("settings: compile saved policy values: %w", err)
	}
	keys, err := parseOverrides(keymap.Declared(prog.Catalog()), record.Keymap)
	if err != nil {
		return err
	}
	returnFocus := true
	if record.ExternalIDEReturnFocus != nil {
		returnFocus = *record.ExternalIDEReturnFocus
	}
	candidate := State{
		Presentation: PresentationState{
			Motion:     record.Motion,
			Typewriter: record.Typewriter,
			StripMode:  record.StripMode,
		},
		Appearance: AppearanceSettings{
			Appearance:            theme,
			DarkTheme:             record.DarkTheme,
			LightTheme:            record.LightTheme,
			UIFontSize:            record.UIFontSize,
			ProseFontSize:         record.ProseSize,
			LineSpacing:           record.LineSpacing,
			Typeface:              parseTypeface(record.Typeface),
			ProseFont:             record.ProseFont,
			CJKForms:              record.CJKForms,
			DrawnMenus:            record.Menus == "drawn",
			HighlightPreset:       record.HighlightPreset,
			HighlightDarkFg:       record.HighlightDarkFg,
			HighlightDarkBg:       record.HighlightDarkBg,
			HighlightLightFg:      record.HighlightLightFg,
			HighlightLightBg:      record.HighlightLightBg,
			InlineCodePreset:      record.InlineCodePreset,
			InlineCodeDarkFg:      record.InlineCodeDarkFg,
			InlineCodeDarkBg:      record.InlineCodeDarkBg,
			InlineCodeDarkBorder:  record.InlineCodeDarkBorder,
			InlineCodeLightFg:     record.InlineCodeLightFg,
			InlineCodeLightBg:     record.InlineCodeLightBg,
			InlineCodeLightBorder: record.InlineCodeLightBorder,
			ParagraphIndent:       record.ParagraphIndent,
		}.Normalized(),
		ExternalIDE: ExternalIDESettings{
			ExternalIDEPreset:      record.ExternalIDEPreset,
			ExternalIDECommand:     record.ExternalIDECommand,
			ExternalIDEReturnFocus: returnFocus,
		}.Normalized(),
		CodeLineNumbers: record.CodeLineNumbers,
		Toolkit:         decodePersistedToolkit(record.Toolkit),
		Keymap:          keys,
		Policy:          values,
		Program:         prog,
	}
	*s = candidate
	return nil
}

func boolPtr(v bool) *bool { return &v }

func boolOr(p *bool, def bool) bool {
	if p == nil {
		return def
	}
	return *p
}

func encodePersistedToolkit(t ToolkitSettings) *persistedToolkit {
	return &persistedToolkit{
		Terminal: &persistedTerminal{
			Enabled:      boolPtr(t.Terminal.Enabled),
			Shell:        t.Terminal.Shell,
			LoginShell:   boolPtr(t.Terminal.LoginShell),
			StartDir:     t.Terminal.StartDir,
			FontSize:     t.Terminal.FontSize,
			Scrollback:   t.Terminal.Scrollback,
			CursorStyle:  t.Terminal.CursorStyle,
			OptionAsMeta: t.Terminal.OptionAsMeta,
			ConfirmClose: boolPtr(t.Terminal.ConfirmClose),
		},
		Browser: &persistedBrowser{
			Enabled:              boolPtr(t.Browser.Enabled),
			NoteLinkTarget:       t.Browser.NoteLinkTarget,
			WebEscalation:        t.Browser.WebEscalation,
			SuggestWebForJS:      boolPtr(t.Browser.SuggestWebForJS),
			PreferMarkdown:       boolPtr(t.Browser.PreferMarkdown),
			Images:               t.Browser.Images,
			IdleUnloadMinutes:    t.Browser.IdleUnloadMinutes,
			SearchEngine:         t.Browser.SearchEngine,
			CustomSearchURL:      t.Browser.CustomSearchURL,
			ClipFolder:           t.Browser.ClipFolder,
			RememberLogins:       boolPtr(t.Browser.RememberLogins),
			ShareCookiesWithLite: boolPtr(t.Browser.ShareCookiesWithLite),
			ShowBookmarksBar:     boolPtr(t.Browser.ShowBookmarksBar),
			Bookmarks:            t.Browser.Bookmarks,
		},
	}
}

func decodePersistedToolkit(p *persistedToolkit) ToolkitSettings {
	out := DefaultToolkit()
	if p == nil {
		return out
	}
	if p.Terminal != nil {
		out.Terminal = TerminalSettings{
			Enabled:      boolOr(p.Terminal.Enabled, out.Terminal.Enabled),
			Shell:        p.Terminal.Shell,
			LoginShell:   boolOr(p.Terminal.LoginShell, out.Terminal.LoginShell),
			StartDir:     p.Terminal.StartDir,
			FontSize:     p.Terminal.FontSize,
			Scrollback:   p.Terminal.Scrollback,
			CursorStyle:  p.Terminal.CursorStyle,
			OptionAsMeta: p.Terminal.OptionAsMeta,
			ConfirmClose: boolOr(p.Terminal.ConfirmClose, out.Terminal.ConfirmClose),
		}.Normalized()
	}
	if p.Browser != nil {
		out.Browser = BrowserSettings{
			Enabled:              boolOr(p.Browser.Enabled, out.Browser.Enabled),
			NoteLinkTarget:       p.Browser.NoteLinkTarget,
			WebEscalation:        p.Browser.WebEscalation,
			SuggestWebForJS:      boolOr(p.Browser.SuggestWebForJS, out.Browser.SuggestWebForJS),
			PreferMarkdown:       boolOr(p.Browser.PreferMarkdown, out.Browser.PreferMarkdown),
			Images:               p.Browser.Images,
			IdleUnloadMinutes:    p.Browser.IdleUnloadMinutes,
			SearchEngine:         p.Browser.SearchEngine,
			CustomSearchURL:      p.Browser.CustomSearchURL,
			ClipFolder:           p.Browser.ClipFolder,
			RememberLogins:       boolOr(p.Browser.RememberLogins, out.Browser.RememberLogins),
			ShareCookiesWithLite: boolOr(p.Browser.ShareCookiesWithLite, out.Browser.ShareCookiesWithLite),
			ShowBookmarksBar:     boolOr(p.Browser.ShowBookmarksBar, out.Browser.ShowBookmarksBar),
			Bookmarks:            p.Browser.Bookmarks,
		}.Normalized()
	}
	return out.Normalized()
}

// menusName is how a record names the menus chosen: "drawn" for the
// app's own, nothing for the system's.
func menusName(drawn bool) string {
	if drawn {
		return "drawn"
	}
	return ""
}

// parseTypeface is the style a record names, Serif for none or one not
// known.
func parseTypeface(name string) fonts.Style {
	if name == "sans" {
		return fonts.Sans
	}
	return fonts.Serif
}

func appearanceName(theme ThemeChoice) string {
	switch theme {
	case Daybreak:
		return "light"
	case System:
		return "system"
	default:
		return "dark"
	}
}

func parseAppearance(name string) (ThemeChoice, bool) {
	switch name {
	case "dark":
		return Starfield, true
	case "light":
		return Daybreak, true
	case "system":
		return System, true
	default:
		return 0, false
	}
}

func persistedOverrides(keys *keymap.Keymap) map[string]*persistedChord {
	if keys == nil {
		return nil
	}
	overrides := keys.Overrides()
	if len(overrides) == 0 {
		return nil
	}
	out := make(map[string]*persistedChord, len(overrides))
	for command, chord := range overrides {
		var saved *persistedChord
		if chord != nil {
			saved = &persistedChord{Key: chord.Key, Modifiers: uint8(chord.Modifiers)}
		}
		out[string(command)] = saved
	}
	return out
}

func parseOverrides(commands []keymap.Command, saved map[string]*persistedChord) (*keymap.Keymap, error) {
	declared := keymap.Default(commands)
	overrides := keymap.Overrides{}
	for name, saved := range saved {
		command := keymap.CommandID(name)
		if _, ok := declared.Command(command); !ok {
			continue
		}
		if saved == nil {
			overrides[command] = nil
			continue
		}
		chord := keymap.Chord{Key: saved.Key, Modifiers: keymap.Modifiers(saved.Modifiers)}
		overrides[command] = &chord
	}
	keys, err := keymap.New(commands, overrides)
	if err != nil {
		return nil, fmt.Errorf("settings: saved keymap: %w", err)
	}
	return keys, nil
}

// parsePolicyValues reads values against this build's catalog. Options the
// build no longer knows, or values outside their domain, are dropped, so a
// settings record survives a policy being added or removed.
func parsePolicyValues(saved map[string]json.RawMessage) (policy.Values, error) {
	if len(saved) == 0 {
		return nil, nil
	}
	catalog := DefaultState().Program.Catalog()
	known := make(map[string]policy.OptionInfo)
	for _, p := range catalog.Policies {
		for _, o := range p.Options {
			known[o.Key] = o
		}
	}
	values := policy.Values{}
	for key, raw := range saved {
		info, ok := known[key]
		if !ok {
			continue
		}
		value, ok, err := parseOption(info, raw)
		if err != nil {
			return nil, fmt.Errorf("settings: option %s: %w", key, err)
		}
		if ok {
			values[key] = value
		}
	}
	if len(values) == 0 {
		return nil, nil
	}
	return values, nil
}

func parseOption(info policy.OptionInfo, raw json.RawMessage) (any, bool, error) {
	switch info.Kind {
	case policy.OptionBool:
		var value bool
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, false, nil
		}
		return value, true, nil
	case policy.OptionInt:
		var value int
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, false, nil
		}
		if value < info.Min || value > info.Max {
			return nil, false, nil
		}
		return value, true, nil
	case policy.OptionEnum:
		return parseChoice(info.Choices, raw)
	case policy.OptionList:
		var raws []json.RawMessage
		if err := json.Unmarshal(raw, &raws); err != nil {
			return nil, false, nil
		}
		if len(raws) == 0 || len(info.Choices) == 0 {
			return nil, false, nil
		}
		list := reflect.MakeSlice(reflect.SliceOf(reflect.TypeOf(info.Choices[0])), 0, len(raws))
		for _, item := range raws {
			value, ok, err := parseChoice(info.Choices, item)
			if err != nil || !ok {
				return nil, false, nil
			}
			list = reflect.Append(list, reflect.ValueOf(value))
		}
		return list.Interface(), true, nil
	}
	return nil, false, nil
}

func parseChoice(choices []any, raw json.RawMessage) (any, bool, error) {
	for _, choice := range choices {
		target := reflect.New(reflect.TypeOf(choice))
		if err := json.Unmarshal(raw, target.Interface()); err != nil {
			continue
		}
		if reflect.DeepEqual(choice, target.Elem().Interface()) {
			return choice, true, nil
		}
	}
	return nil, false, nil
}
