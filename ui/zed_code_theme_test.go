// spec: FEAT-001 / EV-ZED-001. Exported code keeps the user's Zed syntax colors.
package ui

import (
	"strings"
	"testing"
)

func TestStandaloneCodeUsesZedSyntaxColors(t *testing.T) {
	const code = "func show(value int) string {\n\t// Ordinary comment\n\treturn \"hello\" + decimal(42)\n}\n"
	for _, fixture := range []struct {
		name, path, source string
		kind               documentType
	}{
		{"Markdown fence", "Note.md", "# Note\n\nText with `inline`.\n\n```go\n" + code + "```\n", documentMarkdown},
		{"code attachment", "note.go", code, documentCode},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			doc := exportDocument{source: fixture.source, theme: "modern", kind: fixture.kind, origin: previewResourceOrigin{note: fixture.path}}
			document, err := renderStandaloneHTML(doc, htmlResponsive, nil)
			if err != nil {
				t.Fatal(err)
			}
			for _, fragment := range []string{
				`--fence-text:#bdbcdb;--fence-background:#1c1c1c`,
				`color:#be54a7">func</span>`,
				`color:#be54a7">int</span>`,
				`color:#4f9dc4">show</span>`,
				`color:#4f9dc4">&#34;hello&#34;</span>`,
				`color:#a57eb3">42</span>`,
				`color:#bdbcdb66">// Ordinary comment</span>`,
			} {
				if !strings.Contains(document, fragment) {
					t.Errorf("HTML missing %q", fragment)
				}
			}
			if fixture.kind == documentMarkdown && !strings.Contains(document, `<code>inline</code>`) {
				t.Error("the fenced palette altered inline code markup")
			}
		})
	}
}
