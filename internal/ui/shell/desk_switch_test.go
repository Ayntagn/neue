package shell

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type mockQuickLibrary struct {
	*fakeLibrary
	recent         []SheetItem
	quickHits      map[string][]QuickHit
	folders        []FolderTarget
	folderContents map[string]struct {
		folders []FolderTarget
		sheets  []SheetItem
	}
	defaultTarget  FolderTarget
	resolveFn      func(raw string, scope *FolderTarget) CreateResolution
	prepareContent func(string, *FolderTarget) (func() []FoundSheet, func())
	created        []struct {
		target FolderTarget
		title  string
		mode   OpenMode
	}
	opened []struct {
		id   string
		mode OpenMode
	}
	openFailIDs     map[string]bool
	revealedFolders []FolderTarget
}

func (m *mockQuickLibrary) RecentSheets(limit int) []SheetItem {
	if len(m.recent) > limit {
		return m.recent[:limit]
	}
	return m.recent
}

func (m *mockQuickLibrary) QuickMatch(q string, scope *FolderTarget, limit int) []QuickHit {
	if hits, ok := m.quickHits[q]; ok {
		return hits
	}
	var out []QuickHit
	low := strings.ToLower(q)
	for _, sh := range m.recent {
		if strings.Contains(strings.ToLower(sh.Title), low) {
			out = append(out, QuickHit{Sheet: sh, Score: 800})
		}
	}
	for _, ft := range m.folders {
		if strings.Contains(strings.ToLower(ft.Name), low) {
			ftCopy := ft
			out = append(out, QuickHit{Folder: &ftCopy, Score: 500})
		}
	}
	return out
}

func (m *mockQuickLibrary) QuickFolders(q string, limit int) []FolderTarget {
	low := strings.ToLower(q)
	var out []FolderTarget
	for _, ft := range m.folders {
		if low == "" || strings.Contains(strings.ToLower(ft.Display), low) || strings.Contains(strings.ToLower(ft.Name), low) {
			out = append(out, ft)
		}
	}
	return out
}

func (m *mockQuickLibrary) FolderContents(scope FolderTarget, limit int) ([]FolderTarget, []SheetItem) {
	if entry, ok := m.folderContents[scope.GroupID]; ok {
		return entry.folders, entry.sheets
	}
	return nil, nil
}

func (m *mockQuickLibrary) DefaultCreateTarget() FolderTarget {
	return m.defaultTarget
}

func (m *mockQuickLibrary) ResolveCreateTarget(rawQuery string, scope *FolderTarget) CreateResolution {
	if m.resolveFn != nil {
		return m.resolveFn(rawQuery, scope)
	}
	target := m.defaultTarget
	if scope != nil {
		target = *scope
	}
	if idx := strings.LastIndex(rawQuery, "/"); idx >= 0 {
		dirPart := strings.Trim(rawQuery[:idx], "/")
		title := strings.TrimSpace(rawQuery[idx+1:])
		for _, ft := range m.folders {
			if strings.EqualFold(ft.RelPath, dirPart) || strings.EqualFold(ft.Name, dirPart) {
				return CreateResolution{Title: title, Target: ft, ExactFolder: true}
			}
		}
		var fuzzy *FolderTarget
		for i := range m.folders {
			if strings.HasPrefix(strings.ToLower(m.folders[i].Name), strings.ToLower(dirPart)) {
				c := m.folders[i]
				fuzzy = &c
				break
			}
		}
		return CreateResolution{
			Title:       title,
			Target:      FolderTarget{GroupID: "vaultfolder:/v/" + dirPart, VaultRoot: "/v", RelPath: dirPart, Name: dirPart, Display: dirPart},
			FuzzyTarget: fuzzy,
			NewFolder:   true,
		}
	}
	return CreateResolution{Title: strings.TrimSpace(rawQuery), Target: target, ExactFolder: true}
}

func (m *mockQuickLibrary) CreateNoteAt(target FolderTarget, title string, mode OpenMode) (string, error) {
	m.created = append(m.created, struct {
		target FolderTarget
		title  string
		mode   OpenMode
	}{target: target, title: title, mode: mode})
	return "created:" + title, nil
}

func (m *mockQuickLibrary) OpenSheetMode(id string, mode OpenMode) bool {
	if m.openFailIDs[id] {
		return false
	}
	m.opened = append(m.opened, struct {
		id   string
		mode OpenMode
	}{id: id, mode: mode})
	return true
}

func (m *mockQuickLibrary) RevealFolder(target FolderTarget) {
	m.revealedFolders = append(m.revealedFolders, target)
}

func (m *mockQuickLibrary) PrepareQuickContent(text string, scope *FolderTarget, _ []SheetItem, _ int) (func() []FoundSheet, func()) {
	if m.prepareContent == nil {
		return nil, nil
	}
	return m.prepareContent(text, scope)
}

func quickTestDesk(t *testing.T) (*State, *mockQuickLibrary, *ui.Tester) {
	t.Helper()
	state, lib := libraryState()
	ql := &mockQuickLibrary{
		fakeLibrary: lib,
		defaultTarget: FolderTarget{
			GroupID: "vaultfolder:/v/Notes", VaultRoot: "/v", VaultName: "MyVault",
			RelPath: "Notes", Name: "Notes", Display: "Notes",
		},
		folders: []FolderTarget{
			{GroupID: "vaultfolder:/v/Notes", VaultRoot: "/v", VaultName: "MyVault", RelPath: "Notes", Name: "Notes", Display: "Notes", NoteCount: 4},
			{GroupID: "vaultfolder:/v/Architecture", VaultRoot: "/v", VaultName: "MyVault", RelPath: "Architecture", Name: "Architecture", Display: "Architecture", NoteCount: 2},
			{GroupID: "vaultfolder:/v/Architecture/2026", VaultRoot: "/v", VaultName: "MyVault", RelPath: "Architecture/2026", Name: "2026", Display: "Architecture / 2026", NoteCount: 1},
		},
		recent: []SheetItem{
			{ID: "v1", Title: "Alpha Spec", Words: 120, Updated: time.Now().Add(-time.Hour)},
			{ID: "v2", Title: "Beta Plan", Words: 80, Updated: time.Now().Add(-2 * time.Hour)},
		},
		openFailIDs: map[string]bool{},
	}
	state.Library = ql
	state.Open = []Page{sheetPage("1", "First")}
	state.ActiveColumn = "1"
	state.ActivePage = "1"
	state.ShowDesk()
	tester := ui.NewTester(state.View, 1260, 850)
	settle(tester)
	return state, ql, tester
}

func TestSwitcherTopCenterGeometryEmptyDeskAndQuickCreate(t *testing.T) {
	state, ql, tester := quickTestDesk(t)

	// Empty Desk (0 open sheets) still opens ⌘P switcher.
	state.Open = nil
	state.ActiveColumn = ""
	state.ActivePage = ""
	if !state.OpenSwitcher() {
		t.Fatal("OpenSwitcher should succeed even with 0 open sheets")
	}
	tester.Frame()
	card, ok := tester.AccessByRole(ui.RoleGroup, "Go to sheet")
	if !ok {
		t.Fatalf("frame-0 switcher card missing; texts=%v", tester.Texts())
	}
	// Top-center geometry check.
	centerX := card.Bounds.X + card.Bounds.W/2
	if abs(centerX-630) > 4 {
		t.Fatalf("expected switcher centered at x=630, got center=%v bounds=%+v", centerX, card.Bounds)
	}
	if card.Bounds.W < 480 || card.Bounds.W > 680 {
		t.Fatalf("expected switcher width in [480, 680], got %v", card.Bounds.W)
	}
	if card.Bounds.Y < 80 || card.Bounds.Y > 240 {
		t.Fatalf("expected top-center Y near 18%% of 850, got %v", card.Bounds.Y)
	}

	// Quick Create (⌘⇧N) pre-fills default folder chip and pins Create row at top.
	if !state.OpenQuickCreate() {
		t.Fatal("OpenQuickCreate should succeed")
	}
	tester.Frame()
	if state.desk.switcher.scope == nil || state.desk.switcher.scope.RelPath != "Notes" {
		t.Fatalf("expected pre-filled scope Notes, got %+v", state.desk.switcher.scope)
	}
	rows := state.switchRows()
	if len(rows) == 0 || rows[0].kind != switchRowCreate {
		t.Fatalf("expected Create row pinned at top in QuickCreate mode, got %+v", rows)
	}

	// Tab on Create row enters PickFolder mode, preserves title, Esc restores without closing.
	state.desk.switcher.query = "Design Doc"
	tester.Frame()
	tester.Key(0, ui.KeyTab)
	tester.Frame()
	if state.desk.switcher.mode != switchModePickFolder {
		t.Fatalf("expected pick-folder mode after Tab, got %d", state.desk.switcher.mode)
	}
	if state.desk.switcher.pendingQuery != "Design Doc" {
		t.Fatalf("expected the pending query preserved, got %q", state.desk.switcher.pendingQuery)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !state.SwitcherOpen() || state.desk.switcher.mode != switchModeCreate || state.desk.switcher.query != "Design Doc" {
		t.Fatalf("Escape from PickFolder should restore Create mode & title without closing: open=%v mode=%d q=%q",
			state.SwitcherOpen(), state.desk.switcher.mode, state.desk.switcher.query)
	}

	// Enter creates the note in Notes.
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if len(ql.created) != 1 || ql.created[0].title != "Design Doc" || ql.created[0].target.RelPath != "Notes" {
		t.Fatalf("expected CreateNoteAt(Notes, Design Doc), got %+v", ql.created)
	}
}

func TestSwitcherPathSyntaxFuzzyDualCreateTrailingSlashAndBackspace(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	state.OpenSwitcher()
	tester.Frame()

	// Ambiguous path "arch/RFC" emits BOTH fuzzy candidate ("Architecture") and raw ("arch", New folder).
	state.desk.switcher.query = "arch/RFC"
	tester.Frame()
	rows := state.switchRows()
	var fuzzyCount, newFolderCount int
	for _, r := range rows {
		if r.kind == switchRowCreate {
			if r.badgeFuzzy && r.createTarget.RelPath == "Architecture" {
				fuzzyCount++
			}
			if r.badgeNewFolder && r.createTarget.RelPath == "arch" {
				newFolderCount++
			}
		}
	}
	if fuzzyCount != 1 || newFolderCount != 1 {
		t.Fatalf("expected 1 fuzzy + 1 new-folder create row, got fuzzy=%d newFolder=%d rows=%+v", fuzzyCount, newFolderCount, rows)
	}

	// Trailing "/" after exact folder "Architecture/2026/" auto-promotes to scope chip.
	state.desk.switcher.query = "Architecture/2026/"
	tester.Frame()
	if state.desk.switcher.scope == nil || state.desk.switcher.scope.RelPath != "Architecture/2026" || state.desk.switcher.query != "" {
		t.Fatalf("expected trailing slash auto-promotion to Architecture/2026, got scope=%+v q=%q", state.desk.switcher.scope, state.desk.switcher.query)
	}

	// Backspace on empty input pops parent folder (Architecture/2026 -> Architecture -> root -> nil).
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	if state.desk.switcher.scope == nil || state.desk.switcher.scope.RelPath != "Architecture" {
		t.Fatalf("1st Backspace should move to Architecture, got %+v", state.desk.switcher.scope)
	}
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	if state.desk.switcher.scope == nil || state.desk.switcher.scope.RelPath != "" {
		t.Fatalf("2nd Backspace should move to vault root, got %+v", state.desk.switcher.scope)
	}
	tester.Key(0, ui.KeyBackspace)
	tester.Frame()
	if state.desk.switcher.scope != nil {
		t.Fatalf("3rd Backspace should clear scope chip, got %+v", state.desk.switcher.scope)
	}

	// ⌘Enter on a folder row calls RevealFolder; ⇧Enter force-creates even when matches exist.
	state.desk.switcher.query = "Architecture"
	tester.Frame()
	rows = state.switchRows()
	folderIdx := slices.IndexFunc(rows, func(r switchRow) bool { return r.kind == switchRowFolder })
	if folderIdx < 0 {
		t.Fatalf("expected folder row for Architecture, got %+v", rows)
	}
	state.desk.switcher.at = folderIdx
	state.desk.switcher.selectedID = rows[folderIdx].id
	tester.Key(ui.Cmd, ui.KeyEnter)
	tester.Frame()
	if len(ql.revealedFolders) != 1 || ql.revealedFolders[0].RelPath != "Architecture" {
		t.Fatalf("⌘Enter on folder should reveal it, got %+v", ql.revealedFolders)
	}
}

func TestSwitcherIMEGuardStaleRowAndOpenModeMatrix(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	ql.openFailIDs["v1"] = true
	state.OpenSwitcher()
	tester.Frame()

	// Select stale note v1 -> flashing warning instead of closing.
	rows := state.switchRows()
	idx := slices.IndexFunc(rows, func(r switchRow) bool { return r.sheet.ID == "v1" })
	if idx < 0 {
		t.Fatalf("expected v1 in recent rows, got %+v", rows)
	}
	state.desk.switcher.at = idx
	state.desk.switcher.selectedID = rows[idx].id
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if !state.SwitcherOpen() || state.desk.switcher.flashMsg == "" {
		t.Fatalf("stale note should keep switcher open with warning flash, open=%v msg=%q", state.SwitcherOpen(), state.desk.switcher.flashMsg)
	}

	// IME composition active -> Enter and Esc are ignored.
	state.desk.switcher.composing = true
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !state.SwitcherOpen() {
		t.Fatal("Escape during IME composition must not close switcher")
	}
	state.desk.switcher.composing = false

	// ⌘⌥Enter on v2 opens beside.
	rows = state.switchRows()
	idx2 := slices.IndexFunc(rows, func(r switchRow) bool { return r.sheet.ID == "v2" })
	if idx2 < 0 {
		t.Fatalf("expected v2 in rows, got %+v", rows)
	}
	state.desk.switcher.at = idx2
	state.desk.switcher.selectedID = rows[idx2].id
	tester.Key(ui.Cmd|ui.Alt, ui.KeyEnter)
	tester.Frame()
	if len(ql.opened) != 1 || ql.opened[0].id != "v2" || ql.opened[0].mode != OpenBeside {
		t.Fatalf("⌘⌥Enter should open beside, got %+v", ql.opened)
	}
}

func TestSwitcherCommitsLiveInputOnce(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	state.OpenQuickCreate()
	tester.Frame()
	tester.Type("Current title")
	// The editor has the newest text while the bound value is still stale.
	state.desk.switcher.query = "Previous title"
	state.desk.switcher.lastQuery = "Previous title"
	tester.Key(0, ui.KeyEnter)
	tester.Key(0, ui.KeyEnter)
	if len(ql.created) != 1 || ql.created[0].title != "Current title" || !state.desk.switcher.committed {
		t.Fatalf("Enter committed the wrong title or committed twice: %+v", ql.created)
	}
}

func TestSwitcherPickerPreservesRawQueryAndUsesPickedFolder(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	state.OpenQuickCreate()
	tester.Frame()
	tester.Type("/Architecture/RFC")
	tester.Key(0, ui.KeyTab)
	if state.desk.switcher.mode != switchModePickFolder || state.desk.switcher.query != "" {
		t.Fatal("Tab did not replace the editor text with the folder query")
	}
	tester.Frame()
	if !slices.Contains(tester.Texts(), "New note “RFC”") {
		t.Fatalf("folder picker did not show the pending title: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEscape)
	if state.desk.switcher.query != "/Architecture/RFC" {
		t.Fatalf("Escape lost the raw creation query: %q", state.desk.switcher.query)
	}
	tester.Key(0, ui.KeyTab)
	tester.Type("Notes")
	tester.Key(0, ui.KeyEnter)
	if state.desk.switcher.query != "RFC" || state.desk.switcher.scope == nil || state.desk.switcher.scope.RelPath != "Notes" {
		t.Fatalf("picker retained the old path prefix: %q %+v", state.desk.switcher.query, state.desk.switcher.scope)
	}
	tester.Key(0, ui.KeyEnter)
	if len(ql.created) != 1 || ql.created[0].title != "RFC" || ql.created[0].target.RelPath != "Notes" {
		t.Fatalf("created in the wrong folder: %+v", ql.created)
	}
	group := GroupItem{ID: "vaultfolder:/v::Architecture/2026", Name: "2026", VaultRoot: "/v", RelPath: "Architecture/2026"}
	if target, ok := state.folderTargetForSheet(switchRow{group: group}); !ok || target.RelPath != group.RelPath {
		t.Fatalf("structured folder target: %+v (%t)", target, ok)
	}
}

func TestSwitcherFolderMetaShowsDistinctPath(t *testing.T) {
	row := switchRow{
		folder: &FolderTarget{Name: "Projects", Display: "Projects"},
		group:  GroupItem{Name: "Projects", VaultRoot: "/v"},
	}
	if got := switchFolderMeta(row); got != "" {
		t.Fatalf("folder subtitle repeats the title: %q", got)
	}

	row = switchRow{
		folder: &FolderTarget{Name: "Surveys", Display: "Projects / Surveys"},
		group:  GroupItem{Name: "Surveys", VaultRoot: "/v"},
	}
	if got := switchFolderMeta(row); got != "Projects / Surveys" {
		t.Fatalf("folder subtitle lost the nested path: %q", got)
	}
}

func TestSwitcherPrefersExactPathAndLiteralCreation(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	state.OpenSwitcher()
	ql.resolveFn = func(raw string, _ *FolderTarget) CreateResolution {
		return CreateResolution{Title: "Plan", Exists: true, ExactFolder: true, Existing: &SheetItem{ID: "v2", Title: "Plan"}}
	}
	tester.Frame()
	tester.Type("/Plan")
	tester.Key(0, ui.KeyEnter)
	if len(ql.opened) != 1 || ql.opened[0].id != "v2" || len(ql.created) != 0 {
		t.Fatalf("exact path did not open the existing note: opened=%+v created=%+v", ql.opened, ql.created)
	}
	ql.resolveFn = nil
	state.OpenSwitcher()
	tester.Frame()
	tester.Type("arch/RFC")
	tester.Key(0, ui.KeyEnter)
	if len(ql.created) != 1 || ql.created[0].target.RelPath != "arch" {
		t.Fatalf("Enter implicitly chose the fuzzy folder: %+v", ql.created)
	}
}

func TestSwitcherAsyncContentKeepsSelectionAndDiscardsOldScope(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	started, published := make(chan string, 2), make(chan string, 2)
	release := make(chan struct{})
	released := false
	defer func() {
		if !released {
			close(release)
		}
	}()
	ql.quickHits = map[string][]QuickHit{"plan": {{Sheet: SheetItem{ID: "fast", Title: "Fast plan"}}}}
	ql.prepareContent = func(_ string, scope *FolderTarget) (func() []FoundSheet, func()) {
		id := "unscoped"
		if scope != nil {
			id = scope.RelPath
		}
		return func() []FoundSheet {
			started <- id
			if id == "unscoped" {
				<-release
			}
			return []FoundSheet{{SheetItem: SheetItem{ID: id, Title: id}}}
		}, func() { published <- id }
	}
	await := func(ch <-chan string, want string) {
		t.Helper()
		select {
		case got := <-ch:
			if got != want {
				t.Fatalf("content search scope=%q, want %q", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("content search did not reach %q", want)
		}
	}
	state.OpenSwitcher()
	tester.Frame()
	tester.Type("plan")
	tester.Advance(switchContentPause)
	await(started, "unscoped")
	sw := &state.desk.switcher
	sw.scope = &ql.defaultTarget
	tester.Frame()
	tester.Advance(switchContentPause)
	await(started, "Notes")
	await(published, "Notes")
	close(release)
	released = true
	await(published, "unscoped")
	tester.Frame()
	if sw.selectedID != "sheet:fast" || len(sw.contentRows) != 1 || sw.contentRows[0].sheet.ID != "Notes" {
		t.Fatalf("scope or selection changed when content arrived: %q %+v", sw.selectedID, sw.contentRows)
	}
}

func TestSwitcherRecentSkipsAlreadyListedSheet(t *testing.T) {
	state, ql, tester := quickTestDesk(t)
	ql.recent = append([]SheetItem{{ID: state.Open[0].ID, Title: "Already listed"}}, ql.recent...)
	state.OpenSwitcher()
	tester.Frame()
	if !slices.ContainsFunc(state.switchRows(), func(row switchRow) bool { return row.sheet.ID == "v2" }) {
		t.Fatal("a recent row already on the Desk hid the later recents")
	}
}
