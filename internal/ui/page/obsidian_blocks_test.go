package page

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

type testResolver map[string]bool

func (r testResolver) Exists(target string) bool { return r[target] }

func buildObsidianTestPage(t *testing.T) *Element {
	t.Helper()
	obsidian.UseResolver(testResolver{"Warm Paper": true})
	t.Cleanup(func() { obsidian.UseResolver(nil) })

	prog, err := manifest.Compile(nil, true)
	if err != nil {
		t.Fatal(err)
	}
	intern := doc.NewInterner()
	empty := intern.Empty()
	hlMarks := empty.With(doc.Mark{Kind: profile.MarkHighlight})
	linkMarks := empty.With(profile.LinkMark("https://example.com", "Example"))
	resolvedWL := empty.With(profile.WikilinkMark("Warm Paper", ""))
	unresolvedWL := empty.With(profile.WikilinkMark("Unwritten Note", ""))

	fm := profile.NewFrontmatter(
		profile.FrontmatterYAML,
		"title: Warm Paper\ntags: [design, notes]",
		[]profile.FrontmatterProp{
			{Key: "title", Value: "Warm Paper"},
			{Key: "tags", Value: "design, notes"},
		},
	)
	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Read ", empty),
		doc.TextItem("amber", hlMarks),
		doc.TextItem(" + ", empty),
		doc.TextItem("link", linkMarks),
		doc.TextItem(" + ", empty),
		doc.TextItem("Warm Paper", resolvedWL),
		doc.TextItem(" + ", empty),
		doc.TextItem("Unwritten Note", unresolvedWL),
	))
	tipCallout := profile.NewCallout(
		profile.CalloutSpec{Tone: profile.CalloutTip, Title: "Tip", Foldable: true, Collapsed: false, RawType: "tip"},
		doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Callout body", empty))),
	)
	warnCallout := profile.NewCallout(
		profile.CalloutSpec{Tone: profile.CalloutWarn, Title: "Warning", Foldable: false, RawType: "warn"},
		doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Warn body", empty))),
	)
	disc := profile.NewDisclosure(
		profile.DisclosureSpec{Summary: "More details", Open: true},
		doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Disclosure body", empty))),
	)
	raw := profile.NewRawBlock("html", "<div class=\"note\">raw</div>")

	bare, err := doc.NewSnapshot(profile.Schema(), intern, doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 7)
	if err != nil {
		t.Fatal(err)
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: []*doc.Node{fm, para, tipCallout, warnCallout, disc, raw}}); err != nil {
		t.Fatal(err)
	}
	snap, err := tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	ed := NewEditor(engine.New(snap, prog, engine.Options{}), 1)
	el := NewElement(ed)
	el.Theme = theme.DefaultSettings().Semantic()
	el.Prose = theme.DefaultSettings().Prose()
	el.viewport.W, el.viewport.H = 900, 900
	el.relayout()
	return el
}

func TestObsidianThemeRolesAndHighlightAlpha(t *testing.T) {
	darkSet := theme.DefaultSettings()
	darkSet.Appearance = theme.Starfield
	lightSet := darkSet
	lightSet.Appearance = theme.Daybreak

	darkTheme := Theme(darkSet.Semantic())
	lightTheme := Theme(lightSet.Semantic())

	if !sameLayoutTheme(darkTheme, lightTheme) {
		t.Fatal("dark and light present themes must have identical layout flags")
	}

	hlDark := darkTheme.Resolve([]vocab.Group{present.GroupHighlight})
	hlLight := lightTheme.Resolve([]vocab.Group{present.GroupHighlight})
	if hlDark.Set&present.SetBackground == 0 || hlLight.Set&present.SetBackground == 0 {
		t.Fatal("MarkHighlight must set Background in both dark and light themes")
	}
	if hlDark.Set&present.SetColor == 0 || hlLight.Set&present.SetColor == 0 {
		t.Fatal("MarkHighlight must set dedicated Foreground Color in both dark and light themes")
	}
	if hlDark.Background == hlLight.Background {
		t.Fatal("MarkHighlight must have distinct dark and light backgrounds")
	}
	codeDark := darkTheme.Resolve([]vocab.Group{profile.GroupCodeMark})
	codeLight := lightTheme.Resolve([]vocab.Group{profile.GroupCodeMark})
	if codeDark.Set&present.SetColor == 0 || codeLight.Set&present.SetColor == 0 {
		t.Fatal("CodeMark must set dedicated Foreground Color in both dark and light themes")
	}
	if codeDark.Background == hlDark.Background || codeLight.Background == hlLight.Background {
		t.Fatal("CodeMark and MarkHighlight must have unmistakable distinct backgrounds")
	}

	linkSt := lightTheme.Resolve([]vocab.Group{present.GroupLink})
	wlSt := lightTheme.Resolve([]vocab.Group{present.GroupWikilink})
	unresSt := lightTheme.Resolve([]vocab.Group{present.GroupWikilink, obsidian.GroupWikilinkUnresolved})
	if linkSt.Line != present.LineLink || wlSt.Line != present.LineLink {
		t.Fatalf("expected LineLink underline for link (%v) and wikilink (%v)", linkSt.Line, wlSt.Line)
	}
	if unresSt.Line != present.LineDotted {
		t.Fatalf("expected LineDotted underline for unresolved wikilink, got %v", unresSt.Line)
	}
}

func TestObsidianBlocksRenderToggleAndPreserveThemeBlend(t *testing.T) {
	el := buildObsidianTestPage(t)
	tt := ui.NewTester(el.View, 900, 900)
	tt.Frame()

	pl := el.Editor.layout
	if pl == nil || len(pl.units) < 6 {
		t.Fatalf("expected at least 6 laid out units, got %d", len(pl.units))
	}

	// Move caret into the paragraph so frontmatter is at rest.
	paraID := pl.units[1].pres.Unit
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: 0})}, time.Unix(5, 0))
	tt.Frame()
	pl = el.Editor.layout

	// Verify frontmatter collapses at rest to 1-line summary (fmHeaderH), and toggling expands it.
	fmUnit := pl.units[0]
	if fmUnit.pres.Kind != profile.KindFrontmatter {
		t.Fatalf("unit 0 kind = %v, want KindFrontmatter", fmUnit.pres.Kind)
	}
	if fmUnit.h != fmHeaderH {
		t.Fatalf("collapsed frontmatter height = %.1f, want %.1f", fmUnit.h, fmHeaderH)
	}
	if got := frontmatterSummary(profile.FrontmatterPropsOf(fmUnit.pres.Node)); got != "2 properties · design, notes" {
		t.Fatalf("frontmatter summary = %q, want %q", got, "2 properties · design, notes")
	}
	// Click frontmatter header to expand the 2-column grid.
	el.expandedFM = map[doc.ID]bool{fmUnit.pres.Unit: true}
	tt.Frame()
	if expandedH := el.Editor.layout.units[0].h; expandedH <= fmHeaderH {
		t.Fatalf("expanded frontmatter height = %.1f, want > %.1f", expandedH, fmHeaderH)
	}
	// Collapse back so we can check callout/disclosure/raw.
	el.expandedFM[fmUnit.pres.Unit] = false
	tt.Frame()

	// Verify disclosure keeps prose alignment (u.x == 0) with chevron hanging in the left gutter.
	var discUnit, calloutUnit, calloutBodyUnit *unitLayout
	for _, u := range el.Editor.layout.units {
		switch {
		case u.pres.Kind == profile.KindDisclosure:
			discUnit = u
		case u.pres.Kind == profile.KindCallout && calloutUnit == nil:
			calloutUnit = u
		case u.pres.Callout > 0 && calloutBodyUnit == nil:
			calloutBodyUnit = u
		}
	}
	if discUnit == nil {
		t.Fatal("missing disclosure unit")
	}
	if discUnit.x != 0 {
		t.Fatalf("disclosure prose alignment shifted: u.x = %.1f, want 0 (chevron hangs in gutter)", discUnit.x)
	}
	if calloutUnit == nil || calloutBodyUnit == nil {
		t.Fatal("missing callout header or indented body unit")
	}
	if calloutBodyUnit.x != calloutBodyIndent {
		t.Fatalf("callout body indent = %.1f, want %.1f", calloutBodyUnit.x, calloutBodyIndent)
	}

	// Verify animated dark->light theme blend triggers ZERO relayouts on a page
	// containing highlight, links, wikilinks, callouts, disclosure, frontmatter, rawblock.
	darkSet := theme.DefaultSettings()
	darkSet.Appearance = theme.Starfield
	lightSet := darkSet
	lightSet.Appearance = theme.Daybreak
	fromTheme, toTheme := darkSet.Semantic(), lightSet.Semantic()
	el.Theme = fromTheme
	tt.Frame()

	initialRelayouts := el.Editor.relayouts
	for step := 1; step <= 6; step++ {
		frac := float32(step) / 6
		cur := fromTheme
		cur.Surface.Background = fromTheme.Surface.Background.Mix(toTheme.Surface.Background, frac)
		cur.Prose.Text = fromTheme.Prose.Text.Mix(toTheme.Prose.Text, frac)
		cur.Families[theme.Afterglow].Foreground = fromTheme.Families[theme.Afterglow].Foreground.Mix(toTheme.Families[theme.Afterglow].Foreground, frac)
		cur.Families[theme.Halo].Foreground = fromTheme.Families[theme.Halo].Foreground.Mix(toTheme.Families[theme.Halo].Foreground, frac)
		el.Theme = cur
		tt.Frame()
	}
	if el.Editor.relayouts != initialRelayouts {
		t.Fatalf("animated theme blend relaid out obsidian page: %d -> %d", initialRelayouts, el.Editor.relayouts)
	}

	// Verify foldable callout toggle collapses its child body unit.
	beforeUnits := len(el.Editor.layout.units)
	el.Editor.Do(obsidian.ToggleCallout{ID: calloutUnit.pres.Unit}, time.Unix(200, 0))
	tt.Frame()
	if afterUnits := len(el.Editor.layout.units); afterUnits != beforeUnits-1 {
		t.Fatalf("collapsing foldable callout changed unit count %d -> %d, want %d", beforeUnits, afterUnits, beforeUnits-1)
	}
}

func TestFrontmatterStartsCollapsedAndTransitionsEditMode(t *testing.T) {
	el := buildObsidianTestPage(t)
	tt := ui.NewTester(el.View, 900, 900)
	tt.Frame()

	// Freshly opened document starting with KindFrontmatter must render collapsed
	// at rest (h == fmHeaderH) even when the default caret sits at the top.
	fmUnit := el.Editor.layout.units[0]
	if fmUnit.pres.Kind != profile.KindFrontmatter {
		t.Fatalf("unit 0 kind = %v, want KindFrontmatter", fmUnit.pres.Kind)
	}
	if fmUnit.h != fmHeaderH {
		t.Fatalf("initial frontmatter height = %.1f, want %.1f (collapsed at rest)", fmUnit.h, fmHeaderH)
	}
	if fmUnit.obsidian == nil || fmUnit.obsidian.expanded || fmUnit.obsidian.editing {
		t.Fatalf("initial frontmatter state = %+v, want collapsed and not editing", fmUnit.obsidian)
	}
	if len(fmUnit.surfaces) == 0 || fmUnit.surfaces[0].shown {
		t.Fatal("initial frontmatter raw surface must stay hidden")
	}
	if el.caret.Shown() {
		t.Fatal("collapsed frontmatter must not show a block-sized text caret")
	}

	click := func(x, y float32, clicks int, at time.Time) {
		t.Helper()
		if !el.press(x, y, clicks, false, at) {
			t.Fatalf("press at (%.1f, %.1f) clicks=%d was not handled", x, y, clicks)
		}
		el.letGo(false, at)
		tt.Frame()
	}

	// Single-clicking the collapsed pill expands the 2-column property grid.
	click(fmUnit.x+20, fmUnit.y+fmHeaderH/2, 1, time.Unix(10, 0))
	fmUnit = el.Editor.layout.units[0]
	if !fmUnit.obsidian.expanded || fmUnit.obsidian.editing || fmUnit.h <= fmHeaderH || fmUnit.surfaces[0].shown {
		t.Fatalf("after header click: h=%.1f expanded=%v editing=%v shown=%v", fmUnit.h, fmUnit.obsidian.expanded, fmUnit.obsidian.editing, fmUnit.surfaces[0].shown)
	}

	// Clicking inside the expanded property card enters raw YAML edit mode.
	click(fmUnit.x+20, fmUnit.y+fmHeaderH+fmRowH/2, 1, time.Unix(20, 0))
	fmUnit = el.Editor.layout.units[0]
	if !fmUnit.obsidian.editing || !fmUnit.surfaces[0].shown {
		t.Fatalf("after body click: editing=%v shown=%v, want true/true", fmUnit.obsidian.editing, fmUnit.surfaces[0].shown)
	}

	// Leaving the frontmatter node exits raw edit mode cleanly.
	paraID := el.Editor.layout.units[1].pres.Unit
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: 0})}, time.Unix(30, 0))
	tt.Frame()
	fmUnit = el.Editor.layout.units[0]
	if fmUnit.obsidian.editing || fmUnit.surfaces[0].shown {
		t.Fatalf("after leaving frontmatter: editing=%v shown=%v, want false/false", fmUnit.obsidian.editing, fmUnit.surfaces[0].shown)
	}

	// Double-clicking the header enters raw YAML editing directly.
	click(fmUnit.x+20, fmUnit.y+fmHeaderH/2, 2, time.Unix(40, 0))
	fmUnit = el.Editor.layout.units[0]
	if !fmUnit.obsidian.editing || !fmUnit.surfaces[0].shown {
		t.Fatalf("after header double-click: editing=%v shown=%v, want true/true", fmUnit.obsidian.editing, fmUnit.surfaces[0].shown)
	}

	// Single-clicking the header while editing collapses back to the summary pill.
	click(fmUnit.x+20, fmUnit.y+fmHeaderH/2, 1, time.Unix(50, 0))
	fmUnit = el.Editor.layout.units[0]
	if fmUnit.obsidian.expanded || fmUnit.obsidian.editing || fmUnit.h != fmHeaderH {
		t.Fatalf("after collapsing from edit: h=%.1f expanded=%v editing=%v", fmUnit.h, fmUnit.obsidian.expanded, fmUnit.obsidian.editing)
	}

	// Pressing Enter while expanded (with caret on frontmatter) enters raw YAML editing.
	click(fmUnit.x+20, fmUnit.y+fmHeaderH/2, 1, time.Unix(60, 0))
	if !el.handle(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyEnter, Time: time.Unix(70, 0)}, ui.Services{}) {
		t.Fatal("Enter while expanded on frontmatter was not handled")
	}
	tt.Frame()
	fmUnit = el.Editor.layout.units[0]
	if !fmUnit.obsidian.editing || !fmUnit.surfaces[0].shown {
		t.Fatalf("after Enter while expanded: editing=%v shown=%v, want true/true", fmUnit.obsidian.editing, fmUnit.surfaces[0].shown)
	}
}

func TestObsidianGhostVisibilityFollowsCaretEntry(t *testing.T) {
	el := buildObsidianTestPage(t)
	tt := ui.NewTester(el.View, 900, 900)
	tt.Frame()

	paraID := el.Editor.layout.units[1].pres.Unit
	const plainText = "Read amber + link + Warm Paper + Unwritten Note"

	// Caret outside highlight and wikilink runs -> ==, [[, ]] have ZERO advance width.
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: 0})}, time.Unix(10, 0))
	tt.Frame()

	surf := el.Editor.layout.units[1].surfaces[0]
	if surf.text != plainText {
		t.Fatalf("unfocused shaped text = %q, want %q (no ghost width)", surf.text, plainText)
	}
	ghostCount := 0
	for _, sg := range surf.segs {
		if sg.kind == segGhost && hasGroup(sg.groups, notation.GroupCaretGhost) {
			ghostCount++
			if sg.text != "" || sg.u0 != sg.u1 || sg.segFace != nil {
				t.Fatalf("unfocused caret ghost took space: text=%q u=[%d,%d) face=%v", sg.text, sg.u0, sg.u1, sg.segFace)
			}
		}
	}
	if ghostCount != 6 {
		t.Fatalf("expected 6 collapsed caret ghosts (2 ==, 4 [[/]]), got %d", ghostCount)
	}
	// Verify zero horizontal gap at mark boundaries (caret before "amber" equals caret after "Read ").
	plainW, _ := surf.layout.Size()
	if got := surf.caretRect(surf.u16Of(len("Read "), 0)).X; got != surf.caretRect(surf.u16Of(len("Read "), 2)).X {
		t.Fatalf("unexpected ghost advance gap before highlight: stop0=%.2f stop2=%.2f", got, surf.caretRect(surf.u16Of(len("Read "), 2)).X)
	}

	// Moving caret within plain prose must NOT re-shape the surface.
	unfocusedLayout := surf.layout
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: 2})}, time.Unix(15, 0))
	tt.Frame()
	if el.Editor.layout.units[1].surfaces[0].layout != unfocusedLayout {
		t.Fatal("moving caret within plain prose unexpectedly re-shaped surface")
	}

	// Entering "amber" reveals == cleanly at 35% opacity while keeping [[/]] collapsed.
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: len("Read am")})}, time.Unix(20, 0))
	tt.Frame()
	surf = el.Editor.layout.units[1].surfaces[0]
	const wantHL = "Read ==amber== + link + Warm Paper + Unwritten Note"
	if surf.text != wantHL {
		t.Fatalf("focused highlight text = %q, want %q", surf.text, wantHL)
	}
	if hlW, _ := surf.layout.Size(); hlW <= plainW {
		t.Fatalf("revealed == ghosts should widen line: hlW=%.2f <= plainW=%.2f", hlW, plainW)
	}
	revealedHL := 0
	for _, sg := range surf.segs {
		if sg.kind != segGhost || !hasGroup(sg.groups, notation.GroupCaretGhost) {
			continue
		}
		if sg.text == "==" {
			revealedHL++
			if !el.caretInObsidianGhost(surf, sg) || sg.segFace == nil || sg.shaped == nil || sg.u1-sg.u0 != 2 {
				t.Fatalf("expected active '==' ghost to be shaped and visible: %+v", sg)
			}
			if op := el.Editor.theme.Resolve(sg.groups).Opacity; op != 0.35 {
				t.Fatalf("caret ghost opacity = %.2f, want 0.35", op)
			}
		} else if sg.text != "" || sg.u0 != sg.u1 {
			t.Fatalf("unfocused wikilink ghost should stay collapsed while in highlight: %+v", sg)
		}
	}
	if revealedHL != 2 {
		t.Fatalf("expected 2 revealed '==' ghosts, got %d", revealedHL)
	}

	// Entering "Warm Paper" reveals [[ and ]] at 35% opacity and collapses == back to zero width.
	wlOff := len("Read amber + link + Wa")
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.Pos{Node: paraID, Slot: 0, Offset: wlOff})}, time.Unix(30, 0))
	tt.Frame()
	surf = el.Editor.layout.units[1].surfaces[0]
	const wantWL = "Read amber + link + [[Warm Paper]] + Unwritten Note"
	if surf.text != wantWL {
		t.Fatalf("focused wikilink text = %q, want %q", surf.text, wantWL)
	}
	revealedWL := 0
	for _, sg := range surf.segs {
		if sg.kind != segGhost || !hasGroup(sg.groups, notation.GroupCaretGhost) {
			continue
		}
		if sg.text == "[[" || sg.text == "]]" {
			revealedWL++
			if !el.caretInObsidianGhost(surf, sg) || sg.segFace == nil || sg.shaped == nil || sg.u1-sg.u0 != 2 {
				t.Fatalf("expected active wikilink ghost to be shaped and visible: %+v", sg)
			}
		} else if sg.text != "" || sg.u0 != sg.u1 {
			t.Fatalf("unfocused ghost should stay collapsed while in wikilink: %+v", sg)
		}
	}
	if revealedWL != 2 {
		t.Fatalf("expected 2 revealed wikilink ghosts, got %d", revealedWL)
	}
}
