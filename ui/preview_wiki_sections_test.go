// spec: EV-MYGO-334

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

func TestPreviewWikiEmbedsSelectHeadingAndBlock(t *testing.T) {
	const source = "# Local Heading\n\n[[#Local Heading|Jump]]\n\n" +
		"A local paragraph. ^local-id\n\n[[#^local-id|Local block]] and [[Target#^sample-block|Target block]]\n\n" +
		"![[Target#Selected Section|Section]]\n\n![[Target#^sample-block|Block]]\n\n![[Target#^list-id|Item]]\n\n![[Target#Missing Section]]\n"
	const target = "# Target\n\nBefore the section.\n\n<details><summary>Disclosure</summary>\n\n" +
		"## Selected Section\n\nSection [reference][outside]. [[#^sample-block|Origin block]].\n\n### Nested\n\nNested section text.\n\n" +
		"</details>\n\n## Next Section\n\nAfter the section.\n\nThe **referenced** paragraph. ^sample-block\n\n" +
		"3. Previous item.\n4. The **selected** item. ^list-id\n   - Nested item.\n5. Following item.\n\n" +
		"[outside]: https://example.invalid/reference\n"
	root := t.TempDir()
	for name, body := range map[string]string{"Host.md": source, "Target.md": target} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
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
		`href="#local-heading">Jump</a>`,
		`id="^local-id">A local paragraph.</p>`,
		`href="#%5Elocal-id">Local block</a>`,
		`href="cyberwriter-note://open?anchor=%5Esample-block&amp;path=Target.md">Target block</a>`,
		`href="cyberwriter-note://open?anchor=%5Esample-block&amp;path=Target.md">Origin block</a>`,
		`Section <a href="https://example.invalid/reference">reference</a>.`,
		"Nested section text.",
		"The <strong>referenced</strong> paragraph.</p>",
		`<ol start="4"><li>The <strong>selected</strong> item.<ul><li>Nested item.</li></ul></li></ol>`,
	} {
		if !strings.Contains(body, wanted) {
			t.Errorf("Preview omitted %q in %s", wanted, body)
		}
	}
	if strings.Count(body, `<aside class="note-embed"`) != 3 ||
		strings.Contains(body, "Before the section.") || strings.Contains(body, "After the section.") ||
		strings.Contains(body, "Previous item.") || strings.Contains(body, "Following item.") ||
		strings.Contains(body, "</details>") {
		t.Errorf("Preview included content outside the referenced excerpts: %s", body)
	}
	origin.note = "Target.md"
	targetBody, _ := renderPreviewResources(parser.New(webPreviewExtensions), target, "Target", origin.resources(), origin.note, false)
	if !strings.Contains(targetBody, `id="^sample-block">The <strong>referenced</strong> paragraph.</p>`) ||
		!strings.Contains(targetBody, `id="^list-id"`) || strings.Contains(targetBody, "item. ^list-id") {
		t.Errorf("Target preview omitted block anchors or exposed their markers: %s", targetBody)
	}
}
