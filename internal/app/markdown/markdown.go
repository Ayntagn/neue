// Package markdown writes the notebook's structure as standard Markdown:
// a sink, reading documents and slices of them, never read back from.
// The clipboard puts a copy's Markdown beside its own encoding with it,
// and export writes sheets out as files with it.
package markdown

import (
	"slices"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

// Slice formats a slice as standard Markdown with full inline and block
// syntax, its pictures named by their media ids. Callers needing lossless
// internal structure also keep their own encoding of the slice beside it.
func Slice(slice vocab.Slice) string {
	if slice.Empty() {
		return ""
	}
	if len(slice.Nodes) == 0 {
		return formatInlineItems(slice.Inline)
	}
	return writer{}.joinBlocks(slice.Nodes, slice.OpenStart, "\n\n")
}

// Document formats a document's blocks, root's children, as a Markdown
// file holds them, ending in a newline. picture is where a figure's
// picture is linked to, given its media id; nil links the media id.
func Document(root *doc.Node, picture func(media string) string) string {
	var blocks []*doc.Node
	for _, s := range root.Slots() {
		if !s.IsInline() {
			blocks = append(blocks, s.Children()...)
		}
	}
	text := writer{picture: picture}.joinBlocks(blocks, 0, "\n\n")
	if text == "" {
		return ""
	}
	return text + "\n"
}

// writer writes blocks, linking pictures where picture says.
type writer struct {
	picture func(media string) string
}

func (w writer) joinBlocks(nodes []*doc.Node, openStart int, sep string) string {
	var b strings.Builder
	for i, n := range nodes {
		childOpen := 0
		if i == 0 {
			childOpen = openStart
		}
		part := w.formatNode(n, childOpen)
		if i > 0 {
			b.WriteString(sep)
		}
		b.WriteString(part)
	}
	return b.String()
}

func (w writer) formatNode(n *doc.Node, openStart int) string {
	if n == nil {
		return ""
	}
	childOpen := max(openStart-1, 0)
	switch n.Kind() {
	case profile.Paragraph:
		return formatInlineSlot(n.Slot(0))
	case profile.Heading:
		text := formatInlineSlot(n.Slot(0))
		if openStart > 0 {
			return text
		}
		level := min(max(profile.HeadingLevel(n), 1), 6)
		return strings.Repeat(string(profile.HeadingMarker), level) + " " + text
	case profile.Quote:
		inner := w.joinBlocks(n.Slot(0).Children(), childOpen, "\n\n")
		return prefixLines(inner, string(profile.QuoteSpelling)+" ", string(profile.QuoteSpelling))
	case profile.List:
		return w.formatList(n, openStart)
	case profile.Code:
		info := strings.TrimSpace(profile.Schema().Attr(n, profile.FieldInfo).Text())
		body := n.Text()
		fence := strings.Repeat("`", max(3, maxCharRun(body, '`')+1))
		var b strings.Builder
		b.WriteString(fence)
		b.WriteString(info)
		b.WriteByte('\n')
		if body != "" {
			b.WriteString(body)
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		}
		b.WriteString(fence)
		return b.String()
	case profile.Math:
		body := n.Text()
		var b strings.Builder
		b.WriteString(string(profile.MathSpelling))
		b.WriteByte('\n')
		if body != "" {
			b.WriteString(body)
			if !strings.HasSuffix(body, "\n") {
				b.WriteByte('\n')
			}
		}
		b.WriteString(string(profile.MathSpelling))
		return b.String()
	case profile.Divider:
		return string(profile.DividerSpelling)
	case profile.Figure:
		return w.formatFigure(n)
	case profile.Table:
		return formatTable(n)
	case profile.KindFrontmatter:
		return formatFrontmatter(n)
	case profile.KindCallout:
		return w.formatCallout(n)
	case profile.KindDisclosure:
		return w.formatDisclosure(n)
	case profile.KindRawBlock:
		return n.Text()
	}
	// Fallback for any container or block: recurse into its slots.
	var parts []string
	for _, s := range n.Slots() {
		if s.IsInline() {
			if txt := formatInlineSlot(s); txt != "" {
				parts = append(parts, txt)
			}
			continue
		}
		if len(s.Children()) > 0 {
			parts = append(parts, w.joinBlocks(s.Children(), childOpen, "\n\n"))
		}
	}
	return strings.Join(parts, "\n\n")
}

func (w writer) formatFigure(n *doc.Node) string {
	shape := profile.ShapeOf(n)
	media := shape.Media
	if w.picture != nil {
		media = w.picture(media)
	}
	if shape.NeedsHTML() {
		alt := n.Text()
		if alt == "" {
			alt = shape.Alt
		}
		return formatHTMLImage(shape, media, alt)
	}
	caption := formatInlineSlot(n.Slot(0))
	if caption == "" {
		caption = shape.Alt
	}
	caption = altReplacer.Replace(caption)
	if strings.ContainsAny(media, " ()\t\n") {
		media = "<" + media + ">"
	}
	return "![" + caption + "](" + media + ")"
}

func (w writer) formatList(n *doc.Node, openStart int) string {
	style := profile.ListStyleOf(n)
	start := profile.ListStart(n)
	items := n.Slot(0).Children()
	var b strings.Builder
	for i, item := range items {
		if i > 0 {
			b.WriteByte('\n')
		}
		childOpen := 0
		if i == 0 && openStart > 1 {
			childOpen = openStart - 1
		}
		b.WriteString(w.formatItem(item, style, start+i, childOpen))
	}
	return b.String()
}

func (w writer) formatItem(item *doc.Node, style profile.ListStyle, ordinal, openStart int) string {
	marker := string(profile.BulletSpellings[0]) + " "
	if style == profile.Ordered {
		marker = strconv.Itoa(ordinal) + ". "
	}
	indent := strings.Repeat(" ", len(marker))
	switch profile.TaskOf(item) {
	case profile.TaskOpen:
		marker += string(profile.TaskOpenSpelling) + " "
	case profile.TaskDone:
		marker += string(profile.TaskDoneSpelling) + " "
	}
	var b strings.Builder
	b.WriteString(marker)
	head := formatInlineSlot(item.Slot(0))
	lines := strings.Split(head, "\n")
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
			if l != "" {
				b.WriteString(indent)
			}
		}
		b.WriteString(l)
	}
	if item.NumSlots() > 1 {
		children := item.Slot(1).Children()
		for i, c := range children {
			cOpen := 0
			if i == 0 {
				cOpen = max(openStart-1, 0)
			}
			rendered := w.formatNode(c, cOpen)
			if i == 0 && c.Kind() == profile.List {
				b.WriteByte('\n')
			} else {
				b.WriteString("\n\n")
			}
			b.WriteString(indentLines(rendered, indent))
		}
	}
	return b.String()
}

func formatFrontmatter(n *doc.Node) string {
	delim := "---"
	if profile.FrontmatterFormatOf(n) == profile.FrontmatterTOML {
		delim = "+++"
	}
	body := n.Text()
	if body == "" {
		return delim + "\n" + delim
	}
	var b strings.Builder
	b.WriteString(delim)
	b.WriteByte('\n')
	b.WriteString(body)
	if !strings.HasSuffix(body, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(delim)
	return b.String()
}

func (w writer) formatCallout(n *doc.Node) string {
	spec := profile.CalloutOf(n)
	kw := spec.RawType
	if kw == "" {
		kw = string(spec.Tone)
	}
	if kw == "" {
		kw = string(profile.CalloutNote)
	}
	fold := ""
	if spec.Foldable {
		if spec.Collapsed {
			fold = "-"
		} else {
			fold = "+"
		}
	}
	header := "> [!" + kw + "]" + fold
	if spec.Title != "" {
		header += " " + spec.Title
	}
	children := n.Slot(0).Children()
	if len(children) == 0 {
		return header
	}
	inner := w.joinBlocks(children, 0, "\n\n")
	if inner == "" {
		return header
	}
	return header + "\n" + prefixLines(inner, "> ", ">")
}

func (w writer) formatDisclosure(n *doc.Node) string {
	spec := profile.DisclosureOf(n)
	var b strings.Builder
	b.WriteString("<details")
	if spec.RawAttrs != "" {
		b.WriteByte(' ')
		b.WriteString(spec.RawAttrs)
	}
	if spec.Open {
		b.WriteString(" open")
	}
	b.WriteByte('>')
	summaryLine := ""
	if spec.RawSummary != "" && stripHTMLTags(spec.RawSummary) == spec.Summary {
		summaryLine = spec.RawSummary
	} else if spec.Summary != "" {
		summaryLine = "<summary>" + spec.Summary + "</summary>"
	}
	if summaryLine != "" {
		b.WriteByte('\n')
		b.WriteString(summaryLine)
	}
	children := n.Slot(0).Children()
	if len(children) > 0 {
		inner := w.joinBlocks(children, 0, "\n\n")
		if inner != "" {
			b.WriteString("\n\n")
			b.WriteString(inner)
		}
	}
	b.WriteString("\n</details>")
	return b.String()
}

func formatTable(n *doc.Node) string {
	rows := n.Slot(0).Children()
	if len(rows) == 0 {
		return ""
	}
	shape := profile.TableShapeOf(n)
	cols := len(shape.Columns)
	if cols == 0 {
		cols = rows[0].Slot(0).Len()
	}
	var b strings.Builder
	writeRow := func(cells []string) {
		b.WriteString("| ")
		b.WriteString(strings.Join(cells, " | "))
		b.WriteString(" |")
	}
	rowCells := func(r *doc.Node) []string {
		out := make([]string, cols)
		children := r.Slot(0).Children()
		for j := range cols {
			if j >= len(children) {
				continue
			}
			cell := formatInlineSlot(children[j].Slot(0))
			cell = strings.ReplaceAll(cell, "\r\n", "\n")
			cell = strings.ReplaceAll(cell, "\n", " ")
			cell = strings.ReplaceAll(cell, "|", `\|`)
			out[j] = cell
		}
		return out
	}
	writeRow(rowCells(rows[0]))
	delims := make([]string, cols)
	for j := range cols {
		var align profile.Align
		if j < len(shape.Columns) {
			align = shape.Columns[j].Align
		}
		switch align {
		case profile.AlignCenter:
			delims[j] = ":---:"
		case profile.AlignEnd:
			delims[j] = "---:"
		default:
			delims[j] = "---"
		}
	}
	b.WriteByte('\n')
	writeRow(delims)
	for _, r := range rows[1:] {
		b.WriteByte('\n')
		writeRow(rowCells(r))
	}
	return b.String()
}

func formatInlineSlot(s doc.Slot) string {
	var items []doc.Item
	s.Content().Each(func(_ int, it doc.Item) bool {
		items = append(items, it)
		return true
	})
	return formatInlineItems(items)
}

var (
	wrapMarksOrder = []doc.MarkKind{profile.Strong, profile.Emphasis, profile.Strike, profile.MarkHighlight, profile.MarkWavy}
	altReplacer    = strings.NewReplacer("[", `\[`, "]", `\]`)
)

func markOpen(k doc.MarkKind) string {
	switch k {
	case profile.Strong:
		return string(profile.StrongSpellings[0])
	case profile.Emphasis:
		return string(profile.EmphasisSpellings[0])
	case profile.Strike:
		return string(profile.StrikeMarkdownSpelling)
	case profile.MarkHighlight:
		return "=="
	case profile.MarkWavy:
		return `<u class="wavy">`
	default:
		return ""
	}
}

func markClose(k doc.MarkKind) string {
	switch k {
	case profile.MarkWavy:
		return "</u>"
	default:
		return markOpen(k)
	}
}

type inlinePiece struct {
	text  string
	node  *doc.Node
	code  bool
	marks []doc.MarkKind
}

func formatInlineItems(items []doc.Item) string {
	if len(items) == 0 {
		return ""
	}
	lines := splitInlineLines(items)
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		formatInlineLine(&b, line)
	}
	return b.String()
}

func splitInlineLines(items []doc.Item) [][]doc.Item {
	lines := [][]doc.Item{{}}
	for _, it := range items {
		if it.Node != nil {
			lines[len(lines)-1] = append(lines[len(lines)-1], it)
			continue
		}
		if !strings.Contains(it.Text, "\n") {
			if it.Text != "" {
				lines[len(lines)-1] = append(lines[len(lines)-1], it)
			}
			continue
		}
		parts := strings.Split(it.Text, "\n")
		for i, part := range parts {
			if part != "" {
				lines[len(lines)-1] = append(lines[len(lines)-1], doc.Item{Text: part, Marks: it.Marks})
			}
			if i+1 < len(parts) {
				lines = append(lines, nil)
			}
		}
	}
	return lines
}

func formatInlineLine(b *strings.Builder, items []doc.Item) {
	if len(items) == 0 {
		return
	}
	if !hasRefMarks(items) {
		formatInlineLinePlain(b, items)
		return
	}
	for i := 0; i < len(items); {
		it := items[i]
		if it.Node == nil && it.Marks != nil {
			if lm, ok := it.Marks.Get(profile.MarkLink); ok {
				target := profile.LinkTarget(lm)
				title := profile.LinkTitle(lm)
				ref := profile.LinkRef(lm)
				style := profile.LinkStyle(lm)
				j := i + 1
				for j < len(items) && items[j].Node == nil && items[j].Marks != nil {
					if nm, ok2 := items[j].Marks.Get(profile.MarkLink); ok2 && lm.Attrs.Equal(nm.Attrs) {
						j++
						continue
					}
					break
				}
				// Strip MarkLink from the group and format its inner inline runs.
				innerItems := make([]doc.Item, j-i)
				for k := range innerItems {
					src := items[i+k]
					innerItems[k] = doc.Item{Text: src.Text, Marks: src.Marks.Without(profile.MarkLink)}
				}
				var inner strings.Builder
				formatInlineLinePlain(&inner, innerItems)
				writeMarkdownLink(b, inner.String(), target, title, ref, style)
				i = j
				continue
			}
			if wm, ok := it.Marks.Get(profile.MarkWikilink); ok {
				target := profile.WikilinkTarget(wm)
				alias := profile.WikilinkAlias(wm)
				j := i + 1
				var textBuf strings.Builder
				textBuf.WriteString(it.Text)
				for j < len(items) && items[j].Node == nil && items[j].Marks != nil {
					if nm, ok2 := items[j].Marks.Get(profile.MarkWikilink); ok2 &&
						profile.WikilinkTarget(nm) == target && profile.WikilinkAlias(nm) == alias {
						textBuf.WriteString(items[j].Text)
						j++
						continue
					}
					break
				}
				// Preserve outer wrapping marks if present on the wikilink.
				outerMarks := extractWrapMarks(it.Marks)
				for _, m := range outerMarks {
					b.WriteString(markOpen(m))
				}
				label := textBuf.String()
				b.WriteString("[[")
				b.WriteString(target)
				if label != "" && label != target {
					b.WriteByte('|')
					b.WriteString(label)
				} else if alias != "" && alias != target {
					b.WriteByte('|')
					b.WriteString(alias)
				}
				b.WriteString("]]")
				for k := len(outerMarks) - 1; k >= 0; k-- {
					b.WriteString(markClose(outerMarks[k]))
				}
				i = j
				continue
			}
		}
		// Collect maximal run without MarkLink or MarkWikilink.
		j := i + 1
		for j < len(items) {
			if items[j].Node == nil && items[j].Marks != nil &&
				(items[j].Marks.Has(profile.MarkLink) || items[j].Marks.Has(profile.MarkWikilink)) {
				break
			}
			j++
		}
		formatInlineLinePlain(b, items[i:j])
		i = j
	}
}

func hasRefMarks(items []doc.Item) bool {
	for _, it := range items {
		if it.Node == nil && it.Marks != nil &&
			(it.Marks.Has(profile.MarkLink) || it.Marks.Has(profile.MarkWikilink)) {
			return true
		}
	}
	return false
}

func writeMarkdownLink(b *strings.Builder, label, target, title, ref, style string) {
	switch style {
	case profile.LinkStyleAuto:
		if target == "mailto:"+label && label != "" && !strings.ContainsAny(label, " \t\n\r<>") {
			b.WriteByte('<')
			b.WriteString(label)
			b.WriteByte('>')
			return
		}
		if target != "" && !strings.ContainsAny(target, " \t\n\r<>") {
			b.WriteByte('<')
			b.WriteString(target)
			b.WriteByte('>')
			return
		}
	case profile.LinkStyleFull:
		if ref != "" {
			b.WriteByte('[')
			b.WriteString(escapeLinkLabel(label))
			b.WriteString("][")
			b.WriteString(ref)
			b.WriteByte(']')
			return
		}
	case profile.LinkStyleCollapsed:
		emittedLabel := escapeLinkLabel(label)
		if ref != "" && NormalizeRefLabel(emittedLabel) != NormalizeRefLabel(ref) {
			b.WriteByte('[')
			b.WriteString(emittedLabel)
			b.WriteString("][")
			b.WriteString(ref)
			b.WriteByte(']')
			return
		}
		b.WriteByte('[')
		b.WriteString(emittedLabel)
		b.WriteString("][]")
		return
	case profile.LinkStyleShortcut:
		emittedLabel := escapeLinkLabel(label)
		if ref != "" && NormalizeRefLabel(emittedLabel) != NormalizeRefLabel(ref) {
			b.WriteByte('[')
			b.WriteString(emittedLabel)
			b.WriteString("][")
			b.WriteString(ref)
			b.WriteByte(']')
			return
		}
		b.WriteByte('[')
		b.WriteString(emittedLabel)
		b.WriteByte(']')
		return
	}
	b.WriteByte('[')
	b.WriteString(escapeLinkLabel(label))
	b.WriteString("](")
	b.WriteString(formatLinkDestination(target, false))
	if title != "" {
		b.WriteString(` "`)
		b.WriteString(linkTitleEscaper.Replace(title))
		b.WriteByte('"')
	}
	b.WriteByte(')')
}

// escapeLinkLabel escapes '[' and ']' in Markdown link label text while leaving
// inline backtick code spans untouched so code brackets stay literal.
func escapeLinkLabel(label string) string {
	if !strings.ContainsAny(label, "[]") {
		return label
	}
	var b strings.Builder
	b.Grow(len(label) + 4)
	for i := 0; i < len(label); {
		if label[i] == '`' {
			ticks := 0
			for i+ticks < len(label) && label[i+ticks] == '`' {
				ticks++
			}
			j := i + ticks
			found := -1
			for j < len(label) {
				if label[j] != '`' {
					j++
					continue
				}
				c := 0
				for j+c < len(label) && label[j+c] == '`' {
					c++
				}
				if c == ticks {
					found = j + c
					break
				}
				j += c
			}
			if found > 0 {
				b.WriteString(label[i:found])
				i = found
				continue
			}
			b.WriteString(label[i : i+ticks])
			i += ticks
			continue
		}
		if label[i] == '[' || label[i] == ']' {
			b.WriteByte('\\')
		}
		b.WriteByte(label[i])
		i++
	}
	return b.String()
}

func formatInlineLinePlain(b *strings.Builder, items []doc.Item) {
	if len(items) == 0 {
		return
	}
	pieces := normalizePieces(items)
	var stack []doc.MarkKind
	closeTo := func(keep int) {
		for len(stack) > keep {
			m := stack[len(stack)-1]
			b.WriteString(markClose(m))
			stack = stack[:len(stack)-1]
		}
	}
	for i, p := range pieces {
		if p.node != nil {
			closeTo(0)
			if p.node.Kind() == profile.Formula {
				b.WriteString(string(profile.FormulaSpelling))
				b.WriteString(p.node.Text())
				b.WriteString(string(profile.FormulaSpelling))
			} else {
				b.WriteString(p.node.Text())
			}
			continue
		}
		if p.code {
			closeTo(0)
			writeCodeSpan(b, p.text)
			continue
		}
		if len(p.marks) == 0 {
			closeTo(0)
			b.WriteString(p.text)
			continue
		}
		cut := len(stack)
		for k, m := range stack {
			if !slices.Contains(p.marks, m) {
				cut = k
				break
			}
		}
		closeTo(cut)
		var missing []doc.MarkKind
		for _, m := range p.marks {
			if !slices.Contains(stack, m) {
				missing = append(missing, m)
			}
		}
		slices.SortStableFunc(missing, func(x, y doc.MarkKind) int {
			rx, ry := markReach(pieces[i:], x), markReach(pieces[i:], y)
			if rx != ry {
				return ry - rx
			}
			return slices.Index(wrapMarksOrder, x) - slices.Index(wrapMarksOrder, y)
		})
		for _, m := range missing {
			b.WriteString(markOpen(m))
			stack = append(stack, m)
		}
		b.WriteString(p.text)
	}
	closeTo(0)
}

func normalizePieces(items []doc.Item) []inlinePiece {
	var raw []inlinePiece
	for _, it := range items {
		if it.Node != nil {
			raw = append(raw, inlinePiece{node: it.Node})
			continue
		}
		if it.Text == "" {
			continue
		}
		if it.Marks != nil && it.Marks.Has(profile.CodeMark) {
			if n := len(raw); n > 0 && raw[n-1].code {
				raw[n-1].text += it.Text
			} else {
				raw = append(raw, inlinePiece{text: it.Text, code: true})
			}
			continue
		}
		marks := extractWrapMarks(it.Marks)
		if n := len(raw); n > 0 && raw[n-1].node == nil && !raw[n-1].code && slices.Equal(raw[n-1].marks, marks) {
			raw[n-1].text += it.Text
		} else {
			raw = append(raw, inlinePiece{text: it.Text, marks: marks})
		}
	}
	// Hoist boundary whitespace out of opening/closing delimiters so CommonMark
	// always sees valid left/right-flanking emphasis runs.
	var out []inlinePiece
	for i, p := range raw {
		if p.node != nil || p.code || len(p.marks) == 0 {
			out = append(out, p)
			continue
		}
		var prevMarks, nextMarks []doc.MarkKind
		if i > 0 && raw[i-1].node == nil && !raw[i-1].code {
			prevMarks = raw[i-1].marks
		}
		if i+1 < len(raw) && raw[i+1].node == nil && !raw[i+1].code {
			nextMarks = raw[i+1].marks
		}
		text := p.text
		if opensNewFlankingMark(prevMarks, p.marks) {
			lead, rest := splitLeadingSpace(text)
			if lead != "" {
				out = append(out, inlinePiece{text: lead, marks: hoistedMarks(p.marks, prevMarks)})
				text = rest
			}
		}
		if text == "" {
			continue
		}
		if dropsFlankingMark(p.marks, nextMarks) {
			mid, trail := splitTrailingSpace(text)
			if mid != "" {
				out = append(out, inlinePiece{text: mid, marks: p.marks})
			}
			if trail != "" {
				out = append(out, inlinePiece{text: trail, marks: hoistedMarks(p.marks, nextMarks)})
			}
		} else {
			out = append(out, inlinePiece{text: text, marks: p.marks})
		}
	}
	return coalesceInline(out)
}

func coalesceInline(in []inlinePiece) []inlinePiece {
	var out []inlinePiece
	for _, p := range in {
		if p.node == nil && !p.code && p.text == "" {
			continue
		}
		if n := len(out); n > 0 && p.node == nil && !p.code && out[n-1].node == nil && !out[n-1].code && slices.Equal(out[n-1].marks, p.marks) {
			out[n-1].text += p.text
			continue
		}
		out = append(out, p)
	}
	return out
}

func extractWrapMarks(ms *doc.MarkSet) []doc.MarkKind {
	if ms == nil || ms.Empty() {
		return nil
	}
	var out []doc.MarkKind
	for _, m := range wrapMarksOrder {
		if ms.Has(m) {
			out = append(out, m)
		}
	}
	return out
}

// isFlankingMark reports whether m serializes with Markdown flanking delimiters
// (**, *, ~~, ==) that require boundary whitespace to be hoisted outside.
// HTML-tagged marks like MarkWavy (<u class="wavy">...</u>) allow inner boundary
// whitespace directly and must never be hoisted.
func isFlankingMark(m doc.MarkKind) bool {
	switch m {
	case profile.Strong, profile.Emphasis, profile.Strike, profile.MarkHighlight:
		return true
	default:
		return false
	}
}

func opensNewFlankingMark(prev, cur []doc.MarkKind) bool {
	for _, m := range cur {
		if isFlankingMark(m) && !slices.Contains(prev, m) {
			return true
		}
	}
	return false
}

func dropsFlankingMark(cur, next []doc.MarkKind) bool {
	for _, m := range cur {
		if isFlankingMark(m) && !slices.Contains(next, m) {
			return true
		}
	}
	return false
}

// hoistedMarks returns the marks kept on hoisted boundary whitespace: every
// non-flanking mark (such as MarkWavy) plus any flanking mark shared with the
// adjacent piece.
func hoistedMarks(cur, neighbor []doc.MarkKind) []doc.MarkKind {
	var out []doc.MarkKind
	for _, m := range cur {
		if !isFlankingMark(m) || slices.Contains(neighbor, m) {
			out = append(out, m)
		}
	}
	return out
}

func splitLeadingSpace(s string) (lead, rest string) {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i], s[i:]
}

func splitTrailingSpace(s string) (mid, trail string) {
	i := len(s)
	for i > 0 && (s[i-1] == ' ' || s[i-1] == '\t') {
		i--
	}
	return s[:i], s[i:]
}

func markReach(pieces []inlinePiece, k doc.MarkKind) int {
	n := 0
	for _, p := range pieces {
		if p.node != nil || p.code || !slices.Contains(p.marks, k) {
			break
		}
		n++
	}
	return n
}

func writeCodeSpan(b *strings.Builder, s string) {
	fence := strings.Repeat("`", maxCharRun(s, '`')+1)
	pad := len(s) > 0 && (s[0] == '`' || s[len(s)-1] == '`' || (len(strings.TrimSpace(s)) > 0 && s[0] == ' ' && s[len(s)-1] == ' '))
	b.WriteString(fence)
	if pad {
		b.WriteByte(' ')
	}
	b.WriteString(s)
	if pad {
		b.WriteByte(' ')
	}
	b.WriteString(fence)
}

func maxCharRun(s string, target byte) int {
	best, cur := 0, 0
	for i := 0; i < len(s); i++ {
		if s[i] == target {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

func prefixLines(s, prefix, empty string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l == "" {
			lines[i] = empty
		} else {
			lines[i] = prefix + l
		}
	}
	return strings.Join(lines, "\n")
}

func indentLines(s, indent string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if l != "" {
			lines[i] = indent + l
		}
	}
	return strings.Join(lines, "\n")
}
