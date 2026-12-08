package litebrowser

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/net/html"
)

// ParseHTML extracts readable content, TOC, video poster cards, alternate Markdown links,
// and JS-SPA heuristics from raw HTML bytes using golang.org/x/net/html.
func ParseHTML(rawHTML []byte, baseURL *url.URL) *Page {
	doc, err := html.Parse(bytes.NewReader(rawHTML))
	if err != nil {
		return &Page{
			SourceKind: SourceHTML,
			Markdown:   strings.TrimSpace(string(rawHTML)),
		}
	}

	page := &Page{SourceKind: SourceHTML}
	if baseURL != nil {
		page.FinalURL = baseURL.String()
		page.SiteName = baseURL.Host
	}

	// Pass 1: collect metadata, alternate markdown link, video cards, and SPA signals.
	meta := collectDocMeta(doc, baseURL)
	if meta.ogTitle != "" {
		page.Title = meta.ogTitle
	} else {
		page.Title = meta.title
	}
	if meta.siteName != "" {
		page.SiteName = meta.siteName
	}
	page.AlternateMarkdownURL = meta.altMarkdownURL
	page.Videos = meta.videos

	// Also detect if the page URL itself is a known video watch page.
	if baseURL != nil {
		if vc, ok := videoCardFromURL(baseURL.String(), page.Title, ""); ok {
			page.Videos = appendUniqueVideo(page.Videos, vc)
		}
	}

	// Pass 2: locate body / best readability container and render CommonMark.
	root := selectReadableRoot(doc)
	md, toc := renderNodeToMarkdown(root, baseURL)
	page.Markdown = strings.TrimSpace(md)
	page.TOC = toc
	if page.Title == "" && len(toc) > 0 {
		page.Title = toc[0].Title
	}

	// Pass 3: JS-SPA heuristic (visible text < 200 runes + heavy scripts or SPA mount shell).
	visibleRunes := utf8.RuneCountInString(strings.TrimSpace(page.Markdown))
	if visibleRunes < 200 && len(page.Videos) == 0 && (meta.spaShell || meta.scriptCount >= 3 || meta.noscriptJS) {
		page.NeedsJS = true
	}

	return page
}

type docMeta struct {
	title          string
	ogTitle        string
	siteName       string
	altMarkdownURL string
	videos         []VideoCard
	scriptCount    int
	spaShell       bool
	noscriptJS     bool
}

func collectDocMeta(doc *html.Node, baseURL *url.URL) docMeta {
	var m docMeta
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := strings.ToLower(n.Data)
			switch tag {
			case "title":
				if m.title == "" {
					m.title = collapseSpaces(nodeText(n))
				}
			case "meta":
				prop := strings.ToLower(attrVal(n, "property"))
				name := strings.ToLower(attrVal(n, "name"))
				content := strings.TrimSpace(attrVal(n, "content"))
				if content != "" {
					if prop == "og:title" && m.ogTitle == "" {
						m.ogTitle = content
					} else if prop == "og:site_name" && m.siteName == "" {
						m.siteName = content
					} else if name == "application-name" && m.siteName == "" {
						m.siteName = content
					}
				}
			case "link":
				rel := strings.ToLower(attrVal(n, "rel"))
				typ := strings.ToLower(attrVal(n, "type"))
				href := strings.TrimSpace(attrVal(n, "href"))
				if strings.Contains(rel, "alternate") && strings.Contains(typ, "text/markdown") && href != "" && m.altMarkdownURL == "" {
					m.altMarkdownURL = resolveURL(baseURL, href)
				}
			case "script":
				m.scriptCount++
				if id := attrVal(n, "id"); id == "__NEXT_DATA__" || id == "__NUXT_DATA__" {
					m.spaShell = true
				}
			case "noscript":
				txt := strings.ToLower(nodeText(n))
				if strings.Contains(txt, "javascript") || strings.Contains(txt, "enable js") {
					m.noscriptJS = true
				}
			case "div":
				id := strings.ToLower(attrVal(n, "id"))
				if id == "root" || id == "app" || id == "__next" || id == "__nuxt" || attrVal(n, "data-reactroot") != "" || attrVal(n, "ng-app") != "" {
					if utf8.RuneCountInString(collapseSpaces(nodeText(n))) < 40 {
						m.spaShell = true
					}
				}
			case "iframe":
				src := resolveURL(baseURL, attrVal(n, "src"))
				title := attrVal(n, "title")
				if vc, ok := videoCardFromURL(src, title, ""); ok {
					m.videos = appendUniqueVideo(m.videos, vc)
				}
			case "video":
				if vc, ok := extractHTML5Video(n, baseURL); ok {
					m.videos = appendUniqueVideo(m.videos, vc)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return m
}

func extractHTML5Video(n *html.Node, baseURL *url.URL) (VideoCard, bool) {
	src := strings.TrimSpace(attrVal(n, "src"))
	if src == "" {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode && strings.EqualFold(c.Data, "source") {
				if s := strings.TrimSpace(attrVal(c, "src")); s != "" {
					src = s
					break
				}
			}
		}
	}
	if src == "" {
		return VideoCard{}, false
	}
	abs := resolveURL(baseURL, src)
	poster := resolveURL(baseURL, attrVal(n, "poster"))
	title := strings.TrimSpace(attrVal(n, "title"))
	if title == "" {
		title = strings.TrimSpace(attrVal(n, "aria-label"))
	}
	if title == "" {
		title = "HTML5 Video"
	}
	return VideoCard{
		Title:        title,
		Provider:     "html5",
		WatchURL:     abs,
		EmbedURL:     abs,
		ThumbnailURL: poster,
	}, true
}

var (
	ytIDRe       = regexp.MustCompile(`^[A-Za-z0-9_-]{6,}$`)
	biliBVRe     = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)
	vimeoIDRe    = regexp.MustCompile(`/(\d+)`)
)

func videoCardFromURL(rawURL, title, thumb string) (VideoCard, bool) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return VideoCard{}, false
	}
	host := strings.ToLower(u.Host)

	// YouTube: youtube.com/watch?v=..., youtube.com/embed/..., youtu.be/...
	if strings.Contains(host, "youtube.com") || strings.Contains(host, "youtube-nocookie.com") || host == "youtu.be" {
		vid := ""
		if host == "youtu.be" {
			vid = strings.Trim(u.Path, "/")
			if i := strings.IndexByte(vid, '/'); i >= 0 {
				vid = vid[:i]
			}
		} else if strings.HasPrefix(u.Path, "/embed/") {
			vid = strings.TrimPrefix(u.Path, "/embed/")
			if i := strings.IndexByte(vid, '/'); i >= 0 {
				vid = vid[:i]
			}
		} else if strings.HasPrefix(u.Path, "/watch") {
			vid = u.Query().Get("v")
		}
		if ytIDRe.MatchString(vid) {
			if title == "" {
				title = "YouTube Video (" + vid + ")"
			}
			if thumb == "" {
				thumb = "https://i.ytimg.com/vi/" + vid + "/hqdefault.jpg"
			}
			return VideoCard{
				Title:        title,
				Provider:     "youtube",
				WatchURL:     "https://www.youtube.com/watch?v=" + vid,
				EmbedURL:     "https://www.youtube-nocookie.com/embed/" + vid,
				ThumbnailURL: thumb,
			}, true
		}
	}

	// Bilibili: bilibili.com/video/BV... or player.bilibili.com/player.html?bvid=BV...
	if strings.Contains(host, "bilibili.com") {
		bvid := u.Query().Get("bvid")
		if bvid == "" {
			if m := biliBVRe.FindString(u.Path); m != "" {
				bvid = m
			}
		}
		if bvid != "" {
			if title == "" {
				title = "Bilibili Video (" + bvid + ")"
			}
			return VideoCard{
				Title:        title,
				Provider:     "bilibili",
				WatchURL:     "https://www.bilibili.com/video/" + bvid,
				EmbedURL:     "https://player.bilibili.com/player.html?bvid=" + bvid + "&autoplay=0",
				ThumbnailURL: thumb,
			}, true
		}
	}

	// Vimeo: vimeo.com/123456 or player.vimeo.com/video/123456
	if strings.Contains(host, "vimeo.com") {
		if m := vimeoIDRe.FindStringSubmatch(u.Path); m != nil {
			id := m[1]
			if title == "" {
				title = "Vimeo Video (" + id + ")"
			}
			return VideoCard{
				Title:        title,
				Provider:     "vimeo",
				WatchURL:     "https://vimeo.com/" + id,
				EmbedURL:     "https://player.vimeo.com/video/" + id,
				ThumbnailURL: thumb,
			}, true
		}
	}

	return VideoCard{}, false
}

func appendUniqueVideo(list []VideoCard, vc VideoCard) []VideoCard {
	for _, existing := range list {
		if existing.WatchURL == vc.WatchURL && existing.WatchURL != "" {
			return list
		}
	}
	return append(list, vc)
}

func selectReadableRoot(doc *html.Node) *html.Node {
	body := findElement(doc, "body")
	if body == nil {
		return doc
	}
	var best *html.Node
	bestScore := -1.0

	var visit func(*html.Node)
	visit = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if isChromeNode(n) {
				return
			}
			tag := strings.ToLower(n.Data)
			if tag == "article" || tag == "main" || tag == "div" || tag == "section" {
				score := scoreCandidate(n, tag)
				if score > bestScore {
					bestScore = score
					best = n
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(body)

	if best != nil && bestScore >= 40 {
		return best
	}
	return body
}

func scoreCandidate(n *html.Node, tag string) float64 {
	var textLen, linkTextLen, paraCount, codeCount int
	var walk func(*html.Node, bool)
	walk = func(cur *html.Node, inLink bool) {
		if cur.Type == html.ElementNode {
			if isChromeNode(cur) {
				return
			}
			t := strings.ToLower(cur.Data)
			if t == "a" {
				inLink = true
			} else if t == "p" {
				paraCount++
			} else if t == "pre" {
				codeCount++
			}
		} else if cur.Type == html.TextNode {
			l := utf8.RuneCountInString(collapseSpaces(cur.Data))
			textLen += l
			if inLink {
				linkTextLen += l
			}
		}
		for c := cur.FirstChild; c != nil; c = c.NextSibling {
			walk(c, inLink)
		}
	}
	walk(n, false)
	if textLen < 40 {
		return 0
	}
	score := float64(textLen) + float64(paraCount)*25 + float64(codeCount)*40
	switch tag {
	case "article":
		score *= 1.45
	case "main":
		score *= 1.3
	}
	// Penalize high link-density containers (e.g., nav/link farms).
	if textLen > 0 {
		linkRatio := float64(linkTextLen) / float64(textLen)
		if linkRatio > 0.5 {
			score *= (1.0 - linkRatio)
		}
	}
	return score
}

func isChromeNode(n *html.Node) bool {
	if n.Type != html.ElementNode {
		return false
	}
	tag := strings.ToLower(n.Data)
	switch tag {
	case "script", "style", "noscript", "template", "svg", "nav", "aside", "footer", "form", "button", "input", "select", "textarea", "iframe", "video":
		return true
	}
	if attrVal(n, "hidden") != "" || strings.EqualFold(attrVal(n, "aria-hidden"), "true") {
		return true
	}
	role := strings.ToLower(attrVal(n, "role"))
	switch role {
	case "navigation", "banner", "complementary", "contentinfo", "search", "dialog":
		return true
	}
	hint := strings.ToLower(attrVal(n, "id") + " " + attrVal(n, "class"))
	if hint != " " {
		for _, bad := range []string{
			"cookie", "consent", "gdpr", "banner", "sidebar", "breadcrumb",
			"share", "social", "advert", "ad-slot", "promo", "newsletter", "popup", "modal",
		} {
			if strings.Contains(hint, bad) {
				return true
			}
		}
	}
	return false
}
