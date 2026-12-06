// spec: FEAT-001 / EV-MYGO-302 / Markdown Shortcuts
package mdshortcuts

import "testing"

func TestMatchesTypedMathAndTabTextInMarkdown(t *testing.T) {
	p, err := Compile([]Rule{
		{Trigger: "ff", Replacement: `\frac{${0:num}}{${1:den}}`, Scope: Math, Enabled: true, Automatic: true},
		{Trigger: "sr", Replacement: `^{2}`, Scope: Math, Enabled: true, Automatic: true},
		{Trigger: ";note", Replacement: "## ${0:Heading}", Scope: Text, Enabled: true},
		{Trigger: "off", Replacement: "not active", Scope: Text, Enabled: false, Automatic: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		before, typed, after string
		start, stops         int
		template             string
	}{
		{`$f`, `f`, `$`, 1, 2, `\\frac{${1:num}\}{${2:den}\}`},
		{`$`, `ff`, `$`, 1, 2, `\\frac{${1:num}\}{${2:den}\}`},
		{"$$\nf", `f`, "", 3, 2, `\\frac{${1:num}\}{${2:den}\}`},
		{"🙂 ;note", "", "", len("🙂 "), 1, "## ${1:Heading}"},
		{`$GOPATH/s`, `r`, "", 0, 0, ""},
		{`$GOPATH/s`, `r`, `/ 路径 $x$`, 0, 0, ""},
		{`$GOPATH/src/ 路径 $xs`, `r`, `$`, len(`$GOPATH/src/ 路径 $x`), 0, `^{2\}`},
		{`$f`, `f`, `\$`, 0, 0, ""},
		{`$f`, `f`, " `$`", 0, 0, ""},
		{`ff`, "", "", 0, 0, ""},
		{`f`, `f`, "", 0, 0, ""},
		{"```md\n$f", `f`, `$`, 0, 0, ""},
		{"`$f", `f`, "$`", 0, 0, ""},
		{`\$f`, `f`, `$`, 0, 0, ""},
		{`$;note`, "", "", 1, 1, "## ${1:Heading}"},
		{"$path `;note", "", "`", 0, 0, ""},
		{`of`, `f`, "", 0, 0, ""},
	} {
		got, ok := p.Match(Input{Markdown: tt.before + tt.after, Start: len(tt.before), End: len(tt.before), Typed: tt.typed})
		if ok != (tt.template != "") || got.Start != tt.start || got.Template != tt.template || got.TabStops != tt.stops {
			t.Errorf("%q typed %q before %q → %+v (match %t)", tt.before, tt.typed, tt.after, got, ok)
		}
	}
}

func TestRegexAndVisualCaptureStayLiteral(t *testing.T) {
	p, err := Compile([]Rule{
		{Trigger: `([[:alpha:]])(\d)`, Replacement: `[[0]]_{[[1]]}$0`, Enabled: true, Automatic: true, Regex: true},
		{Trigger: "U", Replacement: `\underbrace{${VISUAL}}_{${0:name}}`, Enabled: true, Automatic: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	got, ok := p.Match(Input{Typed: "β x2"})
	if !ok || got.Template != `β x_{2\}${1}` || got.Start != 0 || got.End != 0 {
		t.Fatalf("regex in committed text discarded earlier input: %+v", got)
	}
	got, ok = p.Match(Input{Markdown: `$5`, Start: 0, End: 2, Typed: "U"})
	if !ok || got.Template != `\\underbrace{\$5\}_{${1:name}\}` || got.End != 2 || got.TabStops != 1 {
		t.Fatalf("literal selection did not survive expansion: %+v", got)
	}
}

func TestFencedLatexBlocksAndForcedBlockMathMode(t *testing.T) {
	p, err := Compile([]Rule{
		{Trigger: "ff", Replacement: `\frac{$0}{$1}`, Scope: Math, Enabled: true, Automatic: true},
		{Trigger: "dm", Replacement: `\displaystyle `, Scope: BlockMath, Enabled: true, Automatic: true},
		{Trigger: "il", Replacement: `inline`, Scope: InlineMath, Enabled: true, Automatic: true},
		{Trigger: "tx", Replacement: `text`, Scope: Text, Enabled: true, Automatic: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name                 string
		before, typed, after string
		wantMatch            bool
	}{
		{"fenced latex math rule", "```latex\nf", "f", "\n```", true},
		{"fenced tex math rule", "```tex\nf", "f", "\n```", true},
		{"fenced math blockMath rule", "```math\nd", "m", "\n```", true},
		{"tilde latex fence", "~~~LaTeX\nf", "f", "\n~~~", true},
		{"fenced latex inside blockquote", "> ```latex\n> f", "f", "\n> ```", true},
		{"fenced latex rejects text rule", "```latex\nt", "x", "\n```", false},
		{"fenced latex rejects inlineMath rule", "```latex\ni", "l", "\n```", false},
		{"opening fence line is code mode", "```lat", "x", "", false},
		{"regular code fence stays code mode", "```go\nf", "f", "\n```", false},
		{"after closing latex fence returns to text", "```latex\nx\n```\nt", "x", "", true},
	} {
		got, ok := p.Match(Input{Markdown: tt.before + tt.after, Start: len(tt.before), End: len(tt.before), Typed: tt.typed})
		if ok != tt.wantMatch {
			t.Errorf("%s: got match=%t (%+v), want %t", tt.name, ok, got, tt.wantMatch)
		}
	}

	// Forced BlockMathMode for embedded WYSIWYG LaTeX block editors.
	got, ok := p.MatchChunks(ChunkInput{
		LineStart:     0,
		Start:         1,
		End:           1,
		LineBefore:    "f",
		Typed:         "f",
		UseForcedMode: true,
		ForcedMode:    BlockMathMode,
	})
	if !ok || got.Start != 0 || got.Template != `\\frac{${1}\}{${2}\}` {
		t.Fatalf("forced BlockMathMode match = %+v (ok=%t)", got, ok)
	}
	if _, ok := p.MatchChunks(ChunkInput{
		LineStart:     0,
		Start:         1,
		End:           1,
		LineBefore:    "t",
		Typed:         "x",
		UseForcedMode: true,
		ForcedMode:    BlockMathMode,
	}); ok {
		t.Fatal("forced BlockMathMode should not match Text scope")
	}
}
