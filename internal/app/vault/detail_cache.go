package vault

import (
	"container/list"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

const defaultNoteDetailCacheCap = 256

type linkDetail struct {
	line    int
	target  string
	heading string
	alias   string
	raw     string
	context string
}

type noteDetail struct {
	mtimeUnixMilli int64
	size           int64
	excerpt        string
	properties     []profile.FrontmatterProp
	headings       []HeadingRef
	links          []linkDetail
}

type detailCacheEntry struct {
	path   string
	detail *noteDetail
}

// noteDetailCache is a bounded thread-safe LRU cache holding heavy per-note
// parsed details (Excerpt, Properties, Headings, and Wikilink Raw/Context) so
// VaultIndex never retains them in RAM for thousands of closed notes.
type noteDetailCache struct {
	mu      sync.Mutex
	cap     int
	entries map[string]*list.Element
	order   *list.List
}

func newNoteDetailCache(capacity int) *noteDetailCache {
	if capacity <= 0 {
		capacity = defaultNoteDetailCacheCap
	}
	return &noteDetailCache{
		cap:     capacity,
		entries: make(map[string]*list.Element, min(capacity, 64)),
		order:   list.New(),
	}
}

func (c *noteDetailCache) get(path string, mtimeUnixMilli, size int64) (*noteDetail, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[path]; ok {
		ent := elem.Value.(*detailCacheEntry)
		if (mtimeUnixMilli == 0 || ent.detail.mtimeUnixMilli == mtimeUnixMilli) &&
			(size == 0 || ent.detail.size == size) {
			c.order.MoveToFront(elem)
			return ent.detail, true
		}
		// Stale entry (mtime or size changed): evict.
		c.order.Remove(elem)
		delete(c.entries, path)
	}
	return nil, false
}

func (c *noteDetailCache) put(path string, d *noteDetail) {
	if d == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[path]; ok {
		ent := elem.Value.(*detailCacheEntry)
		ent.detail = d
		c.order.MoveToFront(elem)
		return
	}
	elem := c.order.PushFront(&detailCacheEntry{path: path, detail: d})
	c.entries[path] = elem
	for c.order.Len() > c.cap {
		back := c.order.Back()
		if back == nil {
			break
		}
		ent := back.Value.(*detailCacheEntry)
		delete(c.entries, ent.path)
		c.order.Remove(back)
	}
}

func (c *noteDetailCache) invalidate(path string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem, ok := c.entries[path]; ok {
		c.order.Remove(elem)
		delete(c.entries, path)
	}
}

func (c *noteDetailCache) invalidateRoot(absRoot string) {
	if absRoot == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for path, elem := range c.entries {
		if pathWithin(path, absRoot) {
			c.order.Remove(elem)
			delete(c.entries, path)
		}
	}
}

func (c *noteDetailCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}

// parseNoteDetail reads a single Markdown file on demand and extracts its
// Excerpt, Frontmatter Properties, Headings, and Wikilink Raw/Context strings.
func parseNoteDetail(absPath string) (*noteDetail, error) {
	info, err := os.Stat(absPath)
	if err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil, err
	}

	d := &noteDetail{
		mtimeUnixMilli: info.ModTime().UnixMilli(),
		size:           info.Size(),
	}

	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	lineIdx := 0
	if len(lines) > 0 && (strings.TrimRight(lines[0], " \t") == "---" || strings.TrimRight(lines[0], " \t") == "+++") {
		delim := strings.TrimRight(lines[0], " \t")
		for j := 1; j < len(lines); j++ {
			t := strings.TrimRight(lines[j], " \t")
			if t == delim || (delim == "---" && t == "...") {
				fmRaw := strings.Join(lines[1:j], "\n")
				parsed, perr := markdown.ParseDocument([]byte(delim + "\n" + fmRaw + "\n" + delim + "\n"))
				if perr == nil && parsed.Snapshot.Root().Slot(0).Len() > 0 {
					n0 := parsed.Snapshot.Root().Slot(0).Child(0)
					if n0.Kind() == profile.KindFrontmatter {
						d.properties = cloneFrontmatterProps(profile.FrontmatterPropsOf(n0))
					}
				}
				lineIdx = j + 1
				break
			}
		}
	}

	var fenceChar byte
	fenceLen := 0
	for i := lineIdx; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " ")
		if fenceChar != 0 {
			if len(line)-len(trimmed) <= 3 && strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceLen)) &&
				strings.TrimSpace(strings.TrimLeft(trimmed, string(fenceChar))) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if len(line)-len(trimmed) <= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			c := 0
			for c < len(trimmed) && trimmed[c] == ch {
				c++
			}
			fenceChar, fenceLen = ch, c
			continue
		}

		if level, headingText, ok := parseATXHeadingLine(line); ok {
			d.headings = append(d.headings, HeadingRef{
				Level: level,
				Text:  headingText,
				Line:  i + 1,
			})
		}

		if d.excerpt == "" {
			t := strings.TrimSpace(line)
			if t != "" && !strings.HasPrefix(t, "#") && !strings.HasPrefix(t, "<!--") && !strings.HasPrefix(t, "---") {
				plain := stripMarkdownForExcerpt(t)
				if plain != "" {
					d.excerpt = truncateUTF8(plain, 160)
				}
			}
		}

		if strings.Contains(line, "[[") {
			masked := maskInlineCode(line)
			for _, wl := range extractLineWikilinks(masked, i+1, line) {
				d.links = append(d.links, linkDetail{
					line:    wl.Line,
					target:  wl.Target,
					heading: wl.Heading,
					alias:   wl.Alias,
					raw:     wl.Raw,
					context: wl.Context,
				})
			}
		}
	}

	return d, nil
}

func (idx *VaultIndex) ensureDetailCache() *noteDetailCache {
	if idx.details != nil {
		return idx.details
	}
	idx.mu.Lock()
	if idx.details == nil {
		idx.details = newNoteDetailCache(defaultNoteDetailCacheCap)
	}
	c := idx.details
	idx.mu.Unlock()
	return c
}

func (idx *VaultIndex) getOrLoadDetail(absPath string, mtimeUnixMilli, size int64) *noteDetail {
	if absPath == "" {
		return nil
	}
	cache := idx.ensureDetailCache()
	if d, ok := cache.get(absPath, mtimeUnixMilli, size); ok {
		return d
	}
	d, err := parseNoteDetail(absPath)
	if err != nil {
		return nil
	}
	cache.put(absPath, d)
	return d
}

func applyDetailToNoteMeta(meta *NoteMeta, d *noteDetail) {
	if d == nil {
		return
	}
	meta.Excerpt = d.excerpt
	meta.Properties = slices.Clone(d.properties)
	meta.Headings = slices.Clone(d.headings)
	if len(meta.Wikilinks) > 0 && len(d.links) > 0 {
		used := make([]bool, len(d.links))
		for i := range meta.Wikilinks {
			wl := &meta.Wikilinks[i]
			if ld, ok := matchLinkDetail(d.links, used, wl.Line, wl.Target, wl.Heading, wl.Alias); ok {
				wl.Raw = ld.raw
				wl.Context = ld.context
			}
		}
	}
}

func matchLinkDetail(links []linkDetail, used []bool, line int, target, heading, alias string) (linkDetail, bool) {
	for i, ld := range links {
		if used[i] {
			continue
		}
		if ld.line == line && ld.target == target && ld.heading == heading && ld.alias == alias {
			used[i] = true
			return ld, true
		}
	}
	// Fallback match by line and target if alias/heading whitespace differed slightly.
	for i, ld := range links {
		if used[i] {
			continue
		}
		if ld.line == line && ld.target == target {
			used[i] = true
			return ld, true
		}
	}
	for i, ld := range links {
		if used[i] {
			continue
		}
		if ld.line == line {
			used[i] = true
			return ld, true
		}
	}
	return linkDetail{}, false
}
