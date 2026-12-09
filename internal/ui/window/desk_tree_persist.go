package window

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/workspace"
)

const deskTreeFileName = "desk_tree.json"

type persistedDeskTree struct {
	Version   int                `json:"version"`
	FrontPane workspace.PaneID   `json:"front_pane,omitempty"`
	Root      *persistedDeskNode `json:"root,omitempty"`
}

type persistedDeskNode struct {
	Leaf  *persistedDeskLeaf  `json:"leaf,omitempty"`
	Split *persistedDeskSplit `json:"split,omitempty"`
}

type persistedDeskLeaf struct {
	ID        workspace.PaneID   `json:"id"`
	Tabs      []persistedDeskTab `json:"tabs"`
	ActiveTab int                `json:"active_tab"`
}

type persistedDeskTab struct {
	PageKey  storage.PageKey `json:"page_key,omitempty"`
	DiskPath string          `json:"disk_path,omitempty"`
	Source   bool            `json:"source,omitempty"`
}

type persistedDeskSplit struct {
	ID     workspace.PaneID    `json:"id"`
	Axis   workspace.SplitAxis `json:"axis"`
	Ratio  float32             `json:"ratio"`
	First  *persistedDeskNode  `json:"first"`
	Second *persistedDeskNode  `json:"second"`
}

func (a *AppState) deskTreePath() string {
	if a == nil {
		return ""
	}
	if a.userDataDir != "" {
		return filepath.Join(a.userDataDir, deskTreeFileName)
	}
	if a.vault != nil && a.vault.dataDir != "" {
		return filepath.Join(a.vault.dataDir, deskTreeFileName)
	}
	if a.notebook != nil && a.notebook.store != nil {
		return filepath.Join(a.notebook.store.Root(), deskTreeFileName)
	}
	return ""
}

func (a *AppState) saveDeskTreeIfDirty() {
	if a == nil || a.Workspace == nil || a.restoringDeskTree {
		return
	}
	if a.deskTreePath() == "" {
		return
	}
	rev := a.Workspace.LayoutRev()
	if !a.deskTreeDirty && (a.deskTreeLayoutRev == 0 || a.deskTreeLayoutRev == rev) {
		a.deskTreeLayoutRev = rev
		return
	}
	_ = a.SavePersistedDeskTree()
}

// SavePersistedDeskTree writes the authoritative 2D Desk split/tab tree (for
// both SQLite notebook sheets and disk-backed Markdown files) to desk_tree.json.
func (a *AppState) SavePersistedDeskTree() error {
	if a == nil || a.Workspace == nil {
		return nil
	}
	path := a.deskTreePath()
	if path == "" {
		return nil
	}
	tree := a.Workspace.Tree()
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil && a.Shell.DeskComposed() {
			front, hasFront := a.Workspace.Front()
			a.Workspace.SetTree(shellTree)
			// The window can close before the Desk draws the newly selected tab.
			if hasFront {
				_ = a.Workspace.Focus(front)
			}
			tree = a.Workspace.Tree()
		}
	}
	var snap persistedDeskTree
	snap.Version = 1
	if fp, ok := a.Workspace.FrontPane(); ok {
		snap.FrontPane = fp
	}
	snap.Root = a.encodeDeskNode(tree)
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o644); err != nil {
		return err
	}
	a.deskTreeDirty = false
	a.deskTreeLayoutRev = a.Workspace.LayoutRev()
	return nil
}

func (a *AppState) encodeDeskNode(n *workspace.PaneNode) *persistedDeskNode {
	if n == nil {
		return nil
	}
	if n.Leaf != nil {
		tabs := make([]persistedDeskTab, 0, len(n.Leaf.Tabs))
		activeIdx := -1
		for i, t := range n.Leaf.Tabs {
			sess, ok := a.sessions[t.SheetID]
			if !ok {
				continue
			}
			if i == n.Leaf.ActiveTab {
				activeIdx = len(tabs)
			}
			pt := persistedDeskTab{
				Source: a.Shell != nil && a.Shell.IsSourceMode(columnName(t.ColumnID)),
			}
			if a.isDiskSession(sess) {
				pt.DiskPath = canonicalDiskKey(sess.diskPath)
			} else {
				pt.PageKey = sess.key
			}
			tabs = append(tabs, pt)
		}
		if len(tabs) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(tabs) {
			activeIdx = 0
		}
		return &persistedDeskNode{Leaf: &persistedDeskLeaf{
			ID:        n.Leaf.ID,
			Tabs:      tabs,
			ActiveTab: activeIdx,
		}}
	}
	if n.Split != nil {
		first := a.encodeDeskNode(n.Split.First)
		second := a.encodeDeskNode(n.Split.Second)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		return &persistedDeskNode{Split: &persistedDeskSplit{
			ID:     n.Split.ID,
			Axis:   n.Split.Axis,
			Ratio:  workspace.ClampSplitRatio(n.Split.Ratio, 0, 0),
			First:  first,
			Second: second,
		}}
	}
	return nil
}

// RestorePersistedDeskTree loads desk_tree.json (if present) and restores its
// 2D split axes, ratios, active tabs, and disk/notebook sheets into both
// a.Workspace and a.Shell, gracefully pruning missing disk files.
func (a *AppState) RestorePersistedDeskTree() error {
	if a == nil || a.Workspace == nil {
		return nil
	}
	path := a.deskTreePath()
	if path == "" {
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			a.deskTreeLayoutRev = a.Workspace.LayoutRev()
			return nil
		}
		return err
	}
	var saved persistedDeskTree
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if saved.Root == nil {
		a.deskTreeLayoutRev = a.Workspace.LayoutRev()
		return nil
	}

	// Preserve existing SQLite column scroll/selection places when restoring.
	existingPlaces := map[workspace.PageID][]workspace.Place{}
	for _, col := range a.Workspace.Layout().Columns {
		existingPlaces[col.Page] = append(existingPlaces[col.Page], col.Place)
	}
	takePlace := func(id workspace.PageID) workspace.Place {
		q := existingPlaces[id]
		if len(q) == 0 {
			return workspace.Place{}
		}
		p := q[0]
		existingPlaces[id] = q[1:]
		return p
	}

	byKey := map[storage.PageKey]*sheetSession{}
	for _, sess := range a.sessions {
		if !a.isDiskSession(sess) {
			byKey[sess.key] = sess
		}
	}

	wasRestoring := a.restoringDeskTree
	a.restoringDeskTree = true
	defer func() { a.restoringDeskTree = wasRestoring }()
	var sourceFlags []bool
	rebuilt := a.decodeDeskNode(saved.Root, byKey, takePlace, &sourceFlags)
	if rebuilt == nil {
		if a.leftClosedKey != 0 {
			a.Workspace.SetTree(nil)
			a.reconcileCustomPanes()
			a.refreshShell()
			if a.Shell != nil {
				a.Shell.RestoreDeskTree(nil)
			}
		}
		a.deskTreeLayoutRev = a.Workspace.LayoutRev()
		return nil
	}

	a.Workspace.SetTree(rebuilt)
	a.reconcileCustomPanes()
	if saved.FrontPane != "" {
		if leaf := a.Workspace.Tree().FindLeaf(saved.FrontPane); leaf != nil {
			if active, ok := leaf.Active(); ok {
				_ = a.Workspace.Focus(active.ColumnID)
			}
		}
	}
	a.refreshShell()
	if a.Shell != nil {
		wsTree := a.Workspace.Tree()
		a.Shell.RestoreDeskTree(wsTree)
		// Apply saved per-column Source view flags in depth-first tab order.
		idx := 0
		for _, leaf := range wsTree.Leaves() {
			for _, tab := range leaf.Tabs {
				if idx < len(sourceFlags) && sourceFlags[idx] {
					a.Shell.SetSourceMode(columnName(tab.ColumnID), true)
				}
				idx++
			}
		}
	}
	a.deskTreeDirty = false
	a.deskTreeLayoutRev = a.Workspace.LayoutRev()
	return nil
}

func (a *AppState) decodeDeskNode(
	n *persistedDeskNode,
	byKey map[storage.PageKey]*sheetSession,
	takePlace func(workspace.PageID) workspace.Place,
	sourceFlags *[]bool,
) *workspace.PaneNode {
	if n == nil {
		return nil
	}
	if n.Leaf != nil {
		tabs := make([]workspace.PaneTab, 0, len(n.Leaf.Tabs))
		activeIdx := -1
		for i, pt := range n.Leaf.Tabs {
			var sess *sheetSession
			if pt.DiskPath != "" {
				info, err := os.Stat(pt.DiskPath)
				if err != nil || info.IsDir() {
					// Gracefully prune missing disk files.
					continue
				}
				if vb, verr := a.ensureVault(); verr == nil {
					if _, inVault := vb.mgr.VaultForPath(pt.DiskPath); !inVault {
						_, _, _ = vb.mgr.OpenLooseFile(pt.DiskPath)
					}
					_ = vb.index.IndexFile(pt.DiskPath)
				}
				var serr error
				sess, serr = a.ensureDiskSession(pt.DiskPath)
				if serr != nil || sess == nil {
					continue
				}
				if a.leftClosedKey != 0 && sess.key == a.leftClosedKey {
					continue
				}
			} else if pt.PageKey != 0 {
				if a.leftClosedKey != 0 && pt.PageKey == a.leftClosedKey {
					continue
				}
				s, ok := byKey[pt.PageKey]
				if !ok {
					continue
				}
				if a.library != nil && a.library.SheetInTrash(library.SheetID(s.key)) {
					continue
				}
				sess = s
			} else {
				continue
			}
			if i == n.Leaf.ActiveTab {
				activeIdx = len(tabs)
			}
			tabs = append(tabs, workspace.PaneTab{
				SheetID: sess.page,
				Place:   takePlace(sess.page),
			})
			*sourceFlags = append(*sourceFlags, pt.Source)
		}
		if len(tabs) == 0 {
			return nil
		}
		if activeIdx < 0 || activeIdx >= len(tabs) {
			activeIdx = 0
		}
		return &workspace.PaneNode{Leaf: &workspace.PaneLeaf{
			ID:        n.Leaf.ID,
			Tabs:      tabs,
			ActiveTab: activeIdx,
		}}
	}
	if n.Split != nil {
		first := a.decodeDeskNode(n.Split.First, byKey, takePlace, sourceFlags)
		second := a.decodeDeskNode(n.Split.Second, byKey, takePlace, sourceFlags)
		switch {
		case first == nil && second == nil:
			return nil
		case first == nil:
			return second
		case second == nil:
			return first
		}
		return &workspace.PaneNode{Split: &workspace.PaneSplit{
			ID:     n.Split.ID,
			Axis:   n.Split.Axis,
			Ratio:  workspace.ClampSplitRatio(n.Split.Ratio, 0, 0),
			First:  first,
			Second: second,
		}}
	}
	return nil
}

func writeFileAtomic(target string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(target)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-desktree-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, target); err != nil {
		_ = os.Remove(name)
		return err
	}
	return nil
}
