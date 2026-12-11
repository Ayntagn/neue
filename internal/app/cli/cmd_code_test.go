package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
)

func TestParsePathLineCol(t *testing.T) {
	dir := t.TempDir()
	colonFile := filepath.Join(dir, "weird:12.txt")
	if err := os.WriteFile(colonFile, []byte("ok\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if p, ln, col := parsePathLineCol("weird:12.txt", dir); p != "weird:12.txt" || ln != 0 || col != 0 {
		t.Fatalf("verbatim colon file mismatch: (%q, %d, %d)", p, ln, col)
	}
	if p, ln, col := parsePathLineCol("src/main.go:42", dir); p != "src/main.go" || ln != 42 || col != 0 {
		t.Fatalf("line parse mismatch: (%q, %d, %d)", p, ln, col)
	}
	if p, ln, col := parsePathLineCol("src/main.go:42:8", dir); p != "src/main.go" || ln != 42 || col != 8 {
		t.Fatalf("line:col parse mismatch: (%q, %d, %d)", p, ln, col)
	}
}

func TestCLICodeCommandIPCRoundTripAndWait(t *testing.T) {
	dataDir := t.TempDir()
	workDir := t.TempDir()

	goFile := filepath.Join(workDir, "hello.go")
	if err := os.WriteFile(goFile, []byte("package main\n\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	binFile := filepath.Join(workDir, "blob.bin")
	if err := os.WriteFile(binFile, []byte{0x7f, 'E', 'L', 'F', 0x00, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}
	newDraft := filepath.Join(workDir, "draft.ts")

	var lastReq ipc.Request
	releaseWait := make(chan struct{})
	srv := ipc.NewServer(dataDir)
	if err := srv.Start(context.Background(), func(ctx context.Context, req ipc.Request) ipc.Response {
		lastReq = req
		if req.Wait {
			select {
			case <-releaseWait:
			case <-ctx.Done():
				return ipc.Response{OK: false, Error: ctx.Err().Error()}
			}
		}
		return ipc.Response{OK: true, Message: "opened"}
	}); err != nil {
		t.Fatalf("start ipc server: %v", err)
	}
	defer srv.Close()

	t.Setenv(EnvTerminalPage, "42")

	// 1. Standard open with :line:col, --float, --read-only.
	var stdout, stderr bytes.Buffer
	code := RunWithIO([]string{
		"--json", "--data-dir", dataDir,
		"code", goFile + ":3:5", "--float", "--read-only",
	}, nil, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("neue code failed: exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if lastReq.Action != ipc.ActionCode || lastReq.Path != goFile || lastReq.Line != 3 || lastReq.Col != 5 || !lastReq.Float || !lastReq.ReadOnly || lastReq.SourcePage != "42" {
		t.Fatalf("unexpected IPC request: %+v", lastReq)
	}

	// 2. Non-existent new file draft is allowed.
	stdout.Reset()
	stderr.Reset()
	code = RunWithIO([]string{
		"--json", "--data-dir", dataDir,
		"code", newDraft, "--slide",
	}, nil, &stdout, &stderr)
	if code != ExitOK {
		t.Fatalf("neue code new draft failed: exit=%d stdout=%s stderr=%s", code, stdout.String(), stderr.String())
	}
	if lastReq.Path != newDraft || lastReq.Mode != "slide" {
		t.Fatalf("unexpected draft IPC request: %+v", lastReq)
	}

	// 3. Binary file and directory are cleanly rejected with ExitUsage.
	stdout.Reset()
	code = RunWithIO([]string{"--json", "--data-dir", dataDir, "code", binFile}, nil, &stdout, &stderr)
	if code != ExitUsage {
		t.Fatalf("expected ExitUsage for binary file, got %d (%s)", code, stdout.String())
	}
	stdout.Reset()
	code = RunWithIO([]string{"--json", "--data-dir", dataDir, "code", workDir}, nil, &stdout, &stderr)
	if code != ExitUsage {
		t.Fatalf("expected ExitUsage for directory, got %d (%s)", code, stdout.String())
	}

	// 4. --wait blocks until the server releases the editor close waiter.
	done := make(chan int, 1)
	var waitOut bytes.Buffer
	go func() {
		done <- RunWithIO([]string{"--json", "--data-dir", dataDir, "code", goFile, "--wait"}, nil, &waitOut, &stderr)
	}()
	select {
	case c := <-done:
		t.Fatalf("--wait returned prematurely with code %d: %s", c, waitOut.String())
	case <-time.After(60 * time.Millisecond):
	}
	close(releaseWait)
	select {
	case c := <-done:
		if c != ExitOK {
			t.Fatalf("--wait failed: exit=%d out=%s", c, waitOut.String())
		}
		var env Envelope
		if err := json.Unmarshal(waitOut.Bytes(), &env); err != nil || !env.OK {
			t.Fatalf("invalid wait envelope: %v %s", err, waitOut.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("--wait did not unblock after editor closed")
	}
}
