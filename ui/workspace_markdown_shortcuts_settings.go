package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"cyberwriter/internal/core/mdshortcuts"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

const markdownSnippetsConflict = "Snippets changed in another Settings window."

type markdownSnippetsDraft struct {
	text, savedText, savedSource string
	savedRules                   []mdshortcuts.Rule
	status                       string
	problem                      bool
}

func newMarkdownSnippetsDraft(config mdshortcuts.Config) markdownSnippetsDraft {
	text := config.SnippetSource
	if text == "" && len(config.Rules) != 0 {
		text = mdshortcuts.FormatSnippets(config.Rules)
	}
	return markdownSnippetsDraft{
		text: text, savedText: text, savedSource: config.SnippetSource,
		savedRules: slices.Clone(config.Rules),
	}
}

func (draft *markdownSnippetsDraft) matches(config mdshortcuts.Config) bool {
	return draft.savedSource == config.SnippetSource && slices.Equal(draft.savedRules, config.Rules)
}

func (draft *markdownSnippetsDraft) report(err error) {
	draft.status, draft.problem = "", err != nil
	if err != nil {
		draft.status = err.Error()
	}
}

func (app *workspaceWindow) drawMarkdownShortcutsSettings(c *mygoui.Context) {
	current := app.preferences.MarkdownShortcuts
	tr := app.tr
	snippets := tr("Snippets", "代码片段")
	// Keep the draft for the life of this Settings window, including page switches.
	draft := mygoui.Local(c.Root(), "Markdown snippet draft", func() markdownSnippetsDraft {
		return newMarkdownSnippetsDraft(current)
	})
	if draft.text == draft.savedText && !draft.matches(current) {
		*draft = newMarkdownSnippetsDraft(current)
	}

	mygoui.Column(c).FillWidth().Gap(20).Children(func() {
		app.settingsSection(c, tr("Markdown Shortcuts", "Markdown 快捷输入"), "keyboard", func() {
			app.settingsCard(c.Key("Markdown shortcuts snippets")).Gap(12).Children(func() {
				enabled := current.Enabled
				mygoui.Checkbox(c.Key("enable Markdown shortcuts"), &enabled, tr("Enable Markdown Shortcuts", "启用 Markdown 快捷输入")).OnChange(func() {
					next := app.preferences.MarkdownShortcuts
					next.Enabled = enabled
					draft.report(app.saveMarkdownShortcutPreferences(next))
				})
				autofraction := current.Autofraction
				matrixShortcuts := current.MatrixShortcuts
				enlargeBrackets := current.AutoEnlargeBrackets
				mygoui.Row(c.Key("latex suite options")).FillWidth().Wrap().Gap(14).Children(func() {
					mygoui.Checkbox(c.Key("autofraction"), &autofraction, tr("Autofraction (/)", "自动分数 (/)")).OnChange(func() {
						next := app.preferences.MarkdownShortcuts
						next.Autofraction = autofraction
						draft.report(app.saveMarkdownShortcutPreferences(next))
					})
					mygoui.Checkbox(c.Key("matrix shortcuts"), &matrixShortcuts, tr("Matrix Shortcuts (Tab/Enter)", "矩阵快捷键 (Tab/Enter)")).OnChange(func() {
						next := app.preferences.MarkdownShortcuts
						next.MatrixShortcuts = matrixShortcuts
						draft.report(app.saveMarkdownShortcutPreferences(next))
					})
					mygoui.Checkbox(c.Key("auto enlarge brackets"), &enlargeBrackets, tr("Auto-Enlarge Brackets", "括号自动放大")).OnChange(func() {
						next := app.preferences.MarkdownShortcuts
						next.AutoEnlargeBrackets = enlargeBrackets
						draft.report(app.saveMarkdownShortcutPreferences(next))
					})
				})
				theme := c.Theme()
				mygoui.Row(c.Key("snippet presets")).FillWidth().Wrap().AlignItems(mygoui.Center).Gap(8).Children(func() {
					mygoui.Button(c, tr("Load LaTeX Suite Preset", "载入 LaTeX Suite 预设")).Height(24).Shrink(0).KeepFocus().OnClick(func() {
						draft.text = mdshortcuts.DefaultLatexSuitePreset()
						draft.report(nil)
					})
					if app.root != "" {
						obsidianPath := filepath.Join(app.root, ".obsidian", "plugins", "obsidian-latex-suite", "data.json")
						if _, err := os.Stat(obsidianPath); err == nil {
							mygoui.Button(c, tr("Import from Obsidian", "从 Obsidian 导入")).Height(24).Shrink(0).KeepFocus().OnClick(func() {
								app.importObsidianLatexSuite(draft, obsidianPath)
							})
						}
					}
				})
				mygoui.Column(c).FillWidth().Gap(4).Children(func() {
					mygoui.Text(c, snippets).FontSize(13).FontWeight(600).Role(mygoui.RoleNone)
					mygoui.Text(c, tr("Paste or edit a snippets array. Comments are kept.", "粘贴或编辑片段数组，注释会保留。")).FontSize(11).TextColor(theme.TextMuted)
				})
				input := mygoui.TextArea(c.Key("Markdown snippets source"), &draft.text).Label(snippets).
					FillWidth().MinWidth(0).Height(355).Font("monospace").FontSize(13).Padding(10, 12).
					Placeholder("[]").Radius(6).Background(theme.Background).Border(1, theme.Border).
					OnChange(func() { draft.report(nil) })
				save := func() {
					if err := app.saveMarkdownSnippets(draft); err != nil {
						draft.report(err)
						input.Focus()
					}
				}
				input.OnShortcut(mygoui.Cmd, mygoui.KeyS, save)
				mygoui.Row(c).FillWidth().AlignItems(mygoui.Center).Gap(10).Children(func() {
					status, failed := draft.status, draft.problem
					conflict := !draft.matches(current)
					if conflict {
						status, failed = tr(markdownSnippetsConflict, "片段已在另一个设置窗口中修改。"), true
					} else if status == "Snippets saved" {
						status = tr(status, "片段已保存")
					}
					if status != "" {
						message := mygoui.Text(c, status).FontSize(11).Grow(1).MinWidth(0).
							Role(mygoui.RoleStatus).TextColor(theme.TextMuted)
						if failed {
							message.Role(mygoui.RoleAlert).TextColor(theme.Danger)
						}
					} else {
						mygoui.Spacer(c)
					}
					if conflict {
						mygoui.Button(c, tr("Load Saved Snippets", "载入已保存的片段")).Shrink(0).KeepFocus().
							Tooltip(tr("Replace this draft with the saved snippets", "用已保存的片段替换此草稿")).OnClick(func() {
							*draft = newMarkdownSnippetsDraft(app.preferences.MarkdownShortcuts)
						})
					}
					mygoui.Button(c, tr("Save Snippets", "保存片段")).Height(28).Shrink(0).KeepFocus().
						Background(theme.Accent).TextColor(theme.AccentText).OnClick(save)
				})
			})
		})
		app.drawApplicationKeybindingsSettings(c)
	})
}

func isValidCustomKeybinding(spec string) bool {
	mods, key, ok := parseKeybinding(spec)
	if !ok || key == mygoui.KeyUnknown {
		return false
	}
	return mods&(mygoui.Super|mygoui.Ctrl|mygoui.Alt) != 0
}

type keybindingRowDraft struct {
	text   string
	synced string
	errMsg string
}

type keybindingSettingsState struct {
	rows map[string]*keybindingRowDraft
}

func (s *keybindingSettingsState) row(id, saved string) *keybindingRowDraft {
	if s.rows == nil {
		s.rows = make(map[string]*keybindingRowDraft)
	}
	r, ok := s.rows[id]
	if !ok {
		r = &keybindingRowDraft{text: saved, synced: saved}
		s.rows[id] = r
		return r
	}
	if r.synced != saved {
		r.text, r.synced, r.errMsg = saved, saved, ""
	}
	return r
}

func (app *workspaceWindow) refreshKeybindingMenus() {
	for _, window := range app.documentWindows() {
		if window.win != nil && !window.win.IsDestroyed() {
			menuWasActive := window.menu != nil && mygo.App.Menu() == window.menu
			window.buildMenu()
			if menuWasActive {
				mygo.App.SetMenu(window.menu)
			}
		}
	}
}

func (app *workspaceWindow) keybindingSectionTitle(section string) string {
	switch section {
	case "View":
		return app.tr("View", "视图")
	case "Navigation":
		return app.tr("Navigation", "导航")
	case "Formatting":
		return app.tr("Formatting", "格式")
	case "AI Workspace":
		return app.tr("AI Workspace", "AI 工作区")
	default:
		return section
	}
}

func (app *workspaceWindow) drawApplicationKeybindingsSettings(c *mygoui.Context) {
	tr := app.tr
	theme := c.Theme()
	state := mygoui.Local(c.Root(), "application keybindings state", func() keybindingSettingsState {
		return keybindingSettingsState{}
	})
	sections := []string{"View", "Navigation", "Formatting", "AI Workspace"}
	for _, spec := range appKeybindingSpecs {
		if !slices.Contains(sections, spec.Section) {
			sections = append(sections, spec.Section)
		}
	}
	app.settingsSection(c, tr("Application Keybindings", "应用快捷键"), "keyboard", func() {
		app.settingsCard(c.Key("Application keybindings")).Gap(8).Children(func() {
			mygoui.Text(c, tr("Override shortcuts using modifier names like Cmd+Shift+B or Ctrl+Alt+K. Leave empty to use the default binding.",
				"可使用 Cmd+Shift+B 或 Ctrl+Alt+K 等格式覆盖快捷键；留空则恢复默认快捷键。")).
				FontSize(11).TextColor(theme.TextMuted)
			for _, section := range sections {
				var group []appKeybindingSpec
				for _, spec := range appKeybindingSpecs {
					if spec.Section == section {
						group = append(group, spec)
					}
				}
				if len(group) == 0 {
					continue
				}
				mygoui.Text(c, app.keybindingSectionTitle(section)).FontSize(11).FontWeight(700).
					TextColor(theme.TextMuted).Padding(6, 0, 2)
				for _, item := range group {
					spec := item
					title := tr(spec.Title, spec.TitleZH)
					defaultSpec := spec.defaultSpec()
					saved := ""
					if app.preferences.Keybindings != nil {
						saved = app.preferences.Keybindings[spec.ID]
					}
					rowDraft := state.row(spec.ID, saved)
					detail := fmt.Sprintf(tr("Default: %s", "默认：%s"), defaultSpec)
					mygoui.Column(c.Key("kb-block:"+spec.ID)).FillWidth().Gap(2).Children(func() {
						settingsRow(c, title, detail, "", 40, func() {
							mygoui.Row(c.Key("kb-row:"+spec.ID)).AlignItems(mygoui.Center).Gap(6).Shrink(0).Children(func() {
								borderColor := theme.Border
								if rowDraft.errMsg != "" {
									borderColor = theme.Danger
								}
								applyEdit := func() {
									trimmed := strings.TrimSpace(rowDraft.text)
									if trimmed == "" || strings.EqualFold(trimmed, defaultSpec) {
										if app.preferences.Keybindings != nil {
											delete(app.preferences.Keybindings, spec.ID)
											if len(app.preferences.Keybindings) == 0 {
												app.preferences.Keybindings = nil
											}
										}
										rowDraft.synced, rowDraft.errMsg = "", ""
										app.refreshKeybindingMenus()
										app.preferencesChanged()
										return
									}
									if !isValidCustomKeybinding(trimmed) {
										rowDraft.errMsg = tr("Include Cmd, Ctrl, or Alt with a valid key (e.g. Cmd+Shift+B).",
											"需包含 Cmd、Ctrl 或 Alt 以及有效按键（如 Cmd+Shift+B）。")
										return
									}
									if conflictID := app.preferences.keybindingConflict(spec.ID, trimmed); conflictID != "" {
										conflictTitle := conflictID
										if conflictSpec, ok := findKeybindingSpec(conflictID); ok {
											conflictTitle = tr(conflictSpec.Title, conflictSpec.TitleZH)
										}
										rowDraft.errMsg = fmt.Sprintf(tr("Conflicts with %s.", "与“%s”冲突。"), conflictTitle)
										return
									}
									if app.preferences.Keybindings == nil {
										app.preferences.Keybindings = map[string]string{}
									}
									app.preferences.Keybindings[spec.ID] = trimmed
									rowDraft.synced, rowDraft.errMsg = trimmed, ""
									app.refreshKeybindingMenus()
									app.preferencesChanged()
								}
								mygoui.TextInputBase(c.Key("kb-input:"+spec.ID), &rowDraft.text).Width(164).Height(26).
									Padding(0, 8).Font("monospace").FontSize(12).Radius(6).
									Background(theme.Background).Border(1, borderColor).
									Label(title).Placeholder(defaultSpec).
									OnChange(applyEdit).OnSubmit(applyEdit)
								if saved != "" || rowDraft.errMsg != "" {
									resetRowLabel := fmt.Sprintf(tr("Reset %s", "重置 %s"), title)
									mygoui.ButtonBase(c.Key("kb-reset:"+spec.ID)).Size(24, 24).Center().Radius(5).
										Label(resetRowLabel).Tooltip(resetRowLabel).OnClick(func() {
										if app.preferences.Keybindings != nil {
											delete(app.preferences.Keybindings, spec.ID)
											if len(app.preferences.Keybindings) == 0 {
												app.preferences.Keybindings = nil
											}
										}
										rowDraft.text, rowDraft.synced, rowDraft.errMsg = "", "", ""
										app.refreshKeybindingMenus()
										app.preferencesChanged()
									}).Children(func() {
										chromeIconColor(c, "xmark", 10, theme.TextMuted)
									})
								}
							})
						})
						if rowDraft.errMsg != "" {
							mygoui.Text(c, rowDraft.errMsg).FontSize(11).TextColor(theme.Danger).Role(mygoui.RoleAlert)
						}
					})
				}
			}
			mygoui.Row(c.Key("kb-footer")).FillWidth().AlignItems(mygoui.Center).Padding(6, 0, 0).Children(func() {
				mygoui.Spacer(c)
				mygoui.Button(c, tr("Reset to Defaults", "恢复默认")).Height(28).Shrink(0).KeepFocus().
					Disabled(len(app.preferences.Keybindings) == 0).OnClick(func() {
					app.preferences.Keybindings = nil
					state.rows = nil
					app.refreshKeybindingMenus()
					app.preferencesChanged()
				})
			})
		})
	})
}

func (app *workspaceWindow) saveMarkdownSnippets(draft *markdownSnippetsDraft) error {
	next := app.preferences.MarkdownShortcuts
	if !draft.matches(next) {
		return errors.New(markdownSnippetsConflict)
	}
	rules, err := mdshortcuts.ParseSnippets(draft.text)
	if err != nil {
		return err
	}
	next.Rules, next.SnippetSource = rules, draft.text
	if err := app.saveMarkdownShortcutPreferences(next); err != nil {
		return err
	}
	*draft = newMarkdownSnippetsDraft(next)
	draft.status = "Snippets saved"
	return nil
}

func (app *workspaceWindow) importObsidianLatexSuite(draft *markdownSnippetsDraft, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		draft.report(err)
		return
	}
	imported, skipped, err := mdshortcuts.ParseObsidianLatexSuiteData(data)
	if err != nil {
		draft.report(err)
		return
	}
	if err := app.saveMarkdownShortcutPreferences(imported); err != nil {
		draft.report(err)
		return
	}
	*draft = newMarkdownSnippetsDraft(imported)
	if skipped > 0 {
		draft.status = fmt.Sprintf(app.tr("Imported %d Obsidian snippets (%d JS rules skipped)", "已导入 %d 条 Obsidian 片段（跳过 %d 条 JS 规则）"), len(imported.Rules), skipped)
	} else {
		draft.status = fmt.Sprintf(app.tr("Imported %d Obsidian snippets", "已导入 %d 条 Obsidian 片段"), len(imported.Rules))
	}
}

func (app *workspaceWindow) saveMarkdownShortcutPreferences(next mdshortcuts.Config) error {
	if _, err := next.Program(); err != nil {
		return err
	}
	prefs := app.preferences
	previous := prefs.MarkdownShortcuts
	prefs.MarkdownShortcuts = next
	if err := prefs.write(); err != nil {
		prefs.MarkdownShortcuts = previous
		return fmt.Errorf("could not save Markdown Shortcuts: %w", err)
	}
	for _, window := range app.documentWindows() {
		if window.settings != nil && !window.settings.IsDestroyed() {
			window.settings.Invalidate()
		}
	}
	return nil
}
