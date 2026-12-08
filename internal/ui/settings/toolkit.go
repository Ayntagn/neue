package settings

import (
	"fmt"
	"strconv"
	"strings"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	toolkitTerminalKey = "terminal"
	toolkitBrowserKey  = "browser"
	toolkitCLIKey      = "cli"
)

type toolkitState struct {
	shellBuf           string
	shellSynced        bool
	syncedShell        string
	customSearchBuf    string
	customSearchSynced bool
	syncedCustomSearch string
	clipFolderBuf      string
	clipFolderSynced   bool
	syncedClipFolder   string
}

func (s *State) toolkitSections(add func(key, title, description string, match func() bool), only, query string) {
	if only == "" || only == toolkitTerminalKey {
		words := strings.Join([]string{
			locales.CategoryToolkit(),
			locales.CategoryToolkitDescription(),
			locales.ToolkitTerminalSection(),
			locales.ToolkitTerminalDescription(),
			locales.ToolkitTerminalEnabled(),
			locales.ToolkitTerminalShell(),
			locales.ToolkitTerminalShellPlaceholder(),
			locales.ToolkitTerminalLoginShell(),
			locales.ToolkitTerminalStartDir(),
			locales.ToolkitTerminalStartNote(),
			locales.ToolkitTerminalStartVault(),
			locales.ToolkitTerminalStartHome(),
			locales.ToolkitTerminalFontSize(),
			locales.ToolkitTerminalScrollback(),
			locales.ToolkitTerminalCursorStyle(),
			locales.ToolkitTerminalCursorBar(),
			locales.ToolkitTerminalCursorBlock(),
			locales.ToolkitTerminalCursorUnderline(),
			locales.ToolkitTerminalOptionAsMeta(),
			locales.ToolkitTerminalConfirmClose(),
		}, " ")
		add(toolkitTerminalKey, locales.ToolkitTerminalSection(), locales.ToolkitTerminalDescription(), func() bool {
			return query == "" || containsFold(words, query)
		})
	}
	if only == "" || only == toolkitBrowserKey {
		words := strings.Join([]string{
			locales.CategoryToolkit(),
			locales.CategoryToolkitDescription(),
			locales.ToolkitBrowserSection(),
			locales.ToolkitBrowserDescription(),
			locales.ToolkitBrowserEnabled(),
			locales.ToolkitBrowserNoteLinkTarget(),
			locales.ToolkitBrowserTargetLite(),
			locales.ToolkitBrowserTargetSystem(),
			locales.ToolkitBrowserWebEscalation(),
			locales.ToolkitBrowserEscalateWebKit(),
			locales.ToolkitBrowserEscalateSystem(),
			locales.ToolkitBrowserEscalateAsk(),
			locales.ToolkitBrowserSuggestWebJS(),
			locales.ToolkitBrowserPreferMarkdown(),
			locales.ToolkitBrowserImages(),
			locales.ToolkitBrowserImagesAuto(),
			locales.ToolkitBrowserImagesClick(),
			locales.ToolkitBrowserImagesOff(),
			locales.ToolkitBrowserIdleUnload(),
			locales.ToolkitBrowserSearchEngine(),
			locales.ToolkitBrowserSearchDDG(),
			locales.ToolkitBrowserSearchKagi(),
			locales.ToolkitBrowserSearchBing(),
			locales.ToolkitBrowserSearchCustom(),
			locales.ToolkitBrowserClipFolder(),
			locales.ToolkitBrowserClearData(),
			locales.ToolkitBrowserClearDataDescription(),
		}, " ")
		add(toolkitBrowserKey, locales.ToolkitBrowserSection(), locales.ToolkitBrowserDescription(), func() bool {
			return query == "" || containsFold(words, query)
		})
	}
	if only == "" || only == toolkitCLIKey {
		words := strings.Join([]string{
			locales.CategoryToolkit(),
			locales.CategoryToolkitDescription(),
			locales.ToolkitCLISection(),
			locales.ToolkitCLIDescription(),
			locales.ToolkitCLIStatus(),
			locales.ToolkitCLIInstalled(),
			locales.ToolkitCLINotInstalled(),
			locales.ToolkitCLIInstall(),
			locales.ToolkitCLIUninstall(),
			locales.ToolkitCLICopyAgentGuide(),
			locales.ToolkitCLIAgentGuideHint(),
			locales.ToolkitIPCStatus(),
			locales.ToolkitIPCRunning(),
			locales.ToolkitIPCStopped(),
		}, " ")
		add(toolkitCLIKey, locales.ToolkitCLISection(), locales.ToolkitCLIDescription(), func() bool {
			return query == "" || containsFold(words, query)
		})
	}
	s.externalIDESections(add, only, query)
}

func (s *State) toolkitSection(c *ui.Context, semantic theme.Theme, sec Section) {
	switch sec.Key {
	case toolkitTerminalKey:
		s.toolkitTerminalSection(c, semantic, sec)
	case toolkitBrowserKey:
		s.toolkitBrowserSection(c, semantic, sec)
	case toolkitCLIKey:
		s.toolkitCLISection(c, semantic, sec)
	case externalIDEKey:
		s.externalIDESection(c, semantic)
	}
}

func (s *State) applyToolkit(change appsettings.ToolkitChange) {
	s.apply(appsettings.NewToolkitChange(change))
}

func (s *State) toolkitTerminalSection(c *ui.Context, semantic theme.Theme, sec Section) {
	animate := s.motion(c)
	cfg := s.Data.Toolkit.Terminal.Normalized()
	st := &s.toolkit
	syncToolkitBuffer(&st.shellBuf, &st.shellSynced, &st.syncedShell, cfg.Shell)

	s.section(c, semantic, sec, func() {
		// Row 1: Enable integrated terminal.
		components.SettingRow{
			Label: locales.ToolkitTerminalEnabled(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-terminal-enabled",
					Label:    locales.ToolkitTerminalEnabled(),
					Selected: cfg.Enabled,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalEnabled,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 2: Shell executable path.
		components.SettingRow{
			Label: locales.ToolkitTerminalShell(),
			Footer: func() {
				s.toolkitTextInputFooter(
					c, semantic,
					"toolkit-terminal-shell",
					locales.ToolkitTerminalShell(),
					locales.ToolkitTerminalShellPlaceholder(),
					&st.shellBuf,
					true,
					func(next string) {
						st.syncedShell = strings.TrimSpace(next)
						s.applyToolkit(appsettings.ToolkitChange{
							Kind:   appsettings.SetTerminalShell,
							String: next,
						})
					},
				)
			},
		}.View(c, semantic)

		// Row 3: Start as login shell.
		components.SettingRow{
			Label: locales.ToolkitTerminalLoginShell(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-terminal-login-shell",
					Label:    locales.ToolkitTerminalLoginShell(),
					Selected: cfg.LoginShell,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalLoginShell,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 4: Starting folder.
		components.SettingRow{
			Label: locales.ToolkitTerminalStartDir(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.TerminalStartDirs))
				for _, dir := range appsettings.TerminalStartDirs {
					dir := dir
					options = append(options, components.SegmentOption{
						Key:      "toolkit-terminal-start-" + dir,
						Label:    terminalStartDirLabel(dir),
						Selected: cfg.StartDir == dir,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetTerminalStartDir,
								String: dir,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-terminal-start-dir",
					Label:   locales.ToolkitTerminalStartDir(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 5: Font size stepper.
		components.SettingRow{
			Label: locales.ToolkitTerminalFontSize(),
			Control: func() {
				components.NumberField{
					Key:         "toolkit-terminal-font-size",
					Label:       locales.ToolkitTerminalFontSize(),
					Value:       locales.Pixels(strconv.Itoa(cfg.FontSize)),
					CanDecrease: cfg.FontSize > appsettings.MinTerminalFontSize,
					CanIncrease: cfg.FontSize < appsettings.MaxTerminalFontSize,
					Animate:     animate,
					Decrease: func() {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalFontSize,
							Int:  cfg.FontSize - 1,
						})
					},
					Increase: func() {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalFontSize,
							Int:  cfg.FontSize + 1,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 6: Scrollback lines.
		components.SettingRow{
			Label: locales.ToolkitTerminalScrollback(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.TerminalScrollbacks))
				for _, lines := range appsettings.TerminalScrollbacks {
					lines := lines
					options = append(options, components.SegmentOption{
						Key:      fmt.Sprintf("toolkit-terminal-scrollback-%d", lines),
						Label:    fmt.Sprintf("%dk", lines/1000),
						Selected: cfg.Scrollback == lines,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind: appsettings.SetTerminalScrollback,
								Int:  lines,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-terminal-scrollback",
					Label:   locales.ToolkitTerminalScrollback(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 7: Cursor style.
		components.SettingRow{
			Label: locales.ToolkitTerminalCursorStyle(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.TerminalCursorStyles))
				for _, style := range appsettings.TerminalCursorStyles {
					style := style
					options = append(options, components.SegmentOption{
						Key:      "toolkit-terminal-cursor-" + style,
						Label:    terminalCursorStyleLabel(style),
						Selected: cfg.CursorStyle == style,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetTerminalCursorStyle,
								String: style,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-terminal-cursor-style",
					Label:   locales.ToolkitTerminalCursorStyle(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 8: Option as Meta key.
		components.SettingRow{
			Label: locales.ToolkitTerminalOptionAsMeta(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-terminal-option-as-meta",
					Label:    locales.ToolkitTerminalOptionAsMeta(),
					Selected: cfg.OptionAsMeta,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalOptionAsMeta,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 9: Confirm before closing running process.
		components.SettingRow{
			Label: locales.ToolkitTerminalConfirmClose(),
			Last:  true,
			Control: func() {
				components.Switch{
					Key:      "toolkit-terminal-confirm-close",
					Label:    locales.ToolkitTerminalConfirmClose(),
					Selected: cfg.ConfirmClose,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetTerminalConfirmClose,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)
	})
}

func (s *State) toolkitBrowserSection(c *ui.Context, semantic theme.Theme, sec Section) {
	animate := s.motion(c)
	cfg := s.Data.Toolkit.Browser.Normalized()
	st := &s.toolkit
	syncToolkitBuffer(&st.customSearchBuf, &st.customSearchSynced, &st.syncedCustomSearch, cfg.CustomSearchURL)
	syncToolkitBuffer(&st.clipFolderBuf, &st.clipFolderSynced, &st.syncedClipFolder, cfg.ClipFolder)

	s.section(c, semantic, sec, func() {
		// Row 1: Enable built-in browser.
		components.SettingRow{
			Label: locales.ToolkitBrowserEnabled(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-browser-enabled",
					Label:    locales.ToolkitBrowserEnabled(),
					Selected: cfg.Enabled,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetBrowserEnabled,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 2: Open web links from notes.
		components.SettingRow{
			Label: locales.ToolkitBrowserNoteLinkTarget(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.BrowserNoteLinkTargets))
				for _, target := range appsettings.BrowserNoteLinkTargets {
					target := target
					options = append(options, components.SegmentOption{
						Key:      "toolkit-browser-link-target-" + target,
						Label:    browserNoteLinkTargetLabel(target),
						Selected: cfg.NoteLinkTarget == target,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetBrowserNoteLinkTarget,
								String: target,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-browser-note-link-target",
					Label:   locales.ToolkitBrowserNoteLinkTarget(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 3: Interactive pages & video escalation.
		components.SettingRow{
			Label: locales.ToolkitBrowserWebEscalation(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.BrowserWebEscalations))
				for _, mode := range appsettings.BrowserWebEscalations {
					mode := mode
					options = append(options, components.SegmentOption{
						Key:      "toolkit-browser-escalation-" + mode,
						Label:    browserWebEscalationLabel(mode),
						Selected: cfg.WebEscalation == mode,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetBrowserWebEscalation,
								String: mode,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-browser-web-escalation",
					Label:   locales.ToolkitBrowserWebEscalation(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 4: Suggest Web mode for JS-heavy pages.
		components.SettingRow{
			Label: locales.ToolkitBrowserSuggestWebJS(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-browser-suggest-web-js",
					Label:    locales.ToolkitBrowserSuggestWebJS(),
					Selected: cfg.SuggestWebForJS,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetBrowserSuggestWebForJS,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 5: Prefer Markdown & llms.txt.
		components.SettingRow{
			Label: locales.ToolkitBrowserPreferMarkdown(),
			Control: func() {
				components.Switch{
					Key:      "toolkit-browser-prefer-markdown",
					Label:    locales.ToolkitBrowserPreferMarkdown(),
					Selected: cfg.PreferMarkdown,
					Animate:  animate,
					Action: func(value bool) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind: appsettings.SetBrowserPreferMarkdown,
							Bool: value,
						})
					},
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 6: Images loading policy.
		components.SettingRow{
			Label: locales.ToolkitBrowserImages(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.BrowserImageModes))
				for _, mode := range appsettings.BrowserImageModes {
					mode := mode
					options = append(options, components.SegmentOption{
						Key:      "toolkit-browser-images-" + mode,
						Label:    browserImagesLabel(mode),
						Selected: cfg.Images == mode,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetBrowserImages,
								String: mode,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-browser-images",
					Label:   locales.ToolkitBrowserImages(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 7: Idle Web view unload timeout.
		components.SettingRow{
			Label: locales.ToolkitBrowserIdleUnload(),
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.BrowserIdleUnloadOptions))
				for _, mins := range appsettings.BrowserIdleUnloadOptions {
					mins := mins
					options = append(options, components.SegmentOption{
						Key:      fmt.Sprintf("toolkit-browser-idle-%d", mins),
						Label:    locales.ToolkitBrowserIdleMinutes(strconv.Itoa(mins)),
						Selected: cfg.IdleUnloadMinutes == mins,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind: appsettings.SetBrowserIdleUnloadMinutes,
								Int:  mins,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-browser-idle-unload",
					Label:   locales.ToolkitBrowserIdleUnload(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 8: Search engine picker + conditional Custom URL field.
		var customSearchFooter func()
		if cfg.SearchEngine == appsettings.BrowserSearchCustom {
			customSearchFooter = func() {
				s.toolkitTextInputFooter(
					c, semantic,
					"toolkit-browser-custom-search",
					locales.ToolkitBrowserCustomSearchURL(),
					locales.ToolkitBrowserCustomSearchPlaceholder(),
					&st.customSearchBuf,
					true,
					func(next string) {
						st.syncedCustomSearch = strings.TrimSpace(next)
						s.applyToolkit(appsettings.ToolkitChange{
							Kind:   appsettings.SetBrowserCustomSearchURL,
							String: next,
						})
					},
				)
			}
		}
		components.SettingRow{
			Label:  locales.ToolkitBrowserSearchEngine(),
			Footer: customSearchFooter,
			Control: func() {
				options := make([]components.SegmentOption, 0, len(appsettings.BrowserSearchEngines))
				for _, engine := range appsettings.BrowserSearchEngines {
					engine := engine
					options = append(options, components.SegmentOption{
						Key:      "toolkit-browser-search-" + engine,
						Label:    browserSearchEngineLabel(engine),
						Selected: cfg.SearchEngine == engine,
						Action: func() {
							s.applyToolkit(appsettings.ToolkitChange{
								Kind:   appsettings.SetBrowserSearchEngine,
								String: engine,
							})
						},
					})
				}
				components.Segmented{
					Key:     "toolkit-browser-search-engine",
					Label:   locales.ToolkitBrowserSearchEngine(),
					Options: options,
					Animate: animate,
				}.View(c, semantic)
			},
		}.View(c, semantic)

		// Row 9: Clip folder.
		components.SettingRow{
			Label: locales.ToolkitBrowserClipFolder(),
			Footer: func() {
				s.toolkitTextInputFooter(
					c, semantic,
					"toolkit-browser-clip-folder",
					locales.ToolkitBrowserClipFolder(),
					appsettings.DefaultBrowserClipFolder,
					&st.clipFolderBuf,
					false,
					func(next string) {
						s.applyToolkit(appsettings.ToolkitChange{
							Kind:   appsettings.SetBrowserClipFolder,
							String: next,
						})
					},
				)
			},
		}.View(c, semantic)

		// Row 10: Clear browsing data.
		components.SettingRow{
			Label:       locales.ToolkitBrowserClearData(),
			Description: locales.ToolkitBrowserClearDataDescription(),
			Last:        true,
			Control: func() {
				components.Button{
					Key:      "toolkit-browser-clear-data",
					Label:    locales.ToolkitBrowserClearData(),
					Style:    components.OutlinedButton,
					Size:     components.MediumButton,
					Disabled: s.OnBrowserClearData == nil,
					Animate:  animate,
					Action:   s.OnBrowserClearData,
				}.View(c, semantic)
			},
		}.View(c, semantic)
	})
}

func (s *State) toolkitCLISection(c *ui.Context, semantic theme.Theme, sec Section) {
	scale := s.Theme.UIFontSize
	controls := theme.DefaultControls.Scaled(scale)
	animate := s.motion(c)

	cliDesc := locales.ToolkitCLINotInstalled()
	if s.CLIInstalled {
		if strings.TrimSpace(s.CLIPath) != "" {
			cliDesc = locales.ToolkitCLIPath(s.CLIPath)
		} else {
			cliDesc = locales.ToolkitCLIInstalled()
		}
	}

	s.section(c, semantic, sec, func() {
		// Row 1: CLI install status + Install/Uninstall button.
		components.SettingRow{
			Label:       locales.ToolkitCLIStatus(),
			Description: cliDesc,
			Control: func() {
				ui.Row(c).Key("toolkit-cli-actions").AlignItems(ui.Center).
					Gap(theme.Space08.DIPs(scale)).Shrink(0).Children(func() {
					statusLabel := locales.ToolkitCLINotInstalled()
					badgeBg := semantic.Tag.Background
					badgeFg := semantic.Text.Muted
					if s.CLIInstalled {
						statusLabel = locales.ToolkitCLIInstalled()
						badgeBg = semantic.Accent.Tint
						badgeFg = semantic.Accent.Foreground
					}
					components.BadgeFrame(ui.Row(c).Key("toolkit-cli-badge"), scale).
						Background(badgeBg).Gap(theme.Space04.DIPs(scale)).Children(func() {
						if s.CLIInstalled {
							ui.Icon(c, components.IconCheckCircle.SVG()).
								FontSize(controls.InlineIcon).TextColor(badgeFg).Shrink(0)
						}
						components.CenteredLabel(c, statusLabel, theme.TextXSmall, badgeFg)
					})
					if s.CLIInstalled {
						components.Button{
							Key:      "toolkit-cli-uninstall",
							Label:    locales.ToolkitCLIUninstall(),
							Style:    components.OutlinedButton,
							Size:     components.MediumButton,
							Disabled: s.OnCLIUninstall == nil,
							Animate:  animate,
							Action:   s.OnCLIUninstall,
						}.View(c, semantic)
					} else {
						components.Button{
							Key:      "toolkit-cli-install",
							Label:    locales.ToolkitCLIInstall(),
							Style:    components.OutlinedButton,
							Size:     components.MediumButton,
							Disabled: s.OnCLIInstall == nil,
							Animate:  animate,
							Action:   s.OnCLIInstall,
						}.View(c, semantic)
					}
				})
			},
		}.View(c, semantic)

		// Row 2: IPC socket status badge.
		components.SettingRow{
			Label: locales.ToolkitIPCStatus(),
			Control: func() {
				ipcLabel := locales.ToolkitIPCStopped()
				badgeBg := semantic.Tag.Background
				badgeFg := semantic.Text.Muted
				if s.IPCRunning {
					ipcLabel = locales.ToolkitIPCRunning()
					badgeBg = semantic.Accent.Tint
					badgeFg = semantic.Accent.Foreground
				}
				components.BadgeFrame(ui.Row(c).Key("toolkit-ipc-badge"), scale).
					Background(badgeBg).Gap(theme.Space04.DIPs(scale)).Children(func() {
					if s.IPCRunning {
						ui.Icon(c, components.IconCheckCircle.SVG()).
							FontSize(controls.InlineIcon).TextColor(badgeFg).Shrink(0)
					}
					components.CenteredLabel(c, ipcLabel, theme.TextXSmall, badgeFg)
				})
			},
		}.View(c, semantic)

		// Row 3: Copy agent guide.
		components.SettingRow{
			Label:       locales.ToolkitCLICopyAgentGuide(),
			Description: locales.ToolkitCLIAgentGuideHint(),
			Last:        true,
			Control: func() {
				components.Button{
					Key:      "toolkit-cli-copy-guide",
					Label:    locales.ToolkitCLICopyAgentGuide(),
					Style:    components.SubtleButton,
					Size:     components.MediumButton,
					Disabled: s.OnCLICopyGuide == nil,
					Animate:  animate,
					Action:   s.OnCLICopyGuide,
				}.View(c, semantic)
			},
		}.View(c, semantic)
	})
}

func (s *State) toolkitTextInputFooter(
	c *ui.Context,
	semantic theme.Theme,
	key, label, placeholder string,
	buf *string,
	mono bool,
	onChange func(string),
) {
	scale := s.Theme.UIFontSize
	inset := theme.Space16.DIPs(scale)
	controls := theme.DefaultControls.Scaled(scale)
	ui.Column(c).Key(key+"-footer").WidthPercent(100).MinWidth(0).
		Padding(0, inset, theme.Space12.DIPs(scale), inset).Children(func() {
		var input ui.Element
		box := ui.Row(c.Key(key+"-box")).
			WidthPercent(100).MinWidth(0).Height(controls.Height).
			AlignItems(ui.Center).
			PaddingX(theme.Space08.DIPs(scale)).
			Radius(controls.Radius).
			Border(1, semantic.Border.Variant).
			Background(semantic.Surface.Inset).
			Cursor(ui.CursorText)
		box.Children(func() {
			input = ui.TextInputBase(c.Key(key+"-input"), buf).
				Grow(1).MinWidth(0).
				FontSize(theme.TextSmall.Size(scale)).
				FixedLineHeight(theme.TextSmall.LineHeight(scale)).
				TextColor(semantic.Text.Default).
				Placeholder(placeholder).
				Label(label)
			if mono {
				input.Font(theme.MonoFontFamily)
			}
			if input.Changed() || input.Submitted() {
				onChange(*buf)
			}
		})
		if input.Focused() {
			box.Border(1, semantic.Border.Focused)
		}
	})
}

func syncToolkitBuffer(buf *string, synced *bool, lastSynced *string, desired string) {
	if !*synced || (*lastSynced != desired && strings.TrimSpace(*buf) != desired) {
		*buf = desired
		*synced = true
		*lastSynced = desired
	}
}

func terminalStartDirLabel(dir string) string {
	switch dir {
	case appsettings.TerminalStartDirVault:
		return locales.ToolkitTerminalStartVault()
	case appsettings.TerminalStartDirHome:
		return locales.ToolkitTerminalStartHome()
	default:
		return locales.ToolkitTerminalStartNote()
	}
}

func terminalCursorStyleLabel(style string) string {
	switch style {
	case appsettings.TerminalCursorBlock:
		return locales.ToolkitTerminalCursorBlock()
	case appsettings.TerminalCursorUnderline:
		return locales.ToolkitTerminalCursorUnderline()
	default:
		return locales.ToolkitTerminalCursorBar()
	}
}

func browserNoteLinkTargetLabel(target string) string {
	switch target {
	case appsettings.BrowserLinkTargetSystem:
		return locales.ToolkitBrowserTargetSystem()
	default:
		return locales.ToolkitBrowserTargetLite()
	}
}

func browserWebEscalationLabel(mode string) string {
	switch mode {
	case appsettings.BrowserEscalationSystem:
		return locales.ToolkitBrowserEscalateSystem()
	case appsettings.BrowserEscalationAsk:
		return locales.ToolkitBrowserEscalateAsk()
	default:
		return locales.ToolkitBrowserEscalateWebKit()
	}
}

func browserImagesLabel(mode string) string {
	switch mode {
	case appsettings.BrowserImagesClick:
		return locales.ToolkitBrowserImagesClick()
	case appsettings.BrowserImagesOff:
		return locales.ToolkitBrowserImagesOff()
	default:
		return locales.ToolkitBrowserImagesAuto()
	}
}

func browserSearchEngineLabel(engine string) string {
	switch engine {
	case appsettings.BrowserSearchKagi:
		return locales.ToolkitBrowserSearchKagi()
	case appsettings.BrowserSearchBing:
		return locales.ToolkitBrowserSearchBing()
	case appsettings.BrowserSearchCustom:
		return locales.ToolkitBrowserSearchCustom()
	default:
		return locales.ToolkitBrowserSearchDDG()
	}
}
