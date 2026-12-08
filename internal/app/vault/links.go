package vault

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Backlinks returns all resolved incoming wikilinks pointing to absPath,
// hydrating line Context on demand from the bounded LRU detail cache only for
// the linking source notes.
func (idx *VaultIndex) Backlinks(absPath string) []Backlink {
	target, err := normalizeAbsPath(absPath)
	if err != nil {
		target = filepath.Clean(absPath)
	}

	type pendingBacklink struct {
		bl        Backlink
		rawTarget string
		mtimeNs   int64
		size      int64
	}

	idx.mu.RLock()
	var pending []pendingBacklink
	idx.backlinks[target].forEach(func(n *indexedNote) {
		if n.path == target {
			return
		}
		for _, wl := range n.wikilinks {
			if wl.resolvedPath == target {
				pending = append(pending, pendingBacklink{
					bl: Backlink{
						SourcePath:  n.path,
						SourceTitle: n.title,
						SourceRel:   n.relPath,
						Line:        int(wl.line),
						Alias:       wl.alias,
						Heading:     wl.heading,
					},
					rawTarget: wl.target,
					mtimeNs:   n.mtimeUnixNano,
					size:      n.size,
				})
			}
		}
	})
	idx.mu.RUnlock()

	if len(pending) == 0 {
		return nil
	}

	slices.SortFunc(pending, func(a, b pendingBacklink) int {
		if a.bl.SourceRel != b.bl.SourceRel {
			return strings.Compare(a.bl.SourceRel, b.bl.SourceRel)
		}
		return a.bl.Line - b.bl.Line
	})

	type srcState struct {
		detail *noteDetail
		used   []bool
	}
	srcCache := make(map[string]*srcState, min(len(pending), 16))
	out := make([]Backlink, len(pending))
	for i, p := range pending {
		st, ok := srcCache[p.bl.SourcePath]
		if !ok {
			d := idx.getOrLoadDetail(p.bl.SourcePath, p.mtimeNs, p.size)
			var used []bool
			if d != nil && len(d.links) > 0 {
				used = make([]bool, len(d.links))
			}
			st = &srcState{detail: d, used: used}
			srcCache[p.bl.SourcePath] = st
		}
		if st.detail != nil && len(st.detail.links) > 0 {
			if ld, found := matchLinkDetail(st.detail.links, st.used, p.bl.Line, p.rawTarget, p.bl.Heading, p.bl.Alias); found {
				p.bl.Context = ld.context
			}
		}
		out[i] = p.bl
	}
	return out
}

// UnlinkedMentions finds occurrences of absPath's title or aliases in other
// notes' prose outside existing [[wikilinks]], inline code, and fenced code
// blocks. When a FastBackend is active, it prefilters candidate notes via the
// native inverted index and reads only matching files on demand without
// permanently retaining bodies on the Go heap.
func (idx *VaultIndex) UnlinkedMentions(absPath string) []UnlinkedMention {
	target, err := normalizeAbsPath(absPath)
	if err != nil {
		target = filepath.Clean(absPath)
	}

	type noteSnap struct {
		path      string
		vaultRoot string
		title     string
		rel       string
		body      string
		size      int64
	}

	idx.mu.RLock()
	tn, ok := idx.notes[target]
	if !ok {
		idx.mu.RUnlock()
		return nil
	}

	// Build candidate terms (title + aliases), longest first, skipping < 2 runes.
	seenTerms := map[string]bool{}
	var terms []string
	addTerm := func(t string) {
		t = strings.TrimSpace(t)
		if utf8.RuneCountInString(t) < 2 {
			return
		}
		low := strings.ToLower(t)
		if !seenTerms[low] {
			seenTerms[low] = true
			terms = append(terms, t)
		}
	}
	addTerm(tn.title)
	for _, a := range tn.aliases {
		addTerm(a)
	}
	if len(terms) == 0 {
		idx.mu.RUnlock()
		return nil
	}
	slices.SortFunc(terms, func(a, b string) int { return len(b) - len(a) })

	backend := idx.backend
	totalNotes := len(idx.notes)
	idx.mu.RUnlock()

	var lc FastBackendLifecycle
	backendPrefilter := map[string]bool{}
	backendActive := false
	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		searchLimit := max(totalNotes, 1000)
		allOK := true
		for _, term := range terms {
			hits, serr := backend.Search(term, "", searchLimit)
			if serr != nil {
				allOK = false
				break
			}
			for _, h := range hits {
				norm := h.Path
				if p, perr := normalizeAbsPath(h.Path); perr == nil {
					norm = p
				}
				backendPrefilter[norm] = true
			}
		}
		backendActive = allOK
	}

	idx.mu.RLock()
	snaps := make([]noteSnap, 0, min(len(idx.notes), len(backendPrefilter)+16))
	for _, n := range idx.notes {
		if n.path == target {
			continue
		}
		covered := backendActive && n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot))
		if covered && !backendPrefilter[n.path] {
			continue
		}
		var body string
		if fb := idx.fallback[n.path]; fb != nil {
			body = fb.body
		}
		snaps = append(snaps, noteSnap{
			path:      n.path,
			vaultRoot: n.vaultRoot,
			title:     n.title,
			rel:       n.relPath,
			body:      body,
			size:      n.size,
		})
	}
	idx.mu.RUnlock()

	var out []UnlinkedMention
	for _, n := range snaps {
		body := n.body
		if body == "" && n.size > 0 {
			var loaded bool
			body, loaded = readBodyLazy(n.path)
			if !loaded {
				continue
			}
		}
		lines := strings.Split(body, "\n")
		var fenceChar byte
		fenceLen := 0
		for i, line := range lines {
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

			masked := maskWikilinksAndLinks(maskInlineCode(line))
			lowerMasked := strings.ToLower(masked)
			matched := false
			for _, term := range terms {
				lowerTerm := strings.ToLower(term)
				searchFrom := 0
				for searchFrom < len(lowerMasked) {
					rel := strings.Index(lowerMasked[searchFrom:], lowerTerm)
					if rel < 0 {
						break
					}
					pos := searchFrom + rel
					end := pos + len(lowerTerm)
					if hasWordBoundaries(masked, pos, end) {
						out = append(out, UnlinkedMention{
							SourcePath:  n.path,
							SourceTitle: n.title,
							SourceRel:   n.rel,
							MatchedTerm: term,
							Line:        i + 1,
							ByteOffset:  pos,
							Context:     boundedLinkContext(line, pos, end, maxLinkContextBytes),
						})
						matched = true
						break
					}
					searchFrom = end
				}
				if matched {
					break
				}
			}
		}
	}

	slices.SortFunc(out, func(a, b UnlinkedMention) int {
		if a.SourceRel != b.SourceRel {
			return strings.Compare(a.SourceRel, b.SourceRel)
		}
		return a.Line - b.Line
	})
	return out
}

// readBodyLazy loads a note's normalized body (after any YAML/TOML frontmatter)
// from disk on demand for UnlinkedMentions when single-pass native scan kept
// bodies off Go's GC heap.
func readBodyLazy(absPath string) (string, bool) {
	raw, _, err := readRegularFile(absPath)
	if err != nil {
		return "", false
	}
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")
	start := 0
	if len(lines) > 0 {
		first := strings.TrimRight(lines[0], " \t")
		if first == "---" || first == "+++" {
			for j := 1; j < len(lines); j++ {
				t := strings.TrimRight(lines[j], " \t")
				if t == first || (first == "---" && t == "...") {
					start = j + 1
					break
				}
			}
		}
	}
	return strings.Join(lines[start:], "\n"), true
}

type graphEdgeKey struct{ src, dst string }

// BuildGraph builds the knowledge graph for Constellation mode, scoped to
// vaultScope (or across all mounted vaults when vaultScope is empty).
func (idx *VaultIndex) BuildGraph(vaultScope string) Graph {
	scope := normalizeScope(vaultScope)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	nodeMap := map[string]*GraphNode{}
	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		nodeMap[n.path] = &GraphNode{
			ID:        n.path,
			Path:      n.path,
			PageKey:   n.pageKey,
			Title:     n.title,
			VaultRoot: n.vaultRoot,
			Folder:    n.folder,
			Tags:      slices.Clone(n.tags),
		}
	}

	edgeWeights := map[graphEdgeKey]int{}

	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		for _, wl := range n.wikilinks {
			if wl.target == "" {
				continue
			}
			var dstID string
			if wl.resolvedPath != "" {
				if _, ok := nodeMap[wl.resolvedPath]; !ok {
					continue
				}
				if wl.resolvedPath == n.path {
					continue
				}
				dstID = wl.resolvedPath
			} else {
				dstID = "unresolved:" + strings.ToLower(wl.target)
				if _, ok := nodeMap[dstID]; !ok {
					nodeMap[dstID] = &GraphNode{
						ID:         dstID,
						Title:      wl.target,
						VaultRoot:  n.vaultRoot,
						Unresolved: true,
					}
				}
			}
			edgeWeights[graphEdgeKey{src: n.path, dst: dstID}]++
		}
	}

	return finalizeGraph(nodeMap, edgeWeights)
}

// LocalGraph builds the N-hop neighborhood graph centered on absPath (e.g.,
// hops=1 for Sheet Info's local graph).
func (idx *VaultIndex) LocalGraph(absPath string, hops int) Graph {
	if hops <= 0 {
		hops = 1
	}
	center, err := normalizeAbsPath(absPath)
	if err != nil {
		center = filepath.Clean(absPath)
	}
	full := idx.BuildGraph("")
	if !slices.ContainsFunc(full.Nodes, func(n GraphNode) bool { return n.ID == center }) {
		return Graph{}
	}

	adj := map[string][]string{}
	for _, e := range full.Edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
		adj[e.Target] = append(adj[e.Target], e.Source)
	}

	visited := map[string]bool{center: true}
	frontier := []string{center}
	for step := 0; step < hops && len(frontier) > 0; step++ {
		var next []string
		for _, cur := range frontier {
			for _, nb := range adj[cur] {
				if !visited[nb] {
					visited[nb] = true
					next = append(next, nb)
				}
			}
		}
		frontier = next
	}

	nodeMap := map[string]*GraphNode{}
	for _, n := range full.Nodes {
		if visited[n.ID] {
			cp := n
			cp.Degree = 0
			nodeMap[n.ID] = &cp
		}
	}
	edgeWeights := map[graphEdgeKey]int{}
	for _, e := range full.Edges {
		if visited[e.Source] && visited[e.Target] {
			edgeWeights[graphEdgeKey{src: e.Source, dst: e.Target}] = e.Weight
		}
	}
	return finalizeGraph(nodeMap, edgeWeights)
}

func finalizeGraph(nodeMap map[string]*GraphNode, edgeWeights map[graphEdgeKey]int) Graph {
	edges := make([]GraphEdge, 0, len(edgeWeights))
	for k, w := range edgeWeights {
		edges = append(edges, GraphEdge{Source: k.src, Target: k.dst, Weight: w})
		if sn, ok := nodeMap[k.src]; ok {
			sn.Degree++
		}
		if tn, ok := nodeMap[k.dst]; ok {
			tn.Degree++
		}
	}
	slices.SortFunc(edges, func(a, b GraphEdge) int {
		if a.Source != b.Source {
			return strings.Compare(a.Source, b.Source)
		}
		return strings.Compare(a.Target, b.Target)
	})
	nodes := make([]GraphNode, 0, len(nodeMap))
	for _, n := range nodeMap {
		nodes = append(nodes, *n)
	}
	slices.SortFunc(nodes, func(a, b GraphNode) int {
		return strings.Compare(a.ID, b.ID)
	})
	return Graph{Nodes: nodes, Edges: edges}
}

// maskWikilinksAndLinks blanks out [[...]] and [text](url) spans so unlinked
// mention scanning never triggers inside already-linked text.
func maskWikilinksAndLinks(line string) string {
	b := []byte(line)
	for i := 0; i < len(b); i++ {
		if b[i] == '[' && i+1 < len(b) && b[i+1] == '[' {
			if closeRel := strings.Index(string(b[i+2:]), "]]"); closeRel >= 0 {
				end := i + 2 + closeRel + 2
				for k := i; k < end; k++ {
					b[k] = ' '
				}
				i = end - 1
				continue
			}
		}
		if b[i] == '[' {
			if mid := strings.Index(string(b[i+1:]), "]("); mid >= 0 {
				after := i + 1 + mid + 2
				if closeParen := strings.IndexByte(string(b[after:]), ')'); closeParen >= 0 {
					end := after + closeParen + 1
					for k := i; k < end; k++ {
						b[k] = ' '
					}
					i = end - 1
					continue
				}
			}
		}
	}
	return string(b)
}

func hasWordBoundaries(s string, start, end int) bool {
	if start > 0 {
		prev, _ := utf8.DecodeLastRuneInString(s[:start])
		if isWordRune(prev) {
			return false
		}
	}
	if end < len(s) {
		next, _ := utf8.DecodeRuneInString(s[end:])
		if isWordRune(next) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}
