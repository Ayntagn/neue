package obsidian

import (
	"slices"
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

// parseFrontmatterProps parses top-level key/value properties from a
// KindFrontmatter block's literal YAML or TOML source text.
func parseFrontmatterProps(raw string, format profile.FrontmatterFormat) []profile.FrontmatterProp {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if format == profile.FrontmatterTOML {
		return parseTOMLProps(raw)
	}
	return parseYAMLProps(raw)
}

func parseYAMLProps(raw string) []profile.FrontmatterProp {
	lines := strings.Split(raw, "\n")
	var props []profile.FrontmatterProp
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		if key == "" {
			continue
		}
		rest := strings.TrimSpace(line[colon+1:])
		if rest == "" || rest == "|" || rest == ">" || rest == "|-" || rest == ">-" {
			var items []string
			var scalars []string
			isSeq := false
			for i+1 < len(lines) {
				next := lines[i+1]
				nt := strings.TrimSpace(next)
				if nt == "" {
					if rest != "" {
						scalars = append(scalars, "")
					}
					i++
					continue
				}
				if next[0] != ' ' && next[0] != '\t' {
					break
				}
				i++
				if strings.HasPrefix(nt, "- ") || nt == "-" {
					isSeq = true
					item := strings.TrimSpace(strings.TrimPrefix(nt, "-"))
					items = append(items, unquoteScalar(stripComment(item)))
				} else {
					scalars = append(scalars, nt)
				}
			}
			val := ""
			if isSeq {
				val = strings.Join(items, ", ")
			} else if len(scalars) > 0 {
				val = strings.Join(scalars, "\n")
			}
			props = append(props, profile.FrontmatterProp{Key: key, Value: val})
			continue
		}
		val := stripComment(rest)
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			val = strings.Join(splitInlineList(val[1:len(val)-1]), ", ")
		} else {
			val = unquoteScalar(val)
		}
		props = append(props, profile.FrontmatterProp{Key: key, Value: val})
	}
	return props
}

func parseTOMLProps(raw string) []profile.FrontmatterProp {
	lines := strings.Split(raw, "\n")
	var props []profile.FrontmatterProp
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		val := stripComment(strings.TrimSpace(trimmed[eq+1:]))
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			val = strings.Join(splitInlineList(val[1:len(val)-1]), ", ")
		} else {
			val = unquoteScalar(val)
		}
		props = append(props, profile.FrontmatterProp{Key: key, Value: val})
	}
	return props
}

func stripComment(s string) string {
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t') {
			return strings.TrimSpace(s[:i])
		}
	}
	return strings.TrimSpace(s)
}

func unquoteScalar(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return s[1 : len(s)-1]
	}
	return s
}

func splitInlineList(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				cur.WriteByte(s[i+1])
				i++
				continue
			}
			if c == quote {
				quote = 0
				continue
			}
			cur.WriteByte(c)
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == ',' {
			if v := strings.TrimSpace(cur.String()); v != "" {
				out = append(out, v)
			}
			cur.Reset()
			continue
		}
		cur.WriteByte(c)
	}
	if v := strings.TrimSpace(cur.String()); v != "" {
		out = append(out, v)
	}
	return out
}

func frontmatterAttrs(format profile.FrontmatterFormat, props []profile.FrontmatterProp) doc.Attrs {
	if format == "" {
		format = profile.FrontmatterYAML
	}
	var recs []doc.Attrs
	for _, p := range props {
		recs = append(recs, doc.MakeAttrs(
			doc.Field{Num: profile.FieldPropKey, Value: doc.Text(p.Key)},
			doc.Field{Num: profile.FieldPropValue, Value: doc.Text(p.Value)},
		))
	}
	return profile.Schema().Canonical(profile.KindFrontmatter, doc.MakeAttrs(
		doc.Field{Num: profile.FieldFrontmatterFormat, Value: doc.Text(string(format))},
		doc.Field{Num: profile.FieldFrontmatterProps, Value: doc.List(recs...)},
	))
}

func sameProps(a, b []profile.FrontmatterProp) bool {
	return slices.Equal(a, b)
}
