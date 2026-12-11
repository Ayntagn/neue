package window

import (
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func (a *AppState) floatingView(c *ui.Context, fp *floatingPane) {
	if !a.ownsFloating(fp) || (a.nativeUI.Load() && fp.win == nil) || a.closing.Load() {
		return
	}
	a.drainVaultEvents()
	a.drainIDEEvents()
	a.drainDiskSaveResults()
	if !a.ownsFloating(fp) { // a file operation may have retired this view
		return
	}
	semantic, changing := a.colors.At(a.Shell.Settings, c.Now())
	c.SetTheme(a.Shell.Settings.MyGoThemeFor(semantic))
	components.Menus(c, semantic, a.Shell.Settings.DrawnMenus)
	if changing {
		c.AnimationFrame()
	}
	size := components.UIFontSize(c)
	k := size / theme.DefaultUIFontSize
	w, h := c.Size()
	header := max(36*k, c.TitleBar().Height)
	frame := shell.PaneFrame{Width: w, Height: max(0, h-header-1), UIFontSize: size, Theme: semantic,
		Focus: c.WindowActive(), Claim: fp.claim}
	if frame.Focus && !a.floatingClosePending(fp) && !a.floatingSheetModal(fp) && !a.bookmarkPopoverOpenFor(fp) {
		a.floatingShortcuts(c, fp)
	}
	ui.Column(c.Key("floating-root")).Fill().Background(semantic.Surface.Page).Children(func() {
		a.floatingHeader(c, fp, frame, k, header)
		components.HorizontalDivider(c, semantic, components.VariantDivider)
		if fp.palette {
			a.floatingPalette(c, fp, frame)
		} else {
			frame.Claim = fp.claim
			fp.claim = false
			a.renderFloatingContent(c, fp, frame)
		}
	})
	if a.browsers[fp.tab.SheetID] != nil {
		a.reconcileFloatingBrowser(c, fp)
	}
	if a.sessions[fp.tab.SheetID] != nil {
		a.summarize()
		a.save()
		a.reindex()
		a.openingDrawn()
	} else if a.diskSaveDue.Load() {
		a.save()
	}
	if frame.Focus {
		a.syncMenu()
	}
}

func (a *AppState) renderFloatingContent(c *ui.Context, fp *floatingPane, frame shell.PaneFrame) {
	id := fp.tab.SheetID
	switch {
	case a.codes[id] != nil:
		a.renderFloatingCode(c, fp, frame)
	case a.terminals[id] != nil:
		a.renderFloatingTerminal(c, fp, frame)
	case a.browsers[id] != nil:
		a.renderFloatingBrowser(c, fp, frame)
	case a.sessions[id] != nil:
		a.renderFloatingSheet(c, fp, frame)
	}
}

func (a *AppState) floatingHeader(c *ui.Context, fp *floatingPane, frame shell.PaneFrame, k, h float32) {
	pg, _ := a.Workspace.Page(fp.tab.SheetID)
	icon, detail, edited := a.floatingDecoration(fp)
	if fp.win != nil {
		if fp.lastTitle != pg.Title {
			fp.win.SetTitle(pg.Title)
			fp.lastTitle = pg.Title
		}
		if fp.edited != edited {
			fp.win.SetDocumentEdited(edited)
			fp.edited = edited
		}
	}
	bar := c.TitleBar()
	ui.Row(c.Key("floating-header")).WidthPercent(100).Height(h).Shrink(0).
		Padding(0, bar.Right+10*k, 0, bar.Left+10*k).Gap(7*k).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).DragWindow()
		ui.Icon(c, icon.SVG()).FontSize(14*k).TextColor(frame.Theme.Icon.Muted).Shrink(0)
		ui.Text(c, pg.Title).Font(theme.UIFontFamily).FontSize(13*k).TextColor(frame.Theme.Text.Default).SingleLine().MinWidth(0)
		if detail != "" {
			ui.Text(c, detail).Font(theme.MonoFontFamily).FontSize(11*k).TextColor(frame.Theme.Text.Muted).SingleLine()
		}
		ui.Box(c).Grow(1)
		if cp := a.codes[fp.tab.SheetID]; cp != nil && edited && !cp.doc.readOnly {
			components.Button{Key: "floating-save", Label: locales.CodeSave(), Style: components.SubtleButton,
				Size: components.CompactButton, Action: func() { _ = cp.save() }}.View(c, frame.Theme)
		}
		a.floatingHeaderControls(c, fp, frame.Theme)
	})
}

func (a *AppState) floatingDecoration(fp *floatingPane) (components.IconName, string, bool) {
	id := fp.tab.SheetID
	switch {
	case a.codes[id] != nil:
		doc := a.codes[id].doc
		detail := doc.displayLang
		if doc.readOnly {
			detail = locales.CodeReadOnly()
		}
		return components.IconCode, detail, doc.dirty()
	case a.browsers[id] != nil:
		return components.IconGlobe, "", false
	case a.terminals[id] != nil:
		return components.IconTerminal, "", false
	default:
		return components.IconFileText, "", a.isDiskSessionDirty(a.sessions[id])
	}
}

func (a *AppState) floatingHeaderControls(c *ui.Context, fp *floatingPane, th theme.Theme) {
	label := locales.FloatingPinOnTop()
	if fp.pinned {
		label = locales.FloatingUnpinOnTop()
	}
	components.IconButton{Key: "floating-pin", Icon: components.IconPin.SVG(), Label: label,
		Style: components.SubtleButton, Size: components.CompactButton, Selected: fp.pinned,
		Action: func() {
			fp.pinned = !fp.pinned
			if fp.win != nil {
				fp.win.SetAlwaysOnTop(fp.pinned)
			}
		}}.View(c, th)
	components.IconButton{Key: "floating-dock", Icon: components.IconDesk.SVG(), Label: locales.CodeDockToDesk(),
		Style: components.SubtleButton, Size: components.CompactButton,
		Action: func() {
			a.deferWindowAction(func() {
				if a.ownsFloating(fp) {
					if err := a.dockFloatingPane(fp); err != nil {
						a.fail(locales.CouldntOpenPage(), err)
					}
				}
			})
		}}.View(c, th)
}
