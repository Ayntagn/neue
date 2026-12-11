package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// SessionConfig configures a live PTY-backed terminal Session.
type SessionConfig struct {
	Cols            int
	Rows            int
	Scrollback      int      // defaults to 5000
	Shell           string   // optional shell binary; defaults to $SHELL or platform shell
	Args            []string // optional explicit shell args (overrides LoginShell when non-empty)
	LoginShell      bool     // pass -l when Shell is a standard login shell and Args is empty
	StartDir        string   // initial working directory
	Env             []string // extra KEY=VALUE pairs appended to inherited env
	OnUpdate        func()   // coalesced wake callback when terminal output/resize updates state
	OnTitle         func(string)
	OnCWD           func(string)
	OnBell          func()
	OnClipboardCopy func(string)
	OnExit          func(exitCode int, err error)
}

// Session binds a live OS PTY process to a VT100/xterm Terminal grid.
type Session struct {
	term   *Terminal
	master *os.File
	cmd    *exec.Cmd
	pid    int

	writeMu sync.Mutex

	alive    atomic.Bool
	exitCode atomic.Int32
	exitErr  error
	exitMu   sync.Mutex

	closeOnce sync.Once
	done      chan struct{}
	readDone  chan struct{}

	// Coalesced OnUpdate notification channel
	updateCh chan struct{}
	onUpdate func()
	onExit   func(int, error)
}

// StartSession spawns a PTY-backed shell session.
func StartSession(cfg SessionConfig) (*Session, error) {
	cols := cfg.Cols
	if cols <= 0 {
		cols = 80
	}
	rows := cfg.Rows
	if rows <= 0 {
		rows = 24
	}

	master, slave, err := openPTY()
	if err != nil {
		return nil, err
	}
	if err := setPTYSize(master, cols, rows); err != nil {
		_ = slave.Close()
		_ = master.Close()
		return nil, err
	}

	cmd, err := startShellCmd(cfg, slave)
	// Parent closes slave fd immediately after child inherits it.
	_ = slave.Close()
	if err != nil {
		_ = master.Close()
		return nil, err
	}

	s := &Session{
		master:   master,
		cmd:      cmd,
		pid:      cmd.Process.Pid,
		done:     make(chan struct{}),
		readDone: make(chan struct{}),
		updateCh: make(chan struct{}, 1),
		onUpdate: cfg.OnUpdate,
		onExit:   cfg.OnExit,
	}
	s.alive.Store(true)
	s.exitCode.Store(-1)

	s.term = New(Options{
		Cols:            cols,
		Rows:            rows,
		Scrollback:      cfg.Scrollback,
		OnUpdate:        s.scheduleUpdate,
		OnTitle:         cfg.OnTitle,
		OnCWD:           cfg.OnCWD,
		OnBell:          cfg.OnBell,
		OnClipboardCopy: cfg.OnClipboardCopy,
		OnReply: func(b []byte) {
			_, _ = s.Write(b)
		},
	})

	if s.onUpdate != nil {
		go s.updateLoop()
	}
	go s.readLoop()
	go s.waitLoop()

	return s, nil
}

func (s *Session) scheduleUpdate() {
	if s.onUpdate == nil {
		return
	}
	select {
	case s.updateCh <- struct{}{}:
	default:
	}
}

func (s *Session) updateLoop() {
	for {
		select {
		case <-s.updateCh:
			s.onUpdate()
		case <-s.done:
			// Drain one final pending wake if present.
			select {
			case <-s.updateCh:
				s.onUpdate()
			default:
			}
			return
		}
	}
}

func (s *Session) readLoop() {
	defer close(s.readDone)
	buf := make([]byte, 16*1024)
	for {
		n, err := s.master.Read(buf)
		if n > 0 {
			s.term.Feed(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

func (s *Session) waitLoop() {
	err := s.cmd.Wait()
	code := 0
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code = exitErr.ExitCode()
		} else {
			code = -1
		}
	}
	s.exitMu.Lock()
	s.exitErr = err
	s.exitMu.Unlock()
	s.exitCode.Store(int32(code))
	s.alive.Store(false)

	// Close master fd so readLoop exits promptly once child has terminated.
	s.closeMaster()
	<-s.readDone
	close(s.done)

	if s.onExit != nil {
		s.onExit(code, err)
	}
}

func (s *Session) closeMaster() {
	s.closeOnce.Do(func() {
		_ = s.master.Close()
	})
}

// Terminal returns the underlying VT terminal grid.
func (s *Session) Terminal() *Terminal { return s.term }

// Snapshot returns a thread-safe snapshot of the terminal state.
func (s *Session) Snapshot() Snapshot { return s.term.Snapshot() }

// ClearDirty resets dirty-row tracking after rendering.
func (s *Session) ClearDirty() { s.term.ClearDirty() }

// Write sends input bytes to the PTY master.
func (s *Session) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if !s.alive.Load() {
		return 0, io.ErrClosedPipe
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.master.Write(p)
}

// WriteString sends a string to the PTY master.
func (s *Session) WriteString(str string) error {
	_, err := s.Write([]byte(str))
	return err
}

// Paste writes text to the PTY, wrapping in bracketed paste markers when DEC mode 2004 is active.
func (s *Session) Paste(text string) error {
	if text == "" {
		return nil
	}
	if s.term.BracketedPaste() {
		return s.WriteString("\x1b[200~" + text + "\x1b[201~")
	}
	return s.WriteString(text)
}

// Resize updates both the VT grid and the OS PTY window size (TIOCSWINSZ).
func (s *Session) Resize(cols, rows int) error {
	s.term.Resize(cols, rows)
	if !s.alive.Load() {
		return nil
	}
	return setPTYSize(s.master, cols, rows)
}

// Alive reports whether the shell process is still running.
func (s *Session) Alive() bool {
	return s.alive.Load()
}

// ExitCode returns the child exit code, or -1 if still running.
func (s *Session) ExitCode() int {
	return int(s.exitCode.Load())
}

// HasForegroundChild reports whether a child process (e.g. vim, dev server)
// currently owns the PTY foreground process group instead of the shell itself.
func (s *Session) HasForegroundChild() bool {
	if !s.alive.Load() || s.pid <= 0 {
		return false
	}
	pgrp, err := foregroundPgrp(s.master)
	if err != nil || pgrp <= 0 {
		return false
	}
	return pgrp != s.pid
}

// Wait blocks until the session terminates and returns the process wait error.
func (s *Session) Wait() error {
	<-s.done
	s.exitMu.Lock()
	defer s.exitMu.Unlock()
	return s.exitErr
}

// Close sends SIGHUP to the shell process group and closes the PTY master safely once.
func (s *Session) Close() error {
	if s.alive.Load() {
		_ = signalProcessGroup(s.pid, syscall.SIGHUP)
	}
	s.closeMaster()
	select {
	case <-s.done:
	case <-time.After(1500 * time.Millisecond):
		if s.alive.Load() {
			_ = signalProcessGroup(s.pid, syscall.SIGKILL)
		}
		select {
		case <-s.done:
		case <-time.After(500 * time.Millisecond):
		}
	}
	return nil
}

func resolveShellCommand(cfg SessionConfig, fallback string) (string, []string) {
	shell := strings.TrimSpace(cfg.Shell)
	if shell == "" {
		shell = strings.TrimSpace(os.Getenv("SHELL"))
	}
	if shell == "" {
		shell = fallback
	}
	if len(cfg.Args) > 0 {
		return shell, append([]string(nil), cfg.Args...)
	}
	if cfg.LoginShell {
		base := filepath.Base(shell)
		switch base {
		case "zsh", "bash", "sh", "fish", "ksh":
			return shell, []string{"-l"}
		}
	}
	return shell, nil
}

// AppendPathEntry returns a PATH=<...> environment entry appending dir to the
// current process PATH if dir is not already present (empty when already set).
func AppendPathEntry(dir string) string {
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return ""
	}
	curPath := os.Getenv("PATH")
	for _, part := range filepath.SplitList(curPath) {
		if filepath.Clean(part) == filepath.Clean(dir) {
			return ""
		}
	}
	if curPath == "" {
		return "PATH=" + dir
	}
	return "PATH=" + curPath + string(os.PathListSeparator) + dir
}

func buildShellEnv(extra []string) []string {
	override := make(map[string]bool, len(extra)+2)
	override["TERM"] = true
	override["COLORTERM"] = true
	for _, kv := range extra {
		if k, _, ok := strings.Cut(kv, "="); ok && k != "" {
			override[k] = true
		}
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra)+3)
	hasLang := false
	for _, kv := range base {
		if k, _, ok := strings.Cut(kv, "="); ok && override[k] {
			continue
		}
		if strings.HasPrefix(kv, "LANG=") {
			hasLang = true
		}
		out = append(out, kv)
	}
	out = append(out, "TERM=xterm-256color", "COLORTERM=truecolor")
	if !hasLang {
		out = append(out, "LANG=en_US.UTF-8")
	}
	out = append(out, extra...)
	return out
}
