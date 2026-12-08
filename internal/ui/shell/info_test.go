package shell

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// Pressing the counts at the desk's foot shows the sheet's information,
// and Escape puts it away, leaving the desk as it was.
func TestTheCountsShowTheSheetsInformation(t *testing.T) {
	state, library := libraryState()
	state.Statistics = "3 words"
	now := time.Now()
	library.info = SheetInfo{
		SheetItem: SheetItem{ID: "1", Title: "Chapter", Created: now.AddDate(-2, 0, 0), Updated: now, Words: 1204},
		Place:     "Novel", Characters: 6021,
	}
	tester := ui.NewTester(state.View, 1260, 850)
	settle(tester)
	tester.Click("3 words")
	settle(tester)
	for _, text := range []string{"Sheet Info", "Chapter", "Novel", "Created", "2 years ago", "Last edited", "Last viewed", "No record yet", "1,204", "6,021"} {
		if text == "Sheet Info" {
			if _, ok := tester.Find(text); !ok {
				t.Fatalf("the dialog should be named %q", text)
			}
			continue
		}
		if !tester.HasText(text) {
			t.Fatalf("missing %q in %#v", text, tester.Texts())
		}
	}
	if tester.HasText("CJK characters") || tester.HasText("Tasks") {
		t.Fatal("What a sheet has none of should not be told.")
	}
	tester.Key(0, ui.KeyEscape)
	settle(tester)
	if state.InfoShown() || tester.HasText("No record yet") {
		t.Fatal("Escape should put the information away.")
	}
	if !state.OnDesk() {
		t.Fatal("Escape should go no further than the information.")
	}
}

// The command shows the information of the one sheet selected in the
// field, and puts it away again.
func TestTheInformationIsOfTheSheetSelected(t *testing.T) {
	state, library, _ := onField(t, 1260, 850)
	library.info = SheetInfo{SheetItem: SheetItem{ID: "2", Title: "Notes"}}
	if _, ok := state.InfoSubject(); ok {
		t.Fatal("With nothing selected there is no sheet to tell of.")
	}
	state.field.picked = []string{"group:2"}
	if _, ok := state.InfoSubject(); ok {
		t.Fatal("A group is no sheet.")
	}
	state.field.picked = []string{"sheet:2"}
	state.ToggleInfo()
	if !state.InfoShown() || state.info.sheet.Title != "Notes" {
		t.Fatalf("info = %+v", state.info)
	}
	state.ToggleInfo()
	if state.InfoShown() {
		t.Fatal("The command again should put it away.")
	}
}

func TestAgoTellsTheLargestUnit(t *testing.T) {
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.Local)
	for _, tc := range []struct {
		at   time.Time
		want string
	}{
		{now.Add(-20 * time.Second), "just now"},
		{now.Add(time.Second), "just now"},
		{now.Add(-5 * time.Minute), "5 minutes ago"},
		{now.Add(-20 * time.Hour), "20 hours ago"},
		{now.AddDate(0, 0, -1), "yesterday"},
		{now.AddDate(0, 0, -12), "12 days ago"},
		{now.AddDate(0, 0, -70), "2 months ago"},
		{now.AddDate(-3, 0, 0), "3 years ago"},
	} {
		if got := ago(tc.at, now); got != tc.want {
			t.Errorf("ago(%v) = %q, want %q", tc.at, got, tc.want)
		}
	}
}
