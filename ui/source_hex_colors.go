package ui

import (
	"regexp/syntax"
	"slices"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// The pinned Markdown and fenced-language lexers leave this kind unused.
const sourceHexToken = editor.TokenInvalid

var (
	sourceMarkdownExpandedHex  = sourceMarkdownHexLanguage(false)
	sourceMarkdownCollapsedHex = sourceMarkdownHexLanguage(true)
)

type sourceHexColors struct {
	draft       *editor.Buffer
	version     uint64
	collapsed   bool
	maskedTheme editor.Theme
	maskedFence editor.Theme
}

func (tab *workspaceTab) applySourceHexColors(language *editor.Language) {
	if language != sourceMarkdownExpandedHex && language != sourceMarkdownCollapsedHex {
		tab.sourceHex = sourceHexColors{}
		tab.code.TextBackgrounds = nil
		return
	}
	cache := &tab.sourceHex
	snapshot, change, local := tab.draft.SingleChangeSince(cache.version)
	collapsed := language == sourceMarkdownCollapsedHex
	sameMode := cache.draft == tab.draft && cache.collapsed == collapsed
	switch {
	case !sameMode || cache.version != snapshot.Version() && !local:
		tab.code.TextBackgrounds = sourceHexRanges(tab.textForSnapshot(snapshot), collapsed)
	case local:
		tab.updateSourceHexLines(snapshot, change, collapsed)
	}
	cache.draft, cache.version, cache.collapsed = tab.draft, snapshot.Version(), collapsed
	if len(tab.code.TextBackgrounds) > 0 {
		theme := &cache.maskedTheme
		*theme = *tab.code.Theme
		// MyGo treats zero-alpha token styles as the theme foreground.
		// At minimum alpha, use the canvas ink so a transparent swatch
		// does not leave a contrasting glyph.
		mask := theme.Background
		mask.A = 1
		theme.Tokens[sourceHexToken] = editor.TokenStyle{Color: mask}
		if theme.FencedCodeColors != nil {
			fenced := &cache.maskedFence
			*fenced = *theme.FencedCodeColors
			mask = fenced.Background
			mask.A = 1
			fenced.Tokens[sourceHexToken] = editor.TokenStyle{Color: mask}
			theme.FencedCodeColors = fenced
		}
		tab.code.Theme = theme
	}
}

// Matches cannot cross a newline. Keep the swatches outside the affected
// lines and shift the suffix by the replacement's byte delta.
func (tab *workspaceTab) updateSourceHexLines(snapshot editor.Snapshot, change editor.Change, collapsed bool) {
	start := snapshot.LineStart(snapshot.LineOf(change.NewStart))
	end := snapshot.LineEnd(snapshot.LineOf(change.NewEnd))
	delta := change.NewEnd - change.OldEnd
	var lines string
	if start == 0 && end == snapshot.Len() {
		lines = tab.textForSnapshot(snapshot)
	} else {
		lines = tab.metricDraft(snapshot).Slice(start, end)
	}
	var scratch [4]editor.TextBackground
	updated := appendSourceHexRanges(scratch[:0], lines, collapsed)
	for i := range updated {
		updated[i].Start += start
		updated[i].End += start
	}
	ranges := tab.code.TextBackgrounds
	at := func(offset int) int {
		i, _ := slices.BinarySearchFunc(ranges, offset, func(r editor.TextBackground, offset int) int {
			return r.Start - offset
		})
		return i
	}
	first, last := at(start), at(end-delta)
	if delta != 0 {
		for i := last; i < len(ranges); i++ {
			ranges[i].Start += delta
			ranges[i].End += delta
		}
	}
	tab.code.TextBackgrounds = slices.Replace(ranges, first, last, updated...)
}

// EV-UI-260 / EV-UI-262: a swatch covers the hash, or the complete literal
// when collapsed. Both use the original UTF-8 byte positions.
func sourceHexRanges(text string, collapsed bool) []editor.TextBackground {
	return appendSourceHexRanges(nil, text, collapsed)
}

func appendSourceHexRanges(ranges []editor.TextBackground, text string, collapsed bool) []editor.TextBackground {
	for pos := 0; pos < len(text); {
		hash := strings.IndexByte(text[pos:], '#')
		if hash < 0 {
			break
		}
		start := pos + hash
		pos = start + 1
		for pos < len(text) && pos-start <= 8 && strings.IndexByte("0123456789abcdefABCDEF", text[pos]) >= 0 {
			pos++
		}
		switch pos - start {
		case 4, 5, 7, 9:
		default:
			continue
		}
		if pos < len(text) && syntax.IsWordChar(rune(text[pos])) {
			continue
		}
		end := pos
		if !collapsed {
			end = start + 1
		}
		ranges = append(ranges, editor.TextBackground{Start: start, End: end, Color: mygoui.Hex(text[start:pos])})
	}
	return ranges
}

func sourceMarkdownHexLanguage(collapsed bool) *editor.Language {
	language := *sourceMarkdownLanguage
	base := language.Tokenizer
	language.Tokenizer = editor.TokenizerFunc(func(line string, state uint64, tokens []editor.Token) ([]editor.Token, uint64) {
		ranges := sourceHexRanges(line, collapsed)
		if len(ranges) == 0 {
			return base.Tokenize(line, state, tokens)
		}
		original, next := base.Tokenize(line, state, nil)
		fenced := len(original) > 0 && original[0].FencedCode
		// Keep the original token styles and fence metadata around each swatch.
		position, index := 0, 0
		for _, swatch := range ranges {
			for index < len(original) && original[index].End <= swatch.Start {
				token := original[index]
				if token.End > position {
					tokens = append(tokens, token)
					position = token.End
				}
				index++
			}
			if position < swatch.Start {
				token := editor.Token{End: swatch.Start, Kind: editor.TokenText}
				if index < len(original) {
					token = original[index]
					token.End = swatch.Start
				}
				tokens = append(tokens, token)
			}
			tokens = append(tokens, editor.Token{End: swatch.End, Kind: sourceHexToken, FencedCode: fenced})
			position = swatch.End
		}
		for _, token := range original[index:] {
			if token.End > position {
				tokens = append(tokens, token)
			}
		}
		return tokens, next
	})
	return &language
}
