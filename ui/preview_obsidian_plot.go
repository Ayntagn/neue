package ui

import (
	"fmt"
	"html"
	"math"
	"strconv"
	"strings"
	"unicode"
)

type functionPlotSpec struct {
	title     string
	xLabel    string
	yLabel    string
	xMin      float64
	xMax      float64
	yMin      float64
	yMax      float64
	grid      bool
	functions []string
}

func parseFunctionPlotSpec(source string) functionPlotSpec {
	spec := functionPlotSpec{
		xMin: -10, xMax: 10, yMin: -10, yMax: 10, grid: true,
	}
	for raw := range strings.SplitSeq(source, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "---") {
			continue
		}
		if key, val, ok := strings.Cut(line, ":"); ok && !strings.Contains(key, "(") && !strings.Contains(key, "=") {
			k := strings.ToLower(strings.TrimSpace(key))
			v := strings.TrimSpace(val)
			switch k {
			case "title":
				spec.title = strings.Trim(v, `"'`)
			case "xlabel":
				spec.xLabel = strings.Trim(v, `"'`)
			case "ylabel":
				spec.yLabel = strings.Trim(v, `"'`)
			case "grid":
				spec.grid = strings.ToLower(v) != "false"
			case "bounds":
				nums := parseFloatList(v)
				if len(nums) == 4 && nums[0] < nums[1] && nums[2] < nums[3] {
					spec.xMin, spec.xMax, spec.yMin, spec.yMax = nums[0], nums[1], nums[2], nums[3]
				}
			case "fn", "f", "y":
				if expr := strings.Trim(v, `"'`); expr != "" {
					spec.functions = append(spec.functions, expr)
				}
			}
			continue
		}
		// Accept `f(x) = ...`, `g(x) = ...`, `y = ...`, or bare expression.
		expr := line
		if lhs, rhs, ok := strings.Cut(line, "="); ok {
			lhs = strings.TrimSpace(lhs)
			if lhs == "y" || strings.HasSuffix(lhs, "(x)") {
				expr = strings.TrimSpace(rhs)
			}
		}
		if expr != "" {
			spec.functions = append(spec.functions, expr)
		}
	}
	return spec
}

func parseFloatList(raw string) []float64 {
	cleaned := strings.Trim(strings.TrimSpace(raw), "[]()")
	var out []float64
	for part := range strings.SplitSeq(cleaned, ",") {
		if f, err := strconv.ParseFloat(strings.TrimSpace(part), 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			out = append(out, f)
		}
	}
	return out
}

func (m *previewMarkup) writeFunctionPlotBlock(source, anchor string) bool {
	spec := parseFunctionPlotSpec(source)
	if len(spec.functions) == 0 {
		return false
	}
	const (
		width  = 560.0
		height = 340.0
		padL   = 44.0
		padR   = 20.0
		padT   = 26.0
		padB   = 34.0
	)
	plotW := width - padL - padR
	plotH := height - padT - padB
	toX := func(x float64) float64 { return padL + (x-spec.xMin)/(spec.xMax-spec.xMin)*plotW }
	toY := func(y float64) float64 { return padT + (spec.yMax-y)/(spec.yMax-spec.yMin)*plotH }

	palette := []string{"#60a5fa", "#f87171", "#34d399", "#c084fc", "#fb923c", "#22d3ee"}
	dashes := []string{"", "7,4", "2,4", "10,3,2,3", "5,3", "8,2"}
	clipID := fmt.Sprintf("fp-clip-%d", m.out.Len())

	fmt.Fprintf(&m.out, `<figure class="obsidian-functionplot"%s>`, anchor)
	if spec.title != "" {
		fmt.Fprintf(&m.out, `<figcaption class="functionplot-title">%s</figcaption>`, html.EscapeString(spec.title))
	}
	fmt.Fprintf(&m.out, `<svg viewBox="0 0 %.0f %.0f" role="img" aria-label="%s">`,
		width, height, html.EscapeString(spec.title))
	fmt.Fprintf(&m.out, `<defs><clipPath id="%s"><rect x="%.1f" y="%.1f" width="%.1f" height="%.1f"/></clipPath></defs>`,
		clipID, padL, padT, plotW, plotH)
	fmt.Fprintf(&m.out, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" class="fp-bg"/>`, padL, padT, plotW, plotH)

	if spec.grid {
		xStep := niceGridStep((spec.xMax - spec.xMin) / 6)
		for gx := math.Ceil(spec.xMin/xStep) * xStep; gx <= spec.xMax+1e-9; gx += xStep {
			sx := toX(gx)
			fmt.Fprintf(&m.out, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="fp-grid"/>`, sx, padT, sx, padT+plotH)
			fmt.Fprintf(&m.out, `<text x="%.1f" y="%.1f" class="fp-tick" text-anchor="middle">%s</text>`, sx, padT+plotH+17, formatPlotTick(gx))
		}
		yStep := niceGridStep((spec.yMax - spec.yMin) / 5)
		for gy := math.Ceil(spec.yMin/yStep) * yStep; gy <= spec.yMax+1e-9; gy += yStep {
			sy := toY(gy)
			fmt.Fprintf(&m.out, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="fp-grid"/>`, padL, sy, padL+plotW, sy)
			fmt.Fprintf(&m.out, `<text x="%.1f" y="%.1f" class="fp-tick" text-anchor="end">%s</text>`, padL-7, sy+4.5, formatPlotTick(gy))
		}
	}
	if spec.xMin <= 0 && spec.xMax >= 0 {
		sx := toX(0)
		fmt.Fprintf(&m.out, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="fp-axis"/>`, sx, padT, sx, padT+plotH)
	}
	if spec.yMin <= 0 && spec.yMax >= 0 {
		sy := toY(0)
		fmt.Fprintf(&m.out, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" class="fp-axis"/>`, padL, sy, padL+plotW, sy)
	}
	if spec.xLabel != "" {
		fmt.Fprintf(&m.out, `<text x="%.1f" y="%.1f" class="fp-label" text-anchor="middle">%s</text>`, padL+plotW/2, height-4, html.EscapeString(spec.xLabel))
	}
	if spec.yLabel != "" {
		fmt.Fprintf(&m.out, `<text x="14" y="%.1f" class="fp-label" text-anchor="middle" transform="rotate(-90 14 %.1f)">%s</text>`, padT+plotH/2, padT+plotH/2, html.EscapeString(spec.yLabel))
	}

	const samples = 400
	ySpan := spec.yMax - spec.yMin
	fmt.Fprintf(&m.out, `<g clip-path="url(#%s)">`, clipID)
	for idx, expr := range spec.functions {
		color := palette[idx%len(palette)]
		dash := dashes[idx%len(dashes)]
		var path strings.Builder
		penDown := false
		prevY := 0.0
		for i := 0; i <= samples; i++ {
			x := spec.xMin + (spec.xMax-spec.xMin)*float64(i)/samples
			y, ok := evalMathExpr(expr, x)
			if !ok || math.IsNaN(y) || math.IsInf(y, 0) || y < spec.yMin-ySpan*2 || y > spec.yMax+ySpan*2 {
				penDown = false
				continue
			}
			// Break path across vertical asymptotes (e.g. tan(x), 1/x).
			if penDown && math.Abs(y-prevY) > ySpan*0.85 {
				penDown = false
			}
			sx, sy := toX(x), toY(y)
			if !penDown {
				fmt.Fprintf(&path, "M%.1f,%.1f", sx, sy)
				penDown = true
			} else {
				fmt.Fprintf(&path, "L%.1f,%.1f", sx, sy)
			}
			prevY = y
		}
		if path.Len() > 0 {
			dashAttr := ""
			if dash != "" {
				dashAttr = fmt.Sprintf(` stroke-dasharray="%s"`, dash)
			}
			fmt.Fprintf(&m.out, `<path d="%s" fill="none" stroke="%s" stroke-width="2.2" stroke-linejoin="round"%s/>`, path.String(), color, dashAttr)
		}
	}
	m.out.WriteString(`</g></svg><div class="functionplot-legend">`)
	for idx, expr := range spec.functions {
		color := palette[idx%len(palette)]
		dash := dashes[idx%len(dashes)]
		dashStyle := ""
		if dash != "" {
			dashStyle = fmt.Sprintf(` stroke-dasharray="%s"`, dash)
		}
		fmt.Fprintf(&m.out, `<span class="fp-legend-item"><svg width="18" height="8" aria-hidden="true"><line x1="0" y1="4" x2="18" y2="4" stroke="%s" stroke-width="2.2"%s/></svg><code>%s</code></span>`, color, dashStyle, html.EscapeString(expr))
	}
	m.out.WriteString(`</div></figure>`)
	return true
}

func niceGridStep(raw float64) float64 {
	if raw <= 0 || math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 1
	}
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	frac := raw / exp
	switch {
	case frac <= 1.5:
		return exp
	case frac <= 3.5:
		return 2 * exp
	case frac <= 7.5:
		return 5 * exp
	default:
		return 10 * exp
	}
}

func formatPlotTick(v float64) string {
	if math.Abs(v) < 1e-9 {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', 4, 64)
}

// Lightweight recursive-descent math evaluator for functionplot graphs.
type mathExprParser struct {
	s   string
	pos int
	x   float64
	ok  bool
}

func evalMathExpr(expr string, x float64) (float64, bool) {
	p := mathExprParser{s: expr, x: x, ok: true}
	v := p.parseAddSub()
	p.skipSpace()
	if !p.ok || p.pos != len(p.s) {
		return 0, false
	}
	return v, true
}

func (p *mathExprParser) skipSpace() {
	for p.pos < len(p.s) && unicode.IsSpace(rune(p.s[p.pos])) {
		p.pos++
	}
}

func (p *mathExprParser) parseAddSub() float64 {
	left := p.parseMulDiv()
	for p.ok {
		p.skipSpace()
		if p.pos >= len(p.s) {
			break
		}
		switch p.s[p.pos] {
		case '+':
			p.pos++
			left += p.parseMulDiv()
		case '-':
			p.pos++
			left -= p.parseMulDiv()
		default:
			return left
		}
	}
	return left
}

func (p *mathExprParser) parseMulDiv() float64 {
	left := p.parseUnary()
	for p.ok {
		p.skipSpace()
		if p.pos >= len(p.s) {
			break
		}
		ch := p.s[p.pos]
		switch ch {
		case '*':
			p.pos++
			left *= p.parseUnary()
		case '/':
			p.pos++
			left /= p.parseUnary()
		default:
			// Implicit multiplication: `2x`, `2(x+1)`, `(x+1)(x-1)`
			if ch == '(' || ch == 'x' || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				left *= p.parseUnary()
				continue
			}
			return left
		}
	}
	return left
}

func (p *mathExprParser) parseUnary() float64 {
	p.skipSpace()
	if p.pos < len(p.s) {
		if p.s[p.pos] == '+' {
			p.pos++
			return p.parseUnary()
		}
		if p.s[p.pos] == '-' {
			p.pos++
			return -p.parseUnary()
		}
	}
	return p.parsePower()
}

func (p *mathExprParser) parsePower() float64 {
	base := p.parsePrimary()
	p.skipSpace()
	if p.pos < len(p.s) && p.s[p.pos] == '^' {
		p.pos++
		exp := p.parseUnary()
		return math.Pow(base, exp)
	}
	return base
}

func (p *mathExprParser) parsePrimary() float64 {
	p.skipSpace()
	if p.pos >= len(p.s) {
		p.ok = false
		return 0
	}
	if p.s[p.pos] == '(' {
		p.pos++
		val := p.parseAddSub()
		p.skipSpace()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			p.ok = false
			return 0
		}
		p.pos++
		return val
	}
	if p.s[p.pos] == '.' || (p.s[p.pos] >= '0' && p.s[p.pos] <= '9') {
		start := p.pos
		for p.pos < len(p.s) && (p.s[p.pos] == '.' || (p.s[p.pos] >= '0' && p.s[p.pos] <= '9')) {
			p.pos++
		}
		v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
		if err != nil {
			p.ok = false
			return 0
		}
		return v
	}
	if (p.s[p.pos] >= 'a' && p.s[p.pos] <= 'z') || (p.s[p.pos] >= 'A' && p.s[p.pos] <= 'Z') {
		start := p.pos
		for p.pos < len(p.s) && ((p.s[p.pos] >= 'a' && p.s[p.pos] <= 'z') || (p.s[p.pos] >= 'A' && p.s[p.pos] <= 'Z')) {
			p.pos++
		}
		name := strings.ToLower(p.s[start:p.pos])
		switch name {
		case "x":
			return p.x
		case "pi":
			return math.Pi
		case "e":
			return math.E
		}
		p.skipSpace()
		if p.pos >= len(p.s) || p.s[p.pos] != '(' {
			p.ok = false
			return 0
		}
		p.pos++
		arg := p.parseAddSub()
		p.skipSpace()
		if p.pos >= len(p.s) || p.s[p.pos] != ')' {
			p.ok = false
			return 0
		}
		p.pos++
		switch name {
		case "sin":
			return math.Sin(arg)
		case "cos":
			return math.Cos(arg)
		case "tan":
			return math.Tan(arg)
		case "asin":
			return math.Asin(arg)
		case "acos":
			return math.Acos(arg)
		case "atan":
			return math.Atan(arg)
		case "sinh":
			return math.Sinh(arg)
		case "cosh":
			return math.Cosh(arg)
		case "tanh":
			return math.Tanh(arg)
		case "exp":
			return math.Exp(arg)
		case "ln":
			return math.Log(arg)
		case "log":
			return math.Log10(arg)
		case "sqrt":
			return math.Sqrt(arg)
		case "abs":
			return math.Abs(arg)
		case "floor":
			return math.Floor(arg)
		case "ceil":
			return math.Ceil(arg)
		}
	}
	p.ok = false
	return 0
}

const previewFunctionPlotCSS = `
  .obsidian-functionplot {
    margin: 1em 0; padding: 10px 12px; border-radius: 8px;
    background: var(--doc-code-background, rgba(127,127,127,.08));
    border: 1px solid color-mix(in srgb, currentColor 14%, transparent);
    text-align: center;
  }
  .obsidian-functionplot svg { max-width: 100%; height: auto; display: block; margin: 0 auto; }
  .obsidian-functionplot .fp-bg { fill: transparent; stroke: color-mix(in srgb, currentColor 18%, transparent); stroke-width: 1; }
  .obsidian-functionplot .fp-grid { stroke: color-mix(in srgb, currentColor 10%, transparent); stroke-width: 1; }
  .obsidian-functionplot .fp-axis { stroke: color-mix(in srgb, currentColor 45%, transparent); stroke-width: 1.4; }
  .obsidian-functionplot .fp-tick, .obsidian-functionplot .fp-label { fill: var(--doc-quote-text, GrayText); font-size: 13px; font-variant-numeric: tabular-nums; font-family: ui-sans-serif, system-ui, sans-serif; }
  .obsidian-functionplot .functionplot-title { font-weight: 600; font-size: .95em; margin-bottom: 4px; }
  .obsidian-functionplot .functionplot-legend { display: flex; flex-wrap: wrap; justify-content: center; gap: 10px; margin-top: 6px; font-size: .82em; }
  .obsidian-functionplot .fp-legend-item { display: inline-flex; align-items: center; gap: 5px; }
  .obsidian-functionplot .fp-swatch { width: 12px; height: 3px; border-radius: 2px; display: inline-block; }
`
