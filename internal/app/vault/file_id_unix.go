//go:build unix

package vault

import (
	"os"
	"syscall"
)

type fileIdentity struct {
	dev   uint64
	ino   uint64
	valid bool
}

func fileIdentityFromInfo(info os.FileInfo) fileIdentity {
	if info == nil {
		return fileIdentity{}
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return fileIdentity{}
	}
	return fileIdentity{
		dev:   uint64(st.Dev),
		ino:   uint64(st.Ino),
		valid: true,
	}
}
