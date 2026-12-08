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

	fmStr, fmKind, hasFM, bodyStr, bodyStartLine := splitFrontmatterGo(content)
	var frontmatter []byte
	if hasFM && len(fmStr) > 0 {
		frontmatter = []byte(fmStr)
	}

	var fmTitle string
	var tags []string
	seenTags := make(map[string]struct{})
	var aliases []string
	seenAliases := make(map[string]struct{})
	if hasFM {
		parseFrontmatterFieldsGo(fmStr, fmKind, &fmTitle, &tags, seenTags, &aliases, seenAliases)
	}

	var wikilinks []LinkEntry
	var headings []HeadingEntry
	var firstH1 string
	var excerpt string

	inFence := false
	var fenceChar byte
	fenceLen := 0

	for lineIdx, rawLine := range strings.Split(bodyStr, "\n") {
		lineNo := bodyStartLine + lineIdx
		line := strings.TrimSuffix(rawLine, "\r")
		trimmedStart, unindented := stripUpTo3SpacesGo(line)

		if unindented {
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
		}
		if inFence {
			continue
		}

		if unindented {
			if level, htext, ok := parseHeadingGo(trimmedStart); ok {
				if level == 1 && firstH1 == "" {
					firstH1 = htext
				}
				headings = append(headings, HeadingEntry{
					Level: level,
					Text:  htext,
					Line:  lineNo,
				})
			}
		}

		if excerpt == "" {
			t := strings.TrimSpace(line)
			if t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "<!--") && !strings.HasPrefix(t, "---") {
				plain := stripMarkdownForExcerptGo(t)
				if plain != "" {
					excerpt = truncateUTF8Go(plain, 160)
				}
			}
		}

		scanInlineTokensGo(line, lineNo, &tags, seenTags, &wikilinks)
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
			RelPath:         relPath,
			Title:           title,
			Excerpt:         excerpt,
			ModTimeMs:       modTimeMs,
			Size:            size,
			Frontmatter:     frontmatter,
			FrontmatterKind: fmKind,
			Aliases:         aliases,
			Tags:            tags,
			Wikilinks:       wikilinks,
			Headings:        headings,
			WordCount:       wordCount,
		},
		fmTitle:    fmTitle,
		body:       bodyStr,
		lowerBody:  foldSearchLowerGo(bodyStr),
		lowerTitle: foldSearchLowerGo(title),
		lowerPath:  foldSearchLowerGo(relPath),
	}
}

func foldSearchLowerGo(s string) string {
	lower := strings.ToLower(s)
	if strings.ContainsRune(lower, '\u03C2') {
		return strings.ReplaceAll(lower, "\u03C2", "\u03C3")
	}
	return lower
}

func toValidUTF8Lossy(raw []byte) string {
	if utf8.Valid(raw) {
		return string(raw)
	}
	return strings.ToValidUTF8(string(raw), "\uFFFD")
}

func splitFrontmatterGo(content string) (string, string, bool, string, int) {
	var delim, kind, rest string
	switch {
	case strings.HasPrefix(content, "---\r\n"):
		delim, kind, rest = "---", "yaml", content[5:]
	case strings.HasPrefix(content, "---\n"):
		delim, kind, rest = "---", "yaml", content[4:]
	case strings.HasPrefix(content, "+++\r\n"):
		delim, kind, rest = "+++", "toml", content[5:]
	case strings.HasPrefix(content, "+++\n"):
		delim, kind, rest = "+++", "toml", content[4:]
	default:
		return "", "", false, content, 1
	}

	pos := 0
	lineNum := 2
	for pos <= len(rest) {
		lineEnd := strings.IndexByte(rest[pos:], '\n')
		if lineEnd < 0 {
			lineEnd = len(rest)
		} else {
			lineEnd += pos
		}
		lineRaw := rest[pos:lineEnd]
		line := strings.TrimRight(strings.TrimSuffix(lineRaw, "\r"), " \t")
		if line == delim || (delim == "---" && line == "...") {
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
			return fm, kind, true, rest[bodyStart:], lineNum + 1
		}
		if lineEnd == len(rest) {
			break
		}
		pos = lineEnd + 1
		lineNum++
	}
	return "", "", false, content, 1
}

type fmListKindGo uint8

const (
	fmListNoneGo fmListKindGo = iota
	fmListTagsGo
	fmListAliasesGo
)

func parseFrontmatterFieldsGo(
	fm string,
	fmKind string,
	title *string,
	tags *[]string,
	seenTags map[string]struct{},
	aliases *[]string,
	seenAliases map[string]struct{},
) {
	if fmKind == "toml" {
		parseTOMLFrontmatterFieldsGo(fm, title, tags, seenTags, aliases, seenAliases)
		return
	}
	inList := fmListNoneGo
	for _, rawLine := range strings.Split(fm, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if inList != fmListNoneGo {
			if item, ok := strings.CutPrefix(trimmed, "-"); ok {
				if item == "" || strings.HasPrefix(item, " ") || strings.HasPrefix(item, "\t") {
					cleanItem := stripInlineCommentGo(strings.TrimSpace(item))
					switch inList {
					case fmListTagsGo:
						clean := cleanYAMLTagGo(cleanItem)
						if clean != "" {
							if _, dup := seenTags[clean]; !dup {
								seenTags[clean] = struct{}{}
								*tags = append(*tags, clean)
							}
						}
					case fmListAliasesGo:
						clean := unquoteYAMLGo(cleanItem)
						if clean != "" {
							low := strings.ToLower(clean)
							if _, dup := seenAliases[low]; !dup {
								seenAliases[low] = struct{}{}
								*aliases = append(*aliases, clean)
							}
						}
					}
					continue
				}
			}
			if !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
				inList = fmListNoneGo
			}
		}

		key, val, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		k := strings.TrimSpace(key)
		v := stripInlineCommentGo(strings.TrimSpace(val))
		if strings.EqualFold(k, "title") && *title == "" {
			*title = unquoteYAMLGo(v)
		} else if strings.EqualFold(k, "tags") || strings.EqualFold(k, "tag") {
			if v == "" {
				inList = fmListTagsGo
			} else if strings.HasPrefix(v, "[") {
				inner := v[1:]
				if strings.HasSuffix(v, "]") && len(v) >= 2 {
					inner = v[1 : len(v)-1]
				}
				for _, part := range splitInlineListGo(inner) {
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
		} else if strings.EqualFold(k, "aliases") || strings.EqualFold(k, "alias") {
			if v == "" {
				inList = fmListAliasesGo
			} else if strings.HasPrefix(v, "[") {
				inner := v[1:]
				if strings.HasSuffix(v, "]") && len(v) >= 2 {
					inner = v[1 : len(v)-1]
				}
				for _, part := range splitInlineListGo(inner) {
					clean := unquoteYAMLGo(part)
					if clean != "" {
						low := strings.ToLower(clean)
						if _, dup := seenAliases[low]; !dup {
							seenAliases[low] = struct{}{}
							*aliases = append(*aliases, clean)
						}
					}
				}
			} else {
				for _, part := range splitInlineListGo(v) {
					clean := unquoteYAMLGo(part)
					if clean != "" {
						low := strings.ToLower(clean)
						if _, dup := seenAliases[low]; !dup {
							seenAliases[low] = struct{}{}
							*aliases = append(*aliases, clean)
						}
					}
				}
			}
		}
	}
}

func parseTOMLFrontmatterFieldsGo(
	fm string,
	title *string,
	tags *[]string,
	seenTags map[string]struct{},
	aliases *[]string,
	seenAliases map[string]struct{},
) {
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
		v := stripInlineCommentGo(strings.TrimSpace(val))
		if strings.EqualFold(k, "title") && *title == "" {
			*title = unquoteYAMLGo(v)
		} else if strings.EqualFold(k, "tags") || strings.EqualFold(k, "tag") {
			var items []string
			if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
				items = splitInlineListGo(v[1 : len(v)-1])
			} else {
				items = splitInlineListGo(unquoteYAMLGo(v))
			}
			for _, part := range items {
				clean := cleanYAMLTagGo(part)
				if clean != "" {
					if _, dup := seenTags[clean]; !dup {
						seenTags[clean] = struct{}{}
						*tags = append(*tags, clean)
					}
				}
			}
		} else if strings.EqualFold(k, "aliases") || strings.EqualFold(k, "alias") {
			var items []string
			if strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]") {
				items = splitInlineListGo(v[1 : len(v)-1])
			} else {
				items = splitInlineListGo(unquoteYAMLGo(v))
			}
			for _, part := range items {
				clean := unquoteYAMLGo(part)
				if clean != "" {
					low := strings.ToLower(clean)
					if _, dup := seenAliases[low]; !dup {
						seenAliases[low] = struct{}{}
						*aliases = append(*aliases, clean)
					}
				}
			}
		}
	}
}

func stripInlineCommentGo(s string) string {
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

func splitInlineListGo(s string) []string {
	var out []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(s) {
				r, sz := utf8.DecodeRuneInString(s[i+1:])
				cur.WriteRune(r)
				i += sz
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

// stripUpTo3SpacesGo strips 0..3 leading ASCII spaces per CommonMark rules.
// Lines indented by 4+ spaces or a leading tab are indented code blocks.
func stripUpTo3SpacesGo(line string) (string, bool) {
	spaces := 0
	for spaces < len(line) && line[spaces] == ' ' {
		spaces++
		if spaces > 3 {
			return "", false
		}
	}
	if spaces < len(line) && line[spaces] == '\t' {
		return "", false
	}
	return line[spaces:], true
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

const maxLinkContextBytesGo = 200

func boundedLinkContextGo(line string, matchStart, matchEnd, maxBytes int) string {
	trimmedStart := strings.TrimLeftFunc(line, unicode.IsSpace)
	leadingWS := len(line) - len(trimmedStart)
	trimmed := strings.TrimRightFunc(trimmedStart, unicode.IsSpace)
	if len(trimmed) <= maxBytes {
		return trimmed
	}
	if maxBytes <= 0 {
		return ""
	}
	n := len(trimmed)
	ms := matchStart - leadingWS
	if ms < 0 {
		ms = 0
	}
	if ms > n {
		ms = n
	}
	me := matchEnd - leadingWS
	if me < ms {
		me = ms
	}
	if me > n {
		me = n
	}
	matchLen := me - ms

	if maxBytes <= 6 {
		end := min(maxBytes, n)
		for end > 0 && !utf8.RuneStart(trimmed[end]) {
			end--
		}
		return strings.TrimSpace(trimmed[:end])
	}

	var start, end int
	if matchLen >= maxBytes-6 {
		leftEll := 0
		if ms > 0 {
			leftEll = 3
		}
		budget := maxBytes - (leftEll + 3)
		if budget < 0 {
			budget = 0
		}
		start = ms
		end = min(ms+budget, n)
	} else {
		fullExtra := maxBytes - matchLen
		idealLeft := fullExtra / 2
		if ms <= idealLeft {
			budget := maxBytes - 3
			start = 0
			end = min(budget, n)
		} else if n-me <= fullExtra-idealLeft {
			budget := maxBytes - 3
			start = max(n-budget, 0)
			end = n
		} else {
			budget := maxBytes - 6
			extra := budget - matchLen
			if extra < 0 {
				extra = 0
			}
			left := extra / 2
			right := extra - left
			start = max(ms-left, 0)
			end = min(me+right, n)
		}
	}

	for start < end && !utf8.RuneStart(trimmed[start]) {
		start++
	}
	for end > start && end < n && !utf8.RuneStart(trimmed[end]) {
		end--
	}

	truncatedLeft := start > 0
	truncatedRight := end < n
	snippet := strings.TrimSpace(trimmed[start:end])

	var b strings.Builder
	b.Grow(len(snippet) + 6)
	if truncatedLeft {
		b.WriteString("…")
	}
	b.WriteString(snippet)
	if truncatedRight {
		b.WriteString("…")
	}
	return b.String()
}

func scanInlineTokensGo(line string, lineNo int, tags *[]string, seenTags map[string]struct{}, wikilinks *[]LinkEntry) {
	n := len(line)
	i := 0

	for i < n {
		b := line[i]
		if b == '`' {
			ticks := 0
			for i+ticks < n && line[i+ticks] == '`' {
				ticks++
			}
			if closeEnd, ok := findMatchingBacktickRunGo(line, i+ticks, ticks); ok {
				i = closeEnd
			} else {
				i += ticks
			}
			continue
		}

		if b == '[' && i+1 < n && line[i+1] == '[' {
			if i > 0 && (line[i-1] == '!' || line[i-1] == '\\') {
				i += 2
				continue
			}
			if relEnd := findDoubleBracketCloseGo(line[i+2:]); relEnd >= 0 {
				matchEnd := i + 2 + relEnd + 2
				inner := line[i+2 : i+2+relEnd]
				targetPart, alias := inner, ""
				if t, a, hasPipe := strings.Cut(inner, "|"); hasPipe {
					targetPart = strings.TrimSuffix(t, `\`)
					alias = strings.TrimSpace(a)
				}
				rawTarget, rawHeading := targetPart, ""
				if t, h, hasHash := strings.Cut(targetPart, "#"); hasHash {
					rawTarget = t
					rawHeading = strings.TrimSpace(h)
				}
				rawTarget = strings.TrimSpace(rawTarget)
				if rawTarget != "" || rawHeading != "" {
					ctx := boundedLinkContextGo(line, i, matchEnd, maxLinkContextBytesGo)
					*wikilinks = append(*wikilinks, LinkEntry{
						Target:  rawTarget,
						Heading: rawHeading,
						Alias:   alias,
						Raw:     inner,
						Context: ctx,
						Line:    lineNo,
					})
				}
				i = matchEnd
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

func findMatchingBacktickRunGo(line string, start, ticks int) (int, bool) {
	n := len(line)
	for j := start; j < n; {
		if line[j] != '`' {
			j++
			continue
		}
		run := 0
		for j+run < n && line[j+run] == '`' {
			run++
		}
		if run == ticks {
			return j + run, true
		}
		j += run
	}
	return 0, false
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

func stripMarkdownForExcerptGo(line string) string {
	s := strings.TrimSpace(line)
	for {
		switch {
		case strings.HasPrefix(s, ">"):
			s = strings.TrimSpace(s[1:])
			continue
		case strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "+ "):
			s = strings.TrimSpace(s[2:])
			continue
		}
		i := 0
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i > 0 && i+1 < len(s) && (s[i] == '.' || s[i] == ')') && s[i+1] == ' ' {
			s = strings.TrimSpace(s[i+2:])
			continue
		}
		break
	}
	if strings.HasPrefix(s, "[ ] ") || strings.HasPrefix(s, "[x] ") || strings.HasPrefix(s, "[X] ") {
		s = strings.TrimSpace(s[4:])
	}

	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		if (s[i] == '!' && i+2 < len(s) && s[i+1] == '[' && s[i+2] == '[') || (s[i] == '[' && i+1 < len(s) && s[i+1] == '[') {
			start := i + 2
			if s[i] == '!' {
				start = i + 3
			}
			if closeRel := strings.Index(s[start:], "]]"); closeRel >= 0 {
				inner := s[start : start+closeRel]
				label := inner
				if pipe := strings.IndexByte(inner, '|'); pipe >= 0 {
					label = strings.TrimSpace(inner[pipe+1:])
				} else if hash := strings.IndexByte(inner, '#'); hash >= 0 {
					label = strings.TrimSpace(inner[:hash])
				}
				b.WriteString(strings.TrimSpace(label))
				i = start + closeRel + 2
				continue
			}
		}
		if (s[i] == '!' && i+1 < len(s) && s[i+1] == '[') || s[i] == '[' {
			labelStart := i + 1
			if s[i] == '!' {
				labelStart = i + 2
			}
			if closeBracket := strings.IndexByte(s[labelStart:], ']'); closeBracket >= 0 {
				afterBracket := labelStart + closeBracket + 1
				if afterBracket < len(s) && s[afterBracket] == '(' {
					if closeParen := strings.IndexByte(s[afterBracket+1:], ')'); closeParen >= 0 {
						b.WriteString(s[labelStart : labelStart+closeBracket])
						i = afterBracket + 1 + closeParen + 1
						continue
					}
				}
			}
		}
		if s[i] == '<' {
			if closeGT := strings.IndexByte(s[i+1:], '>'); closeGT > 0 {
				first := s[i+1]
				if (first >= 'a' && first <= 'z') || (first >= 'A' && first <= 'Z') || first == '/' {
					i = i + 1 + closeGT + 1
					continue
				}
			}
		}
		if i+1 < len(s) && ((s[i] == '*' && s[i+1] == '*') || (s[i] == '_' && s[i+1] == '_') || (s[i] == '=' && s[i+1] == '=') || (s[i] == '~' && s[i+1] == '~')) {
			i += 2
			continue
		}
		if s[i] == '`' || s[i] == '*' {
			i++
			continue
		}
		if s[i] == '_' {
			prevWord := i > 0 && isASCIIWordGo(s[i-1])
			nextWord := i+1 < len(s) && isASCIIWordGo(s[i+1])
			if !(prevWord && nextWord) {
				i++
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

func isASCIIWordGo(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func truncateUTF8Go(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.TrimSpace(s[:end])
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
