// spec: EV-MYGO-371. Native readers project Vault heading and block excerpts.
package ui

import (
	"image/color"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestNativeReadersTranscludeVaultHeadingAndBlock(t *testing.T) {
	const host = "# Host note\n\n![[Other#Short heading|Section excerpt]]\n\n![[Other#^chosen-block]]\n\n![[Other#Absent heading]]\n\nEND_OF_HOST\n"
	const target = "---\nprivate-property: hidden\n---\n\n# Target\n\nBEFORE_SECTION\n\n" +
		"## Short heading\n\nA **formatted** section excerpt.\n\n![Relative attachment](assets/peer.png)\n\n" +
		"[Child relative note](Peer.md#Peer%20heading)\n\n### Included child heading\n\nCHILD_INCLUDED\n\n## Peer heading\n\nSIBLING_EXCLUDED\n\n" +
		"A **formatted** block excerpt. ^chosen-block\n\nAFTER_BLOCK\n"
	root := t.TempDir()
	for name, text := range map[string]string{
		"Host/Host.md": host, "Target/Other.md": target,
		"Target/Peer.md": "# Peer heading\n\nInside target dirname\n",
		"Host/Peer.md":   "# Same basename in host directory\n",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantInk := color.RGBA{R: 226, G: 38, B: 3, A: 255}
	for folder, ink := range map[string]color.RGBA{"Target": wantInk, "Host": {B: 210, A: 255}} {
		dir := filepath.Join(root, folder, "assets")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		writeImageFixture(t, filepath.Join(dir, "peer.png"), ink)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	index, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"multi-file", "split fallback", "WYS read-only"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
			active := &workspaceTab{mode: splitMode}
			app := &workspaceWindow{root: root, vault: vault, workspaceTab: active,
				tabs: []*workspaceTab{active}, preferences: &workspacePreferences{}}
			app.index.data = index
			app.multiFile.active = mode == "multi-file"
			app.setTabDocument(active, workspace.Document{Path: "Host/Host.md", Text: host})
			var visualTab *workspaceTab
			reader := mygoui.NewTester(func(c *mygoui.Context) {
				switch mode {
				case "multi-file":
					app.drawMultiFileMarkdown(c, active, nil)
				case "split fallback":
					app.previewPane.draw(c, app)
				case "WYS read-only":
					if visualTab != app.workspaceTab {
						visualTab = app.workspaceTab
						app.wys.openSession(app)
					}
					app.wys.readOnly(c, app, 16)
				}
			}, 800, 870)
			t.Logf("visible paragraphs %q", reader.Texts())
			for _, expected := range []string{"Short heading", "A formatted section excerpt.", "CHILD_INCLUDED", "A formatted block excerpt.", "![[Other#Absent heading]]", "END_OF_HOST"} {
				if !reader.HasText(expected) {
					t.Errorf("missing %q", expected)
				}
			}
			for _, excluded := range []string{"BEFORE_SECTION", "SIBLING_EXCLUDED", "AFTER_BLOCK", "private-property", "excerpt. ^chosen-block"} {
				if reader.HasText(excluded) {
					t.Errorf("unexpected content %q", excluded)
				}
			}
			if _, ok := reader.AccessByRole(mygoui.RoleHeading, "Short heading"); !ok {
				t.Fatal("the section did not expose an actual heading")
			}
			wait := time.After(time.Minute)
			for {
				reader.Frame()
				image, ok := reader.AccessByRole(mygoui.RoleImage, "Relative attachment")
				if ok && math.Abs(float64(image.Bounds.W-120)) < 0.01 && math.Abs(float64(image.Bounds.H-200)) < 0.01 {
					x, y := image.Bounds.X+image.Bounds.W/2, image.Bounds.Y+image.Bounds.H/2
					if got := reader.Image().RGBAAt(int(x), int(y)); got != wantInk {
						t.Fatalf("the image should come from the target note: %+v", got)
					}
					t.Logf("target-relative attachment bounds %+v", image.Bounds)
					break
				}
				select {
				case <-wait:
					t.Fatalf("the referenced image did not resolve: %+v / %v", image.Bounds, ok)
				default:
					runtime.Gosched()
				}
			}
			heading, ok := reader.AccessByRole(mygoui.RoleHeading, "Host note")
			if !ok {
				t.Fatal("could not focus the host")
			}
			reader.ClickAt(heading.Bounds.X+4, heading.Bounds.Y+heading.Bounds.H/2)
			reader.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyC)
			if got := reader.Clipboard(); got != host || active.draft.String() != host || active.draft.Modified() {
				t.Fatalf("host source changed: %q", got)
			}
			excerpt, ok := reader.AccessByRole(mygoui.RoleText, "A formatted block excerpt.")
			if !ok {
				t.Fatal("the embedded fragment is unavailable for selection")
			}
			r := excerpt.Bounds
			y := r.Y + r.H/2
			reader.Press(r.X+1, y)
			reader.Move(r.X+r.W-1, y)
			reader.Release(r.X+r.W-1, y)
			reader.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyC)
			if got := reader.Clipboard(); got != "A **formatted** block excerpt." {
				t.Fatalf("copy of selected embedded text = %q", got)
			}
			bottom, _ := reader.AccessByRole(mygoui.RoleText, "END_OF_HOST")
			reader.Press(heading.Bounds.X+1, heading.Bounds.Y+heading.Bounds.H/2)
			x, y := bottom.Bounds.X+bottom.Bounds.W-1, bottom.Bounds.Y+bottom.Bounds.H/2
			reader.Move(x, y)
			reader.Release(x, y)
			reader.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyC)
			if got := reader.Clipboard(); got != strings.TrimSuffix(host, "\n") {
				t.Fatalf("copy across the embed should keep host Wiki syntax: %q", got)
			}
			link, ok := reader.AccessByRole(mygoui.RoleLink, "Child relative note")
			if !ok {
				t.Fatal("the linked note inside the excerpt is unavailable")
			}
			reader.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
			if path := app.document.Path; path != "Target/Peer.md" {
				t.Fatalf("embedded relative link opened %q", path)
			}
			if mode == "split fallback" {
				app.openNoteAt("Host/Host.md", true, "")
				reader.Frame()
				verifyNativeNoteEmbedRefresh(t, vault, app, reader)
			}
		})
	}
}

func verifyNativeNoteEmbedRefresh(t *testing.T, vault *workspace.Vault, app *workspaceWindow, reader *mygoui.Tester) {
	t.Helper()
	doc, err := vault.ReadDocument("Target/Other.md")
	if err != nil {
		t.Fatal(err)
	}
	marker := "CHILD_AFTER_TARGET_SAVE"
	saved, err := vault.SaveDocument(doc, strings.Replace(doc.Text, "CHILD_INCLUDED", marker, 1))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := vault.SaveDocument(saved, doc.Text); err != nil {
			t.Error(err)
		}
	})
	reader.Frame()
	if reader.HasText(marker) || !reader.HasText("CHILD_INCLUDED") {
		t.Fatalf("a layout frame should reuse its current target snapshot: %q", reader.Texts())
	}
	app.index.data, err = app.index.data.Refresh(vault, nil)
	if err != nil {
		t.Fatal(err)
	}
	reader.Frame()
	if !reader.HasText(marker) || reader.HasText("CHILD_INCLUDED") {
		t.Fatalf("the refreshed Vault snapshot did not update the child excerpt: %q", reader.Texts())
	}
	t.Log("child excerpt changed after a new Vault index snapshot")
}
