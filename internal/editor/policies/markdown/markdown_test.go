package markdown

import (
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/lists"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/pairs"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

type page struct {
	t   *testing.T
	e   *engine.Engine
	now time.Time
}

func open(t *testing.T) *page {
	t.Helper()
	prog, err := policy.Compile(policy.Manifest{Profile: profile.Profile,
		Enabled: []*policy.Policy{core.Policy, notation.Policy, pairs.Policy, Policy, lists.Policy, navigation.Policy},
		Strict:  true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := profile.EmptyPage(1, 5, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(snap, prog, engine.Options{Trace: true})
	e.OpenView(1)
	return &page{t: t, e: e, now: time.Unix(10, 0)}
}

func (p *page) do(in vocab.Intent) {
	p.t.Helper()
	p.now = p.now.Add(time.Second)
	if _, err := p.e.Do(1, vocab.Input{Intent: in, At: p.now}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *page) typeText(s string) {
	p.t.Helper()
	for _, r := range s {
		p.do(vocab.Type{Text: string(r)})
	}
}

func outline(n *doc.Node) string {
	var b strings.Builder
	var walk func(*doc.Node)
	walk = func(n *doc.Node) {
		b.WriteString(profile.Schema().KindName(n.Kind()))
		b.WriteByte('(')
		for i, s := range n.Slots() {
			if i > 0 {
				b.WriteByte('|')
			}
			if s.IsInline() {
				s.Content().Each(func(_ int, it doc.Item) bool {
					if it.Node != nil {
						walk(it.Node)
					} else {
						b.WriteString(it.Text)
					}
					return true
				})
				continue
			}
			for j, c := range s.Children() {
				if j > 0 {
					b.WriteByte(' ')
				}
				walk(c)
			}
		}
		b.WriteByte(')')
	}
	walk(n)
	return b.String()
}

func (p *page) want(s string) {
	p.t.Helper()
	if got := outline(p.e.Snapshot().Root()); got != s {
		p.t.Fatalf("got  %s\nwant %s", got, s)
	}
}

func TestTypedListJoinsTheListBeforeIt(t *testing.T) {
	p := open(t)
	p.typeText("- one")
	p.do(vocab.Break{})
	p.do(vocab.Break{})
	p.typeText("- two")
	p.want("page(list(item(one|) item(two|)))")
}

func TestTypedListJoinsTheListAfterIt(t *testing.T) {
	p := open(t)
	p.typeText("one")
	p.do(vocab.Break{})
	p.typeText("- two")
	p.do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Backward})
	p.typeText("- ")
	p.want("page(list(item(one|) item(two|)))")
}

func TestTypedListKeepsADifferentStyleApart(t *testing.T) {
	p := open(t)
	p.typeText("- one")
	p.do(vocab.Break{})
	p.do(vocab.Break{})
	p.typeText("1. two")
	p.want("page(list(item(one|)) list(item(two|)))")
}

func TestTypedTaskMarkersBecomeItemState(t *testing.T) {
	for _, tc := range []struct {
		typed string
		want  profile.Task
	}{
		{"- [ ] ", profile.TaskOpen},
		{"- [x] ", profile.TaskDone},
		{"- [X] ", profile.TaskDone},
	} {
		p := open(t)
		p.typeText(tc.typed)
		item := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Child(0)
		if item.Kind() != profile.Item || profile.TaskOf(item) != tc.want {
			t.Fatalf("%q made %v with task %v, want %v", tc.typed, item.Kind(), profile.TaskOf(item), tc.want)
		}
		if got := item.Slot(0).Content().Text(); got != "" {
			t.Fatalf("%q left text %q in the item head", tc.typed, got)
		}
	}
}

func TestATaskContinuesAsAnOpenTask(t *testing.T) {
	p := open(t)
	p.typeText("- [x] done")
	p.do(vocab.Break{})
	items := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Children()
	if len(items) != 2 {
		t.Fatalf("continuation made %d items, want 2", len(items))
	}
	if got := profile.TaskOf(items[1]); got != profile.TaskOpen {
		t.Fatalf("continuation task %v, want open", got)
	}
}

func TestAnInputMethodCommitOpensAMark(t *testing.T) {
	p := open(t)
	p.typeText("*")
	// A commit from an input method arrives as one Type of its whole text.
	p.do(vocab.Type{Text: "你好"})
	content := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	if got := content.Text(); got != "你好" {
		t.Fatalf("text = %q, want the commit without its delimiter", got)
	}
	if ms := content.MarksAt(1); ms == nil || !ms.Has(profile.Emphasis) {
		t.Fatal("the commit is not emphasised")
	}
}

// Text written without spaces between words, as CJK is, opens a mark
// typed right after it, as after a space: what follows is marked as it is
// typed, before its closer. A Latin word and an underscore still hug.
func TestAMarkOpensRightAfterCJK(t *testing.T) {
	for _, tc := range []struct {
		typed, want string
		mark        doc.MarkKind
	}{
		{"放*内", "放内", profile.Emphasis},
		{"放**内", "放内", profile.Strong},
		{"放~~内", "放内", profile.Strike},
		{"放~内", "放~内", 0},
		{"日本*語", "日本語", profile.Emphasis},
		{"word*em", "word*em", 0},
		{"放_内", "放_内", 0},
	} {
		t.Run(tc.typed, func(t *testing.T) {
			p := open(t)
			for _, r := range tc.typed {
				p.do(vocab.Type{Text: string(r)})
			}
			content := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
			if got := content.Text(); got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
			ms := content.MarksAt(len(tc.want) - 1)
			if tc.mark != 0 && (ms == nil || !ms.Has(tc.mark)) {
				t.Fatalf("the last character is not marked %v", tc.mark)
			}
		})
	}
}

func TestMidLineInlineMarkupOpensAndCloses(t *testing.T) {
	left := vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}
	for _, tc := range []struct {
		name      string
		setup     string
		back      int
		typed     string
		wantPlain string
		wantMark  doc.MarkKind
	}{
		{"emphasis before space", "hello  world", 6, "*mid*", "hello mid world", profile.Emphasis},
		{"strong before space", "hello  world", 6, "**mid**", "hello mid world", profile.Strong},
		{"code before space", "hello  world", 6, "`mid`", "hello mid world", profile.CodeMark},
		{"strike before space", "hello  world", 6, "~~mid~~", "hello mid world", profile.Strike},
		{"emphasis inside parens", "hello  world", 6, "(*mid*", "hello (mid) world", profile.Emphasis},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := open(t)
			p.typeText(tc.setup)
			for range tc.back {
				p.do(left)
			}
			p.typeText(tc.typed)
			slot := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
			if got := slot.Text(); got != tc.wantPlain {
				t.Fatalf("text = %q, want %q", got, tc.wantPlain)
			}
			midAt := strings.Index(tc.wantPlain, "mid")
			if ms := slot.MarksAt(midAt + 1); ms == nil || !ms.Has(tc.wantMark) {
				t.Fatalf("marks at mid = %v, want %v", ms, tc.wantMark)
			}
		})
	}
}

func TestMidLineLiteralDelimitersStayLiteral(t *testing.T) {
	left := vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}
	p := open(t)
	p.typeText("hello world")
	for range len("world") {
		p.do(left)
	}
	p.typeText("*a")
	p.want("page(paragraph(hello *aworld))")

	p = open(t)
	p.typeText("2 * 3 4*")
	p.want("page(paragraph(2 * 3 4*))")
}

func TestDoubleTildeStrikethrough(t *testing.T) {
	// Typing ~~text~~ marks text with Strike and stops the mark after closing.
	p := open(t)
	p.typeText("~~gone~~ after")
	content := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	if got := content.Text(); got != "gone after" {
		t.Fatalf("text = %q, want %q", got, "gone after")
	}
	if ms := content.MarksAt(1); ms == nil || !ms.Has(profile.Strike) {
		t.Fatalf("marks at gone = %v, want Strike", ms)
	}
	if ms := content.MarksAt(6); ms != nil && ms.Has(profile.Strike) {
		t.Fatalf("marks after closing = %v, want no Strike", ms)
	}

	// Prepending ~~ before existing text and typing ~~ after closes via half-closer.
	p = open(t)
	p.typeText("word")
	left := vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}
	for range len("word") {
		p.do(left)
	}
	p.typeText("~~")
	p.do(vocab.Move{Unit: vocab.ToPageEdge, Dir: vocab.Forward})
	p.typeText("~~")
	content = p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	if got := content.Text(); got != "word" {
		t.Fatalf("wrapped text = %q, want %q", got, "word")
	}
	if ms := content.MarksAt(1); ms == nil || !ms.Has(profile.Strike) {
		t.Fatalf("wrapped marks = %v, want Strike", ms)
	}

	// Single-tilde prose stays literal with no Strike mark.
	for _, literal := range []string{"~100", "~word~", "~/path"} {
		p = open(t)
		p.typeText(literal)
		content = p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
		if got := content.Text(); got != literal {
			t.Fatalf("literal text = %q, want %q", got, literal)
		}
		if ms := content.MarksAt(2); ms != nil && ms.Has(profile.Strike) {
			t.Fatalf("marks for %q = %v, want no Strike", literal, ms)
		}
	}
}

func TestTypingInsideEmptyBalancedDelimitersOpensMark(t *testing.T) {
	left := vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward}
	for _, tc := range []struct {
		delims string
		back   int
		typed  string
		want   string
		mark   doc.MarkKind
	}{
		{"****", 2, "bold", "bold", profile.Strong},
		{"____", 2, "bold", "bold", profile.Strong},
		{"a ~~~~", 2, "gone", "a gone", profile.Strike},
		{"``", 1, "code", "code", profile.CodeMark},
		{"**", 1, "em", "em", profile.Emphasis},
		{"__", 1, "em", "em", profile.Emphasis},
		{"**", 0, "bold", "bold", profile.Strong},
		{"~~", 1, "x", "~x~", 0},
	} {
		t.Run(tc.delims+"/"+tc.typed, func(t *testing.T) {
			p := open(t)
			p.typeText(tc.delims)
			for range tc.back {
				p.do(left)
			}
			p.typeText(tc.typed)
			content := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
			if got := content.Text(); got != tc.want {
				t.Fatalf("text = %q, want %q", got, tc.want)
			}
			at := strings.Index(tc.want, tc.typed) + 1
			ms := content.MarksAt(at)
			has := ms != nil && ms.Has(tc.mark)
			if tc.mark != 0 && !has {
				t.Fatalf("marks = %v, want %v", ms, tc.mark)
			}
			if tc.mark == 0 && ms != nil && (ms.Has(profile.Strike) || ms.Has(profile.Strong) || ms.Has(profile.Emphasis) || ms.Has(profile.CodeMark)) {
				t.Fatalf("unexpected mark %v for literal text", ms)
			}
		})
	}

	// IME commit inside an empty balanced delimiter pair between CJK text.
	p := open(t)
	p.typeText("这是****测试")
	for range 4 {
		p.do(left)
	}
	p.do(vocab.Type{Text: "加粗"})
	content := p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
	if got := content.Text(); got != "这是加粗测试" {
		t.Fatalf("IME text = %q, want %q", got, "这是加粗测试")
	}
	if ms := content.MarksAt(len("这是") + 1); ms == nil || !ms.Has(profile.Strong) {
		t.Fatalf("IME marks at 加粗 = %v, want Strong", ms)
	}
	if ms := content.MarksAt(1); ms != nil && ms.Has(profile.Strong) {
		t.Fatalf("surrounding CJK got marked: %v", ms)
	}

	// Code fences and horizontal rules remain intact.
	p = open(t)
	p.typeText("```")
	p.do(vocab.Break{})
	p.want("page(code())")

	p = open(t)
	p.typeText("****")
	p.do(vocab.Break{})
	p.want("page(divider() paragraph())")

	// Underscore pairs hugging words stay literal identifiers.
	for _, tc := range []struct {
		text string
		back int
		want string
	}{
		{"foo__bar", 4, "foo_x_bar"},
		{"foo____bar", 5, "foo__x__bar"},
	} {
		p = open(t)
		p.typeText(tc.text)
		for range tc.back {
			p.do(left)
		}
		p.typeText("x")
		content = p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Content()
		if got := content.Text(); got != tc.want {
			t.Fatalf("word text = %q, want %q", got, tc.want)
		}
		if ms := content.MarksAt(strings.Index(tc.want, "x")); ms != nil && (ms.Has(profile.Emphasis) || ms.Has(profile.Strong)) {
			t.Fatalf("word underscores got marked: %v", ms)
		}
	}
}

func TestCodeFenceAutoCompletesOnThirdBacktickOrTilde(t *testing.T) {
	// Typing ``` immediately creates a profile.Code block with caret in info string.
	p := open(t)
	p.typeText("```")
	block := p.e.Snapshot().Root().Slot(0).Child(0)
	if block.Kind() != profile.Code {
		t.Fatalf("after ```: kind = %v, want Code", block.Kind())
	}
	if v, _ := p.e.View(1); v.Selection.Head.Pos.Node != block.ID() || v.Selection.Head.Stop != -1 {
		t.Fatalf("after ```: caret = %+v, want info-string stop -1 in code block", v.Selection.Head)
	}

	// Typing ```go + Enter produces Code with FieldInfo == "go" and caret at body offset 0.
	p = open(t)
	p.typeText("```go")
	p.do(vocab.Break{})
	block = p.e.Snapshot().Root().Slot(0).Child(0)
	if block.Kind() != profile.Code || profile.CodeInfo(block) != "go" {
		t.Fatalf("after ```go+Enter: kind=%v info=%q, want Code info=go", block.Kind(), profile.CodeInfo(block))
	}
	if v, _ := p.e.View(1); v.Selection.Head != (doc.Caret{Pos: doc.At(doc.SlotRef{Node: block.ID()}, 0), Stop: 0}) {
		t.Fatalf("after ```go+Enter: caret = %+v, want start of code body", v.Selection.Head)
	}
	p.typeText("fmt.Println()")
	p.want("page(code(fmt.Println()))")

	// Typing ``` + Tab moves into the empty code body.
	p = open(t)
	p.typeText("```")
	p.do(vocab.Leave{})
	block = p.e.Snapshot().Root().Slot(0).Child(0)
	if v, _ := p.e.View(1); v.Selection.Head != (doc.Caret{Pos: doc.At(doc.SlotRef{Node: block.ID()}, 0), Stop: 0}) {
		t.Fatalf("after ```+Tab: caret = %+v, want start of code body", v.Selection.Head)
	}
	p.typeText("plain")
	p.want("page(code(plain))")

	// Typing ~~~ immediately creates a profile.Code block too.
	p = open(t)
	p.typeText("~~~py")
	p.do(vocab.Break{})
	block = p.e.Snapshot().Root().Slot(0).Child(0)
	if block.Kind() != profile.Code || profile.CodeInfo(block) != "py" {
		t.Fatalf("after ~~~py+Enter: kind=%v info=%q, want Code info=py", block.Kind(), profile.CodeInfo(block))
	}
	p.typeText("print(1)")
	p.want("page(code(print(1)))")

	// Typing a 4th backtick in an empty info string stays cleanly usable.
	p = open(t)
	p.typeText("````go")
	p.do(vocab.Break{})
	block = p.e.Snapshot().Root().Slot(0).Child(0)
	if block.Kind() != profile.Code || profile.CodeInfo(block) != "go" {
		t.Fatalf("after ````go+Enter: kind=%v info=%q, want Code info=go", block.Kind(), profile.CodeInfo(block))
	}

	// Inside a quote paragraph, ``` also converts cleanly to Code.
	p = open(t)
	p.typeText("> ```rs")
	p.do(vocab.Break{})
	p.typeText("fn main() {}")
	p.want("page(quote(code(fn main() {})))")

	// Paste and non-empty paragraphs do NOT auto-convert on ```.
	p = open(t)
	p.do(vocab.Paste{Text: "```"})
	p.want("page(paragraph(```))")

	p = open(t)
	p.typeText("hello ```")
	p.want("page(paragraph(hello ```))")
}
