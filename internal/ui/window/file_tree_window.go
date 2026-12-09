package window

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/tags"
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

type fileTreeMode uint8

const (
	fileTreeModeFiles fileTreeMode = iota
	fileTreeModeTags
)

type fileTreeRowKind uint8

const (
	fileTreeRowFolder fileTreeRowKind = iota
	fileTreeRowNote
	fileTreeRowShowAll
	fileTreeRowCreate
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

type fileTreeTagRowKind uint8

const (
	fileTreeTagRowNode fileTreeTagRowKind = iota
	fileTreeTagRowFacet
	fileTreeTagRowOtherHeader
)

type fileTreeTagRow struct {
	Kind        fileTreeTagRowKind
	Key         string
	Label       string
	Segment     string
	Depth       int
	Count       int
	Total       int
	Direct      int
	HasChildren bool
	Expanded    bool
	SelectedAND bool
	SelectedNOT bool
	Dimmed      bool
}

type fileTreeState struct {
	win             *mygo.Window
	winPtr          atomic.Pointer[mygo.Window]
	focused         bool
	mode            fileTreeMode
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
	filterFocused   bool
	focusList       bool
	filterField     ui.Handle
	showSelection   bool
	lastSyncedNote  string
	width, height   float32
	drag            *fileTreeDrag
	deskDrag        bool
	edit            *fileTreeEdit
	editField       ui.Handle
	confirmTrash    *fileTreeTrashConfirmation
	undoStack       []fileTreeUndoEntry
	undoSeq         uint64
	toast           *fileTreeToast
	winBoundsHook   func() (x, y, w, h float32, ok bool)
	mainBoundsHook  func() (x, y, w, h float32, ok bool)

	// Hierarchical Tag Aggregation view state (session-persisted).
	tagExpanded        map[string]bool
	tagFilterCollapsed map[string]bool
	tagExpandedRev     uint64
	tagFilterInput     string
	tagSortByName      bool
	tagFacetMode       bool
	tagSelectedAND     []string
	tagSelectedNOT     []string
	tagUntaggedActive  bool
	tagOtherExpanded   bool
	tagRows            []fileTreeTagRow
	tagRowsVaultRev    uint64
	tagRowsExpRev      uint64
	tagRowsFilter      string
	tagRowsSortName    bool
	tagRowsFacetKey    string
	tagRowsOtherExp    bool
	tagSelectedIdx     int
	tagScroll          ui.ScrollState
	tagUntaggedCount   int
	tagUntaggedRev     uint64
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
	a.fileTree.focusList = true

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
		StateKey:             "neue.filetree",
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
	win.OnClosed(func() {
		if a.fileTree.win == win {
			a.clearFileTreeWindow()
		}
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
	w := a.fileTree.win
	a.clearFileTreeWindow()
	if w != nil && !w.IsDestroyed() {
		w.Destroy()
	}
}

func (a *AppState) clearFileTreeWindow() {
	a.cancelFileTreeDrag()
	a.fileTree.edit = nil
	a.setFileTreeTrashConfirmation(nil)
	a.fileTree.filterFocused = false
	a.fileTree.win = nil
	a.fileTree.winPtr.Store(nil)
	a.fileTree.focused = false
	a.syncFileTreeShellState()
	a.markMenuDirty()
	a.syncMenu()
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
		a.resetFileTreeVault("")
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
		a.resetFileTreeVault(active)
		return active
	}
	a.resetFileTreeVault(vaults[0].Root)
	return a.fileTree.vaultRoot
}

func (a *AppState) setFileTreeVault(root string) {
	if a == nil || root == a.fileTree.vaultRoot {
		return
	}
	a.finishFileTreeEdit(false)
	a.resetFileTreeVault(root)
	a.syncFileTreeActiveNoteExpansion()
	a.redraw()
}

func (a *AppState) resetFileTreeVault(root string) {
	ft := &a.fileTree
	old := ft.vaultRoot
	if root == old {
		return
	}
	a.cancelFileTreeDrag()
	if ft.edit != nil {
		a.cancelFileTreeEdit()
	}
	a.setFileTreeTrashConfirmation(nil)
	ft.vaultRoot = root
	if old != "" {
		ft.expanded = nil
		ft.expandedRev++
		ft.selectedIdx = 0
		ft.scroll.Y = 0
		ft.filterLimit = fileTreeFilterCap
		ft.lastSyncedNote = ""
	}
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

	var selected *fileTreeRow
	if ft.rowsVaultRoot == root && ft.rowsQuery == query && ft.selectedIdx >= 0 && ft.selectedIdx < len(ft.rows) {
		selected = &ft.rows[ft.selectedIdx]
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
	if selected != nil {
		ft.selectedIdx = slices.IndexFunc(ft.rows, func(row fileTreeRow) bool {
			return row.Kind == selected.Kind && row.AbsPath == selected.AbsPath && row.RelPath == selected.RelPath
		})
	} else if ft.selectedIdx >= len(ft.rows) {
		ft.selectedIdx = -1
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
				AbsPath:     filepath.Join(vaultRoot, filepath.FromSlash(sf.RelPath)),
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
	ft.selectedIdx = min(ft.selectedIdx, len(rows)-1)
	return rows
}

func (a *AppState) activateSelectedFileTreeRow(mode diskOpenMode) bool {
	rows := a.flushFileTreeFilter()
	if len(rows) == 0 || a.fileTree.selectedIdx < 0 {
		return false
	}
	a.fileTreeOpenRow(rows[a.fileTree.selectedIdx], mode, mode == openInPlace)
	return true
}

func (a *AppState) clearFileTreeFilter() {
	ft := &a.fileTree
	if ft.filterInput == "" && ft.filterApplied == "" && !ft.filterPending {
		return
	}
	ft.filterInput, ft.filterApplied, ft.filterPending = "", "", false
	ft.filterLimit, ft.selectedIdx, ft.scroll.Y = fileTreeFilterCap, 0, 0
}

func (a *AppState) expandFileTreeAncestors(relDir string) {
	for relDir != "" {
		a.setFileTreeFolderExpanded(relDir, true)
		relDir = noteRelDir(relDir)
	}
}

func (a *AppState) selectFileTreePath(absPath string) bool {
	if a == nil || absPath == "" || a.vault == nil || a.vault.mgr == nil {
		return false
	}
	v, ok := a.vault.mgr.VaultForPath(absPath)
	if !ok {
		return false
	}
	rel, err := filepath.Rel(v.Root, absPath)
	if err != nil {
		return false
	}
	a.setFileTreeVault(v.Root)
	ft := &a.fileTree
	ft.mode = fileTreeModeFiles
	a.clearFileTreeFilter()
	if rel == "." {
		ft.selectedIdx, ft.scroll.Y = -1, 0
		return true
	}
	rel = filepath.ToSlash(rel)
	a.expandFileTreeAncestors(noteRelDir(rel))
	return a.selectVisibleFileTreePath(filepath.Join(v.Root, filepath.FromSlash(rel)))
}

func (a *AppState) selectVisibleFileTreePath(absPath string) bool {
	for i, row := range a.materializeFileTreeRows() {
		if row.AbsPath == absPath {
			a.fileTree.selectedIdx = i
			a.fileTree.showSelection = true
			return true
		}
	}
	return false
}

func (a *AppState) revealPathInFileTree(absPath string) bool {
	if _, err := os.Stat(absPath); err != nil || !a.selectFileTreePath(absPath) {
		return false
	}
	if a.running || a.mainWindow != nil {
		a.OpenFileTree()
	}
	a.redraw()
	return true
}

func (a *AppState) locateFileTreeActiveNote() {
	a.finishFileTreeEdit(false)
	if sess, _, ok := a.activeSession(); ok && a.isDiskSession(sess) && a.selectFileTreePath(sess.diskPath) {
		a.fileTree.focusSearch, a.fileTree.focusList = false, true
		a.redraw()
	}
}

func (a *AppState) fileTreeOpenRow(row fileTreeRow, mode diskOpenMode, makeKey bool) {
	switch row.Kind {
	case fileTreeRowFolder:
		a.toggleFileTreeFolder(row.RelPath)
	case fileTreeRowNote:
		if _, err := a.openDiskFileWithMode(row.AbsPath, mode); err != nil {
			a.postFileTreeToast(locales.CouldntOpenNote(), fileTreeToastError)
			return
		}
		a.revealMainWindow(makeKey)
		a.redraw()
	case fileTreeRowShowAll:
		a.fileTree.filterLimit = max(fileTreeFilterCap, a.fileTree.filterLimit) + fileTreeFilterCap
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
	a.syncFileTreeFilterFocus(c)
	ft.width, ft.height = c.Size()
	now := c.Now()
	if ft.filterPending {
		if wait := fileTreeFilterDebounce - now.Sub(ft.filterChangedAt); wait > 0 {
			c.After(wait)
		} else {
			a.flushFileTreeFilter()
		}
	}

	k := components.UIFontSize(c) / theme.DefaultUIFontSize
	animate := components.MotionEnabled(c, a.Shell.Appearance.Motion)
	if ft.mode == fileTreeModeFiles && ft.drag == nil && ft.edit == nil && ft.confirmTrash == nil {
		a.syncFileTreeActiveNoteExpansion()
	}
	if !a.handleFileTreeWindowShortcuts(c) {
		if ft.mode == fileTreeModeTags {
			a.handleFileTreeTagShortcuts(c, a.materializeFileTreeTagRows(), k)
		} else {
			a.handleFileTreeShortcuts(c, a.materializeFileTreeRows(), k)
		}
	}

	ui.Column(c.Key("filetree-root")).WidthPercent(100).HeightPercent(100).
		Background(semantic.Surface.Elevated).Children(func() {
		a.fileTreeTitleBar(c, semantic, k)
		a.fileTreeModeBar(c, semantic, k, animate)
		if ft.mode == fileTreeModeTags {
			a.fileTreeTagFilterBar(c, semantic, k, animate)
			a.fileTreeTagFacetStrip(c, semantic, k, animate)
			components.HorizontalDivider(c, semantic, components.VariantDivider)
			a.fileTreeTagList(c, semantic, a.materializeFileTreeTagRows(), k, animate)
			components.HorizontalDivider(c, semantic, components.VariantDivider)
			a.fileTreeTagUntaggedRow(c, semantic, k, animate)
		} else {
			a.fileTreeVaultRow(c, semantic, k, animate)
			a.fileTreeFilterBar(c, semantic, k, now)
			components.HorizontalDivider(c, semantic, components.VariantDivider)
			a.fileTreeList(c, semantic, k, animate)
		}
		a.fileTreeToastView(c, semantic, k)
	})
	a.syncFileTreeFilterFocus(c)
	if a.isFileTreeFocused() {
		a.syncMenu()
	}
}

func (a *AppState) syncFileTreeFilterFocus(c *ui.Context) {
	ft := &a.fileTree
	focused := ft.filterField.Focused(c)
	if focused != ft.filterFocused {
		ft.filterFocused = focused
		a.markMenuDirty()
	}
}

func (a *AppState) fileTreeCommandShortcut(c *ui.Context, id keymap.CommandID) bool {
	if !a.fileTreeCommandEligible(id) {
		return false
	}
	chord, ok := a.Product.Keymap.ChordFor(id)
	if !ok {
		return false
	}
	mods, key, ok := keymap.Native(chord, keymap.PlatformCurrent)
	return ok && c.Shortcut(mods, key) && a.runFileTreeCommand(id)
}

func fileTreePrimaryModifier() ui.Modifiers {
	mods, _, _ := keymap.Native(keymap.NewChord("n", keymap.ModifiersPrimary), keymap.PlatformCurrent)
	return mods
}

func (a *AppState) handleFileTreeWindowShortcuts(c *ui.Context) bool {
	ft := &a.fileTree
	for _, id := range [...]keymap.CommandID{keymap.ClosePage, keymap.ToggleFileTree, keymap.FindInSheet} {
		if a.fileTreeCommandShortcut(c, id) {
			return true
		}
	}
	if ft.confirmTrash != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.setFileTreeTrashConfirmation(nil)
			ft.focusList = true
		} else if c.Shortcut(0, ui.KeyEnter) {
			a.confirmFileTreeTrash()
		}
		return true
	}
	if ft.edit != nil || ft.filterField.Focused(c) {
		return true
	}
	if ft.drag != nil {
		if c.Shortcut(0, ui.KeyEscape) {
			a.cancelFileTreeDrag()
		}
		return true
	}
	for _, id := range [...]keymap.CommandID{keymap.NewPage, keymap.NewPageInFolder, keymap.Rename, keymap.Duplicate, keymap.Trash, keymap.QuickOpen} {
		if a.fileTreeCommandShortcut(c, id) {
			return true
		}
	}
	primary := fileTreePrimaryModifier()
	switch {
	case c.Shortcut(0, ui.KeyF2):
		a.runFileTreeCommand(keymap.Rename)
	case c.Shortcut(primary, ui.KeyZ):
		a.undoFileTreeOp()
	case c.Shortcut(primary|ui.Alt, ui.KeyL):
		a.locateFileTreeActiveNote()
	default:
		return false
	}
	return true
}

func (a *AppState) handleFileTreeShortcuts(c *ui.Context, rows []fileTreeRow, k float32) {
	ft := &a.fileTree
	primary := fileTreePrimaryModifier()
	switch {
	case c.Shortcut(0, ui.KeyEscape):
		if ft.filterInput != "" || ft.filterApplied != "" {
			a.clearFileTreeFilter()
		} else {
			a.revealMainWindow(true)
		}
		return
	case c.Shortcut(primary|ui.Alt, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openBeside)
		return
	case c.Shortcut(primary, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openNewTab)
		return
	case c.Shortcut(0, ui.KeyEnter):
		a.activateSelectedFileTreeRow(openInPlace)
		return
	case c.Shortcut(0, ui.KeySpace):
		if row, ok := a.selectedFileTreeRow(); ok && row.Kind == fileTreeRowNote {
			a.fileTreeOpenRow(row, openInPlace, false)
		}
		return
	}
	if len(rows) == 0 {
		return
	}
	switch {
	case c.Shortcut(0, ui.KeyDown):
		moveFileTreeSelection(c, &ft.scroll, &ft.selectedIdx, len(rows), 1, k)
	case c.Shortcut(0, ui.KeyUp):
		moveFileTreeSelection(c, &ft.scroll, &ft.selectedIdx, len(rows), -1, k)
	case ft.selectedIdx >= 0 && c.Shortcut(0, ui.KeyRight):
		row := rows[ft.selectedIdx]
		if row.Kind == fileTreeRowFolder {
			if !row.Expanded {
				a.setFileTreeFolderExpanded(row.RelPath, true)
			} else if ft.selectedIdx+1 < len(rows) && rows[ft.selectedIdx+1].Depth > row.Depth {
				moveFileTreeSelection(c, &ft.scroll, &ft.selectedIdx, len(rows), 1, k)
			}
		}
	case ft.selectedIdx >= 0 && c.Shortcut(0, ui.KeyLeft):
		row := rows[ft.selectedIdx]
		if row.Kind == fileTreeRowFolder && row.Expanded {
			a.setFileTreeFolderExpanded(row.RelPath, false)
		} else if row.Depth > 0 {
			for i := ft.selectedIdx - 1; i >= 0; i-- {
				if rows[i].Kind == fileTreeRowFolder && rows[i].Depth < row.Depth {
					moveFileTreeSelection(c, &ft.scroll, &ft.selectedIdx, len(rows), i-ft.selectedIdx, k)
					break
				}
			}
		}
	}
}

func moveFileTreeSelection(c *ui.Context, scroll *ui.ScrollState, selected *int, count, step int, k float32) {
	if count == 0 {
		return
	}
	*selected = min(max(*selected+step, 0), count-1)
	rowH := fileTreeRowHeight * k
	ensureFileTreeVisible(c, scroll, 4*k+float32(*selected)*rowH, rowH)
}

func ensureFileTreeVisible(c *ui.Context, scroll *ui.ScrollState, top, height float32) {
	viewH := scroll.Bounds(c).H
	if viewH <= 0 {
		viewH = height
	}
	if top < scroll.Y {
		scroll.Y = top
	} else if top+height > scroll.Y+viewH {
		scroll.Y = top + height - viewH
	}
}

func (a *AppState) fileTreeListInput(ev ui.InputEvent) bool {
	ft := &a.fileTree
	if ft.edit != nil || ft.confirmTrash != nil || ft.drag != nil {
		return false
	}
	if ev.Kind == ui.InputCommand && ev.Text == "undo" {
		a.undoFileTreeOp()
		return true
	}
	if ev.Kind != ui.InputText || strings.TrimSpace(ev.Text) == "" || strings.ContainsFunc(ev.Text, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return false
	}
	if ft.mode == fileTreeModeTags {
		ft.tagFilterInput += ev.Text
		ft.tagSelectedIdx, ft.tagScroll.Y = 0, 0
	} else {
		ft.filterInput += ev.Text
		ft.filterPending, ft.filterChangedAt = true, ev.Time
	}
	ft.focusSearch, ft.focusList = true, false
	return true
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

	ui.Row(c.Key("ft-vault-row")).WidthPercent(100).Height(36 * k).Shrink(0).
		PaddingX(10 * k).Gap(6 * k).AlignItems(ui.Center).Children(func() {
		pill := ui.ButtonBase(c.Key("ft-vault-pill")).Height(26 * k).PaddingX(8 * k).
			Radius(6 * k).Shrink(1).MinWidth(0).FocusRing(false).KeepFocus().Label(vaultName)
		hover := components.HoverAmount(pill, pill.Hovered(), animate)
		pill.Background(components.Blend(semantic.GhostElement.Background, semantic.Element.Hover, hover))
		pill.Menu(a.fileTreeVaultMenu)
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

		for _, action := range [...]struct {
			key, label string
			icon       components.IconName
			disabled   bool
			run        func()
		}{
			{"ft-new-note", locales.FileTreeNewNote(), components.IconNewSheet, false, func() {
				a.startFileTreeCreate(fileTreeRowNote, a.fileTreeCreateParent())
			}},
			{"ft-new-folder", locales.FileTreeNewFolder(), components.IconNewGroup, root == "", func() {
				a.startFileTreeCreate(fileTreeRowFolder, a.fileTreeCreateParent())
			}},
			{"ft-locate", locales.FileTreeLocateActive(), components.IconFolderSearch, a.activeDiskNotePath() == "", a.locateFileTreeActiveNote},
			{"ft-collapse", locales.FileTreeCollapseAll(), components.IconChevronUp, len(a.fileTree.expanded) == 0, func() {
				a.collapseFileTreeFolders("")
			}},
		} {
			components.IconButton{
				Key: action.key, Label: action.label, Tooltip: action.label, Icon: action.icon.SVG(),
				Style: components.SubtleButton, Size: components.CompactButton,
				IconSize: 14 * k, IconColor: semantic.Icon.Muted, Animate: animate,
				Disabled: action.disabled, Action: action.run,
			}.View(c, semantic).Shrink(0)
		}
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
				Label(locales.FileTreeFilterPlaceholder()).Bind(&ft.filterField)
			input.OnTextKey(func(key ui.TextKey) bool {
				switch key.Key {
				case ui.KeyEscape:
					if ft.filterInput != "" || ft.filterApplied != "" || key.Text() != "" {
						key.SetText("")
						ft.filterApplied, ft.filterPending = "", false
						ft.filterLimit, ft.selectedIdx, ft.scroll.Y = fileTreeFilterCap, 0, 0
					} else {
						ft.focusList = true
					}
				case ui.KeyEnter:
					ft.filterInput = key.Text()
					a.activateSelectedFileTreeRow(openModeFromMods(key.Mods))
				case ui.KeyDown, ui.KeyUp:
					ft.filterInput = key.Text()
					rows := a.flushFileTreeFilter()
					step := 1
					if key.Key == ui.KeyUp {
						step = -1
					}
					moveFileTreeSelection(c, &ft.scroll, &ft.selectedIdx, len(rows), step, k)
				default:
					return false
				}
				return true
			})
			if ft.focusSearch {
				ft.focusSearch = false
				input.Focus()
			}
			if ft.filterInput != "" {
				clr := ui.ButtonBase(c.Key("ft-filter-clear")).Size(18*k, 18*k).
					Radius(4 * k).AlignItems(ui.Center).Justify(ui.Center).
					FocusRing(false).KeepFocus().Label(locales.Clear())
				if clr.Clicked() {
					a.clearFileTreeFilter()
				}
				clr.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(11 * k).
						TextColor(semantic.Icon.Muted)
				})
			}
		})
	})
	if ft.filterInput != before && ft.filterInput != ft.filterApplied {
		if strings.TrimSpace(ft.filterInput) == "" {
			a.clearFileTreeFilter()
		} else {
			ft.filterPending, ft.filterChangedAt = true, now
		}
	}
	if ft.filterPending {
		c.After(max(0, fileTreeFilterDebounce-now.Sub(ft.filterChangedAt)))
	}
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
) ui.Element {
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
		FocusRing(false).KeepFocus().TabStop(false).Selected(isSelected).Label(row.Name)
	hover := btn.Hovered()
	amount := components.HoverAmount(btn, hover, animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, amount)
	if isSelected {
		bg = selectedBg
	}
	if drag := ft.drag; row.Kind == fileTreeRowFolder && drag != nil && drag.valid && drag.destination == row.RelPath {
		bg = semantic.Accent.Tint
		btn.Border(1, semantic.Border.Selected)
	}
	btn.Background(bg)
	if row.Kind == fileTreeRowFolder || row.Kind == fileTreeRowNote {
		btn.ContextMenu(func(m *ui.Menu) {
			ft.selectedIdx = idx
			a.fileTreeRowMenu(m, row)
		})
	}
	if btn.Clicked() {
		ft.selectedIdx = idx
		ft.focusList, ft.focusSearch = true, false
		mode := openModeFromMods(btn.ClickModifiers())
		a.fileTreeOpenRow(row, mode, false)
	}

	leftPad := 8*k + float32(row.Depth)*fileTreeIndentPerLevel*k
	btn.Children(func() {
		ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).
			Padding(0, 10*k, 0, leftPad).Gap(4 * k).Children(func() {
			if isActiveNote {
				ui.Box(c).Absolute().Left(0).Top(2 * k).Bottom(2 * k).Width(2 * k).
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
				if hover && ft.drag == nil && ft.edit == nil && ft.confirmTrash == nil {
					a.fileTreeFolderActions(c, semantic, row, idx, k)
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
	return btn
}

// --- Floating File Tree: [Files | Tags] Segmented Switcher & Tag Aggregation ---

func (a *AppState) setFileTreeMode(mode fileTreeMode) {
	if a == nil || a.fileTree.mode == mode {
		return
	}
	a.finishFileTreeEdit(false)
	a.cancelFileTreeDrag()
	a.setFileTreeTrashConfirmation(nil)
	a.fileTree.mode = mode
	a.fileTree.focusList = true
	a.fileTree.focusSearch = false
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) toggleFileTreeTagExpanded(key string) {
	if a == nil || key == "" {
		return
	}
	ft := &a.fileTree
	if strings.TrimSpace(ft.tagFilterInput) != "" {
		if ft.tagFilterCollapsed == nil {
			ft.tagFilterCollapsed = map[string]bool{}
		}
		if ft.tagFilterCollapsed[key] {
			delete(ft.tagFilterCollapsed, key)
		} else {
			ft.tagFilterCollapsed[key] = true
		}
		ft.tagExpandedRev++
		return
	}
	if ft.tagExpanded == nil {
		ft.tagExpanded = map[string]bool{}
	}
	if ft.tagExpanded[key] {
		delete(ft.tagExpanded, key)
	} else {
		ft.tagExpanded[key] = true
	}
	ft.tagExpandedRev++
}

func (a *AppState) setFileTreeTagExpanded(key string, expanded bool) {
	if a == nil || key == "" {
		return
	}
	if a.fileTree.tagExpanded == nil {
		a.fileTree.tagExpanded = map[string]bool{}
	}
	if a.fileTree.tagExpanded[key] == expanded {
		return
	}
	if expanded {
		a.fileTree.tagExpanded[key] = true
	} else {
		delete(a.fileTree.tagExpanded, key)
	}
	a.fileTree.tagExpandedRev++
}

func (a *AppState) fileTreeTagLabel(key string) string {
	if a != nil && a.vault != nil && a.vault.index != nil {
		return a.vault.index.Tags().LabelFor(key)
	}
	return key
}

func (a *AppState) fileTreeTagUntaggedCount() int {
	if a == nil || a.vault == nil || a.vault.index == nil {
		return 0
	}
	rev := a.vaultRev()
	ft := &a.fileTree
	if ft.tagUntaggedRev != rev {
		ft.tagUntaggedCount = len(a.vault.index.UntaggedNotes())
		ft.tagUntaggedRev = rev
	}
	return ft.tagUntaggedCount
}

func (a *AppState) fileTreeTagFacetKey() string {
	ft := &a.fileTree
	var b strings.Builder
	if ft.tagFacetMode {
		b.WriteByte('F')
	}
	if ft.tagUntaggedActive {
		b.WriteByte('U')
	}
	b.WriteByte('|')
	b.WriteString(strings.Join(ft.tagSelectedAND, ","))
	b.WriteByte('|')
	b.WriteString(strings.Join(ft.tagSelectedNOT, ","))
	return b.String()
}

func (a *AppState) selectFileTreeTagSingle(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = []string{key}
	ft.tagSelectedNOT = nil
	ft.tagUntaggedActive = false
	ft.tagFacetMode = false
	ft.tagOtherExpanded = false
	a.followTagClick(key, false)
}

func (a *AppState) addFileTreeTagAND(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagUntaggedActive = false
	ft.tagSelectedNOT = slices.DeleteFunc(ft.tagSelectedNOT, func(k string) bool { return k == key })
	if !slices.Contains(ft.tagSelectedAND, key) {
		ft.tagSelectedAND = append(ft.tagSelectedAND, key)
	}
	ft.tagFacetMode = true
	ft.tagScroll.Y = 0
	a.applyFileTreeTagQuery()
}

func (a *AppState) addFileTreeTagNOT(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagUntaggedActive = false
	ft.tagSelectedAND = slices.DeleteFunc(ft.tagSelectedAND, func(k string) bool { return k == key })
	if len(ft.tagSelectedAND) == 0 {
		ft.tagFacetMode = false
	}
	if !slices.Contains(ft.tagSelectedNOT, key) {
		ft.tagSelectedNOT = append(ft.tagSelectedNOT, key)
	}
	a.applyFileTreeTagQuery()
}

func (a *AppState) removeFileTreeTagAND(key string) {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = slices.DeleteFunc(ft.tagSelectedAND, func(k string) bool { return k == key })
	if len(ft.tagSelectedAND) == 0 {
		ft.tagFacetMode = false
		ft.tagOtherExpanded = false
	}
	a.applyFileTreeTagQuery()
}

func (a *AppState) removeFileTreeTagNOT(key string) {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedNOT = slices.DeleteFunc(ft.tagSelectedNOT, func(k string) bool { return k == key })
	a.applyFileTreeTagQuery()
}

func (a *AppState) selectFileTreeTagUntagged() {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = nil
	ft.tagSelectedNOT = nil
	ft.tagFacetMode = false
	ft.tagOtherExpanded = false
	ft.tagUntaggedActive = true
	a.followTagClick("$tag:none", false)
}

func (a *AppState) clearFileTreeTagSelection() {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = nil
	ft.tagSelectedNOT = nil
	ft.tagFacetMode = false
	ft.tagUntaggedActive = false
	ft.tagOtherExpanded = false
	a.applyFileTreeTagQuery()
}

func (a *AppState) applyFileTreeTagQuery() {
	if a == nil || a.Shell == nil {
		return
	}
	ft := &a.fileTree
	if ft.tagUntaggedActive {
		a.followTagClick("$tag:none", false)
		return
	}
	if len(ft.tagSelectedAND) == 1 && len(ft.tagSelectedNOT) == 0 {
		a.followTagClick(ft.tagSelectedAND[0], false)
		return
	}
	var parts []string
	for _, k := range ft.tagSelectedAND {
		if tok, ok := formatTagQueryToken(k); ok {
			parts = append(parts, tok)
		}
	}
	for _, k := range ft.tagSelectedNOT {
		if tok, ok := formatTagQueryToken("-" + k); ok {
			parts = append(parts, tok)
		}
	}
	q := strings.Join(parts, " ")
	if a.Shell.GraphShown() {
		a.Shell.CloseGraph()
	}
	if a.Shell.InfoShown() {
		a.Shell.ToggleInfo()
	}
	a.Shell.SetFieldQuery(q)
	a.Shell.ShowField()
	a.ensureMainWindowVisible()
	a.redraw()
}

func fuzzyMatchTagPath(key, label, filterLower string) bool {
	if filterLower == "" {
		return true
	}
	kLow := strings.ToLower(key)
	lLow := strings.ToLower(label)
	if strings.Contains(kLow, filterLower) || strings.Contains(lLow, filterLower) {
		return true
	}
	// Ordered rune subsequence match over full canonical tag path.
	needle := []rune(filterLower)
	ni := 0
	for _, r := range kLow {
		if r == needle[ni] {
			ni++
			if ni == len(needle) {
				return true
			}
		}
	}
	return false
}

func sortVaultTagNodes(nodes []*vault.TagNode, sortByName bool) []*vault.TagNode {
	if len(nodes) <= 1 {
		return nodes
	}
	out := slices.Clone(nodes)
	slices.SortFunc(out, func(x, y *vault.TagNode) int {
		if sortByName {
			return strings.Compare(x.Key, y.Key)
		}
		if x.Total != y.Total {
			return y.Total - x.Total
		}
		return strings.Compare(x.Key, y.Key)
	})
	return out
}

// materializeFileTreeTagRows builds (and caches) the flat virtualized rows for
// the Floating File Tree Tags view, supporting hierarchical expansion, filter
// ancestor auto-expansion, count/name sorting, and AND co-occurrence facet mode.
func (a *AppState) materializeFileTreeTagRows() []fileTreeTagRow {
	if a == nil || a.vault == nil || a.vault.index == nil {
		return nil
	}
	ft := &a.fileTree
	rev := a.vaultRev()
	filter := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ft.tagFilterInput)), "#")
	facetKey := a.fileTreeTagFacetKey()

	if ft.tagRowsVaultRev == rev &&
		ft.tagRowsExpRev == ft.tagExpandedRev &&
		ft.tagRowsFilter == filter &&
		ft.tagRowsSortName == ft.tagSortByName &&
		ft.tagRowsFacetKey == facetKey &&
		ft.tagRowsOtherExp == ft.tagOtherExpanded &&
		ft.tagRows != nil {
		return ft.tagRows
	}

	if ft.tagRowsFilter != filter {
		clear(ft.tagFilterCollapsed)
	}
	ft.tagRowsVaultRev = rev
	ft.tagRowsExpRev = ft.tagExpandedRev
	ft.tagRowsFilter = filter
	ft.tagRowsSortName = ft.tagSortByName
	ft.tagRowsFacetKey = facetKey
	ft.tagRowsOtherExp = ft.tagOtherExpanded

	if ft.tagFacetMode && len(ft.tagSelectedAND) > 0 && !ft.tagUntaggedActive {
		ft.tagRows = a.buildFileTreeTagFacetRows(filter)
	} else {
		ft.tagRows = a.buildFileTreeTagTreeRows(filter)
	}
	if ft.tagRows == nil {
		ft.tagRows = []fileTreeTagRow{}
	}
	if ft.tagSelectedIdx >= len(ft.tagRows) {
		ft.tagSelectedIdx = max(0, len(ft.tagRows)-1)
	}
	return ft.tagRows
}

func (a *AppState) buildFileTreeTagTreeRows(filterLower string) []fileTreeTagRow {
	ft := &a.fileTree
	roots := a.vault.index.TagTree()
	if len(roots) == 0 {
		return nil
	}
	andSet := make(map[string]bool, len(ft.tagSelectedAND))
	for _, k := range ft.tagSelectedAND {
		andSet[k] = true
	}
	notSet := make(map[string]bool, len(ft.tagSelectedNOT))
	for _, k := range ft.tagSelectedNOT {
		notSet[k] = true
	}

	var rows []fileTreeTagRow
	if filterLower != "" {
		var collectFiltered func(nodes []*vault.TagNode, depth int) bool
		collectFiltered = func(nodes []*vault.TagNode, depth int) bool {
			anyMatched := false
			for _, n := range sortVaultTagNodes(nodes, ft.tagSortByName) {
				selfMatch := fuzzyMatchTagPath(n.Key, n.Label, filterLower)
				startIdx := len(rows)
				collapsed := ft.tagFilterCollapsed[n.Key]
				row := fileTreeTagRow{
					Kind:        fileTreeTagRowNode,
					Key:         n.Key,
					Label:       n.Label,
					Segment:     n.Segment,
					Depth:       depth,
					Count:       n.Total,
					Total:       n.Total,
					Direct:      n.Direct,
					HasChildren: len(n.Children) > 0,
					Expanded:    len(n.Children) > 0 && !collapsed,
					SelectedAND: andSet[n.Key],
					SelectedNOT: notSet[n.Key],
				}
				rows = append(rows, row)
				childStart := len(rows)
				childMatched := collectFiltered(n.Children, depth+1)
				if selfMatch || childMatched {
					if collapsed {
						rows = rows[:childStart]
						rows[startIdx].Expanded = false
					} else if !childMatched {
						rows[startIdx].Expanded = ft.tagExpanded[n.Key]
					}
					anyMatched = true
				} else {
					rows = rows[:startIdx]
				}
			}
			return anyMatched
		}
		collectFiltered(roots, 0)
		return rows
	}

	var walk func(nodes []*vault.TagNode, depth int)
	walk = func(nodes []*vault.TagNode, depth int) {
		for _, n := range sortVaultTagNodes(nodes, ft.tagSortByName) {
			exp := ft.tagExpanded[n.Key]
			rows = append(rows, fileTreeTagRow{
				Kind:        fileTreeTagRowNode,
				Key:         n.Key,
				Label:       n.Label,
				Segment:     n.Segment,
				Depth:       depth,
				Count:       n.Total,
				Total:       n.Total,
				Direct:      n.Direct,
				HasChildren: len(n.Children) > 0,
				Expanded:    exp,
				SelectedAND: andSet[n.Key],
				SelectedNOT: notSet[n.Key],
			})
			if exp && len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(roots, 0)
	return rows
}

func (a *AppState) buildFileTreeTagFacetRows(filterLower string) []fileTreeTagRow {
	ft := &a.fileTree
	facets := a.vault.index.CoOccurringTagsFiltered(ft.tagSelectedAND, ft.tagSelectedNOT, 200)
	if ft.tagSortByName && len(facets) > 1 {
		facets = slices.Clone(facets)
		slices.SortFunc(facets, func(x, y vault.TagFacet) int {
			return strings.Compare(x.Key, y.Key)
		})
	}
	andSet := make(map[string]bool, len(ft.tagSelectedAND))
	for _, k := range ft.tagSelectedAND {
		andSet[k] = true
	}
	notSet := make(map[string]bool, len(ft.tagSelectedNOT))
	for _, k := range ft.tagSelectedNOT {
		notSet[k] = true
	}
	coSet := make(map[string]bool, len(facets))
	var rows []fileTreeTagRow
	for _, f := range facets {
		coSet[f.Key] = true
		if filterLower != "" && !fuzzyMatchTagPath(f.Key, f.Label, filterLower) {
			continue
		}
		rows = append(rows, fileTreeTagRow{
			Kind:        fileTreeTagRowFacet,
			Key:         f.Key,
			Label:       f.Label,
			Segment:     f.Label,
			Depth:       0,
			Count:       f.Count,
			Total:       f.Total,
			SelectedNOT: notSet[f.Key],
		})
	}

	allTags := a.vault.index.TagList(vault.TagListOpts{SortByName: ft.tagSortByName})
	var others []vault.TagSummary
	for _, ts := range allTags {
		if andSet[ts.Key] || coSet[ts.Key] {
			continue
		}
		if filterLower != "" && !fuzzyMatchTagPath(ts.Key, ts.Label, filterLower) {
			continue
		}
		others = append(others, ts)
	}
	if len(others) > 0 {
		expanded := ft.tagOtherExpanded || filterLower != ""
		rows = append(rows, fileTreeTagRow{
			Kind:        fileTreeTagRowOtherHeader,
			Label:       locales.FileTreeTagsOther(),
			Segment:     locales.FileTreeTagsOther(),
			Depth:       0,
			Count:       len(others),
			HasChildren: true,
			Expanded:    expanded,
			Dimmed:      true,
		})
		if expanded {
			for _, ts := range others {
				rows = append(rows, fileTreeTagRow{
					Kind:        fileTreeTagRowFacet,
					Key:         ts.Key,
					Label:       ts.Label,
					Segment:     ts.Label,
					Depth:       1,
					Count:       ts.Total,
					Total:       ts.Total,
					Direct:      ts.Direct,
					SelectedNOT: notSet[ts.Key],
					Dimmed:      true,
				})
			}
		}
	}
	return rows
}

func (a *AppState) activateFileTreeTagRow(row fileTreeTagRow, mods ui.Modifiers) {
	ft := &a.fileTree
	if row.Kind == fileTreeTagRowOtherHeader {
		ft.tagOtherExpanded = !ft.tagOtherExpanded
		return
	}
	switch {
	case mods&(ui.Cmd|ui.Super) != 0:
		a.addFileTreeTagAND(row.Key)
	case mods&ui.Alt != 0:
		a.addFileTreeTagNOT(row.Key)
	default:
		a.selectFileTreeTagSingle(row.Key)
	}
}

func (a *AppState) handleFileTreeTagShortcuts(c *ui.Context, rows []fileTreeTagRow, k float32) {
	ft := &a.fileTree
	if c.Shortcut(0, ui.KeyEscape) {
		if ft.tagFilterInput != "" {
			ft.tagFilterInput = ""
			ft.tagSelectedIdx = 0
			ft.tagScroll.Y = 0
			return
		}
		if len(ft.tagSelectedAND) > 0 || len(ft.tagSelectedNOT) > 0 || ft.tagUntaggedActive {
			a.clearFileTreeTagSelection()
			return
		}
		a.revealMainWindow(true)
		return
	}
	if len(rows) == 0 {
		return
	}
	switch {
	case c.Shortcut(fileTreePrimaryModifier(), ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], ui.Cmd)
		return
	case c.Shortcut(ui.Alt, ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], ui.Alt)
		return
	case c.Shortcut(0, ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], 0)
		return
	}

	switch {
	case c.Shortcut(0, ui.KeyDown):
		moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), 1, k)
	case c.Shortcut(0, ui.KeyUp):
		moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), -1, k)
	case c.Shortcut(0, ui.KeyRight):
		row := rows[ft.tagSelectedIdx]
		if row.Kind == fileTreeTagRowOtherHeader {
			ft.tagOtherExpanded = true
		} else if row.HasChildren {
			if !row.Expanded {
				a.setFileTreeTagExpanded(row.Key, true)
			} else if ft.tagSelectedIdx+1 < len(rows) && rows[ft.tagSelectedIdx+1].Depth > row.Depth {
				moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), 1, k)
			}
		}
	case c.Shortcut(0, ui.KeyLeft):
		row := rows[ft.tagSelectedIdx]
		if row.Kind == fileTreeTagRowOtherHeader && row.Expanded {
			ft.tagOtherExpanded = false
		} else if row.HasChildren && row.Expanded {
			a.setFileTreeTagExpanded(row.Key, false)
		} else if row.Depth > 0 {
			for i := ft.tagSelectedIdx - 1; i >= 0; i-- {
				if rows[i].Depth < row.Depth {
					moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), i-ft.tagSelectedIdx, k)
					break
				}
			}
		}
	}
}

func (a *AppState) fileTreeModeBar(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	ui.Box(c.Key("ft-mode-wrap")).WidthPercent(100).Shrink(0).
		Padding(2*k, 10*k, 6*k, 10*k).Children(func() {
		ui.Row(c.Key("ft-mode-seg")).WidthPercent(100).Height(26*k).
			Padding(2*k).Gap(2*k).Radius(7*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
			AlignItems(ui.Center).Children(func() {
			tabBtn := func(key, label string, active bool, onClick func()) {
				btn := ui.ButtonBase(c.Key(key)).Grow(1).HeightPercent(100).Radius(5 * k).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).KeepFocus().
					Selected(active).Label(label)
				hover := components.HoverAmount(btn, btn.Hovered(), animate)
				if active {
					btn.Background(semantic.Surface.Elevated)
				} else {
					btn.Background(components.Blend(ui.Transparent, semantic.GhostElement.Hover, hover))
				}
				if btn.Clicked() {
					onClick()
				}
				btn.Children(func() {
					txtColor := semantic.Text.Muted
					weight := 500
					if active {
						txtColor = semantic.Text.Heading
						weight = 600
					}
					ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12 * k).
						FontWeight(weight).TextColor(txtColor).SingleLine()
				})
			}
			tabBtn("ft-mode-files", locales.FileTreeTabFiles(), ft.mode == fileTreeModeFiles, func() {
				a.setFileTreeMode(fileTreeModeFiles)
			})
			tabBtn("ft-mode-tags", locales.FileTreeTabTags(), ft.mode == fileTreeModeTags, func() {
				a.setFileTreeMode(fileTreeModeTags)
			})
		})
	})
}

func (a *AppState) fileTreeTagFilterBar(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	before := ft.tagFilterInput

	ui.Row(c.Key("ft-tag-filter-wrap")).WidthPercent(100).Shrink(0).
		Padding(2*k, 10*k, 8*k, 10*k).Gap(6 * k).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("ft-tag-filter-box")).Grow(1).MinWidth(0).Height(30*k).
			PaddingX(8*k).Gap(6*k).AlignItems(ui.Center).Radius(7*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			ui.Icon(c, components.IconSearch.SVG()).FontSize(13 * k).
				TextColor(semantic.Icon.Muted).Shrink(0)
			input := ui.TextInputBase(c.Key("ft-tag-filter-input"), &ft.tagFilterInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.FileTreeTagsFilterPlaceholder()).
				Label(locales.FileTreeTagsFilterPlaceholder()).Bind(&ft.filterField)
			input.OnTextKey(func(key ui.TextKey) bool {
				switch key.Key {
				case ui.KeyEscape:
					if key.Text() != "" {
						key.SetText("")
						ft.tagSelectedIdx, ft.tagScroll.Y = 0, 0
					} else {
						ft.focusList = true
					}
				case ui.KeyEnter, ui.KeyDown, ui.KeyUp:
					if value := key.Text(); value != ft.tagFilterInput {
						ft.tagFilterInput = value
						ft.tagSelectedIdx, ft.tagScroll.Y = 0, 0
					}
					rows := a.materializeFileTreeTagRows()
					if key.Key == ui.KeyEnter {
						if len(rows) > 0 {
							a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], key.Mods)
						}
					} else {
						step := 1
						if key.Key == ui.KeyUp {
							step = -1
						}
						moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), step, k)
					}
				default:
					return false
				}
				return true
			})
			if ft.focusSearch {
				ft.focusSearch = false
				input.Focus()
			}
			if ft.tagFilterInput != "" {
				clr := ui.ButtonBase(c.Key("ft-tag-filter-clear")).Size(18*k, 18*k).
					Radius(4 * k).AlignItems(ui.Center).Justify(ui.Center).
					FocusRing(false).KeepFocus().Label(locales.Clear())
				if clr.Clicked() {
					ft.tagFilterInput = ""
					ft.tagSelectedIdx = 0
					ft.tagScroll.Y = 0
				}
				clr.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(11 * k).
						TextColor(semantic.Icon.Muted)
				})
			}
		})

		sortLabel := locales.FileTreeTagsSortCount()
		if ft.tagSortByName {
			sortLabel = locales.FileTreeTagsSortName()
		}
		sortBtn := ui.ButtonBase(c.Key("ft-tag-sort-btn")).Height(30*k).PaddingX(8*k).
			Radius(7*k).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).KeepFocus().Label(sortLabel).
			Border(1, semantic.Border.Variant)
		sh := components.HoverAmount(sortBtn, sortBtn.Hovered(), animate)
		sortBtn.Background(components.Blend(semantic.Surface.Inset, semantic.Element.Hover, sh))
		if sortBtn.Clicked() {
			ft.tagSortByName = !ft.tagSortByName
			ft.tagScroll.Y = 0
		}
		sortBtn.Children(func() {
			ui.Text(c, sortLabel).Font(theme.UIFontFamily).FontSize(11 * k).
				FontWeight(500).TextColor(semantic.Text.Muted).SingleLine()
		})
	})

	if ft.tagFilterInput != before {
		ft.tagSelectedIdx = 0
		ft.tagScroll.Y = 0
	}
}

func (a *AppState) fileTreeTagFacetStrip(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	if len(ft.tagSelectedAND) == 0 && len(ft.tagSelectedNOT) == 0 && !ft.tagUntaggedActive {
		return
	}
	ui.Row(c.Key("ft-tag-facets")).WidthPercent(100).MinWidth(0).Shrink(0).Wrap().
		Padding(0, 10*k, 8*k, 10*k).Gap(4 * k).AlignItems(ui.Center).Children(func() {
		chip := func(key, text string, bg, fg ui.Color, onRemove func()) {
			btn := ui.ButtonBase(c.Key(key)).Height(22 * k).PaddingX(7 * k).Radius(11 * k).
				AlignItems(ui.Center).FocusRing(false).KeepFocus().Label(text)
			h := components.HoverAmount(btn, btn.Hovered(), animate)
			btn.Background(components.Blend(bg, semantic.Element.Hover, h*0.35))
			if btn.Clicked() {
				onRemove()
			}
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4 * k).Children(func() {
					ui.Text(c, text).Font(theme.UIFontFamily).FontSize(11.5 * k).
						FontWeight(500).TextColor(fg).SingleLine()
					ui.Text(c, "×").Font(theme.UIFontFamily).FontSize(11.5 * k).
						TextColor(fg.Alpha(0.75)).SingleLine()
				})
			})
		}

		if ft.tagUntaggedActive {
			chip("ft-chip-untagged", locales.FileTreeTagsUntagged(), semantic.Tag.Background, semantic.Tag.Foreground, func() {
				a.clearFileTreeTagSelection()
			})
		}
		for _, tagKey := range slices.Clone(ft.tagSelectedAND) {
			tk := tagKey
			label := "#" + a.fileTreeTagLabel(tk)
			chip("ft-chip-and-"+tk, label, semantic.Tag.Background, semantic.Tag.Foreground, func() {
				a.removeFileTreeTagAND(tk)
			})
		}
		for _, tagKey := range slices.Clone(ft.tagSelectedNOT) {
			tk := tagKey
			label := "−#" + a.fileTreeTagLabel(tk)
			chip("ft-chip-not-"+tk, label, semantic.Status.Danger.Background, semantic.Status.Danger.Foreground, func() {
				a.removeFileTreeTagNOT(tk)
			})
		}

		clrBtn := ui.ButtonBase(c.Key("ft-tag-facets-clear")).Height(22 * k).PaddingX(6 * k).
			Radius(5 * k).AlignItems(ui.Center).FocusRing(false).KeepFocus().
			Label(locales.FileTreeTagsClear())
		ch := components.HoverAmount(clrBtn, clrBtn.Hovered(), animate)
		clrBtn.Background(components.Blend(ui.Transparent, semantic.GhostElement.Hover, ch))
		if clrBtn.Clicked() {
			a.clearFileTreeTagSelection()
		}
		clrBtn.Children(func() {
			ui.Text(c, locales.FileTreeTagsClear()).Font(theme.UIFontFamily).FontSize(11.5 * k).
				TextColor(semantic.Text.Muted).SingleLine()
		})
	})
}

func (a *AppState) fileTreeTagList(c *ui.Context, semantic theme.Theme, rows []fileTreeTagRow, k float32, animate bool) {
	ft := &a.fileTree
	rowH := fileTreeRowHeight * k
	scroll := ui.Scroll(c.Key("ft-tag-scroll")).WidthPercent(100).Grow(1).MinHeight(0).
		TrackScroll(&ft.tagScroll).Focusable().TextCaret(ui.Rect{}).InputMethod(false).
		HandleInput(a.fileTreeListInput)
	if ft.focusList {
		ft.focusList = false
		scroll.Focus(ui.FocusOptions{PreventScroll: true})
	} else {
		scroll.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	viewH := ft.tagScroll.Bounds(c).H
	if viewH <= 0 {
		_, winH := c.Size()
		viewH = max(winH-160*k, 220*k)
	}
	first := max(0, int(ft.tagScroll.Y/rowH)-fileTreeOverscanRows)
	last := min(len(rows), int((ft.tagScroll.Y+viewH)/rowH)+fileTreeOverscanRows+1)

	selectedBg := ui.Color{R: 0xEA, G: 0xEC, B: 0xF2, A: 0xFF}
	if semantic.Dark {
		selectedBg = ui.Color{R: 0x34, G: 0x37, B: 0x41, A: 0xFF}
	}

	scroll.Children(func() {
		if len(rows) == 0 {
			ui.Column(c.Key("ft-tag-empty")).WidthPercent(100).MinHeight(viewH).
				AlignItems(ui.Center).Justify(ui.Center).Padding(20 * k).Children(func() {
				ui.Text(c, locales.FileTreeTagsEmpty()).Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Muted)
			})
			return
		}
		ui.Column(c.Key("ft-tag-rows")).WidthPercent(100).PaddingY(4 * k).Children(func() {
			if first > 0 {
				ui.Box(c.Key("ft-tag-spacer-top")).WidthPercent(100).
					Height(float32(first) * rowH).Shrink(0)
			}
			for i := first; i < last; i++ {
				a.fileTreeTagRowView(c, semantic, i, rows[i], rowH, k, animate, selectedBg)
			}
			if last < len(rows) {
				ui.Box(c.Key("ft-tag-spacer-bot")).WidthPercent(100).
					Height(float32(len(rows)-last) * rowH).Shrink(0)
			}
		})
	})
}

func (a *AppState) fileTreeTagRowView(
	c *ui.Context,
	semantic theme.Theme,
	idx int,
	row fileTreeTagRow,
	rowH, k float32,
	animate bool,
	selectedBg ui.Color,
) {
	ft := &a.fileTree
	isFocused := idx == ft.tagSelectedIdx

	if row.Kind == fileTreeTagRowOtherHeader {
		btn := ui.ButtonBase(c.Key("ft-tag-other-hdr")).WidthPercent(100).Height(rowH).Shrink(0).
			FocusRing(false).KeepFocus().Label(row.Label)
		h := components.HoverAmount(btn, btn.Hovered(), animate)
		bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, h)
		if isFocused {
			bg = selectedBg
		}
		btn.Background(bg)
		if btn.Clicked() {
			ft.tagSelectedIdx = idx
			ft.tagOtherExpanded = !ft.tagOtherExpanded
		}
		btn.Children(func() {
			ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).
				Padding(0, 10*k, 0, 8*k).Gap(4 * k).Children(func() {
				chev := components.IconChevronRight.SVG()
				if row.Expanded {
					chev = components.IconChevronDown.SVG()
				}
				ui.Icon(c, chev).FontSize(12 * k).TextColor(semantic.Icon.Muted).Shrink(0)
				ui.Text(c, row.Label).Font(theme.UIFontFamily).FontSize(12 * k).
					FontWeight(500).TextColor(semantic.Text.Muted).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, components.Thousands(row.Count)).Font(theme.UIFontFamily).
					FontSize(11 * k).TextColor(semantic.Text.Muted).FontFeatures("tnum").Shrink(0)
			})
		})
		return
	}

	rowKey := "ft-tag-row-" + row.Key
	if row.Dimmed {
		rowKey = "ft-tag-other-" + row.Key
	}

	container := ui.Row(c.Key(rowKey)).WidthPercent(100).Height(rowH).Shrink(0).
		AlignItems(ui.Center).Padding(0, 6*k, 0, 8*k+float32(row.Depth)*fileTreeIndentPerLevel*k)
	rowHovered := container.Hovered()
	hover := components.HoverAmount(container, rowHovered, animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, hover)
	if isFocused || row.SelectedAND {
		bg = selectedBg
	}
	container.Background(bg)

	container.Children(func() {
		if row.SelectedAND {
			ui.Box(c).Absolute().Left(0).Top(2 * k).Bottom(2 * k).Width(2 * k).
				Background(semantic.Accent.Foreground).IgnoreInput(true)
		}

		if row.HasChildren {
			chevBtn := ui.ButtonBase(c.Key(rowKey+"-chev")).Size(18*k, 18*k).Radius(4 * k).
				Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label(row.Segment)
			ch := components.HoverAmount(chevBtn, chevBtn.Hovered(), animate)
			chevBtn.Background(components.Blend(ui.Transparent, semantic.Element.Hover, ch))
			if chevBtn.Clicked() {
				a.toggleFileTreeTagExpanded(row.Key)
			}
			chevBtn.Children(func() {
				chev := components.IconChevronRight.SVG()
				if row.Expanded {
					chev = components.IconChevronDown.SVG()
				}
				ui.Icon(c, chev).FontSize(12 * k).TextColor(semantic.Icon.Muted)
			})
		} else if row.Kind == fileTreeTagRowNode {
			ui.Box(c).Width(18 * k).Shrink(0)
		}

		displayText := "#" + row.Segment
		if row.SelectedNOT {
			displayText = "−#" + row.Segment
		}
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).Grow(1).MinWidth(0).Height(rowH).
			Padding(0, 4*k, 0, 2*k).AlignItems(ui.Center).FocusRing(false).KeepFocus().
			Background(ui.Transparent).Label(displayText)
		if mainBtn.Clicked() {
			ft.tagSelectedIdx = idx
			a.activateFileTreeTagRow(row, mainBtn.ClickModifiers())
		}
		mainBtn.Children(func() {
			ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).Gap(6 * k).Children(func() {
				txtColor := semantic.Text.Default
				if row.Dimmed {
					txtColor = semantic.Text.Muted
				} else if row.SelectedAND {
					txtColor = semantic.Accent.Foreground
				} else if row.SelectedNOT {
					txtColor = semantic.Status.Danger.Foreground
				}
				weight := 400
				if row.SelectedAND {
					weight = 600
				}
				ui.Text(c, displayText).Font(theme.UIFontFamily).FontSize(13 * k).
					FontWeight(weight).TextColor(txtColor).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, components.Thousands(row.Count)).Font(theme.UIFontFamily).
					FontSize(11 * k).TextColor(semantic.Text.Muted).
					FontFeatures("tnum").Shrink(0)
			})
		})

		if rowHovered && !row.SelectedAND {
			addBtn := ui.ButtonBase(c.Key(rowKey+"-add")).Size(18*k, 18*k).Radius(4 * k).
				Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label("+")
			ah := components.HoverAmount(addBtn, addBtn.Hovered(), animate)
			addBtn.Background(components.Blend(ui.Transparent, semantic.Element.Hover, ah))
			if addBtn.Clicked() {
				ft.tagSelectedIdx = idx
				a.addFileTreeTagAND(row.Key)
			}
			addBtn.Children(func() {
				ui.Icon(c, components.IconPlus.SVG()).FontSize(11 * k).TextColor(semantic.Icon.Muted)
			})
		}
	})
}

func (a *AppState) fileTreeTagUntaggedRow(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	count := a.fileTreeTagUntaggedCount()
	label := locales.FileTreeTagsUntagged()

	btn := ui.ButtonBase(c.Key("ft-tag-untagged")).WidthPercent(100).Height(32 * k).Shrink(0).
		FocusRing(false).KeepFocus().Label(label)
	hover := components.HoverAmount(btn, btn.Hovered(), animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, hover)
	if ft.tagUntaggedActive {
		bg = semantic.Tag.Background
	}
	btn.Background(bg)
	if btn.Clicked() {
		a.selectFileTreeTagUntagged()
	}
	btn.Children(func() {
		ui.Row(c).WidthPercent(100).Height(32 * k).AlignItems(ui.Center).
			PaddingX(12 * k).Gap(6 * k).Children(func() {
			txtColor := semantic.Text.Muted
			if ft.tagUntaggedActive {
				txtColor = semantic.Tag.Foreground
			}
			ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
				FontWeight(500).TextColor(txtColor).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, components.Thousands(count)).Font(theme.UIFontFamily).
				FontSize(11 * k).TextColor(semantic.Text.Muted).
				FontFeatures("tnum").Shrink(0)
		})
	})
}
