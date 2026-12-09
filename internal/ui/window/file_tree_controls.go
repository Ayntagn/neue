package window

import (
	"path/filepath"
	"strconv"
	"time"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func (a *AppState) fileTreeVaultChoices(m *ui.Menu) int {
	if a.vault == nil || a.vault.mgr == nil {
		return 0
	}
	vaults := a.vault.mgr.Vaults()
	for _, v := range vaults {
		if m.Item(v.Name).ID(v.Root).Checked(v.Root == a.fileTree.vaultRoot).Chosen() {
			a.setFileTreeVault(v.Root)
		}
	}
	return len(vaults)
}

func (a *AppState) fileTreeVaultMenu(m *ui.Menu) {
	if a.fileTreeVaultChoices(m) != 0 {
		m.Separator()
	}
	if m.Item(locales.FileTreeOpenVault()).Chosen() {
		a.openFileTreeVaultDialog()
	}
}

func (a *AppState) fileTreeRootMenu(m *ui.Menu) {
	root := a.ensureFileTreeVault()
	if m.Item(locales.FileTreeNewNote()).Chosen() {
		a.startFileTreeCreate(fileTreeRowNote, "")
	}
	if m.Item(locales.FileTreeNewFolder()).Disabled(root == "").Chosen() {
		a.startFileTreeCreate(fileTreeRowFolder, "")
	}
	m.Separator()
	if m.Item(locales.FileTreeRevealVaultInFinder()).Disabled(root == "").Chosen() {
		a.RevealPathInFinder(root)
	}
	m.Submenu(locales.FileTreeSwitchVault(), func(sub *ui.Menu) {
		a.fileTreeVaultChoices(sub)
	}).Disabled(root == "")
	if m.Item(locales.FileTreeOpenVault()).Chosen() {
		a.openFileTreeVaultDialog()
	}
}

func (a *AppState) fileTreeRowMenu(m *ui.Menu, row fileTreeRow) {
	folder := row.Kind == fileTreeRowFolder
	if folder {
		if m.Item(locales.FileTreeNewNoteHere()).Chosen() {
			a.startFileTreeCreate(fileTreeRowNote, row.RelPath)
		}
		if m.Item(locales.FileTreeNewFolder()).Chosen() {
			a.startFileTreeCreate(fileTreeRowFolder, row.RelPath)
		}
	} else {
		if m.Item(locales.FileTreeOpen()).Chosen() {
			a.fileTreeOpenRow(row, openInPlace, true)
		}
		if m.Item(locales.FileTreeOpenNewTab()).Chosen() {
			a.fileTreeOpenRow(row, openNewTab, false)
		}
		if m.Item(locales.FileTreeOpenBeside()).Chosen() {
			a.fileTreeOpenRow(row, openBeside, false)
		}
	}
	m.Separator()
	if m.Item(locales.FileTreeRename()).Chosen() {
		a.startFileTreeRename(row)
	}
	if !folder && m.Item(locales.FileTreeDuplicate()).Chosen() {
		a.fileTreeDuplicate(row)
	}
	a.fileTreeMoveMenu(m, row)
	pin := locales.FileTreePin()
	if a.fileTreePinned(row) {
		pin = locales.FileTreeUnpin()
	}
	if m.Item(pin).Chosen() {
		a.toggleFileTreePin(row)
	}
	if folder {
		if m.Item(locales.FileTreeSearchInFolder()).Chosen() {
			a.searchInFileTreeFolder(row)
		}
		if m.Item(locales.FileTreeCollapseChildren()).Chosen() {
			a.collapseFileTreeFolders(row.RelPath)
		}
	} else if m.Item(locales.FileTreeCopyWikilink()).Chosen() {
		a.copyFileTreeWikilink(row)
	}
	if m.Item(locales.FileTreeRevealInFinder()).Chosen() {
		a.RevealPathInFinder(row.AbsPath)
	}
	m.Separator()
	if m.Item(locales.FileTreeMoveToTrash()).Chosen() {
		a.requestFileTreeTrash(row)
	}
}

func (a *AppState) fileTreeMoveMenu(m *ui.Menu, row fileTreeRow) {
	var targets []string
	if fileTreeValidDestination(row, "") {
		targets = append(targets, "")
	}
	for _, folder := range a.vault.index.AllSubfolders(a.fileTree.vaultRoot) {
		if fileTreeValidDestination(row, folder.RelPath) {
			targets = append(targets, folder.RelPath)
		}
	}
	m.Submenu(locales.FileTreeMoveTo(), func(sub *ui.Menu) {
		for _, rel := range targets {
			label := rel
			if rel == "" {
				label = locales.FileTreeVaultRoot()
			}
			if sub.Item(label).Chosen() {
				a.fileTreeMove(row, rel)
			}
		}
	}).Disabled(len(targets) == 0)
}

func (a *AppState) fileTreeFolderActions(c *ui.Context, semantic theme.Theme, row fileTreeRow, idx int, k float32) {
	// The controls get their own presses before the viewport's drag handler.
	keepPress := func(ui.InputEvent) bool { return false }
	add := ui.ButtonBase(c.Key("ft-add-here")).Size(20*k, 20*k).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Radius(4 * k).FocusRing(false).KeepFocus().
		Label(locales.FileTreeNewNoteHere()).Tooltip(locales.FileTreeNewNoteHere()).HandleInput(keepPress)
	if add.Hovered() {
		add.Background(semantic.Element.Hover)
	}
	if add.Clicked() {
		a.fileTree.selectedIdx = idx
		a.startFileTreeCreate(fileTreeRowNote, row.RelPath)
	}
	add.Children(func() {
		ui.Icon(c, components.IconPlus.SVG()).FontSize(13 * k).TextColor(semantic.Icon.Muted)
	})
	more := ui.ButtonBase(c.Key("ft-folder-more")).Size(20*k, 20*k).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).Radius(4 * k).FocusRing(false).KeepFocus().
		Label(locales.KeyMenu()).HandleInput(keepPress)
	if more.Hovered() {
		more.Background(semantic.Element.Hover)
	}
	more.Menu(func(m *ui.Menu) {
		a.fileTree.selectedIdx = idx
		a.fileTreeRowMenu(m, row)
	})
	more.Children(func() {
		ui.Text(c, "⋯").Font(theme.UIFontFamily).FontSize(14 * k).TextColor(semantic.Text.Muted)
	})
}

// One inline row may be taller than its siblings. Share the same offsets
// between virtualization, keyboard reveal, and pointer hit-testing.
type fileTreeListLayout struct {
	rowH, pad float32
	inline    int
	extra     float32
}

func (l fileTreeListLayout) top(i int) float32 {
	y := l.pad + float32(i)*l.rowH
	if l.inline >= 0 && i > l.inline {
		y += l.extra
	}
	return y
}

func (l fileTreeListLayout) rowAt(y float32) int {
	y -= l.pad
	if y < 0 {
		return -1
	}
	if l.inline >= 0 {
		inlineEnd := float32(l.inline+1) * l.rowH
		if y >= inlineEnd && y < inlineEnd+l.extra {
			return l.inline
		}
		if y >= inlineEnd+l.extra {
			y -= l.extra
		}
	}
	return int(y / l.rowH)
}

func (a *AppState) fileTreeListRows(k float32) ([]fileTreeRow, fileTreeListLayout) {
	ft := &a.fileTree
	rows := a.materializeFileTreeRows()
	layout := fileTreeListLayout{rowH: fileTreeRowHeight * k, pad: 4 * k, inline: -1}
	if edit := ft.edit; edit != nil {
		if edit.original == "" && edit.parent == "" {
			layout.inline = 0
		}
		for i, row := range rows {
			switch {
			case edit.original != "" && row.AbsPath == edit.original:
				layout.inline = i
			case edit.original == "" && edit.parent != "" && row.Kind == fileTreeRowFolder && row.RelPath == edit.parent:
				layout.inline = i + 1
			}
		}
		if layout.inline >= 0 {
			if edit.original == "" {
				depth := 0
				if edit.parent != "" {
					depth = rows[layout.inline-1].Depth + 1
				}
				withEdit := make([]fileTreeRow, 0, len(rows)+1)
				withEdit = append(withEdit, rows[:layout.inline]...)
				withEdit = append(withEdit, fileTreeRow{Kind: fileTreeRowCreate, Depth: depth, RelPath: edit.parent})
				rows = append(withEdit, rows[layout.inline:]...)
			}
			if edit.validation != "" {
				layout.extra = layout.rowH
			}
		} else {
			a.cancelFileTreeEdit()
		}
	} else if ft.confirmTrash != nil {
		for i, row := range rows {
			if row.AbsPath == ft.confirmTrash.row.AbsPath {
				layout.inline, layout.extra = i, 2*layout.rowH
				break
			}
		}
		if layout.inline < 0 {
			a.setFileTreeTrashConfirmation(nil)
		}
	}
	return rows, layout
}

func (a *AppState) fileTreeList(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	rows, layout := a.fileTreeListRows(k)
	viewport := ft.scroll.Bounds(c)
	expanded := ft.expandedRev
	a.advanceFileTreeDrag(c, viewport, rows, layout)
	if expanded != ft.expandedRev {
		rows, layout = a.fileTreeListRows(k)
	}
	reveal := -1
	if layout.inline >= 0 && (ft.showSelection || ft.edit != nil && ft.edit.focus) {
		reveal = layout.inline
		ensureFileTreeVisible(c, &ft.scroll, layout.top(layout.inline), layout.rowH+layout.extra)
		ft.showSelection = false
	} else if ft.showSelection && ft.selectedIdx >= 0 && ft.selectedIdx < len(rows) {
		reveal = ft.selectedIdx
		ensureFileTreeVisible(c, &ft.scroll, layout.top(ft.selectedIdx), layout.rowH)
		ft.showSelection = false
	}

	activePath := a.activeDiskNotePath()
	viewH := viewport.H
	if viewH <= 0 {
		viewH = ft.height
	}
	first := min(len(rows), max(0, layout.rowAt(ft.scroll.Y)-fileTreeOverscanRows))
	last := min(len(rows), layout.rowAt(ft.scroll.Y+viewH)+fileTreeOverscanRows+1)
	ui.Column(c.Key("ft-list-wrap")).WidthPercent(100).Grow(1).MinHeight(0).Children(func() {
		scroll := ui.Scroll(c.Key("ft-scroll")).WidthPercent(100).Grow(1).MinHeight(0).
			TrackScroll(&ft.scroll).Focusable().TextCaret(ui.Rect{}).InputMethod(false).
			HandleInput(func(ev ui.InputEvent) bool {
				if a.fileTreeListInput(ev) {
					return true
				}
				return a.handleFileTreePointer(c, ev, rows, layout)
			}).ContextMenu(a.fileTreeRootMenu)
		if ft.focusList && ft.edit == nil {
			ft.focusList = false
			scroll.Focus(ui.FocusOptions{PreventScroll: true})
		} else if !ft.focusSearch && ft.edit == nil {
			scroll.AutoFocus(ui.FocusOptions{PreventScroll: true})
		}

		scroll.Children(func() {
			if len(rows) == 0 {
				a.fileTreeEmpty(c, semantic, k, viewH)
				return
			}
			ui.Column(c.Key("ft-rows")).WidthPercent(100).PaddingY(layout.pad).Children(func() {
				next := 0
				spaceTo := func(i int) {
					if i > next {
						ui.Box(c.Key("ft-spacer-" + strconv.Itoa(next))).Height(layout.top(i) - layout.top(next)).Shrink(0)
					}
				}
				draw := func(i int) {
					spaceTo(i)
					next = i + 1
					row := rows[i]
					if i == layout.inline {
						if ft.edit != nil {
							a.fileTreeInlineEdit(c, semantic, row, k, layout)
						} else if ft.confirmTrash != nil {
							confirm := a.fileTreeInlineTrash(c, semantic, k, layout)
							if i == reveal {
								confirm.ScrollIntoView()
							}
						}
						return
					}
					idx := i
					if layout.inline >= 0 && rows[layout.inline].Kind == fileTreeRowCreate && i > layout.inline {
						idx--
					}
					item := a.fileTreeRowView(c, semantic, idx, row, layout.rowH, k, animate, activePath, semantic.Element.Selected)
					if i == reveal {
						item.ScrollIntoView()
					}
				}
				if layout.inline >= 0 && layout.inline < first {
					draw(layout.inline)
				}
				for i := first; i < last; i++ {
					draw(i)
				}
				if layout.inline >= last {
					draw(layout.inline)
				}
				spaceTo(len(rows))
			})
		})
		if d := ft.drag; d != nil && d.valid && d.destination == "" {
			ui.Box(c.Key("ft-drop-root")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
				Border(1, semantic.Border.Selected).IgnoreInput(true)
		}
	})
}

func (a *AppState) fileTreeEmpty(c *ui.Context, semantic theme.Theme, k, viewH float32) {
	msg := ""
	if a.fileTree.vaultRoot == "" {
		msg = locales.FileTreeOpenVault()
	} else if a.fileTree.filterApplied != "" {
		msg = locales.FileTreeNoMatches()
	}
	if msg != "" {
		ui.Column(c.Key("ft-empty")).WidthPercent(100).MinHeight(viewH).Padding(20 * k).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, msg).Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
	}
}

func (a *AppState) fileTreeInlineEdit(c *ui.Context, semantic theme.Theme, row fileTreeRow, k float32, layout fileTreeListLayout) {
	ft := &a.fileTree
	edit := ft.edit
	parent := filepath.Join(ft.vaultRoot, filepath.FromSlash(edit.parent))
	pad := 8*k + float32(row.Depth)*fileTreeIndentPerLevel*k
	placeholder := locales.FileTreeNoteNamePlaceholder()
	if edit.kind == fileTreeRowFolder {
		placeholder = locales.FileTreeFolderNamePlaceholder()
	}
	ui.Column(c.Key("ft-edit-"+row.RelPath)).WidthPercent(100).Shrink(0).
		Height(layout.rowH+layout.extra).Padding(0, 10*k, 0, pad).Children(func() {
		before := edit.text
		wasFocused := edit.focus
		input := ui.TextInputBase(c.Key("ft-edit-input"), &edit.text).
			WidthPercent(100).Height(layout.rowH).Shrink(0).PaddingX(6*k).
			Radius(4*k).Background(semantic.Surface.Inset).Border(1, semantic.Border.Focused).
			Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Default).
			Placeholder(placeholder).Label(placeholder).Bind(&ft.editField)
		input.OnTextKey(func(key ui.TextKey) bool {
			if ft.edit != edit || key.Mods != 0 {
				return false
			}
			switch key.Key {
			case ui.KeyEscape:
				a.cancelFileTreeEdit()
			case ui.KeyEnter:
				edit.text = key.Text()
				a.finishFileTreeEdit(true)
			default:
				return false
			}
			return true
		})
		if wasFocused {
			edit.focus = false
			ft.editField.SelectAll(c)
		} else if input.Submitted() {
			a.finishFileTreeEdit(true)
		} else if input.FocusLeft() || input.PressedOutside() {
			a.finishFileTreeEdit(false)
		}
		if ft.edit != edit {
			return
		}
		if before != edit.text {
			edit.validation = ""
			if _, err := edit.validate(parent); err != nil {
				edit.validation = fileTreeErrorMessage(err)
			}
			c.AnimationFrame()
		}
		if edit.validation != "" {
			ui.Text(c, edit.validation).Font(theme.UIFontFamily).FontSize(11*k).
				TextColor(semantic.Status.Danger.Foreground).Padding(2*k, 0, 0, 0)
		}
	})
}

func (a *AppState) fileTreeInlineTrash(c *ui.Context, semantic theme.Theme, k float32, layout fileTreeListLayout) ui.Element {
	pending := a.fileTree.confirmTrash
	return ui.Column(c.Key("ft-confirm-trash")).WidthPercent(100).Height(layout.rowH+layout.extra).Shrink(0).
		Padding(6*k, 10*k, 6*k, 10*k).Gap(4 * k).Background(semantic.Status.Danger.Background).Children(func() {
		ui.Text(c, locales.FileTreeTrashFolderConfirm(pending.count)).Font(theme.UIFontFamily).
			FontSize(12 * k).TextColor(semantic.Text.Default)
		ui.Row(c).WidthPercent(100).Gap(6 * k).AlignItems(ui.Center).Children(func() {
			components.Button{
				Key: "ft-trash-confirm", Label: locales.FileTreeMoveToTrash(), Size: components.CompactButton,
				Style: components.SubtleButton, Action: a.confirmFileTreeTrash,
			}.View(c, semantic)
			components.Button{
				Key: "ft-trash-cancel", Label: locales.Cancel(), Size: components.CompactButton,
				Style: components.SubtleButton, Action: func() {
					a.setFileTreeTrashConfirmation(nil)
					a.fileTree.focusList = true
				},
			}.View(c, semantic)
		})
	})
}

type fileTreeToastKind uint8

const (
	fileTreeToastInfo fileTreeToastKind = iota
	fileTreeToastUndo
	fileTreeToastError
)

type fileTreeToast struct {
	text      string
	kind      fileTreeToastKind
	undoID    uint64
	remaining time.Duration
	tick      time.Time
	hovered   bool
}

func (a *AppState) postFileTreeUndoToast(text string, id uint64) {
	if id == 0 {
		a.postFileTreeToast(text, fileTreeToastInfo)
		return
	}
	a.postFileTreeToast(text, fileTreeToastUndo)
	a.fileTree.toast.undoID = id
}

func (a *AppState) postFileTreeToast(text string, kind fileTreeToastKind) {
	duration := 6 * time.Second
	if kind == fileTreeToastError {
		duration = 8 * time.Second
	}
	a.fileTree.toast = &fileTreeToast{text: text, kind: kind, remaining: duration}
	a.redraw()
}

func (a *AppState) fileTreeToastView(c *ui.Context, semantic theme.Theme, k float32) {
	toast := a.fileTree.toast
	if toast == nil {
		return
	}
	now := c.Now()
	if toast.tick.IsZero() {
		c.Announce(toast.text)
	} else if !toast.hovered {
		toast.remaining -= now.Sub(toast.tick)
	}
	toast.tick = now
	if toast.remaining <= 0 {
		a.fileTree.toast = nil
		return
	}
	status := semantic.Status.Info
	if toast.kind == fileTreeToastError {
		status = semantic.Status.Danger
	}
	strip := ui.Row(c.Key("ft-toast")).WidthPercent(100).Shrink(0).
		MinHeight(32*k).Padding(4*k, 10*k, 4*k, 10*k).AlignItems(ui.Center).
		Gap(6 * k).Background(status.Background)
	toast.hovered = strip.Hovered()
	if !toast.hovered {
		c.After(toast.remaining)
	}
	strip.Children(func() {
		ui.Text(c, toast.text).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(status.Foreground).Grow(1).MinWidth(0)
		if toast.kind == fileTreeToastUndo && toast.undoID != 0 {
			components.Button{
				Key: "ft-toast-undo-" + strconv.FormatUint(toast.undoID, 10), Label: locales.Undo(), Style: components.SubtleButton,
				Size: components.CompactButton, Action: func() { a.undoFileTreeOpID(toast.undoID) },
			}.View(c, semantic).Shrink(0)
		}
	})
}
