package window

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"

	"github.com/caelyreth/incipit/internal/app/cli"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/terminal"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

var (
	starfieldTermBG     = color.RGBA{R: 0x17, G: 0x17, B: 0x16, A: 0xFF}
	starfieldTermFG     = color.RGBA{R: 0xD9, G: 0xD6, B: 0xCF, A: 0xFF}
	starfieldTermCursor = ui.Color{R: 0xD7, G: 0xA6, B: 0x5F, A: 0xFF}
	starfieldTermANSI   = [16]color.RGBA{
		{R: 0x26, G: 0x26, B: 0x24, A: 0xFF}, {R: 0xC8, G: 0x6A, B: 0x5E, A: 0xFF},
		{R: 0x7A, G: 0xA3, B: 0x73, A: 0xFF}, {R: 0xD7, G: 0xA6, B: 0x5F, A: 0xFF},
		{R: 0x6E, G: 0x94, B: 0xB8, A: 0xFF}, {R: 0xA8, G: 0x80, B: 0xB3, A: 0xFF},
		{R: 0x68, G: 0xA6, B: 0xA3, A: 0xFF}, {R: 0xC8, G: 0xC4, B: 0xBC, A: 0xFF},
		{R: 0x66, G: 0x64, B: 0x5E, A: 0xFF}, {R: 0xDC, G: 0x85, B: 0x79, A: 0xFF},
		{R: 0x94, G: 0xBA, B: 0x8D, A: 0xFF}, {R: 0xE6, G: 0xBC, B: 0x7D, A: 0xFF},
		{R: 0x8B, G: 0xAE, B: 0xCF, A: 0xFF}, {R: 0xBE, G: 0x99, B: 0xC8, A: 0xFF},
		{R: 0x84, G: 0xBE, B: 0xBB, A: 0xFF}, {R: 0xEE, G: 0xEB, B: 0xE4, A: 0xFF},
	}

	daybreakTermBG     = color.RGBA{R: 0xFA, G: 0xF9, B: 0xF6, A: 0xFF}
	daybreakTermFG     = color.RGBA{R: 0x2E, G: 0x2C, B: 0x28, A: 0xFF}
	daybreakTermCursor = ui.Color{R: 0xB5, G: 0x7C, B: 0x2E, A: 0xFF}
	daybreakTermANSI   = [16]color.RGBA{
		{R: 0x2E, G: 0x2C, B: 0x28, A: 0xFF}, {R: 0xA8, G: 0x39, B: 0x2E, A: 0xFF},
		{R: 0x35, G: 0x70, B: 0x3A, A: 0xFF}, {R: 0x8E, G: 0x62, B: 0x18, A: 0xFF},
		{R: 0x2D, G: 0x5B, B: 0x8E, A: 0xFF}, {R: 0x7A, G: 0x43, B: 0x88, A: 0xFF},
		{R: 0x24, G: 0x6E, B: 0x70, A: 0xFF}, {R: 0x78, G: 0x75, B: 0x6E, A: 0xFF},
		{R: 0x68, G: 0x65, B: 0x5F, A: 0xFF}, {R: 0xC2, G: 0x4A, B: 0x3E, A: 0xFF},
		{R: 0x43, G: 0x84, B: 0x48, A: 0xFF}, {R: 0xA6, G: 0x73, B: 0x1F, A: 0xFF},
		{R: 0x3B, G: 0x6F, B: 0xA6, A: 0xFF}, {R: 0x91, G: 0x52, B: 0xA0, A: 0xFF},
		{R: 0x2D, G: 0x82, B: 0x85, A: 0xFF}, {R: 0x1E, G: 0x1D, B: 0x1A, A: 0xFF},
	}
)

type terminalPane struct {
	app          *AppState
	pageID       workspace.PageID
	mu           sync.Mutex
	session      *terminal.Session
	title               string
	cwd                 string
	initialDir          string
	exited              bool
	exitCode            int
	startErr            error
	confirmClosePending bool
	suppressSpaceText   bool
	cols, rows          int
	cellW, cellH        float32
	fontSize            float32
	scrollOffset        int
	selecting           bool
	hasSel              bool
	selR0, selC0        int // stored in logical buffer-row coordinates [0 .. ScrollbackLen+Rows-1]
	selR1, selC1        int
	markedText          string
	imeClient           *terminalIMEClient
}

func (tp *terminalPane) Title() string {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if s := strings.TrimSpace(tp.title); s != "" {
		return s
	}
	if tp.cwd != "" {
		if base := filepath.Base(tp.cwd); base != "" && base != "." && base != "/" {
			return base
		}
	}
	return locales.TerminalTitle()
}

func (tp *terminalPane) sessionSnapshot() terminal.Snapshot {
	tp.mu.Lock()
	s := tp.session
	tp.mu.Unlock()
	if s == nil {
		return terminal.Snapshot{}
	}
	return s.Snapshot()
}

func (tp *terminalPane) hasForegroundChild() bool {
	tp.mu.Lock()
	s := tp.session
	tp.mu.Unlock()
	return s != nil && s.HasForegroundChild()
}

func (tp *terminalPane) close() {
	tp.mu.Lock()
	s := tp.session
	tp.session = nil
	tp.mu.Unlock()
	if s != nil {
		_ = s.Close()
	}
}

func (tp *terminalPane) setConfirmClosePending(v bool) {
	tp.mu.Lock()
	tp.confirmClosePending = v
	tp.mu.Unlock()
}

func (tp *terminalPane) isConfirmClosePending() bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	return tp.confirmClosePending
}

func (tp *terminalPane) consumeSuppressedSpace() bool {
	tp.mu.Lock()
	defer tp.mu.Unlock()
	if tp.suppressSpaceText {
		tp.suppressSpaceText = false
		return true
	}
	return false
}

func (tp *terminalPane) start(startDir string) error {
	cfg := tp.app.Product.Toolkit.Terminal.Normalized()
	if strings.TrimSpace(startDir) == "" {
		startDir = tp.app.resolveTerminalStartDir()
	}
	tp.mu.Lock()
	cols, rows := tp.cols, tp.rows
	if cols < 20 {
		cols = 80
	}
	if rows < 5 {
		rows = 24
	}
	tp.initialDir = startDir
	tp.cwd = startDir
	tp.exited = false
	tp.exitCode = -1
	tp.startErr = nil
	tp.confirmClosePending = false
	tp.scrollOffset = 0
	tp.hasSel = false
	tp.selecting = false
	tp.mu.Unlock()

	extraEnv := tp.shellEnv()
	sess, err := terminal.StartSession(terminal.SessionConfig{
		Cols:       cols,
		Rows:       rows,
		Scrollback: cfg.Scrollback,
		Shell:      cfg.Shell,
		LoginShell: cfg.LoginShell,
		StartDir:   startDir,
		Env:        extraEnv,
		OnUpdate:   tp.app.wakeNonBlocking,
		OnTitle: func(title string) {
			tp.mu.Lock()
			tp.title = title
			tp.mu.Unlock()
			tp.app.wakeNonBlocking()
		},
		OnCWD: func(cwd string) {
			tp.mu.Lock()
			tp.cwd = cwd
			tp.mu.Unlock()
			tp.app.wakeNonBlocking()
		},
		OnClipboardCopy: func(text string) {
			tp.app.writeClipboardText(text)
		},
		OnExit: func(code int, _ error) {
			tp.mu.Lock()
			tp.exited = true
			tp.exitCode = code
			tp.confirmClosePending = false
			tp.mu.Unlock()
			tp.app.wakeNonBlocking()
		},
	})
	tp.mu.Lock()
	if err != nil {
		tp.startErr = err
		tp.exited = true
		tp.mu.Unlock()
		return err
	}
	tp.session = sess
	tp.mu.Unlock()
	return nil
}

func (tp *terminalPane) shellEnv() []string {
	var env []string
	if tp.pageID != 0 {
		env = append(env, cli.EnvTerminalPage+"="+sheetName(tp.pageID))
	}
	if tp.app != nil && tp.app.vault != nil && strings.TrimSpace(tp.app.vault.dataDir) != "" {
		env = append(env, storage.HomeVariable+"="+tp.app.vault.dataDir)
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if strings.EqualFold(filepath.Base(exe), "neue") || strings.EqualFold(filepath.Base(exe), "neue.exe") {
			if entry := terminal.AppendPathEntry(filepath.Dir(exe)); entry != "" {
				env = append(env, entry)
			}
		}
	}
	return env
}

func (tp *terminalPane) restart() {
	tp.mu.Lock()
	dir := tp.cwd
	if dir == "" {
		dir = tp.initialDir
	}
	tp.mu.Unlock()
	tp.close()
	_ = tp.start(dir)
	tp.app.redraw()
}

func (a *AppState) resolveTerminalStartDir() string {
	cfg := a.Product.Toolkit.Terminal.Normalized()
	noteDir := ""
	if sess, _, ok := a.activeSession(); ok && a.isDiskSession(sess) && sess.diskPath != "" {
		noteDir = filepath.Dir(sess.diskPath)
	}
	vaultRoot := a.activeVaultRoot()
	home, _ := os.UserHomeDir()
	switch cfg.StartDir {
	case appsettings.TerminalStartDirVault:
		for _, d := range []string{vaultRoot, noteDir, home} {
			if d != "" {
				return d
			}
		}
	case appsettings.TerminalStartDirHome:
		if home != "" {
			return home
		}
	default:
		for _, d := range []string{noteDir, vaultRoot, home} {
			if d != "" {
				return d
			}
		}
	}
	return "."
}

func (a *AppState) openCustomDeskPage(sess workspace.Session, splitBeside bool) (workspace.PageID, error) {
	return a.openCustomDeskPageAxis(sess, splitBeside, workspace.AxisHorizontal)
}

func (a *AppState) openCustomDeskPageAxis(sess workspace.Session, splitBeside bool, axis workspace.SplitAxis) (workspace.PageID, error) {
	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil {
			a.Workspace.SetTree(shellTree)
		}
	}
	pageID, err := a.Workspace.CreatePageFrom(func(workspace.PageID) (workspace.Session, error) {
		return sess, nil
	})
	if err != nil {
		return 0, err
	}
	stripPref := a.stripModeEnabled()
	restoreTree := false
	if splitBeside {
		if paneID, ok := a.Workspace.FrontPane(); ok {
			if axis == workspace.AxisVertical {
				_, _, err = a.Workspace.SplitVertical(paneID, pageID)
			} else if stripPref || a.Workspace.PaneInStrip(paneID) {
				_, _, err = a.Workspace.SlideSheet(paneID, pageID, false)
			} else {
				_, _, err = a.Workspace.SplitHorizontal(paneID, pageID)
			}
			restoreTree = true
		} else {
			err = a.Workspace.Open(pageID)
			restoreTree = true
		}
	} else if stripPref {
		if paneID, ok := a.Workspace.FrontPane(); ok {
			_, _, err = a.Workspace.SlideSheet(paneID, pageID, false)
		} else {
			err = a.Workspace.Open(pageID)
		}
		restoreTree = true
	} else {
		err = a.Workspace.Open(pageID)
	}
	if err != nil {
		return 0, err
	}
	a.selectMounted()
	if a.Shell != nil {
		if restoreTree {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
		}
		a.Shell.ShowDesk()
	}
	a.markMenuDirty()
	a.redraw()
	return pageID, nil
}

// OpenTerminal spawns a new integrated terminal pane on the Desk.
func (a *AppState) OpenTerminal(splitBeside bool) (workspace.PageID, error) {
	return a.openTerminalWithAxis(splitBeside, workspace.AxisHorizontal)
}

func (a *AppState) openTerminalWithAxis(splitBeside bool, axis workspace.SplitAxis) (workspace.PageID, error) {
	if a == nil || a.Workspace == nil {
		return 0, fmt.Errorf("window: workspace unavailable")
	}
	if !a.Product.Toolkit.Terminal.Normalized().Enabled {
		return 0, fmt.Errorf("window: terminal disabled")
	}
	// Capture the start directory BEFORE mounting the new terminal pane so the
	// previously active note's directory is preserved.
	startDir := a.resolveTerminalStartDir()
	tp := &terminalPane{app: a, cols: 80, rows: 24, exitCode: -1, initialDir: startDir}
	tp.imeClient = &terminalIMEClient{tp: tp}
	pageID, err := a.openCustomDeskPageAxis(tp, splitBeside, axis)
	if err != nil {
		return 0, err
	}
	tp.pageID = pageID
	if a.terminals == nil {
		a.terminals = map[workspace.PageID]*terminalPane{}
	}
	a.terminals[pageID] = tp
	a.lastTerminalPage = pageID
	_ = tp.start(startDir)
	a.refreshShell()
	a.redraw()
	return pageID, nil
}

// ToggleTerminal opens, focuses, or closes the integrated terminal pane.
func (a *AppState) ToggleTerminal() {
	if a == nil || !a.Product.Toolkit.Terminal.Normalized().Enabled {
		return
	}
	if frontCol, ok := a.Workspace.Front(); ok {
		if frontPage, ok := a.Workspace.ColumnPage(frontCol); ok {
			if _, isTerm := a.terminals[frontPage]; isTerm && a.Shell != nil && a.Shell.OnDesk() {
				a.closeColumn(columnName(frontCol))
				return
			}
		}
	}
	// Focus an already-open terminal column if present.
	for _, col := range a.Workspace.Columns() {
		if _, isTerm := a.terminals[col.Page.ID]; isTerm {
			_ = a.Workspace.Focus(col.ID)
			a.selectMounted()
			if a.Shell != nil {
				a.Shell.ShowDesk()
			}
			a.redraw()
			return
		}
	}
	// A detached terminal is still open. Bring its host forward instead of
	// spawning a new shell behind it.
	for _, fp := range a.floating {
		if a.terminals[fp.tab.SheetID] != nil {
			a.focusFloatingPane(fp)
			return
		}
	}
	_, _ = a.OpenTerminal(len(a.Workspace.Columns()) > 0)
}

func (a *AppState) closeTerminals() {
	if a == nil {
		return
	}
	for id, tp := range a.terminals {
		tp.close()
		delete(a.terminals, id)
	}
}

func (a *AppState) terminalPaneView(c *ui.Context, pg shell.Page, frame shell.PaneFrame) bool {
	pageID, ok := pageOf(pg.ID)
	if !ok {
		return false
	}
	tp, ok := a.terminals[pageID]
	if !ok || tp == nil {
		return false
	}
	a.renderTerminal(c, tp, pg.Column, frame, nil)
	return true
}

func (a *AppState) renderFloatingTerminal(c *ui.Context, fp *floatingPane, frame shell.PaneFrame) {
	if tp := a.terminals[fp.tab.SheetID]; tp != nil {
		a.renderTerminal(c, tp, columnName(fp.tab.ColumnID), frame, fp)
	}
}

func (a *AppState) renderTerminal(c *ui.Context, tp *terminalPane, column string, frame shell.PaneFrame, fp *floatingPane) {
	cfg := a.Product.Toolkit.Terminal.Normalized()
	dark := frame.Theme.Dark
	bgRGBA, fgRGBA, pal, cursorColor := daybreakTermBG, daybreakTermFG, &daybreakTermANSI, daybreakTermCursor
	if dark {
		bgRGBA, fgRGBA, pal, cursorColor = starfieldTermBG, starfieldTermFG, &starfieldTermANSI, starfieldTermCursor
	}
	bgColor := ui.Color{R: bgRGBA.R, G: bgRGBA.G, B: bgRGBA.B, A: 0xFF}
	fontSize := float32(cfg.FontSize)
	if fontSize < float32(appsettings.MinTerminalFontSize) {
		fontSize = float32(appsettings.DefaultTerminalFontSize)
	}
	tp.ensureMetrics(fontSize)
	services := c.Services()

	root := ui.Column(c.Key("term-pane-" + column)).Fill().Background(bgColor)
	root.Children(func() {
		tp.mu.Lock()
		exited := tp.exited
		confirmClose := tp.confirmClosePending && !tp.exited
		tp.mu.Unlock()
		if confirmClose {
			ui.Row(c.Key("term-confirm-bar-" + column)).WidthPercent(100).Padding(6, 12, 6, 12).Gap(8).
				AlignItems(ui.Center).Background(frame.Theme.Surface.Elevated).Children(func() {
				ui.Text(c, locales.TerminalCloseConfirm()).Font(theme.UIFontFamily).
					FontSize(12).TextColor(frame.Theme.Text.Default).Grow(1).SingleLine()
				components.Button{
					Key: "term-confirm-close-" + column, Label: locales.Close(),
					Style: components.DestructiveButton, Size: components.CompactButton,
					Action: func() { a.confirmCustomPaneClose(column, tp.pageID, fp) },
				}.View(c, frame.Theme)
				components.Button{
					Key: "term-cancel-close-" + column, Label: locales.Cancel(),
					Style: components.SubtleButton, Size: components.CompactButton,
					Action: func() {
						tp.setConfirmClosePending(false)
						a.redraw()
					},
				}.View(c, frame.Theme)
			})
		}
		if exited {
			ui.Row(c.Key("term-exit-bar")).WidthPercent(100).Padding(6, 12, 6, 12).Gap(8).
				AlignItems(ui.Center).Background(frame.Theme.Surface.Elevated).Children(func() {
				ui.Text(c, locales.TerminalProcessExited()).Font(theme.UIFontFamily).
					FontSize(12).TextColor(frame.Theme.Text.Muted).Grow(1).SingleLine()
				components.Button{
					Key: "term-restart", Label: locales.TerminalRestart(),
					Style: components.SubtleButton, Size: components.CompactButton,
					Action: tp.restart,
				}.View(c, frame.Theme)
			})
		}

		cursorRect := ui.Rect{X: 10, Y: 8, W: max(2, tp.cellW), H: max(12, tp.cellH)}
		if sess := tp.sessionSnapshot(); sess.Cols > 0 {
			cursorRect.X = 10 + float32(sess.CursorCol)*tp.cellW
			cursorRect.Y = 8 + float32(sess.CursorRow)*tp.cellH
		}
		canvas := ui.Box(c.Key("term-grid-" + column)).WidthPercent(100).Grow(1).MinHeight(0).
			Focusable().FocusRing(false).Cursor(ui.CursorText).Background(bgColor).Clip()
		canvas.TextCaret(cursorRect)
		if (frame.Claim || frame.Focus) && (fp != nil || (!a.Shell.ModalOpen && !a.linkPopoverOpen())) {
			canvas.Focus(ui.FocusOptions{PreventScroll: true})
		}
		canvas.HandleInput(func(ev ui.InputEvent) bool {
			return tp.handleInput(ev, services, cfg)
		})
		canvas.Draw(func(p *ui.Painter, r ui.Rect) {
			tp.paint(p, r, bgRGBA, fgRGBA, pal, cursorColor, cfg.CursorStyle, canvas.Focused())
		})
	})
}

func (tp *terminalPane) ensureMetrics(fontSize float32) {
	if tp.fontSize == fontSize && tp.cellW > 0 && tp.cellH > 0 {
		return
	}
	f := ui.Font{Family: theme.MonoFontFamily, Size: fontSize}
	lay := ui.ShapeRichTextWith([]ui.Span{{Text: "m", Font: theme.MonoFontFamily, Size: fontSize}}, f, ui.TextShape{})
	w, h := lay.Size()
	lay.Release()
	if w <= 0 {
		w = fontSize * 0.6
	}
	if h <= 0 {
		h = fontSize * 1.35
	}
	tp.fontSize = fontSize
	tp.cellW = w
	tp.cellH = h * 1.15
}

func (tp *terminalPane) paint(
	p *ui.Painter,
	r ui.Rect,
	bgRGBA, fgRGBA color.RGBA,
	pal *[16]color.RGBA,
	cursorColor ui.Color,
	cursorStyle string,
	focused bool,
) {
	const padX, padY float32 = 10, 8
	innerW := max(0, r.W-2*padX)
	innerH := max(0, r.H-2*padY)
	if tp.cellW > 0 && tp.cellH > 0 {
		cols := max(10, int(innerW/tp.cellW))
		rows := max(3, int(innerH/tp.cellH))
		tp.resizeIfNeeded(cols, rows)
	}

	tp.mu.Lock()
	sess := tp.session
	scrollOff := tp.scrollOffset
	hasSel := tp.hasSel
	sr0, sc0, sr1, sc1 := normalizeCellRange(tp.selR0, tp.selC0, tp.selR1, tp.selC1)
	tp.mu.Unlock()
	if sess == nil {
		return
	}
	snap := sess.Snapshot()
	sess.ClearDirty()
	scrollOff = effectiveScrollOffset(scrollOff, snap)

	baseFont := ui.Font{Family: theme.MonoFontFamily, Size: tp.fontSize}
	selBG := cursorColor.Alpha(0.28)
	term := sess.Terminal()

	for viewRow := 0; viewRow < snap.Rows; viewRow++ {
		y := r.Y + padY + float32(viewRow)*tp.cellH
		if y > r.Y+r.H {
			break
		}
		bufRow := viewRowToBufferRow(viewRow, snap, scrollOff)
		cells := bufferRowData(term, snap, bufRow).Cells
		tp.paintRow(p, r.X+padX, y, bufRow, snap.Cols, cells, bgRGBA, fgRGBA, pal, baseFont, hasSel, sr0, sc0, sr1, sc1, selBG)
	}

	// Cursor on active screen when not scrolled back.
	if scrollOff == 0 && snap.CursorVisible && snap.CursorRow >= 0 && snap.CursorRow < snap.Rows && snap.CursorCol >= 0 && snap.CursorCol < snap.Cols {
		cx := r.X + padX + float32(snap.CursorCol)*tp.cellW
		cy := r.Y + padY + float32(snap.CursorRow)*tp.cellH
		col := cursorColor
		if !focused {
			col = cursorColor.Alpha(0.45)
		}
		switch cursorStyle {
		case appsettings.TerminalCursorBlock:
			p.Fill(ui.Rect{X: cx, Y: cy, W: tp.cellW, H: tp.cellH}, col.Alpha(0.55), 1)
		case appsettings.TerminalCursorUnderline:
			p.Fill(ui.Rect{X: cx, Y: cy + tp.cellH - 2, W: tp.cellW, H: 2}, col, 0)
		default:
			p.Fill(ui.Rect{X: cx, Y: cy + 1, W: 2, H: max(2, tp.cellH-2)}, col, 1)
		}
	}
}

func (tp *terminalPane) paintRow(
	p *ui.Painter,
	x0, y float32,
	row, cols int,
	cells []terminal.Cell,
	bgRGBA, fgRGBA color.RGBA,
	pal *[16]color.RGBA,
	baseFont ui.Font,
	hasSel bool,
	sr0, sc0, sr1, sc1 int,
	selBG ui.Color,
) {
	if len(cells) == 0 && !hasSel {
		return
	}
	var runText strings.Builder
	runCol := -1
	var runFG ui.Color
	var runFlags terminal.AttrFlags

	flush := func() {
		if runText.Len() == 0 || runCol < 0 {
			return
		}
		sp := ui.Span{Text: runText.String(), Font: theme.MonoFontFamily, Size: tp.fontSize}
		if runFlags&terminal.AttrBold != 0 {
			sp.Weight = 600
		}
		if runFlags&terminal.AttrItalic != 0 {
			sp.Italic = true
		}
		lay := ui.ShapeRichTextWith([]ui.Span{sp}, baseFont, ui.TextShape{})
		rx := x0 + float32(runCol)*tp.cellW
		p.TextLayout(lay, rx, y, runFG)
		if runFlags&terminal.AttrUnderline != 0 {
			w, _ := lay.Size()
			p.Fill(ui.Rect{X: rx, Y: y + tp.cellH - 2, W: w, H: 1}, runFG, 0)
		}
		lay.Release()
		runText.Reset()
		runCol = -1
	}

	for col := 0; col < cols; col++ {
		var cell terminal.Cell
		if col < len(cells) {
			cell = cells[col]
		} else {
			cell = terminal.BlankCell(terminal.DefaultColor, terminal.DefaultColor)
		}
		if cell.Flags&terminal.AttrWideSpacer != 0 {
			continue
		}
		fg := cell.FG.ResolveRGBA(fgRGBA, pal)
		bg := cell.BG.ResolveRGBA(bgRGBA, pal)
		if cell.Flags&terminal.AttrInverse != 0 {
			fg, bg = bg, fg
		}
		fgUI := ui.Color{R: fg.R, G: fg.G, B: fg.B, A: 0xFF}
		if cell.Flags&terminal.AttrDim != 0 {
			fgUI = fgUI.Alpha(0.6)
		}
		wCells := max(1, int(cell.Width))
		cx := x0 + float32(col)*tp.cellW
		cw := float32(wCells) * tp.cellW
		if bg != bgRGBA {
			p.Fill(ui.Rect{X: cx, Y: y, W: cw, H: tp.cellH}, ui.Color{R: bg.R, G: bg.G, B: bg.B, A: 0xFF}, 0)
		}
		if hasSel && cellInRange(row, col, sr0, sc0, sr1, sc1) {
			p.Fill(ui.Rect{X: cx, Y: y, W: cw, H: tp.cellH}, selBG, 0)
		}
		r := cell.Rune
		if r == 0 || r == ' ' || cell.Flags&terminal.AttrHidden != 0 {
			flush()
			continue
		}
		if runCol >= 0 && (fgUI != runFG || cell.Flags != runFlags) {
			flush()
		}
		if runCol < 0 {
			runCol = col
			runFG = fgUI
			runFlags = cell.Flags
		}
		runText.WriteRune(r)
	}
	flush()
}

func (tp *terminalPane) resizeIfNeeded(cols, rows int) {
	tp.mu.Lock()
	if cols == tp.cols && rows == tp.rows {
		tp.mu.Unlock()
		return
	}
	tp.cols, tp.rows = cols, rows
	sess := tp.session
	tp.mu.Unlock()
	if sess != nil {
		_ = sess.Resize(cols, rows)
	}
}

func (tp *terminalPane) cellAtPoint(x, y float32) (row, col int) {
	const padX, padY float32 = 10, 8
	if tp.cellW <= 0 || tp.cellH <= 0 {
		return 0, 0
	}
	col = max(0, int((x-padX)/tp.cellW))
	row = max(0, int((y-padY)/tp.cellH))
	return row, col
}

func (tp *terminalPane) handleInput(ev ui.InputEvent, services ui.Services, cfg appsettings.TerminalSettings) bool {
	tp.mu.Lock()
	sess := tp.session
	tp.mu.Unlock()
	if sess == nil {
		return false
	}
	snap := sess.Snapshot()
	switch ev.Kind {
	case ui.InputScroll:
		if snap.MouseTracking && snap.MouseSGR {
			btn := 64
			if ev.DY > 0 {
				btn = 65
			}
			row, col := tp.cellAtPoint(ev.X, ev.Y)
			_, _ = sess.Write([]byte(fmt.Sprintf("\x1b[<%d;%d;%dM", btn, col+1, row+1)))
			return true
		}
		if !snap.AltScreen {
			delta := int(ev.DY / max(8, tp.cellH))
			if delta == 0 && ev.DY != 0 {
				if ev.DY > 0 {
					delta = 1
				} else {
					delta = -1
				}
			}
			tp.mu.Lock()
			tp.scrollOffset = min(max(0, tp.scrollOffset-delta), snap.ScrollbackLen)
			tp.mu.Unlock()
			services.Invalidate()
		}
		return true
	case ui.InputPointerDown:
		viewRow, col := tp.cellAtPoint(ev.X, ev.Y)
		tp.mu.Lock()
		scrollOff := effectiveScrollOffset(tp.scrollOffset, snap)
		tp.mu.Unlock()
		bufRow := viewRowToBufferRow(viewRow, snap, scrollOff)
		primary := ev.Mods&(ui.Cmd|ui.Super) != 0
		if primary && ev.Button == 0 {
			if link, ok := linkAtBufferRow(sess.Terminal(), snap, bufRow, col); ok {
				tp.openTerminalLink(link)
				return true
			}
		}
		if snap.MouseTracking && snap.MouseSGR {
			_, _ = sess.Write([]byte(fmt.Sprintf("\x1b[<%d;%d;%dM", ev.Button, col+1, viewRow+1)))
			return true
		}
		if ev.Button == 0 {
			tp.mu.Lock()
			if ev.Clicks >= 2 {
				sc, ec := wordBoundsAtBufferRow(sess.Terminal(), snap, bufRow, col)
				tp.selecting = false
				tp.hasSel = true
				tp.selR0, tp.selC0, tp.selR1, tp.selC1 = bufRow, sc, bufRow, ec
			} else {
				tp.selecting = true
				tp.hasSel = false
				tp.selR0, tp.selC0, tp.selR1, tp.selC1 = bufRow, col, bufRow, col
			}
			tp.mu.Unlock()
			services.Invalidate()
			return true
		}
	case ui.InputPointerMove:
		if tp.selecting {
			viewRow, col := tp.cellAtPoint(ev.X, ev.Y)
			tp.mu.Lock()
			scrollOff := effectiveScrollOffset(tp.scrollOffset, snap)
			bufRow := viewRowToBufferRow(viewRow, snap, scrollOff)
			tp.selR1, tp.selC1 = bufRow, col
			tp.hasSel = tp.selR0 != bufRow || tp.selC0 != col
			tp.mu.Unlock()
			services.Invalidate()
			return true
		}
	case ui.InputPointerUp:
		row, col := tp.cellAtPoint(ev.X, ev.Y)
		if snap.MouseTracking && snap.MouseSGR {
			_, _ = sess.Write([]byte(fmt.Sprintf("\x1b[<%d;%d;%dm", ev.Button, col+1, row+1)))
			return true
		}
		if tp.selecting {
			tp.mu.Lock()
			tp.selecting = false
			tp.mu.Unlock()
			return true
		}
	case ui.InputCommand:
		switch ev.Text {
		case "copy":
			if txt, ok := tp.copySelection(sess, snap); ok {
				if txt != "" {
					tp.app.writeClipboardText(txt)
				}
				return true
			}
			return false
		case "paste", "pasteAndMatchStyle":
			if txt := services.ReadClipboard(); txt != "" {
				tp.resetScroll()
				_ = sess.Paste(txt)
			}
			return true
		}
		return false
	case ui.InputCompose:
		tp.mu.Lock()
		tp.markedText = ev.Text
		tp.mu.Unlock()
		services.Invalidate()
		return true
	case ui.InputText:
		tp.mu.Lock()
		tp.markedText = ""
		tp.mu.Unlock()
		if ev.Text != "" {
			if ev.Text == " " && tp.consumeSuppressedSpace() {
				return true
			}
			tp.resetScroll()
			_, _ = sess.Write([]byte(ev.Text))
			return true
		}
	case ui.InputKeyDown:
		return tp.handleKeyDown(ev, sess, snap, services, cfg)
	case ui.InputKeyUp:
		if ev.Key == ui.KeySpace {
			tp.mu.Lock()
			tp.suppressSpaceText = false
			tp.mu.Unlock()
		}
	}
	return false
}

func (tp *terminalPane) resetScroll() {
	tp.mu.Lock()
	tp.scrollOffset = 0
	tp.mu.Unlock()
}

func (tp *terminalPane) copySelection(sess *terminal.Session, snap terminal.Snapshot) (string, bool) {
	tp.mu.Lock()
	hasSel := tp.hasSel
	r0, c0, r1, c1 := tp.selR0, tp.selC0, tp.selR1, tp.selC1
	tp.mu.Unlock()
	if !hasSel || sess == nil {
		return "", false
	}
	return selectedTextInBuffer(sess.Terminal(), snap, r0, c0, r1, c1), true
}

func (tp *terminalPane) handleKeyDown(ev ui.InputEvent, sess *terminal.Session, snap terminal.Snapshot, services ui.Services, cfg appsettings.TerminalSettings) bool {
	if ev.Key != ui.KeySpace {
		tp.mu.Lock()
		tp.suppressSpaceText = false
		tp.mu.Unlock()
	}
	if ev.Mods&(ui.Cmd|ui.Super) != 0 {
		switch ev.Key {
		case ui.KeyC:
			if txt, ok := tp.copySelection(sess, snap); ok {
				if txt != "" {
					tp.app.writeClipboardText(txt)
				}
				return true
			}
		case ui.KeyV:
			if txt := services.ReadClipboard(); txt != "" {
				tp.resetScroll()
				_ = sess.Paste(txt)
			}
			return true
		case ui.KeyK:
			_, _ = sess.Write([]byte("\x1b[2J\x1b[H"))
			return true
		}
		return false
	}

	if ev.Mods&ui.Ctrl != 0 && ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
		b := byte(ev.Key-ui.KeyA) + 1
		tp.resetScroll()
		_, _ = sess.Write([]byte{b})
		return true
	}

	var seq []byte
	switch ev.Key {
	case ui.KeySpace:
		tp.mu.Lock()
		composing := tp.markedText != ""
		tp.mu.Unlock()
		if composing {
			return false
		}
		if ev.Mods&ui.Ctrl != 0 {
			seq = []byte{0x00}
		} else if cfg.OptionAsMeta && ev.Mods&ui.Alt != 0 {
			seq = []byte{0x1b, ' '}
		} else {
			seq = []byte{' '}
		}
		tp.mu.Lock()
		tp.suppressSpaceText = true
		tp.mu.Unlock()
	case ui.KeyEnter:
		seq = []byte{'\r'}
	case ui.KeyBackspace:
		seq = []byte{0x7f}
	case ui.KeyTab:
		seq = []byte{'\t'}
	case ui.KeyEscape:
		seq = []byte{0x1b}
	case ui.KeyUp:
		seq = arrowSeq('A', snap.AppCursorKeys)
	case ui.KeyDown:
		seq = arrowSeq('B', snap.AppCursorKeys)
	case ui.KeyRight:
		seq = arrowSeq('C', snap.AppCursorKeys)
	case ui.KeyLeft:
		seq = arrowSeq('D', snap.AppCursorKeys)
	case ui.KeyHome:
		seq = []byte("\x1b[H")
	case ui.KeyEnd:
		seq = []byte("\x1b[F")
	case ui.KeyDelete:
		seq = []byte("\x1b[3~")
	case ui.KeyPageUp:
		seq = []byte("\x1b[5~")
	case ui.KeyPageDown:
		seq = []byte("\x1b[6~")
	default:
		if ev.Text != "" {
			if cfg.OptionAsMeta && ev.Mods&ui.Alt != 0 {
				seq = append([]byte{0x1b}, []byte(ev.Text)...)
			} else {
				seq = []byte(ev.Text)
			}
		}
	}
	if len(seq) == 0 {
		return false
	}
	tp.resetScroll()
	_, _ = sess.Write(seq)
	return true
}

func (tp *terminalPane) openTerminalLink(link terminal.LinkMatch) {
	target := strings.TrimSpace(link.Target)
	if target == "" || tp.app == nil {
		return
	}
	if link.Kind == "url" || strings.HasPrefix(strings.ToLower(target), "http://") || strings.HasPrefix(strings.ToLower(target), "https://") {
		tp.app.followMarkdownLink(nil, nil, page.LinkClick{URL: target})
		return
	}
	// Strip :line[:col] suffix for local file paths.
	pathOnly := target
	if idx := strings.IndexByte(pathOnly, ':'); idx > 1 {
		pathOnly = pathOnly[:idx]
	}
	if !filepath.IsAbs(pathOnly) {
		tp.mu.Lock()
		cwd := tp.cwd
		tp.mu.Unlock()
		if cwd != "" {
			pathOnly = filepath.Join(cwd, pathOnly)
		}
	}
	pathOnly = filepath.Clean(pathOnly)
	if isMarkdownExt(pathOnly) {
		tp.app.deferWindowAction(func() {
			if _, err := tp.app.OpenDiskFile(pathOnly, true); err != nil {
				tp.app.fail(locales.CouldntOpenPage(), err)
			} else {
				tp.app.ensureMainWindowVisible()
			}
		})
		return
	}
	tp.app.openPathExternal(pathOnly)
}

func arrowSeq(code byte, appCursor bool) []byte {
	if appCursor {
		return []byte{0x1b, 'O', code}
	}
	return []byte{0x1b, '[', code}
}

func effectiveScrollOffset(scrollOff int, snap terminal.Snapshot) int {
	if snap.AltScreen || scrollOff <= 0 {
		return 0
	}
	if scrollOff > snap.ScrollbackLen {
		return snap.ScrollbackLen
	}
	return scrollOff
}

// viewRowToBufferRow maps a visible viewport row [0 .. snap.Rows-1] to a unified
// logical buffer row [0 .. snap.ScrollbackLen+snap.Rows-1] shared across paint,
// mouse selection, word bounds, link hit-testing, and clipboard copy.
func viewRowToBufferRow(viewRow int, snap terminal.Snapshot, scrollOff int) int {
	if snap.Rows <= 0 {
		return 0
	}
	viewRow = max(0, min(viewRow, snap.Rows-1))
	off := effectiveScrollOffset(scrollOff, snap)
	return (snap.ScrollbackLen - off) + viewRow
}

func bufferRowData(term *terminal.Terminal, snap terminal.Snapshot, bufRow int) terminal.Row {
	if bufRow < 0 {
		return terminal.Row{}
	}
	if bufRow < snap.ScrollbackLen {
		if term == nil {
			return terminal.Row{}
		}
		return term.ScrollbackLine(bufRow)
	}
	actRow := bufRow - snap.ScrollbackLen
	if actRow < 0 || actRow >= snap.Rows || snap.Cols <= 0 {
		return terminal.Row{}
	}
	start := actRow * snap.Cols
	end := start + snap.Cols
	if end > len(snap.Cells) {
		return terminal.Row{}
	}
	return terminal.Row{Cells: snap.Cells[start:end]}
}

func selectedTextInBuffer(term *terminal.Terminal, snap terminal.Snapshot, r0, c0, r1, c1 int) string {
	totalRows := snap.ScrollbackLen + snap.Rows
	if totalRows <= 0 || snap.Cols <= 0 {
		return ""
	}
	r0, c0, r1, c1 = normalizeCellRange(r0, c0, r1, c1)
	r0 = max(0, min(r0, totalRows-1))
	r1 = max(0, min(r1, totalRows-1))
	c0 = max(0, min(c0, snap.Cols-1))
	c1 = max(0, min(c1, snap.Cols-1))

	// Fast-path: selection lies entirely on the active screen -> delegate to Terminal.SelectedText
	// so soft-wrapped active lines are honored identically.
	if term != nil && r0 >= snap.ScrollbackLen && r1 >= snap.ScrollbackLen {
		return term.SelectedText(r0-snap.ScrollbackLen, c0, r1-snap.ScrollbackLen, c1)
	}

	var b strings.Builder
	for r := r0; r <= r1; r++ {
		row := bufferRowData(term, snap, r)
		startCol := 0
		endCol := snap.Cols - 1
		if r == r0 {
			startCol = c0
		}
		if r == r1 {
			endCol = c1
		}
		var slice []terminal.Cell
		if startCol < len(row.Cells) {
			hi := min(endCol+1, len(row.Cells))
			slice = row.Cells[startCol:hi]
		}
		trimRight := r == r1 || !row.Wrapped
		if trimRight {
			end := len(slice)
			for end > 0 && (slice[end-1].Rune == 0 || slice[end-1].Rune == ' ') && slice[end-1].Flags&terminal.AttrWideSpacer == 0 {
				end--
			}
			slice = slice[:end]
		}
		for _, cell := range slice {
			if cell.Flags&terminal.AttrWideSpacer != 0 {
				continue
			}
			if cell.Rune == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteRune(cell.Rune)
			}
		}
		if r < r1 && !row.Wrapped {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func termWordClass(r rune) int {
	if unicode.IsSpace(r) {
		return 0
	}
	if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == '/' || r == ':' {
		return 1
	}
	return 2
}

func wordBoundsAtBufferRow(term *terminal.Terminal, snap terminal.Snapshot, bufRow, col int) (int, int) {
	if term != nil && bufRow >= snap.ScrollbackLen {
		return term.WordBoundsAt(bufRow-snap.ScrollbackLen, col)
	}
	row := bufferRowData(term, snap, bufRow)
	if col < 0 || col >= len(row.Cells) {
		return col, col
	}
	cells := row.Cells
	if cells[col].Flags&terminal.AttrWideSpacer != 0 && col > 0 {
		col--
	}
	runeAt := func(i int) rune {
		if i < 0 || i >= len(cells) || cells[i].Rune == 0 {
			return ' '
		}
		return cells[i].Rune
	}
	cls := termWordClass(runeAt(col))
	start := col
	for start > 0 {
		prev := start - 1
		if cells[prev].Flags&terminal.AttrWideSpacer != 0 && prev > 0 {
			prev--
		}
		if termWordClass(runeAt(prev)) != cls {
			break
		}
		start = prev
	}
	end := col
	if cells[end].Width == 2 && end+1 < len(cells) {
		end++
	}
	for end+1 < len(cells) {
		next := end + 1
		if termWordClass(runeAt(next)) != cls {
			break
		}
		end = next
		if cells[end].Width == 2 && end+1 < len(cells) {
			end++
		}
	}
	return start, end
}

var (
	termScrollbackURLRe  = regexp.MustCompile(`https?://[^\s<>"'` + "`" + `\)\]]+`)
	termScrollbackPathRe = regexp.MustCompile(`(?:~|/|\./|\.\./)?(?:[A-Za-z0-9._-]+/)*[A-Za-z0-9._-]+\.(?:md|markdown|txt|go|rs|swift|zig|ts|tsx|js|jsx|py|json|yaml|yml|toml|html|css|sh|pdf)(?::\d+(?::\d+)?)?`)
)

func linkAtBufferRow(term *terminal.Terminal, snap terminal.Snapshot, bufRow, col int) (terminal.LinkMatch, bool) {
	if term != nil && bufRow >= snap.ScrollbackLen {
		return term.LinkAt(bufRow-snap.ScrollbackLen, col)
	}
	row := bufferRowData(term, snap, bufRow)
	cells := row.Cells
	if col < 0 || col >= len(cells) {
		return terminal.LinkMatch{}, false
	}
	if cells[col].Flags&terminal.AttrWideSpacer != 0 && col > 0 {
		col--
	}
	var sb strings.Builder
	byteToCol := make([]int, 0, len(cells)*2)
	for c := 0; c < len(cells); c++ {
		cell := cells[c]
		if cell.Flags&terminal.AttrWideSpacer != 0 {
			continue
		}
		r := cell.Rune
		if r == 0 {
			r = ' '
		}
		s0 := sb.Len()
		sb.WriteRune(r)
		for range sb.Len() - s0 {
			byteToCol = append(byteToCol, c)
		}
	}
	line := sb.String()
	for _, loc := range termScrollbackURLRe.FindAllStringIndex(line, -1) {
		trimmed := strings.TrimRight(line[loc[0]:loc[1]], ".,;:!?")
		if trimmed == "" {
			continue
		}
		sc := byteToCol[loc[0]]
		ec := byteToCol[loc[0]+len(trimmed)-1]
		if col >= sc && col <= ec {
			return terminal.LinkMatch{Kind: "url", Target: trimmed, Row: bufRow, StartCol: sc, EndCol: ec}, true
		}
	}
	for _, loc := range termScrollbackPathRe.FindAllStringIndex(line, -1) {
		if loc[0] > 0 {
			prev := line[loc[0]-1]
			if prev == '@' || (prev >= 'A' && prev <= 'Z') || (prev >= 'a' && prev <= 'z') || (prev >= '0' && prev <= '9') {
				continue
			}
		}
		sc := byteToCol[loc[0]]
		ec := byteToCol[loc[1]-1]
		if col >= sc && col <= ec {
			return terminal.LinkMatch{Kind: "path", Target: line[loc[0]:loc[1]], Row: bufRow, StartCol: sc, EndCol: ec}, true
		}
	}
	return terminal.LinkMatch{}, false
}

func normalizeCellRange(r0, c0, r1, c1 int) (int, int, int, int) {
	if r0 > r1 || (r0 == r1 && c0 > c1) {
		return r1, c1, r0, c0
	}
	return r0, c0, r1, c1
}

func cellInRange(r, c, r0, c0, r1, c1 int) bool {
	if r < r0 || r > r1 {
		return false
	}
	if r == r0 && c < c0 {
		return false
	}
	if r == r1 && c > c1 {
		return false
	}
	return true
}

type terminalIMEClient struct{ tp *terminalPane }

func (c *terminalIMEClient) TextForRange(r ui.TextInputRange) (string, ui.TextInputRange) {
	return "", ui.TextInputRange{}
}
func (c *terminalIMEClient) Selection() ui.TextInputSelection { return ui.TextInputSelection{} }
func (c *terminalIMEClient) MarkedRange() (ui.TextInputRange, bool) {
	if c.tp.markedText == "" {
		return ui.TextInputRange{}, false
	}
	n := len(utf16.Encode([]rune(c.tp.markedText)))
	return ui.TextInputRange{Start: 0, End: n}, true
}
func (c *terminalIMEClient) ReplaceText(_ *ui.TextInputRange, text string) {
	c.tp.markedText = ""
	if text == "" {
		return
	}
	if text == " " && c.tp.consumeSuppressedSpace() {
		return
	}
	c.tp.mu.Lock()
	sess := c.tp.session
	c.tp.mu.Unlock()
	if sess != nil {
		c.tp.resetScroll()
		_, _ = sess.Write([]byte(text))
	}
}
func (c *terminalIMEClient) SetMarkedText(_ *ui.TextInputRange, text string, _ ui.TextInputRange) {
	c.tp.markedText = text
}
func (c *terminalIMEClient) UnmarkText() {
	if c.tp.markedText != "" {
		c.ReplaceText(nil, c.tp.markedText)
	}
}
func (c *terminalIMEClient) BoundsForRange(r ui.TextInputRange) (ui.Rect, ui.TextInputRange, bool) {
	return ui.Rect{}, r, false
}
func (c *terminalIMEClient) IndexForPoint(ui.Point) (int, bool) { return 0, false }
