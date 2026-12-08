//go:build !unix

package vault

import "os"

type fileIdentity struct {
	dev   uint64
	ino   uint64
	valid bool
}

func fileIdentityFromInfo(info os.FileInfo) fileIdentity {
	return fileIdentity{}
}
