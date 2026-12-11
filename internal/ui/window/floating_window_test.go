package window

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/caelyreth/incipit/internal/app/workspace"
)

func TestFloatingCodeRepeatedCloseCannotDiscardOrCloseOtherWindows(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	front, _ := a.Workspace.Front()
	open := func(name string) (*codePane, *floatingPane, <-chan struct{}) {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte("initial"), 0600); err != nil {
			t.Fatal(err)
		}
		cp, done, err := a.OpenCodeFile(codeOpenOptions{Path: path, Float: true})
		if err != nil {
			t.Fatal(err)
		}
		fp := a.floatingForPage(cp.pageID)
		if fp == nil {
			t.Fatal("file did not open in a floating view")
		}
		return cp, fp, done
	}
	cp, first, done := open("first.txt")
	_, other, otherDone := open("second.txt")
	cp.doc.buf.Set("local edits")
	a.requestFloatingClose(first)
	a.requestFloatingClose(first)
	if !cp.confirmClosePending || a.floating[first.tab.ColumnID] != first || !cp.doc.dirty() {
		t.Fatal("a second close bypassed protection for unsaved edits")
	}
	select {
	case <-done:
		t.Fatal("--wait was released by a vetoed close")
	default:
	}
	a.confirmFloatingClose(first)
	select {
	case <-done:
	default:
		t.Fatal("--wait was not released on confirmed final close")
	}
	if got, ok := a.Workspace.Front(); !ok || got != front || a.floating[other.tab.ColumnID] != other {
		t.Fatal("closing a floating window also closed or focused a different view")
	}
	select {
	case <-otherDone:
		t.Fatal("unrelated wait released")
	default:
	}
}

func TestDockThenLateCloseKeepsRetainedPageAndView(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	col, _ := a.Workspace.Front()
	fp, err := a.floatColumn(col)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Workspace.Front(); ok {
		t.Fatal("floating the only view left a copy on the Desk")
	}
	if err := a.dockFloatingPane(fp); err != nil {
		t.Fatal(err)
	}
	a.requestFloatingClose(fp)
	if page, ok := a.Workspace.ColumnPage(col); !ok || page != workspace.PageID(0) || a.sessions[page] == nil {
		t.Fatal("a close from the old window destroyed the docked page")
	}
}

func TestQuitPreflightsDirtyFloatingCodeBeforeClosingOtherWindows(t *testing.T) {
	a, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.Close() })
	col, _ := a.Workspace.Front()
	cp, done, err := a.OpenCodeFile(codeOpenOptions{Path: filepath.Join(t.TempDir(), "draft.txt"), Float: true})
	if err != nil {
		t.Fatal(err)
	}
	cp.doc.buf.Set("must survive quit cancellation")
	if a.flushForQuit() || a.floatingForPage(cp.pageID) == nil {
		t.Fatal("quit discarded a dirty floating buffer")
	}
	select {
	case <-done:
		t.Fatal("quit veto released a waiting caller")
	default:
	}
	if err := a.performBackupRestore(t.TempDir(), filepath.Join(t.TempDir(), "missing")); err == nil || a.closing.Load() {
		t.Fatal("backup restore did not stop before closing the dirty editor")
	}
	if active, ok := a.Workspace.Front(); !ok || active != col {
		t.Fatal("quit preflight disturbed the Desk")
	}
	if err := cp.save(); err != nil {
		t.Fatal(err)
	}
	if !a.flushForQuit() {
		t.Fatal("quit still blocked after saving all changes")
	}
}
