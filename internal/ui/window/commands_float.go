package window

import (
	"strings"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// Keep the contextual palette inside this host: opening the main Field's
// command search would switch windows and silently change the command target.
func (a *AppState) floatingPalette(c *ui.Context, fp *floatingPane, frame shell.PaneFrame) {
	panel := ui.Column(c).Key("float-commands").WidthPercent(100).Grow(1).MinHeight(0).
		Padding(12).Gap(4).Background(frame.Theme.Surface.Page).Role(ui.RoleGroup).Label(locales.CommandCommands())
	type paletteState struct {
		query string
		at    int
	}
	s := ui.Local(panel, "search", func() paletteState { return paletteState{} })
	panel.Children(func() {
		input := ui.TextInputBase(c.Key("float-command-search"), &s.query).
			Height(32).WidthPercent(100).PaddingX(8).Font(theme.UIFontFamily).
			TextColor(frame.Theme.Text.Default).Background(frame.Theme.Surface.Inset).
			Placeholder(locales.SearchCommands()).Label(locales.SearchCommands()).AutoFocus()
		if input.Changed() {
			s.at = 0
		}
		ids := [...]keymap.CommandID{keymap.FloatPane, keymap.FindInSheet, floatingSave, keymap.ToggleSource, keymap.FormatTools, keymap.ClosePage}
		var rows [len(ids)]struct {
			id    keymap.CommandID
			label string
		}
		n := 0
		query := strings.ToLower(strings.TrimSpace(s.query))
		for _, id := range ids {
			var label string
			if id == floatingSave {
				label = locales.CodeSave()
			} else if cmd, ok := a.Product.Keymap.Command(id); ok {
				label = cmd.Label()
			}
			state := a.floatingCommandState(fp, id, label)
			if state.Enabled && (query == "" || strings.Contains(strings.ToLower(state.Label), query)) {
				rows[n].id, rows[n].label = id, state.Label
				n++
			}
		}
		s.at = max(0, min(s.at, n-1))
		composing := input.Composing()
		input.OnTextKey(func(k ui.TextKey) bool {
			if composing || k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyEscape:
				a.floatingCommand(fp, keymap.Commands)
			case ui.KeyUp:
				s.at = max(0, s.at-1)
			case ui.KeyDown:
				s.at = max(0, min(n-1, s.at+1))
			default:
				return false
			}
			return true
		})
		if frame.Focus && !composing && c.Shortcut(0, ui.KeyEscape) {
			a.floatingCommand(fp, keymap.Commands)
			return
		}
		if n == 0 {
			components.CenteredLabel(c, locales.NoMatches(), theme.TextSmall, frame.Theme.Text.Muted)
			return
		}
		if input.Submitted() {
			a.floatingCommand(fp, rows[s.at].id)
			return
		}
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			for i, row := range rows[:n] {
				components.Button{
					Key: string(row.id), Label: row.label, Style: components.SubtleButton,
					Selected: i == s.at, Action: func() { a.floatingCommand(fp, row.id) },
				}.View(c, frame.Theme).WidthPercent(100)
			}
		})
	})
}
