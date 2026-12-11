package window

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

// The app is the sidebar's library: it files the workspace's pages, which
// the library calls sheets, by their notebook keys, and names them to the
// shell by their page identities.

// recent is how far back Recent looks.
const recent = 7 * 24 * time.Hour

// sheetName is how the shell names a page, and pageOf the page it names.
func sheetName(id workspace.PageID) string { return strconv.Itoa(int(id)) }

func pageOf(name string) (workspace.PageID, bool) {
	id, err := strconv.Atoi(name)
	return workspace.PageID(id), err == nil
}

// columnName names an open column to the shell, as sheetName names its
// sheet; columnOf reads it back.
func columnName(id workspace.ColumnID) string { return "c" + strconv.Itoa(int(id)) }

func columnOf(name string) (workspace.ColumnID, bool) {
	digits, ok := strings.CutPrefix(name, "c")
	id, err := strconv.Atoi(digits)
	return workspace.ColumnID(id), ok && err == nil
}

func groupName(id library.GroupID) string {
	if id == 0 {
		return ""
	}
	return strconv.FormatInt(int64(id), 10)
}

func groupOf(name string) library.GroupID {
	id, _ := strconv.ParseInt(name, 10, 64)
	return library.GroupID(id)
}

// sessionOf is the session a shell's sheet name names.
func (a *AppState) sessionOf(name string) (*sheetSession, bool) {
	id, ok := pageOf(name)
	if !ok {
		return nil, false
	}
	session, ok := a.sessions[id]
	return session, ok
}

// sessionFor is the session of a sheet.
func (a *AppState) sessionFor(sheet library.SheetID) (*sheetSession, bool) {
	for _, session := range a.sessions {
		if library.SheetID(session.key) == sheet {
			return session, true
		}
	}
	return nil, false
}

// putSession and dropSession add and remove a session.
// putSession keeps a page's session, its tasks counted in the library.
func (a *AppState) putSession(id workspace.PageID, session *sheetSession) {
	a.sessions[id] = session
	a.sessionsRev++
	if a.isDiskSession(session) {
		if a.diskSessions == nil {
			a.diskSessions = map[string]*sheetSession{}
		}
		if session.diskPath != "" {
			key := canonicalDiskKey(session.diskPath)
			session.diskCanonicalPath = key
			a.diskSessions[key] = session
		}
		return
	}
	if !session.saved {
		a.markSessionDirty(session)
	}
	a.library.SetTasks(library.SheetID(session.key), session.summary.Tasks)
}

func (a *AppState) trackOpenSession(session *sheetSession) {
	if session == nil {
		return
	}
	if a.openSessions == nil {
		a.openSessions = map[workspace.PageID]*sheetSession{}
	}
	a.openSessions[session.page] = session
}

func (a *AppState) markSessionDirty(session *sheetSession) {
	if session == nil {
		return
	}
	if a.dirtySessions == nil {
		a.dirtySessions = map[workspace.PageID]*sheetSession{}
	}
	a.dirtySessions[session.page] = session
}

func (a *AppState) dropSession(id workspace.PageID) {
	a.retireFloatingPage(id)
	if session, ok := a.sessions[id]; ok {
		if a.isDiskSession(session) {
			if session.diskCanonicalPath != "" {
				delete(a.diskSessions, session.diskCanonicalPath)
			}
			delete(a.diskSessions, session.diskPath)
		} else {
			a.library.SetTasks(library.SheetID(session.key), library.Tasks{})
		}
	}
	delete(a.sessions, id)
	delete(a.openSessions, id)
	delete(a.dirtySessions, id)
	a.sessionsRev++
}

type notebookTagCount struct {
	key, name string
	count     int
}

// projections are the shell's views of the library as they stand: each
// built once while the library, the sessions and the minute are those it
// was built at, and read, never changed, by the shell.
type projections struct {
	library      *library.Library
	rev          uint64
	minute       time.Time
	session      uint64
	bySheet      map[library.SheetID]*sheetSession
	sheets       map[shell.Place][]shell.SheetItem
	tags         []notebookTagCount
	tagNames     []string
	tagsVaultRev uint64
	tagsReady    bool
}

// projections are the views of the library as it stands now.
func (a *AppState) projections() *projections {
	minute := time.Now().Truncate(time.Minute)
	p := a.projected
	if p == nil || p.library != a.library || p.rev != a.library.Revision() || p.session != a.sessionsRev || !p.minute.Equal(minute) {
		p = &projections{library: a.library, rev: a.library.Revision(), minute: minute, session: a.sessionsRev,
			sheets: map[shell.Place][]shell.SheetItem{}}
		a.projected = p
	}
	return p
}

// sessionsBySheet indexes the sessions by sheet, kept while they stand.
func (a *AppState) sessionsBySheet() map[library.SheetID]*sheetSession {
	p := a.projections()
	if p.bySheet == nil {
		p.bySheet = make(map[library.SheetID]*sheetSession, len(a.sessions))
		for _, session := range a.sessions {
			p.bySheet[library.SheetID(session.key)] = session
		}
	}
	return p.bySheet
}

// fileUnfiled puts every page the library does not file yet in the Inbox,
// so each page is always somewhere. Disk-backed notes live in Vault/Loose
// groups and are never filed into Incipit's SQLite Inbox.
func (a *AppState) fileUnfiled() {
	changed := false
	check := func(session *sheetSession) {
		if a.isDiskSession(session) {
			return
		}
		if _, ok := a.library.Sheet(library.SheetID(session.key)); !ok {
			_ = a.library.AddSheet(library.SheetID(session.key), library.Inbox, time.Now())
			changed = true
		}
	}
	for _, session := range a.dirtySessions {
		check(session)
	}
	for _, session := range a.openSessions {
		check(session)
	}
	if changed {
		a.libraryChanged()
	}
}

// libraryChanged saves the library's filing and shows the change.
func (a *AppState) libraryChanged() {
	if a.notebook != nil && !a.notebook.closed {
		a.notebook.saver.Library(a.library.Records())
	}
	if a.Shell != nil {
		a.Shell.ReconcileLibrary()
		a.refreshShell()
	}
}

func (a *AppState) groupItem(group library.Group) shell.GroupItem {
	item := shell.GroupItem{
		ID:        groupName(group.ID),
		Name:      group.Name,
		Count:     a.library.Count(group.ID),
		HasGroups: len(a.library.Groups(group.ID)) > 0,
		Inbox:     group.ID == library.Inbox,
		Icon:      group.Icon,
		Color:     int(group.Color),
		Query:     group.Query,
		Pinned:    group.Pinned,
		Listed:    group.Listed,
		Tasks:     shellTasks(a.library.GroupTasks(group.ID)),
	}
	// A smart folder counts what its query finds; out of the trash, as
	// what it finds is gone with it.
	if group.Smart() && !a.library.GroupInTrash(group.ID) {
		found := a.smartItems(group.Query)
		item.Count = len(found)
		for _, sheet := range found {
			item.Tasks.Open += sheet.Tasks.Open
			item.Tasks.Done += sheet.Tasks.Done
		}
	}
	return item
}

// smartQuery is the query of the smart folder a place shows, if it shows
// one.
func (a *AppState) smartQuery(place shell.Place) (string, bool) {
	if place.Kind != shell.PlaceGroup {
		return "", false
	}
	group, ok := a.library.Group(groupOf(place.Group))
	if !ok || !group.Smart() || a.library.GroupInTrash(group.ID) {
		return "", false
	}
	return group.Query, true
}

func (a *AppState) sheetItems(sheets []library.Sheet) []shell.SheetItem {
	return sheetItemsWithSessions(sheets, a.sessionsBySheet())
}

func sheetItemsWithSessions(sheets []library.Sheet, sessions map[library.SheetID]*sheetSession) []shell.SheetItem {
	items := make([]shell.SheetItem, 0, len(sheets))
	for _, sheet := range sheets {
		session, ok := sessions[sheet.ID]
		if !ok {
			continue
		}
		title := strings.TrimSpace(session.Title())
		if title == "" {
			title = locales.Untitled()
		}
		items = append(items, shell.SheetItem{
			ID:      sheetName(session.page),
			Title:   title,
			Excerpt: session.summary.Excerpt,
			Words:   session.summary.Words,
			Tags:    tagNames(session.summary.Tags),
			Created: sheet.Created,
			Updated: sheet.Updated,
			Pinned:  sheet.Pinned,
			Tasks:   shellTasks(session.summary.Tasks),
			Picture: session.summary.Picture,
		})
	}
	return items
}

// shellTasks are tasks as the shell counts them.
func shellTasks(t library.Tasks) shell.Tasks { return shell.Tasks{Open: t.Open, Done: t.Done} }

// tagNames are a summary's tags' names, in its order.
func tagNames(tags []storage.Tag) []string {
	names := make([]string, len(tags))
	for i, tag := range tags {
		names[i] = tag.Name
	}
	return names
}

// mergedTagCounts builds (and caches by library/session/vault revision) the
// combined SQLite + Vault canonical tag counts sorted by count desc then key asc.
func (a *AppState) mergedTagCounts() ([]notebookTagCount, []string) {
	p := a.projections()
	vRev := a.vaultRev()
	if p.tagsReady && p.tagsVaultRev == vRev {
		return p.tags, p.tagNames
	}
	counts := map[string]*notebookTagCount{}
	for _, id := range slices.Sorted(maps.Keys(a.sessions)) {
		session := a.sessions[id]
		if sheet, ok := a.library.Sheet(library.SheetID(session.key)); !ok || !sheet.Trashed.IsZero() {
			continue
		}
		for _, tag := range session.summary.Tags {
			key := profile.TagKey(tag.Name)
			if key == "" {
				continue
			}
			c, ok := counts[key]
			if !ok {
				c = &notebookTagCount{key: key, name: tag.Name}
				counts[key] = c
			}
			c.count += tag.Count
		}
	}
	if a.vault != nil && a.vault.index != nil {
		for _, ts := range a.vault.index.TagList(vault.TagListOpts{}) {
			key := ts.Key
			if key == "" {
				continue
			}
			label := ts.Label
			if label == "" {
				label = key
			}
			c, ok := counts[key]
			if !ok {
				c = &notebookTagCount{key: key, name: label}
				counts[key] = c
			}
			c.count += ts.Total
		}
	}
	ranked := make([]notebookTagCount, 0, len(counts))
	for _, c := range counts {
		if c.count > 0 {
			ranked = append(ranked, *c)
		}
	}
	slices.SortFunc(ranked, func(x, y notebookTagCount) int {
		return cmp.Or(cmp.Compare(y.count, x.count), cmp.Compare(x.key, y.key))
	})
	names := make([]string, len(ranked))
	for i, c := range ranked {
		names[i] = c.name
	}
	p.tags = ranked
	p.tagNames = names
	p.tagsVaultRev = vRev
	p.tagsReady = true
	return ranked, names
}

// notebookTags are the tags written on the sheets out of the trash and across
// mounted local vaults, most written first and alike in A–Z order, each as the
// earliest page or vault label writes it; writer is writing one at its caret,
// which is not counted, so a tag only being written is no tag yet. The order is
// the same each time it is asked, so the ribbons offering them stand still
// while nothing changes.
func (a *AppState) notebookTags(writer *sheetSession, writing string) []string {
	ranked, names := a.mergedTagCounts()
	if writer == nil || writing == "" {
		return slices.Clone(names)
	}
	wKey := profile.TagKey(writing)
	decrement := false
	if slices.ContainsFunc(writer.summary.Tags, func(t storage.Tag) bool {
		return profile.TagKey(t.Name) == wKey
	}) {
		decrement = true
	} else if a.isDiskSession(writer) && writer.diskPath != "" && a.vault != nil && a.vault.index != nil {
		for _, vt := range a.vault.index.NoteTags(writer.diskPath) {
			if profile.TagKey(vt) == wKey {
				decrement = true
				break
			}
		}
	}
	if !decrement {
		return slices.Clone(names)
	}
	adjusted := slices.Clone(ranked)
	found := false
	for i := range adjusted {
		if adjusted[i].key == wKey {
			adjusted[i].count--
			found = true
			break
		}
	}
	if !found {
		return slices.Clone(names)
	}
	slices.SortFunc(adjusted, func(x, y notebookTagCount) int {
		return cmp.Or(cmp.Compare(y.count, x.count), cmp.Compare(x.key, y.key))
	})
	out := make([]string, 0, len(adjusted))
	for _, c := range adjusted {
		if c.count > 0 {
			out = append(out, c.name)
		}
	}
	return out
}

// Groups is part of shell.Library.
func (a *AppState) Groups(parent string) []shell.GroupItem {
	if strings.HasPrefix(parent, vaultGroupPrefix) || strings.HasPrefix(parent, vaultFolderGroupPrefix) || parent == looseGroupID {
		return a.vaultGroups(parent)
	}
	var items []shell.GroupItem
	for _, group := range a.library.Groups(groupOf(parent)) {
		items = append(items, a.groupItem(group))
	}
	if parent == "" {
		items = append(items, a.vaultGroups("")...)
	}
	return items
}

// Group is part of shell.Library.
func (a *AppState) Group(id string) (shell.GroupItem, bool) {
	if vg, ok := a.vaultGroup(id); ok {
		return vg, true
	}
	group, ok := a.library.Group(groupOf(id))
	if !ok || a.library.GroupInTrash(group.ID) {
		return shell.GroupItem{}, false
	}
	return a.groupItem(group), true
}

// Sheets is part of shell.Library.
func (a *AppState) Sheets(place shell.Place) []shell.SheetItem {
	if place.Kind == shell.PlaceGroup {
		if items, ok := a.vaultSheetsForGroup(place.Group); ok {
			return items
		}
	}
	if text, ok := a.smartQuery(place); ok {
		return a.smartItems(text)
	}
	switch place.Kind {
	case shell.PlaceGroup, shell.PlaceAll, shell.PlaceRecent, shell.PlaceTrash:
		p := a.projections()
		items, ok := p.sheets[place]
		if !ok {
			items = a.sheetItems(a.sheetsIn(place))
			p.sheets[place] = items
		}
		return items
	default:
		return nil
	}
}

func (a *AppState) sheetsIn(place shell.Place) []library.Sheet {
	switch place.Kind {
	case shell.PlaceGroup:
		return a.library.Sheets(groupOf(place.Group))
	case shell.PlaceAll:
		return a.library.All()
	case shell.PlaceRecent:
		return a.library.Since(time.Now().Add(-recent))
	case shell.PlaceTrash:
		_, sheets := a.library.Trash()
		return sheets
	}
	return nil
}

// Search is part of shell.Library: what the query finds in the notebook's
// index, best first.
func (a *AppState) Search(query string) shell.Found { return a.searchSheets(query) }

// TrashedGroups is part of shell.Library.
func (a *AppState) TrashedGroups() []shell.GroupItem {
	groups, _ := a.library.Trash()
	items := make([]shell.GroupItem, 0, len(groups))
	for _, group := range groups {
		item := a.groupItem(group)
		_, item.Count = a.library.Holds(group.ID)
		items = append(items, item)
	}
	return items
}

// Targets is part of shell.Library.
func (a *AppState) Targets() []shell.MoveTarget {
	var targets []shell.MoveTarget
	var walk func(parent library.GroupID, depth int)
	walk = func(parent library.GroupID, depth int) {
		for _, group := range a.library.Groups(parent) {
			// Nothing is filed in a smart folder.
			if group.Smart() {
				continue
			}
			targets = append(targets, shell.MoveTarget{ID: groupName(group.ID), Group: a.groupItem(group), Depth: depth})
			walk(group.ID, depth+1)
		}
	}
	walk(0, 0)
	var walkVault func(parent string, depth int)
	walkVault = func(parent string, depth int) {
		for _, vg := range a.vaultGroups(parent) {
			if vg.Loose {
				continue
			}
			targets = append(targets, shell.MoveTarget{ID: vg.ID, Group: vg, Depth: depth})
			if vg.HasGroups {
				walkVault(vg.ID, depth+1)
			}
		}
	}
	walkVault("", 0)
	return targets
}

// SheetGroup is part of shell.Library.
func (a *AppState) SheetGroup(name string) string {
	if vg, ok := a.vaultSheetGroup(name); ok {
		return vg
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return ""
	}
	sheet, ok := a.library.Sheet(library.SheetID(session.key))
	if !ok || a.library.SheetInTrash(sheet.ID) {
		return ""
	}
	return groupName(sheet.Group)
}
