package ui

import (
	"path"
	"slices"
	"strconv"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

const vaultFileRowHeight = 24

// The snapshot owns its sibling slices and can be shared between windows.
// Entry metadata and child slices belong to the Vault index.
type vaultTreeSnapshot struct {
	folders map[string]*vaultTreeFolder
}

type vaultTreeNode struct {
	name, path string
	folder     *vaultTreeFolder
}

type vaultTreeFolder struct {
	children []vaultTreeNode
	count    string
	label    string
}

func sameVaultTreeStructure(left, right []workspace.Entry) bool {
	if len(left) != len(right) {
		return false
	}
	if len(left) == 0 || &left[0] == &right[0] {
		return true
	}
	for index, a := range left {
		b := right[index]
		if a.Name != b.Name || a.Path != b.Path || a.IsDir != b.IsDir || a.IsDir && !sameVaultTreeStructure(a.Children, b.Children) {
			return false
		}
	}
	return true
}

func newVaultTreeSnapshot(entries []workspace.Entry) *vaultTreeSnapshot {
	snapshot := &vaultTreeSnapshot{folders: make(map[string]*vaultTreeFolder)}
	withGraphNameComparer(func(compare func(string, string) int) {
		var build func(string, string, []workspace.Entry) (*vaultTreeFolder, int)
		build = func(relative, name string, entries []workspace.Entry) (*vaultTreeFolder, int) {
			folder := &vaultTreeFolder{children: make([]vaultTreeNode, len(entries))}
			count := 0
			for i, entry := range entries {
				node := vaultTreeNode{name: entry.Name, path: entry.Path}
				if entry.IsDir {
					var descendants int
					node.folder, descendants = build(entry.Path, entry.Name, entry.Children)
					count += descendants
				} else {
					count++
				}
				folder.children[i] = node
			}
			// EV-UI-197. Use localized name order within folders and files.
			slices.SortStableFunc(folder.children, func(a, b vaultTreeNode) int {
				switch {
				case a.folder != nil && b.folder == nil:
					return -1
				case a.folder == nil && b.folder != nil:
					return 1
				default:
					return compare(a.name, b.name)
				}
			})
			folder.count = strconv.Itoa(count)
			folder.label = name + ", " + folder.count
			snapshot.folders[relative] = folder
			return folder, count
		}
		build(".", "", entries)
	})
	return snapshot
}

type vaultTreeOrderKey struct {
	snapshot *vaultTreeSnapshot
	revision *bool
	enabled  bool
	showAll  bool
}

// Only folders with a manual order need sibling slices of their own.
type vaultTreeOrderView struct {
	key    vaultTreeOrderKey
	manual map[string][]vaultTreeNode
}

func (v *vaultTreeOrderView) siblings(folder string) []vaultTreeNode {
	if nodes, ok := v.manual[folder]; ok {
		return nodes
	}
	if f := v.key.snapshot.folders[folder]; f != nil {
		return f.children
	}
	return nil
}

type vaultTreeRow struct {
	node                 *vaultTreeNode
	depth, parent, after int
	open                 bool
}

type vaultTreeRows struct {
	ordered   *vaultTreeOrderView
	expansion uint64
	rows      []vaultTreeRow
	byPath    map[string]int
}

type vaultTreeState struct {
	ordered   *vaultTreeOrderView
	visible   *vaultTreeRows
	expanded  map[string]bool
	expansion uint64
	control   mygoui.VirtualTreeState
}

func (app *workspaceWindow) setVaultFolderOpen(folder string, open bool) {
	if folder == "." || folder == "" || app.vaultTree.expanded[folder] == open {
		return
	}
	if open {
		if app.vaultTree.expanded == nil {
			app.vaultTree.expanded = make(map[string]bool)
		}
		app.vaultTree.expanded[folder] = true
	} else {
		delete(app.vaultTree.expanded, folder)
	}
	app.vaultTree.expansion++
}

func (app *workspaceWindow) orderedVaultTree() *vaultTreeOrderView {
	state := &app.vaultTree
	if app.vaultTreeEntries == nil {
		app.vaultTreeEntries = newVaultTreeSnapshot(app.entries)
	}
	order := app.preferences.VaultFileOrders[app.root]
	key := vaultTreeOrderKey{snapshot: app.vaultTreeEntries, revision: order.revision, enabled: order.Enabled, showAll: app.preferences.VaultShowAllFiles}
	if state.ordered == nil || state.ordered.key != key {
		ordered := &vaultTreeOrderView{key: key}
		if order.Enabled && len(order.Folders) > 0 {
			ordered.manual = make(map[string][]vaultTreeNode, len(order.Folders))
			for folder, ranks := range order.Folders {
				if f := key.snapshot.folders[folder]; f != nil && len(f.children) > 1 && len(ranks) > 0 {
					ordered.manual[folder] = arrangeVaultSiblings(ranks, f.children)
				}
			}
		}
		state.ordered = ordered
	}
	return state.ordered
}

func (app *workspaceWindow) visibleVaultTree() *vaultTreeRows {
	state := &app.vaultTree
	ordered := app.orderedVaultTree()
	if cached := state.visible; cached != nil && cached.ordered == ordered && cached.expansion == state.expansion {
		return cached
	}
	roots := ordered.siblings(".")
	visible := &vaultTreeRows{
		ordered: ordered, expansion: state.expansion,
		rows: make([]vaultTreeRow, 0, len(roots)), byPath: make(map[string]int, len(roots)),
	}
	var flatten func([]vaultTreeNode, int, int)
	flatten = func(siblings []vaultTreeNode, depth, parent int) {
		for i := range siblings {
			node := &siblings[i]
			index := len(visible.rows)
			open := node.folder != nil && state.expanded[node.path]
			visible.rows = append(visible.rows, vaultTreeRow{node: node, depth: depth, parent: parent, open: open})
			visible.byPath[node.path] = index
			if open {
				flatten(ordered.siblings(node.path), depth+1, index)
			}
			visible.rows[index].after = len(visible.rows)
		}
	}
	flatten(roots, 0, -1)
	state.visible = visible
	return visible
}

func (app *workspaceWindow) revealFolder(relative string) {
	app.setVaultPanelVisible(true)
	app.fileSearch = ""
	app.setGraphTag("")
	app.vaultSearchChanged()
	if relative != "." {
		app.vaultTree.control.Reveal(relative)
	}
	for relative != "." && relative != "" {
		app.setVaultFolderOpen(relative, true)
		relative = path.Dir(relative)
	}
}

func (app *workspaceWindow) drawVaultFileTree(c *mygoui.Context, scroll mygoui.Element, leading float32) {
	visible := app.visibleVaultTree()
	colors := app.vaultSectionColors(c)
	var guide vaultTreeDropGuide
	tree := mygoui.VirtualTree(c.Key(app.root), scroll, &app.vaultTree.control, mygoui.VirtualTreeOptions{
		Rows: len(visible.rows), RowHeight: vaultFileRowHeight, LeadingHeight: leading, Disabled: app.modalOpen,
		Item: func(i int) mygoui.VirtualTreeItem {
			r := visible.rows[i]
			return mygoui.VirtualTreeItem{Key: r.node.path, Parent: r.parent, Level: r.depth + 1, Open: r.open, Branch: r.node.folder != nil}
		},
		Index: func(key string) (int, bool) { i, ok := visible.byPath[key]; return i, ok },
		Label: func(i int) string {
			node := visible.rows[i].node
			if node.folder != nil {
				return node.folder.label
			}
			return app.noteLabel(node.name)
		},
		SetOpen: app.setVaultFolderOpen,
	}, func(row mygoui.Element, index int, inView bool) {
		item := visible.rows[index]
		row.Role(mygoui.RoleButton)
		inset := vaultTreeRowInset(item.depth)
		if item.node.folder != nil {
			app.folderRow(c, row, item, colors, inset, inView)
		} else {
			app.fileRow(c, row, item.node, colors, inset, inView)
		}
		if inView {
			if drop := app.vaultTreeDragRow(c, row, item, index, inset); drop.active {
				guide = drop
			}
		}
	})
	tree.Role(mygoui.RoleList).Label("Vault files")
	if guide.active {
		tree.DrawOver(guide.draw)
	}
	bg := c.Theme().Surface
	if app.blackout && !c.Preferences().HighContrast {
		bg = blackoutSidebarFill
	}
	app.paintScrollEdge(c, scroll, bg, false)
}
