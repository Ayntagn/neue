package vault

import (
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/text/tags"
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

const maxLocalGraphNodes = 400

type graphEdgeKey struct {
	src  string
	dst  string
	kind string
}

func primaryTagOf(rawTags []string) string {
	for _, t := range rawTags {
		if k, ok := tags.Canon(t); ok {
			return tags.TopLevel(k)
		}
	}
	return ""
}

func noteBucketLen(b noteBucket) int {
	if b.first == nil {
		return 0
	}
	return 1 + len(b.rest)
}

// BuildGraph builds the knowledge graph for Constellation mode, scoped to
// vaultScope (or across all mounted vaults when vaultScope is empty).
func (idx *VaultIndex) BuildGraph(vaultScope string) Graph {
	return idx.BuildGraphWithOptions(GraphOptions{
		VaultRoot:      vaultScope,
		ShowOrphans:    true,
		ShowUnresolved: true,
	})
}

// BuildGraphWithOptions builds an enriched knowledge graph with optional query
// filtering, synthesized #tag hub nodes + membership/tag_parent edges, orphan
// pruning, and unresolved ghost inclusion.
func (idx *VaultIndex) BuildGraphWithOptions(opts GraphOptions) Graph {
	scope := normalizeScope(opts.VaultRoot)
	var activeNorm string
	if strings.TrimSpace(opts.ActivePath) != "" {
		if norm, err := normalizeAbsPath(opts.ActivePath); err == nil {
			activeNorm = norm
		} else {
			activeNorm = filepath.Clean(opts.ActivePath)
		}
	}

	var allowedPaths map[string]bool
	if qStr := strings.TrimSpace(opts.Query); qStr != "" {
		parsed := query.Parse(qStr)
		hits := idx.EvalQueryWithOpts(parsed, EvalQueryOpts{VaultScope: scope, PathsOnly: true}, 0)
		allowedPaths = make(map[string]bool, len(hits))
		for _, h := range hits {
			allowedPaths[h.Path] = true
		}
	}

	snap := idx.Tags()

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	nodeMap := map[string]*GraphNode{}
	includedNotes := make([]*indexedNote, 0, len(idx.notes))
	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		if allowedPaths != nil && !allowedPaths[n.path] {
			continue
		}
		includedNotes = append(includedNotes, n)
		nodeMap[n.path] = &GraphNode{
			ID:         n.path,
			Path:       n.path,
			RelPath:    n.relPath,
			PageKey:    n.pageKey,
			Title:      n.title,
			VaultRoot:  n.vaultRoot,
			Folder:     n.folder,
			Tags:       slices.Clone(n.tags),
			Kind:       "note",
			PrimaryTag: primaryTagOf(n.tags),
			Active:     activeNorm != "" && n.path == activeNorm,
		}
	}

	edgeWeights := map[graphEdgeKey]int{}

	for _, n := range includedNotes {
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
				if !opts.ShowUnresolved {
					continue
				}
				dstID = "unresolved:" + strings.ToLower(wl.target)
				if _, ok := nodeMap[dstID]; !ok {
					nodeMap[dstID] = &GraphNode{
						ID:         dstID,
						Title:      wl.target,
						VaultRoot:  n.vaultRoot,
						Kind:       "unresolved",
						Unresolved: true,
					}
				}
			}
			edgeWeights[graphEdgeKey{src: n.path, dst: dstID, kind: "link"}]++
		}

		if opts.ShowTags && len(n.tags) > 0 {
			addNoteTagHubs(nodeMap, edgeWeights, snap, n)
		}
	}

	g := finalizeGraph(nodeMap, edgeWeights)
	if !opts.ShowOrphans {
		g = pruneOrphanNotes(g)
	}
	return g
}

func addNoteTagHubs(nodeMap map[string]*GraphNode, edgeWeights map[graphEdgeKey]int, snap *TagSnapshot, n *indexedNote) {
	seenDirect := make(map[string]struct{}, len(n.tags))
	for _, rawTag := range n.tags {
		key, ok := tags.Canon(rawTag)
		if !ok {
			continue
		}
		if _, dup := seenDirect[key]; dup {
			continue
		}
		seenDirect[key] = struct{}{}

		ancs := tags.Ancestors(key)
		for i, ak := range ancs {
			hubID := "tag:" + ak
			if _, exists := nodeMap[hubID]; !exists {
				lbl := snap.LabelFor(ak)
				nodeMap[hubID] = &GraphNode{
					ID:         hubID,
					Title:      "#" + lbl,
					Kind:       "tag",
					PrimaryTag: tags.TopLevel(ak),
				}
			}
			if i > 0 {
				parentID := "tag:" + ancs[i-1]
				edgeWeights[graphEdgeKey{src: hubID, dst: parentID, kind: "tag_parent"}] = 1
			}
		}
		edgeWeights[graphEdgeKey{src: n.path, dst: "tag:" + key, kind: "membership"}] = 1
	}
}

func pruneOrphanNotes(g Graph) Graph {
	keep := make(map[string]bool, len(g.Nodes))
	keptNodes := make([]GraphNode, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		if n.Kind == "note" && n.Orphan {
			continue
		}
		keep[n.ID] = true
		keptNodes = append(keptNodes, n)
	}
	if len(keptNodes) == len(g.Nodes) {
		return g
	}
	keptEdges := make([]GraphEdge, 0, len(g.Edges))
	for _, e := range g.Edges {
		if keep[e.Source] && keep[e.Target] {
			keptEdges = append(keptEdges, e)
		}
	}
	return Graph{Nodes: keptNodes, Edges: keptEdges}
}

// LocalGraph builds the N-hop neighborhood graph centered on absPath using
// O(visited) BFS over outgoing wikilinks and incoming backlinks (capped at
// 400 nodes so Sheet Info stays instant on 10k+ note vaults).
func (idx *VaultIndex) LocalGraph(absPath string, hops int) Graph {
	return idx.LocalGraphWithOptions(absPath, hops, false)
}

// LocalGraphWithOptions builds the O(visited) N-hop neighborhood graph centered
// on absPath, optionally attaching synthesized #tag hub nodes for visited notes.
func (idx *VaultIndex) LocalGraphWithOptions(absPath string, hops int, includeTags bool) Graph {
	return idx.LocalGraphWithQuery(absPath, hops, GraphOptions{
		ShowTags:       includeTags,
		ShowOrphans:    true,
		ShowUnresolved: true,
	})
}

// LocalGraphWithQuery builds the O(visited) N-hop neighborhood graph centered on
// absPath, honoring ShowTags, ShowOrphans, ShowUnresolved, and Query filter while
// bounding total output (including synthesized tag hubs) to maxLocalGraphNodes.
func (idx *VaultIndex) LocalGraphWithQuery(absPath string, hops int, opts GraphOptions) Graph {
	if hops <= 0 {
		hops = 1
	}
	center, err := normalizeAbsPath(absPath)
	if err != nil {
		center = filepath.Clean(absPath)
	}

	var allowedPaths map[string]bool
	if qStr := strings.TrimSpace(opts.Query); qStr != "" {
		parsed := query.Parse(qStr)
		hits := idx.EvalQueryWithOpts(parsed, EvalQueryOpts{
			VaultScope: normalizeScope(opts.VaultRoot),
			PathsOnly:  true,
		}, 0)
		allowedPaths = make(map[string]bool, len(hits))
		for _, h := range hits {
			allowedPaths[h.Path] = true
		}
	}

	snap := idx.Tags()

	idx.mu.RLock()
	defer idx.mu.RUnlock()

	centerNote, ok := idx.notes[center]
	if !ok {
		return Graph{}
	}

	noteDegree := func(n *indexedNote) int {
		return len(n.wikilinks) + noteBucketLen(idx.backlinks[n.path])
	}

	// Build reverse unresolved-target bucket lazily only when hops >= 2 and ShowUnresolved.
	var unresolvedByTarget map[string][]*indexedNote
	if hops >= 2 && opts.ShowUnresolved {
		unresolvedByTarget = map[string][]*indexedNote{}
		for _, n := range idx.notes {
			for _, wl := range n.wikilinks {
				if wl.target != "" && wl.resolvedPath == "" {
					k := "unresolved:" + strings.ToLower(wl.target)
					unresolvedByTarget[k] = append(unresolvedByTarget[k], n)
				}
			}
		}
	}

	noteCap := maxLocalGraphNodes
	if opts.ShowTags {
		// Reserve budget for synthesized #tag hubs so total nodes stay bounded <= maxLocalGraphNodes.
		noteCap = (maxLocalGraphNodes * 3) / 4
	}

	visitedNotes := map[string]*indexedNote{center: centerNote}
	visitedUnresolved := map[string]*GraphNode{}
	frontierNotes := []*indexedNote{centerNote}
	var frontierUnresolved []string

	for step := 0; step < hops && (len(frontierNotes) > 0 || len(frontierUnresolved) > 0) && len(visitedNotes)+len(visitedUnresolved) < noteCap; step++ {
		candNotes := map[string]*indexedNote{}
		candUnresolved := map[string]*GraphNode{}

		for _, cur := range frontierNotes {
			for _, wl := range cur.wikilinks {
				if wl.target == "" {
					continue
				}
				if wl.resolvedPath != "" {
					if wl.resolvedPath == cur.path {
						continue
					}
					if _, seen := visitedNotes[wl.resolvedPath]; !seen {
						if targetNote, exists := idx.notes[wl.resolvedPath]; exists {
							candNotes[wl.resolvedPath] = targetNote
						}
					}
				} else if opts.ShowUnresolved {
					uid := "unresolved:" + strings.ToLower(wl.target)
					if _, seen := visitedUnresolved[uid]; !seen {
						if _, queued := candUnresolved[uid]; !queued {
							candUnresolved[uid] = &GraphNode{
								ID:         uid,
								Title:      wl.target,
								VaultRoot:  cur.vaultRoot,
								Kind:       "unresolved",
								Unresolved: true,
							}
						}
					}
				}
			}
			idx.backlinks[cur.path].forEach(func(src *indexedNote) {
				if src.path == cur.path {
					return
				}
				if _, seen := visitedNotes[src.path]; !seen {
					candNotes[src.path] = src
				}
			})
		}

		// Connect 2-hop neighbors sharing an unresolved wikilink ghost (A -> missing <- B).
		if unresolvedByTarget != nil {
			for _, uid := range frontierUnresolved {
				for _, src := range unresolvedByTarget[uid] {
					if _, seen := visitedNotes[src.path]; !seen {
						candNotes[src.path] = src
					}
				}
			}
		}

		rankedNotes := make([]*indexedNote, 0, len(candNotes))
		for _, cn := range candNotes {
			rankedNotes = append(rankedNotes, cn)
		}
		slices.SortFunc(rankedNotes, func(a, b *indexedNote) int {
			da, db := noteDegree(a), noteDegree(b)
			if da != db {
				return db - da
			}
			return strings.Compare(a.path, b.path)
		})

		var nextNotes []*indexedNote
		for _, cn := range rankedNotes {
			if len(visitedNotes)+len(visitedUnresolved) >= noteCap {
				break
			}
			visitedNotes[cn.path] = cn
			nextNotes = append(nextNotes, cn)
		}

		var nextUnresolved []string
		if len(candUnresolved) > 0 && len(visitedNotes)+len(visitedUnresolved) < noteCap {
			uKeys := make([]string, 0, len(candUnresolved))
			for k := range candUnresolved {
				uKeys = append(uKeys, k)
			}
			slices.Sort(uKeys)
			for _, k := range uKeys {
				if len(visitedNotes)+len(visitedUnresolved) >= noteCap {
					break
				}
				visitedUnresolved[k] = candUnresolved[k]
				nextUnresolved = append(nextUnresolved, k)
			}
		}

		frontierNotes = nextNotes
		frontierUnresolved = nextUnresolved
	}

	nodeMap := make(map[string]*GraphNode, len(visitedNotes)+len(visitedUnresolved))
	for _, n := range visitedNotes {
		if allowedPaths != nil && !allowedPaths[n.path] && n.path != center {
			continue
		}
		nodeMap[n.path] = &GraphNode{
			ID:         n.path,
			Path:       n.path,
			RelPath:    n.relPath,
			PageKey:    n.pageKey,
			Title:      n.title,
			VaultRoot:  n.vaultRoot,
			Folder:     n.folder,
			Tags:       slices.Clone(n.tags),
			Kind:       "note",
			PrimaryTag: primaryTagOf(n.tags),
			Active:     n.path == center,
		}
	}
	if opts.ShowUnresolved {
		for id, un := range visitedUnresolved {
			cp := *un
			nodeMap[id] = &cp
		}
	}

	edgeWeights := map[graphEdgeKey]int{}
	for _, n := range visitedNotes {
		if _, kept := nodeMap[n.path]; !kept {
			continue
		}
		for _, wl := range n.wikilinks {
			if wl.target == "" {
				continue
			}
			var dstID string
			if wl.resolvedPath != "" {
				if wl.resolvedPath == n.path {
					continue
				}
				if _, ok := nodeMap[wl.resolvedPath]; !ok {
					continue
				}
				dstID = wl.resolvedPath
			} else if opts.ShowUnresolved {
				uid := "unresolved:" + strings.ToLower(wl.target)
				if _, ok := nodeMap[uid]; !ok {
					continue
				}
				dstID = uid
			} else {
				continue
			}
			edgeWeights[graphEdgeKey{src: n.path, dst: dstID, kind: "link"}]++
		}
		if opts.ShowTags && len(n.tags) > 0 && len(nodeMap) < maxLocalGraphNodes {
			addNoteTagHubsBounded(nodeMap, edgeWeights, snap, n, maxLocalGraphNodes)
		}
	}

	g := finalizeGraph(nodeMap, edgeWeights)
	if !opts.ShowOrphans {
		g = pruneOrphanNotes(g)
	}
	return g
}

func addNoteTagHubsBounded(nodeMap map[string]*GraphNode, edgeWeights map[graphEdgeKey]int, snap *TagSnapshot, n *indexedNote, maxNodes int) {
	seenDirect := make(map[string]struct{}, len(n.tags))
	for _, rawTag := range n.tags {
		key, ok := tags.Canon(rawTag)
		if !ok {
			continue
		}
		if _, dup := seenDirect[key]; dup {
			continue
		}
		seenDirect[key] = struct{}{}

		ancs := tags.Ancestors(key)
		allPresent := true
		for i, ak := range ancs {
			hubID := "tag:" + ak
			if _, exists := nodeMap[hubID]; !exists {
				if len(nodeMap) >= maxNodes {
					allPresent = false
					break
				}
				lbl := snap.LabelFor(ak)
				nodeMap[hubID] = &GraphNode{
					ID:         hubID,
					Title:      "#" + lbl,
					Kind:       "tag",
					PrimaryTag: tags.TopLevel(ak),
				}
			}
			if i > 0 {
				parentID := "tag:" + ancs[i-1]
				if _, okP := nodeMap[parentID]; okP {
					edgeWeights[graphEdgeKey{src: hubID, dst: parentID, kind: "tag_parent"}] = 1
				}
			}
		}
		if allPresent {
			edgeWeights[graphEdgeKey{src: n.path, dst: "tag:" + key, kind: "membership"}] = 1
		}
	}
}

func finalizeGraph(nodeMap map[string]*GraphNode, edgeWeights map[graphEdgeKey]int) Graph {
	edges := make([]GraphEdge, 0, len(edgeWeights))
	for k, w := range edgeWeights {
		edges = append(edges, GraphEdge{
			Source: k.src,
			Target: k.dst,
			Kind:   k.kind,
			Weight: w,
		})
		if sn, ok := nodeMap[k.src]; ok {
			sn.Degree++
			if k.kind == "link" {
				sn.OutDegree++
			}
		}
		if tn, ok := nodeMap[k.dst]; ok {
			tn.Degree++
			if k.kind == "link" {
				tn.InDegree++
			}
		}
	}
	slices.SortFunc(edges, func(a, b GraphEdge) int {
		if a.Source != b.Source {
			return strings.Compare(a.Source, b.Source)
		}
		if a.Target != b.Target {
			return strings.Compare(a.Target, b.Target)
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	nodes := make([]GraphNode, 0, len(nodeMap))
	for _, n := range nodeMap {
		if n.Kind == "note" && n.Degree == 0 {
			n.Orphan = true
		}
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
