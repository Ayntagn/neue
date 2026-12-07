package wysiwyg

import (
	"crypto/rand"
	"strings"

	"cyberwriter/internal/core/markdowndetails"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

const (
	DisclosureLabel   = "Disclosure"
	disclosureScheme  = "cyberwriter-disclosure:"
	disclosureCaretID = "cyberwriter-disclosure-caret"
)

// DisclosureBlock is an undoable attachment for a Markdown <details>/<summary>
// section. Untouched blocks serialize back to their exact original Markdown.
type DisclosureBlock struct {
	ID, Summary, Body string
	Open              bool
	Raw               string
	markdown          string
	object            *richtext.Attachment
}

func newDisclosureBlock(id, summary, body, markdown string, open bool) *DisclosureBlock {
	if id == "" {
		id = rand.Text()
	}
	if markdown == "" {
		markdown = disclosureMarkdown(summary, body, open)
	}
	height := float32(44)
	if open {
		lines := max(1, strings.Count(body, "\n")+1)
		height = float32(56 + min(lines, 12)*20)
	}
	d := &DisclosureBlock{
		ID:       id,
		Summary:  summary,
		Body:     body,
		Open:     open,
		Raw:      markdown,
		markdown: markdown,
	}
	d.object = &richtext.Attachment{
		Name:   DisclosureLabel,
		URL:    disclosureScheme + id + ":" + rand.Text(),
		Width:  1,
		Height: height,
		Data:   d,
		Draw:   func(*mygoui.Painter, mygoui.Rect) {},
	}
	return d
}

func (d *DisclosureBlock) Height() float32              { return d.object.Height }
func (d *DisclosureBlock) ReserveHeight(height float32) { d.object.Height = height }
func (d *DisclosureBlock) Markdown() string             { return d.markdown }

func disclosureMarkdown(summary, body string, open bool) string {
	var out strings.Builder
	if open {
		out.WriteString("<details open>\n")
	} else {
		out.WriteString("<details>\n")
	}
	out.WriteString("<summary>")
	out.WriteString(strings.TrimSpace(summary))
	out.WriteString("</summary>\n")
	trimmed := strings.Trim(body, "\r\n")
	if trimmed != "" {
		out.WriteString("\n")
		out.WriteString(trimmed)
		out.WriteString("\n")
	}
	out.WriteString("</details>")
	return out.String()
}

// toggleDisclosureOpenMarkdown surgically adds or removes only the `open`
// attribute on the opening `<details...>` tag in raw, preserving all other
// attributes, indentation, and `<summary>` HTML markup verbatim.
func toggleDisclosureOpenMarkdown(raw string, open bool) (string, bool) {
	i := 0
	for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t') {
		i++
	}
	if i+8 >= len(raw) || raw[i] != '<' || !strings.EqualFold(raw[i+1:i+8], "details") {
		return "", false
	}
	pos := i + 8
	if next := raw[pos]; next != '>' && next != ' ' && next != '\t' && next != '\r' && next != '\n' && next != '/' {
		return "", false
	}
	type attrSpan struct{ start, end int }
	var openSpans []attrSpan
	tagEnd := -1
	for pos < len(raw) {
		wsStart := pos
		for pos < len(raw) && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == '\r' || raw[pos] == '\n') {
			pos++
		}
		if pos >= len(raw) {
			break
		}
		if raw[pos] == '>' {
			tagEnd = pos
			break
		}
		if raw[pos] == '/' && pos+1 < len(raw) && raw[pos+1] == '>' {
			tagEnd = pos
			break
		}
		nameStart := pos
		for pos < len(raw) && raw[pos] != '=' && raw[pos] != '>' && raw[pos] != '/' &&
			raw[pos] != ' ' && raw[pos] != '\t' && raw[pos] != '\r' && raw[pos] != '\n' {
			pos++
		}
		nameEnd := pos
		valScan := pos
		for valScan < len(raw) && (raw[valScan] == ' ' || raw[valScan] == '\t' || raw[valScan] == '\r' || raw[valScan] == '\n') {
			valScan++
		}
		if valScan < len(raw) && raw[valScan] == '=' {
			pos = valScan + 1
			for pos < len(raw) && (raw[pos] == ' ' || raw[pos] == '\t' || raw[pos] == '\r' || raw[pos] == '\n') {
				pos++
			}
			if pos < len(raw) && (raw[pos] == '"' || raw[pos] == '\'') {
				quote := raw[pos]
				pos++
				for pos < len(raw) && raw[pos] != quote {
					pos++
				}
				if pos < len(raw) {
					pos++
				}
			} else {
				for pos < len(raw) && raw[pos] != '>' && raw[pos] != ' ' && raw[pos] != '\t' && raw[pos] != '\r' && raw[pos] != '\n' {
					pos++
				}
			}
		}
		if nameEnd > nameStart && strings.EqualFold(raw[nameStart:nameEnd], "open") {
			openSpans = append(openSpans, attrSpan{start: wsStart, end: pos})
		}
	}
	if tagEnd < 0 {
		return "", false
	}
	if open {
		if len(openSpans) > 0 {
			return raw, true
		}
		insertAt := tagEnd
		for insertAt > i+8 && (raw[insertAt-1] == ' ' || raw[insertAt-1] == '\t') {
			insertAt--
		}
		return raw[:insertAt] + " open" + raw[insertAt:], true
	}
	if len(openSpans) == 0 {
		return raw, true
	}
	var out strings.Builder
	out.Grow(len(raw))
	cursor := 0
	for _, span := range openSpans {
		out.WriteString(raw[cursor:span.start])
		cursor = span.end
	}
	out.WriteString(raw[cursor:])
	return out.String(), true
}

// DisclosureAt returns the disclosure block at the given visual rune offset.
func (s *Session) DisclosureAt(offset int) (*DisclosureBlock, bool) {
	if s.Document == nil {
		return nil, false
	}
	return disclosureAt(s.Document.Text(), offset)
}

func disclosureAt(text richtext.Text, offset int) (*DisclosureBlock, bool) {
	if offset < 0 || offset >= text.Len() {
		return nil, false
	}
	at := text.AttributesAt(offset).Attachment
	if at == nil {
		return nil, false
	}
	d, ok := at.Data.(*DisclosureBlock)
	return d, ok
}

// HasDisclosures reports whether the current projection contains any <details> blocks.
func (s *Session) HasDisclosures() bool {
	return s.hasDisclosures
}

// ChangeDisclosure updates a disclosure block's summary, body, or open attribute
// in a single undoable rich-text edit.
func (s *Session) ChangeDisclosure(offset int, previous *DisclosureBlock, summary, body string, open bool) (*DisclosureBlock, bool) {
	if s.Document == nil || !s.Current(s.draft) {
		return nil, false
	}
	current, ok := s.DisclosureAt(offset)
	if !ok || current != previous {
		return nil, false
	}
	if current.Summary == summary && current.Body == body && current.Open == open {
		return current, false
	}
	var updatedMarkdown string
	if current.Summary == summary && current.Body == body {
		if toggled, ok := toggleDisclosureOpenMarkdown(current.markdown, open); ok {
			updatedMarkdown = toggled
		}
	}
	if updatedMarkdown == "" {
		updatedMarkdown = disclosureMarkdown(summary, body, open)
	}
	next := newDisclosureBlock(current.ID, summary, body, updatedMarkdown, open)
	next.ReserveHeight(current.Height())
	a, z := s.Document.Selection()
	s.Document.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(offset, offset+1, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: next.object})
		edit.Select(a, z)
	})
	return next, true
}

// projectDisclosures masks top-level <details> blocks before general block projection
// so they become interactive DisclosureBlock attachments without triggering fallback.
func projectDisclosures(source string) (string, map[string]richtext.Paragraph) {
	if !strings.Contains(source, "<") {
		return source, nil
	}
	_, found := markdowndetails.Project(source, Extensions)
	if len(found) == 0 {
		return source, nil
	}
	var blocks map[string]richtext.Paragraph
	var out strings.Builder
	cursor := 0
	for _, item := range found {
		// Skip nested disclosure blocks; keep outermost blocks intact.
		if item.Start < cursor || item.End <= item.Start {
			continue
		}
		begin := strings.LastIndexByte(source[:item.Start], '\n') + 1
		if strings.Trim(source[begin:item.Start], " \t") != "" {
			begin = item.Start
		}
		end := item.End
		for end > begin && (source[end-1] == '\n' || source[end-1] == '\r') {
			end--
		}
		raw := source[begin:end]
		body := ""
		if item.BodyStart <= item.BodyEnd && item.BodyEnd <= len(source) {
			body = strings.Trim(source[item.BodyStart:item.BodyEnd], "\r\n")
		}
		d := newDisclosureBlock("", item.Summary, body, raw, item.Open)
		if blocks == nil {
			blocks = make(map[string]richtext.Paragraph)
		}
		blocks[d.object.URL] = attachmentParagraph(d.object)
		out.WriteString(source[cursor:begin])
		out.WriteString("\n\n[" + DisclosureLabel + "](" + d.object.URL + ")\n\n")
		cursor = end
	}
	if blocks == nil {
		return source, nil
	}
	out.WriteString(source[cursor:])
	return out.String(), blocks
}
