package terminal

import (
	"fmt"
	"strconv"
	"strings"
)

func (t *Terminal) markDirty(row int) {
	if row >= 0 && row < len(t.active.dirty) {
		t.active.dirty[row] = true
	}
}

func (t *Terminal) markAllDirty() {
	t.active.dirtyAll = true
	for i := range t.active.dirty {
		t.active.dirty[i] = true
	}
}

func (t *Terminal) execControl(b byte, notify *[]func()) {
	switch b {
	case '\r':
		t.active.curCol = 0
		t.active.pending = false
	case '\n', '\v', '\f':
		t.active.pending = false
		t.indexDown()
	case '\b':
		t.active.pending = false
		if t.active.curCol > 0 {
			t.active.curCol--
		}
	case '\t':
		t.active.pending = false
		next := ((t.active.curCol / 8) + 1) * 8
		if next >= t.cols {
			next = t.cols - 1
		}
		t.active.curCol = next
	case 0x07:
		if t.onBell != nil {
			*notify = append(*notify, t.onBell)
		}
	}
}

func (t *Terminal) putRune(r rune) {
	w := runeWidth(r)
	if w == 0 {
		return
	}
	if w == 2 && t.cols < 2 {
		w = 1
	}
	s := t.active
	if s.pending {
		if t.autoWrap {
			s.rows[s.curRow].Wrapped = true
			s.curCol = 0
			s.pending = false
			t.indexDown()
		} else {
			s.curCol = t.cols - 1
			s.pending = false
		}
	}
	if w == 2 && s.curCol == t.cols-1 {
		if t.autoWrap {
			s.rows[s.curRow].Cells[s.curCol] = BlankCell(t.fg, t.bg)
			s.rows[s.curRow].Wrapped = true
			t.markDirty(s.curRow)
			s.curCol = 0
			t.indexDown()
		} else {
			return
		}
	}

	row := &s.rows[s.curRow]
	// Clear overwritten wide rune halves cleanly.
	t.clearWideOverlap(row.Cells, s.curCol)
	if w == 2 && s.curCol+1 < t.cols {
		t.clearWideOverlap(row.Cells, s.curCol+1)
	}

	row.Cells[s.curCol] = Cell{
		Rune:   r,
		FG:     t.fg,
		BG:     t.bg,
		LinkID: t.linkID,
		Flags:  t.flags,
		Width:  uint8(w),
	}
	if w == 2 && s.curCol+1 < t.cols {
		row.Cells[s.curCol+1] = Cell{
			Rune:   0,
			FG:     t.fg,
			BG:     t.bg,
			LinkID: t.linkID,
			Flags:  t.flags | AttrWideSpacer,
			Width:  0,
		}
	}
	t.markDirty(s.curRow)

	if s.curCol+w >= t.cols {
		if t.autoWrap {
			s.curCol = t.cols - 1
			s.pending = true
		} else {
			s.curCol = t.cols - 1
		}
	} else {
		s.curCol += w
	}
}

func (t *Terminal) clearWideOverlap(cells []Cell, col int) {
	if col < 0 || col >= len(cells) {
		return
	}
	if cells[col].Flags&AttrWideSpacer != 0 && col > 0 {
		cells[col-1] = BlankCell(DefaultColor, DefaultColor)
		cells[col] = BlankCell(DefaultColor, DefaultColor)
	} else if cells[col].Width == 2 && col+1 < len(cells) {
		cells[col] = BlankCell(DefaultColor, DefaultColor)
		cells[col+1] = BlankCell(DefaultColor, DefaultColor)
	}
}

func (t *Terminal) indexDown() {
	s := t.active
	if s.curRow == s.scrollBot {
		t.scrollUpRegion(s.scrollTop, s.scrollBot, 1)
	} else if s.curRow < t.rows-1 {
		s.curRow++
	}
}

func (t *Terminal) reverseIndex() {
	s := t.active
	if s.curRow == s.scrollTop {
		t.scrollDownRegion(s.scrollTop, s.scrollBot, 1)
	} else if s.curRow > 0 {
		s.curRow--
	}
}

func (t *Terminal) scrollUpRegion(top, bot, n int) {
	s := t.active
	if top < 0 {
		top = 0
	}
	if bot >= t.rows {
		bot = t.rows - 1
	}
	if top > bot || n <= 0 {
		return
	}
	height := bot - top + 1
	if n > height {
		n = height
	}
	if !t.altActive && top == 0 && bot == t.rows-1 {
		for i := 0; i < n; i++ {
			t.scrollback.Push(s.rows[top+i].Cells, s.rows[top+i].Wrapped)
		}
	}
	for r := top; r <= bot-n; r++ {
		s.rows[r] = s.rows[r+n]
		t.markDirty(r)
	}
	for r := bot - n + 1; r <= bot; r++ {
		s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
		t.markDirty(r)
	}
}

func (t *Terminal) scrollDownRegion(top, bot, n int) {
	s := t.active
	if top < 0 {
		top = 0
	}
	if bot >= t.rows {
		bot = t.rows - 1
	}
	if top > bot || n <= 0 {
		return
	}
	height := bot - top + 1
	if n > height {
		n = height
	}
	for r := bot; r >= top+n; r-- {
		s.rows[r] = s.rows[r-n]
		t.markDirty(r)
	}
	for r := top; r < top+n; r++ {
		s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
		t.markDirty(r)
	}
}

func (t *Terminal) saveCursor() {
	s := t.active
	s.saved = savedCursor{
		row:     s.curRow,
		col:     s.curCol,
		fg:      t.fg,
		bg:      t.bg,
		flags:   t.flags,
		pending: s.pending,
		valid:   true,
	}
}

func (t *Terminal) restoreCursor() {
	s := t.active
	if !s.saved.valid {
		return
	}
	s.curRow = clampInt(s.saved.row, 0, t.rows-1)
	s.curCol = clampInt(s.saved.col, 0, t.cols-1)
	s.pending = s.saved.pending
	t.fg = s.saved.fg
	t.bg = s.saved.bg
	t.flags = s.saved.flags
}

func (t *Terminal) fullReset() {
	t.primary = newScreenBuf(t.cols, t.rows)
	t.alternate = newScreenBuf(t.cols, t.rows)
	t.active = &t.primary
	t.altActive = false
	t.fg = DefaultColor
	t.bg = DefaultColor
	t.flags = 0
	t.linkID = 0
	t.pruneUnusedLinksLocked()
	t.cursorVisible = true
	t.autoWrap = true
	t.bracketedPaste = false
	t.appCursorKeys = false
	t.mouseTracking = false
	t.mouseSGR = false
}

func (t *Terminal) paramInt(idx, def int) int {
	if idx >= len(t.csiParams) || t.csiParams[idx] == "" {
		return def
	}
	raw := t.csiParams[idx]
	if colon := strings.IndexByte(raw, ':'); colon >= 0 {
		raw = raw[:colon]
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return def
	}
	return v
}

func (t *Terminal) paramPos(idx, def int) int {
	v := t.paramInt(idx, def)
	if v <= 0 {
		return def
	}
	return v
}

func (t *Terminal) dispatchCSI(final byte, notify *[]func()) {
	if t.csiPrivate == '?' {
		t.dispatchDECPrivate(final)
		return
	}
	if t.csiPrivate != 0 {
		return
	}
	s := t.active
	switch final {
	case 'A': // CUU
		s.curRow = clampInt(s.curRow-t.paramPos(0, 1), s.scrollTop, t.rows-1)
		s.pending = false
	case 'B': // CUD
		s.curRow = clampInt(s.curRow+t.paramPos(0, 1), 0, s.scrollBot)
		s.pending = false
	case 'C': // CUF
		s.curCol = clampInt(s.curCol+t.paramPos(0, 1), 0, t.cols-1)
		s.pending = false
	case 'D': // CUB
		s.curCol = clampInt(s.curCol-t.paramPos(0, 1), 0, t.cols-1)
		s.pending = false
	case 'E': // CNL
		s.curRow = clampInt(s.curRow+t.paramPos(0, 1), 0, t.rows-1)
		s.curCol = 0
		s.pending = false
	case 'F': // CPL
		s.curRow = clampInt(s.curRow-t.paramPos(0, 1), 0, t.rows-1)
		s.curCol = 0
		s.pending = false
	case 'G': // CHA
		s.curCol = clampInt(t.paramPos(0, 1)-1, 0, t.cols-1)
		s.pending = false
	case 'd': // VPA
		s.curRow = clampInt(t.paramPos(0, 1)-1, 0, t.rows-1)
		s.pending = false
	case 'H', 'f': // CUP / HVP
		s.curRow = clampInt(t.paramPos(0, 1)-1, 0, t.rows-1)
		s.curCol = clampInt(t.paramPos(1, 1)-1, 0, t.cols-1)
		s.pending = false
	case 'J': // ED
		t.eraseDisplay(t.paramInt(0, 0))
	case 'K': // EL
		t.eraseLine(t.paramInt(0, 0))
	case 'X': // ECH
		n := t.paramPos(0, 1)
		blank := BlankCell(DefaultColor, t.bg)
		for c := s.curCol; c < min(t.cols, s.curCol+n); c++ {
			s.rows[s.curRow].Cells[c] = blank
		}
		t.markDirty(s.curRow)
	case 'L': // IL
		if s.curRow >= s.scrollTop && s.curRow <= s.scrollBot {
			t.scrollDownRegion(s.curRow, s.scrollBot, t.paramPos(0, 1))
		}
	case 'M': // DL
		if s.curRow >= s.scrollTop && s.curRow <= s.scrollBot {
			t.scrollUpRegion(s.curRow, s.scrollBot, t.paramPos(0, 1))
		}
	case 'P': // DCH
		t.deleteChars(t.paramPos(0, 1))
	case '@': // ICH
		t.insertChars(t.paramPos(0, 1))
	case 'S': // SU
		t.scrollUpRegion(s.scrollTop, s.scrollBot, t.paramPos(0, 1))
	case 'T': // SD
		t.scrollDownRegion(s.scrollTop, s.scrollBot, t.paramPos(0, 1))
	case 'r': // DECSTBM
		top := t.paramPos(0, 1) - 1
		bot := t.paramPos(1, t.rows) - 1
		if top < 0 {
			top = 0
		}
		if bot >= t.rows {
			bot = t.rows - 1
		}
		if top < bot {
			s.scrollTop = top
			s.scrollBot = bot
		} else {
			s.scrollTop = 0
			s.scrollBot = t.rows - 1
		}
		s.curRow = 0
		s.curCol = 0
		s.pending = false
	case 'm': // SGR
		t.dispatchSGR()
	case 's': // SCOSC
		t.saveCursor()
	case 'u': // SCORC
		t.restoreCursor()
	case 'n': // DSR
		if t.onReply != nil {
			switch t.paramInt(0, 0) {
			case 5:
				reply := []byte("\x1b[0n")
				fn := t.onReply
				*notify = append(*notify, func() { fn(reply) })
			case 6:
				reply := []byte(fmt.Sprintf("\x1b[%d;%dR", s.curRow+1, s.curCol+1))
				fn := t.onReply
				*notify = append(*notify, func() { fn(reply) })
			}
		}
	case 'c': // DA
		if t.onReply != nil {
			reply := []byte("\x1b[?1;2c")
			fn := t.onReply
			*notify = append(*notify, func() { fn(reply) })
		}
	}
}
