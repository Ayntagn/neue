package rollback

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/deletion"
	"github.com/caelyreth/incipit/internal/editor/policies/formulas"
	"github.com/caelyreth/incipit/internal/editor/policies/latexsuite"
	"github.com/caelyreth/incipit/internal/editor/policies/markdown"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/policies/pairs"
	"github.com/caelyreth/incipit/internal/editor/policies/typography"
	"github.com/caelyreth/incipit/internal/editor/policy"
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
			obsidian.Policy,
			formulas.Policy,
			latexsuite.Policy,
			pairs.Policy,
			typography.Policy,
			Policy,
			deletion.Policy,
			navigation.Policy,
		},
		Resolve: []policy.Order{
			policy.Over(obsidian.Policy, markdown.Policy, vocab.IntentBreak),
			policy.Over(latexsuite.Policy, navigation.Policy, vocab.IntentType),
			policy.Over(deletion.Policy, navigation.Policy, vocab.IntentDelete),
			policy.RunsBefore(markdown.Policy, obsidian.Policy, policy.PhaseStructure),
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

func (h *harness) do(in vocab.Input) {
	h.t.Helper()
	h.now = h.now.Add(100 * time.Millisecond)
	in.At = h.now
	if _, err := h.e.Do(1, in); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) typeText(s string) {
	h.t.Helper()
	for _, r := range s {
		h.do(vocab.Input{Intent: vocab.Type{Text: string(r)}})
	}
}

func (h *harness) backspace() {
	h.t.Helper()
	h.do(vocab.Input{Intent: vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward}})
}

func (h *harness) paraText() string {
	return h.e.Snapshot().Root().Slot(0).Children()[0].Slot(0).Content().Text()
}

func TestOneBackspaceRollbackForInlineTransforms(t *testing.T) {
	cases := []struct {
		name      string
		typed     string
		wantAfter string
		wantBack  string
	}{
		{"bold", "**bold**", "bold", "**bold**"},
		{"italic", "*italic*", "italic", "*italic*"},
		{"code", "`code`", "code", "`code`"},
		{"highlight", "==amber==", "amber", "==amber=="},
		{"wikilink", "[[Note]]", "Note", "[[Note]]"},
		{"wikilink-alias", "[[Note|Alias]]", "Alias", "[[Note|Alias]]"},
		{"link", "[Arc](https://a.test)", "Arc", "[Arc](https://a.test)"},
		{"em-dash", "a--", "a—", "a--"},
		{"ellipsis", "wait...", "wait…", "wait..."},
		{"smart-quote", "it's", "it’s", "it's"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			h.typeText(tc.typed)
			if got := h.paraText(); got != tc.wantAfter {
				t.Fatalf("after typing %q: text = %q, want %q", tc.typed, got, tc.wantAfter)
			}
			h.backspace()
			if got := h.paraText(); got != tc.wantBack {
				t.Fatalf("after 1 Backspace: text = %q, want %q", got, tc.wantBack)
			}
		})
	}
}

func TestOneBackspaceRollbackForMathShortcuts(t *testing.T) {
	// Prose mk -> Formula, then 1 Backspace restores literal "mk".
	h := newHarness(t, nil)
	h.typeText("let mk")
	if h.paraText() != "let " {
		t.Fatalf("expected formula inserted, prose=%q", h.paraText())
	}
	h.backspace()
	if got := h.paraText(); got != "let mk" {
		t.Fatalf("after 1 Backspace on mk: prose = %q, want %q", got, "let mk")
	}

	// Inside formula, sr -> ^{2}, 1 Backspace restores literal "xsr".
	h2 := newHarness(t, nil)
	h2.typeText("mkxsr")
	var formulaText = func() string {
		var txt string
		h2.e.Snapshot().Root().Slot(0).Children()[0].Slot(0).Content().Nodes(func(_ int, n *doc.Node) bool {
			if n.Kind() == profile.Formula {
				txt = n.Slot(0).Content().Text()
				return false
			}
			return true
		})
		return txt
	}
	if got := formulaText(); got != "x^{2}" {
		t.Fatalf("before rollback formula = %q, want x^{2}", got)
	}
	h2.backspace()
	if got := formulaText(); got != "xsr" {
		t.Fatalf("after 1 Backspace formula = %q, want xsr", got)
	}
}

func TestRollbackExpiresAfterNextIntentAndIsPerEngine(t *testing.T) {
	h1 := newHarness(t, nil)
	h2 := newHarness(t, nil)

	// Arm rollback in h1, type normally in h2, then verify h1 is unaffected and h2 does normal Backspace.
	h1.typeText("==hi==")
	h2.typeText("plain")
	h2.backspace()
	if got := h2.paraText(); got != "plai" {
		t.Fatalf("h2 text = %q, want %q", got, "plai")
	}
	// h1's armed rollback still works independently (per-engine annotation, zero shared global state).
	h1.backspace()
	if got := h1.paraText(); got != "==hi==" {
		t.Fatalf("h1 rollback text = %q, want %q", got, "==hi==")
	}

	// Intervening intent clears the armed rollback.
	h3 := newHarness(t, nil)
	h3.typeText("==hi== ")
	h3.backspace()
	if got := h3.paraText(); got != "hi" {
		t.Fatalf("after intervening space + Backspace: text = %q, want %q", got, "hi")
	}
}

func TestOneBackspaceRollbackForCodeFenceAndRichLatexSnippets(t *testing.T) {
	// Typing ``` converts to Code; 1 Backspace restores literal "```" paragraph.
	h := newHarness(t, nil)
	h.typeText("```")
	if b := h.e.Snapshot().Root().Slot(0).Child(0); b.Kind() != profile.Code {
		t.Fatalf("after ```: kind = %v, want Code", b.Kind())
	}
	h.backspace()
	if b := h.e.Snapshot().Root().Slot(0).Child(0); b.Kind() != profile.Paragraph {
		t.Fatalf("after ``` + Backspace: kind = %v, want Paragraph", b.Kind())
	}
	if got := h.paraText(); got != "```" {
		t.Fatalf("after ``` + Backspace: text = %q, want %q", got, "```")
	}

	// Typing ~~~ converts to Code; 1 Backspace restores literal "~~~" paragraph.
	hTilde := newHarness(t, nil)
	hTilde.typeText("~~~")
	if b := hTilde.e.Snapshot().Root().Slot(0).Child(0); b.Kind() != profile.Code {
		t.Fatalf("after ~~~: kind = %v, want Code", b.Kind())
	}
	hTilde.backspace()
	if got := hTilde.paraText(); got != "~~~" {
		t.Fatalf("after ~~~ + Backspace: text = %q, want %q", got, "~~~")
	}

	// Auto snippet with pre-selected default placeholder (dint -> \int_{a}^{b} ...):
	// 1 Backspace restores literal "dint".
	hDint := newHarness(t, nil)
	hDint.typeText("dm")
	hDint.typeText("dint")
	mathBlock := func(hh *harness) string {
		return hh.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content().Text()
	}
	if got := mathBlock(hDint); got != `\int_{a}^{b}  \,\mathrm{d}x` {
		t.Fatalf("after dint: text = %q", got)
	}
	hDint.backspace()
	if got := mathBlock(hDint); got != "dint" {
		t.Fatalf("after dint + Backspace: text = %q, want %q", got, "dint")
	}

	// Tab-triggered manual snippet (sum + Tab -> \sum_{i=1}^{n} ):
	// 1 Backspace restores literal "sum".
	hSum := newHarness(t, nil)
	hSum.typeText("dmsum")
	hSum.do(vocab.Input{Intent: vocab.Leave{}})
	if got := mathBlock(hSum); got != `\sum_{i=1}^{n} ` {
		t.Fatalf("after sum+Tab: text = %q", got)
	}
	hSum.backspace()
	if got := mathBlock(hSum); got != "sum" {
		t.Fatalf("after sum+Tab+Backspace: text = %q, want %q", got, "sum")
	}

	// Tab-triggered manual accent (hat + Tab -> \hat{}):
	// 1 Backspace restores literal "hat".
	hHat := newHarness(t, nil)
	hHat.typeText("dmhat")
	hHat.do(vocab.Input{Intent: vocab.Leave{}})
	if got := mathBlock(hHat); got != `\hat{}` {
		t.Fatalf("after hat+Tab: text = %q", got)
	}
	hHat.backspace()
	if got := mathBlock(hHat); got != "hat" {
		t.Fatalf("after hat+Tab+Backspace: text = %q, want %q", got, "hat")
	}
}
