package window

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/policies/statistics"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

func vaultGroupID(root string) string { return vaultGroupPrefix + root }

func vaultFolderID(root, folder string) string {
	return vaultFolderGroupPrefix + root + "::" + folder
}

func parseVaultFolderID(id string) (root, folder string, ok bool) {
	rest, ok := strings.CutPrefix(id, vaultFolderGroupPrefix)
	if !ok {
		return "", "", false
	}
	root, folder, ok = strings.Cut(rest, "::")
	return root, folder, ok && root != "" && folder != ""
}

func (a *AppState) diskSheetID(absPath string) string {
	if s := a.diskSessionForPath(absPath); s != nil {
		return sheetName(s.page)
	}
	if a.vault != nil {
		return a.vault.mgr.StableID(absPath)
	}
	return ""
}

func (a *AppState) diskPathForSheetID(id string) (string, bool) {
	if s, ok := a.sessionOf(id); ok && a.isDiskSession(s) {
		return s.diskPath, true
	}
	if strings.HasPrefix(id, diskSheetPrefix) && a.vault != nil {
		return a.vault.mgr.PathForID(id)
	}
	return "", false
}

// vaultGroups returns Field groups for mounted Vaults (at top level), their
// top-level subfolders (inside a Vault), and the Loose group (when loose .md
// files are open).
func (a *AppState) vaultGroups(parent string) []shell.GroupItem {
	if a.vault == nil {
		return nil
	}
	if parent == "" {
		var out []shell.GroupItem
		for _, v := range a.vault.mgr.Vaults() {
			notes := a.vault.index.Notes(v.Root)
			subfolders := a.vault.index.SubfolderGroups(v.Root)
			hasSub := false
			for _, fg := range subfolders {
				if fg.Name != "" {
					hasSub = true
					break
				}
			}
			out = append(out, shell.GroupItem{
				ID:        vaultGroupID(v.Root),
				Name:      v.Name,
				Count:     len(notes),
				HasGroups: hasSub,
				VaultRoot: v.Root,
			})
		}
		if loose := a.vault.mgr.LooseFiles(); len(loose) > 0 {
			out = append(out, shell.GroupItem{
				ID:    looseGroupID,
				Name:  locales.VaultLooseGroup(),
				Count: len(loose),
				Loose: true,
			})
		}
		return out
	}
	if root, ok := strings.CutPrefix(parent, vaultGroupPrefix); ok {
		var out []shell.GroupItem
		for _, fg := range a.vault.index.SubfolderGroups(root) {
			if fg.Name == "" {
				continue
			}
			out = append(out, shell.GroupItem{
				ID:        vaultFolderID(root, fg.Name),
				Name:      fg.Name,
				Count:     len(fg.Notes),
				VaultRoot: root,
			})
		}
		return out
	}
	return nil
}

func (a *AppState) vaultGroup(id string) (shell.GroupItem, bool) {
	if a.vault == nil {
		return shell.GroupItem{}, false
	}
	if id == looseGroupID {
		loose := a.vault.mgr.LooseFiles()
		if len(loose) == 0 {
			return shell.GroupItem{}, false
		}
		return shell.GroupItem{ID: looseGroupID, Name: locales.VaultLooseGroup(), Count: len(loose), Loose: true}, true
	}
	if root, ok := strings.CutPrefix(id, vaultGroupPrefix); ok {
		for _, g := range a.vaultGroups("") {
			if g.ID == vaultGroupID(root) {
				return g, true
			}
		}
		return shell.GroupItem{}, false
	}
	if root, folder, ok := parseVaultFolderID(id); ok {
		for _, g := range a.vaultGroups(vaultGroupID(root)) {
			if g.ID == vaultFolderID(root, folder) {
				return g, true
			}
		}
	}
	return shell.GroupItem{}, false
}

func (a *AppState) vaultNoteToSheetItem(n vault.NoteMeta, loose bool) shell.SheetItem {
	title := n.Title
	if title == "" {
		title = strings.TrimSuffix(filepath.Base(n.Path), filepath.Ext(n.Path))
	}
	return shell.SheetItem{
		ID:             a.diskSheetID(n.Path),
		Title:          title,
		Excerpt:        n.Excerpt,
		Created:        n.Mtime,
		Updated:        n.Mtime,
		Words:          n.WordCount,
		Tags:           n.Tags,
		Disambiguation: n.DisambiguationLabel(),
		Breadcrumb:     n.Breadcrumb,
		Loose:          loose,
		DiskPath:       n.Path,
	}
}

func (a *AppState) vaultSheetsForGroup(groupID string) ([]shell.SheetItem, bool) {
	if a.vault == nil {
		return nil, false
	}
	if groupID == looseGroupID {
		loose := a.vault.mgr.LooseFiles()
		items := make([]shell.SheetItem, 0, len(loose))
		for _, lf := range loose {
			if meta, ok := a.vault.index.Note(lf.Path); ok {
				items = append(items, a.vaultNoteToSheetItem(meta, true))
			} else {
				items = append(items, shell.SheetItem{
					ID:       a.diskSheetID(lf.Path),
					Title:    lf.Name,
					Created:  lf.OpenedAt,
					Updated:  lf.OpenedAt,
					Loose:    true,
					DiskPath: lf.Path,
				})
			}
		}
		return items, true
	}
	if root, ok := strings.CutPrefix(groupID, vaultGroupPrefix); ok {
		notes := a.vault.index.Notes(root)
		items := make([]shell.SheetItem, 0, len(notes))
		for _, n := range notes {
			// Root notes directly inside the vault (or all notes when no subfolders).
			if n.Folder == "" {
				items = append(items, a.vaultNoteToSheetItem(n, false))
			}
		}
		return items, true
	}
	if root, folder, ok := parseVaultFolderID(groupID); ok {
		notes := a.vault.index.Notes(root)
		items := make([]shell.SheetItem, 0)
		for _, n := range notes {
			if n.Folder == folder {
				items = append(items, a.vaultNoteToSheetItem(n, false))
			}
		}
		return items, true
	}
	return nil, false
}

func (a *AppState) vaultSheetGroup(id string) (string, bool) {
	path, ok := a.diskPathForSheetID(id)
	if !ok || a.vault == nil {
		return "", false
	}
	if v, inVault := a.vault.mgr.VaultForPath(path); inVault {
		if meta, ok := a.vault.index.Note(path); ok && meta.Folder != "" {
			return vaultFolderID(v.Root, meta.Folder), true
		}
		return vaultGroupID(v.Root), true
	}
	return looseGroupID, true
}

// mergeVaultSearch runs Rust-accelerated VaultIndex.Search (honoring any $in
// Vault scope in the query) and merges hits into the Field's search results.
func (a *AppState) mergeVaultSearch(rawQuery string, base shell.Found) shell.Found {
	if a.vault == nil || a.vault.index == nil {
		return base
	}
	q := query.Parse(rawQuery)
	// Extract plain search terms and any $in vault scope.
	var terms []string
	query.Walk(q.Root, func(n query.Node) {
		if t, ok := n.(*query.Term); ok && t.Text != "" {
			terms = append(terms, t.Text)
		}
	})
	vaultScope := ""
	looseOnly := false
	inNonVaultGroup := false
	for _, cond := range query.Conditions(q) {
		if cond.Key.Name == "trash" {
			return base
		}
		if cond.Key.Name == "in" && !cond.Not {
			matchedVault := false
			for _, v := range a.vault.mgr.Vaults() {
				if strings.EqualFold(v.Name, cond.Value) {
					vaultScope = v.Root
					matchedVault = true
					break
				}
			}
			if !matchedVault {
				if strings.EqualFold(cond.Value, locales.VaultLooseGroup()) || strings.EqualFold(cond.Value, "loose") {
					looseOnly = true
				} else {
					inNonVaultGroup = true
				}
			}
		}
	}
	if inNonVaultGroup {
		return base
	}
	needle := strings.TrimSpace(strings.Join(terms, " "))
	if needle == "" {
		return base
	}
	hits := a.vault.index.Search(needle, vaultScope, 50)
	if len(hits) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base.Sheets))
	for _, s := range base.Sheets {
		seen[s.ID] = true
	}
	for _, h := range hits {
		if looseOnly && h.VaultRoot != "" {
			continue
		}
		id := a.diskSheetID(h.Path)
		if seen[id] {
			continue
		}
		seen[id] = true
		loose := h.VaultRoot == ""
		item := shell.SheetItem{
			ID:             id,
			Title:          h.Title,
			Excerpt:        h.Snippet,
			Disambiguation: formatDisambig(h.Disambiguation),
			Loose:          loose,
			DiskPath:       h.Path,
		}
		if meta, ok := a.vault.index.Note(h.Path); ok {
			item = a.vaultNoteToSheetItem(meta, loose)
		}
		base.Sheets = append(base.Sheets, shell.FoundSheet{
			SheetItem: item,
			Score:     h.Score,
			Line:      h.Snippet,
		})
		base.Total++
	}
	return base
}

func formatDisambig(s string) string {
	if s == "" {
		return ""
	}
	return "· " + s
}

func (a *AppState) vaultSheetInfo(id string) (shell.SheetInfo, bool) {
	path, ok := a.diskPathForSheetID(id)
	if !ok || a.vault == nil {
		return shell.SheetInfo{}, false
	}
	meta, hasMeta := a.vault.index.Note(path)
	loose := true
	vaultName := locales.VaultLooseGroup()
	if v, inVault := a.vault.mgr.VaultForPath(path); inVault {
		loose = false
		vaultName = v.Name
	}
	var item shell.SheetItem
	if hasMeta {
		item = a.vaultNoteToSheetItem(meta, loose)
	} else {
		item = shell.SheetItem{
			ID:       a.diskSheetID(path),
			Title:    strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)),
			Loose:    loose,
			DiskPath: path,
		}
	}
	place := vaultName
	if hasMeta && meta.Breadcrumb != "" {
		place = vaultName + " / " + meta.Breadcrumb
	}
	backlinks := a.vault.index.Backlinks(path)
	local := a.convertGraph(a.vault.index.LocalGraph(path, 1), path)
	info := shell.SheetInfo{
		SheetItem:     item,
		Place:         place,
		VaultName:     vaultName,
		PropertyCount: len(meta.Properties),
		BacklinkCount: len(backlinks),
		LocalGraph:    local,
	}
	if sess, ok := a.sessionOf(id); ok {
		info.Viewed = sess.viewed
		if snap := sess.text(); snap != nil {
			counts := statistics.CountsOf(snap.Root())
			info.Words, info.Characters, info.CJK = counts.Words, counts.Characters, counts.CJK
		}
	}
	return info, true
}

func (a *AppState) diskBannerFor(sheetID string) shell.DiskBanner {
	sess, ok := a.sessionOf(sheetID)
	if !ok || !a.isDiskSession(sess) {
		return shell.DiskBanner{}
	}
	return shell.DiskBanner{
		Conflict: sess.diskConflict,
		Missing:  sess.diskMissing,
		OnReload: func() {
			if err := a.ReloadDiskSession(sess); err != nil {
				a.fail(locales.CouldntReloadFile(), err)
			}
		},
		OnKeepMine: func() {
			if err := a.KeepDiskSession(sess); err != nil {
				a.fail(locales.CouldntSaveFile(), err)
			}
		},
	}
}

func (a *AppState) backlinksDataFor(sheetID string) shell.BacklinksData {
	return a.backlinksDataForLazy(sheetID, true)
}

func (a *AppState) backlinksDataForLazy(sheetID string, includeUnlinked bool) shell.BacklinksData {
	path, ok := a.diskPathForSheetID(sheetID)
	if !ok || a.vault == nil {
		return shell.BacklinksData{}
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
		Rev:         a.vaultRev(),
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

func (a *AppState) constellationGraphData() shell.GraphData {
	if a.vault == nil {
		return shell.GraphData{}
	}
	activePath, _ := a.activeDiskPath()
	return a.convertGraph(a.vault.index.BuildGraph(""), activePath)
}

func (a *AppState) convertGraph(g vault.Graph, activePath string) shell.GraphData {
	out := shell.GraphData{
		ActiveID: activePath,
		Rev:      a.vaultRev(),
		Nodes:    make([]shell.GraphNode, 0, len(g.Nodes)),
		Edges:    make([]shell.GraphEdge, 0, len(g.Edges)),
	}
	for _, n := range g.Nodes {
		out.Nodes = append(out.Nodes, shell.GraphNode{
			ID:         n.ID,
			Path:       n.Path,
			Title:      n.Title,
			Folder:     n.Folder,
			Unresolved: n.Unresolved,
			Degree:     n.Degree,
			Active:     activePath != "" && n.Path == activePath,
		})
	}
	for _, e := range g.Edges {
		out.Edges = append(out.Edges, shell.GraphEdge{
			Source: e.Source,
			Target: e.Target,
			Weight: e.Weight,
		})
	}
	return out
}
