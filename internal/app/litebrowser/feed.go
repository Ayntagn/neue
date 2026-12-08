package litebrowser

import (
	"encoding/xml"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"golang.org/x/net/html"
)

type rssDoc struct {
	Channel struct {
		Title       string    `xml:"title"`
		Link        string    `xml:"link"`
		Description string    `xml:"description"`
		Items       []rssItem `xml:"item"`
	} `xml:"channel"`
}

type rssItem struct {
	Title       string `xml:"title"`
	Link        string `xml:"link"`
	PubDate     string `xml:"pubDate"`
	Description string `xml:"description"`
}

type atomDoc struct {
	Title   string      `xml:"title"`
	Subtitle string     `xml:"subtitle"`
	Entries []atomEntry `xml:"entry"`
}

type atomEntry struct {
	Title   string     `xml:"title"`
	Links   []atomLink `xml:"link"`
	Updated string     `xml:"updated"`
	Summary string     `xml:"summary"`
	Content string     `xml:"content"`
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
}

// ParseFeed parses an RSS 2.0 or Atom 1.0 XML feed into a readable Markdown Page.
func ParseFeed(data []byte, finalURL string, now time.Time) (*Page, bool) {
	var rss rssDoc
	if err := xml.Unmarshal(data, &rss); err == nil && (rss.Channel.Title != "" || len(rss.Channel.Items) > 0) {
		return renderRSSFeed(&rss, finalURL, now), true
	}
	var atom atomDoc
	if err := xml.Unmarshal(data, &atom); err == nil && (atom.Title != "" || len(atom.Entries) > 0) {
		return renderAtomFeed(&atom, finalURL, now), true
	}
	return nil, false
}

func renderRSSFeed(rss *rssDoc, finalURL string, now time.Time) *Page {
	title := strings.TrimSpace(rss.Channel.Title)
	if title == "" {
		title = "RSS Feed"
	}
	var b strings.Builder
	var toc []TOCItem
	fmt.Fprintf(&b, "# %s\n\n", title)
	if desc := strings.TrimSpace(stripHTMLTags(rss.Channel.Description)); desc != "" {
		b.WriteString(desc + "\n\n")
	}
	for _, it := range rss.Channel.Items {
		itTitle := strings.TrimSpace(it.Title)
		if itTitle == "" {
			itTitle = "(Untitled)"
		}
		anchor := slugifyAnchor(itTitle)
		toc = append(toc, TOCItem{Level: 2, Title: itTitle, Anchor: anchor})
		if link := strings.TrimSpace(it.Link); link != "" {
			fmt.Fprintf(&b, "## [%s](%s)\n\n", escapeMDLinkText(itTitle), link)
		} else {
			fmt.Fprintf(&b, "## %s\n\n", itTitle)
		}
		if pub := strings.TrimSpace(it.PubDate); pub != "" {
			fmt.Fprintf(&b, "*%s*\n\n", pub)
		}
		if summary := strings.TrimSpace(stripHTMLTags(it.Description)); summary != "" {
			b.WriteString(summary + "\n\n")
		}
	}
	return &Page{
		Title:      title,
		SiteName:   hostOf(finalURL),
		FinalURL:   finalURL,
		FetchedAt:  now,
		SourceKind: SourceFeed,
		Markdown:   strings.TrimSpace(b.String()),
		TOC:        toc,
	}
}

func renderAtomFeed(atom *atomDoc, finalURL string, now time.Time) *Page {
	title := strings.TrimSpace(atom.Title)
	if title == "" {
		title = "Atom Feed"
	}
	var b strings.Builder
	var toc []TOCItem
	fmt.Fprintf(&b, "# %s\n\n", title)
	if sub := strings.TrimSpace(stripHTMLTags(atom.Subtitle)); sub != "" {
		b.WriteString(sub + "\n\n")
	}
	for _, e := range atom.Entries {
		itTitle := strings.TrimSpace(e.Title)
		if itTitle == "" {
			itTitle = "(Untitled)"
		}
		link := ""
		for _, l := range e.Links {
			if l.Href != "" && (l.Rel == "" || l.Rel == "alternate") {
				link = l.Href
				break
			}
		}
		toc = append(toc, TOCItem{Level: 2, Title: itTitle, Anchor: slugifyAnchor(itTitle)})
		if link != "" {
			fmt.Fprintf(&b, "## [%s](%s)\n\n", escapeMDLinkText(itTitle), link)
		} else {
			fmt.Fprintf(&b, "## %s\n\n", itTitle)
		}
		if upd := strings.TrimSpace(e.Updated); upd != "" {
			fmt.Fprintf(&b, "*%s*\n\n", upd)
		}
		body := e.Summary
		if strings.TrimSpace(body) == "" {
			body = e.Content
		}
		if summary := strings.TrimSpace(stripHTMLTags(body)); summary != "" {
			b.WriteString(summary + "\n\n")
		}
	}
	return &Page{
		Title:      title,
		SiteName:   hostOf(finalURL),
		FinalURL:   finalURL,
		FetchedAt:  now,
		SourceKind: SourceFeed,
		Markdown:   strings.TrimSpace(b.String()),
		TOC:        toc,
	}
}

func buildMarkdownPage(md, finalURL, fallbackTitle string, now time.Time) *Page {
	toc := ExtractMarkdownTOC(md)
	title := fallbackTitle
	for _, item := range toc {
		if item.Level == 1 && item.Title != "" {
			title = item.Title
			break
		}
	}
	if title == "" && len(toc) > 0 {
		title = toc[0].Title
	}
	if title == "" {
		title = hostOf(finalURL)
	}
	return &Page{
		Title:      title,
		SiteName:   hostOf(finalURL),
		FinalURL:   finalURL,
		FetchedAt:  now,
		SourceKind: SourceMarkdown,
		Markdown:   strings.TrimSpace(md),
		TOC:        toc,
	}
}

func buildPlainPage(text, finalURL, fallbackTitle string, now time.Time) *Page {
	title := fallbackTitle
	if title == "" {
		title = hostOf(finalURL)
	}
	md := "```text\n" + strings.TrimRight(text, "\n") + "\n```"
	return &Page{
		Title:      title,
		SiteName:   hostOf(finalURL),
		FinalURL:   finalURL,
		FetchedAt:  now,
		SourceKind: SourcePlain,
		Markdown:   md,
	}
}

var atxHeadingRe = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*$`)

// ExtractMarkdownTOC extracts ATX headings from CommonMark text, ignoring fenced code blocks.
func ExtractMarkdownTOC(md string) []TOCItem {
	var toc []TOCItem
	inFence := false
	for _, line := range strings.Split(md, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "```") || strings.HasPrefix(trim, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		if m := atxHeadingRe.FindStringSubmatch(trim); m != nil {
			title := strings.TrimSpace(m[2])
			toc = append(toc, TOCItem{
				Level:  len(m[1]),
				Title:  title,
				Anchor: slugifyAnchor(title),
			})
		}
	}
	return toc
}

func stripHTMLTags(raw string) string {
	if !strings.ContainsRune(raw, '<') {
		return collapseSpaces(raw)
	}
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		return collapseSpaces(raw)
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return collapseSpaces(b.String())
}

func hostOf(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	return u.Host
}
