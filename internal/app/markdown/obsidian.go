package markdown

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

var (
	kindHighlight = ast.NewNodeKind("IncipitHighlight")
	kindWikilink  = ast.NewNodeKind("IncipitWikilink")
)

type highlightNode struct {
	ast.BaseInline
}

func (n *highlightNode) Kind() ast.NodeKind { return kindHighlight }
func (n *highlightNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, nil, nil)
}

type wikilinkNode struct {
	ast.BaseInline
	target string
	alias  string
}

func (n *wikilinkNode) Kind() ast.NodeKind { return kindWikilink }
func (n *wikilinkNode) Dump(source []byte, level int) {
	ast.DumpHelper(n, source, level, map[string]string{
		"Target": n.target,
		"Alias":  n.alias,
	}, nil)
}

type highlightDelimiterProcessor struct{}

func (p *highlightDelimiterProcessor) IsDelimiter(b byte) bool { return b == '=' }

func (p *highlightDelimiterProcessor) CanOpenCloser(opener, closer *parser.Delimiter) bool {
	return opener.Char == closer.Char && opener.OriginalLength == 2 && closer.OriginalLength == 2
}

func (p *highlightDelimiterProcessor) OnMatch(consumes int) ast.Node {
	return &highlightNode{}
}

type highlightInlineParser struct{}

var defaultHighlightParser = &highlightInlineParser{}

func (p *highlightInlineParser) Trigger() []byte { return []byte{'='} }

func (p *highlightInlineParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	if before == '\\' {
		return nil
	}
	line, segment := block.PeekLine()
	if len(line) < 2 || line[0] != '=' || line[1] != '=' {
		return nil
	}
	// Do not match runs of 3+ '=' (e.g. setext underline or separator).
	if len(line) >= 3 && line[2] == '=' {
		return nil
	}
	node := parser.ScanDelimiter(line, before, 2, &highlightDelimiterProcessor{})
	if node == nil || node.OriginalLength != 2 {
		return nil
	}
	node.Segment = segment.WithStop(segment.Start + node.OriginalLength)
	block.Advance(node.OriginalLength)
	pc.PushDelimiter(node)
	return node
}

type wikilinkInlineParser struct{}

var defaultWikilinkParser = &wikilinkInlineParser{}

func (p *wikilinkInlineParser) Trigger() []byte { return []byte{'['} }

func (p *wikilinkInlineParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	before := block.PrecendingCharacter()
	if before == '!' || before == '\\' {
		return nil
	}
	line, _ := block.PeekLine()
	if len(line) < 4 || line[0] != '[' || line[1] != '[' {
		return nil
	}
	// Find closing ']]' on the same line, allowing '\|' inside tables.
	closeIdx := -1
	for i := 2; i+1 < len(line); i++ {
		if line[i] == '\n' || line[i] == '\r' {
			break
		}
		if line[i] == '\\' && i+1 < len(line) {
			i++
			continue
		}
		if line[i] == '[' && i+1 < len(line) && line[i+1] == '[' {
			return nil
		}
		if line[i] == ']' && line[i+1] == ']' {
			closeIdx = i
			break
		}
	}
	if closeIdx <= 2 {
		return nil
	}
	inner := string(line[2:closeIdx])
	target, alias := splitWikilinkInner(inner)
	target = strings.TrimSpace(target)
	if target == "" {
		return nil
	}
	block.Advance(closeIdx + 2)
	return &wikilinkNode{
		target: target,
		alias:  strings.TrimSpace(alias),
	}
}

// splitWikilinkInner splits "target|alias" or table-escaped "target\|alias".
func splitWikilinkInner(s string) (target, alias string) {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			return s[:i], s[i+2:]
		}
		if s[i] == '|' {
			return s[:i], s[i+1:]
		}
	}
	return s, ""
}

type obsidianExtension struct{}

var incipitObsidian = &obsidianExtension{}

func (e *obsidianExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(
		parser.WithInlineParsers(
			util.Prioritized(defaultWikilinkParser, 140),
			util.Prioritized(defaultHighlightParser, 490),
		),
	)
}

var mdRichParser = goldmark.New(
	goldmark.WithExtensions(
		extension.Table,
		extension.Strikethrough,
		extension.TaskList,
		incipitMath,
		incipitObsidian,
		incipitRefLinks,
	),
)

// isImageExtension reports whether path looks like an image file.
func isImageExtension(path string) bool {
	// Strip query/fragment if present.
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	dot := strings.LastIndexByte(path, '.')
	if dot < 0 || dot == len(path)-1 {
		return false
	}
	switch strings.ToLower(path[dot+1:]) {
	case "png", "jpg", "jpeg", "gif", "webp", "svg", "avif", "bmp", "ico", "tif", "tiff", "heic":
		return true
	}
	return false
}

// parseObsidianEmbed parses a standalone line `![[target]]` or `![[target|spec]]`.
func parseObsidianEmbed(line string) (target, extra string, ok bool) {
	t := strings.TrimSpace(line)
	if !strings.HasPrefix(t, "![[") || !strings.HasSuffix(t, "]]") || len(t) <= 5 {
		return "", "", false
	}
	inner := t[3 : len(t)-2]
	if strings.Contains(inner, "]]") || strings.Contains(inner, "\n") {
		return "", "", false
	}
	target, extra = splitWikilinkInner(inner)
	target = strings.TrimSpace(target)
	extra = strings.TrimSpace(extra)
	if target == "" {
		return "", "", false
	}
	return target, extra, true
}

func asciiLowerByte(b byte) byte {
	if b >= 'A' && b <= 'Z' {
		return b + ('a' - 'A')
	}
	return b
}

// hasASCIIPrefixFold reports whether s starts with ASCII lowercase prefix.
func hasASCIIPrefixFold(s, lowerPrefix string) bool {
	if len(s) < len(lowerPrefix) {
		return false
	}
	for i := 0; i < len(lowerPrefix); i++ {
		if asciiLowerByte(s[i]) != lowerPrefix[i] {
			return false
		}
	}
	return true
}

// indexASCIICaseInsensitive finds the first byte offset of pure-ASCII lowercase
// needle in s without changing byte lengths on multi-byte Unicode runes.
func indexASCIICaseInsensitive(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return 0
	}
	if n > len(s) {
		return -1
	}
	first := lowerNeedle[0]
	for i := 0; i <= len(s)-n; i++ {
		if asciiLowerByte(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if asciiLowerByte(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// lastIndexASCIICaseInsensitive finds the last byte offset of pure-ASCII
// lowercase needle in s directly on original byte offsets.
func lastIndexASCIICaseInsensitive(s, lowerNeedle string) int {
	n := len(lowerNeedle)
	if n == 0 {
		return len(s)
	}
	if n > len(s) {
		return -1
	}
	first := lowerNeedle[0]
	for i := len(s) - n; i >= 0; i-- {
		if asciiLowerByte(s[i]) != first {
			continue
		}
		match := true
		for j := 1; j < n; j++ {
			if asciiLowerByte(s[i+j]) != lowerNeedle[j] {
				match = false
				break
			}
		}
		if match {
			return i
		}
	}
	return -1
}

// countASCIICaseInsensitive counts non-overlapping occurrences of pure-ASCII
// lowercase needle in s.
func countASCIICaseInsensitive(s, lowerNeedle string) int {
	if lowerNeedle == "" {
		return 0
	}
	count := 0
	for idx := 0; idx < len(s); {
		pos := indexASCIICaseInsensitive(s[idx:], lowerNeedle)
		if pos < 0 {
			return count
		}
		count++
		idx += pos + len(lowerNeedle)
	}
	return count
}

// findTagCloseQuoteAware finds the closing '>' of an HTML tag starting at
// openPos, ignoring any '>' inside single- or double-quoted attribute values.
func findTagCloseQuoteAware(s string, openPos int) int {
	if openPos < 0 || openPos >= len(s) {
		return -1
	}
	var quote byte
	for i := openPos; i < len(s); i++ {
		ch := s[i]
		if quote != 0 {
			if ch == quote {
				quote = 0
			}
			continue
		}
		switch ch {
		case '"', '\'':
			quote = ch
		case '>':
			return i
		}
	}
	return -1
}

// stripHTMLTags returns plain text with HTML tags stripped (used for <summary>),
// handling '>' inside quoted attribute values.
func stripHTMLTags(raw string) string {
	var b strings.Builder
	inTag := false
	var quote byte
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if inTag {
			if quote != 0 {
				if ch == quote {
					quote = 0
				}
				continue
			}
			switch ch {
			case '"', '\'':
				quote = ch
			case '>':
				inTag = false
			}
			continue
		}
		if ch == '<' {
			inTag = true
			quote = 0
			continue
		}
		b.WriteByte(ch)
	}
	return strings.TrimSpace(unescapeMarkdownText(b.String()))
}

// extractDetailsOpenTag parses `<details ...>` using a quote-aware tokenizer
// and separates the boolean `open` attribute from any remaining attributes
// (e.g. `name="faq" data-x="a>b"`).
func extractDetailsOpenTag(line string) (open bool, rawAttrs string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if !hasASCIIPrefixFold(trimmed, "<details") {
		return false, "", false
	}
	if len(trimmed) > 8 {
		c := trimmed[8]
		if c != '>' && c != ' ' && c != '\t' && c != '/' {
			return false, "", false
		}
	}
	gt := findTagCloseQuoteAware(trimmed, 0)
	if gt < 0 {
		return false, "", false
	}
	attrStr := strings.TrimSpace(trimmed[8:gt])
	if attrStr == "" {
		return false, "", true
	}
	// Tokenize attributes so we preserve exact quoting/order for non-open attributes.
	var kept []string
	i := 0
	for i < len(attrStr) {
		for i < len(attrStr) && (attrStr[i] == ' ' || attrStr[i] == '\t') {
			i++
		}
		if i >= len(attrStr) {
			break
		}
		start := i
		for i < len(attrStr) && attrStr[i] != ' ' && attrStr[i] != '\t' && attrStr[i] != '=' {
			i++
		}
		name := attrStr[start:i]
		// Optional =value
		if i < len(attrStr) && attrStr[i] == '=' {
			i++
			if i < len(attrStr) && (attrStr[i] == '"' || attrStr[i] == '\'') {
				q := attrStr[i]
				i++
				for i < len(attrStr) && attrStr[i] != q {
					i++
				}
				if i < len(attrStr) {
					i++
				}
			} else {
				for i < len(attrStr) && attrStr[i] != ' ' && attrStr[i] != '\t' {
					i++
				}
			}
		}
		tok := attrStr[start:i]
		if strings.EqualFold(name, "open") {
			open = true
			continue
		}
		kept = append(kept, tok)
	}
	return open, strings.Join(kept, " "), true
}

// patchDetailsOpenAttr mutates ONLY the `open` attribute on the opening
// `<details ...>` tag inside raw bytes, preserving all other attributes
// (including quoted values containing `>`), `<summary>` HTML, body bytes,
// and line endings byte-for-byte.
func patchDetailsOpenAttr(raw []byte, wantOpen bool) ([]byte, bool) {
	rawStr := string(raw)
	tagStart := indexASCIICaseInsensitive(rawStr, "<details")
	if tagStart < 0 {
		return nil, false
	}
	tagEnd := findTagCloseQuoteAware(rawStr, tagStart)
	if tagEnd < 0 {
		return nil, false
	}
	openTag := rawStr[tagStart : tagEnd+1]
	curOpen, rawAttrs, ok := extractDetailsOpenTag(openTag)
	if !ok {
		return nil, false
	}
	if curOpen == wantOpen {
		return bytes.Clone(raw), true
	}
	var rebuilt strings.Builder
	// Keep original tag casing (e.g. <details or <DETAILS).
	rebuilt.Write(raw[tagStart : tagStart+8])
	if rawAttrs != "" {
		rebuilt.WriteByte(' ')
		rebuilt.WriteString(rawAttrs)
	}
	if wantOpen {
		rebuilt.WriteString(" open")
	}
	rebuilt.WriteByte('>')
	out := make([]byte, 0, len(raw)+6)
	out = append(out, raw[:tagStart]...)
	out = append(out, rebuilt.String()...)
	out = append(out, raw[tagEnd+1:]...)
	return out, true
}
