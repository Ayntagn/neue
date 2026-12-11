package window

import (
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
	"github.com/ekesti/limn"
	"github.com/ekesti/limn/lang"
)

const (
	codeHighlightWholeLimit = 256 << 10 // lex whole file up to 256 KiB; window larger files
	codeHighlightPadLines   = 80
)

type codeRuneToken struct {
	start int // rune offset from line start
	end   int // rune offset from line start
	kind  limn.TokenKind
}

type codeLexedLine struct {
	text   string
	tokens []codeRuneToken
}

// codeHighlighter asynchronously tokenizes a codeDoc's buffer using limn
// without blocking UI frames, caching per-line rune tokens keyed by line text
// so stale tokens never miscolor edited lines.
type codeHighlighter struct {
	mu      sync.Mutex
	lang    string
	version uint64
	base    int // first line index covered by lines (0 for whole-file lex)
	lines   []codeLexedLine

	pending     bool
	reqVersion  uint64
	reqFirst    int
	reqLast     int
	running     bool
	closed      bool
	wake        func()
}

func newCodeHighlighter(language string, wake func()) *codeHighlighter {
	return &codeHighlighter{
		lang: language,
		wake: wake,
	}
}

func (h *codeHighlighter) setLanguage(language string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.lang != language {
		h.lang = language
		h.version = 0
		h.lines = nil
	}
	h.mu.Unlock()
}

func (h *codeHighlighter) close() {
	if h == nil {
		return
	}
	h.mu.Lock()
	h.closed = true
	h.mu.Unlock()
}

// request ensures highlighting is scheduled for buf around [firstLine..lastLine].
func (h *codeHighlighter) request(buf *ui.TextBuffer, firstLine, lastLine int) {
	if h == nil || buf == nil {
		return
	}
	ver := buf.Version()
	h.mu.Lock()
	if h.closed || h.lang == "" || h.lang == "plain" {
		h.mu.Unlock()
		return
	}
	covered := h.version == ver && len(h.lines) > 0 &&
		firstLine >= h.base && lastLine < h.base+len(h.lines)
	if covered {
		h.mu.Unlock()
		return
	}
	if h.pending && h.reqVersion == ver && firstLine >= h.reqFirst && lastLine <= h.reqLast {
		h.mu.Unlock()
		return
	}
	h.pending = true
	h.reqVersion = ver
	h.reqFirst = max(0, firstLine-codeHighlightPadLines)
	h.reqLast = lastLine + codeHighlightPadLines
	if h.running {
		h.mu.Unlock()
		return
	}
	h.running = true
	h.mu.Unlock()

	go h.worker(buf)
}

func (h *codeHighlighter) worker(buf *ui.TextBuffer) {
	for {
		h.mu.Lock()
		if h.closed || !h.pending {
			h.running = false
			h.mu.Unlock()
			return
		}
		language := h.lang
		reqFirst, reqLast := h.reqFirst, h.reqLast
		h.pending = false
		h.mu.Unlock()

		snap := buf.Snapshot()
		ver := snap.Version()
		fullText := snap.String()

		var base int
		var lexText string
		if len(fullText) <= codeHighlightWholeLimit {
			base = 0
			lexText = fullText
		} else {
			allLines := strings.Split(fullText, "\n")
			if reqFirst >= len(allLines) {
				reqFirst = max(0, len(allLines)-1)
			}
			if reqLast >= len(allLines) {
				reqLast = len(allLines) - 1
			}
			base = reqFirst
			lexText = strings.Join(allLines[reqFirst:reqLast+1], "\n")
		}

		lexed := lexCodeLines(lexText, language)

		h.mu.Lock()
		closed := h.closed
		if !closed && h.lang == language {
			h.version = ver
			h.base = base
			h.lines = lexed
		}
		wake := h.wake
		h.mu.Unlock()

		if !closed && wake != nil {
			wake()
		}
	}
}

// rangesForVisible returns styled ui.TextRange spans for lines [firstLine..lastLine]
// using semantic.Code colors, verifying each line's text matches before applying tokens.
func (h *codeHighlighter) rangesForVisible(
	text string,
	lineStarts []int,
	firstLine, lastLine int,
	semantic theme.Theme,
) []ui.TextRange {
	if h == nil || len(lineStarts) == 0 {
		return nil
	}
	h.mu.Lock()
	base := h.base
	lexed := h.lines
	h.mu.Unlock()
	if len(lexed) == 0 {
		return nil
	}

	if firstLine < 0 {
		firstLine = 0
	}
	if lastLine >= len(lineStarts) {
		lastLine = len(lineStarts) - 1
	}

	// Build rune offsets for visible lines only.
	var out []ui.TextRange
	byteOffset := 0
	runeOffset := 0
	if firstLine > 0 && firstLine < len(lineStarts) {
		byteOffset = lineStarts[firstLine]
		runeOffset = utf8.RuneCountInString(text[:byteOffset])
	}

	for ln := firstLine; ln <= lastLine; ln++ {
		bStart := lineStarts[ln]
		bEnd := len(text)
		if ln+1 < len(lineStarts) {
			bEnd = lineStarts[ln+1] - 1 // exclude '\n'
		}
		if bStart > byteOffset {
			runeOffset += utf8.RuneCountInString(text[byteOffset:bStart])
			byteOffset = bStart
		}
		lineText := text[bStart:bEnd]
		lineRunes := utf8.RuneCountInString(lineText)

		idx := ln - base
		if idx >= 0 && idx < len(lexed) && lexed[idx].text == lineText {
			for _, tk := range lexed[idx].tokens {
				col, weight, ok := codeTokenStyle(tk.kind, semantic)
				if !ok || tk.end <= tk.start || tk.end > lineRunes {
					continue
				}
				out = append(out, ui.TextRange{
					Start:  runeOffset + tk.start,
					End:    runeOffset + tk.end,
					Color:  col,
					Weight: weight,
				})
			}
		}

		runeOffset += lineRunes
		byteOffset = bEnd
		if ln+1 < len(lineStarts) {
			runeOffset++ // '\n'
			byteOffset++
		}
	}
	return out
}

func lexCodeLines(src, language string) []codeLexedLine {
	rawLines := strings.Split(src, "\n")
	out := make([]codeLexedLine, len(rawLines))
	lineByteStart := make([]int, len(rawLines))
	off := 0
	for i, l := range rawLines {
		out[i].text = l
		lineByteStart[i] = off
		off += len(l) + 1
	}
	if language == "" || language == "plain" || src == "" {
		return out
	}

	reg := lang.All()
	curLine := 0
	reg.EachToken(src, language, func(t limn.Token) {
		if t.Kind == limn.Plain || t.End <= t.Start {
			return
		}
		startB := int(t.Start)
		endB := int(t.End)
		if startB < 0 {
			startB = 0
		}
		if endB > len(src) {
			endB = len(src)
		}
		for curLine+1 < len(rawLines) && lineByteStart[curLine+1] <= startB {
			curLine++
		}
		ln := curLine
		for ln < len(rawLines) {
			lStart := lineByteStart[ln]
			lEnd := lStart + len(rawLines[ln])
			segStart := max(startB, lStart)
			segEnd := min(endB, lEnd)
			if segEnd > segStart {
				rStart := utf8.RuneCountInString(rawLines[ln][:segStart-lStart])
				rEnd := rStart + utf8.RuneCountInString(rawLines[ln][segStart-lStart:segEnd-lStart])
				out[ln].tokens = append(out[ln].tokens, codeRuneToken{
					start: rStart,
					end:   rEnd,
					kind:  t.Kind,
				})
			}
			if endB <= lEnd {
				break
			}
			ln++
		}
	})
	return out
}

func codeTokenStyle(kind limn.TokenKind, t theme.Theme) (ui.Color, int, bool) {
	switch kind {
	case limn.Keyword:
		return t.Code.Keyword, 0, true
	case limn.Type:
		return t.Code.Type, 0, true
	case limn.Constant:
		return t.Code.Constant, 600, true
	case limn.Number:
		return t.Code.Number, 0, true
	case limn.String:
		return t.Code.String, 0, true
	case limn.Escape:
		return t.Code.Escape, 0, true
	case limn.Comment:
		return t.Code.Comment, 0, true
	case limn.Func:
		return t.Code.Func, 0, true
	case limn.Variable:
		return t.Code.Variable, 0, true
	case limn.Property:
		return t.Code.Property, 0, true
	case limn.Operator:
		return t.Code.Operator, 0, true
	case limn.Punctuation:
		return t.Code.Punctuation, 0, true
	case limn.Section:
		return t.Code.Section, 700, true
	case limn.Inserted:
		return t.Code.Inserted, 0, true
	case limn.Deleted:
		return t.Code.Deleted, 0, true
	case limn.Error:
		return t.Code.Error, 0, true
	default:
		return ui.Color{}, 0, false
	}
}

// codeLanguageForPath resolves a file's canonical limn grammar identifier
// (e.g. "go", "rust", "ts", "python", or "plain").
func codeLanguageForPath(path, sample string) (canonical, display string) {
	base := strings.ToLower(filepath.Base(path))
	switch base {
	case "dockerfile", "containerfile":
		return "docker", "docker"
	case "makefile", "gnumakefile":
		return "make", "make"
	case "cmakelists.txt":
		return "cmake", "cmake"
	case "go.mod", "go.sum", "go.work":
		return "plain", "go.mod"
	case "cargo.toml", "pyproject.toml":
		return "toml", "toml"
	case ".zshrc", ".bashrc", ".bash_profile", ".profile":
		return "bash", "sh"
	case ".gitignore", ".dockerignore", ".env":
		return "ini", "ini"
	}

	ext := strings.ToLower(filepath.Ext(base))
	byExt := map[string]string{
		".go":       "go",
		".rs":       "rust",
		".ts":       "ts",
		".mts":      "ts",
		".cts":      "ts",
		".tsx":      "tsx",
		".js":       "js",
		".mjs":      "js",
		".cjs":      "js",
		".jsx":      "jsx",
		".py":       "python",
		".pyi":      "python",
		".c":        "c",
		".h":        "c",
		".cc":       "cpp",
		".cpp":      "cpp",
		".cxx":      "cpp",
		".hpp":      "cpp",
		".hh":       "cpp",
		".cs":       "csharp",
		".swift":    "swift",
		".java":     "java",
		".kt":       "kotlin",
		".kts":      "kotlin",
		".rb":       "ruby",
		".php":      "php",
		".sh":       "bash",
		".bash":     "bash",
		".zsh":      "bash",
		".ps1":      "powershell",
		".json":     "json",
		".jsonc":    "json",
		".yaml":     "yaml",
		".yml":      "yaml",
		".toml":     "toml",
		".ini":      "ini",
		".cfg":      "ini",
		".conf":     "ini",
		".sql":      "sql",
		".html":     "html",
		".htm":      "html",
		".css":      "css",
		".scss":     "scss",
		".vue":      "vue",
		".svelte":   "svelte",
		".astro":    "astro",
		".md":       "markdown",
		".markdown": "markdown",
		".xml":      "xml",
		".svg":      "xml",
		".zig":      "zig",
		".lua":      "lua",
		".nix":      "nix",
		".proto":    "proto",
		".graphql":  "graphql",
		".gql":      "graphql",
		".tf":       "hcl",
		".hcl":      "hcl",
		".tex":      "tex",
		".typ":      "typst",
		".diff":     "diff",
		".patch":    "diff",
		".ex":       "elixir",
		".exs":      "elixir",
		".hs":       "haskell",
		".ml":       "ocaml",
		".dart":     "dart",
		".scala":    "scala",
		".r":        "r",
		".jl":       "julia",
		".glsl":     "glsl",
		".wgsl":     "wgsl",
		".sol":      "solidity",
		".log":      "log",
		".txt":      "plain",
	}
	if canonical, ok := byExt[ext]; ok {
		if canonical == "plain" {
			return "plain", ""
		}
		return canonical, canonical
	}
	if strings.TrimSpace(sample) != "" {
		head := sample
		if len(head) > 4096 {
			head = head[:4096]
		}
		if detected := limn.Detect(head); detected != "" && detected != "plain" {
			return detected, detected
		}
	}
	return "plain", ""
}
