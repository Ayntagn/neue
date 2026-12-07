package ui

import (
	"regexp"
	"strings"
	"unicode/utf8"

	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/mdshortcuts"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
)

const visualMathMargin = 4
const visualMathMono = "SF Mono, SFMono-Regular, Menlo, Monaco, Consolas, monospace"

type visualMathState struct {
	inline          map[string]visualInlinePaint
	layoutRevision  uint8
	popup           visualInlinePopup
	popupFocus      bool
	input           visualMathInput
	focusBlock      string
	newFence        *wysiwyg.Formula
	newFenceVersion uint64
	hidden          map[string]bool
	activeSource    *visualDisplayMath
	appearance      visualBlockColors
}

type visualInlinePaint struct {
	image    mygoui.ImageSource
	fallback *mygoui.TextLayout
	ink      mygoui.Color
	selected bool
	stale    bool
}

type visualInlinePopup struct {
	id              string
	formula         *wysiwyg.Formula
	source          editor.State
	shortcutSession markdownShortcutSession
	focusPending    bool
}

type visualMathInput struct {
	doc     *richtext.Document
	version uint64
}

func (w *workspaceWYSIWYG) mathTagStyle(tag string, span *mygoui.Span) {
	if tag == wysiwyg.FormulaColorTag {
		span.Font, span.Size, span.Color = visualMathMono, float32(w.fontSize())*.85, w.math.appearance.ink.Alpha(.5)
	}
}

func (m *visualMathState) relayout(c *mygoui.Context) {
	m.layoutRevision++
	c.Invalidate()
}

// EV-UI-152/153: closing a dollar pair or typing space after a bare $$
// acts on committed body input. Applying it to an undo or source reload
// would immediately recreate the object the user just removed.
func (w *workspaceWYSIWYG) watchVisualInput(app *workspaceWindow, edit mygoui.Element, doc *richtext.Document) {
	edit.ObserveInput(func(ev mygoui.InputEvent) {
		w.observeVisualTypewriterInput(doc, ev)
		if ev.Kind == mygoui.InputPointerDown && ev.Button == 0 {
			w.tableSelection = visualTableSelection{}
		}
		if ev.Kind == mygoui.InputText && w.editable(app) {
			w.session.PrepareCalloutTyping()
		}
		if ev.Kind == mygoui.InputText && strings.TrimRight(ev.Text, "$] \t") != ev.Text {
			w.math.input = visualMathInput{doc, doc.Version()}
		} else {
			w.math.input = visualMathInput{}
		}
	})
	edit.OnChange(func() {
		input := w.math.input
		w.math.input = visualMathInput{}
		if input.doc != doc || input.version == doc.Version() || !edit.Focused() || !w.editable(app) {
			return
		}
		a, z := doc.Selection()
		text := doc.Text()
		start, end := text.ParagraphRange(z)
		if a != z || start == z || text.ParagraphStyleAt(start).CodeBlock || text.AttributesAt(z-1).Code {
			return
		}
		value := text.Slice(start, z).String()
		style := text.ParagraphStyleAt(start)
		if (value == "$$ " || value == "$$\t") && z == end && style.Heading == 0 && !style.Quote && style.List == richtext.NoList {
			doc.SetSelection(start, z)
			w.insertVisualDisplayMath(app, "")
			return
		}
		if z == end && style.Heading == 0 && !style.Quote && style.List == richtext.NoList && style.Indent == 0 {
			if trimmed := strings.TrimRight(value, " \t"); len(trimmed) < len(value) &&
				(trimmed == "---" || trimmed == "***" || trimmed == "___") {
				if w.session.InsertDividerAt(start, z, trimmed) {
					w.sync(app)
					return
				}
			}
		}
		if z == end && (strings.HasSuffix(value, " ") || strings.HasSuffix(value, "\t")) &&
			wysiwyg.CalloutParagraphID(text, start) == "" && style.List == richtext.NoList && style.Heading == 0 {
			trimmed := strings.TrimSpace(value)
			candidate := trimmed
			if !style.Quote {
				if strings.HasPrefix(trimmed, ">") {
					candidate = strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
				} else {
					candidate = ""
				}
			} else if start > 0 && text.ParagraphStyleAt(start-1).Quote {
				candidate = ""
			}
			if header, ok := callout.ParseHeader(candidate); ok && strings.TrimSpace(candidate[header.TitleOffset:]) == "" {
				if w.session.CompleteTypedCallout(true) {
					w.sync(app)
					return
				}
			}
		}
		if strings.HasSuffix(value, "]]") && w.completeTypedWikilink(app, doc) {
			return
		}
		if offset, source, ok := closingInlineFormula(value); ok {
			start += utf8.RuneCountInString(value[:offset])
			for _, run := range text.Runs(start, z) {
				if run.Attributes.Code || run.Attributes.Attachment != nil {
					return
				}
			}
			w.session.ReplaceInlineFormula(start, z, source)
			w.sync(app)
		}
	})
}

func (w *workspaceWYSIWYG) completeTypedWikilink(app *workspaceWindow, doc *richtext.Document) bool {
	if !w.editable(app) || w.session.Document != doc {
		return false
	}
	a, z := doc.Selection()
	if a != z || z == 0 {
		return false
	}
	text := doc.Text()
	start, _ := text.ParagraphRange(z)
	if text.ParagraphStyleAt(start).CodeBlock || text.AttributesAt(z-1).Code || text.AttributesAt(z-1).Link != "" {
		return false
	}
	value := text.Slice(start, z).String()
	if !strings.HasSuffix(value, "]]") {
		return false
	}
	links := vaultindex.Wikilinks(value)
	if len(links) == 0 {
		return false
	}
	last := links[len(links)-1]
	if last.End != len(value) {
		return false
	}
	if last.Embed && workspace.IsPreviewImagePath(last.Target) {
		return false
	}
	runeStart := start + utf8.RuneCountInString(value[:last.Start])
	for _, run := range text.Runs(runeStart, z) {
		if run.Attributes.Code || run.Attributes.Attachment != nil || run.Attributes.Link != "" {
			return false
		}
	}
	token := value[last.Start:last.End]
	if w.session.ReplaceInlineWikilink(runeStart, z, token) {
		w.sync(app)
		return true
	}
	return false
}

var closingInlineMath = regexp.MustCompile(`(?:^|[^$\\])\$([^$\n]+)\$$`)

func closingInlineFormula(value string) (int, string, bool) {
	match := closingInlineMath.FindStringSubmatchIndex(value)
	if match == nil {
		return 0, "", false
	}
	return match[2] - 1, value[match[2]:match[3]], true
}

func (w *workspaceWYSIWYG) drawInlineFormulas(c *mygoui.Context, app *workspaceWindow, edit mygoui.Element, renderer *workspaceMathRender,
	font mygoui.Font, viewport mygoui.Rect, padding float32, text richtext.Text, boxes []richtext.ParagraphBox, anchor, caret int) {
	selected, selectionOK := wysiwyg.FormulaAt(text, min(anchor, caret))
	selectedAt := min(anchor, caret)
	if !selectionOK || selected.Block || max(anchor, caret)-min(anchor, caret) != 1 || !w.editable(app) {
		selected = nil
		w.math.popup = visualInlinePopup{}
	}
	var openAt mygoui.Rect
	var visible map[string]bool
	editable := w.editable(app)
	doc := w.session.Document
	colors := w.math.appearance
	wrap := max(1, int(viewport.W-2*padding-8))
	for _, box := range boxes {
		_, end := text.ParagraphRange(box.Start)
		for offset, run := range text.Runs(box.Start, end) {
			object := run.Attributes.Attachment
			if object == nil {
				continue
			}
			f, ok := object.Data.(*wysiwyg.Formula)
			if !ok || f.Block {
				continue
			}
			if visible == nil {
				visible = make(map[string]bool)
			}
			visible[f.Tag()] = true
			// The suffix is a separate text run and remains part of the note.
			tail := text.Slice(offset+1, min(end, offset+32)).String()
			ink, length := wysiwyg.FormulaColor(tail, colors.ink)
			if length == 0 {
				ink = colors.accent
			}
			r, laidOut := doc.AttachmentBounds(offset)
			isSelected := f == selected && offset == selectedAt
			w.measureInlineFormula(c, app, renderer, f, offset, font.Size, ink, isSelected, wrap)
			if !laidOut || r.Y+r.H <= 0 || r.Y >= viewport.H {
				continue
			}
			if isSelected {
				openAt = r
			}
			if editable {
				mygoui.ButtonBase(c.Key(f.Tag()).Key(offset)).Absolute().Left(r.X).Top(r.Y).Size(r.W, r.H).
					Label("Inline formula " + f.Source).AccessSelected(isSelected).KeepFocus().TabStop(false).
					Cursor(mygoui.CursorPointer).OnClick(func() {
					if w.editable(app) {
						w.session.Document.SetSelection(offset, offset+1)
						w.focus = true
					}
				})
			}
		}
	}
	for tag := range w.math.inline {
		if !visible[tag] {
			delete(w.math.inline, tag)
		}
	}
	if !editable {
		return
	}
	if selected != nil {
		offset := min(anchor, caret)
		edit.OnShortcut(0, mygoui.KeyEscape, func() {}).OnShortcut(0, mygoui.KeyRight, func() {
			doc.SetSelection(offset+1, offset+1)
		}).OnShortcut(0, mygoui.KeyLeft, func() {
			doc.SetSelection(offset, offset)
		}).OnShortcut(0, mygoui.KeyEnter, func() {
			w.session.SplitBeforeInlineFormula(offset)
			w.sync(app)
		})
		if openAt.W > 0 && !w.blockMenu.open && !app.commandPalette.open && !app.quickSwitcher.open && !w.linkOpen {
			w.drawInlineMathPopup(c, app, colors, viewport, openAt, offset, selected)
		}
	} else if anchor == caret {
		if before, ok := wysiwyg.FormulaAt(text, caret-1); ok && !before.Block {
			edit.OnShortcut(0, mygoui.KeyLeft, func() { doc.SetSelection(caret-1, caret) })
		}
	}
}

func (w *workspaceWYSIWYG) measureInlineFormula(c *mygoui.Context, app *workspaceWindow, renderer *workspaceMathRender,
	f *wysiwyg.Formula, offset int, size float32, ink mygoui.Color, selected bool, wrap int) {
	img, stale := renderer.formulaWithFallback(app.win, f.ID, f.Source, false, size, ink, wrap)
	var fallback *mygoui.TextLayout
	width, ascent, descent := img.Width, img.Ascent, img.Height-img.Ascent
	if img.Image == nil {
		value := f.Source
		if value == "" {
			value = "$$"
		}
		font := mygoui.Font{Family: visualMathMono, Size: size, LineHeight: 1.4}
		fallback = mygoui.ShapeText(value, font, float32(wrap))
		var height float32
		width, height = fallback.Size()
		ascent, descent = size, max(size*.4, height-size)
	}
	const inset = 4
	ascent, descent = ascent+2, descent+2
	tag := f.Tag()
	if w.math.inline == nil {
		w.math.inline = make(map[string]visualInlinePaint)
	}
	paints := w.math.inline
	paints[tag] = visualInlinePaint{image: img.Image, fallback: fallback, ink: ink, selected: selected, stale: stale}
	changed := f.SetVisual(min(float32(wrap), width)+2*inset, ascent, descent, func(p *mygoui.Painter, r mygoui.Rect) {
		box, ok := paints[tag]
		if !ok {
			return
		}
		if box.selected {
			p.Fill(r, box.ink.Alpha(.15), 2)
		}
		r.X += inset
		r.W = max(1, r.W-2*inset)
		r.Y += 2
		r.H = max(1, r.H-4)
		if box.image != nil {
			if box.stale {
				if bmp, ok := box.image.(*mygoui.Bitmap); ok {
					p.ImageRegion(bmp, mygoui.Rect{}, r, mygoui.ImageOptions{Tint: mygoui.RGBA(255, 255, 255, 0.45)})
					return
				}
			}
			p.Image(box.image, r, mygoui.Contain)
		} else if box.fallback != nil {
			_, h := box.fallback.Size()
			color := box.ink
			if box.stale {
				color = color.Alpha(0.45)
			}
			p.Clip(r, 0, func() { p.TextLayout(box.fallback, r.X, r.Y+(r.H-h)/2, color) })
		}
	})
	if changed {
		w.session.Document.InvalidateParagraphLayout(offset)
		c.Invalidate()
	}
}

// EV-UI-152: the one-line TeX field is 174 points wide until its content
// grows, and the picker stays anchored to the selected inline object.
func (w *workspaceWYSIWYG) drawInlineMathPopup(c *mygoui.Context, app *workspaceWindow, colors visualBlockColors,
	viewport, anchor mygoui.Rect, offset int, f *wysiwyg.Formula) {
	font := mygoui.Font{Family: visualMathMono, Size: 15, LineHeight: 1.2}
	state := &w.math.popup
	if state.id != f.ID || state.formula != f || state.source.Buffer == nil {
		buf := editor.NewBuffer(f.Source)
		buf.SetLanguage(&latexSourceLanguage)
		focusPending := w.math.popupFocus
		w.math.popupFocus = false
		*state = visualInlinePopup{
			id:           f.ID,
			formula:      f,
			focusPending: focusPending,
			source: editor.State{
				Buffer:          buf,
				Label:           "Inline formula source",
				Font:            font,
				LineHeight:      1.2,
				SoftWrap:        true,
				Indent:          editor.IndentSpaces,
				TabSize:         2,
				NoScrollPastEnd: true,
				NoFolding:       true,
				NoAutoClose:     true,
				NoIndentGuides:  true,
				NoActiveLine:    true,
				NoScrollbars:    true,
				LineNumbers:     editor.LineNumbersOff,
			},
		}
		state.source.Select(len(f.Source), len(f.Source))
	} else if w.math.popupFocus {
		state.focusPending = true
		w.math.popupFocus = false
	}
	value := state.source.Buffer.String()
	width, _ := mygoui.ShapeText(value, font, 0).Size()
	fieldWidth := min(max(1, viewport.W-52), max(174, min(294, width+12)))
	lines := len(mygoui.ShapeText(value, font, fieldWidth).Lines())
	fieldHeight := float32(max(1, min(6, lines))*18 + 6)
	width = fieldWidth + 48
	height := max(28, fieldHeight) + 4
	x := max(0, min(viewport.W-width, anchor.X+(anchor.W-width)/2))
	y := anchor.Y + anchor.H + 10
	if y+height > viewport.H {
		y = max(0, anchor.Y-height-10)
	}
	commit := func(nextValue string) {
		if w.editable(app) {
			if next, ok := w.session.ChangeFormula(offset, f, nextValue, f.Language); ok {
				state.formula = next
				w.sync(app)
			}
			w.focus = true
		}
	}
	edTheme := editor.DefaultTheme(c.Theme())
	edTheme.Background = colors.surface
	edTheme.Text = colors.ink
	edTheme.Tokens[editor.TokenFunction].Color = colors.accent
	state.source.Theme = edTheme
	state.source.ReadOnly = !w.editable(app)
	state.source.OnInput = func(event mygoui.InputEvent) bool {
		if !w.editable(app) {
			return false
		}
		var config *mdshortcuts.Config
		if app.preferences != nil {
			config = &app.preferences.MarkdownShortcuts
		}
		if event.Kind == mygoui.InputKeyDown {
			if event.Key == mygoui.KeyEscape && event.Mods == 0 {
				return true
			}
			if event.Key == mygoui.KeyEnter && event.Mods&(mygoui.Cmd|mygoui.Ctrl) != 0 {
				return true
			}
			if event.Key == mygoui.KeyEnter && event.Mods == 0 {
				if config != nil && config.Enabled && config.MatrixShortcuts &&
					applyEditorMatrixShortcut(&state.source, event, true, mdshortcuts.InlineMathMode) {
					return true
				}
				commit(state.source.Buffer.String())
				return true
			}
		}
		if applyEditorMarkdownShortcut(&state.source, config, &state.shortcutSession, event, true, mdshortcuts.InlineMathMode) {
			return true
		}
		if !state.shortcutSession.tabOwned && pairMathEditorInput(&state.source, event) {
			return true
		}
		return false
	}
	mygoui.Row(c.Key("inline formula popover")).Absolute().Left(x).Top(y).Size(width, height).
		Padding(2, 6, 2, 12).AlignItems(mygoui.Start).Gap(6).Role(mygoui.RoleGroup).Label("Edit inline formula").
		Background(colors.surface).Radius(8).Shadow(0, 2, 6, 0, mygoui.RGBA(0, 0, 0, .12)).Children(func() {
		input := editor.View(c.Key(f.ID), &state.source).Size(fieldWidth, fieldHeight)
		if state.focusPending {
			input.Focus()
			state.focusPending = false
		}
		check := mygoui.Hex("#817567")
		mygoui.ButtonBase(c.Key("apply inline formula")).Size(24, 24).Radius(8).KeepFocus().
			Label("Apply formula").Cursor(mygoui.CursorPointer).OnClick(func() { commit(state.source.Buffer.String()) }).
			DrawOver(func(p *mygoui.Painter, r mygoui.Rect) {
				p.StrokePolyline([][2]float32{{r.X + 6, r.Y + 12}, {r.X + 10, r.Y + 16}, {r.X + 18, r.Y + 8}}, 2, check)
			})
	})
}

func (w *workspaceWYSIWYG) handleVisualInput(app *workspaceWindow, doc *richtext.Document, event mygoui.InputEvent) bool {
	if w.applyVisualProseShortcut(app, doc, event) {
		return true
	}
	return w.pairVisualInput(app, doc, event)
}

func (w *workspaceWYSIWYG) applyVisualProseShortcut(app *workspaceWindow, doc *richtext.Document, event mygoui.InputEvent) bool {
	if app.preferences == nil || !w.editable(app) || w.session.Document != doc || app.inspection ||
		app.document.Path != "" && !workspace.IsMarkdownPath(app.document.Path) {
		return false
	}
	config := &app.preferences.MarkdownShortcuts
	if !config.Enabled || len(config.Rules) == 0 {
		return false
	}
	var typed string
	switch {
	case event.Kind == mygoui.InputText && event.Text != "":
		typed = event.Text
	case event.Kind == mygoui.InputKeyDown && event.Key == mygoui.KeyTab && event.Mods == 0:
	default:
		return false
	}
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	text := doc.Text()
	paraStart, paraEnd := text.ParagraphRange(start)
	if end > paraEnd {
		return false
	}
	if text.ParagraphStyleAt(paraStart).CodeBlock {
		return false
	}
	attrs := doc.TypingAttributes()
	if attrs.Code || attrs.Attachment != nil || attrs.Link != "" || attrs.Tag == wysiwyg.FormulaColorTag {
		return false
	}
	program, err := config.Program()
	if err != nil {
		return false
	}
	lineBefore := text.Slice(paraStart, start).String()
	selection := text.Slice(start, end).String()
	lineAfter := text.Slice(end, paraEnd).String()
	match, ok := program.MatchChunks(mdshortcuts.ChunkInput{
		LineStart:     0,
		Start:         len(lineBefore),
		End:           len(lineBefore) + len(selection),
		LineBefore:    lineBefore,
		Selection:     selection,
		LineAfter:     lineAfter,
		Typed:         typed,
		UseForcedMode: true,
		ForcedMode:    mdshortcuts.TextMode,
	})
	if !ok || match.Start < 0 || match.Start > len(lineBefore) {
		return false
	}
	runeStart := paraStart + utf8.RuneCountInString(lineBefore[:match.Start])
	runeEnd := end
	for _, run := range text.Runs(runeStart, runeEnd) {
		if run.Attributes.Code || run.Attributes.Attachment != nil || run.Attributes.Link != "" {
			return false
		}
	}
	snippet, err := editor.ParseSnippet(match.Template)
	if err != nil {
		return false
	}
	expanded := snippet.Text()
	lead := len(expanded) - len(strings.TrimLeft(expanded, " \t"))
	if lead > 0 && match.Start+lead <= len(lineBefore) && lineBefore[match.Start:match.Start+lead] == expanded[:lead] {
		runeStart += utf8.RuneCountInString(expanded[:lead])
	}
	tpl := strings.TrimSpace(match.Template)
	trimmed := strings.TrimSpace(expanded)
	// Display math trigger (e.g. `dm` -> `$$\n$0\n$$`, encoded as `\$\$\n${1}\n\$\$`).
	if strings.HasPrefix(tpl, `\$\$`) && strings.HasSuffix(tpl, `\$\$`) && len(tpl) >= 8 &&
		strings.HasPrefix(trimmed, "$$") && strings.HasSuffix(trimmed, "$$") && len(trimmed) >= 4 {
		inner := strings.TrimSpace(trimmed[2 : len(trimmed)-2])
		doc.SetSelection(runeStart, runeEnd)
		if f, inserted := w.session.InsertDisplayFormula(inner); inserted {
			w.math.focusBlock = f.ID
			w.focus = false
			w.sync(app)
			return true
		}
		return false
	}
	// Inline math trigger (e.g. `mk` -> `$$0$`, encoded as `\$${1}\$`).
	if strings.HasPrefix(tpl, `\$`) && strings.HasSuffix(tpl, `\$`) &&
		!strings.HasPrefix(tpl, `\$\$`) && !strings.HasSuffix(tpl, `\$\$`) &&
		strings.HasPrefix(trimmed, "$") && strings.HasSuffix(trimmed, "$") && len(trimmed) >= 2 {
		inner := trimmed[1 : len(trimmed)-1]
		w.session.ReplaceInlineFormula(runeStart, runeEnd, inner)
		doc.SetSelection(runeStart, runeStart+1)
		w.math.popupFocus = true
		w.sync(app)
		return true
	}
	return false
}

func (w *workspaceWYSIWYG) insertVisualDisplayMath(app *workspaceWindow, source string) {
	doc := w.session.Document
	a, z := doc.Selection()
	atEnd := max(a, z) == doc.Text().Len()
	if f, ok := w.session.InsertDisplayFormula(source); ok {
		w.sync(app)
		w.focus = !atEnd
		if atEnd {
			w.math.focusBlock = f.ID
		}
	}
}
