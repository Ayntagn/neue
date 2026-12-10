package vault

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// scanVaultDirs collects all non-ignored, non-symlink subdirectories under
// absRoot as exact '/'-separated relative paths (excluding root "").
func scanVaultDirs(absRoot, dataDir string) map[string]struct{} {
	dirs := map[string]struct{}{}
	_ = filepath.WalkDir(absRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		cleanPath := filepath.Clean(path)
		if dataDir != "" && cleanPath == dataDir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, relErr := filepath.Rel(absRoot, path)
		if relErr != nil || rel == "." {
			return nil
		}
		if ignoreVaultPath(rel, d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if normRel := normalizeRelDir(rel); normRel != "" {
				dirs[normRel] = struct{}{}
			}
		}
		return nil
	})
	return dirs
}

func (idx *VaultIndex) addDirRelWithAncestorsLocked(vaultRoot, relDir string) bool {
	if vaultRoot == "" {
		return false
	}
	dir := normalizeRelDir(relDir)
	if dir == "" || dir == ".." || strings.HasPrefix(dir, "../") || ignoreVaultPath(dir, true) {
		return false
	}
	if idx.dirs == nil {
		idx.dirs = map[string]map[string]struct{}{}
	}
	set := idx.dirs[vaultRoot]
	if set == nil {
		set = map[string]struct{}{}
		idx.dirs[vaultRoot] = set
	}
	added := false
	cur := ""
	rest := dir
	for rest != "" {
		seg, next, _ := strings.Cut(rest, "/")
		if seg == "" {
			rest = next
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur = cur + "/" + seg
		}
		if _, ok := set[cur]; !ok {
			set[cur] = struct{}{}
			added = true
		}
		rest = next
	}
	return added
}

func (idx *VaultIndex) vaultRootForAbs(absPath string) string {
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(absPath); ok {
			return v.Root
		}
	}
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.vaultRootForAbsLocked(absPath)
}

func (idx *VaultIndex) vaultRootForAbsLocked(absPath string) string {
	best := ""
	consider := func(root string) {
		if root != "" && pathWithin(absPath, root) && len(root) > len(best) {
			best = root
		}
	}
	for r := range idx.indexedRoots {
		consider(r)
	}
	for r := range idx.dirs {
		consider(r)
	}
	for r := range idx.trees {
		consider(r)
	}
	return best
}

// AddDir registers absDir and any missing ancestor directories under its
// mounted vault root, refreshing directory trees and bumping Rev.
func (idx *VaultIndex) AddDir(absDir string) {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		return
	}
	vaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(abs); ok {
			vaultRoot = v.Root
		}
	}

	idx.mu.Lock()
	defer idx.mu.Unlock()
	if vaultRoot == "" {
		vaultRoot = idx.vaultRootForAbsLocked(abs)
	}
	if vaultRoot == "" {
		return
	}
	rel, err := filepath.Rel(vaultRoot, abs)
	if err != nil {
		return
	}
	normRel := normalizeRelDir(rel)
	if normRel == "" || normRel == ".." || strings.HasPrefix(normRel, "../") || ignoreVaultPath(normRel, true) {
		return
	}
	added := idx.addDirRelWithAncestorsLocked(vaultRoot, normRel)
	if added || idx.trees[vaultRoot] == nil {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
}

// ApplyDirRemoval discards delayed removal hints for a path that is present
// again and fences scans that started before a real removal.
func (idx *VaultIndex) ApplyDirRemoval(absDir string) bool {
	if idx.mgr != nil {
		idx.mgr.treeMu.Lock()
		defer idx.mgr.treeMu.Unlock()
	}
	info, err := os.Stat(absDir)
	if err == nil && info.IsDir() || err != nil && !errors.Is(err, os.ErrNotExist) {
		return false
	}
	if idx.mgr != nil {
		idx.mgr.treeGen++
	}
	idx.RemoveDirTree(absDir)
	return true
}

// RemoveDirTree removes absDir and all descendant directories and notes using
// strict path-boundary matching, refreshing trees, bumping Rev, and removing
// descendant notes from any attached FastBackend.
func (idx *VaultIndex) RemoveDirTree(absDir string) {
	abs, err := normalizeAbsPath(absDir)
	if err != nil {
		abs = filepath.Clean(absDir)
	}
	vaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(abs); ok {
			vaultRoot = v.Root
		}
	}

	idx.mu.Lock()
	if vaultRoot == "" {
		vaultRoot = idx.vaultRootForAbsLocked(abs)
	}
	rel := ""
	if vaultRoot != "" {
		if r, rerr := filepath.Rel(vaultRoot, abs); rerr == nil {
			rel = normalizeRelDir(r)
		}
	}

	dirsRemoved := false
	if vaultRoot != "" && rel != "" && rel != ".." && !strings.HasPrefix(rel, "../") {
		if set := idx.dirs[vaultRoot]; len(set) > 0 {
			relPrefix := rel + "/"
			for d := range set {
				if d == rel || strings.HasPrefix(d, relPrefix) {
					delete(set, d)
					dirsRemoved = true
				}
			}
		}
	}

	var removedNotes []string
	for p := range idx.notes {
		if hasPathPrefix(p, abs) {
			delete(idx.notes, p)
			delete(idx.fallback, p)
			removedNotes = append(removedNotes, p)
		}
	}

	if len(removedNotes) > 0 {
		idx.rebuildDerivedLocked()
	} else if dirsRemoved {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		for _, p := range removedNotes {
			details.invalidate(p)
		}
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		for _, p := range removedNotes {
			_ = lc.RemoveAbsPath(p)
		}
	}
}

// RenameDirPrefix updates all tracked directories and notes under oldAbsDir to
// newAbsDir using strict path-boundary matching, refreshes derived structures
// and any attached FastBackend, and returns the moved note path pairs.
func (idx *VaultIndex) RenameDirPrefix(oldAbsDir, newAbsDir string) []PathPair {
	oldAbs, err := normalizeAbsPath(oldAbsDir)
	if err != nil {
		oldAbs = filepath.Clean(oldAbsDir)
	}
	newAbs, err := normalizeAbsPath(newAbsDir)
	if err != nil {
		newAbs = filepath.Clean(newAbsDir)
	}
	if oldAbs == newAbs {
		return nil
	}

	oldVaultRoot := ""
	newVaultRoot := ""
	if idx.mgr != nil {
		if v, ok := idx.mgr.VaultForPath(oldAbs); ok {
			oldVaultRoot = v.Root
		}
		if v, ok := idx.mgr.VaultForPath(newAbs); ok {
			newVaultRoot = v.Root
		}
	}

	oldPrefix := oldAbs + string(filepath.Separator)

	idx.mu.Lock()
	if oldVaultRoot == "" {
		oldVaultRoot = idx.vaultRootForAbsLocked(oldAbs)
	}
	if newVaultRoot == "" {
		newVaultRoot = idx.vaultRootForAbsLocked(newAbs)
	}

	oldRel := ""
	if oldVaultRoot != "" {
		if r, rerr := filepath.Rel(oldVaultRoot, oldAbs); rerr == nil {
			oldRel = normalizeRelDir(r)
		}
	}
	newRel := ""
	if newVaultRoot != "" {
		if r, rerr := filepath.Rel(newVaultRoot, newAbs); rerr == nil {
			newRel = normalizeRelDir(r)
		}
	}

	dirsChanged := false
	if oldVaultRoot != "" && oldRel != "" && oldRel != ".." && !strings.HasPrefix(oldRel, "../") {
		if set := idx.dirs[oldVaultRoot]; len(set) > 0 {
			oldRelPrefix := oldRel + "/"
			var matched []string
			for d := range set {
				if d == oldRel || strings.HasPrefix(d, oldRelPrefix) {
					matched = append(matched, d)
				}
			}
			for _, d := range matched {
				delete(set, d)
				dirsChanged = true
			}
			if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
				if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
					dirsChanged = true
				}
				for _, d := range matched {
					tail := strings.TrimPrefix(d, oldRel)
					if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel+tail) {
						dirsChanged = true
					}
				}
			}
		} else if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
			if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
				dirsChanged = true
			}
		}
	} else if newVaultRoot != "" && newRel != "" && newRel != ".." && !strings.HasPrefix(newRel, "../") {
		if idx.addDirRelWithAncestorsLocked(newVaultRoot, newRel) {
			dirsChanged = true
		}
	}

	type movedNote struct {
		oldPath string
		newPath string
		note    *indexedNote
		fb      *fallbackNoteData
	}
	var toMove []movedNote
	for p, n := range idx.notes {
		if !strings.HasPrefix(p, oldPrefix) {
			continue
		}
		tail := p[len(oldPrefix):]
		newNotePath := filepath.Join(newAbs, tail)
		toMove = append(toMove, movedNote{
			oldPath: p,
			newPath: newNotePath,
			note:    n,
			fb:      idx.fallback[p],
		})
	}
	for _, mv := range toMove {
		delete(idx.notes, mv.oldPath)
		delete(idx.fallback, mv.oldPath)
	}
	moved := make([]PathPair, 0, len(toMove))
	for _, mv := range toMove {
		n := mv.note
		n.path = mv.newPath
		n.vaultRoot = newVaultRoot
		if newVaultRoot != "" {
			if r, rerr := filepath.Rel(newVaultRoot, mv.newPath); rerr == nil {
				n.relPath = filepath.ToSlash(r)
				dir := filepath.ToSlash(filepath.Dir(r))
				if dir != "." && dir != "" {
					parts := strings.Split(dir, "/")
					n.folder = parts[0]
					n.breadcrumb = strings.Join(parts, " / ")
					idx.addDirRelWithAncestorsLocked(newVaultRoot, dir)
				} else {
					n.folder = ""
					n.breadcrumb = ""
				}
			} else {
				n.relPath = filepath.Base(mv.newPath)
				n.folder = ""
				n.breadcrumb = ""
			}
		} else {
			n.relPath = filepath.Base(mv.newPath)
			n.folder = ""
			n.breadcrumb = ""
		}
		idx.notes[mv.newPath] = n
		if mv.fb != nil {
			if idx.fallback == nil {
				idx.fallback = map[string]*fallbackNoteData{}
			}
			idx.fallback[mv.newPath] = mv.fb
		}
		moved = append(moved, PathPair{Old: mv.oldPath, New: mv.newPath})
	}
	slices.SortFunc(moved, func(a, b PathPair) int {
		return strings.Compare(a.Old, b.Old)
	})

	if len(moved) > 0 {
		idx.rebuildDerivedLocked()
	} else if dirsChanged {
		idx.trees = buildVaultDirTrees(idx.notes, idx.dirs)
		idx.rev.Add(1)
	}
	backend := idx.backend
	details := idx.details
	idx.mu.Unlock()

	if details != nil {
		for _, pair := range moved {
			details.invalidate(pair.Old)
			details.invalidate(pair.New)
		}
	}
	if lc, ok := backend.(FastBackendLifecycle); ok {
		for _, pair := range moved {
			_ = lc.RenamePath(pair.Old, pair.New)
		}
	}
	return moved
}

// AllSubfolders returns all known subfolders in vaultRoot (or across all
// indexed vaults when vaultRoot == ""), sorted by case-folded relative path.
func (idx *VaultIndex) AllSubfolders(vaultRoot string) []SubfolderSummary {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	var out []SubfolderSummary
	collectTree := func(t *vaultDirTree) {
		if t == nil {
			return
		}
		for _, list := range t.childDirs {
			out = append(out, list...)
		}
	}
	if scope != "" {
		collectTree(idx.trees[scope])
	} else {
		for _, t := range idx.trees {
			collectTree(t)
		}
	}
	slices.SortFunc(out, func(a, b SubfolderSummary) int {
		al, bl := strings.ToLower(a.RelPath), strings.ToLower(b.RelPath)
		if al != bl {
			return strings.Compare(al, bl)
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out
}

// AllVaultSubfolders returns every known folder across all indexed vaults in
// memory (0 disk I/O) with vault attribution for fast pickers such as ⌘P.
func (idx *VaultIndex) AllVaultSubfolders() []VaultSubfolder {
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	var out []VaultSubfolder
	for root, t := range idx.trees {
		if t == nil || root == "" {
			continue
		}
		vaultName := filepath.Base(root)
		for _, list := range t.childDirs {
			for _, sub := range list {
				breadcrumb := ""
				if slash := strings.LastIndexByte(sub.RelPath, '/'); slash >= 0 {
					breadcrumb = strings.Join(strings.Split(sub.RelPath[:slash], "/"), " / ")
				}
				out = append(out, VaultSubfolder{
					VaultRoot:   root,
					VaultName:   vaultName,
					RelPath:     sub.RelPath,
					AbsPath:     filepath.Join(root, filepath.FromSlash(sub.RelPath)),
					Name:        sub.Name,
					Breadcrumb:  breadcrumb,
					NoteCount:   sub.NoteCount,
					WordCount:   sub.WordCount,
					HasChildren: sub.HasChildren,
				})
			}
		}
	}
	slices.SortFunc(out, func(a, b VaultSubfolder) int {
		av, bv := strings.ToLower(a.VaultName), strings.ToLower(b.VaultName)
		if av != bv {
			return strings.Compare(av, bv)
		}
		if a.VaultRoot != b.VaultRoot {
			return strings.Compare(a.VaultRoot, b.VaultRoot)
		}
		ar, br := strings.ToLower(a.RelPath), strings.ToLower(b.RelPath)
		if ar != br {
			return strings.Compare(ar, br)
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out
}

// CanonicalizeDirPath resolves relDir segment-by-segment against indexed
// directories in vaultRoot using NFC normalization and case-insensitive
// matching (strings.EqualFold). When every segment matches an existing folder,
// it returns (realDiskCasingRel, true, ""). Otherwise it returns ("", false,
// fuzzyBest), where fuzzyBest is the closest existing folder in vaultRoot (or
// "" if none matches well).
func (idx *VaultIndex) CanonicalizeDirPath(vaultRoot, relDir string) (resolvedRel string, exact bool, fuzzyBest string) {
	scope := normalizeScope(vaultRoot)
	target := normalizeRelDir(relDir)
	if target == "" {
		return "", true, ""
	}

	idx.mu.RLock()
	t := idx.trees[scope]
	if t == nil {
		idx.mu.RUnlock()
		return "", false, ""
	}

	// 1. Segment-by-segment NFC + case-insensitive exact match.
	segs := strings.Split(target, "/")
	cur := ""
	allMatched := true
	for _, seg := range segs {
		children := t.childDirs[cur]
		if len(children) == 0 {
			allMatched = false
			break
		}
		matchedRel := ""
		exactCase := false
		for _, child := range children {
			if child.Name == seg {
				matchedRel = child.RelPath
				break
			}
			cName := child.Name
			if !norm.NFC.IsNormalString(cName) {
				cName = norm.NFC.String(cName)
			}
			if cName == norm.NFC.String(seg) {
				matchedRel = child.RelPath
				exactCase = true
				continue
			}
			if strings.EqualFold(cName, norm.NFC.String(seg)) && !exactCase {
				if matchedRel == "" || child.RelPath < matchedRel {
					matchedRel = child.RelPath
				}
			}
		}
		if matchedRel == "" {
			allMatched = false
			break
		}
		cur = matchedRel
	}
	if allMatched {
		idx.mu.RUnlock()
		return cur, true, ""
	}

	// 2. Collect all candidate folders in this vault for fuzzy matching.
	var candidates []SubfolderSummary
	for _, list := range t.childDirs {
		candidates = append(candidates, list...)
	}
	idx.mu.RUnlock()

	if len(candidates) == 0 {
		return "", false, ""
	}

	qLower := strings.ToLower(target)
	qRunes := []rune(qLower)
	var qSegs []string
	for _, s := range strings.Split(qLower, "/") {
		if s != "" {
			qSegs = append(qSegs, s)
		}
	}

	bestRel := ""
	bestScore := 0
	for _, c := range candidates {
		cRelNFC := norm.NFC.String(c.RelPath)
		cNameNFC := norm.NFC.String(c.Name)
		cRelLower := strings.ToLower(cRelNFC)
		cNameLower := strings.ToLower(cNameNFC)

		score := 0
		if s, ok := scoreFolderCandidate(cRelLower, cNameLower, qLower, qRunes, qSegs); ok {
			// Reject weak accidental 1-char or low-signal subsequence noise.
			if s >= 300 || (len(qRunes) >= 2 && s >= 160) {
				score = s
			}
		}

		// Also evaluate Damerau-Levenshtein typo similarity on path and leaf name.
		if len(qRunes) >= 3 {
			if simScore := typoMatchScore(qRunes, []rune(cRelLower)); simScore > score {
				score = simScore
			}
			if !strings.ContainsRune(qLower, '/') {
				if simScore := typoMatchScore(qRunes, []rune(cNameLower)); simScore > score {
					score = simScore
				}
			}
		}

		if score > bestScore || (score > 0 && score == bestScore && (bestRel == "" || c.RelPath < bestRel)) {
			bestScore = score
			bestRel = c.RelPath
		}
	}

	return "", false, bestRel
}

func typoMatchScore(query, cand []rune) int {
	maxLen := max(len(query), len(cand))
	minLen := min(len(query), len(cand))
	if maxLen == 0 || minLen < 3 {
		return 0
	}
	maxDist := max(1, minLen/3)
	if len(query)-len(cand) > maxDist || len(cand)-len(query) > maxDist {
		return 0
	}
	dist := damerauLevenshtein(query, cand)
	if dist > maxDist {
		return 0
	}
	// Similarity in [0.6, 1.0) maps to scores [260, 520].
	sim := float64(maxLen-dist) / float64(maxLen)
	if sim < 0.6 {
		return 0
	}
	return 200 + int(sim*320) - dist*25
}

func damerauLevenshtein(a, b []rune) int {
	la, lb := len(a), len(b)
	if la == 0 {
		return lb
	}
	if lb == 0 {
		return la
	}
	d := make([][]int, la+1)
	for i := range d {
		d[i] = make([]int, lb+1)
		d[i][0] = i
	}
	for j := 0; j <= lb; j++ {
		d[0][j] = j
	}
	for i := 1; i <= la; i++ {
		for j := 1; j <= lb; j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			m := min(d[i-1][j]+1, min(d[i][j-1]+1, d[i-1][j-1]+cost))
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				if tr := d[i-2][j-2] + 1; tr < m {
					m = tr
				}
			}
			d[i][j] = m
		}
	}
	return d[la][lb]
}

// subtreeDirs returns the set of absolute directory paths currently known in
// VaultIndex under (vaultRoot, relDir). When relDir == "", all subdirectories
// in vaultRoot (excluding root itself) are returned.
func (idx *VaultIndex) subtreeDirs(vaultRoot, relDir string) map[string]struct{} {
	scope := normalizeScope(vaultRoot)
	dir := normalizeRelDir(relDir)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	out := map[string]struct{}{}
	if dir == "" {
		for _, list := range t.childDirs {
			for _, sub := range list {
				out[filepath.Join(scope, filepath.FromSlash(sub.RelPath))] = struct{}{}
			}
		}
		return out
	}

	// Include dir itself if known, plus all descendants under dir.
	if set := idx.dirs[scope]; set != nil {
		if _, ok := set[dir]; ok {
			out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
		}
	}
	if _, ok := t.childDirs[dir]; ok {
		out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
	}
	if _, ok := t.directNotes[dir]; ok {
		out[filepath.Join(scope, filepath.FromSlash(dir))] = struct{}{}
	}
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, sub := range t.childDirs[cur] {
			out[filepath.Join(scope, filepath.FromSlash(sub.RelPath))] = struct{}{}
			queue = append(queue, sub.RelPath)
		}
	}
	return out
}

// ChildSubfolders returns the precomputed immediate child subfolders under
// (vaultRoot, parentRel) in O(immediate children) without scanning all notes.
func (idx *VaultIndex) ChildSubfolders(vaultRoot, parentRel string) []SubfolderSummary {
	scope := normalizeScope(vaultRoot)
	parent := normalizeRelDir(parentRel)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	children := t.childDirs[parent]
	if len(children) == 0 {
		return nil
	}
	return slices.Clone(children)
}

// subtreeNoteStamps returns (absPath -> noteStamp) for every indexed note in
// vaultRoot under relDir ("" or "." for the entire vault). Uses the precomputed
// vaultDirTree so subdirectory hints only touch notes inside that subtree.
func (idx *VaultIndex) subtreeNoteStamps(vaultRoot, relDir string) map[string]noteStamp {
	scope := normalizeScope(vaultRoot)
	dir := normalizeRelDir(relDir)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	if dir == "" {
		out := make(map[string]noteStamp, t.totalNotes)
		for _, list := range t.directNotes {
			for _, n := range list {
				out[n.path] = noteStamp{
					mtimeUnixNano: n.mtimeUnixNano,
					size:          n.size,
					id:            n.fileID,
				}
			}
		}
		return out
	}

	out := map[string]noteStamp{}
	queue := []string{dir}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, n := range t.directNotes[cur] {
			out[n.path] = noteStamp{
				mtimeUnixNano: n.mtimeUnixNano,
				size:          n.size,
				id:            n.fileID,
			}
		}
		for _, sub := range t.childDirs[cur] {
			queue = append(queue, sub.RelPath)
		}
	}
	return out
}

// DirectNotesMeta returns the sorted direct notes inside (vaultRoot, folderRel)
// (folderRel == "" for notes directly in the vault root) using only in-memory
// indexedNote metadata with zero disk I/O, zero excerpt hydration, and zero
// detail LRU cache churn.
func (idx *VaultIndex) DirectNotesMeta(vaultRoot, folderRel string) []NoteMeta {
	scope := normalizeScope(vaultRoot)
	dir := normalizeRelDir(folderRel)
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	t := idx.trees[scope]
	if t == nil {
		return nil
	}
	direct := t.directNotes[dir]
	if len(direct) == 0 {
		return nil
	}
	out := make([]NoteMeta, len(direct))
	for i, n := range direct {
		out[i] = n.toLeanNoteMeta()
	}
	return out
}

// DirectNotes returns the sorted direct notes inside (vaultRoot, folderRel)
// (folderRel == "" for notes directly in the vault root) without scanning or
// cloning the rest of the vault. Excerpts are hydrated on demand via the
// bounded LRU cache (capped to 128 uncached disk reads per call).
func (idx *VaultIndex) DirectNotes(vaultRoot, folderRel string) []NoteMeta {
	out := idx.DirectNotesMeta(vaultRoot, folderRel)
	idx.populateExcerptsBounded(out, 128)
	return out
}

// SubfolderGroups maps top-level folders of vaultRoot to Incipit Field groups
// with per-note hover breadcrumb paths and collision disambiguations.
func (idx *VaultIndex) SubfolderGroups(vaultRoot string) []FolderGroup {
	scope := normalizeScope(vaultRoot)
	idx.mu.RLock()
	defer idx.mu.RUnlock()

	byFolder := map[string]*FolderGroup{}
	for _, n := range idx.notes {
		if scope != "" && n.vaultRoot != scope {
			continue
		}
		fg, ok := byFolder[n.folder]
		if !ok {
			fg = &FolderGroup{
				VaultRoot: n.vaultRoot,
				Name:      n.folder,
				Path:      n.folder,
			}
			byFolder[n.folder] = fg
		}
		fg.Notes = append(fg.Notes, FolderNoteEntry{
			Path:           n.path,
			PageKey:        n.pageKey,
			Title:          n.title,
			Disambiguation: n.disambiguation,
			Breadcrumb:     n.breadcrumb,
			RelPath:        n.relPath,
			Mtime:          n.mtime(),
		})
	}

	groups := make([]FolderGroup, 0, len(byFolder))
	for _, fg := range byFolder {
		slices.SortFunc(fg.Notes, func(a, b FolderNoteEntry) int {
			if a.Title != b.Title {
				return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title))
			}
			return strings.Compare(a.RelPath, b.RelPath)
		})
		groups = append(groups, *fg)
	}
	slices.SortFunc(groups, func(a, b FolderGroup) int {
		// Root group ("") first, then alphabetical top-level folders.
		if a.Name == "" && b.Name != "" {
			return -1
		}
		if b.Name == "" && a.Name != "" {
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return groups
}

func buildVaultDirTrees(notes map[string]*indexedNote, dirs map[string]map[string]struct{}) map[string]*vaultDirTree {
	type dirAgg struct {
		notes       int
		words       int
		hasChildren bool
		children    map[string]struct{}
	}
	type builder struct {
		tree *vaultDirTree
		dirs map[string]*dirAgg
	}
	builders := map[string]*builder{}
	getBuilder := func(root string) *builder {
		b, ok := builders[root]
		if !ok {
			b = &builder{
				tree: &vaultDirTree{
					childDirs:   map[string][]SubfolderSummary{},
					directNotes: map[string][]*indexedNote{},
				},
				dirs: map[string]*dirAgg{},
			}
			builders[root] = b
		}
		return b
	}
	getDir := func(b *builder, rel string) *dirAgg {
		d, ok := b.dirs[rel]
		if !ok {
			d = &dirAgg{children: map[string]struct{}{}}
			b.dirs[rel] = d
		}
		return d
	}

	for _, n := range notes {
		if n.vaultRoot == "" {
			continue
		}
		b := getBuilder(n.vaultRoot)
		b.tree.totalNotes++
		b.tree.totalWords += int(n.wordCount)

		dir := normalizeRelDir(filepath.Dir(n.relPath))
		b.tree.directNotes[dir] = append(b.tree.directNotes[dir], n)
		if dir == "" {
			continue
		}
		b.tree.hasSubfolders = true
		cur := ""
		rest := dir
		for rest != "" {
			seg, next, _ := strings.Cut(rest, "/")
			child := seg
			if cur != "" {
				child = cur + "/" + seg
			}
			parentAgg := getDir(b, cur)
			parentAgg.children[child] = struct{}{}
			if cur != "" {
				parentAgg.hasChildren = true
			}
			childAgg := getDir(b, child)
			childAgg.notes++
			childAgg.words += int(n.wordCount)
			cur = child
			rest = next
		}
	}

	// Union every tracked empty/non-empty directory (and its ancestor chain) so
	// folder trees and ChildSubfolders include empty directories with NoteCount: 0.
	for root, dirSet := range dirs {
		if root == "" {
			continue
		}
		if len(dirSet) == 0 {
			continue
		}
		b := getBuilder(root)
		for rawDir := range dirSet {
			dir := normalizeRelDir(rawDir)
			if dir == "" {
				continue
			}
			b.tree.hasSubfolders = true
			cur := ""
			rest := dir
			for rest != "" {
				seg, next, _ := strings.Cut(rest, "/")
				if seg == "" {
					rest = next
					continue
				}
				child := seg
				if cur != "" {
					child = cur + "/" + seg
				}
				parentAgg := getDir(b, cur)
				parentAgg.children[child] = struct{}{}
				if cur != "" {
					parentAgg.hasChildren = true
				}
				_ = getDir(b, child)
				cur = child
				rest = next
			}
		}
	}

	trees := make(map[string]*vaultDirTree, len(builders))
	for root, b := range builders {
		for dir, list := range b.tree.directNotes {
			if len(list) > 1 {
				slices.SortFunc(list, func(a, c *indexedNote) int {
					if a.relPath != c.relPath {
						return strings.Compare(a.relPath, c.relPath)
					}
					return strings.Compare(a.path, c.path)
				})
				b.tree.directNotes[dir] = list
			}
		}
		for parent, agg := range b.dirs {
			if len(agg.children) == 0 {
				continue
			}
			out := make([]SubfolderSummary, 0, len(agg.children))
			for childRel := range agg.children {
				cAgg := b.dirs[childRel]
				name := childRel
				if slash := strings.LastIndexByte(childRel, '/'); slash >= 0 {
					name = childRel[slash+1:]
				}
				out = append(out, SubfolderSummary{
					RelPath:     childRel,
					Name:        name,
					NoteCount:   cAgg.notes,
					WordCount:   cAgg.words,
					HasChildren: cAgg.hasChildren,
				})
			}
			slices.SortFunc(out, func(a, c SubfolderSummary) int {
				return strings.Compare(strings.ToLower(a.Name), strings.ToLower(c.Name))
			})
			b.tree.childDirs[parent] = out
		}
		trees[root] = b.tree
	}
	return trees
}
