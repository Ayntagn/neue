package shell

import (
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
)

// A sheet's information is all that is known of it, shown over the window
// and read only: when it was made, last changed and last viewed, each with
// its date and how long ago that is, and what its text adds up to. It is
// asked for from a sheet's menus, by its command, or by pressing the
// counts at the desk's foot, and goes with Escape, a press outside it or
// its command again.

// SheetInfo is all that is known of a sheet.
type SheetInfo struct {
	SheetItem
	// Place is where it is filed, as it is told.
	Place string
	// Viewed is when it was last viewed, before now where it is in front;
	// zero where that is not known.
	Viewed time.Time
	// Characters and CJK count its text's, as Words its words.
	Characters, CJK int
	// Vault & disk note metadata (empty/zero for native SQLite sheets).
	VaultName     string
	PropertyCount int
	BacklinkCount int
	LocalGraph    GraphData
}

// infoState is the information shown, read once as it is asked for: what
// it tells does not change under it.
type infoState struct {
	open       bool
	sheet      SheetInfo
	localCache localGraphCache
}

// InfoSubject is the sheet whose information is asked for: the one in
// front on the desk, else the one sheet that is the verbs' subject, in the
// trash or out of it.
func (s *State) InfoSubject() (string, bool) {
	if s == nil || s.Library == nil {
		return "", false
	}
	if s.OnDesk() {
		return s.ActivePage, s.ActivePage != ""
	}
	subject := s.subject()
	if !s.libraryShown() || len(subject) != 1 {
		return "", false
	}
	return strings.CutPrefix(subject[0], "sheet:")
}

// InfoShown reports whether a sheet's information is shown.
func (s *State) InfoShown() bool { return s != nil && s.info.open }

// ShowInfo shows the information of the sheet id.
func (s *State) ShowInfo(id string) {
	if s.Library == nil {
		return
	}
	if sheet, ok := s.Library.SheetInfo(id); ok {
		s.info = infoState{open: true, sheet: sheet}
	}
}

// ToggleInfo shows the information of the sheet asked for, or puts away
// what is shown.
func (s *State) ToggleInfo() {
	if s.InfoShown() {
		s.info.open = false
		return
	}
	if id, ok := s.InfoSubject(); ok {
		s.ShowInfo(id)
	}
}

// infoWidth is how wide a sheet's information is, and infoLabel the room
// its rows' names take, at the reference type size.
const (
	infoWidth = 440
	infoLabel = 96
)

func (s *State) infoView(c *ui.Context, semantic theme.Theme, animate bool) {
	sheet := s.info.sheet
	ui.DialogBase(c.Key("sheet-info-dialog"), &s.info.open, func(backdrop, panel ui.Element) {
		scale := s.Settings.UIFontSize
		k := scale / theme.DefaultUIFontSize
		pad := theme.Space20.DIPs(scale)
		backdrop.Background(semantic.Surface.Background.Alpha(0.6)).Padding(pad)
		components.ElevatedSurface(panel, semantic, scale, components.PanelElevation)
		panel.Width(infoWidth * k).MaxWidthPercent(100).Padding(pad).Gap(theme.Space16.DIPs(scale)).
			Column().Label(locales.CommandSheetInfo())
		if animate {
			backdrop.Transition(ui.ElementTransition{Duration: components.MotionQuick,
				Enter: &ui.Motion{Opacity: 0}, Exit: &ui.Motion{Opacity: 0}})
		}
		ui.Column(c).WidthPercent(100).MinWidth(0).Gap(theme.Space02.DIPs(scale)).Children(func() {
			components.Headline(c, sheet.Title, theme.HeadlineSmall, semantic.Text.Heading).
				SingleLine().MinWidth(0).Role(ui.RoleHeading)
			components.Label(c, sheet.Place, theme.TextSmall, semantic.Text.Muted).SingleLine().MinWidth(0)
		})
		now := c.Now()
		s.infoRows(c, func() {
			s.infoTime(c, semantic, locales.InfoCreated(), sheet.Created, now)
			s.infoTime(c, semantic, locales.InfoEdited(), sheet.Updated, now)
			s.infoTime(c, semantic, locales.InfoViewed(), sheet.Viewed, now)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
		s.infoRows(c, func() {
			s.infoRow(c, semantic, locales.InfoWords(), thousands(sheet.Words), "")
			s.infoRow(c, semantic, locales.InfoCharacters(), thousands(sheet.Characters), "")
			if sheet.CJK > 0 {
				s.infoRow(c, semantic, locales.InfoCJK(), thousands(sheet.CJK), "")
			}
			if all := sheet.Tasks.All(); all > 0 {
				s.infoRow(c, semantic, locales.InfoTasks(), locales.TasksDone(thousands(sheet.Tasks.Done), thousands(all)), "")
			}
			if len(sheet.Tags) > 0 {
				s.infoTagsRow(c, semantic, sheet.Tags)
			}
			if sheet.DiskPath != "" {
				if sheet.VaultName != "" {
					s.infoRow(c, semantic, locales.InfoVault(), sheet.VaultName, "")
				}
				s.infoRow(c, semantic, locales.InfoFile(), sheet.DiskPath, "")
				if sheet.PropertyCount > 0 {
					s.infoRow(c, semantic, locales.InfoProperties(), thousands(sheet.PropertyCount), "")
				}
				if sheet.BacklinkCount > 0 {
					s.infoRow(c, semantic, locales.Backlinks(), thousands(sheet.BacklinkCount), "")
				}
			}
		})
		if len(sheet.LocalGraph.Nodes) > 0 {
			components.HorizontalDivider(c, semantic, components.VariantDivider)
			ui.Row(c).Key("info-graph-row").WidthPercent(100).Justify(ui.Center).Children(func() {
				s.localGraphView(c, semantic, sheet.LocalGraph, k)
			})
		}
	})
}

// infoRows stacks rows of a sheet's information.
func (s *State) infoRows(c *ui.Context, rows func()) {
	ui.Column(c).WidthPercent(100).MinWidth(0).Gap(theme.Space08.DIPs(s.Settings.UIFontSize)).Children(rows)
}

// infoRow is one thing known of a sheet: its name, what it is, and a note
// on it at the row's end.
func (s *State) infoRow(c *ui.Context, semantic theme.Theme, name, value, note string) {
	scale := s.Settings.UIFontSize
	ui.Row(c).WidthPercent(100).MinWidth(0).Gap(theme.Space12.DIPs(scale)).AlignItems(ui.Start).Children(func() {
		components.Label(c, name, theme.TextSmall, semantic.Text.Muted).
			Width(infoLabel * scale / theme.DefaultUIFontSize).Shrink(0)
		components.Label(c, value, theme.TextSmall, semantic.Text.Default).Grow(1).MinWidth(0).FontFeatures("tnum")
		if note != "" {
			components.Label(c, note, theme.TextSmall, semantic.Text.Muted).Shrink(0).SingleLine().FontFeatures("tnum")
		}
	})
}

// infoTagsRow renders a sheet's tags as clickable tag chips inside Sheet Info.
func (s *State) infoTagsRow(c *ui.Context, semantic theme.Theme, tags []string) {
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	pad := theme.Space06.DIPs(scale)
	gap := theme.Space06.DIPs(scale)
	ui.Row(c).Key("info-tags-row").WidthPercent(100).MinWidth(0).Gap(theme.Space12.DIPs(scale)).AlignItems(ui.Start).Children(func() {
		components.Label(c, locales.Tags(), theme.TextSmall, semantic.Text.Muted).
			Width(infoLabel * k).Shrink(0)
		ui.Row(c).Key("info-tags-chips").Grow(1).MinWidth(0).Wrap().Gap(gap).AlignItems(ui.Center).Children(func() {
			for i, raw := range tags {
				tag := strings.TrimPrefix(strings.TrimSpace(raw), "#")
				if tag == "" {
					continue
				}
				label := "#" + tag
				if s.OnTagClick != nil {
					btn := ui.ButtonBase(c.Key("info-tag-"+tag+"-"+string(rune('0'+i%10)))).
						Shrink(0).Radius(3 * k).FocusRing(false).KeepFocus().Cursor(ui.CursorPointer).Label(label)
					if btn.Clicked() {
						add := btn.ClickModifiers()&ui.Alt != 0
						s.info.open = false
						s.OnTagClick(tag, add)
					}
					btn.Children(func() {
						components.TagChip(c, label, theme.TextXSmall, pad, 220*k, semantic.Tag.Background, semantic.Tag.Foreground).Shrink(0)
					})
				} else {
					components.TagChip(c, label, theme.TextXSmall, pad, 220*k, semantic.Tag.Background, semantic.Tag.Foreground).Shrink(0)
				}
			}
		})
	})
}

// infoTime is a row telling a time: its date, and how long ago it is.
func (s *State) infoTime(c *ui.Context, semantic theme.Theme, name string, at, now time.Time) {
	if at.IsZero() {
		s.infoRow(c, semantic, name, locales.InfoUnknown(), "")
		return
	}
	date := i18n.FormatDate(i18n.Locale(), at.Local(), i18n.DateOptions{Skeleton: "yMMMEdHm"})
	s.infoRow(c, semantic, name, date, ago(at, now))
}

// ago is how long before now at is, in the language the app shows: by the
// clock within a day, and by the calendar after.
func ago(at, now time.Time) string {
	at, now = at.Local(), now.Local()
	tell := func(n int, unit i18n.RelativeTimeUnit) string {
		return i18n.FormatRelativeTime(i18n.Locale(), float64(-n), unit, i18n.RelativeTimeOptions{Auto: true})
	}
	since := now.Sub(at)
	days := daysBetween(at, now)
	switch {
	case since < time.Minute:
		return locales.InfoJustNow()
	case since < time.Hour:
		return tell(int(since.Minutes()), i18n.RelativeMinute)
	case since < 24*time.Hour:
		return tell(int(since.Hours()), i18n.RelativeHour)
	case days < 30:
		return tell(days, i18n.RelativeDay)
	case days < 365:
		return tell(days/30, i18n.RelativeMonth)
	}
	return tell(days/365, i18n.RelativeYear)
}
