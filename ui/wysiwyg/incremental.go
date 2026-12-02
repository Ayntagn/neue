package wysiwyg

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
	"object-na.local/mdprojection"
)

// incrementalProjection keeps the paired rope snapshots for local writes.
// The full serialization and table offsets are refreshed on demand.
type incrementalProjection struct {
	ranges   *mdprojection.Map
	source   editor.Snapshot
	visual   richtext.Text
	needsMap bool
	dirty    bool
}

func (s *Session) resetIncremental(source editor.Snapshot, visual richtext.Text, canonical bool) {
	// A full write gets fresh offsets when the next edit can use them.
	*s.incremental = incrementalProjection{
		source:   source,
		visual:   visual,
		needsMap: canonical && source.Len() == len(s.source),
	}
}

// mapParagraphs certifies each editable body against the entire partition
// of the canonical source, including the serialized gaps. If separating
// headings or lists changes that partition, try the ordinary paragraphs.
func (s *Session) mapParagraphs(visual richtext.Text) *mdprojection.Map {
	ranges, matched := s.mapParagraphGroups(visual, true)
	if matched {
		return ranges
	}
	ranges, _ = s.mapParagraphGroups(visual, false)
	return ranges
}

func (s *Session) mapParagraphGroups(visual richtext.Text, structure bool) (*mdprojection.Map, bool) {
	body, ok := strings.CutPrefix(s.source, s.prefix)
	if !ok {
		return nil, false
	}
	body, ok = strings.CutSuffix(body, s.suffix)
	if !ok {
		return nil, false
	}
	type listItem struct {
		start, end int
		literal    string
	}
	var spans []mdprojection.Span
	var group []richtext.Paragraph
	var list []richtext.Paragraph
	var items []listItem
	left := body
	consumed := false
	take := func(piece string) (int, bool) {
		if consumed {
			var ok bool
			left, ok = strings.CutPrefix(left, "\n\n")
			if !ok {
				return 0, false
			}
		}
		consumed = true
		start := len(s.prefix) + len(body) - len(left)
		remaining, match := strings.CutPrefix(left, piece)
		left = remaining
		return start, match
	}
	addSpan := func(start, end, at, bytes int) {
		spans = append(spans, mdprojection.Span{
			VisualStart: start, VisualEnd: end,
			SourceStart: at, SourceEnd: at + bytes,
		})
	}
	flush := func() bool {
		if len(group) == 0 {
			return true
		}
		text := splitAttachmentParagraphs(richtext.TextOf(group...))
		_, ok := take(s.restoredBody(visualMarkdown(text), text))
		group = group[:0]
		return ok
	}
	flushList := func() bool {
		if len(list) != len(items) {
			group = append(group, list...)
			list, items = list[:0], items[:0]
			return true
		}
		if !flush() {
			return false
		}
		// Keep consecutive list items together when serializing to preserve
		// numbering by depth, the indentation and the task markers.
		markdown := richtext.TextOf(list...).Markdown()
		at, ok := take(markdown)
		if !ok {
			return false
		}
		for _, item := range items {
			line, rest, _ := strings.Cut(markdown, "\n")
			marker, ok := strings.CutSuffix(line, item.literal)
			if !ok || marker == "" {
				return false
			}
			addSpan(item.start, item.end, at+len(marker), len(item.literal))
			at += len(line) + 1
			markdown = rest
		}
		list, items = list[:0], items[:0]
		return markdown == ""
	}
	add := func(p richtext.Paragraph, start, end int, continues bool) bool {
		literal, ok := mappedLiteral(p, structure)
		if structure && p.Style.List != richtext.NoList {
			list = append(list, p)
			if ok && !continues {
				items = append(items, listItem{start, end, literal})
			}
			return true
		}
		if len(list) != 0 && !flushList() {
			return false
		}
		if !ok || continues {
			group = append(group, p)
			return true
		}
		if !flush() {
			return false
		}
		marker := ""
		if p.Style.Heading > 0 {
			marker = strings.Repeat("#", p.Style.Heading) + " "
		}
		at, ok := take(marker + literal)
		if !ok {
			return false
		}
		addSpan(start, end, at+len(marker), len(literal))
		return true
	}

	var previous richtext.Paragraph
	previousStart := -1
	for at, p := range visual.Paragraphs() {
		if previousStart >= 0 && !add(previous, previousStart, at-1, p.Style.SoftBreak) {
			return nil, false
		}
		previous, previousStart = p, at
	}
	if previousStart < 0 || !add(previous, previousStart, visual.Len(), false) ||
		len(list) != 0 && !flushList() || !flush() || left != "" {
		return nil, false
	}
	return mdprojection.New(mdprojection.Version{Visual: s.visualVersion, Source: s.draftVersion}, spans), true
}

func (s *Session) rebuildMapForEdit(visual richtext.Text, change richtext.EditRange) bool {
	state := s.incremental
	style := state.visual.ParagraphStyleAt(change.Start)
	start, end := state.visual.ParagraphRange(change.Start)
	newStart, newEnd := visual.ParagraphRange(change.Start)
	if change.OldEnd > end || newStart != start || newEnd-change.NewEnd != end-change.OldEnd {
		return false
	}
	if _, ok := mappedParagraphLiteral(state.visual, start, end, style); !ok {
		return false
	}
	if _, ok := mappedParagraphLiteral(visual, newStart, newEnd, style); !ok {
		return false
	}
	state.needsMap = false
	state.ranges = s.mapParagraphs(state.visual)
	return state.ranges != nil
}

func (s *Session) syncParagraph(draft *editor.Buffer, visual richtext.Text, version uint64, change richtext.EditRange) (changed, applied bool) {
	state := s.incremental
	if visual.ParagraphCount() != state.visual.ParagraphCount() ||
		state.needsMap && !s.rebuildMapForEdit(visual, change) {
		return false, false
	}
	patch, ok := state.ranges.Patch(
		mdprojection.Version{Visual: s.visualVersion, Source: s.draftVersion},
		mdprojection.Change{Start: change.Start, OldEnd: change.OldEnd, NewEnd: change.NewEnd},
	)
	if !ok {
		return false, false
	}
	span := patch.Span()
	start, end := visual.ParagraphRange(span.VisualStart)
	if start != span.VisualStart || end != patch.VisualEnd() {
		return false, false
	}
	literal, ok := mappedParagraphLiteral(visual, start, end, state.visual.ParagraphStyleAt(start))
	if !ok {
		return false, false
	}
	before := state.source.Slice(span.SourceStart, span.SourceEnd)
	changed = before != literal
	var edits []editor.Edit
	if changed {
		edit := changedRange(before, literal)
		edit.Start += span.SourceStart
		edit.End += span.SourceStart
		edits = []editor.Edit{edit}
	}
	snapshot, ok := draft.EditAtVersion(s.draftVersion, edits...)
	if !ok {
		// A newer source edit invalidated this session. The full
		// serializer has the same stale source base.
		return false, true
	}
	if !state.ranges.Advance(patch, mdprojection.Version{Visual: version, Source: snapshot.Version()}, len(literal)) {
		state.ranges = nil
	}
	s.visualVersion, s.draftVersion = version, snapshot.Version()
	state.visual, state.source = visual, snapshot
	state.dirty = state.dirty || changed
	return changed, true
}

func (s *Session) materializeProjection() {
	state := s.incremental
	if state == nil || !state.dirty {
		return
	}
	s.source = state.source.String()
	text := splitAttachmentParagraphs(state.visual)
	s.setProjectionMetadata(visualMarkdown(text), text)
	if len(s.tables) != 0 || len(s.visualTables) != 0 {
		s.readDraftTables()
	}
	state.dirty = false
}

func mappedParagraphLiteral(visual richtext.Text, start, end int, style richtext.ParagraphStyle) (string, bool) {
	if visual.ParagraphStyleAt(start) != style || end < visual.Len() && visual.ParagraphStyleAt(end+1).SoftBreak {
		return "", false
	}
	var only richtext.Run
	for _, run := range visual.Runs(start, end) {
		if only.Text != "" {
			return "", false
		}
		only = run
	}
	return mappedLiteral(richtext.Paragraph{Style: style, Runs: []richtext.Run{only}}, true)
}

// mappedLiteral identifies a plain body the Markdown writer emits literally,
// after any heading or list marker. Styles and contextual Markdown go to
// the full writer.
func mappedLiteral(p richtext.Paragraph, structure bool) (string, bool) {
	style := p.Style
	styled := style != (richtext.ParagraphStyle{})
	if styled && (!structure || !mappedBlockStyle(style)) || len(p.Runs) != 1 ||
		p.Runs[0].Attributes != (richtext.Attributes{}) {
		return "", false
	}
	literal := p.Runs[0].Text
	if literal == "" || !utf8.ValidString(literal) ||
		strings.ContainsAny(literal, "\\*_`[]<~&$\r\n\x00\ufffc") ||
		strings.Contains(literal, "==") || strings.ContainsRune("#>-+=", rune(literal[0])) {
		return "", false
	}
	first, _ := utf8.DecodeRuneInString(literal)
	trimmed := strings.TrimRightFunc(literal, unicode.IsSpace)
	if unicode.IsSpace(first) || strings.HasSuffix(trimmed, "!") ||
		style.Heading > 0 && strings.HasSuffix(trimmed, "#") {
		return "", false
	}
	var i int
	for i < len(literal) && literal[i] >= '0' && literal[i] <= '9' {
		i++
	}
	if i > 0 && i < len(literal) && (literal[i] == '.' || literal[i] == ')') {
		return "", false
	}
	return literal, true
}

func mappedBlockStyle(style richtext.ParagraphStyle) bool {
	if style.Heading > 0 && style.Heading <= 6 {
		return style == (richtext.ParagraphStyle{Heading: style.Heading})
	}
	return style.List != richtext.NoList &&
		style == (richtext.ParagraphStyle{List: style.List, Indent: style.Indent, Checked: style.Checked})
}
