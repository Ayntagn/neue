package window

import (
	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// Save is the existing fixed document shortcut, not a new keymap binding.
const floatingSave keymap.CommandID = "file.save"

func (a *AppState) floatingCommandState(fp *floatingPane, id keymap.CommandID, label string) shell.VerbState {
	s := shell.VerbState{Label: label}
	if !a.ownsFloating(fp) {
		return s
	}
	page := fp.tab.SheetID
	switch id {
	case keymap.ClosePage:
		s.Label, s.Enabled = locales.CommandCloseWindow(), true
	case keymap.FloatPane:
		s.Label, s.Enabled = locales.CodeDockToDesk(), true
	case keymap.Commands:
		s.Enabled = true
	case keymap.FindInSheet:
		s.Enabled = a.codes[page] != nil || a.sessions[page] != nil && !fp.sheet.source
	case floatingSave:
		cp := a.codes[page]
		s.Enabled = a.sessions[page] != nil || cp != nil && cp.doc != nil && !cp.doc.readOnly
	case keymap.FormatTools:
		s.Enabled = a.sessions[page] != nil && !fp.sheet.source
	case keymap.ToggleSource:
		s.Enabled, s.Checked = a.sessions[page] != nil, fp.sheet.source
	}
	if s.Enabled && (a.floatingSheetModal(fp) || a.bookmarkPopoverOpenFor(fp) || id != keymap.ClosePage && a.floatingClosePending(fp)) {
		s.Enabled = false
	}
	return s
}

// floatingCommand serves native menu clicks, local bindings, and the window's
// own palette. Nothing falls through to the Field or mounted Desk column.
func (a *AppState) floatingCommand(fp *floatingPane, id keymap.CommandID) bool {
	if !a.floatingCommandState(fp, id, "").Enabled {
		return false
	}
	wasPalette := fp.palette
	if wasPalette {
		fp.palette, fp.claim = false, true
	}
	switch id {
	case keymap.ClosePage:
		a.requestFloatingClose(fp)
	case keymap.FloatPane:
		a.deferWindowAction(func() {
			if a.ownsFloating(fp) {
				if err := a.dockFloatingPane(fp); err != nil {
					a.fail(locales.CouldntRunCommand(), err)
				}
			}
		})
	case keymap.Commands:
		fp.palette = !wasPalette
	default:
		if cp := a.codes[fp.tab.SheetID]; cp != nil {
			switch id {
			case keymap.FindInSheet:
				cp.openFindFor(columnName(fp.tab.ColumnID))
			case floatingSave:
				_ = cp.save() // The editor presents its save error and retry control locally.
			}
		} else if !a.floatingSheetCommand(fp, id) {
			return false
		}
	}
	if fp.win != nil {
		fp.win.Invalidate()
	}
	return true
}

// Menu-owned primary bindings arrive through menuCommandClick; only listen
// for other bindings, so a single chord never both docks and closes a pane.
func (a *AppState) floatingShortcuts(c *ui.Context, fp *floatingPane) {
	if a.floatingClosePending(fp) {
		return
	}
	if a.menuItems[floatingSave] == nil && a.floatingCommandState(fp, floatingSave, "").Enabled {
		if mods, key, ok := keymap.Native(keymap.NewChord("s", keymap.ModifiersPrimary), keymap.PlatformCurrent); ok && c.Shortcut(mods, key) {
			a.floatingCommand(fp, floatingSave)
			return
		}
	}
	for _, sc := range a.windowShortcuts() {
		if a.floatingCommandState(fp, sc.command, "").Enabled && c.Shortcut(sc.modifiers, sc.key) {
			a.floatingCommand(fp, sc.command)
			return
		}
	}
}
