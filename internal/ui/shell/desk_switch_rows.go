package shell

import (
	"fmt"
	"slices"
	"strings"

	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// switchRows returns the combined fast-lane + append-only content-lane rows
// for the current switcher state, caching the fast lane against query, mode,
// scope, desk layout, and library revision.
func (s *State) switchRows() []switchRow {
	sw := &s.desk.switcher
	written := strings.TrimSpace(sw.query)
	var rev uint64
	if s.Library != nil {
		rev = s.Library.Revision()
	}
	scopeID := ""
	if sw.scope != nil {
		scopeID = sw.scope.GroupID + "\x02" + sw.scope.RelPath + "\x02" + sw.scope.Display
	}
	var key strings.Builder
	key.WriteString(fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00%s", i18n.Locale(), sw.mode, scopeID, written, s.ActiveColumn))
	for _, p := range s.Open {
		key.WriteString("\x00" + p.Column + ":" + p.ID)
	}
	key.WriteString("\x01" + strings.Join(sw.closed, "\x00"))
	keyStr := key.String()

	if !sw.listed || sw.rowsFor != keyStr || sw.rowsAt != rev {
		sw.rows = s.buildSwitchFastRows(written)
		sw.rowsFor = keyStr
		sw.rowsAt = rev
		sw.listed = true
	}
	if len(sw.contentRows) == 0 || sw.mode == switchModePickFolder || written == "" || sw.contentQuery != written || sw.contentRev != rev {
		return sw.rows
	}
	seen := make(map[string]bool, len(sw.rows))
	for _, r := range sw.rows {
		if r.sheet.ID != "" {
			seen[r.sheet.ID] = true
		}
	}
	combined := make([]switchRow, 0, len(sw.rows)+len(sw.contentRows))
	combined = append(combined, sw.rows...)
	for _, cr := range sw.contentRows {
		if cr.sheet.ID != "" && seen[cr.sheet.ID] {
			continue
		}
		combined = append(combined, cr)
	}
	return combined
}

// buildSwitchFastRows builds the 0ms synchronous fast-lane rows.
func (s *State) buildSwitchFastRows(written string) []switchRow {
	sw := &s.desk.switcher
	sw.total, sw.folderTotal = 0, 0
	ql := s.quickLib()

	if sw.mode == switchModePickFolder {
		return s.buildPickFolderRows(written, ql)
	}

	openByID := make(map[string]int, len(s.Open))
	for i, p := range s.Open {
		if _, exists := openByID[p.ID]; !exists {
			openByID[p.ID] = i
		}
	}
	closedSet := make(map[string]bool, len(sw.closed))
	for _, id := range sw.closed {
		closedSet[id] = true
	}

	if ql == nil {
		return s.buildLegacySwitchRows(written)
	}

	var rows []switchRow
	listed := map[string]bool{}

	if written == "" {
		// Create mode pins the Create row at the very top.
		if sw.mode == switchModeCreate {
			target := ql.DefaultCreateTarget()
			if sw.scope != nil {
				target = *sw.scope
			}
			rows = append(rows, switchRow{
				id:           "create-empty",
				kind:         switchRowCreate,
				section:      locales.NewPageInFolder(),
				createTitle:  locales.Untitled(),
				createTarget: target,
			})
		}
		// Active folder chip: list that folder's subfolders + notes.
		if sw.scope != nil {
			folders, sheets := ql.FolderContents(*sw.scope, 16)
			sw.folderTotal = len(folders)
			for _, ft := range folders {
				ftCopy := ft
				rows = append(rows, switchRow{
					id:      "folder:" + ft.GroupID,
					kind:    switchRowFolder,
					section: listFolders(),
					folder:  &ftCopy,
					group:   GroupItem{ID: ft.GroupID, Name: ft.Name, VaultRoot: ft.VaultRoot, Count: ft.NoteCount},
				})
			}
			for _, sh := range sheets {
				if listed[sh.ID] {
					continue
				}
				listed[sh.ID] = true
				r := s.sheetSwitchRow(sh, listRecent(), "", openByID, closedSet)
				rows = append(rows, r)
			}
			return rows
		}
		// No scope: On desk (up to 5) + Recent (up to 8, Vault + SQLite + closed).
		deskCount := 0
		for i, page := range s.Open {
			if deskCount >= switchOnDeskLimit {
				break
			}
			listed[page.ID] = true
			paneID, tabIdx, tabCount := s.switchTabInfo(page.Column)
			sh := SheetItem{ID: page.ID, Title: page.Title}
			if s.Library != nil {
				if info, ok := s.Library.SheetInfo(page.ID); ok && info.Title != "" {
					sh.Title = info.Title
					sh.Words = info.Words
					sh.Updated = info.Updated
				}
			}
			rows = append(rows, switchRow{
				id:         "column:" + page.Column,
				kind:       switchRowSheet,
				section:    listOnDesk(),
				column:     page.Column,
				paneID:     paneID,
				tabIdx:     tabIdx,
				tabCount:   tabCount,
				number:     i + 1,
				sheet:      sh,
				group:      s.switchGroupOf(page.ID),
				front:      page.Column == s.ActiveColumn,
				openOnDesk: true,
			})
			deskCount++
		}
		recent := ql.RecentSheets(switchRecentLimit + len(sw.closed) + deskCount)
		added := 0
		// First include any closed-lately notes that may not be in recent yet.
		byRecent := make(map[string]SheetItem, len(recent))
		for _, sh := range recent {
			byRecent[sh.ID] = sh
		}
		for _, id := range sw.closed {
			if listed[id] || added >= switchRecentLimit {
				continue
			}
			sh, ok := byRecent[id]
			if !ok && s.Library != nil {
				if info, ok2 := s.Library.SheetInfo(id); ok2 {
					sh = SheetItem{ID: id, Title: info.Title, Words: info.Words, Updated: info.Updated}
					ok = true
				}
			}
			if !ok {
				continue
			}
			listed[id] = true
			r := s.sheetSwitchRow(sh, listRecent(), "", openByID, closedSet)
			r.closedNote = true
			rows = append(rows, r)
			added++
		}
		for _, sh := range recent {
			if added >= switchRecentLimit {
				break
			}
			if listed[sh.ID] {
				continue
			}
			listed[sh.ID] = true
			rows = append(rows, s.sheetSwitchRow(sh, listRecent(), "", openByID, closedSet))
			added++
		}
		return rows
	}

	// Non-empty query.
	if strings.HasPrefix(written, "$") {
		rows = append(rows, switchRow{
			id:          "search-field:" + written,
			kind:        switchRowSearchField,
			section:     listFound(),
			searchQuery: written,
		})
	}

	hits := ql.QuickMatch(written, sw.scope, 14)
	var matchRows []switchRow
	folderCount := 0
	for _, h := range hits {
		if h.Folder != nil {
			if folderCount >= switchFolders {
				continue
			}
			folderCount++
			ftCopy := *h.Folder
			matchRows = append(matchRows, switchRow{
				id:         "folder:" + ftCopy.GroupID,
				kind:       switchRowFolder,
				section:    listFolders(),
				folder:     &ftCopy,
				group:      GroupItem{ID: ftCopy.GroupID, Name: ftCopy.Name, VaultRoot: ftCopy.VaultRoot, Count: ftCopy.NoteCount},
				titleSpans: h.TitleSpans,
			})
			continue
		}
		if listed[h.Sheet.ID] {
			continue
		}
		listed[h.Sheet.ID] = true
		r := s.sheetSwitchRow(h.Sheet, listFound(), "", openByID, closedSet)
		r.titleSpans = h.TitleSpans
		if h.OpenOnDesk {
			r.openOnDesk = true
		}
		matchRows = append(matchRows, r)
	}
	sw.total = len(matchRows)
	sw.folderTotal = folderCount

	// Resolve creation targets (explicit path vs fuzzy candidate — never silent).
	var createRows []switchRow
	if !strings.HasPrefix(written, "$") && !strings.HasPrefix(written, "#") {
		res := ql.ResolveCreateTarget(written, sw.scope)
		if res.Existing != nil {
			matchRows = slices.DeleteFunc(matchRows, func(r switchRow) bool { return r.sheet.ID == res.Existing.ID })
			exact := s.sheetSwitchRow(*res.Existing, listFound(), "", openByID, closedSet)
			matchRows = slices.Insert(matchRows, 0, exact)
		}
		if res.Title != "" && (!res.Exists || sw.mode == switchModeCreate) {
			createRows = append(createRows, switchRow{
				id:             "create:" + res.Target.GroupID + ":" + res.Target.RelPath + ":" + res.Title,
				kind:           switchRowCreate,
				section:        locales.NewPageInFolder(),
				createTitle:    res.Title,
				createTarget:   res.Target,
				badgeNewFolder: res.NewFolder,
			})
			if res.FuzzyTarget != nil {
				createRows = append(createRows, switchRow{
					id:           "create-fuzzy:" + res.FuzzyTarget.GroupID + ":" + res.Title,
					kind:         switchRowCreate,
					section:      locales.NewPageInFolder(),
					createTitle:  res.Title,
					createTarget: *res.FuzzyTarget,
					badgeFuzzy:   true,
				})
			}
		}
	}
	sw.total = len(matchRows)

	if sw.mode == switchModeCreate || len(matchRows) == 0 {
		rows = append(rows, createRows...)
		rows = append(rows, matchRows...)
	} else {
		rows = append(rows, matchRows...)
		rows = append(rows, createRows...)
	}
	return rows
}

// buildPickFolderRows lists folders for switchModePickFolder.
func (s *State) buildPickFolderRows(written string, ql QuickLibrary) []switchRow {
	var rows []switchRow
	if ql != nil {
		folders := ql.QuickFolders(written, 24)
		sw := &s.desk.switcher
		sw.folderTotal = len(folders)
		for _, ft := range folders {
			ftCopy := ft
			rows = append(rows, switchRow{
				id:      "pick:" + ft.GroupID,
				kind:    switchRowFolder,
				section: listFolders(),
				folder:  &ftCopy,
				group:   GroupItem{ID: ft.GroupID, Name: ft.Name, VaultRoot: ft.VaultRoot, Count: ft.NoteCount},
			})
		}
		return rows
	}
	if s.Library == nil {
		return nil
	}
	low := strings.ToLower(written)
	for _, g := range s.Library.Groups("") {
		if low != "" && !strings.Contains(strings.ToLower(g.Title()), low) {
			continue
		}
		ft := FolderTarget{
			GroupID:   g.ID,
			VaultRoot: g.VaultRoot,
			Name:      g.Title(),
			Display:   g.Title(),
			NoteCount: g.Count,
		}
		rows = append(rows, switchRow{
			id:      "pick:" + g.ID,
			kind:    switchRowFolder,
			section: listFolders(),
			folder:  &ft,
			group:   g,
		})
	}
	return rows
}

// sheetSwitchRow constructs a switchRow for a sheet, enriching it with open
// desk column/tab metadata and closed-lately status.
func (s *State) sheetSwitchRow(sh SheetItem, section, line string, openByID map[string]int, closedSet map[string]bool) switchRow {
	r := switchRow{
		id:         "sheet:" + sh.ID,
		kind:       switchRowSheet,
		section:    section,
		sheet:      sh,
		group:      s.switchGroupOf(sh.ID),
		line:       line,
		closedNote: closedSet[sh.ID],
	}
	if idx, ok := openByID[sh.ID]; ok {
		page := s.Open[idx]
		paneID, tabIdx, tabCount := s.switchTabInfo(page.Column)
		r.column = page.Column
		r.paneID = paneID
		r.tabIdx = tabIdx
		r.tabCount = tabCount
		r.number = idx + 1
		r.front = page.Column == s.ActiveColumn
		r.openOnDesk = true
	}
	return r
}

func (s *State) switchGroupOf(sheetID string) GroupItem {
	if s.Library == nil || sheetID == "" {
		return GroupItem{}
	}
	gid := s.Library.SheetGroup(sheetID)
	if gid == "" {
		return GroupItem{}
	}
	g, _ := s.Library.Group(gid)
	return g
}

type switchContentResult struct {
	gen  uint64
	hits []FoundSheet
}

func sameSwitchScope(a, b *FolderTarget) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *State) updateSwitchContent(c *ui.Context) {
	sw := &s.desk.switcher
	ql, ok := s.Library.(QuickContentLibrary)
	written := strings.TrimSpace(sw.query)
	if !ok || sw.mode == switchModePickFolder || len(written) < 2 ||
		strings.HasPrefix(written, "$") || strings.HasPrefix(written, "#") {
		return
	}
	rev := s.Library.Revision()
	if sw.contentQuery != written || sw.contentRev != rev || !sameSwitchScope(sw.contentScope, sw.scope) {
		sw.invalidateContent()
		sw.contentQuery, sw.contentRev, sw.contentTyped = written, rev, c.Now()
		sw.contentScope = nil
		if sw.scope != nil {
			scope := *sw.scope
			sw.contentScope = &scope
		}
	}
	if sw.contentResult != nil {
		select {
		case result := <-sw.contentResult:
			sw.contentResult = nil
			if result.gen == sw.contentGen {
				s.publishSwitchContent(result.hits)
			}
		default:
		}
	}
	if sw.contentReady {
		return
	}
	if wait := switchContentPause - c.Now().Sub(sw.contentTyped); wait > 0 {
		c.After(wait)
		return
	}
	sw.contentReady = true
	var excluded []SheetItem
	for _, row := range s.switchRows() {
		if row.sheet.ID != "" {
			excluded = append(excluded, row.sheet)
		}
	}
	run, wake := ql.PrepareQuickContent(written, sw.contentScope, excluded, switchContentLimit)
	if run == nil {
		return
	}
	result := make(chan switchContentResult, 1)
	sw.contentResult = result
	gen := sw.contentGen
	go func() {
		result <- switchContentResult{gen: gen, hits: run()}
		if wake != nil {
			wake()
		}
	}()
}

func (s *State) publishSwitchContent(hits []FoundSheet) {
	sw := &s.desk.switcher
	openByID := make(map[string]int, len(s.Open))
	for i, p := range s.Open {
		if _, exists := openByID[p.ID]; !exists {
			openByID[p.ID] = i
		}
	}
	closed := make(map[string]bool, len(sw.closed))
	for _, id := range sw.closed {
		closed[id] = true
	}
	seen := map[string]bool{}
	for _, row := range sw.rows {
		seen[row.sheet.ID] = true
	}
	for _, hit := range hits {
		if seen[hit.ID] {
			continue
		}
		seen[hit.ID] = true
		row := s.sheetSwitchRow(hit.SheetItem, listInText(), hit.Line, openByID, closed)
		row.titleSpans = hit.TitleMatches
		sw.contentRows = append(sw.contentRows, row)
		if len(sw.contentRows) == switchContentLimit {
			break
		}
	}
}

// buildLegacySwitchRows preserves full behavior when s.Library does not
// implement QuickLibrary (e.g., pure shell unit tests with mock libraries).
func (s *State) buildLegacySwitchRows(written string) []switchRow {
	sw := &s.desk.switcher
	var rows []switchRow
	if s.Library == nil {
		for i, page := range s.Open {
			paneID, tabIdx, tabCount := s.switchTabInfo(page.Column)
			rows = append(rows, switchRow{
				id:       "column:" + page.Column,
				kind:     switchRowSheet,
				column:   page.Column,
				paneID:   paneID,
				tabIdx:   tabIdx,
				tabCount: tabCount,
				number:   i + 1,
				section:  listOnDesk(),
				sheet:    SheetItem{ID: page.ID, Title: page.Title},
				front:    page.Column == s.ActiveColumn,
			})
		}
		return rows
	}
	all := s.Library.Sheets(Place{Kind: PlaceAll})
	byID := make(map[string]SheetItem, len(all))
	for _, sh := range all {
		byID[sh.ID] = sh
	}
	listed := map[string]bool{}
	add := func(sh SheetItem, section, line string) {
		listed[sh.ID] = true
		rows = append(rows, switchRow{
			id:      "sheet:" + sh.ID,
			kind:    switchRowSheet,
			sheet:   sh,
			group:   s.switchGroupOf(sh.ID),
			section: section,
			line:    line,
		})
	}
	var found []FoundSheet
	var foundGroups []FoundGroup
	if written != "" {
		f := s.Library.Search(written)
		found, foundGroups, sw.total = f.Sheets, rankFoundGroups(f.Groups), f.Total
		sw.folderTotal = len(f.Groups)
	}
	foundID := map[string]bool{}
	for _, f := range found {
		foundID[f.ID] = true
	}
	for i, page := range s.Open {
		listed[page.ID] = true
		if written != "" && !foundID[page.ID] {
			continue
		}
		sh, ok := byID[page.ID]
		if !ok {
			sh = SheetItem{ID: page.ID, Title: page.Title}
		}
		paneID, tabIdx, tabCount := s.switchTabInfo(page.Column)
		rows = append(rows, switchRow{
			id:       "column:" + page.Column,
			kind:     switchRowSheet,
			column:   page.Column,
			paneID:   paneID,
			tabIdx:   tabIdx,
			tabCount: tabCount,
			number:   i + 1,
			sheet:    sh,
			group:    s.switchGroupOf(page.ID),
			section:  listOnDesk(),
			front:    page.Column == s.ActiveColumn,
		})
	}
	if written != "" {
		addFolders := func() {
			for i, fg := range foundGroups {
				if i >= switchFolders {
					break
				}
				rows = append(rows, switchRow{
					id:      "folder:" + fg.Group.ID,
					kind:    switchRowFolder,
					group:   fg.Group,
					section: listFolders(),
					path:    fg.Path,
				})
			}
		}
		promoteFolder := len(foundGroups) > 0 && shouldPromoteFolder(foundGroups[0], found, written)
		if promoteFolder {
			addFolders()
		}
		n := 0
		for _, f := range found {
			if !listed[f.ID] && n < switchFound {
				add(f.SheetItem, listFound(), f.Line)
				n++
			}
		}
		if !promoteFolder {
			addFolders()
		}
		return rows
	}

	left := switchSheets
	n := 0
	for _, id := range sw.closed {
		if sh, ok := byID[id]; ok && !listed[id] && n < switchClosed {
			add(sh, listClosed(), "")
			n++
		}
	}
	left -= n
	if s.ActivePage != "" {
		group := s.switchGroupOf(s.ActivePage)
		filed := s.Library.Sheets(Place{Kind: PlaceGroup, Group: s.Library.SheetGroup(s.ActivePage)})
		if at := slices.IndexFunc(filed, func(sh SheetItem) bool { return sh.ID == s.ActivePage }); at >= 0 {
			section := locales.SwitchNear()
			if group.Name != "" {
				section = locales.SwitchNearIn(group.Title())
			}
			most := min(switchNear, left)
			n = 0
			for d := 1; n < most && (at+d < len(filed) || at-d >= 0); d++ {
				for _, i := range []int{at + d, at - d} {
					if i >= 0 && i < len(filed) && !listed[filed[i].ID] && n < most {
						add(filed[i], section, "")
						n++
					}
				}
			}
			left -= n
		}
	}
	latest := slices.Clone(all)
	slices.SortStableFunc(latest, func(a, b SheetItem) int { return b.Updated.Compare(a.Updated) })
	for _, sh := range latest {
		if left == 0 {
			break
		}
		if !listed[sh.ID] {
			add(sh, listChanged(), "")
			left--
		}
	}
	return rows
}

// reconcileSwitchSelection preserves the highlighted row by stable ID across
// asynchronous content-lane appends, falling back to clamped index.
func (s *State) reconcileSwitchSelection(rows []switchRow) {
	sw := &s.desk.switcher
	if len(rows) == 0 {
		sw.at = 0
		sw.selectedID = ""
		return
	}
	if sw.selectedID != "" {
		for i, r := range rows {
			if r.id == sw.selectedID {
				sw.at = i
				return
			}
		}
	}
	sw.at = 0
	sw.selectedID = rows[sw.at].id
}
