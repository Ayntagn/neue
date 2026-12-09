// Package tags implements the canonical Markdown tag grammar, scanner,
// canonicalizer, and frontmatter tag splitter shared across object-N-A.
package tags

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const (
	// MaxDepth is the maximum number of '/'-separated segments in a valid tag.
	MaxDepth = 10
	// MaxSegmentRunes is the maximum number of Unicode runes in one tag segment.
	MaxSegmentRunes = 64
)

// Span is a single inline tag occurrence in a source string.
// Start and End are byte offsets into the scanned string covering "#...".
type Span struct {
	Start int
	End   int
	Raw   string
	Key   string
}

// IsSegChar reports whether r is a valid tag segment character:
// \p{L} | \p{M} | \p{N} | '_' | '-'.
func IsSegChar(r rune) bool {
	if r < utf8.RuneSelf {
		return (r >= 'a' && r <= 'z') ||
			(r >= 'A' && r <= 'Z') ||
			(r >= '0' && r <= '9') ||
			r == '_' || r == '-'
	}
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsNumber(r)
}

func isExcludedLeftPunct(r rune) bool {
	switch r {
	case '#', '&', '/', '\\', ':', '@', '=', '?', '~', '^':
		return true
	default:
		return false
	}
}

// IsValidLeftBoundary reports whether r is allowed immediately before '#'
// for an inline tag: Unicode space or Unicode punctuation/symbol (P*/S*)
// except # & / \ : @ = ? ~ ^.
func IsValidLeftBoundary(r rune) bool {
	if isExcludedLeftPunct(r) {
		return false
	}
	return unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r)
}

// FoldKey performs NFC normalization and per-rune simple lowercase folding
// without validating segment structure.
func FoldKey(s string) string {
	if s == "" {
		return ""
	}
	// Fast path for pure ASCII.
	asciiOnly := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			asciiOnly = false
			break
		}
	}
	if asciiOnly {
		var b strings.Builder
		b.Grow(len(s))
		for i := 0; i < len(s); i++ {
			c := s[i]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			b.WriteByte(c)
		}
		return b.String()
	}
	nfc := norm.NFC.String(s)
	var b strings.Builder
	b.Grow(len(nfc))
	for _, r := range nfc {
		b.WriteRune(unicode.ToLower(r))
	}
	return b.String()
}

// Canon validates and canonicalizes a tag name for frontmatter or query use.
// It strips at most one leading '#' and at most one trailing '/', NFC-normalizes,
// applies per-rune simple lowercase, and enforces segment characters, depth
// (1..=10), and segment length (1..=64 runes). Unlike CanonInline, Canon allows
// all-digit tags and hex-color-shaped tags because frontmatter/query tags
// represent explicit intent.
func Canon(raw string) (string, bool) {
	return canon(raw, false)
}

// CanonInline validates and canonicalizes an inline tag name, additionally
// rejecting pure all-digit tags (#123, #2024/12) and single-segment hex color
// literals (#ff00aa, #a1b, #12345678).
func CanonInline(raw string) (string, bool) {
	return canon(raw, true)
}

func canon(raw string, inline bool) (string, bool) {
	s := raw
	if strings.HasPrefix(s, "#") {
		s = s[1:]
	}
	if strings.HasSuffix(s, "/") {
		s = s[:len(s)-1]
	}
	if s == "" {
		return "", false
	}

	// Normalize to NFC first so composed/decomposed rune counts match.
	asciiOnly := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			asciiOnly = false
			break
		}
	}
	if !asciiOnly {
		s = norm.NFC.String(s)
	}

	segCount := 1
	segRunes := 0
	hasNonDigit := false
	allASCIIHex := true
	hasASCIIDigit := false
	totalBytes := len(s)

	var b strings.Builder
	b.Grow(len(s))

	for _, r := range s {
		if r == '/' {
			if segRunes == 0 {
				return "", false
			}
			segCount++
			if segCount > MaxDepth {
				return "", false
			}
			segRunes = 0
			allASCIIHex = false
			b.WriteByte('/')
			continue
		}
		if !IsSegChar(r) {
			return "", false
		}
		segRunes++
		if segRunes > MaxSegmentRunes {
			return "", false
		}
		if !unicode.IsNumber(r) {
			hasNonDigit = true
		}
		if allASCIIHex {
			if r >= '0' && r <= '9' {
				hasASCIIDigit = true
			} else if !((r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
				allASCIIHex = false
			}
		}
		if r < utf8.RuneSelf {
			if r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			b.WriteByte(byte(r))
		} else {
			b.WriteRune(unicode.ToLower(r))
		}
	}
	if segRunes == 0 {
		return "", false
	}
	if inline {
		if !hasNonDigit {
			return "", false
		}
		if segCount == 1 && allASCIIHex && hasASCIIDigit {
			switch totalBytes {
			case 3, 4, 6, 8:
				return "", false
			}
		}
	}
	return b.String(), true
}

// MatchesPrefix reports whether tagKey equals prefixKey or is nested beneath
// prefixKey on a '/' segment boundary. Both arguments should be canonical keys
// (or are compared directly if already canonical).
func MatchesPrefix(tagKey, prefixKey string) bool {
	if prefixKey == "" || tagKey == "" {
		return false
	}
	return tagKey == prefixKey || strings.HasPrefix(tagKey, prefixKey+"/")
}

// Ancestors returns every segment prefix of tagKey from top-level to tagKey.
// For example, "a/b/c" returns ["a", "a/b", "a/b/c"].
func Ancestors(tagKey string) []string {
	if tagKey == "" {
		return nil
	}
	n := strings.Count(tagKey, "/") + 1
	out := make([]string, 0, n)
	for i := 0; i < len(tagKey); i++ {
		if tagKey[i] == '/' {
			out = append(out, tagKey[:i])
		}
	}
	out = append(out, tagKey)
	return out
}

// TopLevel returns the first '/'-delimited segment of tagKey.
func TopLevel(tagKey string) string {
	if slash := strings.IndexByte(tagKey, '/'); slash >= 0 {
		return tagKey[:slash]
	}
	return tagKey
}

// StripFrontmatterTagComment removes a trailing YAML/TOML comment from a
// tag-valued frontmatter field while preserving unquoted '#tag' tokens.
// After the closing ']' of a flow sequence ("[...]"), any trailing '#' outside
// quotes starts a comment (e.g. "[go] #comment" or "[go]#comment").
// Elsewhere outside quotes, '#' starts a comment only when at start-of-value
// or after space/tab AND followed by EOL or a non-segchar (e.g. space).
func StripFrontmatterTagComment(s string) string {
	trimmed := strings.TrimSpace(s)
	var quote byte
	startsFlow := strings.HasPrefix(trimmed, "[")
	bracketDepth := 0
	closedFlow := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if quote != 0 {
			if c == '\\' && quote == '"' && i+1 < len(trimmed) {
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
		if startsFlow && !closedFlow {
			if c == '[' {
				bracketDepth++
				continue
			}
			if c == ']' && bracketDepth > 0 {
				bracketDepth--
				if bracketDepth == 0 {
					closedFlow = true
				}
				continue
			}
		}
		if c == '#' {
			if closedFlow {
				return strings.TrimSpace(trimmed[:i])
			}
			if i == 0 || trimmed[i-1] == ' ' || trimmed[i-1] == '\t' {
				if i+1 >= len(trimmed) {
					return strings.TrimSpace(trimmed[:i])
				}
				next, _ := utf8.DecodeRuneInString(trimmed[i+1:])
				if !IsSegChar(next) {
					return strings.TrimSpace(trimmed[:i])
				}
			}
		}
	}
	return trimmed
}

// SplitFrontmatterValue parses a frontmatter tags value (scalar, comma/space
// separated, or flow sequence "[...]") and returns deduplicated canonical keys
// in first-seen order.
func SplitFrontmatterValue(raw string) []string {
	keys, _ := splitFrontmatterBoth(raw)
	return keys
}

// SplitFrontmatterDisplay parses a frontmatter tags value like
// SplitFrontmatterValue, returning first-seen display labels (leading '#' and
// trailing '/' stripped) deduplicated by canonical key.
func SplitFrontmatterDisplay(raw string) []string {
	_, display := splitFrontmatterBoth(raw)
	return display
}

func splitFrontmatterBoth(raw string) (keys []string, display []string) {
	s := StripFrontmatterTagComment(strings.TrimSpace(raw))
	if s == "" {
		return nil, nil
	}
	if strings.HasPrefix(s, "[") {
		if strings.HasSuffix(s, "]") && len(s) >= 2 {
			s = s[1 : len(s)-1]
		} else {
			s = s[1:]
		}
	}

	items := splitFlowItems(s)
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		item = unquoteItem(item)
		if item == "" {
			continue
		}
		for _, tok := range strings.FieldsFunc(item, func(r rune) bool {
			return r == ',' || unicode.IsSpace(r)
		}) {
			tok = unquoteItem(tok)
			key, ok := Canon(tok)
			if !ok {
				continue
			}
			if _, dup := seen[key]; dup {
				continue
			}
			seen[key] = struct{}{}
			disp := strings.TrimSuffix(strings.TrimPrefix(tok, "#"), "/")
			keys = append(keys, key)
			display = append(display, disp)
		}
	}
	return keys, display
}

func splitFlowItems(s string) []string {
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

func unquoteItem(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

// Scan extracts all inline tag spans from a full Markdown document, masking
// frontmatter, fenced code blocks, inline code spans, math spans, HTML and
// Obsidian comments, raw HTML tags, bare URLs, autolinks, Markdown link
// destinations, reference link definitions, and wikilinks.
func Scan(src string) []Span {
	if src == "" {
		return nil
	}
	pos := 0
	if strings.HasPrefix(src, "\uFEFF") {
		pos = len("\uFEFF")
	}

	// Skip YAML (---) or TOML (+++) frontmatter at document start.
	pos = skipFrontmatter(src, pos)

	var spans []Span
	inFence := false
	var fenceChar byte
	fenceLen := 0
	inHTMLComment := false
	inObsidianComment := false
	inDisplayMath := false

	for pos < len(src) {
		lineStart := pos
		nl := strings.IndexByte(src[pos:], '\n')
		var lineEnd int
		if nl < 0 {
			lineEnd = len(src)
			pos = len(src)
		} else {
			lineEnd = pos + nl
			pos = lineEnd + 1
		}
		rawLine := src[lineStart:lineEnd]
		line := strings.TrimSuffix(rawLine, "\r")

		if !inHTMLComment && !inObsidianComment && !inDisplayMath {
			if unindented, ok := stripUpTo3Spaces(line); ok {
				if fc, fl, ok := detectFence(unindented, inFence); ok {
					if !inFence {
						inFence = true
						fenceChar = fc
						fenceLen = fl
						continue
					} else if fc == fenceChar && fl >= fenceLen && strings.TrimSpace(unindented[fl:]) == "" {
						inFence = false
						continue
					}
				}
			}
			if inFence {
				continue
			}
			if isRefLinkDefLine(line) {
				continue
			}
		} else if inFence {
			continue
		}

		scanInlineRange(line, lineStart, &inHTMLComment, &inObsidianComment, &inDisplayMath, &spans)
	}
	return spans
}

// ScanLine extracts all inline tag spans from a single line of text, applying
// single-line masking (inline code, math, comments, raw HTML, bare URLs,
// autolinks, Markdown link destinations, reference link definitions, wikilinks).
func ScanLine(line string) []Span {
	if line == "" {
		return nil
	}
	if isRefLinkDefLine(line) {
		return nil
	}
	var spans []Span
	scanInlineRange(line, 0, nil, nil, nil, &spans)
	return spans
}

// ScanAt returns the inline tag span covering bytePos in src, if any.
func ScanAt(src string, bytePos int) (Span, bool) {
	if bytePos < 0 || bytePos > len(src) {
		return Span{}, false
	}
	for _, sp := range Scan(src) {
		if sp.Start <= bytePos && bytePos <= sp.End {
			return sp, true
		}
		if sp.Start > bytePos {
			break
		}
	}
	return Span{}, false
}

func skipFrontmatter(src string, start int) int {
	rest := src[start:]
	var delim string
	var bodyOff int
	switch {
	case strings.HasPrefix(rest, "---\r\n"):
		delim = "---"
		bodyOff = 5
	case strings.HasPrefix(rest, "---\n"):
		delim = "---"
		bodyOff = 4
	case strings.HasPrefix(rest, "+++\r\n"):
		delim = "+++"
		bodyOff = 5
	case strings.HasPrefix(rest, "+++\n"):
		delim = "+++"
		bodyOff = 4
	default:
		// Also check "---   \n" with trailing spaces/tabs.
		nl := strings.IndexByte(rest, '\n')
		if nl < 0 {
			return start
		}
		first := strings.TrimRight(strings.TrimSuffix(rest[:nl], "\r"), " \t")
		if first != "---" && first != "+++" {
			return start
		}
		delim = first
		bodyOff = nl + 1
	}

	p := start + bodyOff
	for p <= len(src) {
		nl := strings.IndexByte(src[p:], '\n')
		var lineEnd, nextPos int
		if nl < 0 {
			lineEnd = len(src)
			nextPos = len(src)
		} else {
			lineEnd = p + nl
			nextPos = lineEnd + 1
		}
		line := strings.TrimRight(strings.TrimSuffix(src[p:lineEnd], "\r"), " \t")
		if line == delim || (delim == "---" && line == "...") {
			return nextPos
		}
		if nl < 0 {
			break
		}
		p = nextPos
	}
	return start
}

func stripUpTo3Spaces(line string) (string, bool) {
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

func detectFence(trimmed string, inFence bool) (byte, int, bool) {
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
	if n < 3 {
		return 0, 0, false
	}
	// CommonMark: backtick fence opening info strings cannot contain backticks.
	if !inFence && ch == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0, false
	}
	return ch, n, true
}

func isRefLinkDefLine(line string) bool {
	trimmed, ok := stripUpTo3Spaces(line)
	if !ok || len(trimmed) < 4 || trimmed[0] != '[' {
		return false
	}
	labelLen := 0
	for i := 1; i < len(trimmed); i++ {
		c := trimmed[i]
		if c == '\\' && i+1 < len(trimmed) {
			i++
			labelLen++
			continue
		}
		if c == '[' {
			return false
		}
		if c == ']' {
			if labelLen == 0 || i+1 >= len(trimmed) || trimmed[i+1] != ':' {
				return false
			}
			if i+2 == len(trimmed) {
				return true
			}
			after := trimmed[i+2]
			return after == ' ' || after == '\t'
		}
		labelLen++
	}
	return false
}

func scanInlineRange(
	line string,
	baseOffset int,
	inHTMLComment *bool,
	inObsidianComment *bool,
	inDisplayMath *bool,
	spans *[]Span,
) {
	n := len(line)
	i := 0

	// Resume multi-line masked blocks if active.
	if inHTMLComment != nil && *inHTMLComment {
		end := strings.Index(line, "-->")
		if end < 0 {
			return
		}
		*inHTMLComment = false
		i = end + 3
	} else if inObsidianComment != nil && *inObsidianComment {
		end := strings.Index(line, "%%")
		if end < 0 {
			return
		}
		*inObsidianComment = false
		i = end + 2
	} else if inDisplayMath != nil && *inDisplayMath {
		end := findUnescapedDoubleDollar(line, 0)
		if end < 0 {
			return
		}
		*inDisplayMath = false
		i = end + 2
	}

	for i < n {
		b := line[i]

		// Backslash escape of ASCII punctuation (prevents \$, \`, \[[, \<, \%, \# from opening constructs).
		if b == '\\' && i+1 < n && isASCIIPunct(line[i+1]) {
			i += 2
			continue
		}

		// HTML comment <!-- ... -->
		if b == '<' && i+3 < n && line[i:i+4] == "<!--" {
			if rel := strings.Index(line[i+4:], "-->"); rel >= 0 {
				i = i + 4 + rel + 3
				continue
			}
			if inHTMLComment != nil {
				*inHTMLComment = true
			}
			return
		}

		// Obsidian comment %% ... %%
		if b == '%' && i+1 < n && line[i+1] == '%' {
			if rel := strings.Index(line[i+2:], "%%"); rel >= 0 {
				i = i + 2 + rel + 2
				continue
			}
			if inObsidianComment != nil {
				*inObsidianComment = true
			}
			return
		}

		// Inline code span `...` (including multi-backtick spans).
		if b == '`' {
			ticks := 0
			for i+ticks < n && line[i+ticks] == '`' {
				ticks++
			}
			if closeEnd := findMatchingBacktickRun(line, i+ticks, ticks); closeEnd >= 0 {
				i = closeEnd
			} else {
				i += ticks
			}
			continue
		}

		// Display math $$...$$ and inline math $...$.
		if b == '$' {
			if i+1 < n && line[i+1] == '$' {
				if closePos := findUnescapedDoubleDollar(line, i+2); closePos >= 0 {
					i = closePos + 2
					continue
				}
				if inDisplayMath != nil {
					*inDisplayMath = true
					return
				}
				i += 2
				continue
			}
			if closeEnd := findInlineMathEnd(line, i); closeEnd >= 0 {
				i = closeEnd
				continue
			}
			i++
			continue
		}

		// Wikilink [[...]] or embed ![[...]].
		if (b == '!' && i+2 < n && line[i+1] == '[' && line[i+2] == '[') ||
			(b == '[' && i+1 < n && line[i+1] == '[') {
			openLen := 2
			if b == '!' {
				openLen = 3
			}
			if relEnd := findDoubleBracketClose(line[i+openLen:]); relEnd >= 0 {
				i = i + openLen + relEnd + 2
				continue
			}
			i += openLen
			continue
		}

		// Markdown link destination ](...).
		if b == ']' && i+1 < n && line[i+1] == '(' {
			if closeEnd := findLinkDestinationEnd(line, i+2); closeEnd >= 0 {
				i = closeEnd
				continue
			}
			i += 2
			continue
		}

		// Autolink <https://...> / <a@b.c> or raw HTML tag <...>.
		if b == '<' && i+1 < n {
			if closeEnd := findAngleBracketEnd(line, i); closeEnd >= 0 {
				i = closeEnd
				continue
			}
		}

		// Bare URL: https://..., http://..., file://...
		if (b == 'h' || b == 'H' || b == 'f' || b == 'F') &&
			(i == 0 || !isASCIIAlnum(line[i-1])) &&
			hasURLSchemePrefix(line[i:]) {
			i = consumeBareURL(line, i)
			continue
		}

		// Inline tag #segment(/segment)*
		if b == '#' {
			validPrev := i == 0
			if !validPrev {
				prev, _ := utf8.DecodeLastRuneInString(line[:i])
				validPrev = IsValidLeftBoundary(prev)
			}
			if validPrev && i+1 < n {
				end, segCount, _ := scanTagBody(line, i+1)
				if end > i+1 {
					if segCount <= MaxDepth {
						raw := line[i:end]
						if key, ok := CanonInline(raw); ok {
							*spans = append(*spans, Span{
								Start: baseOffset + i,
								End:   baseOffset + end,
								Raw:   raw,
								Key:   key,
							})
						}
					}
					i = end
					continue
				}
			}
		}

		_, sz := utf8.DecodeRuneInString(line[i:])
		if sz <= 0 {
			sz = 1
		}
		i += sz
	}
}

func scanTagBody(line string, start int) (end int, segCount int, maxSegRunes int) {
	first, sz := utf8.DecodeRuneInString(line[start:])
	if sz == 0 || !IsSegChar(first) {
		return start, 0, 0
	}
	segCount = 1
	curRunes := 1
	maxSegRunes = 1
	j := start + sz
	for j < len(line) {
		r, n := utf8.DecodeRuneInString(line[j:])
		if r == '/' {
			if j+n < len(line) {
				next, _ := utf8.DecodeRuneInString(line[j+n:])
				if IsSegChar(next) {
					segCount++
					curRunes = 0
					j += n
					continue
				}
			}
			break
		}
		if !IsSegChar(r) {
			break
		}
		curRunes++
		if curRunes > maxSegRunes {
			maxSegRunes = curRunes
		}
		j += n
	}
	return j, segCount, maxSegRunes
}

func findMatchingBacktickRun(s string, start, ticks int) int {
	n := len(s)
	for j := start; j < n; {
		if s[j] != '`' {
			j++
			continue
		}
		run := 0
		for j+run < n && s[j+run] == '`' {
			run++
		}
		if run == ticks {
			return j + run
		}
		j += run
	}
	return -1
}

func findUnescapedDoubleDollar(s string, start int) int {
	for j := start; j+1 < len(s); j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '$' && s[j+1] == '$' {
			return j
		}
	}
	return -1
}

func findInlineMathEnd(s string, open int) int {
	n := len(s)
	if open+1 >= n {
		return -1
	}
	next := s[open+1]
	if next == ' ' || next == '\t' || next == '$' {
		return -1
	}
	for j := open + 1; j < n; j++ {
		if s[j] == '\\' {
			j++
			continue
		}
		if s[j] == '$' {
			// Closing '$' cannot be preceded by space/tab, cannot be '$$',
			// and cannot be immediately followed by an ASCII digit (avoids $5+$10).
			if s[j-1] == ' ' || s[j-1] == '\t' {
				continue
			}
			if j+1 < n && (s[j+1] == '$' || (s[j+1] >= '0' && s[j+1] <= '9')) {
				continue
			}
			return j + 1
		}
	}
	return -1
}

func findDoubleBracketClose(s string) int {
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

func findLinkDestinationEnd(s string, start int) int {
	depth := 1
	inAngle := false
	var quote byte
	for j := start; j < len(s); j++ {
		c := s[j]
		if c == '\\' && j+1 < len(s) {
			j++
			continue
		}
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if inAngle {
			if c == '>' {
				inAngle = false
			}
			continue
		}
		switch c {
		case '<':
			inAngle = true
		case '"', '\'':
			quote = c
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return j + 1
			}
		}
	}
	return -1
}

func findAngleBracketEnd(s string, open int) int {
	n := len(s)
	if open+2 >= n {
		return -1
	}
	first := s[open+1]

	// Autolink: <scheme://...> or <mailto:...> or <user@host>
	if isASCIILetter(first) {
		hasColonOrAt := false
		for j := open + 1; j < n; j++ {
			c := s[j]
			if c == '>' {
				if hasColonOrAt {
					return j + 1
				}
				break
			}
			if c == ' ' || c == '\t' || c == '<' {
				break
			}
			if c == ':' || c == '@' {
				hasColonOrAt = true
			}
		}
	}

	// Raw HTML tag: <tagname ...>, </tagname>, <!DOCTYPE ...>, <?...?>
	isHTMLStart := isASCIILetter(first) ||
		(first == '/' && open+2 < n && isASCIILetter(s[open+2])) ||
		first == '!' || first == '?'
	if !isHTMLStart {
		return -1
	}

	// If <tagname..., verify valid HTML tag name delimiter after letters/digits/hyphen.
	j := open + 1
	if first == '/' {
		j++
	}
	if isASCIILetter(s[j]) {
		j++
		for j < n && (isASCIIAlnum(s[j]) || s[j] == '-') {
			j++
		}
		if j < n && s[j] != '>' && s[j] != '/' && s[j] != ' ' && s[j] != '\t' {
			return -1
		}
	}

	var quote byte
	for ; j < n; j++ {
		c := s[j]
		if quote != 0 {
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' {
			quote = c
			continue
		}
		if c == '<' {
			return -1
		}
		if c == '>' {
			return j + 1
		}
	}
	return -1
}

func hasURLSchemePrefix(s string) bool {
	if len(s) >= 8 && strings.EqualFold(s[:8], "https://") {
		return true
	}
	if len(s) >= 7 && (strings.EqualFold(s[:7], "http://") || strings.EqualFold(s[:7], "file://")) {
		return true
	}
	return false
}

func consumeBareURL(s string, start int) int {
	j := start
	parenDepth := 0
	bracketDepth := 0
	for j < len(s) {
		r, sz := utf8.DecodeRuneInString(s[j:])
		if unicode.IsSpace(r) {
			break
		}
		switch r {
		case '<', '>', '"', '\'', '`':
			return j
		case '(':
			parenDepth++
		case ')':
			if parenDepth == 0 {
				return j
			}
			parenDepth--
		case '[':
			bracketDepth++
		case ']':
			if bracketDepth == 0 {
				return j
			}
			bracketDepth--
		default:
			if r >= 0x3000 && r <= 0x303F || r >= 0xFF00 && r <= 0xFFEF || (r >= 0x2018 && r <= 0x201F) {
				return j
			}
		}
		j += sz
	}
	return j
}

func isASCIILetter(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func isASCIIAlnum(b byte) bool {
	return isASCIILetter(b) || (b >= '0' && b <= '9')
}

func isASCIIPunct(b byte) bool {
	return (b >= '!' && b <= '/') || (b >= ':' && b <= '@') || (b >= '[' && b <= '`') || (b >= '{' && b <= '~')
}
