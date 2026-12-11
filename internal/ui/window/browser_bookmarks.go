package window

import (
	"fmt"
	"hash/fnv"
	"net/url"
	"strings"
	"unicode/utf8"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

type bookmarkPopoverState struct {
	owner      *browserPane
	open       bool
	editingID  string
	title      string
	rawURL     string
	focusTitle bool
}

func (a *AppState) bookmarkPopoverOpen() bool {
	return a.bookmarkPopoverOpenFor(nil)
}

func (a *AppState) bookmarkPopoverOpenFor(fp *floatingPane) bool {
	if a == nil || a.bookmarkPopover == nil || !a.bookmarkPopover.open {
		return false
	}
	owner := a.bookmarkPopover.owner
	if owner == nil {
		return fp == nil
	}
	return a.floatingForPage(owner.pageID) == fp
}

func normalizeBookmarkURL(raw string) string {
	_, key, ok := appsettings.NormalizeBrowserBookmarkURL(raw)
	if !ok {
		return ""
	}
	return key
}

func (a *AppState) findBookmarkByURL(rawURL string) (appsettings.BrowserBookmark, bool) {
	if a == nil {
		return appsettings.BrowserBookmark{}, false
	}
	key := normalizeBookmarkURL(rawURL)
	if key == "" {
		return appsettings.BrowserBookmark{}, false
	}
	for _, bm := range a.Product.Toolkit.Browser.Normalized().Bookmarks {
		if normalizeBookmarkURL(bm.URL) == key {
			return bm, true
		}
	}
	return appsettings.BrowserBookmark{}, false
}

func (a *AppState) commitBookmarks(next []appsettings.BrowserBookmark) bool {
	if a == nil {
		return false
	}
	_, err := a.Product.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
		Kind:      appsettings.SetBrowserBookmarks,
		Bookmarks: next,
	}))
	if err != nil {
		a.fail(locales.CouldntChangeSetting(), err)
		return false
	}
	a.settingsChanged()
	a.refreshSettingsData()
	a.redraw()
	return true
}

func (a *AppState) toggleBookmarkForPane(bp *browserPane) bool {
	if a == nil || bp == nil {
		return false
	}
	cleanURL, key, ok := appsettings.NormalizeBrowserBookmarkURL(bp.currentURL())
	if !ok {
		return false
	}
	existing := a.Product.Toolkit.Browser.Normalized().Bookmarks
	filtered := make([]appsettings.BrowserBookmark, 0, len(existing))
	removed := false
	for _, bm := range existing {
		if normalizeBookmarkURL(bm.URL) == key {
			removed = true
			continue
		}
		filtered = append(filtered, bm)
	}
	if removed {
		return a.commitBookmarks(filtered)
	}
	title := strings.TrimSpace(bp.Title())
	if title == locales.BrowserTitle() {
		title = ""
	}
	next := append(filtered, appsettings.BrowserBookmark{
		Title: title,
		URL:   cleanURL,
	})
	return a.commitBookmarks(next)
}

func (a *AppState) saveBookmark(editingID, title, rawURL string) bool {
	if a == nil {
		return false
	}
	cleanURL, key, ok := appsettings.NormalizeBrowserBookmarkURL(rawURL)
	if !ok {
		return false
	}
	existing := a.Product.Toolkit.Browser.Normalized().Bookmarks
	next := make([]appsettings.BrowserBookmark, 0, len(existing)+1)

	if editingID != "" {
		updated := false
		for _, bm := range existing {
			if bm.ID == editingID {
				next = append(next, appsettings.BrowserBookmark{
					ID:    bm.ID,
					Title: title,
					URL:   cleanURL,
				})
				updated = true
				continue
			}
			// Drop any other entry that now collides with the edited URL so the edited title wins.
			if normalizeBookmarkURL(bm.URL) == key {
				continue
			}
			next = append(next, bm)
		}
		if !updated {
			next = append(next, appsettings.BrowserBookmark{
				Title: title,
				URL:   cleanURL,
			})
		}
		return a.commitBookmarks(next)
	}

	replaced := false
	for _, bm := range existing {
		if normalizeBookmarkURL(bm.URL) == key {
			bm.Title = title
			bm.URL = cleanURL
			replaced = true
		}
		next = append(next, bm)
	}
	if !replaced {
		next = append(next, appsettings.BrowserBookmark{
			Title: title,
			URL:   cleanURL,
		})
	}
	return a.commitBookmarks(next)
}

func (a *AppState) moveBookmark(id string, delta int) bool {
	if a == nil || id == "" || delta == 0 {
		return false
	}
	bookmarks := append([]appsettings.BrowserBookmark(nil), a.Product.Toolkit.Browser.Normalized().Bookmarks...)
	idx := -1
	for i, bm := range bookmarks {
		if bm.ID == id {
			idx = i
			break
		}
	}
	target := idx + delta
	if idx < 0 || target < 0 || target >= len(bookmarks) {
		return false
	}
	bookmarks[idx], bookmarks[target] = bookmarks[target], bookmarks[idx]
	return a.commitBookmarks(bookmarks)
}

func (a *AppState) deleteBookmark(id string) bool {
	if a == nil || id == "" {
		return false
	}
	existing := a.Product.Toolkit.Browser.Normalized().Bookmarks
	next := make([]appsettings.BrowserBookmark, 0, len(existing))
	removed := false
	for _, bm := range existing {
		if bm.ID == id {
			removed = true
			continue
		}
		next = append(next, bm)
	}
	if !removed {
		return false
	}
	return a.commitBookmarks(next)
}

func (a *AppState) openBookmarkInSplit(bp *browserPane, rawURL string) {
	if a == nil || strings.TrimSpace(rawURL) == "" {
		return
	}
	if bp != nil && bp.mode == browserModeWeb {
		a.queueBrowserPopup(bp, rawURL)
		return
	}
	if bp != nil && a.floatingForPage(bp.pageID) != nil {
		a.deferWindowAction(func() { _, _ = a.openFloatingBrowser(rawURL) })
		return
	}
	_, _ = a.OpenBrowser(rawURL, true)
}

func (a *AppState) openBookmarkPopoverForPane(bp *browserPane) {
	if a == nil || a.bookmarkPopover != nil && a.bookmarkPopover.open {
		return
	}
	var editingID, title, rawURL string
	if bp != nil {
		cur := bp.currentURL()
		if existing, ok := a.findBookmarkByURL(cur); ok {
			editingID = existing.ID
			title = existing.Title
			rawURL = existing.URL
		} else if cleanURL, _, ok := appsettings.NormalizeBrowserBookmarkURL(cur); ok {
			rawURL = cleanURL
			t := strings.TrimSpace(bp.Title())
			if t != "" && t != locales.BrowserTitle() {
				title = t
			}
		}
	}
	a.bookmarkPopover = &bookmarkPopoverState{
		owner:      bp,
		open:       true,
		editingID:  editingID,
		title:      title,
		rawURL:     rawURL,
		focusTitle: true,
	}
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) openBookmarkPopoverEdit(bp *browserPane, bm appsettings.BrowserBookmark) {
	if a == nil || a.bookmarkPopover != nil && a.bookmarkPopover.open {
		return
	}
	a.bookmarkPopover = &bookmarkPopoverState{
		owner:      bp,
		open:       true,
		editingID:  bm.ID,
		title:      bm.Title,
		rawURL:     bm.URL,
		focusTitle: true,
	}
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) closeBookmarkPopover() {
	if a == nil || a.bookmarkPopover == nil {
		return
	}
	a.bookmarkPopover = nil
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) commitBookmarkPopover() bool {
	if a.bookmarkPopover == nil || !a.bookmarkPopover.open {
		return false
	}
	pop := a.bookmarkPopover
	if !a.saveBookmark(pop.editingID, pop.title, pop.rawURL) {
		return false
	}
	a.closeBookmarkPopover()
	return true
}

var (
	bookmarkDotsDark = []ui.Color{
		ui.RGB(0x88, 0xB8, 0xA8), // sage
		ui.RGB(0xD4, 0xA3, 0x73), // warm sand
		ui.RGB(0x8E, 0xA8, 0xD4), // slate blue
		ui.RGB(0xC9, 0x93, 0xA8), // dusty rose
		ui.RGB(0xA6, 0xB8, 0x82), // moss
		ui.RGB(0xB3, 0x9C, 0xD0), // muted lavender
		ui.RGB(0xD2, 0xB4, 0x7A), // ochre
		ui.RGB(0x7F, 0xB5, 0xC4), // mist teal
	}
	bookmarkDotsLight = []ui.Color{
		ui.RGB(0x4E, 0x82, 0x72), // sage
		ui.RGB(0xA8, 0x74, 0x45), // warm sand
		ui.RGB(0x52, 0x71, 0xA6), // slate blue
		ui.RGB(0x9C, 0x5E, 0x76), // dusty rose
		ui.RGB(0x6B, 0x82, 0x47), // moss
		ui.RGB(0x7A, 0x62, 0x9E), // muted lavender
		ui.RGB(0x9E, 0x7D, 0x3C), // ochre
		ui.RGB(0x46, 0x7F, 0x8F), // mist teal
	}
)

func bookmarkHostColor(rawURL string, dark bool) ui.Color {
	host := strings.ToLower(strings.TrimSpace(rawURL))
	if u, err := url.Parse(rawURL); err == nil && u.Hostname() != "" {
		host = strings.ToLower(u.Hostname())
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(host))
	palette := bookmarkDotsLight
	if dark {
		palette = bookmarkDotsDark
	}
	return palette[int(h.Sum32())%len(palette)]
}

func estimateBookmarkPillWidth(title string, k float32) float32 {
	runes := utf8.RuneCountInString(title)
	w := 28*k + float32(runes)*6.6*k
	if w < 44*k {
		w = 44 * k
	}
	if w > 136*k {
		w = 136 * k
	}
	return w
}

func visibleBookmarkCount(bookmarks []appsettings.BrowserBookmark, frameW, k float32) int {
	if len(bookmarks) == 0 {
		return 0
	}
	if frameW <= 0 {
		frameW = 640 * k
	}
	// Reserve 16*k horizontal bar padding + 28*k for the far-right '+' button and gap.
	avail := frameW - 44*k
	if avail <= 0 {
		return 0
	}
	gap := 4 * k
	total := float32(0)
	for i, bm := range bookmarks {
		w := estimateBookmarkPillWidth(bm.Title, k)
		if i > 0 {
			total += gap
		}
		total += w
	}
	if total <= avail {
		return len(bookmarks)
	}
	// Reserve 40*k for the '+N' overflow button and its gap.
	availWithMore := avail - 40*k
	used := float32(0)
	count := 0
	for i, bm := range bookmarks {
		w := estimateBookmarkPillWidth(bm.Title, k)
		need := w
		if i > 0 {
			need += gap
		}
		if used+need > availWithMore {
			break
		}
		used += need
		count++
	}
	return count
}

func (a *AppState) browserBookmarksBar(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	frame shell.PaneFrame,
	semantic theme.Theme,
	k float32,
	animate bool,
) {
	bookmarks := a.Product.Toolkit.Browser.Normalized().Bookmarks
	curKey := normalizeBookmarkURL(bp.currentURL())

	ui.Row(c.Key("br-bm-bar-" + colKey)).WidthPercent(100).Height(28 * k).Shrink(0).
		PaddingX(8 * k).Gap(4 * k).AlignItems(ui.Center).Background(semantic.Surface.Elevated).Children(func() {
		if len(bookmarks) == 0 {
			ui.Text(c, locales.BrowserBookmarkBarEmpty()).Font(theme.UIFontFamily).
				FontSize(11.5 * k).TextColor(semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()

			components.IconButton{
				Key: "br-bm-add-" + colKey, Label: locales.BrowserBookmarkAddButton(), Tooltip: locales.BrowserBookmarkAddButton(),
				Icon: components.IconPlus.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
				IconSize: 12 * k, IconColor: semantic.Icon.Muted, Animate: animate,
				Action: func() { a.openBookmarkPopoverForPane(bp) },
			}.View(c, semantic)
			return
		}

		visible := visibleBookmarkCount(bookmarks, frame.Width, k)
		for idx := 0; idx < visible; idx++ {
			idx := idx
			bm := bookmarks[idx]
			active := curKey != "" && normalizeBookmarkURL(bm.URL) == curKey

			pill := ui.ButtonBase(c.Key(fmt.Sprintf("br-bm-pill-%s-%s", colKey, bm.ID))).
				Height(22 * k).PaddingX(7 * k).Radius(5 * k).MaxWidth(136 * k).MinWidth(0).Shrink(0).
				AlignItems(ui.Center).FocusRing(false).KeepFocus().Label(bm.Title)

			hover := components.HoverAmount(pill, pill.Hovered(), animate)
			baseBg := semantic.GhostElement.Background
			textColor := semantic.Text.Default
			if active {
				baseBg = semantic.Accent.Tint
				textColor = semantic.Accent.Foreground
			}
			pill.Background(components.Blend(baseBg, semantic.Element.Hover, hover))
			components.Hint(c, semantic, pill, bm.URL, "", components.HintBelow)

			if pill.Clicked() {
				if pill.ClickModifiers()&(ui.Cmd|ui.Super|ui.Alt) != 0 {
					a.openBookmarkInSplit(bp, bm.URL)
				} else {
					bp.navigate(bm.URL)
				}
			}

			pill.ContextMenu(func(m *ui.Menu) {
				if m.Item(locales.BrowserBookmarkOpenSplit()).Chosen() {
					a.openBookmarkInSplit(bp, bm.URL)
				}
				if m.Item(locales.BrowserBookmarkEditTitle()).Chosen() {
					a.openBookmarkPopoverEdit(bp, bm)
				}
				if idx > 0 {
					if m.Item(locales.BrowserBookmarkMoveLeft()).Chosen() {
						a.moveBookmark(bm.ID, -1)
					}
				}
				if idx < len(bookmarks)-1 {
					if m.Item(locales.BrowserBookmarkMoveRight()).Chosen() {
						a.moveBookmark(bm.ID, 1)
					}
				}
				m.Separator()
				if m.Item(locales.BrowserBookmarkDelete()).Chosen() {
					a.deleteBookmark(bm.ID)
				}
			})

			pill.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(5 * k).MinWidth(0).Children(func() {
					ui.Box(c).Size(6*k, 6*k).Radius(3 * k).Shrink(0).
						Background(bookmarkHostColor(bm.URL, semantic.Dark))
					ui.Text(c, bm.Title).Font(theme.UIFontFamily).FontSize(11.5 * k).
						TextColor(textColor).SingleLine().MinWidth(0)
				})
			})
		}

		ui.Box(c).Grow(1).MinWidth(0)

		if visible < len(bookmarks) {
			overflow := bookmarks[visible:]
			moreLabel := fmt.Sprintf("+%d", len(overflow))
			moreBtn := ui.ButtonBase(c.Key("br-bm-more-" + colKey)).
				Height(22 * k).PaddingX(6 * k).Radius(5 * k).Shrink(0).
				AlignItems(ui.Center).FocusRing(false).KeepFocus().Label(locales.BrowserBookmarkMore())
			hover := components.HoverAmount(moreBtn, moreBtn.Hovered(), animate)
			moreBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.Element.Hover, hover))
			components.Hint(c, semantic, moreBtn, locales.BrowserBookmarkMore(), "", components.HintBelow)
			moreBtn.Menu(func(m *ui.Menu) {
				for _, obm := range overflow {
					obm := obm
					if m.Item(obm.Title).Chosen() {
						bp.navigate(obm.URL)
					}
				}
			})
			moreBtn.Children(func() {
				ui.Text(c, moreLabel).Font(theme.UIFontFamily).FontSize(11.5 * k).
					TextColor(semantic.Text.Muted).SingleLine()
			})
		}

		components.IconButton{
			Key: "br-bm-add-" + colKey, Label: locales.BrowserBookmarkAddButton(), Tooltip: locales.BrowserBookmarkAddButton(),
			Icon: components.IconPlus.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 12 * k, IconColor: semantic.Icon.Muted, Animate: animate,
			Action: func() { a.openBookmarkPopoverForPane(bp) },
		}.View(c, semantic)
	})
}

func (a *AppState) bookmarkPopoverView(c *ui.Context, semantic theme.Theme, animate bool) {
	if !a.bookmarkPopoverOpen() {
		return
	}
	a.drawBookmarkPopover(c, semantic, animate)
}

func (a *AppState) drawBookmarkPopover(c *ui.Context, semantic theme.Theme, animate bool) {
	pop := a.bookmarkPopover
	winW, winH := c.Size()
	scale := components.UIFontSize(c)
	k := scale / theme.DefaultUIFontSize
	if k <= 0 {
		k = 1
	}

	popW := min(float32(360)*k, max(float32(280)*k, winW-32*k))
	popH := float32(188) * k
	margin := float32(12) * k
	x := max(margin, (winW-popW)/2)
	y := max(margin+48*k, (winH-popH)*0.32)
	if winW > 0 {
		x = max(margin, min(x, winW-popW-margin))
	}
	if winH > 0 {
		y = max(margin, min(y, winH-popH-margin))
	}

	heading := locales.BrowserBookmarkAddButton()
	if pop.editingID != "" {
		heading = locales.BrowserBookmarkEditTitle()
	}
	canSave := normalizeBookmarkURL(pop.rawURL) != ""

	backdrop := ui.Box(c.Key("bm-popover-backdrop")).Absolute().Top(0).Left(0).Right(0).Bottom(0).ZIndex(40)
	backdrop.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputPointerDown {
			a.closeBookmarkPopover()
			return true
		}
		if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
			a.closeBookmarkPopover()
			return true
		}
		return false
	})
	backdrop.Children(func() {
		card := ui.Column(c.Key("bm-popover-card")).Absolute().Left(x).Top(y).Width(popW).
			Padding(14*k).Gap(10*k).Radius(10*k).
			Background(semantic.Surface.Elevated).
			Border(1, semantic.Border.Default).
			Shadow(0, 10*k, 28*k, 0, ui.RGBA(0, 0, 0, 0.20)).
			ZIndex(41)
		card.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				return true
			}
			if ev.Kind == ui.InputKeyDown && ev.Key == ui.KeyEscape {
				a.closeBookmarkPopover()
				return true
			}
			return false
		})
		card.Children(func() {
			ui.Text(c, heading).Font(theme.UIFontFamily).
				FontSize(13 * k).FontWeight(600).TextColor(semantic.Text.Heading).SingleLine()

			// Title input.
			ui.Column(c.Key("bm-pop-title-group")).WidthPercent(100).Gap(4 * k).Children(func() {
				ui.Text(c, locales.BrowserBookmarkTitleLabel()).Font(theme.UIFontFamily).
					FontSize(11.5 * k).TextColor(semantic.Text.Muted).SingleLine()
				ui.Row(c.Key("bm-pop-title-wrap")).WidthPercent(100).Height(30*k).
					PaddingX(8*k).AlignItems(ui.Center).Radius(6*k).
					Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
					in := ui.TextInputBase(c.Key("bm-pop-title-in"), &pop.title).
						Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12.5 * k).
						TextColor(semantic.Text.Default).
						Placeholder(locales.BrowserBookmarkTitleLabel()).
						Label(locales.BrowserBookmarkTitleLabel())
					in.OnTextKey(func(key ui.TextKey) bool {
						switch key.Key {
						case ui.KeyEscape:
							a.closeBookmarkPopover()
							return true
						case ui.KeyEnter:
							pop.title = key.Text()
							a.commitBookmarkPopover()
							return true
						}
						return false
					})
					if in.Submitted() {
						a.commitBookmarkPopover()
					}
					if pop.focusTitle {
						pop.focusTitle = false
						in.Focus()
					}
				})
			})

			// URL input.
			ui.Column(c.Key("bm-pop-url-group")).WidthPercent(100).Gap(4 * k).Children(func() {
				ui.Text(c, locales.BrowserBookmarkURLLabel()).Font(theme.UIFontFamily).
					FontSize(11.5 * k).TextColor(semantic.Text.Muted).SingleLine()
				ui.Row(c.Key("bm-pop-url-wrap")).WidthPercent(100).Height(30*k).
					PaddingX(8*k).AlignItems(ui.Center).Radius(6*k).
					Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
					in := ui.TextInputBase(c.Key("bm-pop-url-in"), &pop.rawURL).
						Grow(1).MinWidth(0).Font(theme.MonoFontFamily).FontSize(12 * k).
						TextColor(semantic.Text.Default).
						Placeholder("https://…").
						Label(locales.BrowserBookmarkURLLabel())
					in.OnTextKey(func(key ui.TextKey) bool {
						switch key.Key {
						case ui.KeyEscape:
							a.closeBookmarkPopover()
							return true
						case ui.KeyEnter:
							pop.rawURL = key.Text()
							a.commitBookmarkPopover()
							return true
						}
						return false
					})
					if in.Submitted() {
						a.commitBookmarkPopover()
					}
				})
			})

			// Actions row.
			ui.Row(c.Key("bm-pop-actions")).WidthPercent(100).Gap(6 * k).AlignItems(ui.Center).Children(func() {
				if pop.editingID != "" {
					editID := pop.editingID
					components.Button{
						Key: "bm-pop-delete", Label: locales.BrowserBookmarkDelete(),
						Style: components.SubtleButton, Size: components.CompactButton,
						Animate: animate, Action: func() {
							a.closeBookmarkPopover()
							a.deleteBookmark(editID)
						},
					}.View(c, semantic)
				}

				ui.Box(c).Grow(1)

				components.Button{
					Key: "bm-pop-cancel", Label: locales.BrowserBookmarkCancel(),
					Style: components.SubtleButton, Size: components.CompactButton,
					Animate: animate, Action: a.closeBookmarkPopover,
				}.View(c, semantic)

				components.Button{
					Key: "bm-pop-save", Label: locales.BrowserBookmarkSave(),
					Style: components.PrimaryButton, Size: components.CompactButton,
					Disabled: !canSave, Animate: animate,
					Action: func() { a.commitBookmarkPopover() },
				}.View(c, semantic)
			})
		})
	})
}
