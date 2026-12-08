package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const cliBinaryName = "object-n-a"

func (s *session) runCLIInstall(args []string) (string, *cmdResult, error) {
	if len(args) == 0 {
		return "cli", nil, errUsage("cli requires a subcommand: install | uninstall | status")
	}
	sub := args[0]
	rest := args[1:]

	var (
		prefix string
		force  bool
	)
	for i := 0; i < len(rest); i++ {
		tok := rest[i]
		switch {
		case tok == "--prefix":
			if i+1 >= len(rest) {
				return "cli." + sub, nil, errUsage("--prefix requires a directory path")
			}
			i++
			prefix = rest[i]
		case strings.HasPrefix(tok, "--prefix="):
			prefix = strings.TrimPrefix(tok, "--prefix=")
		case tok == "--force":
			force = true
		default:
			return "cli." + sub, nil, errUsage("unknown argument for cli %s: %s", sub, tok)
		}
	}

	resolvedPrefix, err := resolveInstallPrefix(prefix)
	if err != nil {
		return "cli." + sub, nil, errInternal("resolve prefix: %v", err)
	}
	linkPath := filepath.Join(resolvedPrefix, cliBinaryName)

	switch sub {
	case "install":
		res, ierr := s.cliInstall(resolvedPrefix, linkPath, force)
		return "cli.install", res, ierr
	case "uninstall":
		res, uerr := s.cliUninstall(linkPath, force)
		return "cli.uninstall", res, uerr
	case "status":
		res, serr := s.cliStatus(resolvedPrefix, linkPath)
		return "cli.status", res, serr
	default:
		return "cli." + sub, nil, errUsage("unknown cli subcommand %q (expected: install | uninstall | status)", sub)
	}
}

func resolveInstallPrefix(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, ".local", "bin"), nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			p = home
		} else {
			p = filepath.Join(home, p[2:])
		}
	}
	return filepath.Abs(p)
}

func currentExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if eval, eerr := filepath.EvalSymlinks(exe); eerr == nil {
		exe = eval
	}
	return filepath.Clean(exe), nil
}

func dirInEnvPath(dir string) bool {
	cleanDir := filepath.Clean(dir)
	if eval, err := filepath.EvalSymlinks(cleanDir); err == nil {
		cleanDir = eval
	}
	for _, entry := range filepath.SplitList(os.Getenv("PATH")) {
		if entry == "" {
			continue
		}
		c := filepath.Clean(entry)
		if eval, err := filepath.EvalSymlinks(c); err == nil {
			c = eval
		}
		if c == cleanDir {
			return true
		}
	}
	return false
}

func (s *session) cliInstall(prefix, linkPath string, force bool) (*cmdResult, error) {
	exe, err := currentExecutablePath()
	if err != nil {
		return nil, errInternal("resolve current executable: %v", err)
	}

	alreadyMatches := false
	if info, lerr := os.Lstat(linkPath); lerr == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			if target, rerr := os.Readlink(linkPath); rerr == nil && filepath.Clean(target) == exe {
				alreadyMatches = true
			}
		} else if !force {
			return nil, errConflict(
				fmt.Sprintf("%s already exists and is not a symlink (pass --force to replace)", linkPath),
				map[string]any{"symlink": linkPath},
			)
		}
	} else if !errors.Is(lerr, os.ErrNotExist) {
		return nil, errInternal("lstat %s: %v", linkPath, lerr)
	}

	if !s.opts.DryRun && !alreadyMatches {
		if err := os.MkdirAll(prefix, 0o755); err != nil {
			return nil, errInternal("create prefix directory %s: %v", prefix, err)
		}
		if err := os.Remove(linkPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, errInternal("remove existing %s: %v", linkPath, err)
		}
		if err := os.Symlink(exe, linkPath); err != nil {
			return nil, errInternal("create symlink %s -> %s: %v", linkPath, exe, err)
		}
	}

	inPath := dirInEnvPath(prefix)
	var warnings []string
	if !inPath {
		warnings = append(warnings, fmt.Sprintf("%s is not in your PATH; add `export PATH=\"%s:$PATH\"` to your shell profile", prefix, prefix))
	}

	data := map[string]any{
		"installed": true,
		"symlink":   linkPath,
		"target":    exe,
		"prefix":    prefix,
		"inPath":    inPath,
		"unchanged": alreadyMatches,
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}
	tag := ""
	if s.opts.DryRun {
		tag = "[dry-run] "
	}
	return &cmdResult{
		Cmd:      "cli.install",
		Data:     data,
		Warnings: warnings,
		Human:    fmt.Sprintf("%sInstalled CLI symlink %s -> %s (inPath=%v)\n", tag, linkPath, exe, inPath),
	}, nil
}

func (s *session) cliUninstall(linkPath string, force bool) (*cmdResult, error) {
	info, lerr := os.Lstat(linkPath)
	if lerr != nil {
		if errors.Is(lerr, os.ErrNotExist) {
			return &cmdResult{
				Cmd: "cli.uninstall",
				Data: map[string]any{
					"removed": false,
					"existed": false,
					"symlink": linkPath,
				},
				Human: fmt.Sprintf("CLI symlink %s is not installed.\n", linkPath),
			}, nil
		}
		return nil, errInternal("lstat %s: %v", linkPath, lerr)
	}
	if info.Mode()&os.ModeSymlink == 0 && !force {
		return nil, errConflict(
			fmt.Sprintf("%s is not a symlink; refusing to remove without --force", linkPath),
			map[string]any{"symlink": linkPath},
		)
	}
	if !s.opts.DryRun {
		if err := os.Remove(linkPath); err != nil {
			return nil, errInternal("remove %s: %v", linkPath, err)
		}
	}
	data := map[string]any{
		"removed": true,
		"existed": true,
		"symlink": linkPath,
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}
	tag := ""
	if s.opts.DryRun {
		tag = "[dry-run] "
	}
	return &cmdResult{
		Cmd:   "cli.uninstall",
		Data:  data,
		Human: fmt.Sprintf("%sRemoved CLI symlink %s\n", tag, linkPath),
	}, nil
}

func (s *session) cliStatus(prefix, linkPath string) (*cmdResult, error) {
	exe, _ := currentExecutablePath()
	inPath := dirInEnvPath(prefix)
	resolvedPath, _ := exec.LookPath(cliBinaryName)

	installed := false
	isSymlink := false
	target := ""
	targetExists := false
	targetMatches := false

	if info, lerr := os.Lstat(linkPath); lerr == nil {
		installed = true
		if info.Mode()&os.ModeSymlink != 0 {
			isSymlink = true
			if t, rerr := os.Readlink(linkPath); rerr == nil {
				target = t
				if _, serr := os.Stat(t); serr == nil {
					targetExists = true
				}
				if filepath.Clean(t) == exe {
					targetMatches = true
				}
			}
		} else {
			target = linkPath
			targetExists = true
		}
	}

	data := map[string]any{
		"installed":     installed,
		"isSymlink":     isSymlink,
		"symlink":       linkPath,
		"prefix":        prefix,
		"target":        target,
		"targetExists":  targetExists,
		"targetMatches": targetMatches,
		"executable":    exe,
		"inPath":        inPath,
		"resolvedPath":  resolvedPath,
	}

	var human strings.Builder
	fmt.Fprintf(&human, "Installed:  %v\n", installed)
	fmt.Fprintf(&human, "Symlink:    %s\n", linkPath)
	if target != "" {
		fmt.Fprintf(&human, "Target:     %s (exists=%v, matchesCurrent=%v)\n", target, targetExists, targetMatches)
	}
	fmt.Fprintf(&human, "In PATH:    %v\n", inPath)
	if resolvedPath != "" {
		fmt.Fprintf(&human, "LookPath:   %s\n", resolvedPath)
	}

	return &cmdResult{
		Cmd:   "cli.status",
		Data:  data,
		Human: human.String(),
	}, nil
}
