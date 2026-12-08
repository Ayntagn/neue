package markdown

import (
	"html"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/yuin/goldmark/ast"
)

var htmlAttrReplacer = strings.NewReplacer(
	"&", "&amp;",
	`"`, "&quot;",
	"<", "&lt;",
	">", "&gt;",
)

func escapeHTMLAttr(s string) string {
	return htmlAttrReplacer.Replace(s)
}

// formatHTMLImage serializes a styled Figure shape into clean GitHub-compatible
// HTML, emitting only non-empty/non-zero attributes.
func formatHTMLImage(shape profile.Shape, media, alt string) string {
	var b strings.Builder
	centeredBlock := !shape.Inline && shape.Float == profile.FloatNone && shape.ExplicitAlign && shape.Align == profile.AlignCenter
	if centeredBlock {
		b.WriteString(`<p align="center">`)
	}
	b.WriteString(`<img src="`)
	b.WriteString(escapeHTMLAttr(media))
	b.WriteByte('"')
	if alt != "" {
		b.WriteString(` alt="`)
		b.WriteString(escapeHTMLAttr(alt))
		b.WriteByte('"')
	}
	if dw := strings.TrimSpace(shape.DisplayWidth); dw != "" {
		b.WriteString(` width="`)
		b.WriteString(escapeHTMLAttr(dw))
		b.WriteByte('"')
	}
	if dh := strings.TrimSpace(shape.DisplayHeight); dh != "" {
		b.WriteString(` height="`)
		b.WriteString(escapeHTMLAttr(dh))
		b.WriteByte('"')
	}
	if shape.HSpace > 0 {
		b.WriteString(` hspace="`)
		b.WriteString(strconv.Itoa(shape.HSpace))
		b.WriteByte('"')
	}
	if shape.VSpace > 0 {
		b.WriteString(` vspace="`)
		b.WriteString(strconv.Itoa(shape.VSpace))
		b.WriteByte('"')
	}
	if !shape.Inline {
		switch shape.Float {
		case profile.FloatLeft:
			b.WriteString(` align="left"`)
		case profile.FloatRight:
			b.WriteString(` align="right"`)
		default:
			if shape.Align == profile.AlignEnd {
				b.WriteString(` align="right"`)
			}
		}
	}
	if shape.Inline {
		b.WriteString(` data-inline="true"`)
	}
	b.WriteByte('>')
	if centeredBlock {
		b.WriteString(`</p>`)
	}
	return b.String()
}

// isStandaloneHTMLImageLine reports whether line is a standalone `<img ...>` tag
// with no surrounding prose.
func isStandaloneHTMLImageLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if !hasTagPrefix(trimmed, "<img") {
		return false
	}
	_, ok := parseHTMLImageBlock(trimmed, Options{})
	return ok
}

// matchHTMLImageBlock checks whether lines starting at start form a standalone
// `<img ...>` or `<p|div|center><img ...></p|div|center>` HTML image block.
func matchHTMLImageBlock(lines []rawLine, start int) (int, bool) {
	trimmed := strings.TrimSpace(lines[start].text)
	if hasTagPrefix(trimmed, "<img") {
		if _, ok := parseHTMLImageBlock(trimmed, Options{}); ok {
			return start, true
		}
		// Allow multi-line <img ...> tag up to its closing '>'.
		var buf strings.Builder
		limit := min(len(lines), start+8)
		for j := start; j < limit; j++ {
			if j > start {
				if strings.TrimSpace(lines[j].text) == "" {
					break
				}
				buf.WriteByte('\n')
			}
			buf.WriteString(lines[j].text)
			if _, ok := parseHTMLImageBlock(buf.String(), Options{}); ok {
				return j, true
			}
		}
		return start, false
	}

	var closeTag string
	switch {
	case hasTagPrefix(trimmed, "<p"):
		closeTag = "</p>"
	case hasTagPrefix(trimmed, "<div"):
		closeTag = "</div>"
	case hasTagPrefix(trimmed, "<center"):
		closeTag = "</center>"
	default:
		return start, false
	}

	var buf strings.Builder
	limit := min(len(lines), start+10)
	for j := start; j < limit; j++ {
		if j > start {
			if strings.TrimSpace(lines[j].text) == "" {
				break
			}
			buf.WriteByte('\n')
		}
		buf.WriteString(lines[j].text)
		if indexASCIICaseInsensitive(lines[j].text, closeTag) >= 0 {
			if _, ok := parseHTMLImageBlock(buf.String(), Options{}); ok {
				return j, true
			}
			return start, false
		}
	}
	return start, false
}

func hasTagPrefix(trimmed, lowerTag string) bool {
	if !hasASCIIPrefixFold(trimmed, lowerTag) {
		return false
	}
	if len(trimmed) == len(lowerTag) {
		return false
	}
	c := trimmed[len(lowerTag)]
	return c == ' ' || c == '\t' || c == '>' || c == '/'
}

// parseHTMLImageBlock parses a standalone `<img ...>` or `<p|div|center><img ...></...>`
// HTML snippet into a profile.Shape.
func parseHTMLImageBlock(raw string, opt Options) (profile.Shape, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || s[0] != '<' {
		return profile.Shape{}, false
	}

	wrapperAlign := ""
	inner := s

	// Check for optional <p>, <div>, or <center> wrapper.
	if hasTagPrefix(s, "<p") || hasTagPrefix(s, "<div") || hasTagPrefix(s, "<center") {
		tagName, wrapAttrs, gt, selfClosing, ok := parseOpenHTMLTag(s)
		if !ok || selfClosing {
			return profile.Shape{}, false
		}
		closeTag := "</" + tagName + ">"
		closeIdx := lastIndexASCIICaseInsensitive(s, closeTag)
		if closeIdx < gt+1 {
			return profile.Shape{}, false
		}
		if strings.TrimSpace(s[closeIdx+len(closeTag):]) != "" {
			return profile.Shape{}, false
		}
		if tagName == "center" {
			wrapperAlign = "center"
		} else if a, has := wrapAttrs["align"]; has {
			wrapperAlign = strings.ToLower(strings.TrimSpace(a))
		}
		inner = strings.TrimSpace(s[gt+1 : closeIdx])
	}

	if !hasTagPrefix(inner, "<img") {
		return profile.Shape{}, false
	}
	tagName, attrs, gt, _, ok := parseOpenHTMLTag(inner)
	if !ok || tagName != "img" {
		return profile.Shape{}, false
	}
	// Ensure no trailing content after the single <img> tag (allow optional </img>).
	rest := strings.TrimSpace(inner[gt+1:])
	if rest != "" && !strings.EqualFold(rest, "</img>") {
		return profile.Shape{}, false
	}

	src := sanitizeInlineText(strings.TrimSpace(attrs["src"]))
	if src == "" {
		return profile.Shape{}, false
	}

	pic := profile.Picture{Media: src}
	if opt.Picture != nil {
		if resolved, ok := opt.Picture(src); ok && resolved.Media != "" {
			pic = resolved
		}
	}

	shape := profile.Shape{
		Picture:       pic,
		Align:         profile.AlignStart,
		Alt:           sanitizeInlineText(attrs["alt"]),
		DisplayWidth:  sanitizeInlineText(strings.TrimSpace(attrs["width"])),
		DisplayHeight: sanitizeInlineText(strings.TrimSpace(attrs["height"])),
		HSpace:        parseHTMLSpaceAttr(attrs["hspace"]),
		VSpace:        parseHTMLSpaceAttr(attrs["vspace"]),
	}

	if v, has := attrs["data-inline"]; has {
		lv := strings.ToLower(strings.TrimSpace(v))
		if lv == "" || lv == "true" || lv == "1" || lv == "yes" {
			shape.Inline = true
		}
	}

	imgAlign := strings.ToLower(strings.TrimSpace(attrs["align"]))
	switch imgAlign {
	case "left":
		shape.Float = profile.FloatLeft
		shape.Align = profile.AlignStart
		shape.ExplicitAlign = false
	case "right":
		shape.Float = profile.FloatRight
		shape.Align = profile.AlignEnd
		shape.ExplicitAlign = false
	case "center", "middle":
		shape.Float = profile.FloatNone
		shape.Align = profile.AlignCenter
		shape.ExplicitAlign = true
	default:
		switch wrapperAlign {
		case "center", "middle":
			shape.Float = profile.FloatNone
			shape.Align = profile.AlignCenter
			shape.ExplicitAlign = true
		case "right":
			shape.Float = profile.FloatNone
			shape.Align = profile.AlignEnd
			shape.ExplicitAlign = false
		case "left":
			shape.Float = profile.FloatNone
			shape.Align = profile.AlignStart
			shape.ExplicitAlign = false
		}
	}

	return shape, true
}

func parseHTMLSpaceAttr(raw string) int {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.TrimSuffix(s, "px")
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0
	}
	return min(n, 200)
}

// parseOpenHTMLTag parses `<tagName attr="val" ...>` at index 0 of s using a
// quote-aware attribute scanner.
func parseOpenHTMLTag(s string) (tagName string, attrs map[string]string, gt int, selfClosing bool, ok bool) {
	if len(s) < 3 || s[0] != '<' {
		return "", nil, -1, false, false
	}
	gt = findTagCloseQuoteAware(s, 0)
	if gt < 0 {
		return "", nil, -1, false, false
	}
	inner := s[1:gt]
	if strings.HasSuffix(strings.TrimRight(inner, " \t\r\n"), "/") {
		selfClosing = true
		inner = strings.TrimSuffix(strings.TrimRight(inner, " \t\r\n"), "/")
	}
	i := 0
	for i < len(inner) && isHTMLTagNameChar(inner[i]) {
		i++
	}
	if i == 0 {
		return "", nil, -1, false, false
	}
	tagName = strings.ToLower(inner[:i])
	attrs = make(map[string]string)

	for i < len(inner) {
		for i < len(inner) && isHTMLSpace(inner[i]) {
			i++
		}
		if i >= len(inner) {
			break
		}
		nameStart := i
		for i < len(inner) && !isHTMLSpace(inner[i]) && inner[i] != '=' && inner[i] != '/' {
			i++
		}
		if i == nameStart {
			i++
			continue
		}
		name := strings.ToLower(inner[nameStart:i])
		for i < len(inner) && isHTMLSpace(inner[i]) {
			i++
		}
		val := ""
		if i < len(inner) && inner[i] == '=' {
			i++
			for i < len(inner) && isHTMLSpace(inner[i]) {
				i++
			}
			if i < len(inner) && (inner[i] == '"' || inner[i] == '\'') {
				q := inner[i]
				i++
				valStart := i
				for i < len(inner) && inner[i] != q {
					i++
				}
				val = html.UnescapeString(inner[valStart:i])
				if i < len(inner) && inner[i] == q {
					i++
				}
			} else {
				valStart := i
				for i < len(inner) && !isHTMLSpace(inner[i]) {
					i++
				}
				val = html.UnescapeString(inner[valStart:i])
			}
		}
		attrs[name] = val
	}
	return tagName, attrs, gt, selfClosing, true
}

func isHTMLSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func isHTMLTagNameChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-'
}

// standaloneParagraphRawHTML returns the combined raw HTML string when p
// consists solely of RawHTML nodes (and optional whitespace Text nodes).
func standaloneParagraphRawHTML(src []byte, p *ast.Paragraph) (string, bool) {
	var b strings.Builder
	hasRaw := false
	for ch := p.FirstChild(); ch != nil; ch = ch.NextSibling() {
		switch v := ch.(type) {
		case *ast.RawHTML:
			hasRaw = true
			for i := range v.Segments.Len() {
				seg := v.Segments.At(i)
				b.Write(seg.Value(src))
			}
		case *ast.Text:
			if strings.TrimSpace(string(v.Value(src))) != "" {
				return "", false
			}
			b.Write(v.Value(src))
		default:
			return "", false
		}
	}
	if !hasRaw {
		return "", false
	}
	return b.String(), true
}
