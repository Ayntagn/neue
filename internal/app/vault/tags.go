package vault

import (
	"math/bits"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/text/tags"
)

// TagNode represents one node in the hierarchical tag tree.
type TagNode struct {
	Key      string     `json:"key"`
	Segment  string     `json:"segment"`
	Label    string     `json:"label"`
	Direct   int        `json:"direct"`
	Total    int        `json:"total"`
	Children []*TagNode `json:"children,omitempty"`
}

// TagSummary represents one flattened tag entry returned by TagList.
type TagSummary struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Depth  int    `json:"depth"`
	Direct int    `json:"direct"`
	Total  int    `json:"total"`
}

// TagFacet represents a co-occurring tag candidate for faceted drill-down.
type TagFacet struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
	Total int    `json:"total"`
}

// TagQuery describes a structured tag filter evaluated via dense bitset ops.
type TagQuery struct {
	All       []string
	Any       []string
	None      []string
	Exact     bool
	Untagged  bool
	VaultRoot string
}

// TagListOpts configures VaultIndex.TagList / TagSnapshot.List.
type TagListOpts struct {
	Prefix     string
	SortByName bool
	Min        int
	Limit      int
	VaultRoot  string
}

type tagBitset []uint64

func newTagBitset(words int) tagBitset {
	if words <= 0 {
		return nil
	}
	return make(tagBitset, words)
}

func fullTagBitset(n int) tagBitset {
	if n <= 0 {
		return nil
	}
	words := (n + 63) / 64
	bs := make(tagBitset, words)
	for i := 0; i < words-1; i++ {
		bs[i] = ^uint64(0)
	}
	rem := uint(n % 64)
	if rem == 0 {
		bs[words-1] = ^uint64(0)
	} else {
		bs[words-1] = (uint64(1) << rem) - 1
	}
	return bs
}

func (b tagBitset) clone() tagBitset {
	if len(b) == 0 {
		return nil
	}
	out := make(tagBitset, len(b))
	copy(out, b)
	return out
}

func (b tagBitset) set(i int) {
	b[i>>6] |= uint64(1) << (uint(i) & 63)
}

func (b tagBitset) has(i int) bool {
	w := i >> 6
	if w < 0 || w >= len(b) {
		return false
	}
	return (b[w] & (uint64(1) << (uint(i) & 63))) != 0
}

func (b tagBitset) count() int {
	total := 0
	for _, w := range b {
		total += bits.OnesCount64(w)
	}
	return total
}

func bitsetAnd(dst, other tagBitset) {
	n := min(len(dst), len(other))
	for i := 0; i < n; i++ {
		dst[i] &= other[i]
	}
	for i := n; i < len(dst); i++ {
		dst[i] = 0
	}
}

func bitsetOr(dst, other tagBitset) {
	n := min(len(dst), len(other))
	for i := 0; i < n; i++ {
		dst[i] |= other[i]
	}
}

func bitsetAndNot(dst, other tagBitset) {
	n := min(len(dst), len(other))
	for i := 0; i < n; i++ {
		dst[i] &^= other[i]
	}
}

func bitsetAndCount(a, b tagBitset) int {
	n := min(len(a), len(b))
	total := 0
	for i := 0; i < n; i++ {
		total += bits.OnesCount64(a[i] & b[i])
	}
	return total
}

func (b tagBitset) forEachSet(fn func(int)) {
	for wi, w := range b {
		for w != 0 {
			tz := bits.TrailingZeros64(w)
			fn((wi << 6) + tz)
			w &= w - 1
		}
	}
}

// snapNote is an immutable lean snapshot of one indexedNote for lock-free
// concurrent TagSnapshot reads.
type snapNote struct {
	path           string
	vaultRoot      string
	relPath        string
	title          string
	disambiguation string
	folder         string
	breadcrumb     string
	aliases        []string
	tags           []string
	tagKeys        []string
	mtimeUnixNano  int64
	pageKey        PageKey
	size           int64
	wordCount      int32
}

func (n *snapNote) mtime() time.Time {
	if n.mtimeUnixNano == 0 {
		return time.Time{}
	}
	return time.Unix(0, n.mtimeUnixNano)
}

func (n *snapNote) toNoteMeta() NoteMeta {
	return NoteMeta{
		Path:           n.path,
		VaultRoot:      n.vaultRoot,
		RelPath:        n.relPath,
		PageKey:        n.pageKey,
		Title:          n.title,
		Disambiguation: n.disambiguation,
		Folder:         n.folder,
		Breadcrumb:     n.breadcrumb,
		Aliases:        slices.Clone(n.aliases),
		Tags:           slices.Clone(n.tags),
		Mtime:          n.mtime(),
		Size:           n.size,
		WordCount:      int(n.wordCount),
	}
}

// tagPosting stores note docIDs compactly: sorted []uint32 when sparse,
// promoting to a dense tagBitset only when dense enough to save memory.
type tagPosting struct {
	ids   []uint32
	dense tagBitset
}

func (p *tagPosting) add(id, words int) {
	if p.dense != nil {
		p.dense.set(id)
		return
	}
	u := uint32(id)
	if n := len(p.ids); n > 0 && p.ids[n-1] == u {
		return
	}
	p.ids = append(p.ids, u)
	// Promote to dense bitset when uint32 slice would exceed dense bitset size.
	if words > 0 && len(p.ids) >= max(32, words*2) {
		bs := newTagBitset(words)
		for _, doc := range p.ids {
			bs.set(int(doc))
		}
		p.dense = bs
		p.ids = nil
	}
}

func (p *tagPosting) count() int {
	if p == nil {
		return 0
	}
	if p.dense != nil {
		return p.dense.count()
	}
	return len(p.ids)
}

func (p *tagPosting) andCount(mask tagBitset) int {
	if p == nil || len(mask) == 0 {
		return 0
	}
	if p.dense != nil {
		return bitsetAndCount(p.dense, mask)
	}
	total := 0
	for _, id := range p.ids {
		if mask.has(int(id)) {
			total++
		}
	}
	return total
}

func (p *tagPosting) andInto(dst tagBitset) {
	if p == nil {
		clear(dst)
		return
	}
	if p.dense != nil {
		bitsetAnd(dst, p.dense)
		return
	}
	// Sparse intersection: collect surviving ids, clear dst, re-set survivors.
	var keep [64]uint32
	kept := keep[:0]
	for _, id := range p.ids {
		if dst.has(int(id)) {
			kept = append(kept, id)
		}
	}
	clear(dst)
	for _, id := range kept {
		dst.set(int(id))
	}
}

func (p *tagPosting) orInto(dst tagBitset) {
	if p == nil {
		return
	}
	if p.dense != nil {
		bitsetOr(dst, p.dense)
		return
	}
	for _, id := range p.ids {
		dst.set(int(id))
	}
}

func (p *tagPosting) andNotInto(dst tagBitset) {
	if p == nil {
		return
	}
	if p.dense != nil {
		bitsetAndNot(dst, p.dense)
		return
	}
	for _, id := range p.ids {
		w := int(id) >> 6
		if w >= 0 && w < len(dst) {
			dst[w] &^= uint64(1) << (uint(id) & 63)
		}
	}
}

type tagEntry struct {
	key         string
	label       string
	depth       int
	direct      tagPosting
	subtree     tagPosting
	directCount int
	totalCount  int
}

// TagSnapshot is an immutable, lock-free snapshot of the vault's tag hierarchy,
// inverted dense bitsets, and untagged note set. Published atomically whenever
// VaultIndex mutates.
type TagSnapshot struct {
	notes      []snapNote
	words      int
	noteIndex  map[string]int
	entries    map[string]*tagEntry
	untagged   tagBitset
	anyTagged  tagBitset
	vaultMasks map[string]tagBitset
	roots      []*TagNode
}

func newEmptyTagSnapshot() *TagSnapshot {
	return &TagSnapshot{
		noteIndex:  map[string]int{},
		entries:    map[string]*tagEntry{},
		vaultMasks: map[string]tagBitset{},
	}
}

func buildTagSnapshot(notesMap map[string]*indexedNote) *TagSnapshot {
	nCount := len(notesMap)
	if nCount == 0 {
		return newEmptyTagSnapshot()
	}

	rawNotes := make([]*indexedNote, 0, nCount)
	for _, n := range notesMap {
		rawNotes = append(rawNotes, n)
	}
	slices.SortFunc(rawNotes, func(a, b *indexedNote) int {
		if a.relPath != b.relPath {
			return strings.Compare(a.relPath, b.relPath)
		}
		return strings.Compare(a.path, b.path)
	})

	words := (nCount + 63) / 64
	snap := &TagSnapshot{
		notes:      make([]snapNote, nCount),
		words:      words,
		noteIndex:  make(map[string]int, nCount),
		entries:    make(map[string]*tagEntry, min(nCount, 256)),
		untagged:   newTagBitset(words),
		anyTagged:  newTagBitset(words),
		vaultMasks: map[string]tagBitset{},
	}

	// Track display label frequency per canonical key for deterministic Label selection.
	labelCounts := make(map[string]map[string]int, min(nCount, 256))
	recordLabel := func(key, label string) {
		if label == "" {
			return
		}
		m := labelCounts[key]
		if m == nil {
			m = make(map[string]int, 2)
			labelCounts[key] = m
		}
		m[label]++
	}
	getEntry := func(key string) *tagEntry {
		e := snap.entries[key]
		if e == nil {
			e = &tagEntry{
				key:   key,
				depth: strings.Count(key, "/"),
			}
			snap.entries[key] = e
		}
		return e
	}

	for id, n := range rawNotes {
		sn := snapNote{
			path:           n.path,
			vaultRoot:      n.vaultRoot,
			relPath:        n.relPath,
			title:          n.title,
			disambiguation: n.disambiguation,
			folder:         n.folder,
			breadcrumb:     n.breadcrumb,
			aliases:        slices.Clone(n.aliases),
			mtimeUnixNano:  n.mtimeUnixNano,
			pageKey:        n.pageKey,
			size:           n.size,
			wordCount:      n.wordCount,
		}
		snap.noteIndex[n.path] = id

		if n.vaultRoot != "" {
			vm := snap.vaultMasks[n.vaultRoot]
			if vm == nil {
				vm = newTagBitset(words)
				snap.vaultMasks[n.vaultRoot] = vm
			}
			vm.set(id)
		}

		if len(n.tags) > 0 {
			seenKey := make(map[string]struct{}, len(n.tags))
			sn.tags = make([]string, 0, len(n.tags))
			sn.tagKeys = make([]string, 0, len(n.tags))
			for _, rawTag := range n.tags {
				key, ok := tags.Canon(rawTag)
				if !ok {
					continue
				}
				if _, dup := seenKey[key]; dup {
					continue
				}
				seenKey[key] = struct{}{}
				disp := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(rawTag), "#"), "/")
				sn.tags = append(sn.tags, disp)
				sn.tagKeys = append(sn.tagKeys, key)

				e := getEntry(key)
				e.direct.add(id, words)
				e.subtree.add(id, words)
				recordLabel(key, disp)

				// Propagate to all ancestor prefixes (deduplicated per note by posting).
				ancs := tags.Ancestors(key)
				dispParts := strings.Split(disp, "/")
				for ai := 0; ai < len(ancs)-1; ai++ {
					ak := ancs[ai]
					ae := getEntry(ak)
					ae.subtree.add(id, words)
					if ai < len(dispParts) {
						recordLabel(ak, strings.Join(dispParts[:ai+1], "/"))
					}
				}
			}
		}

		if len(sn.tagKeys) == 0 {
			snap.untagged.set(id)
		} else {
			snap.anyTagged.set(id)
		}
		snap.notes[id] = sn
	}

	// Finalize counts and winning display labels.
	for key, e := range snap.entries {
		e.directCount = e.direct.count()
		e.totalCount = e.subtree.count()
		bestLabel := key
		bestCnt := -1
		if m := labelCounts[key]; len(m) > 0 {
			for lbl, cnt := range m {
				if cnt > bestCnt || (cnt == bestCnt && lbl < bestLabel) {
					bestLabel = lbl
					bestCnt = cnt
				}
			}
		}
		e.label = bestLabel
	}

	snap.roots = buildTagTreeNodes(snap.entries, nil)
	return snap
}

func buildTagTreeNodes(entries map[string]*tagEntry, scopeMask tagBitset) []*TagNode {
	if len(entries) == 0 {
		return nil
	}
	nodes := make(map[string]*TagNode, len(entries))
	for key, e := range entries {
		direct := e.directCount
		total := e.totalCount
		if scopeMask != nil {
			total = e.subtree.andCount(scopeMask)
			if total == 0 {
				continue
			}
			direct = e.direct.andCount(scopeMask)
		}
		seg := e.label
		if slash := strings.LastIndexByte(e.label, '/'); slash >= 0 {
			seg = e.label[slash+1:]
		}
		nodes[key] = &TagNode{
			Key:     key,
			Segment: seg,
			Label:   e.label,
			Direct:  direct,
			Total:   total,
		}
	}

	var roots []*TagNode
	for key, node := range nodes {
		if slash := strings.LastIndexByte(key, '/'); slash >= 0 {
			parentKey := key[:slash]
			if parent, ok := nodes[parentKey]; ok {
				parent.Children = append(parent.Children, node)
				continue
			}
		}
		roots = append(roots, node)
	}

	var sortNodes func(list []*TagNode)
	sortNodes = func(list []*TagNode) {
		slices.SortFunc(list, func(a, b *TagNode) int {
			if a.Total != b.Total {
				return b.Total - a.Total
			}
			return strings.Compare(a.Key, b.Key)
		})
		for _, n := range list {
			if len(n.Children) > 0 {
				sortNodes(n.Children)
			}
		}
	}
	sortNodes(roots)
	return roots
}

func cloneTagNodes(in []*TagNode) []*TagNode {
	if len(in) == 0 {
		return nil
	}
	out := make([]*TagNode, len(in))
	for i, n := range in {
		cp := *n
		cp.Children = cloneTagNodes(n.Children)
		out[i] = &cp
	}
	return out
}

// LabelFor returns the preferred display label for canonical tag key,
// falling back to key itself if not present in the snapshot.
func (s *TagSnapshot) LabelFor(key string) string {
	if s == nil {
		return key
	}
	if e, ok := s.entries[key]; ok && e.label != "" {
		return e.label
	}
	return key
}

// TagCount returns the number of distinct canonical tags (including parent
// hierarchy nodes) in this snapshot.
func (s *TagSnapshot) TagCount() int {
	if s == nil {
		return 0
	}
	return len(s.entries)
}

// Tree returns a cloned hierarchical tree of all tags in this snapshot.
func (s *TagSnapshot) Tree() []*TagNode {
	if s == nil {
		return nil
	}
	return cloneTagNodes(s.roots)
}

// TreeInVault returns the hierarchical tag tree scoped to vaultRoot (or all
// vaults when vaultRoot is empty).
func (s *TagSnapshot) TreeInVault(vaultRoot string) []*TagNode {
	if s == nil {
		return nil
	}
	scope := normalizeScope(vaultRoot)
	if scope == "" {
		return cloneTagNodes(s.roots)
	}
	vm := s.vaultMasks[scope]
	if vm == nil {
		return nil
	}
	return buildTagTreeNodes(s.entries, vm)
}

// List returns flattened tag summaries matching opts.
func (s *TagSnapshot) List(opts TagListOpts) []TagSummary {
	if s == nil || len(s.entries) == 0 {
		return nil
	}
	prefix := ""
	if strings.TrimSpace(opts.Prefix) != "" {
		k, ok := tags.Canon(strings.TrimSpace(opts.Prefix))
		if !ok {
			return nil
		}
		prefix = k
	}
	var scopeMask tagBitset
	if strings.TrimSpace(opts.VaultRoot) != "" {
		scope := normalizeScope(opts.VaultRoot)
		scopeMask = s.vaultMasks[scope]
		if scopeMask == nil {
			return nil
		}
	}
	minCount := opts.Min
	if minCount < 1 {
		minCount = 1
	}

	out := make([]TagSummary, 0, len(s.entries))
	for _, e := range s.entries {
		if prefix != "" && !tags.MatchesPrefix(e.key, prefix) {
			continue
		}
		direct := e.directCount
		total := e.totalCount
		if scopeMask != nil {
			total = e.subtree.andCount(scopeMask)
			if total < minCount {
				continue
			}
			direct = e.direct.andCount(scopeMask)
		} else if total < minCount {
			continue
		}
		out = append(out, TagSummary{
			Key:    e.key,
			Label:  e.label,
			Depth:  e.depth,
			Direct: direct,
			Total:  total,
		})
	}

	slices.SortFunc(out, func(a, b TagSummary) int {
		if opts.SortByName {
			return strings.Compare(a.Key, b.Key)
		}
		if a.Total != b.Total {
			return b.Total - a.Total
		}
		return strings.Compare(a.Key, b.Key)
	})
	if opts.Limit > 0 && len(out) > opts.Limit {
		out = out[:opts.Limit]
	}
	return out
}

// NoteTags returns the deduplicated display tags of absPath.
func (s *TagSnapshot) NoteTags(absPath string) []string {
	if s == nil {
		return nil
	}
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		abs = filepath.Clean(absPath)
	}
	id, ok := s.noteIndex[abs]
	if !ok {
		return nil
	}
	return slices.Clone(s.notes[id].tags)
}

func (s *TagSnapshot) lookupPosting(raw string, exact bool) *tagPosting {
	k, ok := tags.Canon(strings.TrimSpace(raw))
	if !ok {
		return nil
	}
	e, ok := s.entries[k]
	if !ok {
		return nil
	}
	if exact {
		return &e.direct
	}
	return &e.subtree
}

func (s *TagSnapshot) directPosting(key string) *tagPosting {
	if e, ok := s.entries[key]; ok {
		return &e.direct
	}
	return nil
}

func (s *TagSnapshot) subtreePosting(key string) *tagPosting {
	if e, ok := s.entries[key]; ok {
		return &e.subtree
	}
	return nil
}

func (s *TagSnapshot) matchingBitset(q TagQuery) tagBitset {
	if s == nil || len(s.notes) == 0 {
		return nil
	}
	var cand tagBitset
	if strings.TrimSpace(q.VaultRoot) != "" {
		vm := s.vaultMasks[normalizeScope(q.VaultRoot)]
		if vm == nil {
			return newTagBitset(s.words)
		}
		cand = vm.clone()
	} else {
		cand = fullTagBitset(len(s.notes))
	}

	if q.Untagged {
		bitsetAnd(cand, s.untagged)
	}
	for _, t := range q.All {
		p := s.lookupPosting(t, q.Exact)
		if p == nil {
			return newTagBitset(s.words)
		}
		p.andInto(cand)
	}
	if len(q.Any) > 0 {
		anyMask := newTagBitset(s.words)
		for _, t := range q.Any {
			if p := s.lookupPosting(t, q.Exact); p != nil {
				p.orInto(anyMask)
			}
		}
		bitsetAnd(cand, anyMask)
	}
	for _, t := range q.None {
		if p := s.lookupPosting(t, q.Exact); p != nil {
			p.andNotInto(cand)
		}
	}
	return cand
}

func (s *TagSnapshot) materializeNotes(bs tagBitset) []NoteMeta {
	if s == nil || len(bs) == 0 {
		return nil
	}
	cnt := bs.count()
	if cnt == 0 {
		return nil
	}
	out := make([]NoteMeta, 0, cnt)
	bs.forEachSet(func(id int) {
		if id < len(s.notes) {
			out = append(out, s.notes[id].toNoteMeta())
		}
	})
	slices.SortFunc(out, func(a, b NoteMeta) int {
		if !a.Mtime.Equal(b.Mtime) {
			if a.Mtime.After(b.Mtime) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.RelPath, b.RelPath)
	})
	return out
}

// NotesMatchingTags evaluates q using dense bitset operations and returns
// matching notes sorted by ModTime descending.
func (s *TagSnapshot) NotesMatchingTags(q TagQuery) []NoteMeta {
	return s.materializeNotes(s.matchingBitset(q))
}

// CoOccurringTags computes faceted drill-down counts for tags that co-occur
// with all tags in selected (AND semantics with hierarchical subtree matching).
func (s *TagSnapshot) CoOccurringTags(selected []string, limit int) []TagFacet {
	return s.CoOccurringTagsFiltered(selected, nil, limit)
}

// CoOccurringTagsFiltered computes faceted drill-down counts for tags that
// co-occur with all tags in selected while excluding notes carrying any tag in excluded.
func (s *TagSnapshot) CoOccurringTagsFiltered(selected, excluded []string, limit int) []TagFacet {
	if s == nil || len(s.notes) == 0 || len(s.entries) == 0 {
		return nil
	}
	base := fullTagBitset(len(s.notes))
	selSet := make(map[string]bool, len(selected)+len(excluded))
	for _, raw := range selected {
		k, ok := tags.Canon(strings.TrimSpace(raw))
		if !ok {
			return nil
		}
		selSet[k] = true
		p := s.subtreePosting(k)
		if p == nil {
			return nil
		}
		p.andInto(base)
	}
	for _, raw := range excluded {
		k, ok := tags.Canon(strings.TrimSpace(raw))
		if !ok {
			continue
		}
		selSet[k] = true
		if p := s.subtreePosting(k); p != nil {
			p.andNotInto(base)
		}
	}
	if base.count() == 0 {
		return nil
	}

	facets := make([]TagFacet, 0, len(s.entries))
	for _, e := range s.entries {
		if selSet[e.key] {
			continue
		}
		cnt := e.subtree.andCount(base)
		if cnt == 0 {
			continue
		}
		facets = append(facets, TagFacet{
			Key:   e.key,
			Label: e.label,
			Count: cnt,
			Total: e.totalCount,
		})
	}
	slices.SortFunc(facets, func(a, b TagFacet) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if a.Total != b.Total {
			return b.Total - a.Total
		}
		return strings.Compare(a.Key, b.Key)
	})
	if limit > 0 && len(facets) > limit {
		facets = facets[:limit]
	}
	return facets
}

// UntaggedNotes returns all notes that carry no tags, sorted by ModTime desc.
func (s *TagSnapshot) UntaggedNotes() []NoteMeta {
	if s == nil {
		return nil
	}
	return s.materializeNotes(s.untagged)
}

// --- VaultIndex tag & query API ---

// Tags returns the current immutable TagSnapshot lock-free via atomic load.
func (idx *VaultIndex) Tags() *TagSnapshot {
	if idx == nil {
		return newEmptyTagSnapshot()
	}
	if snap := idx.tagSnap.Load(); snap != nil {
		return snap
	}
	return newEmptyTagSnapshot()
}

// publishTagSnapshotLocked rebuilds and atomically publishes TagSnapshot.
// Caller must hold idx.mu.Lock().
func (idx *VaultIndex) publishTagSnapshotLocked() {
	idx.tagSnap.Store(buildTagSnapshot(idx.notes))
}

// TagTree returns the hierarchical tag tree across all indexed vaults.
func (idx *VaultIndex) TagTree() []*TagNode {
	return idx.Tags().Tree()
}

// TagList returns flattened tag summaries matching opts.
func (idx *VaultIndex) TagList(opts TagListOpts) []TagSummary {
	return idx.Tags().List(opts)
}

// NoteTags returns the deduplicated display tags of absPath.
func (idx *VaultIndex) NoteTags(absPath string) []string {
	return idx.Tags().NoteTags(absPath)
}

// NotesMatchingTags returns notes matching TagQuery via dense bitset ops.
func (idx *VaultIndex) NotesMatchingTags(q TagQuery) []NoteMeta {
	return idx.Tags().NotesMatchingTags(q)
}

// CoOccurringTags returns faceted drill-down counts for tags co-occurring with
// the current AND selection.
func (idx *VaultIndex) CoOccurringTags(selected []string, limit int) []TagFacet {
	return idx.Tags().CoOccurringTags(selected, limit)
}

// CoOccurringTagsFiltered returns faceted drill-down counts for tags
// co-occurring with selected while excluding notes matching any excluded tag.
func (idx *VaultIndex) CoOccurringTagsFiltered(selected, excluded []string, limit int) []TagFacet {
	return idx.Tags().CoOccurringTagsFiltered(selected, excluded, limit)
}

// UntaggedNotes returns all indexed notes without any tags.
func (idx *VaultIndex) UntaggedNotes() []NoteMeta {
	return idx.Tags().UntaggedNotes()
}

// TagCount returns the total number of distinct canonical tags in the index.
func (idx *VaultIndex) TagCount() int {
	return idx.Tags().TagCount()
}

// EvalQueryOpts configures scoped, zero-I/O, and live-context AST evaluation.
type EvalQueryOpts struct {
	VaultScope string
	OpenPaths  map[string]bool
	LoosePaths map[string]bool
	PathsOnly  bool
}

// EvalQuery evaluates a full parsed query.Query AST (And/All, Or/Any, Not,
// Group, #tag, $tag:, $in:, $title:, and full-text Term nodes) across all
// indexed vaults. When no Term is present, matching notes are sorted by
// ModTime descending so pure tag/folder queries execute instantaneously.
func (idx *VaultIndex) EvalQuery(q query.Query, limit int) []SearchHit {
	return idx.EvalQueryWithOpts(q, EvalQueryOpts{}, limit)
}

// EvalQueryInScope evaluates a parsed query.Query AST scoped to vaultScope
// (or across all indexed vaults when vaultScope is empty).
func (idx *VaultIndex) EvalQueryInScope(q query.Query, vaultScope string, limit int) []SearchHit {
	return idx.EvalQueryWithOpts(q, EvalQueryOpts{VaultScope: vaultScope}, limit)
}

// EvalQueryWithOpts evaluates a parsed query.Query AST with optional vault scope,
// open-note set ($open / -$open), loose-note set ($in:loose / -$in:loose), and
// PathsOnly mode (skipping on-disk excerpt hydration for metadata/graph queries).
func (idx *VaultIndex) EvalQueryWithOpts(q query.Query, opts EvalQueryOpts, limit int) []SearchHit {
	if idx == nil || q.Root == nil {
		return nil
	}
	snap := idx.Tags()
	if len(snap.notes) == 0 {
		return nil
	}

	scope := normalizeScope(opts.VaultScope)
	var allMask tagBitset
	if scope != "" {
		vm := snap.vaultMasks[scope]
		if vm == nil {
			return nil
		}
		allMask = vm.clone()
	} else {
		allMask = fullTagBitset(len(snap.notes))
	}

	issued := q.Issued()
	scores := map[int]float64{}
	snippets := map[int]string{}
	termCache := map[string][]SearchHit{}
	hasPositiveTerm := false

	searchTerm := func(text string) []SearchHit {
		if cached, ok := termCache[text]; ok {
			return cached
		}
		hits := idx.Search(text, scope, max(len(snap.notes), 1000))
		termCache[text] = hits
		return hits
	}

	var evalNode func(n query.Node, negated bool) (tagBitset, bool)
	evalNode = func(n query.Node, negated bool) (tagBitset, bool) {
		switch n := n.(type) {
		case nil:
			return nil, false
		case *query.Group:
			return evalNode(n.Part, negated)
		case *query.All:
			acc := allMask.clone()
			anyActive := false
			for _, part := range n.Parts {
				sub, ok := evalNode(part, negated)
				if !ok {
					continue
				}
				bitsetAnd(acc, sub)
				anyActive = true
			}
			return acc, anyActive
		case *query.Any:
			acc := newTagBitset(snap.words)
			anyActive := false
			for _, part := range n.Parts {
				sub, ok := evalNode(part, negated)
				if !ok {
					continue
				}
				bitsetOr(acc, sub)
				anyActive = true
			}
			return acc, anyActive
		case *query.Not:
			if issued[n.Span] {
				return nil, false
			}
			sub, ok := evalNode(n.Part, !negated)
			if !ok {
				return nil, false
			}
			out := allMask.clone()
			bitsetAndNot(out, sub)
			return out, true
		case *query.Filter:
			if n.Key == nil || n.HasIssue(issued) || n.Key.Setting {
				return nil, false
			}
			switch n.Key.Name {
			case "tag":
				val := strings.TrimSpace(n.Value)
				folded := query.Fold(val)
				out := allMask.clone()
				switch {
				case !n.Hash && folded == "none":
					bitsetAnd(out, snap.untagged)
				case !n.Hash && folded == "any":
					bitsetAnd(out, snap.anyTagged)
				case !n.Hash && strings.HasPrefix(val, "="):
					exactKey, ok := tags.Canon(val[1:])
					if !ok {
						return newTagBitset(snap.words), true
					}
					snap.directPosting(exactKey).andInto(out)
				default:
					tagKey, ok := tags.Canon(val)
					if !ok {
						return newTagBitset(snap.words), true
					}
					snap.subtreePosting(tagKey).andInto(out)
				}
				return out, true
			case "open":
				if opts.OpenPaths == nil {
					return nil, false
				}
				out := newTagBitset(snap.words)
				allMask.forEachSet(func(id int) {
					if opts.OpenPaths[snap.notes[id].path] {
						out.set(id)
					}
				})
				return out, true
			case "in":
				rawIn := strings.TrimSpace(n.Value)
				if opts.LoosePaths != nil && strings.EqualFold(rawIn, "loose") {
					out := newTagBitset(snap.words)
					allMask.forEachSet(func(id int) {
						if opts.LoosePaths[snap.notes[id].path] {
							out.set(id)
						}
					})
					return out, true
				}
				folder := normalizeFolderPrefix(rawIn)
				out := newTagBitset(snap.words)
				allMask.forEachSet(func(id int) {
					sn := &snap.notes[id]
					if folder == "" ||
						relInFolderScope(sn.relPath, folder) ||
						strings.EqualFold(sn.folder, folder) ||
						(sn.vaultRoot != "" && strings.EqualFold(filepath.Base(sn.vaultRoot), folder)) {
						out.set(id)
					}
				})
				return out, true
			case "title":
				needle := strings.ToLower(strings.TrimSpace(n.Value))
				out := newTagBitset(snap.words)
				if !negated && needle != "" {
					hasPositiveTerm = true
				}
				allMask.forEachSet(func(id int) {
					sn := &snap.notes[id]
					matched := strings.Contains(strings.ToLower(sn.title), needle)
					if !matched {
						for _, a := range sn.aliases {
							if strings.Contains(strings.ToLower(a), needle) {
								matched = true
								break
							}
						}
					}
					if matched {
						out.set(id)
						if !negated {
							scores[id] += 80
						}
					}
				})
				return out, true
			default:
				// Unimplemented structured filters (e.g. $heading:, $words:, etc.)
				// must not silently fall back to full-text body matching.
				return newTagBitset(snap.words), true
			}
		case *query.Term:
			if issued[n.Span] || strings.TrimSpace(n.Text) == "" {
				return nil, false
			}
			hits := searchTerm(n.Text)
			out := newTagBitset(snap.words)
			if !negated {
				hasPositiveTerm = true
			}
			for _, h := range hits {
				if id, ok := snap.noteIndex[h.Path]; ok && allMask.has(id) {
					out.set(id)
					if !negated {
						scores[id] += h.Score
						if snippets[id] == "" && h.Snippet != "" {
							snippets[id] = h.Snippet
						}
					}
				}
			}
			return out, true
		default:
			return nil, false
		}
	}

	resultMask, active := evalNode(q.Root, false)
	if !active || len(resultMask) == 0 {
		return nil
	}

	type rankedHit struct {
		hit     SearchHit
		mtimeNs int64
	}
	ranked := make([]rankedHit, 0, resultMask.count())
	resultMask.forEachSet(func(id int) {
		sn := &snap.notes[id]
		score := scores[id]
		if !hasPositiveTerm {
			score = 1.0
		}
		ranked = append(ranked, rankedHit{
			hit: SearchHit{
				Path:           sn.path,
				VaultRoot:      sn.vaultRoot,
				RelPath:        sn.relPath,
				PageKey:        sn.pageKey,
				Title:          sn.title,
				Disambiguation: sn.disambiguation,
				Snippet:        snippets[id],
				Score:          score,
			},
			mtimeNs: sn.mtimeUnixNano,
		})
	})

	slices.SortFunc(ranked, func(a, b rankedHit) int {
		if hasPositiveTerm && a.hit.Score != b.hit.Score {
			if a.hit.Score > b.hit.Score {
				return -1
			}
			return 1
		}
		if a.mtimeNs != b.mtimeNs {
			if a.mtimeNs > b.mtimeNs {
				return -1
			}
			return 1
		}
		return strings.Compare(a.hit.RelPath, b.hit.RelPath)
	})

	if limit > 0 && len(ranked) > limit {
		ranked = ranked[:limit]
	}

	out := make([]SearchHit, len(ranked))
	for i, r := range ranked {
		out[i] = r.hit
		if !opts.PathsOnly && out[i].Snippet == "" {
			out[i].Snippet = idx.NoteExcerpt(out[i].Path)
		}
	}
	return out
}
