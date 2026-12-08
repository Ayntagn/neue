package terminal

import (
	"regexp"
	"strings"
	"unicode"
)

// AttrFlags holds cell text attributes packed into 16 bits.
type AttrFlags uint16

const (
	AttrBold AttrFlags = 1 << iota
	AttrDim
	AttrItalic
	AttrUnderline
	AttrInverse
	AttrStrikethrough
	AttrHidden
	// AttrWideSpacer marks the trailing half of a 2-cell wide (CJK/emoji) character.
	AttrWideSpacer
)

// Cell is a compact value-type grid cell with zero heap pointers (20 bytes).
type Cell struct {
	Rune   rune
	FG     Color
	BG     Color
	LinkID uint32
	Flags  AttrFlags
	Width  uint8
	_      uint8
}

// BlankCell returns an empty cell with the given foreground and background colors.
func BlankCell(fg, bg Color) Cell {
	return Cell{Rune: ' ', FG: fg, BG: bg, Width: 1}
}

// IsBlank reports whether the cell has default appearance and empty/space rune.
func (c Cell) IsBlank() bool {
	return (c.Rune == 0 || c.Rune == ' ') &&
		c.FG == DefaultColor &&
		c.BG == DefaultColor &&
		c.Flags == 0 &&
		c.LinkID == 0
}

// Row represents a single line of cells on screen or in scrollback.
type Row struct {
	Cells   []Cell
	Wrapped bool // true if this line soft-wrapped onto the next line
}

// ringScrollback stores up to maxLines trimmed scrollback lines in a ring buffer.
type ringScrollback struct {
	lines []Row
	max   int
	head  int // index of oldest line
	count int
}

func newRingScrollback(maxLines int) ringScrollback {
	if maxLines < 0 {
		maxLines = 0
	}
	return ringScrollback{max: maxLines}
}

func (rb *ringScrollback) Len() int { return rb.count }

func (rb *ringScrollback) Clear() {
	for i := range rb.lines {
		rb.lines[i] = Row{}
	}
	rb.head = 0
	rb.count = 0
}

// Push trims trailing blank cells from cells and appends a copy to the ring buffer.
func (rb *ringScrollback) Push(cells []Cell, wrapped bool) {
	if rb.max <= 0 {
		return
	}
	end := len(cells)
	for end > 0 && cells[end-1].IsBlank() {
		end--
	}
	var trimmed []Cell
	if end > 0 {
		trimmed = make([]Cell, end)
		copy(trimmed, cells[:end])
	}
	row := Row{Cells: trimmed, Wrapped: wrapped}
	if len(rb.lines) < rb.max {
		rb.lines = append(rb.lines, row)
		rb.count = len(rb.lines)
		return
	}
	rb.lines[rb.head] = row
	rb.head = (rb.head + 1) % rb.max
}

// At returns the i-th oldest line in scrollback (0 <= i < Len()).
func (rb *ringScrollback) At(i int) Row {
	if i < 0 || i >= rb.count {
		return Row{}
	}
	idx := (rb.head + i) % len(rb.lines)
	return rb.lines[idx]
}

// Snapshot is an immutable, thread-safe copy of visible terminal state for UI rendering.
type Snapshot struct {
	Cols            int
	Rows            int
	CursorRow       int
	CursorCol       int
	CursorVisible   bool
	AltScreen       bool
	BracketedPaste  bool
	AppCursorKeys   bool
	MouseTracking   bool
	MouseSGR        bool
	Title           string
	CWD             string
	ScrollbackLen   int
	Cells           []Cell // flat Rows*Cols grid for active viewport
	DirtyRows       []int  // sorted dirty row indices since last ClearDirty (or all rows)
	Generation      uint64
}

// CellAt returns the cell at (row, col) in the snapshot, or a blank cell if out of bounds.
func (s *Snapshot) CellAt(row, col int) Cell {
	if row < 0 || row >= s.Rows || col < 0 || col >= s.Cols {
		return BlankCell(DefaultColor, DefaultColor)
	}
	return s.Cells[row*s.Cols+col]
}

// LineText returns the trimmed textual content of a visible row in the snapshot.
func (s *Snapshot) LineText(row int) string {
	if row < 0 || row >= s.Rows {
		return ""
	}
	return cellsToString(s.Cells[row*s.Cols : (row+1)*s.Cols])
}

func cellsToString(cells []Cell) string {
	end := len(cells)
	for end > 0 && (cells[end-1].Rune == 0 || cells[end-1].Rune == ' ') && cells[end-1].Flags&AttrWideSpacer == 0 {
		end--
	}
	var b strings.Builder
	b.Grow(end)
	for i := 0; i < end; i++ {
		c := cells[i]
		if c.Flags&AttrWideSpacer != 0 {
			continue
		}
		if c.Rune == 0 {
			b.WriteByte(' ')
		} else {
			b.WriteRune(c.Rune)
		}
	}
	return b.String()
}

// SelectedText extracts text between (r0, c0) and (r1, c1) in active-screen coordinates
// (automatically normalizing start/end order and honoring soft-wrapped lines).
func (t *Terminal) SelectedText(r0, c0, r1, c1 int) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.selectedTextLocked(r0, c0, r1, c1)
}

func (t *Terminal) selectedTextLocked(r0, c0, r1, c1 int) string {
	if t.rows == 0 || t.cols == 0 {
		return ""
	}
	if r0 > r1 || (r0 == r1 && c0 > c1) {
		r0, c0, r1, c1 = r1, c1, r0, c0
	}
	r0 = clampInt(r0, 0, t.rows-1)
	r1 = clampInt(r1, 0, t.rows-1)
	c0 = clampInt(c0, 0, t.cols-1)
	c1 = clampInt(c1, 0, t.cols-1)

	var b strings.Builder
	for r := r0; r <= r1; r++ {
		startCol := 0
		endCol := t.cols - 1
		if r == r0 {
			startCol = c0
		}
		if r == r1 {
			endCol = c1
		}
		row := t.active.rows[r]
		slice := row.Cells[startCol : endCol+1]
		// Trim trailing spaces only on non-wrapped lines or final row.
		if r == r1 || !row.Wrapped {
			b.WriteString(cellsToString(slice))
		} else {
			for _, c := range slice {
				if c.Flags&AttrWideSpacer != 0 {
					continue
				}
				if c.Rune == 0 {
					b.WriteByte(' ')
				} else {
					b.WriteRune(c.Rune)
				}
			}
		}
		if r < r1 && !row.Wrapped {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// WordBoundsAt returns the inclusive [startCol, endCol] bounds of the word at (row, col)
// on the active screen for double-click selection.
func (t *Terminal) WordBoundsAt(row, col int) (startCol, endCol int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if row < 0 || row >= t.rows || col < 0 || col >= t.cols {
		return col, col
	}
	cells := t.active.rows[row].Cells
	if cells[col].Flags&AttrWideSpacer != 0 && col > 0 {
		col--
	}
	r := cells[col].Rune
	if r == 0 {
		r = ' '
	}
	class := wordClass(r)
	start := col
	for start > 0 {
		prev := start - 1
		if cells[prev].Flags&AttrWideSpacer != 0 && prev > 0 {
			prev--
		}
		pr := cells[prev].Rune
		if pr == 0 {
			pr = ' '
		}
		if wordClass(pr) != class {
			break
		}
		start = prev
	}
	end := col
	if cells[end].Width == 2 && end+1 < t.cols {
		end++
	}
	for end+1 < t.cols {
		next := end + 1
		nr := cells[next].Rune
		if nr == 0 {
			nr = ' '
		}
		if wordClass(nr) != class {
			break
		}
		end = next
		if cells[end].Width == 2 && end+1 < t.cols {
			end++
		}
	}
	return start, end
}

func wordClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' || r == ':' {
		return 1
	}
	return 2
}

// LinkMatch describes a clickable hyperlink, URL, or file path detected at a cell.
type LinkMatch struct {
	Kind     string // "osc8", "url", or "path"
	Target   string // URI or file path
	Row      int
	StartCol int
	EndCol   int // inclusive
}

var (
	urlPattern  = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `\)\]]+`)
	pathPattern = regexp.MustCompile(`(?:~|/|\./|\.\./)?(?:[A-Za-z0-9._-]+/)*[A-Za-z0-9._-]+\.(?:md|markdown|txt|go|rs|swift|zig|ts|tsx|js|jsx|py|json|yaml|yml|toml|html|css|sh|pdf)(?::\d+(?::\d+)?)?`)
)

// LinkAt detects an OSC 8 hyperlink, HTTP(S) URL, or local file path (including .md files)
// at active-screen position (row, col).
func (t *Terminal) LinkAt(row, col int) (LinkMatch, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if row < 0 || row >= t.rows || col < 0 || col >= t.cols {
		return LinkMatch{}, false
	}
	cells := t.active.rows[row].Cells
	if cells[col].Flags&AttrWideSpacer != 0 && col > 0 {
		col--
	}

	// 1. Explicit OSC 8 hyperlink takes priority.
	if id := cells[col].LinkID; id != 0 {
		if uri := t.linkURI(id); uri != "" {
			start := col
			for start > 0 && cells[start-1].LinkID == id {
				start--
			}
			end := col
			for end+1 < t.cols && cells[end+1].LinkID == id {
				end++
			}
			return LinkMatch{
				Kind:     "osc8",
				Target:   uri,
				Row:      row,
				StartCol: start,
				EndCol:   end,
			}, true
		}
	}

	// Build a byte-offset -> column map for this row so regex matches map cleanly
	// back to terminal cell columns even with UTF-8/wide runes.
	var sb strings.Builder
	colStart := make([]int, 0, t.cols)
	byteToCol := make([]int, 0, t.cols*2)
	for c := 0; c < t.cols; c++ {
		cell := cells[c]
		if cell.Flags&AttrWideSpacer != 0 {
			continue
		}
		r := cell.Rune
		if r == 0 {
			r = ' '
		}
		startByte := sb.Len()
		sb.WriteRune(r)
		endByte := sb.Len()
		for range endByte - startByte {
			byteToCol = append(byteToCol, c)
		}
		colStart = append(colStart, startByte)
	}
	_ = colStart
	line := sb.String()

	// 2. HTTP(S) URLs.
	for _, loc := range urlPattern.FindAllStringIndex(line, -1) {
		raw := line[loc[0]:loc[1]]
		trimmed := strings.TrimRight(raw, ".,;:!?")
		if trimmed == "" {
			continue
		}
		endByte := loc[0] + len(trimmed) - 1
		sc := byteToCol[loc[0]]
		ec := byteToCol[endByte]
		if ec < t.cols && cells[ec].Width == 2 && ec+1 < t.cols {
			ec++
		}
		if col >= sc && col <= ec {
			return LinkMatch{
				Kind:     "url",
				Target:   trimmed,
				Row:      row,
				StartCol: sc,
				EndCol:   ec,
			}, true
		}
	}

	// 3. Local file paths (including .md / code files with optional :line[:col]).
	for _, loc := range pathPattern.FindAllStringIndex(line, -1) {
		target := line[loc[0]:loc[1]]
		// Avoid matching the domain tail of an http:// URL or email address.
		if loc[0] > 0 {
			prev := line[loc[0]-1]
			if prev == '@' || (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') {
				continue
			}
		}
		sc := byteToCol[loc[0]]
		ec := byteToCol[loc[1]-1]
		if col >= sc && col <= ec {
			return LinkMatch{
				Kind:     "path",
				Target:   target,
				Row:      row,
				StartCol: sc,
				EndCol:   ec,
			}, true
		}
	}

	return LinkMatch{}, false
}

// runeWidth returns the terminal cell width of rune r (0, 1, or 2).
func runeWidth(r rune) int {
	if r == 0 {
		return 0
	}
	if r < 0x20 || (r >= 0x7F && r < 0xA0) {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		// Zero-width combining marks and format characters.
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

// isWideRune reports whether r occupies 2 cells in East Asian / Emoji monospace grids.
func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F, // Hangul Jamo init
		r == 0x2329 || r == 0x232A,
		r >= 0x2E80 && r <= 0x303E, // CJK Radicals, Kangxi, Symbols, Punctuation
		r >= 0x3040 && r <= 0xA4CF, // Hiragana, Katakana, Bopomofo, Hangul, CJK Unified, Yi
		r >= 0xAC00 && r <= 0xD7A3, // Hangul Syllables
		r >= 0xF900 && r <= 0xFAFF, // CJK Compatibility Ideographs
		r >= 0xFE10 && r <= 0xFE19, // Vertical forms
		r >= 0xFE30 && r <= 0xFE6F, // CJK Compatibility Forms
		r >= 0xFF00 && r <= 0xFF60, // Fullwidth Forms
		r >= 0xFFE0 && r <= 0xFFE6, // Fullwidth Signs
		r >= 0x1F300 && r <= 0x1FAFF, // Pictographs / Emoji
		r >= 0x20000 && r <= 0x3FFFD: // CJK Ext B..G
		return true
	}
	return false
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
