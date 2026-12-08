package pairs

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/code"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/formulas"
	"github.com/caelyreth/incipit/internal/editor/policies/markdown"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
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
		Enabled: []*policy.Policy{core.Policy, markdown.Policy, code.Policy, formulas.Policy, Policy, navigation.Policy},
		Strict:  true,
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

func (h *harness) tab() {
	h.t.Helper()
	h.do(vocab.Input{Intent: vocab.Leave{}})
}

func (h *harness) caret() doc.Caret {
	v, _ := h.e.View(1)
	return v.Selection.Head
}

func TestTabOutJumpsPastClosingDelimiters(t *testing.T) {
	h := newHarness(t, policy.Values{policy.EnabledKey("markdown"): false})
	h.typeText("(hi")
	// Caret stands between "hi" and auto-closed ")".
	if got := h.caret().Pos.Offset; got != 3 {
		t.Fatalf("before TabOut offset = %d, want 3", got)
	}
	h.tab()
	if got := h.caret().Pos.Offset; got != 4 {
		t.Fatalf("after TabOut past ')' offset = %d, want 4", got)
	}
	h.typeText(" [a")
	h.tab()
	h.typeText(" {b")
	h.tab()
	h.typeText(` "c`)
	h.tab()
	// Also test TabOut past a literal backtick closing delimiter.
	h.typeText(" `d`")
	h.do(vocab.Input{Intent: vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}})
	h.tab()
	h.typeText("!")
	para := h.e.Snapshot().Root().Slot(0).Children()[0]
	want := `(hi) [a] {b} "c" ` + "`d`!"
	if got := para.Slot(0).Content().Text(); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestTabOutJumpsPastLiteralDollarAndRespectsOption(t *testing.T) {
	// Literal $ in prose (with formulas disabled) still tabs out.
	h := newHarness(t, policy.Values{policy.EnabledKey("formulas"): false})
	h.typeText("a$")
	// Place caret just before '$'.
	para := h.e.Snapshot().Root().Slot(0).Children()[0]
	h.do(vocab.Input{Intent: vocab.Place{Stop: doc.Caret{Pos: doc.Pos{Node: para.ID(), Slot: 0, Offset: 1}}}})
	h.tab()
	if got := h.caret().Pos.Offset; got != 2 {
		t.Fatalf("after TabOut past '$' offset = %d, want 2", got)
	}

	// Disabling tabOut leaves caret before standalone '$'.
	off := newHarness(t, policy.Values{
		policy.EnabledKey("formulas"): false,
		ID + ".tabOut":                false,
	})
	off.typeText("a$")
	paraOff := off.e.Snapshot().Root().Slot(0).Children()[0]
	off.do(vocab.Input{Intent: vocab.Place{Stop: doc.Caret{Pos: doc.Pos{Node: paraOff.ID(), Slot: 0, Offset: 1}}}})
	off.tab()
	if got := off.caret().Pos.Offset; got != 1 {
		t.Fatalf("tabOut=false moved caret to %d, want 1", got)
	}
}

func TestTabOutSkipsCodeBlocks(t *testing.T) {
	h := newHarness(t, nil)
	// Create a code block via fenced ``` + Enter (via markdown policy).
	h.typeText("```")
	h.do(vocab.Input{Intent: vocab.Break{}})
	if cur, ok := h.e.Snapshot().Node(h.caret().Pos.Node); !ok || cur.Kind() != profile.Code {
		t.Fatalf("expected caret inside Code block, got %v", cur)
	}
	// Standalone '$' inside a code block would trigger pairs.tab-out if code blocks weren't excluded.
	h.typeText("x$")
	h.do(vocab.Input{Intent: vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}})
	before := h.caret()
	h.tab()
	if h.caret().Pos.Offset == before.Pos.Offset+1 && h.caret().Pos.Node == before.Pos.Node {
		codeNode, _ := h.e.Snapshot().Node(before.Pos.Node)
		if codeNode.Slot(0).Content().Text() == "x$" {
			t.Fatalf("TabOut should not jump past '$' inside a code block")
		}
	}
}
