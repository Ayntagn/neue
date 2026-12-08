package litebrowser

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

type mdRenderer struct {
	baseURL *url.URL
	buf     strings.Builder
	toc     []TOCItem
}

func renderNodeToMarkdown(root *html.Node, baseURL *url.URL) (string, []TOCItem) {
	r := &mdRenderer{baseURL: baseURL}
	if root != nil {
		r.renderBlock(root, 0)
	}
	md := normalizeMarkdownSpacing(r.buf.String())
	return md, r.toc
}

func (r *mdRenderer) renderBlock(n *html.Node, listDepth int) {
	if n.Type == html.TextNode {
		txt := collapseSpaces(n.Data)
		if txt != "" {
			r.buf.WriteString(txt)
			r.buf.WriteString("\n\n")
		}
		return
	}
	if n.Type != html.ElementNode {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			r.renderBlock(c, listDepth)
		}
		return
	}
	if isChromeNode(n) {
		return
	}

	tag := strings.ToLower(n.Data)
	switch tag {
	case "h1", "h2", "h3", "h4", "h5", "h6":
		level := int(tag[1] - '0')
		title := strings.TrimSpace(r.renderInlineChildren(n))
		if title != "" {
			anchor := strings.TrimSpace(attrVal(n, "id"))
			if anchor == "" {
				anchor = slugifyAnchor(title)
			}
			r.toc = append(r.toc, TOCItem{Level: level, Title: title, Anchor: anchor})
			r.ensureBlankLine()
			r.buf.WriteString(strings.Repeat("#", level))
			r.buf.WriteByte(' ')
			r.buf.WriteString(title)
			r.buf.WriteString("\n\n")
		}
	case "p":
		txt := strings.TrimSpace(r.renderInlineChildren(n))
		if txt != "" {
			r.ensureBlankLine()
			r.buf.WriteString(txt)
			r.buf.WriteString("\n\n")
		}
	case "pre":
		code, lang := extractPreCode(n)
		code = strings.TrimRight(code, "\n")
		if code != "" {
			r.ensureBlankLine()
			fence := "```"
			if strings.Contains(code, "```") {
				fence = "~~~~"
			}
			r.buf.WriteString(fence + lang + "\n")
			r.buf.WriteString(code)
			r.buf.WriteString("\n" + fence + "\n\n")
		}
	case "blockquote":
		sub := &mdRenderer{baseURL: r.baseURL}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			sub.renderBlock(c, 0)
		}
		inner := strings.TrimSpace(normalizeMarkdownSpacing(sub.buf.String()))
		if inner != "" {
			r.ensureBlankLine()
			for _, line := range strings.Split(inner, "\n") {
				if strings.TrimSpace(line) == "" {
					r.buf.WriteString(">\n")
				} else {
					r.buf.WriteString("> " + line + "\n")
				}
			}
			r.buf.WriteByte('\n')
		}
	case "ul", "ol":
		r.renderList(n, tag == "ol", listDepth)
	case "table":
		r.renderTable(n)
	case "hr":
		r.ensureBlankLine()
		r.buf.WriteString("---\n\n")
	case "img":
		if img := r.formatImage(n); img != "" {
			r.ensureBlankLine()
			r.buf.WriteString(img + "\n\n")
		}
	case "figure":
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			r.renderBlock(c, listDepth)
		}
	default:
		if hasBlockChild(n) {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				r.renderBlock(c, listDepth)
			}
		} else {
			txt := strings.TrimSpace(r.renderInlineChildren(n))
			if txt != "" {
				r.ensureBlankLine()
				r.buf.WriteString(txt + "\n\n")
			}
		}
	}
}

func (r *mdRenderer) renderList(n *html.Node, ordered bool, depth int) {
	if depth == 0 {
		r.ensureBlankLine()
	}
	idx := 1
	indent := strings.Repeat("  ", depth)
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || !strings.EqualFold(c.Data, "li") {
			continue
		}
		var itemText strings.Builder
		var nested []*html.Node
		for lc := c.FirstChild; lc != nil; lc = lc.NextSibling {
			if lc.Type == html.ElementNode && (strings.EqualFold(lc.Data, "ul") || strings.EqualFold(lc.Data, "ol")) {
				nested = append(nested, lc)
				continue
			}
			itemText.WriteString(r.renderInlineNode(lc))
		}
		line := strings.TrimSpace(collapseInlineSpaces(itemText.String()))
		if line != "" {
			if ordered {
				fmt.Fprintf(&r.buf, "%s%d. %s\n", indent, idx, line)
				idx++
			} else {
				fmt.Fprintf(&r.buf, "%s- %s\n", indent, line)
			}
		}
		for _, sub := range nested {
			r.renderList(sub, strings.EqualFold(sub.Data, "ol"), depth+1)
		}
	}
	if depth == 0 {
		r.buf.WriteByte('\n')
	}
}

func (r *mdRenderer) renderTable(table *html.Node) {
	var rows [][]string
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && strings.EqualFold(n.Data, "tr") {
			var cells []string
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && (strings.EqualFold(c.Data, "th") || strings.EqualFold(c.Data, "td")) {
					cell := strings.TrimSpace(r.renderInlineChildren(c))
					cell = strings.ReplaceAll(cell, "|", `\|`)
					cell = strings.ReplaceAll(cell, "\n", " ")
					cells = append(cells, cell)
				}
			}
			if len(cells) > 0 {
				rows = append(rows, cells)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(table)
	if len(rows) == 0 {
		return
	}
	cols := 0
	for _, row := range rows {
		if len(row) > cols {
			cols = len(row)
		}
	}
	r.ensureBlankLine()
	for i, row := range rows {
		r.buf.WriteByte('|')
		for c := 0; c < cols; c++ {
			val := ""
			if c < len(row) {
				val = row[c]
			}
			r.buf.WriteString(" " + val + " |")
		}
		r.buf.WriteByte('\n')
		if i == 0 {
			r.buf.WriteByte('|')
			for range cols {
				r.buf.WriteString(" --- |")
			}
			r.buf.WriteByte('\n')
		}
	}
	r.buf.WriteByte('\n')
}

func (r *mdRenderer) renderInlineChildren(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(r.renderInlineNode(c))
	}
	return collapseInlineSpaces(b.String())
}

func (r *mdRenderer) renderInlineNode(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	if n.Type != html.ElementNode || isChromeNode(n) {
		return ""
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "br":
		return "\n"
	case "strong", "b":
		inner := strings.TrimSpace(r.renderInlineChildren(n))
		if inner == "" {
			return ""
		}
		return "**" + inner + "**"
	case "em", "i":
		inner := strings.TrimSpace(r.renderInlineChildren(n))
		if inner == "" {
			return ""
		}
		return "*" + inner + "*"
	case "del", "s", "strike":
		inner := strings.TrimSpace(r.renderInlineChildren(n))
		if inner == "" {
			return ""
		}
		return "~~" + inner + "~~"
	case "code", "kbd", "samp":
		raw := strings.TrimSpace(nodeText(n))
		if raw == "" {
			return ""
		}
		if strings.ContainsRune(raw, '`') {
			return "`` " + raw + " ``"
		}
		return "`" + raw + "`"
	case "a":
		href := strings.TrimSpace(attrVal(n, "href"))
		text := strings.TrimSpace(r.renderInlineChildren(n))
		if href == "" || strings.HasPrefix(strings.ToLower(href), "javascript:") {
			return text
		}
		abs := resolveURL(r.baseURL, href)
		if text == "" {
			return abs
		}
		return fmt.Sprintf("[%s](%s)", escapeMDLinkText(text), abs)
	case "img":
		return r.formatImage(n)
	default:
		return r.renderInlineChildren(n)
	}
}

func (r *mdRenderer) formatImage(n *html.Node) string {
	src := strings.TrimSpace(attrVal(n, "src"))
	if src == "" {
		src = strings.TrimSpace(attrVal(n, "data-src"))
	}
	if src == "" || strings.HasPrefix(strings.ToLower(src), "data:image/svg") {
		return ""
	}
	abs := resolveURL(r.baseURL, src)
	alt := strings.TrimSpace(attrVal(n, "alt"))
	return fmt.Sprintf("![%s](%s)", escapeMDLinkText(alt), abs)
}

func (r *mdRenderer) ensureBlankLine() {
	s := r.buf.String()
	if s == "" || strings.HasSuffix(s, "\n\n") {
		return
	}
	if strings.HasSuffix(s, "\n") {
		r.buf.WriteByte('\n')
		return
	}
	r.buf.WriteString("\n\n")
}

var langClassRe = regexp.MustCompile(`(?:^|\s)(?:language-|lang-|highlight-source-|brush:\s*)([A-Za-z0-9_+#.-]+)`)

func extractPreCode(pre *html.Node) (code string, lang string) {
	lang = detectLangClass(attrVal(pre, "class"))
	var codeNode *html.Node
	for c := pre.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && strings.EqualFold(c.Data, "code") {
			codeNode = c
			if l := detectLangClass(attrVal(c, "class")); l != "" {
				lang = l
			}
			break
		}
	}
	if codeNode != nil {
		code = nodeText(codeNode)
	} else {
		code = nodeText(pre)
	}
	return code, lang
}

func detectLangClass(cls string) string {
	if cls == "" {
		return ""
	}
	if m := langClassRe.FindStringSubmatch(strings.ToLower(cls)); m != nil {
		return m[1]
	}
	return ""
}

func hasBlockChild(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			switch strings.ToLower(c.Data) {
			case "div", "section", "article", "main", "p", "h1", "h2", "h3", "h4", "h5", "h6",
				"ul", "ol", "pre", "blockquote", "table", "hr", "figure", "header":
				return true
			}
		}
	}
	return false
}

func findElement(n *html.Node, tag string) *html.Node {
	if n.Type == html.ElementNode && strings.EqualFold(n.Data, tag) {
		return n
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if found := findElement(c, tag); found != nil {
			return found
		}
	}
	return nil
}

func attrVal(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

func nodeText(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(cur *html.Node) {
		if cur.Type == html.TextNode {
			b.WriteString(cur.Data)
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func resolveURL(base *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || base == nil {
		return raw
	}
	ref, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	return base.ResolveReference(ref).String()
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func collapseInlineSpaces(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		lines[i] = strings.Join(strings.Fields(line), " ")
	}
	return strings.Join(lines, "\n")
}

func normalizeMarkdownSpacing(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	for strings.Contains(s, "\n\n\n") {
		s = strings.ReplaceAll(s, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(s)
}

func escapeMDLinkText(s string) string {
	s = strings.ReplaceAll(s, "[", `\[`)
	s = strings.ReplaceAll(s, "]", `\]`)
	return s
}

func slugifyAnchor(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}
