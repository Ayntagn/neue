package litebrowser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Client fetches web pages, Markdown docs, feeds, and allowlisted local files.
type Client struct {
	cfg        Config
	httpClient *http.Client
}

// NewClient constructs a LiteBrowser Client with an in-memory cookie jar and safe caps.
func NewClient(cfg Config) *Client {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultTimeout
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultMaxBytes
	}
	if strings.TrimSpace(cfg.UserAgent) == "" {
		cfg.UserAgent = defaultUA
	}
	jar, _ := cookiejar.New(nil)
	hc := &http.Client{
		Timeout:   cfg.Timeout,
		Jar:       jar,
		Transport: cfg.Transport,
	}
	return &Client{cfg: cfg, httpClient: hc}
}

var domainShorthandRe = regexp.MustCompile(`^[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+(?::\d+)?(?:/.*)?$`)

// ResolveInput resolves user omnibar input into a target URL and reports whether
// it was interpreted as a search query.
func (c *Client) ResolveInput(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "file://") {
		return s, false
	}
	if !strings.ContainsAny(s, " \t\r\n") && domainShorthandRe.MatchString(s) {
		return "https://" + s, false
	}
	if strings.HasPrefix(lower, "localhost") && !strings.ContainsAny(s, " \t") {
		return "http://" + s, false
	}
	return c.searchURL(s), true
}

func (c *Client) searchURL(query string) string {
	q := url.QueryEscape(query)
	eng := strings.TrimSpace(c.cfg.SearchEngine)
	switch strings.ToLower(eng) {
	case "", "ddg", "duckduckgo":
		return "https://html.duckduckgo.com/html/?q=" + q
	case "kagi":
		return "https://kagi.com/search?q=" + q
	case "bing":
		return "https://www.bing.com/search?q=" + q
	default:
		if strings.Contains(eng, "%s") {
			return strings.ReplaceAll(eng, "%s", q)
		}
		return "https://html.duckduckgo.com/html/?q=" + q
	}
}

// Fetch retrieves and normalizes rawInput (URL, domain shorthand, search query, or allowlisted file://).
func (c *Client) Fetch(ctx context.Context, rawInput string) (*Page, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
	defer cancel()

	target, _ := c.ResolveInput(rawInput)
	if target == "" {
		return nil, ErrEmptyInput
	}
	u, err := url.Parse(target)
	if err != nil {
		return nil, fmt.Errorf("litebrowser: invalid URL %q: %w", target, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "file":
		return c.fetchLocalFile(u)
	case "http", "https":
		return c.fetchHTTP(ctx, u, fetchOptions{})
	default:
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedScheme, u.Scheme)
	}
}

func (c *Client) fetchLocalFile(u *url.URL) (*Page, error) {
	// url.Parse already percent-decodes u.Path once; do not unescape again so
	// filenames containing literal "%20" remain intact.
	p := u.Path
	if p == "" {
		return nil, ErrFileNotAllowed
	}
	if !c.isPathAllowed(p) {
		return nil, ErrFileNotAllowed
	}
	f, err := openLocalFileNonBlocking(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s", ErrFileNotRegular, p)
	}
	data, err := io.ReadAll(io.LimitReader(f, c.cfg.MaxBytes))
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	ext := strings.ToLower(filepath.Ext(p))
	switch ext {
	case ".md", ".markdown":
		return buildMarkdownPage(string(data), u.String(), filepath.Base(p), now), nil
	case ".html", ".htm":
		page := ParseHTML(data, u)
		page.FinalURL = u.String()
		page.FetchedAt = now
		return page, nil
	case ".xml", ".rss", ".atom":
		if fp, ok := ParseFeed(data, u.String(), now); ok {
			return fp, nil
		}
	}
	return buildPlainPage(string(data), u.String(), filepath.Base(p), now), nil
}

func (c *Client) isPathAllowed(path string) bool {
	if len(c.cfg.AllowedRoots) == 0 && len(c.cfg.AllowedFiles) == 0 {
		return false
	}
	clean, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		clean = resolved
	}
	for _, allowed := range c.cfg.AllowedFiles {
		a, err := filepath.Abs(allowed)
		if err != nil {
			continue
		}
		if r, err := filepath.EvalSymlinks(a); err == nil {
			a = r
		}
		if clean == a {
			return true
		}
	}
	for _, root := range c.cfg.AllowedRoots {
		r, err := filepath.Abs(root)
		if err != nil {
			continue
		}
		if ev, err := filepath.EvalSymlinks(r); err == nil {
			r = ev
		}
		rel, err := filepath.Rel(r, clean)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

const maxErrorBodySnippet = 64 * 1024

type fetchOptions struct {
	followedAlt       bool
	skipGitHubRewrite bool
	disableAuth       bool
	reuseHTTPClient   *http.Client
}

func (c *Client) newFetchHTTPClient(ctx context.Context, initialURL *url.URL, useAuth bool) *http.Client {
	var jar http.CookieJar
	var bridgeJar *bridgeCookieJar

	if useAuth && c.cfg.CookieProvider != nil && c.cfg.UseAuthCookies {
		bridgeJar = newBridgeCookieJar(ctx, initialURL, c.cfg.CookieProvider, c.cfg.PersistSetCookies)
		jar = bridgeJar
	} else {
		// Cookieless mode: fresh empty jar per fetch so no auth cookies are injected or persisted.
		jar, _ = cookiejar.New(nil)
	}

	hc := &http.Client{
		Timeout:   c.cfg.Timeout,
		Jar:       jar,
		Transport: c.httpClient.Transport,
	}

	if bridgeJar != nil {
		hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			prev := via[len(via)-1]
			if (strings.EqualFold(prev.URL.Scheme, "https") || strings.EqualFold(initialURL.Scheme, "https")) &&
				strings.EqualFold(req.URL.Scheme, "http") {
				bridgeJar.markDowngraded()
				req.Header.Del("Cookie")
			}
			if !sameSiteRegistrable(initialURL, req.URL) || !sameSiteRegistrable(prev.URL, req.URL) {
				bridgeJar.markCrossSiteRedirect()
			}
			return nil
		}
	}

	return hc
}

func (c *Client) effectiveUserAgent(useAuth bool) string {
	if useAuth && c.cfg.UseAuthCookies && strings.TrimSpace(c.cfg.SafariUserAgent) != "" {
		return strings.TrimSpace(c.cfg.SafariUserAgent)
	}
	return c.cfg.UserAgent
}

func sameOrigin(a, b *url.URL) bool {
	if a == nil || b == nil {
		return false
	}
	if !strings.EqualFold(a.Scheme, b.Scheme) {
		return false
	}
	ha := normalizeHost(a.Hostname())
	hb := normalizeHost(b.Hostname())
	if ha == "" || ha != hb {
		return false
	}
	return effectivePort(a) == effectivePort(b)
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return "443"
	case "http":
		return "80"
	default:
		return ""
	}
}

func (c *Client) fetchHTTP(ctx context.Context, u *url.URL, opts fetchOptions) (*Page, error) {
	originalURL := u.String()
	fetchURL := u
	rewroteGitHub := false
	if c.cfg.preferMarkdown() && !opts.followedAlt && !opts.skipGitHubRewrite {
		if rawURL, ok := rewriteGitHubBlobToRaw(u); ok {
			fetchURL = rawURL
			rewroteGitHub = true
		}
	}

	useAuth := !opts.disableAuth && c.cfg.UseAuthCookies

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.effectiveUserAgent(useAuth))
	if c.cfg.preferMarkdown() {
		req.Header.Set("Accept", "text/markdown, text/html;q=0.9, application/xhtml+xml;q=0.8, application/xml;q=0.7, text/plain;q=0.5")
	} else {
		req.Header.Set("Accept", "text/html, application/xhtml+xml, application/xml;q=0.9, text/plain;q=0.5")
	}

	hc := opts.reuseHTTPClient
	if hc == nil {
		hc = c.newFetchHTTPClient(ctx, fetchURL, useAuth)
	}
	resp, err := hc.Do(req)
	if err != nil {
		if rewroteGitHub && useAuth && ctx.Err() == nil {
			return c.fetchHTTP(ctx, u, fetchOptions{
				followedAlt:       opts.followedAlt,
				skipGitHubRewrite: true,
			})
		}
		return nil, err
	}
	defer resp.Body.Close()

	// Private GitHub repos return 401/403/404 on raw.githubusercontent.com;
	// fall back cleanly to the authenticated github.com blob URL.
	if rewroteGitHub && useAuth && ctx.Err() == nil &&
		(resp.StatusCode == http.StatusUnauthorized ||
			resp.StatusCode == http.StatusForbidden ||
			resp.StatusCode == http.StatusNotFound) {
		return c.fetchHTTP(ctx, u, fetchOptions{
			followedAlt:       opts.followedAlt,
			skipGitHubRewrite: true,
		})
	}

	isInspectableError := resp.StatusCode == http.StatusUnauthorized ||
		resp.StatusCode == http.StatusForbidden ||
		resp.StatusCode == http.StatusTooManyRequests ||
		resp.StatusCode == http.StatusServiceUnavailable
	if resp.StatusCode >= 400 && !isInspectableError {
		return nil, fmt.Errorf("litebrowser: HTTP %d for %s", resp.StatusCode, fetchURL.String())
	}

	readLimit := c.cfg.MaxBytes
	if isInspectableError && readLimit > maxErrorBodySnippet {
		readLimit = maxErrorBodySnippet
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, readLimit))
	if err != nil {
		return nil, err
	}

	finalURL := resp.Request.URL
	if finalURL == nil {
		finalURL = fetchURL
	}
	now := time.Now().UTC()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))

	applyAuthMeta := func(p *Page, htmlBytes []byte) *Page {
		p.StatusCode = resp.StatusCode
		authReq, authDom, botChal := DetectAuthState(resp.StatusCode, resp.Header, finalURL, htmlBytes, p.Markdown)
		p.AuthRequired = authReq
		p.AuthDomain = authDom
		p.BotChallenge = botChal
		return p
	}

	// Inspect 401/403/429/503 snippets for BotChallenge or AuthRequired before
	// falling back to a generic HTTP error.
	if isInspectableError {
		var p *Page
		if strings.HasPrefix(ct, "text/plain") && !looksLikeHTML(body) {
			p = buildPlainPage(string(body), finalURL.String(), finalURL.Host, now)
			applyAuthMeta(p, body)
		} else {
			p = ParseHTML(body, finalURL)
			p.FinalURL = finalURL.String()
			p.FetchedAt = now
			applyAuthMeta(p, body)
		}
		if p.BotChallenge || p.AuthRequired {
			return p, nil
		}
		return nil, fmt.Errorf("litebrowser: HTTP %d for %s", resp.StatusCode, fetchURL.String())
	}

	// 1. Direct Markdown or llms.txt shortcut.
	if isMarkdownResponse(ct, finalURL) {
		p := buildMarkdownPage(string(body), originalURL, "", now)
		if fetchURL == u {
			p.FinalURL = finalURL.String()
		}
		return applyAuthMeta(p, nil), nil
	}

	// 2. RSS / Atom XML feed detection.
	if isFeedResponse(ct, body) {
		if fp, ok := ParseFeed(body, finalURL.String(), now); ok {
			return applyAuthMeta(fp, nil), nil
		}
	}

	// 3. Plain text fallback (non-HTML).
	if strings.HasPrefix(ct, "text/plain") && !looksLikeHTML(body) {
		p := buildPlainPage(string(body), finalURL.String(), finalURL.Host, now)
		return applyAuthMeta(p, nil), nil
	}

	// 4. HTML Readability -> CommonMark.
	page := ParseHTML(body, finalURL)
	page.FinalURL = finalURL.String()
	page.FetchedAt = now
	applyAuthMeta(page, body)

	// 5. Optional <link rel="alternate" type="text/markdown"> fast-path.
	if !page.AuthRequired && !page.BotChallenge &&
		c.cfg.preferMarkdown() && !opts.followedAlt && page.AlternateMarkdownURL != "" {
		if altU, err := url.Parse(page.AlternateMarkdownURL); err == nil && (strings.EqualFold(altU.Scheme, "http") || strings.EqualFold(altU.Scheme, "https")) {
			isDowngrade := (strings.EqualFold(finalURL.Scheme, "https") || strings.EqualFold(u.Scheme, "https")) &&
				strings.EqualFold(altU.Scheme, "http")
			altOpts := fetchOptions{followedAlt: true}
			if !sameOrigin(finalURL, altU) || isDowngrade {
				altOpts.disableAuth = true
			} else {
				altOpts.reuseHTTPClient = hc
			}
			if altPage, err := c.fetchHTTP(ctx, altU, altOpts); err == nil && altPage.SourceKind == SourceMarkdown {
				altPage.AlternateMarkdownURL = altU.String()
				if altPage.Title == "" {
					altPage.Title = page.Title
				}
				if altPage.SiteName == "" {
					altPage.SiteName = page.SiteName
				}
				return altPage, nil
			}
		}
	}

	return page, nil
}

// rewriteGitHubBlobToRaw rewrites github.com/{owner}/{repo}/blob/{ref}/{path} to
// raw.githubusercontent.com/{owner}/{repo}/{ref}/{path} for Markdown/text docs.
func rewriteGitHubBlobToRaw(u *url.URL) (*url.URL, bool) {
	if !strings.EqualFold(u.Host, "github.com") {
		return nil, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 5 || parts[2] != "blob" {
		return nil, false
	}
	last := strings.ToLower(parts[len(parts)-1])
	if !strings.HasSuffix(last, ".md") && !strings.HasSuffix(last, ".markdown") && last != "llms.txt" && !strings.HasSuffix(last, ".txt") {
		return nil, false
	}
	rawPath := "/" + parts[0] + "/" + parts[1] + "/" + strings.Join(parts[3:], "/")
	return &url.URL{
		Scheme: "https",
		Host:   "raw.githubusercontent.com",
		Path:   rawPath,
	}, true
}

func isMarkdownResponse(contentType string, u *url.URL) bool {
	if strings.Contains(contentType, "text/markdown") || strings.Contains(contentType, "text/x-markdown") {
		return true
	}
	if u == nil {
		return false
	}
	lp := strings.ToLower(u.Path)
	if strings.HasSuffix(lp, ".md") || strings.HasSuffix(lp, ".markdown") || strings.HasSuffix(lp, "/llms.txt") || lp == "llms.txt" {
		if contentType == "" || strings.HasPrefix(contentType, "text/plain") || strings.HasPrefix(contentType, "application/octet-stream") {
			return true
		}
	}
	return false
}

func isFeedResponse(contentType string, body []byte) bool {
	if strings.Contains(contentType, "rss+xml") || strings.Contains(contentType, "atom+xml") || strings.Contains(contentType, "application/xml") || strings.Contains(contentType, "text/xml") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 512 {
		trimmed = trimmed[:512]
	}
	lower := bytes.ToLower(trimmed)
	return bytes.Contains(lower, []byte("<rss")) || bytes.Contains(lower, []byte("<feed"))
}

func looksLikeHTML(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 256 {
		trimmed = trimmed[:256]
	}
	lower := bytes.ToLower(trimmed)
	return bytes.Contains(lower, []byte("<!doctype html")) || bytes.Contains(lower, []byte("<html")) || bytes.Contains(lower, []byte("<body"))
}
