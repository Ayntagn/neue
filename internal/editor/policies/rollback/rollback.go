// Package rollback implements 1-Backspace smart rollback: immediately after a
// live Markdown auto-transform (**bold**, *italic*, `code`, ~~strike~~,
// ==highlight==, [[wikilink]], [label](url), typography/smart quote, or LaTeX
// Suite math shortcut), pressing Backspace once restores the exact literal
// keystrokes instead of deleting a character.
//
// Rollback state is stored strictly on the view's annotations (per-engine,
// per-view, zero global state) with UntilNextIntent lifetime so any other
// intent automatically clears it.
package rollback

import (
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// ID is the policy's id.
const ID = "rollback"

// Pending marks a just-completed auto-transform that an immediate Backspace
// reverts to its literal keystrokes.
var Pending = policy.NewAnnotationKind("rollback.pending", false)

// Restored marks text just restored by rollback for the remainder of the
// transaction so PhaseCharacters rewrites (e.g. typography) spare it.
var Restored = policy.NewAnnotationKind("rollback.restored", false)

type rollbackKind uint8

const (
	rbReplaceText rollbackKind = iota + 1
	rbNodeToText
)

type rollbackEntry struct {
	Kind        rollbackKind
	Slot        doc.SlotRef
	From, To    int
	Literal     string
	CaretOffset int
	ClearMark   doc.MarkKind
	NodeID      doc.ID
	// OuterMarks holds the marks that stood outside the transformed span.
	ClearAllMarks bool
}

type armedFact struct{}
type sparedFact struct{}

// Policy is the 1-Backspace smart rollback policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	p.Annotation(Pending, validPending)
	p.Annotation(Restored, nil)

	// Emit a LevelFact at the caret when a Pending rollback exists so the
	// rollback rule runs innermost (before deletion/core crossings) with zero
	// cross-policy conflicts.
	armed := policy.Facts[armedFact](p, "armed")
	spared := policy.Facts[sparedFact](p, "spared", policy.Provides(bindSpared, vocab.RoleSyntax))
	p.Analyze(policy.Slots, analyze(armed, spared), []policy.FactID{armed.Kind(), spared.Kind()})

	policy.On(p, "rollback", policy.Deleting(vocab.ByGrapheme, vocab.Backward), armed.Inside(), doRollback).Caret().Range()
	p.Observe("observe-transform", policy.Trigger{}, observeTransform)

	p.Showcase(2600*time.Millisecond,
		policy.Types("Type --"),
		policy.Waits(600*time.Millisecond),
		policy.Presses(vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward}),
	)
}, policy.Label("policies.rollback"), policy.Description("policies.rollback.description"))

func bindSpared(at policy.At[sparedFact]) vocab.Syntax {
	return sparedSyntax{vocab.Span{Slot: at.Slot, From: at.Fact.Outer.From.At, To: at.Fact.Outer.To.At}}
}

type sparedSyntax struct{ span vocab.Span }

func (s sparedSyntax) Syntax() vocab.Span { return s.span }

func analyze(armed *policy.FactKind[armedFact], spared *policy.FactKind[sparedFact]) func(u *policy.Unit, e *policy.Emit) {
	return func(u *policy.Unit, e *policy.Emit) {
		if len(u.Annotations) == 0 {
			return
		}
		for _, a := range u.Annotations {
			if a.Owner != ID {
				continue
			}
			switch a.Kind {
			case Pending:
				e.Fact(armed.Span(a.Anchor.From.Offset, a.Anchor.To.Offset, armedFact{}))
			case Restored:
				e.Fact(spared.Span(a.Anchor.From.Offset, a.Anchor.To.Offset, sparedFact{}))
			}
		}
	}
}

func validPending(r doc.Reader, a policy.Annotation) bool {
	data, ok := a.Data.(rollbackEntry)
	if !ok {
		return false
	}
	if data.Kind == rbNodeToText {
		_, exists := r.Node(data.NodeID)
		return exists
	}
	n, ok := r.Node(data.Slot.Node)
	if !ok || data.Slot.Slot >= n.NumSlots() || !n.Slot(data.Slot.Slot).IsInline() {
		return false
	}
	in := n.Slot(data.Slot.Slot).Content()
	return data.From >= 0 && data.From <= data.To && data.To <= in.Len()
}

func doRollback(c *policy.Ctx, _ vocab.Delete, _ policy.At[armedFact]) policy.Result {
	all := c.Annotations().Of(Pending)
	var match *policy.Annotation
	head := c.Head()
	for i := len(all) - 1; i >= 0; i-- {
		a := all[i]
		if a.Owner == ID && a.Anchor.Touches(head) {
			cp := a
			match = &cp
			break
		}
	}
	if match == nil {
		return policy.Pass
	}
	data, ok := match.Data.(rollbackEntry)
	if !ok {
		return policy.Pass
	}

	switch data.Kind {
	case rbReplaceText:
		return rollbackText(c, match.ID, data)
	case rbNodeToText:
		return rollbackNode(c, match.ID, data)
	}
	return policy.Pass
}

func rollbackText(c *policy.Ctx, annID policy.AnnotationID, data rollbackEntry) policy.Result {
	in, ok := c.Inline(data.Slot)
	if !ok || data.From < 0 || data.To > in.Len() || data.From > data.To {
		return policy.Pass
	}
	var marks *doc.MarkSet
	spec, _ := vocab.SlotSpec(c.Doc(), data.Slot)
	if !spec.Literal {
		if data.From < in.Len() {
			if it, _, found := in.ItemAt(data.From); found && it.Marks != nil {
				marks = it.Marks
			}
		} else if data.From > 0 {
			if it, _, found := in.ItemAt(data.From - 1); found && it.Marks != nil {
				marks = it.Marks
			}
		}
		if marks != nil {
			if data.ClearAllMarks {
				marks = c.Doc().Marks().Empty()
			} else if data.ClearMark != 0 {
				marks = marks.Without(data.ClearMark)
			}
		}
	}

	var items []doc.Item
	if data.Literal != "" {
		items = []doc.Item{doc.TextItem(data.Literal, marks)}
	}
	caretOff := data.CaretOffset
	if caretOff < 0 {
		caretOff = data.From + len(data.Literal)
	}
	sel := doc.Collapsed(doc.CaretAt(doc.At(data.Slot, caretOff)))
	res := policy.Result{
		Edits:     []vocab.Edit{vocab.Ops(doc.EditText{At: data.Slot, From: data.From, To: data.To, Items: items})},
		Selection: &sel,
		Drop:      []policy.AnnotationID{annID},
		Annotate: []policy.Annotate{{
			Kind:     Restored,
			Anchor:   policy.Between(doc.At(data.Slot, data.From), doc.At(data.Slot, data.From+len(data.Literal))),
			Lifetime: policy.ForTransaction,
		}},
		Effects: []policy.Effect{{Kind: policy.EffectReveal}},
	}
	if !spec.Literal {
		if marks == nil {
			marks = c.Doc().Marks().Empty()
		}
		res.Pending = marks
	}
	return res
}

func rollbackNode(c *policy.Ctx, annID policy.AnnotationID, data rollbackEntry) policy.Result {
	r := c.Doc()
	parentID, slotIdx, index, ok := vocab.Index(r, data.NodeID)
	if !ok {
		return policy.Pass
	}
	parent, ok := r.Node(parentID)
	if !ok || slotIdx >= parent.NumSlots() {
		return policy.Pass
	}
	parentRef := doc.SlotRef{Node: parentID, Slot: slotIdx}

	// Inline node (e.g. Formula created by "mk"): replace with literal text.
	if parent.Slot(slotIdx).IsInline() {
		in := parent.Slot(slotIdx).Content()
		marks := vocab.InheritedMarks(r.Schema(), in, index)
		var items []doc.Item
		if data.Literal != "" {
			items = []doc.Item{doc.TextItem(data.Literal, marks)}
		}
		caretOff := index + len(data.Literal)
		sel := doc.Collapsed(doc.CaretAt(doc.At(parentRef, caretOff)))
		return policy.Result{
			Edits:     []vocab.Edit{vocab.Ops(doc.EditText{At: parentRef, From: index, To: index + 1, Items: items})},
			Selection: &sel,
			Drop:      []policy.AnnotationID{annID},
			Annotate: []policy.Annotate{{
				Kind:     Restored,
				Anchor:   policy.Between(doc.At(parentRef, index), doc.At(parentRef, caretOff)),
				Lifetime: policy.ForTransaction,
			}},
			Effects: []policy.Effect{{Kind: policy.EffectReveal}},
		}
	}

	// Block node (e.g. Math created by "dm"): replace with a plain paragraph holding literal.
	plain := vocab.NewBlock(r.Schema(), r.Schema().Plain(), doc.Attrs{}, doc.TextItem(data.Literal, nil))
	res := policy.Do(func(tx *doc.Tx) error {
		if err := tx.Apply(doc.Remove{IDs: []doc.ID{data.NodeID}}); err != nil {
			return err
		}
		return tx.Apply(doc.Insert{Parent: parentID, Slot: slotIdx, Index: index, Nodes: []*doc.Node{plain}})
	})
	res.Drop = []policy.AnnotationID{annID}
	res.Then = func(r doc.Reader) doc.Selection {
		pn, ok := r.Node(parentID)
		if ok && index < pn.Slot(slotIdx).Len() {
			ch := pn.Slot(slotIdx).Child(index)
			if ref, ok := vocab.FirstTextSlot(ch); ok {
				return doc.Collapsed(doc.CaretAt(doc.At(ref, len(data.Literal))))
			}
		}
		return doc.Collapsed(doc.CaretAt(doc.Pos{Node: parentID, Slot: slotIdx, Offset: index}))
	}
	res.Effects = []policy.Effect{{Kind: policy.EffectReveal}}
	return res
}

// observeTransform detects completed live auto-transforms on vocab.Type (and
// Tab-triggered LaTeX snippet expansions on vocab.Leave) and arms a single-shot
// Pending annotation at the resulting caret or pre-selected placeholder.
func observeTransform(c *policy.Ctx, records []doc.Record) policy.Result {
	sel := c.Selection()
	if sel.Kind != doc.SelectText {
		return policy.Swallow
	}
	lo, hi := sel.Ordered(c.Doc())
	if lo.Pos.Ref() != hi.Pos.Ref() {
		return policy.Swallow
	}
	head := sel.Head
	ref := head.Pos.Ref()

	if _, isLeave := c.Intent().(vocab.Leave); isLeave {
		if entry, ok := detectLatexLeaveTransform(c, records, ref); ok {
			return armAnchor(policy.Between(lo.Pos, hi.Pos), entry)
		}
		return policy.Swallow
	}

	in, ok := c.Intent().(vocab.Type)
	if !ok || in.Text == "" {
		return policy.Swallow
	}

	if !sel.IsCollapsed() {
		// Pre-selected default placeholder from a LaTeX snippet (e.g. dint -> a).
		if entry, ok := detectHandlerTransform(c, records, in.Text, ref, head.Pos.Offset, true); ok {
			return armAnchor(policy.Between(lo.Pos, hi.Pos), entry)
		}
		return policy.Swallow
	}

	// 1. Typography / smart-quote / character rewrites (PhaseCharacters).
	if entry, ok := detectPhaseCharacters(c, records, ref, head.Pos.Offset); ok {
		return arm(head.Pos, entry)
	}

	// 2. Node creation from typing shortcut (e.g. "mk" -> Formula, "dm" -> Math, "```" -> Code).
	if entry, ok := detectNodeTransform(c, records, in.Text, head.Pos); ok {
		return arm(head.Pos, entry)
	}

	// 3. Handler-level inline mark or snippet transforms (markdown, obsidian, latexsuite).
	if entry, ok := detectHandlerTransform(c, records, in.Text, ref, head.Pos.Offset, false); ok {
		return arm(head.Pos, entry)
	}

	// 4. Ghost-notation closing step (navigation.close stepping out of a mark's
	// closing sign when the user finishes typing **bold**, *italic*, `code`,
	// ~~strike~~, or ==highlight==).
	if entry, ok := detectClosedMarkStep(c, records, in.Text, head); ok {
		return arm(head.Pos, entry)
	}

	return policy.Swallow
}

func arm(at doc.Pos, entry rollbackEntry) policy.Result {
	return armAnchor(policy.PointAnchor(at), entry)
}

func armAnchor(anchor policy.Anchor, entry rollbackEntry) policy.Result {
	return policy.Result{
		DropKinds: []policy.AnnotationKind{Pending},
		Annotate: []policy.Annotate{{
			Kind:     Pending,
			Anchor:   anchor,
			Data:     entry,
			Lifetime: policy.UntilNextIntent,
		}},
	}
}

func detectLatexLeaveTransform(c *policy.Ctx, records []doc.Record, ref doc.SlotRef) (rollbackEntry, bool) {
	var textRecs []doc.Record
	for _, r := range records {
		if r.Origin.Phase != doc.PhaseHandler || r.Policy != "latexsuite" || r.Slot != ref {
			continue
		}
		if r.Kind == doc.RecordTextInserted || r.Kind == doc.RecordTextDeleted {
			textRecs = append(textRecs, r)
		}
	}
	if len(textRecs) == 0 {
		return rollbackEntry{}, false
	}
	in, ok := c.Inline(ref)
	if !ok {
		return rollbackEntry{}, false
	}
	cur := in.Flat()
	from, to, orig, ok := reconstructBefore(cur, textRecs, 0)
	if !ok || orig == "" || orig == cur[from:to] {
		return rollbackEntry{}, false
	}
	return rollbackEntry{
		Kind:        rbReplaceText,
		Slot:        ref,
		From:        from,
		To:          to,
		Literal:     orig,
		CaretOffset: from + len(orig),
	}, true
}

func detectPhaseCharacters(c *policy.Ctx, records []doc.Record, ref doc.SlotRef, caretOff int) (rollbackEntry, bool) {
	var charRecs []doc.Record
	for _, r := range records {
		if r.Origin.Phase == policy.PhaseCharacters && r.Slot == ref &&
			(r.Kind == doc.RecordTextInserted || r.Kind == doc.RecordTextDeleted) {
			charRecs = append(charRecs, r)
		}
	}
	if len(charRecs) == 0 {
		return rollbackEntry{}, false
	}
	in, ok := c.Inline(ref)
	if !ok {
		return rollbackEntry{}, false
	}
	cur := in.Flat()
	from, to, orig, ok := reconstructBefore(cur, charRecs, 0)
	if !ok || orig == cur[from:to] {
		return rollbackEntry{}, false
	}
	newCaret := caretOff + len(orig) - (to - from)
	if newCaret < from {
		newCaret = from + len(orig)
	}
	return rollbackEntry{
		Kind:        rbReplaceText,
		Slot:        ref,
		From:        from,
		To:          to,
		Literal:     orig,
		CaretOffset: newCaret,
	}, true
}

func detectNodeTransform(c *policy.Ctx, records []doc.Record, typed string, head doc.Pos) (rollbackEntry, bool) {
	var insertedNode doc.ID
	var deletedLead string
	for _, r := range records {
		if r.Origin.Phase != doc.PhaseHandler {
			continue
		}
		if r.Policy == "core" || r.Policy == "pairs" {
			continue
		}
		switch r.Kind {
		case doc.RecordNodesInserted:
			if len(r.Nodes) == 1 {
				insertedNode = r.Nodes[0]
			}
		case doc.RecordTextInserted:
			// Inline node insertion (e.g. "mk" -> Formula) records an empty-text
			// 1-unit insertion whose item in the slot holds the new child node.
			if r.To == r.From+1 && r.Text == "" {
				if in, ok := c.Inline(r.Slot); ok {
					if it, _, found := in.ItemAt(r.From); found && it.Node != nil {
						insertedNode = it.Node.ID()
					}
				}
			}
		case doc.RecordTextDeleted:
			deletedLead += r.Text
		}
	}
	if insertedNode == 0 || head.Node != insertedNode || deletedLead == "" {
		return rollbackEntry{}, false
	}
	return rollbackEntry{
		Kind:    rbNodeToText,
		NodeID:  insertedNode,
		Literal: deletedLead + typed,
	}, true
}

func detectHandlerTransform(c *policy.Ctx, records []doc.Record, typed string, ref doc.SlotRef, caretOff int, onlyLatex bool) (rollbackEntry, bool) {
	var textRecs []doc.Record
	var marked doc.MarkKind
	var policyName string
	for _, r := range records {
		if r.Origin.Phase != doc.PhaseHandler {
			continue
		}
		if r.Policy == "core" || r.Policy == "pairs" || r.Policy == "notation" || r.Policy == ID {
			continue
		}
		if onlyLatex && r.Policy != "latexsuite" {
			continue
		}
		if r.Slot != ref {
			continue
		}
		switch r.Kind {
		case doc.RecordTextInserted, doc.RecordTextDeleted:
			textRecs = append(textRecs, r)
			policyName = r.Policy
		case doc.RecordMarks:
			if len(r.Marks) > 0 {
				marked = r.Marks[0]
				policyName = r.Policy
			}
		}
	}
	if len(textRecs) == 0 || policyName == "" {
		return rollbackEntry{}, false
	}
	// Do not arm on markdown.openMark (which converts an opener as soon as the
	// first word character is typed, before the user has closed the mark).
	if policyName == "markdown" && marked == 0 {
		return rollbackEntry{}, false
	}
	in, ok := c.Inline(ref)
	if !ok {
		return rollbackEntry{}, false
	}
	cur := in.Flat()
	seedTo := 0
	if marked != 0 {
		seedTo = caretOff
	}
	from, to, orig, ok := reconstructBefore(cur, textRecs, seedTo)
	if !ok {
		return rollbackEntry{}, false
	}

	// Determine the exact literal keystrokes:
	// - When pairs pre-inserted a closing "]" or ")" that obsidian consumed,
	//   orig already includes the closing delimiter.
	// - Otherwise insert the typed trigger character at the end of the replaced
	//   trigger span (or before any trailing text preserved by auto-enlarge).
	literal := orig
	switch {
	case policyName == "obsidian" && typed == "]" && strings.HasPrefix(orig, "[[") && strings.HasSuffix(orig, "]]"):
		// Trailing auto-closed "]" was already in orig.
	case policyName == "obsidian" && typed == ")" && strings.HasPrefix(orig, "[") && strings.HasSuffix(orig, ")"):
		// Trailing auto-closed ")" was already in orig.
	case policyName == "latexsuite" && len(textRecs) > 2:
		// Multi-edit (e.g. snippet expansion + \left...\right bracket enlargement):
		// reconstructBefore restored the enclosing brackets; insert typed right
		// after the first edit's deleted trigger inside orig.
		if firstDel, ok := firstDeletedText(textRecs); ok {
			if idx := strings.Index(orig, firstDel); idx >= 0 {
				pos := idx + len(firstDel)
				literal = orig[:pos] + typed + orig[pos:]
			} else {
				literal = orig + typed
			}
		} else {
			literal = orig + typed
		}
	default:
		literal = orig + typed
	}

	if literal == cur[from:to] && marked == 0 {
		return rollbackEntry{}, false
	}
	// When obsidian replaced "[[target]]" with "<wikilink>target", clear the
	// bounded mark on the replaced range too.
	clearMark := marked
	if clearMark == 0 && policyName == "obsidian" && from < to {
		if it, _, found := in.ItemAt(from); found && it.Marks != nil {
			for _, m := range it.Marks.Marks() {
				if spec, ok := c.Doc().Schema().Mark(m.Kind); ok && (spec.Name == "wikilink" || spec.Name == "link" || spec.Name == "highlight") {
					clearMark = m.Kind
					break
				}
			}
		}
	}
	return rollbackEntry{
		Kind:        rbReplaceText,
		Slot:        ref,
		From:        from,
		To:          to,
		Literal:     literal,
		CaretOffset: from + len(literal),
		ClearMark:   clearMark,
	}, true
}

func firstDeletedText(recs []doc.Record) (string, bool) {
	for _, r := range recs {
		if r.Kind == doc.RecordTextDeleted && r.Text != "" {
			return r.Text, true
		}
	}
	return "", false
}

func detectClosedMarkStep(c *policy.Ctx, records []doc.Record, typed string, head doc.Caret) (rollbackEntry, bool) {
	if head.Stop != 0 || head.Pos.Offset <= 0 {
		return rollbackEntry{}, false
	}
	if typed != "*" && typed != "_" && typed != "`" && typed != "~" && typed != "=" {
		return rollbackEntry{}, false
	}
	// Must be a pure caret step (navigation.close stepping over a closing ghost),
	// with no document mutations in this transaction.
	sawSelection := false
	for _, r := range records {
		if r.Kind == doc.RecordSelection {
			sawSelection = true
			continue
		}
		return rollbackEntry{}, false
	}
	if !sawSelection {
		return rollbackEntry{}, false
	}
	ref := head.Pos.Ref()
	in, ok := c.Inline(ref)
	if !ok || head.Pos.Offset > in.Len() {
		return rollbackEntry{}, false
	}
	prevItem, _, ok := in.ItemAt(head.Pos.Offset - 1)
	if !ok || prevItem.Marks == nil || prevItem.Marks.Empty() {
		return rollbackEntry{}, false
	}
	var nextMarks *doc.MarkSet
	if head.Pos.Offset < in.Len() {
		if nextItem, _, ok := in.ItemAt(head.Pos.Offset); ok {
			nextMarks = nextItem.Marks
		}
	}

	schema := c.Doc().Schema()
	var closedKind doc.MarkKind
	var delim string
	for _, m := range prevItem.Marks.Marks() {
		if nextMarks != nil && nextMarks.Has(m.Kind) {
			continue
		}
		if spec, ok := schema.Mark(m.Kind); ok {
			if d, ok := markDelimiterForTyped(spec.Name, typed); ok {
				// Prefer the longer delimiter if both strong and emphasis end here.
				if len(d) > len(delim) {
					closedKind, delim = m.Kind, d
				}
			}
		}
	}
	if closedKind == 0 {
		return rollbackEntry{}, false
	}

	// Walk back to find the contiguous run of closedKind ending at head.Pos.Offset.
	runEnd := head.Pos.Offset
	runStart := runEnd
	for runStart > 0 {
		it, start, ok := in.ItemAt(runStart - 1)
		if !ok || it.Node != nil || it.Marks == nil || !it.Marks.Has(closedKind) {
			break
		}
		runStart = start
	}
	if runStart >= runEnd {
		return rollbackEntry{}, false
	}
	inner := in.FlatRange(runStart, runEnd)
	literal := delim + inner + delim
	return rollbackEntry{
		Kind:        rbReplaceText,
		Slot:        ref,
		From:        runStart,
		To:          runEnd,
		Literal:     literal,
		CaretOffset: runStart + len(literal),
		ClearMark:   closedKind,
	}, true
}

func markDelimiterForTyped(markName, typed string) (string, bool) {
	switch markName {
	case "strong":
		if typed == "*" || typed == "_" {
			return typed + typed, true
		}
	case "emphasis":
		if typed == "*" || typed == "_" {
			return typed, true
		}
	case "code":
		if typed == "`" {
			return "`", true
		}
	case "strike":
		if typed == "~" {
			return "~~", true
		}
	case "highlight":
		if typed == "=" {
			return "==", true
		}
	}
	return "", false
}

// reconstructBefore undoes a set of text records on the post-edit slot string
// cur, returning the bounding [from, to) span in cur and the exact pre-edit
// text of that span. doc.Tx maps every record's offsets into final (cur)
// coordinates, so processing right-to-left by From (with insertions undone
// before deletions at the same offset) keeps all remaining offsets exact.
func reconstructBefore(cur string, recs []doc.Record, seedTo int) (from, to int, orig string, ok bool) {
	ordered := slices.Clone(recs)
	slices.SortStableFunc(ordered, func(a, b doc.Record) int {
		if a.From != b.From {
			return b.From - a.From
		}
		// At the same offset, undo RecordTextInserted before RecordTextDeleted
		// so the inserted slice matches cur[From:To] before deleted text is spliced in.
		if a.Kind != b.Kind {
			if a.Kind == doc.RecordTextInserted {
				return -1
			}
			return 1
		}
		return 0
	})

	buf := cur
	// Track the bounding span [curFrom, curTo) in cur coordinates, plus the
	// cumulative length delta applied inside that span so we can slice buf.
	curFrom, curTo := len(cur), seedTo
	delta := 0
	for _, r := range ordered {
		switch r.Kind {
		case doc.RecordTextInserted:
			if r.From < 0 || r.To > len(buf) || r.From > r.To || buf[r.From:r.To] != r.Text {
				return 0, 0, "", false
			}
			d := r.To - r.From
			curFrom = min(curFrom, r.From)
			curTo = max(curTo, r.To)
			buf = buf[:r.From] + buf[r.To:]
			delta -= d
		case doc.RecordTextDeleted:
			if r.From < 0 || r.From > len(buf) {
				return 0, 0, "", false
			}
			curFrom = min(curFrom, r.From)
			curTo = max(curTo, r.From)
			buf = buf[:r.From] + r.Text + buf[r.From:]
			delta += len(r.Text)
		}
	}
	if curFrom > curTo || curFrom < 0 || curTo > len(cur) {
		return 0, 0, "", false
	}
	bufEnd := curTo + delta
	if bufEnd < curFrom || bufEnd > len(buf) {
		return 0, 0, "", false
	}
	return curFrom, curTo, buf[curFrom:bufEnd], true
}
