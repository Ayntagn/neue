package shell

import "github.com/egoist/mygo/ui"

// One column on the desk is in front, and every column shows whether it
// is alike, by how far what it holds shows (columnShows), the rest
// stepped back. It is the last that came forward: the column pressed or
// clicked, the one the keyboard went into, or the sheet that came in front
// some other way, as one opened, chosen in the switcher, or come beside
// one closed.
//
// Hovering over a column never steals the active column or keyboard focus:
// only an explicit primary pointer press/click or keyboard focus transfer
// brings another column in front. When a column is clicked, it comes in
// front (SelectColumn) without scrolling the strip, and its page takes the
// keyboard unless a field of the shell is being written in (Typing).

// followPointer notes whether the pointer moved over the desk since the
// last frame (pointed), which only it does.
func (s *State) followPointer(desk ui.Element) {
	x, y, over := desk.PointerPosition()
	at := ui.Point{X: x, Y: y}
	s.desk.pointed = over && at != s.desk.pointer
	s.desk.pointer = at
}

// inFront reports whether col, the column of, is in front, notes whether
// the keyboard is in it, and brings it in front only on explicit primary
// pointer press/click (never on hover alone).
func (s *State) inFront(col ui.Element, of deskColumn) bool {
	key := of.key()
	if col.FocusWithin() {
		s.desk.holding = key
	}
	col.ObserveInput(func(ev ui.InputEvent) {
		if ev.Kind == ui.InputPointerDown && ev.Button == 0 && key != s.desk.at && !s.desk.switcher.open && !s.desk.drag.active {
			s.pointAt(of)
		}
	})
	if col.Clicked() && key != s.desk.at && !s.desk.switcher.open && !s.desk.drag.active {
		s.pointAt(of)
	}
	return key == s.desk.at
}

// pointAt brings of in front on click/press, and gives a sheet's page the
// keyboard unless a shell field is currently being typed in.
func (s *State) pointAt(of deskColumn) {
	s.desk.at = of.key()
	if of.column != s.ActiveColumn && s.SelectColumn != nil {
		// It is where the pointer clicked: the strip stays (keepDesk).
		s.desk.front = of.column
		s.SelectColumn(of.column)
	}
	if !s.Typing() {
		s.desk.claim = of.column
	}
}

// keyboardMoved brings the column the keyboard went into in front, as the
// strip's build ends.
func (s *State) keyboardMoved() {
	if s.desk.holding != "" && s.desk.holding != s.desk.held {
		s.desk.at = s.desk.holding
	}
	s.desk.held = s.desk.holding
}
