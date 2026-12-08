//go:build unix

package litebrowser

import (
	"os"
	"syscall"
)

func openLocalFileNonBlocking(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
