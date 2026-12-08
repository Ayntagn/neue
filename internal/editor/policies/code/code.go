// Package code is the code policy: a code block's text is coloured by
// the language its info string names, the word after its opening fence,
// or detected from its text when none is named, using limn to tokenize
// the slot as a whole.
package code

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/ekesti/limn"
	"github.com/ekesti/limn/lang"
)

// ID is the policy's id.
const ID = "code"

var tokenGroups = [limn.KindCount]vocab.Group{
	limn.Keyword:     profile.GroupCodeKeyword,
	limn.Type:        profile.GroupCodeType,
	limn.Constant:    profile.GroupCodeConstant,
	limn.Number:      profile.GroupCodeNumber,
	limn.String:      profile.GroupCodeString,
	limn.Escape:      profile.GroupCodeEscape,
	limn.Comment:     profile.GroupCodeComment,
	limn.Func:        profile.GroupCodeFunc,
	limn.Variable:    profile.GroupCodeVariable,
	limn.Property:    profile.GroupCodeProperty,
	limn.Operator:    profile.GroupCodeOperator,
	limn.Punctuation: profile.GroupCodePunctuation,
	limn.Section:     profile.GroupCodeSection,
	limn.Inserted:    profile.GroupCodeInserted,
	limn.Deleted:     profile.GroupCodeDeleted,
	limn.Error:       profile.GroupCodeError,
}

// Policy is the code policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	tok := policy.Facts[vocab.Group](p, "token", policy.StylesBy(func(g vocab.Group) vocab.Group { return g }))
	focus := policy.Facts[vocab.Group](p, "focus", policy.StylesBy(func(g vocab.Group) vocab.Group { return g }))
	hint := policy.Facts[string](p, "hint", policy.Projects())

	p.Analyze(policy.Slots, func(u *policy.Unit, e *policy.Emit) {
		reg := lang.All()
		text := u.Text()
		info := profile.CodeInfo(u.Owner)
		language := profile.CodeLanguage(info)
		if idx := strings.IndexByte(language, '{'); idx > 0 {
			language = language[:idx]
		}
		if language == "" {
			language = limn.Detect(text)
			if info == "" && language != "" && language != "plain" {
				hint.Glyph(e, 0, policy.Glyph{
					Spelling: vocab.Spelling(language),
					Attach:   policy.AttachBefore,
					Groups:   []vocab.Group{profile.GroupCodeHint},
					Virtual:  true,
				}, language)
			}
		}
		reg.EachToken(text, language, func(t limn.Token) {
			if g := tokenGroups[t.Kind]; g != 0 {
				e.Fact(tok.Span(int(t.Start), int(t.End), g))
			}
		})

		cf := ParseCodeFocus(info, text)
		if cf.HasFocus || len(cf.Highlighted) > 0 {
			spans := splitLineSpans(text)
			for i, sp := range spans {
				if sp.start >= sp.end {
					continue
				}
				ln := i + 1
				if cf.HasFocus {
					if cf.Focused[ln] {
						e.Fact(focus.Span(sp.start, sp.end, profile.GroupCodeFocus))
					} else {
						e.Fact(focus.Span(sp.start, sp.end, profile.GroupCodeUnfocused))
					}
				}
				if cf.Highlighted[ln] {
					e.Fact(focus.Span(sp.start, sp.end, profile.GroupCodeHighlight))
				}
			}
			for _, cm := range cf.Comments {
				if cm.Start < cm.End {
					e.Fact(focus.Span(cm.Start, cm.End, profile.GroupCodeFocusComment))
				}
			}
		}
	}, []policy.FactID{tok.Kind(), focus.Kind(), hint.Kind()}, policy.Where(func(u *policy.Unit) bool {
		return u.Owner.Kind() == profile.Code
	}))

	// Return in code starts the new line where the line it leaves starts,
	// a level in after an opening bracket.
	policy.On(p, "indent-new-line", policy.Intent[vocab.Break](), policy.Node(profile.Code).Own(), newLine)

	// Toggle Line Focus toggles focus on the caret/selection's line(s) inside
	// a code block, removing any inline [!code focus] comment or updating the
	// canonical focus=... fence metadata.
	p.Command("code.toggleFocus", "commands.toggleCodeFocus", profile.ToggleCodeFocus{}, policy.Key("primary+alt+l"),
		policy.Offer(profile.CodeOffers, 0, ""))
	policy.On(p, "toggle-focus", policy.Intent[profile.ToggleCodeFocus](), policy.Node(profile.Code).Own(), toggleFocus).Caret().Range()
}, policy.Label("policies.code"), policy.Description("policies.code.description"))

// closers are the brackets a line ending in an opener is a level in after,
// and the closer that ends that level.
var closers = map[byte]byte{'{': '}', '(': ')', '[': ']'}

// newLine breaks the line at the selection, the new line indented as the
// line it leaves: one level further after an opening bracket, and with
// the bracket's closer right after the caret, that closer put on a line of
// its own at the line's indentation. Without indentation to carry, the
// line break is core's, which leaves the block from its empty last lines.
func newLine(c *policy.Ctx, _ vocab.Break, _ policy.At[*doc.Node]) policy.Result {
	from, to := c.Range()
	in, ok := c.Inline(from.Ref())
	if !ok || to.Ref() != from.Ref() {
		return policy.Pass
	}
	text := in.Flat()
	start := strings.LastIndexByte(text[:from.Offset], '\n') + 1
	head := text[start:from.Offset]
	indent := head[:len(head)-len(strings.TrimLeft(head, " \t"))]
	before := strings.TrimRight(head, " \t")
	next := indent
	var after string
	if n := len(before); n > 0 {
		if closer, ok := closers[before[n-1]]; ok {
			next += profile.SourceIndent
			if to.Offset < len(text) && text[to.Offset] == closer {
				after = "\n" + indent
			}
		}
	}
	if next == "" {
		return policy.Pass
	}
	line := "\n" + next
	res := policy.Do(vocab.Ops(doc.EditText{At: from.Ref(), From: from.Offset, To: to.Offset,
		Items: []doc.Item{doc.TextItem(line+after, nil)}}))
	sel := doc.Collapsed(doc.CaretAt(doc.At(from.Ref(), from.Offset+len(line))))
	res.Selection = &sel
	return res
}

// toggleFocus toggles line focus for the line(s) covered by the caret or
// selection inside a code block. Lines carrying an inline `[!code focus]`
// comment have that comment removed; otherwise the fence info string's
// canonical `focus=...` range list is updated cleanly.
func toggleFocus(c *policy.Ctx, _ profile.ToggleCodeFocus, at policy.At[*doc.Node]) policy.Result {
	from, to := c.Range()
	if from.Ref() != to.Ref() || at.Data == nil || at.Data.Kind() != profile.Code {
		return policy.Pass
	}
	in, ok := c.Inline(from.Ref())
	if !ok {
		return policy.Pass
	}
	text := in.Flat()
	info := profile.CodeInfo(at.Data)

	startLine := 1 + strings.Count(text[:from.Offset], "\n")
	endOff := to.Offset
	if endOff > from.Offset && endOff <= len(text) && text[endOff-1] == '\n' {
		endOff--
	}
	endLine := 1 + strings.Count(text[:endOff], "\n")

	cf := ParseCodeFocus(info, text)

	// Collect any inline focus comments on the targeted line(s).
	var inlineHits []CodeFocusComment
	for _, cm := range cf.Comments {
		if cm.Line >= startLine && cm.Line <= endLine {
			inlineHits = append(inlineHits, cm)
		}
	}

	if len(inlineHits) > 0 {
		// Remove inline [!code focus] comments in reverse byte order so earlier
		// offsets remain valid.
		ops := make([]doc.Op, 0, len(inlineHits))
		newFrom, newTo := from.Offset, to.Offset
		for i := len(inlineHits) - 1; i >= 0; i-- {
			cm := inlineHits[i]
			ops = append(ops, doc.EditText{At: from.Ref(), From: cm.Start, To: cm.End})
			delta := cm.End - cm.Start
			newFrom = adjustDeletedOffset(newFrom, cm.Start, cm.End, delta)
			newTo = adjustDeletedOffset(newTo, cm.Start, cm.End, delta)
		}
		edits := []vocab.Edit{vocab.Ops(ops...)}
		// Also drop any overlapping line numbers from fence focus=... if present.
		fenceChanged := false
		for _, cm := range inlineHits {
			if cf.FenceFocused[cm.Line] {
				delete(cf.FenceFocused, cm.Line)
				fenceChanged = true
			}
		}
		if fenceChanged {
			newInfo := updateInfoFocus(info, cf.FenceFocused)
			attrs := doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text(newInfo)})
			edits = append(edits, vocab.SetAttrs(at.Data.ID(), c.Doc().Schema().Canonical(profile.Code, attrs)))
		}
		sel := doc.Collapsed(doc.CaretAt(doc.At(from.Ref(), newFrom)))
		if !c.Selection().IsCollapsed() {
			sel = doc.TextRange(doc.CaretAt(doc.At(from.Ref(), newFrom)), doc.CaretAt(doc.At(from.Ref(), newTo)))
		}
		return policy.Result{Edits: edits, Selection: &sel}
	}

	// Update canonical focus=... in FieldInfo.
	nextFocused := make(map[int]bool, len(cf.FenceFocused)+endLine-startLine+1)
	for ln := range cf.FenceFocused {
		nextFocused[ln] = true
	}
	allFocused := true
	for ln := startLine; ln <= endLine; ln++ {
		if !nextFocused[ln] {
			allFocused = false
			break
		}
	}
	for ln := startLine; ln <= endLine; ln++ {
		if allFocused {
			delete(nextFocused, ln)
		} else {
			nextFocused[ln] = true
		}
	}
	newInfo := updateInfoFocus(info, nextFocused)
	attrs := doc.MakeAttrs(doc.Field{Num: profile.FieldInfo, Value: doc.Text(newInfo)})
	return policy.Do(vocab.SetAttrs(at.Data.ID(), c.Doc().Schema().Canonical(profile.Code, attrs)))
}

func adjustDeletedOffset(off, delStart, delEnd, delta int) int {
	switch {
	case off >= delEnd:
		return off - delta
	case off > delStart:
		return delStart
	default:
		return off
	}
}
