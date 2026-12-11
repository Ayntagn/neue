// Package ipc implements a local Unix domain socket server and client for
// controlling a running neue desktop GUI instance from the headless CLI.
package ipc

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

// Supported IPC action names.
const (
	ActionPing   = "ping"
	ActionOpen   = "open"
	ActionCode   = "code"
	ActionFocus  = "focus"
	ActionReveal = "reveal"
)

// DefaultTimeout is used by Client and Send when no timeout is specified.
const DefaultTimeout = 2 * time.Second

const (
	socketFileName    = "ipc.sock"
	maxSocketPathLen  = 92
	maxMessageBytes   = 1 << 20 // 1 MiB safety limit per JSON line
	connReadDeadline  = 5 * time.Second
	connWriteDeadline = 5 * time.Second
	staleProbeTimeout = 250 * time.Millisecond
)

var (
	// ErrUnreachable is returned when no live GUI IPC server is listening on the
	// target dataDir socket.
	ErrUnreachable = errors.New("ipc: GUI is not running or unreachable")

	// ErrAlreadyRunning is returned by Server.Start when another live server is
	// already responding to ping on the same socket path.
	ErrAlreadyRunning = errors.New("ipc: another server is already listening")
)

// Request is a single line-delimited JSON command sent from the CLI to the GUI.
type Request struct {
	Action     string   `json:"action"`
	Path       string   `json:"path,omitempty"`
	Paths      []string `json:"paths,omitempty"`
	Heading    string   `json:"heading,omitempty"`
	Split      bool     `json:"split,omitempty"`
	URL        string   `json:"url,omitempty"`
	Line       int      `json:"line,omitempty"`
	Col        int      `json:"col,omitempty"`
	Mode       string   `json:"mode,omitempty"`
	Float      bool     `json:"float,omitempty"`
	Wait       bool     `json:"wait,omitempty"`
	ReadOnly   bool     `json:"read_only,omitempty"`
	SourcePage string   `json:"source_page,omitempty"`
}

// Response is a single line-delimited JSON reply returned by the GUI server.
type Response struct {
	OK      bool   `json:"ok"`
	Error   string `json:"error,omitempty"`
	Message string `json:"message,omitempty"`
}

// Handler processes an incoming IPC Request and produces a Response.
type Handler func(ctx context.Context, req Request) Response

// SocketPath returns the Unix domain socket path for dataDir.
// When filepath.Join(dataDir, "ipc.sock") exceeds 92 bytes (approaching the
// 104/108-byte sockaddr_un.sun_path limit on macOS/Linux), a short
// deterministic path under a private 0700 runtime directory is derived from the
// SHA-256 hash of the canonicalized dataDir so Server and Client agree.
func SocketPath(dataDir string) string {
	direct := filepath.Join(dataDir, socketFileName)
	if len(direct) <= maxSocketPathLen {
		return direct
	}
	canon := filepath.Clean(dataDir)
	if abs, err := filepath.Abs(canon); err == nil {
		canon = filepath.Clean(abs)
	}
	sum := sha256.Sum256([]byte(canon))
	shortName := hex.EncodeToString(sum[:])[:16] + ".sock"
	runtimeDir := filepath.Join(os.TempDir(), fmt.Sprintf("neue-%d", os.Getuid()))
	candidate := filepath.Join(runtimeDir, shortName)
	if len(candidate) > maxSocketPathLen && runtime.GOOS != "windows" {
		fallback := filepath.Join("/tmp", fmt.Sprintf("neue-%d", os.Getuid()), shortName)
		if len(fallback) < len(candidate) {
			candidate = fallback
		}
	}
	return candidate
}

// Server listens on filepath.Join(dataDir, "ipc.sock") and dispatches
// line-delimited JSON requests to a Handler.
type Server struct {
	dataDir  string
	sockPath string

	mu       sync.Mutex
	listener net.Listener
	cancel   context.CancelFunc
	started  bool
	closed   bool
	wg       sync.WaitGroup
}

// NewServer creates a new IPC Server bound to dataDir. Call Start to begin
// listening and Close to shut down and remove the socket file.
func NewServer(dataDir string) *Server {
	return &Server{
		dataDir:  dataDir,
		sockPath: SocketPath(dataDir),
	}
}

// SocketPath returns the path of the Unix domain socket managed by this server.
func (s *Server) SocketPath() string {
	return s.sockPath
}

// Start binds the Unix domain socket with 0600 permissions and begins serving
// incoming requests until ctx is cancelled or Close is called.
//
// If a socket file already exists, Start probes it with a ping request first:
// if another live server responds, ErrAlreadyRunning is returned without
// touching the socket; otherwise the stale socket file is safely removed.
func (s *Server) Start(ctx context.Context, handler Handler) error {
	if s == nil {
		return errors.New("ipc: nil server")
	}
	if strings.TrimSpace(s.dataDir) == "" {
		return errors.New("ipc: empty dataDir")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return errors.New("ipc: server already started")
	}
	if s.closed {
		s.mu.Unlock()
		return errors.New("ipc: server already closed")
	}
	s.mu.Unlock()

	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return fmt.Errorf("ipc: create dataDir %s: %w", s.dataDir, err)
	}
	if sockDir := filepath.Dir(s.sockPath); filepath.Clean(sockDir) != filepath.Clean(s.dataDir) {
		if err := ensurePrivateRuntimeDir(sockDir); err != nil {
			return err
		}
	}

	if err := s.prepareSocketPath(); err != nil {
		return err
	}

	ln, err := net.Listen("unix", s.sockPath)
	if err != nil {
		return fmt.Errorf("ipc: listen %s: %w", s.sockPath, err)
	}
	if chmodErr := os.Chmod(s.sockPath, 0o600); chmodErr != nil {
		_ = ln.Close()
		_ = os.Remove(s.sockPath)
		return fmt.Errorf("ipc: chmod %s: %w", s.sockPath, chmodErr)
	}

	runCtx, cancel := context.WithCancel(ctx)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		cancel()
		_ = ln.Close()
		_ = os.Remove(s.sockPath)
		return errors.New("ipc: server closed during start")
	}
	s.listener = ln
	s.cancel = cancel
	s.started = true
	s.mu.Unlock()

	s.wg.Add(1)
	go s.watchCancel(runCtx, ln)

	s.wg.Add(1)
	go s.acceptLoop(runCtx, ln, handler)

	return nil
}

func (s *Server) prepareSocketPath() error {
	info, err := os.Lstat(s.sockPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("ipc: stat %s: %w", s.sockPath, err)
	}

	// Refuse to remove a non-socket file that a user or another tool placed here.
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("ipc: %s exists and is not a socket", s.sockPath)
	}

	// Probe whether a live server is actively responding to ping.
	resp, pingErr := Send(s.dataDir, Request{Action: ActionPing}, staleProbeTimeout)
	if pingErr == nil && resp.OK {
		return ErrAlreadyRunning
	}

	// Stale socket: safe to remove before binding.
	if rmErr := os.Remove(s.sockPath); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		return fmt.Errorf("ipc: remove stale socket %s: %w", s.sockPath, rmErr)
	}
	return nil
}

func (s *Server) watchCancel(ctx context.Context, ln net.Listener) {
	defer s.wg.Done()
	<-ctx.Done()
	_ = ln.Close()
	s.removeSocketIfOwned()
}

func (s *Server) acceptLoop(ctx context.Context, ln net.Listener, handler Handler) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			// Transient accept error; back off slightly unless shutting down.
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		s.wg.Add(1)
		go func(c net.Conn) {
			defer s.wg.Done()
			s.serveConn(ctx, c, handler)
		}(conn)
	}
}

func (s *Server) serveConn(ctx context.Context, conn net.Conn, handler Handler) {
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(connReadDeadline))

	reader := bufio.NewReader(io.LimitReader(conn, maxMessageBytes))
	line, err := reader.ReadBytes('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		writeResponse(conn, Response{OK: false, Error: fmt.Sprintf("read request: %v", err)})
		return
	}
	trimmed := strings.TrimSpace(string(line))
	if trimmed == "" {
		writeResponse(conn, Response{OK: false, Error: "empty request"})
		return
	}

	var req Request
	if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
		writeResponse(conn, Response{OK: false, Error: fmt.Sprintf("invalid json: %v", err)})
		return
	}
	req.Action = strings.TrimSpace(strings.ToLower(req.Action))
	// Clear read deadline once the request has been read so long-running --wait
	// handlers stay open until the user closes the target editor or cancels.
	_ = conn.SetReadDeadline(time.Time{})

	reqCtx := ctx
	var cancelReq context.CancelFunc
	if req.Wait {
		reqCtx, cancelReq = context.WithCancel(ctx)
		defer cancelReq()
		// Watch for client disconnect (e.g. Ctrl+C in terminal) while waiting.
		go func() {
			var probe [1]byte
			for {
				_, rerr := conn.Read(probe[:])
				if rerr != nil {
					cancelReq()
					return
				}
			}
		}()
	}

	var resp Response
	switch {
	case req.Action == ActionPing:
		resp = Response{OK: true, Message: "pong"}
	case req.Action == "":
		resp = Response{OK: false, Error: "missing action"}
	case handler == nil:
		resp = Response{OK: false, Error: fmt.Sprintf("unsupported action %q", req.Action)}
	default:
		resp = handler(reqCtx, req)
	}
	writeResponse(conn, resp)
}

func writeResponse(conn net.Conn, resp Response) {
	_ = conn.SetWriteDeadline(time.Now().Add(connWriteDeadline))
	data, err := json.Marshal(resp)
	if err != nil {
		data = []byte(`{"ok":false,"error":"marshal response failed"}`)
	}
	data = append(data, '\n')
	_, _ = conn.Write(data)
}

func (s *Server) removeSocketIfOwned() {
	info, err := os.Lstat(s.sockPath)
	if err == nil && info.Mode()&os.ModeSocket != 0 {
		_ = os.Remove(s.sockPath)
	}
}

// Close stops accepting connections, waits for active handlers to finish, and
// removes the Unix domain socket file cleanly. Safe to call multiple times.
func (s *Server) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln := s.listener
	cancel := s.cancel
	started := s.started
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var closeErr error
	if ln != nil {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			closeErr = err
		}
	}
	if started {
		s.wg.Wait()
		s.removeSocketIfOwned()
	}
	return closeErr
}

// Client sends IPC commands to a running neue GUI instance sharing DataDir.
type Client struct {
	DataDir string
	Timeout time.Duration
}

// NewClient creates an IPC Client targeting dataDir with DefaultTimeout.
func NewClient(dataDir string) *Client {
	return &Client{
		DataDir: dataDir,
		Timeout: DefaultTimeout,
	}
}

// Send transmits req to the server listening in c.DataDir.
func (c *Client) Send(req Request) (Response, error) {
	if c == nil {
		return Response{}, errors.New("ipc: nil client")
	}
	return Send(c.DataDir, req, c.Timeout)
}

// Ping checks whether a live GUI IPC server is listening in c.DataDir.
func (c *Client) Ping() error {
	resp, err := c.Send(Request{Action: ActionPing})
	if err != nil {
		return err
	}
	if !resp.OK {
		return fmt.Errorf("%w: %s", ErrUnreachable, resp.Error)
	}
	return nil
}

// Send connects to filepath.Join(dataDir, "ipc.sock"), sends one line-delimited
// JSON Request, and returns the decoded Response. When no GUI server is
// listening or the socket cannot be dialed, it returns a wrapped ErrUnreachable.
func Send(dataDir string, req Request, timeout time.Duration) (Response, error) {
	return SendContext(context.Background(), dataDir, req, timeout)
}

// SendContext transmits req with cancellation support. When req.Wait is true,
// dial and write use timeout (defaulting to DefaultTimeout), and reading the
// reply waits until the GUI responds or ctx is cancelled.
func SendContext(ctx context.Context, dataDir string, req Request, timeout time.Duration) (Response, error) {
	if strings.TrimSpace(dataDir) == "" {
		return Response{}, fmt.Errorf("%w: empty dataDir", ErrUnreachable)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	sockPath := SocketPath(dataDir)
	dialer := net.Dialer{Timeout: timeout}
	conn, err := dialer.DialContext(ctx, "unix", sockPath)
	if err != nil {
		return Response{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer conn.Close()

	if req.Wait {
		if err := conn.SetWriteDeadline(time.Now().Add(timeout)); err != nil {
			return Response{}, fmt.Errorf("ipc: set write deadline: %w", err)
		}
		stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
		defer stop()
	} else {
		if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
			return Response{}, fmt.Errorf("ipc: set deadline: %w", err)
		}
	}

	payload, err := json.Marshal(req)
	if err != nil {
		return Response{}, fmt.Errorf("ipc: marshal request: %w", err)
	}
	payload = append(payload, '\n')
	if _, err := conn.Write(payload); err != nil {
		return Response{}, fmt.Errorf("%w: write failed: %v", ErrUnreachable, err)
	}

	reader := bufio.NewReader(io.LimitReader(conn, maxMessageBytes))
	line, err := reader.ReadBytes('\n')
	if err != nil && !(errors.Is(err, io.EOF) && len(line) > 0) {
		if ctx.Err() != nil {
			return Response{}, ctx.Err()
		}
		return Response{}, fmt.Errorf("%w: read reply failed: %v", ErrUnreachable, err)
	}

	var resp Response
	if err := json.Unmarshal([]byte(strings.TrimSpace(string(line))), &resp); err != nil {
		return Response{}, fmt.Errorf("ipc: decode reply: %w", err)
	}
	return resp, nil
}
