package markdown

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/text/tags"
)

func isTagPropKey(key string) bool {
	return strings.EqualFold(key, "tags") || strings.EqualFold(key, "tag")
}

func isYAMLBlockScalarHeader(s string) bool {
	switch s {
	case "|", ">", "|-", ">-", "|+", ">+":
		return true
	default:
		return false
	}
}

// parseFrontmatterProps extracts top-level key/value properties from YAML or
// TOML frontmatter text while keeping key order. The raw frontmatter text is
// always preserved verbatim in the KindFrontmatter literal slot.
// ParseFrontmatterProps parses raw YAML or TOML frontmatter body (without
// surrounding --- / +++ delimiters) directly into FrontmatterProp entries
// without constructing a full document AST.
func ParseFrontmatterProps(raw string, format profile.FrontmatterFormat) []profile.FrontmatterProp {
	return parseFrontmatterProps(raw, format)
}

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
		line := strings.TrimSuffix(lines[i], "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Only top-level (unindented) keys start a new property.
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
		isTagKey := isTagPropKey(key)
		restRaw := strings.TrimSpace(line[colon+1:])
		var rest string
		if isTagKey {
			rest = tags.StripFrontmatterTagComment(restRaw)
		} else {
			rest = stripYAMLInlineComment(restRaw)
		}
		isBlockScalar := isYAMLBlockScalarHeader(rest)
		if rest == "" || isBlockScalar {
			// Collect indented or unindented block sequence items, or indented scalar/map lines.
			var items []string
			var scalarLines []string
			isSeq := false
			for i+1 < len(lines) {
				next := strings.TrimSuffix(lines[i+1], "\r")
				nt := strings.TrimSpace(next)
				if nt == "" {
					if isBlockScalar {
						scalarLines = append(scalarLines, "")
					}
					i++
					continue
				}
				isSeqLine := !isBlockScalar && (nt == "-" || strings.HasPrefix(nt, "- ") || strings.HasPrefix(nt, "-\t"))
				isIndented := next[0] == ' ' || next[0] == '\t'
				if !isIndented {
					// YAML allows unindented block sequences directly under a key (e.g. tags:\n- a\n- b).
					if rest == "" && isSeqLine {
						// fall through to consume sequence item
					} else if rest == "" && strings.HasPrefix(nt, "#") {
						i++
						continue
					} else {
						break
					}
				}
				i++
				if isSeqLine {
					isSeq = true
					item := strings.TrimSpace(strings.TrimPrefix(nt, "-"))
					if isTagKey {
						item = tags.StripFrontmatterTagComment(item)
					} else {
						item = stripYAMLInlineComment(item)
					}
					items = append(items, unquoteScalar(item))
				} else if isBlockScalar || !strings.HasPrefix(nt, "#") {
					scalarLines = append(scalarLines, nt)
				}
			}
			val := ""
			if isSeq {
				val = strings.Join(items, ", ")
			} else if len(scalarLines) > 0 {
				val = strings.Join(scalarLines, "\n")
			}
			props = append(props, profile.FrontmatterProp{Key: key, Value: val})
			continue
		}
		val := rest
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			inner := splitInlineList(val[1 : len(val)-1])
			val = strings.Join(inner, ", ")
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
	for _, rawLine := range lines {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
			continue
		}
		eq := strings.IndexByte(trimmed, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(trimmed[:eq])
		rawVal := strings.TrimSpace(trimmed[eq+1:])
		var val string
		if isTagPropKey(key) {
			val = tags.StripFrontmatterTagComment(rawVal)
		} else {
			val = stripYAMLInlineComment(rawVal)
		}
		if strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]") {
			val = strings.Join(splitInlineList(val[1:len(val)-1]), ", ")
		} else {
			val = unquoteScalar(val)
		}
		props = append(props, profile.FrontmatterProp{Key: key, Value: val})
	}
	return props
}

func stripYAMLInlineComment(s string) string {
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
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return s[1 : len(s)-1]
		}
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

// ParseFrontmatterList splits a comma-separated property value (such as
// aliases) into trimmed non-empty items while preserving spaces inside items.
func ParseFrontmatterList(val string) []string {
	if strings.TrimSpace(val) == "" {
		return nil
	}
	parts := strings.Split(val, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// ParseFrontmatterTags splits and canonicalizes a frontmatter tags property
// value using the unified tag grammar (handling commas, whitespace, quotes,
// leading '#', trailing comments, and deduplication).
func ParseFrontmatterTags(val string) []string {
	return tags.SplitFrontmatterValue(val)
}

// ParseFrontmatterTagDisplay splits a frontmatter tags property value using
// the unified tag grammar, returning first-seen display labels deduplicated
// by canonical key.
func ParseFrontmatterTagDisplay(val string) []string {
	return tags.SplitFrontmatterDisplay(val)
}
