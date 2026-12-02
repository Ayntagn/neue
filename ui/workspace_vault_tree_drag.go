package ui

import (
	"fmt"
	"path"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
)

type workspaceVaultTreeDrag struct {
	root     string
	relative string
	isDir    bool
}

type vaultTreeDropGuide struct {
	active   bool
	y, inset float32
	ink      mygoui.Color
}

func (g vaultTreeDropGuide) draw(p *mygoui.Painter, frame mygoui.Rect) {
	p.Fill(mygoui.Rect{X: frame.X + g.inset, Y: frame.Y + g.y, W: max(0, frame.W-g.inset-12), H: 1}, g.ink, 0)
}

func (app *workspaceWindow) vaultTreeDragRow(c *mygoui.Context, row mygoui.Element, item vaultTreeRow, index int, inset float32) vaultTreeDropGuide {
	var guide vaultTreeDropGuide
	if app.vault == nil || app.modalOpen {
		return guide
	}
	node := item.node
	row.Drag(workspaceVaultTreeDrag{root: app.root, relative: node.path, isDir: node.folder != nil})
	source, dropped := vaultTreeDrop(row)
	if source.relative == "" || source.root != app.root || source.relative == node.path {
		return guide
	}
	_, y, _ := row.PointerPosition()
	const height = vaultFileRowHeight
	sourceFolder := path.Dir(source.relative)
	siblings := sourceFolder == path.Dir(node.path)
	// The middle admits a folder or file. Siblings still reorder at the edges.
	center := y > height/4 && y < 3*height/4
	if !source.isDir {
		center = !siblings || y >= height/4 && y < 3*height/4
	}
	if node.folder != nil && sourceFolder != node.path && center {
		if !source.isDir || !strings.HasPrefix(node.path, source.relative+"/") {
			app.vaultTreeFolderDrop(c, row, source, node.path, dropped)
		}
		return guide
	}
	if !siblings {
		return guide
	}
	after := y >= height/2
	if dropped {
		app.reorderVaultDrop(source.relative, node.path, after)
		return guide
	}
	line := float32(index) * height
	if after {
		// Draw below the expanded subtree, including descendants outside the viewport.
		line = float32(item.after)*height - 1
	}
	return vaultTreeDropGuide{active: true, y: line, inset: inset, ink: vaultTreeDropInk(c)}
}

func vaultTreeDrop(row mygoui.Element) (workspaceVaultTreeDrag, bool) {
	if source, dropped := mygoui.Drop[workspaceVaultTreeDrag](row); dropped {
		return source, true
	}
	source, _ := mygoui.DragOver[workspaceVaultTreeDrag](row)
	return source, false
}

func (app *workspaceWindow) vaultTreeRootDrop(c *mygoui.Context, heading mygoui.Element) {
	if app.vault == nil || app.modalOpen {
		return
	}
	source, dropped := vaultTreeDrop(heading)
	if source.relative != "" && source.root == app.root && path.Dir(source.relative) != "." {
		app.vaultTreeFolderDrop(c, heading, source, ".", dropped)
	}
}

func (app *workspaceWindow) vaultTreeFolderDrop(c *mygoui.Context, row mygoui.Element, source workspaceVaultTreeDrag, folder string, dropped bool) {
	if dropped {
		if err := app.moveVaultEntryToFolder(source.relative, folder, source.isDir); err != nil {
			app.problem = fmt.Sprintf("Could not move %q. %v", source.relative, err)
		}
		return
	}
	ink := vaultTreeDropInk(c)
	row.Background(ink.Alpha(.2)).DrawOver(func(p *mygoui.Painter, frame mygoui.Rect) {
		p.Stroke(mygoui.Rect{X: frame.X + 1, Y: frame.Y + 1, W: frame.W - 2, H: frame.H - 2}, ink, 3, 1)
	})
}

func vaultTreeDropInk(c *mygoui.Context) mygoui.Color {
	if c.Preferences().HighContrast {
		return c.Theme().Accent
	}
	return mygoui.Hex("#428cf7")
}
