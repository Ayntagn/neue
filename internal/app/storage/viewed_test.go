package storage

import (
	"testing"
	"time"
)

// When a page was last viewed is kept apart from its text: viewing it
// changes nothing else of it, and writing it keeps when it was viewed.
func TestWhenAPageWasViewedIsKept(t *testing.T) {
	root := t.TempDir()
	store := openStore(t, root)
	saver := store.Autosave()
	saver.Page(1, Summary{Title: "Seen"})
	saver.Page(2, Summary{Title: "Unseen"})
	if err := saver.Flush(); err != nil {
		t.Fatal(err)
	}
	before, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !before.Pages[0].Viewed.IsZero() {
		t.Fatalf("A page never viewed has no time: %v.", before.Pages[0].Viewed)
	}
	at := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	saver.Viewed(1, at.Add(-time.Hour))
	saver.Viewed(1, at)
	if err := saver.Flush(); err != nil {
		t.Fatal(err)
	}
	after, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if !after.Pages[0].Viewed.Equal(at) || !after.Pages[1].Viewed.IsZero() {
		t.Fatalf("Only the page viewed should say so, as last told: %v, %v.", after.Pages[0].Viewed, after.Pages[1].Viewed)
	}
	if !after.Pages[0].Updated.Equal(before.Pages[0].Updated) {
		t.Fatal("Viewing a page should not count as changing it.")
	}
	saver.Page(1, Summary{Title: "Changed"})
	if err := saver.Close(); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = openStore(t, root)
	defer store.Close()
	again, err := store.Load()
	if err != nil {
		t.Fatal(err)
	}
	if page := again.Pages[0]; page.Title != "Changed" || !page.Viewed.Equal(at) {
		t.Fatalf("Writing a page should keep when it was viewed: %+v.", page)
	}
}
