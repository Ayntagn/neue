package window

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/ui/shell"
)

// A sheet in front tells when it was viewed before, one left when it was
// left, and a short look elsewhere is no new viewing.
func TestASheetTellsWhenItWasLastViewed(t *testing.T) {
	root := t.TempDir()
	app := openNotebookApp(t, root)
	app.Shell.ShowDesk()
	first := activeSession(t, app)
	viewed := func(app *AppState, session *sheetSession) time.Time {
		t.Helper()
		info, ok := app.SheetInfo(sheetName(session.page))
		if !ok {
			t.Fatal("a sheet should tell of itself")
		}
		return info.Viewed
	}
	start := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	app.save()
	app.noteViewed(start, true)
	if at := viewed(app, first); !at.IsZero() {
		t.Fatalf("In front for the first time, it was not viewed before: %v.", at)
	}
	// The window left, the sheet was last viewed then.
	left := start.Add(10 * time.Minute)
	app.noteViewed(left, false)
	if at := viewed(app, first); !at.Equal(left) {
		t.Fatalf("Left, it was viewed until then: %v.", at)
	}
	app.noteViewed(left.Add(time.Minute), true)
	if at := viewed(app, first); !at.IsZero() {
		t.Fatalf("Back within a moment, it is the same viewing: %v.", at)
	}
	app.noteViewed(left.Add(2*time.Minute), false)
	back := left.Add(time.Hour)
	app.noteViewed(back, true)
	if at := viewed(app, first); !at.Equal(left.Add(2 * time.Minute)) {
		t.Fatalf("Back after a while, it was viewed when it was left: %v.", at)
	}
	// Another sheet in front ends its viewing.
	app.newSheet()
	second := activeSession(t, app)
	app.save()
	app.noteViewed(back.Add(time.Minute), true)
	if at := viewed(app, first); !at.Equal(back.Add(time.Minute)) {
		t.Fatalf("Another in front, it was viewed until then: %v.", at)
	}
	key := second.key
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	// Reopened, both tell of the run before, the one in front included.
	app = openNotebookApp(t, root)
	app.Shell.ShowDesk()
	app.noteViewed(time.Now(), true)
	old, _ := app.sessionFor(library.SheetID(first.key))
	if at := viewed(app, old); !at.Equal(back.Add(time.Minute)) {
		t.Fatalf("When it was viewed should come back with the notebook: %v.", at)
	}
	front := activeSession(t, app)
	if front.key != key || viewed(app, front).IsZero() {
		t.Fatal("The sheet left in front was viewed until the app quit.")
	}
}

// A sheet's information counts its text whether it is open or only in the
// notebook, and names the groups it is filed in, or the trash.
func TestASheetsInformationTellsAllOfIt(t *testing.T) {
	root := t.TempDir()
	app := openNotebookApp(t, root)
	outer := app.NewGroup("", shell.Last)
	inner := app.NewGroup(outer, shell.Last)
	app.RenameGroup(outer, "Novel")
	app.RenameGroup(inner, "Drafts")
	app.NewSheet(inner, shell.Last)
	typeIntoActivePage(t, app, "two words 你好")
	app.summarize()
	app.save()
	key := activeSession(t, app).key
	check := func(app *AppState) string {
		t.Helper()
		session, ok := app.sessionFor(library.SheetID(key))
		if !ok {
			t.Fatal("no sheet")
		}
		name := sheetName(session.page)
		info, ok := app.SheetInfo(name)
		if !ok || info.Characters != 12 || info.CJK != 2 || info.Created.IsZero() || info.Updated.IsZero() {
			t.Fatalf("info = %+v, %v", info, ok)
		}
		if info.Place != "Novel / Drafts" {
			t.Fatalf("place = %q", info.Place)
		}
		return name
	}
	check(app)
	if err := app.Close(); err != nil {
		t.Fatal(err)
	}
	app = openNotebookApp(t, root)
	name := check(app)
	app.TrashSheet(name)
	if info, _ := app.SheetInfo(name); !strings.Contains(info.Place, "Trash") {
		t.Fatalf("place in the trash = %q", info.Place)
	}
	if _, ok := app.SheetInfo("999"); ok {
		t.Fatal("A sheet that is not there tells nothing.")
	}
}

// The information put away, the keyboard is the page's again; shown, what
// is typed and the other commands stay off the page behind it.
func TestTheKeyboardReturnsToThePageFromTheInformation(t *testing.T) {
	app := openNotebookApp(t, t.TempDir())
	app.Shell.ShowDesk()
	tester := ui.NewTester(app.View, 1260, 850)
	frames := func() {
		for range 20 {
			tester.Advance(50 * time.Millisecond)
			tester.Frame()
		}
	}
	frames()
	tester.Type("before")
	frames()
	if err := app.routeCommand(keymap.SheetInfo); err != nil {
		t.Fatal(err)
	}
	frames()
	if !app.Shell.InfoShown() || app.commandState(keymap.ClosePage, "").Enabled || !app.commandState(keymap.SheetInfo, "").Enabled {
		t.Fatal("Shown, the information should leave only its own command.")
	}
	tester.Type("behind")
	frames()
	tester.Key(0, ui.KeyEscape)
	frames()
	tester.Type(" after")
	frames()
	if got := pageText(app); got != "paragraph:before after" {
		t.Fatalf("page = %q", got)
	}
}

// Drawn on the desk, in front, a sheet is viewed, and the notebook says so.
func TestASheetDrawnOnTheDeskIsViewed(t *testing.T) {
	app := openNotebookApp(t, t.TempDir())
	app.Shell.ShowField()
	tester := ui.NewTester(app.View, 1260, 850)
	stored := func() time.Time {
		t.Helper()
		tester.Advance(50 * time.Millisecond)
		tester.Frame()
		tester.Frame()
		if err := app.notebook.saver.Flush(); err != nil {
			t.Fatal(err)
		}
		notebook, err := app.notebook.store.Load()
		if err != nil {
			t.Fatal(err)
		}
		return notebook.Pages[0].Viewed
	}
	if at := stored(); !at.IsZero() {
		t.Fatalf("Behind the field, the sheet is not viewed: %v.", at)
	}
	app.Shell.ShowDesk()
	if stored().IsZero() {
		t.Fatal("On the desk, the sheet is viewed.")
	}
}
