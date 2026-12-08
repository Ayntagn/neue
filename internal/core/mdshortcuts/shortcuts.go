package mdshortcuts

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Scope string

const (
	Any        Scope = ""
	Text       Scope = "text"
	Math       Scope = "math"
	InlineMath Scope = "inlineMath"
	BlockMath  Scope = "blockMath"
)

type Rule struct {
	Trigger     string  `json:"trigger"`
	Replacement string  `json:"replacement"`
	Description string  `json:"description,omitempty"`
	Scope       Scope   `json:"scope,omitempty"`
	Priority    float64 `json:"priority,omitempty"`
	Enabled     bool    `json:"enabled"`
	Automatic   bool    `json:"automatic,omitempty"`
	Regex       bool    `json:"regex,omitempty"`
	WholeWord   bool    `json:"wholeWord,omitempty"`
}

// DefaultSnippetVariables mirrors Obsidian LaTeX Suite's built-in snippet variables.
var DefaultSnippetVariables = map[string]string{
	"${GREEK}":        "alpha|beta|gamma|Gamma|delta|Delta|epsilon|varepsilon|zeta|eta|theta|vartheta|Theta|iota|kappa|lambda|Lambda|mu|nu|xi|omicron|pi|rho|varrho|sigma|Sigma|tau|upsilon|Upsilon|phi|varphi|Phi|chi|psi|omega|Omega",
	"${SYMBOL}":       "parallel|perp|partial|nabla|hbar|ell|infty|oplus|ominus|otimes|oslash|square|star|dagger|vee|wedge|subseteq|subset|supseteq|supset|emptyset|exists|nexists|forall|implies|impliedby|iff|setminus|neg|lor|land|bigcup|bigcap|cdot|times|simeq|approx",
	"${MORE_SYMBOLS}": "leq|geq|neq|gg|ll|equiv|sim|propto|rightarrow|leftarrow|Rightarrow|Leftarrow|leftrightarrow|to|mapsto|cap|cup|in|sum|prod|exp|ln|log|det|dots|vdots|ddots|pm|mp|int|iint|iiint|oint",
}

type Config struct {
	Enabled             bool              `json:"enabled"`
	Rules               []Rule            `json:"rules,omitempty"`
	SnippetSource       string            `json:"snippets,omitempty"`
	Variables           map[string]string `json:"variables,omitempty"`
	Autofraction        bool              `json:"autofraction,omitempty"`
	MatrixShortcuts     bool              `json:"matrixShortcuts,omitempty"`
	AutoEnlargeBrackets bool              `json:"autoEnlargeBrackets,omitempty"`

	cached     *Program
	cachedVars map[string]string
}

// Program caches compiled rules per preferences value. Settings editing and
// document input use it on the UI thread.
func (c *Config) Program() (*Program, error) {
	if c.cached != nil && slices.Equal(c.Rules, c.cached.source) && mapsEqual(c.Variables, c.cachedVars) {
		return c.cached, nil
	}
	var err error
	c.cached, err = CompileWithVariables(c.Rules, c.Variables)
	if err == nil {
		if len(c.Variables) > 0 {
			c.cachedVars = make(map[string]string, len(c.Variables))
			for k, v := range c.Variables {
				c.cachedVars[k] = v
			}
		} else {
			c.cachedVars = nil
		}
	}
	return c.cached, err
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}

type Program struct {
	source            []Rule
	rules             []compiledRule
	autoLiteralByLast [256][]int
	autoRegex         []int
	manualRules       []int
	visualByTrigger   map[string][]int
}

type compiledRule struct {
	Rule
	order   int
	pattern *regexp.Regexp
	parts   []part
	visual  bool
	stops   int
}

// Compile validates a batch before Settings accepts it, expanding built-in
// LaTeX Suite snippet variables (${GREEK}, ${SYMBOL}, ${MORE_SYMBOLS}).
func Compile(rules []Rule) (*Program, error) {
	return CompileWithVariables(rules, nil)
}

// CompileWithVariables validates and compiles rules using built-in snippet
// variables merged with any user-defined overrides.
func CompileWithVariables(rules []Rule, vars map[string]string) (*Program, error) {
	p := &Program{source: slices.Clone(rules)}
	for i, rule := range rules {
		compiled, err := compileRuleWithVars(rule, vars)
		if err != nil {
			return nil, fmt.Errorf("rule %d: %w", i+1, err)
		}
		if compiled.Enabled {
			idx := len(p.rules)
			compiled.order = idx
			p.rules = append(p.rules, compiled)
			switch {
			case compiled.visual:
				if p.visualByTrigger == nil {
					p.visualByTrigger = make(map[string][]int)
				}
				p.visualByTrigger[compiled.Trigger] = append(p.visualByTrigger[compiled.Trigger], idx)
			case !compiled.Automatic:
				p.manualRules = append(p.manualRules, idx)
			case compiled.pattern != nil:
				p.autoRegex = append(p.autoRegex, idx)
			default:
				last := compiled.Trigger[len(compiled.Trigger)-1]
				p.autoLiteralByLast[last] = append(p.autoLiteralByLast[last], idx)
			}
		}
	}
	return p, nil
}

func expandTriggerVariables(trigger string, vars map[string]string) string {
	if !strings.Contains(trigger, "${") {
		return trigger
	}
	out := trigger
	for k, v := range vars {
		out = strings.ReplaceAll(out, k, v)
	}
	for k, v := range DefaultSnippetVariables {
		if _, overridden := vars[k]; !overridden {
			out = strings.ReplaceAll(out, k, v)
		}
	}
	return out
}

func compileRule(rule Rule) (compiledRule, error) {
	return compileRuleWithVars(rule, nil)
}

func compileRuleWithVars(rule Rule, vars map[string]string) (compiledRule, error) {
	c := compiledRule{Rule: rule}
	if strings.TrimSpace(rule.Trigger) == "" || strings.ContainsAny(rule.Trigger, "\r\n") || !utf8.ValidString(rule.Trigger) {
		return c, errors.New("enter a non-blank trigger on one line")
	}
	switch rule.Scope {
	case Any, Text, Math, InlineMath, BlockMath:
	default:
		return c, fmt.Errorf("unsupported scope %q", rule.Scope)
	}
	if !utf8.ValidString(rule.Replacement) {
		return c, errors.New("the replacement must be valid UTF-8")
	}
	groups := 0
	if rule.Regex {
		var err error
		expandedTrigger := expandTriggerVariables(rule.Trigger, vars)
		c.pattern, err = regexp.Compile("(?:" + expandedTrigger + ")\\z")
		if err != nil {
			return c, fmt.Errorf("invalid regular expression: %w", err)
		}
		groups = c.pattern.NumSubexp()
		if c.pattern.MatchString("") {
			return c, errors.New("a trigger must match at least one character")
		}
	}
	var err error
	c.parts, c.visual, c.stops, err = parseReplacement(rule.Replacement, rule.Regex, groups)
	if err != nil {
		return c, err
	}
	if c.visual && (rule.Regex || !rule.Automatic || utf8.RuneCountInString(rule.Trigger) != 1) {
		return c, errors.New("a ${VISUAL} rule needs one literal automatic trigger character")
	}
	return c, nil
}

type Input struct {
	Markdown   string
	Start, End int // UTF-8 byte offsets of the current selection
	Typed      string
}

// ChunkInput provides line-local slices and a chunk streamer for prefix text
// so matching avoids flattening a piece-table buffer on every keystroke.
type ChunkInput struct {
	LineStart     int
	Start, End    int // UTF-8 byte offsets of the current selection
	LineBefore    string
	Selection     string
	LineAfter     string
	Typed         string
	Chunks        func(start, end int, yield func(string) bool)
	UseForcedMode bool
	ForcedMode    Mode
}

type Expansion struct {
	Start, End int
	Template   string // TextMate syntax, with numbered stops in traversal order
	TabStops   int    // unique user stops before TextMate's final exit
}

// Match prefers higher priority, then the longest enabled suffix. The first
// saved rule wins ties. Typed is empty only for an explicit Tab request.
func (p *Program) Match(in Input) (Expansion, bool) {
	if p == nil || len(p.rules) == 0 || in.Start < 0 || in.Start > in.End || in.End > len(in.Markdown) {
		return Expansion{}, false
	}
	if !utf8Boundary(in.Markdown, in.Start) || !utf8Boundary(in.Markdown, in.End) || strings.ContainsAny(in.Typed, "\r\n") {
		return Expansion{}, false
	}
	before := in.Markdown[:in.Start]
	lineStart := strings.LastIndexByte(before, '\n') + 1
	after := in.Markdown[in.End:]
	lineAfter, _, _ := strings.Cut(after, "\n")
	return p.matchCore(ChunkInput{
		LineStart:  lineStart,
		Start:      in.Start,
		End:        in.End,
		LineBefore: before[lineStart:],
		Selection:  in.Markdown[in.Start:in.End],
		LineAfter:  lineAfter,
		Typed:      in.Typed,
	}, before[:lineStart])
}

// MatchChunks matches rules without flattening the full document string.
func (p *Program) MatchChunks(in ChunkInput) (Expansion, bool) {
	if p == nil || len(p.rules) == 0 || in.LineStart < 0 || in.Start < in.LineStart || in.Start > in.End {
		return Expansion{}, false
	}
	if strings.ContainsAny(in.Typed, "\r\n") {
		return Expansion{}, false
	}
	return p.matchCore(in, "")
}

func (p *Program) matchCore(in ChunkInput, flatPrior string) (Expansion, bool) {
	line := in.LineBefore + in.Typed
	selected := in.Selection != ""
	var prior modeScanner
	priorReady := false
	ensurePrior := func() modeScanner {
		if !priorReady {
			priorReady = true
			if flatPrior != "" {
				rem := flatPrior
				for rem != "" {
					l, rest, _ := strings.Cut(rem, "\n")
					rem = rest
					prior.scanPriorLine(l)
				}
			} else if in.LineStart > 0 && in.Chunks != nil {
				var carry string
				in.Chunks(0, in.LineStart, func(chunk string) bool {
					for chunk != "" {
						nl := strings.IndexByte(chunk, '\n')
						if nl < 0 {
							carry += chunk
							return true
						}
						if carry != "" {
							prior.scanPriorLine(carry + chunk[:nl])
							carry = ""
						} else {
							prior.scanPriorLine(chunk[:nl])
						}
						chunk = chunk[nl+1:]
					}
					return true
				})
				if carry != "" {
					prior.scanPriorLine(carry)
				}
			}
		}
		return prior
	}

	best := -1
	bestPriority := 0.0
	bestOrder := 0
	var result Expansion

	consider := func(indices []int) {
		for _, idx := range indices {
			rule := p.rules[idx]
			start := in.Start
			var groups []string
			if rule.visual {
				if rule.Trigger != in.Typed {
					continue
				}
			} else {
				pos, matched := matchSuffix(rule, line)
				if pos < 0 || pos == len(line) {
					continue
				}
				start, groups = in.LineStart+pos, matched
			}
			length := in.Start + len(in.Typed) - start
			if best >= 0 {
				if rule.Priority < bestPriority {
					continue
				}
				if rule.Priority == bestPriority {
					if length < best || (length == best && rule.order > bestOrder) {
						continue
					}
				}
			}
			linePrefixLen := min(start-in.LineStart, len(in.LineBefore))
			linePrefix := in.LineBefore[:linePrefixLen]
			var retained string
			if start > in.Start {
				retained = in.Typed[:start-in.Start]
				linePrefix += retained
			}
			contents := line[start-in.LineStart:]
			if rule.visual {
				contents = in.Selection
			}
			if rule.WholeWord && !atWordEdges(linePrefix, in.LineAfter) {
				continue
			}
			var mode Mode
			if in.UseForcedMode {
				mode = in.ForcedMode
			} else {
				scanner := ensurePrior()
				mode = scanner.scanCurrentLine(linePrefix, contents, in.LineAfter)
			}
			if !rule.Scope.allows(mode) {
				continue
			}
			if rule.WholeWord && (mode == InlineMathMode || mode == BlockMathMode) && precededByBackslash(linePrefix) {
				continue
			}
			result = Expansion{
				Start: min(start, in.Start), End: in.End,
				Template: escapeTemplate.Replace(retained) + renderReplacement(rule.parts, in.Selection, groups),
				TabStops: rule.stops,
			}
			best, bestPriority, bestOrder = length, rule.Priority, rule.order
		}
	}

	switch {
	case selected:
		if in.Typed != "" {
			consider(p.visualByTrigger[in.Typed])
		}
	case in.Typed == "":
		consider(p.manualRules)
	default:
		if len(line) > 0 {
			consider(p.autoLiteralByLast[line[len(line)-1]])
		}
		consider(p.autoRegex)
	}
	return result, best >= 0
}

func matchSuffix(rule compiledRule, line string) (int, []string) {
	if rule.pattern == nil {
		if strings.HasSuffix(line, rule.Trigger) {
			return len(line) - len(rule.Trigger), nil
		}
		return -1, nil
	}
	pairs := rule.pattern.FindStringSubmatchIndex(line)
	if pairs == nil {
		return -1, nil
	}
	groups := make([]string, len(pairs)/2-1)
	for i := range groups {
		if start, end := pairs[2*i+2], pairs[2*i+3]; start >= 0 {
			groups[i] = line[start:end]
		}
	}
	return pairs[0], groups
}

func atWordEdges(before, after string) bool {
	prev, _ := utf8.DecodeLastRuneInString(before)
	next, _ := utf8.DecodeRuneInString(after)
	word := func(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) }
	return !word(prev) && !word(next)
}

// precededByBackslash reports whether s ends with an odd number of backslashes
// (i.e. a LaTeX command prefix like `\prod` rather than a `\\` line break).
func precededByBackslash(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func utf8Boundary(text string, offset int) bool {
	return offset == len(text) || utf8.RuneStart(text[offset])
}
