package markdown

import (
	"strings"

	"github.com/yuin/goldmark/ast"
)

type uTagKind uint8

const (
	uTagNone uTagKind = iota
	uTagOpenPlain
	uTagOpenWavy
	uTagClose
)

// classifyUTag inspects a raw inline HTML token and classifies it as an
// opening wavy <u> tag, an opening plain/other <u> tag, a closing </u> tag,
// or unrelated HTML. Parsing is quote-aware and ASCII case-insensitive.
func classifyUTag(raw string) uTagKind {
	s := strings.TrimSpace(raw)
	if len(s) < 3 || s[0] != '<' || s[len(s)-1] != '>' {
		return uTagNone
	}
	inner := s[1 : len(s)-1]
	// Closing tag: </u> (with optional whitespace inside).
	if strings.HasPrefix(inner, "/") {
		name := strings.TrimSpace(inner[1:])
		if strings.EqualFold(name, "u") {
			return uTagClose
		}
		return uTagNone
	}
	// Self-closing <u .../> does not wrap text.
	if strings.HasSuffix(strings.TrimRight(inner, " \t\r\n"), "/") {
		return uTagNone
	}
	if len(inner) == 0 || (inner[0] != 'u' && inner[0] != 'U') {
		return uTagNone
	}
	if len(inner) == 1 {
		// Plain <u>
		return uTagOpenPlain
	}
	if !isHTMLSpace(inner[1]) {
		// e.g. <ul>, <u1>
		return uTagNone
	}
	if hasWavyAttribute(inner[1:]) {
		return uTagOpenWavy
	}
	return uTagOpenPlain
}

// hasWavyAttribute parses HTML attributes quote-aware and reports whether the
// tag carries class="wavy" (as a space-separated class token) or
// style="text-decoration-style:wavy" (case-insensitive).
func hasWavyAttribute(attrs string) bool {
	i := 0
	n := len(attrs)
	for i < n {
		for i < n && isHTMLSpace(attrs[i]) {
			i++
		}
		if i >= n {
			break
		}
		nameStart := i
		for i < n && !isHTMLSpace(attrs[i]) && attrs[i] != '=' && attrs[i] != '/' && attrs[i] != '>' {
			i++
		}
		name := attrs[nameStart:i]
		for i < n && isHTMLSpace(attrs[i]) {
			i++
		}
		var val string
		if i < n && attrs[i] == '=' {
			i++
			for i < n && isHTMLSpace(attrs[i]) {
				i++
			}
			if i < n && (attrs[i] == '"' || attrs[i] == '\'') {
				quote := attrs[i]
				i++
				valStart := i
				for i < n && attrs[i] != quote {
					i++
				}
				val = attrs[valStart:i]
				if i < n && attrs[i] == quote {
					i++
				}
			} else {
				valStart := i
				for i < n && !isHTMLSpace(attrs[i]) && attrs[i] != '>' {
					i++
				}
				val = attrs[valStart:i]
			}
		}
		if strings.EqualFold(name, "class") {
			for _, tok := range strings.Fields(val) {
				if strings.EqualFold(tok, "wavy") {
					return true
				}
			}
		} else if strings.EqualFold(name, "style") {
			if styleHasWavyDecoration(val) {
				return true
			}
		}
	}
	return false
}

func styleHasWavyDecoration(style string) bool {
	for _, decl := range strings.Split(style, ";") {
		prop, val, ok := strings.Cut(decl, ":")
		if !ok {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(prop), "text-decoration-style") &&
			strings.EqualFold(strings.TrimSpace(val), "wavy") {
			return true
		}
	}
	return false
}

func rawHTMLNodeText(x *ast.RawHTML, src []byte) string {
	var raw strings.Builder
	for i := range x.Segments.Len() {
		seg := x.Segments.At(i)
		raw.Write(seg.Value(src))
	}
	return raw.String()
}

// pairWavyHTMLTags scans an inline AST subtree in document order and returns a
// map of matched wavy <u ...> openers (+1) and their corresponding </u> closers
// (-1). Plain <u>...</u> pairs and unmatched tags are omitted so they remain
// untouched as raw inline HTML.
func pairWavyHTMLTags(roots []ast.Node, src []byte) map[*ast.RawHTML]int {
	type entry struct {
		node *ast.RawHTML
		wavy bool
	}
	var stack []entry
	var pairs map[*ast.RawHTML]int

	var scan func(n ast.Node)
	scan = func(n ast.Node) {
		if raw, ok := n.(*ast.RawHTML); ok {
			switch classifyUTag(rawHTMLNodeText(raw, src)) {
			case uTagOpenWavy:
				stack = append(stack, entry{node: raw, wavy: true})
			case uTagOpenPlain:
				stack = append(stack, entry{node: raw, wavy: false})
			case uTagClose:
				if len(stack) > 0 {
					top := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					if top.wavy {
						if pairs == nil {
							pairs = make(map[*ast.RawHTML]int)
						}
						pairs[top.node] = 1
						pairs[raw] = -1
					}
				}
			}
			return
		}
		for ch := n.FirstChild(); ch != nil; ch = ch.NextSibling() {
			scan(ch)
		}
	}
	for _, r := range roots {
		scan(r)
	}
	return pairs
}
