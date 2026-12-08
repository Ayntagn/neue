package settings

import (
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/idebridge"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	externalIDEKey       = "external-ide"
	externalIDEDetectTTL = 5 * time.Second
)

type ideDetectCache struct {
	valid       bool
	preset      string
	cmd         string
	checkedAt   time.Time
	resolvedBin string
	template    string
	displayName string
	found       bool
}

type externalIDEState struct {
	cmdBuf       string
	synced       bool
	syncedPreset string
	syncedCmd    string
	cache        ideDetectCache
	// detectFn overrides idebridge.DetectCommand in unit tests.
	detectFn func(preset, customCmd string) (resolvedBin, template, displayName string, found bool)
	nowFn    func() time.Time
}

func (s *State) externalIDESections(add func(key, title, description string, match func() bool), only, query string) {
	if only != "" && only != externalIDEKey {
		return
	}
	var b strings.Builder
	b.WriteString(locales.CategoryToolkit())
	b.WriteByte(' ')
	b.WriteString(locales.ExternalIDESection())
	b.WriteByte(' ')
	b.WriteString(locales.ExternalIDEApp())
	b.WriteByte(' ')
	b.WriteString(locales.ExternalIDECommand())
	b.WriteByte(' ')
	b.WriteString(locales.ExternalIDEReturnFocus())
	b.WriteByte(' ')
	b.WriteString(locales.ExternalIDEShortcutHint())
	for _, p := range idebridge.Presets() {
		b.WriteByte(' ')
		b.WriteString(p.Name)
	}
	words := b.String()
	add(externalIDEKey, locales.ExternalIDESection(), "", func() bool {
		return query == "" || containsFold(words, query)
	})
}

func (s *State) detectIDE(preset, customCmd string) (resolvedBin, template, displayName string, found bool) {
	st := &s.externalIDE
	now := time.Now()
	if st.nowFn != nil {
		now = st.nowFn()
	}
	if st.cache.valid &&
		st.cache.preset == preset &&
		st.cache.cmd == customCmd &&
		now.Sub(st.cache.checkedAt) < externalIDEDetectTTL {
		return st.cache.resolvedBin, st.cache.template, st.cache.displayName, st.cache.found
	}
	detect := idebridge.DetectCommand
	if st.detectFn != nil {
		detect = st.detectFn
	}
	resolvedBin, template, displayName, found = detect(preset, customCmd)
	st.cache = ideDetectCache{
		valid:       true,
		preset:      preset,
		cmd:         customCmd,
		checkedAt:   now,
		resolvedBin: resolvedBin,
		template:    template,
		displayName: displayName,
		found:       found,
	}
	return resolvedBin, template, displayName, found
}

func (s *State) externalIDESection(c *ui.Context, semantic theme.Theme) {
	scale := s.Theme.UIFontSize
	inset := theme.Space16.DIPs(scale)
	controls := theme.DefaultControls.Scaled(scale)
	animate := s.motion(c)

	cfg := s.Data.ExternalIDE.Normalized()
	preset := cfg.ExternalIDEPreset
	customCmd := cfg.ExternalIDECommand
	presets := idebridge.Presets()

	desiredCmd := customCmd
	if preset != idebridge.PresetCustom {
		if spec, ok := idebridge.PresetByID(preset); ok {
			desiredCmd = spec.Command
		}
	}
	st := &s.externalIDE
	if !st.synced || st.syncedPreset != preset ||
		(st.syncedCmd != desiredCmd && strings.TrimSpace(st.cmdBuf) != desiredCmd) {
		st.cmdBuf = desiredCmd
		st.synced = true
		st.syncedPreset = preset
		st.syncedCmd = desiredCmd
	}

	resolvedBin, _, _, found := s.detectIDE(preset, customCmd)
	placeholder := ""
	if len(presets) > 0 {
		placeholder = presets[0].Command
	}

	sec := Section{
		Category: appsettings.Toolkit,
		Key:      externalIDEKey,
		Title:    locales.ExternalIDESection(),
	}
	s.section(c, semantic, sec, func() {
		// Row 1: Editor preset selector.
		components.SettingRow{
			Label: locales.ExternalIDEApp(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(presets))
				for _, p := range presets {
					p := p
					label := p.Name
					if p.ID == idebridge.PresetCustom {
						label = locales.ColorPresetCustom()
					}
					options = append(options, components.SegmentOption{
						Key:      "external-ide-preset-" + p.ID,
						Label:    label,
						Selected: preset == p.ID,
						Action: func() {
							s.apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
								Kind:   appsettings.SetExternalIDEPreset,
								Preset: p.ID,
							}))
						},
					})
				}
				components.Segmented{
					Key:     "external-ide-preset",
					Label:   locales.ExternalIDEApp(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 2: Command template input + CLI detection status line.
		components.SettingRow{
			Label: locales.ExternalIDECommand(),
			Footer: func() {
				ui.Column(c).Key("external-ide-command-footer").WidthPercent(100).MinWidth(0).
					Padding(0, inset, theme.Space12.DIPs(scale), inset).
					Gap(theme.Space06.DIPs(scale)).Children(func() {
					var input ui.Element
					box := ui.Row(c.Key("external-ide-command-box")).
						WidthPercent(100).MinWidth(0).Height(controls.Height).
						AlignItems(ui.Center).
						PaddingX(theme.Space08.DIPs(scale)).
						Radius(controls.Radius).
						Border(1, semantic.Border.Variant).
						Background(semantic.Surface.Inset).
						Cursor(ui.CursorText)
					box.Children(func() {
						input = ui.TextInputBase(c.Key("external-ide-command-input"), &st.cmdBuf).
							Grow(1).MinWidth(0).
							Font(theme.MonoFontFamily).
							FontSize(theme.TextSmall.Size(scale)).
							FixedLineHeight(theme.TextSmall.LineHeight(scale)).
							TextColor(semantic.Text.Default).
							Placeholder(placeholder).
							Label(locales.ExternalIDECommand())
						if input.Changed() || input.Submitted() {
							next := st.cmdBuf
							if preset != idebridge.PresetCustom {
								s.apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
									Kind:   appsettings.SetExternalIDEPreset,
									Preset: idebridge.PresetCustom,
								}))
							}
							s.apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
								Kind:    appsettings.SetExternalIDECommand,
								Command: next,
							}))
						}
					})
					if input.Focused() {
						box.Border(1, semantic.Border.Focused)
					}

					// CLI detection status line.
					ui.Row(c).Key("external-ide-status").WidthPercent(100).MinWidth(0).
						AlignItems(ui.Center).Gap(theme.Space06.DIPs(scale)).Children(func() {
						if found {
							ui.Icon(c, components.IconCheckCircle.SVG()).
								FontSize(controls.InlineIcon).
								TextColor(semantic.Accent.Foreground).Shrink(0)
							components.Label(c, locales.ExternalIDEFoundAt(resolvedBin), theme.TextXSmall, semantic.Text.Muted).
								Grow(1).MinWidth(0)
						} else {
							ui.Icon(c, components.IconWarning.SVG()).
								FontSize(controls.InlineIcon).
								TextColor(semantic.Status.Warning.Foreground).Shrink(0)
							components.Label(c, locales.ExternalIDENotFound(), theme.TextXSmall, semantic.Status.Warning.Foreground).
								Grow(1).MinWidth(0)
						}
					})
				})
			},
		}.View(c, semantic)

		// Row 3: Return focus toggle + shortcut hint caption.
		components.SettingRow{
			Label: locales.ExternalIDEReturnFocus(),
			Last:  true,
			Control: func() {
				components.Switch{
					Key:      "external-ide-return-focus",
					Label:    locales.ExternalIDEReturnFocus(),
					Selected: cfg.ExternalIDEReturnFocus,
					Animate:  animate,
					Action: func(value bool) {
						s.apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
							Kind:        appsettings.SetExternalIDEReturnFocus,
							ReturnFocus: value,
						}))
					},
				}.View(c, semantic)
			},
			Footer: func() {
				ui.Row(c).Key("external-ide-shortcut-hint").WidthPercent(100).MinWidth(0).
					Padding(0, inset, theme.Space12.DIPs(scale), inset).Children(func() {
					components.Label(c, locales.ExternalIDEShortcutHint(), theme.TextXSmall, semantic.Text.Muted).
						WidthPercent(100).MinWidth(0)
				})
			},
		}.View(c, semantic)
	})
}
