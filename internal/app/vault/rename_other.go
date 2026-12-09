//go:build !darwin && !linux && !windows

package vault

import (
	"os"
	"syscall"
)

func renameExclusive(src *os.File, old string, dst *os.File, new string) error {
	return syscall.ENOTSUP
}
