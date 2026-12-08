package idebridge

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

const focusCommandTimeout = 2 * time.Second

// BringAppForward brings the named macOS application or .app bundle path to the
// foreground without blocking the caller. Returns ErrNoAppTarget when target is
// empty so callers can distinguish unsupported/terminal custom IDEs.
func BringAppForward(target string) error {
	target = strings.TrimSpace(target)
	if target == "" {
		return ErrNoAppTarget
	}
	if strings.ContainsRune(target, '/') {
		target = strings.TrimRight(target, "/")
		if target == "" {
			return ErrNoAppTarget
		}
	}
	if runtime.GOOS != "darwin" {
		return nil
	}
	return runNonBlocking("open", "-a", target)
}

// ReactivateHostApp asks macOS to bring the current host process back to the
// foreground without blocking. Intended to complement window.Focus() when an
// external IDE session closes.
func ReactivateHostApp() error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	script := fmt.Sprintf(
		`tell application "System Events" to set frontmost of first process whose unix id is %d to true`,
		os.Getpid(),
	)
	return runNonBlocking("osascript", "-e", script)
}

func runNonBlocking(name string, args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), focusCommandTimeout)
	cmd := exec.CommandContext(ctx, name, args...)
	if err := cmd.Start(); err != nil {
		cancel()
		return err
	}
	go func() {
		defer cancel()
		_ = cmd.Wait()
	}()
	return nil
}
