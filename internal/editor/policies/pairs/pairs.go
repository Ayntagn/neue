// Package pairs is the pairs policy: brackets and quotes typed in text
// close themselves, a closer typed at a pair's end steps over the one
// there, and deleting into a pair, a text pair or a mark between its
// signs, arms both sides before deleting them together. Every balanced
// text pair is a scope Leave exits and Return enters.
package pairs

import (
	"strconv"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// ID is the policy's id.
const ID = "pairs"

// Options.
var (
	// AutoClose types a pair's closer with its opener.
	AutoClose = policy.Bool("autoClose", true, policy.Label("settings.pairs.autoClose"), policy.Description("settings.pairs.autoClose.description"))
	// Overtype steps over a pair's closer when it is typed right before
	// it, however the closer came to be there.
	Overtype = policy.Bool("overtype", true, policy.Label("settings.pairs.overtype"), policy.Description("settings.pairs.overtype.description"))
	// Quotes pairs straight double quotes.
	Quotes = policy.Bool("quotes", true, policy.Label("settings.pairs.quotes"), policy.Description("settings.pairs.quotes.description"))
	// Mates deletes an empty pair's two sides together.
	Mates = policy.Bool("mates", true, policy.Label("settings.pairs.mates"), policy.Description("settings.pairs.mates.description"))
	// TabOut jumps the caret past a closing paired delimiter right ahead on Tab.
	TabOut = policy.Bool("tabOut", true, policy.Label("settings.pairs.tabOut"), policy.Description("settings.pairs.tabOut.description"))
)

// kind is a pair's two spellings.
type kind struct{ open, close string }

var (
	brackets = []kind{{"(", ")"}, {"[", "]"}, {"{", "}"}, {"“", "”"}, {"「", "」"}, {"（", "）"}}
	quote    = kind{`"`, `"`}
)

// Policy is the pairs policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	auto, over := policy.Get(p, AutoClose), policy.Get(p, Overtype)
	quotes, mates := policy.Get(p, Quotes), policy.Get(p, Mates)
	kinds := append([]kind(nil), brackets...)
	if quotes {
		kinds = append(kinds, quote)
	}

	// A pair is a Closer when overtyping: its closer typed at its inner
	// end is the closer already there, whoever typed it (navigation).
	// With mates a pair is a whole: deleting into it shows both sides, and
	// the next delete takes both (deletion).
	roles := []vocab.AnyRole{vocab.RolePair, vocab.RoleLeavable}
	if mates {
		roles = append(roles, vocab.RoleStructure)
	}
	if over {
		roles = append(roles, vocab.RoleCloser)
	}
	span := policy.Facts[pair](p, "pair", policy.Provides(bound, roles...))
	policy.Scan[string](p, scanner{kind: span, kinds: kinds}, []policy.FactID{span.Kind()},
		policy.Where(func(u *policy.Unit) bool { return !source(u.Spec) }))
	p.Paint(vocab.GroupPairMatch, span.Inside())
	// In source text, as code, a pair is the language's: it closes as
	// typed, but it is no scope Tab leaves, whose Tab indents, no whole a
	// delete arms, and no range to wash, which would cover whole lines.
	sourceRoles := []vocab.AnyRole{vocab.RolePair}
	if over {
		sourceRoles = append(sourceRoles, vocab.RoleCloser)
	}
	inSource := policy.Facts[pair](p, "source-pair", policy.Provides(bound, sourceRoles...))
	policy.Scan[string](p, scanner{kind: inSource, kinds: kinds}, []policy.FactID{inSource.Kind()},
		policy.Where(func(u *policy.Unit) bool { return source(u.Spec) }))

	for _, k := range kinds {
		// A selection is wrapped in the pair, opener or not auto-closing:
		// the selection stays on what it held.
		policy.On(p, "wrap-"+k.open, policy.Typed(k.open), policy.Slot.Inside(), wrap(k)).Range()
		if !auto {
			continue
		}
		open := policy.On(p, "open-"+k.open, policy.Typed(k.open), policy.Slot.Own(), openPair(k)).
			When(policy.Not(policy.NextChar(vocab.ClassWord)))
		if k == quote {
			// After a word a straight quote closes; it opens nothing.
			open.When(policy.Not(policy.PrevChar(vocab.ClassWord)))
		}
	}
	if policy.Get(p, TabOut) {
		policy.On(p, "tab-out", policy.Intent[vocab.Leave](), policy.Slot.Own(), tabOut)
	}
	// The card's demonstration, played by the engine itself.
	p.Showcase(2600*time.Millisecond,
		policy.Types("The tide turned (slowly"),
		policy.Waits(700*time.Millisecond),
		policy.Types(")"),
		policy.Waits(500*time.Millisecond),
		policy.Types(` and she said "stay`),
		policy.Waits(600*time.Millisecond),
		policy.Types(`".`),
	)
}, policy.Label("policies.pairs"), policy.Description("policies.pairs.description"))

// --- recognising ---------------------------------------------------------------

// source reports source text: a literal slot keeping lines, as code is.
func source(spec doc.SlotSpec) bool { return spec.Literal && spec.Lines }

// scanner finds balanced pairs in a slot. Its state is the stack of open
// sides, each "kind@offset;", so it stays comparable.
type scanner struct {
	kind  *policy.FactKind[pair]
	kinds []kind
}

func (s scanner) Start(*policy.Unit) string { return "" }

func (s scanner) Step(st string, t policy.Token, emit func(policy.Fact)) string {
	if t.Kind != policy.TokenText {
		return st
	}
	for i := 0; i < len(t.Text); {
		k, side, n := s.at(t.Text[i:], st)
		switch side {
		case vocab.Open:
			st += strconv.Itoa(k) + "@" + strconv.Itoa(t.At+i) + ";"
		case vocab.Close:
			st = s.close(st, k, t.At+i, emit)
		}
		i += max(n, 1)
	}
	return st
}

// at reads a side at the start of text: which kind, which side and its
// length. A symmetric quote closes when its kind is open innermost.
func (s scanner) at(text, st string) (int, vocab.Side, int) {
	for i, k := range s.kinds {
		switch {
		case k.open == k.close && strings.HasPrefix(text, k.open):
			if top, ok := innermost(st); ok && top.kind == i {
				return i, vocab.Close, len(k.close)
			}
			return i, vocab.Open, len(k.open)
		case strings.HasPrefix(text, k.open):
			return i, vocab.Open, len(k.open)
		case strings.HasPrefix(text, k.close):
			return i, vocab.Close, len(k.close)
		}
	}
	return 0, 0, 0
}

type opened struct{ kind, at int }

func entries(st string) []opened {
	var out []opened
	for _, e := range strings.Split(strings.TrimSuffix(st, ";"), ";") {
		if e == "" {
			continue
		}
		k, at, _ := strings.Cut(e, "@")
		ki, _ := strconv.Atoi(k)
		ai, _ := strconv.Atoi(at)
		out = append(out, opened{kind: ki, at: ai})
	}
	return out
}

func innermost(st string) (opened, bool) {
	es := entries(st)
	if len(es) == 0 {
		return opened{}, false
	}
	return es[len(es)-1], true
}

// close pairs a closer with the innermost open side of its kind; open
// sides inside it are left unclosed. A closer nothing opened is text.
func (s scanner) close(st string, k, at int, emit func(policy.Fact)) string {
	es := entries(st)
	for j := len(es) - 1; j >= 0; j-- {
		if es[j].kind != k {
			continue
		}
		kd := s.kinds[k]
		from := es[j].at
		emit(s.kind.Delimited(from, from+len(kd.open), at, at+len(kd.close), pair{Open: kd.open, Close: kd.close}))
		var b strings.Builder
		for _, e := range es[:j] {
			b.WriteString(strconv.Itoa(e.kind) + "@" + strconv.Itoa(e.at) + ";")
		}
		return b.String()
	}
	return st
}

// --- the pair ------------------------------------------------------------------

// pair is a balanced pair's spellings; bound, it knows where it stands.
type pair struct {
	Open, Close string

	slot                         doc.SlotRef
	from, innerFrom, innerTo, to int
}

// bound is the pair where its fact stands.
func bound(at policy.At[pair]) pair {
	p, f := at.Data, at.Fact
	p.slot, p.from, p.innerFrom, p.innerTo, p.to = at.Slot, f.Outer.From.At, f.Inner.From.At, f.Inner.To.At, f.Outer.To.At
	return p
}

func (p pair) Sides() (open, close vocab.Edge) {
	at := func(off int) doc.Caret { return doc.CaretAt(doc.At(p.slot, off)) }
	return vocab.Edge{From: at(p.from), To: at(p.innerFrom)}, vocab.Edge{From: at(p.innerTo), To: at(p.to)}
}

// Extent is the pair's two sides; removing it deletes both, the closer
// first so the opener's place stands, and keeps what they held.
func (p pair) Extent() []vocab.Edge {
	open, close := p.Sides()
	return []vocab.Edge{open, close}
}
func (p pair) Remove() vocab.Edit {
	return vocab.Sequence(p.EditSide(vocab.Close, ""), p.EditSide(vocab.Open, ""))
}

// EditSide respells one side as text.
func (p pair) EditSide(side vocab.Side, spelling vocab.Spelling) vocab.Edit {
	s := vocab.Span{Slot: p.slot, From: p.from, To: p.innerFrom}
	if side == vocab.Close {
		s = vocab.Span{Slot: p.slot, From: p.innerTo, To: p.to}
	}
	return replace(s, string(spelling))
}

// Exit is after the closer; Entry is before it, where the caret was.
// Closes: the pair's closer closes it.
func (p pair) Closes(text string) bool {
	return text == p.Close || (p.Close == "）" && text == ")")
}

func (p pair) Exit() doc.Caret  { return doc.CaretAt(doc.At(p.slot, p.to)) }
func (p pair) Entry() doc.Caret { return doc.CaretAt(doc.At(p.slot, p.innerTo)) }

// --- rules -------------------------------------------------------------------

// replace puts text over a span, in explicit marks when given or the marks
// inherited before it.
func replace(s vocab.Span, text string) vocab.Edit {
	return replaceMarks(s, text, nil, true)
}

func replaceMarks(s vocab.Span, text string, marks *doc.MarkSet, inherit bool) vocab.Edit {
	return func(tx *doc.Tx) error {
		n, ok := tx.Node(s.Slot.Node)
		if !ok {
			return doc.ErrNoNode
		}
		var items []doc.Item
		if text != "" {
			ms := marks
			if inherit {
				ms = vocab.InheritedMarks(tx.Schema(), n.Slot(s.Slot.Slot).Content(), s.From)
			}
			items = []doc.Item{doc.TextItem(text, ms)}
		}
		return tx.Apply(doc.EditText{At: s.Slot, From: s.From, To: s.To, Items: items})
	}
}

func openPair(k kind) func(*policy.Ctx, vocab.Type, policy.At[doc.SlotRef]) policy.Result {
	return func(c *policy.Ctx, _ vocab.Type, _ policy.At[doc.SlotRef]) policy.Result {
		at := c.Head().Pos
		inner := doc.At(at.Ref(), at.Offset+len(k.open))
		var marks *doc.MarkSet
		inherit := true
		if p := c.Pending(); p != nil {
			marks, inherit = p.Marks, false
		}
		res := policy.Do(replaceMarks(vocab.Span{Slot: at.Ref(), From: at.Offset, To: at.Offset}, k.open+k.close, marks, inherit))
		res = res.With(doc.Collapsed(doc.CaretAt(inner)))
		res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
		return res
	}
}

func wrapMarks(c *policy.Ctx, in *doc.Inline, from, to doc.Pos) *doc.MarkSet {
	sel := c.Selection()
	selStart := sel.Anchor
	if doc.Compare(c.Doc(), sel.Head, sel.Anchor) < 0 {
		selStart = sel.Head
	}
	if selStart.Stop > 0 && from.Offset < to.Offset {
		return in.MarksAt(from.Offset + 1)
	}
	if from.Offset == 0 {
		return c.Doc().Marks().Empty()
	}
	return vocab.InheritedMarks(c.Doc().Schema(), in, from.Offset)
}

func wrap(k kind) func(*policy.Ctx, vocab.Type, policy.At[doc.SlotRef]) policy.Result {
	return func(c *policy.Ctx, _ vocab.Type, _ policy.At[doc.SlotRef]) policy.Result {
		from, to := c.Range()
		if from.Ref() != to.Ref() || !vocab.IsText(c.Doc(), from) {
			// Across blocks there is no one text to wrap: the opener
			// replaces the selection, as typing does.
			return policy.Do(vocab.DeleteRange(from, to), replace(vocab.Span{Slot: from.Ref(), From: from.Offset, To: from.Offset}, k.open)).
				With(doc.Collapsed(doc.CaretAt(doc.At(from.Ref(), from.Offset+len(k.open)))))
		}
		ref := from.Ref()
		in, _ := c.Inline(ref)
		marks := wrapMarks(c, in, from, to)
		res := policy.Do(
			replaceMarks(vocab.Span{Slot: ref, From: to.Offset, To: to.Offset}, k.close, marks, false),
			replaceMarks(vocab.Span{Slot: ref, From: from.Offset, To: from.Offset}, k.open, marks, false),
		)
		start := doc.CaretAt(doc.At(ref, from.Offset+len(k.open)))
		end := doc.CaretAt(doc.At(ref, to.Offset+len(k.open)))
		return res.With(doc.Selection{Kind: doc.SelectText, Anchor: start, Head: end})
	}
}

var tabOutClosers = []string{")", "]", "}", `"`, "`", "$", "”", "」", "）"}

// tabOut jumps the caret past a closing paired delimiter immediately ahead of
// the caret in prose or inline math (never in source code, where Tab indents).
func tabOut(c *policy.Ctx, _ vocab.Leave, _ policy.At[doc.SlotRef]) policy.Result {
	pos := c.Head().Pos
	ref := pos.Ref()
	spec, ok := vocab.SlotSpec(c.Doc(), ref)
	if !ok || source(spec) {
		return policy.Pass
	}
	in, ok := c.Inline(ref)
	if !ok || pos.Offset >= in.Len() {
		return policy.Pass
	}
	rest := in.Flat()[pos.Offset:]
	for _, cl := range tabOutClosers {
		if strings.HasPrefix(rest, cl) {
			return policy.Reveal(doc.Collapsed(doc.CaretAt(doc.At(ref, pos.Offset+len(cl)))))
		}
	}
	return policy.Pass
}
