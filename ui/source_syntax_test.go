// spec: FEAT-001 / EV-UI-058 / EV-MYGO-264
package ui

import (
	"image/color"
	"math"
	"os"
	"slices"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// An ordinary editor theme still owns the prose canvas. A fence uses the
// same surface as the rendered code, including rows without visible tokens.
func TestSourceFencesUseZedCanvas(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const text = "Before\n\n```go\npackage note\n\n```\n\nAfter\n"
	app, tester, _ := snippetsWorkspace(t, "Code colors.md", text, sourceMode)
	app.preferences.EditorTheme = "nabu-light"
	tester.Frame()
	fence := color.RGBA{R: 0x1c, G: 0x1c, B: 0x1c, A: 0xff}
	prose := color.RGBA{R: 0xfd, G: 0xfb, B: 0xf5, A: 0xff}
	assertRows := func(want []color.RGBA) {
		t.Helper()
		source, ok := tester.Access("Source editor")
		if !ok {
			t.Fatal("source editor not found")
		}
		image := tester.Image()
		for line, expected := range want {
			y := float64(source.Bounds.Y) + (app.code.LineTop(line)+app.code.LineTop(line+1))/2 - app.code.ScrollY()
			x := int(source.Bounds.X + source.Bounds.W - 24)
			if actual := image.RGBAAt(x, int(y)); actual != expected {
				t.Errorf("line %d background = %v, want %v", line+1, actual, expected)
			}
		}
	}
	assertRows([]color.RGBA{prose, prose, fence, fence, fence, fence, prose, prose})
	if err := tester.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("Syntax Highlighting"); err != nil {
		t.Fatal(err)
	}
	assertRows([]color.RGBA{prose, prose, prose, prose, prose, prose, prose, prose})
}

func TestSourceCodeFencesUseUprightFaces(t *testing.T) {
	const note = "*emphasis*\n\n```go\npackage main\nfunc getting() {}\n// comment\n```\n\n~~~markdown\n*emphasis*\n~~~\n"
	app, tester, _ := snippetsWorkspace(t, "Code faces.md", note, sourceMode)
	app.preferences.EditorTheme = "night-owl"
	// The bundled upright and italic faces have different advances, so the
	// caret can distinguish the font actually used by the editor.
	app.preferences.EditorFont = "Noto Sans"
	app.preferences.FontSize = 24
	tester.Frame()
	snapshot := app.draft.Snapshot()
	for _, sample := range []struct {
		line   int
		italic bool
	}{{3, false}, {4, false}, {5, false}, {9, false}, {0, true}} {
		line := snapshot.Line(sample.line)
		app.code.Select(snapshot.LineStart(sample.line), snapshot.LineStart(sample.line))
		tester.Frame()
		beginning, present := tester.TextCaret()
		if !present {
			t.Fatal("the source editor caret is missing")
		}
		for range len(line) {
			tester.Key(0, mygoui.KeyRight)
		}
		end, present := tester.TextCaret()
		font := app.code.Font
		font.Italic = sample.italic
		want := mygoui.ShapeText(line, font, 0).CaretAt(mygoui.TextCaretPosition{Index: len(line)}).X
		if got := end.X - beginning.X; !present || end.Y != beginning.Y || math.Abs(float64(got-want)) > 0.1 {
			t.Errorf("line %d (%q), italic=%t: caret advance %.3f pt, want %.3f pt on the same row", sample.line, line, sample.italic, got, want)
		}
	}
}

func TestSourceSyntaxToolbarAndSharedPreference(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const saved = "# Source syntax\n\n**Strong**, *emphasis*, `inline`, and [link](note.md).\n\n```go\n// A short comment.\nfunc greet() string { return \"hello\" }\n```\n"
	app, tester, filename := snippetsWorkspace(t, "Syntax.md", saved, splitMode)
	app.preferences.ShowFormatToolbar = true
	tester.Frame()
	if app.preferences.DisableSyntaxHighlighting {
		t.Fatal("syntax highlighting should be enabled initially")
	}
	if theme := app.code.Theme; theme.Background != mygoui.Hex("#000000") || theme.TokenColor(editor.TokenHeading) != mygoui.Hex("#ffaaf7") {
		t.Fatal("System did not resolve the Blackout source palette")
	}
	preview, found := tester.Access("Markdown Preview")
	if !found {
		t.Fatal("split preview is missing")
	}
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	selection := app.code.Selection()
	language := app.draft.Language()
	click := func(on *mygoui.Tester, name string) {
		t.Helper()
		if err := on.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	pick := func(on *mygoui.Tester, name string) {
		t.Helper()
		if err := on.ChooseMenuItem(name); err != nil {
			t.Fatal(err)
		}
	}
	click(tester, "Editor Theme")
	choices := tester.Menu()
	if len(choices) != 52 || !slices.Equal(choices[:5], []string{"System", "-", "Dark", "Nabu Dark", "Blackout"}) ||
		!slices.Equal(choices[35:38], []string{"Xcode Dark", "Light", "Nabu Light"}) || choices[len(choices)-1] != "StackOverflow Light" {
		t.Fatalf("unexpected source theme menu: %q", choices)
	}
	pick(tester, "Dracula")
	if app.preferences.EditorTheme != "dracula" || app.code.Theme.Background != mygoui.Hex("#282936") ||
		app.code.Theme.TokenColor(editor.TokenComment) != mygoui.Hex("#626483") {
		t.Fatal("Dracula did not apply its source and comment colors")
	}
	click(tester, "More actions")
	pick(tester, "Syntax Highlighting")
	plain := app.draft.Language()
	if plain.Tokenizer != nil || plain.Highlighter != nil || plain.BlockComment != language.BlockComment ||
		!app.preferences.DisableSyntaxHighlighting || app.sourceHighlightMenuLabel() != "Enable Syntax Highlighting" || app.code.Theme.Background != mygoui.Hex("#282936") {
		t.Fatal("disabling syntax changed the editing language or the selected canvas")
	}
	settings := mygoui.NewTester(app.generalSettings, 800, 600)
	click(settings, "Color Theme")
	pick(settings, "Nabu Light")
	tester.Frame()
	if app.code.Theme.Background != mygoui.Hex("#fdfbf5") || app.code.Theme.TokenColor(editor.TokenHeading) != mygoui.Hex("#9c7b16") ||
		app.draft.Language().Tokenizer != nil {
		t.Fatal("General did not update the same palette while highlighting was disabled")
	}
	preferences, err := loadWorkspacePreferences()
	if err != nil || preferences.EditorTheme != "nabu-light" || !preferences.DisableSyntaxHighlighting {
		t.Fatalf("persisted syntax preferences: %q %v %v", preferences.EditorTheme, preferences.DisableSyntaxHighlighting, err)
	}
	*app.preferences = preferences
	click(tester, "More actions")
	pick(tester, "Syntax Highlighting")
	if app.draft.Language() != language || app.code.Selection() != selection {
		t.Fatal("enabling syntax did not restore the tokenizer or preserve the selection")
	}
	if current, ok := tester.Access("Markdown Preview"); !ok || current.Bounds != preview.Bounds || !tester.HasText("Source syntax") {
		t.Fatal("a source theme changed the Markdown preview")
	}
	if disk, err := os.ReadFile(filename); err != nil || string(disk) != saved || app.draft.String() != saved || app.draft.Modified() {
		t.Fatalf("syntax preference changed the text or save state: %q, %v", disk, err)
	}
}

func TestSourceSyntaxMissingThemeRetainsLastCSS(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, tester, _ := snippetsWorkspace(t, "Syntax.md", "# Source syntax\n", sourceMode)
	app.preferences.ShowFormatToolbar = true
	tester.Frame()
	for _, theme := range []string{"Nord", "Odsibian"} {
		if err := tester.Click("Editor Theme"); err != nil {
			t.Fatal(err)
		}
		if err := tester.ChooseMenuItem(theme); err != nil {
			t.Fatal(err)
		}
	}
	if app.preferences.EditorTheme != "odsibian" || app.code.Theme.Background != mygoui.Hex("#2e3440") {
		t.Fatal("the missing Odsibian CSS discarded the last successfully applied stylesheet")
	}
	reopened, fresh, _ := snippetsWorkspace(t, "Syntax.md", "# Source syntax\n", sourceMode)
	preferences, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	*reopened.preferences = preferences
	reopened.setTabDocument(reopened.workspaceTab, reopened.document)
	fresh.Frame()
	if reopened.code.Theme.Background != mygoui.Hex("#181914") {
		t.Fatal("the missing first stylesheet did not use Highlightr's initial Pojoaque palette")
	}
}
