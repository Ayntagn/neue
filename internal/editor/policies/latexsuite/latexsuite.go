// Package latexsuite is the LaTeX Suite policy: fast math entry and live TeX
// snippet expansion powered by internal/core/mdshortcuts.
//
// In prose, typing "mk" opens an inline formula and "dm" opens a display math
// block. Inside TeX formulas and display math blocks, typing snippets such as
// "sr" (^{2}), "ff" (\frac{}{}), "@a".."@z" Greek letters, and "/"
// autofractions expands live, auto-enlarges enclosing brackets around tall
// operators, and lets Tab step cleanly through snippet tab stops.
package latexsuite

import (
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/core/mdshortcuts"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// ID is the policy's id.
const ID = "latexsuite"

// Options.
var (
	// ProseShortcuts enables "mk" (inline formula) and "dm" (display math) in prose.
	ProseShortcuts = policy.Bool("proseShortcuts", true,
		policy.Label("settings.latexsuite.proseShortcuts"),
		policy.Description("settings.latexsuite.proseShortcuts.description"))
	// MathShortcuts enables LaTeX Suite snippets (sr, ff, @a..@z, etc.) in TeX math.
	MathShortcuts = policy.Bool("mathShortcuts", true,
		policy.Label("settings.latexsuite.mathShortcuts"),
		policy.Description("settings.latexsuite.mathShortcuts.description"))
	// Autofraction converts "a/b" into \frac{a}{b} on "/" inside TeX math.
	Autofraction = policy.Bool("autofraction", true,
		policy.Label("settings.latexsuite.autofraction"),
		policy.Description("settings.latexsuite.autofraction.description"))
	// AutoEnlargeBrackets adds \left and \right around brackets holding tall operators.
	AutoEnlargeBrackets = policy.Bool("autoEnlargeBrackets", true,
		policy.Label("settings.latexsuite.autoEnlargeBrackets"),
		policy.Description("settings.latexsuite.autoEnlargeBrackets.description"))
)

// TabStop marks a pending snippet tab stop inside a formula or math block.
var TabStop = policy.NewAnnotationKind("latexsuite.tabstop", false)

type tabStopData struct {
	Order int
}

type proseLead struct {
	Lead byte
}

type options struct {
	prose        bool
	math         bool
	autofraction bool
	autoEnlarge  bool
}

// Policy is the LaTeX Suite policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	opts := options{
		prose:        policy.Get(p, ProseShortcuts),
		math:         policy.Get(p, MathShortcuts),
		autofraction: policy.Get(p, Autofraction),
		autoEnlarge:  policy.Get(p, AutoEnlargeBrackets),
	}

	p.Annotation(TabStop, validTabStop)

	if opts.prose {
		lead := policy.KeyedFacts(p, "prose-lead", func(l proseLead) byte { return l.Lead })
		p.Analyze(policy.Lines, analyzeProseLeads(lead), []policy.FactID{lead.Kind()},
			policy.Where(func(u *policy.Unit) bool { return !u.Spec.Literal && u.Spec.Marks != nil }))
		policy.On(p, "inline-math", policy.Typed("k"), lead.Key('m').Behind(), openInlineMath).
			When(policy.Prose, policy.Takes(profile.Formula))
		policy.On(p, "display-math", policy.Typed("m"), lead.Key('d').Behind(), openDisplayMath).
			When(policy.Prose)
	}

	mathNode := policy.Or(policy.Node(profile.Formula).Own(), policy.Node(profile.Math).Own())
	if opts.math || opts.autofraction {
		// Emit a slot-wide fact whenever this slot has active TabStop annotations
		// so next-tabstop sits on LevelFact (innermost, ahead of pairs.tab-out and
		// navigation.leave) with zero cross-policy conflicts.
		activeStops := policy.Facts[activeTabStops](p, "tabstops")
		p.Analyze(policy.Slots, analyzeTabStops(activeStops), []policy.FactID{activeStops.Kind()},
			policy.Where(func(u *policy.Unit) bool {
				return u.Owner.Kind() == profile.Formula || u.Owner.Kind() == profile.Math
			}))

		policy.On(p, "expand-math", policy.Intent[vocab.Type](), mathNode, expandMath(opts)).
			When(isTeXMath)
		policy.On(p, "next-tabstop", policy.Intent[vocab.Leave](), activeStops.Inside(), nextTabStop)
		policy.On(p, "dismiss-tabstops", policy.Intent[vocab.Dismiss](), activeStops.Inside(), dismissTabStops)
	}
	p.Observe("drop-left-tabstops", policy.Trigger{}, dropForeignTabStops)

	p.Showcase(2600*time.Millisecond,
		policy.Types("Euler: mk"),
		policy.Waits(400*time.Millisecond),
		policy.Types("e^{i@p} + 1 = 0"),
		policy.Waits(500*time.Millisecond),
		policy.Presses(vocab.Leave{}),
		policy.Types("."),
	)
}, policy.Label("policies.latexsuite"), policy.Description("policies.latexsuite.description"))

var defaultProgram = sync.OnceValue(func() *mdshortcuts.Program {
	rules, err := mdshortcuts.ParseSnippets(mdshortcuts.DefaultLatexSuitePreset())
	if err != nil {
		panic("latexsuite: invalid default preset: " + err.Error())
	}
	// Supplement any @a..@z Greek triggers not already in DefaultLatexSuitePreset.
	have := make(map[string]bool, len(rules))
	for _, r := range rules {
		have[r.Trigger] = true
	}
	extraGreek := []struct{ trigger, repl string }{
		{"@c", `\chi`},
		{"@f", `\phi`},
		{"@F", `\Phi`},
		{"@i", `\iota`},
		{"@k", `\kappa`},
		{"@m", `\mu`},
		{"@n", `\nu`},
		{"@p", `\pi`},
		{"@P", `\Pi`},
		{"@u", `\upsilon`},
		{"@U", `\Upsilon`},
		{"@x", `\xi`},
		{"@X", `\Xi`},
		{"@y", `\psi`},
		{"@Y", `\Psi`},
	}
	for _, g := range extraGreek {
		if !have[g.trigger] {
			rules = append(rules, mdshortcuts.Rule{
				Trigger:     g.trigger,
				Replacement: g.repl,
				Scope:       mdshortcuts.Math,
				Enabled:     true,
				Automatic:   true,
			})
		}
	}
	prog, err := mdshortcuts.Compile(rules)
	if err != nil {
		panic("latexsuite: compile default preset: " + err.Error())
	}
	return prog
})

var isTeXMath = policy.Not(policy.Not(isTeXMathCond))

var isTeXMathCond = func() policy.Cond {
	// Constructed via policy helpers using a custom predicate on Ctx is not
	// exported directly, so check dialect inside handler when needed and guard
	// with Rich negation (math slots are Literal, never Rich).
	return policy.Not(policy.Rich)
}()

func isTeXNode(n *doc.Node) bool {
	if n == nil || (n.Kind() != profile.Formula && n.Kind() != profile.Math) {
		return false
	}
	return profile.MathDialectOf(n) == profile.DialectTeX
}

type activeTabStops struct{}

func analyzeTabStops(kind *policy.FactKind[activeTabStops]) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		hasFuture := false
		curOff := -1
		for _, a := range u.Annotations {
			if a.Kind != TabStop || a.Owner != ID {
				continue
			}
			d, _ := a.Data.(tabStopData)
			if d.Order == 0 {
				curOff = a.Anchor.From.Offset
			} else {
				hasFuture = true
			}
		}
		if !hasFuture {
			return
		}
		// Emit a zero-width point fact at the active placeholder's tracked caret
		// so next-tabstop sits strictly inner to any enclosing pair fact (e.g.
		// {numerator} inside \frac{}{}), plus a slot-wide fallback.
		if curOff >= 0 && curOff <= u.Content.Len() {
			e.Fact(kind.Span(curOff, curOff, activeTabStops{}))
		}
		e.Fact(kind.Span(0, u.Content.Len(), activeTabStops{}))
	}
}

func analyzeProseLeads(lead policy.KeyedKind[proseLead, byte]) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		t := strings.TrimSuffix(u.Text(), "\n")
		base := u.From
		for i := 0; i < len(t); i++ {
			c := t[i]
			if c != 'm' && c != 'd' {
				continue
			}
			// Require a non-word boundary before the lead letter so words like
			// "amk" or "adm" never trigger math mode.
			if i > 0 {
				prev, _ := utf8.DecodeLastRuneInString(t[:i])
				if vocab.ClassOf(prev)&(vocab.ClassWord|vocab.ClassDigit|vocab.ClassCJK) != 0 {
					continue
				}
			}
			// Skip literal (inline code) runs.
			if it, _, ok := u.Content.ItemAt(base + i); ok && (it.Node != nil || profile.Schema().Literal(it.Marks)) {
				continue
			}
			e.Fact(lead.Span(base+i, base+i+1, proseLead{Lead: c}))
		}
	}
}

func openInlineMath(c *policy.Ctx, _ vocab.Type, at policy.At[proseLead]) policy.Result {
	ref := at.Slot
	from, to := at.Fact.Outer.From.At, at.Fact.Outer.To.At
	// Do not trigger if immediately followed by a word character (mid-word edit).
	if in, ok := c.Inline(ref); ok && to < in.Len() {
		next, _ := utf8.DecodeRuneInString(in.Flat()[to:])
		if vocab.ClassOf(next)&(vocab.ClassWord|vocab.ClassDigit) != 0 {
			return policy.Pass
		}
	}
	formula := vocab.NewBlock(c.Doc().Schema(), profile.Formula, profile.MathDialectAttrs(profile.DialectTeX))
	res := policy.Do(vocab.Ops(doc.EditText{
		At:    ref,
		From:  from,
		To:    to,
		Items: []doc.Item{doc.NodeItem(formula)},
	}))
	res.Then = func(r doc.Reader) doc.Selection {
		n, ok := r.Node(ref.Node)
		if ok {
			if it, _, found := n.Slot(ref.Slot).Content().ItemAt(from); found && it.Node != nil {
				return doc.Collapsed(doc.CaretAt(doc.Pos{Node: it.Node.ID(), Offset: 0}))
			}
		}
		return doc.Collapsed(doc.CaretAt(doc.At(ref, from)))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

func openDisplayMath(c *policy.Ctx, _ vocab.Type, at policy.At[proseLead]) policy.Result {
	ref := at.Slot
	from, to := at.Fact.Outer.From.At, at.Fact.Outer.To.At
	in, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	if to < in.Len() {
		next, _ := utf8.DecodeRuneInString(in.Flat()[to:])
		if vocab.ClassOf(next)&(vocab.ClassWord|vocab.ClassDigit) != 0 {
			return policy.Pass
		}
	}
	r := c.Doc()
	block, ok := r.Node(ref.Node)
	if !ok {
		return policy.Pass
	}
	gp, gslot, index, ok := vocab.Index(r, block.ID())
	if !ok {
		return policy.Pass
	}
	ps, ok := vocab.SlotSpec(r, doc.SlotRef{Node: gp, Slot: gslot})
	if !ok || !ps.Blocks || ps.Accepts == nil || !ps.Accepts(profile.Math) {
		return policy.Pass
	}

	mathBlock := vocab.NewBlock(r.Schema(), profile.Math, profile.MathDialectAttrs(profile.DialectTeX))
	// When "dm" is the entire paragraph, replace the paragraph with the Math block.
	if block.Kind() == profile.Paragraph && from == 0 && to == in.Len() {
		res := policy.Do(func(tx *doc.Tx) error {
			// Delete "d" first so journal observers (e.g. rollback) see the exact deleted lead.
			if err := tx.Apply(doc.EditText{At: ref, From: from, To: to}); err != nil {
				return err
			}
			if err := tx.Apply(doc.Remove{IDs: []doc.ID{block.ID()}}); err != nil {
				return err
			}
			return tx.Apply(doc.Insert{Parent: gp, Slot: gslot, Index: index, Nodes: []*doc.Node{mathBlock}})
		})
		res.Then = func(r doc.Reader) doc.Selection {
			if c, ok := vocab.BlockCaret(r, doc.Pos{Node: gp, Slot: gslot, Offset: index}, vocab.Backward); ok {
				return doc.Collapsed(c)
			}
			return doc.Collapsed(doc.CaretAt(doc.Pos{Node: gp, Slot: gslot, Offset: index}))
		}
		res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
		return res
	}

	// Otherwise strip "d" from the paragraph and insert a Math block right after it.
	res := policy.Do(func(tx *doc.Tx) error {
		if err := tx.Apply(doc.EditText{At: ref, From: from, To: to}); err != nil {
			return err
		}
		return tx.Apply(doc.Insert{Parent: gp, Slot: gslot, Index: index + 1, Nodes: []*doc.Node{mathBlock}})
	})
	res.Then = func(r doc.Reader) doc.Selection {
		if c, ok := vocab.BlockCaret(r, doc.Pos{Node: gp, Slot: gslot, Offset: index + 1}, vocab.Backward); ok {
			return doc.Collapsed(c)
		}
		return doc.Collapsed(doc.CaretAt(doc.Pos{Node: gp, Slot: gslot, Offset: index + 1}))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

func expandMath(opts options) func(*policy.Ctx, vocab.Type, policy.At[*doc.Node]) policy.Result {
	return func(c *policy.Ctx, in vocab.Type, at policy.At[*doc.Node]) policy.Result {
		if !isTeXNode(at.Data) || in.Text == "" || strings.ContainsAny(in.Text, "\r\n") {
			return policy.Pass
		}
		ref := c.Head().Pos.Ref()
		content, ok := c.Inline(ref)
		if !ok {
			return policy.Pass
		}
		flat := content.Flat()
		off := c.Head().Pos.Offset
		if off < 0 || off > len(flat) {
			return policy.Pass
		}
		lineStart, lineEnd := vocab.LineAround(flat, off, off)
		lineBefore := flat[lineStart:off]
		lineAfter := flat[off:lineEnd]

		mode := mdshortcuts.InlineMathMode
		if at.Data.Kind() == profile.Math {
			mode = mdshortcuts.BlockMathMode
		}

		var exp mdshortcuts.Expansion
		matched := false
		if opts.autofraction && in.Text == "/" {
			exp, matched = mdshortcuts.Autofraction(lineStart, lineBefore)
		}
		if !matched && opts.math {
			exp, matched = defaultProgram().MatchChunks(mdshortcuts.ChunkInput{
				LineStart:     lineStart,
				Start:         off,
				End:           off,
				LineBefore:    lineBefore,
				LineAfter:     lineAfter,
				Typed:         in.Text,
				UseForcedMode: true,
				ForcedMode:    mode,
			})
		}
		if !matched {
			return policy.Pass
		}

		parsed := parseTemplate(exp.Template)
		caretOff := exp.Start + len(parsed.text)
		var remainingStops []int
		if len(parsed.stops) > 0 {
			caretOff = exp.Start + parsed.stops[0]
			for _, s := range parsed.stops[1:] {
				remainingStops = append(remainingStops, exp.Start+s)
			}
		}

		// Apply the expansion edit (and optional bracket auto-enlargement).
		var edits []vocab.Edit
		edits = append(edits, vocab.Ops(doc.EditText{
			At:    ref,
			From:  exp.Start,
			To:    exp.End,
			Items: []doc.Item{doc.TextItem(parsed.text, nil)},
		}))

		if opts.autoEnlarge {
			newLine := flat[lineStart:exp.Start] + parsed.text + flat[exp.End:lineEnd]
			caretInLine := caretOff - lineStart
			if enl, ok := mdshortcuts.FindAutoEnlargeBrackets(newLine, caretInLine); ok {
				absOpen := lineStart + enl.OpenPos
				absClose := lineStart + enl.ClosePos
				// Insert \right first (higher offset), then \left (lower offset).
				edits = append(edits,
					vocab.Ops(doc.EditText{At: ref, From: absClose, To: absClose, Items: []doc.Item{doc.TextItem(enl.RightPrefix, nil)}}),
					vocab.Ops(doc.EditText{At: ref, From: absOpen, To: absOpen, Items: []doc.Item{doc.TextItem(enl.LeftPrefix, nil)}}),
				)
				shift := len(enl.LeftPrefix)
				if caretOff >= absOpen {
					caretOff += shift
				}
				for i := range remainingStops {
					if remainingStops[i] >= absClose {
						remainingStops[i] += shift + len(enl.RightPrefix)
					} else if remainingStops[i] >= absOpen {
						remainingStops[i] += shift
					}
				}
			}
		}

		sel := doc.Collapsed(doc.CaretAt(doc.At(ref, caretOff)))
		res := policy.Result{
			Edits:     edits,
			Selection: &sel,
			Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
		}
		if len(remainingStops) > 0 {
			// Replace existing tab stops in this slot with the new expansion's stops.
			// Order 0 tracks the active placeholder's caret via BiasAfter so its
			// zero-width fact stays strictly inner to any surrounding {...} pair.
			res.DropKinds = []policy.AnnotationKind{TabStop}
			res.Annotate = append(res.Annotate, policy.Annotate{
				Kind:     TabStop,
				Anchor:   policy.PointAnchor(doc.At(ref, caretOff)),
				Data:     tabStopData{Order: 0},
				Lifetime: policy.WithView,
			})
			for i, sOff := range remainingStops {
				res.Annotate = append(res.Annotate, policy.Annotate{
					Kind:     TabStop,
					Anchor:   policy.PointAnchor(doc.At(ref, sOff)),
					Data:     tabStopData{Order: i + 1},
					Lifetime: policy.WithView,
				})
			}
		}
		return res
	}
}

func nextTabStop(c *policy.Ctx, _ vocab.Leave, _ policy.At[activeTabStops]) policy.Result {
	ref := c.Head().Pos.Ref()
	all := c.Annotations().Of(TabStop)
	var drop []policy.AnnotationID
	var future []policy.Annotation
	for _, a := range all {
		if a.Owner != ID || a.Anchor.From.Pos.Ref() != ref {
			continue
		}
		d, _ := a.Data.(tabStopData)
		if d.Order == 0 {
			drop = append(drop, a.ID)
			continue
		}
		future = append(future, a)
	}
	if len(future) == 0 {
		return policy.Pass
	}
	slices.SortFunc(future, func(a, b policy.Annotation) int {
		da, _ := a.Data.(tabStopData)
		db, _ := b.Data.(tabStopData)
		if da.Order != db.Order {
			return da.Order - db.Order
		}
		return a.Anchor.From.Offset - b.Anchor.From.Offset
	})
	head := c.Head()
	for i, a := range future {
		drop = append(drop, a.ID)
		target := doc.CaretAt(a.Anchor.From.Pos)
		if target != head {
			res := policy.Reveal(doc.Collapsed(target))
			res.Drop = drop
			// If more stops remain after this one, track the new active placeholder
			// with an Order 0 point anchor so it remains inner to any {...} pair.
			if i+1 < len(future) {
				res.Annotate = []policy.Annotate{{
					Kind:     TabStop,
					Anchor:   policy.PointAnchor(target.Pos),
					Data:     tabStopData{Order: 0},
					Lifetime: policy.WithView,
				}}
			}
			return res
		}
	}
	// All remaining stops were already at head: let navigation exit.
	return policy.Pass
}

func dismissTabStops(c *policy.Ctx, _ vocab.Dismiss, _ policy.At[activeTabStops]) policy.Result {
	ref := c.Head().Pos.Ref()
	var drop []policy.AnnotationID
	for _, a := range c.Annotations().Of(TabStop) {
		if a.Owner == ID && a.Anchor.From.Pos.Ref() == ref {
			drop = append(drop, a.ID)
		}
	}
	if len(drop) == 0 {
		return policy.Pass
	}
	return policy.Result{Drop: drop}
}

func dropForeignTabStops(c *policy.Ctx, _ []doc.Record) policy.Result {
	all := c.Annotations().Of(TabStop)
	if len(all) == 0 {
		return policy.Swallow
	}
	ref := c.Head().Pos.Ref()
	var drop []policy.AnnotationID
	for _, a := range all {
		if a.Owner == ID && a.Anchor.From.Pos.Ref() != ref {
			drop = append(drop, a.ID)
		}
	}
	if len(drop) == 0 {
		return policy.Swallow
	}
	return policy.Result{Drop: drop}
}

func validTabStop(r doc.Reader, a policy.Annotation) bool {
	p := a.Anchor.From.Pos
	n, ok := r.Node(p.Node)
	if !ok || p.Slot >= n.NumSlots() || !n.Slot(p.Slot).IsInline() {
		return false
	}
	return p.Offset >= 0 && p.Offset <= n.Slot(p.Slot).Len()
}
