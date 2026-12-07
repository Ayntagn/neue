package ui

import (
	"strings"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
	"github.com/egoist/mygo/ui/richtext"
)

func (app *workspaceWindow) outlineRailHeadings() ([]outlineHeading, *richtext.Document, uint64) {
	if app.draft == nil {
		return nil, nil, 0
	}
	cache := &app.outlineCache
	if app.displayedMode() == wysiwygMode {
		app.wys.openSession(app)
		if app.wys.session != nil && app.wys.session.Document != nil {
			visual := app.wys.session.Document
			cache.readVisual(visual)
			return cache.headings, visual, cache.version
		}
	}
	version := app.draft.Version()
	if cache.visual != nil || cache.document == nil || cache.version != version || cache.preview {
		if cache.document == nil || cache.preview {
			cache.document = parser.New(parser.GFM)
		}
		cache.visual, cache.version, cache.preview = nil, version, false
		markup := previewMarkup{doc: cache.document}
		cache.document.Set(app.workingText())
		cache.headings = cache.headings[:0]
		for i := 1; i < cache.document.Len(); i++ {
			block := cache.document.Block(i)
			if block.Kind != parser.Heading {
				continue
			}
			title := strings.TrimSpace(parser.PlainText(cache.document.Inlines(i)))
			if title != "" {
				cache.headings = append(cache.headings, outlineHeading{
					title:  title,
					level:  block.Level,
					offset: block.Start,
					line:   markup.sourceLineAt(block.Start),
				})
			}
		}
	}
	return cache.headings, nil, cache.version
}

func (app *workspaceWindow) drawOutlineRail(c *mygoui.Context) {
	if app.draft == nil || app.inspectorVisible || app.focusMode || app.modalOpen ||
		app.multiFile.active || app.drawing != nil || app.maximizedPane != paneNotMaximized ||
		app.displayedMode() != wysiwygMode {
		return
	}
	headings, visual, version := app.outlineRailHeadings()
	if len(headings) == 0 {
		return
	}
	p := app.studioPalette(c)

	// Determine the active heading nearest to the current caret.
	activeIdx := -1
	if visual != nil {
		caret, _ := visual.Selection()
		for i, h := range headings {
			if h.offset <= caret {
				activeIdx = i
			} else {
				break
			}
		}
	}

	expanded := mygoui.Local(c.Root(), "outline-rail-expanded", func() bool { return false })

	rail := mygoui.Column(c.Key("outline-tick-rail")).
		Absolute().Right(4).Top(116).Bottom(72).Width(outlineRailWidth).
		AlignItems(mygoui.End).Justify(mygoui.Center).Padding(8, 4).Gap(8).
		Label("Outline rail")

	railHovered := rail.Hovered()
	isOpen := *expanded || railHovered

	rail.Children(func() {
		for i, h := range headings {
			tickW := float32(6)
			switch h.level {
			case 1:
				tickW = 12
			case 2:
				tickW = 9
			}
			if isOpen {
				tickW += 4
			}
			ink := p.TextDim
			if i == activeIdx {
				ink = p.Accent
			} else if isOpen {
				ink = p.TextMuted
			}
			tickBtn := mygoui.ButtonBase(c.Key(i)).Size(outlineRailWidth-6, 10).
				AlignItems(mygoui.Center).Justify(mygoui.End).
				KeepFocus().Label("Outline tick: " + h.title).Tooltip(h.title).
				OnClick(func() {
					app.jumpToOutlineHeading(h, visual, version)
				})
			if tickBtn.Hovered() {
				ink = p.TextHeading
			}
			tickBtn.Children(func() {
				mygoui.Box(c).Size(tickW, 2).Radius(1).Background(ink).Role(mygoui.RoleNone)
			})
		}
	})

	cardHovered := false
	if isOpen {
		card := studioCard(c.Key("outline-jump-card"), p, 12).
			Absolute().Right(outlineRailWidth + 10).Top(116).Width(240).MaxHeight(360).
			Padding(8).Gap(4).Label("Outline jump card")
		cardHovered = card.Hovered()
		card.Children(func() {
			mygoui.Row(c).FillWidth().Height(22).Padding(0, 6).AlignItems(mygoui.Center).Shrink(0).Children(func() {
				mygoui.Text(c, app.tr("Outline", "大纲")).FontSize(11).FontWeight(650).
					TextColor(p.TextMuted).Grow(1).SingleLine()
				openInsp := mygoui.ButtonBase(c.Key("outline-rail-pin")).Height(20).Padding(0, 6).Radius(5).
					KeepFocus().Label("Pin Outline").Tooltip(app.tr("Open in Inspector", "在检查器中打开")).
					OnClick(func() {
						*expanded = false
						app.openInspector(inspectorOutline)
					})
				if openInsp.Hovered() {
					openInsp.Background(p.Page)
				}
				openInsp.Children(func() {
					chromeIconColor(c, "sidebar.right", 11, p.TextMuted)
				})
			})
			mygoui.Scroll(c.Key("outline-jump-list")).FillWidth().MaxHeight(316).Label("Heading jumps").Children(func() {
				mygoui.Column(c).FillWidth().Gap(2).Children(func() {
					for i, h := range headings {
						indent := float32(6 + min(h.level-1, 4)*10)
						item := mygoui.ButtonBase(c.Key(h.offset)).FillWidth().Height(26).
							Padding(0, 8, 0, indent).Radius(7).Gap(6).
							AlignItems(mygoui.Center).Justify(mygoui.Start).
							KeepFocus().Label(h.title).
							OnClick(func() {
								app.jumpToOutlineHeading(h, visual, version)
							})
						ink := p.TextPrimary
						if i == activeIdx {
							ink = p.TextHeading
							item.Background(p.Selection)
						} else if item.Hovered() {
							ink = p.TextHeading
							item.Background(p.Page)
						}
						item.Children(func() {
							if h.level == 1 {
								mygoui.Box(c).Size(4, 4).Radius(2).Shrink(0).Background(p.Accent).Role(mygoui.RoleNone)
							}
							t := mygoui.Text(c, h.title).FontSize(12).TextColor(ink).
								Grow(1).MinWidth(0).SingleLine().Ellipsis("…").Role(mygoui.RoleNone)
							if h.level == 1 {
								t.FontWeight(600)
							}
						})
					}
				})
			})
		})
	}

	*expanded = railHovered || cardHovered
}

func (app *workspaceWindow) jumpToOutlineHeading(h outlineHeading, visual *richtext.Document, version uint64) {
	if visual != nil {
		if app.wys.editable(app) && app.wys.session != nil && app.wys.session.Document == visual && visual.Version() == version {
			visual.SetSelection(h.offset, h.offset)
			app.wys.focus = true
		}
		return
	}
	if app.draft == nil || app.code == nil || app.draft.Version() != version {
		return
	}
	app.code.GoTo(app.draft.Pos(h.offset))
	app.focusSource = true
}
