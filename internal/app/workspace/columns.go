package workspace

import "slices"

// The open columns, in order, and the one in front. A page opens in a
// column beside the one in front, or comes in front where a column shows
// it already; split, a column's page opens again beside it, at the same
// place, so one page is shown twice, each column going its own way from
// there. Each column keeps its own place, and its page keeps the place
// it was last shown at by any of them, where it opens again once closed.

// Columns returns the open columns, in tree order.
func (w *Workspace) Columns() []Column {
	if w == nil {
		return nil
	}
	tabs := w.allTabs()
	out := make([]Column, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, Column{ID: tab.ColumnID, Page: w.snapshot(tab.SheetID)})
	}
	return out
}

// Opened returns the pages open, each once, in the order their first
// columns stand.
func (w *Workspace) Opened() []PageID {
	if w == nil {
		return nil
	}
	tabs := w.allTabs()
	out := make([]PageID, 0, len(tabs))
	for _, tab := range tabs {
		if !slices.Contains(out, tab.SheetID) {
			out = append(out, tab.SheetID)
		}
	}
	return out
}

// Front returns the column in front.
func (w *Workspace) Front() (ColumnID, bool) {
	col, ok := w.frontColumn()
	return col.id, ok
}

// ColumnPage returns the page an open column shows.
func (w *Workspace) ColumnPage(id ColumnID) (PageID, bool) {
	leaf, idx := w.findTab(id)
	if leaf == nil {
		return 0, false
	}
	return leaf.Tabs[idx].SheetID, true
}

// Place returns where an open column shows its page.
func (w *Workspace) Place(id ColumnID) (Place, bool) {
	leaf, idx := w.findTab(id)
	if leaf == nil {
		return Place{}, false
	}
	return leaf.Tabs[idx].Place, true
}

// SetView records a column's selection, which its page keeps as where it
// was last shown.
func (w *Workspace) SetView(id ColumnID, view ViewState) {
	w.setPlace(id, func(p *Place) { p.View = view })
}

// SetScroll records a column's scroll, which its page keeps as where it
// was last shown.
func (w *Workspace) SetScroll(id ColumnID, scroll ScrollPosition) {
	w.setPlace(id, func(p *Place) { p.Scroll = scroll })
}

func (w *Workspace) setPlace(id ColumnID, set func(*Place)) {
	leaf, idx := w.findTab(id)
	if leaf == nil {
		return
	}
	tab := &leaf.Tabs[idx]
	place := tab.Place
	set(&place)
	if place == tab.Place {
		return
	}
	tab.Place = place
	w.pages[tab.SheetID].left = place
	w.layoutRev++
}

// Open brings a page in front: in its column where one shows it, the
// first, or in a column opened beside the one in front, after it, or last
// with none, at the place the page was last shown.
func (w *Workspace) Open(id PageID) error {
	if w == nil || !w.validPage(id) {
		return ErrPageNotFound
	}
	for _, tab := range w.allTabs() {
		if tab.SheetID == id {
			return w.Focus(tab.ColumnID)
		}
	}
	w.openBesideFront(id, w.pages[id].left)
	return nil
}

// Split opens an open column's page again in a column beside it, at its
// place, and brings that in front.
func (w *Workspace) Split(id ColumnID) (ColumnID, error) {
	leaf, idx := w.findTab(id)
	if w == nil || leaf == nil {
		return 0, ErrColumnNotFound
	}
	from := leaf.Tabs[idx]
	colID := w.newColumn()
	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        w.nextPaneID(),
		Tabs:      []PaneTab{{SheetID: from.SheetID, ColumnID: colID, Place: from.Place}},
		ActiveTab: 0,
	}}
	w.wrapLeaf(leaf.ID, AxisHorizontal, newLeaf, false)
	w.front, w.hasFront = colID, true
	w.layoutRev++
	return colID, nil
}

// openBesideFront opens a new leaf pane beside the focused pane (or last leaf
// when none is focused, or as root when empty) and brings it in front.
func (w *Workspace) openBesideFront(page PageID, place Place) ColumnID {
	colID := w.newColumn()
	newLeaf := &PaneNode{Leaf: &PaneLeaf{
		ID:        w.nextPaneID(),
		Tabs:      []PaneTab{{SheetID: page, ColumnID: colID, Place: place}},
		ActiveTab: 0,
	}}
	if w.root == nil {
		w.root = newLeaf
	} else {
		var anchor PaneID
		if fp, ok := w.FrontPane(); ok {
			anchor = fp
		} else if leaves := w.root.Leaves(); len(leaves) > 0 {
			anchor = leaves[len(leaves)-1].ID
		}
		if parent, ok := w.parentOf(anchor); ok && parent.Strip != nil {
			w.wrapInStrip(anchor, newLeaf, false)
		} else {
			w.wrapLeaf(anchor, AxisHorizontal, newLeaf, false)
		}
	}
	w.front, w.hasFront = colID, true
	w.layoutRev++
	return colID
}

// Focus brings an open column in front (and activates its tab in its pane).
func (w *Workspace) Focus(id ColumnID) error {
	if w == nil {
		return ErrColumnNotFound
	}
	leaf, idx := w.findTab(id)
	if leaf == nil {
		return ErrColumnNotFound
	}
	if !w.hasFront || w.front != id || leaf.ActiveTab != idx {
		leaf.ActiveTab = idx
		w.front, w.hasFront = id, true
		w.layoutRev++
	}
	return nil
}

// Close closes a column, its page keeping the place the column was at.
// Closing the column in front brings the next one in front, then the
// previous, or leaves none in front.
func (w *Workspace) Close(id ColumnID) error {
	leaf, idx := w.findTab(id)
	if w == nil || leaf == nil {
		return ErrColumnNotFound
	}
	return w.closeTabInLeaf(leaf, idx)
}

// ClosePage closes every column showing a page.
func (w *Workspace) ClosePage(id PageID) error {
	if w == nil || !w.validPage(id) {
		return ErrPageNotFound
	}
	for _, tab := range w.allTabs() {
		if tab.SheetID == id {
			if err := w.Close(tab.ColumnID); err != nil {
				return err
			}
		}
	}
	return nil
}

// OpenInPlace shows a page in place of the one in front, as following a
// link does: a page already open is brought forward, and with no column
// in front the page opens.
func (w *Workspace) OpenInPlace(id PageID) error {
	if w == nil || !w.validPage(id) {
		return ErrPageNotFound
	}
	if !w.hasFront {
		return w.Open(id)
	}
	for _, tab := range w.allTabs() {
		if tab.SheetID == id {
			return w.Open(id)
		}
	}
	leaf, idx := w.findTab(w.front)
	if leaf == nil {
		return w.Open(id)
	}
	replaced := leaf.Tabs[idx]
	w.pages[replaced.SheetID].left = replaced.Place
	colID := w.newColumn()
	leaf.Tabs[idx] = PaneTab{SheetID: id, ColumnID: colID, Place: w.pages[id].left}
	leaf.ActiveTab = idx
	w.front, w.hasFront = colID, true
	w.layoutRev++
	return nil
}

// Adjacent returns the column after or before the one in front, round the
// ends.
func (w *Workspace) Adjacent(forward bool) (ColumnID, bool) {
	if w == nil || !w.hasFront {
		return 0, false
	}
	tabs := w.allTabs()
	at := slices.IndexFunc(tabs, func(tab PaneTab) bool { return tab.ColumnID == w.front })
	if at < 0 {
		return 0, false
	}
	n := len(tabs)
	if forward {
		at = (at + 1) % n
	} else {
		at = (at + n - 1) % n
	}
	return tabs[at].ColumnID, true
}

// Navigate brings the adjacent column in front.
func (w *Workspace) Navigate(forward bool) (ColumnID, bool) {
	id, ok := w.Adjacent(forward)
	if !ok {
		return 0, false
	}
	return id, w.Focus(id) == nil
}

func (w *Workspace) newColumn() ColumnID {
	id := w.nextColumn
	w.nextColumn++
	return id
}

func (w *Workspace) frontColumn() (column, bool) {
	if w == nil || !w.hasFront {
		return column{}, false
	}
	leaf, idx := w.findTab(w.front)
	if leaf == nil {
		return column{}, false
	}
	tab := leaf.Tabs[idx]
	return column{id: tab.ColumnID, page: tab.SheetID, place: tab.Place}, true
}
