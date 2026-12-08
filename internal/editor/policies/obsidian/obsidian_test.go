package obsidian

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/markdown"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/pairs"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

type harness struct {
	t   *testing.T
	e   *engine.Engine
	now time.Time
}

func newHarness(t *testing.T, values policy.Values) *harness {
	t.Helper()
	prog, err := policy.Compile(policy.Manifest{
		Profile: profile.Profile,
		Enabled: []*policy.Policy{
			core.Policy,
			notation.Policy,
			markdown.Policy,
			Policy,
			pairs.Policy,
			navigation.Policy,
		},
		Resolve: []policy.Order{
			policy.Over(Policy, markdown.Policy, vocab.IntentBreak),
			policy.RunsBefore(markdown.Policy, Policy, policy.PhaseStructure),
		},
		Strict: true,
	}, values)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := profile.EmptyPage(1, 99, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(snap, prog, engine.Options{Trace: true})
	e.OpenView(1)
	return &harness{t: t, e: e, now: time.Unix(1000, 0)}
}

func (h *harness) do(in vocab.Input) *engine.Published {
	h.t.Helper()
	h.now = h.now.Add(100 * time.Millisecond)
	in.At = h.now
	pub, err := h.e.Do(1, in)
	if err != nil {
		h.t.Fatal(err)
	}
	return pub
}

func (h *harness) typeText(s string) {
	h.t.Helper()
	for _, r := range s {
		h.do(vocab.Input{Intent: vocab.Type{Text: string(r)}})
	}
}

func (h *harness) enter() {
	h.t.Helper()
	h.do(vocab.Input{Intent: vocab.Break{}})
}

func (h *harness) firstPara() *doc.Node {
	return h.e.Snapshot().Root().Slot(0).Children()[0]
}

type mapResolver map[string]bool

func (m mapResolver) Exists(target string) bool { return m[target] }

func TestHighlightLiveTypingAndGhosts(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("warm ==amber== glow")
	para := h.firstPara()
	in := para.Slot(0).Content()
	if got := in.Text(); got != "warm amber glow" {
		t.Fatalf("text = %q, want %q", got, "warm amber glow")
	}
	it, _, ok := in.ItemAt(len("warm "))
	if !ok || !it.Marks.Has(profile.MarkHighlight) {
		t.Fatalf("expected MarkHighlight on 'amber', got marks=%v", it.Marks)
	}
	// Verify presentation carries ghost == signs around the highlighted run.
	pres := h.e.Present(1, []doc.ID{para.ID()})[0]
	if pres == nil || len(pres.Surfaces) == 0 {
		t.Fatal("missing presentation")
	}
	var ghosts []string
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind == present.GhostItem && string(it.Spelling) == "==" {
			ghosts = append(ghosts, string(it.Spelling))
		}
	}
	if len(ghosts) != 2 {
		t.Fatalf("expected 2 '==' ghosts around MarkHighlight, got %v", ghosts)
	}
}

func TestWikilinkSimpleAliasAndUnresolvedResolver(t *testing.T) {
	UseResolver(mapResolver{"Existing Note": true})
	t.Cleanup(func() { UseResolver(nil) })

	for _, pairsOn := range []bool{true, false} {
		name := "pairs=on"
		if !pairsOn {
			name = "pairs=off"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h.typeText("See [[Existing Note]] and [[Missing|custom alias]]!")
			para := h.firstPara()
			in := para.Slot(0).Content()
			want := "See Existing Note and custom alias!"
			if got := in.Text(); got != want {
				t.Fatalf("text = %q, want %q", got, want)
			}
			it1, _, _ := in.ItemAt(len("See "))
			m1, ok1 := it1.Marks.Get(profile.MarkWikilink)
			if !ok1 {
				t.Fatal("expected MarkWikilink on Existing Note")
			}
			if got := profile.WikilinkTarget(m1); got != "Existing Note" {
				t.Fatalf("first target = %q, want Existing Note", got)
			}
			it2, _, _ := in.ItemAt(len("See Existing Note and "))
			m2, ok2 := it2.Marks.Get(profile.MarkWikilink)
			if !ok2 {
				t.Fatal("expected MarkWikilink on custom alias")
			}
			if got := profile.WikilinkTarget(m2); got != "Missing" {
				t.Fatalf("second target = %q, want Missing", got)
			}
			if got := profile.WikilinkAlias(m2); got != "custom alias" {
				t.Fatalf("second alias = %q, want custom alias", got)
			}
			// Check that unresolved wikilink emits GroupWikilinkUnresolved decoration while resolved does not.
			pres := h.e.Present(1, []doc.ID{para.ID()})[0]
			unresolvedCount := 0
			for _, it := range pres.Surfaces[0].Flow.Items {
				if it.Kind == present.TextRun {
					for _, g := range it.Groups {
						if g == GroupWikilinkUnresolved {
							unresolvedCount++
						}
					}
				}
			}
			if unresolvedCount != 1 {
				t.Fatalf("expected 1 GroupWikilinkUnresolved style span, got %d", unresolvedCount)
			}
		})
	}
}

func TestMarkdownLinkLiveTyping(t *testing.T) {
	for _, pairsOn := range []bool{true, false} {
		h := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
		h.typeText(`Visit [Incipit](https://example.com "Home") now`)
		para := h.firstPara()
		in := para.Slot(0).Content()
		if got := in.Text(); got != "Visit Incipit now" {
			t.Fatalf("pairs=%v text = %q, want %q", pairsOn, got, "Visit Incipit now")
		}
		it, _, _ := in.ItemAt(len("Visit "))
		lm, ok := it.Marks.Get(profile.MarkLink)
		if !ok {
			t.Fatalf("pairs=%v expected MarkLink", pairsOn)
		}
		if got := profile.LinkTarget(lm); got != "https://example.com" {
			t.Fatalf("href = %q, want https://example.com", got)
		}
		if got := profile.LinkTitle(lm); got != "Home" {
			t.Fatalf("title = %q, want Home", got)
		}
	}
}

func TestMarkdownLinkBalancedParensSpacesEmptyLabelAndInnerMarks(t *testing.T) {
	for _, pairsOn := range []bool{true, false} {
		name := "pairs=on"
		if !pairsOn {
			name = "pairs=off"
		}
		t.Run(name, func(t *testing.T) {
			// 1. Balanced parentheses in URL (Wikipedia style + nested depth 3).
			h := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h.typeText(`Read [Go](https://en.wikipedia.org/wiki/Go_(programming_language)) and [Nest](https://ex.com/a(b(c(d))))!`)
			in := h.firstPara().Slot(0).Content()
			if got, want := in.Text(), "Read Go and Nest!"; got != want {
				t.Fatalf("balanced parens text = %q, want %q", got, want)
			}
			it1, _, _ := in.ItemAt(len("Read "))
			lm1, ok1 := it1.Marks.Get(profile.MarkLink)
			if !ok1 || profile.LinkTarget(lm1) != "https://en.wikipedia.org/wiki/Go_(programming_language)" {
				t.Fatalf("wiki link = %+v ok=%v", lm1, ok1)
			}
			it2, _, _ := in.ItemAt(len("Read Go and "))
			lm2, ok2 := it2.Marks.Get(profile.MarkLink)
			if !ok2 || profile.LinkTarget(lm2) != "https://ex.com/a(b(c(d)))" {
				t.Fatalf("nested parens link = %+v ok=%v", lm2, ok2)
			}

			// 2. Angle-bracketed path with spaces + all 3 title forms ("...", '...', (...)).
			h2 := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h2.typeText(`[Doc](<my notes/a b.md> "My Doc") [S](https://s.dev 'Single') [P](https://p.dev (Paren))`)
			in2 := h2.firstPara().Slot(0).Content()
			if got, want := in2.Text(), "Doc S P"; got != want {
				t.Fatalf("dest+titles text = %q, want %q", got, want)
			}
			type wantLink struct {
				off           int
				target, title string
			}
			for _, wl := range []wantLink{
				{0, "my notes/a b.md", "My Doc"},
				{4, "https://s.dev", "Single"},
				{6, "https://p.dev", "Paren"},
			} {
				it, _, _ := in2.ItemAt(wl.off)
				lm, ok := it.Marks.Get(profile.MarkLink)
				if !ok || profile.LinkTarget(lm) != wl.target || profile.LinkTitle(lm) != wl.title {
					t.Fatalf("off=%d got target=%q title=%q ok=%v, want %q %q",
						wl.off, profile.LinkTarget(lm), profile.LinkTitle(lm), ok, wl.target, wl.title)
				}
			}

			// 3. Empty label `[](url)` falls back to displaying url, and escaped brackets `\[` `\]` unescape.
			h3 := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h3.typeText(`[](https://go.dev) and [arr\[0\]](https://pkg.go.dev)`)
			in3 := h3.firstPara().Slot(0).Content()
			if got, want := in3.Text(), "https://go.dev and arr[0]"; got != want {
				t.Fatalf("empty/escaped text = %q, want %q", got, want)
			}
			itEmpty, _, _ := in3.ItemAt(0)
			if lm, ok := itEmpty.Marks.Get(profile.MarkLink); !ok || profile.LinkTarget(lm) != "https://go.dev" {
				t.Fatalf("empty label link = %+v ok=%v", lm, ok)
			}
			itEsc, _, _ := in3.ItemAt(len("https://go.dev and "))
			if lm, ok := itEsc.Marks.Get(profile.MarkLink); !ok || profile.LinkTarget(lm) != "https://pkg.go.dev" {
				t.Fatalf("escaped brackets link = %+v ok=%v", lm, ok)
			}

			// 4. Inner inline marks (bold, italic, inline code) inside typed label are preserved!
			h4 := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h4.typeText("[**bold** and *em*](https://go.dev) plus [`fmt.Println`](https://pkg.go.dev/fmt)")
			in4 := h4.firstPara().Slot(0).Content()
			if got, want := in4.Text(), "bold and em plus fmt.Println"; got != want {
				t.Fatalf("inner marks text = %q, want %q", got, want)
			}
			itBold, _, _ := in4.ItemAt(0)
			if !itBold.Marks.Has(profile.Strong) || !itBold.Marks.Has(profile.MarkLink) {
				t.Fatalf("expected Strong+MarkLink on 'bold', got %v", itBold.Marks)
			}
			itEm, _, _ := in4.ItemAt(len("bold and "))
			if !itEm.Marks.Has(profile.Emphasis) || !itEm.Marks.Has(profile.MarkLink) {
				t.Fatalf("expected Emphasis+MarkLink on 'em', got %v", itEm.Marks)
			}
			itCode, _, _ := in4.ItemAt(len("bold and em plus "))
			if !itCode.Marks.Has(profile.CodeMark) || !itCode.Marks.Has(profile.MarkLink) {
				t.Fatalf("expected CodeMark+MarkLink on 'fmt.Println', got %v", itCode.Marks)
			}
			lmCode, _ := itCode.Marks.Get(profile.MarkLink)
			if profile.LinkTarget(lmCode) != "https://pkg.go.dev/fmt" {
				t.Fatalf("code link target = %q", profile.LinkTarget(lmCode))
			}

			// 5. Live autolinks <https://...>, <http://...>, <mailto:...> on typing '>'.
			h5 := newHarness(t, policy.Values{policy.EnabledKey("pairs"): pairsOn})
			h5.typeText("Go <https://go.dev>, web <http://example.com/a>, mail <mailto:hi@example.com>, and [Wrapped](<https://go.dev/doc>)")
			in5 := h5.firstPara().Slot(0).Content()
			want5 := "Go https://go.dev, web http://example.com/a, mail mailto:hi@example.com, and Wrapped"
			if got := in5.Text(); got != want5 {
				t.Fatalf("autolinks text = %q, want %q", got, want5)
			}
			for _, tc := range []struct {
				off    int
				target string
				style  string
			}{
				{len("Go "), "https://go.dev", profile.LinkStyleAuto},
				{len("Go https://go.dev, web "), "http://example.com/a", profile.LinkStyleAuto},
				{len("Go https://go.dev, web http://example.com/a, mail "), "mailto:hi@example.com", profile.LinkStyleAuto},
				{len("Go https://go.dev, web http://example.com/a, mail mailto:hi@example.com, and "), "https://go.dev/doc", profile.LinkStyleInline},
			} {
				it, _, _ := in5.ItemAt(tc.off)
				lm, ok := it.Marks.Get(profile.MarkLink)
				if !ok || profile.LinkTarget(lm) != tc.target || profile.LinkStyle(lm) != tc.style {
					t.Fatalf("off=%d got target=%q style=%q ok=%v, want %q %q",
						tc.off, profile.LinkTarget(lm), profile.LinkStyle(lm), ok, tc.target, tc.style)
				}
			}
		})
	}
}

func TestCalloutTonesAndFolding(t *testing.T) {
	cases := []struct {
		input    string
		wantTone profile.CalloutTone
		wantFold bool
		wantCol  bool
		wantTit  string
	}{
		{"> [!tip]", profile.CalloutTip, false, false, ""},
		{"> [!note] Overview", profile.CalloutNote, false, false, "Overview"},
		{"> [!warn]+ Careful", profile.CalloutWarn, true, false, "Careful"},
		{"> [!danger]- Critical", profile.CalloutDanger, true, true, "Critical"},
	}
	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			h := newHarness(t, nil)
			h.typeText(tc.input)
			h.enter()
			root := h.e.Snapshot().Root()
			if len(root.Slot(0).Children()) == 0 {
				t.Fatal("empty root")
			}
			n := root.Slot(0).Children()[0]
			if n.Kind() != profile.KindCallout {
				t.Fatalf("kind = %v, want KindCallout", n.Kind())
			}
			spec := profile.CalloutOf(n)
			if spec.Tone != tc.wantTone || spec.Foldable != tc.wantFold || spec.Collapsed != tc.wantCol || spec.Title != tc.wantTit {
				t.Fatalf("spec = %+v, want tone=%v fold=%v col=%v title=%q", spec, tc.wantTone, tc.wantFold, tc.wantCol, tc.wantTit)
			}
			if tc.wantFold {
				h.do(vocab.Input{Intent: ToggleCallout{ID: n.ID()}})
				n2, _ := h.e.Snapshot().Node(n.ID())
				if profile.CalloutOf(n2).Collapsed == tc.wantCol {
					t.Fatalf("ToggleCallout did not flip Collapsed from %v", tc.wantCol)
				}
			}
		})
	}
}

func TestDisclosureTriggerAndToggleCommand(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("<details>")
	h.enter()
	h.typeText("Hidden notes")
	root := h.e.Snapshot().Root()
	disc := root.Slot(0).Children()[0]
	if disc.Kind() != profile.KindDisclosure {
		t.Fatalf("kind = %v, want KindDisclosure", disc.Kind())
	}
	if !profile.DisclosureOf(disc).Open {
		t.Fatal("newly created disclosure should start open")
	}
	body := disc.Slot(0).Children()[0]
	if got := body.Slot(0).Content().Text(); got != "Hidden notes" {
		t.Fatalf("body text = %q, want %q", got, "Hidden notes")
	}
	// Toggle closed via command.
	h.do(vocab.Input{Intent: vocab.Command{ID: "obsidian.toggleDisclosure"}})
	disc, _ = h.e.Snapshot().Node(disc.ID())
	if profile.DisclosureOf(disc).Open {
		t.Fatal("expected disclosure closed after toggle command")
	}
	// Presentation hides children when closed.
	units := h.e.Units(1)
	if len(units) != 1 || units[0].ID != disc.ID() {
		t.Fatalf("expected 1 unit when disclosure closed, got %d", len(units))
	}
	// ToggleDisclosure on a plain paragraph wraps it into a KindDisclosure.
	h2 := newHarness(t, nil)
	h2.typeText("Wrap me")
	h2.do(vocab.Input{Intent: vocab.Command{ID: "obsidian.toggleDisclosure"}})
	wrapped := h2.e.Snapshot().Root().Slot(0).Children()[0]
	if wrapped.Kind() != profile.KindDisclosure {
		t.Fatalf("expected paragraph wrapped into KindDisclosure, got %v", wrapped.Kind())
	}
}

func TestFrontmatterLineOneAndLivePropsSync(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("---")
	h.enter()
	root := h.e.Snapshot().Root()
	fm := root.Slot(0).Children()[0]
	if fm.Kind() != profile.KindFrontmatter {
		t.Fatalf("line 1 --- + Enter kind = %v, want KindFrontmatter", fm.Kind())
	}
	h.typeText("title: Warm Paper")
	h.enter()
	h.typeText("tags: [design, notes]")
	fm, _ = h.e.Snapshot().Node(fm.ID())
	props := profile.FrontmatterPropsOf(fm)
	if len(props) != 2 {
		t.Fatalf("props = %+v, want 2", props)
	}
	if props[0].Key != "title" || props[0].Value != "Warm Paper" {
		t.Fatalf("prop[0] = %+v", props[0])
	}
	if props[1].Key != "tags" || props[1].Value != "design, notes" {
		t.Fatalf("prop[1] = %+v", props[1])
	}

	// Verify --- on line 2 stays a Divider (markdown policy).
	h2 := newHarness(t, nil)
	h2.typeText("First paragraph")
	h2.enter()
	h2.typeText("---")
	h2.enter()
	children := h2.e.Snapshot().Root().Slot(0).Children()
	if len(children) < 2 || children[1].Kind() != profile.Divider {
		t.Fatalf("line 2 --- kind = %v, want Divider", children[1].Kind())
	}
	// Sanity-check present.GroupFrontmatter is wired.
	if pres := h.e.Present(1, []doc.ID{fm.ID()})[0]; pres == nil || pres.Group != present.GroupFrontmatter {
		t.Fatalf("frontmatter presentation group = %v, want %v", pres.Group, present.GroupFrontmatter)
	}
}
