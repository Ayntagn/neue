package code

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/markdown"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/ekesti/limn"
)

type page struct {
	t   *testing.T
	e   *engine.Engine
	now time.Time
}

// open is a page holding a code block in lang, its text written.
func open(t *testing.T, lang, text string) *page {
	t.Helper()
	prog, err := policy.Compile(policy.Manifest{Profile: profile.Profile,
		Enabled: []*policy.Policy{core.Policy, notation.Policy, markdown.Policy, Policy}, Strict: true,
		Resolve: []policy.Order{policy.Over(notation.Policy, Policy, vocab.IntentBreak)}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := profile.EmptyPage(1, 5, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	p := &page{t: t, e: engine.New(snap, prog, engine.Options{}), now: time.Unix(10, 0)}
	p.e.OpenView(1)
	for _, r := range "```" + lang {
		p.do(vocab.Type{Text: string(r)})
	}
	p.do(vocab.Break{})
	p.do(vocab.Paste{Text: text})
	return p
}

func (p *page) do(in vocab.Intent) {
	p.t.Helper()
	p.now = p.now.Add(time.Second)
	if _, err := p.e.Do(1, vocab.Input{Intent: in, At: p.now}); err != nil {
		p.t.Fatal(err)
	}
}

// classes reads the block as its runs: each run's text and the code
// group styling it, "word:keyword". A run ends at a line break, so a
// string over two lines is two runs.
func (p *page) classes() []string {
	p.t.Helper()
	block := p.e.Snapshot().Root().Slot(0).Child(0)
	pres := p.e.Present(1, []doc.ID{block.ID()})[0]
	var out []string
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind != present.TextRun {
			continue
		}
		for _, g := range it.Groups {
			if n, ok := strings.CutPrefix(g.String(), "code."); ok {
				out = append(out, it.Text+":"+n)
			}
		}
	}
	return out
}

func TestCodeIsColouredByItsLanguage(t *testing.T) {
	for _, tc := range []struct {
		lang, text string
		want       []string
	}{
		{"Go title=\"main.go\"", "return 1", []string{"return:keyword", "1:number"}},
		{"go", "`a\nb` // 注释", []string{"`a:string", "b`:string", "// 注释:comment"}},
		{"plain", "package main\nfunc main() { return }\n", nil},
		{"brainfuck", "package main\nfunc main() { return }\n", nil},
		{"", "package main\nfunc main() { return 1 }\n", []string{
			"package:keyword", "func:keyword", "main:func", "():punctuation",
			"{:punctuation", "return:keyword", "1:number", "}:punctuation",
		}},
		{"", "just a plain sentence without code markers.", nil},
		{"", "", nil},
	} {
		p := open(t, tc.lang, tc.text)
		if got := p.classes(); fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s %q:\n got  %q\n want %q", tc.lang, tc.text, got, tc.want)
		}
	}
}

func TestEveryTokenKindIsMapped(t *testing.T) {
	if tokenGroups[limn.Plain] != 0 {
		t.Fatalf("Plain mapped to %v, want 0", tokenGroups[limn.Plain])
	}
	for k := 1; k < limn.KindCount; k++ {
		if tokenGroups[k] == 0 {
			t.Errorf("limn.TokenKind %v is unmapped", k)
		}
	}
}

// TestColouringIsTheSameHoweverTheTextCameToBe edits a long block about
// its middle and checks that it reads the same as a fresh scan.
func TestColouringIsTheSameHoweverTheTextCameToBe(t *testing.T) {
	line := "x := \"a string\" /* c */ + 12 // tail\n"
	text := strings.Repeat(line, 40)
	edited := open(t, "go", text)
	mid := len(text) / 2
	edited.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: edited.e.Snapshot().Root().Slot(0).Child(0).ID()}, mid))})
	for _, r := range "/* opened" {
		edited.do(vocab.Type{Text: string(r)})
	}
	for range len("/* opened") {
		edited.do(vocab.Delete{Unit: vocab.ByGrapheme, Dir: vocab.Backward})
	}
	fresh := open(t, "go", text)
	if got, want := edited.classes(), fresh.classes(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("edited and back:\n%q\nfresh:\n%q", got, want)
	}
}

func (p *page) lineGroups() map[int]map[vocab.Group]bool {
	p.t.Helper()
	block := p.e.Snapshot().Root().Slot(0).Child(0)
	text := block.Slot(0).Content().Flat()
	pres := p.e.Present(1, []doc.ID{block.ID()})[0]
	out := map[int]map[vocab.Group]bool{}
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind != present.TextRun {
			continue
		}
		ln := 1 + strings.Count(text[:it.From], "\n")
		if out[ln] == nil {
			out[ln] = map[vocab.Group]bool{}
		}
		for _, g := range it.Groups {
			out[ln][g] = true
		}
	}
	return out
}

func (p *page) focusCommentRuns() []string {
	p.t.Helper()
	block := p.e.Snapshot().Root().Slot(0).Child(0)
	pres := p.e.Present(1, []doc.ID{block.ID()})[0]
	var out []string
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind != present.TextRun {
			continue
		}
		for _, g := range it.Groups {
			if g == profile.GroupCodeFocusComment {
				out = append(out, it.Text)
			}
		}
	}
	return out
}

func TestCodeFocusInlineCommentsAndMultiLineCount(t *testing.T) {
	// [!code focus] on line 2 only.
	p := open(t, "go", "line1()\nline2() // [!code focus]\nline3()")
	lg := p.lineGroups()
	if !lg[1][profile.GroupCodeUnfocused] || lg[1][profile.GroupCodeFocus] {
		t.Fatalf("line 1 groups = %v, want GroupCodeUnfocused", lg[1])
	}
	if !lg[2][profile.GroupCodeFocus] || lg[2][profile.GroupCodeUnfocused] {
		t.Fatalf("line 2 groups = %v, want GroupCodeFocus", lg[2])
	}
	if !lg[3][profile.GroupCodeUnfocused] || lg[3][profile.GroupCodeFocus] {
		t.Fatalf("line 3 groups = %v, want GroupCodeUnfocused", lg[3])
	}
	if got := strings.Join(p.focusCommentRuns(), ""); got != " // [!code focus]" {
		t.Fatalf("focus comment run = %q, want %q", got, " // [!code focus]")
	}

	// [!code focus:3] focuses line 2, 3, and 4 (this line + next 2).
	p2 := open(t, "go", "a := 1\nb := 2 // [!code focus:3]\nc := 3\nd := 4\ne := 5")
	lg2 := p2.lineGroups()
	for _, ln := range []int{1, 5} {
		if !lg2[ln][profile.GroupCodeUnfocused] || lg2[ln][profile.GroupCodeFocus] {
			t.Errorf("line %d: want unfocused, got %v", ln, lg2[ln])
		}
	}
	for _, ln := range []int{2, 3, 4} {
		if !lg2[ln][profile.GroupCodeFocus] || lg2[ln][profile.GroupCodeUnfocused] {
			t.Errorf("line %d: want focused, got %v", ln, lg2[ln])
		}
	}

	// Verify all supported comment styles (#, --, ;, /* */, <!-- -->) and string immunity.
	for _, tc := range []struct {
		name string
		line string
		want bool
	}{
		{"hash", "x = 1 # [!code focus]", true},
		{"sql dash", "SELECT 1 -- [!code focus:2]", true},
		{"asm semi", "mov eax, 1 ; [!code focus]", true},
		{"block comment", "color: red; /* [!code focus] */", true},
		{"html comment", "<div>hi</div> <!-- [!code focus:2] -->", true},
		{"string literal", `s := "// [!code focus]"`, false},
		{"zero count", "x := 1 // [!code focus:0]", false},
	} {
		cf := ParseCodeFocus("", tc.line)
		if cf.HasFocus != tc.want {
			t.Errorf("%s (%q): HasFocus = %v, want %v", tc.name, tc.line, cf.HasFocus, tc.want)
		}
	}
}

func TestCodeFocusFenceMetaAndHighlightMeta(t *testing.T) {
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = fmt.Sprintf("const x%d = %d;", i+1, i+1)
	}
	body := strings.Join(lines, "\n")

	// Canonical fence meta: zig focus=5-6,9
	p := open(t, "zig focus=5-6,9", body)
	lg := p.lineGroups()
	wantFocused := map[int]bool{5: true, 6: true, 9: true}
	for ln := 1; ln <= 10; ln++ {
		if wantFocused[ln] {
			if !lg[ln][profile.GroupCodeFocus] || lg[ln][profile.GroupCodeUnfocused] {
				t.Errorf("line %d: want GroupCodeFocus, got %v", ln, lg[ln])
			}
		} else {
			if !lg[ln][profile.GroupCodeUnfocused] || lg[ln][profile.GroupCodeFocus] {
				t.Errorf("line %d: want GroupCodeUnfocused, got %v", ln, lg[ln])
			}
		}
	}

	// VitePress/Shiki highlight meta: zig {2,4} emits GroupCodeHighlight with ZERO mist.
	for _, info := range []string{"zig {2,4}", "zig{2,4}"} {
		hp := open(t, info, body)
		hlg := hp.lineGroups()
		for ln := 1; ln <= 10; ln++ {
			if hlg[ln][profile.GroupCodeFocus] || hlg[ln][profile.GroupCodeUnfocused] {
				t.Errorf("%q line %d: highlight-only block must not emit mist groups: %v", info, ln, hlg[ln])
			}
			wantHi := ln == 2 || ln == 4
			if hlg[ln][profile.GroupCodeHighlight] != wantHi {
				t.Errorf("%q line %d: GroupCodeHighlight = %v, want %v", info, ln, hlg[ln][profile.GroupCodeHighlight], wantHi)
			}
		}
	}

	// Ordinary block with quoted title="focus=1" has zero mist and zero highlight.
	plain := open(t, `go title="focus=1 {2}"`, "a := 1\nb := 2")
	plg := plain.lineGroups()
	for ln := 1; ln <= 2; ln++ {
		if plg[ln][profile.GroupCodeFocus] || plg[ln][profile.GroupCodeUnfocused] || plg[ln][profile.GroupCodeHighlight] {
			t.Errorf("plain block line %d unexpectedly got focus/highlight group: %v", ln, plg[ln])
		}
	}
}

func TestToggleCodeFocusCommandAndInfoCompaction(t *testing.T) {
	lines := make([]string, 10)
	for i := range lines {
		lines[i] = fmt.Sprintf("const v%d = %d;", i+1, i+1)
	}
	body := strings.Join(lines, "\n")
	p := open(t, "zig", body)

	cmd, ok := p.e.Program().Command("code.toggleFocus")
	if !ok {
		t.Fatal("code.toggleFocus command not registered")
	}
	if cmd.Key != "primary+alt+l" {
		t.Fatalf("code.toggleFocus key = %q, want %q", cmd.Key, "primary+alt+l")
	}

	// Verify command is offered in SurfaceMenu inside code block.
	offered := false
	for _, g := range p.e.Offers(1, vocab.SurfaceMenu) {
		for _, o := range g.Offers {
			if o.Command == "code.toggleFocus" && o.Available {
				offered = true
			}
		}
	}
	if !offered {
		t.Fatal("code.toggleFocus should be offered in SurfaceMenu inside a code block")
	}

	codeID := p.e.Snapshot().Root().Slot(0).Child(0).ID()
	lineOffset := func(ln int) int {
		txt := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content().Flat()
		spans := splitLineSpans(txt)
		return spans[ln-1].start
	}
	info := func() string {
		return profile.CodeInfo(p.e.Snapshot().Root().Slot(0).Child(0))
	}

	// Toggle on lines 5, 6, and 9 -> compacts to "zig focus=5-6,9".
	for _, ln := range []int{5, 9, 6} {
		p.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: codeID}, lineOffset(ln)))})
		p.do(vocab.Command{ID: "code.toggleFocus"})
	}
	if got := info(); got != "zig focus=5-6,9" {
		t.Fatalf("after toggling 5,9,6: info = %q, want %q", got, "zig focus=5-6,9")
	}

	// Toggle line 5 off -> "zig focus=6,9".
	p.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: codeID}, lineOffset(5)))})
	p.do(profile.ToggleCodeFocus{})
	if got := info(); got != "zig focus=6,9" {
		t.Fatalf("after toggling 5 off: info = %q, want %q", got, "zig focus=6,9")
	}

	// Select lines 6..9 and toggle -> adds 7,8 -> "zig focus=6-9"; toggle again -> removes 6-9 -> "zig".
	p.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: codeID}, lineOffset(6)))})
	p.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: codeID}, lineOffset(9)+2)), Extend: true})
	p.do(profile.ToggleCodeFocus{})
	if got := info(); got != "zig focus=6-9" {
		t.Fatalf("after range toggle on 6..9: info = %q, want %q", got, "zig focus=6-9")
	}
	p.do(profile.ToggleCodeFocus{})
	if got := info(); got != "zig" {
		t.Fatalf("after range toggle off 6..9: info = %q, want %q", got, "zig")
	}

	// Toggling on a line with an inline [!code focus] comment removes that comment cleanly.
	pInline := open(t, "go", "a := 1\nb := 2 // [!code focus]\nc := 3")
	id2 := pInline.e.Snapshot().Root().Slot(0).Child(0).ID()
	spans2 := splitLineSpans(pInline.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content().Flat())
	pInline.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: id2}, spans2[1].start+2))})
	pInline.do(profile.ToggleCodeFocus{})
	gotText := pInline.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content().Flat()
	if gotText != "a := 1\nb := 2\nc := 3" {
		t.Fatalf("after toggling off inline focus comment: text = %q, want %q", gotText, "a := 1\nb := 2\nc := 3")
	}
	if gotInfo := profile.CodeInfo(pInline.e.Snapshot().Root().Slot(0).Child(0)); gotInfo != "go" {
		t.Fatalf("inline comment removal should leave info = %q, want %q", gotInfo, "go")
	}
}
