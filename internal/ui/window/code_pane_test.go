package window

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

func TestCodeEditingOpsIndentCommentMoveAutoCloseAndHistory(t *testing.T) {
	buf := ui.NewTextBuffer("func main() {}")

	// 1. Enter between {} expands into indented 3-line block.
	caret := len("func main() {")
	ns, ne := codeEditNewLine(buf, caret, caret, true, 4)
	want := "func main() {\n\t\n}"
	if buf.String() != want || ns != len("func main() {\n\t") || ne != ns {
		t.Fatalf("codeEditNewLine = %q (%d,%d), want %q", buf.String(), ns, ne, want)
	}

	// 2. Multi-line indent and unindent.
	buf.Set("a\nb\nc")
	ns, ne = codeEditIndent(buf, 0, len("a\nb"), false, false, 2)
	if buf.String() != "  a\n  b\nc" {
		t.Fatalf("multi-line indent = %q", buf.String())
	}
	ns, ne = codeEditIndent(buf, ns, ne, true, false, 2)
	if buf.String() != "a\nb\nc" {
		t.Fatalf("multi-line unindent = %q", buf.String())
	}

	// 3. Toggle comment round-trip (Go // and Python #).
	buf.Set("  x := 1\n  y := 2")
	ns, ne = codeEditToggleComment(buf, 0, buf.Len(), "go")
	if buf.String() != "  // x := 1\n  // y := 2" {
		t.Fatalf("comment go = %q", buf.String())
	}
	_, _ = codeEditToggleComment(buf, ns, ne, "go")
	if buf.String() != "  x := 1\n  y := 2" {
		t.Fatalf("uncomment go = %q", buf.String())
	}
	buf.Set("print(1)")
	_, _ = codeEditToggleComment(buf, 0, 0, "python")
	if buf.String() != "# print(1)" {
		t.Fatalf("comment python = %q", buf.String())
	}

	// 4. Move lines up/down.
	buf.Set("one\ntwo\nthree")
	ns, ne, moved := codeEditMoveLines(buf, 4, 7, -1)
	if !moved || buf.String() != "two\none\nthree" || ns != 0 || ne != 3 {
		t.Fatalf("move up = %q (%d,%d,%v)", buf.String(), ns, ne, moved)
	}
	ns, ne, moved = codeEditMoveLines(buf, ns, ne, +1)
	if !moved || buf.String() != "one\ntwo\nthree" {
		t.Fatalf("move down = %q (%d,%d,%v)", buf.String(), ns, ne, moved)
	}

	// 5. Auto-close and backspace pair.
	buf.Set("foo")
	ns, ne, ok := codeEditAutoClose(buf, 3, 3, '(')
	if !ok || buf.String() != "foo()" || ns != 4 || ne != 4 {
		t.Fatalf("autoClose '(' = %q (%d,%d,%v)", buf.String(), ns, ne, ok)
	}
	ns, ne, ok = codeEditBackspacePair(buf, 4, 4)
	if !ok || buf.String() != "foo" || ns != 3 || ne != 3 {
		t.Fatalf("backspacePair = %q (%d,%d,%v)", buf.String(), ns, ne, ok)
	}

	// 6. Line/Col mapping & Find matches.
	sample := "alpha\nbeta alpha\ngamma"
	if off := codeOffsetForLineCol(sample, 2, 6); sample[off:off+5] != "alpha" {
		t.Fatalf("codeOffsetForLineCol(2,6) -> %q", sample[off:])
	}
	if ln, col := codeLineColForOffset(sample, 11); ln != 2 || col != 6 {
		t.Fatalf("codeLineColForOffset(11) = (%d,%d), want (2,6)", ln, col)
	}
	if matches := codeFindMatches(sample, "ALPHA", false); len(matches) != 2 {
		t.Fatalf("codeFindMatches = %v, want 2 matches", matches)
	}

	// 7. Snapshot-based undo/redo history.
	buf.Set("first")
	var hist codeHistory
	hist.push(buf.Snapshot(), [2]int{5, 5}, time.Now(), false)
	buf.Set("second")
	if sel, ok := hist.doUndo(buf, [2]int{6, 6}); !ok || buf.String() != "first" || sel != [2]int{5, 5} {
		t.Fatalf("undo failed: %q sel=%v ok=%v", buf.String(), sel, ok)
	}
	if sel, ok := hist.doRedo(buf, [2]int{5, 5}); !ok || buf.String() != "second" || sel != [2]int{6, 6} {
		t.Fatalf("redo failed: %q sel=%v ok=%v", buf.String(), sel, ok)
	}
}

func TestCodeDocManualSaveAndExternalReloadOrConflict(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "app.go")
	if err := os.WriteFile(path, []byte("package main\r\n\r\nfunc main() {}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	doc, err := loadCodeDoc(path, false)
	if err != nil {
		t.Fatalf("loadCodeDoc: %v", err)
	}
	if doc.dirty() || !doc.crlf || !doc.useTabs || doc.language != "go" {
		t.Fatalf("unexpected doc metadata: dirty=%v crlf=%v useTabs=%v lang=%q", doc.dirty(), doc.crlf, doc.useTabs, doc.language)
	}

	// External disk edit while CLEAN silently reloads.
	future := time.Now().Add(2 * time.Second)
	if err := os.WriteFile(path, []byte("package main\r\n\r\nfunc updated() {}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, future, future)
	reloaded, conflict := doc.checkExternalChange(true)
	if !reloaded || conflict || !strings.Contains(doc.buf.String(), "updated") {
		t.Fatalf("expected silent reload on clean buffer: reloaded=%v conflict=%v text=%q", reloaded, conflict, doc.buf.String())
	}

	// Local edit marks buffer dirty (manual save — disk untouched!).
	doc.buf.Set("package main\n\nfunc localEdit() {}\n")
	if !doc.dirty() {
		t.Fatal("edited codeDoc should report dirty=true before manual save")
	}

	// External disk edit while DIRTY raises conflict without overwriting buffer.
	future2 := future.Add(2 * time.Second)
	if err := os.WriteFile(path, []byte("package main\r\n\r\nfunc diskEdit() {}\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_ = os.Chtimes(path, future2, future2)
	reloaded, conflict = doc.checkExternalChange(true)
	if reloaded || !conflict || !doc.externalConflict || !strings.Contains(doc.buf.String(), "localEdit") {
		t.Fatalf("dirty external change must raise conflict and keep local buffer: reloaded=%v conflict=%v text=%q", reloaded, conflict, doc.buf.String())
	}

	// Manual save writes atomically with original CRLF line endings and clears dirty/conflict.
	if err := doc.save(); err != nil {
		t.Fatalf("doc.save: %v", err)
	}
	if doc.dirty() || doc.externalConflict {
		t.Fatal("save must clear dirty and externalConflict")
	}
	onDisk, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(onDisk) != "package main\r\n\r\nfunc localEdit() {}\r\n" {
		t.Fatalf("saved bytes = %q, want CRLF-preserved localEdit", string(onDisk))
	}
}

func TestCodeHighlighterLimnTokenization(t *testing.T) {
	src := "package main\n// comment\nfunc greet() string { return \"hi\" }\n"
	lexed := lexCodeLines(src, "go")
	if len(lexed) < 3 {
		t.Fatalf("expected >=3 lexed lines, got %d", len(lexed))
	}
	if len(lexed[0].tokens) == 0 || len(lexed[1].tokens) == 0 || len(lexed[2].tokens) == 0 {
		t.Fatalf("expected Go syntax tokens on all lines: %+v", lexed)
	}

	hl := newCodeHighlighter("go", nil)
	hl.lines = lexed
	hl.base = 0
	semantic := theme.DefaultSettings().Semantic()
	ranges := hl.rangesForVisible(src, codeLineByteStarts(src), 0, 2, semantic)
	if len(ranges) == 0 {
		t.Fatal("expected non-empty ui.TextRange spans for visible Go lines")
	}
}

func TestCodePaneIPCOpenBesideTerminalSlideFloatDockAndWait(t *testing.T) {
	app, _ := setupRound6TagVault(t, map[string]string{
		"Note.md": "# Note\n",
	}, nil)

	codeDir := t.TempDir()
	fileA := filepath.Join(codeDir, "alpha.go")
	fileB := filepath.Join(codeDir, "beta.ts")
	if err := os.WriteFile(fileA, []byte("package main\n\nfunc alpha() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileB, []byte("export const beta = 42\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Open a terminal pane to act as the CLI intermediary.
	// No user shell or startup files are needed for this routing test.
	t.Setenv("SHELL", "/bin/cat")
	termPage, err := app.OpenTerminal(false)
	if err != nil {
		t.Fatalf("OpenTerminal: %v", err)
	}
	termSource := sheetName(termPage)

	// 1. Invoke IPC ActionCode from terminal -> opens code pane BESIDE terminal (terminal untouched).
	resp := app.handleIPCRequest(context.Background(), ipc.Request{
		Action:     ipc.ActionCode,
		Path:       fileA,
		Line:       3,
		Col:        6,
		SourcePage: termSource,
	})
	if !resp.OK {
		t.Fatalf("IPC ActionCode fileA failed: %+v", resp)
	}
	if _, ok := app.terminals[termPage]; !ok {
		t.Fatal("originating terminal pane must remain open")
	}
	cpA, ok := app.activeCodePane()
	if !ok || cpA.doc.path != fileA {
		t.Fatalf("expected active code pane for %s, got %+v", fileA, cpA)
	}

	// 2. Invoke IPC ActionCode for a 2nd code file -> slides into a local PaneStrip alongside alpha.go!
	resp = app.handleIPCRequest(context.Background(), ipc.Request{
		Action:     ipc.ActionCode,
		Path:       fileB,
		SourcePage: termSource,
	})
	if !resp.OK {
		t.Fatalf("IPC ActionCode fileB failed: %+v", resp)
	}
	paneTerm := app.paneIDForPage(termPage)
	paneA := app.paneIDForPage(cpA.pageID)
	cpBInit, ok := app.activeCodePane()
	if !ok || cpBInit.doc.path != fileB {
		t.Fatalf("expected active code pane for %s, got %+v", fileB, cpBInit)
	}
	paneB := app.paneIDForPage(cpBInit.pageID)
	if app.Workspace.PaneInStrip(paneTerm) {
		t.Fatal("originating terminal pane should stay pinned outside the code sliding strip")
	}
	if !app.Workspace.PaneInStrip(paneA) || !app.Workspace.PaneInStrip(paneB) {
		t.Fatalf("expected alpha.go and beta.ts to share a local PaneStrip, tree=%#v", app.Workspace.Tree())
	}

	// 3. Render a frame through AppState.View + CustomPaneView cleanly.
	tester := ui.NewTester(func(c *ui.Context) { app.View(c) }, 1200, 800)
	tester.Frame()
	tester.Frame()

	// 4. Manual edit + dirty close protection + manual SaveActiveDiskSheet (⌘S).
	cpB, ok := app.activeCodePane()
	if !ok || cpB.doc.path != fileB {
		t.Fatalf("expected active code pane beta.ts, got %+v", cpB)
	}
	cpB.doc.buf.Set("export const beta = 99\n")
	if !cpB.doc.dirty() {
		t.Fatal("expected dirty beta.ts after edit")
	}
	// First close attempt on dirty code pane arms inline confirmation instead of discarding.
	frontCol, _ := app.Workspace.Front()
	app.closeColumn(columnName(frontCol))
	if !cpB.confirmClosePending {
		t.Fatal("closing dirty code pane must trigger confirmClosePending")
	}
	app.closeColumn(columnName(frontCol))
	if _, stillOpen := app.codes[cpB.pageID]; !stillOpen {
		t.Fatal("dirty code pane should remain open until confirmed or saved")
	}
	// ⌘S saves manually to disk and clears dirty + confirmation.
	if err := app.SaveActiveDiskSheet(); err != nil {
		t.Fatalf("SaveActiveDiskSheet on code pane: %v", err)
	}
	if cpB.doc.dirty() || cpB.confirmClosePending {
		t.Fatal("SaveActiveDiskSheet must clear dirty and confirmClosePending")
	}
	savedBytes, _ := os.ReadFile(fileB)
	if string(savedBytes) != "export const beta = 99\n" {
		t.Fatalf("disk content after SaveActiveDiskSheet = %q", string(savedBytes))
	}

	// Detaching/docking a dirty editor must not replace its page, column or history.
	id := cpB.pageID
	cpB.doc.hist.push(cpB.doc.buf.Snapshot(), [2]int{7, 12}, time.Now(), false)
	cpB.doc.buf.Set("export const beta = 123\n")
	fp, err := app.floatColumn(frontCol)
	if err != nil {
		t.Fatal(err)
	}
	if fp.tab.SheetID != id || fp.tab.ColumnID != frontCol || app.codes[id] != cpB {
		t.Fatal("floating replaced the code editor or column")
	}
	if err := app.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	if pg, ok := app.Workspace.ColumnPage(frontCol); !ok || pg != id || cpB.pageID != id {
		t.Fatal("docking replaced the original column or page")
	}
	if cpB.doc.buf.String() != "export const beta = 123\n" {
		t.Fatalf("unsaved text lost across float/dock: %q", cpB.doc.buf.String())
	}
	if sel, ok := cpB.doc.hist.doUndo(cpB.doc.buf, [2]int{}); !ok || sel != [2]int{7, 12} || cpB.doc.buf.String() != "export const beta = 99\n" {
		t.Fatalf("undo after docking: selection=%v, text=%q", sel, cpB.doc.buf.String())
	}

	// 6. ActionCode with Wait=true blocks until the code pane closes.
	// Just as in the native event loop, only this goroutine may change the
	// workspace. Drain until the request has actually focused fileA.
	app.ipcForceQueue = true
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	waitDone := make(chan ipc.Response, 1)
	go func() {
		waitDone <- app.handleIPCRequest(ctx, ipc.Request{
			Action: ipc.ActionCode,
			Path:   fileA,
			Wait:   true,
		})
	}()
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	for {
		app.drainIPCRequests()
		if front, _ := app.activeCodePane(); front == cpA {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("wait request never focused fileA")
		case <-tick.C:
		}
	}
	select {
	case r := <-waitDone:
		t.Fatalf("Wait=true returned prematurely: %+v", r)
	default:
	}
	// Close fileA's column -> unblocks --wait cleanly!
	for _, col := range app.Workspace.Columns() {
		if col.Page.ID == cpA.pageID {
			app.closeColumn(columnName(col.ID))
			break
		}
	}
	select {
	case r := <-waitDone:
		if !r.OK {
			t.Fatalf("Wait=true returned error: %+v", r)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Wait=true did not unblock after code pane closed")
	}
}
