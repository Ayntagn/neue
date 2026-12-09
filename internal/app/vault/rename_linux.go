package vault

import (
	"os"

	"golang.org/x/sys/unix"
)

func renameExclusive(src *os.File, old string, dst *os.File, new string) error {
	return unix.Renameat2(int(src.Fd()), old, int(dst.Fd()), new, unix.RENAME_NOREPLACE)
}
