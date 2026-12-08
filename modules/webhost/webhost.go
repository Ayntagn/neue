// Package webhost is an optional macOS Swift MyGo native module wrapping WKWebView
// behind native.View for ephemeral Web-mode browsing, with a pure-Go errors.ErrUnsupported
// fallback on non-macOS platforms or when the native library is unavailable.
package webhost

import (
	"io"

	"github.com/egoist/mygo/native"
)

var (
	// ErrInvalidURL is returned when LoadURL receives an empty or malformed URL.
	ErrInvalidURL = native.NewError("invalid_url")
)

// Host is the native module entry point that constructs WKWebView sessions on the UI thread.
//
//mygo:native
//mygo:mainthread
type Host interface {
	// NewSession creates a WKWebView Session. When ephemeral is true, it uses
	// WKWebsiteDataStore.nonPersistent() so no cookies or storage persist on disk.
	NewSession(ephemeral bool) (Session, error)
}

// Session represents a live native WKWebView host implementing native.View.
// Closing the session immediately stops media/loading, removes the view, and
// releases WKWebView so macOS reclaims the WebContent process.
type Session interface {
	native.View
	io.Closer
	LoadURL(url string) error
	GoBack() error
	GoForward() error
	Reload() error
	Stop() error
	CurrentURL() (string, error)
	Title() (string, error)
	CanGoBack() (bool, error)
	CanGoForward() (bool, error)
	IsLoading() (bool, error)
	SetHidden(hidden bool) error
}
