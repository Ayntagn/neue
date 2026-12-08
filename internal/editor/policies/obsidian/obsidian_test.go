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
