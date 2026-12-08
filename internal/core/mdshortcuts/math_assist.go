package mdshortcuts

import (
	"strings"
	"unicode"
)

// DefaultMatrixEnvs matches Obsidian LaTeX Suite's default matrix shortcut environments.
var DefaultMatrixEnvs = []string{
	"pmatrix", "cases", "align", "aligned", "gather", "gathered", "split", "bmatrix", "Bmatrix", "vmatrix", "Vmatrix", "array", "matrix",
}

// DefaultAutoEnlargeTriggers lists LaTeX commands that trigger automatic
// \left...\right bracket enlargement when typed inside plain brackets.
var DefaultAutoEnlargeTriggers = []string{
	`\sum`, `\int`, `\frac`, `\prod`, `\bigcup`, `\bigcap`,
}

// Autofraction inspects the math text immediately before a typed '/' on the
// current line and returns an Expansion replacing the numerator (and '/') with
// `\frac{num}{$1}$2`. It returns false inside excluded environments like `^{}`
// or `\pu{}` or when no valid numerator precedes the slash.
func Autofraction(lineStart int, lineBefore string) (Expansion, bool) {
	if lineBefore == "" {
		return Expansion{}, false
	}
	if inAutofractionExcludedEnv(lineBefore) {
		return Expansion{}, false
	}
	// Do not trigger right after a backslash (`\/`) or another slash (`//`).
	last := lineBefore[len(lineBefore)-1]
	if last == '\\' || last == '/' || last == ' ' || last == '\t' || last == '$' {
		return Expansion{}, false
	}
	start := findFractionNumeratorStart(lineBefore)
	if start >= len(lineBefore) {
		return Expansion{}, false
	}
	numerator := lineBefore[start:]
	// Strip one matching pair of outer parentheses: `(a+b)/` -> `\frac{a+b}{}`
	if len(numerator) >= 2 && numerator[0] == '(' && numerator[len(numerator)-1] == ')' && balancedParens(numerator[1:len(numerator)-1]) {
		numerator = numerator[1 : len(numerator)-1]
	}
	if numerator == "" {
		return Expansion{}, false
	}
	tpl := `\\frac{` + escapeTemplate.Replace(numerator) + `}{${1}}${2}`
	return Expansion{
		Start:    lineStart + start,
		End:      lineStart + len(lineBefore),
		Template: tpl,
		TabStops: 2,
	}, true
}

func inAutofractionExcludedEnv(before string) bool {
	// Check if caret is inside unclosed `^{...}` or `\pu{...}`
	for _, opener := range []string{`^{`, `\pu{`} {
		idx := strings.LastIndex(before, opener)
		if idx < 0 {
			continue
		}
		depth := 0
		for i := idx + len(opener) - 1; i < len(before); i++ {
			switch before[i] {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
		if depth > 0 {
			return true
		}
	}
	return false
}

func balancedParens(s string) bool {
	depth := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		}
	}
	return depth == 0
}

func findFractionNumeratorStart(before string) int {
	i := len(before) - 1
	// Walk backwards over balanced groups (...), {...}, [...] and attached tokens.
	depthParen, depthBrace, depthBracket := 0, 0, 0
	for i >= 0 {
		ch := before[i]
		switch ch {
		case ')':
			depthParen++
			i--
			continue
		case '(':
			if depthParen > 0 {
				depthParen--
				i--
				// If immediately preceded by a command like \sin(x), keep scanning the command.
				continue
			}
			return i + 1
		case '}':
			depthBrace++
			i--
			continue
		case '{':
			if depthBrace > 0 {
				depthBrace--
				i--
				continue
			}
			return i + 1
		case ']':
			depthBracket++
			i--
			continue
		case '[':
			if depthBracket > 0 {
				depthBracket--
				i--
				continue
			}
			return i + 1
		}
		if depthParen > 0 || depthBrace > 0 || depthBracket > 0 {
			i--
			continue
		}
		// Breaking characters outside groups stop the numerator.
		if ch == ' ' || ch == '\t' || ch == '+' || ch == '-' || ch == '=' || ch == ',' || ch == ';' || ch == '$' || ch == '&' || ch == '|' || ch == '<' || ch == '>' {
			return i + 1
		}
		if ch == '\\' {
			// Include the leading backslash of a LaTeX command like `\alpha`, `\sin`.
			// If preceded by another non-breaking char (e.g. `2\pi`), keep scanning.
			if i > 0 {
				prev := before[i-1]
				if prev == ' ' || prev == '\t' || prev == '+' || prev == '-' || prev == '=' || prev == '$' || prev == '(' || prev == '{' || prev == '[' {
					return i
				}
			} else {
				return 0
			}
		}
		i--
	}
	if depthParen > 0 || depthBrace > 0 || depthBracket > 0 {
		return len(before)
	}
	return 0
}

// MatrixContext inspects surrounding text (within the current math block) to
// determine whether the caret is inside a supported LaTeX matrix environment.
func InsideMatrixEnv(before, after string) (envName string, ok bool) {
	// Find the innermost unclosed \begin{env} in before.
	bestPos := -1
	bestEnv := ""
	for _, env := range DefaultMatrixEnvs {
		openTag := `\begin{` + env + `}`
		closeTag := `\end{` + env + `}`
		pos := strings.LastIndex(before, openTag)
		if pos < 0 {
			continue
		}
		if strings.LastIndex(before, closeTag) > pos {
			continue
		}
		if pos > bestPos {
			bestPos = pos
			bestEnv = env
		}
	}
	if bestEnv == "" {
		return "", false
	}
	if !strings.Contains(after, `\end{`+bestEnv+`}`) {
		return "", false
	}
	return bestEnv, true
}

// MatrixExitStep returns the byte offset past `\end{env}` from the current caret.
func MatrixExitStep(env, after string) (int, bool) {
	tag := `\end{` + env + `}`
	idx := strings.Index(after, tag)
	if idx < 0 {
		return 0, false
	}
	return idx + len(tag), true
}

// AutoEnlargeBracketsEdit checks whether a tall math operator (\frac, \sum,
// \int, etc.) was just inserted inside plain `(...)`, `[...]`, or `\{...\}`
// on the current line, and returns byte offsets relative to lineStart plus the
// `\left` and `\right` prefixes to insert.
type BracketEnlargement struct {
	OpenPos, ClosePos int    // byte offsets in line
	LeftPrefix        string // `\left`
	RightPrefix       string // `\right`
}

func FindAutoEnlargeBrackets(line string, caretInLine int) (BracketEnlargement, bool) {
	if caretInLine < 0 || caretInLine > len(line) {
		return BracketEnlargement{}, false
	}
	hasTrigger := false
	for _, trigger := range DefaultAutoEnlargeTriggers {
		if strings.Contains(line, trigger) {
			hasTrigger = true
			break
		}
	}
	if !hasTrigger {
		return BracketEnlargement{}, false
	}
	// Walk backwards from caret to find the nearest unclosed '(' or '[' or '\{'.
	type pair struct {
		open, close string
	}
	pairs := []pair{
		{open: `(`, close: `)`},
		{open: `[`, close: `]`},
		{open: `\{`, close: `\}`},
	}
	for _, p := range pairs {
		depth := 0
		openPos := -1
		for i := caretInLine - 1; i >= 0; i-- {
			if p.open == `\{"` {
				continue
			}
			if len(p.close) == 2 && i >= 1 && line[i-1:i+1] == p.close {
				depth++
				i--
				continue
			}
			if len(p.open) == 2 && i >= 1 && line[i-1:i+1] == p.open {
				if depth == 0 {
					openPos = i - 1
					break
				}
				depth--
				i--
				continue
			}
			if len(p.open) == 1 {
				if line[i] == p.close[0] && (i == 0 || line[i-1] != '\\') {
					depth++
					continue
				}
				if line[i] == p.open[0] && (i == 0 || line[i-1] != '\\') {
					if depth == 0 {
						openPos = i
						break
					}
					depth--
					continue
				}
			}
		}
		if openPos < 0 {
			continue
		}
		// Skip if already preceded by \left or \big / \Big / \bigg / \Bigg.
		beforeOpen := strings.TrimRightFunc(line[:openPos], unicode.IsSpace)
		if strings.HasSuffix(beforeOpen, `\left`) || strings.HasSuffix(beforeOpen, `\big`) ||
			strings.HasSuffix(beforeOpen, `\Big`) || strings.HasSuffix(beforeOpen, `\bigg`) || strings.HasSuffix(beforeOpen, `\Bigg`) {
			continue
		}
		// Find matching closer forward from openPos + len(p.open).
		depth = 0
		closePos := -1
		for i := openPos + len(p.open); i < len(line); i++ {
			if len(p.open) == 2 {
				if i+1 < len(line) && line[i:i+2] == p.open {
					depth++
					i++
					continue
				}
				if i+1 < len(line) && line[i:i+2] == p.close {
					if depth == 0 {
						closePos = i
						break
					}
					depth--
					i++
					continue
				}
			} else {
				if line[i] == '\\' {
					i++
					continue
				}
				if line[i] == p.open[0] {
					depth++
					continue
				}
				if line[i] == p.close[0] {
					if depth == 0 {
						closePos = i
						break
					}
					depth--
					continue
				}
			}
		}
		if closePos < 0 || closePos < caretInLine {
			continue
		}
		// Confirm a tall trigger actually sits inside this bracket pair.
		inside := line[openPos+len(p.open) : closePos]
		containsTrigger := false
		for _, trigger := range DefaultAutoEnlargeTriggers {
			if strings.Contains(inside, trigger) {
				containsTrigger = true
				break
			}
		}
		if !containsTrigger {
			continue
		}
		beforeClose := strings.TrimRightFunc(line[:closePos], unicode.IsSpace)
		if strings.HasSuffix(beforeClose, `\right`) {
			continue
		}
		return BracketEnlargement{
			OpenPos:     openPos,
			ClosePos:    closePos,
			LeftPrefix:  `\left`,
			RightPrefix: `\right`,
		}, true
	}
	return BracketEnlargement{}, false
}

// DefaultLatexSuitePreset returns a curated static snippet array compatible with
// Obsidian LaTeX Suite (Greek letters, calculus, linear algebra, arrows, sets,
// accents, fonts, delimiters, and block/inline environments).
func DefaultLatexSuitePreset() string {
	return `[
  // Math mode
  { trigger: "mk", replacement: "$$0$", options: "tA" },
  { trigger: "dm", replacement: "$$\n$0\n$$", options: "tAw" },

  // Environments — multiline in display math ($$), compact single-line in inline math ($)
  { trigger: "pmat", replacement: "\\begin{pmatrix}\n  $0\n\\end{pmatrix}", options: "MAw" },
  { trigger: "pmat", replacement: "\\begin{pmatrix} $0 \\end{pmatrix}", options: "nAw" },
  { trigger: "bmat", replacement: "\\begin{bmatrix}\n  $0\n\\end{bmatrix}", options: "MAw" },
  { trigger: "bmat", replacement: "\\begin{bmatrix} $0 \\end{bmatrix}", options: "nAw" },
  { trigger: "Bmat", replacement: "\\begin{Bmatrix}\n  $0\n\\end{Bmatrix}", options: "MAw" },
  { trigger: "Bmat", replacement: "\\begin{Bmatrix} $0 \\end{Bmatrix}", options: "nAw" },
  { trigger: "vmat", replacement: "\\begin{vmatrix}\n  $0\n\\end{vmatrix}", options: "MAw" },
  { trigger: "vmat", replacement: "\\begin{vmatrix} $0 \\end{vmatrix}", options: "nAw" },
  { trigger: "Vmat", replacement: "\\begin{Vmatrix}\n  $0\n\\end{Vmatrix}", options: "MAw" },
  { trigger: "Vmat", replacement: "\\begin{Vmatrix} $0 \\end{Vmatrix}", options: "nAw" },
  { trigger: "mat", replacement: "\\begin{matrix}\n  $0\n\\end{matrix}", options: "MAw" },
  { trigger: "mat", replacement: "\\begin{matrix} $0 \\end{matrix}", options: "nAw" },
  { trigger: "cases", replacement: "\\begin{cases}\n  $0 & $1 \\\\\\\\\n\\end{cases}", options: "MAw" },
  { trigger: "cases", replacement: "\\begin{cases} $0 & $1 \\end{cases}", options: "nAw" },
  { trigger: "align", replacement: "\\begin{aligned}\n  $0\n\\end{aligned}", options: "MAw" },
  { trigger: "align", replacement: "\\begin{aligned} $0 \\end{aligned}", options: "nAw" },
  { trigger: "ali", replacement: "\\begin{aligned}\n  $0\n\\end{aligned}", options: "Mw" },
  { trigger: "ali", replacement: "\\begin{aligned} $0 \\end{aligned}", options: "nw" },
  { trigger: "gather", replacement: "\\begin{gathered}\n  $0\n\\end{gathered}", options: "MAw" },
  { trigger: "gather", replacement: "\\begin{gathered} $0 \\end{gathered}", options: "nAw" },
  { trigger: "gat", replacement: "\\begin{gathered}\n  $0\n\\end{gathered}", options: "Mw" },
  { trigger: "gat", replacement: "\\begin{gathered} $0 \\end{gathered}", options: "nw" },
  { trigger: "split", replacement: "\\begin{split}\n  $0\n\\end{split}", options: "MAw" },
  { trigger: "split", replacement: "\\begin{split} $0 \\end{split}", options: "nAw" },
  { trigger: "beg", replacement: "\\begin{$0}\n  $1\n\\end{$0}", options: "MAw" },
  { trigger: "beg", replacement: "\\begin{$0} $1 \\end{$0}", options: "nAw" },

  // Greek letters
  { trigger: "@a", replacement: "\\alpha", options: "mA" },
  { trigger: "@b", replacement: "\\beta", options: "mA" },
  { trigger: "@c", replacement: "\\chi", options: "mA" },
  { trigger: "@d", replacement: "\\delta", options: "mA" },
  { trigger: "@D", replacement: "\\Delta", options: "mA" },
  { trigger: "@e", replacement: "\\varepsilon", options: "mA" },
  { trigger: "@f", replacement: "\\phi", options: "mA" },
  { trigger: "@F", replacement: "\\Phi", options: "mA" },
  { trigger: "@g", replacement: "\\gamma", options: "mA" },
  { trigger: "@G", replacement: "\\Gamma", options: "mA" },
  { trigger: "@i", replacement: "\\iota", options: "mA" },
  { trigger: "@k", replacement: "\\kappa", options: "mA" },
  { trigger: "@l", replacement: "\\lambda", options: "mA" },
  { trigger: "@L", replacement: "\\Lambda", options: "mA" },
  { trigger: "@m", replacement: "\\mu", options: "mA" },
  { trigger: "@n", replacement: "\\nu", options: "mA" },
  { trigger: "@o", replacement: "\\omega", options: "mA" },
  { trigger: "@O", replacement: "\\Omega", options: "mA" },
  { trigger: "@p", replacement: "\\pi", options: "mA" },
  { trigger: "@P", replacement: "\\Pi", options: "mA" },
  { trigger: "@r", replacement: "\\rho", options: "mA" },
  { trigger: "@s", replacement: "\\sigma", options: "mA" },
  { trigger: "@S", replacement: "\\Sigma", options: "mA" },
  { trigger: "@t", replacement: "\\theta", options: "mA" },
  { trigger: "@T", replacement: "\\Theta", options: "mA" },
  { trigger: "@u", replacement: "\\upsilon", options: "mA" },
  { trigger: "@U", replacement: "\\Upsilon", options: "mA" },
  { trigger: "@x", replacement: "\\xi", options: "mA" },
  { trigger: "@X", replacement: "\\Xi", options: "mA" },
  { trigger: "@y", replacement: "\\psi", options: "mA" },
  { trigger: "@Y", replacement: "\\Psi", options: "mA" },
  { trigger: "@z", replacement: "\\zeta", options: "mA" },

  // Powers, subscripts, fractions, roots
  { trigger: "sr", replacement: "^{2}", options: "mA" },
  { trigger: "cb", replacement: "^{3}", options: "mA" },
  { trigger: "rd", replacement: "^{$0}$1", options: "mA" },
  { trigger: "_", replacement: "_{$0}$1", options: "mA" },
  { trigger: "invs", replacement: "^{-1}", options: "mA" },
  { trigger: "conj", replacement: "^{*}", options: "mA" },
  { trigger: "dag", replacement: "^{\\dagger}", options: "mA" },
  { trigger: "sq", replacement: "\\sqrt{$0}$1", options: "mA" },
  { trigger: "ff", replacement: "\\frac{$0}{$1}", options: "mA" },
  { trigger: "ee", replacement: "e^{$0}$1", options: "mA" },
  { trigger: /([A-Za-z])(\d)/, replacement: "[[0]]_{[[1]]}", options: "rmA", priority: -1 },

  // Calculus & series
  { trigger: "dint", replacement: "\\int_{${0:a}}^{${1:b}} $2 \\,\\mathrm{d}${3:x}", options: "mAw" },
  { trigger: "oint", replacement: "\\oint_{$0} $1 \\,\\mathrm{d}$2", options: "mAw" },
  { trigger: "iint", replacement: "\\iint", options: "mAw" },
  { trigger: "iiint", replacement: "\\iiint", options: "mAw" },
  { trigger: "pdv", replacement: "\\frac{\\partial $0}{\\partial $1}", options: "mAw" },
  { trigger: "part", replacement: "\\partial", options: "mAw" },
  { trigger: "nab", replacement: "\\nabla", options: "mAw" },
  { trigger: "grad", replacement: "\\nabla", options: "mAw" },
  { trigger: "prod", replacement: "\\prod_{${0:i}=${1:1}}^{${2:n}} $3", options: "mAw" },
  { trigger: "int", replacement: "\\int $0 \\,\\mathrm{d}${1:x}", options: "mw" },
  { trigger: "dv", replacement: "\\frac{\\mathrm{d}$0}{\\mathrm{d}$1}", options: "mw" },
  { trigger: "sum", replacement: "\\sum_{${0:i}=${1:1}}^{${2:n}} $3", options: "mw" },
  { trigger: "lim", replacement: "\\lim_{${0:n} \\to ${1:\\infty}} $2", options: "mw" },

  // Accents & decorations (Tab prefix + auto postfix)
  { trigger: "hat", replacement: "\\hat{$0}$1", options: "mw" },
  { trigger: "bar", replacement: "\\bar{$0}$1", options: "mw" },
  { trigger: "vec", replacement: "\\vec{$0}$1", options: "mw" },
  { trigger: "tilde", replacement: "\\tilde{$0}$1", options: "mw" },
  { trigger: "dot", replacement: "\\dot{$0}$1", options: "mw" },
  { trigger: "ddot", replacement: "\\ddot{$0}$1", options: "mw" },
  { trigger: "ovl", replacement: "\\overline{$0}$1", options: "mw" },
  { trigger: "udl", replacement: "\\underline{$0}$1", options: "mw" },
  { trigger: "ubrace", replacement: "\\underbrace{$0}_{$1}", options: "mw" },
  { trigger: "obrace", replacement: "\\overbrace{$0}^{$1}", options: "mw" },
  { trigger: /([a-zA-Z])hat/, replacement: "\\hat{[[0]]}", options: "rmAw" },
  { trigger: /([a-zA-Z])bar/, replacement: "\\bar{[[0]]}", options: "rmAw" },
  { trigger: /([a-zA-Z])vec/, replacement: "\\vec{[[0]]}", options: "rmAw" },
  { trigger: /([a-zA-Z])tilde/, replacement: "\\tilde{[[0]]}", options: "rmAw" },
  { trigger: /([a-zA-Z])ddot/, replacement: "\\ddot{[[0]]}", options: "rmAw" },
  { trigger: /([a-ce-zA-Z])dot/, replacement: "\\dot{[[0]]}", options: "rmAw" },

  // Symbols, relations, logic & arrows
  { trigger: "ooo", replacement: "\\infty", options: "mA" },
  { trigger: "+-", replacement: "\\pm", options: "mA" },
  { trigger: "-+", replacement: "\\mp", options: "mA" },
  { trigger: "...", replacement: "\\dots", options: "mA" },
  { trigger: "cdots", replacement: "\\cdots", options: "mAw" },
  { trigger: "\\dot{c}s", replacement: "\\cdots", options: "mA" },
  { trigger: "vdots", replacement: "\\vdots", options: "mAw" },
  { trigger: "\\dot{v}s", replacement: "\\vdots", options: "mA" },
  { trigger: "ddots", replacement: "\\ddots", options: "mAw" },
  { trigger: "xx", replacement: "\\times", options: "mAw" },
  { trigger: "cc", replacement: "\\cdot", options: "mAw" },
  { trigger: "!=", replacement: "\\neq", options: "mA" },
  { trigger: ">=", replacement: "\\geq", options: "mA" },
  { trigger: "<=", replacement: "\\leq", options: "mA" },
  { trigger: "\\leq>", replacement: "\\iff", options: "mA" },
  { trigger: "<=>", replacement: "\\iff", options: "mA" },
  { trigger: "===", replacement: "\\equiv", options: "mA" },
  { trigger: "app", replacement: "\\approx", options: "mAw" },
  { trigger: "simeq", replacement: "\\simeq", options: "mAw" },
  { trigger: "cong", replacement: "\\cong", options: "mAw" },
  { trigger: "propto", replacement: "\\propto", options: "mAw" },
  { trigger: "perp", replacement: "\\perp", options: "mAw" },
  { trigger: "para", replacement: "\\parallel", options: "mAw" },
  { trigger: "ll", replacement: "\\ll", options: "mAw" },
  { trigger: "gg", replacement: "\\gg", options: "mAw" },
  { trigger: "->", replacement: "\\to", options: "mA" },
  { trigger: "|->", replacement: "\\mapsto", options: "mA" },
  { trigger: "=>", replacement: "\\implies", options: "mA" },
  { trigger: "<->", replacement: "\\leftrightarrow", options: "mA" },
  { trigger: "Ra", replacement: "\\Rightarrow", options: "mAw" },
  { trigger: "La", replacement: "\\Leftarrow", options: "mAw" },
  { trigger: "LRa", replacement: "\\Leftrightarrow", options: "mAw" },
  { trigger: "land", replacement: "\\land", options: "mAw" },
  { trigger: "lor", replacement: "\\lor", options: "mAw" },
  { trigger: "neg", replacement: "\\neg", options: "mAw" },

  // Sets, quantifiers & fonts
  { trigger: "inn", replacement: "\\in", options: "mAw" },
  { trigger: "notin", replacement: "\\notin", options: "mAw" },
  { trigger: "and", replacement: "\\cap", options: "mAw" },
  { trigger: "orr", replacement: "\\cup", options: "mAw" },
  { trigger: "eset", replacement: "\\emptyset", options: "mAw" },
  { trigger: "RR", replacement: "\\mathbb{R}", options: "mAw" },
  { trigger: "NN", replacement: "\\mathbb{N}", options: "mAw" },
  { trigger: "ZZ", replacement: "\\mathbb{Z}", options: "mAw" },
  { trigger: "QQ", replacement: "\\mathbb{Q}", options: "mAw" },
  { trigger: "CC", replacement: "\\mathbb{C}", options: "mAw" },
  { trigger: "PP", replacement: "\\mathbb{P}", options: "mAw" },
  { trigger: "EE", replacement: "\\exists", options: "mAw" },
  { trigger: "AA", replacement: "\\forall", options: "mAw" },
  { trigger: "OO", replacement: "\\emptyset", options: "mAw" },
  { trigger: "UU", replacement: "\\bigcup", options: "mAw" },
  { trigger: /([A-Z])bb/, replacement: "\\mathbb{[[0]]}", options: "rmAw" },
  { trigger: /([A-Z])cal/, replacement: "\\mathcal{[[0]]}", options: "rmAw" },
  { trigger: "in", replacement: "\\in", options: "mw" },
  { trigger: "sub", replacement: "\\subset", options: "mw" },
  { trigger: "sube", replacement: "\\subseteq", options: "mw" },
  { trigger: "sup", replacement: "\\supset", options: "mw" },
  { trigger: "supe", replacement: "\\supseteq", options: "mw" },
  { trigger: "cup", replacement: "\\cup", options: "mw" },
  { trigger: "cap", replacement: "\\cap", options: "mw" },
  { trigger: "bb", replacement: "\\mathbb{$0}$1", options: "mw" },
  { trigger: "cal", replacement: "\\mathcal{$0}$1", options: "mw" },
  { trigger: "frak", replacement: "\\mathfrak{$0}$1", options: "mw" },
  { trigger: "scr", replacement: "\\mathscr{$0}$1", options: "mw" },
  { trigger: "bf", replacement: "\\mathbf{$0}$1", options: "mw" },
  { trigger: "rm", replacement: "\\mathrm{$0}$1", options: "mw" },
  { trigger: "tt", replacement: "\\mathtt{$0}$1", options: "mw" },
  { trigger: "txt", replacement: "\\text{$0}$1", options: "mw" },

  // Auto-backslash Greek & trig
  { trigger: "([^\\\\])(${GREEK})", replacement: "[[0]]\\[[1]]", options: "rmA" },
  { trigger: /([^\\])(arcsin|sin|arccos|cos|arctan|tan|csc|sec|cot|exp|log|ln|det)/, replacement: "[[0]]\\[[1]]", options: "rmA" },

  // Delimiters
  { trigger: "lr(", replacement: "\\left( $0 \\right) $1", options: "mA" },
  { trigger: "lr[", replacement: "\\left[ $0 \\right] $1", options: "mA" },
  { trigger: "lr{", replacement: "\\left\\{ $0 \\right\\} $1", options: "mA" },
  { trigger: "lr|", replacement: "\\left| $0 \\right| $1", options: "mA" },
  { trigger: "avg", replacement: "\\langle $0 \\rangle $1", options: "mAw" },
  { trigger: "norm", replacement: "\\lVert $0 \\rVert $1", options: "mAw" },
  { trigger: "set", replacement: "\\{ $0 \\}$1", options: "mAw" },
  { trigger: "abs", replacement: "\\lvert $0 \\rvert $1", options: "mw" },
  { trigger: "ceil", replacement: "\\lceil $0 \\rceil $1", options: "mw" },
  { trigger: "floor", replacement: "\\lfloor $0 \\rfloor $1", options: "mw" },
]
`
}
