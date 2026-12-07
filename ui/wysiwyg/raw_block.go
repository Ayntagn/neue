package wysiwyg

import (
	"crypto/rand"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

const (
	RawBlockLabel   = "Raw block"
	rawBlockScheme  = "cyberwriter-raw:"
	rawBlockCaretID = "cyberwriter-raw-caret"
)

// RawBlock preserves arbitrary Markdown/HTML blocks (HTML blocks, footnote
// definitions, Obsidian multi-column directives, linked-image badge lines, etc.)
// as an editable in-place monospace card that serializes verbatim.
type RawBlock struct {
	ID, Badge, Source string
	markdown          string
	object            *richtext.Attachment
}

func newRawBlock(id, badge, source, markdown string) *RawBlock {
	if id == "" {
		id = rand.Text()
	}
	if badge == "" {
		badge = "Raw"
	}
	if markdown == "" {
		markdown = source
	}
	lines := max(1, strings.Count(source, "\n")+1)
	height := float32(34 + min(lines, 14)*19)
	rb := &RawBlock{
		ID:       id,
		Badge:    badge,
		Source:   source,
		markdown: markdown,
	}
	rb.object = &richtext.Attachment{
		Name:   RawBlockLabel,
		URL:    rawBlockScheme + id + ":" + rand.Text(),
		Width:  1,
		Height: height,
		Data:   rb,
		Draw:   func(*mygoui.Painter, mygoui.Rect) {},
	}
	return rb
}

func (r *RawBlock) Height() float32              { return r.object.Height }
func (r *RawBlock) ReserveHeight(height float32) { r.object.Height = height }
func (r *RawBlock) Markdown() string             { return r.markdown }

// RawBlockAt returns the raw block attachment at the given visual rune offset.
func (s *Session) RawBlockAt(offset int) (*RawBlock, bool) {
	if s.Document == nil {
		return nil, false
	}
	return rawBlockAt(s.Document.Text(), offset)
}

func rawBlockAt(text richtext.Text, offset int) (*RawBlock, bool) {
	if offset < 0 || offset >= text.Len() {
		return nil, false
	}
	at := text.AttributesAt(offset).Attachment
	if at == nil {
		return nil, false
	}
	rb, ok := at.Data.(*RawBlock)
	return rb, ok
}

// HasRawBlocks reports whether the current projection contains any RawBlock cards.
func (s *Session) HasRawBlocks() bool {
	return s.hasRawBlocks
}

// ChangeRawBlock replaces a raw block's source text in one undoable edit.
func (s *Session) ChangeRawBlock(offset int, previous *RawBlock, source string) (*RawBlock, bool) {
	if s.Document == nil || !s.Current(s.draft) {
		return nil, false
	}
	current, ok := s.RawBlockAt(offset)
	if !ok || current != previous {
		return nil, false
	}
	if current.Source == source {
		return current, false
	}
	next := newRawBlock(current.ID, current.Badge, source, source)
	next.ReserveHeight(current.Height())
	a, z := s.Document.Selection()
	s.Document.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(offset, offset+1, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: next.object})
		edit.Select(a, z)
	})
	return next, true
}

func isMultiColumnDirective(raw string) bool {
	if strings.ContainsRune(raw, '\n') {
		return false
	}
	s := strings.ToLower(strings.TrimSpace(raw))
	if !strings.HasPrefix(s, "---") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(s, "---"))
	return strings.HasPrefix(rest, "start-multi-column") ||
		strings.HasPrefix(rest, "column-break") ||
		strings.HasPrefix(rest, "end-column") ||
		strings.HasPrefix(rest, "end-multi-column")
}

func supportsInlineHTMLTag(tag string) bool {
	s := strings.ToLower(strings.TrimSpace(tag))
	if !strings.HasPrefix(s, "<") || !strings.HasSuffix(s, ">") {
		return false
	}
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(s, "<"), ">"))
	s = strings.TrimPrefix(s, "/")
	s = strings.TrimSuffix(s, "/")
	if strings.ContainsAny(s, " \t=") {
		// Tags with attributes (e.g. <span style=...>, <a href=...>) cannot round-trip.
		return false
	}
	switch s {
	case "br", "b", "strong", "i", "em", "u", "ins", "s", "strike", "del":
		return true
	}
	return false
}

// paragraphNeedsRawBlock detects root paragraphs containing syntax that MyGo's
// inline rich-text model cannot round-trip (e.g., linked badge images like
// [![alt](img)](href), inline HTML with attributes or unknown tags, or Obsidian
// multi-column directives).
func paragraphNeedsRawBlock(doc *parser.Document, blockIdx int) (badge string, ok bool) {
	block := doc.Block(blockIdx)
	if block.Parent != 0 || block.Kind != parser.Paragraph {
		return "", false
	}
	raw := strings.TrimSpace(doc.Source()[block.Start:block.End])
	if isMultiColumnDirective(raw) {
		return "Columns", true
	}
	inlines := doc.Inlines(blockIdx)
	for i := 0; i < len(inlines); i++ {
		inline := inlines[i]
		switch inline.Kind {
		case parser.Link:
			for j := i + 1; j < inline.Next && j < len(inlines); j++ {
				if inlines[j].Kind == parser.Image {
					return "Raw", true
				}
			}
		case parser.HTML:
			if strings.Contains(inline.Text, "object-na-image:") {
				continue
			}
			if !supportsInlineHTMLTag(inline.Text) {
				return "HTML", true
			}
		}
	}
	return "", false
}
