package window

import (
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	fileTreeDefaultW       = 300
	fileTreeDefaultH       = 620
	fileTreeMinW           = 240
	fileTreeMinH           = 360
	fileTreeMaxW           = 480
	fileTreeGapFromMain    = 12
	fileTreeRowHeight      = float32(26)
	fileTreeIndentPerLevel = float32(14)
	fileTreeOverscanRows   = 12
	fileTreeFilterDebounce = 80 * time.Millisecond
	fileTreeFilterCap      = 500
)

type fileTreeRowKind uint8

const (
	fileTreeRowFolder fileTreeRowKind = iota
	fileTreeRowNote
	fileTreeRowShowAll
)

type fileTreeRow struct {
	Kind        fileTreeRowKind
	Depth       int
	Name        string
	RelPath     string
	AbsPath     string
	Breadcrumb  string
	NoteCount   int
	Expanded    bool
	HasChildren bool
}

type fileTreeState struct {
	win             *mygo.Window
	winPtr          atomic.Pointer[mygo.Window]
	focused         bool
	vaultRoot       string
	expanded        map[string]bool
	expandedRev     uint64
	rows            []fileTreeRow
	rowsVaultRoot   string
	rowsVaultRev    uint64
	rowsExpandedRev uint64
	rowsQuery       string
	rowsLimit       int
	filterInput     string
	filterApplied   string
	filterChangedAt time.Time
	filterPending   bool
	filterLimit     int
	filterHasMore   bool
	selectedIdx     int
	scroll          ui.ScrollState
	focusSearch     bool
	lastSyncedNote  string
	dragPending       bool
	dragActive        bool
	suppressNextClick bool
	dragSheetID       string
	dragTitle         string
	dragAbsPath       string
	dragStartX        float32
	dragStartY        float32
	winBoundsHook     func() (x, y, w, h float32, ok bool)
	mainBoundsHook    func() (x, y, w, h float32, ok bool)
}

func (a *AppState) fileTreeOpen() bool {
	return a != nil && a.fileTree.win != nil && !a.fileTree.win.IsDestroyed()
}

func (a *AppState) isFileTreeFocused() bool {
	if a == nil {
		return false
	}
	if a.fileTree.win != nil && !a.fileTree.win.IsDestroyed() {
		return a.fileTree.focused || a.fileTree.win.IsFocused() || mygo.FocusedWindow() == a.fileTree.win
	}
	return a.fileTree.focused
}

func (a *AppState) isFileTreeWindow(w *mygo.Window) bool {
	if a == nil {
		return false
	}
	if w != nil {
		return a.fileTree.win != nil && !a.fileTree.win.IsDestroyed() && w == a.fileTree.win
	}
	return a.isFileTreeFocused()
}

func (a *AppState) handleFileTreeMenuCommand(id keymap.CommandID, w *mygo.Window) bool {
	if !a.isFileTreeWindow(w) {
		return false
	}
	switch id {
	case keymap.ClosePage:
		a.CloseFileTree()
		return true
	case keymap.FindInSheet:
		a.fileTree.focusSearch = true
		if a.fileTree.win != nil && !a.fileTree.win.IsDestroyed() {
			a.fileTree.win.Invalidate()
		}
		return true
	case keymap.ToggleFileTree:
		a.CloseFileTree()
		return true
	}
	return false
}

func (a *AppState) syncFileTreeShellState() {
	if a != nil && a.Shell != nil {
		a.Shell.FileTreeOpen = a.fileTreeOpen()
	}
}

// ToggleFileTree shows or hides the independent floating Desk file tree window.
func (a *AppState) ToggleFileTree() {
	if a == nil {
		return
	}
	if a.fileTreeOpen() {
		a.CloseFileTree()
		return
	}
	a.OpenFileTree()
}

// OpenFileTree opens (or focuses) the independent floating file tree window.
func (a *AppState) OpenFileTree() {
	if a == nil {
		return
	}
	if w := a.fileTree.win; w != nil && !w.IsDestroyed() {
		w.Restore()
		w.Focus()
		a.syncFileTreeShellState()
		return
	}
	a.ensureFileTreeVault()
	a.syncFileTreeActiveNoteExpansion()

	bg := colorHex(a.Shell.Settings.Semantic().Surface.Elevated)
	opts := mygo.WindowOptions{
		Title:                locales.FileTreeTitle(),
		Width:                fileTreeDefaultW,
		Height:               fileTreeDefaultH,
		MinWidth:             fileTreeMinW,
		MinHeight:            fileTreeMinH,
		MaxWidth:             fileTreeMaxW,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: &mygo.Point{X: 10, Y: 8},
		StateKey:             "object-n-a.filetree",
		Content:              ui.View(a.fileTreeView),
		BackgroundColor:      bg,
	}
	if pos := a.computeFileTreeInitialPosition(); pos != nil {
		opts.Position = pos
	}

	win := mygo.NewWindow(opts)
	win.OnFocus(func() {
		a.fileTree.focused = true
		a.markMenuDirty()
		a.syncMenu()
	})
	win.OnBlur(func() {
		a.fileTree.focused = false
		a.markMenuDirty()
		a.syncMenu()
	})
	win.OnClose(func(*mygo.CloseEvent) {
		a.fileTree.win = nil
		a.fileTree.winPtr.Store(nil)
		a.fileTree.focused = false
		a.syncFileTreeShellState()
		a.markMenuDirty()
		a.syncMenu()
		a.redraw()
	})
	win.OnClosed(func() {
		a.fileTree.win = nil
		a.fileTree.winPtr.Store(nil)
		a.fileTree.focused = false
		a.syncFileTreeShellState()
		a.markMenuDirty()
		a.syncMenu()
		a.redraw()
	})
	a.fileTree.win = win
	a.fileTree.winPtr.Store(win)
	a.syncFileTreeShellState()
	a.markMenuDirty()
	a.redraw()
}

// CloseFileTree destroys ONLY the floating file tree window (never quits the app).
func (a *AppState) CloseFileTree() {
	if a == nil {
		return
	}
	a.cancelFileTreeNoteDrag()
	w := a.fileTree.win
	a.fileTree.win = nil
	a.fileTree.winPtr.Store(nil)
	a.fileTree.focused = false
	a.syncFileTreeShellState()
	a.markMenuDirty()
	a.syncMenu()
	if w != nil && !w.IsDestroyed() {
		w.Destroy()
	}
	a.redraw()
}

func (a *AppState) computeFileTreeInitialPosition() *mygo.Point {
	if a == nil || a.mainWindow == nil || a.mainWindow.IsDestroyed() {
		return nil
	}
	mb := a.mainWindow.Bounds()
	if mb.Width <= 0 || mb.Height <= 0 {
		return nil
	}
	x := mb.X - fileTreeDefaultW - fileTreeGapFromMain
	y := mb.Y
	disp := mygo.Screen.DisplayMatching(mb)
	wa := disp.WorkArea
	if wa.Width > 0 && wa.Height > 0 {
		if x < wa.X {
			x = mb.X + 16
			y = mb.Y + 56
		}
		if x+fileTreeDefaultW > wa.X+wa.Width {
			x = max(wa.X, wa.X+wa.Width-fileTreeDefaultW)
		}
		if y+fileTreeDefaultH > wa.Y+wa.Height {
			y = max(wa.Y, wa.Y+wa.Height-fileTreeDefaultH)
		}
		if y < wa.Y {
			y = wa.Y
		}
	} else if x < 0 {
		x = mb.X + 16
		y = mb.Y + 56
	}
	return &mygo.Point{X: x, Y: y}
}

func (a *AppState) ensureFileTreeVault() string {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return ""
	}
	vaults := a.vault.mgr.Vaults()
	if len(vaults) == 0 {
		a.fileTree.vaultRoot = ""
		return ""
	}
	if a.fileTree.vaultRoot != "" {
		for _, v := range vaults {
			if v.Root == a.fileTree.vaultRoot {
				return v.Root
			}
		}
	}
	if active := a.activeVaultRoot(); active != "" {
		a.fileTree.vaultRoot = active
		return active
	}
	a.fileTree.vaultRoot = vaults[0].Root
	return a.fileTree.vaultRoot
}

func (a *AppState) setFileTreeVault(root string) {
	if a == nil || root == a.fileTree.vaultRoot {
		return
	}
	a.fileTree.vaultRoot = root
	a.fileTree.expanded = map[string]bool{}
	a.fileTree.expandedRev++
	a.fileTree.selectedIdx = 0
	a.fileTree.scroll.Y = 0
	a.fileTree.filterLimit = fileTreeFilterCap
	a.fileTree.lastSyncedNote = ""
	a.syncFileTreeActiveNoteExpansion()
	a.redraw()
}

func (a *AppState) toggleFileTreeFolder(relFolder string) {
	if a == nil || relFolder == "" {
		return
	}
	if a.fileTree.expanded == nil {
		a.fileTree.expanded = map[string]bool{}
	}
	if a.fileTree.expanded[relFolder] {
		delete(a.fileTree.expanded, relFolder)
	} else {
		a.fileTree.expanded[relFolder] = true
	}
	a.fileTree.expandedRev++
}

func (a *AppState) setFileTreeFolderExpanded(relFolder string, expanded bool) {
	if a == nil || relFolder == "" {
		return
	}
	if a.fileTree.expanded == nil {
		a.fileTree.expanded = map[string]bool{}
	}
	if a.fileTree.expanded[relFolder] == expanded {
		return
	}
	if expanded {
		a.fileTree.expanded[relFolder] = true
	} else {
		delete(a.fileTree.expanded, relFolder)
	}
	a.fileTree.expandedRev++
}

func (a *AppState) activeDiskNotePath() string {
	sess, _, ok := a.activeSession()
	if !ok || !a.isDiskSession(sess) || sess.diskPath == "" {
		return ""
	}
	return canonicalDiskKey(sess.diskPath)
}

func (a *AppState) syncFileTreeActiveNoteExpansion() {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return
	}
	sess, _, ok := a.activeSession()
	if !ok || !a.isDiskSession(sess) || sess.diskPath == "" {
		return
	}
	canon := canonicalDiskKey(sess.diskPath)
	if canon == a.fileTree.lastSyncedNote {
		return
	}
	a.fileTree.lastSyncedNote = canon
	v, ok := a.vault.mgr.VaultForPath(sess.diskPath)
	if !ok {
		return
	}
	if a.fileTree.vaultRoot == "" {
		a.fileTree.vaultRoot = v.Root
	}
	if v.Root != a.fileTree.vaultRoot {
		return
	}
	rel, err := filepath.Rel(v.Root, sess.diskPath)
	if err != nil {
		return
	}
	rel = filepath.ToSlash(rel)
	dir := noteRelDir(rel)
	if dir == "" {
		return
	}
	if a.fileTree.expanded == nil {
		a.fileTree.expanded = map[string]bool{}
	}
	parts := strings.Split(dir, "/")
	changed := false
	cur := ""
	for _, p := range parts {
		if p == "" || p == "." {
			continue
		}
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		if !a.fileTree.expanded[cur] {
			a.fileTree.expanded[cur] = true
			changed = true
		}
	}
	if changed {
		a.fileTree.expandedRev++
	}
}

// materializeFileTreeRows lazily builds the flat visible row slice for the
// active vault. Only root folders/notes and children of expanded folders are
// fetched via O(1) VaultIndex.ChildSubfolders / DirectNotesMeta (zero disk I/O).
func (a *AppState) materializeFileTreeRows() []fileTreeRow {
	if a == nil || a.vault == nil || a.vault.index == nil {
		return nil
	}
	root := a.ensureFileTreeVault()
	if root == "" {
		a.fileTree.rows = nil
		return nil
	}
	rev := a.vaultRev()
	ft := &a.fileTree
	query := strings.TrimSpace(ft.filterApplied)
	pageLimit := ft.filterLimit
	if pageLimit <= 0 {
		pageLimit = fileTreeFilterCap
	}
	if ft.rowsVaultRoot == root &&
		ft.rowsVaultRev == rev &&
		ft.rowsExpandedRev == ft.expandedRev &&
		ft.rowsQuery == query &&
		ft.rowsLimit == pageLimit {
		return ft.rows
	}

	ft.rowsVaultRoot = root
	ft.rowsVaultRev = rev
	ft.rowsExpandedRev = ft.expandedRev
	ft.rowsQuery = query
	ft.rowsLimit = pageLimit

	if query != "" {
		ft.rows = a.buildFileTreeFilterRows(root, query, pageLimit)
	} else {
		ft.filterHasMore = false
		ft.rows = a.buildFileTreeLazyRows(root)
	}
	if ft.selectedIdx >= len(ft.rows) {
		ft.selectedIdx = max(0, len(ft.rows)-1)
	}
	return ft.rows
}

func (a *AppState) buildFileTreeLazyRows(vaultRoot string) []fileTreeRow {
	var rows []fileTreeRow
	var walk func(parentRel string, depth int)
	walk = func(parentRel string, depth int) {
		subfolders := a.vault.index.ChildSubfolders(vaultRoot, parentRel)
		slices.SortFunc(subfolders, func(x, y vault.SubfolderSummary) int {
			return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
		for _, sf := range subfolders {
			exp := a.fileTree.expanded[sf.RelPath]
			rows = append(rows, fileTreeRow{
				Kind:        fileTreeRowFolder,
				Depth:       depth,
				Name:        sf.Name,
				RelPath:     sf.RelPath,
				NoteCount:   sf.NoteCount,
				Expanded:    exp,
				HasChildren: sf.HasChildren || sf.NoteCount > 0,
			})
			if exp {
				walk(sf.RelPath, depth+1)
			}
		}
		notes := a.vault.index.DirectNotesMeta(vaultRoot, parentRel)
		for _, n := range notes {
			name := n.Title
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(n.Path), filepath.Ext(n.Path))
			}
			rows = append(rows, fileTreeRow{
				Kind:    fileTreeRowNote,
				Depth:   depth,
				Name:    name,
				RelPath: n.RelPath,
				AbsPath: n.Path,
			})
		}
	}
	walk("", 0)
	return rows
}

func (a *AppState) buildFileTreeFilterRows(vaultRoot, query string, pageLimit int) []fileTreeRow {
	if pageLimit <= 0 {
		pageLimit = fileTreeFilterCap
	}
	limit := pageLimit + 1
	var out []fileTreeRow
	seen := map[string]bool{}

	if a.vault.backend != nil {
		if fuzzy, err := a.vault.backend.FuzzyPaths(vaultRoot, query, limit); err == nil && len(fuzzy) > 0 {
			for _, hit := range fuzzy {
				abs := filepath.Join(vaultRoot, filepath.FromSlash(hit.RelPath))
				if seen[abs] {
					continue
				}
				seen[abs] = true
				name := hit.Title
				if name == "" {
					name = strings.TrimSuffix(filepath.Base(abs), filepath.Ext(abs))
				}
				out = append(out, fileTreeRow{
					Kind:       fileTreeRowNote,
					Name:       name,
					RelPath:    hit.RelPath,
					AbsPath:    abs,
					Breadcrumb: noteRelDir(hit.RelPath),
				})
			}
		}
	}

	if len(out) == 0 {
		hits := a.vault.index.SearchWithFolderScope(query, vaultRoot, "", limit)
		for _, hit := range hits {
			if seen[hit.Path] {
				continue
			}
			seen[hit.Path] = true
			name := hit.Title
			if name == "" {
				name = strings.TrimSuffix(filepath.Base(hit.Path), filepath.Ext(hit.Path))
			}
			out = append(out, fileTreeRow{
				Kind:       fileTreeRowNote,
				Name:       name,
				RelPath:    hit.RelPath,
				AbsPath:    hit.Path,
				Breadcrumb: noteRelDir(hit.RelPath),
			})
		}
	}

	hasMore := len(out) > pageLimit
	a.fileTree.filterHasMore = hasMore
	if hasMore {
		out = out[:pageLimit]
		out = append(out, fileTreeRow{
			Kind: fileTreeRowShowAll,
			Name: locales.FileTreeShowAll(components.Thousands(pageLimit) + "+"),
		})
	}
	return out
}

// flushFileTreeFilter immediately applies any pending debounced filter query
// and returns the up-to-date rows with selectedIdx clamped in bounds.
func (a *AppState) flushFileTreeFilter() []fileTreeRow {
	if a == nil {
		return nil
	}
	ft := &a.fileTree
	if ft.filterPending || ft.filterApplied != ft.filterInput {
		ft.filterApplied = ft.filterInput
		ft.filterPending = false
		ft.filterLimit = fileTreeFilterCap
		ft.selectedIdx = 0
		ft.scroll.Y = 0
	}
	rows := a.materializeFileTreeRows()
	if len(rows) == 0 {
		ft.selectedIdx = 0
		return rows
	}
	ft.selectedIdx = min(max(ft.selectedIdx, 0), len(rows)-1)
	return rows
}

func (a *AppState) activateSelectedFileTreeRow(mode diskOpenMode) bool {
	rows := a.flushFileTreeFilter()
	if len(rows) == 0 {
		return false
	}
	ft := &a.fileTree
	idx := min(max(ft.selectedIdx, 0), len(rows)-1)
	ft.selectedIdx = idx
	a.fileTreeOpenRow(rows[idx], mode)
	return true
}

func (a *AppState) fileTreeCreateNote() {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return
	}
	root := a.ensureFileTreeVault()
	if root == "" {
		a.openVaultDialog()
		return
	}
	targetDir := root
	ft := &a.fileTree
	if ft.selectedIdx >= 0 && ft.selectedIdx < len(ft.rows) {
		row := ft.rows[ft.selectedIdx]
		switch row.Kind {
		case fileTreeRowFolder:
			if row.RelPath != "" {
				targetDir = filepath.Join(root, filepath.FromSlash(row.RelPath))
				a.setFileTreeFolderExpanded(row.RelPath, true)
			}
		case fileTreeRowNote:
			if row.AbsPath != "" {
				targetDir = filepath.Dir(row.AbsPath)
			}
		}
	}
	createdPath, _, err := a.vault.mgr.CreateNoteInDir(targetDir, locales.Untitled(), "")
	if err != nil {
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	if _, err := a.openDiskFileWithMode(createdPath, openInPlace); err != nil {
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	a.ensureMainWindowVisible()
}

func (a *AppState) revealPathInFileTree(absPath string) bool {
	if a == nil || absPath == "" || a.vault == nil || a.vault.mgr == nil {
		return false
	}
	v, ok := a.vault.mgr.VaultForPath(absPath)
	if !ok {
		return false
	}
	st, statErr := os.Stat(absPath)
	if statErr != nil {
		return false
	}
	canon := canonicalDiskKey(absPath)
	a.fileTree.vaultRoot = v.Root
	rel, relErr := filepath.Rel(v.Root, absPath)
	if relErr != nil {
		return false
	}
	relSlash := filepath.ToSlash(filepath.Clean(rel))
	if relSlash == "." {
		relSlash = ""
	}
	expandDir := noteRelDir(relSlash)
	if expandDir != "" {
		if a.fileTree.expanded == nil {
			a.fileTree.expanded = map[string]bool{}
		}
		cur := ""
		changed := false
		for _, p := range strings.Split(expandDir, "/") {
			if p == "" || p == "." {
				continue
			}
			if cur == "" {
				cur = p
			} else {
				cur += "/" + p
			}
			if !a.fileTree.expanded[cur] {
				a.fileTree.expanded[cur] = true
				changed = true
			}
		}
		if changed {
			a.fileTree.expandedRev++
		}
	}
	a.fileTree.filterInput = ""
	a.fileTree.filterApplied = ""
	a.fileTree.filterPending = false
	rows := a.materializeFileTreeRows()

	found := false
	if st.IsDir() {
		if relSlash == "" {
			// Vault root itself.
			a.fileTree.selectedIdx = 0
			a.fileTree.scroll.Y = 0
			found = true
		} else {
			for i, r := range rows {
				if r.Kind != fileTreeRowFolder {
					continue
				}
				folderRel := filepath.ToSlash(filepath.Clean(r.RelPath))
				folderAbs := filepath.Join(v.Root, filepath.FromSlash(r.RelPath))
				if folderRel == relSlash || canonicalDiskKey(folderAbs) == canon {
					a.fileTree.selectedIdx = i
					a.fileTree.scroll.Y = max(0, float32(i)*fileTreeRowHeight-4*fileTreeRowHeight)
					found = true
					break
				}
			}
		}
	} else {
		for i, r := range rows {
			if r.Kind == fileTreeRowNote && canonicalDiskKey(r.AbsPath) == canon {
				a.fileTree.selectedIdx = i
				a.fileTree.scroll.Y = max(0, float32(i)*fileTreeRowHeight-4*fileTreeRowHeight)
				found = true
				break
			}
		}
	}
	if !found {
		return false
	}
	if a.running || a.mainWindow != nil {
		a.OpenFileTree()
	}
	a.redraw()
	return true
}

func (a *AppState) beginFileTreeNoteDrag(absPath, title string) {
	if a == nil || a.Shell == nil || absPath == "" {
		return
	}
	sheetID := a.diskSheetID(absPath)
	ft := &a.fileTree
	ft.dragPending = false
	ft.dragActive = true
	ft.dragSheetID = sheetID
	ft.dragTitle = title
	ft.dragAbsPath = absPath
	a.Shell.BeginExternalSheetDrag(sheetID, title)
	a.redraw()
}

func (a *AppState) updateFileTreeNoteDrag(deskX, deskY float32) {
	if a == nil || a.Shell == nil || !a.fileTree.dragActive {
		return
	}
	a.Shell.UpdateExternalSheetDrag(deskX, deskY)
	a.redraw()
}

func (a *AppState) commitFileTreeNoteDrag() bool {
	if a == nil || a.Shell == nil || !a.fileTree.dragActive {
		return false
	}
	ft := &a.fileTree
	ft.dragPending = false
	ft.dragActive = false
	ft.dragSheetID = ""
	ft.dragTitle = ""
	ft.dragAbsPath = ""
	ok := a.Shell.CommitExternalSheetDrag()
	if ok {
		a.ensureMainWindowVisible()
	}
	a.redraw()
	return ok
}

func (a *AppState) cancelFileTreeNoteDrag() {
	if a == nil {
		return
	}
	ft := &a.fileTree
	wasActive := ft.dragActive
	ft.dragPending = false
	ft.dragActive = false
	ft.dragSheetID = ""
	ft.dragTitle = ""
	ft.dragAbsPath = ""
	if wasActive && a.Shell != nil {
		a.Shell.CancelExternalSheetDrag()
		a.redraw()
	}
}

func (a *AppState) fileTreeWindowBounds() (x, y, w, h float32, ok bool) {
	if a == nil {
		return 0, 0, 0, 0, false
	}
	if a.fileTree.winBoundsHook != nil {
		return a.fileTree.winBoundsHook()
	}
	if a.fileTree.win != nil && !a.fileTree.win.IsDestroyed() {
		b := a.fileTree.win.Bounds()
		return float32(b.X), float32(b.Y), float32(b.Width), float32(b.Height), b.Width > 0 && b.Height > 0
	}
	return 0, 0, 0, 0, false
}

func (a *AppState) mainWindowBounds() (x, y, w, h float32, ok bool) {
	if a == nil {
		return 0, 0, 0, 0, false
	}
	if a.fileTree.mainBoundsHook != nil {
		return a.fileTree.mainBoundsHook()
	}
	if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		b := a.mainWindow.Bounds()
		return float32(b.X), float32(b.Y), float32(b.Width), float32(b.Height), b.Width > 0 && b.Height > 0
	}
	return 0, 0, 0, 0, false
}

// pointInFileTreeWindow reports whether (winX, winY) in File Tree window-local
// coordinates lies inside the Floating File Tree's own window bounds.
func (a *AppState) pointInFileTreeWindow(winX, winY float32) bool {
	_, _, w, h, ok := a.fileTreeWindowBounds()
	if !ok {
		return false
	}
	return winX >= 0 && winY >= 0 && winX < w && winY < h
}

func (a *AppState) mapFileTreePointToDesk(winX, winY float32) (float32, float32) {
	if fx, fy, _, _, okF := a.fileTreeWindowBounds(); okF {
		if mx, my, _, _, okM := a.mainWindowBounds(); okM {
			return (fx - mx) + winX, (fy - my) + winY
		}
	}
	return winX, winY
}

// updateFileTreeDragAt updates Desk drop hover state for a File Tree window
// pointer position, excluding pointers that still lie inside the Floating File
// Tree's own window bounds so Desk drop zones underneath are never targeted.
func (a *AppState) updateFileTreeDragAt(winX, winY float32) {
	if a == nil || !a.fileTree.dragActive {
		return
	}
	if a.pointInFileTreeWindow(winX, winY) {
		a.updateFileTreeNoteDrag(-10000, -10000)
		return
	}
	deskX, deskY := a.mapFileTreePointToDesk(winX, winY)
	a.updateFileTreeNoteDrag(deskX, deskY)
}

func (a *AppState) focusMainWindow() {
	if a != nil && a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		a.mainWindow.Restore()
		a.mainWindow.Focus()
	}
}

func (a *AppState) fileTreeOpenRow(row fileTreeRow, mode diskOpenMode) {
	switch row.Kind {
	case fileTreeRowFolder:
		a.toggleFileTreeFolder(row.RelPath)
	case fileTreeRowNote:
		if row.AbsPath == "" {
			return
		}
		if _, err := a.openDiskFileWithMode(row.AbsPath, mode); err != nil {
			a.fail(locales.CouldntOpenNote(), err)
			return
		}
		a.ensureMainWindowVisible()
	case fileTreeRowShowAll:
		if a.fileTree.filterLimit < fileTreeFilterCap {
			a.fileTree.filterLimit = fileTreeFilterCap
		}
		a.fileTree.filterLimit += fileTreeFilterCap
	}
}

func (a *AppState) fileTreeView(c *ui.Context) {
	if a == nil || a.Shell == nil {
		return
	}
	a.drainVaultEvents()
	semantic, changing := a.colors.At(a.Shell.Settings, c.Now())
	c.SetTheme(a.Shell.Settings.MyGoThemeFor(semantic))
	components.Menus(c, semantic, a.Shell.Settings.DrawnMenus)
	if changing {
		c.AnimationFrame()
	}

	ft := &a.fileTree
	now := c.Now()
	if ft.filterPending {
		elapsed := now.Sub(ft.filterChangedAt)
		if elapsed >= fileTreeFilterDebounce {
			ft.filterApplied = ft.filterInput
			ft.filterPending = false
			ft.filterLimit = fileTreeFilterCap
			ft.selectedIdx = 0
			ft.scroll.Y = 0
		} else {
			c.After(fileTreeFilterDebounce - elapsed)
		}
	}

	a.syncFileTreeActiveNoteExpansion()
	rows := a.materializeFileTreeRows()

	scale := components.UIFontSize(c)
	k := scale / theme.DefaultUIFontSize
	if k <= 0 {
		k = 1
	}
	animate := components.MotionEnabled(c, a.Shell.Appearance.Motion)

	a.handleFileTreeShortcuts(c, rows, k)

	ui.Column(c.Key("filetree-root")).WidthPercent(100).HeightPercent(100).
		Background(semantic.Surface.Elevated).Children(func() {
		a.fileTreeTitleBar(c, semantic, k)
		a.fileTreeVaultRow(c, semantic, k, animate)
		a.fileTreeFilterBar(c, semantic, k, now)
		components.HorizontalDivider(c, semantic, components.VariantDivider)
		a.fileTreeList(c, semantic, rows, k, animate)
	})
}

func (a *AppState) handleFileTreeShortcuts(c *ui.Context, rows []fileTreeRow, k float32) {
	ft := &a.fileTree
	if c.Shortcut(ui.Cmd, ui.KeyW) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyB) {
		a.CloseFileTree()
		return
	}
	if c.Shortcut(ui.Cmd, ui.KeyF) {
		ft.focusSearch = true
		return
	}
	if c.Shortcut(0, ui.KeyEscape) {
		if ft.dragActive || ft.dragPending {
			a.cancelFileTreeNoteDrag()
			return
		}
		if ft.filterInput != "" || ft.filterApplied != "" {
			ft.filterInput = ""
			ft.filterApplied = ""
			ft.filterPending = false
			ft.filterLimit = fileTreeFilterCap
			ft.selectedIdx = 0
			ft.scroll.Y = 0
			return
		}
		a.focusMainWindow()
		return
	}
	switch {
	case c.Shortcut(ui.Cmd|ui.Alt, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openBeside)
		return
	case c.Shortcut(ui.Cmd, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openNewTab)
		return
	case c.Shortcut(0, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openInPlace)
		return
	}
	if len(rows) == 0 {
		return
	}
	rowH := fileTreeRowHeight * k
	ensureVisible := func(idx int) {
		y := float32(idx) * rowH
		viewH := ft.scroll.Bounds(c).H
		if viewH <= 0 {
			_, winH := c.Size()
			viewH = max(winH-100*k, 200*k)
		}
		if y < ft.scroll.Y {
			ft.scroll.Y = y
		} else if y+rowH > ft.scroll.Y+viewH {
			ft.scroll.Y = y + rowH - viewH
		}
	}

	switch {
	case c.Shortcut(0, ui.KeyDown):
		ft.selectedIdx = min(ft.selectedIdx+1, len(rows)-1)
		ensureVisible(ft.selectedIdx)
	case c.Shortcut(0, ui.KeyUp):
		ft.selectedIdx = max(ft.selectedIdx-1, 0)
		ensureVisible(ft.selectedIdx)
	case c.Shortcut(0, ui.KeyRight):
		row := rows[ft.selectedIdx]
		if row.Kind == fileTreeRowFolder {
			if !row.Expanded {
				a.setFileTreeFolderExpanded(row.RelPath, true)
			} else if ft.selectedIdx+1 < len(rows) && rows[ft.selectedIdx+1].Depth > row.Depth {
				ft.selectedIdx++
				ensureVisible(ft.selectedIdx)
			}
		}
	case c.Shortcut(0, ui.KeyLeft):
		row := rows[ft.selectedIdx]
		if row.Kind == fileTreeRowFolder && row.Expanded {
			a.setFileTreeFolderExpanded(row.RelPath, false)
		} else if row.Depth > 0 {
			for i := ft.selectedIdx - 1; i >= 0; i-- {
				if rows[i].Kind == fileTreeRowFolder && rows[i].Depth < row.Depth {
					ft.selectedIdx = i
					ensureVisible(ft.selectedIdx)
					break
				}
			}
		}
	}
}

func (a *AppState) fileTreeTitleBar(c *ui.Context, semantic theme.Theme, k float32) {
	bar := c.TitleBar()
	h := max(28*k, bar.Height)
	lead := max(bar.Left, 68*k)
	trail := max(bar.Right, 12*k)
	ui.Row(c.Key("ft-titlebar")).WidthPercent(100).Height(h).Shrink(0).
		Padding(0, trail, 0, lead).AlignItems(ui.Center).Justify(ui.Center).
		DragWindow().Children(func() {
		ui.Text(c, locales.FileTreeTitle()).Font(theme.UIFontFamily).FontSize(12 * k).
			FontWeight(500).TextColor(semantic.Text.Muted).SingleLine()
	})
}

func (a *AppState) fileTreeVaultRow(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	root := a.ensureFileTreeVault()
	vaultName := a.vaultNameForRoot(root)
	if vaultName == "" {
		vaultName = locales.FileTreeOpenVault()
	}
	noteCount := 0
	if root != "" && a.vault != nil && a.vault.index != nil {
		noteCount, _, _ = a.vault.index.VaultStats(root)
	}

	ui.Row(c.Key("ft-vault-row")).WidthPercent(100).Height(36*k).Shrink(0).
		PaddingX(10*k).Gap(6*k).AlignItems(ui.Center).Children(func() {
		pill := ui.ButtonBase(c.Key("ft-vault-pill")).Height(26*k).PaddingX(8*k).
			Radius(6*k).Shrink(1).MinWidth(0).FocusRing(false).KeepFocus().Label(vaultName)
		hover := components.HoverAmount(pill, pill.Hovered(), animate)
		pill.Background(components.Blend(semantic.GhostElement.Background, semantic.Element.Hover, hover))
		pill.Menu(func(m *ui.Menu) {
			if a.vault != nil && a.vault.mgr != nil {
				vaults := a.vault.mgr.Vaults()
				for _, v := range vaults {
					vRoot := v.Root
					item := m.Item(v.Name)
					if vRoot == root {
						item.Checked(true)
					}
					if item.Chosen() {
						a.setFileTreeVault(vRoot)
					}
				}
				if len(vaults) > 0 {
					m.Separator()
				}
			}
			if m.Item(locales.FileTreeOpenVault()).Chosen() {
				a.openVaultDialog()
			}
		})
		pill.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4 * k).MinWidth(0).Children(func() {
				ui.Text(c, vaultName).Font(theme.UIFontFamily).FontSize(13 * k).
					FontWeight(600).TextColor(semantic.Text.Default).SingleLine().MinWidth(0)
				ui.Icon(c, components.IconChevronDown.SVG()).FontSize(12 * k).
					TextColor(semantic.Icon.Muted).Shrink(0)
			})
		})

		ui.Box(c).Grow(1)

		if root != "" {
			ui.Text(c, components.Thousands(noteCount)).Font(theme.UIFontFamily).
				FontSize(12 * k).TextColor(semantic.Text.Muted).FontFeatures("tnum").Shrink(0)
		}

		addBtn := components.IconButton{
			Key: "ft-new-note", Label: locales.FileTreeNewNote(),
			Tooltip: locales.FileTreeNewNote(), Icon: components.IconPlus.SVG(),
			Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 14 * k, IconColor: semantic.Icon.Muted, Animate: animate,
			Action: a.fileTreeCreateNote,
		}.View(c, semantic)
		addBtn.Shrink(0)
	})
}

func (a *AppState) fileTreeFilterBar(c *ui.Context, semantic theme.Theme, k float32, now time.Time) {
	ft := &a.fileTree
	before := ft.filterInput

	ui.Box(c.Key("ft-filter-wrap")).WidthPercent(100).Shrink(0).
		Padding(0, 10*k, 8*k, 10*k).Children(func() {
		ui.Row(c.Key("ft-filter-box")).WidthPercent(100).Height(30*k).
			PaddingX(8*k).Gap(6*k).AlignItems(ui.Center).Radius(7*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			ui.Icon(c, components.IconSearch.SVG()).FontSize(13 * k).
				TextColor(semantic.Icon.Muted).Shrink(0)
			input := ui.TextInputBase(c.Key("ft-filter-input"), &ft.filterInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.FileTreeFilterPlaceholder()).
				Label(locales.FileTreeFilterPlaceholder())
			input.OnTextKey(func(key ui.TextKey) bool {
				switch key.Key {
				case ui.KeyEscape:
					if ft.filterInput != "" || ft.filterApplied != "" {
						ft.filterInput = ""
						ft.filterApplied = ""
						ft.filterPending = false
						ft.filterLimit = fileTreeFilterCap
						ft.selectedIdx = 0
						ft.scroll.Y = 0
						return true
					}
					a.focusMainWindow()
					return true
				case ui.KeyEnter:
					ft.filterInput = key.Text()
					a.activateSelectedFileTreeRow(openModeFromMods(key.Mods))
					return true
				case ui.KeyDown:
					rows := a.flushFileTreeFilter()
					if len(rows) > 0 {
						ft.selectedIdx = min(ft.selectedIdx+1, len(rows)-1)
					}
					return true
				case ui.KeyUp:
					rows := a.flushFileTreeFilter()
					if len(rows) > 0 {
						ft.selectedIdx = max(ft.selectedIdx-1, 0)
					}
					return true
				}
				return false
			})
			if input.Submitted() {
				a.activateSelectedFileTreeRow(openInPlace)
			}
			if ft.focusSearch {
				ft.focusSearch = false
				input.Focus()
			}
			if ft.filterInput != "" {
				clr := ui.ButtonBase(c.Key("ft-filter-clear")).Size(18*k, 18*k).
					Radius(4*k).AlignItems(ui.Center).Justify(ui.Center).
					FocusRing(false).KeepFocus().Label(locales.Clear())
				if clr.Clicked() {
					ft.filterInput = ""
					ft.filterApplied = ""
					ft.filterPending = false
					ft.filterLimit = fileTreeFilterCap
					ft.selectedIdx = 0
					ft.scroll.Y = 0
				}
				clr.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(11 * k).
						TextColor(semantic.Icon.Muted)
				})
			}
		})
	})

	if ft.filterInput != before {
		if strings.TrimSpace(ft.filterInput) == "" {
			ft.filterApplied = ""
			ft.filterPending = false
			ft.filterLimit = fileTreeFilterCap
			ft.selectedIdx = 0
			ft.scroll.Y = 0
		} else {
			ft.filterChangedAt = now
			ft.filterPending = true
			c.After(fileTreeFilterDebounce)
		}
	}
}

func (a *AppState) fileTreeList(c *ui.Context, semantic theme.Theme, rows []fileTreeRow, k float32, animate bool) {
	ft := &a.fileTree
	if len(rows) == 0 {
		msg := locales.FileTreeOpenVault()
		if ft.vaultRoot != "" && strings.TrimSpace(ft.filterApplied) != "" {
			msg = locales.FileTreeNoMatches()
		}
		ui.Column(c.Key("ft-empty")).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Padding(20 * k).Children(func() {
			ui.Text(c, msg).Font(theme.UIFontFamily).FontSize(13 * k).
				TextColor(semantic.Text.Muted)
		})
		return
	}

	rowH := fileTreeRowHeight * k
	activePath := a.activeDiskNotePath()
	scroll := ui.Scroll(c.Key("ft-scroll")).WidthPercent(100).Grow(1).MinHeight(0).
		TrackScroll(&ft.scroll)
	viewH := ft.scroll.Bounds(c).H
	if viewH <= 0 {
		_, winH := c.Size()
		viewH = max(winH-104*k, 240*k)
	}
	first := max(0, int(ft.scroll.Y/rowH)-fileTreeOverscanRows)
	last := min(len(rows), int((ft.scroll.Y+viewH)/rowH)+fileTreeOverscanRows+1)

	selectedBg := ui.Color{R: 0xEA, G: 0xEC, B: 0xF2, A: 0xFF}
	if semantic.Dark {
		selectedBg = ui.Color{R: 0x34, G: 0x37, B: 0x41, A: 0xFF}
	}

	scroll.Children(func() {
		ui.Column(c.Key("ft-rows")).WidthPercent(100).PaddingY(4 * k).Children(func() {
			if first > 0 {
				ui.Box(c.Key("ft-spacer-top")).WidthPercent(100).
					Height(float32(first) * rowH).Shrink(0)
			}
			for i := first; i < last; i++ {
				row := rows[i]
				a.fileTreeRowView(c, semantic, i, row, rowH, k, animate, activePath, selectedBg)
			}
			if last < len(rows) {
				ui.Box(c.Key("ft-spacer-bot")).WidthPercent(100).
					Height(float32(len(rows)-last) * rowH).Shrink(0)
			}
		})
	})
}

func (a *AppState) fileTreeRowView(
	c *ui.Context,
	semantic theme.Theme,
	idx int,
	row fileTreeRow,
	rowH, k float32,
	animate bool,
	activePath string,
	selectedBg ui.Color,
) {
	ft := &a.fileTree
	isSelected := idx == ft.selectedIdx
	isActiveNote := row.Kind == fileTreeRowNote && activePath != "" && canonicalDiskKey(row.AbsPath) == activePath

	key := "ft-row-" + row.RelPath
	if row.Kind == fileTreeRowShowAll {
		key = "ft-row-show-all"
	} else if row.Kind == fileTreeRowFolder {
		key = "ft-folder-" + row.RelPath
	}

	btn := ui.ButtonBase(c.Key(key)).WidthPercent(100).Height(rowH).Shrink(0).
		FocusRing(false).KeepFocus().Label(row.Name)
	hover := components.HoverAmount(btn, btn.Hovered(), animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, hover)
	if isSelected {
		bg = selectedBg
	}
	btn.Background(bg)
	if row.Kind == fileTreeRowNote && row.AbsPath != "" {
		b := btn.Bounds()
		btn.HandleInput(func(ev ui.InputEvent) bool {
			wx, wy := b.X+ev.X, b.Y+ev.Y
			switch ev.Kind {
			case ui.InputPointerDown:
				if ev.Button == 0 {
					ft.suppressNextClick = false
					ft.dragPending = true
					ft.dragActive = false
					ft.dragSheetID = a.diskSheetID(row.AbsPath)
					ft.dragTitle = row.Name
					ft.dragAbsPath = row.AbsPath
					ft.dragStartX = wx
					ft.dragStartY = wy
				}
			case ui.InputPointerMove:
				if ft.dragPending && !ft.dragActive {
					dx := float64(wx - ft.dragStartX)
					dy := float64(wy - ft.dragStartY)
					if math.Hypot(dx, dy) >= 4 {
						a.beginFileTreeNoteDrag(ft.dragAbsPath, ft.dragTitle)
					}
				}
				if ft.dragActive {
					a.updateFileTreeDragAt(wx, wy)
					return true
				}
			case ui.InputPointerUp:
				if ft.dragActive {
					ft.suppressNextClick = true
					if ev.Canceled || a.pointInFileTreeWindow(wx, wy) {
						a.cancelFileTreeNoteDrag()
					} else {
						a.updateFileTreeDragAt(wx, wy)
						a.commitFileTreeNoteDrag()
					}
					return true
				}
				ft.dragPending = false
			}
			return false
		})
	}
	if btn.Clicked() {
		if ft.suppressNextClick {
			ft.suppressNextClick = false
		} else if !ft.dragActive {
			ft.selectedIdx = idx
			a.fileTreeOpenRow(row, openModeFromMods(btn.ClickModifiers()))
		}
	}

	leftPad := 8*k + float32(row.Depth)*fileTreeIndentPerLevel*k
	btn.Children(func() {
		ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).
			Padding(0, 10*k, 0, leftPad).Gap(4*k).Children(func() {
			if isActiveNote {
				ui.Box(c).Absolute().Left(0).Top(2*k).Bottom(2*k).Width(2*k).
					Background(semantic.Accent.Foreground).IgnoreInput(true)
			}
			switch row.Kind {
			case fileTreeRowFolder:
				chev := components.IconChevronRight.SVG()
				if row.Expanded {
					chev = components.IconChevronDown.SVG()
				}
				ui.Icon(c, chev).FontSize(12 * k).TextColor(semantic.Icon.Muted).Shrink(0)
				ui.Icon(c, components.IconFolder.SVG()).FontSize(14 * k).
					TextColor(semantic.Icon.Muted).Shrink(0)
				ui.Text(c, row.Name).Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Default).SingleLine().Grow(1).MinWidth(0)
				if row.NoteCount > 0 {
					ui.Text(c, components.Thousands(row.NoteCount)).Font(theme.UIFontFamily).
						FontSize(11 * k).TextColor(semantic.Text.Muted).
						FontFeatures("tnum").PaddingEnd(8 * k).Shrink(0)
				}
			case fileTreeRowNote:
				if row.Breadcrumb == "" {
					ui.Box(c).Width(12 * k).Shrink(0)
				}
				iconColor := semantic.Icon.Muted
				textColor := semantic.Text.Default
				if isActiveNote {
					iconColor = semantic.Accent.Foreground
					textColor = semantic.Text.Heading
				}
				ui.Icon(c, components.IconFileText.SVG()).FontSize(14 * k).
					TextColor(iconColor).Shrink(0)
				ui.Text(c, row.Name).Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(textColor).SingleLine().Grow(1).MinWidth(0)
				if row.Breadcrumb != "" {
					ui.Text(c, row.Breadcrumb).Font(theme.UIFontFamily).FontSize(11 * k).
						TextColor(semantic.Text.Muted).SingleLine().Shrink(1)
				}
			case fileTreeRowShowAll:
				ui.Text(c, row.Name).Font(theme.UIFontFamily).FontSize(12.5 * k).
					FontWeight(500).TextColor(semantic.Accent.Foreground).SingleLine()
			}
		})
	})
}
