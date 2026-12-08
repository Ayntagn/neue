package litebrowser

import (
	"bytes"
	"context"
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
		return c.fetchHTTP(ctx, u, false)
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

func (c *Client) fetchHTTP(ctx context.Context, u *url.URL, followedAlt bool) (*Page, error) {
	originalURL := u.String()
	fetchURL := u
	if c.cfg.preferMarkdown() && !followedAlt {
		if rawURL, ok := rewriteGitHubBlobToRaw(u); ok {
			fetchURL = rawURL
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fetchURL.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.cfg.UserAgent)
	if c.cfg.preferMarkdown() {
		req.Header.Set("Accept", "text/markdown, text/html;q=0.9, application/xhtml+xml;q=0.8, application/xml;q=0.7, text/plain;q=0.5")
	} else {
		req.Header.Set("Accept", "text/html, application/xhtml+xml, application/xml;q=0.9, text/plain;q=0.5")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("litebrowser: HTTP %d for %s", resp.StatusCode, fetchURL.String())
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, c.cfg.MaxBytes))
	if err != nil {
		return nil, err
	}

	finalURL := resp.Request.URL
	if finalURL == nil {
		finalURL = fetchURL
	}
	now := time.Now().UTC()
	ct := strings.ToLower(resp.Header.Get("Content-Type"))

	// 1. Direct Markdown or llms.txt shortcut.
	if isMarkdownResponse(ct, finalURL) {
		p := buildMarkdownPage(string(body), originalURL, "", now)
		if fetchURL == u {
			p.FinalURL = finalURL.String()
		}
		return p, nil
	}

	// 2. RSS / Atom XML feed detection.
	if isFeedResponse(ct, body) {
		if fp, ok := ParseFeed(body, finalURL.String(), now); ok {
			return fp, nil
		}
	}

	// 3. Plain text fallback (non-HTML).
	if strings.HasPrefix(ct, "text/plain") && !looksLikeHTML(body) {
		return buildPlainPage(string(body), finalURL.String(), finalURL.Host, now), nil
	}

	// 4. HTML Readability -> CommonMark.
	page := ParseHTML(body, finalURL)
	page.FinalURL = finalURL.String()
	page.FetchedAt = now

	// 5. Optional <link rel="alternate" type="text/markdown"> fast-path.
	if c.cfg.preferMarkdown() && !followedAlt && page.AlternateMarkdownURL != "" {
		if altU, err := url.Parse(page.AlternateMarkdownURL); err == nil && (altU.Scheme == "http" || altU.Scheme == "https") {
			if altPage, err := c.fetchHTTP(ctx, altU, true); err == nil && altPage.SourceKind == SourceMarkdown {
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
