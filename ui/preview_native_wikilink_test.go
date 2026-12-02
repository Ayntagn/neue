// spec: EV-MYGO-347, EV-MYGO-366 / Native readers follow authored Wiki aliases, heading paths and block anchors.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestNativeReadersFollowWikiLinks(t *testing.T) {
	const host = "[[目的#乙支#重名|查阅小节]]\n\n" +
		"| 双链 | 行为 |\n| --- | --- |\n| [[目的#乙支#重名\\|表格别名]] | 有别名 |\n\n" +
		"`[[目的|原样代码]]`\n\n[[新目录/新笔记#未来标题|创建笔记]]\n"
	const target = "# 甲支\n\n## 重名\n\n甲支内容\n\n"
	const destination = "目的.md"
	for _, mode := range []string{"multi-file", "split fallback", "WYSIWYG read-only"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
			root := t.TempDir()
			file := target + strings.Repeat("前方填充段落。\n\n", 55) +
				"# 乙支\n\n## 重名\n\n乙支内容\n\n[[#^pick|定位正文块]]\n\n" +
				strings.Repeat("中间填充段落。\n\n", 55) + "目标段落的正文 ^pick\n"
			for name, text := range map[string]string{"Host.md": host, destination: file} {
				if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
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
			active := &workspaceTab{mode: splitMode}
			app := &workspaceWindow{root: root, vault: vault, workspaceTab: active,
				tabs: []*workspaceTab{active}, preferences: &workspacePreferences{}, folders: make(map[string]*bool)}
			app.index.data = index
			app.multiFile.active = mode == "multi-file"
			app.setTabDocument(active, workspace.Document{Path: "Host.md", Text: host})
			var visualTab *workspaceTab
			view := mygoui.NewTester(func(c *mygoui.Context) {
				switch mode {
				case "multi-file":
					app.drawMultiFileMarkdown(c, app.workspaceTab, nil)
				case "split fallback":
					app.previewPane.draw(c, app)
				case "WYSIWYG read-only":
					if visualTab != app.workspaceTab {
						visualTab = app.workspaceTab
						app.wys.openSession(app)
					}
					app.wys.readOnly(c, app, 16)
				}
			}, 700, 425)
			clickLink := func(label string) {
				t.Helper()
				link, ok := view.AccessByRole(mygoui.RoleLink, label)
				if !ok || link.Offscreen {
					t.Fatalf("missing visible Wiki link %q: %+v", label, link)
				}
				t.Logf("%q link bounds: %+v", label, link.Bounds)
				view.ClickAt(link.Bounds.X+link.Bounds.W/2, link.Bounds.Y+link.Bounds.H/2)
			}
			if _, ok := view.AccessByRole(mygoui.RoleLink, "原样代码"); ok {
				t.Fatal("inline code became a link")
			}
			if _, ok := view.AccessByRole(mygoui.RoleLink, "表格别名"); !ok {
				t.Fatal("the escaped alias in a table cell should be a native link")
			}
			if _, ok := view.AccessByRole(mygoui.RoleLink, "查阅小节"); !ok {
				t.Fatalf("Wiki alias should be a native link: %q", view.Texts())
			}
			clickLink("表格别名")
			if app.document.Path != destination || len(app.tabs) != 2 {
				t.Fatalf("click did not open the Vault destination: %q, tabs=%d", app.document.Path, len(app.tabs))
			}
			if item, ok := view.AccessByRole(mygoui.RoleText, "乙支内容"); !ok || item.Offscreen {
				t.Fatalf("the qualified heading in the second branch is not visible: %+v", item)
			}
			clickLink("定位正文块")
			if app.document.Path != destination || len(app.tabs) != 2 {
				t.Fatal("same-note block link opened a separate tab")
			}
			if item, ok := view.AccessByRole(mygoui.RoleText, "目标段落的正文"); !ok || item.Offscreen {
				t.Fatalf("the inline block target is not visible: %+v", item)
			}
			if active.draft.String() != host || app.draft.String() != file {
				t.Fatal("navigating changed authored Markdown")
			}
			if mode == "multi-file" {
				app.activateTab(active)
				view.Frame()
				clickLink("创建笔记")
				const created = "新目录/新笔记.md"
				data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(created)))
				if err != nil || len(data) != 0 || app.document.Path != created || len(app.tabs) != 3 {
					t.Fatalf("clicked missing Wiki link did not create and open one empty note: path=%q, bytes=%d, err=%v", app.document.Path, len(data), err)
				}
			}
		})
	}
}
