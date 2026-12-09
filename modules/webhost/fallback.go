package webhost

import (
	"context"
	"errors"
	"runtime"
	"sync/atomic"
)

type hostBox struct {
	h Host
}

var (
	cachedHost atomic.Pointer[hostBox]
	newHostFn  = NewHost
)

// NewSession creates a native macOS WKWebView Session.
// It returns errors.ErrUnsupported on non-macOS platforms or when the optional
// native Swift Webhost library is unavailable.
func NewSession(ephemeral bool) (Session, error) {
	host, err := requireHost()
	if err != nil {
		return nil, err
	}
	sess, err := host.NewSession(ephemeral)
	if err != nil {
		return nil, mapHostErr(err)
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

// CookiesForURL returns persistent cookies from WKWebsiteDataStore.default()
// whose domain matches rawURL's host or domain suffix.
func CookiesForURL(ctx context.Context, rawURL string) ([]BridgeCookie, error) {
	host, err := requireHost()
	if err != nil {
		return nil, err
	}
	cookies, err := host.CookiesForURL(ctx, rawURL)
	if err != nil {
		return nil, mapHostErr(err)
	}
	return cookies, nil
}

// SetCookies writes rotated response cookies back into WKWebsiteDataStore.default().
func SetCookies(ctx context.Context, rawURL string, cookies []BridgeCookie) error {
	host, err := requireHost()
	if err != nil {
		return err
	}
	return mapHostErr(host.SetCookies(ctx, rawURL, cookies))
}

// SiteRecords summarizes domains with stored persistent cookies/site data.
func SiteRecords(ctx context.Context) ([]SiteRecord, error) {
	host, err := requireHost()
	if err != nil {
		return nil, err
	}
	records, err := host.SiteRecords(ctx)
	if err != nil {
		return nil, mapHostErr(err)
	}
	return records, nil
}

// ClearSiteData removes cookies and web storage for records matching domain.
func ClearSiteData(ctx context.Context, domain string) error {
	host, err := requireHost()
	if err != nil {
		return err
	}
	return mapHostErr(host.ClearSiteData(ctx, domain))
}

// ClearAllData removes all website data from WKWebsiteDataStore.default().
func ClearAllData(ctx context.Context) error {
	host, err := requireHost()
	if err != nil {
		return err
	}
	return mapHostErr(host.ClearAllData(ctx))
}

// UserAgent returns the cached Safari/WebKit user-agent string.
func UserAgent() (string, error) {
	host, err := requireHost()
	if err != nil {
		return "", err
	}
	ua, err := host.UserAgent()
	if err != nil {
		return "", mapHostErr(err)
	}
	return ua, nil
}

// OpenAuthWindow opens a centered macOS Sign-In panel using WKWebsiteDataStore.default().
func OpenAuthWindow(rawURL string) error {
	host, err := requireHost()
	if err != nil {
		return err
	}
	return mapHostErr(host.OpenAuthWindow(rawURL))
}

// GetAuthPanelState returns the current Sign-In panel status.
// Named GetAuthPanelState because the AuthPanelState struct occupies the
// AuthPanelState identifier in package webhost.
func GetAuthPanelState() (AuthPanelState, error) {
	host, err := requireHost()
	if err != nil {
		return AuthPanelState{}, err
	}
	state, err := host.AuthPanelState()
	if err != nil {
		return AuthPanelState{}, mapHostErr(err)
	}
	return state, nil
}

func requireHost() (Host, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.ErrUnsupported
	}
	host, err := getHost()
	if err != nil {
		return nil, errors.ErrUnsupported
	}
	return host, nil
}

func mapHostErr(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return errors.ErrUnsupported
	}
	return err
}

func getHost() (Host, error) {
	if box := cachedHost.Load(); box != nil {
		return box.h, nil
	}
	// Never hold a mutex across newHostFn(): NewHost() dispatches synchronously
	// to the macOS main thread (//mygo:mainthread), so holding a lock here would
	// deadlock if the UI thread calls getHost() while a background goroutine is
	// waiting on the main thread.
	h, err := newHostFn()
	if err != nil {
		return nil, err
	}
	box := &hostBox{h: h}
	if cachedHost.CompareAndSwap(nil, box) {
		return h, nil
	}
	return cachedHost.Load().h, nil
}
