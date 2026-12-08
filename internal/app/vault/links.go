package vault

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Backlinks returns all resolved incoming wikilinks pointing to absPath.
func (idx *VaultIndex) Backlinks(absPath string) []Backlink {
	target, err := normalizeAbsPath(absPath)
	if err != nil {
		target = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	var out []Backlink
	for _, n := range idx.notes {
		if n.Path == target {
			continue
		}
		for _, wl := range n.Wikilinks {
			if wl.ResolvedPath == target {
				out = append(out, Backlink{
					SourcePath:  n.Path,
					SourceTitle: n.Title,
					SourceRel:   n.RelPath,
					Line:        wl.Line,
					Context:     wl.Context,
					Alias:       wl.Alias,
					Heading:     wl.Heading,
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b Backlink) int {
		if a.SourceRel != b.SourceRel {
			return strings.Compare(a.SourceRel, b.SourceRel)
		}
		return a.Line - b.Line
	})
	return out
}

// UnlinkedMentions finds occurrences of absPath's title or aliases in other
// notes' prose outside existing [[wikilinks]], inline code, and fenced code
// blocks.
func (idx *VaultIndex) UnlinkedMentions(absPath string) []UnlinkedMention {
	target, err := normalizeAbsPath(absPath)
	if err != nil {
		target = filepath.Clean(absPath)
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	tn, ok := idx.notes[target]
	if !ok {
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
	addTerm(tn.Title)
	for _, a := range tn.Aliases {
		addTerm(a)
	}
	if len(terms) == 0 {
		return nil
	}
	slices.SortFunc(terms, func(a, b string) int { return len(b) - len(a) })

	var out []UnlinkedMention
	for _, n := range idx.notes {
		if n.Path == target {
			continue
		}
		lines := strings.Split(n.body, "\n")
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
							SourcePath:  n.Path,
							SourceTitle: n.Title,
							SourceRel:   n.RelPath,
							MatchedTerm: term,
							Line:        i + 1,
							ByteOffset:  pos,
							Context:     strings.TrimSpace(line),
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

type graphEdgeKey struct{ src, dst string }

// BuildGraph builds the knowledge graph for Constellation mode, scoped to
// vaultScope (or across all mounted vaults when vaultScope is empty).
func (idx *VaultIndex) BuildGraph(vaultScope string) Graph {
	scope := normalizeScope(vaultScope)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	nodeMap := map[string]*GraphNode{}
	for _, n := range idx.notes {
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		nodeMap[n.Path] = &GraphNode{
			ID:        n.Path,
			Path:      n.Path,
			PageKey:   n.PageKey,
			Title:     n.Title,
			VaultRoot: n.VaultRoot,
			Folder:    n.Folder,
			Tags:      slices.Clone(n.Tags),
		}
	}

	edgeWeights := map[graphEdgeKey]int{}

	for _, n := range idx.notes {
		if scope != "" && n.VaultRoot != scope {
			continue
		}
		for _, wl := range n.Wikilinks {
			if wl.Target == "" {
				continue
			}
			var dstID string
			if wl.ResolvedPath != "" {
				if _, ok := nodeMap[wl.ResolvedPath]; !ok {
					continue
				}
				if wl.ResolvedPath == n.Path {
					continue
				}
				dstID = wl.ResolvedPath
			} else {
				dstID = "unresolved:" + strings.ToLower(wl.Target)
				if _, ok := nodeMap[dstID]; !ok {
					nodeMap[dstID] = &GraphNode{
						ID:         dstID,
						Title:      wl.Target,
						VaultRoot:  n.VaultRoot,
						Unresolved: true,
					}
				}
			}
			edgeWeights[graphEdgeKey{src: n.Path, dst: dstID}]++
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
