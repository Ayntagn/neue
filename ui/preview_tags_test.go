// spec: FEAT-001 / EV-MYGO-340
package ui

import (
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewLinksVaultTagsToTheirFilter(t *testing.T) {
	vault, err := workspace.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	origin := previewResourceOrigin{vault: vault, note: "Notes.md", index: &vaultindex.Index{}}
	const source = "看 #Topic/数学 与 #中文标签。跳过 `#CODE`、\\#escaped、[#label](https://example.invalid/#target)。"
	markup, _ := renderPreviewResources(parser.New(webPreviewExtensions), source, "Note", origin.resources(), origin.note, false)
	if strings.Count(markup, `class="tag"`) != 2 || !strings.Contains(markup, `>#Topic/数学</a>`) ||
		!strings.Contains(markup, `>#中文标签</a>。`) || !strings.Contains(markup, `<code>#CODE</code>`) {
		t.Fatalf("preview must link both Vault tags and leave other hashes intact: %s", markup)
	}
}
