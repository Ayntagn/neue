package litebrowser

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type stubResponse struct {
	status      int
	contentType string
	body        string
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func stubTransport(routes map[string]stubResponse) http.RoundTripper {
	return roundTripFunc(func(req *http.Request) (*http.Response, error) {
		r, ok := routes[req.URL.String()]
		if !ok {
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader("not found")),
				Request:    req,
			}, nil
		}
		status := r.status
		if status == 0 {
			status = http.StatusOK
		}
		h := make(http.Header)
		if r.contentType != "" {
			h.Set("Content-Type", r.contentType)
		}
		return &http.Response{
			StatusCode: status,
			Header:     h,
			Body:       io.NopCloser(strings.NewReader(r.body)),
			Request:    req,
		}, nil
	})
}

func TestReadabilityHTMLToMarkdownAndTOC(t *testing.T) {
	docHTML := `<!doctype html>
<html>
<head>
  <title>Go Concurrency Guide</title>
  <meta property="og:site_name" content="Go Docs">
</head>
<body>
  <nav><a href="/home">Home</a><a href="/blog">Blog</a></nav>
  <div class="cookie-banner">Accept cookies please</div>
  <main>
    <article>
      <h1 id="intro">Go Concurrency</h1>
      <p>Use <strong>goroutines</strong> and <em>channels</em> with <code>select</code>. Read <a href="/doc/effective_go">Effective Go</a>.</p>
      <img src="diagrams/flow.png" alt="Channel Flow">
      <h2>Example Code</h2>
      <pre><code class="language-go">package main

func main() {
    println("hi")
}</code></pre>
      <blockquote><p>Share memory by communicating.</p></blockquote>
      <ul><li>First</li><li>Second</li></ul>
      <table><tr><th>Tool</th><th>Cost</th></tr><tr><td>Lite</td><td>Low</td></tr></table>
    </article>
  </main>
  <footer>Copyright 2026</footer>
</body>
</html>`

	c := NewClient(Config{
		Transport: stubTransport(map[string]stubResponse{
			"https://go.dev/doc/concurrency": {contentType: "text/html; charset=utf-8", body: docHTML},
		}),
	})

	page, err := c.Fetch(context.Background(), "go.dev/doc/concurrency")
	if err != nil {
		t.Fatalf("Fetch failed: %v", err)
	}
	if page.Title != "Go Concurrency Guide" || page.SiteName != "Go Docs" {
		t.Fatalf("meta = title:%q site:%q", page.Title, page.SiteName)
	}
	if page.SourceKind != SourceHTML || page.NeedsJS {
		t.Fatalf("source=%q needsJS=%v", page.SourceKind, page.NeedsJS)
	}
	checks := []string{
		"# Go Concurrency",
		"**goroutines**",
		"*channels*",
		"`select`",
		"[Effective Go](https://go.dev/doc/effective_go)",
		"![Channel Flow](https://go.dev/doc/diagrams/flow.png)",
		"```go\npackage main",
		"> Share memory by communicating.",
		"- First",
		"| Tool | Cost |",
	}
	for _, want := range checks {
		if !strings.Contains(page.Markdown, want) {
			t.Errorf("markdown missing %q\n--- got ---\n%s", want, page.Markdown)
		}
	}
	for _, stripped := range []string{"Accept cookies", "Copyright 2026"} {
		if strings.Contains(page.Markdown, stripped) {
			t.Errorf("chrome not stripped: %q", stripped)
		}
	}
	if len(page.TOC) != 2 || page.TOC[0].Anchor != "intro" || page.TOC[1].Title != "Example Code" {
		t.Fatalf("unexpected TOC: %+v", page.TOC)
	}

	clip := FormatClipMarkdown(page)
	if !strings.HasPrefix(clip, "---\ntitle: \"Go Concurrency Guide\"\nsource: \"https://go.dev/doc/concurrency\"\nclipped: ") {
		t.Fatalf("unexpected clip frontmatter:\n%s", clip)
	}
}

func TestMarkdownShortcutsGitHubAndAlternateLink(t *testing.T) {
	c := NewClient(Config{
		Transport: stubTransport(map[string]stubResponse{
			"https://raw.githubusercontent.com/org/repo/main/README.md": {
				contentType: "text/plain; charset=utf-8",
				body:        "# Repo Readme\n\n## Install\nRun `go install`.\n",
			},
			"https://docs.example.com/guide": {
				contentType: "text/html",
				body:        `<html><head><title>Guide</title><link rel="alternate" type="text/markdown" href="/guide.md"></head><body><p>HTML</p></body></html>`,
			},
			"https://docs.example.com/guide.md": {
				contentType: "text/markdown",
				body:        "# Guide MD\n\nClean native markdown.\n",
			},
			"https://docs.example.com/llms.txt": {
				contentType: "text/plain",
				body:        "# Docs Index\n\n- [Start](/start.md)\n",
			},
		}),
	})

	ghPage, err := c.Fetch(context.Background(), "https://github.com/org/repo/blob/main/README.md")
	if err != nil {
		t.Fatalf("github fetch: %v", err)
	}
	if ghPage.SourceKind != SourceMarkdown || ghPage.Title != "Repo Readme" || len(ghPage.TOC) != 2 {
		t.Fatalf("unexpected github page: %+v", ghPage)
	}

	altPage, err := c.Fetch(context.Background(), "https://docs.example.com/guide")
	if err != nil {
		t.Fatalf("alt fetch: %v", err)
	}
	if altPage.SourceKind != SourceMarkdown || !strings.Contains(altPage.Markdown, "Clean native markdown.") {
		t.Fatalf("expected alternate markdown, got %+v", altPage)
	}

	llmsPage, err := c.Fetch(context.Background(), "https://docs.example.com/llms.txt")
	if err != nil {
		t.Fatalf("llms fetch: %v", err)
	}
	if llmsPage.SourceKind != SourceMarkdown || llmsPage.Title != "Docs Index" {
		t.Fatalf("unexpected llms page: %+v", llmsPage)
	}
}

func TestRSSAndAtomFeedParsing(t *testing.T) {
	rss := `<?xml version="1.0"?><rss version="2.0"><channel><title>Tech Feed</title><item><title>Post One</title><link>https://a.test/1</link><description>&lt;p&gt;Hello RSS&lt;/p&gt;</description></item></channel></rss>`
	atom := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Atom News</title><entry><title>Entry A</title><link href="https://b.test/a" rel="alternate"/><summary>Atom body</summary></entry></feed>`

	c := NewClient(Config{
		Transport: stubTransport(map[string]stubResponse{
			"https://a.test/feed.xml": {contentType: "application/rss+xml", body: rss},
			"https://b.test/atom.xml": {contentType: "application/atom+xml", body: atom},
		}),
	})

	p1, err := c.Fetch(context.Background(), "https://a.test/feed.xml")
	if err != nil || p1.SourceKind != SourceFeed || !strings.Contains(p1.Markdown, "[Post One](https://a.test/1)") {
		t.Fatalf("rss failed: err=%v page=%+v", err, p1)
	}
	p2, err := c.Fetch(context.Background(), "https://b.test/atom.xml")
	if err != nil || p2.SourceKind != SourceFeed || !strings.Contains(p2.Markdown, "[Entry A](https://b.test/a)") {
		t.Fatalf("atom failed: err=%v page=%+v", err, p2)
	}
}

func TestVideoCardsAndSPADetection(t *testing.T) {
	videoHTML := `<html><head><title>Talks</title></head><body><article>
		<h1>Recorded Talks</h1>
		<iframe src="https://www.youtube.com/embed/dQw4w9WgXcQ" title="Demo Talk"></iframe>
		<iframe src="https://player.bilibili.com/player.html?bvid=BV1xx411c7mD"></iframe>
		<video poster="/poster.jpg" title="Local Clip"><source src="/clip.mp4"></video>
	</article></body></html>`

	spaHTML := `<html><head><title>App</title><script src="/a.js"></script><script src="/b.js"></script><script src="/c.js"></script><script id="__NEXT_DATA__">{}</script></head><body><div id="root"></div><noscript>Please enable JavaScript.</noscript></body></html>`

	c := NewClient(Config{
		Transport: stubTransport(map[string]stubResponse{
			"https://talks.test/page": {contentType: "text/html", body: videoHTML},
			"https://spa.test/app":    {contentType: "text/html", body: spaHTML},
		}),
	})

	vp, err := c.Fetch(context.Background(), "https://talks.test/page")
	if err != nil {
		t.Fatalf("video fetch: %v", err)
	}
	if len(vp.Videos) != 3 {
		t.Fatalf("expected 3 video cards, got %d: %+v", len(vp.Videos), vp.Videos)
	}
	if vp.Videos[0].Provider != "youtube" || vp.Videos[1].Provider != "bilibili" || vp.Videos[2].Provider != "html5" {
		t.Fatalf("unexpected providers: %+v", vp.Videos)
	}
	if vp.Videos[2].ThumbnailURL != "https://talks.test/poster.jpg" {
		t.Fatalf("expected resolved poster URL, got %q", vp.Videos[2].ThumbnailURL)
	}

	sp, err := c.Fetch(context.Background(), "https://spa.test/app")
	if err != nil {
		t.Fatalf("spa fetch: %v", err)
	}
	if !sp.NeedsJS {
		t.Fatalf("expected NeedsJS=true for CSR SPA shell")
	}
}

func TestResolveInputAndFileAllowlist(t *testing.T) {
	tmp := t.TempDir()
	vaultDir := filepath.Join(tmp, "vault")
	secretDir := filepath.Join(tmp, "secret")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(secretDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(vaultDir, "note.md")
	secretPath := filepath.Join(secretDir, "private.md")
	_ = os.WriteFile(notePath, []byte("# Vault Note\n\nBody."), 0o644)
	_ = os.WriteFile(secretPath, []byte("# Secret"), 0o644)

	c := NewClient(Config{
		SearchEngine: "https://search.example/?q=%s",
		AllowedRoots: []string{vaultDir},
	})

	if u, isSearch := c.ResolveInput("golang channels"); !isSearch || u != "https://search.example/?q=golang+channels" {
		t.Fatalf("search resolve = (%q, %v)", u, isSearch)
	}
	if u, isSearch := c.ResolveInput("go.dev/doc"); isSearch || u != "https://go.dev/doc" {
		t.Fatalf("domain resolve = (%q, %v)", u, isSearch)
	}

	// Allowed local file inside vault root succeeds.
	p, err := c.Fetch(context.Background(), "file://"+notePath)
	if err != nil || p.Title != "Vault Note" || p.SourceKind != SourceMarkdown {
		t.Fatalf("allowed file fetch failed: err=%v page=%+v", err, p)
	}

	// Disallowed local file outside vault root fails with ErrFileNotAllowed.
	if _, err := c.Fetch(context.Background(), "file://"+secretPath); !errors.Is(err, ErrFileNotAllowed) {
		t.Fatalf("expected ErrFileNotAllowed, got %v", err)
	}
	// Traversal attempt rejected.
	if _, err := c.Fetch(context.Background(), "file://"+filepath.Join(vaultDir, "..", "secret", "private.md")); !errors.Is(err, ErrFileNotAllowed) {
		t.Fatalf("expected ErrFileNotAllowed on traversal, got %v", err)
	}

	// Literal "%20" in filename must NOT be double-unescaped (encoded as %2520 in file:// URL).
	litPath := filepath.Join(vaultDir, "100%20done.md")
	if err := os.WriteFile(litPath, []byte("# Literal Percent\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	encodedURL := "file://" + filepath.Join(vaultDir, "100%2520done.md")
	litPage, err := c.Fetch(context.Background(), encodedURL)
	if err != nil || litPage.Title != "Literal Percent" {
		t.Fatalf("literal %%20 filename fetch failed: err=%v page=%+v", err, litPage)
	}

	// Non-regular target (directory and FIFO) must be rejected immediately without blocking.
	if _, err := c.Fetch(context.Background(), "file://"+vaultDir); !errors.Is(err, ErrFileNotRegular) {
		t.Fatalf("expected ErrFileNotRegular for directory, got %v", err)
	}
	if runtime.GOOS != "windows" {
		fifoPath := filepath.Join(vaultDir, "pipe.fifo")
		if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
			t.Fatalf("Mkfifo: %v", err)
		}
		done := make(chan error, 1)
		go func() {
			_, ferr := c.Fetch(context.Background(), "file://"+fifoPath)
			done <- ferr
		}()
		select {
		case ferr := <-done:
			if !errors.Is(ferr, ErrFileNotRegular) {
				t.Fatalf("expected ErrFileNotRegular for FIFO, got %v", ferr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("Fetch blocked on FIFO instead of rejecting non-regular file with O_NONBLOCK")
		}
	}
}

type memCookieProvider struct {
	mu      sync.Mutex
	cookies []Cookie
	saved   []savedCookieCall
	getCnt  int
}

type savedCookieCall struct {
	rawURL  string
	cookies []Cookie
}

func (m *memCookieProvider) CookiesForURL(_ context.Context, _ string) ([]Cookie, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getCnt++
	out := make([]Cookie, len(m.cookies))
	copy(out, m.cookies)
	return out, nil
}

func (m *memCookieProvider) SaveCookies(_ context.Context, rawURL string, cookies []Cookie) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]Cookie, len(cookies))
	copy(cp, cookies)
	m.saved = append(m.saved, savedCookieCall{rawURL: rawURL, cookies: cp})
	return nil
}

func (m *memCookieProvider) savedCalls() []savedCookieCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]savedCookieCall, len(m.saved))
	copy(out, m.saved)
	return out
}

func (m *memCookieProvider) getCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getCnt
}

func TestBridgeCookieJarRFC6265MatchingAndOrdering(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)
	past := now.Add(-time.Minute)

	provider := &memCookieProvider{
		cookies: []Cookie{
			// Path ordering & prefix boundary tests.
			{Name: "p_root", Value: "1", Domain: "example.com", Path: "/", Expires: future},
			{Name: "p_docs", Value: "2", Domain: ".Example.COM", Path: "/docs", Expires: future},
			{Name: "p_deep", Value: "3", Domain: "app.example.com", Path: "/docs/api/", HostOnly: true, Expires: future},
			{Name: "p_sibling", Value: "no", Domain: "example.com", Path: "/docs2", Expires: future},
			{Name: "p_trailing", Value: "no", Domain: "example.com", Path: "/docs/api/v2/", Expires: future},
			// HostOnly mismatch on subdomain.
			{Name: "host_parent_only", Value: "no", Domain: "example.com", Path: "/", HostOnly: true, Expires: future},
			// Suffix trap without dot boundary.
			{Name: "suffix_trap", Value: "no", Domain: "xample.com", Path: "/", Expires: future},
			// Empty domain and bare single-label TLDs / public suffixes must be dropped.
			{Name: "empty_dom", Value: "no", Domain: "", Path: "/"},
			{Name: "tld_com", Value: "no", Domain: "com", Path: "/"},
			{Name: "tld_cn", Value: "no", Domain: "cn", Path: "/"},
			{Name: "tld_org", Value: "no", Domain: "org", Path: "/"},
			{Name: "ps_couk", Value: "no", Domain: "co.uk", Path: "/"},
			// Expiry tests.
			{Name: "expired", Value: "no", Domain: "example.com", Path: "/", Expires: past},
			{Name: "session", Value: "ok", Domain: "example.com", Path: "/docs/api", Expires: time.Time{}},
			// Secure & SameSite tests.
			{Name: "sec", Value: "s", Domain: "example.com", Path: "/", Secure: true},
			{Name: "ss_lax", Value: "l", Domain: "example.com", Path: "/", SameSite: "lax"},
			{Name: "ss_none", Value: "n", Domain: "example.com", Path: "/", SameSite: "none"},
			{Name: "ss_strict", Value: "st", Domain: "example.com", Path: "/", SameSite: "strict"},
			// IP cookies.
			{Name: "ip_hostonly", Value: "ok", Domain: "127.0.0.1", Path: "/", HostOnly: true, Secure: true},
			{Name: "ip_domain", Value: "no", Domain: "127.0.0.1", Path: "/", HostOnly: false},
			// Localhost HostOnly Secure cookie.
			{Name: "local_sec", Value: "ok", Domain: "localhost", Path: "/", HostOnly: true, Secure: true},
			{Name: "local_nonhost", Value: "no", Domain: "localhost", Path: "/", HostOnly: false},
		},
	}

	initURL, _ := url.Parse("https://www.example.com/start")
	jar := newBridgeCookieJar(context.Background(), initURL, provider, false)
	jar.nowFunc = func() time.Time { return now }

	// 1. HTTPS subdomain matching + longest-path first ordering + SameSite=Strict (same registrable host example.com).
	reqURL, _ := url.Parse("https://app.example.com/docs/api/guide")
	got := jar.Cookies(reqURL)
	names := make([]string, 0, len(got))
	for _, c := range got {
		names = append(names, c.Name)
	}
	wantOrder := []string{"p_deep", "session", "p_docs", "p_root", "sec", "ss_lax", "ss_none", "ss_strict"}
	if strings.Join(names, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("HTTPS subdomain cookies = %v, want %v", names, wantOrder)
	}

	// 2. Path boundary: /docs2 must NOT receive /docs cookie.
	docs2URL, _ := url.Parse("https://app.example.com/docs2")
	for _, c := range jar.Cookies(docs2URL) {
		if c.Name == "p_docs" || c.Name == "p_deep" || c.Name == "session" {
			t.Fatalf("path boundary violated: /docs2 received %q", c.Name)
		}
	}

	// 3. Plain HTTP to remote host must NOT send Secure cookie.
	httpURL, _ := url.Parse("http://app.example.com/docs")
	for _, c := range jar.Cookies(httpURL) {
		if c.Name == "sec" {
			t.Fatalf("plain HTTP received Secure cookie")
		}
	}

	// 4. Local secure contexts (http://127.0.0.1 and http://localhost) allow HostOnly Secure cookies,
	// while rejecting non-HostOnly IP/localhost cookies.
	ipURL, _ := url.Parse("http://127.0.0.1:8080/")
	ipCookies := jar.Cookies(ipURL)
	if len(ipCookies) != 1 || ipCookies[0].Name != "ip_hostonly" {
		t.Fatalf("127.0.0.1 cookies = %+v, want only ip_hostonly", ipCookies)
	}
	localURL, _ := url.Parse("http://localhost:8080/")
	localCookies := jar.Cookies(localURL)
	if len(localCookies) != 1 || localCookies[0].Name != "local_sec" {
		t.Fatalf("localhost cookies = %+v, want only local_sec", localCookies)
	}

	// 5. SameSite=Strict blocked when initial URL is on a different registrable host.
	crossInit, _ := url.Parse("https://other.org/")
	crossJar := newBridgeCookieJar(context.Background(), crossInit, provider, false)
	crossJar.nowFunc = func() time.Time { return now }
	for _, c := range crossJar.Cookies(reqURL) {
		if c.Name == "ss_strict" {
			t.Fatalf("SameSite=Strict cookie sent on cross-site navigation")
		}
	}

	// 6. Bare TLD & public suffix cookies never match even on matching suffix domains.
	for _, raw := range []string{"https://site.com/", "https://site.cn/", "https://site.org/", "https://site.co.uk/"} {
		u, _ := url.Parse(raw)
		for _, c := range jar.Cookies(u) {
			t.Fatalf("URL %s unexpectedly matched invalid TLD/public-suffix cookie %q", raw, c.Name)
		}
	}
}

func TestHTTPSDowngradeBlocksCookiesAndCrossSiteRedirectBlocksStrict(t *testing.T) {
	provider := &memCookieProvider{
		cookies: []Cookie{
			{Name: "sec_tok", Value: "secret-val", Domain: "example.com", Path: "/", Secure: true},
			{Name: "plain_tok", Value: "plain-val", Domain: "example.com", Path: "/", Secure: false},
			{Name: "strict_tok", Value: "strict-val", Domain: "other.example", Path: "/", Secure: true, SameSite: "strict"},
			{Name: "lax_tok", Value: "lax-val", Domain: "other.example", Path: "/", Secure: true, SameSite: "lax"},
			{Name: "local_sec", Value: "local-val", Domain: "127.0.0.1", Path: "/", HostOnly: true, Secure: true},
		},
	}

	var mu sync.Mutex
	seenHeaders := make(map[string]string)

	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		seenHeaders[req.URL.String()] = req.Header.Get("Cookie")
		mu.Unlock()

		switch req.URL.String() {
		case "https://example.com/start":
			h := make(http.Header)
			h.Set("Location", "http://example.com/downgraded")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		case "http://example.com/downgraded":
			h := make(http.Header)
			h.Set("Content-Type", "text/html")
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("<html><body><p>Downgraded</p></body></html>")), Request: req}, nil
		case "https://example.com/to-local":
			h := make(http.Header)
			h.Set("Location", "http://127.0.0.1/downgraded")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		case "http://127.0.0.1/downgraded":
			h := make(http.Header)
			h.Set("Content-Type", "text/html")
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("<html><body><p>Local</p></body></html>")), Request: req}, nil
		case "https://example.com/cross":
			h := make(http.Header)
			h.Set("Location", "https://other.example/landing")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		case "https://other.example/landing":
			h := make(http.Header)
			h.Set("Content-Type", "text/html")
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("<html><body><p>Landed</p></body></html>")), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
	})

	c := NewClient(Config{
		Transport:      transport,
		CookieProvider: provider,
		UseAuthCookies: true,
	})

	if _, err := c.Fetch(context.Background(), "https://example.com/start"); err != nil {
		t.Fatalf("downgrade fetch: %v", err)
	}
	if got := seenHeaders["https://example.com/start"]; !strings.Contains(got, "sec_tok=secret-val") {
		t.Fatalf("initial https request missing Secure cookie: %q", got)
	}
	if got := seenHeaders["http://example.com/downgraded"]; got != "" {
		t.Fatalf("HTTPS -> HTTP downgrade leaked cookies: %q", got)
	}

	if _, err := c.Fetch(context.Background(), "https://example.com/to-local"); err != nil {
		t.Fatalf("downgrade to local fetch: %v", err)
	}
	if got := seenHeaders["http://127.0.0.1/downgraded"]; got != "" {
		t.Fatalf("HTTPS -> http://127.0.0.1 downgrade leaked cookies: %q", got)
	}

	if _, err := c.Fetch(context.Background(), "https://example.com/cross"); err != nil {
		t.Fatalf("cross-site fetch: %v", err)
	}
	crossCookie := seenHeaders["https://other.example/landing"]
	if strings.Contains(crossCookie, "strict_tok") {
		t.Fatalf("cross-site redirect sent SameSite=Strict cookie: %q", crossCookie)
	}
	if !strings.Contains(crossCookie, "lax_tok=lax-val") {
		t.Fatalf("cross-site redirect missing SameSite=Lax cookie: %q", crossCookie)
	}
}

func TestSetCookieWriteBackHonorsPersistSetCookiesAndSafariUA(t *testing.T) {
	safariUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.0 Safari/605.1.15"

	makeTransport := func(seenCookieStep2 *string, seenUA *string, seenSecCH *bool) http.RoundTripper {
		return roundTripFunc(func(req *http.Request) (*http.Response, error) {
			*seenUA = req.Header.Get("User-Agent")
			for k := range req.Header {
				if strings.HasPrefix(strings.ToLower(k), "sec-ch-ua") {
					*seenSecCH = true
				}
			}
			switch req.URL.String() {
			case "https://site.example/step1":
				h := make(http.Header)
				h.Set("Location", "https://site.example/step2")
				h.Add("Set-Cookie", "sid=abc123; Path=/; Secure; HttpOnly; SameSite=Lax")
				return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
			case "https://site.example/step2":
				*seenCookieStep2 = req.Header.Get("Cookie")
				h := make(http.Header)
				h.Set("Content-Type", "text/html")
				return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("<html><head><title>OK</title></head><body><p>Welcome</p></body></html>")), Request: req}, nil
			default:
				return &http.Response{StatusCode: http.StatusNotFound, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
			}
		})
	}

	// Case 1: PersistSetCookies = false -> in-memory across redirect only, SaveCookies NOT called.
	prov1 := &memCookieProvider{}
	var cookie2, ua1 string
	var hasSecCH1 bool
	c1 := NewClient(Config{
		Transport:         makeTransport(&cookie2, &ua1, &hasSecCH1),
		CookieProvider:    prov1,
		UseAuthCookies:    true,
		PersistSetCookies: false,
		SafariUserAgent:   safariUA,
	})
	page1, err := c1.Fetch(context.Background(), "https://site.example/step1")
	if err != nil {
		t.Fatalf("fetch persist=false: %v", err)
	}
	if page1.StatusCode != http.StatusOK {
		t.Fatalf("StatusCode = %d, want 200", page1.StatusCode)
	}
	if !strings.Contains(cookie2, "sid=abc123") {
		t.Fatalf("redirect hop did not receive in-memory Set-Cookie: %q", cookie2)
	}
	if len(prov1.savedCalls()) != 0 {
		t.Fatalf("PersistSetCookies=false unexpectedly called SaveCookies: %+v", prov1.savedCalls())
	}
	if ua1 != safariUA {
		t.Fatalf("UA = %q, want %q", ua1, safariUA)
	}
	if hasSecCH1 {
		t.Fatal("non-Safari Sec-CH-UA* header was sent")
	}

	// Case 2: PersistSetCookies = true -> SaveCookies IS called with parsed cookie attributes.
	prov2 := &memCookieProvider{}
	var cookie2b, ua2 string
	var hasSecCH2 bool
	c2 := NewClient(Config{
		Transport:         makeTransport(&cookie2b, &ua2, &hasSecCH2),
		CookieProvider:    prov2,
		UseAuthCookies:    true,
		PersistSetCookies: true,
		SafariUserAgent:   safariUA,
	})
	if _, err := c2.Fetch(context.Background(), "https://site.example/step1"); err != nil {
		t.Fatalf("fetch persist=true: %v", err)
	}
	saved := prov2.savedCalls()
	if len(saved) != 1 || len(saved[0].cookies) != 1 {
		t.Fatalf("expected 1 saved cookie call, got %+v", saved)
	}
	sc := saved[0].cookies[0]
	if sc.Name != "sid" || sc.Value != "abc123" || sc.Domain != "site.example" || !sc.HostOnly || !sc.Secure || !sc.HTTPOnly || sc.SameSite != "lax" {
		t.Fatalf("unexpected saved cookie: %+v", sc)
	}

	// Case 3: UseAuthCookies = false -> cookieless mode, provider never queried, default UA used.
	prov3 := &memCookieProvider{
		cookies: []Cookie{{Name: "auth", Value: "secret", Domain: "site.example", Path: "/", Secure: true}},
	}
	var cookie3, ua3 string
	var hasSecCH3 bool
	c3 := NewClient(Config{
		Transport:       makeTransport(&cookie3, &ua3, &hasSecCH3),
		CookieProvider:  prov3,
		UseAuthCookies:  false,
		SafariUserAgent: safariUA,
	})
	if _, err := c3.Fetch(context.Background(), "https://site.example/step2"); err != nil {
		t.Fatalf("cookieless fetch: %v", err)
	}
	if prov3.getCount() != 0 || cookie3 != "" {
		t.Fatalf("cookieless mode queried provider (%d) or sent cookies (%q)", prov3.getCount(), cookie3)
	}
	if ua3 != defaultUA {
		t.Fatalf("cookieless UA = %q, want %q", ua3, defaultUA)
	}
}

func TestAuthWallAndBotChallengeDetection(t *testing.T) {
	longArticle := "<html><head><title>Deep Engineering Essay</title></head><body><article><h1>Systems Design</h1><p>" +
		strings.Repeat("This is a genuine long-form engineering article explaining distributed consensus, storage engines, and authentication protocols in depth. ", 12) +
		"</p></article><aside><form><input type=\"password\" name=\"pw\"></form></aside></body></html>"

	loginFormHTML := `<html><head><title>Sign in to Workspace</title></head><body><h1>Sign in</h1><form action="/session" method="post"><input type="email" name="email"><input type="password" name="pw"><button>Sign in</button></form></body></html>`
	paywallHTML := `<html><head><title>Member Article</title><script type="application/ld+json">{"isAccessibleForFree": false}</script></head><body><div class="paywall"><p>Subscribe to continue reading.</p><form><input type='password'></form></div></body></html>`
	cfTurnstileHTML := `<html><head><title>Just a moment...</title></head><body><div class="cf-turnstile"></div><script src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1"></script></body></html>`
	cfJustMomentHTML := `<html><head><title>Just a moment...</title></head><body><script>window._cf_chl_opt = {cvId: '3'};</script><p>Checking your browser before accessing Cloudflare protected site.</p></body></html>`

	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Content-Type", "text/html; charset=utf-8")
		switch req.URL.String() {
		case "https://private.example/401":
			return &http.Response{StatusCode: http.StatusUnauthorized, Header: h, Body: io.NopCloser(strings.NewReader("<html><head><title>Unauthorized</title></head><body><p>Login required.</p></body></html>")), Request: req}, nil
		case "https://private.example/403":
			return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader("<html><head><title>Forbidden</title></head><body><p>Access denied.</p></body></html>")), Request: req}, nil
		case "https://app.example/dashboard":
			h.Set("Location", "https://app.example/login?next=/dashboard")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		case "https://app.example/login?next=/dashboard":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(loginFormHTML)), Request: req}, nil
		case "https://sso.example/start":
			h.Set("Location", "https://accounts.google.com/o/oauth2/v2/auth")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		case "https://accounts.google.com/o/oauth2/v2/auth":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("<html><body><p>Choose an account</p></body></html>")), Request: req}, nil
		case "https://workspace.example/gate":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(loginFormHTML)), Request: req}, nil
		case "https://news.example/story":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(paywallHTML)), Request: req}, nil
		case "https://blog.example/author/alice":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(longArticle)), Request: req}, nil
		case "https://protected.example/cf-header":
			h.Set("Cf-Mitigated", "challenge")
			return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader("<html><body>Challenge</body></html>")), Request: req}, nil
		case "https://protected.example/cf-body":
			return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader(cfTurnstileHTML)), Request: req}, nil
		case "https://protected.example/cf-moment":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(cfJustMomentHTML)), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: h, Body: io.NopCloser(strings.NewReader("not found")), Request: req}, nil
		}
	})

	c := NewClient(Config{Transport: transport})

	// 1. 401 returns populated Page (not error) with AuthRequired=true.
	p401, err := c.Fetch(context.Background(), "https://private.example/401")
	if err != nil {
		t.Fatalf("401 fetch returned error instead of Page: %v", err)
	}
	if p401.StatusCode != 401 || !p401.AuthRequired || p401.BotChallenge || p401.AuthDomain != "private.example" {
		t.Fatalf("401 page = %+v", p401)
	}

	// 2. 403 returns populated Page (not error) with AuthRequired=true.
	p403, err := c.Fetch(context.Background(), "https://private.example/403")
	if err != nil {
		t.Fatalf("403 fetch returned error instead of Page: %v", err)
	}
	if p403.StatusCode != 403 || !p403.AuthRequired || p403.BotChallenge || p403.AuthDomain != "private.example" {
		t.Fatalf("403 page = %+v", p403)
	}

	// 3. Login redirect sets AuthRequired=true.
	pLogin, err := c.Fetch(context.Background(), "https://app.example/dashboard")
	if err != nil {
		t.Fatalf("login redirect fetch: %v", err)
	}
	if pLogin.StatusCode != 200 || !pLogin.AuthRequired || pLogin.BotChallenge || pLogin.AuthDomain != "app.example" {
		t.Fatalf("login redirect page = %+v", pLogin)
	}

	// 4. IdP redirect sets AuthRequired=true.
	pSSO, err := c.Fetch(context.Background(), "https://sso.example/start")
	if err != nil {
		t.Fatalf("sso redirect fetch: %v", err)
	}
	if !pSSO.AuthRequired || pSSO.BotChallenge || pSSO.AuthDomain != "accounts.google.com" {
		t.Fatalf("sso redirect page = %+v", pSSO)
	}

	// 5. Inline password form + short body sets AuthRequired=true.
	pGate, err := c.Fetch(context.Background(), "https://workspace.example/gate")
	if err != nil {
		t.Fatalf("gate fetch: %v", err)
	}
	if !pGate.AuthRequired || pGate.BotChallenge || pGate.AuthDomain != "workspace.example" {
		t.Fatalf("gate page = %+v", pGate)
	}

	// 6. Paywall + password form sets AuthRequired=true.
	pPaywall, err := c.Fetch(context.Background(), "https://news.example/story")
	if err != nil {
		t.Fatalf("paywall fetch: %v", err)
	}
	if !pPaywall.AuthRequired || pPaywall.BotChallenge {
		t.Fatalf("paywall page = %+v", pPaywall)
	}

	// 7. Normal long article (even at /author/alice and with sidebar password form) is NOT flagged.
	pArticle, err := c.Fetch(context.Background(), "https://blog.example/author/alice")
	if err != nil {
		t.Fatalf("article fetch: %v", err)
	}
	if pArticle.StatusCode != 200 || pArticle.AuthRequired || pArticle.BotChallenge || pArticle.AuthDomain != "" {
		t.Fatalf("normal article falsely flagged: %+v", pArticle)
	}

	// 8. Bot challenges take precedence over 403 and set BotChallenge=true, AuthRequired=false.
	for _, raw := range []string{
		"https://protected.example/cf-header",
		"https://protected.example/cf-body",
		"https://protected.example/cf-moment",
	} {
		pBot, err := c.Fetch(context.Background(), raw)
		if err != nil {
			t.Fatalf("bot challenge fetch %s: %v", raw, err)
		}
		if !pBot.BotChallenge || pBot.AuthRequired {
			t.Fatalf("bot challenge %s = AuthRequired:%v BotChallenge:%v", raw, pBot.AuthRequired, pBot.BotChallenge)
		}
	}

	// 9. Concurrent fetches under -race.
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			target := "https://blog.example/author/alice"
			if idx%2 == 0 {
				target = "https://private.example/401"
			}
			if _, err := c.Fetch(context.Background(), target); err != nil {
				t.Errorf("concurrent fetch %s failed: %v", target, err)
			}
		}(i)
	}
	wg.Wait()
}

func TestCookieWriteBackPSLSecureOriginPrefixesEscapedPathAndDeletion(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour)

	provider := &memCookieProvider{
		cookies: []Cookie{
			{Name: "existing_sec", Value: "orig-secret", Domain: "example.com", Path: "/", Secure: true, Expires: future},
			{Name: "to_delete", Value: "bye", Domain: "example.com", Path: "/", Secure: true, Expires: future},
			{Name: "esc_path", Value: "secret-a", Domain: "example.com", Path: "/docs/a", Secure: true, Expires: future},
			{Name: "ps_github", Value: "bad", Domain: "github.io", Path: "/", HostOnly: false, Expires: future},
			{Name: "ps_vercel", Value: "bad", Domain: "vercel.app", Path: "/", HostOnly: false, Expires: future},
			{Name: "ps_couk", Value: "bad", Domain: "co.uk", Path: "/", HostOnly: false, Expires: future},
		},
	}

	initURL, _ := url.Parse("https://example.com/")
	jar := newBridgeCookieJar(context.Background(), initURL, provider, true)
	jar.nowFunc = func() time.Time { return now }

	// 1. Public suffix Domain= cookies must be rejected on both SetCookies and Cookies().
	for _, tc := range []struct {
		rawURL string
		domain string
	}{
		{"https://user.github.io/app", "github.io"},
		{"https://demo.vercel.app/app", "vercel.app"},
		{"https://shop.co.uk/app", "co.uk"},
		{"https://site.com/app", "com"},
	} {
		u, _ := url.Parse(tc.rawURL)
		jar.SetCookies(u, []*http.Cookie{{Name: "bad_ps", Value: "1", Domain: tc.domain, Path: "/"}})
		for _, got := range jar.Cookies(u) {
			if got.Name == "bad_ps" || strings.HasPrefix(got.Name, "ps_") {
				t.Fatalf("public suffix cookie %q leaked for %s", got.Name, tc.rawURL)
			}
		}
	}
	if len(provider.savedCalls()) != 0 {
		t.Fatalf("public suffix Set-Cookie should not be persisted, got %+v", provider.savedCalls())
	}

	// 2. Secure-origin rules on http://:
	// - Set-Cookie with Secure attribute rejected over http://
	// - Overwriting or deleting existing Secure cookie over http:// rejected
	// - __Secure- and __Host- over http:// rejected
	httpURL, _ := url.Parse("http://example.com/page")
	jar.SetCookies(httpURL, []*http.Cookie{
		{Name: "http_sec", Value: "1", Path: "/", Secure: true},
		{Name: "existing_sec", Value: "hijacked", Path: "/"},
		{Name: "existing_sec", Value: "", Path: "/", MaxAge: -1},
		{Name: "__Secure-tok", Value: "1", Path: "/", Secure: true},
		{Name: "__Host-tok", Value: "1", Path: "/", Secure: true},
	})
	if len(provider.savedCalls()) != 0 {
		t.Fatalf("insecure http:// cookies should all be rejected, got %+v", provider.savedCalls())
	}
	httpsCheck, _ := url.Parse("https://example.com/page")
	foundOrig := false
	for _, c := range jar.Cookies(httpsCheck) {
		if c.Name == "existing_sec" {
			if c.Value != "orig-secret" {
				t.Fatalf("existing Secure cookie overwritten by http:// response: got %q", c.Value)
			}
			foundOrig = true
		}
	}
	if !foundOrig {
		t.Fatal("existing Secure cookie disappeared after insecure http:// attempt")
	}

	// 3. __Secure- and __Host- prefix rules on https://.
	httpsSub, _ := url.Parse("https://app.example.com/sub/page")
	jar.SetCookies(httpsSub, []*http.Cookie{
		// Invalid __Secure- (missing Secure)
		{Name: "__Secure-nosec", Value: "1", Path: "/"},
		// Valid __Secure-
		{Name: "__Secure-ok", Value: "ok", Path: "/", Secure: true},
		// Invalid __Host- (has Domain)
		{Name: "__Host-dom", Value: "1", Domain: "example.com", Path: "/", Secure: true},
		// Invalid __Host- (wrong Path)
		{Name: "__Host-subpath", Value: "1", Path: "/sub", Secure: true},
		// Invalid __Host- (omitted Path)
		{Name: "__Host-nopath", Value: "1", Secure: true},
		// Invalid __Host- (missing Secure)
		{Name: "__Host-nosec", Value: "1", Path: "/"},
		// Valid __Host-
		{Name: "__Host-ok", Value: "ok", Path: "/", Secure: true},
	})
	saved := provider.savedCalls()
	if len(saved) != 1 || len(saved[0].cookies) != 2 {
		t.Fatalf("expected exactly 2 valid prefix cookies persisted, got %+v", saved)
	}
	if saved[0].cookies[0].Name != "__Secure-ok" || saved[0].cookies[1].Name != "__Host-ok" {
		t.Fatalf("unexpected persisted prefix cookies: %+v", saved[0].cookies)
	}

	// 4. Escaped path matching and default-path generation (u.EscapedPath()).
	escURL, _ := url.Parse("https://example.com/docs/a%2Fb/page")
	for _, c := range jar.Cookies(escURL) {
		if c.Name == "esc_path" {
			t.Fatalf("escaped path /docs/a%%2Fb/page falsely matched cookie Path=/docs/a")
		}
	}
	jar.SetCookies(escURL, []*http.Cookie{{Name: "def_esc", Value: "v", Secure: true}})
	saved = provider.savedCalls()
	lastSaved := saved[len(saved)-1].cookies[0]
	if lastSaved.Path != "/docs/a%2Fb" {
		t.Fatalf("default path from escaped URL = %q, want /docs/a%%2Fb", lastSaved.Path)
	}

	// 5. Cookie deletions (MaxAge < 0 and Expires in the past / epoch 0) set Deleted=true and Expires=Unix(-1,0).
	jar.SetCookies(httpsCheck, []*http.Cookie{
		{Name: "to_delete", Value: "", Domain: "example.com", Path: "/", MaxAge: -1, Secure: true},
		{Name: "old_exp", Value: "", Path: "/", Expires: time.Unix(0, 0).UTC(), Secure: true},
	})
	saved = provider.savedCalls()
	delBatch := saved[len(saved)-1].cookies
	if len(delBatch) != 2 {
		t.Fatalf("expected 2 deletion cookies, got %+v", delBatch)
	}
	for _, dc := range delBatch {
		if !dc.Deleted || dc.Expires.Unix() != -1 {
			t.Fatalf("deletion cookie %q missing Deleted=true / Unix(-1): %+v", dc.Name, dc)
		}
	}
	for _, c := range jar.Cookies(httpsCheck) {
		if c.Name == "to_delete" {
			t.Fatal("deleted cookie still matched in jar.Cookies()")
		}
	}
}

func TestMarkdownAlternateCredentialProtectionAndGitHubFallback(t *testing.T) {
	safariUA := "Mozilla/5.0 (Macintosh; Intel Mac OS X) AppleWebKit/605.1.15 Version/18.0 Safari/605.1.15"
	provider := &memCookieProvider{
		cookies: []Cookie{
			{Name: "auth_tok", Value: "secret", Domain: "docs.example.com", Path: "/", Secure: true},
			{Name: "strict_tok", Value: "strict-secret", Domain: "docs.example.com", Path: "/", Secure: true, SameSite: "strict"},
			{Name: "other_tok", Value: "other-secret", Domain: "cdn.other.org", Path: "/", Secure: true},
			{Name: "gh_sess", Value: "gh-secret", Domain: "github.com", Path: "/", Secure: true},
		},
	}

	var mu sync.Mutex
	seenCookie := map[string]string{}
	seenUA := map[string]string{}

	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		seenCookie[req.URL.String()] = req.Header.Get("Cookie")
		seenUA[req.URL.String()] = req.Header.Get("User-Agent")
		mu.Unlock()
		h := make(http.Header)
		switch req.URL.String() {
		case "https://docs.example.com/cross-alt":
			h.Set("Content-Type", "text/html")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader(`<html><head><link rel="alternate" type="text/markdown" href="https://cdn.other.org/doc.md"></head><body><p>HTML</p></body></html>`)),
			}, nil
		case "https://cdn.other.org/doc.md":
			h.Set("Content-Type", "text/markdown")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader("# Cross Origin MD\n")),
			}, nil
		case "https://docs.example.com/downgrade-alt":
			h.Set("Content-Type", "text/html")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader(`<html><head><link rel="alternate" type="text/markdown" href="http://docs.example.com/doc.md"></head><body><p>HTML</p></body></html>`)),
			}, nil
		case "http://docs.example.com/doc.md":
			h.Set("Content-Type", "text/markdown")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader("# Downgraded MD\n")),
			}, nil
		case "https://referrer.other/start":
			h.Set("Location", "https://docs.example.com/same-alt")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Request: req, Body: io.NopCloser(strings.NewReader(""))}, nil
		case "https://docs.example.com/same-alt":
			h.Set("Content-Type", "text/html")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader(`<html><head><link rel="alternate" type="text/markdown" href="/same-alt.md"></head><body><p>HTML</p></body></html>`)),
			}, nil
		case "https://docs.example.com/same-alt.md":
			h.Set("Content-Type", "text/markdown")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader("# Same Origin MD\n")),
			}, nil
		case "https://raw.githubusercontent.com/org/private/main/README.md":
			return &http.Response{StatusCode: http.StatusNotFound, Header: h, Request: req, Body: io.NopCloser(strings.NewReader("404: Not Found"))}, nil
		case "https://github.com/org/private/blob/main/README.md":
			h.Set("Content-Type", "text/html")
			return &http.Response{
				StatusCode: http.StatusOK, Header: h, Request: req,
				Body: io.NopCloser(strings.NewReader(`<html><head><title>Private Repo README</title></head><body><article><h1>Private Repo</h1><p>Authenticated content from github.com fallback.</p></article></body></html>`)),
			}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: h, Request: req, Body: io.NopCloser(strings.NewReader("not found"))}, nil
		}
	})

	c := NewClient(Config{
		Transport:       transport,
		CookieProvider:  provider,
		UseAuthCookies:  true,
		SafariUserAgent: safariUA,
	})

	// 1. Cross-origin Markdown alternate must strip bridged credentials and Safari UA.
	pCross, err := c.Fetch(context.Background(), "https://docs.example.com/cross-alt")
	if err != nil || pCross.SourceKind != SourceMarkdown {
		t.Fatalf("cross-alt fetch failed: err=%v page=%+v", err, pCross)
	}
	if got := seenCookie["https://cdn.other.org/doc.md"]; got != "" {
		t.Fatalf("cross-origin alternate leaked cookies: %q", got)
	}
	if got := seenUA["https://cdn.other.org/doc.md"]; got != defaultUA {
		t.Fatalf("cross-origin alternate sent Safari UA: %q", got)
	}

	// 2. HTTPS -> HTTP downgrade Markdown alternate must strip bridged credentials.
	pDown, err := c.Fetch(context.Background(), "https://docs.example.com/downgrade-alt")
	if err != nil || pDown.SourceKind != SourceMarkdown {
		t.Fatalf("downgrade-alt fetch failed: err=%v page=%+v", err, pDown)
	}
	if got := seenCookie["http://docs.example.com/doc.md"]; got != "" {
		t.Fatalf("downgraded HTTP alternate leaked cookies: %q", got)
	}

	// 3. Same-origin HTTPS alternate after cross-site redirect reuses navigation jar (keeps SameSite=Strict blocked).
	pSame, err := c.Fetch(context.Background(), "https://referrer.other/start")
	if err != nil || pSame.SourceKind != SourceMarkdown {
		t.Fatalf("same-alt fetch failed: err=%v page=%+v", err, pSame)
	}
	sameCookie := seenCookie["https://docs.example.com/same-alt.md"]
	if !strings.Contains(sameCookie, "auth_tok=secret") {
		t.Fatalf("same-origin HTTPS alternate missing auth_tok: %q", sameCookie)
	}
	if strings.Contains(sameCookie, "strict_tok") {
		t.Fatalf("same-origin alternate reset cross-site redirect state and sent SameSite=Strict cookie: %q", sameCookie)
	}

	// 4. Private GitHub raw 404 falls back cleanly to authenticated github.com URL.
	pGH, err := c.Fetch(context.Background(), "https://github.com/org/private/blob/main/README.md")
	if err != nil {
		t.Fatalf("private github fallback failed: %v", err)
	}
	if !strings.Contains(pGH.Markdown, "Authenticated content from github.com fallback.") {
		t.Fatalf("expected github.com fallback content, got: %q", pGH.Markdown)
	}
	if got := seenCookie["https://github.com/org/private/blob/main/README.md"]; !strings.Contains(got, "gh_sess=gh-secret") {
		t.Fatalf("github.com fallback missing auth cookie: %q", got)
	}
}

type deadlineCheckingCookieProvider struct {
	sawDeadline bool
}

func (d *deadlineCheckingCookieProvider) CookiesForURL(ctx context.Context, _ string) ([]Cookie, error) {
	_, d.sawDeadline = ctx.Deadline()
	return nil, nil
}
func (d *deadlineCheckingCookieProvider) SaveCookies(_ context.Context, _ string, _ []Cookie) error {
	return nil
}

func TestFetchDeadlineAndChallengeStatusHeuristics(t *testing.T) {
	longArticleWithTurnstile := "<html><head><title>Engineering Blog</title></head><body><article><h1>Modern Storage</h1><p>" +
		strings.Repeat("Detailed technical discussion about log-structured merge trees, compaction strategies, and write amplification in modern databases. ", 10) +
		`</p></article><section id="comments"><form><textarea name="comment"></textarea><div class="cf-turnstile"></div><script src="https://challenges.cloudflare.com/turnstile/v0/api.js"></script></form></section></body></html>`

	challenge429 := `<html><head><title>Just a moment...</title></head><body><div class="cf-turnstile"></div><p>Verify you are human.</p></body></html>`
	challenge503 := `<html><head><title>Attention Required! | Cloudflare</title></head><body><script>window._cf_chl_opt = {};</script><p>Checking your browser...</p></body></html>`
	plain503 := `<html><head><title>Maintenance</title></head><body><p>Scheduled maintenance in progress.</p></body></html>`

	prov := &deadlineCheckingCookieProvider{}
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		h := make(http.Header)
		h.Set("Content-Type", "text/html; charset=utf-8")
		switch req.URL.String() {
		case "https://blog.example/with-turnstile":
			return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(longArticleWithTurnstile)), Request: req}, nil
		case "https://chal.example/429":
			return &http.Response{StatusCode: http.StatusTooManyRequests, Header: h, Body: io.NopCloser(strings.NewReader(challenge429)), Request: req}, nil
		case "https://chal.example/503":
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: h, Body: io.NopCloser(strings.NewReader(challenge503)), Request: req}, nil
		case "https://down.example/503":
			return &http.Response{StatusCode: http.StatusServiceUnavailable, Header: h, Body: io.NopCloser(strings.NewReader(plain503)), Request: req}, nil
		default:
			return &http.Response{StatusCode: http.StatusNotFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
	})

	c := NewClient(Config{
		Timeout:        5 * time.Second,
		Transport:      transport,
		CookieProvider: prov,
		UseAuthCookies: true,
	})

	// 1. 200 OK full-length article with Turnstile widget in comment form must NOT be flagged as BotChallenge.
	pArt, err := c.Fetch(context.Background(), "https://blog.example/with-turnstile")
	if err != nil {
		t.Fatalf("article fetch: %v", err)
	}
	if pArt.BotChallenge || pArt.AuthRequired {
		t.Fatalf("normal 200 OK article with Turnstile falsely flagged: BotChallenge=%v AuthRequired=%v", pArt.BotChallenge, pArt.AuthRequired)
	}
	if !prov.sawDeadline {
		t.Fatal("expected overall Fetch deadline propagated to CookieProvider context")
	}

	// 2. 429 and 503 bot challenges (even without Cf-Mitigated header) return clean Page with BotChallenge=true.
	for _, tc := range []struct {
		url  string
		code int
	}{
		{"https://chal.example/429", 429},
		{"https://chal.example/503", 503},
	} {
		p, err := c.Fetch(context.Background(), tc.url)
		if err != nil {
			t.Fatalf("challenge %s returned error instead of Page: %v", tc.url, err)
		}
		if p.StatusCode != tc.code || !p.BotChallenge || p.AuthRequired {
			t.Fatalf("challenge %s = status:%d bot:%v auth:%v", tc.url, p.StatusCode, p.BotChallenge, p.AuthRequired)
		}
	}

	// 3. Plain 503 maintenance page without challenge markers still returns an HTTP error.
	if p, err := c.Fetch(context.Background(), "https://down.example/503"); err == nil {
		t.Fatalf("expected HTTP 503 error for plain maintenance page, got page=%+v", p)
	}
}
