package window

import (
	"math"
	"strings"
	"time"

	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	fileTreeDragThreshold = 4
	fileTreeSpringDelay   = 500 * time.Millisecond
	fileTreeScrollEdge    = 24
	fileTreeScrollSpeed   = 520 // points per second at the edge
)

type fileTreeDrag struct {
	row            fileTreeRow
	root           string
	startX, startY float32
	x, y           float32
	mods           ui.Modifiers
	clicks         int
	active         bool
	overDesk       bool
	destination    string
	valid          bool
	springFolder   string
	springAt       time.Time
	springOpened   map[string]bool
	lastScroll     time.Time
}

func fileTreeValidDestination(row fileTreeRow, rel string) bool {
	if rel == noteRelDir(row.RelPath) {
		return false
	}
	switch row.Kind {
	case fileTreeRowNote:
		return true
	case fileTreeRowFolder:
		return rel != row.RelPath && !strings.HasPrefix(rel, row.RelPath+"/")
	default:
		return false
	}
}

// The scroll viewport owns the press so a dragged row can scroll out of the
// virtualized list without losing pointer capture.
func (a *AppState) handleFileTreePointer(c *ui.Context, ev ui.InputEvent, rows []fileTreeRow, layout fileTreeListLayout) bool {
	ft := &a.fileTree
	viewport := ft.scroll.Bounds(c)
	x, y := viewport.X+ev.X, viewport.Y+ev.Y
	d := ft.drag
	switch ev.Kind {
	case ui.InputPointerDown:
		if ev.Button != 0 || ft.edit != nil || ft.confirmTrash != nil {
			return false
		}
		i := layout.rowAt(ev.Y + ft.scroll.Y)
		if i < 0 || i >= len(rows) {
			ft.selectedIdx = -1
			return false
		}
		row := rows[i]
		if row.Kind != fileTreeRowFolder && row.Kind != fileTreeRowNote {
			return false
		}
		ft.selectedIdx = i
		ft.focusList, ft.focusSearch = true, false
		ft.drag = &fileTreeDrag{
			row: row, root: ft.vaultRoot, startX: x, startY: y, x: x, y: y,
			mods: ev.Mods, clicks: ev.Clicks,
		}
		a.markMenuDirty()
		return true
	case ui.InputPointerMove:
		if d == nil {
			return false
		}
		if !d.active {
			d.active = math.Hypot(float64(x-d.startX), float64(y-d.startY)) >= fileTreeDragThreshold
		}
		if d.active {
			d.x, d.y = x, y
			a.updateFileTreeDragTarget(ev.Time, viewport, rows, layout)
		}
		return true
	case ui.InputPointerUp:
		if d == nil || ev.Button != 0 {
			return false
		}
		if ev.Canceled || d.root != ft.vaultRoot {
			a.cancelFileTreeDrag()
			return true
		}
		d.x, d.y = x, y
		d.active = d.active || math.Hypot(float64(x-d.startX), float64(y-d.startY)) >= fileTreeDragThreshold
		if !d.active {
			ft.drag = nil
			a.markMenuDirty()
			if a.pointInFileTreeWindow(x, y) {
				mode := openModeFromMods(d.mods)
				a.fileTreeOpenRow(d.row, mode, mode == openInPlace && d.clicks >= 2)
			}
			return true
		}
		a.updateFileTreeDragTarget(ev.Time, viewport, rows, layout)
		var kept string
		if d.valid && a.fileTreeMove(d.row, d.destination) {
			kept = d.destination
		} else if !a.pointInFileTreeWindow(x, y) {
			a.commitFileTreeNoteDrag()
		}
		a.collapseFileTreeSpringFolders(kept)
		a.cancelFileTreeNoteDrag()
		ft.drag = nil
		a.markMenuDirty()
		return true
	}
	return false
}

func (a *AppState) updateFileTreeDragTarget(now time.Time, viewport ui.Rect, rows []fileTreeRow, layout fileTreeListLayout) {
	ft := &a.fileTree
	d := ft.drag
	d.destination, d.valid = "", false
	if !a.pointInFileTreeWindow(d.x, d.y) {
		a.collapseFileTreeSpringFolders("")
		d.springFolder = ""
		d.lastScroll = time.Time{}
		if d.row.Kind == fileTreeRowNote {
			if !ft.deskDrag {
				a.beginFileTreeNoteDrag(d.row.AbsPath, d.row.Name)
			}
			a.updateFileTreeDragAt(d.x, d.y)
			d.overDesk = true
		}
		return
	}
	if d.overDesk {
		a.updateFileTreeDragAt(d.x, d.y)
		d.overDesk = false
	}

	if !fileTreePointIn(d.x, d.y, viewport) {
		d.springFolder = ""
		return
	}
	if i := layout.rowAt(d.y - viewport.Y + ft.scroll.Y); i >= 0 && i < len(rows) {
		row := rows[i]
		switch row.Kind {
		case fileTreeRowFolder:
			d.destination = row.RelPath
		case fileTreeRowNote:
			d.destination = noteRelDir(row.RelPath)
		default:
			d.springFolder = ""
			return
		}
	}
	d.valid = fileTreeValidDestination(d.row, d.destination)

	spring := ""
	if d.valid && !ft.expanded[d.destination] {
		spring = d.destination
	}
	if spring != d.springFolder {
		d.springFolder, d.springAt = spring, now.Add(fileTreeSpringDelay)
	}
}

func (a *AppState) advanceFileTreeDrag(c *ui.Context, viewport ui.Rect, rows []fileTreeRow, layout fileTreeListLayout) {
	ft := &a.fileTree
	d := ft.drag
	if d == nil || !d.active {
		return
	}
	now := c.Now()
	if fileTreePointIn(d.x, d.y, viewport) {
		y := d.y - viewport.Y
		proximity := max(0, 1-(viewport.H-y)/fileTreeScrollEdge) - max(0, 1-y/fileTreeScrollEdge)
		if proximity < 0 && ft.scroll.Y > 0 || proximity > 0 && ft.scroll.Y < ft.scroll.MaxY {
			elapsed := min(now.Sub(d.lastScroll), 50*time.Millisecond)
			if d.lastScroll.IsZero() {
				elapsed = 0
			}
			ft.scroll.Y = min(max(0, ft.scroll.Y+proximity*fileTreeScrollSpeed*float32(elapsed.Seconds())), ft.scroll.MaxY)
			c.AnimationFrame()
		}
		d.lastScroll = now
	} else {
		d.lastScroll = time.Time{}
	}
	// Recheck as the list scrolls or a folder expands under a still pointer.
	if a.pointInFileTreeWindow(d.x, d.y) {
		a.updateFileTreeDragTarget(now, viewport, rows, layout)
	}
	if d.springFolder != "" {
		if wait := d.springAt.Sub(now); wait > 0 {
			c.After(wait)
		} else {
			if d.springOpened == nil {
				d.springOpened = map[string]bool{}
			}
			d.springOpened[d.springFolder] = true
			a.setFileTreeFolderExpanded(d.springFolder, true)
			d.springFolder = ""
		}
	}
}

func fileTreePointIn(x, y float32, box ui.Rect) bool {
	return x >= box.X && y >= box.Y && x < box.X+box.W && y < box.Y+box.H
}

func (a *AppState) collapseFileTreeSpringFolders(keep string) {
	if d := a.fileTree.drag; d != nil {
		for rel := range d.springOpened {
			if keep != rel && !strings.HasPrefix(keep, rel+"/") {
				a.setFileTreeFolderExpanded(rel, false)
			}
		}
		clear(d.springOpened)
	}
}

func (a *AppState) cancelFileTreeDrag() {
	a.collapseFileTreeSpringFolders("")
	if a.fileTree.drag != nil {
		a.fileTree.drag = nil
		a.markMenuDirty()
	}
	a.cancelFileTreeNoteDrag()
}

func (a *AppState) beginFileTreeNoteDrag(absPath, title string) {
	if a == nil || a.Shell == nil || absPath == "" {
		return
	}
	a.fileTree.deskDrag = true
	a.Shell.BeginExternalSheetDrag(a.diskSheetID(absPath), title)
	a.redraw()
}

func (a *AppState) updateFileTreeNoteDrag(deskX, deskY float32) {
	if a.fileTree.deskDrag {
		a.Shell.UpdateExternalSheetDrag(deskX, deskY)
		a.redraw()
	}
}

func (a *AppState) commitFileTreeNoteDrag() bool {
	if !a.fileTree.deskDrag {
		return false
	}
	a.fileTree.deskDrag = false
	ok := a.Shell.CommitExternalSheetDragResolved(func(id string) string {
		path, ok := a.diskPathForSheetID(id)
		if !ok {
			return ""
		}
		sess, err := a.prepareDiskOpen(path)
		if err != nil {
			a.postFileTreeToast(locales.CouldntOpenNote(), fileTreeToastError)
			return ""
		}
		return sheetName(sess.page)
	})
	if ok {
		a.revealMainWindow(true)
	}
	a.redraw()
	return ok
}

func (a *AppState) cancelFileTreeNoteDrag() {
	if a.fileTree.deskDrag {
		a.fileTree.deskDrag = false
		a.Shell.CancelExternalSheetDrag()
		a.redraw()
	}
}

func (a *AppState) fileTreeWindowBounds() (x, y, w, h float32, ok bool) {
	if a.fileTree.winBoundsHook != nil {
		return a.fileTree.winBoundsHook()
	}
	if win := a.fileTree.win; win != nil && !win.IsDestroyed() {
		b := win.Bounds()
		return float32(b.X), float32(b.Y), float32(b.Width), float32(b.Height), b.Width > 0 && b.Height > 0
	}
	w, h = a.fileTree.width, a.fileTree.height
	return 0, 0, w, h, w > 0 && h > 0
}

func (a *AppState) mainWindowBounds() (x, y, w, h float32, ok bool) {
	if a.fileTree.mainBoundsHook != nil {
		return a.fileTree.mainBoundsHook()
	}
	if w := a.mainWindow; w != nil && !w.IsDestroyed() {
		b := w.Bounds()
		return float32(b.X), float32(b.Y), float32(b.Width), float32(b.Height), b.Width > 0 && b.Height > 0
	}
	return 0, 0, 0, 0, false
}

func (a *AppState) pointInFileTreeWindow(winX, winY float32) bool {
	_, _, w, h, ok := a.fileTreeWindowBounds()
	return ok && fileTreePointIn(winX, winY, ui.Rect{W: w, H: h})
}

func (a *AppState) mapFileTreePointToDesk(winX, winY float32) (float32, float32) {
	fx, fy, _, _, from := a.fileTreeWindowBounds()
	mx, my, _, _, to := a.mainWindowBounds()
	if from && to {
		return (fx - mx) + winX, (fy - my) + winY
	}
	return winX, winY
}

func (a *AppState) updateFileTreeDragAt(winX, winY float32) {
	if a.pointInFileTreeWindow(winX, winY) {
		a.updateFileTreeNoteDrag(-10000, -10000)
		return
	}
	deskX, deskY := a.mapFileTreePointToDesk(winX, winY)
	a.updateFileTreeNoteDrag(deskX, deskY)
}
