package window

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/caelyreth/incipit/internal/app/export"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/weavonexport"
)

// exportPreviewLines is how many lines of a text sheet the preview shows.
const exportPreviewLines = 400

// exportMetrics are the export window's sizes at its UI size.
type exportMetrics struct {
	k, scale             float32
	pad, gap, row, inset float32
	radius, inner        float32
	icon, inline         float32
}

func newExportMetrics(c *ui.Context) exportMetrics {
	scale := components.UIFontSize(c)
	k := scale / theme.DefaultUIFontSize
	controls := theme.DefaultControls.Scaled(scale)
	return exportMetrics{
		k: k, scale: scale,
		pad: theme.Space24.DIPs(scale), gap: theme.Space12.DIPs(scale),
		row: controls.Height, inset: theme.Space12.DIPs(scale),
		radius: controls.PanelRadius, inner: controls.InnerRadius,
		icon: controls.RowIcon, inline: controls.InlineIcon,
	}
}

// exportView is the export window.
func (a *AppState) exportView(c *ui.Context) {
	job := a.exporting
	if job == nil || a.Shell == nil {
		return
	}
	semantic, changing := a.colors.At(a.Shell.Settings, c.Now())
	c.SetTheme(a.Shell.Settings.MyGoThemeFor(semantic))
	components.Menus(c, semantic, a.Shell.Settings.DrawnMenus)
	if changing {
		c.AnimationFrame()
	}
	a.exportKeys(c, job)
	m := newExportMetrics(c)
	ui.Column(c).WidthPercent(100).HeightPercent(100).Background(semantic.Surface.Background).
		Padding(m.pad, m.pad, m.pad, m.pad).Gap(theme.Space16.DIPs(m.scale)).Children(func() {
		a.exportHeader(c, semantic, m, job)
		ui.Row(c).Grow(1).MinHeight(0).Gap(m.gap).AlignItems(ui.Stretch).Children(func() {
			a.exportFiles(c, semantic, m, job)
			ui.Column(c).Grow(1).MinWidth(0).Gap(m.gap).Children(func() {
				a.exportFormatTabs(c, semantic, m, job)
				a.exportPreview(c, semantic, m, job)
				a.exportOptions(c, semantic, m, job)
			})
		})
		a.exportFoot(c, semantic, m, job)
	})
}

// exportKeys answers the window's keys: Escape cancels, Return exports,
// Cmd/Ctrl+1..7 select primary formats, and arrows move through the files.
func (a *AppState) exportKeys(c *ui.Context, job *exportJob) {
	if c.Shortcut(0, ui.KeyEscape) || (runtime.GOOS == "darwin" && c.Shortcut(ui.Cmd, ui.KeyPeriod)) {
		a.closeExport()
		return
	}
	if c.Shortcut(0, ui.KeyEnter) {
		a.runExport()
		return
	}
	mod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		mod = ui.Cmd
	}
	digitKeys := [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7}
	for i, key := range digitKeys {
		if i < len(primaryExportFormats) && c.Shortcut(mod, key) {
			a.setExportFormat(primaryExportFormats[i].Format)
			return
		}
	}
	if job.plan == nil || len(job.plan.Files) == 0 {
		return
	}
	step := 0
	if c.Shortcut(0, ui.KeyDown) {
		step = 1
	}
	if c.Shortcut(0, ui.KeyUp) {
		step = -1
	}
	if step == 0 {
		return
	}
	at := 0
	for i, f := range job.plan.Files {
		if f.Path == job.shown {
			at = i
		}
	}
	at = min(max(at+step, 0), len(job.plan.Files)-1)
	job.shown = job.plan.Files[at].Path
}

// exportHeader names what is exported: its icon, its name, and the format
// and what the export adds up to.
func (a *AppState) exportHeader(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	icon := components.IconFileText
	if job.group {
		icon = components.IconFolder
	}
	tile := 40 * m.k
	ui.Row(c).WidthPercent(100).MinWidth(0).Gap(m.gap).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(tile, tile).Shrink(0).Radius(10*m.k).Background(semantic.Accent.Hint).
			Border(1, semantic.Border.Variant).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, icon.SVG()).FontSize(20 * m.k).TextColor(semantic.Icon.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space02.DIPs(m.scale)).Children(func() {
			components.Headline(c, locales.ExportTitle(job.name), theme.HeadlineSmall, semantic.Text.Heading).
				SingleLine().Role(ui.RoleHeading)
			components.Label(c, a.exportSummary(job), theme.TextSmall, semantic.Text.Muted).
				SingleLine().FontFeatures("tnum")
		})
	})
}

// exportSummary says the export's format and what it adds up to, or that
// it is being read.
func (a *AppState) exportSummary(job *exportJob) string {
	active := a.activeExportFormat()
	format := locales.ExportMarkdown()
	if active != weavonexport.FormatMarkdown {
		format = formatInfoOf(active).Label()
	}
	parts := []string{format}
	if job.plan == nil {
		return strings.Join(append(parts, locales.ExportReading(job.sheets)), " · ")
	}
	sheets, pictures, groups, bytes := job.plan.Totals()
	parts = append(parts, locales.SheetsCount(sheets))
	if pictures > 0 {
		parts = append(parts, locales.PicturesCount(pictures))
	}
	if groups > 1 {
		parts = append(parts, locales.GroupsCount(groups-1))
	}
	return strings.Join(append(parts, components.Bytes(bytes)), " · ")
}

// exportFormatTabs renders the text-only format tab row at the top of the right pane:
// Markdown  PDF  HTML  DOCX  EPUB  LaTeX  Typst  [MoreFormat ×]  ·  More ▾
func (a *AppState) exportFormatTabs(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	active := a.activeExportFormat()
	ui.Column(c.Key("export-format-tabs")).WidthPercent(100).Shrink(0).Children(func() {
		ui.Row(c).WidthPercent(100).Height(36*m.k).AlignItems(ui.Center).Gap(4*m.k).Children(func() {
			for _, info := range primaryExportFormats {
				a.exportFormatTab(c, semantic, m, job, info, active == info.Format, false)
			}
			if a.exportMoreFormat != "" && !isPrimaryExportFormat(a.exportMoreFormat) {
				info := formatInfoOf(a.exportMoreFormat)
				a.exportFormatTab(c, semantic, m, job, info, active == info.Format, true)
			}
			ui.Text(c, "·").Font(theme.UIFontFamily).FontSize(13 * m.k).
				TextColor(semantic.Text.Muted).PaddingX(4 * m.k).Shrink(0)
			a.exportMoreMenu(c, semantic, m, job, active)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	})
}

func (a *AppState) exportFormatTab(
	c *ui.Context,
	semantic theme.Theme,
	m exportMetrics,
	job *exportJob,
	info exportFormatInfo,
	selected bool,
	dismissable bool,
) {
	label := info.Label()
	tab := ui.Column(c.Key("export-tab-" + string(info.Format))).Height(36 * m.k).Shrink(0).
		Justify(ui.SpaceBetween).AlignItems(ui.Stretch)
	tab.Children(func() {
		btn := ui.ButtonBase(c.Key("export-tab-btn-" + string(info.Format))).
			Label(label).Disabled(job.writing).Height(34 * m.k).
			PaddingX(8 * m.k).AlignItems(ui.Center).Gap(4 * m.k).
			Radius(m.inner).FocusRing(false).KeepFocus().Selected(selected)
		if !job.writing && btn.Hovered() {
			btn.Background(semantic.GhostElement.Hover)
		} else {
			btn.Background(ui.Transparent)
		}
		ink := semantic.Text.Muted
		weight := 400
		if selected {
			ink = semantic.Text.Heading
			weight = 500
		} else if !job.writing && btn.Hovered() {
			ink = semantic.Text.Default
		}
		btn.Children(func() {
			ui.Text(c, label).Font(theme.UIFontFamily).FontSize(13 * m.k).
				FontWeight(weight).TextColor(ink).SingleLine()
			if dismissable {
				dismiss := ui.ButtonBase(c.Key("export-tab-dismiss")).
					Label(locales.ExportDismissFormat()).Size(16*m.k, 16*m.k).
					Radius(4*m.k).AlignItems(ui.Center).Justify(ui.Center).KeepFocus()
				if dismiss.Hovered() {
					dismiss.Background(semantic.GhostElement.Hover)
				}
				dismiss.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(10 * m.k).TextColor(semantic.Text.Muted)
				})
				if dismiss.Clicked() {
					a.dismissMoreExportFormat()
				}
			}
		})
		if !job.writing && btn.Clicked() {
			a.setExportFormat(info.Format)
		}
		barColor := ui.Transparent
		if selected {
			barColor = semantic.Accent.Foreground
		}
		ui.Box(c).WidthPercent(100).Height(2 * m.k).Radius(1 * m.k).Background(barColor)
	})
}

func (a *AppState) exportMoreMenu(
	c *ui.Context,
	semantic theme.Theme,
	m exportMetrics,
	job *exportJob,
	active weavonexport.Format,
) {
	btn := ui.ButtonBase(c.Key("export-more")).Label(locales.ExportTabMore()).
		Disabled(job.writing).Height(32*m.k).PaddingX(8*m.k).Gap(4*m.k).
		Radius(m.inner).AlignItems(ui.Center).FocusRing(false).KeepFocus()
	ink := semantic.Text.Muted
	if !job.writing && btn.Hovered() {
		btn.Background(semantic.Element.Hover)
		ink = semantic.Text.Default
	}
	btn.Children(func() {
		ui.Text(c, locales.ExportTabMore()).Font(theme.UIFontFamily).FontSize(13 * m.k).
			TextColor(ink).SingleLine()
		ui.Icon(c, components.IconChevronDown.SVG()).FontSize(12 * m.k).TextColor(ink)
	})
	btn.Menu(func(menu *ui.Menu) {
		for gi, group := range moreExportGroups {
			if gi > 0 {
				menu.Separator()
			}
			menu.Item(group.Label()).Disabled(true)
			for _, info := range group.Formats {
				if menu.Item(info.Label()).Checked(active == info.Format).Chosen() {
					a.setExportFormat(info.Format)
				}
			}
		}
	})
}

// panel is a bordered surface holding a part of the window.
func panel(c *ui.Context, semantic theme.Theme, m exportMetrics, key string) ui.Element {
	return ui.Column(c.Key(key)).MinWidth(0).MinHeight(0).Radius(m.radius).
		Border(1, semantic.Border.Variant).Background(semantic.Surface.Page).Clip()
}

// panelHead is a panel's heading row, what follows it under a line.
func panelHead(c *ui.Context, semantic theme.Theme, m exportMetrics, children func()) {
	ui.Row(c).WidthPercent(100).MinHeight(40 * m.k).Shrink(0).Gap(theme.Space08.DIPs(m.scale)).
		PaddingX(m.inset).AlignItems(ui.Center).Children(children)
	components.HorizontalDivider(c, semantic, components.VariantDivider)
}

// exportFiles lists what will be written, under the folder it goes into.
func (a *AppState) exportFiles(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	panel(c, semantic, m, "export-files").Width(320 * m.k).Shrink(0).Children(func() {
		panelHead(c, semantic, m, func() {
			components.Label(c, locales.ExportFiles(), theme.TextSmall, semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()
			a.exportPlace(c, semantic, m, job)
		})
		ui.Scroll(c.Key("export-tree")).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
			ui.Column(c).WidthPercent(100).Padding(theme.Space06.DIPs(m.scale), theme.Space06.DIPs(m.scale),
				theme.Space06.DIPs(m.scale), theme.Space06.DIPs(m.scale)).Children(func() {
				a.exportTree(c, semantic, m, job)
			})
		})
	})
}

func (a *AppState) exportPlace(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	button := ui.ButtonBase(c.Key("export-place")).Label(locales.ExportPlace()).Disabled(job.writing).
		Height(theme.DefaultControls.Scaled(m.scale).InlineHeight).PaddingStart(theme.Space08.DIPs(m.scale)).PaddingEnd(theme.Space06.DIPs(m.scale)).Gap(theme.Space06.DIPs(m.scale)).Radius(m.inner).
		AlignItems(ui.Center).FocusRing(true).Shrink(1).MinWidth(0)
	if job.writing {
		button.Opacity(components.DisabledOpacity)
	} else if button.Hovered() {
		button.Background(semantic.Element.Hover)
	}
	button.Children(func() {
		ui.Icon(c, components.IconFolder.SVG()).FontSize(m.inline).TextColor(semantic.Icon.Muted).Shrink(0)
		components.CenteredLabel(c, filepath.Base(job.dir), theme.RowNote, semantic.Text.Default).MinWidth(0).Shrink(1)
		ui.Icon(c, components.IconChevronDown.SVG()).FontSize(12 * m.k).TextColor(semantic.Icon.Muted).Shrink(0)
	})
	components.Hint(c, semantic, button, shownPath(job.dir), "", components.HintBelow)
	button.Menu(func(menu *ui.Menu) {
		for _, dir := range a.exportPlaces() {
			if menu.Item(filepath.Base(dir)).Subtitle(shownPath(dir)).Checked(containsPath([]string{job.dir}, dir)).Chosen() {
				a.exportInto(dir)
			}
		}
		menu.Separator()
		if menu.Item(locales.ChooseFolderEllipsis()).Chosen() {
			a.chooseExportDir()
		}
	})
}

func (a *AppState) exportTree(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	indent := theme.Space16.DIPs(m.scale)
	ui.Row(c).WidthPercent(100).Height(m.row).PaddingX(theme.Space08.DIPs(m.scale)).Gap(theme.Space08.DIPs(m.scale)).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, components.IconFolder.SVG()).FontSize(m.icon).TextColor(semantic.Icon.Muted).Shrink(0)
		components.CenteredLabel(c, shownPath(job.dir), theme.RowNote, semantic.Text.Muted).
			TruncateMiddle().MinWidth(0).Grow(1)
	})
	switch {
	case job.planErr != nil && job.plan == nil:
		exportFailure(c, semantic, m, job.planErr)
		return
	case job.plan == nil:
		ui.Row(c).PaddingStart(theme.Space08.DIPs(m.scale) + indent).Height(m.row).Gap(theme.Space08.DIPs(m.scale)).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).Size(14*m.k, 14*m.k)
			components.CenteredLabel(c, locales.ExportReading(job.sheets), theme.RowNote, semantic.Text.Muted)
		})
		return
	}
	for _, f := range job.plan.Files {
		a.exportRow(c, semantic, m, job, f, theme.Space08.DIPs(m.scale)+indent*float32(f.Depth+1))
	}
}

func (a *AppState) exportRow(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob, f export.File, lead float32) {
	chosen := f.Path == job.shown
	row := ui.ButtonBase(c.Key("file:" + f.Path)).Label(f.Name()).WidthPercent(100).Height(m.row).
		PaddingStart(lead).PaddingEnd(theme.Space08.DIPs(m.scale)).Gap(theme.Space08.DIPs(m.scale)).AlignItems(ui.Center).Radius(m.inner).
		FocusRing(false).KeepFocus().Selected(chosen)
	switch {
	case chosen:
		row.Background(semantic.Surface.Chosen)
	case row.Hovered():
		row.Background(semantic.Element.Hover)
	}
	row.Children(func() {
		ui.Icon(c, fileIcon(f).SVG()).FontSize(m.icon).TextColor(fileInk(semantic, f)).Shrink(0)
		components.CenteredLabel(c, f.Name(), theme.RowTitle, semantic.Text.Default).
			TruncateMiddle().MinWidth(0).Grow(1)
		if f.Wanted != "" {
			badge := components.BadgeFrame(ui.Row(c), m.scale).Background(semantic.Status.Warning.Background).Children(func() {
				components.CenteredLabel(c, locales.ExportRenamed(), theme.TextXSmall, semantic.Status.Warning.Foreground)
			})
			components.Hint(c, semantic, badge, locales.ExportRenamedHint(f.Wanted), "", components.HintAbove)
		}
		components.CenteredLabel(c, fileMeasure(*job.plan, f), theme.RowMeta, semantic.Text.Muted).
			Shrink(0).FontFeatures("tnum")
	})
	if row.Clicked() {
		job.shown = f.Path
	}
}

func fileIcon(f export.File) components.IconName {
	switch f.Kind {
	case export.KindFolder:
		return components.IconFolder
	case export.KindPicture:
		return components.IconImage
	}
	return components.IconFileText
}

func fileInk(semantic theme.Theme, f export.File) ui.Color {
	if f.Kind == export.KindSheet {
		return semantic.Icon.Accent
	}
	return semantic.Icon.Muted
}

func fileMeasure(p export.Plan, f export.File) string {
	if f.Kind != export.KindFolder {
		return components.Bytes(p.Size(f))
	}
	n := f.Sheets + f.Pictures + f.Folders
	return components.Thousands(n)
}

// exportPreview shows the file chosen in the list as it will be written,
// including inline conversion error banners and stale dimming while planning.
func (a *AppState) exportPreview(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	panel(c, semantic, m, "export-preview").Grow(1).MinHeight(230 * m.k).WidthPercent(100).Children(func() {
		if job.planning {
			ui.Box(c).WidthPercent(100).Height(2 * m.k).Shrink(0).Background(semantic.Accent.Foreground)
		}
		if job.planErr != nil {
			exportErrorBanner(c, semantic, m, job.planErr)
		}
		f, ok := shownFile(job)
		if !ok {
			ui.Box(c).Grow(1)
			return
		}
		plan := *job.plan
		body := ui.Column(c).Grow(1).MinHeight(0).WidthPercent(100)
		if job.planning {
			body.Opacity(0.6)
		}
		body.Children(func() {
			panelHead(c, semantic, m, func() {
				ui.Icon(c, fileIcon(f).SVG()).FontSize(m.icon).TextColor(fileInk(semantic, f)).Shrink(0)
				components.CenteredLabel(c, f.Path, theme.RowTitle, semantic.Text.Default).
					TruncateStart().MinWidth(0).Grow(1)
				components.CenteredLabel(c, fileMeasure(plan, f), theme.RowMeta, semantic.Text.Muted).
					Shrink(0).FontFeatures("tnum")
			})
			switch f.Kind {
			case export.KindSheet:
				if f.Typeset != nil || f.Binary {
					previewBinary(c, semantic, m, plan, f, a.activeExportFormat())
					break
				}
				previewText(c, semantic, m, plan, f)
			case export.KindPicture:
				previewPicture(c, semantic, m, job, plan, f)
			default:
				previewFolder(c, semantic, m, f)
			}
		})
	})
}

func exportErrorBanner(c *ui.Context, semantic theme.Theme, m exportMetrics, err error) {
	ui.Row(c.Key("export-error-banner")).WidthPercent(100).Shrink(0).
		Background(semantic.Status.Danger.Foreground.Alpha(0.12)).
		Padding(theme.Space08.DIPs(m.scale), m.inset, theme.Space08.DIPs(m.scale), m.inset).
		Gap(theme.Space08.DIPs(m.scale)).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, components.IconError.SVG()).FontSize(m.inline).TextColor(semantic.Status.Danger.Foreground).Shrink(0)
		components.Label(c, describeNotice(err), theme.TextSmall, semantic.Status.Danger.Foreground).
			Grow(1).MinWidth(0).MaxLines(2)
		components.Button{
			Key:   "export-copy-error",
			Label: locales.ExportCopyError(),
			Style: components.SubtleButton,
			Size:  components.CompactButton,
			Action: func() {
				mygo.Clipboard.WriteText(err.Error())
			},
		}.View(c, semantic).Shrink(0)
	})
	components.HorizontalDivider(c, semantic, components.VariantDivider)
}

func shownFile(job *exportJob) (export.File, bool) {
	if job.plan == nil {
		return export.File{}, false
	}
	for _, f := range job.plan.Files {
		if f.Path == job.shown {
			return f, true
		}
	}
	return export.File{}, false
}

// previewText shows a text format file line by line as it will be written.
func previewText(c *ui.Context, semantic theme.Theme, m exportMetrics, plan export.Plan, f export.File) {
	text := strings.TrimSuffix(plan.Text(f), "\n")
	if text == "" {
		ui.Box(c).Grow(1).WidthPercent(100).MinWidth(0).PaddingX(m.inset).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			components.Label(c, locales.ExportEmptyFile(), theme.TextSmall, semantic.Text.Muted).MinWidth(0)
		})
		return
	}
	lines := strings.Split(text, "\n")
	front := 0
	if f.Converted == nil && plan.FrontMatter && f.Front != "" {
		front = strings.Count(f.Front, "\n")
	}
	more := max(len(lines)-exportPreviewLines, 0)
	lines = lines[:len(lines)-more]
	size := theme.RowNote.Size(m.scale)
	lineH := size * 1.55
	gutter := float32(len(strconv.Itoa(len(lines))))*size*0.62 + 4*m.k
	ui.Scroll(c.Key("preview:" + f.Path)).Grow(1).MinHeight(0).WidthPercent(100).Children(func() {
		ui.Column(c).WidthPercent(100).Padding(theme.Space08.DIPs(m.scale), m.inset, theme.Space08.DIPs(m.scale), m.inset).Children(func() {
			for i, line := range lines {
				ink := semantic.Text.Default
				if i < front {
					ink = semantic.Accent.Foreground
				}
				ui.Row(c).WidthPercent(100).Gap(m.inset).AlignItems(ui.Start).Children(func() {
					ui.Text(c, strconv.Itoa(i+1)).Font(theme.MonoFontFamily).FontSize(size * 0.9).
						FixedLineHeight(lineH).TextColor(semantic.Text.Muted).Width(gutter).Shrink(0).
						TextAlign(ui.End).FontFeatures("tnum").IgnoreInput(true)
					ui.Text(c, line).Font(theme.MonoFontFamily).FontSize(size).FixedLineHeight(lineH).
						TextColor(ink).Grow(1).MinWidth(0)
				})
			}
			if more > 0 {
				ui.Row(c).Padding(4*m.k, 0, 0, gutter+m.inset).Children(func() {
					components.Label(c, locales.ExportMoreLines(more), theme.RowNote, semantic.Text.Muted)
				})
			}
		})
	})
}

func previewPicture(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob, plan export.Plan, f export.File) {
	bitmap, state := job.pictures.Picture(f.Media, c.Now())
	ui.Column(c).Grow(1).MinHeight(0).Padding(m.inset, m.inset, m.inset, m.inset).Gap(m.gap).Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).WidthPercent(100).Radius(8 * m.k).Background(semantic.Surface.Inset).
			AlignItems(ui.Center).Justify(ui.Center).Clip().Children(func() {
			switch {
			case bitmap != nil:
				ui.Image(c, bitmap).WidthPercent(100).HeightPercent(100).Fit(ui.Contain)
			case state == page.PictureMissing:
				ui.Icon(c, components.IconImageOff.SVG()).FontSize(28 * m.k).TextColor(semantic.Text.Muted)
			default:
				ui.Spinner(c).Size(16*m.k, 16*m.k)
			}
		})
		note := locales.ExportPictureNote(components.Thousands(f.Picture.Width), components.Thousands(f.Picture.Height),
			components.Bytes(plan.Size(f)))
		components.Label(c, note, theme.TextSmall, semantic.Text.Muted).FontFeatures("tnum").Shrink(0)
	})
}

// previewBinary renders a clean typographic preview card for binary formats
// (PDF, DOCX, EPUB, ODT, RTF, PPTX) with format badge, page count, byte size,
// and subtle Weavon engine caption.
func previewBinary(c *ui.Context, semantic theme.Theme, m exportMetrics, plan export.Plan, f export.File, active weavonexport.Format) {
	formatLabel := formatInfoOf(active).Label()
	ui.Column(c).Grow(1).WidthPercent(100).MinWidth(0).Padding(10*m.k, m.inset, 10*m.k, m.inset).
		AlignItems(ui.Center).Justify(ui.Center).Gap(m.gap).Children(func() {
		ui.Column(c).Width(280*m.k).MaxWidthPercent(100).Radius(10*m.k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
			Padding(16*m.k, 20*m.k, 16*m.k, 20*m.k).AlignItems(ui.Center).Gap(7*m.k).Children(func() {
			ui.Icon(c, components.IconFileText.SVG()).FontSize(28 * m.k).TextColor(semantic.Icon.Accent).Shrink(0)
			components.BadgeFrame(ui.Row(c), m.scale).Background(semantic.Accent.Hint).
				Border(1, semantic.Accent.Foreground.Alpha(0.35)).Children(func() {
				components.CenteredLabel(c, locales.ExportBinaryDocument(formatLabel), theme.TextXSmall, semantic.Accent.Foreground)
			})
			components.Label(c, f.Name(), theme.RowTitle, semantic.Text.Heading).
				MaxWidthPercent(100).MinWidth(0).SingleLine()
			var stats []string
			if f.Pages > 0 {
				stats = append(stats, locales.PagesCount(f.Pages))
			}
			stats = append(stats, components.Bytes(plan.Size(f)))
			components.Label(c, strings.Join(stats, " · "), theme.RowNote, semantic.Text.Muted).
				MaxWidthPercent(100).MinWidth(0).FontFeatures("tnum")
			if f.EngineLabel != "" {
				components.Label(c, f.EngineLabel, theme.TextXSmall, semantic.Text.Muted).
					MaxWidthPercent(100).MinWidth(0)
			}
		})
	})
}

func previewFolder(c *ui.Context, semantic theme.Theme, m exportMetrics, f export.File) {
	var parts []string
	if f.Sheets > 0 {
		parts = append(parts, locales.SheetsCount(f.Sheets))
	}
	if f.Pictures > 0 {
		parts = append(parts, locales.PicturesCount(f.Pictures))
	}
	if f.Folders > 0 {
		parts = append(parts, locales.GroupsCount(f.Folders))
	}
	ui.Column(c).Grow(1).WidthPercent(100).MinWidth(0).PaddingX(m.inset).AlignItems(ui.Center).Justify(ui.Center).Gap(m.gap).Children(func() {
		ui.Icon(c, components.IconFolder.SVG()).FontSize(36 * m.k).TextColor(semantic.Icon.Muted).Shrink(0)
		components.Label(c, f.Name(), theme.RowTitle, semantic.Text.Default).MaxWidthPercent(100).MinWidth(0)
		components.Label(c, strings.Join(parts, " · "), theme.RowNote, semantic.Text.Muted).
			MaxWidthPercent(100).MinWidth(0).FontFeatures("tnum")
	})
}

func exportOptionRow(c *ui.Context, semantic theme.Theme, m exportMetrics, label, desc string, indent float32, last bool, control func()) {
	inset := theme.Space12.DIPs(m.scale)
	lead := inset + indent
	ui.Column(c).Shrink(0).WidthPercent(100).MinWidth(0).Children(func() {
		ui.Row(c).WidthPercent(100).MinWidth(0).
			MinHeight(38*m.k).
			AlignItems(ui.Center).Wrap().Justify(ui.SpaceBetween).
			Gap(theme.Space12.DIPs(m.scale)).
			Padding(theme.Space08.DIPs(m.scale), inset, theme.Space08.DIPs(m.scale), lead).
			Children(func() {
				ui.Column(c).Grow(1).MinWidth(160*m.k).MaxWidthPercent(100).Gap(1*m.k).Children(func() {
					components.Label(c, label, theme.TextSmall, semantic.Text.Default).FontWeight(500).MinWidth(0)
					if desc != "" {
						components.Label(c, desc, theme.TextXSmall, semantic.Text.Muted).WidthPercent(100).MinWidth(0)
					}
				})
				if control != nil {
					ui.Box(c).MinWidth(0).MaxWidthPercent(100).Children(control)
				}
			})
		if !last {
			ui.Row(c).WidthPercent(100).PaddingStart(lead).Children(func() {
				components.HorizontalDivider(c, semantic, components.VariantDivider)
			})
		}
	})
}

// exportOptions renders context-sensitive option rows for the active format.
func (a *AppState) exportOptions(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	format := a.activeExportFormat()
	opts := a.exportOptionsFor(format)

	components.SettingGroup{Key: "export-options", Label: locales.ExportOptions(), Children: func() {
		ui.Scroll(c.Key("export-options-scroll")).WidthPercent(100).MaxHeight(204 * m.k).Children(func() {
			ui.Column(c).WidthPercent(100).MinWidth(0).Children(func() {
				switch format {
				case weavonexport.FormatMarkdown:
					exportOptionRow(c, semantic, m, locales.ExportFrontMatter(), locales.ExportFrontMatterNote(), 0, true, func() {
						components.Switch{
							Key: "front-matter", Label: locales.ExportFrontMatter(),
							Selected: a.exportFrontMatter, Disabled: job.writing,
							Animate: true, Action: a.setExportFrontMatter,
						}.View(c, semantic)
					})

				case weavonexport.FormatPDF:
					engine := a.effectivePDFEngine()
					weavonAvail := weavonexport.Available()
					engineDesc := locales.ExportPdfEnginePaperNote()
					if engine == pdfEngineWeavon {
						engineDesc = locales.ExportPdfEngineWeavonNote()
					}
					isWeavon := engine == pdfEngineWeavon
					exportOptionRow(c, semantic, m, locales.ExportPdfEngine(), engineDesc, 0, !isWeavon, func() {
						segOpts := []components.SegmentOption{
							{Key: "paper", Label: locales.ExportPdfEnginePaper(), Selected: !isWeavon,
								Action: func() { a.setExportPDFEngine(pdfEnginePaper) }},
						}
						if weavonAvail {
							segOpts = append(segOpts, components.SegmentOption{
								Key: "weavon", Label: locales.ExportPdfEngineWeavon(), Selected: isWeavon,
								Action: func() { a.setExportPDFEngine(pdfEngineWeavon) },
							})
						}
						components.Segmented{Key: "pdf-engine", Label: locales.ExportPdfEngine(), Animate: true, Options: segOpts}.View(c, semantic)
					})
					if isWeavon {
						a.exportPageSizeRow(c, semantic, m, format, opts, job.writing, false)
						a.exportTOCRows(c, semantic, m, format, opts, job.writing, false, false)
						a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)
					}

				case weavonexport.FormatHTML:
					exportOptionRow(c, semantic, m, locales.ExportStandalone(), locales.ExportStandaloneNote(), 0, false, func() {
						components.Switch{
							Key: "html-standalone", Label: locales.ExportStandalone(),
							Selected: opts.Standalone, Disabled: job.writing, Animate: true,
							Action: func(on bool) {
								a.updateExportOptions(format, func(o *exportFormatOptions) { o.Standalone = on })
							},
						}.View(c, semantic)
					})
					if opts.Standalone {
						exportOptionRow(c, semantic, m, locales.ExportSelfContained(), locales.ExportSelfContainedNote(), 16*m.k, false, func() {
							components.Switch{
								Key: "html-self-contained", Label: locales.ExportSelfContained(),
								Selected: opts.SelfContained, Disabled: job.writing, Animate: true,
								Action: func(on bool) {
									a.updateExportOptions(format, func(o *exportFormatOptions) { o.SelfContained = on })
								},
							}.View(c, semantic)
						})
					}
					a.exportTOCRows(c, semantic, m, format, opts, job.writing, false, false)
					a.exportMathRow(c, semantic, m, format, opts, job.writing, false)
					a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)

				case weavonexport.FormatDOCX:
					a.exportPageSizeRow(c, semantic, m, format, opts, job.writing, false)
					a.exportTOCRows(c, semantic, m, format, opts, job.writing, false, false)
					a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)

				case weavonexport.FormatEPUB:
					a.exportTOCRows(c, semantic, m, format, opts, job.writing, true, false)
					a.exportMathRow(c, semantic, m, format, opts, job.writing, false)
					a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)

				case weavonexport.FormatLaTeX, weavonexport.FormatTypst:
					exportOptionRow(c, semantic, m, locales.ExportStandalone(), locales.ExportStandaloneNote(), 0, false, func() {
						components.Switch{
							Key: "doc-standalone", Label: locales.ExportStandalone(),
							Selected: opts.Standalone, Disabled: job.writing, Animate: true,
							Action: func(on bool) {
								a.updateExportOptions(format, func(o *exportFormatOptions) { o.Standalone = on })
							},
						}.View(c, semantic)
					})
					a.exportPageSizeRow(c, semantic, m, format, opts, job.writing, false)
					a.exportTOCRows(c, semantic, m, format, opts, job.writing, false, false)
					a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)

				default:
					if format == weavonexport.FormatODT || format == weavonexport.FormatRTF {
						a.exportPageSizeRow(c, semantic, m, format, opts, job.writing, false)
					}
					if format != weavonexport.FormatJSON && format != weavonexport.FormatPPTX {
						a.exportTOCRows(c, semantic, m, format, opts, job.writing, false, false)
					}
					a.exportMetadataRow(c, semantic, m, format, opts, job.writing, true)
				}
			})
		})
	}}.View(c, semantic).Shrink(0)
}

func (a *AppState) exportPageSizeRow(c *ui.Context, semantic theme.Theme, m exportMetrics, format weavonexport.Format, opts exportFormatOptions, disabled, last bool) {
	exportOptionRow(c, semantic, m, locales.ExportPageSize(), locales.ExportPageSizeNote(), 0, last, func() {
		components.Segmented{
			Key: "page-size", Label: locales.ExportPageSize(), Animate: true,
			Options: []components.SegmentOption{
				{Key: "a4", Label: locales.ExportPageSizeA4(), Selected: opts.PageSize == "a4",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.PageSize = "a4" })
						}
					}},
				{Key: "letter", Label: locales.ExportPageSizeLetter(), Selected: opts.PageSize == "letter",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.PageSize = "letter" })
						}
					}},
				{Key: "a5", Label: locales.ExportPageSizeA5(), Selected: opts.PageSize == "a5",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.PageSize = "a5" })
						}
					}},
			},
		}.View(c, semantic)
	})
}

func (a *AppState) exportTOCRows(c *ui.Context, semantic theme.Theme, m exportMetrics, format weavonexport.Format, opts exportFormatOptions, disabled, depthOnly, last bool) {
	if !depthOnly {
		exportOptionRow(c, semantic, m, locales.ExportToc(), locales.ExportTocNote(), 0, last && !opts.TOC, func() {
			components.Switch{
				Key: "export-toc", Label: locales.ExportToc(),
				Selected: opts.TOC, Disabled: disabled, Animate: true,
				Action: func(on bool) {
					a.updateExportOptions(format, func(o *exportFormatOptions) { o.TOC = on })
				},
			}.View(c, semantic)
		})
	}
	if depthOnly || opts.TOC {
		indent := float32(0)
		if !depthOnly {
			indent = 16 * m.k
		}
		exportOptionRow(c, semantic, m, locales.ExportTocDepth(), locales.ExportTocDepthNote(), indent, last, func() {
			ui.Row(c).Height(30*m.k).Radius(m.inner).Background(semantic.Surface.Inset).
				Border(1, semantic.Border.Variant).AlignItems(ui.Center).Clip().Children(func() {
				dec := ui.ButtonBase(c.Key("toc-depth-dec")).Label(locales.Decrease(locales.ExportTocDepth())).
					Size(26*m.k, 28*m.k).AlignItems(ui.Center).Justify(ui.Center).
					Disabled(disabled || opts.TOCDepth <= 1).KeepFocus()
				dec.Children(func() {
					ui.Text(c, "−").Font(theme.UIFontFamily).FontSize(13 * m.k).TextColor(semantic.Text.Muted)
				})
				if dec.Clicked() {
					a.updateExportOptions(format, func(o *exportFormatOptions) { o.TOCDepth = max(1, o.TOCDepth-1) })
				}
				ui.Text(c, strconv.Itoa(opts.TOCDepth)).Font(theme.UIFontFamily).FontSize(13 * m.k).
					TextColor(semantic.Text.Default).Width(28 * m.k).TextAlign(ui.Center).FontFeatures("tnum")
				inc := ui.ButtonBase(c.Key("toc-depth-inc")).Label(locales.Increase(locales.ExportTocDepth())).
					Size(26*m.k, 28*m.k).AlignItems(ui.Center).Justify(ui.Center).
					Disabled(disabled || opts.TOCDepth >= 6).KeepFocus()
				inc.Children(func() {
					ui.Text(c, "+").Font(theme.UIFontFamily).FontSize(13 * m.k).TextColor(semantic.Text.Muted)
				})
				if inc.Clicked() {
					a.updateExportOptions(format, func(o *exportFormatOptions) { o.TOCDepth = min(6, o.TOCDepth+1) })
				}
			})
		})
	}
}

func (a *AppState) exportMathRow(c *ui.Context, semantic theme.Theme, m exportMetrics, format weavonexport.Format, opts exportFormatOptions, disabled, last bool) {
	exportOptionRow(c, semantic, m, locales.ExportMath(), locales.ExportMathNote(), 0, last, func() {
		components.Segmented{
			Key: "export-math", Label: locales.ExportMath(), Animate: true,
			Options: []components.SegmentOption{
				{Key: "mathml", Label: locales.ExportMathMathML(), Selected: opts.MathMethod == "mathml",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.MathMethod = "mathml" })
						}
					}},
				{Key: "katex", Label: locales.ExportMathKaTeX(), Selected: opts.MathMethod == "katex",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.MathMethod = "katex" })
						}
					}},
				{Key: "svg", Label: locales.ExportMathSVG(), Selected: opts.MathMethod == "svg",
					Action: func() {
						if !disabled {
							a.updateExportOptions(format, func(o *exportFormatOptions) { o.MathMethod = "svg" })
						}
					}},
			},
		}.View(c, semantic)
	})
}

func (a *AppState) exportMetadataRow(c *ui.Context, semantic theme.Theme, m exportMetrics, format weavonexport.Format, opts exportFormatOptions, disabled, last bool) {
	exportOptionRow(c, semantic, m, locales.ExportMetadata(), locales.ExportMetadataNote(), 0, last, func() {
		components.Switch{
			Key: "export-metadata", Label: locales.ExportMetadata(),
			Selected: opts.FrontMatter, Disabled: disabled, Animate: true,
			Action: func(on bool) {
				a.updateExportOptions(format, func(o *exportFormatOptions) { o.FrontMatter = on })
			},
		}.View(c, semantic)
	})
}

// exportFoot says where the export goes, how far writing has come or why
// it stopped, beside Cancel and Export <Format>.
func (a *AppState) exportFoot(c *ui.Context, semantic theme.Theme, m exportMetrics, job *exportJob) {
	formatLabel := formatInfoOf(a.activeExportFormat()).Label()
	ui.Row(c).WidthPercent(100).Gap(m.gap).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space08.DIPs(m.scale)).AlignItems(ui.Center).Children(func() {
			switch {
			case job.writing && job.plan != nil:
				total := len(job.plan.Files)
				ui.Progress(c, float64(job.written)/float64(max(total, 1))).Width(140 * m.k).Shrink(0)
				components.Label(c, locales.ExportWriting(components.Thousands(job.written), components.Thousands(total)), theme.TextSmall, semantic.Text.Muted).
					SingleLine().FontFeatures("tnum")
			case job.writeErr != nil:
				exportFailure(c, semantic, m, job.writeErr)
			case job.plan != nil && job.planErr == nil:
				components.Label(c, locales.ExportInto(len(job.plan.Files), shownPath(job.dir)), theme.TextSmall,
					semantic.Text.Muted).SingleLine().TruncateMiddle().MinWidth(0).FontFeatures("tnum")
			}
		})
		components.Button{Key: "cancel", Label: locales.Cancel(), Style: components.SubtleButton,
			Size: components.MediumButton, Disabled: job.writing, Action: a.closeExport}.View(c, semantic)
		components.Button{Key: "export", Label: locales.ExportActionFormat(formatLabel), Style: components.PrimaryButton,
			Size: components.MediumButton, Disabled: job.writing || job.planning || job.plan == nil || job.planErr != nil,
			Action: a.runExport}.View(c, semantic)
	})
}

func exportFailure(c *ui.Context, semantic theme.Theme, m exportMetrics, err error) {
	ui.Row(c).WidthPercent(100).MinWidth(0).Gap(theme.Space06.DIPs(m.scale)).AlignItems(ui.Center).PaddingX(theme.Space08.DIPs(m.scale)).Children(func() {
		ui.Icon(c, components.IconError.SVG()).FontSize(m.inline).TextColor(semantic.Status.Danger.Foreground).Shrink(0)
		components.Label(c, describeNotice(err), theme.TextSmall, semantic.Status.Danger.Foreground).Grow(1).MinWidth(0).MaxLines(2)
	})
}
