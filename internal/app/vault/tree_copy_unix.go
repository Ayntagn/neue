//go:build unix

package vault

import "syscall"

const treeCopyNonblock = syscall.O_NONBLOCK
