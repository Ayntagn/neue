package workspace

// DetachColumn takes just the named view out of the Desk, without releasing
// its session, column identity, reading position, or any sibling view.
func (w *Workspace) DetachColumn(col ColumnID) (PaneTab, error) {
	leaf, index := w.findTab(col)
	if leaf == nil {
		return PaneTab{}, ErrColumnNotFound
	}
	tab := leaf.Tabs[index]
	if err := w.closeTabInLeaf(leaf, index); err != nil {
		return PaneTab{}, err
	}
	return w.reserveTab(tab), nil
}

// NewDetachedTab creates a view of a retained page without opening or
// replacing anything in the Desk. Its ID is allocated by the same sequence.
func (w *Workspace) NewDetachedTab(id PageID) (PaneTab, error) {
	if w == nil || !w.validPage(id) {
		return PaneTab{}, ErrPageNotFound
	}
	return w.reserveTab(PaneTab{ColumnID: w.newColumn(), SheetID: id, Place: w.pages[id].left}), nil
}

func (w *Workspace) reserveTab(tab PaneTab) PaneTab {
	if w.detached == nil {
		w.detached = make(map[ColumnID]PageID)
	}
	w.detached[tab.ColumnID] = tab.SheetID
	return tab
}

// AttachColumn consumes a detached view and inserts it beside the front view.
func (w *Workspace) AttachColumn(tab PaneTab) error {
	if w == nil || !w.validPage(tab.SheetID) {
		return ErrPageNotFound
	}
	if page, ok := w.detached[tab.ColumnID]; !ok || page != tab.SheetID {
		return ErrColumnNotFound
	}
	delete(w.detached, tab.ColumnID)
	w.attachBesideFront(tab)
	return nil
}

// ReleaseDetachedTab closes a detached view; its page may have other views.
func (w *Workspace) ReleaseDetachedTab(tab PaneTab) {
	if page, ok := w.detached[tab.ColumnID]; ok && page == tab.SheetID {
		delete(w.detached, tab.ColumnID)
		if p := &w.pages[page]; p.left != tab.Place {
			p.left = tab.Place
			w.layoutRev++
		}
	}
}
