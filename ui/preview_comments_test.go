// spec: FEAT-001 / EV-MYGO-337, EV-MYGO-343
package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewHidesObsidianComments(t *testing.T) {
	const source = "left%%HIDDEN_INLINE%%right and **bold%%HIDDEN_BOLD%%**.\n\n" +
		"%%\n## HIDDEN_HEADING\n\n- HIDDEN_LIST\n%%\n\n" +
		"visible `%%CODE%%` and \\%%ESCAPED%%.\n\n" +
		"```text\n%%FENCED%%\n```\n\nUnclosed %%LITERAL_START\nand LITERAL_END%%."
	body, _ := renderPreviewDocument(parser.New(webPreviewExtensions), source, "Comments", nil, "", false, true, nil)
	for _, omitted := range []string{"HIDDEN_INLINE", "HIDDEN_BOLD", "HIDDEN_HEADING", "HIDDEN_LIST"} {
		if strings.Contains(body, omitted) {
			t.Errorf("preview revealed comment content %q", omitted)
		}
	}
	for _, shown := range []string{"leftright and <strong>bold</strong>", `<p data-source-line="9">visible`,
		"<code>%%CODE%%</code>", "%%ESCAPED%%", "%%FENCED%%", "%%LITERAL_START", "LITERAL_END%%"} {
		if !strings.Contains(body, shown) {
			t.Errorf("preview omitted %q in %s", shown, body)
		}
	}
}

func TestPreviewCommentsRespectLinkAndQuoteBoundaries(t *testing.T) {
	const source = "[Public %%SECRET_LABEL%% Name](https://example.invalid/).\n\n" +
		"[[Reference|Public %%WIKI_LABEL%% Name]].\n\n" +
		"![Image %%IMAGE_ALT%%](https://example.invalid/photo.png).\n\n" +
		"> LEFT_QUOTE\n>\n> %%\n> SECRET_QUOTE\n> %%\n>\n> RIGHT_QUOTE\n"
	body, _ := renderPreviewDocument(parser.New(webPreviewExtensions), source, "Comments", nil, "", false, true, nil)
	if strings.Contains(body, "SECRET_") || !strings.Contains(body, "%%WIKI_LABEL%%") ||
		!strings.Contains(body, "%%IMAGE_ALT%%") || strings.Count(body, `<blockquote`) != 1 ||
		!strings.Contains(body, "LEFT_QUOTE") || !strings.Contains(body, "RIGHT_QUOTE") {
		t.Fatalf("comment projection lost the link and quote boundaries: %s", body)
	}
}
