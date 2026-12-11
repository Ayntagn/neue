package window

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
)

func TestIPCOpenFloatingNotesPreserveDeskAndHeadings(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"desk.md": "# Desk\n", "one.md": "# First\n\n## Next\n", "two.md": "# Second\n",
	}, nil)
	desk, err := app.OpenDiskFile(filepath.Join(root, "desk.md"), false)
	if err != nil {
		t.Fatal(err)
	}
	before := app.Workspace.DeskTreeSnapshot()
	app.showMainHook = func(bool) { t.Error("floating open refocused main") }
	open := func(path, heading string) *floatingPane {
		t.Helper()
		resp := app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionOpen, Path: filepath.Join(root, path), Heading: heading, Float: true})
		if !resp.OK {
			t.Fatal(resp.Error)
		}
		sess := app.diskSessionForPath(filepath.Join(root, path))
		if sess == nil {
			t.Fatalf("%s was not registered", path)
		}
		fp := app.floatingForPage(sess.page)
		if fp == nil || fp.sheet.pendingHeading != heading {
			t.Fatalf("%s: missing floating viewport for heading %q", path, heading)
		}
		return fp
	}
	one := open("one.md", "First")
	two := open("two.md", "Second")
	if got := open("one.md", "Next"); got != one || two == one || two.sheet.pendingHeading != "Second" || len(app.floating) != 2 {
		t.Fatal("reopening a heading did not reuse the original independent floating viewport")
	}
	if !reflect.DeepEqual(before, app.Workspace.DeskTreeSnapshot()) || app.sessions[desk.page] != desk {
		t.Fatal("opening floating notes changed the active Desk layout or its session")
	}
	col, ok := app.Workspace.Front()
	if !ok {
		t.Fatal("Desk lost its active note")
	}
	if got := open("desk.md", "Desk"); got.tab.ColumnID != col || got.tab.SheetID != desk.page {
		t.Fatalf("opening an existing Desk note copied its column: %+v", got.tab)
	}
}

func TestIPCOpenFloatingURLReusesBrowser(t *testing.T) {
	paths := make(chan string, 4)
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths <- r.URL.Path
		w.Header().Set("Content-Type", "text/markdown")
		_, _ = w.Write([]byte("# Local article\n"))
	}))
	t.Cleanup(local.Close)
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })
	app.Product.Toolkit.Browser.RememberLogins = false
	app.Product.Toolkit.Browser.ShareCookiesWithLite = false
	app.browserTransport = local.Client().Transport
	app.showMainHook = func(bool) { t.Error("floating URL refocused main") }
	draftID, err := app.OpenBrowser("", false)
	if err != nil {
		t.Fatal(err)
	}
	draft := app.browsers[draftID]
	draft.addressInput = local.URL + "/article" // typed, not submitted
	before := app.Workspace.DeskTreeSnapshot()
	req := ipc.Request{Action: ipc.ActionOpen, URL: local.URL + "/article", Float: true}
	for range 2 {
		if resp := app.handleIPCRequest(context.Background(), req); !resp.OK {
			t.Fatal(resp.Error)
		}
	}
	if len(app.floating) != 1 || len(app.browsers) != 2 || !reflect.DeepEqual(before, app.Workspace.DeskTreeSnapshot()) {
		t.Fatal("repeated floating URL duplicated the pane or replaced a Desk tab")
	}
	for id, bp := range app.browsers {
		if id == draftID {
			if app.floatingForPage(id) != nil || bp != draft {
				t.Fatal("moved the unsubmitted address field instead of opening its URL")
			}
			continue
		}
		if bp.currentURL() != req.URL || app.floatingForPage(id) == nil {
			t.Fatal("URL was not opened by the retained floating browser")
		}
	}
	select {
	case path := <-paths:
		if path != "/article" {
			t.Fatalf("local reader requested %q", path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("local article was never requested")
	}
}

func TestIPCOpenFloatRejectsInvalidRequests(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"sample.md": "# Sample\n"}, nil)
	app.Product.Toolkit.Browser.RememberLogins = false
	app.browserTransport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("network disabled for invalid request test")
	})
	path := filepath.Join(root, "sample.md")
	before := app.Workspace.DeskTreeSnapshot()
	for _, req := range []ipc.Request{
		{Path: path, Float: true, Split: true}, {URL: "file:///unopened", Float: true},
		{Float: true}, {Path: filepath.Join(root, "missing.md"), Float: true},
		{URL: "private search text"}, {URL: "incipit://not-an-open-target"},
	} {
		req.Action = ipc.ActionOpen
		if resp := app.handleIPCRequest(context.Background(), req); resp.OK || resp.Error == "" {
			t.Errorf("%+v: expected failure, got %+v", req, resp)
		}
	}
	if len(app.floating) != 0 || len(app.browsers) != 0 || !reflect.DeepEqual(before, app.Workspace.DeskTreeSnapshot()) {
		t.Fatal("failed IPC request changed pane ownership")
	}
}

func TestIPCOpenPreservesUnsavedDeskCode(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{"note.md": "# Note\n"}, nil)
	cp, done, err := app.OpenCodeFile(codeOpenOptions{Path: filepath.Join(root, "code.txt")})
	if err != nil {
		t.Fatal(err)
	}
	cp.doc.buf.Set("unsaved text")
	col, _ := app.Workspace.Front()
	resp := app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionOpen, Path: filepath.Join(root, "note.md")})
	if !resp.OK {
		t.Fatal(resp.Error)
	}
	if id, ok := app.Workspace.ColumnPage(col); !ok || id != cp.pageID || app.codes[id] != cp || cp.doc.buf.String() != "unsaved text" {
		t.Fatal("opening a note replaced an unsaved editor")
	}
	select {
	case <-done:
		t.Fatal("opening a note released the editor's waiter")
	default:
	}
}

func TestIPCFloatUnreadableLooseNoteIsNotRegistered(t *testing.T) {
	app, _ := setupRound6TagVault(t, nil, nil)
	path := filepath.Join(t.TempDir(), "unreadable.md")
	if err := os.WriteFile(path, []byte("# Secret\n"), 0000); err != nil {
		t.Fatal(err)
	}
	if f, err := os.Open(path); err == nil {
		_ = f.Close()
		t.Skip("current user can read files without permission bits")
	}
	if resp := app.handleIPCRequest(context.Background(), ipc.Request{Action: ipc.ActionOpen, Path: path, Float: true}); resp.OK {
		t.Fatal("unreadable note opened")
	}
	if len(app.vault.mgr.LooseFiles()) != 0 || app.diskSessionForPath(path) != nil {
		t.Fatal("failed read registered a loose file or retained a new session")
	}
	if _, ok := app.vault.mgr.NoteOpenedAt(path); ok {
		t.Fatal("failed read updated recents")
	}
}
