// spec: FEAT-001 / EV-MYGO-133 and the batch Snippets editor request
package ui

import (
	"slices"
	"testing"

	"cyberwriter/internal/core/mdshortcuts"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMarkdownShortcutsSettingsEditsAndSavesSnippets(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	legacy := mdshortcuts.Rule{
		Trigger: ";legacy", Replacement: "Legacy ${0:entry}", Scope: mdshortcuts.Text,
		Automatic: false, Enabled: true,
	}
	prefs := workspacePreferences{MarkdownShortcuts: mdshortcuts.Config{Rules: []mdshortcuts.Rule{legacy}}}
	app := &workspaceWindow{preferences: &prefs, settingsTab: "Shortcuts"}
	settings := mygoui.NewTester(app.appearanceSettings, 880, 892)
	legacyRules, err := mdshortcuts.ParseSnippets(snippetsSettingsField(t, settings).Value)
	if err != nil || !slices.Equal(legacyRules, []mdshortcuts.Rule{legacy}) {
		t.Fatalf("legacy snippets = %+v, error %v", legacyRules, err)
	}

	clickSnippetsSetting(t, settings, "Enable Markdown Shortcuts")
	const source = "[\n  // Keep this group with the user's notes.\n" +
		"  {\"trigger\":\";sig\",\"replacement\":\"**Signed** $0\",\"enabled\":true},\n" +
		"  {\"trigger\":\";later\",\"replacement\":\"Later\",\"enabled\":false}\n]\n"
	fillSnippetsSettings(t, settings, source)
	clickSnippetsSetting(t, settings, "General")
	clickSnippetsSetting(t, settings, "Shortcuts")
	if got := snippetsSettingsField(t, settings).Value; got != source {
		t.Fatalf("draft after changing Settings pages = %q", got)
	}
	clickSnippetsSetting(t, settings, "Save Snippets")
	loaded, err := loadWorkspacePreferences()
	if err != nil || !loaded.MarkdownShortcuts.Enabled || loaded.MarkdownShortcuts.SnippetSource != source ||
		len(loaded.MarkdownShortcuts.Rules) != 2 || loaded.MarkdownShortcuts.Rules[1].Enabled {
		t.Fatalf("saved preferences = %+v, %v", loaded.MarkdownShortcuts, err)
	}
	const invalid = "[\n  {\"trigger\": \";broken\", \"replacement\": }\n]\n"
	fillSnippetsSettings(t, settings, invalid)
	clickSnippetsSetting(t, settings, "Save Snippets")
	broken := snippetsSettingsField(t, settings)
	if broken.Value != invalid || !broken.Focused || !settings.HasText("line 2, column") {
		t.Fatalf("invalid snippet draft = %q, focused = %t, labels = %v", broken.Value, broken.Focused, settings.Texts())
	}
	unchanged, err := loadWorkspacePreferences()
	if err != nil || unchanged.MarkdownShortcuts.SnippetSource != source ||
		!slices.Equal(unchanged.MarkdownShortcuts.Rules, loaded.MarkdownShortcuts.Rules) {
		t.Fatalf("invalid input reached the active settings: %+v, %v", unchanged.MarkdownShortcuts, err)
	}
	note, editor, _ := snippetsWorkspace(t, "Saved snippets.md", "", sourceMode)
	note.preferences.MarkdownShortcuts = app.preferences.MarkdownShortcuts
	editor.Type(";sig")
	editor.Key(0, mygoui.KeyTab)
	if got := note.draft.String(); got != "**Signed** " {
		t.Fatalf("compiled rules after invalid Settings edit expanded to %q", got)
	}
}

func TestMarkdownShortcutsSettingsRejectsStaleDraft(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	prefs := &workspacePreferences{}
	first := mygoui.NewTester((&workspaceWindow{preferences: prefs}).drawMarkdownShortcutsSettings, 660, 620)
	second := mygoui.NewTester((&workspaceWindow{preferences: prefs}).drawMarkdownShortcutsSettings, 660, 620)
	const saved = "[{\"trigger\":\";first\",\"replacement\":\"Winning edit\"}]\n"
	const draft = "[{\"trigger\":\";second\",\"replacement\":\"Other edit\"}]\n"
	fillSnippetsSettings(t, second, draft)
	fillSnippetsSettings(t, first, saved)
	clickSnippetsSetting(t, first, "Save Snippets")
	second.Frame()
	clickSnippetsSetting(t, second, "Save Snippets")
	if prefs.MarkdownShortcuts.SnippetSource != saved || snippetsSettingsField(t, second).Value != draft ||
		!second.HasText("another Settings window") {
		t.Fatal("stale save overwrote the shared snippets or the local draft")
	}
	clickSnippetsSetting(t, second, "Load Saved Snippets")
	if got := snippetsSettingsField(t, second).Value; got != saved {
		t.Fatalf("reloaded snippets = %q", got)
	}
}

func snippetsSettingsField(t *testing.T, test *mygoui.Tester) mygoui.AccessInfo {
	t.Helper()
	field, ok := test.AccessByRole(mygoui.RoleTextField, "Snippets")
	if !ok {
		t.Fatal("the Snippets editor is missing")
	}
	return field
}

func fillSnippetsSettings(t *testing.T, test *mygoui.Tester, value string) {
	t.Helper()
	field := snippetsSettingsField(t, test)
	test.ClickAt(field.Bounds.X+10, field.Bounds.Y+field.Bounds.H/2)
	test.Key(mygoui.Cmd, mygoui.KeyA)
	test.Type(value)
}

func clickSnippetsSetting(t *testing.T, test *mygoui.Tester, name string) {
	t.Helper()
	if err := test.Click(name); err != nil {
		t.Fatal(err)
	}
}

func TestMarkdownShortcutsThroughSourceInput(t *testing.T) {
	app, tester, _ := snippetsWorkspace(t, "Shortcuts.md", "", sourceMode)
	app.preferences.MarkdownShortcuts = mdshortcuts.Config{Enabled: true, Rules: []mdshortcuts.Rule{
		{Trigger: ";item", Replacement: `# ${0:Title} / ${1:Description}`, Enabled: true},
		{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
	}}
	tester.Frame()
	tester.Type(";item")
	if got := app.draft.String(); got != ";item" {
		t.Fatalf("a manual shortcut expanded during typing: %q", got)
	}
	tester.Key(0, mygoui.KeyTab)
	selection := app.code.Selection()
	if got := app.draft.Slice(selection.Start(), selection.End()); got != "Title" {
		t.Fatalf("first tab stop = %q from %q", got, app.draft.String())
	}
	tester.Type("Example")
	tester.Key(0, mygoui.KeyTab)
	selection = app.code.Selection()
	if got := app.draft.Slice(selection.Start(), selection.End()); got != "Description" {
		t.Fatalf("second tab stop = %q, draft %q", got, app.draft.String())
	}
	tester.Type("Detail")
	tester.Key(0, mygoui.KeyTab)
	tester.Key(0, mygoui.KeyEnter)
	tester.Type("$$")
	tester.Key(0, mygoui.KeyLeft)
	tester.Type("f")
	tester.Type("f")
	if got := app.draft.String(); got != "# Example / Detail\n$\\frac{}{}$" {
		t.Fatalf("auto math and text shortcut produced %q", got)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != "# Example / Detail\n$f$" {
		t.Fatalf("Undo did not remove just the math expansion: %q", got)
	}
	tester.Type("f")
	if got := app.draft.String(); got != "# Example / Detail\n$\\frac{}{}$" {
		t.Fatalf("math shortcut did not expand after undo: %q", got)
	}
}

func TestLatexSuiteMathAssistsThroughSourceInput(t *testing.T) {
	app, tester, _ := snippetsWorkspace(t, "Math.md", "$(x)$", sourceMode)
	app.preferences.MarkdownShortcuts = mdshortcuts.Config{
		Enabled:             true,
		Autofraction:        true,
		MatrixShortcuts:     true,
		AutoEnlargeBrackets: true,
	}
	app.code.Select(3, 3) // inside $(x|)$
	tester.Frame()
	tester.Type("/")
	if got := app.draft.String(); got != `$\left(\frac{x}{}\right)$` {
		t.Fatalf("autofraction + auto-enlarge brackets = %q, want %q", got, `$\left(\frac{x}{}\right)$`)
	}
	tester.Type("2")
	if got := app.draft.String(); got != `$\left(\frac{x}{2}\right)$` {
		t.Fatalf("typing denominator = %q", got)
	}

	// Matrix shortcuts inside bmatrix
	const mat = "$$\n\\begin{bmatrix}\na\n\\end{bmatrix}\n$$"
	app.draft.Edit(editor.Edit{Start: 0, End: app.draft.Len(), Text: mat})
	atA := len("$$\n\\begin{bmatrix}\na")
	app.code.Select(atA, atA)
	tester.Key(0, mygoui.KeyTab)
	tester.Type("b")
	tester.Key(0, mygoui.KeyEnter)
	tester.Type("c")
	wantMat := "$$\n\\begin{bmatrix}\na & b \\\\\nc\n\\end{bmatrix}\n$$"
	if got := app.draft.String(); got != wantMat {
		t.Fatalf("matrix shortcuts produced %q, want %q", got, wantMat)
	}
	tester.Key(mygoui.Shift, mygoui.KeyEnter)
	wantCursor := len("$$\n\\begin{bmatrix}\na & b \\\\\nc\n\\end{bmatrix}")
	if got := app.code.Cursor(); got != wantCursor {
		t.Fatalf("Shift+Enter matrix exit cursor = %d, want %d", got, wantCursor)
	}
}

func TestMarkdownShortcutsInsideFencedLatexCodeBlock(t *testing.T) {
	const initial = "```latex\n\n```"
	app, tester, _ := snippetsWorkspace(t, "LatexFence.md", initial, sourceMode)
	app.preferences.MarkdownShortcuts = mdshortcuts.Config{
		Enabled:             true,
		Autofraction:        true,
		MatrixShortcuts:     true,
		AutoEnlargeBrackets: true,
		Rules: []mdshortcuts.Rule{
			{Trigger: "@a", Replacement: `\alpha`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
			{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
		},
	}
	pos := len("```latex\n")
	app.code.Select(pos, pos)
	tester.Frame()
	for _, ch := range "@a + ff1" {
		tester.Type(string(ch))
	}
	tester.Key(0, mygoui.KeyTab)
	tester.Type("2")
	tester.Key(0, mygoui.KeyTab)
	for _, ch := range " + (x" {
		tester.Type(string(ch))
	}
	tester.Type("/")
	tester.Type("3")
	want := "```latex\n\\alpha + \\frac{1}{2} + \\left(\\frac{x}{3}\\right)\n```"
	if got := app.draft.String(); got != want {
		t.Fatalf("fenced latex shortcuts produced %q, want %q", got, want)
	}
}

func TestMarkdownShortcutsInsideWYSIWYGLatexBlock(t *testing.T) {
	const initial = "$$\n\n$$\n"
	app, tester, _ := snippetsWorkspace(t, "VisualLatex.md", initial, wysiwygMode)
	app.preferences.MarkdownShortcuts = mdshortcuts.Config{
		Enabled:             true,
		Autofraction:        true,
		MatrixShortcuts:     true,
		AutoEnlargeBrackets: true,
		Rules: []mdshortcuts.Rule{
			{Trigger: "@a", Replacement: `\alpha`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
			{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
		},
	}
	tester.Frame()
	clickMathControl(t, tester, mygoui.RoleTextField, "LaTeX source")
	for _, ch := range "@a + ff1" {
		tester.Type(string(ch))
	}
	tester.Key(0, mygoui.KeyTab)
	tester.Type("2")
	tester.Key(0, mygoui.KeyTab)
	for _, ch := range " + x/" {
		tester.Type(string(ch))
	}
	tester.Type("y")
	tester.Frame()
	field, ok := tester.AccessByRole(mygoui.RoleTextField, "LaTeX source")
	if !ok {
		t.Fatal("LaTeX source field missing")
	}
	wantLatex := `\alpha + \frac{1}{2} + \frac{x}{y}`
	if field.Value != wantLatex {
		t.Fatalf("WYSIWYG LaTeX block source = %q, want %q", field.Value, wantLatex)
	}
	if got := app.draft.String(); got != "$$\n"+wantLatex+"\n$$\n" {
		t.Fatalf("synced markdown draft = %q, want %q", got, "$$\n"+wantLatex+"\n$$\n")
	}
}

func TestNestedLatexShortcutsInsideDmMkFfAndPmat(t *testing.T) {
	app, tester, _ := snippetsWorkspace(t, "NestedLatex.md", "", sourceMode)
	app.preferences.MarkdownShortcuts = mdshortcuts.Config{
		Enabled:             true,
		Autofraction:        true,
		MatrixShortcuts:     true,
		AutoEnlargeBrackets: true,
		Rules: []mdshortcuts.Rule{
			{Trigger: "dm", Replacement: "$$\n$0\n$$", Scope: mdshortcuts.Text, Enabled: true, Automatic: true, WholeWord: true},
			{Trigger: "mk", Replacement: "$$0$", Scope: mdshortcuts.Text, Enabled: true, Automatic: true},
			{Trigger: "sr", Replacement: `^{2}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
			{Trigger: "cb", Replacement: `^{3}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
			{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
			{Trigger: "pmat", Replacement: "\\begin{pmatrix}\n$0\n\\end{pmatrix}", Scope: mdshortcuts.Math, Enabled: true, Automatic: true},
		},
	}
	tester.Frame()

	// 1. dm -> immediately type xsr -> Tab exits block.
	for _, ch := range "dmxsr" {
		tester.Type(string(ch))
	}
	if got := app.draft.String(); got != "$$\nx^{2}\n$$" {
		t.Fatalf("dm + xsr = %q, want %q", got, "$$\nx^{2}\n$$")
	}
	tester.Key(0, mygoui.KeyTab)
	tester.Type(" ok")
	if got := app.draft.String(); got != "$$\nx^{2}\n$$ ok" {
		t.Fatalf("Tab after nested sr inside dm = %q", got)
	}

	// 2. mk -> immediately type xsr -> Tab exits inline math.
	app.draft.Edit(editor.Edit{Start: 0, End: app.draft.Len(), Text: ""})
	app.code.Select(0, 0)
	for _, ch := range "mkxsr" {
		tester.Type(string(ch))
	}
	if got := app.draft.String(); got != "$x^{2}$" {
		t.Fatalf("mk + xsr = %q, want %q", got, "$x^{2}$")
	}
	tester.Key(0, mygoui.KeyTab)
	tester.Type("!")
	if got := app.draft.String(); got != "$x^{2}$!" {
		t.Fatalf("Tab after nested sr inside mk = %q", got)
	}

	// 3. ff -> type xsr inside numerator -> Tab to denominator -> type ycb -> Tab exits.
	app.draft.Edit(editor.Edit{Start: 0, End: app.draft.Len(), Text: "$$\n\n$$"})
	app.code.Select(3, 3)
	for _, ch := range "ffxsr" {
		tester.Type(string(ch))
	}
	tester.Key(0, mygoui.KeyTab)
	for _, ch := range "ycb" {
		tester.Type(string(ch))
	}
	tester.Key(0, mygoui.KeyTab)
	tester.Type("+1")
	wantFrac := "$$\n\\frac{x^{2}}{y^{3}}+1\n$$"
	if got := app.draft.String(); got != wantFrac {
		t.Fatalf("nested sr/cb inside ff = %q, want %q", got, wantFrac)
	}

	// 4. dm -> pmat -> a -> Tab (&) -> b -> Enter (\\) -> c.
	app.draft.Edit(editor.Edit{Start: 0, End: app.draft.Len(), Text: ""})
	app.code.Select(0, 0)
	for _, ch := range "dmpma" {
		tester.Type(string(ch))
	}
	tester.Type("t")
	tester.Type("a")
	tester.Key(0, mygoui.KeyTab)
	tester.Type("b")
	tester.Key(0, mygoui.KeyEnter)
	tester.Type("c")
	wantMat := "$$\n\\begin{pmatrix}\na & b \\\\\nc\n\\end{pmatrix}\n$$"
	if got := app.draft.String(); got != wantMat {
		t.Fatalf("dm + pmat + matrix Tab/Enter = %q, want %q", got, wantMat)
	}
}
