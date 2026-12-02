// spec: FEAT-001 / EV-MYGO-347
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestPreviewWikiHeadingPathSelectsTheMatchingBranch(t *testing.T) {
	const source = "[[Destination#Beta#Review|Cross note]]\n\n[[#Local B#Check|Same note]]\n\n" +
		"![[Destination#Beta#Review]]\n\n![[Destination#Wrong#Review]]\n\n" +
		"# Local A\n\n## Check\n\n# Local B\n\n## Check\n"
	const destination = "# Alpha\n\n## Workshop\n\n### Review\n\nALPHA_REVIEW\n\n" +
		"# Beta\n\n## Advanced\n\n### REVIEW\n\nBETA_REVIEW\n\n### Later\n\nLATER_HEADING\n"
	root := t.TempDir()
	for name, body := range map[string]string{"Host.md": source, "Destination.md": destination} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	entries, err := vault.Entries()
	if err != nil {
		t.Fatal(err)
	}
	index, err := vaultindex.Build(vault, entries)
	if err != nil {
		t.Fatal(err)
	}
	origin := previewResourceOrigin{vault: vault, index: index, note: "Host.md"}
	body, _ := renderPreviewResources(parser.New(webPreviewExtensions), source, "Host", origin.resources(), origin.note, false)
	for _, wanted := range []string{
		`href="cyberwriter-note://open?anchor=wiki-heading%3Abeta%23review&amp;path=Destination.md">Cross note</a>`,
		`href="#wiki-heading:local%20b%23check">Same note</a>`,
		`<h2 id="check-1" data-contents-anchor="check" data-wiki-heading="check">Check</h2>`,
		`<p>BETA_REVIEW</p>`,
	} {
		if !strings.Contains(body, wanted) {
			t.Errorf("qualified wiki preview omitted %q in %s", wanted, body)
		}
	}
	if strings.Contains(body, "ALPHA_REVIEW") || strings.Contains(body, "LATER_HEADING") || strings.Count(body, `<aside class="note-embed"`) != 1 {
		t.Errorf("qualified embed selected content from the wrong section: %s", body)
	}
}
