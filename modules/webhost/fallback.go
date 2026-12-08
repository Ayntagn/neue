package webhost

import (
	"errors"
	"runtime"
	"sync"
)

var (
	hostMu     sync.Mutex
	cachedHost Host
)

// NewSession creates a native macOS WKWebView Session.
// It returns errors.ErrUnsupported on non-macOS platforms or when the optional
// native Swift Webhost library is unavailable.
func NewSession(ephemeral bool) (Session, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.ErrUnsupported
	}
	host, err := getHost()
	if err != nil {
		return nil, errors.ErrUnsupported
	}
	sess, err := host.NewSession(ephemeral)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, errors.ErrUnsupported
		}
		return nil, err
	}
	return sess, nil
}

// Supported reports whether the native WKWebView host is available on this machine.
func Supported() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := getHost()
	return err == nil
}

func getHost() (Host, error) {
	hostMu.Lock()
	defer hostMu.Unlock()
	if cachedHost != nil {
		return cachedHost, nil
	}
	h, err := NewHost()
	if err != nil {
		return nil, err
	}
	cachedHost = h
	return h, nil
}
