package window

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	"github.com/caelyreth/incipit/internal/ui/settings"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo/ui"
)

const (
	browserSiteOpTimeout  = 5 * time.Second
	authPanelPollInterval = 250 * time.Millisecond
)

// browserWebHostOps allows headless tests to substitute mock WebKit host hooks
// without requiring a live macOS NSWindow or WKWebsiteDataStore.
type browserWebHostOps struct {
	supported         func() bool
	newSession        func(ephemeral bool) (webhost.Session, error)
	cookiesForURL     func(ctx context.Context, rawURL string) ([]webhost.BridgeCookie, error)
	setCookies        func(ctx context.Context, rawURL string, cookies []webhost.BridgeCookie) error
	siteRecords       func(ctx context.Context) ([]webhost.SiteRecord, error)
	clearSiteData     func(ctx context.Context, domain string) error
	clearAllData      func(ctx context.Context) error
	userAgent         func() (string, error)
	openAuthWindow    func(rawURL string) error
	getAuthPanelState func() (webhost.AuthPanelState, error)
}

func (a *AppState) webHostSupported() bool {
	if a != nil && a.browserHost != nil && a.browserHost.supported != nil {
		return a.browserHost.supported()
	}
	return webhost.Supported()
}

func (a *AppState) newWebSession(ephemeral bool) (webhost.Session, error) {
	if a != nil && a.browserHost != nil && a.browserHost.newSession != nil {
		return a.browserHost.newSession(ephemeral)
	}
	return webhost.NewSession(ephemeral)
}

func (a *AppState) webHostCookiesForURL(ctx context.Context, rawURL string) ([]webhost.BridgeCookie, error) {
	if a != nil && a.browserHost != nil && a.browserHost.cookiesForURL != nil {
		return a.browserHost.cookiesForURL(ctx, rawURL)
	}
	return webhost.CookiesForURL(ctx, rawURL)
}

func (a *AppState) webHostSetCookies(ctx context.Context, rawURL string, cookies []webhost.BridgeCookie) error {
	if a != nil && a.browserHost != nil && a.browserHost.setCookies != nil {
		return a.browserHost.setCookies(ctx, rawURL, cookies)
	}
	return webhost.SetCookies(ctx, rawURL, cookies)
}

func (a *AppState) webHostSiteRecords(ctx context.Context) ([]webhost.SiteRecord, error) {
	if a != nil && a.browserHost != nil && a.browserHost.siteRecords != nil {
		return a.browserHost.siteRecords(ctx)
	}
	return webhost.SiteRecords(ctx)
}

func (a *AppState) webHostClearSiteData(ctx context.Context, domain string) error {
	if a != nil && a.browserHost != nil && a.browserHost.clearSiteData != nil {
		return a.browserHost.clearSiteData(ctx, domain)
	}
	return webhost.ClearSiteData(ctx, domain)
}

func (a *AppState) webHostClearAllData(ctx context.Context) error {
	if a != nil && a.browserHost != nil && a.browserHost.clearAllData != nil {
		return a.browserHost.clearAllData(ctx)
	}
	return webhost.ClearAllData(ctx)
}

func (a *AppState) webHostUserAgent() (string, error) {
	if a != nil && a.browserHost != nil && a.browserHost.userAgent != nil {
		return a.browserHost.userAgent()
	}
	return webhost.UserAgent()
}

func (a *AppState) webHostOpenAuthWindow(rawURL string) error {
	if a != nil && a.browserHost != nil && a.browserHost.openAuthWindow != nil {
		return a.browserHost.openAuthWindow(rawURL)
	}
	return webhost.OpenAuthWindow(rawURL)
}

func (a *AppState) webHostGetAuthPanelState() (webhost.AuthPanelState, error) {
	if a != nil && a.browserHost != nil && a.browserHost.getAuthPanelState != nil {
		return a.browserHost.getAuthPanelState()
	}
	return webhost.GetAuthPanelState()
}

// webhostCookieProvider bridges WKWebsiteDataStore cookies transiently into
// litebrowser.Client without duplicating credentials onto disk.
type webhostCookieProvider struct {
	app *AppState
}

func (a *AppState) webCookieProvider() litebrowser.CookieProvider {
	return &webhostCookieProvider{app: a}
}

func (p *webhostCookieProvider) CookiesForURL(ctx context.Context, rawURL string) ([]litebrowser.Cookie, error) {
	if p == nil || p.app == nil {
		return nil, nil
	}
	raw, err := p.app.webHostCookiesForURL(ctx, rawURL)
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			return nil, nil
		}
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]litebrowser.Cookie, 0, len(raw))
	for _, bc := range raw {
		var exp time.Time
		deleted := bc.ExpiresUnix < 0
		if bc.ExpiresUnix > 0 {
			exp = time.Unix(bc.ExpiresUnix, 0).UTC()
		}
		out = append(out, litebrowser.Cookie{
			Name:     bc.Name,
			Value:    bc.Value,
			Domain:   bc.Domain,
			Path:     bc.Path,
			Expires:  exp,
			Deleted:  deleted,
			Secure:   bc.Secure,
			HTTPOnly: bc.HTTPOnly,
			HostOnly: bc.HostOnly,
			SameSite: bc.SameSite,
		})
	}
	return out, nil
}

func (p *webhostCookieProvider) SaveCookies(ctx context.Context, rawURL string, cookies []litebrowser.Cookie) error {
	if p == nil || p.app == nil || len(cookies) == 0 {
		return nil
	}
	out := make([]webhost.BridgeCookie, 0, len(cookies))
	for _, c := range cookies {
		var expUnix int64
		if c.Deleted {
			expUnix = -1
		} else if !c.Expires.IsZero() {
			expUnix = c.Expires.UTC().Unix()
			if expUnix <= 0 {
				expUnix = -1
			}
		}
		out = append(out, webhost.BridgeCookie{
			Name:        c.Name,
			Value:       c.Value,
			Domain:      c.Domain,
			Path:        c.Path,
			ExpiresUnix: expUnix,
			Secure:      c.Secure,
			HTTPOnly:    c.HTTPOnly,
			HostOnly:    c.HostOnly,
			SameSite:    c.SameSite,
		})
	}
	err := p.app.webHostSetCookies(ctx, rawURL, out)
	if errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}

// safariUserAgent returns and lazily caches the native Safari/WebKit UA string.
// Only non-empty UAs are cached so an early empty probe retries once Swift is ready.
func (a *AppState) safariUserAgent() string {
	if a == nil {
		return ""
	}
	a.browserAuthMu.Lock()
	cached := a.browserSafariUA
	a.browserAuthMu.Unlock()
	if cached != "" {
		return cached
	}
	ua, err := a.webHostUserAgent()
	if err != nil {
		return ""
	}
	ua = strings.TrimSpace(ua)
	if ua == "" {
		return ""
	}
	a.browserAuthMu.Lock()
	a.browserSafariUA = ua
	a.browserAuthMu.Unlock()
	return ua
}

// syncBrowserSitesToSettings copies the cached WebKit site list onto Settings
// strictly on the UI thread.
func (a *AppState) syncBrowserSitesToSettings() {
	if a == nil {
		return
	}
	a.browserSitesMu.Lock()
	cached := make([]settings.BrowserSiteEntry, len(a.browserSitesCached))
	copy(cached, a.browserSitesCached)
	a.browserSitesDirty = false
	a.browserSitesMu.Unlock()
	a.Settings.BrowserSites = cached
}

// drainBrowserAuthState flushes any completed background site-record updates
// onto Settings on the UI thread.
func (a *AppState) drainBrowserAuthState() {
	if a == nil {
		return
	}
	a.browserSitesMu.Lock()
	dirty := a.browserSitesDirty
	a.browserSitesMu.Unlock()
	if dirty {
		a.syncBrowserSitesToSettings()
	}
}

// refreshBrowserSitesAsync queries persistent WebKit site records off the UI
// thread and updates Settings.BrowserSites safely on completion.
func (a *AppState) refreshBrowserSitesAsync() {
	if a == nil || a.closing.Load() {
		return
	}
	a.browserSitesMu.Lock()
	a.browserSitesSeq++
	seq := a.browserSitesSeq
	a.browserSitesMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), browserSiteOpTimeout)
		defer cancel()
		records, err := a.webHostSiteRecords(ctx)
		if err != nil {
			if errors.Is(err, errors.ErrUnsupported) {
				a.browserSitesMu.Lock()
				if a.browserSitesSeq == seq {
					a.browserSitesCached = nil
					a.browserSitesDirty = true
				}
				a.browserSitesMu.Unlock()
				a.wakeNonBlocking()
			}
			return
		}
		entries := make([]settings.BrowserSiteEntry, 0, len(records))
		for _, r := range records {
			entries = append(entries, settings.BrowserSiteEntry{
				Domain:           r.Domain,
				HasSessionCookie: r.HasSessionCookie,
				CookieCount:      r.CookieCount,
			})
		}
		a.browserSitesMu.Lock()
		changed := a.browserSitesSeq == seq
		if changed {
			a.browserSitesCached = entries
			a.browserSitesDirty = true
		}
		a.browserSitesMu.Unlock()
		if changed {
			a.wakeNonBlocking()
		}
	}()
}

// normalizeBrowserSignInURL normalizes a bare domain or URL input from Settings
// into a valid http(s) URL suitable for OpenAuthWindow or Web mode.
func normalizeBrowserSignInURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return ""
	}
	return u.String()
}

// signInBrowserSite launches the native Sign-In panel for rawURL (or falls back
// to opening a Web-mode browser pane when OpenAuthWindow is unsupported).
func (a *AppState) signInBrowserSite(rawURL string) {
	if a == nil {
		return
	}
	target := normalizeBrowserSignInURL(rawURL)
	if target == "" {
		return
	}
	err := a.webHostOpenAuthWindow(target)
	if err == nil {
		a.authPanelActive = true
		a.authPanelWaitingSettings = true
		a.authPanelLastPoll = time.Time{}
		a.redraw()
		return
	}
	if errors.Is(err, errors.ErrUnsupported) {
		if id, openErr := a.OpenBrowser(target, false); openErr == nil {
			if bp := a.browsers[id]; bp != nil {
				bp.switchToWebURL(target)
			}
		}
	}
}

// signOutBrowserSite clears stored WebKit cookies and site data for domain off
// the UI thread and refreshes the Settings site list afterward.
func (a *AppState) signOutBrowserSite(domain string) {
	if a == nil || a.closing.Load() {
		return
	}
	target := strings.TrimSpace(domain)
	if target == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), browserSiteOpTimeout)
		defer cancel()
		if err := a.webHostClearSiteData(ctx, target); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			if a.Notices != nil {
				a.fail(locales.ToolkitBrowserSignOut(), err)
			}
			a.wakeNonBlocking()
		}
		a.refreshBrowserSitesAsync()
	}()
}

// clearBrowserDataAsync clears all persistent WebKit storage off the UI thread.
func (a *AppState) clearBrowserDataAsync() {
	if a == nil {
		return
	}
	a.browserSitesMu.Lock()
	a.browserSitesSeq++
	a.browserSitesCached = nil
	a.browserSitesDirty = true
	a.browserSitesMu.Unlock()
	a.Settings.BrowserSites = nil

	if a.closing.Load() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), browserSiteOpTimeout)
		defer cancel()
		if err := a.webHostClearAllData(ctx); err != nil && !errors.Is(err, errors.ErrUnsupported) {
			if a.Notices != nil {
				a.fail(locales.ToolkitBrowserClearData(), err)
			}
			a.wakeNonBlocking()
		}
		a.refreshBrowserSitesAsync()
	}()
}

// pollAuthPanel checks the native Sign-In panel status while a login flow is
// active, refreshing Settings sites and auto-returning Lite Reader panes on completion.
func (a *AppState) pollAuthPanel(c *ui.Context) {
	a.pollAuthPanelFor(c, nil)
}

func (a *AppState) pollAuthPanelFor(c *ui.Context, host *floatingPane) {
	if a == nil || !a.authPanelActive {
		return
	}
	var owner *floatingPane
	if id := a.authPanelWaitingPane; id != 0 {
		owner = a.floatingForPage(id)
	}
	if owner != host {
		return
	}
	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	if !a.authPanelLastPoll.IsZero() && now.Sub(a.authPanelLastPoll) < 150*time.Millisecond {
		if c != nil {
			c.After(authPanelPollInterval)
		}
		return
	}
	a.authPanelLastPoll = now

	st, err := a.webHostGetAuthPanelState()
	if err != nil {
		a.authPanelActive = false
		a.authPanelWaitingSettings = false
		if paneID := a.authPanelWaitingPane; paneID != 0 {
			a.authPanelWaitingPane = 0
			if bp := a.browsers[paneID]; bp != nil {
				bp.mu.Lock()
				bp.waitingAuthPanel = false
				bp.mu.Unlock()
			}
		}
		return
	}

	if st.Open {
		if c != nil {
			c.After(authPanelPollInterval)
		}
		return
	}

	// Panel closed: reconcile waiting Settings and/or Lite Reader pane.
	a.authPanelActive = false
	completed := strings.TrimSpace(st.CompletedDomain)
	fromSettings := a.authPanelWaitingSettings
	a.authPanelWaitingSettings = false
	paneID := a.authPanelWaitingPane
	a.authPanelWaitingPane = 0

	if completed != "" || fromSettings {
		a.refreshBrowserSitesAsync()
	}

	if paneID == 0 {
		return
	}
	bp := a.browsers[paneID]
	if bp == nil {
		return
	}
	bp.mu.Lock()
	returnURL := bp.authReturnURL
	shouldRetry := completed != "" &&
		returnURL != "" &&
		bp.mode == browserModeLite &&
		bp.loadGen == bp.authStartLoadGen &&
		!bp.privateMode &&
		a.Product.Toolkit.Browser.Normalized().RememberLogins
	bp.waitingAuthPanel = false
	if shouldRetry {
		bp.authReturning = true
		bp.authRetriedURL = returnURL
		bp.authRetryFailed = false
		if bp.dismissedAuthDomains != nil {
			delete(bp.dismissedAuthDomains, strings.ToLower(completed))
		}
	}
	bp.mu.Unlock()

	if shouldRetry {
		bp.fetchLite(returnURL, bp.omnibarEditGen)
	}
}
