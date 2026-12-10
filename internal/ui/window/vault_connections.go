package window

import (
	"crypto/sha256"
	"encoding/binary"
	"hash/fnv"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

func (a *AppState) backlinksDataFor(sheetID string) shell.BacklinksData {
	return a.backlinksDataForLazy(sheetID, true)
}

func (a *AppState) backlinksDataForLazy(sheetID string, includeUnlinked bool) shell.BacklinksData {
	path, ok := a.diskPathForSheetID(sheetID)
	if !ok || a.vault == nil {
		return shell.BacklinksData{}
	}
	rev := a.vaultRev()
	if !includeUnlinked && a.backlinksCache != nil && a.backlinksCacheRev == rev {
		if cached, hit := a.backlinksCache[sheetID]; hit {
			return cached
		}
	}
	incoming := a.vault.index.Backlinks(path)
	title := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if meta, ok := a.vault.index.Note(path); ok && meta.Title != "" {
		title = meta.Title
	}
	loadUnlinked := func() []shell.UnlinkedMentionItem {
		if a.vault == nil || a.vault.index == nil {
			return nil
		}
		raw := a.vault.index.UnlinkedMentions(path)
		if len(raw) == 0 {
			return nil
		}
		items := make([]shell.UnlinkedMentionItem, 0, len(raw))
		for _, u := range raw {
			items = append(items, shell.UnlinkedMentionItem{
				SourcePath:  u.SourcePath,
				SourceTitle: u.SourceTitle,
				SourceRel:   u.SourceRel,
				MatchedTerm: u.MatchedTerm,
				Line:        u.Line,
				ByteOffset:  u.ByteOffset,
				Context:     u.Context,
			})
		}
		return items
	}

	out := shell.BacklinksData{
		TargetPath:  path,
		TargetTitle: title,
		Rev:         rev,
		OnOpen: func(srcPath string, alongside bool) {
			_, _ = a.OpenDiskFile(srcPath, alongside)
		},
		OnLink: func(m shell.UnlinkedMentionItem) {
			a.linkUnlinkedMention(m, title)
		},
	}
	for _, b := range incoming {
		out.Incoming = append(out.Incoming, shell.BacklinkItem{
			SourcePath:  b.SourcePath,
			SourceTitle: b.SourceTitle,
			SourceRel:   b.SourceRel,
			Line:        b.Line,
			Context:     b.Context,
			Alias:       b.Alias,
			Heading:     b.Heading,
		})
	}
	if includeUnlinked {
		out.Unlinked = loadUnlinked()
		if len(out.Incoming) == 0 && len(out.Unlinked) == 0 {
			return shell.BacklinksData{}
		}
	} else {
		out.LoadUnlinked = loadUnlinked
		if a.backlinksCache == nil || a.backlinksCacheRev != rev || len(a.backlinksCache) >= 64 {
			a.backlinksCache = map[string]shell.BacklinksData{}
			a.backlinksCacheRev = rev
		}
		a.backlinksCache[sheetID] = out
	}
	return out
}

// linkUnlinkedMention converts one unlinked mention in source file into [[Target]].
// If the target note is open in a live session, edits are applied directly to the
// open buffer/engine (preserving unsaved edits and undo history) rather than
// overwriting from disk. Closed notes are updated atomically via SaveBytesChecked
// using UTF-8-safe rune matching that skips frontmatter, fenced code, and inline code.
func (a *AppState) linkUnlinkedMention(m shell.UnlinkedMentionItem, targetTitle string) {
	if m.SourcePath == "" || m.MatchedTerm == "" {
		return
	}
	if sess := a.diskSessionForPath(m.SourcePath); sess != nil && (sess.engine != nil || sess.sourceDirty) {
		if sess.sourceDirty {
			updated, ok := replaceUnlinkedMentionInMarkdown(sess.sourceRaw, m.MatchedTerm, targetTitle, m.Context, m.Line)
			if !ok {
				return
			}
			_ = a.syncSourceToEngine(sess, updated)
			a.bumpVaultState()
			return
		}
		if a.linkMentionInOpenEngine(sess, m, targetTitle) {
			sess.diskDirty = true
			a.markSessionDirty(sess)
			if a.vault != nil {
				a.vault.mgr.SetDirty(sess.diskPath, true)
			}
			if !sess.diskConflict {
				a.scheduleDiskAutosave()
			}
			a.bumpVaultState()
			return
		}
	}

	info, err := os.Stat(m.SourcePath)
	if err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	raw, err := os.ReadFile(m.SourcePath)
	if err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	updated, ok := replaceUnlinkedMentionInMarkdown(string(raw), m.MatchedTerm, targetTitle, m.Context, m.Line)
	if !ok {
		return
	}
	if a.vault == nil {
		return
	}
	expectedHash := sha256.Sum256(raw)
	if _, err := a.vault.mgr.SaveBytesChecked(m.SourcePath, []byte(updated), vault.SaveOptions{
		ExpectedHash:    expectedHash,
		HasExpectedHash: true,
		ExpectedModTime: info.ModTime(),
	}); err != nil {
		a.fail(locales.CouldntSaveFile(), err)
		return
	}
	_ = a.vault.index.IndexFile(m.SourcePath)
	a.bumpVaultState()
}

func (a *AppState) linkMentionInOpenEngine(sess *sheetSession, m shell.UnlinkedMentionItem, targetTitle string) bool {
	if sess == nil || sess.engine == nil {
		return false
	}
	snap := sess.engine.Snapshot()
	if snap == nil || snap.Root() == nil {
		return false
	}
	type candidate struct {
		ref      doc.SlotRef
		start    int
		end      int
		matched  string
		marks    *doc.MarkSet
		exactCtx bool
	}
	wantCtx := strings.TrimSpace(m.Context)
	var best *candidate

	var walk func(n *doc.Node)
	walk = func(n *doc.Node) {
		if n == nil {
			return
		}
		switch n.Kind() {
		case profile.Code, profile.KindFrontmatter, profile.KindRawBlock, profile.Math:
			return
		}
		for sIdx, slot := range n.Slots() {
			if !slot.IsInline() {
				for _, child := range slot.Children() {
					walk(child)
					if best != nil && best.exactCtx {
						return
					}
				}
				continue
			}
			slotText := strings.TrimSpace(n.Text())
			exactCtx := wantCtx != "" && strings.Contains(wantCtx, slotText) && slotText != "" || slotText == wantCtx
			items := slot.Content().Slice(0, slot.Len())
			offset := 0
			for _, it := range items {
				if it.Node != nil {
					offset += it.Len()
					continue
				}
				if it.Marks != nil && (it.Marks.Has(profile.MarkWikilink) || it.Marks.Has(profile.MarkLink) || it.Marks.Has(profile.CodeMark)) {
					offset += len(it.Text)
					continue
				}
				if s, e, ok := findTermInProseLine(it.Text, m.MatchedTerm); ok {
					cand := &candidate{
						ref:      doc.SlotRef{Node: n.ID(), Slot: sIdx},
						start:    offset + s,
						end:      offset + e,
						matched:  it.Text[s:e],
						marks:    it.Marks,
						exactCtx: exactCtx,
					}
					if best == nil || (cand.exactCtx && !best.exactCtx) {
						best = cand
					}
					if best.exactCtx {
						return
					}
				}
				offset += len(it.Text)
			}
		}
	}
	walk(snap.Root())
	if best == nil {
		return false
	}

	a.nextView++
	viewID := a.nextView
	sess.engine.OpenView(viewID)
	defer sess.engine.CloseView(viewID)

	now := time.Now()
	if _, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(best.ref, best.start))},
		At:     now,
	}); err != nil {
		return false
	}
	if _, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Place{Stop: doc.CaretAt(doc.At(best.ref, best.end)), Extend: true},
		At:     now,
	}); err != nil {
		return false
	}
	alias := ""
	if !strings.EqualFold(best.matched, targetTitle) {
		alias = best.matched
	}
	baseMarks := best.marks
	if baseMarks == nil {
		baseMarks = snap.Marks().Empty()
	}
	newMarks := baseMarks.With(profile.WikilinkMark(targetTitle, alias))
	slice := vocab.Slice{Inline: []doc.Item{doc.TextItem(best.matched, newMarks)}}
	pub, err := sess.engine.Do(viewID, vocab.Input{
		Intent: vocab.Paste{Slice: slice, Text: best.matched},
		At:     now,
	})
	return err == nil && pub != nil && pub.Changed
}

func replaceUnlinkedMentionInMarkdown(raw, matchedTerm, targetTitle, contextHint string, lineHint int) (string, bool) {
	lines := strings.Split(raw, "\n")
	startLine := 0
	// Skip leading YAML frontmatter block if present.
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i := 1; i < len(lines); i++ {
			t := strings.TrimSpace(lines[i])
			if t == "---" || t == "..." {
				startLine = i + 1
				break
			}
		}
	}

	type hit struct {
		lineIdx  int
		start    int
		end      int
		exactCtx bool
		dist     int
	}
	wantCtx := strings.TrimSpace(contextHint)
	var best *hit

	var fenceChar byte
	fenceLen := 0
	for i := startLine; i < len(lines); i++ {
		line := lines[i]
		trimmed := strings.TrimLeft(line, " ")
		if fenceChar != 0 {
			if len(line)-len(trimmed) <= 3 &&
				strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceLen)) &&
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
		s, e, ok := findTermInProseLine(line, matchedTerm)
		if !ok {
			continue
		}
		exactCtx := wantCtx != "" && strings.TrimSpace(line) == wantCtx
		dist := 1 << 30
		if lineHint > 0 {
			dist = (i + 1) - lineHint
			if dist < 0 {
				dist = -dist
			}
		}
		cand := &hit{lineIdx: i, start: s, end: e, exactCtx: exactCtx, dist: dist}
		if best == nil ||
			(cand.exactCtx && !best.exactCtx) ||
			(cand.exactCtx == best.exactCtx && cand.dist < best.dist) {
			best = cand
		}
	}
	if best == nil {
		return "", false
	}

	line := lines[best.lineIdx]
	matched := line[best.start:best.end]
	replacement := "[[" + targetTitle + "]]"
	if !strings.EqualFold(matched, targetTitle) {
		replacement = "[[" + targetTitle + "|" + matched + "]]"
	}
	lines[best.lineIdx] = line[:best.start] + replacement + line[best.end:]
	return strings.Join(lines, "\n"), true
}

// findTermInProseLine locates term inside line using UTF-8-safe rune matching
// (never slicing line with strings.ToLower byte offsets), skipping inline code
// spans (`...`), wikilinks ([[...]]), and Markdown links ([...](...)).
func findTermInProseLine(line, term string) (int, int, bool) {
	termRunes := []rune(term)
	if len(termRunes) == 0 || line == "" {
		return 0, 0, false
	}
	masked := proseMaskBytes(line)
	type runePos struct {
		r      rune
		start  int
		end    int
		masked bool
	}
	runes := make([]runePos, 0, utf8.RuneCountInString(line))
	for i := 0; i < len(line); {
		r, size := utf8.DecodeRuneInString(line[i:])
		isMasked := false
		for b := i; b < i+size && b < len(masked); b++ {
			if masked[b] {
				isMasked = true
				break
			}
		}
		runes = append(runes, runePos{r: r, start: i, end: i + size, masked: isMasked})
		i += size
	}
	n := len(termRunes)
	if len(runes) < n {
		return 0, 0, false
	}
	needLeftBound := isASCIIWordRune(termRunes[0])
	needRightBound := isASCIIWordRune(termRunes[n-1])

	for i := 0; i <= len(runes)-n; i++ {
		blocked := false
		for j := 0; j < n; j++ {
			if runes[i+j].masked {
				blocked = true
				break
			}
		}
		if blocked {
			continue
		}
		startByte := runes[i].start
		endByte := runes[i+n-1].end
		if !strings.EqualFold(line[startByte:endByte], term) {
			continue
		}
		if needLeftBound && i > 0 && isMentionWordRune(runes[i-1].r) {
			continue
		}
		if needRightBound && i+n < len(runes) && isMentionWordRune(runes[i+n].r) {
			continue
		}
		return startByte, endByte, true
	}
	return 0, 0, false
}

func proseMaskBytes(line string) []bool {
	masked := make([]bool, len(line))
	// Mask inline code spans (`...`, ``...``, etc.).
	for i := 0; i < len(line); {
		if line[i] != '`' {
			i++
			continue
		}
		ticks := 0
		for i+ticks < len(line) && line[i+ticks] == '`' {
			ticks++
		}
		closeIdx := -1
		for j := i + ticks; j < len(line); {
			if line[j] != '`' {
				j++
				continue
			}
			c := 0
			for j+c < len(line) && line[j+c] == '`' {
				c++
			}
			if c == ticks {
				closeIdx = j + c
				break
			}
			j += c
		}
		if closeIdx > 0 {
			for k := i; k < closeIdx; k++ {
				masked[k] = true
			}
			i = closeIdx
		} else {
			i += ticks
		}
	}
	// Mask [[wikilinks]] and [links](url).
	for i := 0; i < len(line); i++ {
		if masked[i] {
			continue
		}
		if i+1 < len(line) && line[i] == '[' && line[i+1] == '[' {
			if end := strings.Index(line[i+2:], "]]"); end >= 0 {
				closeEnd := i + 2 + end + 2
				for k := i; k < closeEnd; k++ {
					masked[k] = true
				}
				i = closeEnd - 1
				continue
			}
		}
		if line[i] == '[' {
			if mid := strings.Index(line[i+1:], "]("); mid >= 0 {
				if end := strings.IndexByte(line[i+1+mid+2:], ')'); end >= 0 {
					closeEnd := i + 1 + mid + 2 + end + 1
					for k := i; k < closeEnd; k++ {
						masked[k] = true
					}
					i = closeEnd - 1
				}
			}
		}
	}
	return masked
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func isMentionWordRune(r rune) bool {
	return isASCIIWordRune(r) || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func formatTagQueryToken(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	neg := false
	if rest, ok := strings.CutPrefix(s, "-"); ok {
		neg = true
		s = strings.TrimSpace(rest)
	}
	if strings.EqualFold(s, "$tag:none") {
		if neg {
			return "-$tag:none", true
		}
		return "$tag:none", true
	}
	if strings.EqualFold(s, "$tag:any") {
		if neg {
			return "-$tag:any", true
		}
		return "$tag:any", true
	}
	if rest, ok := strings.CutPrefix(strings.ToLower(s), "$tag:"); ok && rest != "" {
		origRest := s[len("$tag:"):]
		if strings.HasPrefix(origRest, "=") {
			if k, ok := tags.Canon(origRest[1:]); ok {
				if neg {
					return "-$tag:=" + k, true
				}
				return "$tag:=" + k, true
			}
			return "", false
		}
		s = origRest
	}
	key, ok := tags.Canon(s)
	if !ok {
		return "", false
	}
	// Frontmatter-only tags (all-digit like 2024, hex like ff00aa, leading '-',
	// or reserved literals) must use explicit $tag: syntax so the query parser
	// never treats them as plain text or negation.
	useExplicit := key == "none" || key == "any" || strings.HasPrefix(key, "-")
	if !useExplicit {
		if _, inlineOK := tags.CanonInline(key); !inlineOK {
			useExplicit = true
		}
	}
	if useExplicit {
		if neg {
			return "-$tag:" + key, true
		}
		return "$tag:" + key, true
	}
	if neg {
		return "-#" + key, true
	}
	return "#" + key, true
}

func queryContainsTagToken(curQuery, token string) bool {
	wantConds := query.Conditions(query.Parse(token))
	if len(wantConds) != 1 {
		return false
	}
	want := wantConds[0]
	wantVal := query.Fold(want.Value)
	if k, ok := tags.Canon(want.Value); ok {
		wantVal = k
	}
	for _, c := range query.Conditions(query.Parse(curQuery)) {
		if c.Key == nil || want.Key == nil || c.Key.Name != want.Key.Name || c.Not != want.Not {
			continue
		}
		gotVal := query.Fold(c.Value)
		if k, ok := tags.Canon(c.Value); ok {
			gotVal = k
		}
		if gotVal == wantVal {
			return true
		}
	}
	return false
}

// followTagClick normalizes tag and opens/filters the Field view with that tag
// (replacing the query when addToQuery is false, or appending without
// duplicates when addToQuery is true).
func (a *AppState) followTagClick(tag string, addToQuery bool) {
	if a == nil || a.Shell == nil {
		return
	}
	token, ok := formatTagQueryToken(tag)
	if !ok {
		return
	}
	next := token
	if addToQuery {
		if cur := strings.TrimSpace(a.Shell.FieldQuery()); cur != "" {
			if queryContainsTagToken(cur, token) {
				next = cur
			} else {
				next = query.And(cur, token)
			}
		}
	}
	if a.Shell.GraphShown() {
		a.Shell.CloseGraph()
	}
	if a.Shell.InfoShown() {
		a.Shell.ToggleInfo()
	}
	a.Shell.SetFieldQuery(next)
	a.Shell.ShowField()
	a.ensureMainWindowVisible()
	a.redraw()
}

func (a *AppState) constellationGraphRev() uint64 {
	if a == nil {
		return 0
	}
	rev := a.vaultRev()
	activePath, _ := a.activeDiskPath()
	h := fnv.New64a()
	var buf [8]byte
	binary.LittleEndian.PutUint64(buf[:], rev)
	_, _ = h.Write(buf[:])
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(activePath))
	return h.Sum64()
}

func (a *AppState) constellationGraphDataFor(q shell.GraphQuery) shell.GraphData {
	scope := strings.ToLower(strings.TrimSpace(q.Scope))
	if scope == "" {
		scope = "global"
	}
	if a == nil || a.vault == nil || a.vault.index == nil {
		return shell.GraphData{
			Rev:   a.constellationGraphRev(),
			Scope: scope,
			Depth: q.Depth,
		}
	}
	activePath := strings.TrimSpace(q.ActiveID)
	if activePath != "" {
		if p, ok := a.diskPathForSheetID(activePath); ok {
			activePath = p
		}
	}
	if activePath == "" {
		activePath, _ = a.activeDiskPath()
	}

	var g vault.Graph
	depth := q.Depth
	if scope == "local" {
		if depth < 1 {
			depth = 1
		}
		if activePath != "" {
			g = a.vault.index.LocalGraphWithQuery(activePath, depth, vault.GraphOptions{
				ActivePath:     activePath,
				ShowTags:       q.ShowTags,
				ShowOrphans:    q.ShowOrphans,
				ShowUnresolved: q.ShowUnresolved,
				Query:          q.Filter,
			})
		}
	} else {
		g = a.vault.index.BuildGraphWithOptions(vault.GraphOptions{
			ActivePath:     activePath,
			ShowTags:       q.ShowTags,
			ShowOrphans:    q.ShowOrphans,
			ShowUnresolved: q.ShowUnresolved,
			Query:          q.Filter,
		})
	}
	out := a.convertGraph(g, activePath)
	out.Rev = a.constellationGraphRev()
	out.Scope = scope
	out.Depth = depth
	return out
}

func (a *AppState) constellationGraphData() shell.GraphData {
	return a.constellationGraphDataFor(shell.GraphQuery{
		Scope:          "global",
		ShowTags:       true,
		ShowOrphans:    true,
		ShowUnresolved: true,
	})
}

func (a *AppState) convertGraph(g vault.Graph, activePath string) shell.GraphData {
	out := shell.GraphData{
		ActiveID: activePath,
		Rev:      a.constellationGraphRev(),
		Nodes:    make([]shell.GraphNode, 0, len(g.Nodes)),
		Edges:    make([]shell.GraphEdge, 0, len(g.Edges)),
	}
	for _, n := range g.Nodes {
		kind := shell.GraphNodeNote
		switch n.Kind {
		case "tag":
			kind = shell.GraphNodeTag
		case "unresolved":
			kind = shell.GraphNodeUnresolved
		default:
			if n.Unresolved {
				kind = shell.GraphNodeUnresolved
			}
		}
		folder := n.Folder
		if n.RelPath != "" {
			if dir := filepath.ToSlash(filepath.Dir(filepath.FromSlash(n.RelPath))); dir != "." && dir != "" {
				folder = dir
			}
		}
		out.Nodes = append(out.Nodes, shell.GraphNode{
			ID:         n.ID,
			Path:       n.Path,
			Title:      n.Title,
			Folder:     folder,
			RelPath:    n.RelPath,
			VaultRoot:  n.VaultRoot,
			Kind:       kind,
			Tags:       slices.Clone(n.Tags),
			PrimaryTag: n.PrimaryTag,
			Unresolved: n.Unresolved || kind == shell.GraphNodeUnresolved,
			Degree:     n.Degree,
			InDegree:   n.InDegree,
			OutDegree:  n.OutDegree,
			Orphan:     n.Orphan,
			Active:     n.Active || (activePath != "" && n.Path == activePath),
		})
	}
	for _, e := range g.Edges {
		kind := shell.GraphEdgeLink
		switch e.Kind {
		case "membership":
			kind = shell.GraphEdgeMembership
		case "tag_parent":
			kind = shell.GraphEdgeTagParent
		}
		out.Edges = append(out.Edges, shell.GraphEdge{
			Source: e.Source,
			Target: e.Target,
			Kind:   kind,
			Weight: e.Weight,
		})
	}
	return out
}
