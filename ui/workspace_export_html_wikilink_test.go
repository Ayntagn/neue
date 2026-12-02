// spec: EV-MYGO-367. Standalone HTML keeps Wiki fragments separate from paths.
package ui

import (
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
)

func TestStandaloneWikiLinksKeepRelativePathsAndLocalAnchors(t *testing.T) {
	const source = "# Current Heading\n\n[[#Current Heading|本页标题]]。\n\n" +
		"[[Next#Other Heading|跨稿]]，[[Other notes/Appendix.markdown#章节|附录]]。\n\n" +
		"[[Resolved Note#Actual heading|已索引附录]]，[[Library#Current Heading|明确本页]]。\n\n" +
		"Here is a block. ^local-id\n\n[[#^local-id|本页块]]，[[Next#^remote-id|跨稿块]]。\n\n" +
		"- List entry\n\n^list-id\n\n[[#^list-id|列表块]]。\n\n" +
		"[[//example.invalid/bad#Heading|不可用]]\n"
	const note = "Work/Library.md"
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	for name, contents := range map[string]string{note: source, "Appendices/Resolved Note.markdown": "# Actual heading\n"} {
		if _, err := vault.CreateTextDocument(name, contents); err != nil {
			t.Fatal(err)
		}
	}
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	doc := exportDocument{source: source, name: "Links", kind: documentMarkdown, theme: "modern",
		origin: previewResourceOrigin{vault: vault, index: index, note: note}}
	for _, mode := range []standaloneHTMLMode{htmlResponsive, htmlPageSetup} {
		markup, err := renderStandaloneHTML(doc, mode, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`href="#current-heading">本页标题</a>`, `id="current-heading"`,
			`href="Next.md#other-heading">跨稿</a>`, `href="Other%20notes/Appendix.markdown#%E7%AB%A0%E8%8A%82">附录</a>`,
			`href="../Appendices/Resolved%20Note.markdown#actual-heading">已索引附录</a>`, `href="#current-heading">明确本页</a>`,
			`href="#%5Elocal-id">本页块</a>`, `id="^local-id"`, `href="Next.md#%5Eremote-id">跨稿块</a>`,
			`href="#%5Elist-id">列表块</a>`, `id="^list-id"`,
			`[[//example.invalid/bad#Heading|不可用]]`,
		} {
			if !strings.Contains(markup, want) {
				t.Errorf("mode %d omitted %q", mode, want)
			}
		}
		if strings.Contains(markup, `Here is a block. ^local-id`) || strings.Contains(markup, `>^list-id</p>`) ||
			strings.Contains(markup, `href="//example.invalid/`) {
			t.Errorf("mode %d exposed a block marker or added an offsite Wiki link", mode)
		}
	}
}

func TestStandaloneQualifiedWikiHeadingLinksUseEmittedIDs(t *testing.T) {
	source := "# Export\n\n[[#Beta#Advanced#Review|第二分支]]，[[#Alpha#Workshop#Review|第一分支]]。\n\n" +
		"[[#Review|普通标题]]，[[#Alpha#Advanced#Review|错误分支]]，[[Other.markdown#Review|别篇]]。\n\n" +
		"> [!tip] Review\n> ---\n> Callout body.\n\n" +
		"# Alpha\n\n## Workshop\n\n### Review\n\nFIRST_REVIEW\n\n### Review-1\n\nSUFFIX_COLLISION\n\n" +
		"# Beta\n\n## Advanced\n\n### Review\n\nSECOND_REVIEW\n"
	doc := exportDocument{source: source, name: "Qualified links", kind: documentMarkdown, theme: "night"}
	for _, mode := range []standaloneHTMLMode{htmlResponsive, htmlPageSetup} {
		markup, err := renderStandaloneHTML(doc, mode, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{
			`href="#review-2">第二分支</a>`, `href="#review">第一分支</a>`,
			`href="#review">普通标题</a>`, `[[#Alpha#Advanced#Review|错误分支]]`, `href="Other.markdown#review">别篇</a>`,
			`<h3 id="review"`, `<h3 id="review-1"`, `<h3 id="review-2"`,
		} {
			if !strings.Contains(markup, want) {
				t.Errorf("mode %d omitted %q", mode, want)
			}
		}
	}
}
