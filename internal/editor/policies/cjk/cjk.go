// Package cjk is the CJK policy: a Script rewrite that refines punctuation
// width by local CJK script context and spaces adjacent CJK and Latin text. It
// reacts only to text typed or committed by an IME.
package cjk

import (
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// ID is the policy's id.
const ID = "cjk"

// Options.
var (
	// Punctuation gives ASCII punctuation a full width on a CJK line.
	Punctuation = policy.Bool("punctuation", true, policy.Label("settings.cjk.punctuation"), policy.Description("settings.cjk.punctuation.description"))
	// Spacing puts one space between adjacent CJK and Latin text.
	Spacing = policy.Bool("spacing", true, policy.Label("settings.cjk.spacing"), policy.Description("settings.cjk.spacing.description"))
)

var textEdits = []doc.RecordKind{doc.RecordTextInserted, doc.RecordTextDeleted}

type options struct {
	punctuation, spacing bool
}

// Policy is the cjk policy.
var Policy = policy.Define(ID, func(p *policy.P) {
	opts := options{
		punctuation: policy.Get(p, Punctuation),
		spacing:     policy.Get(p, Spacing),
	}
	p.Rewrite("script", policy.PhaseScript).
		Trigger(policy.Trigger{
			Kinds:   []doc.RecordKind{doc.RecordTextInserted},
			Classes: []doc.OriginClass{doc.OriginTyping},
		}).
		Extent(policy.ChangedRanges).
		// What spells structure still to come, as a list's "1." before CJK
		// text, is its policy's text: "1。" is a marker no parser reads.
		Spares(vocab.RoleSyntax).
		Produces(textEdits...).
		Do(func(c *policy.Ctx, site policy.Site) policy.Result {
			return rewrite(c, site, opts)
		})

	// The card's demonstration, played by the engine itself.
	p.Showcase(2400*time.Millisecond,
		policy.Types("今天用Go写代码,很开心."),
	)
}, policy.Label("policies.cjk"), policy.Description("policies.cjk.description"))

type span struct{ from, to int }

func rewrite(c *policy.Ctx, site policy.Site, opts options) policy.Result {
	spec, ok := vocab.SlotSpec(c.Doc(), site.Slot)
	if !ok || spec.Literal {
		return policy.Swallow
	}
	in, ok := c.Inline(site.Slot)
	if !ok {
		return policy.Swallow
	}
	flat := in.Flat()
	deferSpaceAt := leadingParagraphDigitsEnd(flat, site.From, site.To)
	changes := vocab.RefineChanges(c.Doc().Schema(), site.Slot, in, site.From, site.To, site.Spared, func(stretch vocab.Runes, at int) (vocab.Runes, bool) {
		return refine(stretch, at, deferSpaceAt, opts)
	})
	if len(changes) == 0 {
		return policy.Swallow
	}
	res := policy.Do(vocab.EditsOfChanges(site.Slot, changes)...)
	if c.Selection().IsCollapsed() && c.Head().Pos.Ref() == site.Slot && c.Head().Stop == 0 {
		mapped := vocab.MapOffsetThroughChanges(c.Head().Pos.Offset, changes, true)
		res = res.With(doc.Collapsed(doc.CaretAt(doc.At(site.Slot, mapped))))
	}
	return res
}

// leadingParagraphDigitsEnd reports the end byte offset of 1–9 ASCII digits at
// the start of the line holding [from, to) when the typed edit just ended at
// those digits (before existing text), so "1" or "12" typed at the start of a
// CJK line is not separated from its upcoming "." or ")" marker.
func leadingParagraphDigitsEnd(flat string, from, to int) int {
	lineStart, lineEnd := vocab.LineAround(flat, from, to)
	digitEnd := lineStart
	for digitEnd < lineEnd && digitEnd-lineStart < 9 && flat[digitEnd] >= '0' && flat[digitEnd] <= '9' {
		digitEnd++
	}
	if digitEnd > lineStart && to == digitEnd {
		return digitEnd
	}
	return -1
}

func refine(cells vocab.Runes, at, deferSpaceAt int, opts options) (vocab.Runes, bool) {
	cells = slices.Clone(cells)
	before := cells.Text()
	urls := urlRanges(cells)
	if opts.punctuation {
		cells = punctuationWidth(cells, urls)
		urls = urlRanges(cells)
	}
	if opts.spacing {
		cells = cjkLatinSpacing(cells, at, deferSpaceAt, urls)
	}
	return cells, cells.Text() != before
}

var fullwidth = map[rune]rune{
	',': '，',
	'.': '。',
	':': '：',
	';': '；',
	'!': '！',
	'?': '？',
	'(': '（',
	')': '）',
}

// punctuationWidth gives ASCII punctuation full width only in local CJK script
// context (never across English clauses that happen to share a line with CJK)
// and outside URLs, decimals, and pending clock punctuation. Balanced
// parentheses follow the script of what they enclose so English "(test)" on
// a CJK line stays ASCII while "(测试)" becomes "（测试）".
func punctuationWidth(cells vocab.Runes, urls []span) vocab.Runes {
	parenMatched := make([]bool, len(cells))
	parenCJK := make([]bool, len(cells))
	var openStack []int
	for i, cell := range cells {
		if inSpans(urls, i) {
			continue
		}
		switch cell.R {
		case '(':
			openStack = append(openStack, i)
		case ')':
			if len(openStack) > 0 {
				openIdx := openStack[len(openStack)-1]
				openStack = openStack[:len(openStack)-1]
				hasCJK := hasCJKBetween(cells, openIdx+1, i)
				parenMatched[openIdx] = true
				parenMatched[i] = true
				parenCJK[openIdx] = hasCJK
				parenCJK[i] = hasCJK
			}
		}
	}

	for i, cell := range cells {
		want, ok := fullwidth[cell.R]
		if !ok || inSpans(urls, i) {
			continue
		}
		switch cell.R {
		case '(':
			if parenMatched[i] {
				if !parenCJK[i] {
					continue
				}
			} else if !(i+1 < len(cells) && cjkLetter(cells[i+1].R)) {
				continue
			}
		case ')':
			if parenMatched[i] {
				if !parenCJK[i] {
					continue
				}
			} else if !localCJKContext(cells, i) {
				continue
			}
		default:
			if numericException(cells, i) || deferredException(cells, i) || !localCJKContext(cells, i) {
				continue
			}
		}
		cells[i].R = want
	}
	return cells
}

func hasCJKBetween(cells vocab.Runes, from, to int) bool {
	for i := from; i < to; i++ {
		if vocab.IsCJK(cells[i].R) {
			return true
		}
	}
	return false
}

func localCJKContext(cells vocab.Runes, i int) bool {
	for j := i - 1; j >= 0; j-- {
		r := cells[j].R
		if strings.ContainsRune("”’」』）】》〉〕］｝", r) {
			continue
		}
		if vocab.IsCJK(r) {
			return true
		}
		break
	}
	return i+1 < len(cells) && cjkLetter(cells[i+1].R)
}

func numericException(cells vocab.Runes, i int) bool {
	if i == 0 || i+1 >= len(cells) {
		return false
	}
	return unicode.IsDigit(cells[i-1].R) && unicode.IsDigit(cells[i+1].R)
}

// deferredException keeps punctuation that might start a decimal, time or
// URL intact until the character after it proves which it is.
func deferredException(cells vocab.Runes, i int) bool {
	if i == 0 {
		return false
	}
	if unicode.IsDigit(cells[i-1].R) && i+1 == len(cells) {
		return true
	}
	if cells[i].R != ':' {
		return false
	}
	j := i - 1
	for j >= 0 && schemeRune(cells[j].R) {
		j--
	}
	if j == i-1 || j+1 >= i || !unicode.IsLetter(cells[j+1].R) {
		return false
	}
	return i+1 == len(cells) || cells[i+1].R == '/'
}

// cjkLatinSpacing inserts one space at either direction of CJK/Latin
// adjacency. Punctuation, URL interiors, and paragraph-leading digits
// being typed before CJK text are not boundaries.
func cjkLatinSpacing(cells vocab.Runes, at, deferSpaceAt int, urls []span) vocab.Runes {
	out := make(vocab.Runes, 0, len(cells)+8)
	pos := at
	for i, cell := range cells {
		pos += utf8.RuneLen(cell.R)
		out = append(out, cell)
		if i+1 >= len(cells) || inSpans(urls, i) && inSpans(urls, i+1) {
			continue
		}
		if deferSpaceAt >= 0 && pos == deferSpaceAt {
			continue
		}
		next := cells[i+1].R
		if cjkLetter(cell.R) && latinLike(next) || latinLike(cell.R) && cjkLetter(next) {
			out = append(out, vocab.StyledRune{R: ' ', Marks: cell.Marks})
		}
	}
	return out
}

// cjkLetter is a CJK letter; latinLike a letter or digit outside CJK.
func cjkLetter(r rune) bool {
	return vocab.ClassOf(r)&(vocab.ClassWord|vocab.ClassDigit|vocab.ClassCJK) == vocab.ClassWord|vocab.ClassCJK
}

func latinLike(r rune) bool {
	return vocab.ClassOf(r)&(vocab.ClassWord|vocab.ClassCJK) == vocab.ClassWord
}

func inSpans(spans []span, at int) bool {
	for _, s := range spans {
		if s.from <= at && at < s.to {
			return true
		}
	}
	return false
}

// urlRanges finds scheme URLs and www addresses. Trailing sentence
// punctuation is left outside the protected range.
func urlRanges(cells vocab.Runes) []span {
	var out []span
	for i := 0; i < len(cells); i++ {
		if i > 0 && schemeRune(cells[i-1].R) {
			continue
		}
		start := i
		if cells.HasPrefix(i, "www.") {
			i += len("www.")
		} else {
			j := i
			for j < len(cells) && schemeRune(cells[j].R) {
				j++
			}
			if j == i {
				continue
			}
			letters := false
			for _, c := range cells[i:j] {
				letters = letters || unicode.IsLetter(c.R)
			}
			if !letters || !cells.HasPrefix(j, "://") {
				continue
			}
			i = j + len("://")
		}
		end := i
		for end < len(cells) && !unicode.IsSpace(cells[end].R) && !vocab.IsCJK(cells[end].R) {
			end++
		}
		if end < len(cells) {
			for end > i && strings.ContainsRune(".,;:!?", cells[end-1].R) {
				end--
			}
		}
		if end > start {
			out = append(out, span{start, end})
		}
		i = end - 1
	}
	return out
}

func schemeRune(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' ||
		r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.'
}
