package window

import (
	"bytes"
	"image"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// imageInspectorState holds the live draft state for the Image Metadata Editor modal.
type imageInspectorState struct {
	open       bool
	session    *sheetSession
	ed         *page.Editor
	figureID   doc.ID
	pictures   *page.Pictures
	original   profile.Shape
	draft      profile.Shape
	srcText    string
	altText    string
	widthText  string
	heightText string
	lockAspect bool
	naturalW   int
	naturalH   int
	broken     bool
}

// imageInspectorOpen reports whether the Image Metadata Editor modal is currently open.
func (a *AppState) imageInspectorOpen() bool {
	return a != nil && a.imageInspector != nil && a.imageInspector.open
}

// selectedFigureOnDesk finds the figure currently selected or containing the caret
// in the front desk editor.
func (a *AppState) selectedFigureOnDesk() (*sheetSession, *page.Editor, doc.ID, bool) {
	if a == nil || a.Shell == nil || !a.Shell.OnDesk() {
		return nil, nil, 0, false
	}
	col, ok := a.Workspace.Front()
	if !ok {
		return nil, nil, 0, false
	}
	session, _, ok := a.activeSession()
	if !ok || session == nil {
		return nil, nil, 0, false
	}
	el := session.columns[col]
	if el == nil || el.Editor == nil {
		return nil, nil, 0, false
	}
	snap := el.Editor.Engine.Snapshot()
	if snap == nil {
		return nil, nil, 0, false
	}
	sel := el.Editor.Selection()
	switch sel.Kind {
	case doc.SelectNode:
		if n, exists := snap.Node(sel.Node); exists && n.Kind() == profile.Figure {
			return session, el.Editor, n.ID(), true
		}
	case doc.SelectText:
		if n, exists := snap.Node(sel.Head.Pos.Node); exists {
			if n.Kind() == profile.Figure {
				return session, el.Editor, n.ID(), true
			}
			if parentID, _, ok := snap.Parent(n.ID()); ok {
				if pNode, exists := snap.Node(parentID); exists && pNode.Kind() == profile.Figure {
					return session, el.Editor, pNode.ID(), true
				}
			}
		}
	}
	return nil, nil, 0, false
}

// openImageInspector opens the Image Metadata Editor modal for figure figID.
func (a *AppState) openImageInspector(session *sheetSession, ed *page.Editor, figID doc.ID) bool {
	if a == nil || ed == nil || ed.Engine == nil || figID == 0 {
		return false
	}
	snap := ed.Engine.Snapshot()
	if snap == nil {
		return false
	}
	node, ok := snap.Node(figID)
	if !ok || node.Kind() != profile.Figure {
		return false
	}
	shape := profile.ShapeOf(node)
	alt := node.Text()
	if alt == "" {
		alt = shape.Alt
	}
	shape.Alt = alt
	pics := a.pictures()
	if a.isDiskSession(session) {
		pics = a.diskPictures(session)
	}
	natW, natH := shape.Width, shape.Height
	if natW <= 0 || natH <= 0 {
		if w, h, ok := a.probeImageDimensions(session, shape.Media); ok {
			natW, natH = w, h
		}
	}
	lock := true
	if w, okW := parsePixelDimension(shape.DisplayWidth); okW {
		if h, okH := parsePixelDimension(shape.DisplayHeight); okH && natW > 0 && natH > 0 {
			nat := float64(natW) / float64(natH)
			cur := w / h
			if math.Abs(cur-nat)/nat > 0.02 {
				lock = false
			}
		}
	}
	a.imageInspector = &imageInspectorState{
		open:       true,
		session:    session,
		ed:         ed,
		figureID:   figID,
		pictures:   pics,
		original:   shape,
		draft:      shape,
		srcText:    shape.Media,
		altText:    alt,
		widthText:  shape.DisplayWidth,
		heightText: shape.DisplayHeight,
		lockAspect: lock,
		naturalW:   natW,
		naturalH:   natH,
	}
	a.markMenuDirty()
	if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		a.mainWindow.Invalidate()
	}
	return true
}

func (a *AppState) closeImageInspector() {
	if a == nil || a.imageInspector == nil {
		return
	}
	a.imageInspector.open = false
	a.imageInspector = nil
	a.markMenuDirty()
	if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
		a.mainWindow.Invalidate()
	}
}

func (st *imageInspectorState) syncDraft() {
	if st == nil {
		return
	}
	st.draft.Media = strings.TrimSpace(st.srcText)
	st.draft.Alt = st.altText
	st.draft.DisplayWidth = strings.TrimSpace(st.widthText)
	st.draft.DisplayHeight = strings.TrimSpace(st.heightText)
	if strings.EqualFold(st.draft.DisplayWidth, "auto") {
		st.draft.DisplayWidth = ""
	}
	if strings.EqualFold(st.draft.DisplayHeight, "auto") {
		st.draft.DisplayHeight = ""
	}
	st.draft.HSpace = min(max(st.draft.HSpace, 0), 200)
	st.draft.VSpace = min(max(st.draft.VSpace, 0), 200)
	if st.naturalW > 0 && st.naturalH > 0 {
		st.draft.Width = st.naturalW
		st.draft.Height = st.naturalH
	}
}

func (a *AppState) applyImageInspector() {
	st := a.imageInspector
	if st == nil || st.ed == nil {
		return
	}
	st.syncDraft()
	st.ed.Do(profile.UpdateFigureMeta{
		ID:    st.figureID,
		Shape: st.draft,
		Alt:   st.altText,
	}, time.Now())
	a.closeImageInspector()
	a.summarize()
	a.save()
}

func (a *AppState) deleteImageInspector() {
	st := a.imageInspector
	if st == nil || st.ed == nil {
		return
	}
	st.ed.Do(profile.DeleteFigure{ID: st.figureID}, time.Now())
	a.closeImageInspector()
	a.summarize()
	a.save()
	if a.Notices != nil {
		a.Notices.Post(Notice{
			Kind:  NoticeInfo,
			Title: locales.ImageInspectorDeletedNotice(),
		})
	}
}

func (a *AppState) browseImageInspector() {
	st := a.imageInspector
	if st == nil {
		return
	}
	a.pickPictures(locales.ReplacePicture(), false, func(pictures []page.Incoming) {
		if len(pictures) == 0 || a.imageInspector != st {
			return
		}
		picked := pictures[0]
		if a.isDiskSession(st.session) && st.session != nil && st.session.diskPath != "" {
			rel := picked.Path
			if r, err := filepath.Rel(filepath.Dir(st.session.diskPath), picked.Path); err == nil && r != "" {
				rel = filepath.ToSlash(r)
			}
			st.srcText = rel
			st.draft.Media = rel
			if raw, err := os.ReadFile(picked.Path); err == nil {
				if cfg, _, derr := image.DecodeConfig(bytes.NewReader(raw)); derr == nil && cfg.Width > 0 && cfg.Height > 0 {
					st.naturalW, st.naturalH = cfg.Width, cfg.Height
					st.draft.Width, st.draft.Height = cfg.Width, cfg.Height
				}
			}
			st.broken = false
			if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
				a.mainWindow.Invalidate()
			}
			return
		}
		a.keep(pictures, func(kept []profile.Picture) {
			if len(kept) == 0 || kept[0].Media == "" || a.imageInspector != st {
				return
			}
			st.srcText = kept[0].Media
			st.draft.Picture = kept[0]
			st.naturalW, st.naturalH = kept[0].Width, kept[0].Height
			st.broken = false
			if a.mainWindow != nil && !a.mainWindow.IsDestroyed() {
				a.mainWindow.Invalidate()
			}
		})
	})
}

func (a *AppState) probeImageDimensions(session *sheetSession, ref string) (int, int, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return 0, 0, false
	}
	if a.isDiskSession(session) {
		if p, ok := a.resolveDiskPicturePath(session, ref); ok {
			if raw, err := os.ReadFile(p); err == nil {
				if cfg, _, derr := image.DecodeConfig(bytes.NewReader(raw)); derr == nil && cfg.Width > 0 && cfg.Height > 0 {
					return cfg.Width, cfg.Height, true
				}
			}
		}
	}
	if a.notebook != nil && a.notebook.store != nil {
		if m, ok := a.notebook.store.Media(ref); ok && m.Width > 0 && m.Height > 0 {
			return m.Width, m.Height, true
		}
	}
	return 0, 0, false
}

func (st *imageInspectorState) onWidthChanged() {
	if !st.lockAspect || st.naturalW <= 0 || st.naturalH <= 0 {
		st.syncDraft()
		return
	}
	if w, ok := parsePixelDimension(st.widthText); ok && w > 0 {
		trimmedH := strings.TrimSpace(st.heightText)
		if trimmedH != "" && !strings.EqualFold(trimmedH, "auto") {
			if _, okH := parsePixelDimension(trimmedH); okH {
				h := int(math.Round(w * float64(st.naturalH) / float64(st.naturalW)))
				st.heightText = strconv.Itoa(max(h, 1))
			}
		}
	}
	st.syncDraft()
}

func (st *imageInspectorState) onHeightChanged() {
	if !st.lockAspect || st.naturalW <= 0 || st.naturalH <= 0 {
		st.syncDraft()
		return
	}
	if h, ok := parsePixelDimension(st.heightText); ok && h > 0 {
		trimmedW := strings.TrimSpace(st.widthText)
		if trimmedW != "" && !strings.EqualFold(trimmedW, "auto") {
			if _, okW := parsePixelDimension(trimmedW); okW {
				w := int(math.Round(h * float64(st.naturalW) / float64(st.naturalH)))
				st.widthText = strconv.Itoa(max(w, 1))
			}
		}
	}
	st.syncDraft()
}

func (st *imageInspectorState) isAspectDistorted() bool {
	if st == nil || st.lockAspect || st.naturalW <= 0 || st.naturalH <= 0 {
		return false
	}
	w, okW := parsePixelDimension(st.widthText)
	h, okH := parsePixelDimension(st.heightText)
	if !okW || !okH || w <= 0 || h <= 0 {
		return false
	}
	nat := float64(st.naturalW) / float64(st.naturalH)
	cur := w / h
	return math.Abs(cur-nat)/nat > 0.02
}

func parsePixelDimension(raw string) (float64, bool) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" || s == "auto" || strings.HasSuffix(s, "%") {
		return 0, false
	}
	s = strings.TrimSuffix(s, "px")
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 {
		return 0, false
	}
	return v, true
}

func isRemoteImageRef(ref string) bool {
	low := strings.ToLower(strings.TrimSpace(ref))
	return strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:")
}

// formatImageOutputPreview returns the localized mode label and the exact
// Markdown or HTML snippet that the current draft shape will serialize to.
func formatImageOutputPreview(shape profile.Shape, src, alt string) (string, string) {
	shape.Media = strings.TrimSpace(src)
	shape.Alt = alt
	modeLabel := locales.ImageInspectorSavesMarkdown()
	if shape.NeedsHTML() {
		modeLabel = locales.ImageInspectorSavesHTML()
	}
	schema := profile.Schema()
	fig := profile.NewFigureWithShape(schema, shape, alt)
	root := doc.NewNode(profile.Page, doc.Attrs{}, doc.BlockSlot(fig))
	snippet := strings.TrimSpace(markdown.Document(root, nil))
	return modeLabel, snippet
}

func isDarkSurface(c ui.Color) bool {
	lum := 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
	return lum < 128
}

// imageInspectorView renders the Image Metadata Editor modal over the main window.
func (a *AppState) imageInspectorView(c *ui.Context, semantic theme.Theme, animate bool) {
	st := a.imageInspector
	if st == nil {
		return
	}
	wasOpen := st.open
	ui.DialogBase(c.Key("image-inspector-dialog"), &st.open, func(backdrop, panel ui.Element) {
		scale := a.Shell.Settings.UIFontSize
		k := scale / theme.DefaultUIFontSize
		scrim := ui.RGBA(0, 0, 0, 0.22)
		if isDarkSurface(semantic.Surface.Background) {
			scrim = ui.RGBA(0, 0, 0, 0.50)
		}
		backdrop.Background(scrim).Padding(theme.Space20.DIPs(scale))
		if animate {
			backdrop.Transition(ui.ElementTransition{
				Duration: components.MotionQuick,
				Enter:    &ui.Motion{Opacity: 0},
				Exit:     &ui.Motion{Opacity: 0},
			})
		}
		panel.Width(720 * k).MinWidth(640 * k).MaxWidth(760 * k).MaxWidthPercent(94).
			Radius(12 * k).Background(semantic.Surface.Elevated).
			Border(1, semantic.Border.Variant).Column().Clip().
			Label(locales.ImageInspectorHeading())

		if c.Shortcut(0, ui.KeyEscape) {
			a.closeImageInspector()
			return
		}

		st.syncDraft()
		a.imageInspectorHeader(c, semantic, k)
		components.HorizontalDivider(c, semantic, components.VariantDivider)
		a.imageInspectorBody(c, semantic, st, scale, k, animate)
		components.HorizontalDivider(c, semantic, components.VariantDivider)
		a.imageInspectorFooter(c, semantic, k, animate)
	})
	if wasOpen && !st.open && a.imageInspector == st {
		a.closeImageInspector()
	}
}

func (a *AppState) imageInspectorHeader(c *ui.Context, semantic theme.Theme, k float32) {
	ui.Row(c).WidthPercent(100).Height(44 * k).PaddingX(20 * k).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Shrink(0).Children(func() {
		ui.Text(c, locales.ImageInspectorHeading()).
			Font(theme.UIFontFamily).FontSize(11 * k).FontWeight(600).
			LetterSpacing(0.6 * k).TextColor(semantic.Text.Heading).
			SingleLine().Role(ui.RoleHeading)
		closeBtn := ui.ButtonBase(c.Key("image-inspector-close")).
			Label(locales.ImageInspectorClose()).Size(28*k, 28*k).Radius(6*k).
			AlignItems(ui.Center).Justify(ui.Center).KeepFocus()
		ink := semantic.Text.Muted
		if closeBtn.Hovered() {
			closeBtn.Background(semantic.GhostElement.Hover)
			ink = semantic.Text.Default
		}
		closeBtn.Children(func() {
			ui.Icon(c, components.IconClose.SVG()).FontSize(14 * k).TextColor(ink)
		})
		if closeBtn.Clicked() {
			a.closeImageInspector()
		}
	})
}

func (a *AppState) imageInspectorBody(
	c *ui.Context,
	semantic theme.Theme,
	st *imageInspectorState,
	scale, k float32,
	animate bool,
) {
	ui.Row(c).WidthPercent(100).Padding(20*k, 20*k, 20*k, 20*k).
		Gap(24 * k).AlignItems(ui.Start).Children(func() {
		a.imageInspectorLeftCol(c, semantic, st, scale, k, animate)
		a.imageInspectorRightCol(c, semantic, st, scale, k, animate)
	})
}

func (a *AppState) imageInspectorLeftCol(
	c *ui.Context,
	semantic theme.Theme,
	st *imageInspectorState,
	scale, k float32,
	animate bool,
) {
	ui.Column(c).Width(300 * k).Shrink(0).Gap(14 * k).Children(func() {
		var bitmap *ui.Bitmap
		var picState page.PictureState
		src := strings.TrimSpace(st.srcText)
		if src != "" && st.pictures != nil && !isRemoteImageRef(src) {
			bitmap, picState = st.pictures.Picture(src, c.Now())
			if bitmap != nil && (st.naturalW <= 0 || st.naturalH <= 0) {
				if bw, bh := bitmap.Size(); bw > 0 && bh > 0 {
					st.naturalW, st.naturalH = bw, bh
				}
			}
		}
		st.broken = src != "" && !isRemoteImageRef(src) && picState == page.PictureMissing

		// Dashed live preview box with miniature prose-wrap indicator bars.
		dashColor := semantic.Border.Variant
		if st.broken {
			dashColor = semantic.Status.Danger.Border
		}
		previewMode := st.draft.AlignMode()
		previewInline := st.draft.Inline
		barColor := semantic.Border.Variant
		ui.Column(c).WidthPercent(100).Gap(6 * k).Children(func() {
			preview := ui.Box(c.Key("image-inspector-preview")).
				Width(300 * k).Height(196 * k).Radius(8 * k).
				Background(semantic.Surface.Inset).Clip().
				Draw(func(p *ui.Painter, r ui.Rect) {
					components.DashedOutline(p, r, 8*k, 1, dashColor)
					paintPreviewLayoutBars(p, r, previewMode, previewInline, barColor, k)
				})
			preview.Children(func() {
				imgBox := previewImagePlacement(c, previewMode, previewInline, k)
				imgBox.Children(func() {
					switch {
					case bitmap != nil:
						ui.Image(c, bitmap).WidthPercent(100).HeightPercent(100).Fit(ui.Contain)
					case st.broken:
						ui.Icon(c, components.IconImageOff.SVG()).FontSize(26 * k).
							TextColor(semantic.Status.Danger.Foreground)
					default:
						ui.Icon(c, components.IconImage.SVG()).FontSize(26 * k).
							TextColor(semantic.Icon.Muted)
					}
				})
			})
			if st.naturalW > 0 && st.naturalH > 0 {
				ui.Row(c).WidthPercent(100).Justify(ui.End).Children(func() {
					dim := locales.ImageInspectorDimensions(
						components.Thousands(st.naturalW),
						components.Thousands(st.naturalH),
					)
					ui.Text(c, dim).Font(theme.UIFontFamily).FontSize(11 * k).
						TextColor(semantic.Text.Muted).FontFeatures("tnum").SingleLine()
				})
			}
		})

		// Source path / URL row + Browse... button.
		ui.Column(c).WidthPercent(100).Gap(4 * k).Children(func() {
			ui.Row(c).WidthPercent(100).Gap(8 * k).AlignItems(ui.Center).Children(func() {
				a.inspectorTextInput(c, semantic, k, "image-src-input", locales.ImageInspectorSource(),
					locales.ImageInspectorSourcePlaceholder(), &st.srcText, st.broken, func() {
						st.syncDraft()
						if w, h, ok := a.probeImageDimensions(st.session, st.srcText); ok {
							st.naturalW, st.naturalH = w, h
						}
					}).Grow(1).AutoFocus()
				components.Button{
					Key:     "image-browse",
					Label:   locales.ImageInspectorBrowse(),
					Style:   components.OutlinedButton,
					Size:    components.MediumButton,
					Animate: animate,
					Action:  a.browseImageInspector,
				}.View(c, semantic).Height(32 * k).Shrink(0)
			})
			helperText := locales.ImageInspectorSourceHelper()
			helperColor := semantic.Text.Muted
			if st.broken {
				helperText = locales.ImageInspectorSourceMissing()
				helperColor = semantic.Status.Danger.Foreground
			}
			ui.Text(c, helperText).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(helperColor).WidthPercent(100)
		})

		// Alt text input.
		ui.Column(c).WidthPercent(100).Gap(4 * k).Children(func() {
			a.inspectorTextInput(c, semantic, k, "image-alt-input", locales.ImageInspectorAlt(),
				locales.ImageInspectorAltPlaceholder(), &st.altText, false, func() {
					st.syncDraft()
				}).WidthPercent(100)
			ui.Text(c, locales.ImageInspectorAltHelper()).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(semantic.Text.Muted).WidthPercent(100)
		})
	})
}

func (a *AppState) imageInspectorRightCol(
	c *ui.Context,
	semantic theme.Theme,
	st *imageInspectorState,
	scale, k float32,
	animate bool,
) {
	labelW := 58 * k
	rowGap := 16 * k
	ui.Column(c).Grow(1).MinWidth(0).Gap(rowGap).Children(func() {
		// 1. Size row: Width × Height + aspect lock toggle.
		inspectorFieldRow(c, semantic, k, labelW, locales.ImageInspectorSize(), func() {
			ui.Row(c).WidthPercent(100).Gap(8 * k).AlignItems(ui.Center).Children(func() {
				a.inspectorTextInput(c, semantic, k, "image-width-input", locales.ImageInspectorWidth(),
					locales.ImageInspectorAuto(), &st.widthText, false, st.onWidthChanged).Width(84 * k)
				ui.Text(c, "×").Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Muted).Shrink(0)
				a.inspectorTextInput(c, semantic, k, "image-height-input", locales.ImageInspectorHeight(),
					locales.ImageInspectorAuto(), &st.heightText, false, st.onHeightChanged).Width(84 * k)
				lockBtn := ui.ButtonBase(c.Key("image-aspect-lock")).
					Label(locales.ImageInspectorLockAspect()).
					Size(28*k, 28*k).Radius(6*k).
					AlignItems(ui.Center).Justify(ui.Center).
					Selected(st.lockAspect).KeepFocus()
				lockInk := semantic.Text.Muted
				if st.lockAspect {
					lockBtn.Background(semantic.Accent.Hint).Border(1, semantic.Accent.Foreground.Alpha(0.5))
					lockInk = semantic.Accent.Foreground
				} else if lockBtn.Hovered() {
					lockBtn.Background(semantic.GhostElement.Hover)
					lockInk = semantic.Text.Default
				}
				locked := st.lockAspect
				lockBtn.Draw(func(p *ui.Painter, r ui.Rect) {
					paintAspectLockIcon(p, r, locked, lockInk, k)
				})
				components.Hint(c, semantic, lockBtn, locales.ImageInspectorLockAspect(), "", components.HintAbove)
				if lockBtn.Clicked() {
					st.lockAspect = !st.lockAspect
				}
			})
			sizeHelper := locales.ImageInspectorSizeHelper()
			sizeInk := semantic.Text.Muted
			if st.isAspectDistorted() {
				sizeHelper = locales.ImageInspectorSizeDistort()
				sizeInk = semantic.Status.Warning.Foreground
			}
			ui.Text(c, sizeHelper).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(sizeInk).WidthPercent(100)
		})

		// 2. Spacing row: h stepper × v stepper (step 4, range 0..200).
		inspectorFieldRow(c, semantic, k, labelW, locales.ImageInspectorSpacing(), func() {
			ui.Row(c).WidthPercent(100).Gap(8 * k).AlignItems(ui.Center).Children(func() {
				a.inspectorStepper(c, semantic, k, "image-hspace", "h", locales.ImageInspectorHSpace(),
					st.draft.HSpace, func(v int) { st.draft.HSpace = v })
				ui.Text(c, "×").Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Muted).Shrink(0)
				a.inspectorStepper(c, semantic, k, "image-vspace", "v", locales.ImageInspectorVSpace(),
					st.draft.VSpace, func(v int) { st.draft.VSpace = v })
			})
			ui.Text(c, locales.ImageInspectorSpacingHelper()).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(semantic.Text.Muted).WidthPercent(100)
		})

		// 3. Align row: 4 segmented visual layout buttons.
		inspectorFieldRow(c, semantic, k, labelW, locales.ImageInspectorAlign(), func() {
			mode := st.draft.AlignMode()
			disabled := st.draft.Inline
			alignOpts := [...]struct {
				mode  profile.ImageAlignMode
				key   string
				label string
			}{
				{profile.ImageAlignBlock, "align-block", locales.ImageInspectorAlignBlock()},
				{profile.ImageAlignFloatLeft, "align-float-left", locales.ImageInspectorAlignFloatLeft()},
				{profile.ImageAlignCenter, "align-center", locales.ImageInspectorAlignCenter()},
				{profile.ImageAlignFloatRight, "align-float-right", locales.ImageInspectorAlignFloatRight()},
			}
			row := ui.Row(c).Gap(8 * k).AlignItems(ui.Center)
			if disabled {
				row.Opacity(components.DisabledOpacity)
			}
			row.Children(func() {
				for _, opt := range alignOpts {
					selected := !disabled && mode == opt.mode
					btn := ui.ButtonBase(c.Key(opt.key)).Label(opt.label).
						Size(52*k, 36*k).Radius(6*k).Disabled(disabled).
						Selected(selected).KeepFocus()
					iconInk := semantic.Text.Muted
					if selected {
						btn.Background(semantic.Accent.Foreground.Alpha(0.14)).
							Border(1, semantic.Accent.Foreground)
						iconInk = semantic.Accent.Foreground
					} else {
						bg := semantic.Surface.Inset
						if !disabled && btn.Hovered() {
							bg = semantic.Element.Hover
							iconInk = semantic.Text.Default
						}
						btn.Background(bg).Border(1, semantic.Border.Variant)
					}
					optMode := opt.mode
					btn.Draw(func(p *ui.Painter, r ui.Rect) {
						paintAlignModeIcon(p, r, optMode, iconInk, k)
					})
					components.Hint(c, semantic, btn, opt.label, "", components.HintAbove)
					if !disabled && btn.Clicked() {
						st.draft.SetAlignMode(optMode)
					}
				}
			})
			ui.Text(c, alignHelperText(mode)).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(semantic.Text.Muted).WidthPercent(100)
		})

		// 4. Inline row: switch + live Markdown/HTML serialization preview.
		inspectorFieldRow(c, semantic, k, labelW, locales.ImageInspectorInline(), func() {
			components.Switch{
				Key:      "image-inline",
				Label:    locales.ImageInspectorInline(),
				Selected: st.draft.Inline,
				Animate:  animate,
				Action: func(on bool) {
					st.draft.Inline = on
				},
			}.View(c, semantic)
			ui.Text(c, locales.ImageInspectorInlineHelper()).Font(theme.UIFontFamily).FontSize(11.5 * k).
				FixedLineHeight(16 * k).TextColor(semantic.Text.Muted).WidthPercent(100)
			modeLabel, snippet := formatImageOutputPreview(st.draft, st.srcText, st.altText)
			ui.Column(c.Key("image-output-preview")).WidthPercent(100).Radius(6*k).
				Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
				Padding(6*k, 8*k, 6*k, 8*k).Gap(3*k).Children(func() {
				badgeInk := semantic.Text.Muted
				if st.draft.NeedsHTML() {
					badgeInk = semantic.Accent.Foreground
				}
				ui.Text(c, modeLabel).Font(theme.UIFontFamily).FontSize(10.5 * k).FontWeight(500).
					TextColor(badgeInk).SingleLine()
				ui.Text(c, snippet).Font(theme.MonoFontFamily).FontSize(10.5 * k).
					FixedLineHeight(15 * k).TextColor(semantic.Text.Muted).
					WidthPercent(100).MinWidth(0).MaxLines(2)
			})
		})
	})
}

func inspectorFieldRow(
	c *ui.Context,
	semantic theme.Theme,
	k, labelW float32,
	label string,
	body func(),
) {
	ui.Row(c).WidthPercent(100).Gap(12 * k).AlignItems(ui.Start).Children(func() {
		ui.Box(c).Width(labelW).Height(32 * k).Shrink(0).AlignItems(ui.End).Justify(ui.Center).Children(func() {
			ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(semantic.Text.Default).SingleLine().TextAlign(ui.End)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(6 * k).Children(body)
	})
}

func (a *AppState) inspectorTextInput(
	c *ui.Context,
	semantic theme.Theme,
	k float32,
	key, label, placeholder string,
	value *string,
	invalid bool,
	onChange func(),
) ui.Element {
	input := ui.TextInputBase(c.Key(key), value).
		Height(32*k).MinWidth(0).PaddingX(10*k).Radius(6*k).
		Background(semantic.Surface.Inset).
		Border(1, semantic.Border.Variant).
		Cursor(ui.CursorText).
		Font(theme.UIFontFamily).FontSize(13*k).
		FixedLineHeight(18*k).TextColor(semantic.Text.Default).
		Placeholder(placeholder).Label(label)
	if input.Changed() && onChange != nil {
		onChange()
	}
	if input.Submitted() {
		a.applyImageInspector()
	}
	switch {
	case invalid:
		input.Border(1.5, semantic.Status.Danger.Border)
	case input.Focused():
		input.Border(2, semantic.Accent.Foreground)
	}
	return input
}

func (a *AppState) inspectorStepper(
	c *ui.Context,
	semantic theme.Theme,
	k float32,
	key, tag, label string,
	value int,
	set func(int),
) {
	ui.Row(c).Height(32 * k).Width(104 * k).Radius(6 * k).
		Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
		AlignItems(ui.Center).Clip().Children(func() {
		dec := ui.ButtonBase(c.Key(key + "-dec")).Label(locales.Decrease(label)).
			Size(26*k, 30*k).AlignItems(ui.Center).Justify(ui.Center).
			Disabled(value <= 0).KeepFocus()
		if dec.Hovered() && value > 0 {
			dec.Background(semantic.GhostElement.Hover)
		}
		dec.Children(func() {
			ui.Text(c, "−").Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		if dec.Clicked() {
			set(max(0, value-4))
		}

		ui.Row(c).Grow(1).MinWidth(0).Justify(ui.Center).AlignItems(ui.Center).Gap(4 * k).Children(func() {
			ui.Text(c, tag).Font(theme.UIFontFamily).FontSize(11 * k).TextColor(semantic.Text.Muted).SingleLine()
			valInk := semantic.Text.Default
			if value == 0 {
				valInk = semantic.Text.Muted
			}
			ui.Text(c, strconv.Itoa(value)).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(valInk).FontFeatures("tnum").SingleLine()
		})

		inc := ui.ButtonBase(c.Key(key + "-inc")).Label(locales.Increase(label)).
			Size(26*k, 30*k).AlignItems(ui.Center).Justify(ui.Center).
			Disabled(value >= 200).KeepFocus()
		if inc.Hovered() && value < 200 {
			inc.Background(semantic.GhostElement.Hover)
		}
		inc.Children(func() {
			ui.Text(c, "+").Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		if inc.Clicked() {
			set(min(200, value+4))
		}
	})
}

func (a *AppState) imageInspectorFooter(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ui.Row(c).WidthPercent(100).Height(56 * k).PaddingX(20 * k).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).Shrink(0).Children(func() {
		delBtn := ui.ButtonBase(c.Key("image-inspector-delete")).
			Label(locales.ImageInspectorDelete()).Height(32*k).PaddingX(14*k).Radius(6*k).
			AlignItems(ui.Center).Justify(ui.Center).
			Border(1, semantic.Status.Danger.Border.Alpha(0.45)).KeepFocus()
		if delBtn.Hovered() {
			delBtn.Background(semantic.Status.Danger.Foreground.Alpha(0.12))
		} else {
			delBtn.Background(ui.Transparent)
		}
		delBtn.Children(func() {
			components.CenteredLabel(c, locales.ImageInspectorDelete(), theme.TextSmall, semantic.Status.Danger.Foreground)
		})
		if delBtn.Clicked() {
			a.deleteImageInspector()
		}

		ui.Row(c).Gap(8 * k).AlignItems(ui.Center).Children(func() {
			components.Button{
				Key:     "image-inspector-cancel",
				Label:   locales.Cancel(),
				Style:   components.SubtleButton,
				Size:    components.MediumButton,
				Animate: animate,
				Action:  a.closeImageInspector,
			}.View(c, semantic).MinWidth(80 * k).Height(32 * k)
			components.Button{
				Key:     "image-inspector-apply",
				Label:   locales.ImageInspectorApply(),
				Style:   components.PrimaryButton,
				Size:    components.MediumButton,
				Animate: animate,
				Action:  a.applyImageInspector,
			}.View(c, semantic).MinWidth(80 * k).Height(32 * k)
		})
	})
}

func alignHelperText(mode profile.ImageAlignMode) string {
	switch mode {
	case profile.ImageAlignFloatLeft:
		return locales.ImageInspectorAlignHelperFloatLeft()
	case profile.ImageAlignCenter:
		return locales.ImageInspectorAlignHelperCenter()
	case profile.ImageAlignFloatRight:
		return locales.ImageInspectorAlignHelperFloatRight()
	default:
		return locales.ImageInspectorAlignHelperBlock()
	}
}

func previewImagePlacement(c *ui.Context, mode profile.ImageAlignMode, inline bool, k float32) ui.Element {
	switch {
	case inline:
		return ui.Box(c).Absolute().Left(92*k).Top(78*k).Size(44*k, 32*k).
			AlignItems(ui.Center).Justify(ui.Center).Clip()
	case mode == profile.ImageAlignFloatLeft:
		return ui.Box(c).Absolute().Left(16*k).Top(30*k).Size(128*k, 114*k).
			AlignItems(ui.Center).Justify(ui.Center).Clip()
	case mode == profile.ImageAlignFloatRight:
		return ui.Box(c).Absolute().Left(156*k).Top(30*k).Size(128*k, 114*k).
			AlignItems(ui.Center).Justify(ui.Center).Clip()
	case mode == profile.ImageAlignCenter:
		return ui.Box(c).Absolute().Left(66*k).Top(34*k).Size(168*k, 128*k).
			AlignItems(ui.Center).Justify(ui.Center).Clip()
	default:
		return ui.Box(c).Absolute().Left(20*k).Top(34*k).Size(224*k, 128*k).
			AlignItems(ui.Center).Justify(ui.Center).Clip()
	}
}

func paintPreviewLayoutBars(p *ui.Painter, r ui.Rect, mode profile.ImageAlignMode, inline bool, color ui.Color, k float32) {
	barH := 4 * k
	rad := 2 * k
	bar := func(x, y, w float32) {
		if w > 0 {
			p.Fill(ui.Rect{X: r.X + x, Y: r.Y + y, W: w, H: barH}, color, rad)
		}
	}
	switch {
	case inline:
		bar(16*k, 44*k, 256*k)
		bar(16*k, 62*k, 232*k)
		bar(16*k, 96*k, 68*k)
		bar(144*k, 96*k, 132*k)
		bar(16*k, 124*k, 248*k)
		bar(16*k, 142*k, 184*k)
	case mode == profile.ImageAlignFloatLeft:
		bar(156*k, 36*k, 124*k)
		bar(156*k, 54*k, 118*k)
		bar(156*k, 72*k, 126*k)
		bar(156*k, 90*k, 108*k)
		bar(156*k, 108*k, 120*k)
		bar(156*k, 126*k, 96*k)
		bar(16*k, 160*k, 260*k)
		bar(16*k, 176*k, 196*k)
	case mode == profile.ImageAlignFloatRight:
		bar(16*k, 36*k, 124*k)
		bar(16*k, 54*k, 118*k)
		bar(16*k, 72*k, 126*k)
		bar(16*k, 90*k, 108*k)
		bar(16*k, 108*k, 120*k)
		bar(16*k, 126*k, 96*k)
		bar(16*k, 160*k, 260*k)
		bar(16*k, 176*k, 196*k)
	case mode == profile.ImageAlignCenter:
		bar(40*k, 16*k, 220*k)
		bar(40*k, 174*k, 220*k)
	default:
		bar(20*k, 16*k, 240*k)
		bar(20*k, 174*k, 210*k)
	}
}

func paintAlignModeIcon(p *ui.Painter, r ui.Rect, mode profile.ImageAlignMode, ink ui.Color, k float32) {
	cx := r.X + r.W/2
	cy := r.Y + r.H/2
	w, h := 20*k, 16*k
	x0, y0 := cx-w/2, cy-h/2
	line := ink.Alpha(0.55)
	barH := 1.6 * k
	switch mode {
	case profile.ImageAlignBlock:
		p.Fill(ui.Rect{X: x0, Y: y0, W: w, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0, Y: y0 + 4*k, W: w, H: 8 * k}, ink, 1.5*k)
		p.Fill(ui.Rect{X: x0, Y: y0 + 14*k, W: w * 0.8, H: barH}, line, barH/2)
	case profile.ImageAlignFloatLeft:
		p.Fill(ui.Rect{X: x0, Y: y0 + 1*k, W: 9 * k, H: 9 * k}, ink, 1.5*k)
		p.Fill(ui.Rect{X: x0 + 11.5*k, Y: y0 + 1.5*k, W: 8.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0 + 11.5*k, Y: y0 + 5*k, W: 7.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0 + 11.5*k, Y: y0 + 8.5*k, W: 8.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0, Y: y0 + 13*k, W: w, H: barH}, line, barH/2)
	case profile.ImageAlignCenter:
		p.Fill(ui.Rect{X: x0 + 2*k, Y: y0, W: w - 4*k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0 + 4*k, Y: y0 + 4*k, W: w - 8*k, H: 8 * k}, ink, 1.5*k)
		p.Fill(ui.Rect{X: x0 + 3*k, Y: y0 + 14*k, W: w - 6*k, H: barH}, line, barH/2)
	case profile.ImageAlignFloatRight:
		p.Fill(ui.Rect{X: x0 + 11*k, Y: y0 + 1*k, W: 9 * k, H: 9 * k}, ink, 1.5*k)
		p.Fill(ui.Rect{X: x0, Y: y0 + 1.5*k, W: 8.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0, Y: y0 + 5*k, W: 7.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0, Y: y0 + 8.5*k, W: 8.5 * k, H: barH}, line, barH/2)
		p.Fill(ui.Rect{X: x0, Y: y0 + 13*k, W: w, H: barH}, line, barH/2)
	}
}

func paintAspectLockIcon(p *ui.Painter, r ui.Rect, locked bool, ink ui.Color, k float32) {
	cx := r.X + r.W/2
	cy := r.Y + r.H/2
	lw := 1.4 * k
	// Draw two linked chain loops (or slightly separated when unlocked).
	gap := float32(0)
	if !locked {
		gap = 1.6 * k
	}
	var left ui.Path
	left.MoveTo(cx-1*k-gap, cy-3*k)
	left.LineTo(cx-4*k-gap, cy-3*k)
	left.LineTo(cx-4*k-gap, cy+3*k)
	left.LineTo(cx-1*k-gap, cy+3*k)
	p.StrokePath(&left, lw, ink)

	var right ui.Path
	right.MoveTo(cx+1*k+gap, cy-3*k)
	right.LineTo(cx+4*k+gap, cy-3*k)
	right.LineTo(cx+4*k+gap, cy+3*k)
	right.LineTo(cx+1*k+gap, cy+3*k)
	p.StrokePath(&right, lw, ink)

	if locked {
		var bridge ui.Path
		bridge.MoveTo(cx-2*k, cy)
		bridge.LineTo(cx+2*k, cy)
		p.StrokePath(&bridge, lw, ink)
	}
}
