//go:build darwin

package terminal

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

func openPTY() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("terminal: open /dev/ptmx: %w", err)
	}
	fd := int(master.Fd())

	if err := unix.IoctlSetInt(fd, unix.TIOCPTYGRANT, 0); err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("terminal: TIOCPTYGRANT: %w", err)
	}
	if err := unix.IoctlSetInt(fd, unix.TIOCPTYUNLK, 0); err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("terminal: TIOCPTYUNLK: %w", err)
	}

	var nameBuf [128]byte
	_, _, errno := syscall.Syscall(
		syscall.SYS_IOCTL,
		uintptr(fd),
		uintptr(unix.TIOCPTYGNAME),
		uintptr(unsafe.Pointer(&nameBuf[0])),
	)
	if errno != 0 {
		_ = master.Close()
		return nil, nil, fmt.Errorf("terminal: TIOCPTYGNAME: %w", errno)
	}
	n := bytes.IndexByte(nameBuf[:], 0)
	if n < 0 {
		n = len(nameBuf)
	}
	slaveName := string(nameBuf[:n])

	slave, err = os.OpenFile(slaveName, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		_ = master.Close()
		return nil, nil, fmt.Errorf("terminal: open slave %s: %w", slaveName, err)
	}
	return master, slave, nil
}

func setPTYSize(master *os.File, cols, rows int) error {
	if master == nil {
		return os.ErrClosed
	}
	ws := &unix.Winsize{
		Row: uint16(clampInt(rows, 1, 65535)),
		Col: uint16(clampInt(cols, 1, 65535)),
	}
	return unix.IoctlSetWinsize(int(master.Fd()), unix.TIOCSWINSZ, ws)
}

func foregroundPgrp(master *os.File) (int, error) {
	if master == nil {
		return 0, os.ErrClosed
	}
	pgrp, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPGRP)
	if err != nil {
		return 0, err
	}
	return int(int32(pgrp)), nil
}

func signalProcessGroup(pid int, sig syscall.Signal) error {
	if pid <= 0 {
		return nil
	}
	return unix.Kill(-pid, sig)
}

func startShellCmd(cfg SessionConfig, slave *os.File) (*exec.Cmd, error) {
	shell, args := resolveShellCommand(cfg, "/bin/zsh")
	cmd := exec.Command(shell, args...)
	if cfg.StartDir != "" {
		cmd.Dir = cfg.StartDir
	}
	cmd.Env = buildShellEnv(cfg.Env)
	cmd.Stdin = slave
	cmd.Stdout = slave
	cmd.Stderr = slave
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setsid:  true,
		Setctty: true,
		Ctty:    0, // stdin in child is dup'd from slave
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("terminal: start %s: %w", filepath.Base(shell), err)
	}
	return cmd, nil
}
