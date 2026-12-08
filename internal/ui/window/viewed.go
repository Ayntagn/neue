package window

import (
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/editor/policies/statistics"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

// sameVisit is how soon a page come back to is still being viewed, as one
// left for a look at another, or for another app.
const sameVisit = 5 * time.Minute

// noteViewed keeps when each page was last viewed: while it is the one in
// front on the desk, in a window that is active. It is kept as a page
// comes in front, so a crash loses no more than how long it stayed, and
// again as it goes. Coming back after a while, the page keeps when it was
// viewed before, which is what its last viewing is while it is in front.
func (a *AppState) noteViewed(now time.Time, active bool) {
	if a == nil || a.Shell == nil || a.notebook != nil && a.notebook.closed {
		return
	}
	var front *sheetSession
	if active && a.Shell.OnDesk() {
		front, _, _ = a.activeSession()
	}
	if front == a.viewing {
		return
	}
	// One deleted meanwhile has nothing left to keep it by.
	if left := a.viewing; left != nil && a.sessions[left.page] == left {
		a.keepViewed(left, now)
	}
	a.viewing = front
	if front != nil {
		if !front.visited || now.Sub(front.viewed) >= sameVisit {
			front.before, front.visited = front.viewed, true
		}
		a.keepViewed(front, now)
	}
}

func (a *AppState) keepViewed(session *sheetSession, at time.Time) {
	session.viewed = at
	if a.notebook != nil {
		a.notebook.saver.Viewed(session.key, at)
	}
}

// SheetInfo is part of shell.Library.
func (a *AppState) SheetInfo(name string) (shell.SheetInfo, bool) {
	if info, ok := a.vaultSheetInfo(name); ok {
		return info, true
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return shell.SheetInfo{}, false
	}
	sheet, ok := a.library.Sheet(library.SheetID(session.key))
	if !ok {
		return shell.SheetInfo{}, false
	}
	items := a.sheetItems([]library.Sheet{sheet})
	if len(items) == 0 {
		return shell.SheetInfo{}, false
	}
	info := shell.SheetInfo{SheetItem: items[0], Place: a.placeOf(sheet), Viewed: session.viewed}
	if session == a.viewing {
		info.Viewed = session.before
	}
	// The text is counted as the desk's foot counts it. One that does not
	// load is for the page itself to report when it is opened.
	if read := a.exportSheet(session).Read; read != nil {
		if snap, err := read(); err == nil && snap != nil {
			counts := statistics.CountsOf(snap.Root())
			info.Words, info.Characters, info.CJK = counts.Words, counts.Characters, counts.CJK
		}
	}
	return info, true
}

// placeOf is where a sheet is filed, as it is told: its group within the
// groups that hold it, or the trash.
func (a *AppState) placeOf(sheet library.Sheet) string {
	if a.library.SheetInTrash(sheet.ID) {
		return locales.Trash()
	}
	var names []string
	for id := sheet.Group; id != 0; {
		group, ok := a.library.Group(id)
		if !ok {
			break
		}
		names = append([]string{a.groupItem(group).Title()}, names...)
		id = group.Parent
	}
	return strings.Join(names, " / ")
}
