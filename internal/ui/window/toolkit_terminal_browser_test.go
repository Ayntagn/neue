package window

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/litebrowser"
	"github.com/caelyreth/incipit/internal/app/markdown"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestRound5MarkdownLinksNavigationPopoverAndUnlink(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	var openedExternal, openedPath, shownFolder, copied []string
	app.openExternalHook = func(u string) { openedExternal = append(openedExternal, u) }
	app.openPathHook = func(p string) { openedPath = append(openedPath, p) }
	app.showInFolderHook = func(p string) { shownFolder = append(shownFolder, p) }
	app.clipboardWriteHook = func(s string) { copied = append(copied, s) }
	app.browserTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(strings.NewReader("<html><head><title>Example</title></head><body><article><h1>Hello</h1><p>World</p></article></body></html>")),
			Request:    req,
		}, nil
	})

	vaultDir := t.TempDir()
	noteA := filepath.Join(vaultDir, "Alpha.md")
	noteB := filepath.Join(vaultDir, "Beta.md")
	pdfFile := filepath.Join(vaultDir, "Report.pdf")

	mdA := strings.Join([]string{
		"# Alpha",
		"",
		"See [**bold link**](Beta.md#section-two) and [refdoc][docs].",
		"",
		"## Local Section",
		"",
		"Body.",
		"",
		"[docs]: https://example.com/old",
		"",
	}, "\n")
	if err := os.WriteFile(noteA, []byte(mdA), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("# Beta\n\n## Section Two\n\nTarget content.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pdfFile, []byte("%PDF-1.4\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	sessA, err := app.OpenDiskFile(noteA, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	elA := app.frontEditor()
	if elA == nil {
		t.Fatal("expected front editor for Alpha")
	}

	// 1. ResolveLocalLink reports existing .md, non-.md, #heading, and missing .md accurately.
	if ok, disp := elA.ResolveLocalLink("Beta.md#section-two"); !ok || !strings.HasSuffix(disp, "Beta.md") {
		t.Fatalf("ResolveLocalLink(Beta.md#section-two) = (%v, %q), want true", ok, disp)
	}
	if ok, _ := elA.ResolveLocalLink("#local-section"); !ok {
		t.Fatal("ResolveLocalLink(#local-section) = false, want true")
	}
	if ok, _ := elA.ResolveLocalLink("Missing.md"); ok {
		t.Fatal("ResolveLocalLink(Missing.md) = true, want false")
	}

	// 2. Same-note #heading jump.
	elA.OnFollowLink(page.LinkClick{URL: "#local-section", Mods: ui.Cmd})
	tester.Frame()

	// 3. Local non-.md: ⌘-click -> OpenPath; ⌘⌥-click -> ShowItemInFolder.
	elA.OnFollowLink(page.LinkClick{URL: "Report.pdf", Mods: ui.Cmd})
	if len(openedPath) != 1 || openedPath[0] != pdfFile {
		t.Fatalf("expected OpenPath(%q), got %v", pdfFile, openedPath)
	}
	elA.OnFollowLink(page.LinkClick{URL: "Report.pdf", Mods: ui.Cmd | ui.Alt})
	if len(shownFolder) != 1 || shownFolder[0] != pdfFile {
		t.Fatalf("expected ShowItemInFolder(%q), got %v", pdfFile, shownFolder)
	}

	// 4. Local .md with #heading: ⌘⇧-click opens split right; ⌘⌥-click reveals in File Tree.
	elA.OnFollowLink(page.LinkClick{URL: "Beta.md#section-two", Mods: ui.Cmd | ui.Shift})
	tester.Frame()
	if len(app.Workspace.Columns()) < 2 {
		t.Fatalf("expected split column for Beta.md, got %d columns", len(app.Workspace.Columns()))
	}
	elA.OnFollowLink(page.LinkClick{URL: "Beta.md", Mods: ui.Cmd | ui.Alt})
	if app.fileTree.vaultRoot != vaultDir {
		t.Fatalf("expected fileTree vaultRoot=%q, got %q", vaultDir, app.fileTree.vaultRoot)
	}

	// 5. Missing local .md: safely creates with O_CREATE|O_EXCL and opens.
	elA.OnFollowLink(page.LinkClick{URL: "FreshNote.md", Mods: ui.Cmd})
	freshPath := filepath.Join(vaultDir, "FreshNote.md")
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("expected missing local .md to be created at %q: %v", freshPath, err)
	}

	// 6. External https:// link: ⌘⇧ copies URL; ⌘ opens in Lite Browser (default) vs System when configured.
	elA.OnFollowLink(page.LinkClick{URL: "https://example.com/a", Mods: ui.Cmd | ui.Shift})
	if len(copied) != 1 || copied[0] != "https://example.com/a" {
		t.Fatalf("expected URL copied to clipboard, got %v", copied)
	}
	elA.OnFollowLink(page.LinkClick{URL: "https://example.com/lite", Mods: ui.Cmd})
	if len(app.browsers) == 0 {
		t.Fatal("expected https link to open Lite Browser split when NoteLinkTarget=lite")
	}
	if _, err := app.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
		Kind: appsettings.SetBrowserNoteLinkTarget, String: appsettings.BrowserLinkTargetSystem,
	})); err != nil {
		t.Fatal(err)
	}
	elA.OnFollowLink(page.LinkClick{URL: "https://example.com/sys", Mods: ui.Cmd})
	if len(openedExternal) != 1 || openedExternal[0] != "https://example.com/sys" {
		t.Fatalf("expected system browser external open, got %v", openedExternal)
	}

	// 7. Re-focus Alpha, test ⌘⇧K EditLink popover (inline + refdef) and ⌘⌥K Unlink preserving Strong!
	sessA, err = app.OpenDiskFile(noteA, false)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	elA = app.frontEditor()
	snap := elA.Editor.Engine.Snapshot()
	// Find paragraph containing "bold link" and "refdoc".
	var paraSlot doc.SlotRef
	var boldLinkPos, refLinkPos int
	for _, child := range snap.Root().Slot(0).Children() {
		if child.Kind() == profile.Paragraph && strings.Contains(child.Text(), "bold link") {
			paraSlot = doc.SlotRef{Node: child.ID(), Slot: 0}
			boldLinkPos = strings.Index(child.Text(), "bold link") + 2
			refLinkPos = strings.Index(child.Text(), "refdoc") + 2
			break
		}
	}
	if paraSlot.Node == 0 {
		t.Fatal("could not locate link paragraph in Alpha")
	}

	// Place caret inside refdoc -> ⌘⇧K updates refdef via markdown.UpdateRefDef!
	elA.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, refLinkPos))}, time.Now())
	tester.Frame()
	if err := app.routeCommand(keymap.EditLink); err != nil {
		t.Fatal(err)
	}
	if !app.linkPopoverOpen() {
		t.Fatal("expected link popover open on keymap.EditLink")
	}
	app.linkPopover.target = "https://example.com/updated"
	if !app.commitLinkPopover() {
		t.Fatal("commitLinkPopover failed for ref link")
	}
	tester.Frame()
	elA = app.frontEditor()
	serialized, serr := markdown.SerializeRoundTrip(elA.Editor.Engine.Snapshot(), sessA.sourceMap, markdown.Options{})
	if serr != nil {
		t.Fatalf("SerializeRoundTrip failed: %v", serr)
	}
	if !strings.Contains(string(serialized), "[docs]: https://example.com/updated") {
		t.Fatalf("expected refdef updated verbatim, got:\n%s", string(serialized))
	}

	// Place caret inside **bold link** -> ⌘⌥K Unlink strips MarkLink while preserving Strong!
	snap = elA.Editor.Engine.Snapshot()
	for _, child := range snap.Root().Slot(0).Children() {
		if child.Kind() == profile.Paragraph && strings.Contains(child.Text(), "bold link") {
			paraSlot = doc.SlotRef{Node: child.ID(), Slot: 0}
			boldLinkPos = strings.Index(child.Text(), "bold link") + 2
			break
		}
	}
	elA.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, boldLinkPos))}, time.Now())
	tester.Frame()
	if err := app.routeCommand(keymap.Unlink); err != nil {
		t.Fatal(err)
	}
	snapAfter := elA.Editor.Engine.Snapshot()
	nodeAfter, _ := snapAfter.Node(paraSlot.Node)
	items := nodeAfter.Slot(0).Content().Slice(boldLinkPos, boldLinkPos+1)
	if len(items) == 0 {
		t.Fatal("missing item after unlink")
	}
	if items[0].Marks.Has(profile.MarkLink) {
		t.Fatal("MarkLink should be removed by Unlink")
	}
	if !items[0].Marks.Has(profile.Strong) {
		t.Fatal("inner Strong mark must be preserved by Unlink")
	}
}

func TestRound5CodeLineNumbersPropagationAndLazyBleve(t *testing.T) {
	app := openNotebookApp(t, t.TempDir())
	if app.finder != nil {
		t.Fatal("Bleve finder must be lazy (nil at startup)")
	}

	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	el := app.frontEditor()
	if el == nil {
		t.Fatal("expected front editor")
	}
	if el.CodeLineNumbers {
		t.Fatal("CodeLineNumbers should default to false")
	}

	// Apply setting through Settings.Apply -> propagates to open page.Element!
	app.Settings.Apply(appsettings.SetCodeLineNumbers(true))
	if !el.CodeLineNumbers {
		t.Fatal("CodeLineNumbers did not propagate to open page.Element")
	}

	// Trigger search -> lazy Bleve opens on demand!
	_ = app.Search("anything")
	if app.finder == nil {
		t.Fatal("expected ensureFinder to initialize Bleve on Search")
	}
}

func TestRound5FloatingFileTreeDragToDesk(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	note1 := filepath.Join(vaultDir, "First.md")
	note2 := filepath.Join(vaultDir, "Dragged.md")
	_ = os.WriteFile(note1, []byte("# First\n"), 0o644)
	_ = os.WriteFile(note2, []byte("# Dragged\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenDiskFile(note1, false); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	app.beginFileTreeNoteDrag(note2, "Dragged")
	if !app.Shell.DeskDragActive() {
		t.Fatal("expected DeskDragActive() true during file tree drag")
	}
	// Drag onto right edge of Desk to trigger split drop!
	app.updateFileTreeNoteDrag(1100, 400)
	tester.Frame()
	if !app.commitFileTreeNoteDrag() {
		t.Fatal("expected commitFileTreeNoteDrag to succeed")
	}
	if app.Shell.DeskDragActive() {
		t.Fatal("DeskDragActive() should be false after commit")
	}
	if len(app.Workspace.Columns()) < 2 {
		t.Fatalf("expected dragged note to open on Desk, got %d columns", len(app.Workspace.Columns()))
	}
}

func TestRound5TerminalPaneLifecycle(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if runtime.GOOS != "windows" {
		_, _ = app.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
			Kind: appsettings.SetTerminalShell, String: "/bin/sh",
		}))
		_, _ = app.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
			Kind: appsettings.SetTerminalLoginShell, Bool: false,
		}))
	}

	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// ToggleTerminal opens a terminal custom pane.
	if err := app.routeCommand(keymap.ToggleTerminal); err != nil {
		t.Fatal(err)
	}
	if len(app.terminals) != 1 {
		t.Fatalf("expected 1 terminal pane, got %d", len(app.terminals))
	}
	var foundTerm bool
	for _, p := range app.Shell.Open {
		if p.Kind == "terminal" && p.Icon == components.IconTerminal {
			foundTerm = true
		}
	}
	if !foundTerm {
		t.Fatalf("expected shell.Page with Kind=terminal and IconTerminal, got %+v", app.Shell.Open)
	}

	// Render a frame through CustomPaneView cleanly.
	tester.Frame()

	// ToggleTerminal while focused closes the terminal pane and cleans up.
	if err := app.routeCommand(keymap.ToggleTerminal); err != nil {
		t.Fatal(err)
	}
	if len(app.terminals) != 0 {
		t.Fatalf("expected terminal closed on second ToggleTerminal, got %d", len(app.terminals))
	}
}

func TestRound5BrowserPaneFetchVideoClipAndLifecycle(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "Index.md"), []byte("# Index\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	sampleHTML := `<!doctype html><html><head><title>Quiet Reader Article</title></head><body>
		<article>
			<h1>Quiet Reader Article</h1>
			<h2>Architecture</h2>
			<p>Clean calm reading without distractions.</p>
			<iframe src="https://www.youtube.com/embed/dQw4w9WgXcQ" title="Demo Talk"></iframe>
		</article>
	</body></html>`
	app.browserTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(bytes.NewBufferString(sampleHTML)),
			Request:    req,
		}, nil
	})

	pageID, err := app.OpenBrowser("https://example.com/article", false)
	if err != nil {
		t.Fatal(err)
	}
	bp := app.browsers[pageID]
	if bp == nil {
		t.Fatal("expected browserPane registered")
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		bp.mu.Lock()
		done := !bp.loading && bp.page != nil
		bp.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	bp.mu.Lock()
	pg := bp.page
	bp.mu.Unlock()
	if pg == nil || pg.Title != "Quiet Reader Article" {
		t.Fatalf("expected fetched article page, got %+v", pg)
	}
	if len(pg.Videos) == 0 {
		t.Fatal("expected YouTube video poster card extracted")
	}

	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	if !tester.HasText(locales.BrowserVideoPlayHere()) {
		t.Fatalf("expected video poster Play here button rendered, texts=%v", tester.Texts())
	}

	clippedPath, err := bp.clipToVault()
	if err != nil {
		t.Fatalf("clipToVault failed: %v", err)
	}
	raw, err := os.ReadFile(clippedPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "source: \"https://example.com/article\"") || !strings.Contains(string(raw), "Clean calm reading") {
		t.Fatalf("unexpected clipped markdown:\n%s", string(raw))
	}
	if !strings.Contains(filepath.ToSlash(clippedPath), "/Clippings/") {
		t.Fatalf("expected clip inside Clippings folder, got %q", clippedPath)
	}
}

func TestRound5ToolkitSettingsIPCAndNoAIRemnants(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "IPCNote.md")
	_ = os.WriteFile(notePath, []byte("# IPC Note\n\n## Target Heading\n\nHello IPC.\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	// 1. ToggleAI command is completely removed.
	if err := app.routeCommand(keymap.CommandID("window.ai")); err == nil {
		t.Fatal("expected window.ai (ToggleAI) to return ErrUnknownCommand")
	}

	// 2. Toolkit settings callbacks: OpenCategory, CLI hooks, CopyGuide, ClearData.
	var cliCalls [][]string
	var copied []string
	app.clipboardWriteHook = func(s string) { copied = append(copied, s) }
	app.cliRunHook = func(args []string) (int, string) {
		cliCalls = append(cliCalls, append([]string(nil), args...))
		if len(args) >= 2 && args[0] == "cli" && args[1] == "status" {
			return 0, `{"v":1,"ok":true,"data":{"installed":true,"symlink":"/usr/local/bin/neue"}}`
		}
		if len(args) >= 1 && args[0] == "agent-guide" {
			return 0, "# Agent Guide"
		}
		return 0, `{"v":1,"ok":true}`
	}
	app.refreshSettingsData()
	if !app.Settings.CLIInstalled || app.Settings.CLIPath != "/usr/local/bin/neue" {
		t.Fatalf("unexpected CLI status: installed=%v path=%q", app.Settings.CLIInstalled, app.Settings.CLIPath)
	}
	app.Settings.OpenCategory(appsettings.Toolkit.Key())
	if !app.Shell.InSettings() {
		t.Fatal("OpenCategory(Toolkit) should navigate Shell into Settings")
	}
	app.Settings.OnCLIInstall()
	app.Settings.OnCLIUninstall()
	app.Settings.OnCLICopyGuide()
	app.Settings.OnBrowserClearData()
	if len(copied) != 1 || copied[0] != "# Agent Guide" {
		t.Fatalf("expected agent guide copied to clipboard, got %v", copied)
	}

	// 3. GUI IPC server round-trip: ping, focus, open (note+heading+split), reveal.
	// Use a short /tmp path to stay well below macOS's 104-byte Unix sun_path limit.
	ipcDir, err := os.MkdirTemp("/tmp", "ona-ipc-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(ipcDir) })
	if err := app.startIPCServer(ipcDir); err != nil {
		t.Fatalf("startIPCServer: %v", err)
	}
	if !app.Settings.IPCRunning {
		t.Fatal("expected Settings.IPCRunning=true after startIPCServer")
	}
	if resp, err := ipc.Send(ipcDir, ipc.Request{Action: ipc.ActionPing}, time.Second); err != nil || !resp.OK {
		t.Fatalf("IPC ping failed: resp=%+v err=%v", resp, err)
	}
	if resp, err := ipc.Send(ipcDir, ipc.Request{Action: ipc.ActionFocus}, time.Second); err != nil || !resp.OK {
		t.Fatalf("IPC focus failed: resp=%+v err=%v", resp, err)
	}
	if resp, err := ipc.Send(ipcDir, ipc.Request{Action: ipc.ActionOpen, Path: notePath, Heading: "Target Heading", Split: true}, time.Second); err != nil || !resp.OK {
		t.Fatalf("IPC open failed: resp=%+v err=%v", resp, err)
	}
	if resp, err := ipc.Send(ipcDir, ipc.Request{Action: ipc.ActionReveal, Path: notePath}, time.Second); err != nil || !resp.OK {
		t.Fatalf("IPC reveal failed: resp=%+v err=%v", resp, err)
	}
	if app.fileTree.vaultRoot != vaultDir {
		t.Fatalf("expected IPC reveal to sync File Tree vault=%q, got %q", vaultDir, app.fileTree.vaultRoot)
	}
}

func TestRound5TerminalSpacebarClipboardScrollbackStartDirAndConfirmClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX PTY test")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultDir := t.TempDir()
	subDir := filepath.Join(vaultDir, "projects", "alpha")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(subDir, "Note.md")
	otherNote := filepath.Join(vaultDir, "Other.md")
	_ = os.WriteFile(notePath, []byte("# Alpha Note\n"), 0o644)
	_ = os.WriteFile(otherNote, []byte("# Other\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenDiskFile(notePath, false); err != nil {
		t.Fatal(err)
	}

	// 1. StartDir must be captured BEFORE mounting the terminal pane (subDir, not vaultRoot/home!).
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ENV", "/dev/null")
	t.Setenv("BASH_ENV", "/dev/null")
	t.Setenv("HISTFILE", "/dev/null")
	if _, err := app.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
		Kind: appsettings.SetTerminalLoginShell, Bool: false,
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := app.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
		Kind: appsettings.SetTerminalShell, String: "/bin/sh",
	})); err != nil {
		t.Fatal(err)
	}
	termID, err := app.OpenTerminal(true)
	if err != nil {
		t.Fatal(err)
	}
	tp := app.terminals[termID]
	if tp == nil {
		t.Fatal("expected terminalPane")
	}
	tp.mu.Lock()
	gotDir := tp.initialDir
	sess := tp.session
	tp.mu.Unlock()
	if gotDir != subDir {
		t.Fatalf("terminal startDir = %q, want active note dir %q", gotDir, subDir)
	}
	if sess == nil {
		t.Fatal("expected live PTY session")
	}

	// 2. Spacebar (InputKeyDown KeySpace + following InputText(" ") dedup) writes EXACTLY ONE space!
	var copied []string
	app.clipboardWriteHook = func(s string) { copied = append(copied, s) }
	var svc ui.Services
	svcTester := ui.NewTester(func(c *ui.Context) { svc = c.Services() }, 200, 100)
	svcTester.SetClipboard("PASTED_TOKEN")
	svcTester.Frame()
	cfg := app.Product.Toolkit.Terminal.Normalized()

	// Send `echo 'A B'` where spaces come through KeySpace + suppressed TextInput(" ") + standalone InputText(" ").
	_, _ = sess.Write([]byte("echo 'A"))
	if !tp.handleInput(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeySpace}, svc, cfg) {
		t.Fatal("expected KeySpace InputKeyDown to be handled")
	}
	// Simulate TypeKey follow-up TextInput(" ") before KeyUp -> must NOT double-write space!
	_ = tp.handleInput(ui.InputEvent{Kind: ui.InputText, Text: " "}, svc, cfg)
	_ = tp.handleInput(ui.InputEvent{Kind: ui.InputKeyUp, Key: ui.KeySpace}, svc, cfg)
	_, _ = sess.Write([]byte("B'\r"))

	waitForTermText := func(substr string) bool {
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			snap := sess.Snapshot()
			var all strings.Builder
			for r := 0; r < snap.Rows; r++ {
				all.WriteString(snap.LineText(r))
				all.WriteByte('\n')
			}
			if strings.Contains(all.String(), substr) {
				return true
			}
			time.Sleep(25 * time.Millisecond)
		}
		return false
	}
	if !waitForTermText("A B") {
		t.Fatalf("expected terminal output to contain 'A B' with single space")
	}

	// 2b. Full AppState.View + ui.NewTester end-to-end KeySpace & KeyEnter delivery!
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	tester.Frame()
	tester.Type("printf")
	tester.TypeKey(0, ui.KeySpace, " ")
	tester.Type("'X%sY\\n'")
	tester.TypeKey(0, ui.KeySpace, " ")
	tester.Type("OK")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !waitForTermText("XOKY") {
		snap := sess.Snapshot()
		var dump strings.Builder
		for r := 0; r < snap.Rows; r++ {
			dump.WriteString(snap.LineText(r))
			dump.WriteByte('\n')
		}
		t.Fatalf("expected end-to-end AppState.View terminal KeySpace + KeyEnter to execute printf, screen:\n%s", dump.String())
	}

	// 3. Scrollback projection & native InputCommand copy/paste!
	term := sess.Terminal()
	term.Feed([]byte("\r\n"))
	for i := 0; i < 65; i++ {
		term.Feed([]byte(fmt.Sprintf("SCROLL_LINE_%02d\r\n", i)))
	}
	snap := sess.Snapshot()
	if snap.ScrollbackLen < 5 {
		t.Fatalf("expected scrollback populated, got len=%d", snap.ScrollbackLen)
	}
	// Scroll back by 5 lines and select visible row 0 via unified viewRowToBufferRow.
	tp.mu.Lock()
	tp.scrollOffset = 5
	bufRow := viewRowToBufferRow(0, snap, tp.scrollOffset)
	tp.hasSel = true
	tp.selR0, tp.selC0, tp.selR1, tp.selC1 = bufRow, 0, bufRow, 13
	tp.mu.Unlock()
	wantScrollLine := strings.TrimSpace(selectedTextInBuffer(term, snap, bufRow, 0, bufRow, 13))
	if !strings.HasPrefix(wantScrollLine, "SCROLL_LINE_") {
		t.Fatalf("expected scrolled-back selection to match scrollback line, got %q", wantScrollLine)
	}
	if !tp.handleInput(ui.InputEvent{Kind: ui.InputCommand, Text: "copy"}, svc, cfg) {
		t.Fatal("expected InputCommand copy to succeed")
	}
	if len(copied) != 1 || copied[0] != wantScrollLine {
		t.Fatalf("InputCommand copy wrote %v, want [%q]", copied, wantScrollLine)
	}
	if !tp.handleInput(ui.InputEvent{Kind: ui.InputCommand, Text: "paste"}, svc, cfg) {
		t.Fatal("expected InputCommand paste to succeed")
	}

	// 4. A foreground child requires the explicit confirmation button.
	// Enable POSIX job control (-m) so /bin/sh places the foreground job in its own process group.
	_, _ = sess.Write([]byte("set -m\rsleep 30\r"))
	fgDeadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(fgDeadline) && !tp.hasForegroundChild() {
		time.Sleep(25 * time.Millisecond)
	}
	var termColName string
	for _, c := range app.Workspace.Columns() {
		if c.Page.ID == termID {
			termColName = columnName(c.ID)
			break
		}
	}
	if tp.hasForegroundChild() {
		app.closeColumn(termColName)
		if _, stillOpen := app.terminals[termID]; !stillOpen {
			t.Fatal("expected ConfirmClose to hold terminal open on first close while foreground job runs")
		}
		if !tp.isConfirmClosePending() {
			t.Fatal("expected confirmClosePending=true after first close attempt")
		}
		tester := ui.NewTester(app.View, 1200, 800)
		tester.Frame()
		if !tester.HasText(locales.TerminalCloseConfirm()) {
			t.Fatalf("expected inline TerminalCloseConfirm bar rendered")
		}
		// Repeated close requests must never act as the destructive button.
		app.closeColumn(termColName)
		if !sess.Alive() || !tp.isConfirmClosePending() {
			t.Fatal("a repeated close request bypassed foreground-job protection")
		}
		app.confirmColumnClose(termColName)
		if _, stillOpen := app.terminals[termID]; stillOpen {
			t.Fatal("explicitly confirming must close the terminal")
		}
	} else {
		app.closeColumn(termColName)
	}

	// 5. Splitting a terminal column spawns a fresh independent terminal PageID (never duplicates PageID).
	beforeTerms := len(app.terminals)
	t1, err := app.OpenTerminal(true)
	if err != nil {
		t.Fatal(err)
	}
	var t1Col string
	for _, c := range app.Workspace.Columns() {
		if c.Page.ID == t1 {
			t1Col = columnName(c.ID)
			break
		}
	}
	app.splitColumn(t1Col)
	if len(app.terminals) != beforeTerms+2 {
		t.Fatalf("expected splitting terminal to spawn %d independent terminal panes, got %d", beforeTerms+2, len(app.terminals))
	}

	// 6. Replacing a terminal tab via OpenInPlace closes its PTY via reconcileCustomPanes!
	for _, c := range app.Workspace.Columns() {
		if c.Page.ID == t1 {
			_ = app.Workspace.Focus(c.ID)
			break
		}
	}
	tp1 := app.terminals[t1]
	if _, err := app.openDiskFileWithMode(otherNote, openInPlace); err != nil {
		t.Fatal(err)
	}
	if _, stillTracked := app.terminals[t1]; stillTracked {
		t.Fatal("expected replaced terminal tab to be removed by reconcileCustomPanes")
	}
	tp1.mu.Lock()
	sessAfter := tp1.session
	tp1.mu.Unlock()
	if sessAfter != nil {
		t.Fatal("expected replaced terminal PTY session to be closed")
	}
}

func TestRound5IPCShutdownWithInFlightRequestNoDeadlock(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	app.ipcForceQueue = true

	// 1. Verify drainIPCRequests executes queued requests on View().
	resCh := make(chan ipc.Response, 1)
	go func() {
		resCh <- app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionFocus})
	}()
	// Wait until queued, then pump one View() frame.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.ipcMu.Lock()
		n := len(app.ipcPending)
		app.ipcMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	select {
	case resp := <-resCh:
		if !resp.OK {
			t.Fatalf("expected queued IPC focus to succeed on View(), got %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("queued IPC focus timed out waiting for drainIPCRequests")
	}

	// 2. Now enqueue another IPC request WITHOUT pumping View() and call app.Close()!
	// Must NOT deadlock and must unblock the in-flight request cleanly.
	inFlightCh := make(chan ipc.Response, 1)
	go func() {
		inFlightCh <- app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionFocus})
	}()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.ipcMu.Lock()
		n := len(app.ipcPending)
		app.ipcMu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- app.Close()
	}()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("app.Close failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("DEADLOCK: app.Close() blocked with in-flight IPC request")
	}
	select {
	case resp := <-inFlightCh:
		if resp.OK || resp.Error == "" {
			t.Fatalf("expected closing error response for cancelled IPC request, got %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight IPC request did not unblock on app.Close()")
	}
}

func TestRound5LinkInsertRefDefUndoFileURLAndFIFO(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	// 1. file:// URL must NOT be double-decoded.
	gotPath, gotFrag := parseLocalLinkTarget("file:///vault/100%2520Note.md#sec%25201")
	if gotPath != "/vault/100%20Note.md" || gotFrag != "sec%201" {
		t.Fatalf("parseLocalLinkTarget double-decoded file:// URL: path=%q frag=%q", gotPath, gotFrag)
	}

	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "RefTest.md")
	initialMD := strings.Join([]string{
		"# Title",
		"",
		"Plain word and [first][docs] plus [second][DOCS].",
		"",
		"[docs]: https://example.com/v1",
		"",
	}, "\n")
	if err := os.WriteFile(notePath, []byte(initialMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	el := app.frontEditor()

	// 2. Insert link on plain text selection via ⌘⇧K (keymap.EditLink)!
	snap := el.Editor.Engine.Snapshot()
	var paraSlot doc.SlotRef
	for _, ch := range snap.Root().Slot(0).Children() {
		if ch.Kind() == profile.Paragraph && strings.Contains(ch.Text(), "Plain word") {
			paraSlot = doc.SlotRef{Node: ch.ID(), Slot: 0}
			break
		}
	}
	if paraSlot.Node == 0 {
		t.Fatal("missing paragraph")
	}
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, 0))}, time.Now())
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, 5)), Extend: true}, time.Now())
	if !app.commandState(keymap.EditLink, "").Enabled {
		t.Fatal("expected EditLink enabled on plain text selection")
	}
	if err := app.routeCommand(keymap.EditLink); err != nil {
		t.Fatal(err)
	}
	if !app.linkPopoverOpen() || !app.linkPopover.insertMode {
		t.Fatal("expected link popover open in insertMode")
	}
	app.linkPopover.target = "https://inserted.example"
	if !app.commitLinkPopover() {
		t.Fatal("commitLinkPopover insert on selection failed")
	}
	// Verify "Plain" now carries MarkLink("https://inserted.example").
	snap = el.Editor.Engine.Snapshot()
	pNode, _ := snap.Node(paraSlot.Node)
	if lm, ok := pNode.Slot(0).Content().Slice(0, 1)[0].Marks.Get(profile.MarkLink); !ok || profile.LinkTarget(lm) != "https://inserted.example" {
		t.Fatalf("expected MarkLink on selected 'Plain', got ok=%v mark=%+v", ok, lm)
	}

	// 3. Insert link on empty collapsed caret!
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, 10))}, time.Now())
	if err := app.routeCommand(keymap.EditLink); err != nil {
		t.Fatal(err)
	}
	app.linkPopover.target = "https://caret.example"
	if !app.commitLinkPopover() {
		t.Fatal("commitLinkPopover insert on empty caret failed")
	}
	snap = el.Editor.Engine.Snapshot()
	pNode, _ = snap.Node(paraSlot.Node)
	if !strings.Contains(pNode.Text(), "https://caret.example") {
		t.Fatalf("expected inserted link text at caret, got %q", pNode.Text())
	}

	// 4. Reference-link edit updates BOTH refdef AND all sharing MarkLink spans in ONE undoable transaction
	//    WITHOUT wiping prior Undo history!
	snap = el.Editor.Engine.Snapshot()
	pNode, _ = snap.Node(paraSlot.Node)
	firstPos := strings.Index(pNode.Text(), "first") + 2
	el.Editor.Do(vocab.Place{Stop: doc.CaretAt(doc.At(paraSlot, firstPos))}, time.Now())
	if err := app.routeCommand(keymap.EditLink); err != nil {
		t.Fatal(err)
	}
	if !app.linkPopoverOpen() || app.linkPopover.insertMode {
		t.Fatal("expected edit mode popover on reference link")
	}
	app.linkPopover.target = "https://example.com/v2"
	if !app.commitLinkPopover() {
		t.Fatal("commitLinkPopover refdef update failed")
	}
	rawAfter, err := markdown.SerializeRoundTrip(el.Editor.Engine.Snapshot(), sess.sourceMap, markdown.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawAfter), "[docs]: https://example.com/v2") {
		t.Fatalf("expected refdef updated to v2, got:\n%s", string(rawAfter))
	}
	// Verify BOTH [first][docs] and [second][DOCS] carry updated target v2 in engine AST.
	v2Count := 0
	for _, ch := range el.Editor.Engine.Snapshot().Root().Slot(0).Children() {
		if ch.Kind() == profile.Paragraph {
			ch.Slot(0).Content().Each(func(_ int, it doc.Item) bool {
				if it.Marks != nil {
					if lm, ok := it.Marks.Get(profile.MarkLink); ok && profile.LinkTarget(lm) == "https://example.com/v2" {
						v2Count++
					}
				}
				return true
			})
		}
	}
	if v2Count < 2 {
		t.Fatalf("expected both [first][docs] and [second][DOCS] updated to v2, got count=%d", v2Count)
	}
	// Single Undo reverts BOTH refdef AND MarkLink spans back to v1!
	el.Editor.Do(vocab.Undo{}, time.Now())
	rawUndone, err := markdown.SerializeRoundTrip(el.Editor.Engine.Snapshot(), sess.sourceMap, markdown.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(rawUndone), "[docs]: https://example.com/v1") {
		t.Fatalf("expected 1x Undo to revert refdef back to v1, got:\n%s", string(rawUndone))
	}
	// Prior Undo history (the caret link insert) is STILL preserved!
	el.Editor.Do(vocab.Undo{}, time.Now())
	rawUndone2, _ := markdown.SerializeRoundTrip(el.Editor.Engine.Snapshot(), sess.sourceMap, markdown.Options{})
	if strings.Contains(string(rawUndone2), "https://caret.example") {
		t.Fatalf("expected prior Undo history preserved after refdef edit, got:\n%s", string(rawUndone2))
	}

	// 5. Reject non-regular files (FIFO/named pipe) before opening local Markdown links.
	if runtime.GOOS != "windows" {
		fifoPath := filepath.Join(vaultDir, "pipe.md")
		if mkErr := exec.Command("mkfifo", fifoPath).Run(); mkErr == nil {
			if _, openErr := app.openDiskFileWithMode(fifoPath, openInPlace); openErr == nil {
				t.Fatal("expected openDiskFileWithMode to reject FIFO pipe.md")
			}
		}
	}
}

func TestRound5BrowserClipContainmentOmnibarRaceVideoWatchURLAndReadOnlyReader(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(vaultDir, "Home.md"), []byte("# Home\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	gate := make(chan struct{})
	sampleHTML := `<!doctype html><html><head><title>Clip Test</title></head><body>
		<article>
			<h1>Heading One</h1>
			<pre><code class="language-go">fmt.Println("hi")</code></pre>
			<iframe src="https://www.youtube.com/embed/abc123XYZ00" title="Video Demo"></iframe>
		</article>
	</body></html>`
	app.browserTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
		<-gate
		return &http.Response{
			StatusCode: 200,
			Header:     http.Header{"Content-Type": []string{"text/html; charset=utf-8"}},
			Body:       io.NopCloser(bytes.NewBufferString(sampleHTML)),
			Request:    req,
		}, nil
	})

	pageID, err := app.OpenBrowser("https://example.com/start", false)
	if err != nil {
		t.Fatal(err)
	}
	bp := app.browsers[pageID]
	// Simulate user typing a new URL in the omnibar while background fetch is still in flight.
	bp.addressInput = "https://user-typing.example"
	bp.omnibarEditGen++
	close(gate)

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		bp.mu.Lock()
		done := !bp.loading && bp.page != nil
		bp.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	if bp.addressInput != "https://user-typing.example" {
		t.Fatalf("background fetch overwrote user-edited omnibar: got %q", bp.addressInput)
	}
	if bp.readerEl == nil || !bp.readerEl.ReadOnlyReader {
		t.Fatal("expected Lite Browser reader page.Element to have ReadOnlyReader=true")
	}

	// Video Poster Card "Play here" uses WatchURL explicitly, NOT overwritten by bp.page.FinalURL.
	watchURL := "https://www.youtube.com/watch?v=abc123XYZ00"
	bp.switchToWebURL(watchURL)
	if bp.currentURL() != watchURL {
		t.Fatalf("switchToWebURL currentURL = %q, want %q", bp.currentURL(), watchURL)
	}

	// Splitting browser spawns a fresh independent browser PageID.
	var brCol string
	for _, c := range app.Workspace.Columns() {
		if c.Page.ID == pageID {
			brCol = columnName(c.ID)
			break
		}
	}
	app.splitColumn(brCol)
	if len(app.browsers) != 2 {
		t.Fatalf("expected splitting browser to spawn 2 independent browsers, got %d", len(app.browsers))
	}

	// Clip containment: invalid ClipFolder ("../escape") must be rejected.
	app.Product.Toolkit.Browser.ClipFolder = "../escape"
	if _, err := bp.clipToVault(); err == nil {
		t.Fatal("expected clipToVault to reject escaping ClipFolder '../escape'")
	}

	// Clip containment: symlink pointing outside vault inside Clippings must fail via os.OpenRoot.
	outsideDir := t.TempDir()
	app.Product.Toolkit.Browser.ClipFolder = "EscapeLink"
	if err := os.Symlink(outsideDir, filepath.Join(vaultDir, "EscapeLink")); err == nil {
		if _, err := bp.clipToVault(); err == nil {
			t.Fatal("expected os.OpenRoot clipToVault to reject symlink escaping vault root")
		}
	}

	// Clip EACCES must fail immediately without hanging in a retry loop!
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		roDir := filepath.Join(vaultDir, "ReadOnlyClips")
		if err := os.MkdirAll(roDir, 0o555); err == nil {
			t.Cleanup(func() { _ = os.Chmod(roDir, 0o755) })
			app.Product.Toolkit.Browser.ClipFolder = "ReadOnlyClips"
			bp.mu.Lock()
			bp.page = &litebrowser.Page{Title: "Blocked Clip", FinalURL: "https://example.com", Markdown: "Hello"}
			bp.mu.Unlock()
			doneCh := make(chan error, 1)
			go func() {
				_, cerr := bp.clipToVault()
				doneCh <- cerr
			}()
			select {
			case cerr := <-doneCh:
				if cerr == nil {
					t.Fatal("expected EACCES error clipping into read-only folder")
				}
			case <-time.After(2 * time.Second):
				t.Fatal("clipToVault hung on read-only folder (EACCES)")
			}
		}
	}
}

func TestRound5FileTreeDragExclusionRevealFoldersAndDeltaAttachment(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	nestedDir := filepath.Join(vaultDir, "docs", "guides")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	note1 := filepath.Join(vaultDir, "Root.md")
	note2 := filepath.Join(nestedDir, "Guide.md")
	_ = os.WriteFile(note1, []byte("# Root\n"), 0o644)
	_ = os.WriteFile(note2, []byte("# Guide\n"), 0o644)
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenDiskFile(note1, false); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// 1. Source-window exclusion: while pointer is inside Floating File Tree bounds,
	//    Desk drop zones underneath must NOT be targeted.
	app.fileTree.winBoundsHook = func() (float32, float32, float32, float32, bool) {
		return 100, 100, 300, 600, true
	}
	app.fileTree.mainBoundsHook = func() (float32, float32, float32, float32, bool) {
		return 0, 0, 1200, 800, true
	}
	app.beginFileTreeNoteDrag(note2, "Guide")
	app.updateFileTreeDragAt(150, 200) // inside File Tree window [0..300, 0..600)
	if app.commitFileTreeNoteDrag() {
		t.Fatal("expected drag released inside File Tree window bounds NOT to drop onto Desk underneath")
	}

	// 2. revealPathInFileTree selects nested folders AND returns false for unmounted paths.
	if !app.revealPathInFileTree(nestedDir) {
		t.Fatalf("expected revealPathInFileTree(%q) to find and select nested folder", nestedDir)
	}
	rows := app.materializeFileTreeRows()
	if app.fileTree.selectedIdx < 0 || app.fileTree.selectedIdx >= len(rows) {
		t.Fatalf("invalid selectedIdx=%d len=%d", app.fileTree.selectedIdx, len(rows))
	}
	selRow := rows[app.fileTree.selectedIdx]
	if selRow.Kind != fileTreeRowFolder || filepath.ToSlash(selRow.RelPath) != "docs/guides" {
		t.Fatalf("expected folder row 'docs/guides' selected, got %+v", selRow)
	}
	unmounted := filepath.Join(t.TempDir(), "Missing.md")
	if app.revealPathInFileTree(unmounted) {
		t.Fatal("expected revealPathInFileTree to return false for unmounted path")
	}
	if resp := app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionReveal, Path: unmounted}); resp.OK {
		t.Fatalf("expected IPC reveal for unmounted path to return OK=false, got %+v", resp)
	}

	// 3. vault.DeltaAttachment bumps vaultRev immediately!
	beforeRev := app.vaultRev()
	app.handleVaultDeltas([]vault.WatchDelta{{
		VaultRoot: vaultDir,
		Path:      filepath.Join(vaultDir, "Report.pdf"),
		Op:        vault.DeltaAttachment,
	}})
	if afterRev := app.vaultRev(); afterRev <= beforeRev {
		t.Fatalf("expected DeltaAttachment to bump vaultRev: before=%d after=%d", beforeRev, afterRev)
	}
}
