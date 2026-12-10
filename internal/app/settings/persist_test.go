package settings

import (
	"errors"
	"maps"
	"reflect"
	"testing"

	"github.com/caelyreth/incipit/internal/app/fonts"
	"github.com/caelyreth/incipit/internal/app/keymap"
)

func TestSettingsRoundTrip(t *testing.T) {
	state := DefaultState()
	state.Presentation = PresentationState{Motion: true, Typewriter: true}
	state.Appearance = AppearanceSettings{
		Appearance:            Daybreak,
		UIFontSize:            20,
		ProseFontSize:         21,
		LineSpacing:           2,
		Typeface:              fonts.Sans,
		ProseFont:             "Georgia",
		CJKForms:              "jp",
		DrawnMenus:            true,
		HighlightPreset:       HighlightPresetCustom,
		HighlightDarkFg:       "#F2E6D6",
		HighlightDarkBg:       "#41362A",
		HighlightLightFg:      "#242320",
		HighlightLightBg:      "#F7E6C4",
		InlineCodePreset:      InlineCodePresetCustom,
		InlineCodeDarkFg:      "#A9C7BC",
		InlineCodeDarkBg:      "#1E2422",
		InlineCodeDarkBorder:  "#2E3834",
		InlineCodeLightFg:     "#3F6B5C",
		InlineCodeLightBg:     "#EEF2EF",
		InlineCodeLightBorder: "#D8E1DC",
		ParagraphIndent:       true,
	}
	state.ExternalIDE = ExternalIDESettings{
		ExternalIDEPreset:      ExternalIDEPresetCursor,
		ExternalIDECommand:     "cursor --wait {file}",
		ExternalIDEReturnFocus: false,
	}
	state.CodeLineNumbers = true
	state.Toolkit = ToolkitSettings{
		Terminal: TerminalSettings{
			Enabled:      false,
			Shell:        "/bin/zsh",
			LoginShell:   false,
			StartDir:     TerminalStartDirVault,
			FontSize:     15,
			Scrollback:   3000,
			CursorStyle:  TerminalCursorBlock,
			OptionAsMeta: true,
			ConfirmClose: false,
		},
		Browser: BrowserSettings{
			Enabled:              false,
			NoteLinkTarget:       BrowserLinkTargetSystem,
			WebEscalation:        BrowserEscalationAsk,
			SuggestWebForJS:      false,
			PreferMarkdown:       false,
			Images:               BrowserImagesOff,
			IdleUnloadMinutes:    2,
			SearchEngine:         BrowserSearchCustom,
			CustomSearchURL:      "https://search.example.com/?q=%s",
			ClipFolder:           "Saved",
			RememberLogins:       false,
			ShareCookiesWithLite: false,
			ShowBookmarksBar:     false,
			Bookmarks: []BrowserBookmark{
				{ID: "go-docs", Title: "Go Docs", URL: "https://go.dev/doc/"},
				{ID: "mdn", Title: "MDN", URL: "https://developer.mozilla.org/en-US/"},
			},
		},
	}
	keys, err := state.Keymap.Remap(keymap.Typewriter, keymap.NewChord("y", keymap.ModifiersPrimary|keymap.ModifiersShift), "")
	if err != nil {
		t.Fatal(err)
	}
	state.Keymap = keys
	if _, err := state.Apply(SetOption("notation.reveal", "hidden")); err != nil {
		t.Fatal(err)
	}

	data, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := restored.Decode(data); err != nil {
		t.Fatal(err)
	}
	if restored.Presentation != state.Presentation || restored.Appearance != state.Appearance ||
		restored.ExternalIDE != state.ExternalIDE || restored.CodeLineNumbers != state.CodeLineNumbers ||
		!reflect.DeepEqual(restored.Toolkit, state.Toolkit) {
		t.Fatalf("restored settings = %#v, want %#v", restored, state)
	}
	if !restored.Keymap.Overrides().Equal(state.Keymap.Overrides()) {
		t.Fatalf("restored keymap = %#v, want %#v", restored.Keymap.Overrides(), state.Keymap.Overrides())
	}
	if !maps.Equal(restored.Policy, state.Policy) {
		t.Fatalf("restored policy values = %#v, want %#v", restored.Policy, state.Policy)
	}
	if restored.Program == nil {
		t.Fatal("restored settings did not compile a program")
	}
}

func TestSettingsDecodeLeavesTheStateOnFailure(t *testing.T) {
	state := DefaultState()
	state.Presentation.Typewriter = true
	before := state
	if err := state.Decode([]byte(`{"version":99}`)); err == nil {
		t.Fatal("future settings version was accepted")
	}
	if state.Presentation != before.Presentation || state.Program != before.Program {
		t.Fatal("a failed decode changed the settings")
	}
	if err := state.Decode([]byte(`{"version":1,"theme":"unknown"}`)); err == nil {
		t.Fatal("unknown theme was accepted")
	}
}

// System is kept as chosen, and shows Starfield while the system is dark,
// Daybreak while it is light.
func TestSystemThemeKeptAndResolved(t *testing.T) {
	state := DefaultState()
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetTheme, Theme: uint8(System)})); err != nil {
		t.Fatal(err)
	}
	data, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := restored.Decode(data); err != nil {
		t.Fatal(err)
	}
	if restored.Appearance.Appearance != System {
		t.Fatalf("restored theme %v, want System", restored.Appearance.Appearance)
	}
	if System.Resolved(true) != Starfield || System.Resolved(false) != Daybreak || Daybreak.Resolved(true) != Daybreak {
		t.Fatal("System resolves to the wrong palette")
	}
}

func TestDecodeNewerVersionReturnsErrNewerVersion(t *testing.T) {
	s := DefaultState()
	err := s.Decode([]byte(`{"version": 999, "theme": "system", "uiFontSize": 13, "proseFontSize": 17, "lineSpacing": 1.6}`))
	if !errors.Is(err, ErrNewerVersion) {
		t.Fatalf("err = %v, want ErrNewerVersion", err)
	}
}

func TestSettingsMigrateV1ToV2(t *testing.T) {
	for _, tc := range []struct {
		legacy string
		want   ThemeChoice
	}{
		{"starfield", Starfield},
		{"daybreak", Daybreak},
		{"system", System},
	} {
		var migrated State
		raw := []byte(`{"version":1,"motion":true,"theme":"` + tc.legacy + `","uiFontSize":18,"proseFontSize":19,"lineSpacing":2,"proseFont":"Georgia"}`)
		if err := migrated.Decode(raw); err != nil {
			t.Fatalf("migrate v1 %q failed: %v", tc.legacy, err)
		}
		if migrated.Appearance.Appearance != tc.want || !migrated.Presentation.Motion || migrated.Appearance.ProseFont != "Georgia" {
			t.Fatalf("migrated %q = %+v", tc.legacy, migrated)
		}
	}

	var strict State
	if err := strict.Decode([]byte(`{"version":2,"appearance":"starfield","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8}`)); !errors.Is(err, ErrInvalidAppearance) {
		t.Fatalf("v2 accepted legacy starfield value: err=%v", err)
	}
}

func TestColorSchemePersistence(t *testing.T) {
	// Custom dark/light theme IDs round-trip cleanly in v2 and never fail decode even if uninstalled.
	state := DefaultState()
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetTheme, Theme: uint8(System)})); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetDarkTheme, ThemeID: "my-custom-dark"})); err != nil {
		t.Fatal(err)
	}
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetLightTheme, ThemeID: "everforest-light"})); err != nil {
		t.Fatal(err)
	}
	data, err := state.Encode()
	if err != nil {
		t.Fatal(err)
	}
	var restored State
	if err := restored.Decode(data); err != nil {
		t.Fatalf("decode failed: %v", err)
	}
	if restored.Appearance.DarkTheme != "my-custom-dark" || restored.Appearance.LightTheme != "everforest-light" {
		t.Fatalf("restored schemes = dark %q light %q", restored.Appearance.DarkTheme, restored.Appearance.LightTheme)
	}
	if restored.Appearance.ResolvedThemeID(true) != "my-custom-dark" || restored.Appearance.ResolvedThemeID(false) != "everforest-light" {
		t.Fatalf("resolved theme ids mismatch")
	}

	// Reject malformed theme ID on Apply.
	if _, err := state.Apply(NewAppearanceChange(AppearanceChange{Kind: SetDarkTheme, ThemeID: "../bad"})); !errors.Is(err, ErrInvalidAppearance) {
		t.Fatalf("expected ErrInvalidAppearance for invalid theme id, got %v", err)
	}
}

func TestToolkitAndCodeLineNumbersBackwardCompatibleDecode(t *testing.T) {
	// Legacy v2 settings without "codeLineNumbers" or "toolkit" MUST decode cleanly
	// with CodeLineNumbers=false and full Toolkit defaults (including default-true bools).
	var legacy State
	raw := []byte(`{"version":2,"appearance":"dark","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8}`)
	if err := legacy.Decode(raw); err != nil {
		t.Fatalf("legacy decode failed: %v", err)
	}
	if legacy.CodeLineNumbers || legacy.Presentation.StripMode {
		t.Fatal("legacy CodeLineNumbers and StripMode should default to false")
	}
	state := DefaultState()
	state.Presentation.StripMode = true
	encoded, err := state.Encode()
	if err != nil {
		t.Fatalf("encode stripMode: %v", err)
	}
	var decoded State
	if err := decoded.Decode(encoded); err != nil {
		t.Fatalf("decode stripMode: %v", err)
	}
	if !decoded.Presentation.StripMode {
		t.Fatal("StripMode did not survive encode/decode round-trip")
	}
	if !reflect.DeepEqual(legacy.Toolkit, DefaultToolkit()) {
		t.Fatalf("legacy Toolkit = %+v, want DefaultToolkit %+v", legacy.Toolkit, DefaultToolkit())
	}

	// Partial toolkit record preserves explicit false/custom values while defaulting omitted fields.
	var partial State
	partialRaw := []byte(`{"version":2,"appearance":"dark","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8,"codeLineNumbers":true,"toolkit":{"terminal":{"fontSize":18,"confirmClose":false},"browser":{"images":"click","enabled":false}}}`)
	if err := partial.Decode(partialRaw); err != nil {
		t.Fatalf("partial decode failed: %v", err)
	}
	if !partial.CodeLineNumbers {
		t.Fatal("partial CodeLineNumbers should be true")
	}
	if !partial.Toolkit.Terminal.Enabled || !partial.Toolkit.Terminal.LoginShell ||
		partial.Toolkit.Terminal.FontSize != 18 || partial.Toolkit.Terminal.ConfirmClose ||
		partial.Toolkit.Terminal.StartDir != DefaultTerminalStartDir ||
		partial.Toolkit.Terminal.Scrollback != DefaultTerminalScrollback {
		t.Fatalf("partial Terminal = %+v", partial.Toolkit.Terminal)
	}
	if partial.Toolkit.Browser.Enabled || partial.Toolkit.Browser.Images != BrowserImagesClick ||
		!partial.Toolkit.Browser.PreferMarkdown || !partial.Toolkit.Browser.SuggestWebForJS ||
		!partial.Toolkit.Browser.RememberLogins || !partial.Toolkit.Browser.ShareCookiesWithLite ||
		!partial.Toolkit.Browser.ShowBookmarksBar ||
		partial.Toolkit.Browser.ClipFolder != DefaultBrowserClipFolder {
		t.Fatalf("partial Browser = %+v", partial.Toolkit.Browser)
	}

	// Explicit false values for remember_logins, share_cookies_with_lite, show_bookmarks_bar and persisted bookmarks decode cleanly.
	var explicit State
	explicitRaw := []byte(`{"version":2,"appearance":"dark","uiFontSize":16,"proseFontSize":17,"lineSpacing":1.8,"toolkit":{"browser":{"remember_logins":false,"share_cookies_with_lite":false,"show_bookmarks_bar":false,"bookmarks":[{"id":"","title":"  Go Docs  ","url":"  HTTPS://Go.Dev/doc  "},{"id":"","title":"Duplicate","url":"https://go.dev/doc"},{"id":"","title":"","url":"http://example.org/"},{"id":"","title":"Evil","url":"javascript:alert(1)"},{"id":"","title":"Local","url":"file:///etc/passwd"}]}}}`)
	if err := explicit.Decode(explicitRaw); err != nil {
		t.Fatalf("explicit decode failed: %v", err)
	}
	if explicit.Toolkit.Browser.RememberLogins || explicit.Toolkit.Browser.ShareCookiesWithLite || explicit.Toolkit.Browser.ShowBookmarksBar {
		t.Fatalf("explicit false browser flags = %+v", explicit.Toolkit.Browser)
	}
	if len(explicit.Toolkit.Browser.Bookmarks) != 2 {
		t.Fatalf("decoded bookmarks = %+v, want 2 normalized entries", explicit.Toolkit.Browser.Bookmarks)
	}
	b0, b1 := explicit.Toolkit.Browser.Bookmarks[0], explicit.Toolkit.Browser.Bookmarks[1]
	if b0.ID == "" || b0.Title != "Go Docs" || b0.URL != "https://go.dev/doc" {
		t.Fatalf("bookmark[0] = %+v", b0)
	}
	if b1.ID == "" || b1.Title != "example.org" || b1.URL != "http://example.org/" {
		t.Fatalf("bookmark[1] = %+v", b1)
	}
}
