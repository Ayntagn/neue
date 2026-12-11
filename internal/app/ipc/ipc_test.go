package ipc_test

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/ipc"
)

// shortTempDir avoids macOS's 104-byte Unix domain socket path limit when
// t.TempDir() includes long test names.
func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ona-ipc-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestIPCServerRoundTripPermissionsAndShutdown(t *testing.T) {
	dir := shortTempDir(t)
	srv := ipc.NewServer(dir)

	var (
		mu       sync.Mutex
		received []ipc.Request
	)
	handler := func(_ context.Context, req ipc.Request) ipc.Response {
		mu.Lock()
		received = append(received, req)
		mu.Unlock()
		switch req.Action {
		case ipc.ActionOpen:
			return ipc.Response{OK: true, Message: "opened:" + req.Path + "#" + req.Heading}
		case ipc.ActionFocus:
			return ipc.Response{OK: true, Message: "focused"}
		case ipc.ActionReveal:
			return ipc.Response{OK: true, Message: "revealed:" + req.Path}
		default:
			return ipc.Response{OK: false, Error: "unknown action: " + req.Action}
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := srv.Start(ctx, handler); err != nil {
		t.Fatalf("Server.Start: %v", err)
	}

	// Verify socket permissions are 0600.
	info, err := os.Lstat(srv.SocketPath())
	if err != nil {
		t.Fatalf("Lstat socket: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("expected unix socket mode, got %v", info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("socket permissions = %04o, want 0600", perm)
	}

	client := ipc.NewClient(dir)
	if err := client.Ping(); err != nil {
		t.Fatalf("Ping: %v", err)
	}

	resp, err := client.Send(ipc.Request{
		Action:  ipc.ActionOpen,
		Path:    "/vault/note.md",
		Heading: "Overview",
		Split:   true,
	})
	if err != nil {
		t.Fatalf("Send open: %v", err)
	}
	if !resp.OK || resp.Message != "opened:/vault/note.md#Overview" {
		t.Fatalf("unexpected open response: %+v", resp)
	}

	resp, err = client.Send(ipc.Request{Action: ipc.ActionFocus})
	if err != nil || !resp.OK || resp.Message != "focused" {
		t.Fatalf("unexpected focus response: resp=%+v err=%v", resp, err)
	}

	resp, err = client.Send(ipc.Request{Action: ipc.ActionReveal, Path: "/vault/sub/a.md"})
	if err != nil || !resp.OK || resp.Message != "revealed:/vault/sub/a.md" {
		t.Fatalf("unexpected reveal response: resp=%+v err=%v", resp, err)
	}

	resp, err = client.Send(ipc.Request{Action: "bogus"})
	if err != nil {
		t.Fatalf("Send bogus transport err: %v", err)
	}
	if resp.OK || resp.Error == "" {
		t.Fatalf("expected handler error response for bogus action, got %+v", resp)
	}

	// Concurrent client requests under -race.
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, serr := ipc.Send(dir, ipc.Request{Action: ipc.ActionFocus}, time.Second)
			if serr != nil || !r.OK {
				t.Errorf("concurrent focus failed: resp=%+v err=%v", r, serr)
			}
		}()
	}
	wg.Wait()

	mu.Lock()
	gotCount := len(received)
	mu.Unlock()
	if gotCount != 16 { // open + focus + reveal + bogus + 12 concurrent focus (ping is auto-handled)
		t.Fatalf("received %d handler calls, want 16", gotCount)
	}

	// Clean Close removes socket file and is idempotent.
	if err := srv.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := os.Lstat(srv.SocketPath()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("socket file still exists after Close: %v", err)
	}
}

func TestIPCUnreachableReturnsTypedError(t *testing.T) {
	dir := shortTempDir(t)
	_, err := ipc.Send(dir, ipc.Request{Action: ipc.ActionFocus}, 200*time.Millisecond)
	if !errors.Is(err, ipc.ErrUnreachable) {
		t.Fatalf("expected ErrUnreachable, got %v", err)
	}
}

func TestIPCStaleSocketCleanupAndLiveServerProtection(t *testing.T) {
	dir := shortTempDir(t)
	sockPath := ipc.SocketPath(dir)

	// Create a stale socket file left behind by a crashed process: bind then
	// close the raw listener after unlinking protection via symlink? On Unix,
	// closing a Go net.UnixListener unlinks the socket unless SetUnlinkOnClose(false).
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("create stale unix socket: %v", err)
	}
	uln := ln.(*net.UnixListener)
	uln.SetUnlinkOnClose(false)
	_ = uln.Close()

	if _, err := os.Lstat(sockPath); err != nil {
		t.Fatalf("expected stale socket file to remain on disk: %v", err)
	}

	// Starting a new Server must detect stale socket (ping fails), remove it, and succeed.
	srv1 := ipc.NewServer(dir)
	if err := srv1.Start(context.Background(), func(_ context.Context, _ ipc.Request) ipc.Response {
		return ipc.Response{OK: true, Message: "srv1"}
	}); err != nil {
		t.Fatalf("srv1.Start over stale socket: %v", err)
	}
	defer srv1.Close()

	// Starting a second Server while srv1 is alive must fail with ErrAlreadyRunning
	// and must NOT remove srv1's socket!
	srv2 := ipc.NewServer(dir)
	err = srv2.Start(context.Background(), nil)
	if !errors.Is(err, ipc.ErrAlreadyRunning) {
		t.Fatalf("expected ErrAlreadyRunning for srv2, got %v", err)
	}

	// Verify srv1 is still healthy and serving requests.
	resp, err := ipc.Send(dir, ipc.Request{Action: ipc.ActionFocus}, time.Second)
	if err != nil || !resp.OK || resp.Message != "srv1" {
		t.Fatalf("srv1 damaged after srv2 collision: resp=%+v err=%v", resp, err)
	}
}

func TestIPCRefusesToDeleteRegularFile(t *testing.T) {
	dir := shortTempDir(t)
	sockPath := filepath.Join(dir, "ipc.sock")
	if err := os.WriteFile(sockPath, []byte("not a socket"), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	srv := ipc.NewServer(dir)
	if err := srv.Start(context.Background(), nil); err == nil {
		_ = srv.Close()
		t.Fatal("expected Start to refuse overwriting regular file")
	}
	raw, err := os.ReadFile(sockPath)
	if err != nil || string(raw) != "not a socket" {
		t.Fatalf("regular file was modified or deleted: err=%v content=%q", err, string(raw))
	}
}

func TestIPCDeepDataDirUsesShortDeterministicSocketPath(t *testing.T) {
	base := shortTempDir(t)
	deep := filepath.Join(
		base,
		"very-long-segment-alpha-0123456789",
		"very-long-segment-beta-0123456789",
		"very-long-segment-gamma-0123456789",
		"object-na-home",
	)
	if len(filepath.Join(deep, "ipc.sock")) <= 92 {
		t.Fatalf("expected direct path > 92 chars, got %d", len(filepath.Join(deep, "ipc.sock")))
	}

	sock1 := ipc.SocketPath(deep)
	sock2 := ipc.SocketPath(deep + string(filepath.Separator))
	if sock1 != sock2 {
		t.Fatalf("SocketPath not deterministic across clean variants: %q vs %q", sock1, sock2)
	}
	if len(sock1) > 92 {
		t.Fatalf("derived socket path too long (%d bytes): %q", len(sock1), sock1)
	}
	if !filepath.IsAbs(sock1) {
		t.Fatalf("expected absolute socket path, got %q", sock1)
	}

	srv := ipc.NewServer(deep)
	if srv.SocketPath() != sock1 {
		t.Fatalf("Server.SocketPath() = %q, want %q", srv.SocketPath(), sock1)
	}
	if err := srv.Start(context.Background(), func(_ context.Context, req ipc.Request) ipc.Response {
		return ipc.Response{OK: true, Message: "deep:" + req.Action}
	}); err != nil {
		t.Fatalf("Server.Start on deep dataDir: %v", err)
	}
	defer srv.Close()

	// Verify private runtime directory has 0700 permissions.
	dirInfo, err := os.Lstat(filepath.Dir(sock1))
	if err != nil {
		t.Fatalf("Lstat runtime dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("runtime dir perm = %04o, want 0700", perm)
	}

	resp, err := ipc.NewClient(deep).Send(ipc.Request{Action: ipc.ActionFocus})
	if err != nil || !resp.OK || resp.Message != "deep:focus" {
		t.Fatalf("deep IPC round-trip failed: resp=%+v err=%v", resp, err)
	}
}

func TestOpenDisconnectCancelsQueuedRequest(t *testing.T) {
	dir := shortTempDir(t)
	srv := ipc.NewServer(dir)
	defer srv.Close()
	started, stopped := make(chan struct{}), make(chan struct{})
	if err := srv.Start(context.Background(), func(ctx context.Context, _ ipc.Request) ipc.Response {
		close(started)
		<-ctx.Done()
		close(stopped)
		return ipc.Response{Error: ctx.Err().Error()}
	}); err != nil {
		t.Fatal(err)
	}
	client, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := ipc.SendContext(client, dir, ipc.Request{Action: ipc.ActionOpen, Path: "note.md", Float: true}, time.Minute)
		result <- err
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach server")
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("disconnected open request was left queued")
	}
	if err := <-result; !errors.Is(err, context.Canceled) {
		t.Fatalf("client cancellation: %v", err)
	}
}
