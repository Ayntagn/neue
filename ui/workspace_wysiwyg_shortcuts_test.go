package ui

import (
	"math"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/mdshortcuts"
	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func wysiwygShortcutTester(t *testing.T, content string) (*workspaceWindow, *mygoui.Tester) {
	t.Helper()
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	prefs, err := loadWorkspacePreferences()
	if err != nil {
		t.Fatal(err)
	}
	rules, err := mdshortcuts.ParseSnippets(mdshortcuts.DefaultLatexSuitePreset())
	if err != nil {
		t.Fatal(err)
	}
	prefs.MarkdownShortcuts = mdshortcuts.Config{
		Enabled:             true,
		Rules:               rules,
		Autofraction:        true,
		MatrixShortcuts:     true,
		AutoEnlargeBrackets: true,
	}
	tab := &workspaceTab{mode: wysiwygMode}
	app := &workspaceWindow{
		workspaceTab: tab,
		tabs:         []*workspaceTab{tab},
		previewZoom:  100,
		preferences:  &prefs,
	}
	app.draft = editor.NewBuffer(content)
	app.document = workspace.Document{Path: "Note.md", Text: content}
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		app.wys.sync(app)
		app.wys.draw(c, app)
	}, 1200, 780)
	return app, tester
}

func typeRunes(tester *mygoui.Tester, s string) {
	for _, r := range s {
		tester.Type(string(r))
	}
}

func TestWYSIWYGCaretContinuitySourceOffsetBridge(t *testing.T) {
	const src = "---\ntitle: Caret Bridge\n---\n\n# Heading One\n\nSecond **bold** paragraph with [link](https://example.com) end.\n"
	app, tester := wysiwygShortcutTester(t, src)
	tester.Frame()

	// Move caret from Source offset inside bold word -> WYSIWYG -> back to Source.
	targetIdx := strings.Index(src, "bold") + len("bo")
	app.wys.focusSourceOffset(app, targetIdx)
	if !app.wys.focus {
		t.Fatal("focusSourceOffset did not request WYSIWYG editor focus")
	}
	tester.Frame()

	a, z := app.wys.session.Document.Selection()
	if a != z {
		t.Fatalf("expected collapsed selection, got %d:%d", a, z)
	}
	text := app.wys.session.Document.Text()
	before := text.Slice(0, z).String()
	if !strings.HasSuffix(before, "Second bo") {
		t.Fatalf("visual caret landed after %q, want suffix %q", before, "Second bo")
	}

	gotSource, ok := app.wys.sourceOffsetForCaret(app.draft)
	if !ok {
		t.Fatal("sourceOffsetForCaret returned false")
	}
	if gotSource != targetIdx {
		t.Fatalf("sourceOffsetForCaret = %d (%q), want %d (%q)",
			gotSource, src[:gotSource], targetIdx, src[:targetIdx])
	}

	// Caret inside frontmatter clamps to the start of the visual body.
	app.wys.focusSourceOffset(app, 4)
	if a, z := app.wys.session.Document.Selection(); a != 0 || z != 0 {
		t.Fatalf("frontmatter offset mapped to visual %d:%d, want 0:0", a, z)
	}
	bodyStart, ok := app.wys.sourceOffsetForCaret(app.draft)
	if !ok || !strings.HasPrefix(src[bodyStart:], "# Heading One") {
		t.Fatalf("visual 0 mapped to source offset %d (%q), want start of heading", bodyStart, src[bodyStart:])
	}
}

func TestWYSIWYGProseAndInlineMathShortcuts(t *testing.T) {
	t.Run("mk opens inline math popup and supports sr and ff", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "Solve ")
		tester.Frame()
		doc := app.wys.session.Document
		end := doc.Text().Len()
		doc.SetSelection(end, end)
		tester.Frame()

		typeRunes(tester, "mk")
		tester.Frame()

		if _, ok := tester.AccessByRole(mygoui.RoleGroup, "Edit inline formula"); !ok {
			t.Fatalf("typing mk in WYSIWYG prose did not open inline formula popup; draft=%q", app.draft.String())
		}
		if _, ok := tester.AccessByRole(mygoui.RoleTextField, "Inline formula source"); !ok {
			t.Fatal("inline formula source editor not found")
		}

		typeRunes(tester, "xsr+ff")
		typeRunes(tester, "1")
		tester.Key(0, mygoui.KeyTab)
		typeRunes(tester, "2")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		got := app.draft.String()
		if !strings.Contains(got, `$x^{2}+\frac{1}{2}$`) {
			t.Fatalf("inline math mdshortcuts result = %q, want to contain $x^{2}+\\frac{1}{2}$", got)
		}
	})

	t.Run("dm inserts display math block in prose", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "Formula: ")
		tester.Frame()
		doc := app.wys.session.Document
		end := doc.Text().Len()
		doc.SetSelection(end, end)
		tester.Frame()

		typeRunes(tester, "dm")
		tester.Frame()

		got := app.draft.String()
		if !strings.Contains(got, "$$") {
			t.Fatalf("typing dm in WYSIWYG prose did not insert display math block: draft=%q", got)
		}
	})
}

func TestWYSIWYGLiveTypingTriggers(t *testing.T) {
	t.Run("divider on --- Enter", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "---")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		if !app.wys.session.IsDivider(app.wys.session.Document.Text(), 0) {
			t.Fatalf("expected Divider attachment at 0, text=%q draft=%q",
				app.wys.session.Document.Text().String(), app.draft.String())
		}
		if !strings.Contains(app.draft.String(), "---") {
			t.Fatalf("divider draft = %q, want ---", app.draft.String())
		}
	})

	t.Run("highlight on ==hi==", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "==hi==")
		tester.Frame()

		got := app.draft.String()
		if got != "==hi==" {
			t.Fatalf("highlight trigger draft = %q, want %q", got, "==hi==")
		}
	})

	t.Run("wikilink popup on [[ and live [[link]] conversion", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		app.entries = []workspace.Entry{
			{Name: "Notes", Path: "Notes", IsDir: true, Children: []workspace.Entry{
				{Name: "Alpha.md", Path: "Notes/Alpha.md"},
				{Name: "Beta.md", Path: "Notes/Beta.md"},
			}},
		}
		tester.Frame()

		typeRunes(tester, "[[Alp")
		tester.Frame()
		if _, ok := tester.AccessByRole(mygoui.RoleListBox, "Link to note"); !ok {
			t.Fatal("expected wikilink autocomplete popup after typing [[Alp")
		}
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()
		if got := app.draft.String(); got != "[[Notes/Alpha]]" {
			t.Fatalf("accepted wikilink suggestion = %q, want %q", got, "[[Notes/Alpha]]")
		}

		// Also verify manual closing ]] turns typed wikilink into a live link.
		typeRunes(tester, " and [[Manual]]")
		tester.Frame()
		if got := app.draft.String(); got != "[[Notes/Alpha]] and [[Manual]]" {
			t.Fatalf("manual wikilink draft = %q", got)
		}
		text := app.wys.session.Document.Text()
		foundLink := false
		for _, run := range text.Runs(0, text.Len()) {
			if run.Text == "Manual" && run.Attributes.Link != "" {
				foundLink = true
			}
		}
		if !foundLink {
			t.Fatalf("typed [[Manual]] did not convert to a live visual wikilink: plain=%q", text.PlainText())
		}
	})

	t.Run("callout on > [!tip] Enter", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "> [!tip]")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		if wysiwyg.CalloutParagraphID(app.wys.session.Document.Text(), 0) == "" {
			t.Fatalf("expected live callout block after > [!tip] + Enter; draft=%q", app.draft.String())
		}
		if !strings.Contains(app.draft.String(), "> [!tip]") {
			t.Fatalf("callout draft = %q, want > [!tip]", app.draft.String())
		}
	})

	t.Run("callout on > [!tip]Result $x$ Enter preserves inline formula", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "> [!tip]Result $x$")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		text := app.wys.session.Document.Text()
		if wysiwyg.CalloutParagraphID(text, 0) == "" {
			t.Fatalf("expected live callout block after > [!tip]Result $x$ + Enter; draft=%q", app.draft.String())
		}
		foundFormula := false
		_, titleEnd := text.ParagraphRange(0)
		for offset := 0; offset < titleEnd; offset++ {
			if f, ok := wysiwyg.FormulaAt(text, offset); ok && !f.Block && f.Source == "x" {
				foundFormula = true
				break
			}
		}
		if !foundFormula {
			t.Fatalf("inline formula attachment $x$ lost from callout title; draft=%q", app.draft.String())
		}
		got := app.draft.String()
		if strings.ContainsRune(got, '\ufffc') {
			t.Fatalf("object replacement rune leaked into draft: %q", got)
		}
		if !strings.Contains(got, "> [!tip] Result $x$") {
			t.Fatalf("callout draft = %q, want to contain %q", got, "> [!tip] Result $x$")
		}
	})

	t.Run("latex fence upgrades to display math", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "```latex")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		f, ok := wysiwyg.FormulaAt(app.wys.session.Document.Text(), 0)
		if !ok || !f.Block || !f.IsLaTeX() {
			t.Fatalf("```latex + Enter did not create a LaTeX display formula; draft=%q", app.draft.String())
		}
	})

	t.Run("mermaid fence upgrades to diagram and enters edit", func(t *testing.T) {
		app, tester := wysiwygShortcutTester(t, "")
		tester.Frame()
		typeRunes(tester, "```mermaid")
		tester.Key(0, mygoui.KeyEnter)
		tester.Frame()

		d, ok := app.wys.session.DiagramAt(0)
		if !ok || !strings.HasPrefix(d.Info, "mermaid") {
			t.Fatalf("```mermaid + Enter did not create a Mermaid diagram; draft=%q", app.draft.String())
		}
		if app.wys.diagramEdit.diagram != d {
			t.Fatal("```mermaid + Enter did not immediately open diagram source editing")
		}
	})
}

func TestWYSIWYGDisclosureAndRawBlockHeadlessRendering(t *testing.T) {
	const src = "Intro\n\n<details>\n<summary>Folded Header</summary>\n\nSecret line\n</details>\n\n<div align=\"center\">Raw HTML</div>\n\nOutro\n"
	app, tester := wysiwygShortcutTester(t, src)
	tester.Frame()

	if app.wys.session.Document == nil {
		t.Fatal("document with DisclosureBlock and RawBlock fell back to read-only")
	}

	// Verify DisclosureBlock card is rendered and expand triangle toggles <details open>.
	toggle, ok := tester.AccessByRole(mygoui.RoleButton, "Expand disclosure")
	if !ok {
		t.Fatal("Expand disclosure toggle button not rendered")
	}
	tester.ClickAt(toggle.Bounds.X+toggle.Bounds.W/2, toggle.Bounds.Y+toggle.Bounds.H/2)
	tester.Frame()

	if _, ok := tester.AccessByRole(mygoui.RoleButton, "Collapse disclosure"); !ok {
		t.Fatal("clicking toggle did not expand DisclosureBlock")
	}
	if !strings.Contains(app.draft.String(), "<details open>") {
		t.Fatalf("toggling disclosure did not update draft: %q", app.draft.String())
	}

	// Edit disclosure summary and body inline.
	if err := tester.Click("Edit disclosure"); err != nil {
		t.Fatalf("click Edit disclosure: %v", err)
	}
	tester.Frame()
	if _, ok := tester.AccessByRole(mygoui.RoleTextField, "Disclosure summary"); !ok {
		t.Fatal("Disclosure summary input did not appear")
	}
	if _, ok := tester.AccessByRole(mygoui.RoleTextField, "Disclosure body"); !ok {
		t.Fatal("Disclosure body textarea did not appear")
	}
	app.wys.disclosureEdit.summary = "Updated Header"
	app.wys.disclosureEdit.body = "Updated body"
	if err := tester.Click("Done"); err != nil {
		t.Fatalf("click Done on disclosure: %v", err)
	}
	tester.Frame()
	if !strings.Contains(app.draft.String(), "<summary>Updated Header</summary>") ||
		!strings.Contains(app.draft.String(), "Updated body") {
		t.Fatalf("edited disclosure not synced to draft: %q", app.draft.String())
	}

	// Verify RawBlock card is rendered with badge label and editable raw Markdown.
	if _, ok := tester.AccessByRole(mygoui.RoleGroup, "HTML block"); !ok {
		t.Fatal("HTML RawBlock card not rendered")
	}
	if err := tester.Click("Edit raw block"); err != nil {
		t.Fatalf("click Edit raw block: %v", err)
	}
	tester.Frame()
	if _, ok := tester.AccessByRole(mygoui.RoleTextField, "Raw Markdown source"); !ok {
		t.Fatal("Raw Markdown source editor did not open")
	}
	app.wys.rawEdit.source = `<div align="right">Edited HTML</div>`
	if err := tester.Click("Done"); err != nil {
		t.Fatalf("click Done on raw block: %v", err)
	}
	tester.Frame()
	if !strings.Contains(app.draft.String(), `<div align="right">Edited HTML</div>`) {
		t.Fatalf("edited raw block not synced to draft: %q", app.draft.String())
	}
}

func TestWYSIWYGProseColumnAndTypewriterGlanceHold(t *testing.T) {
	app, _ := wysiwygShortcutTester(t, "")
	app.preferences.SourceProseWidth = 0
	app.wys.size = 19
	// At fontSize=19, target prose width = round(700 * 19 / 19) = 700.
	if got := app.wys.prosePadding(app, 1100); got != 200 {
		t.Fatalf("prosePadding(1100, size=19) = %v, want 200", got)
	}
	// Narrow viewport keeps >= 1em (19pt) side gutters.
	if got := app.wys.prosePadding(app, 500); got != 19 {
		t.Fatalf("narrow prosePadding(500, size=19) = %v, want 19 (1em)", got)
	}
	// Font-scaled at size=15: round(700 * 15 / 19) = 553 -> (1053 - 553)/2 = 250.
	app.wys.size = 15
	if got := app.wys.prosePadding(app, 1053); math.Abs(float64(got-250)) > 0.01 {
		t.Fatalf("prosePadding(1053, size=15) = %v, want 250", got)
	}
	// SourceProseWidth preference overrides font-scaled target width.
	app.preferences.SourceProseWidth = 760
	if got := app.wys.prosePadding(app, 1160); got != 200 {
		t.Fatalf("prosePadding(1160, SourceProseWidth=760) = %v, want 200", got)
	}

	// Verify Typewriter Glance pointer separation and 650ms manualHold after wheel scroll.
	longDoc := strings.Repeat("Paragraph of typewriter prose for scrolling.\n\n", 60)
	twApp, tester := wysiwygShortcutTester(t, longDoc)
	twApp.preferences.TypewriterMode = true
	twApp.preferences.TypewriterPosition = 0.5
	tester.Frame()

	ed, ok := tester.AccessByRole(mygoui.RoleTextField, "WYSIWYG editor")
	if !ok {
		t.Fatal("WYSIWYG editor not found")
	}
	cx, cy := ed.Bounds.X+ed.Bounds.W/2, ed.Bounds.Y+ed.Bounds.H/2
	tester.Scroll(cx, cy, 0, 240)
	if !time.Now().Before(twApp.wys.typewriter.manualHold) {
		t.Fatal("wheel scroll did not engage 650ms manualHold")
	}
	tester.ClickAt(cx, cy)
	if !twApp.wys.typewriter.glance {
		t.Fatal("pointer click did not enter Glance mode")
	}
	// Expire manualHold and resume typing: Glance clears and typewriter resumes.
	twApp.wys.typewriter.manualHold = time.Time{}
	typeRunes(tester, "x")
	if twApp.wys.typewriter.glance {
		t.Fatal("typing did not clear Glance mode")
	}
}

func TestWYSIWYGCaretContinuityAcrossInlineAttachments(t *testing.T) {
	const src = "Solve $x$ here and $y+1$x end.\n"
	app, tester := wysiwygShortcutTester(t, src)
	tester.Frame()

	doc := app.wys.session.Document
	text := doc.Text()

	// Locate both inline formula attachments in the paragraph.
	var formulaOffsets []int
	for offset := 0; offset < text.Len(); offset++ {
		if f, ok := wysiwyg.FormulaAt(text, offset); ok && !f.Block {
			formulaOffsets = append(formulaOffsets, offset)
		}
	}
	if len(formulaOffsets) != 2 {
		t.Fatalf("expected 2 inline formulas, found %d", len(formulaOffsets))
	}

	// Caret right after $x$ must map AFTER "$x$", not before it.
	doc.SetSelection(formulaOffsets[0]+1, formulaOffsets[0]+1)
	gotAfterFirst, ok := app.wys.sourceOffsetForCaret(app.draft)
	if !ok {
		t.Fatal("sourceOffsetForCaret returned false after $x$")
	}
	wantAfterFirst := len("Solve $x$")
	if gotAfterFirst != wantAfterFirst {
		t.Fatalf("after $x$: sourceOffsetForCaret = %d (%q), want %d (%q)",
			gotAfterFirst, src[:gotAfterFirst], wantAfterFirst, src[:wantAfterFirst])
	}

	// Caret right after $y+1$ (immediately followed by literal 'x') must map AFTER "$y+1$".
	doc.SetSelection(formulaOffsets[1]+1, formulaOffsets[1]+1)
	gotAfterSecond, ok := app.wys.sourceOffsetForCaret(app.draft)
	if !ok {
		t.Fatal("sourceOffsetForCaret returned false after $y+1$")
	}
	wantAfterSecond := len("Solve $x$ here and $y+1$")
	if gotAfterSecond != wantAfterSecond {
		t.Fatalf("after $y+1$: sourceOffsetForCaret = %d (%q), want %d (%q)",
			gotAfterSecond, src[:gotAfterSecond], wantAfterSecond, src[:wantAfterSecond])
	}

	// Reverse direction: Source offset right after $y+1$ lands right after the second formula atom.
	app.wys.focusSourceOffset(app, wantAfterSecond)
	if a, z := doc.Selection(); a != formulaOffsets[1]+1 || z != formulaOffsets[1]+1 {
		t.Fatalf("focusSourceOffset after $y+1$ = %d:%d, want %d:%d",
			a, z, formulaOffsets[1]+1, formulaOffsets[1]+1)
	}
}

func TestWYSIWYGCommandKOpensCommandPaletteAndCommandLOpensLink(t *testing.T) {
	app, tester := wysiwygShortcutTester(t, "Hello world")
	tester.Frame()

	// Focused WYSIWYG: Cmd+K opens Command Palette instead of link dialog.
	tester.Key(mygoui.Cmd, mygoui.KeyK)
	tester.Frame()
	if !app.commandPalette.open {
		t.Fatal("Cmd+K in focused WYSIWYG did not open command palette")
	}
	if app.wys.linkOpen {
		t.Fatal("Cmd+K in focused WYSIWYG unexpectedly opened link editor")
	}

	// Close palette and refocus WYSIWYG; Cmd+L opens Insert Link dialog.
	app.toggleCommandPalette()
	app.wys.focus = true
	tester.Frame()
	tester.Key(mygoui.Cmd, mygoui.KeyL)
	tester.Frame()
	if !app.wys.linkOpen {
		t.Fatal("Cmd+L in focused WYSIWYG did not open link editor")
	}
}
