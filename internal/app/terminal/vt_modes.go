package terminal

import (
	"encoding/base64"
	"net/url"
	"strconv"
	"strings"
)

func (t *Terminal) eraseDisplay(mode int) {
	s := t.active
	blank := BlankCell(DefaultColor, t.bg)
	switch mode {
	case 0: // cursor to end
		t.eraseLine(0)
		for r := s.curRow + 1; r < t.rows; r++ {
			s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
			t.markDirty(r)
		}
	case 1: // start to cursor
		for r := 0; r < s.curRow; r++ {
			s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
			t.markDirty(r)
		}
		t.eraseLine(1)
	case 2: // entire screen
		for r := 0; r < t.rows; r++ {
			s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
			t.markDirty(r)
		}
	case 3: // screen + scrollback
		if !t.altActive {
			t.scrollback.Clear()
		}
		for r := 0; r < t.rows; r++ {
			s.rows[r] = makeRow(t.cols, DefaultColor, t.bg)
			t.markDirty(r)
		}
	}
	_ = blank
}

func (t *Terminal) eraseLine(mode int) {
	s := t.active
	row := &s.rows[s.curRow]
	blank := BlankCell(DefaultColor, t.bg)
	switch mode {
	case 0: // cursor to end of line
		for c := s.curCol; c < t.cols; c++ {
			row.Cells[c] = blank
		}
		row.Wrapped = false
	case 1: // start of line to cursor (inclusive)
		for c := 0; c <= s.curCol && c < t.cols; c++ {
			row.Cells[c] = blank
		}
	case 2: // entire line
		for c := 0; c < t.cols; c++ {
			row.Cells[c] = blank
		}
		row.Wrapped = false
	}
	t.markDirty(s.curRow)
}

func (t *Terminal) deleteChars(n int) {
	s := t.active
	row := &s.rows[s.curRow]
	if n > t.cols-s.curCol {
		n = t.cols - s.curCol
	}
	copy(row.Cells[s.curCol:], row.Cells[s.curCol+n:])
	blank := BlankCell(DefaultColor, t.bg)
	for c := t.cols - n; c < t.cols; c++ {
		row.Cells[c] = blank
	}
	t.markDirty(s.curRow)
}

func (t *Terminal) insertChars(n int) {
	s := t.active
	row := &s.rows[s.curRow]
	if n > t.cols-s.curCol {
		n = t.cols - s.curCol
	}
	copy(row.Cells[s.curCol+n:], row.Cells[s.curCol:t.cols-n])
	blank := BlankCell(DefaultColor, t.bg)
	for c := s.curCol; c < s.curCol+n; c++ {
		row.Cells[c] = blank
	}
	t.markDirty(s.curRow)
}

func (t *Terminal) dispatchSGR() {
	if len(t.csiParams) == 0 {
		t.resetSGR()
		return
	}
	for i := 0; i < len(t.csiParams); i++ {
		raw := t.csiParams[i]
		// Support colon-delimited subparameters (e.g. 38:2::R:G:B or 38:5:N).
		if strings.ContainsRune(raw, ':') {
			parts := strings.Split(raw, ":")
			code, _ := strconv.Atoi(parts[0])
			if (code == 38 || code == 48) && len(parts) >= 3 {
				if c, ok := parseExtendedColorParts(parts[1:]); ok {
					if code == 38 {
						t.fg = c
					} else {
						t.bg = c
					}
					continue
				}
			}
			raw = parts[0]
		}
		code := 0
		if raw != "" {
			code, _ = strconv.Atoi(raw)
		}
		switch {
		case code == 0:
			t.resetSGR()
		case code == 1:
			t.flags |= AttrBold
		case code == 2:
			t.flags |= AttrDim
		case code == 3:
			t.flags |= AttrItalic
		case code == 4:
			t.flags |= AttrUnderline
		case code == 7:
			t.flags |= AttrInverse
		case code == 8:
			t.flags |= AttrHidden
		case code == 9:
			t.flags |= AttrStrikethrough
		case code == 21 || code == 22:
			t.flags &^= AttrBold | AttrDim
		case code == 23:
			t.flags &^= AttrItalic
		case code == 24:
			t.flags &^= AttrUnderline
		case code == 27:
			t.flags &^= AttrInverse
		case code == 28:
			t.flags &^= AttrHidden
		case code == 29:
			t.flags &^= AttrStrikethrough
		case code >= 30 && code <= 37:
			t.fg = IndexedColor(uint8(code - 30))
		case code == 38:
			if c, adv := t.parseSemicolonColor(i + 1); adv > 0 {
				t.fg = c
				i += adv
			}
		case code == 39:
			t.fg = DefaultColor
		case code >= 40 && code <= 47:
			t.bg = IndexedColor(uint8(code - 40))
		case code == 48:
			if c, adv := t.parseSemicolonColor(i + 1); adv > 0 {
				t.bg = c
				i += adv
			}
		case code == 49:
			t.bg = DefaultColor
		case code >= 90 && code <= 97:
			t.fg = IndexedColor(uint8(code - 90 + 8))
		case code >= 100 && code <= 107:
			t.bg = IndexedColor(uint8(code - 100 + 8))
		}
	}
}

func (t *Terminal) resetSGR() {
	t.fg = DefaultColor
	t.bg = DefaultColor
	t.flags = 0
}

func (t *Terminal) parseSemicolonColor(start int) (Color, int) {
	if start >= len(t.csiParams) {
		return DefaultColor, 0
	}
	mode := t.paramInt(start, -1)
	switch mode {
	case 5:
		if start+1 < len(t.csiParams) {
			idx := clampInt(t.paramInt(start+1, 0), 0, 255)
			return IndexedColor(uint8(idx)), 2
		}
	case 2:
		if start+3 < len(t.csiParams) {
			r := clampInt(t.paramInt(start+1, 0), 0, 255)
			g := clampInt(t.paramInt(start+2, 0), 0, 255)
			b := clampInt(t.paramInt(start+3, 0), 0, 255)
			return RGBColor(uint8(r), uint8(g), uint8(b)), 4
		}
	}
	return DefaultColor, 0
}

func parseExtendedColorParts(parts []string) (Color, bool) {
	if len(parts) < 2 {
		return DefaultColor, false
	}
	mode, _ := strconv.Atoi(parts[0])
	switch mode {
	case 5:
		idx, err := strconv.Atoi(parts[1])
		if err != nil {
			return DefaultColor, false
		}
		return IndexedColor(uint8(clampInt(idx, 0, 255))), true
	case 2:
		// 38:2:R:G:B or 38:2:colorspace:R:G:B
		off := 1
		if len(parts) >= 5 {
			off = 2
		}
		if len(parts) < off+3 {
			return DefaultColor, false
		}
		r, _ := strconv.Atoi(parts[off])
		g, _ := strconv.Atoi(parts[off+1])
		b, _ := strconv.Atoi(parts[off+2])
		return RGBColor(uint8(clampInt(r, 0, 255)), uint8(clampInt(g, 0, 255)), uint8(clampInt(b, 0, 255))), true
	}
	return DefaultColor, false
}

func (t *Terminal) dispatchDECPrivate(final byte) {
	if final != 'h' && final != 'l' {
		return
	}
	set := final == 'h'
	for i := range t.csiParams {
		mode := t.paramInt(i, -1)
		switch mode {
		case 1:
			t.appCursorKeys = set
		case 7:
			t.autoWrap = set
		case 25:
			t.cursorVisible = set
		case 47, 1047:
			t.setAltScreen(set, false)
		case 1049:
			t.setAltScreen(set, true)
		case 1000, 1002, 1003:
			t.mouseTracking = set
		case 1006:
			t.mouseSGR = set
		case 2004:
			t.bracketedPaste = set
		}
	}
}

func (t *Terminal) setAltScreen(enable, saveRestore bool) {
	if enable == t.altActive {
		return
	}
	if enable {
		if saveRestore {
			t.saveCursor()
		}
		t.alternate = newScreenBuf(t.cols, t.rows)
		t.active = &t.alternate
		t.altActive = true
	} else {
		t.active = &t.primary
		t.altActive = false
		if saveRestore {
			t.restoreCursor()
		}
		t.markAllDirty()
	}
}

func (t *Terminal) dispatchOSC(notify *[]func()) {
	raw := string(t.oscBuf)
	semi := strings.IndexByte(raw, ';')
	if semi < 0 {
		return
	}
	codeStr := raw[:semi]
	payload := raw[semi+1:]
	code, err := strconv.Atoi(codeStr)
	if err != nil {
		return
	}
	switch code {
	case 0, 2:
		t.title = payload
		if t.onTitle != nil {
			title := payload
			fn := t.onTitle
			*notify = append(*notify, func() { fn(title) })
		}
	case 7:
		if dir := parseOSC7(payload); dir != "" {
			t.cwd = dir
			if t.onCWD != nil {
				fn := t.onCWD
				*notify = append(*notify, func() { fn(dir) })
			}
		}
	case 8:
		// OSC 8 ; params ; uri
		idx := strings.IndexByte(payload, ';')
		if idx < 0 {
			return
		}
		uri := payload[idx+1:]
		if uri == "" {
			t.linkID = 0
		} else {
			t.linkID = t.internLink(uri)
		}
	case 52:
		// OSC 52 ; selection ; base64 (write-only, max 128 KB, reject "?" query)
		idx := strings.IndexByte(payload, ';')
		if idx < 0 || t.onClipboardCopy == nil {
			return
		}
		b64 := strings.TrimSpace(payload[idx+1:])
		if b64 == "" || b64 == "?" {
			return
		}
		if base64.StdEncoding.DecodedLen(len(b64)) > maxClipboardBytes+4 {
			return
		}
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil || len(decoded) > maxClipboardBytes {
			return
		}
		text := string(decoded)
		fn := t.onClipboardCopy
		*notify = append(*notify, func() { fn(text) })
	}
}

func parseOSC7(payload string) string {
	u, err := url.Parse(strings.TrimSpace(payload))
	if err != nil || u.Scheme != "file" {
		return ""
	}
	// url.Parse already percent-decodes u.Path once; do not double-unescape.
	return u.Path
}

func (t *Terminal) internLink(uri string) uint32 {
	if id, ok := t.linkIndex[uri]; ok {
		return id
	}
	if len(t.linksByID) >= maxLinks {
		t.pruneUnusedLinksLocked()
	}
	if t.nextLinkID == ^uint32(0) {
		return 0
	}
	t.nextLinkID++
	id := t.nextLinkID
	if t.linksByID == nil {
		t.linksByID = make(map[uint32]string)
	}
	if t.linkIndex == nil {
		t.linkIndex = make(map[string]uint32)
	}
	t.linksByID[id] = uri
	t.linkIndex[uri] = id
	return id
}

func (t *Terminal) pruneUnusedLinksLocked() {
	if len(t.linksByID) == 0 {
		return
	}
	referenced := make(map[uint32]struct{}, 64)
	if t.linkID != 0 {
		referenced[t.linkID] = struct{}{}
	}
	markScreen := func(s *screenBuf) {
		for r := range s.rows {
			for _, c := range s.rows[r].Cells {
				if c.LinkID != 0 {
					referenced[c.LinkID] = struct{}{}
				}
			}
		}
	}
	markScreen(&t.primary)
	markScreen(&t.alternate)
	for i := 0; i < t.scrollback.Len(); i++ {
		for _, c := range t.scrollback.At(i).Cells {
			if c.LinkID != 0 {
				referenced[c.LinkID] = struct{}{}
			}
		}
	}
	for id, uri := range t.linksByID {
		if _, live := referenced[id]; !live {
			delete(t.linksByID, id)
			if cur, ok := t.linkIndex[uri]; ok && cur == id {
				delete(t.linkIndex, uri)
			}
		}
	}
}

func (t *Terminal) linkURI(id uint32) string {
	if id == 0 {
		return ""
	}
	return t.linksByID[id]
}
