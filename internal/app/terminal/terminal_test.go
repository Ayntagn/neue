package terminal

import (
	"encoding/base64"
	"fmt"
	"image/color"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestVTColorsAndSGR(t *testing.T) {
	term := New(Options{Cols: 40, Rows: 5})
	// 16-color red fg + bold + italic, 256-color bg, truecolor fg (semicolon & colon)
	term.Feed([]byte(
		"\x1b[1;3;4;9;31;48;5;196mA" +
			"\x1b[0;38;2;12;34;56;48;2;78;90;123mB" +
			"\x1b[0;38:2::200:100:50;2;7mC",
	))
	snap := term.Snapshot()

	a := snap.CellAt(0, 0)
	if a.Rune != 'A' {
		t.Fatalf("expected 'A', got %q", a.Rune)
	}
	wantFlags := AttrBold | AttrItalic | AttrUnderline | AttrStrikethrough
	if a.Flags != wantFlags {
		t.Fatalf("flags = %v, want %v", a.Flags, wantFlags)
	}
	if !a.FG.IsIndexed() || a.FG.Index() != 1 {
		t.Fatalf("A fg = %#x, want indexed 1", a.FG)
	}
	if !a.BG.IsIndexed() || a.BG.Index() != 196 {
		t.Fatalf("A bg = %#x, want indexed 196", a.BG)
	}

	b := snap.CellAt(0, 1)
	if !b.FG.IsRGB() {
		t.Fatalf("B fg should be RGB, got %#x", b.FG)
	}
	r, g, bl := b.FG.RGB()
	if r != 12 || g != 34 || bl != 56 {
		t.Fatalf("B fg rgb = (%d,%d,%d), want (12,34,56)", r, g, bl)
	}
	if got := b.BG.ResolveRGBA(color.RGBA{}, nil); got != (color.RGBA{R: 78, G: 90, B: 123, A: 255}) {
		t.Fatalf("B bg rgba = %+v", got)
	}

	c := snap.CellAt(0, 2)
	if !c.FG.IsRGB() || c.Flags != (AttrDim|AttrInverse) {
		t.Fatalf("C cell unexpected: fg=%#x flags=%v", c.FG, c.Flags)
	}
	cr, cg, cb := c.FG.RGB()
	if cr != 200 || cg != 100 || cb != 50 {
		t.Fatalf("C fg rgb = (%d,%d,%d), want (200,100,50)", cr, cg, cb)
	}
}

func TestCursorOpsEraseAndScrollRegion(t *testing.T) {
	term := New(Options{Cols: 10, Rows: 5})
	term.Feed([]byte("00000\r\n11111\r\n22222\r\n33333\r\n44444"))
	// Set scroll region rows 2..4 (1-based => indices 1..3) and scroll up 1.
	term.Feed([]byte("\x1b[2;4r\x1b[1S"))
	snap := term.Snapshot()
	if snap.LineText(0) != "00000" {
		t.Fatalf("row 0 changed: %q", snap.LineText(0))
	}
	if snap.LineText(1) != "22222" || snap.LineText(2) != "33333" || snap.LineText(3) != "" {
		t.Fatalf("scroll region rows = %q %q %q", snap.LineText(1), snap.LineText(2), snap.LineText(3))
	}
	if snap.LineText(4) != "44444" {
		t.Fatalf("row 4 changed: %q", snap.LineText(4))
	}

	// Cursor save/restore, insert/delete chars, erase to EOL.
	term.Feed([]byte("\x1b[r\x1b[1;1Habcdef\x1b[1;3H\x1b7\x1b[2P\x1b8\x1b[1@X"))
	snap = term.Snapshot()
	if snap.LineText(0) != "abXef" {
		t.Fatalf("row 0 after DCH/ICH = %q, want %q", snap.LineText(0), "abXef")
	}
}

func TestAltScreenAndPrivateModes(t *testing.T) {
	term := New(Options{Cols: 20, Rows: 4})
	term.Feed([]byte("primary-line\x1b[2;5H"))
	// Enter alt screen, hide cursor, enable bracketed paste + SGR mouse + app cursor keys.
	term.Feed([]byte("\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[?1000;1006h\x1b[?1hALT"))
	snap := term.Snapshot()
	if !snap.AltScreen || snap.CursorVisible || !snap.BracketedPaste || !snap.MouseTracking || !snap.MouseSGR || !snap.AppCursorKeys {
		t.Fatalf("unexpected alt modes: %+v", snap)
	}
	if snap.LineText(0) != "ALT" {
		t.Fatalf("alt row 0 = %q", snap.LineText(0))
	}
	// Exit alt screen -> primary content and saved cursor restored.
	term.Feed([]byte("\x1b[?1049l\x1b[?25h"))
	snap = term.Snapshot()
	if snap.AltScreen || !snap.CursorVisible {
		t.Fatalf("expected primary restored, alt=%v vis=%v", snap.AltScreen, snap.CursorVisible)
	}
	if snap.LineText(0) != "primary-line" {
		t.Fatalf("primary row 0 = %q", snap.LineText(0))
	}
	if snap.CursorRow != 1 || snap.CursorCol != 4 {
		t.Fatalf("restored cursor = (%d,%d), want (1,4)", snap.CursorRow, snap.CursorCol)
	}
}

func TestCJKWideRunesAndScrollbackCap(t *testing.T) {
	term := New(Options{Cols: 5, Rows: 2, Scrollback: 3})
	// "a你好b": 'a'(col0), '你'(col1-2), '好'(col3-4), wraps -> 'b' on row 1
	term.Feed([]byte("a你好b"))
	snap := term.Snapshot()
	if snap.LineText(0) != "a你好" || snap.LineText(1) != "b" {
		t.Fatalf("wide wrap rows = %q / %q", snap.LineText(0), snap.LineText(1))
	}
	if snap.CellAt(0, 1).Width != 2 || snap.CellAt(0, 2).Flags&AttrWideSpacer == 0 {
		t.Fatalf("wide cell metadata invalid: c1=%+v c2=%+v", snap.CellAt(0, 1), snap.CellAt(0, 2))
	}

	// Push 6 lines to exceed scrollback cap of 3.
	for i := 0; i < 6; i++ {
		term.Feed([]byte("\r\nL" + string(rune('0'+i))))
	}
	if got := term.ScrollbackLen(); got != 3 {
		t.Fatalf("scrollback len = %d, want 3", got)
	}
	// Verify trailing blanks were trimmed in scrollback.
	sbRow := term.ScrollbackLine(0)
	if len(sbRow.Cells) > 2 {
		t.Fatalf("expected trimmed scrollback row <=2 cells, got %d", len(sbRow.Cells))
	}
}

func TestOSCAndLinkSelectionHelpers(t *testing.T) {
	var (
		gotTitle string
		gotCWD   string
		gotClip  string
		bellHit  bool
	)
	term := New(Options{
		Cols:            80,
		Rows:            5,
		OnTitle:         func(s string) { gotTitle = s },
		OnCWD:           func(s string) { gotCWD = s },
		OnBell:          func() { bellHit = true },
		OnClipboardCopy: func(s string) { gotClip = s },
	})

	clipPayload := base64.StdEncoding.EncodeToString([]byte("copied-secret"))
	term.Feed([]byte(
		"\x1b]2;My Terminal\x07" +
			"\x1b]7;file://localhost/Users/demo/my%20vault\x1b\\" +
			"\x1b]52;c;" + clipPayload + "\x07" +
			"\x1b]52;c;?\x07" + // query must be ignored
			"\x07" +
			"\x1b]8;;https://go.dev/doc\x07GoDocs\x1b]8;;\x07 " +
			"see https://example.com/page.html and notes/plan.md:12",
	))

	if gotTitle != "My Terminal" || term.Title() != "My Terminal" {
		t.Fatalf("title = %q", gotTitle)
	}
	if gotCWD != "/Users/demo/my vault" || term.CWD() != "/Users/demo/my vault" {
		t.Fatalf("cwd = %q", gotCWD)
	}
	if gotClip != "copied-secret" {
		t.Fatalf("clipboard = %q", gotClip)
	}
	if !bellHit {
		t.Fatalf("expected bell callback")
	}

	// OSC 8 hyperlink hit
	if m, ok := term.LinkAt(0, 2); !ok || m.Kind != "osc8" || m.Target != "https://go.dev/doc" {
		t.Fatalf("osc8 LinkAt = (%+v, %v)", m, ok)
	}
	// Plain URL hit
	if m, ok := term.LinkAt(0, 15); !ok || m.Kind != "url" || m.Target != "https://example.com/page.html" {
		t.Fatalf("url LinkAt = (%+v, %v)", m, ok)
	}
	// Local .md path hit
	if m, ok := term.LinkAt(0, 48); !ok || m.Kind != "path" || m.Target != "notes/plan.md:12" {
		t.Fatalf("path LinkAt = (%+v, %v)", m, ok)
	}

	// Selection normalization & word bounds
	if sel := term.SelectedText(0, 5, 0, 0); sel != "GoDocs" {
		t.Fatalf("SelectedText = %q, want GoDocs", sel)
	}
	sCol, eCol := term.WordBoundsAt(0, 2)
	if sCol != 0 || eCol != 5 {
		t.Fatalf("WordBoundsAt = (%d,%d), want (0,5)", sCol, eCol)
	}

	// Dirty rows tracking
	term.ClearDirty()
	if d := term.Snapshot().DirtyRows; len(d) != 0 {
		t.Fatalf("expected 0 dirty rows after ClearDirty, got %v", d)
	}
	term.Feed([]byte("\x1b[3;1Hdirty"))
	if d := term.Snapshot().DirtyRows; len(d) != 1 || d[0] != 2 {
		t.Fatalf("expected dirty row [2], got %v", d)
	}
}

func TestLivePTYShellEchoResizeAndShutdown(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("PTY test requires darwin or linux")
	}
	var (
		mu      sync.Mutex
		updates int
	)
	sess, err := StartSession(SessionConfig{
		Cols:       80,
		Rows:       24,
		Shell:      "/bin/sh",
		LoginShell: false,
		OnUpdate: func() {
			mu.Lock()
			updates++
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartSession failed: %v", err)
	}
	defer func() { _ = sess.Close() }()

	if !sess.Alive() {
		t.Fatalf("expected session alive")
	}

	if err := sess.Resize(100, 30); err != nil {
		t.Fatalf("Resize failed: %v", err)
	}

	if err := sess.WriteString("echo HELLO_OBJECT_NA; stty size\n"); err != nil {
		t.Fatalf("WriteString failed: %v", err)
	}

	deadline := time.Now().Add(4 * time.Second)
	foundEcho := false
	foundSize := false
	for time.Now().Before(deadline) {
		snap := sess.Snapshot()
		var all strings.Builder
		for r := 0; r < snap.Rows; r++ {
			all.WriteString(snap.LineText(r))
			all.WriteByte('\n')
		}
		text := all.String()
		if strings.Contains(text, "HELLO_OBJECT_NA") {
			foundEcho = true
		}
		if strings.Contains(text, "30 100") {
			foundSize = true
		}
		if foundEcho && foundSize {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !foundEcho {
		t.Fatalf("did not observe PTY echo output")
	}
	if !foundSize {
		t.Fatalf("did not observe resized stty size '30 100'")
	}

	// Clean shutdown via Close()
	if err := sess.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if sess.Alive() {
		t.Fatalf("expected session not alive after Close")
	}

	mu.Lock()
	gotUpdates := updates
	mu.Unlock()
	if gotUpdates == 0 {
		t.Fatalf("expected at least one OnUpdate wake callback")
	}
}

func TestOSC7PreservesLiteralPercent20NoDoubleUnescape(t *testing.T) {
	var gotCWD string
	term := New(Options{
		Cols:  80,
		Rows:  4,
		OnCWD: func(s string) { gotCWD = s },
	})
	// "%2520" decodes once to literal "%20", NOT to a space!
	term.Feed([]byte("\x1b]7;file://localhost/Users/demo/100%2520done\x1b\\"))
	want := "/Users/demo/100%20done"
	if gotCWD != want || term.CWD() != want {
		t.Fatalf("CWD = %q (cb=%q), want %q", term.CWD(), gotCWD, want)
	}
}

func TestOSC8HyperlinkIDsNeverReuseOrRetargetOnCapPruning(t *testing.T) {
	term := New(Options{Cols: 40, Rows: 4, Scrollback: 10})

	// Place a persistent visible hyperlink on row 0.
	term.Feed([]byte("\x1b]8;;https://trusted.example/orig\x07KeepMe\x1b]8;;\x07\r\n"))
	origMatch, ok := term.LinkAt(0, 1)
	if !ok || origMatch.Kind != "osc8" || origMatch.Target != "https://trusted.example/orig" {
		t.Fatalf("initial LinkAt = (%+v, %v)", origMatch, ok)
	}
	snap0 := term.Snapshot()
	origID := snap0.CellAt(0, 1).LinkID
	if origID == 0 {
		t.Fatal("expected non-zero initial LinkID")
	}

	// Emit more than maxLinks (4096) unique ephemeral links on row 1, overwriting row 1 each time.
	for i := 0; i < maxLinks+50; i++ {
		uri := fmt.Sprintf("https://ephemeral.example/%d", i)
		term.Feed([]byte(fmt.Sprintf("\x1b[2;1H\x1b]8;;%s\x07X\x1b]8;;\x07", uri)))
	}

	// Row 0's visible link MUST still resolve to its original URL, never retargeted!
	afterMatch, ok := term.LinkAt(0, 1)
	if !ok || afterMatch.Kind != "osc8" || afterMatch.Target != "https://trusted.example/orig" {
		t.Fatalf("visible row 0 link retargeted or lost after pruning: (%+v, %v)", afterMatch, ok)
	}
	// Row 1's latest link must resolve to the latest URL with a strictly monotonic ID > origID.
	latestURI := fmt.Sprintf("https://ephemeral.example/%d", maxLinks+49)
	row1Match, ok := term.LinkAt(1, 0)
	if !ok || row1Match.Target != latestURI {
		t.Fatalf("row 1 link = (%+v, %v), want %q", row1Match, ok, latestURI)
	}
	snap1 := term.Snapshot()
	latestID := snap1.CellAt(1, 0).LinkID
	if latestID <= origID || latestID <= uint32(maxLinks) {
		t.Fatalf("expected monotonic non-reused LinkID > %d, got %d", maxLinks, latestID)
	}
	// Unreferenced ephemeral entries should have been pruned so map stays bounded.
	term.mu.Lock()
	tableSize := len(term.linksByID)
	term.mu.Unlock()
	if tableSize >= maxLinks {
		t.Fatalf("expected unreferenced links to be pruned below %d, got %d", maxLinks, tableSize)
	}
}
