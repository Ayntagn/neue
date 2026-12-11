package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/caelyreth/incipit/internal/app/ipc"
)

func (s *session) runOpen(args []string) (*cmdResult, error) {
	var target string
	req := ipc.Request{Action: ipc.ActionOpen}
	for _, tok := range args {
		switch tok {
		case "--split":
			req.Split = true
		case "--float":
			req.Float = true
		case "--no-launch":
			// GUI control commands never launch a desktop process implicitly.
		default:
			if strings.HasPrefix(tok, "-") {
				return nil, errUsage("unknown flag for open: %s", tok)
			}
			if target != "" {
				return nil, errUsage("open accepts exactly one note or URL")
			}
			target = tok
		}
	}
	if target == "" {
		return nil, errUsage("open requires <path>[#heading] or an HTTP(S) URL")
	}

	if isAppURL(target) || ipc.IsWebOpenTarget(target) {
		req.URL = target
	} else {
		req.Path, req.Heading = splitPathHeading(target)
	}
	if err := req.ValidateOpen(); err != nil {
		return nil, errUsage("%s", err)
	}
	if req.Path != "" {
		abs, _, _, err := s.resolveNotePath(req.Path, true)
		if err != nil {
			return nil, err
		}
		req.Path = abs
	}
	data := map[string]any{"action": ipc.ActionOpen, "path": req.Path, "heading": req.Heading, "split": req.Split, "url": req.URL}
	if req.Float {
		if req.Path != "" {
			switch strings.ToLower(filepath.Ext(req.Path)) {
			case ".md", ".markdown":
			default:
				return nil, errUsage("floating note must be a Markdown file: %s", req.Path)
			}
		}
		data["float"] = true
	}
	if s.opts.DryRun {
		data["dry_run"] = true
		return &cmdResult{Cmd: "open", Data: data, Human: fmt.Sprintf("Would open %s in running GUI\n", target)}, nil
	}
	dataDir, err := s.ensureDataDir()
	if err != nil {
		return nil, err
	}

	resp, sendErr := ipc.Send(dataDir, req, ipc.DefaultTimeout)
	if sendErr != nil {
		if errors.Is(sendErr, ipc.ErrUnreachable) {
			return nil, errIPCUnreachable("GUI is not running or unreachable at %s (start neue first)", ipc.SocketPath(dataDir))
		}
		return nil, errInternal("ipc open failed: %v", sendErr)
	}
	if !resp.OK {
		return nil, errInternal("GUI rejected open command: %s", resp.Error)
	}

	data["message"] = resp.Message
	return &cmdResult{
		Cmd:   "open",
		Data:  data,
		Human: fmt.Sprintf("Opened %s in running GUI\n", target),
	}, nil
}

func (s *session) runFocus(args []string) (*cmdResult, error) {
	if len(args) > 0 {
		return nil, errUsage("focus takes no arguments")
	}
	dataDir, err := s.ensureDataDir()
	if err != nil {
		return nil, err
	}

	resp, sendErr := ipc.Send(dataDir, ipc.Request{Action: ipc.ActionFocus}, ipc.DefaultTimeout)
	if sendErr != nil {
		if errors.Is(sendErr, ipc.ErrUnreachable) {
			return nil, errIPCUnreachable("GUI is not running or unreachable at %s (start neue first)", ipc.SocketPath(dataDir))
		}
		return nil, errInternal("ipc focus failed: %v", sendErr)
	}
	if !resp.OK {
		return nil, errInternal("GUI rejected focus command: %s", resp.Error)
	}

	return &cmdResult{
		Cmd: "focus",
		Data: map[string]any{
			"action":  ipc.ActionFocus,
			"message": resp.Message,
		},
		Human: "Focused running GUI window\n",
	}, nil
}

func (s *session) runReveal(args []string) (*cmdResult, error) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return nil, errUsage("reveal requires <path>")
	}
	target := args[0]

	var absPath string
	if filepath.IsAbs(target) {
		clean := filepath.Clean(target)
		if _, err := os.Stat(clean); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil, errNotFound("path not found: %s", clean)
			}
			return nil, errInternal("stat %s: %v", clean, err)
		}
		absPath = clean
	} else {
		p, _, _, err := s.resolveNotePath(target, true)
		if err != nil {
			// Also allow revealing a folder inside a vault (confined to vault root).
			if v, verr := s.resolveVaultSpec(""); verr == nil {
				if joined, ok := safeJoinUnder(v.Root, target); ok {
					if rel, okRel := relInsideDir(v.Root, joined); okRel {
						if _, serr := statNoteInRoot(v.Root, rel); serr == nil {
							absPath = joined
						}
					}
				}
			}
			if absPath == "" {
				return nil, err
			}
		} else {
			absPath = p
		}
	}

	dataDir, err := s.ensureDataDir()
	if err != nil {
		return nil, err
	}

	resp, sendErr := ipc.Send(dataDir, ipc.Request{Action: ipc.ActionReveal, Path: absPath}, ipc.DefaultTimeout)
	if sendErr != nil {
		if errors.Is(sendErr, ipc.ErrUnreachable) {
			return nil, errIPCUnreachable("GUI is not running or unreachable at %s (start neue first)", ipc.SocketPath(dataDir))
		}
		return nil, errInternal("ipc reveal failed: %v", sendErr)
	}
	if !resp.OK {
		return nil, errInternal("GUI rejected reveal command: %s", resp.Error)
	}

	return &cmdResult{
		Cmd: "reveal",
		Data: map[string]any{
			"action":  ipc.ActionReveal,
			"path":    absPath,
			"message": resp.Message,
		},
		Human: fmt.Sprintf("Revealed %s in running GUI\n", absPath),
	}, nil
}

func isAppURL(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(low, "neue://") || strings.HasPrefix(low, "object-n-a://") || strings.HasPrefix(low, "incipit://")
}

func splitPathHeading(raw string) (string, string) {
	// If the full string exists verbatim on disk (e.g. a filename containing '#'),
	// keep it intact.
	if _, err := os.Stat(raw); err == nil {
		return raw, ""
	}
	idx := strings.LastIndexByte(raw, '#')
	if idx <= 0 {
		return raw, ""
	}
	return raw[:idx], strings.TrimSpace(raw[idx+1:])
}
