//go:build !unix

package litebrowser

import "os"

func openLocalFileNonBlocking(path string) (*os.File, error) {
	return os.Open(path)
}
