package latexsuite

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/formulas"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
	"github.com/caelyreth/incipit/internal/editor/policies/pairs"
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
		Enabled: []*policy.Policy{core.Policy, formulas.Policy, Policy, pairs.Policy, navigation.Policy},
		Resolve: []policy.Order{
			policy.Over(Policy, navigation.Policy, vocab.IntentType),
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

func (h *harness) tab() {
	h.t.Helper()
	h.do(vocab.Input{Intent: vocab.Leave{}})
}

func (h *harness) caret() doc.Caret {
	v, ok := h.e.View(1)
	if !ok {
		h.t.Fatal("missing view")
	}
	return v.Selection.Head
}

func findNode(r doc.Reader, kind doc.Kind) *doc.Node {
	var found *doc.Node
	var walk func(*doc.Node)
	walk = func(n *doc.Node) {
		if found != nil || n == nil {
			return
		}
		if n.Kind() == kind {
			found = n
			return
		}
		for _, sl := range n.Slots() {
			if sl.IsInline() {
				sl.Content().Nodes(func(_ int, child *doc.Node) bool {
					walk(child)
					return found == nil
				})
				continue
			}
			for _, child := range sl.Children() {
				walk(child)
			}
		}
	}
	walk(r.Root())
	return found
}

func TestProseMKOpensInlineFormula(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("Let mkx")
	f := findNode(h.e.Snapshot(), profile.Formula)
	if f == nil {
		t.Fatal("expected inline Formula after typing mk")
	}
	if got := f.Slot(0).Content().Text(); got != "x" {
		t.Fatalf("formula text = %q, want %q", got, "x")
	}
	para := h.e.Snapshot().Root().Slot(0).Children()[0]
	if got := para.Slot(0).Content().Text(); got != "Let " {
		t.Fatalf("surrounding prose = %q, want %q", got, "Let ")
	}
}

func TestProseDMOpensDisplayMath(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("dmE=mc")
	m := findNode(h.e.Snapshot(), profile.Math)
	if m == nil {
		t.Fatal("expected display Math block after typing dm")
	}
	if got := m.Slot(0).Content().Text(); got != "E=mc" {
		t.Fatalf("math text = %q, want %q", got, "E=mc")
	}

	// Typing dm after prose splits out a new Math block cleanly.
	h2 := newHarness(t, nil)
	h2.typeText("Equation: dm")
	h2.typeText("a+b")
	m2 := findNode(h2.e.Snapshot(), profile.Math)
	if m2 == nil {
		t.Fatal("expected display Math block after prose + dm")
	}
	if got := m2.Slot(0).Content().Text(); got != "a+b" {
		t.Fatalf("math text = %q, want %q", got, "a+b")
	}
}

func TestMathSnippetsGreekAndTabStops(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("mkxsr + @a + @p + ff")
	f := findNode(h.e.Snapshot(), profile.Formula)
	if f == nil {
		t.Fatal("missing formula")
	}
	// Caret should now be inside the numerator tab stop of \frac{}{}.
	h.typeText("1")
	h.tab()
	h.typeText("2")
	h.tab()
	// After exit tab stop, typing appends after \frac{1}{2}.
	h.typeText("+1")
	f = findNode(h.e.Snapshot(), profile.Formula)
	want := `x^{2} + \alpha + \pi + \frac{1}{2}+1`
	if got := f.Slot(0).Content().Text(); got != want {
		t.Fatalf("formula text = %q, want %q", got, want)
	}
	// One more Tab has no remaining tab stops, so navigation leaves the formula.
	h.tab()
	if h.caret().Pos.Node == f.ID() {
		t.Fatalf("expected Tab after final tab stop to leave formula, still at %v", h.caret())
	}
}

func TestAutofractionAndAutoEnlargeBrackets(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("mk(a+b)/")
	h.typeText("c")
	f := findNode(h.e.Snapshot(), profile.Formula)
	if f == nil {
		t.Fatal("missing formula")
	}
	if got := f.Slot(0).Content().Text(); got != `\frac{a+b}{c}` {
		t.Fatalf("autofraction text = %q, want %q", got, `\frac{a+b}{c}`)
	}

	// Auto-enlarge brackets around a tall \frac inside (...) (with pairs auto-closing ')').
	h2 := newHarness(t, nil)
	h2.typeText("mk(ff")
	h2.typeText("a")
	h2.tab()
	h2.typeText("b")
	f2 := findNode(h2.e.Snapshot(), profile.Formula)
	if f2 == nil {
		t.Fatal("missing formula")
	}
	if got := f2.Slot(0).Content().Text(); got != `\left(\frac{a}{b}\right)` {
		t.Fatalf("auto-enlarged text = %q, want %q", got, `\left(\frac{a}{b}\right)`)
	}
}

func TestOptionsAndTypstRespectSettings(t *testing.T) {
	// Disabling the policy leaves mk literal.
	off := newHarness(t, policy.Values{policy.EnabledKey(ID): false})
	off.typeText("mk")
	if findNode(off.e.Snapshot(), profile.Formula) != nil {
		t.Fatal("disabled latexsuite should not open Formula on mk")
	}

	// Disabling only mathShortcuts still opens formula on mk, but leaves sr/ff literal.
	noMath := newHarness(t, policy.Values{
		ID + ".mathShortcuts": false,
		ID + ".autofraction":  false,
	})
	noMath.typeText("mkxsr ff")
	f := findNode(noMath.e.Snapshot(), profile.Formula)
	if f == nil {
		t.Fatal("expected Formula with proseShortcuts enabled")
	}
	if got := f.Slot(0).Content().Text(); got != "xsr ff" {
		t.Fatalf("mathShortcuts=false text = %q, want %q", got, "xsr ff")
	}

	// Typst dialect skips TeX snippets inside formulas (create formula via '$' so formulas.dialect applies).
	typst := newHarness(t, policy.Values{"formulas.dialect": formulas.DialectTypst})
	typst.typeText("$x")
	typst.tab()
	typst.typeText("sr @a")
	ft := findNode(typst.e.Snapshot(), profile.Formula)
	if ft == nil {
		t.Fatal("expected Formula")
	}
	if got := ft.Slot(0).Content().Text(); got != "xsr @a" {
		t.Fatalf("Typst formula text = %q, want %q", got, "xsr @a")
	}
}
