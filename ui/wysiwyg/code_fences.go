package wysiwyg

import (
	"crypto/rand"
	"strings"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/callout"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

const bashFencePrefix = "bash-fence:"
const compactFencePrefix = "compact-fence:"

type typedCodeFence struct {
	start, end               int
	opener, closer, language string
}

// A single language label can round-trip through the ordinary code card
// even when MyGo has no source-editor grammar for it.
func ordinaryCodeFenceLanguage(language string) bool {
	switch strings.ToLower(language) {
	case "", "latex", "mermaid", "vega", "vega-lite", "query", "api", "api-result":
		return false
	}
	if editor.LanguageNamed(language) != nil {
		return true
	}
	return strings.IndexFunc(language, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_+.#-", r)
	}) < 0
}

func isDisplayMathFenceLanguage(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "latex", "tex", "math":
		return true
	}
	return false
}

func isDiagramFenceLanguage(language string) bool {
	switch strings.ToLower(strings.TrimSpace(language)) {
	case "mermaid", "vega", "vega-lite":
		return true
	}
	return false
}

func (s *Session) typedCodeFence() (typedCodeFence, bool) {
	if s.Document == nil || !s.Current(s.draft) {
		return typedCodeFence{}, false
	}
	anchor, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	style := text.ParagraphStyleAt(start)
	if anchor != caret || caret != end || end-start <= 3 || style.CodeBlock || style.Quote ||
		style.List != richtext.NoList || style.Heading != 0 || style.Indent != 0 {
		return typedCodeFence{}, false
	}
	if text.Slice(start, start+3).String() != "```" {
		return typedCodeFence{}, false
	}
	opener := text.Slice(start, end).String()
	info := strings.TrimLeft(opener, "`")
	width := len(opener) - len(info)
	language := strings.TrimSpace(info)
	if strings.ContainsRune(info, '`') ||
		(!ordinaryCodeFenceLanguage(language) && !isDisplayMathFenceLanguage(language) && !isDiagramFenceLanguage(language)) {
		return typedCodeFence{}, false
	}
	return typedCodeFence{start, end, opener, opener[:width], language}, true
}

func (s *Session) CanCompleteTypedCodeFence() bool {
	_, ok := s.typedCodeFence()
	return ok
}

// CompleteTypedCodeFence turns a named opener into the same editable block
// used to load existing fenced code, without losing its language on Enter.
func (s *Session) CompleteTypedCodeFence() (*Formula, bool) {
	formula, _, _, ok := s.CompleteTypedFence()
	return formula, ok
}

// CompleteTypedFence upgrades typed ```latex/```tex/```math to a Display Math
// block, ```mermaid/```vega/```vega-lite to a Diagram block, and other named
// fences to their corresponding code block.
func (s *Session) CompleteTypedFence() (*Formula, *Diagram, int, bool) {
	fence, ok := s.typedCodeFence()
	if !ok {
		return nil, nil, 0, false
	}
	if isDisplayMathFenceLanguage(fence.language) {
		formula := newFormula("", "", latex, mathMarkdown("", latex, true), true)
		return formula, nil, fence.start, s.insertStandaloneAt(formula.object, mathCaretID, false, fence.start, fence.end)
	}
	if isDiagramFenceLanguage(fence.language) {
		info := strings.ToLower(fence.language)
		diagram := newDiagram("", info, fencedDiagramMarkdown("", info))
		return nil, diagram, fence.start, s.insertStandaloneAt(diagram.object, vegaCaretID, false, fence.start, fence.end)
	}
	if fence.language == "bash" {
		// Bash fences in templates already use an ordinary code paragraph.
		s.Document.Edit(func(edit *richtext.Edit) {
			edit.ReplaceString(fence.start, fence.end, "", richtext.Attributes{})
			edit.FormatParagraphs(fence.start, fence.start, func(p *richtext.ParagraphStyle) {
				*p = richtext.ParagraphStyle{CodeBlock: true, ID: bashFencePrefix + rand.Text()}
			})
			edit.Select(fence.start, fence.start)
		})
		return nil, nil, fence.start, true
	}
	formula := newFormula("", "", fence.language, fence.opener+"\n\n"+fence.closer, true)
	return formula, nil, fence.start, s.insertStandaloneAt(formula.object, mathCaretID, false, fence.start, fence.end)
}

func isTypedDividerLine(s string) bool {
	return s == "---" || s == "***" || s == "___"
}

// CanCompleteTypedDivider reports whether the caret is at the end of a bare
// --- / *** / ___ paragraph that Enter should convert to a Divider.
func (s *Session) CanCompleteTypedDivider() bool {
	if s.Document == nil || !s.Current(s.draft) {
		return false
	}
	anchor, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	style := text.ParagraphStyleAt(start)
	if anchor != caret || caret != end || style.CodeBlock || style.Quote ||
		style.List != richtext.NoList || style.Heading != 0 || style.Indent != 0 {
		return false
	}
	return isTypedDividerLine(text.Slice(start, end).String())
}

// CompleteTypedDivider replaces a typed --- / *** / ___ paragraph with a divider.
func (s *Session) CompleteTypedDivider() bool {
	if !s.CanCompleteTypedDivider() {
		return false
	}
	_, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	return s.InsertDividerAt(start, end, text.Slice(start, end).String())
}

// CanCompleteTypedDisplayMath reports whether the caret is at the end of a bare
// "$$" paragraph that Enter should convert into a display math block.
func (s *Session) CanCompleteTypedDisplayMath() bool {
	if s.Document == nil || !s.Current(s.draft) {
		return false
	}
	anchor, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	style := text.ParagraphStyleAt(start)
	if anchor != caret || caret != end || style.CodeBlock || style.Quote ||
		style.List != richtext.NoList || style.Heading != 0 || style.Indent != 0 {
		return false
	}
	return text.Slice(start, end).String() == "$$"
}

// CompleteTypedDisplayMath converts a bare "$$" paragraph into a display math block.
func (s *Session) CompleteTypedDisplayMath() (*Formula, bool) {
	if !s.CanCompleteTypedDisplayMath() {
		return nil, false
	}
	_, caret := s.Document.Selection()
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	formula := newFormula("", "", latex, mathMarkdown("", latex, true), true)
	return formula, s.insertStandaloneAt(formula.object, mathCaretID, false, start, end)
}

func parseTypedCalloutLine(text richtext.Text, start, end int) (kind string, titleStart, titleEnd int, ok bool) {
	style := text.ParagraphStyleAt(start)
	if calloutID(style) != "" || style.CodeBlock || style.List != richtext.NoList || style.Heading != 0 {
		return "", 0, 0, false
	}
	raw := text.Slice(start, end).String()
	lead := 0
	for lead < len(raw) {
		r, size := utf8.DecodeRuneInString(raw[lead:])
		if !unicode.IsSpace(r) {
			break
		}
		lead += size
	}
	if !style.Quote {
		if lead >= len(raw) || raw[lead] != '>' {
			return "", 0, 0, false
		}
		lead++
		for lead < len(raw) {
			r, size := utf8.DecodeRuneInString(raw[lead:])
			if !unicode.IsSpace(r) {
				break
			}
			lead += size
		}
	} else if start > 0 && text.ParagraphStyleAt(start-1).Quote {
		return "", 0, 0, false
	}
	header, matched := callout.ParseHeader(raw[lead:])
	if !matched {
		return "", 0, 0, false
	}
	titleByteStart := lead + header.TitleOffset
	titleByteEnd := len(raw)
	for titleByteEnd > titleByteStart {
		r, size := utf8.DecodeLastRuneInString(raw[titleByteStart:titleByteEnd])
		if !unicode.IsSpace(r) {
			break
		}
		titleByteEnd -= size
	}
	tStart := start + utf8.RuneCountInString(raw[:titleByteStart])
	tEnd := start + utf8.RuneCountInString(raw[:titleByteEnd])
	for _, run := range text.Runs(start, tStart) {
		if run.Attributes.Attachment != nil {
			return "", 0, 0, false
		}
	}
	return header.Kind, tStart, tEnd, true
}

func extractCalloutTitleRuns(text richtext.Text, titleStart, titleEnd int) []richtext.Run {
	if titleStart >= titleEnd {
		return nil
	}
	var runs []richtext.Run
	for _, p := range text.Slice(titleStart, titleEnd).Paragraphs() {
		for _, run := range p.Runs {
			if calloutObject(run.Attributes) != nil {
				continue
			}
			if run.Attributes.Tag == "" && run.Attributes.Color.A == 0 &&
				run.Attributes.Attachment == nil && run.Attributes.Link == "" && !run.Attributes.Code {
				run.Attributes.Tag = CalloutTitleTag
			}
			runs = append(runs, run)
		}
	}
	return runs
}

// CanCompleteTypedCallout reports whether the current line is a "> [!kind]"
// trigger in a plain paragraph (complementing CanCalloutEnter for quoted paragraphs).
func (s *Session) CanCompleteTypedCallout() bool {
	if s.Document == nil || !s.Current(s.draft) {
		return false
	}
	anchor, caret := s.Document.Selection()
	if anchor != caret {
		return false
	}
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	_, _, _, ok := parseTypedCalloutLine(text, start, end)
	return ok
}

// CompleteTypedCallout converts a typed "> [!tip]" or quoted "[!tip]" header
// into a live Callout block. When focusTitle is true (e.g. triggered on Space),
// the caret stays at the end of the callout title line ready for typing.
func (s *Session) CompleteTypedCallout(focusTitle bool) bool {
	if s.Document == nil || !s.Current(s.draft) {
		return false
	}
	anchor, caret := s.Document.Selection()
	if anchor != caret {
		return false
	}
	text := s.Document.Text()
	start, end := text.ParagraphRange(caret)
	kind, titleStart, titleEnd, ok := parseTypedCalloutLine(text, start, end)
	if !ok {
		return false
	}
	titleRuns := extractCalloutTitleRuns(text, titleStart, titleEnd)
	s.Document.SetSelection(start, end)
	if !s.insertCallout(kind, "", titleRuns, "", nil) {
		return false
	}
	if focusTitle {
		updated := s.Document.Text()
		_, titleEnd := updated.ParagraphRange(start)
		s.Document.SetSelection(titleEnd, titleEnd)
		s.PrepareCalloutTyping()
	}
	return true
}

// tagCodeFences gives the paragraphs in a fence one identity so adjacent
// fences retain their boundaries. IDs also carry Bash and empty fence styles.
func tagCodeFences(doc *parser.Document, visual richtext.Text) (richtext.Text, bool) {
	var styles []string
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if block.Kind != parser.CodeBlock {
			continue
		}
		id := rand.Text()
		if block.Info() == "bash" {
			id = bashFencePrefix + id
		} else if block.Parent == 0 && block.Fenced && !block.Open && doc.LineCount(i) == 0 {
			id = compactFencePrefix + id
		}
		for range max(1, doc.LineCount(i)) {
			styles = append(styles, id)
		}
	}
	if len(styles) == 0 {
		return visual, true
	}
	var paragraphs []richtext.Paragraph
	index := 0
	for _, paragraph := range visual.Paragraphs() {
		if paragraph.Style.CodeBlock {
			if index >= len(styles) {
				return richtext.Text{}, false
			}
			paragraph.Style.ID = styles[index]
			index++
		}
		paragraphs = append(paragraphs, paragraph)
	}
	return richtext.TextOf(paragraphs...), index == len(styles)
}

// MyGo parses a bare ATX marker as an empty heading, but adds a space when
// writing it. Give only empty top-level headings the explicit empty-block ID.
func tagEmptyHeadings(visual richtext.Text) richtext.Text {
	for offset, paragraph := range visual.Paragraphs() {
		style := paragraph.Style
		if style.Heading > 0 && style.List == richtext.NoList && !style.Quote && len(paragraph.Runs) == 0 {
			visual = visual.FormatParagraphs(offset, offset, func(p *richtext.ParagraphStyle) { p.ID = tableExitID })
		}
	}
	return visual
}

// visualMarkdown delegates ordinary blocks to MyGo. An app ID on an empty
// paragraph preserves its Markdown even though it has no text runs.
func visualMarkdown(visual richtext.Text) string {
	var paragraphs []richtext.Paragraph
	var hasFences, hasEmpty, hasCallouts bool
	for _, paragraph := range visual.Paragraphs() {
		hasCallouts = hasCallouts || calloutID(paragraph.Style) != ""
		if !hasCallouts {
			for _, run := range paragraph.Runs {
				if calloutObject(run.Attributes) != nil {
					hasCallouts = true
					break
				}
			}
		}
		paragraphs = append(paragraphs, paragraph)
	}
	if hasCallouts {
		if markdown, ok := markdownWithCallouts(paragraphs); ok {
			return markdown
		}
	}
	for i, paragraph := range paragraphs {
		hasFences = hasFences || paragraph.Style.CodeBlock && !paragraph.Style.Quote
		if isTableExit(paragraph.Style) && len(paragraph.Runs) == 0 {
			hasEmpty = true
			paragraph.Runs = []richtext.Run{{
				Text:       string(richtext.ObjectReplacement),
				Attributes: richtext.Attributes{Attachment: tableExitMarkdownObject},
			}}
		}
		paragraphs[i] = paragraph
	}
	if !hasFences && !hasEmpty {
		return markdownWithoutFences(visual, paragraphs)
	}
	markdown := markdownWithFences(paragraphs)
	if !hasEmpty {
		return markdown
	}
	marker := attachmentMarkdown(tableExitMarkdownObject)
	return emptyBlockMarkdown(markdown, marker)
}

func markdownWithoutFences(text richtext.Text, paragraphs []richtext.Paragraph) string {
	// MyGo escapes both brackets in literal text. At a quote header the
	// resulting \[ ... \] would be mistaken for display math on reload.
	var parts []string
	start := 0
	for i, paragraph := range paragraphs {
		if !paragraph.Style.Quote || paragraph.Style.CodeBlock || paragraph.Style.List != richtext.NoList ||
			paragraph.Style.Heading != 0 || len(paragraph.Runs) == 0 ||
			!strings.HasPrefix(paragraph.Runs[0].Text, "[!") {
			continue
		}
		markdown := markdownWithHighlights(richtext.TextOf(paragraph), paragraphs[i:i+1])
		after, ok := strings.CutPrefix(markdown, `> \[!`)
		if !ok {
			continue
		}
		if i > start {
			parts = append(parts, markdownWithHighlights(richtext.TextOf(paragraphs[start:i]...), paragraphs[start:i]))
		}
		parts = append(parts, "> [!"+after)
		start = i + 1
	}
	if len(parts) == 0 {
		return markdownWithHighlights(text, paragraphs)
	}
	if start < len(paragraphs) {
		parts = append(parts, markdownWithHighlights(richtext.TextOf(paragraphs[start:]...), paragraphs[start:]))
	}
	return strings.Join(parts, "\n\n")
}

var tableExitMarkdownObject = &richtext.Attachment{Name: "Empty paragraph", URL: "cyberwriter-empty-paragraph:" + rand.Text()}

// Empty markers emitted for menu blocks are private attachments, so these
// replacements cannot affect ordinary headings, list items or user HTML.
func emptyBlockMarkdown(markdown, marker string) string {
	lines := strings.Split(markdown, "\n")
	var out strings.Builder
	starList := false
	previousList := false
	for i, line := range lines {
		prefix, empty := strings.CutSuffix(line, marker)
		starItem := empty && strings.HasPrefix(prefix, "- ")
		listItem := strings.HasPrefix(line, "- ")
		if i > 0 {
			out.WriteByte('\n')
			if previousList && listItem && starItem != starList {
				// Switching between '-' and '*' starts a new Markdown list.
				out.WriteByte('\n')
			}
		}
		starList, previousList = starItem, listItem
		if !empty {
			out.WriteString(line)
			continue
		}
		heading := strings.TrimSuffix(prefix, " ")
		switch {
		case heading != "" && len(heading) <= 6 && strings.Trim(heading, "#") == "":
			out.WriteString(heading)
		case starItem:
			out.WriteString("*" + prefix[1:] + tableEmptyParagraphMarkdown)
		default:
			out.WriteString(prefix + tableEmptyParagraphMarkdown)
		}
	}
	return out.String()
}

func markdownWithFences(paragraphs []richtext.Paragraph) string {
	var parts []string
	start := 0
	for i := 0; i < len(paragraphs); {
		if !paragraphs[i].Style.CodeBlock || paragraphs[i].Style.Quote {
			i++
			continue
		}
		end := i
		id := ""
		for end < len(paragraphs) && paragraphs[end].Style.CodeBlock && !paragraphs[end].Style.Quote {
			nextID := paragraphs[end].Style.ID
			if id != "" && nextID != "" && nextID != id {
				break
			}
			if nextID != "" {
				id = nextID
			}
			end++
		}
		if start < i {
			parts = append(parts, markdownWithoutFences(richtext.TextOf(paragraphs[start:i]...), paragraphs[start:i]))
		}
		fence := richtext.TextOf(paragraphs[i:end]...).Markdown()
		if strings.HasPrefix(id, bashFencePrefix) {
			fence = strings.Replace(fence, "\n", "bash\n", 1)
		} else if strings.HasPrefix(id, compactFencePrefix) && end == i+1 && len(paragraphs[i].Runs) == 0 {
			fence = "```\n```"
		}
		parts = append(parts, fence)
		start = end
		i = end
	}
	if start < len(paragraphs) {
		parts = append(parts, markdownWithoutFences(richtext.TextOf(paragraphs[start:]...), paragraphs[start:]))
	}
	return strings.Join(parts, "\n\n")
}
