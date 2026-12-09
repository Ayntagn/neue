package litebrowser

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

// bridgeCookieJar implements http.CookieJar for a single authenticated LiteBrowser fetch.
// It enforces strict RFC 6265 §5.4 matching, HTTPS -> HTTP downgrade protection,
// SameSite rules for top-level GET navigations, and optional Set-Cookie write-back.
type bridgeCookieJar struct {
	ctx               context.Context
	initialURL        *url.URL
	provider          CookieProvider
	persistSetCookies bool
	nowFunc           func() time.Time

	mu                sync.Mutex
	downgraded        bool
	crossSiteRedirect bool
	memCookies        []Cookie
}

func newBridgeCookieJar(ctx context.Context, initialURL *url.URL, provider CookieProvider, persistSetCookies bool) *bridgeCookieJar {
	if ctx == nil {
		ctx = context.Background()
	}
	return &bridgeCookieJar{
		ctx:               ctx,
		initialURL:        initialURL,
		provider:          provider,
		persistSetCookies: persistSetCookies,
		nowFunc:           time.Now,
	}
}

func (j *bridgeCookieJar) now() time.Time {
	if j.nowFunc != nil {
		return j.nowFunc()
	}
	return time.Now()
}

func (j *bridgeCookieJar) markDowngraded() {
	j.mu.Lock()
	j.downgraded = true
	j.mu.Unlock()
}

func (j *bridgeCookieJar) markCrossSiteRedirect() {
	j.mu.Lock()
	j.crossSiteRedirect = true
	j.mu.Unlock()
}

// SetCookies records Set-Cookie headers for the current fetch and optionally writes them
// back to the CookieProvider when PersistSetCookies is enabled.
func (j *bridgeCookieJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if u == nil || len(cookies) == 0 {
		return
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return
	}
	isHTTPS := scheme == "https"
	reqHost := normalizeHost(u.Hostname())
	if reqHost == "" {
		return
	}
	now := j.now()
	converted := make([]Cookie, 0, len(cookies))
	for _, hc := range cookies {
		c, ok := convertIncomingCookie(hc, u, reqHost, isHTTPS, now)
		if !ok {
			continue
		}
		converted = append(converted, c)
	}
	if len(converted) == 0 {
		return
	}

	j.mu.Lock()
	persist := j.persistSetCookies
	provider := j.provider
	ctx := j.ctx
	memCopy := append([]Cookie(nil), j.memCookies...)
	j.mu.Unlock()

	// RFC 6265bis §5.6: an insecure (http://) response must never overwrite or
	// evict an existing unexpired Secure cookie with matching name/domain/path.
	if !isHTTPS {
		existing := make([]Cookie, 0, len(memCopy))
		if provider != nil {
			httpsU := *u
			httpsU.Scheme = "https"
			if fetched, err := provider.CookiesForURL(ctx, httpsU.String()); err == nil {
				existing = append(existing, fetched...)
			}
		}
		for _, mc := range memCopy {
			existing = upsertCookie(existing, mc)
		}
		if len(existing) > 0 {
			filtered := converted[:0]
			for _, c := range converted {
				if conflictsWithExistingSecure(c, existing, now) {
					continue
				}
				filtered = append(filtered, c)
			}
			converted = filtered
		}
	}
	if len(converted) == 0 {
		return
	}

	j.mu.Lock()
	for _, c := range converted {
		j.memCookies = upsertCookie(j.memCookies, c)
	}
	j.mu.Unlock()

	if persist && provider != nil {
		// Never propagate or log cookie values on error.
		_ = provider.SaveCookies(ctx, u.String(), converted)
	}
}

// Cookies returns RFC 6265 §5.4 matched cookies for u, sorted longest-path first.
func (j *bridgeCookieJar) Cookies(u *url.URL) []*http.Cookie {
	if u == nil {
		return nil
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil
	}

	j.mu.Lock()
	downgraded := j.downgraded
	crossSite := j.crossSiteRedirect
	provider := j.provider
	ctx := j.ctx
	initialURL := j.initialURL
	memCopy := append([]Cookie(nil), j.memCookies...)
	j.mu.Unlock()

	// Never send cookies across an https -> http downgrade.
	if downgraded && scheme != "https" {
		return nil
	}

	var providerCookies []Cookie
	if provider != nil {
		if fetched, err := provider.CookiesForURL(ctx, u.String()); err == nil {
			providerCookies = fetched
		}
	}

	if len(providerCookies) == 0 && len(memCopy) == 0 {
		return nil
	}

	// Merge provider cookies with in-memory cookies received during this fetch.
	// In-memory Set-Cookie values (including deletions/expirations) override provider entries.
	merged := make([]Cookie, 0, len(providerCookies)+len(memCopy))
	for _, c := range providerCookies {
		merged = append(merged, c)
	}
	for _, c := range memCopy {
		merged = upsertCookie(merged, c)
	}

	now := j.now()
	allowStrict := !crossSite && sameSiteRegistrable(initialURL, u)

	type matchedCookie struct {
		cookie Cookie
		path   string
	}
	matched := make([]matchedCookie, 0, len(merged))
	for _, c := range merged {
		if !matchCookieRFC6265(c, u, now, allowStrict) {
			continue
		}
		matched = append(matched, matchedCookie{
			cookie: c,
			path:   normalizeCookiePath(c.Path),
		})
	}
	if len(matched) == 0 {
		return nil
	}

	// RFC 6265 §5.4: cookies with longer paths are listed before shorter paths.
	sort.SliceStable(matched, func(i, j int) bool {
		return len(matched[i].path) > len(matched[j].path)
	})

	out := make([]*http.Cookie, 0, len(matched))
	for _, m := range matched {
		out = append(out, &http.Cookie{
			Name:  m.cookie.Name,
			Value: m.cookie.Value,
		})
	}
	return out
}

func convertIncomingCookie(hc *http.Cookie, u *url.URL, reqHost string, isHTTPS bool, now time.Time) (Cookie, bool) {
	if hc == nil || strings.TrimSpace(hc.Name) == "" {
		return Cookie{}, false
	}

	// Reject Secure cookies set over a non-HTTPS origin.
	if hc.Secure && !isHTTPS {
		return Cookie{}, false
	}

	rawDom := strings.TrimSpace(hc.Domain)
	lowerName := strings.ToLower(hc.Name)

	// Enforce RFC 6265bis cookie name prefixes.
	if strings.HasPrefix(lowerName, "__secure-") {
		if !isHTTPS || !hc.Secure {
			return Cookie{}, false
		}
	}
	if strings.HasPrefix(lowerName, "__host-") {
		if !isHTTPS || !hc.Secure || rawDom != "" || hc.Path != "/" {
			return Cookie{}, false
		}
	}

	var domain string
	var hostOnly bool
	if rawDom == "" {
		hostOnly = true
		domain = reqHost
	} else {
		hostOnly = false
		domain = normalizeHost(strings.TrimPrefix(rawDom, "."))
		if !isValidCookieDomain(domain, false) {
			return Cookie{}, false
		}
		if !domainMatches(reqHost, domain, false) {
			return Cookie{}, false
		}
	}

	cPath := hc.Path
	if cPath == "" || !strings.HasPrefix(cPath, "/") {
		cPath = defaultCookiePath(u.EscapedPath())
	}

	var expires time.Time
	var deleted bool
	switch {
	case hc.MaxAge < 0:
		// Explicit deletion: mark Deleted + negative epoch so downstream stores
		// delete the cookie instead of treating Unix 0 as a session cookie.
		deleted = true
		expires = time.Unix(-1, 0).UTC()
	case hc.MaxAge > 0:
		expires = now.Add(time.Duration(hc.MaxAge) * time.Second).UTC()
	case !hc.Expires.IsZero():
		expires = hc.Expires.UTC()
		if !expires.After(now) || expires.Unix() <= 0 {
			deleted = true
			expires = time.Unix(-1, 0).UTC()
		}
	}

	return Cookie{
		Name:     hc.Name,
		Value:    hc.Value,
		Domain:   domain,
		Path:     cPath,
		Expires:  expires,
		Deleted:  deleted,
		Secure:   hc.Secure,
		HTTPOnly: hc.HttpOnly,
		HostOnly: hostOnly,
		SameSite: httpSameSiteToString(hc.SameSite),
	}, true
}

func conflictsWithExistingSecure(incoming Cookie, existing []Cookie, now time.Time) bool {
	cDom := normalizeHost(strings.TrimPrefix(strings.TrimSpace(incoming.Domain), "."))
	cPath := normalizeCookiePath(incoming.Path)
	for _, old := range existing {
		if !old.Secure || old.Deleted {
			continue
		}
		if !old.Expires.IsZero() && !old.Expires.After(now) {
			continue
		}
		if old.Name != incoming.Name {
			continue
		}
		oldDom := normalizeHost(strings.TrimPrefix(strings.TrimSpace(old.Domain), "."))
		if !domainsOverlap(oldDom, old.HostOnly, cDom, incoming.HostOnly) {
			continue
		}
		oldPath := normalizeCookiePath(old.Path)
		if !pathsOverlap(oldPath, cPath) {
			continue
		}
		return true
	}
	return false
}

func domainsOverlap(d1 string, hostOnly1 bool, d2 string, hostOnly2 bool) bool {
	return domainMatches(d1, d2, hostOnly2) || domainMatches(d2, d1, hostOnly1)
}

func pathsOverlap(p1, p2 string) bool {
	return pathMatches(p1, p2) || pathMatches(p2, p1)
}

func matchCookieRFC6265(c Cookie, u *url.URL, now time.Time, allowStrict bool) bool {
	if strings.TrimSpace(c.Name) == "" || c.Deleted {
		return false
	}

	// Expiry check.
	if !c.Expires.IsZero() && !c.Expires.After(now) {
		return false
	}

	// Domain validation and matching.
	rawDom := strings.TrimSpace(c.Domain)
	if rawDom == "" {
		return false
	}
	domain := normalizeHost(strings.TrimPrefix(rawDom, "."))
	if !isValidCookieDomain(domain, c.HostOnly) {
		return false
	}
	reqHost := normalizeHost(u.Hostname())
	if !domainMatches(reqHost, domain, c.HostOnly) {
		return false
	}

	// Path matching (RFC 6265 §5.1.4) using raw escaped path.
	reqPath := u.EscapedPath()
	if reqPath == "" {
		reqPath = "/"
	}
	cookiePath := normalizeCookiePath(c.Path)
	if !pathMatches(reqPath, cookiePath) {
		return false
	}

	// Secure & prefix checks.
	scheme := strings.ToLower(u.Scheme)
	if c.Secure {
		if scheme != "https" && !(scheme == "http" && isLocalSecureHost(reqHost)) {
			return false
		}
	}
	lowerName := strings.ToLower(c.Name)
	if strings.HasPrefix(lowerName, "__secure-") {
		if !c.Secure || scheme != "https" {
			return false
		}
	}
	if strings.HasPrefix(lowerName, "__host-") {
		if !c.Secure || !c.HostOnly || cookiePath != "/" || scheme != "https" {
			return false
		}
	}

	// SameSite check for top-level GET navigation.
	switch strings.ToLower(strings.TrimSpace(c.SameSite)) {
	case "", "lax", "none":
		// Allowed for top-level GET navigations.
	case "strict":
		if !allowStrict {
			return false
		}
	default:
		return false
	}

	return true
}

func isValidCookieDomain(domain string, hostOnly bool) bool {
	if domain == "" || strings.HasPrefix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	if isIPAddress(domain) {
		// IP addresses are only valid as HostOnly cookies.
		return hostOnly
	}
	if !strings.Contains(domain, ".") {
		// Drop bare single-label TLDs ("com", "cn", "org", etc.); only allow HostOnly localhost.
		return hostOnly && domain == "localhost"
	}
	if !hostOnly {
		// Reject both ICANN and private Public Suffix List entries (e.g. co.uk, github.io, vercel.app).
		if ps, _ := publicsuffix.PublicSuffix(domain); ps == domain {
			return false
		}
		if _, err := publicsuffix.EffectiveTLDPlusOne(domain); err != nil {
			return false
		}
	}
	return true
}

func domainMatches(reqHost, cookieDomain string, hostOnly bool) bool {
	if reqHost == "" || cookieDomain == "" {
		return false
	}
	reqIP := net.ParseIP(reqHost)
	cookieIP := net.ParseIP(cookieDomain)
	if reqIP != nil || cookieIP != nil {
		if !hostOnly || reqIP == nil || cookieIP == nil {
			return false
		}
		return reqIP.Equal(cookieIP)
	}
	if hostOnly {
		return reqHost == cookieDomain
	}
	return reqHost == cookieDomain || strings.HasSuffix(reqHost, "."+cookieDomain)
}

func pathMatches(reqPath, cookiePath string) bool {
	if reqPath == cookiePath {
		return true
	}
	if !strings.HasPrefix(reqPath, cookiePath) {
		return false
	}
	if strings.HasSuffix(cookiePath, "/") {
		return true
	}
	return len(reqPath) > len(cookiePath) && reqPath[len(cookiePath)] == '/'
}

func normalizeCookiePath(p string) string {
	if p == "" || !strings.HasPrefix(p, "/") {
		return "/"
	}
	return p
}

// defaultCookiePath implements RFC 6265 §5.1.4 default-path computation.
func defaultCookiePath(uriPath string) string {
	if uriPath == "" || !strings.HasPrefix(uriPath, "/") {
		return "/"
	}
	idx := strings.LastIndexByte(uriPath, '/')
	if idx <= 0 {
		return "/"
	}
	return uriPath[:idx]
}

func normalizeHost(h string) string {
	h = strings.ToLower(strings.TrimSpace(h))
	if net.ParseIP(h) == nil {
		h = strings.TrimSuffix(h, ".")
	}
	return h
}

func isIPAddress(host string) bool {
	return net.ParseIP(host) != nil
}

func isLocalSecureHost(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func sameSiteRegistrable(initialURL, targetURL *url.URL) bool {
	if initialURL == nil || targetURL == nil {
		return true
	}
	a := registrableHost(initialURL.Hostname())
	b := registrableHost(targetURL.Hostname())
	return a != "" && a == b
}

func registrableHost(host string) string {
	h := normalizeHost(host)
	if h == "" || h == "localhost" || isIPAddress(h) {
		return h
	}
	if etld1, err := publicsuffix.EffectiveTLDPlusOne(h); err == nil && etld1 != "" {
		return etld1
	}
	return h
}

func httpSameSiteToString(ss http.SameSite) string {
	switch ss {
	case http.SameSiteLaxMode:
		return "lax"
	case http.SameSiteStrictMode:
		return "strict"
	case http.SameSiteNoneMode:
		return "none"
	default:
		return ""
	}
}

func cookieKey(c Cookie) string {
	dom := normalizeHost(strings.TrimPrefix(strings.TrimSpace(c.Domain), "."))
	p := normalizeCookiePath(c.Path)
	return c.Name + "\x00" + dom + "\x00" + p
}

func upsertCookie(list []Cookie, c Cookie) []Cookie {
	key := cookieKey(c)
	for i := range list {
		if cookieKey(list[i]) == key {
			list[i] = c
			return list
		}
	}
	return append(list, c)
}
