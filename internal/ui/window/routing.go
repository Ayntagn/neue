package window

import (
	"errors"
	"fmt"
	"slices"

	"github.com/caelyreth/incipit/internal/app/keymap"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// ErrUnknownCommand reports a command the window does not answer.
var ErrUnknownCommand = errors.New("window: unknown command")

type hostHandler func(*AppState)

// hostHandlers runs each command the window answers itself, as a visible
// control for it does. Each acts on the scene in front: a key never
// changes what the person cannot see (commandState says when it can).
var hostHandlers map[keymap.CommandID]hostHandler

func init() {
	hostHandlers = map[keymap.CommandID]hostHandler{
		keymap.NewPage: func(a *AppState) {
			a.newSheet()
			a.Shell.ShowDesk()
		},
		keymap.NewPageInFolder: func(a *AppState) {
			if a.Shell != nil {
				a.Shell.OpenQuickCreate()
			}
		},
		keymap.NextPage:     func(a *AppState) { a.navigatePage(true) },
		keymap.PreviousPage: func(a *AppState) { a.navigatePage(false) },
		keymap.ClosePage:    func(a *AppState) { a.closeActive() },
		keymap.CloseOthers:  func(a *AppState) { a.Shell.CloseOthers() },
		floatingSave: func(a *AppState) {
			if err := a.SaveActiveDiskSheet(); err != nil {
				a.fail(locales.CouldntSaveFile(), err)
			}
		},
		keymap.FloatPane: func(a *AppState) {
			if sh := a.Shell; sh.OnDesk() && sh.ActiveColumn != "" && sh.FloatColumnID != nil {
				sh.FloatColumnID(sh.ActiveColumn)
			}
		},
		keymap.SplitPage:    func(a *AppState) { a.splitActive() },
		keymap.SplitHorizontal: func(a *AppState) {
			if frontCol, ok := a.Workspace.Front(); ok {
				if page, exists := a.Workspace.ColumnPage(frontCol); exists {
					if _, isTerm := a.terminals[page]; isTerm {
						_, _ = a.openTerminalWithAxis(true, workspace.AxisVertical)
						return
					}
					if bp, isBrowser := a.browsers[page]; isBrowser && bp != nil {
						_, _ = a.openBrowserWithAxis(bp.currentURL(), true, workspace.AxisVertical)
						return
					}
				}
			}
			a.Shell.SplitActiveVertical()
		},
		keymap.DetachTabToStrip: func(a *AppState) {
			if a.Shell == nil {
				return
			}
			if a.Shell.DetachActiveTabToStrip() || a.Shell.ConvertActiveSplitToStrip() {
				if tree := a.Shell.WorkspaceTree(); tree != nil {
					a.Workspace.SetTree(tree)
				}
				a.deskTreeDirty = true
				a.redraw()
				return
			}
			if a.Shell.DeskComposed() {
				a.flattenDeskToStrip()
				a.Shell.SetPreferStrip(true)
				a.redraw()
			}
		},
		keymap.ToggleSource: func(a *AppState) {
			if a.Shell.OnDesk() {
				if session, _, ok := a.activeSession(); ok {
					if a.Shell.ToggleSourceMode(a.Shell.ActiveColumn) {
						a.refreshSourceFromEngine(session)
					} else {
						if session.sourceDirty {
							if err := a.syncSourceToEngine(session, session.sourceRaw); err != nil {
								// Keep Source mode active until parse error is fixed so draft isn't hidden.
								a.Shell.SetSourceMode(a.Shell.ActiveColumn, true)
							} else if !session.sourceDirty && !session.sourcePendingFlush {
								session.sourceRaw = ""
								session.sourceSyncRoot = nil
							}
						} else if !session.sourcePendingFlush {
							session.sourceRaw = ""
							session.sourceSyncRoot = nil
						}
					}
					a.deskTreeDirty = true
					a.markMenuDirty()
				}
			}
		},
		keymap.EditCodeInIDE: func(a *AppState) {
			if sess, el, uid, ok := a.activeCodeBlockOnDesk(); ok {
				_ = a.openCodeBlockInIDE(sess, el, uid)
			}
		},
		keymap.OpenFile:       func(a *AppState) { a.openFileDialog() },
		keymap.OpenVault:      func(a *AppState) { a.openVaultDialog() },
		keymap.RevealInFinder: func(a *AppState) { a.revealActiveInFinder() },
		keymap.UnmountVault:   func(a *AppState) { a.unmountActiveVault() },
		keymap.NewFromTemplate: func(a *AppState) {
			tmpls := a.discoverTemplates()
			if len(tmpls) > 0 {
				if _, err := a.createFromTemplate(tmpls[0]); err != nil {
					a.fail(locales.CouldntCreateFromTemplate(), err)
				}
			}
		},
		keymap.ShowGraph: func(a *AppState) {
			a.Shell.ToggleGraph()
			a.markMenuDirty()
		},
		keymap.FormatTools: func(a *AppState) {
			if el := a.pageElement(); el != nil && a.Shell.OnDesk() {
				el.ToggleSelectionTools()
			}
		},
		keymap.QuickOpen: func(a *AppState) { a.findPage() },
		keymap.Export: func(a *AppState) {
			if id, ok := a.Shell.ExportSubject(); ok {
				a.Export(id)
			}
		},
		keymap.SheetInfo: func(a *AppState) { a.Shell.ToggleInfo() },
		keymap.EditImage: func(a *AppState) {
			if session, ed, figID, ok := a.selectedFigureOnDesk(); ok {
				a.openImageInspector(session, ed, figID)
			}
		},
		keymap.FindInSheet: func(a *AppState) {
			if !a.Shell.OnDesk() {
				a.Shell.Search()
				return
			}
			a.findInSheet()
		},
		keymap.Typewriter: func(a *AppState) {
			a.togglePresentation(appsettings.PresentationTypewriter, a.Shell.Typewriter)
		},
		keymap.Motion: func(a *AppState) {
			a.setPresentation(appsettings.PresentationMotion, !a.Product.Presentation.Motion)
		},
		keymap.StripMode: func(a *AppState) {
			a.setPresentation(appsettings.PresentationStrip, !a.Product.Presentation.StripMode)
		},
		keymap.Field:        func(a *AppState) { a.Shell.ToggleField() },
		keymap.Commands:     func(a *AppState) { a.Shell.SearchCommands() },
		keymap.Settings:     func(a *AppState) { a.Shell.ShowSettings() },
		keymap.Shortcuts:    func(a *AppState) { a.Shell.ShowShortcuts() },
		keymap.CheckUpdates: func(a *AppState) { a.checkForUpdates() },

		keymap.CheckSpelling:   func(a *AppState) { a.toggleOption(checkSpellingKey) },
		keymap.CheckGrammar:    func(a *AppState) { a.toggleOption(checkGrammarKey) },
		keymap.CorrectSpelling: func(a *AppState) { a.toggleOption(correctSpellingKey) },
		keymap.PredictSpelling: func(a *AppState) { a.toggleOption(predictSpellingKey) },
	}
	hostHandlers[keymap.ToggleFileTree] = func(a *AppState) { a.ToggleFileTree() }
	hostHandlers[keymap.ToggleTerminal] = func(a *AppState) {
		a.ToggleTerminal()
		a.markMenuDirty()
	}
	hostHandlers[keymap.NewTerminal] = func(a *AppState) {
		_, _ = a.OpenTerminal(len(a.Workspace.Columns()) > 0)
		a.markMenuDirty()
	}
	hostHandlers[keymap.NewBrowser] = func(a *AppState) {
		_, _ = a.OpenBrowser("", len(a.Workspace.Columns()) > 0)
		a.markMenuDirty()
	}
	hostHandlers[keymap.EditLink] = func(a *AppState) { a.editActiveLink() }
	hostHandlers[keymap.Unlink] = func(a *AppState) { a.unlinkActiveLink() }
	// The field answers its own verbs (shell.Verb).
	for _, id := range verbCommands {
		hostHandlers[id] = func(a *AppState) { a.Shell.DoVerb(string(id)) }
	}
}

// verbCommands are the commands the field answers.
var verbCommands = [...]keymap.CommandID{
	keymap.NewGroup, keymap.Duplicate, keymap.Rename, keymap.Pin, keymap.Trash, keymap.EmptyTrash,
	keymap.ViewList, keymap.Back, keymap.Forward, keymap.Home, keymap.ShowTrash,
}

// commandState is how a command stands now, as the menu bar shows it:
// what it is called, whether it can be done in the scene in front, and
// whether it is on. The keymap's label stands where the command says
// nothing of its own.
func (a *AppState) commandState(id keymap.CommandID, label string) shell.VerbState {
	return a.targetCommandState(a.menuTarget(nil), id, label)
}

func (a *AppState) targetCommandState(target menuTarget, id keymap.CommandID, label string) shell.VerbState {
	switch {
	case target.float != nil:
		return a.floatingCommandState(target.float, id, label)
	case target.windowless:
		switch id {
		case keymap.NewPage, keymap.OpenFile, keymap.OpenVault, keymap.Settings, keymap.Shortcuts, keymap.CheckUpdates:
			return shell.VerbState{Label: label, Enabled: true}
		}
		return shell.VerbState{Label: label}
	case target.utility:
		return shell.VerbState{Label: label}
	case target.tree:
		return a.fileTreeCommandState(id, label)
	}
	return a.mainCommandState(id, label)
}

func (a *AppState) mainCommandState(id keymap.CommandID, label string) shell.VerbState {
	sh := a.Shell
	open := len(sh.Open)
	desk := sh.OnDesk() && open > 0
	state := shell.VerbState{Label: label, Enabled: true}
	declared, _ := a.Product.Keymap.Command(id)
	switch {
	case slices.Contains(verbCommands[:], id):
		state = sh.Verb(string(id))
		if declared.Scope == keymap.ScopeLibrary && sh.OnDesk() {
			state.Enabled = false
		}
	case id == keymap.NewPageInFolder:
		state.Enabled = sh.OnDesk()
	case id == keymap.FloatPane:
		state.Enabled = desk && sh.ActiveColumn != "" && sh.FloatColumnID != nil
	case id == floatingSave:
		page, mounted := a.Workspace.Active()
		cp := a.codes[page]
		state.Enabled = desk && mounted && (a.sessions[page] != nil || cp != nil && cp.doc != nil && !cp.doc.readOnly)
	case id == keymap.ClosePage, id == keymap.SplitPage, id == keymap.SplitHorizontal, id == keymap.FormatTools:
		state.Enabled = desk
	case id == keymap.DetachTabToStrip:
		state.Enabled = desk && a.Shell != nil && a.Shell.DeskComposed()
	case id == keymap.ToggleSource:
		state.Enabled = desk
		state.Checked = desk && sh.IsSourceMode(sh.ActiveColumn)
	case id == keymap.RevealInFinder:
		_, state.Enabled = a.activeDiskPath()
	case id == keymap.UnmountVault:
		state.Enabled = a.vault != nil && len(a.vault.mgr.Vaults()) > 0
	case id == keymap.NewFromTemplate:
		state.Enabled = len(a.discoverTemplates()) > 0
	case id == keymap.ToggleTerminal:
		state.Enabled = a.Product.Toolkit.Terminal.Normalized().Enabled
		state.Checked = len(a.terminals) > 0
	case id == keymap.NewTerminal:
		state.Enabled = a.Product.Toolkit.Terminal.Normalized().Enabled
	case id == keymap.NewBrowser:
		state.Enabled = a.Product.Toolkit.Browser.Normalized().Enabled
	case id == keymap.EditLink:
		_, _, _, state.Enabled = a.activeLinkOnDesk()
		if !state.Enabled {
			_, _, state.Enabled = a.activeEditablePageOnDesk()
		}
	case id == keymap.Unlink:
		_, _, _, state.Enabled = a.activeLinkOnDesk()
	case id == keymap.ShowGraph:
		state.Enabled = true
		state.Checked = sh.GraphShown()
	case id == keymap.ToggleFileTree:
		state.Enabled = true
		state.Checked = a.fileTreeOpen()
	case id == keymap.EditCodeInIDE:
		_, _, _, state.Enabled = a.activeCodeBlockOnDesk()
	case id == keymap.CloseOthers, id == keymap.NextPage, id == keymap.PreviousPage:
		state.Enabled = desk && open > 1
	case id == keymap.Field:
		state.Label = map[bool]string{true: locales.CommandShowField(), false: locales.ShowDesk()}[desk]
		state.Enabled = desk || open > 0
	case id == keymap.Export:
		_, state.Enabled = sh.ExportSubject()
		state.Enabled = state.Enabled && a.exporting == nil
	case id == keymap.SheetInfo:
		_, state.Enabled = sh.InfoSubject()
	case id == keymap.EditImage:
		_, _, _, state.Enabled = a.selectedFigureOnDesk()
	case id == keymap.Typewriter:
		state.Checked = a.Product.Presentation.Typewriter
	case id == keymap.Motion:
		state.Checked = a.Product.Presentation.Motion
	case id == keymap.StripMode:
		state.Checked = a.Product.Presentation.StripMode
	case id == keymap.CheckSpelling:
		state.Checked = a.optionOn(checkSpellingKey)
	case id == keymap.CheckGrammar:
		state.Checked = a.optionOn(checkGrammarKey)
		state.Enabled = a.optionOn(checkSpellingKey)
	case id == keymap.CorrectSpelling:
		state.Checked = a.optionOn(correctSpellingKey)
		state.Enabled = a.optionOn(checkSpellingKey)
	case id == keymap.PredictSpelling:
		state.Checked = a.optionOn(predictSpellingKey)
		state.Enabled = a.optionOn(checkSpellingKey)
	}
	// A sheet's information shown, its own command alone puts it away.
	if a.exportWindow != nil || a.floatingSheetModal(nil) || sh.InfoShown() && id != keymap.SheetInfo {
		state.Enabled = false
	}
	return state
}

// routeCommand is the common menu, pill and keyboard entry point.
func (a *AppState) routeCommand(command keymap.CommandID) error {
	if a == nil {
		return fmt.Errorf("window: app state is unavailable")
	}
	target := a.menuTarget(nil)
	switch {
	case target.float != nil:
		a.floatingCommand(target.float, command)
		return nil
	case target.tree:
		a.runFileTreeCommand(command)
		return nil
	case target.utility:
		return nil
	}
	return a.routeMainCommand(command)
}

func (a *AppState) routeMainCommand(command keymap.CommandID) error {
	handler, ok := hostHandlers[command]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownCommand, command)
	}
	handler(a)
	return nil
}

type globalShortcut struct {
	modifiers ui.Modifiers
	key       ui.Key
	command   keymap.CommandID
}

func (a *AppState) windowShortcuts() []globalShortcut {
	km := a.Product.Keymap
	if km != nil && km == a.shortcutMap {
		return a.shortcuts
	}
	a.shortcutMap = km
	a.shortcuts = a.shortcuts[:0]
	if km == nil {
		return nil
	}
	for _, chord := range km.Chords() {
		for _, command := range km.CommandsFor(chord) {
			declared, _ := km.Command(command)
			if declared.Scope == keymap.ScopeEditing {
				continue
			}
			if primary, ok := km.ChordFor(command); a.menuItems[command] != nil && ok && chord == primary {
				continue
			}
			modifiers, key, ok := keymap.Native(chord, keymap.PlatformCurrent)
			if ok {
				a.shortcuts = append(a.shortcuts, globalShortcut{modifiers: modifiers, key: key, command: command})
			}
		}
	}
	return a.shortcuts
}

// pressedCommands runs the commands whose keys were pressed in the main
// window. A command a menu item carries takes its key through the menu, so
// it is not heard twice; an editing command is the page's, which hears
// its key itself.
func (a *AppState) pressedCommands(c *ui.Context) {
	if a.menuTarget(nil) != (menuTarget{}) {
		return
	}
	if a.menuItems[floatingSave] == nil && a.mainCommandState(floatingSave, "").Enabled {
		if mods, key, ok := keymap.Native(keymap.NewChord("s", keymap.ModifiersPrimary), keymap.PlatformCurrent); ok && c.Shortcut(mods, key) {
			_ = a.routeMainCommand(floatingSave)
		}
	}
	for _, sc := range a.windowShortcuts() {
		if !a.mainCommandState(sc.command, "").Enabled {
			continue
		}
		if c.Shortcut(sc.modifiers, sc.key) {
			if err := a.routeMainCommand(sc.command); err != nil {
				a.fail(locales.CouldntRunCommand(), err)
			}
		}
	}
}
