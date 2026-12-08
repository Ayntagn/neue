package manifest

import (
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

func moveToLineStart(p *page) {
	p.t.Helper()
	n := p.e.Snapshot().Root().Slot(0).Child(0).ID()
	p.do(vocab.Place{Stop: doc.CaretAt(doc.At(doc.SlotRef{Node: n}, 0))})
}

// Issue #17: typing ordered-list markers at the start of an existing CJK
// paragraph must not split digits or leave an auto-inserted space inside the item.
func TestOrderedListsAtStartOfCJKParagraph(t *testing.T) {
	for _, tc := range []struct {
		name string
		opts policy.Values
		play func(p *page)
		want string
	}{
		{
			name: "1. before CJK",
			play: func(p *page) { p.typeText("1. ") },
			want: "[1. ]|你好",
		},
		{
			name: "12. before CJK",
			play: func(p *page) { p.typeText("12. ") },
			want: "[12. ]|你好",
		},
		{
			name: "1) before CJK",
			play: func(p *page) { p.typeText("1) ") },
			want: "[1. ]|你好",
		},
		{
			name: "1 then IME '. ' before CJK",
			play: func(p *page) {
				p.typeText("1")
				p.do(vocab.Type{Text: ". "})
			},
			want: "[1. ]|你好",
		},
		{
			name: "1. before CJK with typography.punctuation off",
			opts: policy.Values{"typography.punctuation": false},
			play: func(p *page) { p.typeText("1. ") },
			want: "[1. ]|你好",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := openWith(t, tc.opts)
			p.typeText("你好")
			moveToLineStart(p)
			tc.play(p)
			p.want("page(list(item(你好|)))")
			p.wantShown(tc.want)
		})
	}

	// Caret stays immediately after typed Latin/CJK ahead of existing opposite-script text.
	p := open(t)
	p.typeText("你好")
	moveToLineStart(p)
	p.typeText("hello")
	p.want("page(paragraph(hello 你好))")
	p.wantShown("hello| 你好")

	p = open(t)
	p.typeText("English")
	moveToLineStart(p)
	p.typeText("中文")
	p.want("page(paragraph(中文 English))")
	p.wantShown("中文| English")

	// Empty line followed by digits then CJK still inserts spacing.
	p = open(t)
	p.typeText("2026年")
	p.want("page(paragraph(2026 年))")
}

// Issue #21: bilingual lines apply CJK punctuation width by local script context
// and keep auto-closed parens usable with the caret inside.
func TestBilingualPunctuationAndParens(t *testing.T) {
	p := open(t)
	p.typeText("Hello, world. 你好 hello, world! (test)")
	p.want("page(paragraph(Hello, world. 你好 hello, world! (test)))")

	// Opening '(' after CJK and typing CJK keeps caret strictly inside "（...）".
	p = open(t)
	p.typeText("你好 (测试")
	p.want("page(paragraph(你好 （测试）))")
	p.wantShown("你好 （测试|）")
	p.typeText(")")
	p.want("page(paragraph(你好 （测试）))")
	p.wantShown("你好 （测试）|")

	// Opening '(' after CJK and typing English keeps ASCII "(test)".
	p = open(t)
	p.typeText("你好 (test)")
	p.want("page(paragraph(你好 (test)))")
	p.wantShown("你好 (test)|")

	// Batch IME commit "中文,English" does not receive an extra space after ','.
	p = open(t)
	p.do(vocab.Type{Text: "中文,English"})
	p.want("page(paragraph(中文，English))")

	// Incipit showcase sentence keeps CJK punctuation next to Han characters.
	p = open(t)
	p.typeText("今天用Go写代码,很开心.")
	p.want("page(paragraph(今天用 Go 写代码，很开心。))")
}

// Issue #22: explicit space before punctuation works in English just like Chinese.
func TestSpaceBeforePunctuationAllowedInEnglishAndChinese(t *testing.T) {
	for _, ch := range []string{",", ".", ";", ":", "!", "?"} {
		p := open(t)
		p.typeText("hello" + ch)
		p.do(left)
		p.typeText(" ")
		p.want("page(paragraph(hello " + ch + "))")
		p.wantShown("hello |" + ch)
	}

	p := open(t)
	p.typeText("hello.")
	p.do(left)
	p.typeText(" world")
	p.want("page(paragraph(hello world.))")

	p = open(t)
	p.typeText("hello .")
	p.want("page(paragraph(hello .))")

	p = open(t)
	p.typeText("你好。")
	p.do(left)
	p.typeText(" ")
	p.want("page(paragraph(你好 。))")
	p.wantShown("你好 |。")
}
