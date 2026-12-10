package page

import (
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/spelling"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func buildRound4Page(t *testing.T, intern *doc.Interner, children ...*doc.Node) *Element {
	t.Helper()
	if intern == nil {
		intern = doc.NewInterner()
	}
	prog, err := manifest.Compile(nil, true)
	if err != nil {
		t.Fatalf("compile program: %v", err)
	}
	bare, err := doc.NewSnapshot(profile.Schema(), intern, doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 7)
	if err != nil {
		t.Fatalf("new snapshot: %v", err)
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: children}); err != nil {
		t.Fatalf("insert nodes: %v", err)
	}
	snap, err := tx.Commit()
	if err != nil {
		t.Fatalf("commit: %v", err)
	}
	ed := NewEditor(engine.New(snap, prog, engine.Options{}), 1)
	el := NewElement(ed)
	s := theme.DefaultSettings()
	s.Appearance = theme.Starfield
	el.Theme = s.Semantic()
	el.Prose = s.Prose()
	return el
}

func nodeText(t *testing.T, snap *doc.Snapshot, id doc.ID) string {
	t.Helper()
	n, ok := snap.Node(id)
	if !ok {
		t.Fatalf("node %v missing", id)
	}
	return n.Text()
}

func TestHighlightAndInlineCodeOverlapPrecedence(t *testing.T) {
	s := theme.DefaultSettings()
	s.Appearance = theme.Starfield
	sem := s.Semantic()
	th := Theme(sem)

	// Mark order in doc is CodeMark(3) < MarkLink(5) < MarkHighlight(6) < MarkWikilink(7).
	// == around `code`: inline code keeps its own fg/bg inside.
	codeInHL := resolveGroups(th, []vocab.Group{vocab.GroupText, profile.GroupCodeMark, present.GroupHighlight})
	if unpack(codeInHL.Color) != sem.Prose.InlineCodeFg {
		t.Fatalf("code inside highlight fg = %v, want InlineCodeFg %v", unpack(codeInHL.Color), sem.Prose.InlineCodeFg)
	}
	if unpack(codeInHL.Background) != sem.Prose.InlineCodeBg {
		t.Fatalf("code inside highlight bg = %v, want InlineCodeBg %v", unpack(codeInHL.Background), sem.Prose.InlineCodeBg)
	}

	// == around [link](url): link keeps Accent fg while keeping highlight bg.
	linkInHL := resolveGroups(th, []vocab.Group{vocab.GroupText, present.GroupLink, present.GroupHighlight})
	if unpack(linkInHL.Color) != sem.Accent.Foreground {
		t.Fatalf("link inside highlight fg = %v, want Accent %v", unpack(linkInHL.Color), sem.Accent.Foreground)
	}
	if unpack(linkInHL.Background) != sem.Prose.HighlightBg {
		t.Fatalf("link inside highlight bg = %v, want HighlightBg %v", unpack(linkInHL.Background), sem.Prose.HighlightBg)
	}

	// == around [[wikilink]]: wikilink keeps Accent fg while keeping highlight bg.
	wikiInHL := resolveGroups(th, []vocab.Group{vocab.GroupText, present.GroupWikilink, present.GroupHighlight})
	if unpack(wikiInHL.Color) != sem.Accent.Foreground {
		t.Fatalf("wikilink inside highlight fg = %v, want Accent %v", unpack(wikiInHL.Color), sem.Accent.Foreground)
	}
	if unpack(wikiInHL.Background) != sem.Prose.HighlightBg {
		t.Fatalf("wikilink inside highlight bg = %v, want HighlightBg %v", unpack(wikiInHL.Background), sem.Prose.HighlightBg)
	}
}

func TestParagraphIndentAppliesOnlyToProseParagraphs(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()

	h1 := doc.NewNode(profile.Heading, sc.Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(1)})),
		doc.InlineSlot(doc.TextItem("Heading One", empty)))
	longProse := strings.Repeat("First line wraps onto a second line cleanly. ", 6)
	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem(longProse, empty)))
	embedOnly := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("![[diagram.png]]", empty)))
	quotePara := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Quoted prose paragraph", empty)))
	quote := doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(quotePara))
	item := doc.NewNode(profile.Item, doc.Attrs{}, doc.InlineSlot(doc.TextItem("List item paragraph", empty)), doc.BlockSlot())
	list := doc.NewNode(profile.List, doc.Attrs{}, doc.BlockSlot(item))
	codeNode := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem("fmt.Println(1)", empty)))
	calloutPara := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Callout body text", empty)))
	calloutNode := profile.NewCallout(profile.CalloutSpec{Tone: profile.CalloutNote, Title: "Note"}, calloutPara)
	discPara := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Disclosure body text", empty)))
	discNode := profile.NewDisclosure(profile.DisclosureSpec{Summary: "Details", Open: true}, discPara)

	el := buildRound4Page(t, intern, h1, para, embedOnly, quote, list, codeNode, calloutNode, discNode)
	tt := ui.NewTester(el.View, 760, 1400)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	h1ID := rootSlot.Child(0).ID()
	paraID := rootSlot.Child(1).ID()
	embedID := rootSlot.Child(2).ID()
	quoteParaID := rootSlot.Child(3).Slot(0).Child(0).ID()
	itemID := rootSlot.Child(4).Slot(0).Child(0).ID()
	codeID := rootSlot.Child(5).ID()
	calloutParaID := rootSlot.Child(6).Slot(0).Child(0).ID()
	discParaID := rootSlot.Child(7).Slot(0).Child(0).ID()

	caretXAt := func(id doc.ID) float32 {
		r, ok := el.Editor.layout.caretBox(doc.CaretAt(doc.Pos{Node: id, Slot: 0, Offset: 0}), el.Editor.metrics)
		if !ok {
			t.Fatalf("no caretBox for %v", id)
		}
		return r.X
	}

	baseH1 := caretXAt(h1ID)
	basePara := caretXAt(paraID)
	baseEmbed := caretXAt(embedID)
	baseQuote := caretXAt(quoteParaID)
	baseList := caretXAt(itemID)
	baseCode := caretXAt(codeID)
	baseCallout := caretXAt(calloutParaID)
	baseDisc := caretXAt(discParaID)

	// Enable 2em paragraph indent and relayout immediately.
	el.ParagraphIndent = true
	tt.Frame()

	wantIndent := 2 * el.Editor.metrics.Body
	gotPara := caretXAt(paraID)
	if abs32((gotPara-basePara)-wantIndent) > 1.0 {
		t.Fatalf("prose paragraph first-line indent delta = %.2f, want %.2f (2em)", gotPara-basePara, wantIndent)
	}
	// Wrapped second line must stay flush left (X == 0 in surface coords).
	pu := el.Editor.layout.unitOf(paraID)
	if lines := pu.surfaces[0].layout.Lines(); len(lines) < 2 {
		t.Fatalf("expected wrapped multi-line prose paragraph, got %d line(s)", len(lines))
	} else if lines[1].Rect.X > 1.0 {
		t.Fatalf("wrapped line 2 X = %.2f, want flush left (0)", lines[1].Rect.X)
	}

	// Excluded blocks must NOT gain any first-line indent.
	checks := []struct {
		name      string
		base, got float32
	}{
		{"heading", baseH1, caretXAt(h1ID)},
		{"embed-only paragraph", baseEmbed, caretXAt(embedID)},
		{"blockquote", baseQuote, caretXAt(quoteParaID)},
		{"list item", baseList, caretXAt(itemID)},
		{"code block", baseCode, caretXAt(codeID)},
		{"callout body", baseCallout, caretXAt(calloutParaID)},
		{"disclosure body", baseDisc, caretXAt(discParaID)},
	}
	for _, c := range checks {
		if abs32(c.got-c.base) > 0.5 {
			t.Errorf("%s should not indent: base=%.2f got=%.2f", c.name, c.base, c.got)
		}
	}
}

func TestWikilinkHoverClickAndScrollToHeading(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()
	wlMark := empty.With(profile.WikilinkMark("Target Note#My Section", "See Section"))
	lkMark := empty.With(profile.LinkMark("https://example.com", ""))
	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Read ", empty),
		doc.TextItem("See Section", wlMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("Example", lkMark),
		doc.TextItem(".", empty),
	))
	var blocksList []*doc.Node
	blocksList = append(blocksList, para)
	for range 25 {
		blocksList = append(blocksList, doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Spacer paragraph for scroll distance.", empty))))
	}
	heading := doc.NewNode(profile.Heading, sc.Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(2)})),
		doc.InlineSlot(doc.TextItem("My Section", empty)))
	blocksList = append(blocksList, heading)

	el := buildRound4Page(t, intern, blocksList...)
	el.Top = 64
	var clicks []LinkClick
	el.OnFollowLink = func(c LinkClick) { clicks = append(clicks, c) }
	el.ResolveWikilink = func(target string) bool { return target == "Target Note" }

	tt := ui.NewTester(el.View, 800, 420)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	paraID := rootSlot.Child(0).ID()
	headingID := rootSlot.Child(rootSlot.Len() - 1).ID()

	// Locate the center of the wikilink and markdown link in page coordinates.
	pu := el.Editor.layout.unitOf(paraID)
	s := pu.surfaces[0]
	var wlPt, lkPt ui.Point
	for _, sg := range s.segs {
		if hasGroup(sg.groups, present.GroupWikilink) && wlPt == (ui.Point{}) {
			rects := s.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})
			r := rects[0]
			wlPt = ui.Point{X: pu.x + s.x + r.X + r.W/2, Y: pu.y + s.y + r.Y + r.H/2}
		}
		if hasGroup(sg.groups, present.GroupLink) && lkPt == (ui.Point{}) {
			rects := s.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})
			r := rects[0]
			lkPt = ui.Point{X: pu.x + s.x + r.X + r.W/2, Y: pu.y + s.y + r.Y + r.H/2}
		}
	}

	// Hover sets pointer cursor.
	if cur, ok := el.cursorAt(wlPt.X, wlPt.Y); !ok || cur != ui.CursorPointer {
		t.Fatalf("expected CursorPointer over wikilink, got (%v, %v)", cur, ok)
	}

	// Plain click follows wikilink with parsed Target/Heading/Alias.
	el.pressWithMods(wlPt.X, wlPt.Y, 1, 0, time.Unix(10, 0))
	el.letGo(false, time.Unix(10, 100))
	if len(clicks) != 1 {
		t.Fatalf("expected 1 click, got %d", len(clicks))
	}
	if !clicks[0].IsWikilink || clicks[0].Target != "Target Note" || clicks[0].Heading != "My Section" || clicks[0].Alias != "See Section" || clicks[0].Mods != 0 {
		t.Fatalf("unexpected wikilink click: %+v", clicks[0])
	}

	// ⌥-click does NOT follow the wikilink; places caret instead.
	el.pressWithMods(wlPt.X, wlPt.Y, 1, ui.Alt, time.Unix(11, 0))
	el.letGo(false, time.Unix(11, 100))
	if len(clicks) != 1 {
		t.Fatalf("Alt-click should not follow wikilink, clicks=%d", len(clicks))
	}

	// ⌘⌥-click follows wikilink with Mods preserved.
	el.pressWithMods(wlPt.X, wlPt.Y, 1, ui.Super|ui.Alt, time.Unix(12, 0))
	el.letGo(false, time.Unix(12, 100))
	if len(clicks) != 2 || clicks[1].Mods != (ui.Super|ui.Alt) {
		t.Fatalf("Cmd+Alt click should preserve Mods, got %+v", clicks)
	}

	// Markdown link: plain click edits, ⌘-click follows URL.
	el.pressWithMods(lkPt.X, lkPt.Y, 1, 0, time.Unix(13, 0))
	el.letGo(false, time.Unix(13, 100))
	if len(clicks) != 2 {
		t.Fatalf("plain click on markdown link should not follow, clicks=%d", len(clicks))
	}
	el.pressWithMods(lkPt.X, lkPt.Y, 1, ui.Super, time.Unix(14, 0))
	el.letGo(false, time.Unix(14, 100))
	if len(clicks) != 3 || clicks[2].IsWikilink || clicks[2].URL != "https://example.com" {
		t.Fatalf("Cmd-click on markdown link failed: %+v", clicks)
	}

	// ScrollToHeading matches normalized hyphenated slug, scrolls to readingTop + 24, and sets flash.
	if !el.ScrollToHeading("my-section") {
		t.Fatal("ScrollToHeading failed to find heading by normalized slug")
	}
	if el.headingFlashID != headingID {
		t.Fatalf("headingFlashID = %v, want %v", el.headingFlashID, headingID)
	}
	if el.ScrollToHeading("nonexistent heading") {
		t.Fatal("ScrollToHeading should return false for missing heading")
	}
}

func TestCodeBlockIDEActiveReplaceReadOnlyAndControls(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()
	before := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Before code", empty)))
	codeNode := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go{1}")})),
		doc.InlineSlot(doc.TextItem("fmt.Println(\"old\")", empty)))
	after := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("After code", empty)))

	el := buildRound4Page(t, intern, before, codeNode, after)
	tt := ui.NewTester(el.View, 800, 600)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	beforeID := rootSlot.Child(0).ID()
	codeID := rootSlot.Child(1).ID()
	afterID := rootSlot.Child(2).ID()

	// Caret starts in "Before code" -> ActiveCodeBlock is false.
	if _, _, _, ok := el.ActiveCodeBlock(); ok {
		t.Fatal("ActiveCodeBlock should be false outside code block")
	}

	// Place caret inside code block -> ActiveCodeBlock reports unitID, lang ("go"), and code.
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: codeID, Slot: 0, Offset: 3}), Clicks: 1}, time.Unix(20, 0))
	id, lang, body, ok := el.ActiveCodeBlock()
	if !ok || id != codeID || lang != "go" || body != `fmt.Println("old")` {
		t.Fatalf("ActiveCodeBlock = (%v, %q, %q, %v)", id, lang, body, ok)
	}

	// Set active IDE session -> unit becomes read-only against user edits.
	el.SetCodeIDEBadge(codeID, CodeIDEBadge{State: CodeIDESynced, IDEName: "Cursor"})
	if !el.IsUnitReadOnly(codeID) {
		t.Fatal("expected code block to be read-only while CodeIDESynced")
	}
	if el.run(vocab.Type{Text: "BLOCKED"}, ui.Services{}, time.Unix(21, 0)) {
		t.Fatal("user typing inside read-only code block should be blocked")
	}

	// External save via ReplaceCodeBlockContent succeeds and is one undoable edit.
	newCode := "package main\n\nfunc main() {\n\tfmt.Println(\"new\")\n}"
	if !el.ReplaceCodeBlockContent(codeID, newCode) {
		t.Fatal("ReplaceCodeBlockContent failed")
	}
	snap := el.Editor.Engine.Snapshot()
	if got := nodeText(t, snap, codeID); got != newCode {
		t.Fatalf("code after replace = %q, want %q", got, newCode)
	}
	if nodeText(t, snap, beforeID) != "Before code" || nodeText(t, snap, afterID) != "After code" {
		t.Fatal("ReplaceCodeBlockContent disturbed surrounding paragraphs")
	}

	// Single Undo restores original code verbatim.
	el.Editor.Do(vocab.Undo{}, time.Unix(22, 0))
	if got := nodeText(t, el.Editor.Engine.Snapshot(), codeID); got != `fmt.Println("old")` {
		t.Fatalf("after single Undo = %q, want original", got)
	}

	// Replacing with empty string clears code cleanly.
	if !el.ReplaceCodeBlockContent(codeID, "") {
		t.Fatal("ReplaceCodeBlockContent empty failed")
	}
	if got := nodeText(t, el.Editor.Engine.Snapshot(), codeID); got != "" {
		t.Fatalf("after empty replace = %q, want empty", got)
	}

	// Active sync pill click fires OnCodeIDEPillClick.
	tt.Frame()
	var pillClicked, openClicked doc.ID
	el.OnCodeIDEPillClick = func(uid doc.ID) { pillClicked = uid }
	el.OnOpenCodeInIDE = func(uid doc.ID) { openClicked = uid }

	cu := el.Editor.layout.unitOf(codeID)
	cs := el.codeIDEControls(cu)
	if len(cs) != 1 || cs[0].key.part != partCodeIDEPill {
		t.Fatalf("expected active sync pill control, got %+v", cs)
	}
	ctr := cs[0].rect
	el.press(ctr.X+ctr.W/2, ctr.Y+ctr.H/2, 1, false, time.Unix(23, 0))
	el.letGo(false, time.Unix(23, 50))
	if pillClicked != codeID {
		t.Fatalf("OnCodeIDEPillClick got %v, want %v", pillClicked, codeID)
	}

	// End session -> block is editable again, and hovering exposes ↗ button.
	el.SetCodeIDEBadge(codeID, CodeIDEBadge{State: CodeIDEIdle})
	if el.IsUnitReadOnly(codeID) {
		t.Fatal("block should no longer be read-only when Idle")
	}
	el.pointerIn = true
	el.codeHover = codeID
	cs = el.codeIDEControls(cu)
	if len(cs) != 1 || cs[0].key.part != partCodeIDEOpen {
		t.Fatalf("expected hover open button control, got %+v", cs)
	}
	btn := cs[0].rect
	el.press(btn.X+btn.W/2, btn.Y+btn.H/2, 1, false, time.Unix(24, 0))
	el.letGo(false, time.Unix(24, 50))
	if openClicked != codeID {
		t.Fatalf("OnOpenCodeInIDE got %v, want %v", openClicked, codeID)
	}
}

func TestReleaseInactiveClearsCachesAndPreservesState(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	p1 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Paragraph one with text.", empty)))
	p2 := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Paragraph two with text.", empty)))
	el := buildRound4Page(t, intern, p1, p2)
	tt := ui.NewTester(el.View, 760, 500)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	p1ID := rootSlot.Child(0).ID()
	p2ID := rootSlot.Child(1).ID()

	el.scroll = 42
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: p2ID, Slot: 0, Offset: 5}), Clicks: 1}, time.Unix(30, 0))
	el.SetCodeIDEBadge(p1ID, CodeIDEBadge{State: CodeIDESynced, IDEName: "VS Code"})
	if el.Editor.layout == nil || len(el.Editor.cache.units) == 0 {
		t.Fatal("expected populated layout and cache before ReleaseInactive")
	}

	el.ReleaseInactive()

	if el.Editor.layout != nil {
		t.Fatal("expected Editor.layout to be nil after ReleaseInactive")
	}
	if len(el.Editor.cache.units) != 0 || len(el.Editor.cache.sketches) != 0 {
		t.Fatalf("expected cleared layout cache, got units=%d sketches=%d", len(el.Editor.cache.units), len(el.Editor.cache.sketches))
	}
	if len(el.decos) != 0 {
		t.Fatalf("expected cleared decos, got %d", len(el.decos))
	}
	// Document, scroll, selection, and IDE badge must survive intact.
	if el.scroll != 42 {
		t.Fatalf("scroll lost: got %v, want 42", el.scroll)
	}
	if sel := el.Editor.Selection(); sel.Head.Pos.Node != p2ID || sel.Head.Pos.Offset != 5 {
		t.Fatalf("selection lost: %+v", sel)
	}
	if !el.IsUnitReadOnly(p1ID) {
		t.Fatal("code IDE badge lost across ReleaseInactive")
	}

	// Switching back lazily relayouts cleanly with zero errors.
	tt.Frame()
	if el.Editor.layout == nil || len(el.Editor.layout.units) != 2 {
		t.Fatalf("expected clean relayout after ReleaseInactive, got %+v", el.Editor.layout)
	}
}

type round4SpellChecker struct {
	bad []string
}

func (c round4SpellChecker) Check(text string, _ bool) []spelling.Issue {
	var out []spelling.Issue
	for _, w := range c.bad {
		for at := 0; ; {
			idx := strings.Index(text[at:], w)
			if idx < 0 {
				break
			}
			out = append(out, spelling.Issue{From: at + idx, To: at + idx + len(w)})
			at += idx + len(w)
		}
	}
	return out
}

func (round4SpellChecker) Correction(string, int, int) string { return "" }

func TestInlineCodeCoalescesAcrossSpellcheckAndHighlightEnclosesPill(t *testing.T) {
	spelling.Use(round4SpellChecker{bad: []string{"vaultcore", "ScanSlim", "tdie"}})
	t.Cleanup(func() { spelling.Use(nil) })

	intern := doc.NewInterner()
	empty := intern.Empty()
	codeMarks := empty.With(doc.Mark{Kind: profile.CodeMark})
	hlMarks := empty.With(doc.Mark{Kind: profile.MarkHighlight})

	pCode := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Call ", empty),
		doc.TextItem("vaultcore.ScanSlim()", codeMarks),
		doc.TextItem(" now.", empty),
	))
	pHLSpell := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("tdie word", hlMarks),
	))

	el := buildRound4Page(t, intern, pCode, pHLSpell)
	tt := ui.NewTester(el.View, 800, 600)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	codeParaID := rootSlot.Child(0).ID()
	hlSpellID := rootSlot.Child(1).ID()

	// 1. `vaultcore.ScanSlim()` must coalesce into ONE single inline-code pill with NO spelling squiggle.
	sCode := el.Editor.layout.unitOf(codeParaID).surfaces[0]
	var codeSpecs []decoSpec
	for _, spec := range sCode.decos {
		if spec.inlineCode {
			codeSpecs = append(codeSpecs, spec)
		}
		if hasGroup(spec.groups, profile.GroupMisspelled) {
			t.Fatalf("inline code should not emit spelling deco: %+v", spec)
		}
	}
	if len(codeSpecs) != 1 {
		t.Fatalf("expected 1 coalesced inlineCode decoSpec for `vaultcore.ScanSlim()`, got %d: %+v", len(codeSpecs), codeSpecs)
	}
	gotCodeText := sCode.text[byteIndex(sCode.text, codeSpecs[0].rg.Start):byteIndex(sCode.text, codeSpecs[0].rg.End)]
	if !strings.Contains(gotCodeText, "vaultcore.ScanSlim()") {
		t.Fatalf("coalesced inlineCode text = %q (range %+v), want full vaultcore.ScanSlim()", gotCodeText, codeSpecs[0].rg)
	}

	// 2. ==`vaultcore.ScanSlim()`== (highlight enclosing inline code split by spellcheck) must
	// coalesce into ONE inline-code pill with highlight=true and NO spelling squiggle,
	// and its outer highlight rect must strictly enclose the code pill on all 4 sides.
	synthPres := &present.Presentation{
		Unit:  999,
		Kind:  profile.Paragraph,
		Group: vocab.GroupText,
	}
	synthSurf := present.Surface{
		Group: vocab.GroupText,
		Open:  true,
		Flow: present.Flow{
			Items: []present.Item{
				{Kind: present.TextRun, From: 0, To: 4, Text: "See ", Groups: []vocab.Group{vocab.GroupText}},
				{Kind: present.TextRun, From: 4, To: 22, Text: "vaultcore.ScanSlim", Groups: []vocab.Group{vocab.GroupText, profile.GroupCodeMark, present.GroupHighlight, profile.GroupMisspelled}},
				{Kind: present.TextRun, From: 22, To: 24, Text: "()", Groups: []vocab.Group{vocab.GroupText, profile.GroupCodeMark, present.GroupHighlight}},
				{Kind: present.TextRun, From: 24, To: 30, Text: " here.", Groups: []vocab.Group{vocab.GroupText}},
			},
		},
	}
	sCodeHL := el.Editor.cache.laySurface(0, synthSurf, synthPres, nil, el.cachedPresent, el.Editor.metrics, ui.TextShape{Width: 600})
	var hlCodeSpecs []decoSpec
	for _, spec := range sCodeHL.decos {
		if spec.inlineCode {
			hlCodeSpecs = append(hlCodeSpecs, spec)
		}
		if hasGroup(spec.groups, profile.GroupMisspelled) {
			t.Fatalf("highlighted inline code should not emit spelling deco: %+v", spec)
		}
	}
	if len(hlCodeSpecs) != 1 || !hlCodeSpecs[0].highlight {
		t.Fatalf("expected 1 coalesced inlineCode+highlight decoSpec, got %+v", hlCodeSpecs)
	}
	if hlCodeSpecs[0].rg.Start != utf16Len("See ") || hlCodeSpecs[0].rg.End != utf16Len("See vaultcore.ScanSlim()") {
		t.Fatalf("highlighted inlineCode range = %+v, want [%d, %d)", hlCodeSpecs[0].rg, utf16Len("See "), utf16Len("See vaultcore.ScanSlim()"))
	}
	sample := ui.Rect{X: 20, Y: 10, W: 80, H: 18}
	pill := inlineCodePillRect(sample, 0, 0)
	hl := inlineCodeHighlightRect(sample, 0, 0)
	if !(hl.X < pill.X && hl.Y < pill.Y && hl.X+hl.W > pill.X+pill.W && hl.Y+hl.H > pill.Y+pill.H) {
		t.Fatalf("enclosing highlight rect %+v must strictly surround inline-code pill %+v", hl, pill)
	}

	// 3. ==tdie word== must coalesce into ONE unbroken highlight box even across a misspelled word,
	// while still emitting the spelling underline on "tdie".
	sHLSpell := el.Editor.layout.unitOf(hlSpellID).surfaces[0]
	var hlSpecs, spellSpecs []decoSpec
	for _, spec := range sHLSpell.decos {
		if spec.highlight && !spec.inlineCode {
			hlSpecs = append(hlSpecs, spec)
		}
		if hasGroup(spec.groups, profile.GroupMisspelled) {
			spellSpecs = append(spellSpecs, spec)
		}
	}
	if len(hlSpecs) != 1 || hlSpecs[0].rg.Start != 0 || hlSpecs[0].rg.End != utf16Len("tdie word") {
		t.Fatalf("expected 1 unbroken highlight spec for ==tdie word==, got %+v", hlSpecs)
	}
	if len(spellSpecs) != 1 || spellSpecs[0].rg.Start != 0 || spellSpecs[0].rg.End != utf16Len("tdie") {
		t.Fatalf("expected 1 spelling spec on tdie, got %+v", spellSpecs)
	}
}

func TestScrollToHeadingStatusColdTabDefersUntilViewportReady(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()

	var blocks []*doc.Node
	for range 30 {
		blocks = append(blocks, doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Spacer paragraph for cold-tab scroll jump.", empty))))
	}
	heading := doc.NewNode(profile.Heading, sc.Canonical(profile.Heading, doc.MakeAttrs(doc.Field{Num: profile.FieldLevel, Value: doc.Int(2)})),
		doc.InlineSlot(doc.TextItem("Target Section", empty)))
	blocks = append(blocks, heading)

	el := buildRound4Page(t, intern, blocks...)
	el.Top = 64
	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	headingID := rootSlot.Child(rootSlot.Len() - 1).ID()

	// Cold tab: viewport has NOT been measured yet.
	if el.ViewportReady() {
		t.Fatal("ViewportReady should be false before first frame")
	}
	if found, scrolled := el.ScrollToHeadingStatus("missing-heading"); found || scrolled {
		t.Fatalf("missing heading on cold tab = (%v, %v), want (false, false)", found, scrolled)
	}
	if found, scrolled := el.ScrollToHeadingStatus("target-section"); !found || scrolled {
		t.Fatalf("existing heading on cold tab = (%v, %v), want (true, false)", found, scrolled)
	}
	if el.headingFlashID != 0 || !el.headingFlashStart.IsZero() {
		t.Fatalf("cold tab must not start heading flash before scroll executes: id=%v start=%v", el.headingFlashID, el.headingFlashStart)
	}
	if el.ScrollToHeading("target-section") {
		t.Fatal("ScrollToHeading should return false while viewport is unmeasured")
	}

	// Once the tab renders its first frame, ViewportReady becomes true and the jump executes.
	tt := ui.NewTester(el.View, 800, 420)
	tt.Frame()
	if !el.ViewportReady() {
		t.Fatal("ViewportReady should be true after first frame")
	}
	if found, scrolled := el.ScrollToHeadingStatus("target-section"); !found || !scrolled {
		t.Fatalf("existing heading after frame = (%v, %v), want (true, true)", found, scrolled)
	}
	if el.headingFlashID != headingID || el.headingFlashStart.IsZero() {
		t.Fatalf("expected heading flash started after scroll, got id=%v start=%v", el.headingFlashID, el.headingFlashStart)
	}
	for range 40 {
		tt.Advance(20 * time.Millisecond)
	}
	if el.ScrollY() <= 0 {
		t.Fatalf("expected cold-tab jump to scroll page down to heading, got ScrollY=%v", el.ScrollY())
	}
}

func TestCodeBlockReadOnlyGuardsContextMenuAndAllStates(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()
	codeNode := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem("a := 1\nb := 2\nc := 3", empty)))

	el := buildRound4Page(t, intern, codeNode)
	tt := ui.NewTester(el.View, 800, 600)
	tt.Frame()

	codeID := el.Editor.Engine.Snapshot().Root().Slot(0).Child(0).ID()
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: codeID, Slot: 0, Offset: 2}), Clicks: 1}, time.Unix(10, 0))

	readOnlyStates := []CodeIDEState{CodeIDEOpening, CodeIDESynced, CodeIDESyncing, CodeIDEConflict}
	for _, st := range readOnlyStates {
		el.SetCodeIDEBadge(codeID, CodeIDEBadge{State: st, IDEName: "Cursor"})
		if !el.IsUnitReadOnly(codeID) {
			t.Fatalf("state %v: expected IsUnitReadOnly=true", st)
		}
		if el.run(vocab.Command{ID: "code.toggleFocus"}, ui.Services{}, time.Unix(11, 0)) {
			t.Fatalf("state %v: context menu command code.toggleFocus must be rejected while read-only", st)
		}
		if el.run(profile.ToggleCodeFocus{}, ui.Services{}, time.Unix(12, 0)) {
			t.Fatalf("state %v: direct ToggleCodeFocus intent must be rejected while read-only", st)
		}
		if el.run(vocab.Type{Text: "X"}, ui.Services{}, time.Unix(13, 0)) {
			t.Fatalf("state %v: Type intent must be rejected while read-only", st)
		}
		if el.run(vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward}, ui.Services{}, time.Unix(14, 0)) {
			t.Fatalf("state %v: Delete intent must be rejected while read-only", st)
		}
		if el.run(vocab.Paste{Text: "Y"}, ui.Services{}, time.Unix(15, 0)) {
			t.Fatalf("state %v: Paste intent must be rejected while read-only", st)
		}
		for _, grp := range el.menuGroups() {
			for _, cmdID := range grp {
				if cmdID == "code.toggleFocus" {
					t.Fatalf("state %v: read-only code block context menu must not offer code.toggleFocus", st)
				}
			}
		}
		// Read-only navigation (Move) must remain allowed.
		if !el.run(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Forward}, ui.Services{}, time.Unix(16, 0)) {
			t.Fatalf("state %v: Move intent should remain allowed while read-only", st)
		}
		n, _ := el.Editor.Engine.Snapshot().Node(codeID)
		if got := n.Slot(0).Content().Flat(); got != "a := 1\nb := 2\nc := 3" {
			t.Fatalf("state %v: code text mutated while read-only: %q", st, got)
		}
		if info := profile.CodeInfo(n); info != "go" {
			t.Fatalf("state %v: code info mutated while read-only: %q", st, info)
		}
	}

	// CodeIDEBack and CodeIDEIdle must re-enable editing and ToggleLineFocus.
	for _, st := range []CodeIDEState{CodeIDEBack, CodeIDEIdle} {
		el.SetCodeIDEBadge(codeID, CodeIDEBadge{State: st, IDEName: "Cursor"})
		if el.IsUnitReadOnly(codeID) {
			t.Fatalf("state %v: expected IsUnitReadOnly=false", st)
		}
		if !el.run(vocab.Command{ID: "code.toggleFocus"}, ui.Services{}, time.Unix(20, 0)) {
			t.Fatalf("state %v: expected code.toggleFocus to succeed when editable", st)
		}
	}
	if !el.run(vocab.Type{Text: " // ok"}, ui.Services{}, time.Unix(21, 0)) {
		t.Fatal("expected typing to succeed once CodeIDEIdle")
	}
}

func TestCodeBlockTopHeaderClearanceNeverOverlapsLine1(t *testing.T) {
	sc := profile.Schema()
	intern := doc.NewInterner()
	empty := intern.Empty()
	longFirst := "const veryLongFirstLineOfCodeThatReachesAllTheWayToTheRightEdgeOfTheCodePanel = \"hello world from a long go line\""
	codeNode := doc.NewNode(profile.Code, sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("go")})),
		doc.InlineSlot(doc.TextItem(longFirst+"\nfmt.Println(veryLongFirstLineOfCodeThatReachesAllTheWayToTheRightEdgeOfTheCodePanel)", empty)))

	el := buildRound4Page(t, intern, codeNode)
	tt := ui.NewTester(el.View, 800, 600)
	tt.Frame()

	codeID := el.Editor.Engine.Snapshot().Root().Slot(0).Child(0).ID()
	cu := el.Editor.layout.unitOf(codeID)
	s := cu.surfaces[0]
	panelRect := el.panelArea(s, cu.x, cu.y)
	lines := s.layout.Lines()
	if len(lines) == 0 {
		t.Fatal("expected code lines")
	}
	line1Top := cu.y + s.y + lines[0].Rect.Y

	// Language pill (y = panelRect.Y + 8 .. + 26) must stay strictly above line 1.
	langPillBottom := panelRect.Y + codePillInset + codePillHeight
	if langPillBottom > line1Top {
		t.Fatalf("language pill bottom (%.2f) overlaps line 1 top (%.2f)", langPillBottom, line1Top)
	}

	// Hover ↗ button (including StrokePolyline paint pass) must stay strictly above line 1.
	el.pointerIn = true
	el.codeHover = codeID
	tt.Frame()
	btnRect, ok := el.codeIDEOpenButtonRect(cu, panelRect)
	if !ok {
		t.Fatal("expected hover open button rect")
	}
	if btnRect.Y+btnRect.H > line1Top {
		t.Fatalf("hover open button bottom (%.2f) overlaps line 1 top (%.2f)", btnRect.Y+btnRect.H, line1Top)
	}

	// Active IDE sync pill must stay strictly above line 1 and not collide with line 1 clicks.
	el.SetCodeIDEBadge(codeID, CodeIDEBadge{State: CodeIDESynced, IDEName: "Cursor"})
	tt.Frame()
	pillRect, _, ok := el.codeSyncPillRect(panelRect, CodeIDEBadge{State: CodeIDESynced, IDEName: "Cursor"})
	if !ok {
		t.Fatal("expected active sync pill rect")
	}
	if pillRect.Y+pillRect.H > line1Top {
		t.Fatalf("active IDE sync pill bottom (%.2f) overlaps line 1 top (%.2f)", pillRect.Y+pillRect.H, line1Top)
	}

	// Verify panelOf (used for whole-unit outlines) matches panelArea identically.
	pOf, ok := panelOf(cu)
	if !ok || pOf != panelRect {
		t.Fatalf("panelOf = (%+v, %v), want panelArea %+v", pOf, ok, panelRect)
	}
}

func TestParagraphIndentHandlesImageFollowedByProse(t *testing.T) {
	cases := []struct {
		text          string
		wantImageOnly bool
	}{
		{"![diagram](diagram.png)", true},
		{"![diagram](diagram.png) is described below (see note)", false},
		{"![wiki](https://en.wikipedia.org/wiki/Go_(programming_language))", true},
		{"![alt](a.png \"title (1)\")", true},
		{"![[photo.png]]", true},
		{"![[photo.png]] is shown above", false},
		{"<img src=\"a.png\" alt=\"pic\">", true},
		{"<img src=\"a.png\"> caption prose", false},
	}
	for _, tc := range cases {
		if got := isImageOrEmbedOnly(tc.text); got != tc.wantImageOnly {
			t.Errorf("isImageOrEmbedOnly(%q) = %v, want %v", tc.text, got, tc.wantImageOnly)
		}
	}

	intern := doc.NewInterner()
	empty := intern.Empty()
	imgWithProse := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("![diagram](diagram.png) is described below (see note)", empty)))
	imgOnly := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("![diagram](diagram.png)", empty)))
	embedOnly := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("![[photo.png]]", empty)))

	el := buildRound4Page(t, intern, imgWithProse, imgOnly, embedOnly)
	tt := ui.NewTester(el.View, 760, 800)
	tt.Frame()

	rootSlot := el.Editor.Engine.Snapshot().Root().Slot(0)
	proseID := rootSlot.Child(0).ID()
	imgOnlyID := rootSlot.Child(1).ID()
	embedOnlyID := rootSlot.Child(2).ID()

	caretXAt := func(id doc.ID) float32 {
		r, ok := el.Editor.layout.caretBox(doc.CaretAt(doc.Pos{Node: id, Slot: 0, Offset: 0}), el.Editor.metrics)
		if !ok {
			t.Fatalf("no caretBox for %v", id)
		}
		return r.X
	}

	baseProse := caretXAt(proseID)
	baseImgOnly := caretXAt(imgOnlyID)
	baseEmbedOnly := caretXAt(embedOnlyID)

	el.ParagraphIndent = true
	tt.Frame()

	wantIndent := 2 * el.Editor.metrics.Body
	if got := caretXAt(proseID) - baseProse; abs32(got-wantIndent) > 1.0 {
		t.Fatalf("image+prose paragraph indent delta = %.2f, want %.2f (2em)", got, wantIndent)
	}
	if got := caretXAt(imgOnlyID) - baseImgOnly; abs32(got) > 0.5 {
		t.Fatalf("image-only paragraph should not indent, got delta %.2f", got)
	}
	if got := caretXAt(embedOnlyID) - baseEmbedOnly; abs32(got) > 0.5 {
		t.Fatalf("wiki-embed-only paragraph should not indent, got delta %.2f", got)
	}
}
