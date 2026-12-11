package cli_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/app/cli"
	"github.com/caelyreth/incipit/internal/app/ipc"
)

func TestFloatOpenCommandRoundTrip(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)
	local := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(local.Close)
	url := local.URL + "/article?q=1#section"
	requests := make(chan ipc.Request, 1)
	srv := ipc.NewServer(dataDir)
	if err := srv.Start(context.Background(), func(_ context.Context, req ipc.Request) ipc.Response {
		requests <- req
		return ipc.Response{OK: req.Heading != "rejected", Error: "cannot open float"}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })

	for _, test := range []struct {
		args []string
		want ipc.Request
	}{
		{[]string{"open", "alpha#Concurrency Model", "--float"}, ipc.Request{Action: ipc.ActionOpen, Path: filepath.Join(vaultRoot, "alpha.md"), Heading: "Concurrency Model", Float: true}},
		{[]string{"gui", "open", "--float", url, "--no-launch"}, ipc.Request{Action: ipc.ActionOpen, URL: url, Float: true}},
		{[]string{"gui", "open", url, "--split"}, ipc.Request{Action: ipc.ActionOpen, URL: url, Split: true}},
	} {
		args := append([]string{"--data-dir", dataDir}, test.args...)
		if !cli.IsCLICommand(args) {
			t.Fatalf("%v would launch a desktop instead of sending IPC", args)
		}
		code, env, _ := runCLIJSON(t, args, "")
		if code != cli.ExitOK || !env.OK || env.Cmd != "open" {
			t.Fatalf("%v: exit %d, envelope %+v", args, code, env)
		}
		got := <-requests
		if got.Action != test.want.Action || got.Path != test.want.Path || got.URL != test.want.URL || got.Heading != test.want.Heading || got.Float != test.want.Float || got.Split != test.want.Split {
			t.Fatalf("%v: got %+v, want %+v", args, got, test.want)
		}
	}
	code, env, _ := runCLIJSON(t, []string{"open", "alpha#rejected", "--float", "--data-dir", dataDir}, "")
	if code == cli.ExitOK || env.Error == nil || !strings.Contains(env.Error.Message, "cannot open float") {
		t.Fatalf("IPC rejection lost: exit %d, envelope %+v", code, env)
	}
}

func TestFloatOpenUsageAndStartupBoundaries(t *testing.T) {
	dir := t.TempDir()
	for _, args := range [][]string{
		{"gui", "open", "--float"}, {"open", "--split", "missing.md", "--float"},
		{"open", "a.md", "b.md", "--float"}, {"open", "--float", "http://"},
		{"open", "a.md", "--float=true"}, {"open", "a.md", "--float", "--vault"},
		{"gui", "open", "a.md", "--fields", "--float"},
	} {
		code, env, _ := runCLIJSON(t, append([]string{"--data-dir", dir}, args...), "")
		if code != cli.ExitUsage || env.OK {
			t.Errorf("%v: exit %d, envelope %+v", args, code, env)
		}
	}
	for _, args := range [][]string{{"gui"}, {"gui", "a.md"}, {"--float", "a.md"}, {"a.md", "--float"}, {"gui", "focus"}} {
		if cli.IsCLICommand(args) {
			t.Errorf("%v unexpectedly claimed by CLI", args)
		}
	}
}

func TestOpenDryRunDoesNotRequireGUI(t *testing.T) {
	dir, root := setupTestVault(t)
	code, env, _ := runCLIJSON(t, []string{"gui", "open", "alpha#Edge Cases", "--float", "--dry-run", "--data-dir", dir}, "")
	if code != cli.ExitOK || !env.OK || env.Data["dry_run"] != true || env.Data["float"] != true || env.Data["path"] != filepath.Join(root, "alpha.md") || env.Data["heading"] != "Edge Cases" {
		t.Fatalf("dry-run should resolve the request without sending IPC: %+v", env)
	}
}
