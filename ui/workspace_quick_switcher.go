package ui

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"cyberwriter/internal/core/quickswitcher"
	"cyberwriter/internal/core/templates"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/plugins/sfsymbols"
	mygoui "github.com/egoist/mygo/ui"
)

type workspaceQuickSwitcher struct {
	open, focus bool
	query       string
	selected    int
	files       []quickswitcher.File
	results     []quickswitcher.File
	list        mygoui.ListState
	previewPath string
	previewText string
}

func (app *workspaceWindow) toggleQuickSwitcher() {
	if app.modalOpen || app.presentation != nil || app.drawing != nil {
		return
	}
	if app.quickSwitcher.open {
		app.dismissQuickSwitcher()
		return
	}
	app.commandPalette = workspaceCommandPalette{}
	app.focusSource, app.wys.focus = false, false
	focusWorkspaceSurface(app.win)
	app.quickSwitcher = workspaceQuickSwitcher{open: true, focus: true}
	app.refreshQuickSwitcherFiles()
}

func (app *workspaceWindow) dismissQuickSwitcher() {
	app.quickSwitcher = workspaceQuickSwitcher{}
}

func (app *workspaceWindow) transitionQuickSwitcherToCommandPalette(query string) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(query, ">"))
	app.dismissQuickSwitcher()
	app.commandPalette = workspaceCommandPalette{
		open:     true,
		focus:    true,
		query:    trimmed,
		scope:    "All",
		selected: 0,
		actions:  app.commandPaletteActions(),
	}
}

func (app *workspaceWindow) onQuickSwitcherQueryChange() {
	if strings.HasPrefix(app.quickSwitcher.query, ">") {
		app.transitionQuickSwitcherToCommandPalette(app.quickSwitcher.query)
		return
	}
	app.quickSwitcher.filter()
}

func (app *workspaceWindow) refreshQuickSwitcherFiles() {
	switcher := &app.quickSwitcher
	selectedPath := ""
	if switcher.selected < len(switcher.results) {
		selectedPath = switcher.results[switcher.selected].Path
	}
	switcher.files = quickSwitcherFiles(app.entries)
	if app.multiFile.active {
		switcher.files = slices.DeleteFunc(switcher.files, func(file quickswitcher.File) bool {
			return !workspace.IsMarkdownPath(file.Path)
		})
	}
	switcher.filter()
	if selectedPath != "" {
		if i := slices.IndexFunc(switcher.results, func(file quickswitcher.File) bool { return file.Path == selectedPath }); i >= 0 {
			switcher.selected = i
			switcher.list.ScrollIntoView(i)
		}
	}
}

func (switcher *workspaceQuickSwitcher) filter() {
	switcher.results = quickswitcher.Search(switcher.files, switcher.query)
	switcher.selected = 0
	switcher.list.ScrollTo(0, mygoui.Start)
}

func (switcher *workspaceQuickSwitcher) moveSelection(key mygoui.TextKey) bool {
	if key.Mods != 0 {
		return false
	}
	var delta int
	switch key.Key {
	case mygoui.KeyUp:
		delta = -1
	case mygoui.KeyDown:
		delta = 1
	default:
		return false
	}
	if len(switcher.results) != 0 {
		next := max(0, min(switcher.selected+delta, len(switcher.results)-1))
		if next != switcher.selected {
			switcher.selected = next
			switcher.list.ScrollTo(next, mygoui.Center)
		}
	}
	return true
}

func (app *workspaceWindow) submitQuickSwitcher() {
	switcher := &app.quickSwitcher
	if switcher.selected < len(switcher.results) {
		app.openQuickSwitcherFile(switcher.results[switcher.selected])
	}
}

func (app *workspaceWindow) openQuickSwitcherFile(file quickswitcher.File) {
	if app.modalOpen || app.vault == nil {
		return
	}
	app.dismissQuickSwitcher()
	if app.multiFile.active {
		app.openNoteAt(file.Path, true, "")
		return
	}
	if file.Drawing {
		app.openDrawing(file.Path, true)
		return
	}
	tab, vault := app.workspaceTab, app.vault
	if tab.storage == nil && tab.document.Path == file.Path {
		return
	}
	app.wys.flush(app)
	replace := func() {
		if app.workspaceTab != tab || app.vault != vault {
			return
		}
		doc, err := vault.ReadDocument(file.Path)
		if err != nil {
			app.problem = fmt.Sprintf("Could not open %q. %v", file.Path, err)
			return
		}
		// Quick Switcher replaces this tab even when another tab has the
		// same file. Each tab retains its own buffer and disk revision.
		app.releaseTabStorage(tab)
		app.setTabDocument(tab, doc)
		app.activateTab(tab)
		app.focusSource, app.wys.focus = false, false
	}
	if tab.dirty() {
		if tab.document.Path == "" {
			if tab.inspection {
				app.saveAs(tab, "", replace)
				return
			}
			title := strings.Map(func(r rune) rune {
				if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\\|?*`, r) {
					return '-'
				}
				return r
			}, templates.Heading(tab.draft.String()))
			title = strings.TrimRight(title, " .")
			if title != "" {
				tab.templateTitle = title
				app.win.SetTitle(tab.title())
				title += ".md"
			}
			app.saveAs(tab, title, replace)
			return
		}
		if !app.saveTab(tab, func() { app.offerMissingDocumentSave(tab, replace) }) {
			return
		}
	}
	replace()
}

const (
	quickSwitcherWidth  = 480
	quickSwitcherTop    = 172
	quickSwitcherHeader = 46
	quickSwitcherList   = 350
	quickSwitcherFont   = "Space Grotesk, sans-serif"
)

type quickSwitcherColors struct {
	palette                                                             studioPalette
	surface, edge, separator, selected, hover, title, accent, muted, icon mygoui.Color
}

func (app *workspaceWindow) drawQuickSwitcher(c *mygoui.Context) {
	switcher := &app.quickSwitcher
	if !switcher.open {
		return
	}
	width, height := c.Size()
	showPreview := width >= 780 && app.vault != nil && len(switcher.results) > 0 && switcher.selected < len(switcher.results)
	targetWidth := float32(quickSwitcherWidth)
	if showPreview {
		targetWidth = 740
	}
	panelWidth := min(targetWidth, width-16)
	top := float32(quickSwitcherTop)
	if len(app.tabs) > 1 && !app.focusMode {
		top += app.tabBarHeight() + app.tabBarGap()
	}
	top = min(top, max(titleBarHeight, height-quickSwitcherHeader-quickSwitcherList-8))
	listHeight := min(quickSwitcherList, height-top-quickSwitcherHeader-8)
	if panelWidth <= 0 || listHeight <= 0 {
		return
	}
	loadBundledFont("Space Grotesk")
	p := app.studioPalette(c)
	colors := quickSwitcherColors{
		palette:   p,
		surface:   p.Page,
		edge:      p.Hairline,
		separator: p.HairlineSubtle,
		selected:  p.Elevated,
		hover:     p.Inset,
		title:     p.TextHeading,
		accent:    p.Accent,
		muted:     p.TextMuted,
		icon:      p.TextMuted,
	}
	if c.Preferences().HighContrast {
		theme := c.Theme()
		colors.surface = theme.Surface
		colors.edge = theme.Border
		colors.separator = theme.Border.Alpha(0.5)
		colors.selected = theme.SurfacePressed
		colors.hover = theme.SurfaceHover
		colors.title = theme.Text
		colors.accent = theme.Accent
		colors.muted = theme.TextMuted
		colors.icon = theme.Accent
	}
	mygoui.Overlay(c, func() {
		backdropAlpha := float32(0.32)
		if p.Dark {
			backdropAlpha = 0.48
		}
		shade := mygoui.Box(c.Key("quick switcher backdrop")).Absolute().Top(0).Left(0).Size(width, height).
			Background(mygoui.RGB(0, 0, 0).Alpha(backdropAlpha)).OnClick(app.dismissQuickSwitcher).Role(mygoui.RoleNone)
		shade.Children(func() {
			panel := mygoui.Column(c.Key("quick switcher")).Absolute().Top(top).Left((width-panelWidth)/2).
				Size(panelWidth, quickSwitcherHeader+listHeight).Radius(12).
				Background(colors.surface).Border(1, colors.edge).
				Role(mygoui.RoleDialog).Label("Quick Switcher").Clip()
			if panel.OverlayShortcut(0, mygoui.KeyEscape) {
				app.dismissQuickSwitcher()
				c.Invalidate()
				return
			}
			panel.Children(func() {
				app.quickSwitcherSearch(c, colors)
				if showPreview {
					mygoui.Row(c.Key("quick switcher split")).FillWidth().Height(listHeight).Shrink(0).Children(func() {
						mygoui.Column(c.Key("quick switcher list pane")).Width(360).Height(listHeight).Shrink(0).
							BorderWidth(0, 1, 0, 0).BorderColor(colors.separator).Children(func() {
							app.quickSwitcherResults(c, listHeight, colors)
						})
						app.quickSwitcherPreviewPane(c, listHeight, colors)
					})
				} else {
					app.quickSwitcherResults(c, listHeight, colors)
				}
			})
		})
	})
}

func (app *workspaceWindow) quickSwitcherSearch(c *mygoui.Context, colors quickSwitcherColors) {
	const placeholder = "Jump to file, or type > for commands..."
	switcher := &app.quickSwitcher
	mygoui.Row(c).FillWidth().Height(quickSwitcherHeader).Shrink(0).
		Padding(0, 16, 0, 17.5).Gap(9).AlignItems(mygoui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colors.separator).Children(func() {
		sfsymbols.Symbol(c, "magnifyingglass").Size(14).Color(colors.muted).
			Fallback(chromeIconFallbacks["magnifyingglass"]).Role(mygoui.RoleNone)
		input := mygoui.TextInputBase(c.Key("quick switcher query"), &switcher.query).
			Grow(1).MinWidth(0).Height(21).FontSize(15).Font(quickSwitcherFont).TextColor(colors.title).
			Label("Jump to file...").Placeholder(placeholder).PlaceholderColor(colors.muted).FocusRing(false).
			OnTextKey(switcher.moveSelection).OnChange(app.onQuickSwitcherQueryChange).OnSubmit(app.submitQuickSwitcher)
		if switcher.focus {
			input.Focus()
			switcher.focus = false
		}
		studioKeycaps(c, colors.palette, ">")
	})
}

func (app *workspaceWindow) quickSwitcherResults(c *mygoui.Context, height float32, colors quickSwitcherColors) {
	switcher := &app.quickSwitcher
	if len(switcher.results) == 0 {
		message := "No files found"
		if app.vault == nil {
			message = "No vault open"
		}
		mygoui.Scroll(c.Key("quick switcher empty")).FillWidth().Height(height).Label("Files").Children(func() {
			mygoui.Row(c).FillWidth().Height(60).Shrink(0).Center().Children(func() {
				mygoui.Text(c, message).FontSize(12).TextColor(colors.muted).Role(mygoui.RoleStatus)
			})
		})
		return
	}
	results := switcher.results
	switcher.list.Key = func(i int) any { return results[i].Path }
	mygoui.List(c.Key("quick switcher files"), &switcher.list, len(results), func(i int) {
		file := results[i]
		selected := i == switcher.selected
		label := file.Name
		rowHeight := float32(29)
		if file.Folder != "" {
			label += ", " + file.Folder
			rowHeight = 43
		}
		row := mygoui.ButtonBase(c).FillWidth().Height(rowHeight).Shrink(0).
			Padding(0, 16, 0, 18).Gap(9).Radius(0).AlignItems(mygoui.Center).Justify(mygoui.Start).
			Role(mygoui.RoleOption).Label(label).AccessSelected(selected).KeepFocus().
			OnClick(func() { app.openQuickSwitcherFile(file) })
		ink, icon := colors.title, colors.icon
		weight := 400
		if selected {
			row.Background(colors.selected)
			ink, icon = colors.accent, colors.accent
			weight = 600
		} else if row.Hovered() {
			row.Background(colors.hover)
		}
		row.Children(func() {
			sfsymbols.Symbol(c, "doc.text").Size(13).Color(icon).
				Fallback(chromeIconFallbacks["doc.text"]).Role(mygoui.RoleNone)
			mygoui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				mygoui.Text(c, file.Name).FontSize(13).FontWeight(weight).Font(quickSwitcherFont).SingleLine().Ellipsis("…").
					TextColor(ink).Role(mygoui.RoleNone)
				if file.Folder != "" {
					mygoui.Text(c, file.Folder).FontSize(10).SingleLine().Ellipsis("…").
						TextColor(colors.muted).Role(mygoui.RoleNone)
				}
			})
			if app.isBookmarked(file.Path) {
				mygoui.Text(c, "★").FontSize(11).TextColor(colors.accent).Role(mygoui.RoleNone)
			}
			if selected {
				studioKeycaps(c, colors.palette, "↵")
			}
		})
	}).FillWidth().Height(height).Shrink(0).Padding(4, 0).Role(mygoui.RoleScroll).Label("Files")
}

func (app *workspaceWindow) quickSwitcherPreviewPane(c *mygoui.Context, height float32, colors quickSwitcherColors) {
	switcher := &app.quickSwitcher
	if switcher.selected < 0 || switcher.selected >= len(switcher.results) {
		return
	}
	file := switcher.results[switcher.selected]
	if switcher.previewPath != file.Path {
		switcher.previewPath = file.Path
		switcher.previewText = ""
		if app.vault != nil && workspace.IsMarkdownPath(file.Path) {
			if doc, err := app.vault.ReadDocument(file.Path); err == nil {
				_, _, body := workspace.SplitFrontmatter(doc.Text)
				excerpt := strings.TrimSpace(body)
				if len(excerpt) > 1200 {
					excerpt = strings.ToValidUTF8(excerpt[:1200], "") + "\n…"
				}
				switcher.previewText = excerpt
			}
		} else if file.Drawing {
			switcher.previewText = app.tr("Drawing canvas file", "画布绘图文件")
		}
	}
	mygoui.Scroll(c.Key("quick switcher preview")).Grow(1).MinWidth(0).Height(height).Padding(12, 14).
		Label("Quick Preview").Children(func() {
		mygoui.Column(c).FillWidth().Gap(6).Children(func() {
			mygoui.Text(c, file.Name).FontSize(14).FontWeight(650).TextColor(colors.title).Wrap()
			if file.Folder != "" {
				mygoui.Text(c, file.Folder).FontSize(11).TextColor(colors.muted).SingleLine().Ellipsis("…")
			}
			preview := switcher.previewText
			if preview == "" {
				preview = app.tr("(Empty note)", "（空白笔记）")
			}
			mygoui.Text(c, preview).FontSize(12).TextColor(colors.muted).Wrap()
		})
	})
}
