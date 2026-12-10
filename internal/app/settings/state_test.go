package settings

import (
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"testing"

	"github.com/caelyreth/incipit/internal/app/keymap"
)

func TestCategoryOrderAndMetadata(t *testing.T) {
	t.Parallel()
	if AllCategories != [...]Category{Appearance, Editor, Notebook, Toolkit, Updates, Keymap} {
		t.Fatalf("categories = %v", AllCategories)
	}
	if Toolkit.Key() != "Toolkit" {
		t.Fatalf("Toolkit.Key() = %q, want Toolkit", Toolkit.Key())
	}
	for _, category := range AllCategories {
		if category.Title() == "" || category.Description() == "" {
			t.Fatalf("missing metadata for %d", category)
		}
	}
}

func TestPresentationAndAppearanceChangesAreBounded(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	for _, change := range []Change{
		SetPresentation(PresentationMotion, false),
		SetPresentation(PresentationTypewriter, true),
		NewAppearanceChange(AppearanceChange{Kind: SetTheme, Theme: uint8(Daybreak)}),
		NewAppearanceChange(AppearanceChange{Kind: SetUIFontSize, FontSize: 99}),
		NewAppearanceChange(AppearanceChange{Kind: SetProseFontSize, FontSize: 2}),
	} {
		if _, err := state.Apply(change); err != nil {
			t.Fatalf("change %#v: %v", change, err)
		}
	}
	if state.Presentation.Motion || !state.Presentation.Typewriter || state.Presentation.StripMode {
		t.Fatalf("presentation = %#v", state.Presentation)
	}
	if _, err := state.Apply(SetPresentation(PresentationStrip, true)); err != nil {
		t.Fatalf("SetPresentation(PresentationStrip, true): %v", err)
	}
	if !state.Presentation.StripMode || !state.Presentation.Get(PresentationStrip) {
		t.Fatalf("StripMode did not apply: %#v", state.Presentation)
	}
	foundStrip := false
	for _, toggle := range state.Data().Appearance {
		if toggle.Mode == PresentationStrip && toggle.Value && toggle.Selector == "appearance-strip" {
			foundStrip = true
		}
	}
	if !foundStrip {
		t.Fatalf("Appearance toggles missing enabled PresentationStrip: %#v", state.Data().Appearance)
	}
	if state.Appearance.Appearance != Daybreak ||
		state.Appearance.UIFontSize != MaxUIFontSize ||
		state.Appearance.ProseFontSize != MinProseFontSize {
		t.Fatalf("appearance = %#v", state.Appearance)
	}
	snapshot := state
	for _, change := range []Change{
		NewAppearanceChange(AppearanceChange{Kind: SetTheme, Theme: 255}),
		NewAppearanceChange(AppearanceChange{Kind: 255}),
	} {
		if _, err := state.Apply(change); !errors.Is(err, ErrInvalidAppearance) {
			t.Fatalf("invalid appearance error = %v", err)
		}
		if state.Appearance != snapshot.Appearance || state.Presentation != snapshot.Presentation {
			t.Fatal("invalid appearance changed state")
		}
	}
	if _, err := state.Apply(SetPresentation(99, true)); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("unknown presentation: %v", err)
	}
}

func TestShortcutChangesAreAtomic(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	chord := keymap.NewChord("y", keymap.ModifiersPrimary)
	outcome, err := state.Apply(Remap(keymap.Typewriter, chord))
	if err != nil || !outcome.KeymapChanged {
		t.Fatalf("remap = %#v, %v", outcome, err)
	}
	shortcut, _ := state.Data().Shortcut(keymap.Typewriter)
	if len(shortcut.Bindings) != 1 || shortcut.Bindings[0] != chord || !shortcut.Overridden {
		t.Fatalf("shortcut = %#v", shortcut)
	}

	settings, _ := DefaultState().Keymap.Command(keymap.Settings)
	before := state.Keymap
	if _, err := state.Apply(Remap(keymap.Motion, settings.Default)); err == nil {
		t.Fatal("a taken chord was accepted")
	}
	if state.Keymap != before {
		t.Fatal("a rejected change altered the keymap")
	}
	if _, err := state.Apply(RemapReplacing(keymap.Motion, settings.Default, keymap.Settings)); err != nil {
		t.Fatal(err)
	}
	if owner, _ := state.Data().Owner(settings.Default); owner.Command != keymap.Motion {
		t.Fatalf("%s is held by %s", settings.Default, owner.Command)
	}

	if _, err := state.Apply(Unbind(keymap.Typewriter)); err != nil {
		t.Fatal(err)
	}
	if shortcut, _ := state.Data().Shortcut(keymap.Typewriter); len(shortcut.Bindings) != 0 {
		t.Fatalf("unbound shortcut = %#v", shortcut)
	}
	if _, err := state.Apply(ResetBinding(keymap.Typewriter)); err != nil {
		t.Fatal(err)
	}
	if shortcut, _ := state.Data().Shortcut(keymap.Typewriter); shortcut.Overridden {
		t.Fatalf("reset shortcut = %#v", shortcut)
	}
}

func TestDataListsShortcutsByScope(t *testing.T) {
	t.Parallel()
	data := DefaultState().Data()
	if len(data.Shortcuts) != len(DefaultState().Keymap.Commands()) {
		t.Fatalf("%d shortcuts", len(data.Shortcuts))
	}
	for index := 1; index < len(data.Shortcuts); index++ {
		if data.Shortcuts[index-1].Scope > data.Shortcuts[index].Scope {
			t.Fatalf("%s before %s", data.Shortcuts[index-1].Command, data.Shortcuts[index].Command)
		}
	}
	if len(data.Appearance) != 3 {
		t.Fatalf("appearance toggles = %d", len(data.Appearance))
	}
}

// Line spacing moves in exact steps within its bounds.
func TestLineSpacingStepsWithinBounds(t *testing.T) {
	t.Parallel()
	settings := DefaultAppearance()
	for _, test := range []struct{ request, want float32 }{
		{DefaultLineSpacing + LineSpacingStep, 1.9},
		{1.0, MinLineSpacing},
		{9, MaxLineSpacing},
		{1.749, 1.7},
	} {
		if !settings.Apply(AppearanceChange{Kind: SetLineSpacing, Spacing: test.request}) {
			t.Fatalf("spacing %v rejected", test.request)
		}
		if settings.LineSpacing != test.want {
			t.Fatalf("spacing %v gave %v, want %v", test.request, settings.LineSpacing, test.want)
		}
	}
}

// A policy option is a value of the program: setting it recompiles, and a
// value outside its domain changes nothing.
func TestPolicyOptionsRecompileTheProgram(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	before := state.Program
	outcome, err := state.Apply(SetOption("markdown.enabled", false))
	if err != nil || !outcome.PolicyChanged || state.Program == before {
		t.Fatalf("outcome %+v, %v", outcome, err)
	}
	for _, card := range state.Data().Policies {
		if card.ID == "markdown" && card.Enabled {
			t.Fatal("markdown still enabled")
		}
	}
	if _, err := state.Apply(SetOption("history.typingWindow", 99999)); err == nil {
		t.Fatal("an out-of-range value was taken")
	}
	if _, err := state.Apply(SetOption("markdown.enabled", true)); err != nil || len(state.Policy) != 0 {
		t.Fatalf("a default value is kept as a choice: %v %v", state.Policy, err)
	}
}

func TestCodeLineNumbersAndToolkitSettings(t *testing.T) {
	t.Parallel()
	state := DefaultState()
	if state.CodeLineNumbers || state.Data().CodeLineNumbers {
		t.Fatal("CodeLineNumbers should default to false")
	}
	if _, err := state.Apply(SetCodeLineNumbers(true)); err != nil {
		t.Fatalf("SetCodeLineNumbers(true): %v", err)
	}
	if !state.CodeLineNumbers || !state.Data().CodeLineNumbers {
		t.Fatal("CodeLineNumbers did not apply")
	}

	// Verify Toolkit defaults.
	tk := state.Toolkit
	if !tk.Terminal.Enabled || tk.Terminal.Shell != "" || !tk.Terminal.LoginShell ||
		tk.Terminal.StartDir != TerminalStartDirNote || tk.Terminal.FontSize != 13 ||
		tk.Terminal.Scrollback != 5000 || tk.Terminal.CursorStyle != TerminalCursorBar ||
		tk.Terminal.OptionAsMeta || !tk.Terminal.ConfirmClose {
		t.Fatalf("unexpected Terminal defaults: %+v", tk.Terminal)
	}
	wantEsc := BrowserEscalationSystem
	if runtime.GOOS == "darwin" {
		wantEsc = BrowserEscalationWebKit
	}
	if !tk.Browser.Enabled || tk.Browser.NoteLinkTarget != BrowserLinkTargetLite ||
		tk.Browser.WebEscalation != wantEsc || !tk.Browser.SuggestWebForJS ||
		!tk.Browser.PreferMarkdown || tk.Browser.Images != BrowserImagesAuto ||
		tk.Browser.IdleUnloadMinutes != 5 || tk.Browser.SearchEngine != BrowserSearchDDG ||
		tk.Browser.CustomSearchURL != "" || tk.Browser.ClipFolder != "Clippings" ||
		!tk.Browser.RememberLogins || !tk.Browser.ShareCookiesWithLite ||
		!tk.Browser.ShowBookmarksBar || len(tk.Browser.Bookmarks) != 0 {
		t.Fatalf("unexpected Browser defaults: %+v", tk.Browser)
	}

	// Apply valid Toolkit changes.
	validChanges := []ToolkitChange{
		{Kind: SetTerminalEnabled, Bool: false},
		{Kind: SetTerminalShell, String: "  /bin/zsh  "},
		{Kind: SetTerminalLoginShell, Bool: false},
		{Kind: SetTerminalStartDir, String: "vault"},
		{Kind: SetTerminalFontSize, Int: 16},
		{Kind: SetTerminalScrollback, Int: 10000},
		{Kind: SetTerminalCursorStyle, String: "underline"},
		{Kind: SetTerminalOptionAsMeta, Bool: true},
		{Kind: SetTerminalConfirmClose, Bool: false},
		{Kind: SetBrowserEnabled, Bool: false},
		{Kind: SetBrowserNoteLinkTarget, String: "system"},
		{Kind: SetBrowserWebEscalation, String: "ask"},
		{Kind: SetBrowserSuggestWebForJS, Bool: false},
		{Kind: SetBrowserPreferMarkdown, Bool: false},
		{Kind: SetBrowserImages, String: "click"},
		{Kind: SetBrowserIdleUnloadMinutes, Int: 15},
		{Kind: SetBrowserSearchEngine, String: "kagi"},
		{Kind: SetBrowserCustomSearchURL, String: "https://search.example.com/?q=%s"},
		{Kind: SetBrowserClipFolder, String: "WebClips"},
		{Kind: SetBrowserRememberLogins, Bool: false},
		{Kind: SetBrowserShareCookiesWithLite, Bool: false},
		{Kind: SetBrowserShowBookmarksBar, Bool: false},
		{Kind: SetBrowserBookmarks, Bookmarks: []BrowserBookmark{
			{Title: "  Go  ", URL: "https://go.dev/"},
			{Title: "", URL: "https://pkg.go.dev/net/http"},
		}},
	}
	for _, ch := range validChanges {
		if _, err := state.Apply(NewToolkitChange(ch)); err != nil {
			t.Fatalf("ToolkitChange %+v failed: %v", ch, err)
		}
	}
	got := state.Data().Toolkit
	if got.Terminal.Enabled || got.Terminal.Shell != "/bin/zsh" || got.Terminal.LoginShell ||
		got.Terminal.StartDir != "vault" || got.Terminal.FontSize != 16 ||
		got.Terminal.Scrollback != 10000 || got.Terminal.CursorStyle != "underline" ||
		!got.Terminal.OptionAsMeta || got.Terminal.ConfirmClose {
		t.Fatalf("updated Terminal = %+v", got.Terminal)
	}
	if got.Browser.Enabled || got.Browser.NoteLinkTarget != "system" ||
		got.Browser.WebEscalation != "ask" || got.Browser.SuggestWebForJS ||
		got.Browser.PreferMarkdown || got.Browser.Images != "click" ||
		got.Browser.IdleUnloadMinutes != 15 || got.Browser.SearchEngine != "kagi" ||
		got.Browser.CustomSearchURL != "https://search.example.com/?q=%s" ||
		got.Browser.ClipFolder != "WebClips" ||
		got.Browser.RememberLogins || got.Browser.ShareCookiesWithLite ||
		got.Browser.ShowBookmarksBar || len(got.Browser.Bookmarks) != 2 ||
		got.Browser.Bookmarks[0].Title != "Go" || got.Browser.Bookmarks[1].Title != "pkg.go.dev" {
		t.Fatalf("updated Browser = %+v", got.Browser)
	}

	// Reject invalid Toolkit changes without mutating state.
	before := state.Toolkit
	invalidChanges := []ToolkitChange{
		{Kind: SetTerminalShell, String: "/bin/zsh\n--bad"},
		{Kind: SetTerminalStartDir, String: "invalid"},
		{Kind: SetTerminalFontSize, Int: 9},
		{Kind: SetTerminalFontSize, Int: 25},
		{Kind: SetTerminalScrollback, Int: 2000},
		{Kind: SetTerminalCursorStyle, String: "beam"},
		{Kind: SetBrowserNoteLinkTarget, String: "other"},
		{Kind: SetBrowserWebEscalation, String: "chrome"},
		{Kind: SetBrowserImages, String: "always"},
		{Kind: SetBrowserIdleUnloadMinutes, Int: 10},
		{Kind: SetBrowserSearchEngine, String: "google"},
		{Kind: SetBrowserCustomSearchURL, String: "https://a.com\r\nb"},
		{Kind: SetBrowserClipFolder, String: "bad\nfolder"},
		{Kind: SetBrowserClipFolder, String: "/etc/passwd"},
		{Kind: SetBrowserClipFolder, String: "/"},
		{Kind: SetBrowserClipFolder, String: ".."},
		{Kind: SetBrowserClipFolder, String: "."},
		{Kind: SetBrowserClipFolder, String: "../escape"},
		{Kind: SetBrowserClipFolder, String: "a/../b"},
		{Kind: SetBrowserClipFolder, String: "a/./b"},
		{Kind: SetBrowserClipFolder, String: "a//b"},
		{Kind: SetBrowserClipFolder, String: `foo\bar`},
		{Kind: SetBrowserClipFolder, String: `..\escape`},
		{Kind: SetBrowserClipFolder, String: `C:\Windows`},
		{Kind: SetBrowserClipFolder, String: "C:/Windows"},
		{Kind: SetBrowserClipFolder, String: "C:Windows"},
		{Kind: SetBrowserClipFolder, String: "c:"},
		{Kind: SetBrowserClipFolder, String: "clips\x00evil"},
		{Kind: SetBrowserClipFolder, String: "bad\rfolder"},
		{Kind: ToolkitKind(255)},
	}
	for _, ch := range invalidChanges {
		if _, err := state.Apply(NewToolkitChange(ch)); !errors.Is(err, ErrInvalidToolkit) {
			t.Fatalf("invalid ToolkitChange %+v err = %v, want ErrInvalidToolkit", ch, err)
		}
		if !reflect.DeepEqual(state.Toolkit, before) {
			t.Fatalf("invalid ToolkitChange %+v mutated state", ch)
		}
	}
}

func TestBrowserClipFolderValidationAndNormalization(t *testing.T) {
	validCases := []struct {
		in   string
		want string
	}{
		{"", DefaultBrowserClipFolder},
		{"   ", DefaultBrowserClipFolder},
		{"Clippings", "Clippings"},
		{"WebClips", "WebClips"},
		{"Research/Clippings", "Research/Clippings"},
		{"Research/Clippings/", "Research/Clippings"},
		{"My Notes/Web Clips", "My Notes/Web Clips"},
	}
	for _, tc := range validCases {
		got, ok := NormalizeBrowserClipFolder(tc.in)
		if !ok || got != tc.want {
			t.Fatalf("NormalizeBrowserClipFolder(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
		b := BrowserSettings{ClipFolder: tc.in}.Normalized()
		if b.ClipFolder != tc.want {
			t.Fatalf("BrowserSettings{ClipFolder:%q}.Normalized().ClipFolder = %q, want %q", tc.in, b.ClipFolder, tc.want)
		}
	}

	invalidCases := []string{
		"/",
		"/abs/path",
		"..",
		".",
		"../outside",
		"a/../b",
		"a/../../outside",
		"a/./b",
		"a//b",
		" .. /escape",
		`a\b`,
		`..\outside`,
		`C:\Windows`,
		"C:/Windows",
		"C:relative",
		"d:",
		"sub/C:drive",
		"clips\x00null",
		"clips\nline",
		"clips\rline",
	}
	for _, bad := range invalidCases {
		if got, ok := NormalizeBrowserClipFolder(bad); ok {
			t.Fatalf("NormalizeBrowserClipFolder(%q) unexpectedly succeeded with %q", bad, got)
		}
		if ValidBrowserClipFolder(bad) {
			t.Fatalf("ValidBrowserClipFolder(%q) = true, want false", bad)
		}
		b := BrowserSettings{ClipFolder: bad}.Normalized()
		if b.ClipFolder != DefaultBrowserClipFolder {
			t.Fatalf("BrowserSettings{ClipFolder:%q}.Normalized().ClipFolder = %q, want default %q", bad, b.ClipFolder, DefaultBrowserClipFolder)
		}
	}
}

func TestBrowserBookmarksNormalizationAndCap(t *testing.T) {
	t.Parallel()
	in := []BrowserBookmark{
		{ID: "", Title: "  Docs\nLine  ", URL: "  HTTPS://Docs.Example.COM/ "},
		{ID: "", Title: "Dup Without Slash", URL: "https://docs.example.com"},
		{ID: "", Title: "Dup With Port", URL: "https://docs.example.com:443/"},
		{ID: "", Title: "   ", URL: "http://localhost:8080/api"},
		{ID: "", Title: "Bad Scheme", URL: "ftp://files.example.com/a"},
		{ID: "", Title: "No Host", URL: "https:///only-path"},
		{ID: "", Title: "Control", URL: "https://evil.example/\r\nfoo"},
	}
	got1 := BrowserSettings{Bookmarks: in}.Normalized().Bookmarks
	got2 := BrowserSettings{Bookmarks: in}.Normalized().Bookmarks
	if len(got1) != 2 {
		t.Fatalf("normalized len = %d, want 2: %+v", len(got1), got1)
	}
	if got1[0].Title != "Docs Line" || got1[0].URL != "https://docs.example.com/" || got1[0].ID == "" {
		t.Fatalf("got1[0] = %+v", got1[0])
	}
	if got1[1].Title != "localhost" || got1[1].URL != "http://localhost:8080/api" || got1[1].ID == "" {
		t.Fatalf("got1[1] = %+v", got1[1])
	}
	if !reflect.DeepEqual(got1, got2) {
		t.Fatalf("IDs are not deterministic: %+v vs %+v", got1, got2)
	}

	// Verify MaxBrowserBookmarks cap.
	many := make([]BrowserBookmark, MaxBrowserBookmarks+25)
	for i := range many {
		many[i] = BrowserBookmark{
			Title: fmt.Sprintf("Site %d", i),
			URL:   fmt.Sprintf("https://site-%d.example.com", i),
		}
	}
	capped := NormalizeBrowserBookmarks(many)
	if len(capped) != MaxBrowserBookmarks {
		t.Fatalf("capped len = %d, want %d", len(capped), MaxBrowserBookmarks)
	}
}
