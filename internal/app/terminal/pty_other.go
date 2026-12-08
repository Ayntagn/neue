//go:build !darwin && !linux

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func openPTY() (master, slave *os.File, err error) {
	return nil, nil, errors.ErrUnsupported
}

func setPTYSize(_ *os.File, _, _ int) error {
	return errors.ErrUnsupported
}

func foregroundPgrp(_ *os.File) (int, error) {
	return 0, errors.ErrUnsupported
}

func signalProcessGroup(_ int, _ syscall.Signal) error {
	return nil
}

func startShellCmd(_ SessionConfig, _ *os.File) (*exec.Cmd, error) {
	return nil, errors.ErrUnsupported
}
