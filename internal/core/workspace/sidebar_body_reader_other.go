//go:build !darwin

package workspace

type sidebarBodyReader struct{}

func (*sidebarBodyReader) close() error { return nil }
