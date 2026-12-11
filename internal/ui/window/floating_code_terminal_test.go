package window

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/terminal"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestFloatingCodeManualCloseAndWait(t *testing.T) {
	for _, save := range []bool{false, true} {
		label := locales.CodeDiscard()
		if save {
			label = locales.CodeSaveAndClose()
		}
		t.Run(label, func(t *testing.T) {
			app := openNotebookApp(t, t.TempDir())
			front, _ := app.Workspace.Front()
			before := app.Workspace.Columns()
			path := filepath.Join(t.TempDir(), "edit.txt")
			if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
				t.Fatal(err)
			}
			cp, wait, err := app.OpenCodeFile(codeOpenOptions{Path: path, Float: true})
			if err != nil {
				t.Fatal(err)
			}
			fp := app.floatingForPage(cp.pageID)
			if col, ok := app.Workspace.Front(); !ok || col != front || !slices.Equal(before, app.Workspace.Columns()) || fp == nil {
				t.Fatal("opening a new floating file disturbed the Desk or failed to create its host")
			}
			again, wait2, err := app.OpenCodeFile(codeOpenOptions{Path: path, Float: true})
			if err != nil || again != cp || app.floatingForPage(cp.pageID) != fp {
				t.Fatalf("reopening a floating file must reuse its editor and host: %v", err)
			}
			cp.doc.buf.Set("edited")
			tester := ui.NewTester(func(c *ui.Context) {
				app.renderFloatingCode(c, fp, shell.PaneFrame{Width: 760, Height: 520, Theme: app.Shell.Settings.Semantic(), Focus: true})
			}, 760, 520)
			for range 2 {
				app.requestFloatingClose(fp)
			}
			tester.Frame()
			if err := tester.Click(locales.Cancel()); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			if cp.confirmClosePending || app.floatingForPage(cp.pageID) != fp || cp.doc.buf.String() != "edited" {
				t.Fatal("cancel did not preserve the dirty editor")
			}
			select {
			case <-wait:
				t.Fatal("cancel released --wait")
			default:
			}
			app.requestFloatingClose(fp)
			tester.Frame()
			if save {
				// A directory at the destination makes atomic replacement fail,
				// even when the tests run with elevated filesystem privileges.
				if err := os.Rename(path, path+".original"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := tester.Click(label); err != nil {
					t.Fatal(err)
				}
				tester.Frame()
				if cp.doc.saveErr == nil || !cp.confirmClosePending || app.floatingForPage(cp.pageID) != fp {
					t.Fatal("a failed save must keep the editable file open")
				}
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Rename(path+".original", path); err != nil {
					t.Fatal(err)
				}
			}
			if err := tester.Click(label); err != nil {
				t.Fatal(err)
			}
			tester.Frame()
			for _, ch := range []<-chan struct{}{wait, wait2} {
				select {
				case <-ch:
				default:
					t.Fatal("explicit close did not release all waiters")
				}
			}
			want := "original"
			if save {
				want = "edited"
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != want {
				t.Fatalf("after %s: file=%q err=%v", label, b, err)
			}
		})
	}
}

func TestCodeSelectionAndUndoFollowTheColumn(t *testing.T) {
	app := openNotebookApp(t, t.TempDir())
	path := filepath.Join(t.TempDir(), "selection.txt")
	tail := strings.Repeat("\nline", 160)
	if err := os.WriteFile(path, []byte("012345"+tail), 0600); err != nil {
		t.Fatal(err)
	}
	cp, _, err := app.OpenCodeFile(codeOpenOptions{Path: path})
	if err != nil {
		t.Fatal(err)
	}
	col, _ := app.Workspace.Front()
	frame := shell.PaneFrame{Width: 760, Height: 520, Focus: true, Theme: app.Shell.Settings.Semantic()}
	desk := ui.NewTester(func(c *ui.Context) {
		app.codePaneView(c, shell.Page{Column: columnName(col)}, frame)
	}, 760, 520)
	cp.pendingSel = &[2]int{1, 4}
	desk.Frame()
	desk.Wheel(240, 200, 0, 420)
	desk.Advance(time.Second)
	view := cp.views[columnName(col)]
	deskY := view.scroll.Y
	if deskY < frame.Height/2 || view.selection != [2]int{1, 4} {
		t.Fatalf("wanted a viewport scrolled away from its first-line selection: y=%v selection=%v", deskY, view.selection)
	}

	fp, err := app.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	float := ui.NewTester(func(c *ui.Context) { app.renderFloatingCode(c, fp, frame) }, 760, 520)
	float.Frame()
	if view.scroll.Y != deskY {
		t.Fatalf("float revealed the caret instead of preserving y: got %v, want %v", view.scroll.Y, deskY)
	}
	float.Type("X")
	float.Frame()
	if got := cp.doc.buf.String(); got != "0X45"+tail {
		t.Fatalf("typing in moved selection: got %q", got)
	}
	float.Wheel(240, 200, 0, 620)
	float.Advance(time.Second)
	floatY := view.scroll.Y
	if floatY < frame.Height/2 {
		t.Fatalf("floating viewport never moved away from the caret: y=%v", floatY)
	}

	if err := app.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	desk.Frame()
	if view.scroll.Y != floatY {
		t.Fatalf("dock revealed the caret instead of preserving y: got %v, want %v", view.scroll.Y, floatY)
	}
	desk.Key(ui.Cmd, ui.KeyZ)
	desk.Frame()
	if got := cp.doc.buf.String(); got != "012345"+tail {
		t.Fatalf("undo after docking: got %q", got)
	}
}

func TestFloatingSplitCodeFindAndCloseStayInTheirColumn(t *testing.T) {
	app := openNotebookApp(t, t.TempDir())
	cp, done, err := app.OpenCodeFile(codeOpenOptions{Path: filepath.Join(t.TempDir(), "split.txt")})
	if err != nil {
		t.Fatal(err)
	}
	original, _ := app.Workspace.Front()
	app.splitColumn(columnName(original))
	second, _ := app.Workspace.Front()
	fp, err := app.floatColumn(second)
	if err != nil {
		t.Fatal(err)
	}
	frame := shell.PaneFrame{Width: 760, Height: 520, Focus: true, Theme: app.Shell.Settings.Semantic()}
	cp.openFindFor(columnName(second))
	desk := ui.NewTester(func(c *ui.Context) {
		app.codePaneView(c, shell.Page{Column: columnName(original)}, frame)
	}, 760, 520)
	desk.Frame()
	float := ui.NewTester(func(c *ui.Context) { app.renderFloatingCode(c, fp, frame) }, 760, 520)
	float.Frame()
	if _, found := desk.Find(locales.CodeFindPlaceholder()); found || !float.Focused(locales.CodeFindPlaceholder()) {
		t.Fatal("Find must focus the floating field without opening one on the Desk")
	}
	cp.doc.buf.Set("keep in Desk editor")
	app.requestFloatingClose(fp)
	if app.floatingForPage(cp.pageID) != nil || app.codes[cp.pageID] != cp || !cp.doc.dirty() {
		t.Fatal("closing just the split lost the remaining dirty editor")
	}
	select {
	case <-done:
		t.Fatal("closing a duplicate view incorrectly released --wait")
	default:
	}
}

func TestTerminalPTYInputSurvivesFloatAndDock(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("requires a supported PTY")
	}
	app := openNotebookApp(t, t.TempDir())
	front, _ := app.Workspace.Front()
	updates := make(chan struct{}, 1)
	// A fixed command in a throwaway PTY, with job control to give tr the
	// foreground. Never load the user's login shell, profile or history.
	dir := t.TempDir()
	sess, err := terminal.StartSession(terminal.SessionConfig{
		Shell: "/bin/sh", Args: []string{"-imc", "/usr/bin/tr a-z A-Z; exit $?"}, StartDir: dir,
		Env: []string{"HOME=" + dir, "ENV=/dev/null", "BASH_ENV=/dev/null", "HISTFILE=/dev/null", "LC_ALL=C"},
		OnUpdate: func() {
			select {
			case updates <- struct{}{}:
			default:
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sess.Close() })
	tp := &terminalPane{app: app, session: sess}
	id, err := app.openCustomDeskPage(tp, true)
	if err != nil {
		t.Fatal(err)
	}
	tp.pageID = id
	if app.terminals == nil {
		app.terminals = make(map[workspace.PageID]*terminalPane)
	}
	app.terminals[id] = tp
	col, _ := app.Workspace.Front()
	fp, err := app.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(func(c *ui.Context) {
		app.renderFloatingTerminal(c, fp, shell.PaneFrame{Width: 760, Height: 520, Theme: app.Shell.Settings.Semantic(), Focus: true})
	}, 760, 520)
	tester.Frame()
	tester.Type("floating")
	tester.Key(0, ui.KeyEnter)
	awaitText := func(want string) {
		t.Helper()
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			s := sess.Snapshot()
			for row := range s.Rows {
				if strings.Contains(s.LineText(row), want) {
					return
				}
			}
			select {
			case <-updates:
			case <-timer.C:
				t.Fatalf("original PTY never produced %q", want)
			}
		}
	}
	awaitText("FLOATING")
	if got, _ := app.Workspace.Front(); got != front {
		t.Fatal("typing in the floating PTY changed Desk focus")
	}
	app.requestFloatingClose(fp)
	app.requestFloatingClose(fp)
	tester.Frame()
	if !sess.Alive() || !tester.HasText(locales.TerminalCloseConfirm()) {
		t.Fatal("repeat close did not protect the foreground child")
	}
	if err := tester.Click(locales.Cancel()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if tp.isConfirmClosePending() || !sess.Alive() {
		t.Fatal("cancelling did not preserve the terminal")
	}
	if err := app.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	desk := ui.NewTester(app.View, 1200, 800)
	desk.Frame()
	desk.Type("docked")
	desk.Key(0, ui.KeyEnter)
	awaitText("DOCKED")
	if got, ok := app.Workspace.ColumnPage(col); !ok || got != id || tp.pageID != id {
		t.Fatal("docking changed the terminal identity")
	}
	fp, err = app.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	app.requestFloatingClose(fp)
	tester.Frame()
	if err := tester.Click(locales.Close()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if sess.Alive() {
		t.Fatal("last host close left the PTY running")
	}
}
