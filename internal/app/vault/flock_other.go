//go:build !unix && !windows

package vault

func lockStateFile(lockPath string, exclusive bool) (func(), error) {
	return func() {}, nil
}
