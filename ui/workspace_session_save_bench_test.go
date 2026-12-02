package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func savedTabsFixture(tb testing.TB, count int, body string) (*workspace.Vault, savedWindow) {
	tb.Helper()
	root := tb.TempDir()
	vault, err := workspace.Open(root)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { _ = vault.Close() })
	session := savedWindow{ActiveTab: count}
	for i := range count {
		path := fmt.Sprintf("Note %02d.md", i+1)
		if err := os.WriteFile(filepath.Join(root, path), []byte(body), 0o600); err != nil {
			tb.Fatal(err)
		}
		session.Notes = append(session.Notes, savedTab{Path: path, Mode: i % 4})
	}
	session.Active = session.Notes[count-1].Path
	return vault, session
}

func windowForSessionTest(vault *workspace.Vault) *workspaceWindow {
	initial := &workspaceTab{}
	return &workspaceWindow{
		vault: vault, root: vault.RootPath(), preferences: &workspacePreferences{},
		workspaceTab: initial, tabs: []*workspaceTab{initial},
	}
}

func BenchmarkRestoreSavedTabs20(b *testing.B) {
	body := strings.Repeat("## Plain text under a heading\n量化恢复指标，检查分解重音 Cafe\u0301 和正文。\n\n", 6000)
	vault, session := savedTabsFixture(b, 20, body)
	restore := func() *workspaceWindow {
		app := windowForSessionTest(vault)
		app.restoreWindow(session)
		return app
	}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	retained := restore()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(retained)

	b.ReportAllocs()
	for b.Loop() {
		_ = restore()
	}
	b.ReportMetric(float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)), "live-B")
}

func BenchmarkAutoSaveMainThread(b *testing.B) {
	b.Setenv("CYBERWRITER_CONFIG_DIR", b.TempDir())
	body := "# Autosave\n" + strings.Repeat("一行 Markdown，包含 Cafe\u0301。\r\n", 13000)
	vault, session := savedTabsFixture(b, 1, body)
	app := windowForSessionTest(vault)
	app.restoreWindow(session)
	tab := app.workspaceTab
	tester := mygoui.NewTester(app.observeAutoSave, 320, 240)
	suffix := [...]string{" abc", " def"}
	var trigger time.Duration
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		edited := suffix[i%len(suffix)]
		tab.draft.Edit(editor.Edit{Start: tab.draft.Len() - len(edited), End: tab.draft.Len(), Text: edited})
		tester.Frame()
		started := time.Now()
		tester.Advance(documentAutoSaveDelay)
		trigger += time.Since(started)
		if !app.saveTab(tab, nil) {
			b.Fatal(app.problem)
		}
	}
	b.ReportMetric(float64(trigger.Nanoseconds())/float64(b.N), "ui-ns/op")
}
