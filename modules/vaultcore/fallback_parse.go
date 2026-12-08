package vaultcore

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

func parseMarkdownGo(relPath string, modTimeMs int64, raw []byte) parsedNoteGo {
	size := int64(len(raw))
	text := toValidUTF8Lossy(raw)
	content := strings.TrimPrefix(text, "\uFEFF")

	fmStr, hasFM, bodyStr := splitFrontmatterGo(content)
	var frontmatter []byte
	if hasFM && len(fmStr) > 0 {
		frontmatter = []byte(fmStr)
	}

	var fmTitle string
	var tags []string
	seenTags := make(map[string]struct{})
	if hasFM {
		parseFrontmatterFieldsGo(fmStr, &fmTitle, &tags, seenTags)
	}

	var wikilinks []string
	seenLinks := make(map[string]struct{})
	var headings []string
	var firstH1 string

	inFence := false
	var fenceChar byte
	fenceLen := 0

	for _, rawLine := range strings.Split(bodyStr, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmedStart := strings.TrimLeft(line, " \t")

		if fc, fl, ok := detectFenceGo(trimmedStart); ok {
			if !inFence {
				inFence = true
				fenceChar = fc
				fenceLen = fl
				continue
			} else if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(trimmedStart[fl:]) == "" {
				inFence = false
				continue
			}
		}
		if inFence {
			continue
		}

		if level, htext, ok := parseHeadingGo(trimmedStart); ok {
			if level == 1 && firstH1 == "" {
				firstH1 = htext
			}
			headings = append(headings, htext)
		}

		scanInlineTokensGo(line, &tags, seenTags, &wikilinks, seenLinks)
	}

	title := fmTitle
	if title == "" {
		title = firstH1
	}
	if title == "" {
		title = filenameStemGo(relPath)
	}

	wordCount := countWordsGo(bodyStr)
	return parsedNoteGo{
		meta: NoteMeta{
			RelPath:     relPath,
			Title:       title,
			ModTimeMs:   modTimeMs,
			Size:        size,
			Frontmatter: frontmatter,
			Tags:        tags,
			Wikilinks:   wikilinks,
			Headings:    headings,
			WordCount:   wordCount,
		},
		body:       bodyStr,
		lowerBody:  strings.ToLower(bodyStr),
		lowerTitle: strings.ToLower(title),
		lowerPath:  strings.ToLower(relPath),
	}
}

func toValidUTF8Lossy(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

func splitFrontmatterGo(content string) (string, bool, string) {
	var rest string
	switch {
	case strings.HasPrefix(content, "---\r\n"):
		rest = content[5:]
	case strings.HasPrefix(content, "---\n"):
		rest = content[4:]
	default:
		return "", false, content
	}

	pos := 0
	for pos <= len(rest) {
		lineEnd := strings.IndexByte(rest[pos:], '\n')
		if lineEnd < 0 {
			lineEnd = len(rest)
		} else {
			lineEnd += pos
		}
		lineRaw := rest[pos:lineEnd]
		line := strings.TrimRight(strings.TrimSuffix(lineRaw, "\r"), " \t")
		if line == "---" || line == "..." {
			fm := rest[:pos]
			if strings.HasSuffix(fm, "\r\n") {
				fm = fm[:len(fm)-2]
			} else if strings.HasSuffix(fm, "\n") {
				fm = fm[:len(fm)-1]
			}
			bodyStart := len(rest)
			if lineEnd < len(rest) {
				bodyStart = lineEnd + 1
			}
			return fm, true, rest[bodyStart:]
		}
		if lineEnd == len(rest) {
			break
		}
		pos = lineEnd + 1
	}
	return "", false, content
}

func parseFrontmatterFieldsGo(fm string, title *string, tags *[]string, seenTags map[string]struct{}) {
	inTagsList := false
	for _, rawLine := range strings.Split(fm, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inTagsList {
			if item, ok := strings.CutPrefix(trimmed, "-"); ok {
				if item == "" || strings.HasPrefix(item, " ") || strings.HasPrefix(item, "\t") {
					clean := cleanYAMLTagGo(item)
					if clean != "" {
						if _, dup := seenTags[clean]; !dup {
							seenTags[clean] = struct{}{}
							*tags = append(*tags, clean)
						}
					}
					continue
				}
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				inTagsList = false
			}
		}

		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		v := strings.TrimSpace(val)
		if strings.EqualFold(k, "title") && *title == "" {
			*title = unquoteYAMLGo(v)
		} else if strings.EqualFold(k, "tags") || strings.EqualFold(k, "tag") {
			if v == "" {
				inTagsList = true
			} else if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
				for _, part := range strings.Split(v[1:len(v)-1], ",") {
					clean := cleanYAMLTagGo(part)
					if clean != "" {
						if _, dup := seenTags[clean]; !dup {
							seenTags[clean] = struct{}{}
							*tags = append(*tags, clean)
						}
					}
				}
			} else {
				for _, part := range strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' }) {
					clean := cleanYAMLTagGo(part)
					if clean != "" {
						if _, dup := seenTags[clean]; !dup {
							seenTags[clean] = struct{}{}
							*tags = append(*tags, clean)
						}
					}
				}
			}
		}
	}
}

func unquoteYAMLGo(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 && ((s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'')) {
		return strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

func cleanYAMLTagGo(s string) string {
	s = unquoteYAMLGo(s)
	return strings.TrimSpace(strings.TrimLeft(s, "#"))
}

func detectFenceGo(trimmed string) (byte, int, bool) {
	if len(trimmed) < 3 {
		return 0, 0, false
	}
	ch := trimmed[0]
	if ch != '`' && ch != '~' {
		return 0, 0, false
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == ch {
		n++
	}
	if n >= 3 {
		return ch, n, true
	}
	return 0, 0, false
}

func parseHeadingGo(trimmed string) (int, string, bool) {
	level := 0
	for level < len(trimmed) && level < 6 && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level >= len(trimmed) {
		return 0, "", false
	}
	if trimmed[level] != ' ' && trimmed[level] != '\t' {
		return 0, "", false
	}
	text := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(trimmed[level:]), "#"))
	if text == "" {
		return 0, "", false
	}
	return level, text, true
}

func scanInlineTokensGo(line string, tags *[]string, seenTags map[string]struct{}, wikilinks *[]string, seenLinks map[string]struct{}) {
	n := len(line)
	i := 0
	inCode := false

	for i < n {
		b := line[i]
		if b == '`' {
			inCode = !inCode
			i++
			continue
		}
		if inCode {
			i++
			continue
		}

		if b == '[' && i+1 < n && line[i+1] == '[' {
			if relEnd := findDoubleBracketCloseGo(line[i+2:]); relEnd >= 0 {
				inner := line[i+2 : i+2+relEnd]
				rawTarget := inner
				if t, _, hasPipe := strings.Cut(inner, "|"); hasPipe {
					rawTarget = t
				}
				rawTarget = strings.TrimSpace(rawTarget)
				if rawTarget != "" {
					if _, dup := seenLinks[rawTarget]; !dup {
						seenLinks[rawTarget] = struct{}{}
						*wikilinks = append(*wikilinks, rawTarget)
					}
				}
				i = i + 2 + relEnd + 2
				continue
			}
		}

		if b == '#' {
			validPrev := i == 0 || line[i-1] == ' ' || line[i-1] == '\t' || line[i-1] == '(' || line[i-1] == '[' || line[i-1] == ',' || line[i-1] == ';' || line[i-1] == ':'
			if validPrev && i+1 < n {
				rest := line[i+1:]
				endOff := 0
				hasNonDigit := false
				for _, r := range rest {
					if isTagCharGo(r) {
						if !(r >= '0' && r <= '9') && r != '/' && r != '-' && r != '_' {
							hasNonDigit = true
						}
						endOff += utf8.RuneLen(r)
					} else {
						break
					}
				}
				if endOff > 0 && hasNonDigit {
					tag := strings.TrimRight(rest[:endOff], "/")
					if tag != "" {
						if _, dup := seenTags[tag]; !dup {
							seenTags[tag] = struct{}{}
							*tags = append(*tags, tag)
						}
					}
					i += 1 + endOff
					continue
				}
			}
		}

		i++
	}
}

func findDoubleBracketCloseGo(s string) int {
	if len(s) < 2 {
		return -1
	}
	for i := 0; i+1 < len(s); i++ {
		if s[i] == ']' && s[i+1] == ']' {
			return i
		}
		if s[i] == '[' && s[i+1] == '[' {
			return -1
		}
	}
	return -1
}

func isTagCharGo(r rune) bool {
	if r < 128 {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '-' || r == '/'
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_'
}

func isMarkdownFileName(name string) bool {
	ext := filepath.Ext(name)
	return strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".markdown")
}

func filenameStemGo(relPath string) string {
	base := relPath
	if idx := strings.LastIndexByte(relPath, '/'); idx >= 0 {
		base = relPath[idx+1:]
	}
	ext := filepath.Ext(base)
	if strings.EqualFold(ext, ".md") || strings.EqualFold(ext, ".markdown") {
		return base[:len(base)-len(ext)]
	}
	return base
}

func countWordsGo(s string) int {
	words := 0
	inWord := false
	for _, r := range s {
		if isCJKGo(r) {
			words++
			inWord = false
		} else if unicode.IsLetter(r) || unicode.IsNumber(r) {
			if !inWord {
				words++
				inWord = true
			}
		} else {
			inWord = false
		}
	}
	return words
}

func isCJKGo(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) ||
		(r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0xF900 && r <= 0xFAFF) ||
		(r >= 0x3040 && r <= 0x30FF) ||
		(r >= 0xAC00 && r <= 0xD7AF)
}
