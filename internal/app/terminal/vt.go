package terminal

import (
	"sync"
	"unicode/utf8"
)

const (
	defaultScrollback = 5000
	maxOSCBytes       = 192 * 1024 // accommodates 128 KB base64-encoded OSC 52
	maxClipboardBytes = 128 * 1024
	maxLinks          = 4096
)

type vtState uint8

const (
	stateGround vtState = iota
	stateEscape
	stateEscapeIntermediate
	stateCSIEntry
	stateCSIParam
	stateCSIIntermediate
	stateCSIIgnore
	stateOSCString
	stateOSCEsc
	stateDCSIgnore
	stateDCSEsc
)

type savedCursor struct {
	row, col int
	fg, bg   Color
	flags    AttrFlags
	pending  bool
	valid    bool
}

type screenBuf struct {
	rows       []Row
	curRow     int
	curCol     int
	pending    bool // deferred wrap at right margin
	scrollTop  int
	scrollBot  int // inclusive
	saved      savedCursor
	dirty      []bool
	dirtyAll   bool
}

func newScreenBuf(cols, rows int) screenBuf {
	s := screenBuf{
		rows:      make([]Row, rows),
		scrollTop: 0,
		scrollBot: rows - 1,
		dirty:     make([]bool, rows),
		dirtyAll:  true,
	}
	for i := range rows {
		s.rows[i] = makeRow(cols, DefaultColor, DefaultColor)
		s.dirty[i] = true
	}
	return s
}

func makeRow(cols int, fg, bg Color) Row {
	cells := make([]Cell, cols)
	blank := BlankCell(fg, bg)
	for i := range cells {
		cells[i] = blank
	}
	return Row{Cells: cells}
}

// Options configures a Terminal instance.
type Options struct {
	Cols            int
	Rows            int
	Scrollback      int // defaults to 5000 if <= 0 (use -1 for 0 scrollback)
	OnUpdate        func()
	OnTitle         func(string)
	OnCWD           func(string)
	OnBell          func()
	OnClipboardCopy func(string)
	OnReply         func([]byte)
}

// Terminal is a thread-safe VT100/xterm-256color/truecolor terminal state machine.
type Terminal struct {
	mu sync.Mutex

	cols int
	rows int

	primary    screenBuf
	alternate  screenBuf
	active     *screenBuf
	altActive  bool
	scrollback ringScrollback

	// Current pen style
	fg     Color
	bg     Color
	flags  AttrFlags
	linkID uint32

	// Terminal modes
	cursorVisible  bool
	autoWrap       bool
	bracketedPaste bool
	appCursorKeys  bool
	mouseTracking  bool
	mouseSGR       bool

	// Metadata
	title string
	cwd   string

	// OSC 8 hyperlink table (monotonically increasing non-reused IDs; 0 means none)
	nextLinkID uint32
	linksByID  map[uint32]string
	linkIndex  map[string]uint32

	// Parser state
	state      vtState
	utf8Buf    [4]byte
	utf8Len    int
	csiPrivate byte
	csiInterm  byte
	csiParams  []string
	csiCur     []byte
	oscBuf     []byte

	// Change generation & callbacks
	generation      uint64
	onUpdate        func()
	onTitle         func(string)
	onCWD           func(string)
	onBell          func()
	onClipboardCopy func(string)
	onReply         func([]byte)
}

// New creates a new Terminal with the given options.
func New(opts Options) *Terminal {
	cols := opts.Cols
	if cols <= 0 {
		cols = 80
	}
	rows := opts.Rows
	if rows <= 0 {
		rows = 24
	}
	sb := opts.Scrollback
	if sb == 0 {
		sb = defaultScrollback
	} else if sb < 0 {
		sb = 0
	}
	t := &Terminal{
		cols:            cols,
		rows:            rows,
		primary:         newScreenBuf(cols, rows),
		alternate:       newScreenBuf(cols, rows),
		scrollback:      newRingScrollback(sb),
		cursorVisible:   true,
		autoWrap:        true,
		linksByID:       make(map[uint32]string),
		linkIndex:       make(map[string]uint32),
		onUpdate:        opts.OnUpdate,
		onTitle:         opts.OnTitle,
		onCWD:           opts.OnCWD,
		onBell:          opts.OnBell,
		onClipboardCopy: opts.OnClipboardCopy,
		onReply:         opts.OnReply,
	}
	t.active = &t.primary
	return t
}

// Feed processes raw bytes from a PTY or test input stream.
func (t *Terminal) Feed(p []byte) {
	if len(p) == 0 {
		return
	}
	var notify []func()
	t.mu.Lock()
	for _, b := range p {
		t.feedByte(b, &notify)
	}
	t.generation++
	onUpdate := t.onUpdate
	t.mu.Unlock()

	for _, fn := range notify {
		fn()
	}
	if onUpdate != nil {
		onUpdate()
	}
}

// Resize resizes both primary and alternate screens while preserving visible content.
func (t *Terminal) Resize(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	t.mu.Lock()
	if cols == t.cols && rows == t.rows {
		t.mu.Unlock()
		return
	}
	t.resizeScreen(&t.primary, cols, rows, true)
	t.resizeScreen(&t.alternate, cols, rows, false)
	t.cols = cols
	t.rows = rows
	t.generation++
	onUpdate := t.onUpdate
	t.mu.Unlock()
	if onUpdate != nil {
		onUpdate()
	}
}

func (t *Terminal) resizeScreen(s *screenBuf, cols, rows int, pushOverflow bool) {
	oldRows := len(s.rows)
	// If shrinking vertically and cursor would fall below new bottom, push top rows to scrollback.
	if rows < oldRows && s.curRow >= rows {
		shift := s.curRow - (rows - 1)
		if shift > oldRows-rows {
			shift = oldRows - rows
		}
		if pushOverflow {
			for i := 0; i < shift; i++ {
				t.scrollback.Push(s.rows[i].Cells, s.rows[i].Wrapped)
			}
		}
		copy(s.rows, s.rows[shift:])
		s.rows = s.rows[:oldRows-shift]
		s.curRow -= shift
	}

	next := make([]Row, rows)
	for r := 0; r < rows; r++ {
		nr := makeRow(cols, DefaultColor, DefaultColor)
		if r < len(s.rows) {
			n := min(cols, len(s.rows[r].Cells))
			copy(nr.Cells[:n], s.rows[r].Cells[:n])
			// Avoid leaving an orphaned leading half of a wide rune on the right edge.
			if n == cols && cols > 0 && nr.Cells[cols-1].Width == 2 {
				nr.Cells[cols-1] = BlankCell(DefaultColor, DefaultColor)
			}
			nr.Wrapped = s.rows[r].Wrapped && cols == t.cols
		}
		next[r] = nr
	}
	s.rows = next
	s.curRow = clampInt(s.curRow, 0, rows-1)
	s.curCol = clampInt(s.curCol, 0, cols-1)
	s.pending = false
	s.scrollTop = 0
	s.scrollBot = rows - 1
	s.dirty = make([]bool, rows)
	for i := range s.dirty {
		s.dirty[i] = true
	}
	s.dirtyAll = true
}

// Snapshot returns an immutable copy of the active terminal grid and state.
func (t *Terminal) Snapshot() Snapshot {
	t.mu.Lock()
	defer t.mu.Unlock()
	cells := make([]Cell, t.rows*t.cols)
	var dirty []int
	for r := 0; r < t.rows; r++ {
		copy(cells[r*t.cols:(r+1)*t.cols], t.active.rows[r].Cells)
		if t.active.dirtyAll || t.active.dirty[r] {
			dirty = append(dirty, r)
		}
	}
	return Snapshot{
		Cols:           t.cols,
		Rows:           t.rows,
		CursorRow:      t.active.curRow,
		CursorCol:      t.active.curCol,
		CursorVisible:  t.cursorVisible,
		AltScreen:      t.altActive,
		BracketedPaste: t.bracketedPaste,
		AppCursorKeys:  t.appCursorKeys,
		MouseTracking:  t.mouseTracking,
		MouseSGR:       t.mouseSGR,
		Title:          t.title,
		CWD:            t.cwd,
		ScrollbackLen:  t.scrollback.Len(),
		Cells:          cells,
		DirtyRows:      dirty,
		Generation:     t.generation,
	}
}

// ClearDirty resets dirty-row tracking after the UI has painted.
func (t *Terminal) ClearDirty() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.active.dirtyAll = false
	for i := range t.active.dirty {
		t.active.dirty[i] = false
	}
}

// ScrollbackLen returns the number of lines currently retained in scrollback.
func (t *Terminal) ScrollbackLen() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.scrollback.Len()
}

// ScrollbackLine returns a copy of the i-th oldest line in scrollback.
func (t *Terminal) ScrollbackLine(i int) Row {
	t.mu.Lock()
	defer t.mu.Unlock()
	r := t.scrollback.At(i)
	if len(r.Cells) == 0 {
		return Row{Wrapped: r.Wrapped}
	}
	cp := make([]Cell, len(r.Cells))
	copy(cp, r.Cells)
	return Row{Cells: cp, Wrapped: r.Wrapped}
}

// Title returns the latest OSC 0/2 window title.
func (t *Terminal) Title() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.title
}

// CWD returns the latest OSC 7 working directory.
func (t *Terminal) CWD() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cwd
}

// BracketedPaste reports whether DEC mode 2004 is enabled.
func (t *Terminal) BracketedPaste() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.bracketedPaste
}

// feedByte advances the Paul Williams VT state machine by one byte.
func (t *Terminal) feedByte(b byte, notify *[]func()) {
	// Anywhere-transitions for CAN/SUB/ESC (except inside OSC/DCS escape handling).
	if b == 0x18 || b == 0x1A {
		t.utf8Len = 0
		t.state = stateGround
		return
	}
	if b == 0x1B && t.state != stateOSCString && t.state != stateDCSIgnore {
		t.utf8Len = 0
		t.state = stateEscape
		return
	}

	switch t.state {
	case stateGround:
		t.handleGround(b, notify)
	case stateEscape:
		t.handleEscape(b)
	case stateEscapeIntermediate:
		if b >= 0x30 && b <= 0x7E {
			t.state = stateGround
		}
	case stateCSIEntry:
		t.handleCSIEntry(b, notify)
	case stateCSIParam:
		t.handleCSIParam(b, notify)
	case stateCSIIntermediate:
		if b >= 0x40 && b <= 0x7E {
			t.state = stateGround
		} else if b < 0x20 {
			t.execControl(b, notify)
		}
	case stateCSIIgnore:
		if b >= 0x40 && b <= 0x7E {
			t.state = stateGround
		}
	case stateOSCString:
		if b == 0x07 {
			t.dispatchOSC(notify)
			t.state = stateGround
		} else if b == 0x1B {
			t.state = stateOSCEsc
		} else if len(t.oscBuf) < maxOSCBytes {
			t.oscBuf = append(t.oscBuf, b)
		}
	case stateOSCEsc:
		if b == '\\' {
			t.dispatchOSC(notify)
			t.state = stateGround
		} else {
			t.dispatchOSC(notify)
			t.state = stateEscape
			t.handleEscape(b)
		}
	case stateDCSIgnore:
		if b == 0x07 {
			t.state = stateGround
		} else if b == 0x1B {
			t.state = stateDCSEsc
		}
	case stateDCSEsc:
		if b == '\\' {
			t.state = stateGround
		} else {
			t.state = stateDCSIgnore
		}
	}
}

func (t *Terminal) handleGround(b byte, notify *[]func()) {
	if b < 0x20 || b == 0x7F {
		t.utf8Len = 0
		t.execControl(b, notify)
		return
	}
	if b < 0x80 && t.utf8Len == 0 {
		t.putRune(rune(b))
		return
	}
	// Multi-byte UTF-8 assembly.
	if b&0xC0 != 0x80 {
		t.utf8Len = 0
	}
	t.utf8Buf[t.utf8Len] = b
	t.utf8Len++
	if utf8.FullRune(t.utf8Buf[:t.utf8Len]) {
		r, _ := utf8.DecodeRune(t.utf8Buf[:t.utf8Len])
		t.utf8Len = 0
		if r != utf8.RuneError {
			t.putRune(r)
		}
	} else if t.utf8Len >= len(t.utf8Buf) {
		t.utf8Len = 0
	}
}

func (t *Terminal) handleEscape(b byte) {
	switch b {
	case '[':
		t.csiPrivate = 0
		t.csiInterm = 0
		t.csiParams = t.csiParams[:0]
		t.csiCur = t.csiCur[:0]
		t.state = stateCSIEntry
	case ']':
		t.oscBuf = t.oscBuf[:0]
		t.state = stateOSCString
	case 'P', '_', '^', 'X':
		t.state = stateDCSIgnore
	case '7':
		t.saveCursor()
		t.state = stateGround
	case '8':
		t.restoreCursor()
		t.state = stateGround
	case 'D': // IND
		t.indexDown()
		t.state = stateGround
	case 'M': // RI
		t.reverseIndex()
		t.state = stateGround
	case 'E': // NEL
		t.active.curCol = 0
		t.active.pending = false
		t.indexDown()
		t.state = stateGround
	case 'c': // RIS full reset
		t.fullReset()
		t.state = stateGround
	case '(', ')', '*', '+', '#':
		t.state = stateEscapeIntermediate
	default:
		if b >= 0x20 && b <= 0x2F {
			t.state = stateEscapeIntermediate
		} else {
			t.state = stateGround
		}
	}
}

func (t *Terminal) handleCSIEntry(b byte, notify *[]func()) {
	switch {
	case b < 0x20:
		t.execControl(b, notify)
	case b == '?' || b == '>' || b == '=' || b == '<':
		t.csiPrivate = b
		t.state = stateCSIParam
	case (b >= '0' && b <= '9') || b == ';' || b == ':':
		t.state = stateCSIParam
		t.handleCSIParam(b, notify)
	case b >= 0x20 && b <= 0x2F:
		t.csiInterm = b
		t.state = stateCSIIntermediate
	case b >= 0x40 && b <= 0x7E:
		t.dispatchCSI(b, notify)
		t.state = stateGround
	default:
		t.state = stateCSIIgnore
	}
}

func (t *Terminal) handleCSIParam(b byte, notify *[]func()) {
	switch {
	case b < 0x20:
		t.execControl(b, notify)
	case (b >= '0' && b <= '9') || b == ':':
		if len(t.csiCur) < 32 {
			t.csiCur = append(t.csiCur, b)
		}
	case b == ';':
		t.csiParams = append(t.csiParams, string(t.csiCur))
		t.csiCur = t.csiCur[:0]
	case b >= 0x20 && b <= 0x2F:
		if len(t.csiCur) > 0 || len(t.csiParams) > 0 {
			t.csiParams = append(t.csiParams, string(t.csiCur))
			t.csiCur = t.csiCur[:0]
		}
		t.csiInterm = b
		t.state = stateCSIIntermediate
	case b >= 0x40 && b <= 0x7E:
		if len(t.csiCur) > 0 || len(t.csiParams) > 0 {
			t.csiParams = append(t.csiParams, string(t.csiCur))
			t.csiCur = t.csiCur[:0]
		}
		t.dispatchCSI(b, notify)
		t.state = stateGround
	default:
		t.state = stateCSIIgnore
	}
}
