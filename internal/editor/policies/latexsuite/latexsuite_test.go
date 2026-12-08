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

func TestDefaultTextPlaceholdersPreSelectAndStep(t *testing.T) {
	h := newHarness(t, nil)
	h.typeText("dmdint")
	m := findNode(h.e.Snapshot(), profile.Math)
	if m == nil {
		t.Fatal("missing math block")
	}
	if got := m.Slot(0).Content().Text(); got != `\int_{a}^{b}  \,\mathrm{d}x` {
		t.Fatalf("after dint: text = %q", got)
	}
	// Stop 1 ("a") should be pre-selected so typing replaces it immediately.
	v, _ := h.e.View(1)
	lo, hi := v.Selection.Ordered(h.e.Snapshot())
	if selected := m.Slot(0).Content().FlatRange(lo.Pos.Offset, hi.Pos.Offset); selected != "a" {
		t.Fatalf("initial placeholder selection = %q, want %q", selected, "a")
	}
	h.typeText("0")
	// Tab jumps to stop 2 and pre-selects "b".
	h.tab()
	m = findNode(h.e.Snapshot(), profile.Math)
	v, _ = h.e.View(1)
	lo, hi = v.Selection.Ordered(h.e.Snapshot())
	if selected := m.Slot(0).Content().FlatRange(lo.Pos.Offset, hi.Pos.Offset); selected != "b" {
		t.Fatalf("second placeholder selection = %q, want %q", selected, "b")
	}
	// Pressing Tab without typing accepts "b" and jumps to stop 3 (integrand).
	h.tab()
	h.typeText("f(t)")
	// Tab jumps to stop 4 and pre-selects "x"; typing replaces it with "t"
	// (caret is already at the end of the expansion, ready to continue typing).
	h.tab()
	h.typeText("t")
	h.typeText(" = 1")
	m = findNode(h.e.Snapshot(), profile.Math)
	want := `\int_{0}^{b} f(t) \,\mathrm{d}t = 1`
	if got := m.Slot(0).Content().Text(); got != want {
		t.Fatalf("final dint text = %q, want %q", got, want)
	}
	// Pressing Tab now exits the math block since all stops are done.
	h.tab()
	if h.caret().Pos.Node == m.ID() {
		t.Fatalf("expected Tab after final replaced placeholder to exit math block")
	}

	// Keeping the default final placeholder ("x") and pressing Tab accepts it
	// (collapses caret right after "x") rather than exiting prematurely.
	h2 := newHarness(t, nil)
	h2.typeText("dmdint")
	h2.tab() // accept "a", select "b"
	h2.tab() // accept "b", jump to integrand
	h2.tab() // jump to "x" (pre-selected)
	h2.tab() // accept "x" -> collapsed caret right after "x"
	h2.typeText(" = 0")
	m2 := findNode(h2.e.Snapshot(), profile.Math)
	want2 := `\int_{a}^{b}  \,\mathrm{d}x = 0`
	if got := m2.Slot(0).Content().Text(); got != want2 {
		t.Fatalf("accepted default dint text = %q, want %q", got, want2)
	}
}

func TestScopeAwareEnvironmentsAndMatrixShortcuts(t *testing.T) {
	// Display math ($$): multiline pmat + Tab (&) + Enter (\\ + indent) + empty-row Tab exit.
	h := newHarness(t, nil)
	h.typeText("dmpmat")
	h.typeText("1")
	h.tab()
	h.typeText("2")
	h.do(vocab.Input{Intent: vocab.Break{}})
	h.typeText("3")
	h.tab()
	h.typeText("4")
	h.do(vocab.Input{Intent: vocab.Break{}})
	// Now on empty trailing indented line right before \end{pmatrix}: Tab deletes it and exits.
	h.tab()
	h.typeText(" = I")
	m := findNode(h.e.Snapshot(), profile.Math)
	wantBlock := "\\begin{pmatrix}\n  1 & 2 \\\\\n  3 & 4 \\\\\n\\end{pmatrix} = I"
	if got := m.Slot(0).Content().Text(); got != wantBlock {
		t.Fatalf("block pmat =\n%q\nwant\n%q", got, wantBlock)
	}

	// Inline math ($): compact single-line pmat + Enter inserts " \\ ".
	hi := newHarness(t, nil)
	hi.typeText("mkpmat")
	hi.typeText("a")
	hi.tab()
	hi.typeText("b")
	hi.do(vocab.Input{Intent: vocab.Break{}})
	hi.typeText("c")
	f := findNode(hi.e.Snapshot(), profile.Formula)
	wantInline := `\begin{pmatrix} a & b \\ c \end{pmatrix}`
	if got := f.Slot(0).Content().Text(); got != wantInline {
		t.Fatalf("inline pmat = %q, want %q", got, wantInline)
	}

	// align / ali -> aligned; gather / gat -> gathered (valid LaTeX inside $$).
	for _, tc := range []struct {
		typed string
		tab   bool
		want  string
	}{
		{"align", false, "\\begin{aligned}\n  \n\\end{aligned}"},
		{"ali", true, "\\begin{aligned}\n  \n\\end{aligned}"},
		{"gather", false, "\\begin{gathered}\n  \n\\end{gathered}"},
		{"gat", true, "\\begin{gathered}\n  \n\\end{gathered}"},
		{"cases", false, "\\begin{cases}\n   &  \\\\\n\\end{cases}"},
	} {
		he := newHarness(t, nil)
		he.typeText("dm" + tc.typed)
		if tc.tab {
			he.tab()
		}
		me := findNode(he.e.Snapshot(), profile.Math)
		if got := me.Slot(0).Content().Text(); got != tc.want {
			t.Errorf("%q (tab=%v) = %q, want %q", tc.typed, tc.tab, got, tc.want)
		}
	}

	// Disabling matrixShortcuts prevents Tab from inserting " & ".
	noMat := newHarness(t, policy.Values{ID + ".matrixShortcuts": false})
	noMat.typeText("dmpmat1")
	noMat.tab()
	mn := findNode(noMat.e.Snapshot(), profile.Math)
	if got := mn.Slot(0).Content().Text(); got != "\\begin{pmatrix}\n  1\n\\end{pmatrix}" {
		t.Fatalf("matrixShortcuts=false text = %q", got)
	}
}

func TestManualTabSnippetsAccentsChainedAndDelimiters(t *testing.T) {
	// Tab-triggered calculus, accents, fonts, sets, and delimiters.
	h := newHarness(t, nil)
	h.typeText("dmsum")
	h.tab() // expands sum -> \sum_{i=1}^{n}  with "i" selected
	h.typeText("k")
	h.tab() // "1" selected
	h.tab() // "n" selected
	h.tab() // past space
	h.typeText("xhat + ")
	h.typeText("bb")
	h.tab()
	h.typeText("F")
	h.tab()
	h.typeText(" in")
	h.tab()
	h.typeText(" RR + ")
	h.typeText("abs")
	h.tab()
	h.typeText("z")
	h.tab()
	m := findNode(h.e.Snapshot(), profile.Math)
	want := `\sum_{k=1}^{n} \hat{x} + \mathbb{F} \in \mathbb{R} + \lvert z \rvert `
	if got := m.Slot(0).Content().Text(); got != want {
		t.Fatalf("manual+auto mix = %q, want %q", got, want)
	}

	// Chained <= then > -> \iff, plus |-> -> \mapsto, cdots/vdots/ddots, and lr(.
	hc := newHarness(t, nil)
	hc.typeText("dm")
	hc.typeText("a <=> b |-> cdots + vdots + ddots + lr(")
	hc.typeText("x")
	mc := findNode(hc.e.Snapshot(), profile.Math)
	wantC := `a \iff b \mapsto \cdots + \vdots + \ddots + \left( x \right) `
	if got := mc.Slot(0).Content().Text(); got != wantC {
		t.Fatalf("chained+delims = %q, want %q", got, wantC)
	}

	// Postfix accents: xbar, xvec, xdot, xddot, xtilde.
	ha := newHarness(t, nil)
	ha.typeText("dm")
	ha.typeText("xbar + xvec + xdot + xddot + xtilde")
	ma := findNode(ha.e.Snapshot(), profile.Math)
	wantA := `\bar{x} + \vec{x} + \dot{x} + \ddot{x} + \tilde{x}`
	if got := ma.Slot(0).Content().Text(); got != wantA {
		t.Fatalf("postfix accents = %q, want %q", got, wantA)
	}

	// Word boundary & backslash protection: "print" + Tab and "\prod" stay literal.
	hw := newHarness(t, nil)
	hw.typeText(`dmprint`)
	hw.tab()
	hw.typeText(` + \prod`)
	mw := findNode(hw.e.Snapshot(), profile.Math)
	// Tab after "print" did not expand "int"; instead it exited the math block or stayed safe.
	if mw == nil {
		t.Fatal("missing math block")
	}
	if got := mw.Slot(0).Content().Text(); got != "print" {
		t.Fatalf("word-boundary print text = %q, want %q", got, "print")
	}
	hw2 := newHarness(t, nil)
	hw2.typeText(`dm\prod`)
	mw2 := findNode(hw2.e.Snapshot(), profile.Math)
	if got := mw2.Slot(0).Content().Text(); got != `\prod` {
		t.Fatalf("backslash-prefixed \\prod = %q, want %q", got, `\prod`)
	}
}
