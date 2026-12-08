package litebrowser

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
