package mdshortcuts

import (
	"strings"
	"unicode"
)

// DefaultMatrixEnvs matches Obsidian LaTeX Suite's default matrix shortcut environments.
var DefaultMatrixEnvs = []string{
	"pmatrix", "cases", "align", "aligned", "gather", "bmatrix", "Bmatrix", "vmatrix", "Vmatrix", "array", "matrix",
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
// Obsidian LaTeX Suite (Greek letters, calculus, linear algebra, arrows, sets).
func DefaultLatexSuitePreset() string {
	return `[
  // Math mode
  { trigger: "mk", replacement: "$$0$", options: "tA" },
  { trigger: "dm", replacement: "$$\n$0\n$$", options: "tAw" },
  { trigger: "beg", replacement: "\\begin{$0}\n$1\n\\end{$0}", options: "mA" },

  // Greek letters
  { trigger: "@a", replacement: "\\alpha", options: "mA" },
  { trigger: "@b", replacement: "\\beta", options: "mA" },
  { trigger: "@g", replacement: "\\gamma", options: "mA" },
  { trigger: "@G", replacement: "\\Gamma", options: "mA" },
  { trigger: "@d", replacement: "\\delta", options: "mA" },
  { trigger: "@D", replacement: "\\Delta", options: "mA" },
  { trigger: "@e", replacement: "\\varepsilon", options: "mA" },
  { trigger: "@z", replacement: "\\zeta", options: "mA" },
  { trigger: "@t", replacement: "\\theta", options: "mA" },
  { trigger: "@T", replacement: "\\Theta", options: "mA" },
  { trigger: "@l", replacement: "\\lambda", options: "mA" },
  { trigger: "@L", replacement: "\\Lambda", options: "mA" },
  { trigger: "@r", replacement: "\\rho", options: "mA" },
  { trigger: "@s", replacement: "\\sigma", options: "mA" },
  { trigger: "@S", replacement: "\\Sigma", options: "mA" },
  { trigger: "@o", replacement: "\\omega", options: "mA" },
  { trigger: "@O", replacement: "\\Omega", options: "mA" },

  // Powers, subscripts, fractions, roots
  { trigger: "sr", replacement: "^{2}", options: "mA" },
  { trigger: "cb", replacement: "^{3}", options: "mA" },
  { trigger: "rd", replacement: "^{$0}$1", options: "mA" },
  { trigger: "_", replacement: "_{$0}$1", options: "mA" },
  { trigger: "invs", replacement: "^{-1}", options: "mA" },
  { trigger: "sq", replacement: "\\sqrt{$0}$1", options: "mA" },
  { trigger: "ff", replacement: "\\frac{$0}{$1}", options: "mA" },
  { trigger: "ee", replacement: "e^{$0}$1", options: "mA" },
  { trigger: /([A-Za-z])(\d)/, replacement: "[[0]]_{[[1]]}", options: "rmA", priority: -1 },

  // Symbols & arrows
  { trigger: "ooo", replacement: "\\infty", options: "mA" },
  { trigger: "sum", replacement: "\\sum", options: "mA" },
  { trigger: "prod", replacement: "\\prod", options: "mA" },
  { trigger: "lim", replacement: "\\lim_{$0} ", options: "mA" },
  { trigger: "+-", replacement: "\\pm", options: "mA" },
  { trigger: "-+", replacement: "\\mp", options: "mA" },
  { trigger: "...", replacement: "\\dots", options: "mA" },
  { trigger: "xx", replacement: "\\times", options: "mA" },
  { trigger: "cc", replacement: "\\cdot", options: "mA" },
  { trigger: "!=", replacement: "\\neq", options: "mA" },
  { trigger: ">=", replacement: "\\geq", options: "mA" },
  { trigger: "<=", replacement: "\\leq", options: "mA" },
  { trigger: "===", replacement: "\\equiv", options: "mA" },
  { trigger: "app", replacement: "\\approx", options: "mA" },
  { trigger: "->", replacement: "\\to", options: "mA" },
  { trigger: "=>", replacement: "\\implies", options: "mA" },
  { trigger: "<->", replacement: "\\leftrightarrow", options: "mA" },
  { trigger: "Ra", replacement: "\\Rightarrow", options: "mA" },
  { trigger: "La", replacement: "\\Leftarrow", options: "mA" },
  { trigger: "LRa", replacement: "\\Leftrightarrow", options: "mA" },

  // Sets & blackboard bold
  { trigger: "inn", replacement: "\\in", options: "mA" },
  { trigger: "notin", replacement: "\\not\\in", options: "mA" },
  { trigger: "and", replacement: "\\cap", options: "mA" },
  { trigger: "orr", replacement: "\\cup", options: "mA" },
  { trigger: "eset", replacement: "\\emptyset", options: "mA" },
  { trigger: "set", replacement: "\\{ $0 \\}$1", options: "mA" },
  { trigger: "RR", replacement: "\\mathbb{R}", options: "mA" },
  { trigger: "ZZ", replacement: "\\mathbb{Z}", options: "mA" },
  { trigger: "NN", replacement: "\\mathbb{N}", options: "mA" },
  { trigger: "CC", replacement: "\\mathbb{C}", options: "mA" },
  { trigger: /([A-Z])bb/, replacement: "\\mathbb{[[0]]}", options: "rmA" },
  { trigger: /([A-Z])cal/, replacement: "\\mathcal{[[0]]}", options: "rmA" },

  // Auto-backslash Greek & trig
  { trigger: "([^\\\\])(${GREEK})", replacement: "[[0]]\\[[1]]", options: "rmA" },
  { trigger: /([^\\])(arcsin|sin|arccos|cos|arctan|tan|csc|sec|cot|exp|log|ln|det)/, replacement: "[[0]]\\[[1]]", options: "rmA" },

  // Environments
  { trigger: "pmat", replacement: "\\begin{pmatrix}\n$0\n\\end{pmatrix}", options: "MA" },
  { trigger: "bmat", replacement: "\\begin{bmatrix}\n$0\n\\end{bmatrix}", options: "MA" },
  { trigger: "cases", replacement: "\\begin{cases}\n$0\n\\end{cases}", options: "mA" },
  { trigger: "ali", replacement: "\\begin{aligned}\n$0\n\\end{aligned}", options: "mA" },

  // Brackets & text
  { trigger: "txt", replacement: "\\text{$0}$1", options: "mA" },
  { trigger: "lr(", replacement: "\\left( $0 \\right) $1", options: "mA" },
  { trigger: "lr[", replacement: "\\left[ $0 \\right] $1", options: "mA" },
  { trigger: "lr{", replacement: "\\left\\{ $0 \\right\\} $1", options: "mA" },
  { trigger: "avg", replacement: "\\langle $0 \\rangle $1", options: "mA" },
  { trigger: "norm", replacement: "\\lVert $0 \\rVert $1", options: "mA" },
]
`
}
