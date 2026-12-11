// Package webhost is an optional macOS Swift MyGo native module wrapping WKWebView
// in a direct AppKit overlay above MyGoSurfaceView, with persistent or ephemeral
// storage, cookie bridging, OAuth sign-in panels, and a pure-Go errors.ErrUnsupported
// fallback on non-macOS platforms or when the native library is unavailable.
package webhost

import (
	"context"
	"io"

	"github.com/egoist/mygo/native"
)

var (
	// ErrInvalidURL is returned when LoadURL or OpenAuthWindow receives an empty or malformed URL.
	ErrInvalidURL = native.NewError("invalid_url")
)

// SessionSnapshot captures the navigation state of a live WKWebView Session in a single FFI call.
type SessionSnapshot struct {
	Seq             uint64
	URL             string
	Title           string
	Progress        float64
	IsLoading       bool
	CanGoBack       bool
	CanGoForward    bool
	Secure          bool
	LastError       string
	PendingPopupURL string
}

// BridgeCookie represents an HTTP cookie bridged between WKWebsiteDataStore and Go's Lite Reader.
type BridgeCookie struct {
	Name        string
	Value       string
	Domain      string
	Path        string
	ExpiresUnix int64
	Secure      bool
	HTTPOnly    bool
	HostOnly    bool
	SameSite    string // "", "lax", "strict", "none"
}

// SiteRecord summarizes stored persistent site data for a domain in WKWebsiteDataStore.
type SiteRecord struct {
	Domain           string
	HasSessionCookie bool
	CookieCount      int
}

// AuthPanelState reports the status of the native Sign-In panel.
type AuthPanelState struct {
	Open            bool
	CompletedDomain string
	FinalURL        string
}

// Host is the native module entry point that constructs WKWebView sessions,
// manages persistent site data / cookie bridging, and presents native Sign-In panels.
//
//mygo:native
//mygo:mainthread
type Host interface {
	// NewSession creates a WKWebView Session. When ephemeral is false, it uses
	// persistent WKWebsiteDataStore.default(). When ephemeral is true, it uses
	// a shared nonPersistent data store so no cookies or storage persist on disk.
	NewSession(ephemeral bool) (Session, error)

	// CookiesForURL returns persistent cookies from WKWebsiteDataStore.default()
	// whose domain matches rawURL's host or registrable suffix.
	CookiesForURL(ctx context.Context, rawURL string) ([]BridgeCookie, error)

	// SetCookies writes rotated response cookies back into WKWebsiteDataStore.default().
	SetCookies(ctx context.Context, rawURL string, cookies []BridgeCookie) error

	// SiteRecords summarizes domains with stored persistent cookies/site data.
	SiteRecords(ctx context.Context) ([]SiteRecord, error)

	// ClearSiteData removes cookies and web storage for records matching domain.
	ClearSiteData(ctx context.Context, domain string) error

	// ClearAllData removes all website data from WKWebsiteDataStore.default().
	ClearAllData(ctx context.Context) error

	// UserAgent returns the real Safari/WebKit user-agent string (cached once).
	UserAgent() (string, error)

	// OpenAuthWindow opens a centered macOS Sign-In panel using WKWebsiteDataStore.default().
	OpenAuthWindow(rawURL string) error

	// AuthPanelState returns the current Sign-In panel status.
	AuthPanelState() (AuthPanelState, error)
}

// Session represents a live native WKWebView host placed via the direct AppKit overlay.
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
	SetPlacement(x, y, w, h, clipX, clipY, clipW, clipH float64, visible, dark bool, bgRGB uint32) error
	Snapshot() (SessionSnapshot, error)
	ConsumePopupURL() (string, error)
	SetMediaSuspended(suspended bool) error
	SetHostWindow(windowPtr uint64) error
}
