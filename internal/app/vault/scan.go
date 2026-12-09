package vault

import (
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/text/tags"
)

func isMarkdownFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

// scanMarkdownFile reads and extracts structured metadata from a single .md
// file in one fast linear pass without allocating a full Goldmark AST.
func scanMarkdownFile(absPath, vaultRoot string, key PageKey) (NoteMeta, error) {
	raw, info, err := readRegularFile(absPath)
	if err != nil {
		return NoteMeta{}, err
	}

	rel := filepath.Base(absPath)
	folder := ""
	breadcrumb := ""
	if vaultRoot != "" {
		if r, err := filepath.Rel(vaultRoot, absPath); err == nil {
			rel = filepath.ToSlash(r)
			dir := filepath.ToSlash(filepath.Dir(r))
			if dir != "." && dir != "" {
				parts := strings.Split(dir, "/")
				folder = parts[0]
				breadcrumb = strings.Join(parts, " / ")
			}
		}
	}

	meta := NoteMeta{
		Path:       absPath,
		VaultRoot:  vaultRoot,
		RelPath:    rel,
		PageKey:    key,
		Folder:     folder,
		Breadcrumb: breadcrumb,
		Mtime:      info.ModTime(),
		Size:       info.Size(),
		fileID:     fileIdentityFromInfo(info),
	}

	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	lineIdx := 0
	// 1. Optional YAML (---) or TOML (+++) frontmatter at top of file.
	if len(lines) > 0 && (strings.TrimRight(lines[0], " \t") == "---" || strings.TrimRight(lines[0], " \t") == "+++") {
		delim := strings.TrimRight(lines[0], " \t")
		for j := 1; j < len(lines); j++ {
			t := strings.TrimRight(lines[j], " \t")
			if t == delim || (delim == "---" && t == "...") {
				fmRaw := strings.Join(lines[1:j], "\n")
				parsed, err := markdown.ParseDocument([]byte(delim + "\n" + fmRaw + "\n" + delim + "\n"))
				if err == nil && parsed.Snapshot.Root().Slot(0).Len() > 0 {
					n0 := parsed.Snapshot.Root().Slot(0).Child(0)
					if n0.Kind() == profile.KindFrontmatter {
						meta.Properties = cloneFrontmatterProps(profile.FrontmatterPropsOf(n0))
					}
				}
				lineIdx = j + 1
				break
			}
		}
	}

	tagSeen := map[string]bool{}
	addFrontmatterTag := func(raw string) {
		key, ok := tags.Canon(raw)
		if !ok || tagSeen[key] {
			return
		}
		tagSeen[key] = true
		disp := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(raw), "#"), "/")
		meta.Tags = append(meta.Tags, strings.Clone(disp))
	}

	// Extract title, tags, and aliases from frontmatter properties.
	var fmTitle string
	for _, p := range meta.Properties {
		switch strings.ToLower(p.Key) {
		case "title":
			if t := strings.TrimSpace(p.Value); t != "" {
				fmTitle = strings.Clone(t)
			}
		case "tags", "tag":
			for _, t := range markdown.ParseFrontmatterTagDisplay(p.Value) {
				addFrontmatterTag(t)
			}
		case "aliases", "alias":
			for _, a := range markdown.ParseFrontmatterList(p.Value) {
				if a != "" {
					meta.Aliases = append(meta.Aliases, strings.Clone(a))
				}
			}
		}
	}

	// Inline tags across full document (masks frontmatter, fences, code spans,
	// math, comments, HTML, URLs, Markdown links, refdefs, and wikilinks).
	for _, sp := range tags.Scan(text) {
		if !tagSeen[sp.Key] {
			tagSeen[sp.Key] = true
			meta.Tags = append(meta.Tags, strings.Clone(strings.TrimPrefix(sp.Raw, "#")))
		}
	}

	// 2. Scan body lines (skipping fenced code blocks for headings/tags/wikilinks).
	var bodyBuf strings.Builder
	var fenceChar byte
	fenceLen := 0
	var firstH1 string

	for i := lineIdx; i < len(lines); i++ {
		line := lines[i]
		if i > lineIdx {
			bodyBuf.WriteByte('\n')
		}
		bodyBuf.WriteString(line)

		trimmed := strings.TrimLeft(line, " ")
		if fenceChar != 0 {
			if len(line)-len(trimmed) <= 3 && strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceLen)) &&
				strings.TrimSpace(strings.TrimLeft(trimmed, string(fenceChar))) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if len(line)-len(trimmed) <= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			c := 0
			for c < len(trimmed) && trimmed[c] == ch {
				c++
			}
			fenceChar, fenceLen = ch, c
			continue
		}

		// Headings (# .. ######).
		if level, headingText, ok := parseATXHeadingLine(line); ok {
			meta.Headings = append(meta.Headings, HeadingRef{
				Level: level,
				Text:  headingText,
				Line:  i + 1,
			})
			if level == 1 && firstH1 == "" {
				firstH1 = headingText
			}
		}

		// First non-empty prose line as plain-text stripped excerpt.
		if meta.Excerpt == "" {
			t := strings.TrimSpace(line)
			if t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "<!--") && !strings.HasPrefix(t, "---") {
				plain := stripMarkdownForExcerpt(t)
				if plain != "" {
					meta.Excerpt = truncateUTF8(plain, 160)
				}
			}
		}

		// Wikilinks [[target#heading|alias]] (skipping ![[embeds]]).
		masked := maskInlineCode(line)
		for _, wl := range extractLineWikilinks(masked, i+1, line) {
			meta.Wikilinks = append(meta.Wikilinks, wl)
		}

		meta.WordCount += countWords(line)
	}

	meta.body = bodyBuf.String()
	// Title precedence: filename stem (Obsidian canonical), or H1/frontmatter if desired.
	// Note: Obsidian notes identify primarily by filename stem, falling back to frontmatter/H1.
	stem := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	switch {
	case stem != "":
		meta.Title = stem
	case fmTitle != "":
		meta.Title = fmTitle
	case firstH1 != "":
		meta.Title = firstH1
	default:
		meta.Title = rel
	}
	// If frontmatter title differs from filename stem, include it as a searchable alias.
	if fmTitle != "" && !strings.EqualFold(fmTitle, meta.Title) {
		meta.Aliases = append(meta.Aliases, strings.Clone(fmTitle))
	}
	return meta, nil
}

func cloneStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.Clone(s)
	}
	return out
}

func cloneFrontmatterProps(in []profile.FrontmatterProp) []profile.FrontmatterProp {
	if len(in) == 0 {
		return nil
	}
	out := make([]profile.FrontmatterProp, len(in))
	for i, p := range in {
		out[i] = profile.FrontmatterProp{
			Key:   strings.Clone(p.Key),
			Value: strings.Clone(p.Value),
		}
	}
	return out
}

func cloneHeadings(in []HeadingRef) []HeadingRef {
	if len(in) == 0 {
		return nil
	}
	out := make([]HeadingRef, len(in))
	for i, h := range in {
		out[i] = HeadingRef{
			Level: h.Level,
			Text:  strings.Clone(h.Text),
			Line:  h.Line,
		}
	}
	return out
}

func parseATXHeadingLine(line string) (int, string, bool) {
	s := strings.TrimLeft(line, " ")
	if len(line)-len(s) > 3 || !strings.HasPrefix(s, "#") {
		return 0, "", false
	}
	lvl := 0
	for lvl < len(s) && lvl < 6 && s[lvl] == '#' {
		lvl++
	}
	if lvl == 0 || (lvl < len(s) && s[lvl] != ' ' && s[lvl] != '\t') {
		return 0, "", false
	}
	txt := strings.TrimSpace(s[lvl:])
	txt = strings.TrimRight(txt, "# ")
	if txt == "" {
		return 0, "", false
	}
	return lvl, strings.Clone(txt), true
}

// maskInlineCode replaces characters inside `...` code spans with spaces so
// tag/wikilink/mention scanners ignore inline code while preserving offsets.
func maskInlineCode(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	b := []byte(line)
	n := len(b)
	for i := 0; i < n; {
		if b[i] != '`' {
			i++
			continue
		}
		ticks := 0
		for i+ticks < n && b[i+ticks] == '`' {
			ticks++
		}
		// Match an exact closing run of `ticks` consecutive backticks per CommonMark.
		end := -1
		for j := i + ticks; j < n; {
			if b[j] != '`' {
				j++
				continue
			}
			run := 0
			for j+run < n && b[j+run] == '`' {
				run++
			}
			if run == ticks {
				end = j + run
				break
			}
			j += run
		}
		if end < 0 {
			i += ticks
			continue
		}
		for k := i; k < end; k++ {
			b[k] = ' '
		}
		i = end
	}
	return string(b)
}

const maxLinkContextBytes = 200

func boundedLinkContext(line string, matchStart, matchEnd, maxBytes int) string {
	trimmedStart := strings.TrimLeftFunc(line, unicode.IsSpace)
	leadingWS := len(line) - len(trimmedStart)
	trimmed := strings.TrimRightFunc(trimmedStart, unicode.IsSpace)
	if len(trimmed) <= maxBytes {
		return strings.Clone(trimmed)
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
		return strings.Clone(strings.TrimSpace(trimmed[:end]))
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

func extractLineWikilinks(line string, lineNo int, rawLine string) []WikilinkRef {
	var out []WikilinkRef
	for i := 0; i+3 < len(line); {
		idx := strings.Index(line[i:], "[[")
		if idx < 0 {
			break
		}
		pos := i + idx
		// Skip embeds ![[...]] and escaped \[[...]].
		if pos > 0 && (line[pos-1] == '!' || line[pos-1] == '\\') {
			i = pos + 2
			continue
		}
		closeRel := strings.Index(line[pos+2:], "]]")
		if closeRel <= 0 {
			break
		}
		matchEnd := pos + 2 + closeRel + 2
		raw := line[pos+2 : pos+2+closeRel]
		i = matchEnd
		if strings.Contains(raw, "[[") {
			continue
		}
		targetPart, alias := raw, ""
		if pipe := strings.IndexByte(raw, '|'); pipe >= 0 {
			targetPart = strings.TrimSuffix(raw[:pipe], `\`)
			alias = strings.TrimSpace(raw[pipe+1:])
		}
		target, heading := targetPart, ""
		if hash := strings.IndexByte(targetPart, '#'); hash >= 0 {
			target = targetPart[:hash]
			heading = strings.TrimSpace(targetPart[hash+1:])
		}
		target = strings.TrimSpace(target)
		if target == "" && heading == "" {
			continue
		}
		out = append(out, WikilinkRef{
			Target:  strings.Clone(target),
			Heading: strings.Clone(heading),
			Alias:   strings.Clone(alias),
			Raw:     strings.Clone(raw),
			Line:    lineNo,
			Context: boundedLinkContext(rawLine, pos, matchEnd, maxLinkContextBytes),
		})
	}
	return out
}

func countWords(s string) int {
	inWord := false
	words := 0
	for _, r := range s {
		if unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			words++
			inWord = false
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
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

// stripMarkdownForExcerpt strips common Markdown block prefixes and inline
// markup (**, __, ==, ~~, `, *, [[wikilinks]], [links](url)) into clean prose.
func stripMarkdownForExcerpt(line string) string {
	s := strings.TrimSpace(line)
	// Strip leading blockquote / list / task prefixes.
	for {
		switch {
		case strings.HasPrefix(s, ">"):
			s = strings.TrimSpace(s[1:])
			continue
		case strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "+ "):
			s = strings.TrimSpace(s[2:])
			continue
		}
		// Ordered list marker like "1. " or "2) ".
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
		// Obsidian embed ![[...]] or wikilink [[...]]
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
		// Markdown image ![alt](url) or link [label](url)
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
		// Inline HTML tags <...>
		if s[i] == '<' {
			if closeGT := strings.IndexByte(s[i+1:], '>'); closeGT > 0 {
				inner := s[i+1 : i+1+closeGT]
				if (inner[0] >= 'a' && inner[0] <= 'z') || (inner[0] >= 'A' && inner[0] <= 'Z') || inner[0] == '/' {
					i = i + 1 + closeGT + 1
					continue
				}
			}
		}
		// Paired double delimiters: **, __, ==, ~~
		if i+1 < len(s) && ((s[i] == '*' && s[i+1] == '*') || (s[i] == '_' && s[i+1] == '_') || (s[i] == '=' && s[i+1] == '=') || (s[i] == '~' && s[i+1] == '~')) {
			i += 2
			continue
		}
		// Backticks and single * emphasis
		if s[i] == '`' || s[i] == '*' {
			i++
			continue
		}
		// Flanking single underscore (preserve snake_case)
		if s[i] == '_' {
			prevWord := i > 0 && isASCIIWord(s[i-1])
			nextWord := i+1 < len(s) && isASCIIWord(s[i+1])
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

func isASCIIWord(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return strings.Clone(s)
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return strings.Clone(strings.TrimSpace(s[:end]))
}
