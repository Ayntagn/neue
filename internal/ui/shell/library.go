package shell

import (
	"slices"
	"time"

	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
)

// Last places a sheet or a group after all the others.
const Last = 1 << 30

// emptyTrashKey names the trash's Empty action, for arming from the menu.
const emptyTrashKey = "empty-trash"

// PlaceKind is a kind of place the library holds, whose sheets the sheet
// list shows.
type PlaceKind uint8

const (
	// PlaceAll is every sheet out of the trash, the latest created first.
	PlaceAll PlaceKind = iota
	// PlaceRecent is the sheets changed in the last seven days.
	PlaceRecent
	// PlaceGroup is one group's sheets, the Inbox's included.
	PlaceGroup
	// PlaceTrash is what was put in the trash.
	PlaceTrash
)

// Place is a place in the library.
type Place struct {
	Kind  PlaceKind
	Group string
}

// GroupItem is a group as the library lists it.
type GroupItem struct {
	ID string
	// Name is the group's name as the library keeps it and the query
	// names it ($in:Inbox); Title shows it.
	Name string
	// Count is how many sheets the group holds, its groups' included.
	Count int
	// HasGroups reports groups inside it.
	HasGroups bool
	// Inbox marks the group that cannot be renamed, moved or trashed.
	Inbox bool
	// Icon names the group's icon, empty for the folder; Color is its
	// tint, a Tint: Moonveil, or a hue, which its sheets' pages take as
	// their accent.
	Icon  string
	Color int
	// Query makes the group a smart folder: its sheets are what the query
	// finds, and nothing is filed in it.
	Query string
	// Pinned stands it before the others where it is shown.
	Pinned bool
	// Listed keeps it shown as a list, as chosen for it; turning the view
	// in it passes with the session.
	Listed bool
	// Tasks are its whole tree's tasks, or, for a smart folder, those of
	// the sheets it finds.
	Tasks Tasks
	// VaultRoot is non-empty when this group represents a mounted local vault
	// or a subfolder inside a vault.
	VaultRoot string
	// VaultName is the mounted vault's display name when VaultRoot is set,
	// allowing vault-qualified $in: scopes (e.g. "VaultB/Work/2026") to
	// disambiguate identical relative subfolder paths across vaults.
	VaultName string
	// RelPath is the slash-separated folder path inside VaultRoot (e.g.
	// "Work/2026"), empty for vault roots and notebook groups.
	RelPath string
	// Loose marks the Field group holding standalone .md files.
	Loose bool
	// Words is the precomputed recursive word count for vault/subfolder groups
	// so Field stats avoid walking thousands of nested vault folders per frame.
	Words int
}

// Title is the group's name as it is shown: the Inbox's in the language
// the app shows, which the library keeps in one.
func (g GroupItem) Title() string {
	if g.Inbox {
		return locales.Inbox()
	}
	return g.Name
}

// ScopeValue is the value written after $in: to scope the field to g.
func (g GroupItem) ScopeValue() string {
	if g.VaultRoot != "" && g.RelPath != "" {
		if g.VaultName != "" {
			return g.VaultName + "/" + g.RelPath
		}
		return g.RelPath
	}
	if g.RelPath != "" {
		return g.RelPath
	}
	return g.Name
}

// Tasks counts tasks, open and done.
type Tasks struct{ Open, Done int }

// All is how many tasks there are.
func (t Tasks) All() int { return t.Open + t.Done }

// Smart reports a smart folder.
func (g GroupItem) Smart() bool { return g.Query != "" }

// SheetItem is a sheet as the library lists it.
type SheetItem struct {
	// ID is the sheet's page.
	ID      string
	Title   string
	Excerpt string
	Created time.Time
	Updated time.Time
	Words   int
	// Tags are the tags the sheet writes, most written first.
	Tags []string
	// Pinned stands it before the others where it is shown.
	Pinned bool
	// Tasks are the tasks its text holds.
	Tasks Tasks
	// Picture is the media of its first figure with a picture, which its
	// card shows small; "" for none.
	Picture string
	// Disambiguation is the shortest unique folder suffix shown on title
	// collision (e.g. "· Thesis/2024"), empty when unique.
	Disambiguation string
	// Breadcrumb is the subfolder path shown subtly on card hover for vault
	// notes (e.g. "Thesis / 2024").
	Breadcrumb string
	// Loose marks a standalone .md file opened outside a mounted vault
	// (renders a subtle 4pt hollow corner dot).
	Loose bool
	// DiskPath is the absolute path for disk-backed Markdown files.
	DiskPath string
}

// Found is what a search found.
type Found struct {
	Sheets []FoundSheet
	// Groups are folders/groups matching the search query, ranked best first.
	Groups []FoundGroup
	// Total is how many sheets the query finds, Sheets the best of them.
	Total int
	// Close says words a typo away were taken too, as the words written
	// found too few.
	Close bool
}

// FoundGroup is a folder/group matching a search query, with its breadcrumb
// parent path (outermost first) and relevance score.
type FoundGroup struct {
	Group GroupItem
	Path  []string
	Score float64
}

// FoundSheet is a sheet a search found: its row, where its title matches,
// and the line of its text that does, with where; Line is empty while it
// is read, and for a sheet whose text holds no match.
type FoundSheet struct {
	SheetItem
	// Score is how well it matches, against the others found: only the
	// ratio of two means anything.
	Score        float64
	TitleMatches []query.Span
	Line         string
	LineMatches  []query.Span
}

// MoveTarget is a group a sheet or group can be moved into.
type MoveTarget struct {
	ID string
	// Group is the group, as its name, icon and tint show it, and Depth
	// how deep it stands, 0 at the top level.
	Group GroupItem
	Depth int
}

// Library is what the field shows and changes: the notebook's sheets and
// the groups that hold them. Groups are named by ID; "" is the top level.
type Library interface {
	Groups(parent string) []GroupItem
	Group(id string) (GroupItem, bool)
	Sheets(place Place) []SheetItem
	// Revision changes whenever what the library shows does: its filing,
	// its sheets' text, the sheets open, and the minute their times are
	// told in.
	Revision() uint64
	// Search is what a query (internal/app/search) finds in the notebook, best
	// first.
	Search(query string) Found
	// SearchNames is the values a name key takes in the notebook, as the
	// tags $tag does, most used first.
	SearchNames(key string) []string
	// CountValues is how many sheets query finds with each of values for
	// key as one condition more: a value it cannot count is not in it.
	CountValues(query, key string, values []string) map[string]int
	// OpenFound opens a sheet a query found at the first of its matches,
	// selected, as OpenSheet opens it.
	OpenFound(id, query string, alongside bool)
	// TrashedGroups is the groups put in the trash themselves.
	TrashedGroups() []GroupItem
	// Targets is every group out of the trash, in order, nested by Depth.
	Targets() []MoveTarget
	// SheetGroup is the group a sheet is filed in.
	SheetGroup(sheet string) string

	// NewSheet makes a sheet at index in group, as MoveSheet places one.
	NewSheet(group string, index int)
	OpenSheet(id string, alongside bool)
	// DuplicateSheet copies a sheet, filed just after it, and returns the
	// copy.
	DuplicateSheet(id string) string
	// Pin pins an object, "group:" or "sheet:" and its ID, standing it
	// before the others where it is shown, or lets the pin go.
	Pin(id string, pinned bool) bool
	RenameSheet(id, name string) bool
	MoveSheet(id, group string, index int) bool
	TrashSheet(id string) bool
	RestoreSheet(id string) bool
	DeleteSheet(id string)

	// NewGroup makes a group at index in parent and returns it, for
	// naming.
	NewGroup(parent string, index int) string
	RenameGroup(id, name string) bool
	// NewSmartGroup keeps a query as a smart folder, at the top level, and
	// returns it.
	NewSmartGroup(name, query string) string
	// StyleGroup sets a group's icon and tint, as GroupItem holds them.
	StyleGroup(id, icon string, color int) bool
	// KeepAsList keeps a group shown as a list, or lets that go.
	KeepAsList(id string, listed bool) bool
	MoveGroup(id, parent string, index int) bool
	TrashGroup(id string) bool
	RestoreGroup(id string) bool
	DeleteGroup(id string)
	EmptyTrash()

	// Export asks where to write an object, "group:" or "sheet:" and its
	// ID, out of the notebook as files, and writes it there.
	Export(id string)
	// SheetInfo is all that is known of a sheet, in the trash or out,
	// its text counted as it is now.
	SheetInfo(id string) (SheetInfo, bool)
}

// OpenMode selects how a note is opened on the Desk.
type OpenMode uint8

const (
	OpenInPlace OpenMode = iota // replace active tab (or new tab if dirty/conflicted), or focus if already open
	OpenNewTab                  // open in a new tab in the active pane (or focus if already open)
	OpenBeside                  // open in a new split column beside active pane (or focus if already open)
)

// FolderTarget identifies a destination folder (vault root, vault subfolder, or SQLite group).
type FolderTarget struct {
	GroupID        string // vault root, vault folder, or SQLite group ID
	VaultRoot      string // empty for SQLite groups
	VaultName      string // display name of vault (when VaultRoot != "")
	RelPath        string // slash-separated rel path inside vault, "" for vault root
	Name           string // leaf folder name (or vault/group display name)
	Display        string // human breadcrumb e.g. "Architecture / 2026" or "MyVault" or "Inbox"
	NoteCount      int
	Recent         bool   // true if recently used for note creation
	CreateMissing  bool   // the user explicitly entered a new folder path
	ExistingParent string // vault-relative folder that must exist before creating subfolders
}

// VaultFolderGroupID identifies a mounted vault folder across the Field and Desk.
func VaultFolderGroupID(root, rel string) string {
	if rel == "" {
		return "vault:" + root
	}
	return "vaultfolder:" + root + "::" + rel
}

// QuickHit is a synchronous in-memory match for the ⌘P fast lane.
type QuickHit struct {
	Sheet      SheetItem
	Folder     *FolderTarget // non-nil when this hit is a folder row
	Score      int32
	TitleSpans []query.Span
	OpenOnDesk bool
}

// CreateResolution resolves a typed query (possibly containing "folder/title")
// into concrete creation candidates without silent fuzzy creation.
type CreateResolution struct {
	Title       string        // trimmed note title
	Target      FolderTarget  // primary target (exact folder, scoped chip, or default target)
	ExactFolder bool          // true if path prefix matched an existing folder (or no slash)
	FuzzyTarget *FolderTarget // non-nil when prefix didn't match exactly but a close existing folder exists (≈ badge)
	NewFolder   bool          // true when Target will create new subfolder(s) on disk (New folder badge)
	Exists      bool          // true when a note with Title already exists in Target
	Existing    *SheetItem    // exact existing note at the resolved path
}

// QuickLibrary is an optional extension of Library implemented by AppState to
// power the synchronous 0ms ⌘P Quick Switcher and ⌘⇧N Quick Create in Folder.
type QuickLibrary interface {
	RecentSheets(limit int) []SheetItem
	QuickMatch(q string, scope *FolderTarget, limit int) []QuickHit
	QuickFolders(q string, limit int) []FolderTarget
	FolderContents(scope FolderTarget, limit int) (folders []FolderTarget, sheets []SheetItem)
	DefaultCreateTarget() FolderTarget
	ResolveCreateTarget(rawQuery string, scope *FolderTarget) CreateResolution
	CreateNoteAt(target FolderTarget, title string, mode OpenMode) (string, error)
	OpenSheetMode(id string, mode OpenMode) bool // returns false if note is gone/missing
	RevealFolder(target FolderTarget)
}

// QuickContentLibrary prepares a search from UI state. The returned search
// and wake functions may run on a background goroutine.
type QuickContentLibrary interface {
	PrepareQuickContent(query string, scope *FolderTarget, excluded []SheetItem, limit int) (search func() []FoundSheet, wake func())
}

func (s *State) quickLib() QuickLibrary {
	if s == nil || s.Library == nil {
		return nil
	}
	ql, _ := s.Library.(QuickLibrary)
	return ql
}

// A group's tint is TintMoonveil, the neutral family the text is set in,
// or one of the six hue families from TintHalo on, in Accent order. A new
// group is in Halo.
const (
	TintMoonveil = 0
	TintHalo     = 1
)

// tintName is a group's tint by its Cosmofi name: Moonveil, or its hue
// family's.
func tintName(color int) string {
	if color >= TintHalo && color < TintHalo+len(theme.AllAccents) {
		return theme.AllAccents[color-TintHalo].Label()
	}
	return locales.ColorMoonveil()
}

// sheetDrag is a sheet dragged on the field.
type sheetDrag struct {
	id string
	// tray marks a sheet dragged out of the tray.
	tray bool
}

// groupDrag is a group dragged on the field.
type groupDrag struct{ id string }

// groupIcon is the icon a group wears.
func groupIcon(group GroupItem) components.IconName {
	switch {
	case group.Inbox:
		return components.IconInbox
	case group.Icon != "":
		return components.IconName(group.Icon)
	case group.Smart():
		return components.IconFolderSearch
	}
	return components.IconFolder
}

// groupInk is a group's color: its hue's, or the text's; the Inbox has
// none of its own, and is drawn in ink.
func groupInk(semantic theme.Theme, group GroupItem, ink ui.Color) ui.Color {
	if group.Inbox {
		return ink
	}
	return tintInk(semantic, group.Color)
}

// tintInk is the color a group's tint wears: its hue's, or Moonveil's,
// the text's.
func tintInk(semantic theme.Theme, color int) ui.Color {
	if color >= TintHalo && color < TintHalo+len(semantic.Families) {
		return semantic.Families[color-TintHalo].Foreground
	}
	return semantic.Text.Default
}

// moveMenu adds a Move To submenu of where things can be moved.
func (s *State) moveMenu(m *ui.Menu, move func(group string), exclude ...string) {
	components.MenuItem(m.Submenu(locales.MoveTo(), s.moveTargets(move, exclude...)), components.IconFolder)
}

// moveTargets is a menu of the groups to move into, the top level where
// groups are moved, leaving out the groups exclude and what is in them.
// A group holding groups opens a submenu of its own, the group first, then
// those it holds, each in its icon and tint.
func (s *State) moveTargets(move func(group string), exclude ...string) func(*ui.Menu) {
	return func(m *ui.Menu) {
		if s.Library == nil {
			return
		}
		if len(exclude) > 0 && m.Item(locales.TopLevel()).Chosen() {
			move("")
		}
		var targets []MoveTarget
		skipDepth := -1
		for _, target := range s.Library.Targets() {
			if skipDepth >= 0 && target.Depth > skipDepth {
				continue
			}
			skipDepth = -1
			if slices.Contains(exclude, target.ID) {
				skipDepth = target.Depth
				continue
			}
			targets = append(targets, target)
		}
		s.moveLevel(m, targets, move)
	}
}

// moveLevel adds targets, the groups of one level and those under them,
// to m: each group the level holds, as an item, or as a submenu of the
// group and what it holds.
func (s *State) moveLevel(m *ui.Menu, targets []MoveTarget, move func(group string)) {
	semantic := s.Settings.Semantic()
	for i := 0; i < len(targets); {
		target := targets[i]
		end := i + 1
		for end < len(targets) && targets[end].Depth > target.Depth {
			end++
		}
		icon := s.moveIcon(semantic, target.Group)
		title := target.Group.Title()
		if end == i+1 {
			if m.Item(title).ID(target.ID).Icon(icon).Chosen() {
				move(target.ID)
			}
		} else {
			inside := targets[i+1 : end]
			m.Submenu(title, func(m *ui.Menu) {
				if m.Item(title).ID(target.ID).Icon(icon).Chosen() {
					move(target.ID)
				}
				m.Separator()
				s.moveLevel(m, inside, move)
			}).Icon(icon)
		}
		i = end
	}
}

// moveIcon is a group's icon as a menu shows it: in its tint, unless it
// has none of its own, as the Inbox and Moonveil, which follow the words.
func (s *State) moveIcon(semantic theme.Theme, group GroupItem) ui.MenuIcon {
	name := groupIcon(group)
	if group.Inbox || group.Color < TintHalo {
		return name.MenuIcon()
	}
	return name.TintedMenuIcon(tintInk(semantic, group.Color))
}

func trashGroupLabel(group GroupItem) string {
	if group.Smart() || group.Count == 0 {
		return locales.MoveToTrash()
	}
	return locales.MoveToTrashWithSheets(group.Count)
}

func deleteGroupLabel(group GroupItem) string {
	if group.Count == 0 {
		return locales.DeleteImmediately()
	}
	return locales.DeleteImmediatelyWithSheets(group.Count)
}

// when is when a sheet was written, at now, in the language the app shows:
// the time today, then the day, the weekday this week, and the date.
func when(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.Local(), now.Local()
	days := daysBetween(at, now)
	skeleton := "yMMMd"
	switch {
	case days <= 0:
		skeleton = "Hm"
	case days == 1:
		return locales.Yesterday()
	case days < 7:
		skeleton = "EEEE"
	case at.Year() == now.Year():
		skeleton = "MMMd"
	}
	return i18n.FormatDate(i18n.Locale(), at, i18n.DateOptions{Skeleton: skeleton})
}

// daysBetween is how many days of the calendar now is after at.
func daysBetween(at, now time.Time) int {
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	return int(day(now).Sub(day(at)).Hours() / 24)
}

func words(n int) string {
	return locales.Words(n, components.Thousands(n))
}

func thousands(n int) string { return components.Thousands(n) }
