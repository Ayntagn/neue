package page

import (
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/egoist/mygo/ui"
)

type recordedTagClick struct {
	tag        string
	addToQuery bool
}

// centerOfSubstring returns the page-space center point of the first occurrence
// of sub inside surface s of unit u.
func centerOfSubstring(t *testing.T, u *unitLayout, s *surfaceLayout, sub string) ui.Point {
	t.Helper()
	idx := strings.Index(s.text, sub)
	if idx < 0 {
		t.Fatalf("substring %q not found in surface text %q", sub, s.text)
	}
	u0 := utf16Len(s.text[:idx])
	u1 := u0 + utf16Len(sub)
	rects := s.layout.SelectionRects(ui.TextInputRange{Start: u0, End: u1})
	if len(rects) == 0 {
		t.Fatalf("no selection rects for substring %q in %q", sub, s.text)
	}
	ox, oy := u.origin(s)
	r := rects[0]
	return ui.Point{X: ox + r.X + r.W/2, Y: oy + r.Y + r.H/2}
}

func TestInlineTagHitDetectionAndIgnoredForms(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	codeMark := empty.With(doc.Mark{Kind: profile.CodeMark})
	linkMark := empty.With(profile.LinkMark("#intro", ""))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("See #project/arch and （#架构/设计） and #2024/q4 not #123 not [sec](#intro) not ", empty),
		doc.TextItem("#in-code", codeMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("sec", linkMark),
	))
	sc := profile.Schema()
	codeBlock := doc.NewNode(
		profile.Code,
		sc.Canonical(profile.Code, doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text("md")})),
		doc.InlineSlot(doc.TextItem("#in-fence", empty)),
	)

	el := buildRound5Page(t, intern, false, para, codeBlock)
	tt := ui.NewTester(el.View, 820, 600)
	tt.Frame()

	pu := el.Editor.layout.units[0]
	ps := pu.surfaces[0]

	wantHits := []struct {
		sub string
		key string
	}{
		{"#project/arch", "project/arch"},
		{"#架构/设计", "架构/设计"},
		{"#2024/q4", "2024/q4"},
	}
	for _, tc := range wantHits {
		pt := centerOfSubstring(t, pu, ps, tc.sub)
		hit, ok := el.tagAt(pt.X, pt.Y)
		if !ok || hit == nil {
			t.Fatalf("tagAt(%q) missed at %+v", tc.sub, pt)
		}
		if hit.key != tc.key {
			t.Fatalf("tagAt(%q).key = %q, want %q", tc.sub, hit.key, tc.key)
		}
	}

	wantMisses := []string{"#123", "#intro", "#in-code"}
	for _, sub := range wantMisses {
		pt := centerOfSubstring(t, pu, ps, sub)
		if hit, ok := el.tagAt(pt.X, pt.Y); ok {
			t.Fatalf("tagAt(%q) unexpectedly matched %+v", sub, hit)
		}
	}

	// MarkLink("sec" -> "#intro") must resolve as a link, never as a tag.
	linkPt := centerOfSubstring(t, pu, ps, "and sec")
	// Shift onto "sec" specifically using the link segment.
	for _, sg := range ps.segs {
		if sg.text == "sec" {
			r := ps.layout.SelectionRects(ui.TextInputRange{Start: sg.u0, End: sg.u1})[0]
			ox, oy := pu.origin(ps)
			linkPt = ui.Point{X: ox + r.X + r.W/2, Y: oy + r.Y + r.H/2}
			break
		}
	}
	if hit, ok := el.tagAt(linkPt.X, linkPt.Y); ok {
		t.Fatalf("MarkLink target unexpectedly matched tagAt: %+v", hit)
	}
	if _, ok := el.linkAt(linkPt.X, linkPt.Y); !ok {
		t.Fatal("expected MarkLink('sec' -> '#intro') to match linkAt")
	}

	// Fenced code blocks must never produce inline tag hits.
	cu := el.Editor.layout.units[1]
	cs := cu.surfaces[0]
	fencePt := centerOfSubstring(t, cu, cs, "#in-fence")
	if hit, ok := el.tagAt(fencePt.X, fencePt.Y); ok {
		t.Fatalf("fenced code #in-fence unexpectedly matched tagAt: %+v", hit)
	}
}

func TestInlineTagClickCursorHoverAndLinkPrecedence(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	mdMark := empty.With(profile.LinkMark("https://example.com", ""))
	wlMark := empty.With(profile.WikilinkMark("Note", "#wikitag"))

	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Lead #Project/Arch and ", empty),
		doc.TextItem("#linktag", mdMark),
		doc.TextItem(" and ", empty),
		doc.TextItem("#wikitag", wlMark),
	))

	el := buildRound5Page(t, intern, false, para)
	var tagClicks []recordedTagClick
	var linkClicks []LinkClick
	el.OnTagClick = func(tag string, addToQuery bool) {
		tagClicks = append(tagClicks, recordedTagClick{tag: tag, addToQuery: addToQuery})
	}
	el.OnFollowLink = func(c LinkClick) {
		linkClicks = append(linkClicks, c)
	}

	tt := ui.NewTester(el.View, 820, 600)
	tt.Frame()

	pu := el.Editor.layout.units[0]
	ps := pu.surfaces[0]
	tagPt := centerOfSubstring(t, pu, ps, "#Project/Arch")
	mdPt := centerOfSubstring(t, pu, ps, "#linktag")
	wlPt := centerOfSubstring(t, pu, ps, "#wikitag")

	// Place caret at offset 0 so we can verify ⌘-click on a tag doesn't disturb it.
	slot := doc.SlotRef{Node: pu.pres.Unit, Slot: 0}
	initCaret := doc.CaretAt(doc.At(slot, 0))
	el.Editor.Glance(vocab.Input{Intent: vocab.Place{Stop: initCaret, Clicks: 1}, At: time.Unix(1, 0)})
	beforeSel := el.Editor.Selection()

	// Editor mode hover cursor: plain -> CursorText; Cmd -> CursorPointer.
	el.hoverMods = 0
	if cur, ok := el.cursorAt(tagPt.X, tagPt.Y); !ok || cur != ui.CursorText {
		t.Fatalf("plain hover over inline tag cursor = (%v, %v), want CursorText", cur, ok)
	}
	el.hoverMods = ui.Cmd
	if cur, ok := el.cursorAt(tagPt.X, tagPt.Y); !ok || cur != ui.CursorPointer {
		t.Fatalf("Cmd hover over inline tag cursor = (%v, %v), want CursorPointer", cur, ok)
	}

	clickAt := func(pt ui.Point, mods ui.Modifiers, at time.Time) {
		if !el.pressWithMods(pt.X, pt.Y, 1, mods, at) {
			t.Fatalf("pressWithMods(%+v, mods=%v) returned false", pt, mods)
		}
		el.letGo(false, at)
	}

	// Editor mode ⌘-click fires OnTagClick("project/arch", false) without moving caret.
	clickAt(tagPt, ui.Cmd, time.Unix(2, 0))
	if len(tagClicks) != 1 || tagClicks[0] != (recordedTagClick{tag: "project/arch", addToQuery: false}) {
		t.Fatalf("Cmd-click tagClicks = %+v, want [{project/arch false}]", tagClicks)
	}
	if gotSel := el.Editor.Selection(); gotSel != beforeSel {
		t.Fatalf("Cmd-click on inline tag disturbed selection: got %+v, want %+v", gotSel, beforeSel)
	}

	// Editor mode ⌘⌥-click fires OnTagClick("project/arch", true) without moving caret.
	clickAt(tagPt, ui.Cmd|ui.Alt, time.Unix(3, 0))
	if len(tagClicks) != 2 || tagClicks[1] != (recordedTagClick{tag: "project/arch", addToQuery: true}) {
		t.Fatalf("Cmd+Alt-click tagClicks = %+v, want addToQuery=true", tagClicks)
	}
	if gotSel := el.Editor.Selection(); gotSel != beforeSel {
		t.Fatalf("Cmd+Alt-click on inline tag disturbed selection: got %+v, want %+v", gotSel, beforeSel)
	}

	// Link precedence: ⌘-click on MarkLink("#linktag") and MarkWikilink("#wikitag")
	// MUST fire OnFollowLink and NEVER OnTagClick.
	clickAt(mdPt, ui.Cmd, time.Unix(4, 0))
	clickAt(wlPt, ui.Cmd, time.Unix(5, 0))
	if len(linkClicks) != 2 {
		t.Fatalf("expected 2 link follows, got %d (%+v)", len(linkClicks), linkClicks)
	}
	if len(tagClicks) != 2 {
		t.Fatalf("link clicks unexpectedly triggered OnTagClick: %+v", tagClicks)
	}

	// Plain click in editor mode places caret inside tag without firing OnTagClick.
	clickAt(tagPt, 0, time.Unix(6, 0))
	if len(tagClicks) != 2 {
		t.Fatalf("plain click in editor mode unexpectedly fired OnTagClick: %+v", tagClicks)
	}
	if el.Editor.Selection().Head.Pos.Offset == 0 {
		t.Fatal("plain click in editor mode should move caret into tag")
	}

	// ReadOnlyReader mode: plain hover shows CursorPointer, plain click and Option-click fire OnTagClick!
	el.ReadOnlyReader = true
	el.hoverMods = 0
	if cur, ok := el.cursorAt(tagPt.X, tagPt.Y); !ok || cur != ui.CursorPointer {
		t.Fatalf("ReadOnlyReader plain hover cursor = (%v, %v), want CursorPointer", cur, ok)
	}
	clickAt(tagPt, 0, time.Unix(7, 0))
	clickAt(tagPt, ui.Alt, time.Unix(8, 0))
	if len(tagClicks) != 4 {
		t.Fatalf("ReadOnlyReader tagClicks = %+v, want 4 clicks", tagClicks)
	}
	if tagClicks[2] != (recordedTagClick{tag: "project/arch", addToQuery: false}) {
		t.Fatalf("ReadOnlyReader plain click = %+v, want {project/arch false}", tagClicks[2])
	}
	if tagClicks[3] != (recordedTagClick{tag: "project/arch", addToQuery: true}) {
		t.Fatalf("ReadOnlyReader Option-click = %+v, want {project/arch true}", tagClicks[3])
	}
}

func TestProseTagDisabledWhenOnTagClickNil(t *testing.T) {
	intern := doc.NewInterner()
	empty := intern.Empty()
	para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(
		doc.TextItem("Web article with #hashtag inside prose", empty),
	))

	el := buildRound5Page(t, intern, false, para)
	el.ReadOnlyReader = true
	el.OnTagClick = nil

	tt := ui.NewTester(el.View, 820, 600)
	tt.Frame()

	pu := el.Editor.layout.units[0]
	ps := pu.surfaces[0]
	tagPt := centerOfSubstring(t, pu, ps, "#hashtag")

	// Pure geometric tagAt still finds the tag, but interactive affordances are disabled.
	if _, ok := el.tagAt(tagPt.X, tagPt.Y); !ok {
		t.Fatal("expected tagAt to locate #hashtag")
	}
	if el.shouldFollowInlineTag(0) || el.shouldFollowInlineTag(ui.Cmd) || el.shouldFollowInlineTag(ui.Alt) {
		t.Fatal("expected shouldFollowInlineTag == false when OnTagClick == nil")
	}

	el.hoverMods = 0
	if cur, ok := el.cursorAt(tagPt.X, tagPt.Y); ok && cur == ui.CursorPointer {
		t.Fatalf("ReadOnlyReader with OnTagClick==nil plain hover returned CursorPointer")
	}
	el.hoverMods = ui.Cmd
	if cur, ok := el.cursorAt(tagPt.X, tagPt.Y); ok && cur == ui.CursorPointer {
		t.Fatalf("ReadOnlyReader with OnTagClick==nil Cmd hover returned CursorPointer")
	}

	// Option-click must NOT be consumed as a tag click (returns false so Desk Option-drag works).
	if el.pressWithMods(tagPt.X, tagPt.Y, 1, ui.Alt, time.Unix(1, 0)) {
		t.Fatal("Option-click on #hashtag with OnTagClick==nil should not be consumed")
	}

	// Plain click places caret normally instead of being swallowed by a dead tag handler.
	slot := doc.SlotRef{Node: pu.pres.Unit, Slot: 0}
	el.Editor.Glance(vocab.Input{Intent: vocab.Place{Stop: doc.CaretAt(doc.At(slot, 0)), Clicks: 1}, At: time.Unix(2, 0)})
	if !el.pressWithMods(tagPt.X, tagPt.Y, 1, 0, time.Unix(3, 0)) {
		t.Fatal("plain click should start normal text selection gesture")
	}
	el.letGo(false, time.Unix(3, 0))
	if el.Editor.Selection().Head.Pos.Offset == 0 {
		t.Fatal("plain click on #hashtag with OnTagClick==nil should move caret into prose")
	}
}

func TestFrontmatterCardTagChipsClickAndUnindentedYAML(t *testing.T) {
	t.Run("YAML flow and expanded chips", func(t *testing.T) {
		intern := doc.NewInterner()
		empty := intern.Empty()
		fm := profile.NewFrontmatter(
			profile.FrontmatterYAML,
			"title: Spec\ntags: [#Project/Arch, 架构/设计, notes]",
			[]profile.FrontmatterProp{
				{Key: "title", Value: "Spec"},
				{Key: "tags", Value: "#Project/Arch, 架构/设计, notes"},
			},
		)
		para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Body", empty)))
		el := buildRound5Page(t, intern, true, fm, para)
		var clicks []recordedTagClick
		el.OnTagClick = func(tag string, addToQuery bool) {
			clicks = append(clicks, recordedTagClick{tag: tag, addToQuery: addToQuery})
		}

		tt := ui.NewTester(el.View, 820, 600)
		tt.Frame()

		fmUnit := el.Editor.layout.units[0]
		if fmUnit.h != fmHeaderH {
			t.Fatalf("collapsed frontmatter height = %.1f, want %.1f", fmUnit.h, fmHeaderH)
		}
		if len(fmUnit.obsidian.headerChips) != 3 {
			t.Fatalf("collapsed header chips = %d, want 3", len(fmUnit.obsidian.headerChips))
		}

		clickAt := func(x, y float32, mods ui.Modifiers, at time.Time) {
			t.Helper()
			if !el.pressWithMods(x, y, 1, mods, at) {
				t.Fatalf("pressWithMods(%.1f, %.1f, %v) returned false", x, y, mods)
			}
			el.letGo(false, at)
			tt.Frame()
		}

		// Collapsed header chip 0 (#Project/Arch): CursorPointer + plain click fires OnTagClick without expanding.
		c0 := fmUnit.obsidian.headerChips[0]
		c0x, c0y := fmUnit.x+c0.rect.X+c0.rect.W/2, fmUnit.y+c0.rect.Y+c0.rect.H/2
		if cur, ok := el.cursorAt(c0x, c0y); !ok || cur != ui.CursorPointer {
			t.Fatalf("header chip cursor = (%v, %v), want CursorPointer", cur, ok)
		}
		clickAt(c0x, c0y, 0, time.Unix(10, 0))
		if len(clicks) != 1 || clicks[0] != (recordedTagClick{tag: "project/arch", addToQuery: false}) {
			t.Fatalf("collapsed chip 0 click = %+v", clicks)
		}
		if el.Editor.layout.units[0].obsidian.expanded {
			t.Fatal("clicking collapsed header tag chip should not expand frontmatter")
		}

		// Collapsed header chip 1 (#架构/设计) with Option held -> addToQuery = true.
		c1 := el.Editor.layout.units[0].obsidian.headerChips[1]
		clickAt(fmUnit.x+c1.rect.X+c1.rect.W/2, fmUnit.y+c1.rect.Y+c1.rect.H/2, ui.Alt, time.Unix(11, 0))
		if len(clicks) != 2 || clicks[1] != (recordedTagClick{tag: "架构/设计", addToQuery: true}) {
			t.Fatalf("collapsed chip 1 Option-click = %+v", clicks)
		}

		// Clicking the header chevron/count expands the card.
		clickAt(fmUnit.x+20, fmUnit.y+fmHeaderH/2, 0, time.Unix(12, 0))
		fmUnit = el.Editor.layout.units[0]
		if !fmUnit.obsidian.expanded || fmUnit.obsidian.editing {
			t.Fatalf("expected expanded frontmatter, got %+v", fmUnit.obsidian)
		}
		if len(fmUnit.obsidian.rows) != 2 || len(fmUnit.obsidian.rows[1].chips) != 3 {
			t.Fatalf("expanded tags row chips = %d, want 3", len(fmUnit.obsidian.rows[1].chips))
		}

		// Clicking expanded row chips fires OnTagClick without entering raw edit mode.
		r0 := fmUnit.obsidian.rows[1].chips[0]
		clickAt(fmUnit.x+r0.rect.X+r0.rect.W/2, fmUnit.y+r0.rect.Y+r0.rect.H/2, 0, time.Unix(13, 0))
		r2 := el.Editor.layout.units[0].obsidian.rows[1].chips[2]
		clickAt(fmUnit.x+r2.rect.X+r2.rect.W/2, fmUnit.y+r2.rect.Y+r2.rect.H/2, ui.Alt, time.Unix(14, 0))
		if len(clicks) != 4 {
			t.Fatalf("expanded chip clicks = %+v, want 4 total", clicks)
		}
		if clicks[2] != (recordedTagClick{tag: "project/arch", addToQuery: false}) ||
			clicks[3] != (recordedTagClick{tag: "notes", addToQuery: true}) {
			t.Fatalf("expanded chip clicks[2:4] = %+v", clicks[2:4])
		}
		if el.Editor.layout.units[0].obsidian.editing {
			t.Fatal("clicking expanded tag chip must not enter raw YAML edit mode")
		}

		// Clicking the non-chip title row still enters raw YAML edit mode.
		clickAt(fmUnit.x+20, fmUnit.y+fmHeaderH+fmRowH/2, 0, time.Unix(15, 0))
		if !el.Editor.layout.units[0].obsidian.editing {
			t.Fatal("clicking non-chip row should enter raw YAML edit mode")
		}
	})

	t.Run("Unindented YAML list fallback", func(t *testing.T) {
		intern := doc.NewInterner()
		empty := intern.Empty()
		// Even if props has Value == "" for unindented YAML list items, frontmatter
		// chip extraction recovers individual clickable pills from raw frontmatter text.
		fm := profile.NewFrontmatter(
			profile.FrontmatterYAML,
			"title: Unindented\ntags:\n- #project/arch\n- #2024/q4",
			[]profile.FrontmatterProp{
				{Key: "title", Value: "Unindented"},
				{Key: "tags", Value: ""},
			},
		)
		para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Body", empty)))
		el := buildRound5Page(t, intern, true, fm, para)
		var clicks []recordedTagClick
		el.OnTagClick = func(tag string, addToQuery bool) {
			clicks = append(clicks, recordedTagClick{tag: tag, addToQuery: addToQuery})
		}

		tt := ui.NewTester(el.View, 820, 600)
		tt.Frame()

		fmUnit := el.Editor.layout.units[0]
		el.expandedFM = map[doc.ID]bool{fmUnit.pres.Unit: true}
		tt.Frame()
		fmUnit = el.Editor.layout.units[0]

		if len(fmUnit.obsidian.rows) != 2 || len(fmUnit.obsidian.rows[1].chips) != 2 {
			t.Fatalf("unindented YAML chips = %d, want 2", len(fmUnit.obsidian.rows[1].chips))
		}
		c0 := fmUnit.obsidian.rows[1].chips[0]
		c1 := fmUnit.obsidian.rows[1].chips[1]
		if c0.key != "project/arch" || c1.key != "2024/q4" {
			t.Fatalf("unindented YAML keys = [%q, %q], want [project/arch, 2024/q4]", c0.key, c1.key)
		}

		el.pressWithMods(fmUnit.x+c0.rect.X+c0.rect.W/2, fmUnit.y+c0.rect.Y+c0.rect.H/2, 1, 0, time.Unix(20, 0))
		el.letGo(false, time.Unix(20, 0))
		el.pressWithMods(fmUnit.x+c1.rect.X+c1.rect.W/2, fmUnit.y+c1.rect.Y+c1.rect.H/2, 1, ui.Alt, time.Unix(21, 0))
		el.letGo(false, time.Unix(21, 0))

		if len(clicks) != 2 ||
			clicks[0] != (recordedTagClick{tag: "project/arch", addToQuery: false}) ||
			clicks[1] != (recordedTagClick{tag: "2024/q4", addToQuery: true}) {
			t.Fatalf("unindented YAML clicks = %+v", clicks)
		}
	})

	t.Run("TOML frontmatter tag chips", func(t *testing.T) {
		intern := doc.NewInterner()
		empty := intern.Empty()
		fm := profile.NewFrontmatter(
			profile.FrontmatterTOML,
			"title = \"TOML\"\ntags = [\"#Project/Arch\", \"notes\"]",
			[]profile.FrontmatterProp{
				{Key: "title", Value: "TOML"},
				{Key: "tags", Value: "#Project/Arch, notes"},
			},
		)
		para := doc.NewNode(profile.Paragraph, doc.Attrs{}, doc.InlineSlot(doc.TextItem("Body", empty)))
		el := buildRound5Page(t, intern, true, fm, para)
		var clicks []recordedTagClick
		el.OnTagClick = func(tag string, addToQuery bool) {
			clicks = append(clicks, recordedTagClick{tag: tag, addToQuery: addToQuery})
		}

		tt := ui.NewTester(el.View, 820, 600)
		tt.Frame()

		fmUnit := el.Editor.layout.units[0]
		if len(fmUnit.obsidian.headerChips) != 2 {
			t.Fatalf("TOML header chips = %d, want 2", len(fmUnit.obsidian.headerChips))
		}
		c0 := fmUnit.obsidian.headerChips[0]
		el.pressWithMods(fmUnit.x+c0.rect.X+c0.rect.W/2, fmUnit.y+c0.rect.Y+c0.rect.H/2, 1, 0, time.Unix(30, 0))
		el.letGo(false, time.Unix(30, 0))
		if len(clicks) != 1 || clicks[0] != (recordedTagClick{tag: "project/arch", addToQuery: false}) {
			t.Fatalf("TOML chip click = %+v", clicks)
		}
	})
}
