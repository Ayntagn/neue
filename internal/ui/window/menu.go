package window

import (
	"runtime"
	"strings"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

// MainMenu builds the application menu from the keymap's commands: every
// verb the app has stands in it, under its name, with its key, enabled
// only where it acts on what is in front (commandState), so the menu bar
// teaches the app and Help's search finds any verb. Edit's text items
// keep MyGo's roles, so text fields anywhere still cut, copy and paste.
func (a *AppState) MainMenu() *mygo.Menu {
	a.menuItems = map[keymap.CommandID]*commandItem{}
	a.menuShown = map[*mygo.MenuItem]menuShown{}
	a.menuOffers = map[vocab.CommandID]engine.Offered{}
	a.menuKeys = nil
	a.offerItems = nil
	a.undoField = nil
	command := func(id keymap.CommandID) *mygo.MenuItem {
		declared, _ := a.Product.Keymap.Command(id)
		item := &mygo.MenuItem{ID: string(id), Label: declared.Label(), Click: a.menuCommandClick(id)}
		switch id {
		case keymap.Typewriter, keymap.Motion, keymap.StripMode, keymap.ShowTrash, keymap.ViewList,
			keymap.ToggleSource, keymap.ToggleTerminal, keymap.ShowGraph, keymap.ToggleFileTree,
			keymap.CheckSpelling, keymap.CheckGrammar, keymap.CorrectSpelling, keymap.PredictSpelling:
			item.Type = mygo.MenuItemCheckbox
		}
		a.menuItems[id] = &commandItem{item: item, label: item.Label, scope: declared.Scope}
		return item
	}
	ellipsis := func(item *mygo.MenuItem) *mygo.MenuItem {
		item.Label += "…"
		c := a.menuItems[keymap.CommandID(item.ID)]
		c.label, c.ellipsis = item.Label, true
		return item
	}
	menu := mygo.NewMenu([]*mygo.MenuItem{
		{
			Role: mygo.RoleAppMenu,
			Submenu: []*mygo.MenuItem{
				{Role: mygo.RoleAbout},
				mygo.Separator(),
				ellipsis(command(keymap.CheckUpdates)),
				mygo.Separator(),
				ellipsis(command(keymap.Settings)),
				mygo.Separator(),
				{Role: mygo.RoleServices},
				mygo.Separator(),
				{Role: mygo.RoleHide},
				{Role: mygo.RoleHideOthers},
				{Role: mygo.RoleUnhide},
				mygo.Separator(),
				{Role: mygo.RoleQuit},
			},
		},
		{
			Label: locales.MenuFile(),
			Submenu: []*mygo.MenuItem{
				command(keymap.NewPage),
				command(keymap.NewPageInFolder),
				command(keymap.NewGroup),
				command(keymap.NewFromTemplate),
				mygo.Separator(),
				ellipsis(command(keymap.OpenFile)),
				ellipsis(command(keymap.OpenVault)),
				command(keymap.RevealInFinder),
				command(keymap.UnmountVault),
				mygo.Separator(),
				ellipsis(command(keymap.QuickOpen)),
				mygo.Separator(),
				command(keymap.Duplicate),
				ellipsis(command(keymap.Rename)),
				command(keymap.Pin),
				command(keymap.SheetInfo),
				mygo.Separator(),
				ellipsis(command(keymap.Export)),
				mygo.Separator(),
				command(keymap.SplitPage),
				command(keymap.SplitHorizontal),
				command(keymap.DetachTabToStrip),
				mygo.Separator(),
				command(keymap.ClosePage),
				command(keymap.CloseOthers),
				{Role: mygo.RoleClose, Label: locales.CommandCloseWindow()},
				mygo.Separator(),
				command(keymap.Trash),
				ellipsis(command(keymap.EmptyTrash)),
			},
		},
		{
			Label: locales.MenuEdit(),
			Submenu: append([]*mygo.MenuItem{
				a.fieldUndo(),
				a.fieldRedo(),
				{Role: mygo.RoleUndo},
				{Role: mygo.RoleRedo},
				mygo.Separator(),
				{Role: mygo.RoleCut},
				{Role: mygo.RoleCopy},
				{Role: mygo.RolePaste},
				{Role: mygo.RolePasteAndMatchStyle},
				{Role: mygo.RoleDelete},
				{Role: mygo.RoleSelectAll},
				mygo.Separator(),
				ellipsis(command(keymap.FindInSheet)),
			}, a.spellingMenu(command)...),
		},
		{
			Label:   locales.MenuFormat(),
			Submenu: append(a.offeredItems(), command(keymap.EditLink), command(keymap.Unlink), command(keymap.EditImage), command(keymap.EditCodeInIDE), command(keymap.FormatTools)),
		},
		{
			Label: locales.MenuView(),
			Submenu: []*mygo.MenuItem{
				command(keymap.Field),
				command(keymap.ViewList),
				command(keymap.ToggleSource),
				command(keymap.ToggleFileTree),
				command(keymap.ShowGraph),
				mygo.Separator(),
				command(keymap.ToggleTerminal),
				command(keymap.NewTerminal),
				command(keymap.NewBrowser),
				mygo.Separator(),
				command(keymap.Typewriter),
				command(keymap.Motion),
				command(keymap.StripMode),
				mygo.Separator(),
				ellipsis(command(keymap.Commands)),
				mygo.Separator(),
				{Role: mygo.RoleToggleFullScreen},
			},
		},
		{
			Label: locales.MenuGo(),
			Submenu: []*mygo.MenuItem{
				command(keymap.Back),
				command(keymap.Forward),
				mygo.Separator(),
				command(keymap.Home),
				command(keymap.ShowTrash),
				mygo.Separator(),
				command(keymap.NextPage),
				command(keymap.PreviousPage),
			},
		},
		{Role: mygo.RoleWindowMenu},
		{
			Role:  mygo.RoleHelp,
			Label: locales.MenuHelp(),
			Submenu: func() []*mygo.MenuItem {
				items := []*mygo.MenuItem{command(keymap.Shortcuts)}
				if runtime.GOOS != "darwin" {
					items = append(items, mygo.Separator(), ellipsis(command(keymap.CheckUpdates)))
				}
				return items
			}(),
		},
	})
	a.menu = menu
	a.menuDirty = true
	// The system's items keep the keys their roles gave them; they stand
	// down while recording, and come back from here.
	a.systemKeys = make(map[*mygo.MenuItem]string)
	eachMenuItem(menu, func(item *mygo.MenuItem) {
		if item.Accelerator != "" && !a.carries(item) {
			a.systemKeys[item] = item.Accelerator
		}
	})
	a.syncMenu()
	return menu
}

// menuCommandClick routes native macOS menu shortcuts to the floating File Tree
// window when it is focused (so ⌘W/⌘F/⌘⇧B never act on the background Desk),
// and otherwise executes the command on the main window.
func (a *AppState) menuCommandClick(id keymap.CommandID) func(*mygo.MenuItem, *mygo.Window) {
	return func(_ *mygo.MenuItem, w *mygo.Window) {
		if a.isFileTreeWindow(w) || a.isFileTreeFocused() {
			a.handleFileTreeMenuCommand(id, w)
			return
		}
		if id == keymap.ToggleFileTree && a.fileTreeOpen() {
			a.CloseFileTree()
			a.redraw()
			return
		}
		a.ensureMainWindowVisible()
		if err := a.routeCommand(id); err != nil {
			a.fail(locales.CouldntRunCommand(), err)
		}
		a.redraw()
	}
}

// menuClick runs fn for a menu item, in the main window, which opens
// again if it was closed (macOS keeps the app running without it). MyGo
// runs a click without a frame after it, so the windows are redrawn here,
// or the change would wait for the next event.
func (a *AppState) menuClick(fn func()) func(*mygo.MenuItem, *mygo.Window) {
	return func(_ *mygo.MenuItem, w *mygo.Window) {
		if a.isFileTreeWindow(w) || a.isFileTreeFocused() {
			return
		}
		a.ensureMainWindowVisible()
		fn()
		a.redraw()
	}
}

// commandItem is the menu's item for a keymap command: its words, as the
// menu was built in the language it shows, its scope, and its key as
// spelled for the keymap last read (menuKeys). The words change only as
// the menu is built again and the key as the keymap does, so syncMenu
// reads neither the catalog nor the keymap for them each frame.
type commandItem struct {
	item        *mygo.MenuItem
	label       string
	ellipsis    bool
	scope       keymap.Scope
	accelerator string
}

// offerItem is an item of the Format menu and the command the rules
// offer it for (vocab.SurfaceMenuBar), whose key and state it shows; its
// key is spelled as a commandItem's is.
type offerItem struct {
	item        *mygo.MenuItem
	id          vocab.CommandID
	accelerator string
}

// offeredItems are the Format menu's items for what the rules offer in
// the menu bar, a group each, each followed by a separator: built once
// from what the policies declare, each item kept in step with what is
// offered for the page in front (syncOffers).
func (a *AppState) offeredItems() []*mygo.MenuItem {
	labels := map[keymap.CommandID]string{}
	for _, c := range keymap.Declared(a.Product.Program.Catalog()) {
		labels[c.ID] = c.Label()
	}
	var out []*mygo.MenuItem
	for _, g := range a.Product.Program.Offered() {
		if g.Group.In&vocab.SurfaceMenuBar == 0 {
			continue
		}
		for _, c := range g.Commands {
			id := c.ID
			item := &mygo.MenuItem{ID: "offer-" + string(id), Label: labels[keymap.CommandID(id)], Click: a.menuClick(func() {
				if el := a.pageElement(); el != nil && a.Shell.OnDesk() {
					el.RunTool(string(id))
					a.refreshEditorChrome()
				}
			})}
			if g.Group.Shape != vocab.OfferActions {
				item.Type = mygo.MenuItemCheckbox
			}
			a.offerItems = append(a.offerItems, offerItem{item: item, id: id})
			out = append(out, item)
		}
		out = append(out, mygo.Separator())
	}
	return out
}

// menuShown is what an item was last given, so syncMenu tells the
// system only of what changed.
type menuShown struct {
	accelerator, label string
	enabled, checked   bool
}

// carries reports whether item runs one of the app's commands, whose key
// is the keymap's.
func (a *AppState) carries(item *mygo.MenuItem) bool {
	for _, held := range a.menuItems {
		if held.item == item {
			return true
		}
	}
	for _, f := range a.offerItems {
		if f.item == item {
			return true
		}
	}
	return false
}

// syncMenu gives each item its command's key, name and state for the
// scene in front: the library's keys only while the field is, so the
// page hears its own on the desk, and the Format menu's only on the
// desk. While a shortcut is being recorded every item lets go of its
// key, the system's too, so the recorder hears each chord as keys: a
// disabled item would not do, as macOS validates the edit items enabled
// and still lets them take their keys.
// menuSyncKey captures the exact state that menu items depend on so syncMenu()
// is gated and never rebuilds native macOS menus on idle animation frames.
type menuSyncKey struct {
	menuKeys        *keymap.Keymap
	desk            bool
	deskSelected    bool
	exportOpen      bool
	inspectorOpen   bool
	linkPopoverOpen bool
	infoOpen        bool
	recording       bool
	openCount       int
	activeCol       string
	activePage      string
	sourceMode      bool
	terminalOpen    bool
	graphOpen       bool
	fileTreeOpen    bool
	fileTreeFocused bool
	fileTreeMutate  bool
	fileTreeRow     fileTreeRowKind
	hasDiskFile     bool
	hasVaults       bool
	hasTemplates    bool
	typewriter      bool
	motion          bool
	fieldUndoes     bool
	undoLabel       string
	undoOK          bool
	redoLabel       string
	redoOK          bool
	chrome          chromeKey
	sessionsRev     uint64
	libraryRev      uint64
	fieldVerbHash   uint64
	spellMask       uint8
}

func (a *AppState) markMenuDirty() {
	if a != nil {
		a.menuDirty = true
	}
}

func (a *AppState) currentMenuSyncKey() menuSyncKey {
	sh := a.Shell
	desk := sh.OnDesk() && len(sh.Open) > 0 && a.exportWindow == nil && !a.imageInspectorOpen() && !a.linkPopoverOpen()
	undoLabel, undoOK := sh.CanUndo()
	redoLabel, redoOK := sh.CanRedo()
	var spellMask uint8
	if a.optionOn(checkSpellingKey) {
		spellMask |= 1
	}
	if a.optionOn(checkGrammarKey) {
		spellMask |= 2
	}
	if a.optionOn(correctSpellingKey) {
		spellMask |= 4
	}
	if a.optionOn(predictSpellingKey) {
		spellMask |= 8
	}
	_, hasDisk := a.activeDiskPath()
	hasVaults := a.vault != nil && len(a.vault.mgr.Vaults()) > 0
	hasTemplates := len(a.discoverTemplates()) > 0
	var verbHash uint64
	for i, id := range verbCommands {
		vs := sh.Verb(string(id))
		if vs.Enabled {
			verbHash |= 1 << (uint(i) * 2)
		}
		if vs.Checked {
			verbHash |= 1 << (uint(i)*2 + 1)
		}
	}
	var libRev uint64
	if a.library != nil {
		libRev = a.library.Revision()
	}
	ftFocused := a.isFileTreeFocused()
	ftRow := fileTreeRowShowAll
	if ftFocused {
		if row, ok := a.selectedFileTreeRow(); ok {
			ftRow = row.Kind
		}
	}
	return menuSyncKey{
		menuKeys:        a.Product.Keymap,
		desk:            desk,
		deskSelected:    sh.OnDesk(),
		exportOpen:      a.exportWindow != nil,
		inspectorOpen:   a.imageInspectorOpen(),
		linkPopoverOpen: a.linkPopoverOpen(),
		infoOpen:        sh.InfoShown(),
		recording:       a.recording,
		openCount:       len(sh.Open),
		activeCol:       sh.ActiveColumn,
		activePage:      sh.ActivePage,
		sourceMode:      sh.IsSourceMode(sh.ActiveColumn),
		terminalOpen:    len(a.terminals) > 0,
		graphOpen:       sh.GraphShown(),
		fileTreeOpen:    a.fileTreeOpen(),
		fileTreeFocused: ftFocused,
		fileTreeMutate:  ftFocused && a.fileTreeCommandEligible(keymap.Trash),
		fileTreeRow:     ftRow,
		hasDiskFile:     hasDisk,
		hasVaults:       hasVaults,
		hasTemplates:    hasTemplates,
		typewriter:      a.Product.Presentation.Typewriter,
		motion:          a.Product.Presentation.Motion,
		fieldUndoes:     sh.FieldUndoes() && a.exportWindow == nil,
		undoLabel:       undoLabel,
		undoOK:          undoOK,
		redoLabel:       redoLabel,
		redoOK:          redoOK,
		chrome:          a.chrome,
		sessionsRev:     a.sessionsRev,
		libraryRev:      libRev,
		fieldVerbHash:   verbHash,
		spellMask:       spellMask,
	}
}

func (a *AppState) syncMenu() {
	if a == nil || a.menu == nil || a.Shell == nil {
		return
	}
	sig := a.currentMenuSyncKey()
	if !a.menuDirty && sig == a.menuSync {
		return
	}
	a.menuSync = sig
	a.menuDirty = false
	a.menuSyncCount++
	if keys := a.Product.Keymap; a.menuKeys != keys {
		a.spellKeys(keys)
	}
	ftFocused := a.isFileTreeFocused()
	desk := a.Shell.OnDesk() && len(a.Shell.Open) > 0 && a.exportWindow == nil && !a.imageInspectorOpen() && !a.linkPopoverOpen()
	closeWindow := !desk && !ftFocused
	for id, c := range a.menuItems {
		state := a.commandState(id, c.label)
		accelerator := ""
		if !a.recording {
			if ftFocused {
				if state.Enabled && id != keymap.NewGroup {
					accelerator = c.accelerator
				}
			} else if c.scope != keymap.ScopeLibrary || !a.Shell.OnDesk() {
				if (id != keymap.ClosePage && id != keymap.NewPageInFolder) || state.Enabled {
					accelerator = c.accelerator
				}
			}
		}
		if id == keymap.ClosePage {
			c.item.SetVisible(!closeWindow)
		}
		label := state.Label
		if c.ellipsis && !strings.HasSuffix(label, "…") {
			label += "…"
		}
		a.showItem(c.item, menuShown{accelerator: accelerator, label: label, enabled: state.Enabled, checked: state.Checked})
	}
	mounted := false
	if a.Workspace != nil {
		_, mounted = a.Workspace.Mounted()
	}
	hasPage := desk && mounted && !ftFocused
	// The offered items are as the rules offer them for the page in
	// front: enabled where they can run, checked where they are on.
	offers := a.menuOffers
	clear(offers)
	if el := a.pageElement(); hasPage && el != nil {
		for _, g := range el.Editor.Engine.Offers(el.Editor.View, vocab.SurfaceMenuBar) {
			for _, o := range g.Offers {
				offers[o.Command] = o
			}
		}
	}
	for _, f := range a.offerItems {
		accelerator := ""
		if hasPage && !a.recording {
			accelerator = f.accelerator
		}
		o := offers[f.id]
		a.showItem(f.item, menuShown{accelerator: accelerator, label: f.item.Label, enabled: o.Available && hasPage, checked: o.On})
	}
	// While the field is in front, Undo and Redo are its own, named for
	// what they take back; elsewhere, the system's, which the page and
	// text fields answer.
	field := !ftFocused && a.Shell.FieldUndoes() && a.exportWindow == nil
	for _, u := range [...]struct {
		item  *mygo.MenuItem
		verb  string
		named func(string) string
		can   func() (string, bool)
		key   string
	}{
		{a.undoItem, locales.Undo(), locales.UndoAction, a.Shell.CanUndo, "CmdOrCtrl+Z"},
		{a.redoItem, locales.Redo(), locales.RedoAction, a.Shell.CanRedo, "CmdOrCtrl+Shift+Z"},
	} {
		if u.item == nil {
			continue
		}
		what, ok := u.can()
		label := u.verb
		if ok {
			label = u.named(what)
		}
		accelerator := u.key
		if !field || a.recording {
			accelerator = ""
		}
		a.showItem(u.item, menuShown{accelerator: accelerator, label: label, enabled: ok && field})
	}
	if a.undoField == nil || *a.undoField != field {
		a.undoField = &field
		for _, item := range []*mygo.MenuItem{a.undoItem, a.redoItem} {
			if item != nil {
				item.SetVisible(field)
			}
		}
		for item := range a.systemKeys {
			if item.Role == mygo.RoleUndo || item.Role == mygo.RoleRedo {
				item.SetVisible(!field)
			}
		}
	}
	for item, accelerator := range a.systemKeys {
		if item.Role == mygo.RoleClose {
			item.SetVisible(closeWindow)
			item.SetEnabled(closeWindow)
		}
		if a.recording ||
			field && (item.Role == mygo.RoleUndo || item.Role == mygo.RoleRedo) ||
			!closeWindow && item.Role == mygo.RoleClose {
			accelerator = ""
		}
		setAccelerator(item, accelerator)
	}
}

// spellKeys spells each item's key as keys binds it, and keeps keys as
// the keymap the menu read.
func (a *AppState) spellKeys(keys *keymap.Keymap) {
	spell := func(id keymap.CommandID) string {
		chord, ok := keys.ChordFor(id)
		if !ok {
			return ""
		}
		accelerator, _ := keymap.Accelerator(chord, keymap.PlatformCurrent)
		return accelerator
	}
	for id, c := range a.menuItems {
		c.accelerator = spell(id)
	}
	for i := range a.offerItems {
		a.offerItems[i].accelerator = spell(keymap.CommandID(a.offerItems[i].id))
	}
	a.menuKeys = keys
}

// fieldUndo is Edit's Undo for the field's changes.
func (a *AppState) fieldUndo() *mygo.MenuItem {
	a.undoItem = &mygo.MenuItem{ID: "field-undo", Label: locales.Undo(), Click: a.menuClick(func() { a.Shell.Undo() })}
	return a.undoItem
}

// fieldRedo is Edit's Redo for the field's changes.
func (a *AppState) fieldRedo() *mygo.MenuItem {
	a.redoItem = &mygo.MenuItem{ID: "field-redo", Label: locales.Redo(), Click: a.menuClick(func() { a.Shell.Redo() })}
	return a.redoItem
}

// showItem gives item what shown says, telling the system only what
// changed.
func (a *AppState) showItem(item *mygo.MenuItem, shown menuShown) {
	was, ok := a.menuShown[item]
	if ok && was == shown {
		return
	}
	a.menuShown[item] = shown
	setAccelerator(item, shown.accelerator)
	if !ok || was.label != shown.label {
		item.SetLabel(shown.label)
	}
	if !ok || was.enabled != shown.enabled {
		item.SetEnabled(shown.enabled)
	}
	if item.Type == mygo.MenuItemCheckbox && (!ok || was.checked != shown.checked) {
		item.SetChecked(shown.checked)
	}
}

func setAccelerator(item *mygo.MenuItem, accelerator string) {
	if item.Accelerator != accelerator {
		item.SetAccelerator(accelerator)
	}
}

// setRecording stands the menu's keys down while a shortcut is recorded,
// and setPressing while the pill takes the keys pressed as $key's value.
func (a *AppState) setRecording(recording bool) { a.recordingKey = recording; a.standKeysDown() }

func (a *AppState) setPressing(pressing bool) { a.pressingKey = pressing; a.standKeysDown() }

// standKeysDown stands the menu's keys down while anything takes them.
func (a *AppState) standKeysDown() {
	if down := a.recordingKey || a.pressingKey; a.recording != down {
		a.recording = down
		a.syncMenu()
	}
}

// reservedKey names the menu item that keeps chord for itself: a key of the
// system's items, as Quit's, which no keymap command can be given, as the
// menu would always take it first.
func (a *AppState) reservedKey(chord keymap.Chord) (string, bool) {
	if a == nil {
		return "", false
	}
	for item, accelerator := range a.systemKeys {
		if held, ok := keymap.ParseAccelerator(accelerator, keymap.PlatformCurrent); ok && held == chord {
			return item.Label, true
		}
	}
	return "", false
}

func eachMenuItem(menu *mygo.Menu, visit func(*mygo.MenuItem)) {
	eachItem(menu.Items(), visit)
}

func eachItem(items []*mygo.MenuItem, visit func(*mygo.MenuItem)) {
	for _, item := range items {
		visit(item)
		eachItem(item.Submenu, visit)
	}
}
