//go:build !windows

package vault

import "syscall"

func platformFolderID(string) ([2]uint64, error) { return [2]uint64{}, syscall.ENOTSUP }
