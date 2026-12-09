// Package litebrowser provides a pure-Go, zero-cgo lightweight HTTP/HTML Lite Reader
// engine that converts web pages, Markdown docs, and RSS/Atom feeds into clean CommonMark
// with TOC extraction, video poster cards, JS-SPA detection, and vault clipping.
package litebrowser

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	defaultTimeout  = 15 * time.Second
	defaultMaxBytes = 5 * 1024 * 1024 // 5 MB HTML/doc cap
	defaultUA       = "object-N-A-LiteReader/1.0 (+https://github.com/caelyreth/incipit)"
)

var (
	// ErrFileNotAllowed is returned when a file:// URL points outside AllowedRoots / AllowedFiles.
	ErrFileNotAllowed = errors.New("litebrowser: local file path is outside allowed roots")
	// ErrFileNotRegular is returned when a file:// URL targets a non-regular file (FIFO, device, directory, socket).
	ErrFileNotRegular = errors.New("litebrowser: local file target is not a regular file")
	// ErrUnsupportedScheme is returned for URL schemes other than http, https, and file.
	ErrUnsupportedScheme = errors.New("litebrowser: unsupported URL scheme")
	// ErrEmptyInput is returned when no URL or search query is supplied.
	ErrEmptyInput = errors.New("litebrowser: empty URL or query")
)

// SourceKind identifies the origin format of a fetched Page.
type SourceKind string

const (
	SourceHTML     SourceKind = "html"
	SourceMarkdown SourceKind = "markdown"
	SourceFeed     SourceKind = "feed"
	SourcePlain    SourceKind = "plain"
)

// Cookie represents an HTTP cookie bridged between an external session store and LiteBrowser.
type Cookie struct {
	Name     string
	Value    string
	Domain   string
	Path     string
	Expires  time.Time
	Deleted  bool
	Secure   bool
	HTTPOnly bool
	HostOnly bool
	SameSite string // "", "lax", "strict", "none"
}

// CookieProvider supplies and optionally persists cookies for authenticated LiteBrowser fetches.
type CookieProvider interface {
	CookiesForURL(ctx context.Context, rawURL string) ([]Cookie, error)
	SaveCookies(ctx context.Context, rawURL string, cookies []Cookie) error
}

// Config configures a LiteBrowser Client.
type Config struct {
	Timeout           time.Duration
	MaxBytes          int64
	UserAgent         string
	SearchEngine      string // "ddg" (default), "kagi", "bing", or custom URL template containing "%s"
	PreferMarkdown    *bool  // defaults to true when nil
	Transport         http.RoundTripper
	AllowedRoots      []string // local directory roots allowed for file:// reads
	AllowedFiles      []string // explicit local file paths allowed for file:// reads
	CookieProvider    CookieProvider
	UseAuthCookies    bool
	PersistSetCookies bool
	SafariUserAgent   string
}

func (c Config) preferMarkdown() bool {
	if c.PreferMarkdown == nil {
		return true
	}
	return *c.PreferMarkdown
}

// TOCItem represents a heading entry extracted from a Page.
type TOCItem struct {
	Level  int
	Title  string
	Anchor string
}

// VideoCard describes an embedded or linked video so the UI can render a calm
// poster card without autoplay or heavy WebKit overhead.
type VideoCard struct {
	Title        string
	Provider     string // "youtube", "bilibili", "vimeo", "html5"
	WatchURL     string
	EmbedURL     string
	ThumbnailURL string
}

// Page is the normalized reader output ready for native Markdown display and vault clipping.
type Page struct {
	Title                string
	SiteName             string
	FinalURL             string
	FetchedAt            time.Time
	SourceKind           SourceKind
	Markdown             string
	TOC                  []TOCItem
	Videos               []VideoCard
	NeedsJS              bool
	AlternateMarkdownURL string
	StatusCode           int
	AuthRequired         bool
	AuthDomain           string
	BotChallenge         bool
}

// FormatClipMarkdown formats p with YAML frontmatter suitable for 1-click Clip to Vault.
func FormatClipMarkdown(p *Page) string {
	if p == nil {
		return ""
	}
	title := strings.TrimSpace(p.Title)
	if title == "" {
		title = "Untitled Clip"
	}
	ts := p.FetchedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", yamlQuote(title))
	if p.FinalURL != "" {
		fmt.Fprintf(&b, "source: %s\n", yamlQuote(p.FinalURL))
	}
	fmt.Fprintf(&b, "clipped: %s\n", ts.UTC().Format(time.RFC3339))
	if p.SiteName != "" {
		fmt.Fprintf(&b, "site: %s\n", yamlQuote(p.SiteName))
	}
	b.WriteString("---\n\n")
	b.WriteString(strings.TrimSpace(p.Markdown))
	b.WriteByte('\n')
	return b.String()
}

func yamlQuote(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}
