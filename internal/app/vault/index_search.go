package vault

import (
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/caelyreth/incipit/internal/text/tags"
)

func normalizeFolderPrefix(prefix string) string {
	p := normalizeRelDir(prefix)
	if p == "" {
		return ""
	}
	return strings.ToLower(p)
}

func relInFolderScope(relPath, lowerPrefix string) bool {
	if lowerPrefix == "" {
		return true
	}
	rel := strings.Trim(filepath.ToSlash(relPath), "/")
	return strings.HasPrefix(strings.ToLower(rel), lowerPrefix+"/")
}

// Search performs ranked search over titles, aliases, tags, headings, paths,
// and body content, merging FastBackend mounted-root hits with Go-indexed
// loose files, fallback vaults, tags, and frontmatter aliases so loose notes
// are never suppressed and unmounted/renamed notes never linger.
func (idx *VaultIndex) Search(query, vaultScope string, limit int) []SearchHit {
	return idx.SearchWithFolderScope(query, vaultScope, "", limit)
}

// SearchInScope is an alias for SearchWithFolderScope.
func (idx *VaultIndex) SearchInScope(query, vaultScope, folderPrefix string, limit int) []SearchHit {
	return idx.SearchWithFolderScope(query, vaultScope, folderPrefix, limit)
}

// SearchWithFolderScope performs ranked search scoped to vaultScope and/or
// subtree folderPrefix, applying both filters BEFORE truncating to limit.
func (idx *VaultIndex) SearchWithFolderScope(query, vaultScope, folderPrefix string, limit int) []SearchHit {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil
	}
	if limit <= 0 {
		limit = 50
	}
	scope := normalizeScope(vaultScope)
	prefix := normalizeFolderPrefix(folderPrefix)

	idx.mu.RLock()
	backend := idx.backend
	totalNotes := len(idx.notes)
	idx.mu.RUnlock()

	backendLimit := limit
	if prefix != "" {
		backendLimit = max(totalNotes, limit)
	}

	hitByPath := map[string]SearchHit{}
	backendActive := false
	var lc FastBackendLifecycle
	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		if scope == "" || lc == nil || lc.HasRoot(scope) {
			if bHits, err := backend.Search(q, scope, backendLimit); err == nil {
				backendActive = true
				idx.mu.RLock()
				for _, h := range bHits {
					norm := h.Path
					if p, perr := normalizeAbsPath(h.Path); perr == nil {
						norm = p
					}
					n, ok := idx.notes[norm]
					if !ok {
						// Ignore stale entries from unmounted/renamed notes.
						continue
					}
					if scope != "" && n.vaultRoot != scope {
						continue
					}
					if prefix != "" && !relInFolderScope(n.relPath, prefix) {
						continue
					}
					h.Path = n.path
					h.VaultRoot = n.vaultRoot
					h.RelPath = n.relPath
					h.PageKey = n.pageKey
					h.Title = n.title
					h.Disambiguation = n.disambiguation
					if existing, dup := hitByPath[norm]; !dup || h.Score > existing.Score {
						hitByPath[norm] = h
					}
				}
				idx.mu.RUnlock()
			}
		}
	}

	qLower := strings.ToLower(q)
	tagQuery := strings.HasPrefix(q, "#")
	tagNeedle := canonicalTagKeyOrFold(q)

	type goHitAccum struct {
		score          float64
		snippet        string
		tagSnippetKey  string
		tagSnippetRank int
	}
	inScope := func(n *indexedNote) bool {
		if scope != "" && n.vaultRoot != scope {
			return false
		}
		if prefix != "" && !relInFolderScope(n.relPath, prefix) {
			return false
		}
		return true
	}

	idx.mu.RLock()
	var metaScores map[*indexedNote]*goHitAccum
	getAccum := func(n *indexedNote) *goHitAccum {
		if metaScores == nil {
			metaScores = map[*indexedNote]*goHitAccum{}
		}
		acc := metaScores[n]
		if acc == nil {
			acc = &goHitAccum{}
			metaScores[n] = acc
		}
		return acc
	}

	// 1. Evaluate frontmatter aliases via pre-lowercased inverted alias map
	//    (O(unique aliases), zero per-note strings.ToLower allocations).
	for al, bucket := range idx.links.byAliasLower {
		isExact := al == qLower
		if !isExact && !strings.Contains(al, qLower) {
			continue
		}
		bucket.forEach(func(n *indexedNote) {
			if !inScope(n) {
				return
			}
			acc := getAccum(n)
			if isExact {
				acc.score += 100
			} else {
				acc.score += 55
			}
		})
	}

	// 2. Evaluate tags (including nested #a/b tags) via pre-lowercased inverted
	//    tag map (O(unique tags), zero per-note strings.ToLower allocations).
	//    Prefer exact tag matches over nested child tags and tie-break
	//    deterministically (lexicographically smallest tag) instead of map order.
	for tl, bucket := range idx.tagToNotes {
		isExact := tl == tagNeedle
		isExactOrPrefix := isExact || (tagQuery && tags.MatchesPrefix(tl, tagNeedle))
		if !isExactOrPrefix && !strings.Contains(tl, tagNeedle) {
			continue
		}
		rank := 1
		if isExact {
			rank = 2
		}
		bucket.forEach(func(n *indexedNote) {
			if !inScope(n) {
				return
			}
			acc := getAccum(n)
			if isExactOrPrefix {
				acc.score += 80
				if rank > acc.tagSnippetRank || (rank == acc.tagSnippetRank && (acc.tagSnippetKey == "" || tl < acc.tagSnippetKey)) {
					for _, origTag := range n.tags {
						if canonicalTagKeyOrFold(origTag) == tl {
							acc.snippet = "#" + origTag
							acc.tagSnippetKey = tl
							acc.tagSnippetRank = rank
							break
						}
					}
				}
			} else {
				acc.score += 45
			}
		})
	}

	// 3. Evaluate title, relPath, headings, and body ONLY for notes not covered
	//    by the native backend (loose files or fallback-only vaults).
	scoreUncovered := func(n *indexedNote, fb *fallbackNoteData) {
		var score float64
		var snippet string

		titleLower := strings.ToLower(n.title)
		switch {
		case titleLower == qLower:
			score += 120
		case strings.HasPrefix(titleLower, qLower):
			score += 90
		case strings.Contains(titleLower, qLower):
			score += 65
		}
		if strings.Contains(strings.ToLower(n.relPath), qLower) {
			score += 35
		}
		if fb != nil {
			for _, h := range fb.headings {
				if strings.Contains(strings.ToLower(h.Text), qLower) {
					score += 40
					snippet = h.Text
					break
				}
			}
			if bodyPos := strings.Index(strings.ToLower(fb.body), qLower); bodyPos >= 0 {
				score += 25
				snippet = extractSnippet(fb.body, bodyPos, len(q))
			}
		}
		if score > 0 {
			acc := getAccum(n)
			acc.score += score
			if snippet != "" && (!tagQuery || acc.tagSnippetRank == 0) {
				acc.snippet = snippet
			}
		}
	}

	allVaultsCovered := backendActive
	if allVaultsCovered && lc != nil {
		for root := range idx.trees {
			if !lc.HasRoot(root) {
				allVaultsCovered = false
				break
			}
		}
	}
	if allVaultsCovered {
		for p, fb := range idx.fallback {
			n := idx.notes[p]
			if n == nil || !inScope(n) {
				continue
			}
			if n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot)) {
				continue
			}
			scoreUncovered(n, fb)
		}
	} else {
		for _, n := range idx.notes {
			if !inScope(n) {
				continue
			}
			if backendActive && n.vaultRoot != "" && (lc == nil || lc.HasRoot(n.vaultRoot)) {
				continue
			}
			scoreUncovered(n, idx.fallback[n.path])
		}
	}

	for n, acc := range metaScores {
		if acc.score <= 0 {
			continue
		}
		hit := SearchHit{
			Path:           n.path,
			VaultRoot:      n.vaultRoot,
			RelPath:        n.relPath,
			PageKey:        n.pageKey,
			Title:          n.title,
			Disambiguation: n.disambiguation,
			Snippet:        acc.snippet,
			Score:          acc.score,
		}
		if existing, dup := hitByPath[n.path]; !dup || hit.Score > existing.Score {
			hitByPath[n.path] = hit
		}
	}
	idx.mu.RUnlock()

	hits := make([]SearchHit, 0, len(hitByPath))
	for _, h := range hitByPath {
		hits = append(hits, h)
	}
	slices.SortFunc(hits, func(a, b SearchHit) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	// Lazily hydrate excerpt snippets only for final top hits lacking a snippet.
	for i := range hits {
		if hits[i].Snippet == "" {
			hits[i].Snippet = idx.NoteExcerpt(hits[i].Path)
		}
	}
	return hits
}

// SearchFolders searches all nested directories containing Markdown notes
// across all indexed vaults, ranking exact name > prefix > path-segment
// sequence (e.g. "work/q4" -> "Work/2026/Q4") > substring > fuzzy, tie-broken
// by recursive NoteCount.
func (idx *VaultIndex) SearchFolders(query string, limit int) []FolderHit {
	return idx.SearchFoldersInScope(query, "", "", limit)
}

// SearchFoldersInVault searches nested Markdown folders scoped to vaultScope
// (empty means all indexed vaults).
func (idx *VaultIndex) SearchFoldersInVault(query, vaultScope string, limit int) []FolderHit {
	return idx.SearchFoldersInScope(query, vaultScope, "", limit)
}

// SearchFoldersInScope searches nested Markdown folders scoped to vaultScope
// and/or subtree folderPrefix, applying both filters BEFORE applying limit.
func (idx *VaultIndex) SearchFoldersInScope(query, vaultScope, folderPrefix string, limit int) []FolderHit {
	if limit <= 0 {
		limit = 20
	}
	scope := normalizeScope(vaultScope)
	prefix := normalizeFolderPrefix(folderPrefix)

	idx.mu.RLock()
	backend := idx.backend
	idx.mu.RUnlock()

	hitByAbs := map[string]FolderHit{}
	var lc FastBackendLifecycle
	backendActive := false

	if backend != nil {
		lc, _ = backend.(FastBackendLifecycle)
		if scope == "" || lc == nil || lc.HasRoot(scope) {
			if sfsb, ok := backend.(FastBackendScopedFolderSearch); ok {
				if bHits, err := sfsb.SearchFoldersInScope(query, scope, folderPrefix, limit); err == nil {
					backendActive = true
					for _, h := range bHits {
						if scope != "" && h.VaultRoot != scope {
							continue
						}
						if prefix != "" && !relInFolderScope(h.RelPath, prefix) {
							continue
						}
						if idx.mgr != nil {
							h.Pinned = idx.mgr.IsFolderPinned(h.AbsPath)
						}
						if prev, dup := hitByAbs[h.AbsPath]; !dup || h.Score > prev.Score {
							hitByAbs[h.AbsPath] = h
						}
					}
				}
			} else if fsb, ok := backend.(FastBackendFolderSearch); ok {
				fetchLimit := limit * 2
				if scope != "" || prefix != "" {
					fetchLimit = math.MaxInt32
				}
				if bHits, err := fsb.SearchAllFolders(query, fetchLimit); err == nil {
					backendActive = true
					for _, h := range bHits {
						if scope != "" && h.VaultRoot != scope {
							continue
						}
						if prefix != "" && !relInFolderScope(h.RelPath, prefix) {
							continue
						}
						if idx.mgr != nil {
							h.Pinned = idx.mgr.IsFolderPinned(h.AbsPath)
						}
						if prev, dup := hitByAbs[h.AbsPath]; !dup || h.Score > prev.Score {
							hitByAbs[h.AbsPath] = h
						}
					}
				}
			}
		}
	}

	// Build folder counts for any vaults not covered by the native backend,
	// plus any empty folders tracked in idx.dirs (which native backends omit).
	type folderKey struct {
		vaultRoot string
		relPath   string
	}
	noteCounts := map[folderKey]int32{}
	idx.mu.RLock()
	for root, t := range idx.trees {
		if root == "" || t == nil {
			continue
		}
		if scope != "" && root != scope {
			continue
		}
		coveredByBackend := backendActive && (lc == nil || lc.HasRoot(root))
		for _, list := range t.childDirs {
			for _, sub := range list {
				if coveredByBackend && sub.NoteCount > 0 {
					continue
				}
				noteCounts[folderKey{vaultRoot: root, relPath: sub.RelPath}] = int32(sub.NoteCount)
			}
		}
	}
	idx.mu.RUnlock()

	if len(noteCounts) > 0 {
		subCounts := map[folderKey]int32{}
		for fk := range noteCounts {
			cur := fk.relPath
			for pos := strings.LastIndexByte(cur, '/'); pos > 0; pos = strings.LastIndexByte(cur, '/') {
				cur = cur[:pos]
				subCounts[folderKey{vaultRoot: fk.vaultRoot, relPath: cur}]++
			}
		}

		q := strings.TrimSpace(query)
		qLower := strings.ToLower(q)
		qRunes := []rune(qLower)
		var qSegs []string
		for _, s := range strings.Split(qLower, "/") {
			if s != "" {
				qSegs = append(qSegs, s)
			}
		}

		for fk, count := range noteCounts {
			if prefix != "" && !relInFolderScope(fk.relPath, prefix) {
				continue
			}
			name := fk.relPath
			breadcrumb := ""
			if slash := strings.LastIndexByte(fk.relPath, '/'); slash >= 0 {
				name = fk.relPath[slash+1:]
				breadcrumb = strings.Join(strings.Split(fk.relPath[:slash], "/"), " / ")
			}
			score := 0
			if qLower != "" {
				s, ok := scoreFolderCandidate(strings.ToLower(fk.relPath), strings.ToLower(name), qLower, qRunes, qSegs)
				if !ok {
					continue
				}
				score = s
			}
			absDir := filepath.Join(fk.vaultRoot, filepath.FromSlash(fk.relPath))
			pinned := false
			if idx.mgr != nil {
				pinned = idx.mgr.IsFolderPinned(absDir)
			}
			hitByAbs[absDir] = FolderHit{
				VaultRoot:      fk.vaultRoot,
				VaultName:      filepath.Base(fk.vaultRoot),
				RelPath:        fk.relPath,
				AbsPath:        absDir,
				Name:           name,
				Breadcrumb:     breadcrumb,
				NoteCount:      count,
				SubfolderCount: subCounts[fk],
				Score:          float64(score),
				Pinned:         pinned,
			}
		}
	}

	hits := make([]FolderHit, 0, len(hitByAbs))
	for _, h := range hitByAbs {
		hits = append(hits, h)
	}
	slices.SortFunc(hits, func(a, b FolderHit) int {
		if a.Score != b.Score {
			if a.Score > b.Score {
				return -1
			}
			return 1
		}
		if a.NoteCount != b.NoteCount {
			if a.NoteCount > b.NoteCount {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

func scoreFolderCandidate(lowerPath, lowerName, qLower string, qRunes []rune, qSegs []string) (int, bool) {
	best := 0
	found := false
	consider := func(s int) {
		if !found || s > best {
			best = s
			found = true
		}
	}

	if lowerName == qLower {
		consider(1000)
	} else if strings.HasPrefix(lowerName, qLower) {
		extra := min(len(lowerName)-len(qLower), 100)
		consider(850 - extra)
	} else if pos := strings.Index(lowerName, qLower); pos >= 0 {
		penalty := min(pos+len(lowerName), 100)
		consider(600 - penalty)
	}

	if lowerPath == qLower {
		consider(950)
	} else if strings.HasPrefix(lowerPath, qLower) {
		extra := min(len(lowerPath)-len(qLower), 100)
		consider(720 - extra)
	} else if pos := strings.Index(lowerPath, qLower); pos >= 0 {
		penalty := min(pos+len(lowerPath), 100)
		consider(420 - penalty)
	}

	if len(qSegs) >= 2 {
		pSegs := strings.Split(lowerPath, "/")
		if len(pSegs) >= len(qSegs) {
			pi := 0
			score := 560
			matchedLastExact := false
			matchedLast := false
			allMatched := true
			for qi, qseg := range qSegs {
				segOK := false
				for pi < len(pSegs) {
					pseg := pSegs[pi]
					pi++
					if pseg == qseg {
						score += 80
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
							matchedLastExact = true
						}
						break
					} else if strings.HasPrefix(pseg, qseg) {
						score += 40
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
						}
						break
					} else if strings.Contains(pseg, qseg) {
						score += 20
						segOK = true
						if qi+1 == len(qSegs) && pi == len(pSegs) {
							matchedLast = true
						}
						break
					}
				}
				if !segOK {
					allMatched = false
					break
				}
			}
			if allMatched {
				if matchedLastExact {
					score += 100
				} else if matchedLast {
					score += 40
				}
				score -= (len(pSegs) - len(qSegs)) * 5
				consider(score)
			}
		}
	}

	if !found {
		if fs, ok := fuzzyScoreFolder(qRunes, lowerName); ok {
			consider(max(200+fs, 20))
		}
		if fs, ok := fuzzyScoreFolder(qRunes, lowerPath); ok {
			consider(max(140+fs, 10))
		}
	}
	return best, found
}

func fuzzyScoreFolder(query []rune, target string) (int, bool) {
	if len(query) == 0 {
		return 0, true
	}
	qi := 0
	score := 0
	prevMatch := -1
	var prevCh rune
	hasPrev := false
	targetLen := 0
	for idx, ch := range []rune(target) {
		targetLen = idx + 1
		if qi < len(query) && ch == query[qi] {
			score += 10
			if prevMatch < 0 && idx == 0 {
				score += 25
			}
			if prevMatch >= 0 && idx == prevMatch+1 {
				score += 15
			}
			if idx == 0 || (hasPrev && (prevCh == '/' || prevCh == '-' || prevCh == '_' || prevCh == ' ' || prevCh == '.')) {
				score += 20
			}
			prevMatch = idx
			qi++
		}
		prevCh = ch
		hasPrev = true
	}
	if qi != len(query) {
		return 0, false
	}
	if targetLen == len(query) {
		score += 100
	}
	return score - targetLen, true
}

func normalizeScope(vaultScope string) string {
	if strings.TrimSpace(vaultScope) == "" {
		return ""
	}
	if abs, err := normalizeAbsPath(vaultScope); err == nil {
		return abs
	}
	return filepath.Clean(vaultScope)
}

func extractSnippet(body string, pos, matchLen int) string {
	if pos < 0 {
		pos = 0
	}
	if pos > len(body) {
		pos = len(body)
	}
	start := strings.LastIndexByte(body[:pos], '\n')
	if start < 0 {
		start = 0
	} else {
		start++
	}
	tailStart := min(pos+max(matchLen, 0), len(body))
	end := strings.IndexByte(body[tailStart:], '\n')
	if end < 0 {
		end = len(body)
	} else {
		end += tailStart
	}
	line := strings.TrimSpace(body[start:end])
	return truncateUTF8(line, 160)
}
