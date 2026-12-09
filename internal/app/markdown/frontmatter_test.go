package markdown

import (
	"slices"
	"testing"

	"github.com/caelyreth/incipit/internal/editor/profile"
)

func TestFrontmatterTagShapesAndComments(t *testing.T) {
	cases := []struct {
		name   string
		format profile.FrontmatterFormat
		raw    string
		want   []string
	}{
		{
			name:   "scalar_hash_tag",
			format: profile.FrontmatterYAML,
			raw:    "tags: #project\ntitle: Demo",
			want:   []string{"project"},
		},
		{
			name:   "scalar_hash_tag_with_trailing_comment",
			format: profile.FrontmatterYAML,
			raw:    "tags: #project # trailing comment",
			want:   []string{"project"},
		},
		{
			name:   "unindented_yaml_block_sequence",
			format: profile.FrontmatterYAML,
			raw:    "tags:\n- Go\n- go\n- #Rust/Async\ntitle: After",
			want:   []string{"go", "rust/async"},
		},
		{
			name:   "indented_yaml_block_sequence_with_hash_and_comment",
			format: profile.FrontmatterYAML,
			raw:    "tags: # header comment\n  - #project\n  - systems/storage # inline note\n",
			want:   []string{"project", "systems/storage"},
		},
		{
			name:   "flow_sequence_mixed_quotes_and_hash",
			format: profile.FrontmatterYAML,
			raw:    `tags: [a, "b", #c, #2024] # trailing`,
			want:   []string{"a", "b", "c", "2024"},
		},
		{
			name:   "scalar_space_and_comma",
			format: profile.FrontmatterYAML,
			raw:    "tag: foo bar, baz",
			want:   []string{"foo", "bar", "baz"},
		},
		{
			name:   "toml_tags_array",
			format: profile.FrontmatterTOML,
			raw:    `tags = ["research/toml", "#vault/core"]`,
			want:   []string{"research/toml", "vault/core"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			props := ParseFrontmatterProps(tc.raw, tc.format)
			var got []string
			for _, p := range props {
				if p.Key == "tags" || p.Key == "tag" {
					got = append(got, ParseFrontmatterTags(p.Value)...)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("props=%+v parsed tags=%v, want %v", props, got, tc.want)
			}
		})
	}

	// Non-tag keys still strip inline YAML comments normally.
	props := ParseFrontmatterProps("title: Hello # not part of title\n", profile.FrontmatterYAML)
	if len(props) != 1 || props[0].Value != "Hello" {
		t.Fatalf("non-tag comment stripping failed: %+v", props)
	}
}
