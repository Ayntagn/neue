package mdshortcuts

import "testing"

func TestSnippetVariablesAndVisualPlaceholder(t *testing.T) {
	const src = `[
		{trigger: "([^\\\\])(${GREEK})", replacement: "[[0]]\\[[1]]", options: "rmA"},
		{trigger: "nom", replacement: "\\left\\| ${0:${VISUAL}} \\right\\|", options: "mA"},
	]`
	rules, err := ParseSnippets(src)
	if err != nil {
		t.Fatalf("ParseSnippets failed: %v", err)
	}
	prog, err := Compile(rules)
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	got, ok := prog.Match(Input{Markdown: "$x + alph$", Start: 9, End: 9, Typed: "a"})
	if !ok || got.Template != ` \\alpha` {
		t.Fatalf("GREEK variable match = %+v (%t)", got, ok)
	}
	got, ok = prog.Match(Input{Markdown: "$no$", Start: 3, End: 3, Typed: "m"})
	if !ok || got.Template != `\\left\\| ${1} \\right\\|` {
		t.Fatalf("nom with ${0:${VISUAL}} = %+v (%t)", got, ok)
	}
}

func TestAutofraction(t *testing.T) {
	for _, tt := range []struct {
		before string
		want   string
		start  int
		ok     bool
	}{
		{`$x`, `\\frac{x}{${1}}${2}`, 1, true},
		{`$a + (x+1)`, `\\frac{x+1}{${1}}${2}`, 5, true},
		{`$\alpha_i`, `\\frac{\\alpha_i}{${1}}${2}`, 1, true},
		{`$2\pi`, `\\frac{2\\pi}{${1}}${2}`, 1, true},
		{`$x^{2`, "", 0, false},
		{`$\pu{m`, "", 0, false},
		{`$a + `, "", 0, false},
	} {
		exp, ok := Autofraction(0, tt.before)
		if ok != tt.ok || (ok && (exp.Start != tt.start || exp.Template != tt.want)) {
			t.Errorf("Autofraction(%q) = (%+v, %t), want start=%d tpl=%q ok=%t", tt.before, exp, ok, tt.start, tt.want, tt.ok)
		}
	}
}

func TestMatrixAndAutoEnlargeBrackets(t *testing.T) {
	before := "$$\n\\begin{bmatrix}\na"
	after := "\n\\end{bmatrix}\n$$"
	env, ok := InsideMatrixEnv(before, after)
	if !ok || env != "bmatrix" {
		t.Fatalf("InsideMatrixEnv = (%q, %t)", env, ok)
	}
	step, ok := MatrixExitStep(env, after)
	if !ok || after[:step] != "\n\\end{bmatrix}" {
		t.Fatalf("MatrixExitStep = (%d, %t)", step, ok)
	}

	line := `$(\frac{1}{2})$`
	enlarge, ok := FindAutoEnlargeBrackets(line, 9)
	if !ok || line[enlarge.OpenPos] != '(' || line[enlarge.ClosePos] != ')' {
		t.Fatalf("FindAutoEnlargeBrackets(%q) = (%+v, %t)", line, enlarge, ok)
	}
	already := `$\left(\frac{1}{2}\right)$`
	if _, ok := FindAutoEnlargeBrackets(already, 14); ok {
		t.Fatal("should not enlarge brackets already prefixed with \\left")
	}
}

func TestDefaultLatexSuitePresetCompiles(t *testing.T) {
	rules, err := ParseSnippets(DefaultLatexSuitePreset())
	if err != nil {
		t.Fatalf("DefaultLatexSuitePreset parse error: %v", err)
	}
	if len(rules) < 50 {
		t.Fatalf("expected rich preset, got %d rules", len(rules))
	}
	if _, err := Compile(rules); err != nil {
		t.Fatalf("DefaultLatexSuitePreset compile error: %v", err)
	}
}

func TestParseObsidianLatexSuiteDataSkipsJSFunctions(t *testing.T) {
	raw := `{
		"snippets": "[\n{trigger: \"@a\", replacement: \"\\\\alpha\", options: \"mA\"},\n{trigger: /iden(\\d)/, replacement: (m) => m[1], options: \"mA\"}\n]",
		"snippetVariables": "{\"${GREEK}\": \"alpha|beta\"}",
		"snippetsEnabled": true,
		"autofractionEnabled": true,
		"matrixShortcutsEnabled": true,
		"autoEnlargeBrackets": true
	}`
	cfg, skipped, err := ParseObsidianLatexSuiteData([]byte(raw))
	if err != nil {
		t.Fatalf("ParseObsidianLatexSuiteData failed: %v", err)
	}
	if len(cfg.Rules) != 1 || skipped != 1 || !cfg.Autofraction || !cfg.MatrixShortcuts || !cfg.AutoEnlargeBrackets {
		t.Fatalf("unexpected import result: cfg=%+v skipped=%d", cfg, skipped)
	}
}
