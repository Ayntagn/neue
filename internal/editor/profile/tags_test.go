package profile

import (
	"slices"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
)

func TestTagsAreHashesStartingWords(t *testing.T) {
	cases := []struct {
		text string
		want []string
	}{
		{"#ocean", []string{"ocean"}},
		{"a #b c", []string{"b"}},
		{"# heading", nil},
		{"## two", nil},
		{"## Architecture #project/arch", []string{"project/arch"}},
		{"C# and #1 and #123 and #2024/12", nil},
		{"#2024/q4", []string{"2024/q4"}},
		{"#ff00aa #a1b #12345678", nil},
		{"#cafe #fff #abc", []string{"cafe", "fff", "abc"}},
		{"x.com/#anchor", nil},
		{"[sec](#intro) [[note#heading]] https://example.com/#frag", nil},
		{"(#moon) “#sun”", []string{"moon", "sun"}},
		{"（#架构/设计），#标签、「#设计」、#笔记", []string{"架构/设计", "标签", "设计", "笔记"}},
		{"#ocean-life", []string{"ocean-life"}},
		{"#a#b", []string{"a"}},
		{"#海洋 и #море", []string{"海洋", "море"}},
		{"#snake_case2", []string{"snake_case2"}},
		{"#research/2024/papers", []string{"research/2024/papers"}},
		{"#work/project-x/v2_final", []string{"work/project-x/v2_final"}},
		{"#a/b/", []string{"a/b"}},
		{"#a//b", []string{"a"}},
		{"#中文/子标签/2025", []string{"中文/子标签/2025"}},
	}
	for _, c := range cases {
		var got []string
		in := doc.NewInline(doc.TextItem(c.text, nil))
		for _, tag := range TagsIn(in, 0, in.Len()) {
			if c.text[tag.From:tag.To] != "#"+tag.Name {
				t.Errorf("%q: extent %q for %q", c.text, c.text[tag.From:tag.To], tag.Name)
			}
			got = append(got, tag.Name)
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%q: tags %q, want %q", c.text, got, c.want)
		}
	}

	for _, name := range []string{"research/2024/papers", "a/b-c/d_2", "2024/q4", "架构/设计", "cafe"} {
		if !TagNamed(name) {
			t.Errorf("TagNamed(%q) = false, want true", name)
		}
	}
	for _, bad := range []string{"a/", "a//b", "123", "2024/12", "ff00aa", "/abc", "#abc"} {
		if TagNamed(bad) {
			t.Errorf("TagNamed(%q) = true, want false", bad)
		}
	}

	if got := TagKey("İstanbul"); got != "istanbul" {
		t.Errorf("TagKey(İstanbul) = %q, want istanbul", got)
	}
}
