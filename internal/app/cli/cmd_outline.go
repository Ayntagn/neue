package cli

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/text"
)

type outlineHeading struct {
	Level   int    `json:"level"`
	Text    string `json:"text"`
	Slug    string `json:"slug"`
	Line    int    `json:"line"`
	EndLine int    `json:"endLine"`
}

var outlineMarkdownParser = goldmark.New(goldmark.WithExtensions(extension.GFM))

func (s *session) runOutline(args []string) (*cmdResult, error) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return nil, errUsage("outline requires <path>")
	}
	absPath, vaultRoot, relPath, err := s.resolveNotePath(args[0], true)
	if err != nil {
		return nil, err
	}
	raw, _, err := readNoteFile(vaultRoot, absPath, relPath)
	if err != nil {
		return nil, classifyNoteFSErr("read", absPath, err)
	}

	headings, totalLines := extractOutline(string(raw))

	var human strings.Builder
	for _, h := range headings {
		indent := strings.Repeat("  ", h.Level-1)
		fmt.Fprintf(&human, "%s%s %s (L%d-L%d, #%s)\n", indent, strings.Repeat("#", h.Level), h.Text, h.Line, h.EndLine, h.Slug)
	}
	if len(headings) == 0 {
		human.WriteString("No headings found.\n")
	}

	return &cmdResult{
		Cmd:     "outline",
		ListKey: "headings",
		Data: map[string]any{
			"path":       absPath,
			"relPath":    relPath,
			"totalLines": totalLines,
			"count":      len(headings),
			"headings":   headings,
		},
		Human: human.String(),
	}, nil
}

// frontmatterEndOffset returns the byte offset and skipped line count of an
// optional YAML (---) or TOML (+++) frontmatter block at the start of normalized
// LF text.
func frontmatterEndOffset(normalized string) (byteOffset int, skippedLines int) {
	if normalized == "" {
		return 0, 0
	}
	firstNL := strings.IndexByte(normalized, '\n')
	if firstNL < 0 {
		return 0, 0
	}
	first := strings.TrimRight(normalized[:firstNL], " \t")
	if first != "---" && first != "+++" {
		return 0, 0
	}
	pos := firstNL + 1
	lineCount := 1
	for pos < len(normalized) {
		nl := strings.IndexByte(normalized[pos:], '\n')
		var line string
		var nextPos int
		if nl < 0 {
			line = normalized[pos:]
			nextPos = len(normalized)
		} else {
			line = normalized[pos : pos+nl]
			nextPos = pos + nl + 1
		}
		lineCount++
		trimmed := strings.TrimRight(line, " \t")
		if trimmed == first || (first == "---" && trimmed == "...") {
			return nextPos, lineCount
		}
		pos = nextPos
	}
	return 0, 0
}

// extractOutline parses Markdown with goldmark AST and maps each *ast.Heading's
// source byte offsets to exact 1-based line / endLine ranges and full joined
// heading text, supporting ATX headings, multiline Setext headings, and
// headings inside blockquotes/lists while skipping YAML/TOML frontmatter and
// code blocks.
func extractOutline(raw string) ([]outlineHeading, int) {
	normalized := strings.TrimPrefix(raw, "\uFEFF")
	normalized = strings.ReplaceAll(normalized, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if normalized == "" {
		return []outlineHeading{}, 0
	}
	// Strip a single trailing newline so totalLines matches editor line count.
	trimmedTrailing := strings.TrimSuffix(normalized, "\n")
	totalLines := strings.Count(trimmedTrailing, "\n") + 1

	bodyStartByte, fmLines := frontmatterEndOffset(normalized)
	bodyStr := normalized[bodyStartByte:]
	body := []byte(bodyStr)

	// Build 0-based line start byte offsets within body for O(log N) lookup.
	lineStarts := make([]int, 1, 64)
	lineStarts[0] = 0
	for i := 0; i < len(body); i++ {
		if body[i] == '\n' {
			lineStarts = append(lineStarts, i+1)
		}
	}
	lineAtByte := func(off int) int {
		if off < 0 {
			off = 0
		}
		if off > len(body) {
			off = len(body)
		}
		idx := sort.Search(len(lineStarts), func(i int) bool {
			return lineStarts[i] > off
		}) - 1
		if idx < 0 {
			idx = 0
		}
		return fmLines + idx + 1
	}

	doc := outlineMarkdownParser.Parser().Parse(text.NewReader(body))
	headings := make([]outlineHeading, 0)
	minEnds := make([]int, 0)
	slugCounts := map[string]int{}

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		h, ok := n.(*ast.Heading)
		if !ok {
			return ast.WalkContinue, nil
		}
		title := extractHeadingText(h, body)
		if title == "" {
			return ast.WalkSkipChildren, nil
		}
		if h.Lines().Len() == 0 {
			return ast.WalkSkipChildren, nil
		}

		firstSeg := h.Lines().At(0)
		startLine := lineAtByte(firstSeg.Start)
		lastSeg := h.Lines().At(h.Lines().Len() - 1)
		lastByte := lastSeg.Start
		if lastSeg.Stop > lastSeg.Start {
			lastByte = lastSeg.Stop - 1
		}
		lastLine := lineAtByte(lastByte)
		// If this heading is a Setext heading (not starting with '#' on startLine),
		// include the underline line immediately following lastLine.
		minEnd := lastLine
		if isSetextHeadingInSource(body, lineStarts, firstSeg.Start) && minEnd < totalLines {
			minEnd++
		}

		baseSlug := slugifyHeading(title)
		slug := baseSlug
		if count := slugCounts[baseSlug]; count > 0 {
			slug = fmt.Sprintf("%s-%d", baseSlug, count)
		}
		slugCounts[baseSlug]++
		headings = append(headings, outlineHeading{
			Level: h.Level,
			Text:  title,
			Slug:  slug,
			Line:  startLine,
		})
		minEnds = append(minEnds, minEnd)
		return ast.WalkSkipChildren, nil
	})

	// Compute endLine for each heading: line right before next heading of equal
	// or higher level (smaller or equal Level), else totalLines.
	for i := range headings {
		end := totalLines
		for j := i + 1; j < len(headings); j++ {
			if headings[j].Level <= headings[i].Level {
				end = headings[j].Line - 1
				break
			}
		}
		if end < minEnds[i] {
			end = minEnds[i]
		}
		if end > totalLines {
			end = totalLines
		}
		headings[i].EndLine = end
	}

	return headings, totalLines
}

func isSetextHeadingInSource(body []byte, lineStarts []int, startOff int) bool {
	idx := sort.Search(len(lineStarts), func(i int) bool {
		return lineStarts[i] > startOff
	}) - 1
	if idx < 0 || idx >= len(lineStarts) {
		return false
	}
	lineStart := lineStarts[idx]
	prefix := string(body[lineStart:startOff])
	// Strip container prefixes ('>', list markers, spaces) to see if '#' preceded content.
	return !strings.ContainsRune(prefix, '#')
}

// extractHeadingText joins inline AST children of h into clean single-line
// heading text (joining multiline Setext soft/hard line breaks with a space).
func extractHeadingText(h *ast.Heading, src []byte) string {
	var b strings.Builder
	var walk func(n ast.Node)
	walk = func(n ast.Node) {
		for ch := n.FirstChild(); ch != nil; ch = ch.NextSibling() {
			switch x := ch.(type) {
			case *ast.Text:
				val := unescapeExportDest(string(x.Segment.Value(src)))
				b.WriteString(val)
				if x.SoftLineBreak() || x.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.String:
				b.Write(x.Value)
			case *ast.CodeSpan:
				for cc := x.FirstChild(); cc != nil; cc = cc.NextSibling() {
					if t, ok := cc.(*ast.Text); ok {
						b.Write(t.Segment.Value(src))
						if t.SoftLineBreak() || t.HardLineBreak() {
							b.WriteByte(' ')
						}
					}
				}
			case *ast.AutoLink:
				b.Write(x.Label(src))
			case *ast.RawHTML:
				// Omit raw HTML tags from heading display text.
			default:
				walk(ch)
			}
		}
	}
	walk(h)
	// Collapse internal runs of whitespace (including line joins) cleanly.
	return strings.Join(strings.Fields(b.String()), " ")
}

func parseATXHeading(line string) (int, string, bool) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return 0, "", false
	}
	level := 0
	for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
		level++
	}
	if level == 0 {
		return 0, "", false
	}
	rest := trimmed[level:]
	if len(rest) > 0 && rest[0] != ' ' && rest[0] != '\t' {
		return 0, "", false
	}
	rest = strings.TrimSpace(rest)
	trimmedRight := strings.TrimRight(rest, "#")
	if len(trimmedRight) < len(rest) {
		if trimmedRight == "" || trimmedRight[len(trimmedRight)-1] == ' ' || trimmedRight[len(trimmedRight)-1] == '\t' {
			rest = strings.TrimSpace(trimmedRight)
		}
	}
	if rest == "" {
		return 0, "", false
	}
	return level, rest, true
}

func slugifyHeading(text string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevDash = false
		case r == ' ' || r == '-' || r == '_' || r == '/':
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	slug := strings.Trim(b.String(), "-")
	if slug == "" {
		return "section"
	}
	return slug
}

// headingAtByteOffset returns the deepest heading text active at byteOffset
// inside raw Markdown text (or "" if before the first heading).
func headingAtByteOffset(raw string, byteOffset int) string {
	if byteOffset < 0 {
		return ""
	}
	if byteOffset > len(raw) {
		byteOffset = len(raw)
	}
	lineNo := 1 + strings.Count(raw[:byteOffset], "\n")
	headings, _ := extractOutline(raw)
	active := ""
	for _, h := range headings {
		if h.Line <= lineNo {
			active = h.Text
		} else {
			break
		}
	}
	return active
}
