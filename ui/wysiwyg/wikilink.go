package wysiwyg

import (
	"crypto/rand"
	"regexp"
	"slices"
	"strings"

	"cyberwriter/internal/core/vaultindex"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

const (
	wikilinkScheme    = "cyberwriter-wikilink:"
	footnoteRefScheme = "cyberwriter-footnote-ref:"
)

var wikiLabelEscapes = strings.NewReplacer(
	"\\", "\\\\", "[", "\\[", "]", "\\]", "*", "\\*", "_", "\\_", "`", "\\`",
	"~", "\\~", "<", "\\<", "&", "\\&",
)

var inlineFootnoteRefPattern = regexp.MustCompile(`\[\^([^\]\s\n]+)\]`)

type visualWikilink struct {
	target, label, token string
	embed                bool
	footnote             bool
}

type inlineTokenMatch struct {
	start, end           int
	target, label, token string
	embed, footnote      bool
}

func scanInlineWikiAndFootnotes(raw string) []inlineTokenMatch {
	var matches []inlineTokenMatch
	if strings.Contains(raw, "[[") {
		for _, link := range vaultindex.Wikilinks(raw) {
			token := raw[link.Start:link.End]
			label := link.Label
			if label == "" {
				label = link.Target
			}
			matches = append(matches, inlineTokenMatch{
				start:  link.Start,
				end:    link.End,
				target: link.Target,
				label:  label,
				token:  token,
				embed:  link.Embed,
			})
		}
	}
	if strings.Contains(raw, "[^") {
		for _, loc := range inlineFootnoteRefPattern.FindAllStringSubmatchIndex(raw, -1) {
			s, e := loc[0], loc[1]
			if s > 0 && isBackslashEscaped(raw, s) {
				continue
			}
			id := raw[loc[2]:loc[3]]
			matches = append(matches, inlineTokenMatch{
				start:    s,
				end:      e,
				target:   id,
				label:    "^" + id,
				token:    raw[s:e],
				footnote: true,
			})
		}
	}
	if len(matches) <= 1 {
		return matches
	}
	slices.SortFunc(matches, func(a, b inlineTokenMatch) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return (b.end - b.start) - (a.end - a.start)
	})
	filtered := matches[:0]
	lastEnd := 0
	for _, m := range matches {
		if m.start < lastEnd {
			continue
		}
		filtered = append(filtered, m)
		lastEnd = m.end
	}
	return filtered
}

func isBackslashEscaped(s string, pos int) bool {
	start := pos
	for start > 0 && s[start-1] == '\\' {
		start--
	}
	return (pos-start)%2 != 0
}

// Project Wikilinks (plain, aliased, and non-image note embeds) and inline
// footnote references as MyGo links. Each occurrence has its own address so
// adjacent references remain separate runs and serialize back verbatim.
func projectWithWikilinks(parsed *parser.Document, source string, formulas map[string]*Formula, images map[string]*Image, calloutBody bool) (richtext.Text, string, map[string]visualWikilink, bool) {
	var links map[string]visualWikilink
	var projected strings.Builder
	start := 0
	for block := 1; block < parsed.Len(); block++ {
		inlines := parsed.Inlines(block)
		for index := 0; index < len(inlines); index++ {
			inline := inlines[index]
			if inline.Kind == parser.Link || inline.Kind == parser.Image {
				index = inline.Next - 1
				continue
			}
			if inline.Kind == parser.FootnoteRef && inline.Start >= start && inline.End <= len(source) {
				token := source[inline.Start:inline.End]
				label := "^" + inline.Text
				address := footnoteRefScheme + rand.Text()
				if links == nil {
					links = make(map[string]visualWikilink)
				}
				links[address] = visualWikilink{target: inline.Text, label: label, token: token, footnote: true}
				projected.WriteString(source[start:inline.Start])
				projected.WriteString("[" + wikiLabelEscapes.Replace(label) + "](" + address + ")")
				start = inline.End
				continue
			}
			if inline.Kind != parser.Text || inline.Start < start || inline.End > len(source) {
				continue
			}
			spanStart, spanEnd := inline.Start, inline.End
			for index+1 < len(inlines) && inlines[index+1].Kind == parser.Text &&
				inlines[index+1].Start == spanEnd && inlines[index+1].End <= len(source) {
				index++
				spanEnd = inlines[index].End
			}
			raw := source[spanStart:spanEnd]
			if !strings.Contains(raw, "[[") && !strings.Contains(raw, "[^") {
				continue
			}
			for _, match := range scanInlineWikiAndFootnotes(raw) {
				scheme := wikilinkScheme
				if match.footnote {
					scheme = footnoteRefScheme
				}
				address := scheme + rand.Text()
				if links == nil {
					links = make(map[string]visualWikilink)
				}
				links[address] = visualWikilink{
					target:   match.target,
					label:    match.label,
					token:    match.token,
					embed:    match.embed,
					footnote: match.footnote,
				}
				projected.WriteString(source[start : spanStart+match.start])
				projected.WriteString("[" + wikiLabelEscapes.Replace(match.label) + "](" + address + ")")
				start = spanStart + match.end
			}
		}
	}
	if links != nil {
		projected.WriteString(source[start:])
		source = projected.String()
		parsed = parser.New(Extensions)
		parsed.Set(source)
	}
	text, markdown, ok := projectMarkdown(parsed, source, formulas, images, calloutBody)
	return text, markdown, links, ok
}

// WikilinkTarget resolves an address created by this visual session.
func (s *Session) WikilinkTarget(address string) (string, bool) {
	link, ok := s.wikilinks[address]
	if !ok || link.footnote {
		return "", false
	}
	return link.target, true
}

// FootnoteRefTarget resolves an inline footnote reference address created by this visual session.
func (s *Session) FootnoteRefTarget(address string) (string, bool) {
	link, ok := s.wikilinks[address]
	if !ok || !link.footnote {
		return "", false
	}
	return link.target, true
}

// ReplaceInlineWikilink converts a typed [[target]] or [[target|alias]] range
// into a live visual wikilink in one undoable rich-text edit.
func (s *Session) ReplaceInlineWikilink(start, end int, token string) bool {
	if s.Document == nil || !s.Current(s.draft) {
		return false
	}
	parsed := vaultindex.Wikilinks(token)
	if len(parsed) != 1 || parsed[0].Start != 0 || parsed[0].End != len(token) {
		return false
	}
	link := parsed[0]
	label := link.Label
	if label == "" {
		label = link.Target
	}
	address := wikilinkScheme + rand.Text()
	s.rememberWikilinks(map[string]visualWikilink{
		address: {
			target: link.Target,
			label:  label,
			token:  token,
			embed:  link.Embed,
		},
	})
	baseAttrs := s.Document.TypingAttributes()
	baseAttrs.Attachment, baseAttrs.Code, baseAttrs.Link = nil, false, ""
	linkAttrs := baseAttrs
	linkAttrs.Link = address
	labelRunes := len([]rune(label))
	s.Document.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(start, end, label, linkAttrs)
		edit.Select(start+labelRunes, start+labelRunes)
	})
	s.Document.SetTypingAttributes(baseAttrs)
	return true
}

func restoreWikilinks(source string, links map[string]visualWikilink) string {
	if len(links) == 0 || (!strings.Contains(source, wikilinkScheme) && !strings.Contains(source, footnoteRefScheme)) {
		return source
	}
	parsed := parser.New(Extensions)
	parsed.Set(source)
	var restored strings.Builder
	start := 0
	for block := 1; block < parsed.Len(); block++ {
		inlines := parsed.Inlines(block)
		for index, inline := range inlines {
			link, ok := links[inline.Dest]
			if inline.Kind != parser.Link || !ok || inline.Start < start {
				continue
			}
			label := inlines[index+1 : inline.Next]
			restored.WriteString(source[start:inline.Start])
			if len(label) == 1 && label[0].Kind == parser.Text && label[0].Text == link.label {
				restored.WriteString(link.token)
			} else if link.footnote {
				restored.WriteString(link.token)
			} else {
				if link.embed {
					restored.WriteString("![[" + link.target)
				} else {
					restored.WriteString("[[" + link.target)
				}
				raw := source[inline.Start:inline.End]
				if end := strings.LastIndex(raw, "]("); end > 0 {
					restored.WriteString("|" + raw[1:end])
				}
				restored.WriteString("]]")
			}
			start = inline.End
		}
	}
	restored.WriteString(source[start:])
	return restored.String()
}
