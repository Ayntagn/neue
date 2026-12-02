// spec: FEAT-NOTE-DROP / EV-MYGO-423
package ui

import (
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const fileLinkFixtureNote = "Notes/Draft.md"
const fileLinkFixtureText = "Refs/资料 #1 (v2) [附].txt"
const fileLinkFixturePDF = "Refs/讲义 #1.pdf"
const fileLinkFixtureContent = "The linked document."

func fileLinkFixture(t *testing.T, source string) *workspace.Vault {
	t.Helper()
	parent := t.TempDir()
	root := filepath.Join(parent, "Vault")
	for name, body := range map[string]string{
		fileLinkFixtureNote: source,
		fileLinkFixtureText: fileLinkFixtureContent,
		fileLinkFixturePDF:  "%PDF-1.4\n%%EOF\n",
		"../Outside.txt":    "Outside the Vault.",
	} {
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	return vault
}

func TestPreviewEnablesExactFileLinks(t *testing.T) {
	textLink := (&url.URL{Path: "../" + fileLinkFixtureText}).String()
	pdfLink := (&url.URL{Path: "../" + fileLinkFixturePDF, Fragment: "page=3"}).String()
	source := "[Document](<" + textLink + ">) [Lecture](<" + pdfLink + ">) [Outside](../../Outside.txt)"
	vault := fileLinkFixture(t, source)
	origin := previewResourceOrigin{vault: vault, note: fileLinkFixtureNote}
	body, _ := renderPreviewResources(parser.New(webPreviewExtensions), source, "Draft", origin.resources(), origin.note, false)
	for label, route := range map[string]string{
		"Document": "cyberwriter-file://open?path=" + url.QueryEscape(fileLinkFixtureText),
		"Lecture":  "cyberwriter-pdf://open?page=3&path=" + url.QueryEscape(fileLinkFixturePDF),
	} {
		if want := `href="` + html.EscapeString(route) + `">` + label + "</a>"; !strings.Contains(body, want) {
			t.Errorf("preview did not link %q to the exact Vault path: %s", label, body)
		}
	}
	if strings.Contains(body, "Outside</a>") {
		t.Errorf("preview linked a path outside the Vault: %s", body)
	}
}

func TestNativeAndVisualReadersOpenLinkedFile(t *testing.T) {
	address := (&url.URL{Path: "../" + fileLinkFixtureText}).String()
	source := "[Document](<" + address + ">)"
	for _, mode := range []string{"native preview", "WYSIWYG"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
			vault := fileLinkFixture(t, source)
			active := &workspaceTab{mode: splitMode}
			if mode == "WYSIWYG" {
				active.mode = wysiwygMode
			}
			app := &workspaceWindow{
				root: vault.RootPath(), vault: vault, workspaceTab: active,
				tabs: []*workspaceTab{active}, preferences: &workspacePreferences{}, folders: make(map[string]*bool),
			}
			doc, err := vault.ReadDocument(fileLinkFixtureNote)
			if err != nil {
				t.Fatal(err)
			}
			app.setTabDocument(active, doc)
			if mode == "WYSIWYG" {
				app.wys.openSession(app)
				app.wys.followLink(app, address)
			} else {
				view := mygoui.NewTester(func(c *mygoui.Context) { app.previewPane.draw(c, app) }, 700, 425)
				link, ok := view.AccessByRole(mygoui.RoleLink, "Document")
				if !ok || link.Offscreen {
					t.Fatalf("fixture did not render the native link: %+v", link)
				}
				view.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
			}
			if app.document.Path != fileLinkFixtureText || app.draft.String() != fileLinkFixtureContent || active.draft.String() != source {
				t.Errorf("link opened %q and left the source as %q", app.document.Path, active.draft.String())
			}
		})
	}
}
