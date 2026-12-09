package tags

import "strings"

// ExtractFrontmatterTags extracts deduplicated canonical tag keys and their
// first-seen display spellings from raw YAML or TOML frontmatter body text
// (without surrounding --- or +++ delimiters).
func ExtractFrontmatterTags(fm string, kind string) (keys []string, display []string) {
	if strings.TrimSpace(fm) == "" {
		return nil, nil
	}
	seen := map[string]struct{}{}
	addVal := func(val string) {
		ks, ds := splitFrontmatterBoth(val)
		for i, k := range ks {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
			display = append(display, ds[i])
		}
	}

	if strings.EqualFold(kind, "toml") {
		for _, rawLine := range strings.Split(fm, "\n") {
			line := strings.TrimSuffix(rawLine, "\r")
			trimmed := strings.TrimSpace(line)
			if trimmed == "" || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "[") {
				continue
			}
			key, val, ok := strings.Cut(trimmed, "=")
			if !ok {
				continue
			}
			k := strings.TrimSpace(key)
			if strings.EqualFold(k, "tags") || strings.EqualFold(k, "tag") {
				addVal(val)
			}
		}
		return keys, display
	}

	inTagsList := false
	inTagsBlockScalar := false
	for _, rawLine := range strings.Split(fm, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if inTagsBlockScalar {
			if trimmed == "" {
				continue
			}
			if line[0] == ' ' || line[0] == '\t' {
				addVal(trimmed)
				continue
			}
			inTagsBlockScalar = false
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inTagsList {
			if rest, ok := strings.CutPrefix(trimmed, "-"); ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t') {
				addVal(rest)
				continue
			}
			if line[0] != ' ' && line[0] != '\t' {
				inTagsList = false
			} else {
				continue
			}
		}
		// Only top-level (unindented) keys match tags/tag.
		if line[0] == ' ' || line[0] == '\t' {
			continue
		}
		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		if strings.EqualFold(k, "tags") || strings.EqualFold(k, "tag") {
			clean := StripFrontmatterTagComment(strings.TrimSpace(val))
			if clean == "" {
				inTagsList = true
			} else if isYAMLBlockScalarHeader(clean) {
				inTagsBlockScalar = true
			} else {
				addVal(clean)
			}
		}
	}
	return keys, display
}

func isYAMLBlockScalarHeader(s string) bool {
	switch s {
	case "|", ">", "|-", ">-", "|+", ">+":
		return true
	default:
		return false
	}
}

// ExtractDocument extracts all deduplicated canonical tag keys and first-seen
// display spellings from a full Markdown document (frontmatter + inline body).
func ExtractDocument(src string) (keys []string, display []string) {
	seen := map[string]struct{}{}
	pos := 0
	if strings.HasPrefix(src, "\uFEFF") {
		pos = len("\uFEFF")
	}
	if kind, fm, _, ok := splitFrontmatterRaw(src, pos); ok {
		fmKeys, fmDisp := ExtractFrontmatterTags(fm, kind)
		for i, k := range fmKeys {
			if _, dup := seen[k]; dup {
				continue
			}
			seen[k] = struct{}{}
			keys = append(keys, k)
			display = append(display, fmDisp[i])
		}
	}
	for _, sp := range Scan(src) {
		if _, dup := seen[sp.Key]; dup {
			continue
		}
		seen[sp.Key] = struct{}{}
		keys = append(keys, sp.Key)
		display = append(display, strings.TrimPrefix(sp.Raw, "#"))
	}
	return keys, display
}

func splitFrontmatterRaw(src string, start int) (kind string, fm string, bodyPos int, ok bool) {
	rest := src[start:]
	var delim string
	var fmStart int
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		return "", "", start, false
	}
	first := strings.TrimRight(strings.TrimSuffix(rest[:nl], "\r"), " \t")
	switch first {
	case "---":
		delim = "---"
		kind = "yaml"
	case "+++":
		delim = "+++"
		kind = "toml"
	default:
		return "", "", start, false
	}
	fmStart = start + nl + 1
	p := fmStart
	for p <= len(src) {
		nextNL := strings.IndexByte(src[p:], '\n')
		var lineEnd, nextPos int
		if nextNL < 0 {
			lineEnd = len(src)
			nextPos = len(src)
		} else {
			lineEnd = p + nextNL
			nextPos = lineEnd + 1
		}
		line := strings.TrimRight(strings.TrimSuffix(src[p:lineEnd], "\r"), " \t")
		if line == delim || (delim == "---" && line == "...") {
			body := src[fmStart:p]
			body = strings.TrimSuffix(body, "\n")
			body = strings.TrimSuffix(body, "\r")
			return kind, body, nextPos, true
		}
		if nextNL < 0 {
			break
		}
		p = nextPos
	}
	return "", "", start, false
}
