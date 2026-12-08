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
	// MatrixShortcuts enables Tab (& / exit) and Enter (\\) inside LaTeX matrix environments.
	MatrixShortcuts = policy.Bool("matrixShortcuts", true,
		policy.Label("settings.latexsuite.matrixShortcuts"),
		policy.Description("settings.latexsuite.matrixShortcuts.description"))
)

// TabStop marks a pending snippet tab stop inside a formula or math block.
var TabStop = policy.NewAnnotationKind("latexsuite.tabstop", false)

type tabStopData struct {
	Batch int // higher batch (inner/newer snippet) is visited first
	Order int // 0 = active stop, 1..N = future stops in order
}

type proseLead struct {
	Lead byte
}

type mathSlot struct{}

type matrixEnv struct {
	Env      string
	BodyFrom int
	BodyTo   int
	EndTo    int
}

type options struct {
	prose           bool
	math            bool
	autofraction    bool
	autoEnlarge     bool
	matrixShortcuts bool
}

// Policy is the LaTeX Suite policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	opts := options{
		prose:           policy.Get(p, ProseShortcuts),
		math:            policy.Get(p, MathShortcuts),
		autofraction:    policy.Get(p, Autofraction),
		autoEnlarge:     policy.Get(p, AutoEnlargeBrackets),
		matrixShortcuts: policy.Get(p, MatrixShortcuts),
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

	if opts.math || opts.autofraction || opts.matrixShortcuts {
		// Declaration order defines tie-break nesting at identical offsets
		// (higher FactID sits inner): mathScope < matrixKind < activeStops < manualKind.
		mathScope := policy.Facts[mathSlot](p, "math-slot")
		matrixKind := policy.Facts[matrixEnv](p, "matrix-env")
		activeStops := policy.Facts[activeTabStops](p, "tabstops")
		manualKind := policy.Facts[mdshortcuts.Expansion](p, "manual-snippet")

		p.Analyze(policy.Slots, analyzeMath(opts, mathScope, matrixKind, activeStops, manualKind),
			[]policy.FactID{mathScope.Kind(), matrixKind.Kind(), activeStops.Kind(), manualKind.Kind()},
			policy.Config(opts),
			policy.Where(func(u *policy.Unit) bool {
				return u.Owner.Kind() == profile.Formula || u.Owner.Kind() == profile.Math
			}))

		if opts.math || opts.autofraction {
			policy.On(p, "expand-math", policy.Intent[vocab.Type](), mathScope.Inside(), expandMath(opts))
			policy.On(p, "next-tabstop", policy.Intent[vocab.Leave](), activeStops.Inside(), nextTabStop).Caret().Range()
			policy.On(p, "dismiss-tabstops", policy.Intent[vocab.Dismiss](), activeStops.Inside(), dismissTabStops).Caret().Range()
		}
		if opts.math {
			policy.On(p, "manual-snippet", policy.Intent[vocab.Leave](), manualKind.Inside(), expandManualMath(opts))
		}
		if opts.matrixShortcuts {
			policy.On(p, "matrix-tab", policy.Intent[vocab.Leave](), matrixKind.Inside(), matrixTab)
			policy.On(p, "matrix-break", policy.Intent[vocab.Break](), matrixKind.Inside(), matrixBreak)
		}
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

func isTeXNode(n *doc.Node) bool {
	if n == nil || (n.Kind() != profile.Formula && n.Kind() != profile.Math) {
		return false
	}
	return profile.MathDialectOf(n) == profile.DialectTeX
}

type activeTabStops struct{}

var matrixEnvSet = func() map[string]bool {
	m := make(map[string]bool, len(mdshortcuts.DefaultMatrixEnvs))
	for _, env := range mdshortcuts.DefaultMatrixEnvs {
		m[env] = true
	}
	return m
}()

func analyzeMath(
	opts options,
	mathScope *policy.FactKind[mathSlot],
	matrixKind *policy.FactKind[matrixEnv],
	activeStops *policy.FactKind[activeTabStops],
	manualKind *policy.FactKind[mdshortcuts.Expansion],
) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		if !isTeXNode(u.Owner) {
			return
		}
		text := u.Text()
		n := len(text)
		if opts.math || opts.autofraction {
			e.Fact(mathScope.Span(0, n, mathSlot{}))
		}
		emitTabStopFacts(u, e, activeStops, n)
		if opts.matrixShortcuts {
			emitMatrixFacts(text, e, matrixKind)
		}
		if opts.math {
			mode := mdshortcuts.InlineMathMode
			if u.Owner.Kind() == profile.Math {
				mode = mdshortcuts.BlockMathMode
			}
			emitManualFacts(text, mode, e, manualKind)
		}
	}
}

func emitTabStopFacts(u *policy.Unit, e *policy.Emit, kind *policy.FactKind[activeTabStops], slotLen int) {
	hasFuture := false
	curBatch := -1
	curFrom, curTo := -1, -1
	for _, a := range u.Annotations {
		if a.Kind != TabStop || a.Owner != ID {
			continue
		}
		d, _ := a.Data.(tabStopData)
		if d.Order == 0 {
			if d.Batch >= curBatch {
				curBatch = d.Batch
				curFrom, curTo = a.Anchor.From.Offset, a.Anchor.To.Offset
			}
		} else {
			hasFuture = true
		}
	}
	if !hasFuture {
		return
	}
	// Emit a narrow fact over the active placeholder so next-tabstop sits
	// strictly inner to any enclosing pair fact (e.g. {a} inside \int_{a}^{b}),
	// plus a slot-wide fallback.
	if curFrom >= 0 && curFrom <= curTo && curTo <= slotLen {
		e.Fact(kind.Span(curFrom, curTo, activeTabStops{}))
	}
	e.Fact(kind.Span(0, slotLen, activeTabStops{}))
}

func emitMatrixFacts(text string, e *policy.Emit, kind *policy.FactKind[matrixEnv]) {
	type openEnv struct {
		env      string
		bodyFrom int
	}
	var stack []openEnv
	for i := 0; i < len(text); {
		if text[i] != '\\' {
			i++
			continue
		}
		if strings.HasPrefix(text[i:], `\begin{`) {
			if closeBrace := strings.IndexByte(text[i+7:], '}'); closeBrace >= 0 {
				env := text[i+7 : i+7+closeBrace]
				bodyFrom := i + 7 + closeBrace + 1
				if matrixEnvSet[env] {
					stack = append(stack, openEnv{env: env, bodyFrom: bodyFrom})
				}
				i = bodyFrom
				continue
			}
		} else if strings.HasPrefix(text[i:], `\end{`) {
			if closeBrace := strings.IndexByte(text[i+5:], '}'); closeBrace >= 0 {
				env := text[i+5 : i+5+closeBrace]
				endTo := i + 5 + closeBrace + 1
				if matrixEnvSet[env] {
					for j := len(stack) - 1; j >= 0; j-- {
						if stack[j].env == env {
							top := stack[j]
							stack = stack[:j]
							e.Fact(kind.Span(top.bodyFrom, i, matrixEnv{
								Env:      env,
								BodyFrom: top.bodyFrom,
								BodyTo:   i,
								EndTo:    endTo,
							}))
							break
						}
					}
				}
				i = endTo
				continue
			}
		}
		i++
	}
}

func emitManualFacts(text string, mode mdshortcuts.Mode, e *policy.Emit, kind *policy.FactKind[mdshortcuts.Expansion]) {
	prog := defaultProgram()
	lineStart := 0
	for lineStart <= len(text) {
		lineEnd := len(text)
		if nl := strings.IndexByte(text[lineStart:], '\n'); nl >= 0 {
			lineEnd = lineStart + nl
		}
		for i := lineStart + 1; i <= lineEnd; i++ {
			if !isASCIIWord(text[i-1]) || (i < lineEnd && isASCIIWord(text[i])) {
				continue
			}
			exp, ok := prog.MatchChunks(mdshortcuts.ChunkInput{
				LineStart:     lineStart,
				Start:         i,
				End:           i,
				LineBefore:    text[lineStart:i],
				LineAfter:     text[i:lineEnd],
				Typed:         "",
				UseForcedMode: true,
				ForcedMode:    mode,
			})
			if ok {
				e.Fact(kind.Span(i, i, exp))
			}
		}
		if lineEnd == len(text) {
			break
		}
		lineStart = lineEnd + 1
	}
}

func isASCIIWord(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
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

func expandMath(opts options) func(*policy.Ctx, vocab.Type, policy.At[mathSlot]) policy.Result {
	return func(c *policy.Ctx, in vocab.Type, at policy.At[mathSlot]) policy.Result {
		if !isTeXNode(at.Node) || in.Text == "" || strings.ContainsAny(in.Text, "\r\n") {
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
		if at.Node.Kind() == profile.Math {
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
		return applyExpansion(c, ref, flat, lineStart, lineEnd, exp, opts)
	}
}

func expandManualMath(opts options) func(*policy.Ctx, vocab.Leave, policy.At[mdshortcuts.Expansion]) policy.Result {
	return func(c *policy.Ctx, _ vocab.Leave, at policy.At[mdshortcuts.Expansion]) policy.Result {
		if !isTeXNode(at.Node) {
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
		exp := at.Data
		if exp.Start < lineStart || exp.End > lineEnd || exp.End != off {
			return policy.Pass
		}
		return applyExpansion(c, ref, flat, lineStart, lineEnd, exp, opts)
	}
}

func applyExpansion(c *policy.Ctx, ref doc.SlotRef, flat string, lineStart, lineEnd int, exp mdshortcuts.Expansion, opts options) policy.Result {
	parsed := parseTemplate(exp.Template)
	first := stopRange{from: exp.Start + len(parsed.text), to: exp.Start + len(parsed.text)}
	var remainingStops []stopRange
	if len(parsed.stops) > 0 {
		first = stopRange{from: exp.Start + parsed.stops[0].from, to: exp.Start + parsed.stops[0].to}
		for _, s := range parsed.stops[1:] {
			remainingStops = append(remainingStops, stopRange{from: exp.Start + s.from, to: exp.Start + s.to})
		}
	}

	var edits []vocab.Edit
	edits = append(edits, vocab.Ops(doc.EditText{
		At:    ref,
		From:  exp.Start,
		To:    exp.End,
		Items: []doc.Item{doc.TextItem(parsed.text, nil)},
	}))

	if opts.autoEnlarge {
		newLine := flat[lineStart:exp.Start] + parsed.text + flat[exp.End:lineEnd]
		caretInLine := first.from - lineStart
		if enl, ok := mdshortcuts.FindAutoEnlargeBrackets(newLine, caretInLine); ok {
			absOpen := lineStart + enl.OpenPos
			absClose := lineStart + enl.ClosePos
			// Insert \right first (higher offset), then \left (lower offset).
			edits = append(edits,
				vocab.Ops(doc.EditText{At: ref, From: absClose, To: absClose, Items: []doc.Item{doc.TextItem(enl.RightPrefix, nil)}}),
				vocab.Ops(doc.EditText{At: ref, From: absOpen, To: absOpen, Items: []doc.Item{doc.TextItem(enl.LeftPrefix, nil)}}),
			)
			shiftOff := func(p int) int {
				if p >= absClose {
					return p + len(enl.LeftPrefix) + len(enl.RightPrefix)
				}
				if p >= absOpen {
					return p + len(enl.LeftPrefix)
				}
				return p
			}
			first.from, first.to = shiftOff(first.from), shiftOff(first.to)
			for i := range remainingStops {
				remainingStops[i].from = shiftOff(remainingStops[i].from)
				remainingStops[i].to = shiftOff(remainingStops[i].to)
			}
		}
	}

	sel := stopSelection(ref, first.from, first.to)
	res := policy.Result{
		Edits:     edits,
		Selection: &sel,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
	if len(remainingStops) > 0 {
		// Nest new stops ahead of any outer snippet's remaining future stops (LIFO)
		// while dropping only previous active (Order 0) markers in this slot.
		nextBatch := 1
		for _, a := range c.Annotations().Of(TabStop) {
			if a.Owner != ID || a.Anchor.From.Pos.Ref() != ref {
				continue
			}
			d, _ := a.Data.(tabStopData)
			if d.Batch >= nextBatch {
				nextBatch = d.Batch + 1
			}
			if d.Order == 0 {
				res.Drop = append(res.Drop, a.ID)
			}
		}
		res.Annotate = append(res.Annotate, policy.Annotate{
			Kind:     TabStop,
			Anchor:   policy.Between(doc.At(ref, first.from), doc.At(ref, first.to)),
			Data:     tabStopData{Batch: nextBatch, Order: 0},
			Lifetime: policy.WithView,
		})
		for i, sr := range remainingStops {
			res.Annotate = append(res.Annotate, policy.Annotate{
				Kind:     TabStop,
				Anchor:   policy.Between(doc.At(ref, sr.from), doc.At(ref, sr.to)),
				Data:     tabStopData{Batch: nextBatch, Order: i + 1},
				Lifetime: policy.WithView,
			})
		}
	}
	return res
}

func stopSelection(ref doc.SlotRef, from, to int) doc.Selection {
	if from < to {
		return doc.TextRange(doc.CaretAt(doc.At(ref, from)), doc.CaretAt(doc.At(ref, to)))
	}
	return doc.Collapsed(doc.CaretAt(doc.At(ref, from)))
}

func nextTabStop(c *policy.Ctx, _ vocab.Leave, _ policy.At[activeTabStops]) policy.Result {
	if res, ok := stepTabStop(c); ok {
		return res
	}
	return policy.Pass
}

func stepTabStop(c *policy.Ctx) (policy.Result, bool) {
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
		return policy.Pass, false
	}
	slices.SortFunc(future, func(a, b policy.Annotation) int {
		da, _ := a.Data.(tabStopData)
		db, _ := b.Data.(tabStopData)
		if da.Batch != db.Batch {
			return db.Batch - da.Batch // higher batch (newer/inner snippet) first
		}
		if da.Order != db.Order {
			return da.Order - db.Order
		}
		return a.Anchor.From.Offset - b.Anchor.From.Offset
	})
	curSel := c.Selection()
	for i, a := range future {
		drop = append(drop, a.ID)
		want := stopSelection(ref, a.Anchor.From.Offset, a.Anchor.To.Offset)
		if want != curSel {
			res := policy.Reveal(want)
			res.Drop = drop
			if i+1 < len(future) {
				da, _ := a.Data.(tabStopData)
				res.Annotate = []policy.Annotate{{
					Kind:     TabStop,
					Anchor:   policy.Between(a.Anchor.From.Pos, a.Anchor.To.Pos),
					Data:     tabStopData{Batch: da.Batch, Order: 0},
					Lifetime: policy.WithView,
				}}
			}
			return res, true
		}
	}
	return policy.Pass, false
}

func matrixTab(c *policy.Ctx, _ vocab.Leave, at policy.At[matrixEnv]) policy.Result {
	if !isTeXNode(at.Node) {
		return policy.Pass
	}
	// If any pending snippet tab stops remain in this slot, step them first.
	if res, ok := stepTabStop(c); ok {
		return res
	}
	ref := c.Head().Pos.Ref()
	content, ok := c.Inline(ref)
	if !ok {
		return policy.Pass
	}
	flat := content.Flat()
	off := c.Head().Pos.Offset
	m := at.Data
	if off < m.BodyFrom || off > m.BodyTo || m.EndTo > len(flat) {
		return policy.Pass
	}

	lineStart, lineEnd := vocab.LineAround(flat, off, off)
	// On an empty trailing line right before \end{...} (with content earlier
	// in the environment), delete that empty line and jump right after \end{...}.
	if lineStart > m.BodyFrom &&
		strings.TrimSpace(flat[m.BodyFrom:lineStart]) != "" &&
		strings.TrimSpace(flat[lineStart:lineEnd]) == "" &&
		strings.TrimSpace(flat[lineEnd:m.BodyTo]) == "" {
		delFrom, delTo := lineStart, lineEnd
		if lineEnd < m.BodyTo && flat[lineEnd] == '\n' {
			delTo = lineEnd + 1
		} else if flat[lineStart-1] == '\n' {
			delFrom = lineStart - 1
		}
		exitOff := m.EndTo - (delTo - delFrom)
		sel := doc.Collapsed(doc.CaretAt(doc.At(ref, exitOff)))
		return policy.Result{
			Edits:     []vocab.Edit{vocab.Ops(doc.EditText{At: ref, From: delFrom, To: delTo})},
			Selection: &sel,
			Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
		}
	}

	const sep = " & "
	sel := doc.Collapsed(doc.CaretAt(doc.At(ref, off+len(sep))))
	return policy.Result{
		Edits:     []vocab.Edit{vocab.Ops(doc.EditText{At: ref, From: off, To: off, Items: []doc.Item{doc.TextItem(sep, nil)}})},
		Selection: &sel,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
}

func matrixBreak(c *policy.Ctx, _ vocab.Break, at policy.At[matrixEnv]) policy.Result {
	if !isTeXNode(at.Node) {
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
	ins := ` \\ `
	if at.Node.Kind() == profile.Math {
		lineStart, _ := vocab.LineAround(flat, off, off)
		ins = " \\\\\n" + leadingIndent(flat[lineStart:off])
	}
	sel := doc.Collapsed(doc.CaretAt(doc.At(ref, off+len(ins))))
	return policy.Result{
		Edits:     []vocab.Edit{vocab.Ops(doc.EditText{At: ref, From: off, To: off, Items: []doc.Item{doc.TextItem(ins, nil)}})},
		Selection: &sel,
		Effects:   []policy.Effect{{Kind: policy.EffectReveal}},
	}
}

func leadingIndent(line string) string {
	i := 0
	for i < len(line) && (line[i] == ' ' || line[i] == '\t') {
		i++
	}
	return line[:i]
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

func dropForeignTabStops(c *policy.Ctx, records []doc.Record) policy.Result {
	all := c.Annotations().Of(TabStop)
	if len(all) == 0 {
		return policy.Swallow
	}
	ref := c.Head().Pos.Ref()
	rolledBack := false
	for _, r := range records {
		if r.Policy == "rollback" && r.Slot == ref {
			rolledBack = true
			break
		}
	}
	var drop []policy.AnnotationID
	for _, a := range all {
		if a.Owner == ID && (a.Anchor.From.Pos.Ref() != ref || rolledBack) {
			drop = append(drop, a.ID)
		}
	}
	if len(drop) == 0 {
		return policy.Swallow
	}
	return policy.Result{Drop: drop}
}

func validTabStop(r doc.Reader, a policy.Annotation) bool {
	from, to := a.Anchor.From.Pos, a.Anchor.To.Pos
	if from.Ref() != to.Ref() {
		return false
	}
	n, ok := r.Node(from.Node)
	if !ok || from.Slot >= n.NumSlots() || !n.Slot(from.Slot).IsInline() {
		return false
	}
	slotLen := n.Slot(from.Slot).Len()
	return from.Offset >= 0 && from.Offset <= to.Offset && to.Offset <= slotLen
}
