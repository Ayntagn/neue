package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/caelyreth/incipit/internal/app/ipc"
)

const (
	// EnvTerminalPage is injected into neue's integrated terminal sessions so
	// `neue code` knows which terminal pane launched the request and opens the
	// code pane beside it without replacing the terminal.
	EnvTerminalPage = "NEUE_TERMINAL_PAGE"

	codeBinarySniffBytes = 4096
)

func (s *session) runCode(args []string) (*cmdResult, error) {
	var (
		rawTargets []string
		mode       string
		floatWin   bool
		waitClose  bool
		readOnly   bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			rawTargets = append(rawTargets, args[i+1:]...)
			break
		}
		switch tok {
		case "--split":
			mode = "split"
		case "--slide":
			mode = "slide"
		case "--tab":
			mode = "tab"
		case "--in-place", "--replace":
			mode = "replace"
		case "--float", "-f":
			floatWin = true
		case "--wait", "-w":
			waitClose = true
		case "--read-only", "-r":
			readOnly = true
		default:
			if strings.HasPrefix(tok, "-") {
				return nil, errUsage("unknown flag for code: %s", tok)
			}
			rawTargets = append(rawTargets, tok)
		}
	}
	if len(rawTargets) == 0 {
		return nil, errUsage("code requires at least one <path>[:line[:col]] argument")
	}

	cwd := shellWorkingDir()
	absPaths := make([]string, 0, len(rawTargets))
	firstLine, firstCol := 0, 0
	for idx, raw := range rawTargets {
		filePart, line, col := parsePathLineCol(raw, cwd)
		absPath, err := resolveCodeTargetPath(filePart, cwd)
		if err != nil {
			return nil, err
		}
		absPaths = append(absPaths, absPath)
		if idx == 0 {
			firstLine, firstCol = line, col
		}
	}

	dataDir, err := s.ensureDataDir()
	if err != nil {
		return nil, err
	}

	req := ipc.Request{
		Action:     ipc.ActionCode,
		Path:       absPaths[0],
		Line:       firstLine,
		Col:        firstCol,
		Mode:       mode,
		Float:      floatWin,
		Wait:       waitClose,
		ReadOnly:   readOnly,
		SourcePage: strings.TrimSpace(os.Getenv(EnvTerminalPage)),
	}
	if len(absPaths) > 1 {
		req.Paths = absPaths
	}

	ctx := s.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	var stopSignals context.CancelFunc
	if waitClose {
		ctx, stopSignals = signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
		defer stopSignals()
	}

	resp, sendErr := ipc.SendContext(ctx, dataDir, req, ipc.DefaultTimeout)
	if sendErr != nil {
		if errors.Is(sendErr, context.Canceled) {
			return nil, errInternal("cancelled while waiting for code editor")
		}
		if errors.Is(sendErr, ipc.ErrUnreachable) {
			return nil, errIPCUnreachable("GUI is not running or unreachable at %s (start neue first)", ipc.SocketPath(dataDir))
		}
		return nil, errInternal("ipc code failed: %v", sendErr)
	}
	if !resp.OK {
		return nil, errInternal("GUI rejected code command: %s", resp.Error)
	}

	data := map[string]any{
		"action":    ipc.ActionCode,
		"path":      absPaths[0],
		"paths":     absPaths,
		"line":      firstLine,
		"col":       firstCol,
		"mode":      mode,
		"float":     floatWin,
		"wait":      waitClose,
		"read_only": readOnly,
		"message":   resp.Message,
	}
	human := fmt.Sprintf("Opened %s in code editor\n", absPaths[0])
	if len(absPaths) > 1 {
		human = fmt.Sprintf("Opened %d files in code editor\n", len(absPaths))
	}
	return &cmdResult{
		Cmd:   "code",
		Data:  data,
		Human: human,
	}, nil
}

// shellWorkingDir returns the shell's logical working directory ($PWD when it
// refers to the same inode as os.Getwd), preserving symlinks cleanly.
func shellWorkingDir() string {
	wd, _ := os.Getwd()
	if pwd := strings.TrimSpace(os.Getenv("PWD")); filepath.IsAbs(pwd) {
		if a, err1 := os.Stat(pwd); err1 == nil {
			if b, err2 := os.Stat(wd); err2 == nil && os.SameFile(a, b) {
				return pwd
			}
		}
	}
	return wd
}

// parsePathLineCol parses path[:line[:col]]. If raw already exists verbatim on
// disk (for example a file whose name contains ':'), it is kept verbatim.
func parsePathLineCol(raw, cwd string) (path string, line, col int) {
	candidate := raw
	if !filepath.IsAbs(candidate) && cwd != "" {
		candidate = filepath.Join(cwd, candidate)
	}
	if _, err := os.Stat(candidate); err == nil {
		return raw, 0, 0
	}
	// Peel trailing :col and :line when strictly positive integers.
	base := raw
	var nums []int
	for len(nums) < 2 {
		idx := strings.LastIndexByte(base, ':')
		if idx <= 0 {
			break
		}
		// Avoid splitting a Windows drive letter like C:\foo.
		if idx == 1 && len(base) > 2 && (base[2] == '\\' || base[2] == '/') {
			break
		}
		tail := base[idx+1:]
		n, err := strconv.Atoi(tail)
		if err != nil || n <= 0 {
			break
		}
		nums = append(nums, n)
		base = base[:idx]
	}
	switch len(nums) {
	case 1:
		return base, nums[0], 0
	case 2:
		return base, nums[1], nums[0]
	default:
		return raw, 0, 0
	}
}

func resolveCodeTargetPath(raw, cwd string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errUsage("empty file path")
	}
	if strings.HasPrefix(p, "~/") || p == "~" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if p == "~" {
				p = home
			} else {
				p = filepath.Join(home, p[2:])
			}
		}
	}
	if !filepath.IsAbs(p) {
		if cwd != "" {
			p = filepath.Join(cwd, p)
		} else {
			abs, err := filepath.Abs(p)
			if err != nil {
				return "", errInternal("resolve path %q: %v", raw, err)
			}
			p = abs
		}
	}
	p = filepath.Clean(p)

	info, err := os.Stat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Allow creating a new file draft; verify parent directory exists or can be checked.
			return p, nil
		}
		return "", errInternal("stat %s: %v", p, err)
	}
	if info.IsDir() {
		return "", errUsage("%s is a directory (code opens files)", p)
	}
	if !info.Mode().IsRegular() {
		return "", errUsage("%s is not a regular file", p)
	}
	if isLikelyBinaryFile(p) {
		return "", errUsage("%s appears to be a binary file", p)
	}
	return p, nil
}

func isLikelyBinaryFile(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, codeBinarySniffBytes)
	n, err := f.Read(buf)
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return bytes.IndexByte(buf[:n], 0) >= 0
}
