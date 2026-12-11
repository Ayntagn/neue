package workspace

import "testing"

func TestDetachedColumnKeepsIdentityPlaceAndSibling(t *testing.T) {
	w, _ := newWorkspace(t, nil)
	first := front(t, w)
	split, err := w.Split(first)
	if err != nil {
		t.Fatal(err)
	}
	w.SetScroll(split, ScrollPosition{Y: 87})
	tab, err := w.DetachColumn(split)
	if err != nil || front(t, w) != first || len(w.Columns()) != 1 {
		t.Fatalf("detaching split changed its sibling: tab=%+v err=%v columns=%v", tab, err, w.Columns())
	}
	// An independently edited layout cannot reclaim a live floating column ID.
	other, err := w.NewPage()
	if err != nil {
		t.Fatal(err)
	}
	tree := w.Tree()
	for _, leaf := range tree.Leaves() {
		if leaf.Tabs[0].SheetID == other {
			leaf.Tabs[0].ColumnID = split
		}
	}
	w.SetTree(tree)
	if _, occupied := w.ColumnPage(split); occupied {
		t.Fatal("a different page took the floating column's identity")
	}
	if err := w.AttachColumn(tab); err != nil || front(t, w) != split {
		t.Fatalf("dock did not restore the original column: %v", err)
	}
	if p, ok := w.Place(split); !ok || p.Scroll.Y != 87 {
		t.Fatalf("lost detached reading position: %+v", p)
	}
	if err := w.AttachColumn(tab); err == nil || len(w.Columns()) != 3 {
		t.Fatal("replaying a dock must not duplicate or replace a column")
	}
}

func TestNewDetachedTabNeverReplacesDeskAndCannotResurrectAfterClose(t *testing.T) {
	w, _ := newWorkspace(t, nil)
	initial := front(t, w)
	page, err := w.CreatePage()
	if err != nil {
		t.Fatal(err)
	}
	tab, err := w.NewDetachedTab(page)
	if err != nil || front(t, w) != initial || len(w.Columns()) != 1 {
		t.Fatalf("opening detached disturbed the Desk: %+v, %v", tab, err)
	}
	tab.Place.Scroll.Y = 42
	w.ReleaseDetachedTab(tab)
	if err := w.AttachColumn(tab); err == nil {
		t.Fatal("dismissed floating view could be reattached by a stale callback")
	}
	if err := w.Open(page); err != nil {
		t.Fatal(err)
	}
	if place, _ := w.Place(front(t, w)); place != tab.Place {
		t.Fatal("reopening lost the last floating viewport")
	}
}
