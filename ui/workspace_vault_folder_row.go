package ui

import (
	"bytes"

	"github.com/egoist/mygo/plugins/sfsymbols"
	mygoui "github.com/egoist/mygo/ui"
)

// Color the existing Lucide folder silhouette for the expanded non-AppKit row.
var vaultFolderFilledFallback = func() *mygoui.SVG {
	data, err := chromeIconFiles.ReadFile("chrome_icons/folder.svg")
	if err != nil {
		panic(err)
	}
	return mygoui.MustParseSVG(bytes.Replace(data, []byte(`fill="none"`), []byte(`fill="currentColor"`), 1))
}()

func vaultTreeRowInset(depth int) float32 {
	return 12 + 16*float32(depth)
}

// EV-UI-194. The folder button has its own disclosure and folder symbols.
func (app *workspaceWindow) folderRow(c *mygoui.Context, row mygoui.Element, item vaultTreeRow, colors vaultSectionColors, inset float32, inView bool) {
	node := item.node
	row.Padding(4, 12).PaddingStart(inset).Gap(4).AlignItems(mygoui.Center)
	if inView {
		row.OnClick(func() { app.setVaultFolderOpen(node.path, !item.open) }).
			ContextMenu(func(m *mygoui.Menu) {
				if m.Item("New Document Here…").Chosen() {
					app.createNote(node.path, "")
				}
				if m.Item("New Folder…").Chosen() {
					app.createFolder(node.path, true)
				}
				m.Separator()
				app.vaultSiblingOrderMenu(m, node.path)
			})
		if row.Hovered() {
			row.Background(colors.secondary.Alpha(.06))
		}
	}
	row.Children(func() { app.drawVaultFolderTitle(c, node.name, node.folder.count, item.open, colors) })
}

func (app *workspaceWindow) drawVaultFolderTitle(c *mygoui.Context, name, count string, open bool, colors vaultSectionColors) {
	folderInk := app.vaultFileRowAccent(c, colors).Alpha(.7)
	arrowInk, countInk := colors.secondary.Alpha(.5), colors.secondary.Alpha(.4)
	if c.Preferences().HighContrast {
		folderInk, arrowInk, countInk = colors.accent, colors.headerText, colors.headerText
	}
	mygoui.Row(c).Width(10).Shrink(0).Center().Children(func() {
		arrow := sfsymbols.Symbol(c, "chevron.right").Size(14).Natural().Weight(sfsymbols.Semibold).
			Color(arrowInk).Fallback(chromeIconFallbacks["chevron.right"]).Role(mygoui.RoleNone)
		if open {
			arrow.Rotate(90)
		}
	})
	symbol, fallback := "folder", chromeIconFallbacks["folder"]
	if open {
		symbol, fallback = "folder.fill", vaultFolderFilledFallback
	}
	mygoui.Row(c).Width(14).Shrink(0).Center().Children(func() {
		sfsymbols.Symbol(c, symbol).Size(16).Natural().Color(folderInk).Fallback(fallback).Role(mygoui.RoleNone)
	})
	mygoui.Text(c, name).FontSize(13).FontWeight(500).FixedLineHeight(16).
		MinWidth(0).SingleLine().Ellipsis("…").TextColor(colors.headerText).Role(mygoui.RoleNone)
	mygoui.Spacer(c)
	mygoui.Text(c, count).Font("monospace").FontSize(11).FixedLineHeight(14).Shrink(0).
		TextColor(countInk).Role(mygoui.RoleNone)
}
