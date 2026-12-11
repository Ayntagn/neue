package window

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

const (
	codeEditorFontSize = float32(13.5)
	codeEditorLineMult = float32(1.55)
	codeEditorPadTop   = float32(10)
	codeEditorPadBot   = float32(48)
	codeEditorPadRight = float32(28)
	codeGutterGap      = float32(12)
	codeFloatHeaderH   = float32(36)
)

// codePaneView renders an embedded Desk code pane via Shell.CustomPaneView.
func (a *AppState) codePaneView(c *ui.Context, pg shell.Page, frame shell.PaneFrame) bool {
	cp, ok := a.resolveCodePaneForColumn(pg.Column)
	if !ok || cp == nil || cp.doc == nil {
		return false
	}
	a.renderCodeEditor(c, cp, pg.Column, frame.Theme, frame.UIFontSize, frame.Width, frame.Height, frame.Focus, frame.Claim, false)
	return true
}

// codeFloatingWindowView renders a standalone native floating code window.
func (a *AppState) codeFloatingWindowView(c *ui.Context, cp *codePane) {
	if a == nil || cp == nil || cp.doc == nil {
		return
	}
	semantic, k := a.codePaneTheme(c)
	uiSize := a.Shell.Settings.UIFontSize
	if uiSize <= 0 {
		uiSize = theme.DefaultUIFontSize
	}
	w, h := c.Size()
	animate := a.Product.Presentation.Motion

	// Window-level shortcuts for floating code window (⌘S, ⌘F, ⌃G, ⌘W).
	if mods, key, ok := keymap.Native(keymap.NewChord("s", keymap.ModifiersPrimary), keymap.PlatformCurrent); ok && c.Shortcut(mods, key) {
		_ = cp.save()
	}
	if mods, key, ok := keymap.Native(keymap.NewChord("f", keymap.ModifiersPrimary), keymap.PlatformCurrent); ok && c.Shortcut(mods, key) {
		cp.openFind()
	}
	if c.Shortcut(ui.Ctrl, ui.KeyG) {
		cp.openGoToLine()
	}
	if mods, key, ok := keymap.Native(keymap.NewChord("w", keymap.ModifiersPrimary), keymap.PlatformCurrent); ok && c.Shortcut(mods, key) {
		if cp.doc.dirty() && !cp.confirmClosePending {
			cp.confirmClosePending = true
		} else if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.forceClose = true
			cp.floatWin.Destroy()
			return
		}
	}

	root := ui.Column(c).Key("code-float-root-"+cp.canonicalKey()).
		WidthPercent(100).HeightPercent(100).
		Background(semantic.Surface.Page)
	root.Children(func() {
		// Minimalist window header bar (traffic light clearance + filename + dirty dot + Dock button).
		hdrH := codeFloatHeaderH * k
		hdr := ui.Row(c).Key("code-float-hdr-"+cp.canonicalKey()).
			WidthPercent(100).Height(hdrH).Shrink(0).
			Padding(0, 10*k, 0, 74*k).Gap(8*k).
			AlignItems(ui.Center).Background(semantic.Surface.Page)
		hdr.Children(func() {
			ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).DragWindow()
			ui.Icon(c, components.IconCode.SVG()).FontSize(13 * k).TextColor(semantic.Icon.Muted).Shrink(0)
			title := cp.Title()
			ui.Text(c, title).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(semantic.Text.Default).SingleLine().MinWidth(0)
			if cp.doc.displayLang != "" {
				ui.Box(c).PaddingX(5*k).PaddingY(1.5*k).Radius(4*k).
					Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Shrink(0).Children(func() {
					ui.Text(c, cp.doc.displayLang).Font(theme.MonoFontFamily).FontSize(10.5 * k).
						TextColor(semantic.Text.Muted).NoWrap()
				})
			}
			ui.Box(c).Grow(1)
			if cp.doc.dirty() && !cp.doc.readOnly {
				components.Button{
					Key:     "code-float-save-" + cp.canonicalKey(),
					Label:   locales.CodeSave(),
					Style:   components.SubtleButton,
					Size:    components.CompactButton,
					Animate: animate,
					Action:  func() { _ = cp.save() },
				}.View(c, semantic)
			}
			components.Button{
				Key:     "code-float-dock-" + cp.canonicalKey(),
				Label:   locales.CodeDockToDesk(),
				Style:   components.SubtleButton,
				Size:    components.CompactButton,
				Animate: animate,
				Action:  func() { a.DockFloatingCodePane(cp) },
			}.View(c, semantic)
		})
		ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)

		bodyH := max(0, h-hdrH-1)
		a.renderCodeEditor(c, cp, "float-"+cp.canonicalKey(), semantic, uiSize, w, bodyH, true, cp.focusEditor, true)
	})
}

func (a *AppState) renderCodeEditor(
	c *ui.Context,
	cp *codePane,
	key string,
	semantic theme.Theme,
	uiSize float32,
	w, h float32,
	focused, claim, floating bool,
) {
	if cp == nil || cp.doc == nil || cp.doc.buf == nil {
		return
	}
	if uiSize <= 0 {
		uiSize = theme.DefaultUIFontSize
	}
	k := uiSize / theme.DefaultUIFontSize
	animate := a.Product.Presentation.Motion

	// Periodic external disk change detection (silent reload when clean, banner when dirty).
	if reloaded, _ := cp.doc.checkExternalChange(false); reloaded {
		if cp.hl != nil {
			cp.hl.setLanguage(cp.doc.language)
		}
	}

	// Sync external typing/paste edits done by TextAreaBufferBase into undo history & auto-close.
	curVer := cp.doc.buf.Version()
	if curVer != cp.doc.lastVersion {
		prevSnap := cp.doc.lastSnap
		prevLen := prevSnap.Len()
		nowLen := cp.doc.buf.Len()
		cp.doc.hist.push(prevSnap, cp.doc.lastSel, time.Now(), true)

		// Single-character auto-close / skip-closer when typing directly.
		if !cp.doc.readOnly && nowLen == prevLen+1 {
			if selS, selE := cp.doc.lastSel[0], cp.doc.lastSel[1]; selS == selE {
				at := selS
				if at >= 0 && at < nowLen {
					inserted := cp.doc.buf.Slice(at, at+1)
					if r, _ := utf8.DecodeRuneInString(inserted); r != utf8.RuneError {
						// Temporarily check context on the pre-insert snapshot to decide auto-close.
						if r == '(' || r == '[' || r == '{' || r == '"' || r == '\'' || r == '`' {
							// Revert 1 char, run unified autoClose, and update caret.
							cp.doc.buf.Replace(at, at+1, "")
							if ns, ne, ok := codeEditAutoClose(cp.doc.buf, at, at, r); ok {
								cp.pendingSel = &[2]int{ns, ne}
							} else {
								cp.doc.buf.Replace(at, at, inserted)
							}
						} else if r == ')' || r == ']' || r == '}' {
							// Skip over an existing closing bracket immediately after caret.
							if at+1 < nowLen && cp.doc.buf.Slice(at+1, at+2) == inserted {
								cp.doc.buf.Replace(at, at+1, "")
								cp.pendingSel = &[2]int{at + 1, at + 1}
							}
						}
					}
				}
			}
		}

		cp.doc.lastSnap = cp.doc.buf.Snapshot()
		cp.doc.lastVersion = cp.doc.buf.Version()
		if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.floatWin.SetTitle(cp.Title())
		}
		if a != nil && !floating {
			a.refreshShell()
		}
	}

	// Execute any deferred editing command queued by OnTextKey.
	if cp.pendingCmd != nil {
		cmd := cp.pendingCmd
		cp.pendingCmd = nil
		cmd(cp)
		cp.doc.lastSnap = cp.doc.buf.Snapshot()
		cp.doc.lastVersion = cp.doc.buf.Version()
		if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.floatWin.SetTitle(cp.Title())
		}
		if a != nil && !floating {
			a.refreshShell()
		}
	}

	// Pane-local shortcuts while focused inside the Desk.
	if focused && !floating {
		if c.Shortcut(ui.Ctrl, ui.KeyG) {
			cp.openGoToLine()
		}
	}

	fontSize := codeEditorFontSize * k
	lineH := float32(int(fontSize*codeEditorLineMult + 0.5))
	charW := fontSize * 0.61
	text := cp.doc.buf.String()
	lineStarts := codeLineByteStarts(text)
	lineCount := max(1, len(lineStarts))
	digits := max(3, len(strconv.Itoa(lineCount)))
	gutterW := float32(digits)*charW + 22*k
	padTop := codeEditorPadTop * k
	padBot := codeEditorPadBot * k
	padRight := codeEditorPadRight * k
	textLeft := gutterW + codeGutterGap*k

	// Pre-compute find matches if Find bar is open.
	var findMatches [][2]int
	if cp.findOpen && cp.findQuery != "" {
		findMatches = codeFindMatches(text, cp.findQuery, cp.findCase)
		if cp.findMatchIdx >= len(findMatches) {
			cp.findMatchIdx = 0
		}
	}

	outer := ui.Column(c).Key("code-pane-"+key).WidthPercent(100).Grow(1).MinHeight(0).
		Background(semantic.Surface.Page)
	outer.Children(func() {
		// 1. Optional non-colliding top banners (ZERO chrome at rest).
		if cp.confirmClosePending {
			a.codeDirtyCloseBanner(c, semantic, cp, key, floating, k, animate)
		}
		if cp.doc.externalConflict {
			a.codeConflictBanner(c, semantic, cp, key, k, animate)
		}
		if cp.doc.saveErr != nil {
			a.codeSaveErrorBanner(c, semantic, cp, key, k, animate)
		}
		if cp.findOpen {
			a.codeFindBar(c, semantic, cp, key, findMatches, k, animate)
		}
		if cp.gotoOpen {
			a.codeGoToLineBar(c, semantic, cp, key, lineCount, k, animate)
		}

		// 2. Main code surface + gutter + floating minimalist status corner.
		body := ui.Box(c).Key("code-body-"+key).WidthPercent(100).Grow(1).MinHeight(0).Clip()
		body.Children(func() {
			area := ui.TextAreaBufferBase(c.Key("code-area-"+key), cp.doc.buf).
				WidthPercent(100).HeightPercent(100).
				Font(theme.MonoFontFamily).FontSize(fontSize).FixedLineHeight(lineH).
				TabSize(float32(max(cp.doc.tabSize, 1))).
				TextColor(semantic.Text.Default).
				CaretColor(semantic.Accent.Foreground).
				SelectionColor(semantic.Prose.Selection).
				Padding(padTop, padRight, padBot, textLeft).
				TrackLines(&cp.lines).TrackScroll(&cp.vscroll).
				ReadOnly(cp.doc.readOnly).
				Label(cp.doc.baseName())

			if cp.focusEditor || claim {
				cp.focusEditor = false
				area.Focus()
			}

			// Apply pending programmatic selection or scroll target.
			if cp.pendingSel != nil {
				s, e := cp.pendingSel[0], cp.pendingSel[1]
				cp.pendingSel = nil
				area.SetTextSelection(s, e)
				cp.doc.lastSel = [2]int{s, e}
			}
			if cp.pendingScrollLine > 0 {
				targetLine := min(max(cp.pendingScrollLine-1, 0), lineCount-1)
				cp.pendingScrollLine = 0
				targetY := max(0, float32(targetLine)*lineH-max(0, h*0.3))
				cp.vscroll.ScrollTo(0, targetY, ui.Animation{Duration: 1})
			}

			selStart, selEnd := area.TextSelection()
			if [2]int{selStart, selEnd} != cp.doc.lastSel {
				cp.doc.hist.breakTyping()
				cp.doc.lastSel = [2]int{selStart, selEnd}
			}
			caretLine, caretCol := codeLineColForOffset(text, selEnd)
			caretLineIdx := max(0, min(caretLine-1, lineCount-1))

			// Compute visible line window for syntax highlighting & gutter paint.
			viewH := area.LayoutBounds().H
			if viewH <= 0 {
				viewH = h
			}
			firstLine := 0
			lastLine := min(lineCount-1, 80)
			if cp.lines.Count() > 0 && viewH > 0 {
				firstLine = max(0, cp.lines.At(max(0, cp.vscroll.Y-padTop))-2)
				lastLine = min(lineCount-1, cp.lines.At(max(0, cp.vscroll.Y+viewH-padTop))+4)
			}

			// Schedule async limn syntax lexing and apply visible TextRanges.
			if cp.hl != nil {
				cp.hl.request(cp.doc.buf, firstLine, lastLine)
				ranges := cp.hl.rangesForVisible(text, lineStarts, firstLine, lastLine, semantic)
				if len(ranges) > 0 {
					area.TextRanges(ranges...)
				}
			}
			if len(findMatches) > 0 {
				matchRanges := make([]ui.TextRange, 0, min(len(findMatches), 64))
				for i, m := range findMatches {
					col := semantic.Accent.Foreground
					wgt := 0
					if i == cp.findMatchIdx {
						wgt = 700
					}
					matchRanges = append(matchRanges, ui.TextRange{Start: m[0], End: m[1], Color: col, Weight: wgt})
				}
				area.TextRanges(matchRanges...)
			}

			// Intercept editing keys cleanly before native TextAreaBufferBase consumes them.
			area.OnTextKey(func(tk ui.TextKey) bool {
				primary := tk.Mods&ui.Cmd != 0
				shift := tk.Mods&ui.Shift != 0
				alt := tk.Mods&ui.Alt != 0
				ctrl := tk.Mods&ui.Ctrl != 0

				switch {
				case primary && tk.Key == ui.KeyS:
					cp.pendingCmd = func(p *codePane) { _ = p.save() }
					return true
				case primary && tk.Key == ui.KeyF:
					cp.openFind()
					return true
				case ctrl && tk.Key == ui.KeyG:
					cp.openGoToLine()
					return true
				case tk.Key == ui.KeyEscape && (cp.findOpen || cp.gotoOpen || cp.confirmClosePending):
					cp.findOpen = false
					cp.gotoOpen = false
					cp.confirmClosePending = false
					cp.focusEditor = true
					return true
				case cp.doc.readOnly:
					return false
				case primary && !shift && tk.Key == ui.KeyZ:
					cp.pendingCmd = func(p *codePane) {
						if sel, ok := p.doc.hist.doUndo(p.doc.buf, p.doc.lastSel); ok {
							p.pendingSel = &sel
						}
					}
					return true
				case primary && shift && tk.Key == ui.KeyZ:
					cp.pendingCmd = func(p *codePane) {
						if sel, ok := p.doc.hist.doRedo(p.doc.buf, p.doc.lastSel); ok {
							p.pendingSel = &sel
						}
					}
					return true
				case primary && tk.Key == ui.KeySlash:
					cp.pendingCmd = func(p *codePane) {
						p.doc.hist.push(p.doc.buf.Snapshot(), p.doc.lastSel, time.Now(), false)
						ns, ne := codeEditToggleComment(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1], p.doc.language)
						p.pendingSel = &[2]int{ns, ne}
					}
					return true
				case alt && !primary && tk.Key == ui.KeyUp:
					cp.pendingCmd = func(p *codePane) {
						snap := p.doc.buf.Snapshot()
						if ns, ne, moved := codeEditMoveLines(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1], -1); moved {
							p.doc.hist.push(snap, p.doc.lastSel, time.Now(), false)
							p.pendingSel = &[2]int{ns, ne}
						}
					}
					return true
				case alt && !primary && tk.Key == ui.KeyDown:
					cp.pendingCmd = func(p *codePane) {
						snap := p.doc.buf.Snapshot()
						if ns, ne, moved := codeEditMoveLines(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1], +1); moved {
							p.doc.hist.push(snap, p.doc.lastSel, time.Now(), false)
							p.pendingSel = &[2]int{ns, ne}
						}
					}
					return true
				case tk.Key == ui.KeyTab && !primary && !ctrl && !alt:
					unindent := shift
					cp.pendingCmd = func(p *codePane) {
						p.doc.hist.push(p.doc.buf.Snapshot(), p.doc.lastSel, time.Now(), false)
						ns, ne := codeEditIndent(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1], unindent, p.doc.useTabs, p.doc.tabSize)
						p.pendingSel = &[2]int{ns, ne}
					}
					return true
				case tk.Key == ui.KeyEnter && !primary && !ctrl && !alt:
					cp.pendingCmd = func(p *codePane) {
						p.doc.hist.push(p.doc.buf.Snapshot(), p.doc.lastSel, time.Now(), false)
						ns, ne := codeEditNewLine(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1], p.doc.useTabs, p.doc.tabSize)
						p.pendingSel = &[2]int{ns, ne}
					}
					return true
				case tk.Key == ui.KeyBackspace && !primary && !ctrl && !alt:
					// Check immediately if caret sits between an empty auto-closed pair.
					s0, s1 := cp.doc.lastSel[0], cp.doc.lastSel[1]
					if s0 == s1 && s0 > 0 {
						pair := cp.doc.buf.Slice(s0-1, min(s0+1, cp.doc.buf.Len()))
						if pair == "()" || pair == "[]" || pair == "{}" || pair == `""` || pair == "''" || pair == "``" {
							cp.pendingCmd = func(p *codePane) {
								snap := p.doc.buf.Snapshot()
								if ns, ne, ok := codeEditBackspacePair(p.doc.buf, p.doc.lastSel[0], p.doc.lastSel[1]); ok {
									p.doc.hist.push(snap, p.doc.lastSel, time.Now(), false)
									p.pendingSel = &[2]int{ns, ne}
								}
							}
							return true
						}
					}
				}
				return false
			})

			// Paint subtle active line wash BEHIND text.
			area.Draw(func(p *ui.Painter, r ui.Rect) {
				if !focused {
					return
				}
				var lineTop float32
				if cp.lines.Count() > caretLineIdx {
					lineTop = cp.lines.Top(caretLineIdx)
				} else {
					lineTop = float32(caretLineIdx) * lineH
				}
				y := r.Y + padTop + lineTop - cp.vscroll.Y
				if y+lineH >= r.Y && y <= r.Y+r.H {
					p.Fill(ui.Rect{X: r.X + gutterW, Y: y, W: max(0, r.W-gutterW), H: lineH},
						semantic.Surface.Elevated.Alpha(0.55), 0)
				}
			})

			// Paint crisp, synchronized line numbers into the left gutter margin.
			area.DrawOver(func(p *ui.Painter, r ui.Rect) {
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: gutterW, H: r.H}, semantic.Surface.Page, 0)
				p.Line(r.X+gutterW, r.Y, r.X+gutterW, r.Y+r.H, 1, semantic.Border.Variant.Alpha(0.45))

				numSize := max(10, fontSize*0.86)
				numYOff := (lineH - numSize*1.15) / 2
				for i := firstLine; i <= lastLine; i++ {
					var top float32
					if cp.lines.Count() > i {
						top = cp.lines.Top(i)
					} else {
						top = float32(i) * lineH
					}
					y := r.Y + padTop + top - cp.vscroll.Y
					if y+lineH < r.Y || y > r.Y+r.H {
						continue
					}
					ink := semantic.Text.Muted.Alpha(0.50)
					if i == caretLineIdx && focused {
						ink = semantic.Text.Default.Alpha(0.82)
					}
					label := strconv.Itoa(i + 1)
					numSpan := ui.Span{
						Text:     label,
						Font:     theme.MonoFontFamily,
						Size:     numSize,
						Features: "tnum",
						Color:    ink,
					}
					tw, _ := p.MeasureText(0, numSpan)
					nx := max(r.X+4*k, r.X+gutterW-10*k-tw)
					p.RichText(nx, y+numYOff, 0, numSpan)
				}
			})

			// 3. Minimalist floating bottom-right corner status (Ln:Col · lang + Float toggle).
			a.codeCornerStatus(c, semantic, cp, key, caretLine, caretCol, floating, k, animate)
		})
	})
}

func (a *AppState) codeCornerStatus(
	c *ui.Context,
	semantic theme.Theme,
	cp *codePane,
	key string,
	line, col int,
	floating bool,
	k float32,
	animate bool,
) {
	parts := []string{fmt.Sprintf("%d:%d", line, col)}
	if cp.doc.displayLang != "" {
		parts = append(parts, cp.doc.displayLang)
	}
	if cp.doc.readOnly {
		parts = append(parts, locales.CodeReadOnly())
	}
	statusText := strings.Join(parts, " · ")

	row := ui.Row(c).Key("code-status-"+key).Absolute().
		Right(12*k).Bottom(8*k).Gap(6*k).PaddingX(8*k).PaddingY(3*k).
		Radius(6*k).AlignItems(ui.Center).
		Background(semantic.Surface.Page.Alpha(0.86)).ZIndex(5)
	row.Children(func() {
		if !cp.doc.savedAt.IsZero() && time.Since(cp.doc.savedAt) < 1200*time.Millisecond {
			ui.Text(c, locales.SheetSaved()).Font(theme.UIFontFamily).FontSize(11 * k).
				TextColor(semantic.Accent.Foreground).NoWrap()
		}
		goBtn := ui.ButtonBase(c.Key("code-goto-trigger-"+key)).
			PaddingX(2*k).Radius(4*k).FocusRing(false).KeepFocus().Label(locales.CodeGoToLine())
		if goBtn.Clicked() {
			cp.openGoToLine()
		}
		goBtn.Children(func() {
			ui.Text(c, statusText).Font(theme.MonoFontFamily).FontSize(11 * k).
				FontFeatures("tnum").TextColor(semantic.Text.Muted.Alpha(0.75)).NoWrap()
		})
		if !floating {
			floatBtn := ui.ButtonBase(c.Key("code-pop-float-"+key)).
				Size(18*k, 18*k).Radius(4*k).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label(locales.CodeFloatWindow())
			fh := components.HoverAmount(floatBtn, floatBtn.Hovered(), animate)
			floatBtn.Background(components.Blend(semantic.GhostElement.Background, semantic.GhostElement.Hover, fh))
			components.Hint(c, semantic, floatBtn, locales.CodeFloatWindow(), "", components.HintAbove)
			if floatBtn.Clicked() {
				a.FloatCodePane(cp)
			}
			floatBtn.Children(func() {
				ui.Icon(c, components.IconExport.SVG()).FontSize(11 * k).TextColor(semantic.Icon.Muted)
			})
		}
	})
}

func (a *AppState) codeDirtyCloseBanner(c *ui.Context, semantic theme.Theme, cp *codePane, key string, floating bool, k float32, animate bool) {
	ui.Row(c).Key("code-dirty-bar-"+key).WidthPercent(100).Shrink(0).
		Padding(6*k, 12*k, 6*k, 12*k).Gap(8*k).AlignItems(ui.Center).
		Background(semantic.Surface.Elevated).Children(func() {
		ui.Text(c, locales.CodeUnsavedChanges(cp.doc.baseName())).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
		components.Button{
			Key: "code-save-close-" + key, Label: locales.CodeSaveAndClose(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				if err := cp.save(); err == nil {
					a.finishCloseCodePane(cp, floating)
				}
			},
		}.View(c, semantic)
		components.Button{
			Key: "code-discard-close-" + key, Label: locales.CodeDiscard(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				cp.confirmClosePending = false
				cp.forceClose = true
				a.finishCloseCodePane(cp, floating)
			},
		}.View(c, semantic)
		components.Button{
			Key: "code-cancel-close-" + key, Label: locales.Cancel(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				cp.confirmClosePending = false
				cp.focusEditor = true
			},
		}.View(c, semantic)
	})
	ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)
}

func (a *AppState) finishCloseCodePane(cp *codePane, floating bool) {
	if floating {
		if cp.floatWin != nil && !cp.floatWin.IsDestroyed() {
			cp.forceClose = true
			cp.floatWin.Destroy()
		}
		return
	}
	if cp.pageID != 0 {
		for _, col := range a.Workspace.Columns() {
			if col.Page.ID == cp.pageID {
				cp.forceClose = true
				a.closeColumn(columnName(col.ID))
				break
			}
		}
	}
}

func (a *AppState) codeConflictBanner(c *ui.Context, semantic theme.Theme, cp *codePane, key string, k float32, animate bool) {
	ui.Row(c).Key("code-conflict-bar-"+key).WidthPercent(100).Shrink(0).
		Padding(6*k, 12*k, 6*k, 12*k).Gap(8*k).AlignItems(ui.Center).
		Background(semantic.Surface.Elevated).Children(func() {
		ui.Text(c, locales.CodeChangedOnDisk()).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
		components.Button{
			Key: "code-reload-" + key, Label: locales.CodeReload(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() { _ = cp.doc.reloadFromDisk() },
		}.View(c, semantic)
		components.Button{
			Key: "code-keep-" + key, Label: locales.CodeKeepMine(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() { cp.doc.keepMine() },
		}.View(c, semantic)
	})
	ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)
}

func (a *AppState) codeSaveErrorBanner(c *ui.Context, semantic theme.Theme, cp *codePane, key string, k float32, animate bool) {
	ui.Row(c).Key("code-err-bar-"+key).WidthPercent(100).Shrink(0).
		Padding(6*k, 12*k, 6*k, 12*k).Gap(8*k).AlignItems(ui.Center).
		Background(semantic.Surface.Elevated).Children(func() {
		ui.Text(c, cp.doc.saveErr.Error()).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
		components.Button{
			Key: "code-retry-save-" + key, Label: locales.CodeRetry(),
			Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() { _ = cp.save() },
		}.View(c, semantic)
	})
	ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)
}

func (a *AppState) codeFindBar(c *ui.Context, semantic theme.Theme, cp *codePane, key string, matches [][2]int, k float32, animate bool) {
	jumpToMatch := func(delta int) {
		if len(matches) == 0 {
			return
		}
		n := len(matches)
		cp.findMatchIdx = ((cp.findMatchIdx+delta)%n + n) % n
		m := matches[cp.findMatchIdx]
		cp.pendingSel = &[2]int{m[0], m[1]}
		ln, _ := codeLineColForOffset(cp.doc.buf.String(), m[0])
		cp.pendingScrollLine = ln
	}

	ui.Row(c).Key("code-find-bar-"+key).WidthPercent(100).Shrink(0).
		Padding(5*k, 12*k, 5*k, 12*k).Gap(6*k).AlignItems(ui.Center).
		Background(semantic.Surface.Elevated).Children(func() {
		ui.Icon(c, components.IconSearch.SVG()).FontSize(12 * k).TextColor(semantic.Icon.Muted).Shrink(0)
		in := ui.TextInputBase(c.Key("code-find-input-"+key), &cp.findQuery).
			Grow(1).MinWidth(80*k).Font(theme.MonoFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).
			Placeholder(locales.CodeFindPlaceholder()).Label(locales.CodeFindPlaceholder())
		if cp.findFocus {
			cp.findFocus = false
			in.Focus()
		}
		in.OnTextKey(func(tk ui.TextKey) bool {
			switch tk.Key {
			case ui.KeyEscape:
				cp.findOpen = false
				cp.focusEditor = true
				return true
			case ui.KeyEnter:
				if tk.Mods&ui.Shift != 0 {
					jumpToMatch(-1)
				} else {
					jumpToMatch(+1)
				}
				return true
			}
			return false
		})
		countLabel := fmt.Sprintf("%d/%d", 0, 0)
		if len(matches) > 0 {
			countLabel = fmt.Sprintf("%d/%d", cp.findMatchIdx+1, len(matches))
		}
		ui.Text(c, countLabel).Font(theme.MonoFontFamily).FontSize(11 * k).
			FontFeatures("tnum").TextColor(semantic.Text.Muted).Shrink(0)
		components.IconButton{
			Key: "code-find-prev-" + key, Icon: components.IconChevronUp.SVG(), IconSize: 12 * k,
			Label: locales.PreviousMatch(), Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() { jumpToMatch(-1) },
		}.View(c, semantic)
		components.IconButton{
			Key: "code-find-next-" + key, Icon: components.IconChevronDown.SVG(), IconSize: 12 * k,
			Label: locales.NextMatch(), Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() { jumpToMatch(+1) },
		}.View(c, semantic)
		components.IconButton{
			Key: "code-find-close-" + key, Icon: components.IconClose.SVG(), IconSize: 11 * k,
			Label: locales.Close(), Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				cp.findOpen = false
				cp.focusEditor = true
			},
		}.View(c, semantic)
	})
	ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)
}

func (a *AppState) codeGoToLineBar(c *ui.Context, semantic theme.Theme, cp *codePane, key string, lineCount int, k float32, animate bool) {
	submit := func() {
		raw := strings.TrimSpace(strings.TrimPrefix(cp.gotoInput, ":"))
		line, col := 0, 1
		if aStr, bStr, ok := strings.Cut(raw, ":"); ok {
			line, _ = strconv.Atoi(strings.TrimSpace(aStr))
			col, _ = strconv.Atoi(strings.TrimSpace(bStr))
		} else {
			line, _ = strconv.Atoi(raw)
		}
		if line > 0 {
			cp.jumpToLineCol(min(line, lineCount), max(col, 1))
		}
		cp.gotoOpen = false
		cp.focusEditor = true
	}

	ui.Row(c).Key("code-goto-bar-"+key).WidthPercent(100).Shrink(0).
		Padding(5*k, 12*k, 5*k, 12*k).Gap(6*k).AlignItems(ui.Center).
		Background(semantic.Surface.Elevated).Children(func() {
		ui.Text(c, locales.CodeGoToLine()).Font(theme.UIFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Muted).Shrink(0)
		in := ui.TextInputBase(c.Key("code-goto-input-"+key), &cp.gotoInput).
			Grow(1).MinWidth(80*k).Font(theme.MonoFontFamily).FontSize(12 * k).
			TextColor(semantic.Text.Default).
			Placeholder(locales.CodeGoToLinePlaceholder()).Label(locales.CodeGoToLine())
		if cp.gotoFocus {
			cp.gotoFocus = false
			in.Focus()
		}
		in.OnTextKey(func(tk ui.TextKey) bool {
			switch tk.Key {
			case ui.KeyEscape:
				cp.gotoOpen = false
				cp.focusEditor = true
				return true
			case ui.KeyEnter:
				submit()
				return true
			}
			return false
		})
		components.IconButton{
			Key: "code-goto-close-" + key, Icon: components.IconClose.SVG(), IconSize: 11 * k,
			Label: locales.Close(), Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
			Action: func() {
				cp.gotoOpen = false
				cp.focusEditor = true
			},
		}.View(c, semantic)
	})
	ui.Box(c).WidthPercent(100).Height(1).Shrink(0).Background(semantic.Border.Variant)
}
