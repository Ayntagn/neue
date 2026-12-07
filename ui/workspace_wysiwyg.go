package ui

import (
	"log"
	"math"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/richtext"
)

type workspaceWYSIWYG struct {
	session        *wysiwyg.Session
	size           int
	pageWidth      bool
	focus          bool
	propertiesOpen bool
	linkOpen       bool
	linkFocus      bool
	linkURL        string
	linkProblem    string
	linkCell       *visualTableCell
	find           workspaceWYSFind
	diagramEdit    workspaceDiagramEdit
	queryEdit      workspaceQueryEdit
	apiEdit        workspaceAPIEdit
	disclosureEdit workspaceDisclosureEdit
	rawEdit        workspaceRawBlockEdit
	queryResults   map[*wysiwyg.QueryBlock]*visualQueryResult
	queryVersion   uint64
	math           visualMathState
	wikilink       visualWikilinkPopup
	typewriter     visualTypewriterState
	images         *visualImageCache
	imageResize    visualImageResize
	imageCaption   func()
	tableFocus     *tableFocusRequest
	focusedCell    *visualTableCell
	tableSelection visualTableSelection
	tableMenu      visualTableSelection
	tableHover     visualTableHandles
	tableDrag      visualTableDrag
	blockMenu      visualBlockMenu
	blockGutter    visualBlockGutter
}

func (w *workspaceWYSIWYG) reset() {
	*w = workspaceWYSIWYG{size: w.size, pageWidth: w.pageWidth}
}

func (w *workspaceWYSIWYG) sync(app *workspaceWindow) {
	if w.session != nil {
		if source := w.math.activeSource; source != nil {
			w.updateDisplayMath(source)
		}
		w.session.Sync(app.draft)
	}
}

func (w *workspaceWYSIWYG) flush(app *workspaceWindow) {
	if w.focusedCell != nil {
		w.syncVisualTableCell(app, w.focusedCell)
	}
	if w.imageCaption != nil {
		w.imageCaption()
	}
	w.finishDiagramEdit(app, true, false)
	w.finishQueryEdit(app, true, false)
	w.finishAPIEdit(app, true, false)
	w.finishDisclosureEdit(app, true, false)
	w.finishRawBlockEdit(app, true, false)
	w.sync(app)
}

func (w *workspaceWYSIWYG) editable(app *workspaceWindow) bool {
	return !app.modalOpen && w.session != nil && w.session.Document != nil && w.session.Current(app.draft)
}

type visualBlockHeight interface {
	Height() float32
	ReserveHeight(float32)
}

// Reserve the space on the paragraph currently holding the rendered block.
// The offset from a previous frame may now identify a different attachment.
func (w *workspaceWYSIWYG) reserveAttachmentHeight(c *mygoui.Context, offset int, block visualBlockHeight, height float32) {
	if block.Height() == height {
		return
	}
	document := w.session.Document
	text := document.Text()
	if offset < 0 || offset >= text.Len() {
		return
	}
	attachment := text.AttributesAt(offset).Attachment
	if attachment == nil || attachment.Data != block {
		return
	}
	block.ReserveHeight(height)
	document.InvalidateParagraphLayout(offset)
	c.Invalidate()
}

func (w *workspaceWYSIWYG) openSession(app *workspaceWindow) {
	if w.session == nil || !w.session.Current(app.draft) {
		w.reset()
		w.session = wysiwyg.Open(app.draft)
		if w.session.Document != nil {
			w.session.Document.SetSelection(0, 0)
			w.focus = true
		}
	}
}

func (w *workspaceWYSIWYG) prosePadding(app *workspaceWindow, paneWidth float32) float32 {
	fontSize := float32(w.fontSize())
	minGutter := fontSize
	targetWidth := float32(math.Round(700.0 * float64(fontSize) / 19.0))
	if app != nil && app.preferences != nil && app.preferences.SourceProseWidth > 0 {
		targetWidth = float32(app.preferences.SourceProseWidth)
	}
	if paneWidth <= 2*minGutter {
		return max(0, paneWidth/4)
	}
	return max(minGutter, (paneWidth-targetWidth)/2)
}

func (w *workspaceWYSIWYG) sourceOffsetForCaret(draft *editor.Buffer) (int, bool) {
	if w == nil || w.session == nil || w.session.Document == nil || draft == nil || !w.session.Current(draft) {
		return 0, false
	}
	w.session.Sync(draft)
	_, caret := w.session.Document.Selection()
	return w.session.SourceOffsetForVisual(caret)
}

func (w *workspaceWYSIWYG) focusSourceOffset(app *workspaceWindow, offset int) {
	if w == nil || app == nil || app.draft == nil {
		return
	}
	w.openSession(app)
	if w.session == nil || w.session.Document == nil {
		return
	}
	if visual, ok := w.session.VisualOffsetForSource(offset); ok {
		w.session.Document.SetSelection(visual, visual)
		w.focus = true
	}
}

func (w *workspaceWYSIWYG) draw(c *mygoui.Context, app *workspaceWindow) {
	if app.draft == nil {
		return
	}
	w.openSession(app)
	if w.find.open && w.session.Document != nil {
		w.drawFind(c, app)
	}
	if w.linkOpen {
		w.linkEditor(c, app)
	}

	const pageMaxWidth = 916 + 2*48
	width, _ := c.Size()
	if !app.focusMode {
		width -= activityRailWidth
	}
	if app.vaultPanelVisible() {
		width -= explorerPanelWidth
	}
	if app.inspectorPanelVisible() {
		width -= app.inspectorWidth()
	}
	if w.pageWidth {
		width = min(pageMaxWidth, width)
	}
	padding := w.prosePadding(app, width)
	mygoui.Column(c.Key("wysiwyg-document")).Grow(1).MinHeight(0).FillWidth().
		AlignItems(mygoui.Center).Label("cyberWriter WYSIWYG").Children(func() {
		page := mygoui.Column(c.Key(w.session)).Grow(1).MinHeight(0).FillWidth()
		if w.pageWidth {
			page.MaxWidth(pageMaxWidth)
		}
		page.Children(func() {
			if properties := strings.TrimSpace(w.session.Properties); properties != "" {
				mygoui.Collapsible(c, "Document properties", &w.propertiesOpen, func() {
					mygoui.Scroll(c).MaxHeight(112).FillWidth().Children(func() {
						mygoui.Text(c, properties).Font("monospace").FontSize(12)
					})
				}).Margin(4, padding, 0)
			}
			if w.session.Document == nil {
				w.readOnly(c, app, padding)
				return
			}
			w.editor(c, app, padding)
		})
	})
}

// EV-UI-021 measured the body at 15 points. Heading multipliers come
// from the document styling declarations in EV-UI-011.
var wysHeadingSizes = [...]float32{2.05, 1.65, 1.4, 1.2, 1.05, 0.95}

func (app *workspaceWindow) isStudioWYSIWYGTheme(c *mygoui.Context) bool {
	if app == nil || app.blackout || (c != nil && c.Preferences().HighContrast) {
		return false
	}
	switch app.appAppearance() {
	case appearanceStudioDark, appearanceStudioLight, appearanceSystem:
		return true
	default:
		return false
	}
}

func (w *workspaceWYSIWYG) editor(c *mygoui.Context, app *workspaceWindow, padding float32) {
	verticalPadding := float32(24)
	if app.blackout {
		// EV-UI-036 measures glyphs relative to the WYSIWYG host frame.
		verticalPadding = 72
	} else if app.preferences != nil && app.preferences.TypewriterMode {
		if _, h := c.Size(); h > 0 {
			verticalPadding = min(360, max(24, h*0.38))
		}
	}
	verticalPadding += float32(w.math.layoutRevision) / 65536
	theme := &richtext.Theme{
		ParagraphSpacing: 0.75, Padding: [2]float32{padding, verticalPadding},
		QuoteBar: mygoui.RGBA(127, 127, 127, 0),
	}
	if !c.Preferences().HighContrast {
		if app.isStudioWYSIWYGTheme(c) {
			p := app.studioPalette(c)
			theme.CodeBlockBackground = p.Inset
			theme.CodeBlockText = p.TextPrimary
			theme.CodeBackground = p.Inset
			theme.Code = p.TextHeading
		} else {
			theme.CodeBlockBackground, theme.CodeBlockText = zedCodeTheme.Background, zedCodeTheme.Text
		}
	}
	for level, size := range wysHeadingSizes {
		theme.Headings[level].Size = size
		if app.blackout {
			theme.Headings[level].Weight = 400
		}
	}
	viewport := mygoui.Box(c.Key("visual viewport")).Grow(1).MinHeight(0).FillWidth().Clip()
	renderer := mygoui.Local(viewport, "formula renderer", func() workspaceMathRender { return workspaceMathRender{} })
	viewport.Children(func() {
		w.visualSurface(c, app, viewport, padding, theme, renderer)
	})
}

func (w *workspaceWYSIWYG) visualSurface(c *mygoui.Context, app *workspaceWindow, surface mygoui.Element, padding float32, theme *richtext.Theme, renderer *workspaceMathRender) {
	document := w.session.Document
	streaming := false
	if request := app.ai.request; request != nil && request.visualWriteback != nil {
		if preview := request.visualWriteback.previewFor(app, document); preview != nil {
			document, streaming = preview, true
		}
	}
	// Interactive overlays are siblings of the text editor. Give wheel
	// input a route to it after those overlays and their controls.
	surface.HandleInput(func(event mygoui.InputEvent) bool {
		if event.Kind == mygoui.InputScroll {
			w.typewriter.manualHold = time.Now().Add(visualTypewriterManualHold)
			return document.ScrollBy(event.DY)
		}
		return false
	})
	w.focusedCell = nil
	w.math.activeSource = nil
	w.imageCaption = nil
	w.retainQueryResults()
	if q := w.queryEdit; q.query != nil {
		if current, ok := w.session.QueryAt(q.offset); !ok || current != q.query {
			w.queryEdit = workspaceQueryEdit{}
		}
	}
	if a := w.apiEdit; a.block != nil {
		if current, ok := w.session.APIAt(a.offset); !ok || current != a.block {
			w.apiEdit = workspaceAPIEdit{}
		}
	}
	if d := w.disclosureEdit; d.block != nil {
		if current, ok := w.session.DisclosureAt(d.offset); !ok || current != d.block {
			w.disclosureEdit = workspaceDisclosureEdit{}
		}
	}
	if r := w.rawEdit; r.block != nil {
		if current, ok := w.session.RawBlockAt(r.offset); !ok || current != r.block {
			w.rawEdit = workspaceRawBlockEdit{}
		}
	}
	if colors := app.blockMenuColors(); colors != w.math.appearance {
		w.math.appearance = colors
		w.math.relayout(c)
	}
	font := mygoui.Font{Family: c.Theme().Font, Size: float32(w.fontSize())}
	services := c.Services()
	origin := app.previewOrigin()
	var imageWidth float32
	edit := richtext.Editor(c.Key("visual-editor"), document, richtext.EditorOptions{
		Label: "WYSIWYG editor", Font: font,
		Theme: theme, ReadOnly: app.modalOpen || streaming,
		OnInput:        func(event mygoui.InputEvent) bool { return w.handleVisualInput(app, document, event) },
		TransformInput: visualMixedLanguageInput,
		OnPaste:        func(start, end int) bool { return w.pasteVisualNote(app, services, start, end) },
		OnLink:         func(target string) { w.followLink(app, target) },
		OnLinkCommand:  app.toggleCommandPalette,
		TagStyle:       w.visualTagStyle,
		DrawAttachment: func(p *mygoui.Painter, rect mygoui.Rect, at *richtext.Attachment, offset int, selected bool) bool {
			picture, ok := at.Data.(*wysiwyg.Image)
			if !ok {
				return false
			}
			if imageWidth > 0 && (!picture.Block || !visualImageIsBlock(document.Text(), offset, picture)) {
				w.paintInlineImage(app, origin, p, rect, picture, imageWidth, selected)
			}
			return true
		},
	}).Grow(1).MinHeight(0).FillWidth().Radius(0).Border(0, c.Theme().Border).
		Background(mygoui.Transparent).OnShortcut(mygoui.Cmd, mygoui.KeyBackquote, func() { w.format(app, inlineCodeFormat) })
	if !streaming && w.editable(app) {
		edit.OnShortcut(mygoui.Cmd, mygoui.KeyL, func() { w.format(app, linkFormat) })
		edit.OnShortcut(mygoui.Cmd|mygoui.Shift, mygoui.KeyBackslash, func() { w.format(app, clearFormattingFormat) })
	}
	edit.ContextMenu(func(m *mygoui.Menu) {
		m.EditItems()
		app.snippetCaptureMenu(m)
	})
	if !streaming && w.editable(app) && !app.inspection &&
		(app.document.Path == "" || workspace.IsMarkdownPath(app.document.Path)) {
		w.dropInVisualNote(app, edit)
	}
	if w.focus && !app.modalOpen {
		edit.Focus()
		w.focus = false
	}
	viewport := edit.Bounds()
	viewportWidth := viewport.W
	imageWidth = viewportWidth - 2*padding
	if streaming {
		return
	}
	text := document.Text()
	anchor, caret := document.Selection()
	if w.editable(app) {
		formula, namedCode := wysiwyg.FormulaAt(text, min(anchor, caret))
		if text.ParagraphStyleAt(caret).CodeBlock || (namedCode && formula.Block && !formula.IsLaTeX()) {
			edit.OnShortcut(mygoui.Cmd|mygoui.Alt, mygoui.KeyE, func() {
				w.editVisualCodeExternally(app, min(anchor, caret))
			})
		}
	}
	boxes := document.VisibleParagraphs()
	w.applyVisualTypewriter(c, app, edit, document, viewport, theme.Padding[1], text, boxes, anchor, caret)
	w.drawCallouts(c, viewport, padding, text, boxes, app.calloutStyles())
	w.drawFindMarks(c, app, text, boxes, viewportWidth, theme, font)
	x, y, over := edit.PointerPosition()
	pointer := mygoui.Point{X: x, Y: y}
	images := visualImageFrame{viewport: viewport, padding: padding, pointer: pointer, hovered: over,
		start: min(anchor, caret), end: max(anchor, caret), font: font}
	w.watchVisualInput(app, edit, document)
	if w.session.TableCount() > 0 {
		// A text-field AX node hides its descendants. The editor remains
		// the scroll handler for the accessible cell editors it contains.
		if anchor == caret && edit.Focused() {
			// At a table boundary, move across the block instead of joining
			// it into an ordinary paragraph. A range can still delete it.
			if _, ok := w.session.TableAt(caret - 2); ok && text.Slice(caret-1, caret).String() == "\n" {
				edit.OnShortcut(0, mygoui.KeyBackspace, func() { document.SetSelection(caret-2, caret-2) })
			}
			if _, ok := w.session.TableAt(caret + 1); ok && text.Slice(caret, caret+1).String() == "\n" {
				edit.OnShortcut(0, mygoui.KeyDelete, func() { document.SetSelection(caret+2, caret+2) })
			}
		}
	}
	if w.session.TableCount() > 0 || w.session.HasQueries() || w.session.HasAPIBlocks() ||
		w.session.HasDisclosures() || w.session.HasRawBlocks() {
		// Wheel events over results scroll the editor, and a group keeps
		// the interactive block actions visible in the accessibility tree.
		edit.Role(mygoui.RoleGroup).Children(func() {
			previousHover := w.tableHover
			w.tableHover = visualTableHandles{}
			for _, box := range boxes {
				if table, ok := w.session.TableAt(box.Start); ok {
					w.drawVisualTable(c, app, padding, viewportWidth, box, table, pointer, over, previousHover)
				}
				if query, ok := w.session.QueryAt(box.Start); ok && viewportWidth > 2*padding {
					w.drawQueryCard(c, app, box, query, images)
				}
				if block, ok := w.session.APIAt(box.Start); ok && viewportWidth > 2*padding {
					w.drawAPICard(c, app, box, block, images)
				}
				if block, ok := w.session.DisclosureAt(box.Start); ok && viewportWidth > 2*padding {
					w.drawDisclosureCard(c, app, box, block, images)
				}
				if block, ok := w.session.RawBlockAt(box.Start); ok && viewportWidth > 2*padding {
					w.drawRawBlockCard(c, app, box, block, images)
				}
			}
		})
	}
	for _, box := range boxes {
		if viewportWidth > 2*padding && w.drawVisualImages(c, app, text, box, images) {
			continue
		}
		if formula, ok := wysiwyg.FormulaAt(text, box.Start); ok && formula.Block {
			w.drawDisplayFormula(c, app, renderer, padding, viewportWidth, box, formula)
			continue
		}
		if diagram, ok := w.session.DiagramAt(box.Start); ok {
			top := box.Top + diagramMargin
			hovered := over && x >= padding && x < viewportWidth-padding &&
				y >= top && y < box.Top+box.Height-diagramMargin
			selected := min(anchor, caret) <= box.Start && box.Start < max(anchor, caret)
			w.drawDiagram(c, app, padding, box, diagram, hovered || selected)
			continue
		}
		if box.Top < 0 {
			continue
		}
		if w.session.IsPageBreak(text, box.Start) {
			mygoui.Box(c.Key(box.Start)).Absolute().Left(padding).Right(padding).Top(box.Top).Height(box.Height).
				Role(mygoui.RoleSeparator).Label(wysiwyg.PageBreakLabel).IgnoreInput(true)
		}
		if w.session.IsDivider(text, box.Start) {
			mygoui.Box(c.Key(box.Start).Key("divider")).Absolute().Left(padding).Right(padding).Top(box.Top).Height(box.Height).
				Role(mygoui.RoleSeparator).Label(wysiwyg.DividerLabel).IgnoreInput(true)
		}
		// The native page-break insertion can leave an empty leading heading.
		if box.Start == 0 && text.Len() >= 2 && text.Slice(0, 1).String() == "\n" && w.session.IsPageBreak(text, 1) {
			mygoui.Text(c.Key("empty heading placeholder"), "Please enter...").Absolute().Left(padding).Top(box.Top).
				FontSize(float32(w.fontSize()) * wysHeadingSizes[0]).TextColor(c.Theme().TextMuted).Role(mygoui.RoleNone).IgnoreInput(true)
		}
	}
	p := app.studioPalette(c)
	studioEdgeFade(c.Key("wysiwyg-top-fade"), p.Page, 28, false)
	studioEdgeFade(c.Key("wysiwyg-bottom-fade"), p.Page, 28, true)
	w.drawInlineFormulas(c, app, edit, renderer, font, viewport, padding, text, boxes, anchor, caret)
	wikilinkOpen := w.drawWikilinkAutocomplete(c, app, edit, padding, viewport, text, anchor, caret, boxes)
	if !wikilinkOpen && w.editable(app) && !w.blockMenu.open {
		switch {
		case w.session.CanCompleteTypedCodeFence():
			edit.OnShortcut(0, mygoui.KeyEnter, func() { w.completeVisualCodeFence(app) })
		case w.session.CanCompleteTypedDisplayMath():
			edit.OnShortcut(0, mygoui.KeyEnter, func() { w.completeVisualDisplayMath(app) })
		case w.session.CanCompleteTypedDivider():
			edit.OnShortcut(0, mygoui.KeyEnter, func() {
				if w.session.CompleteTypedDivider() {
					w.sync(app)
				}
			})
		case w.session.CanCompleteTypedTableHeader():
			edit.OnShortcut(0, mygoui.KeyEnter, func() { w.completeVisualTableHeader(app) })
		case w.session.CanCompleteTypedCallout():
			edit.OnShortcut(0, mygoui.KeyEnter, func() {
				if w.session.CompleteTypedCallout(false) {
					w.sync(app)
				}
			})
		case w.session.CanCalloutEnter():
			edit.OnShortcut(0, mygoui.KeyEnter, func() {
				if w.session.CalloutEnter() {
					w.sync(app)
				}
			})
		}
	}
	if w.editable(app) && !w.blockMenu.open && w.session.CanCalloutBackspace() {
		edit.OnShortcut(0, mygoui.KeyBackspace, func() {
			w.session.CalloutBackspace()
			w.sync(app)
		})
	}
	if !w.editable(app) || w.linkOpen || wikilinkOpen || w.diagramEdit.diagram != nil || w.queryEdit.query != nil ||
		w.apiEdit.block != nil || w.disclosureEdit.block != nil || w.rawEdit.block != nil ||
		app.quickSwitcher.open || app.commandPalette.open {
		w.closeBlockControls()
		return
	}
	w.watchBlockMenu(edit, document, text, anchor, caret)
	if w.blockGutter.drag != nil {
		edit.OnShortcut(0, mygoui.KeyEscape, func() { w.cancelBlockGutterDrag() })
	}
	if !w.drawBlockMenu(c, app, edit, padding, viewport, text, anchor, caret, boxes, theme, font) {
		w.drawBlockGutter(c, app, padding, viewport, text, boxes, pointer, over)
	}
}

func visualMixedLanguageInput(text richtext.Text, start, end int, attributes richtext.Attributes, input string) (string, int) {
	if attributes.Code || attributes.Link != "" || attributes.Attachment != nil || attributes.Tag == wysiwyg.FormulaColorTag {
		return input, 0
	}
	var left rune
	for at := start - 1; at >= 0; at-- {
		r := text.RuneAt(at)
		if !unicode.IsMark(r) {
			left = r
			break
		}
	}
	replacement, trailing := spaceMixedLanguage(left, input, text.RuneAt(end))
	if replacement == input || text.ParagraphStyleAt(start).CodeBlock {
		return input, 0
	}
	paragraphStart, paragraphEnd := text.ParagraphRange(start)
	if end > paragraphEnd {
		return input, 0
	}
	// Typing a literal delimiter can start a formula or code span before
	// RichText assigns attributes to it. Check the unfinished source too.
	before := text.Slice(paragraphStart, start).String()
	after := text.Slice(end, paragraphEnd).String()
	line := before + input + after
	if strings.ContainsAny(line, "`~$\\[#:<") || strings.Contains(line, "www.") {
		snapshot := editor.NewBuffer(before + after).Snapshot()
		replacement, trailing = mixedLanguageInsertion(snapshot, len(before), len(before), input)
	}
	if trailing {
		return replacement, 1
	}
	return replacement, 0
}

func (w *workspaceWYSIWYG) completeVisualCodeFence(app *workspaceWindow) {
	if !w.editable(app) {
		return
	}
	formula, diagram, offset, ok := w.session.CompleteTypedFence()
	if !ok {
		return
	}
	if formula != nil {
		w.math.focusBlock = formula.ID
		w.math.newFence, w.math.newFenceVersion = formula, w.session.Document.Version()
	}
	w.sync(app)
	if diagram != nil {
		w.beginDiagramEdit(app, offset, diagram)
	}
}

func (w *workspaceWYSIWYG) completeVisualDisplayMath(app *workspaceWindow) {
	if !w.editable(app) {
		return
	}
	formula, ok := w.session.CompleteTypedDisplayMath()
	if !ok {
		return
	}
	if formula != nil {
		w.math.focusBlock = formula.ID
		w.math.newFence, w.math.newFenceVersion = formula, w.session.Document.Version()
	}
	w.sync(app)
}

func (w *workspaceWYSIWYG) readOnly(c *mygoui.Context, app *workspaceWindow, padding float32) {
	mygoui.Row(c).FillWidth().Shrink(0).AlignItems(mygoui.Center).Gap(8).Padding(6, 12).
		Background(c.Theme().Surface).Children(func() {
		status := "This Markdown uses features that require source editing."
		if w.session.TableCount() > 0 {
			status = "Markdown preview"
		}
		mygoui.Text(c, status).
			Role(mygoui.RoleStatus).FontSize(12).Grow(1).MinWidth(0).Wrap()
		w.tablePicker(c, app)
		mygoui.Button(c, "Edit Source").Disabled(app.modalOpen).OnClick(func() { app.setMode(sourceMode) })
	})
	app.previewPane.init(app)
	if app.previewPane.ready || app.previewPane.awaitingDOM {
		mygoui.Column(c).Grow(1).MinHeight(0).FillWidth().Label("WYSIWYG read-only preview").
			Children(func() { app.previewPane.draw(c, app) })
		return
	}
	theme := &markdown.Theme{FontSize: float32(w.fontSize())}
	app.resolvePreviewTheme(systemPreviewThemeID).colorPreviewEmphasis(c, theme)
	for level, size := range wysHeadingSizes {
		theme.Headings[level].Size = size
	}
	scroll := mygoui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Padding(24, padding).
		Label("WYSIWYG read-only preview")
	state := mygoui.Local(scroll, "WYSIWYG read-only reader", func() nativeMarkdownReader { return nativeMarkdownReader{} })
	origin := app.previewOrigin()
	assets := origin
	assets.index = nil
	if state.options == nil || state.assets != assets {
		options := withMarkdownCodeBadges(&markdown.Options{Extensions: wysiwyg.Extensions | nativeFootnoteExtensions, FootnotesByReference: true})
		state.reset(app, app.workspaceTab, assets, options)
	}
	state.options.Theme = theme
	scroll.Children(func() {
		state.draw(c, app.workspaceTab, w.session.Body, origin)
	})
}

func (w *workspaceWYSIWYG) fontSize() int {
	if w.size == 0 {
		return 15
	}
	return w.size
}

func (w *workspaceWYSIWYG) changeFontSize(delta int) {
	w.size = min(32, max(9, w.fontSize()+delta))
}

func (w *workspaceWYSIWYG) togglePageWidth() {
	w.pageWidth = !w.pageWidth
}

const clearFormattingFormat markdownFormat = "clear-formatting"

func (w *workspaceWYSIWYG) canClearFormatting(app *workspaceWindow) bool {
	if !w.editable(app) {
		return false
	}
	request := app.ai.request
	return request == nil || request.visualWriteback == nil ||
		request.visualWriteback.previewFor(app, w.session.Document) == nil
}

func clearVisualInlineFormatting(doc *richtext.Document) {
	clear := func(a *richtext.Attributes) {
		if a.Attachment == nil {
			*a = richtext.Attributes{Tag: a.Tag}
		}
	}
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	type span struct{ start, end int }
	var literalCode []span
	for offset, run := range doc.Text().Runs(start, end) {
		if run.Attributes.Code && run.Attributes.Attachment == nil &&
			(strings.ContainsAny(run.Text, "$[]") || strings.Contains(run.Text, "==") ||
				strings.HasPrefix(run.Text, "=") || strings.HasSuffix(run.Text, "=")) {
			literalCode = append(literalCode, span{offset, offset + utf8.RuneCountInString(run.Text)})
		}
	}
	if len(literalCode) == 0 {
		doc.Format(clear)
		return
	}
	// These code spans protect literal Markdown extension delimiters on reopen.
	doc.Edit(func(edit *richtext.Edit) {
		for _, part := range literalCode {
			edit.Format(start, part.start, clear)
			edit.Format(part.start, part.end, func(a *richtext.Attributes) {
				*a = richtext.Attributes{Tag: a.Tag, Code: true}
			})
			start = part.end
		}
		edit.Format(start, end, clear)
		edit.Select(anchor, caret)
	})
}

func (w *workspaceWYSIWYG) format(app *workspaceWindow, format markdownFormat) bool {
	if !w.editable(app) {
		return false
	}
	doc := w.session.Document
	if cell := w.focusedCell; cell != nil {
		doc = cell.document
	}
	switch format {
	case boldFormat:
		doc.ToggleBold()
	case italicFormat:
		doc.ToggleItalic()
	case strikethroughFormat:
		doc.ToggleStrikethrough()
	case inlineCodeFormat:
		doc.ToggleCode()
	case highlightFormat:
		if !wysiwyg.ToggleHighlight(doc) {
			return false
		}
	case clearFormattingFormat:
		if !w.canClearFormatting(app) {
			return false
		}
		clearVisualInlineFormatting(doc)
	case linkFormat:
		w.linkCell = w.focusedCell
		w.linkURL = doc.Formatting().Link
		w.linkOpen, w.linkFocus, w.focus = true, true, false
		w.linkProblem = ""
		return true
	default:
		return false
	}
	if cell := w.focusedCell; cell != nil {
		w.syncVisualTableCell(app, cell)
		return true
	}
	w.sync(app)
	w.focus = true
	return true
}

func (w *workspaceWYSIWYG) linkEditor(c *mygoui.Context, app *workspaceWindow) {
	closeEditor := func() {
		w.linkOpen, w.focus = false, true
		if w.linkCell != nil {
			w.tableFocus = &tableFocusRequest{visualTableFocus: w.linkCell.visualTableFocus, selection: selectCellText}
			w.focus = false
		}
		w.linkCell = nil
	}
	apply := func() {
		if !w.editable(app) {
			return
		}
		target := strings.TrimSpace(w.linkURL)
		dest, err := url.Parse(target)
		if err != nil || dest.Host != "" && dest.Scheme == "" ||
			dest.Scheme != "" && previewExternalURL(target) == "" {
			w.linkProblem = "Enter a web address or a relative Markdown link."
			return
		}
		if cell := w.linkCell; cell != nil {
			cell.document.SetLink(target)
			w.syncVisualTableCell(app, cell)
		} else {
			w.session.Document.SetLink(target)
			w.sync(app)
		}
		closeEditor()
	}
	mygoui.Row(c.Key("visual-link")).FillWidth().Shrink(0).Padding(6, 8).Gap(6).
		AlignItems(mygoui.Center).Label("Edit link").Children(func() {
		input := mygoui.TextInput(c, &w.linkURL).Label("Link destination").Placeholder("Link destination").
			Grow(1).MinWidth(0).OnSubmit(apply).OnShortcut(0, mygoui.KeyEscape, closeEditor)
		if w.linkFocus {
			input.Focus()
			w.linkFocus = false
		}
		mygoui.Button(c, "Apply").OnClick(apply)
		mygoui.Button(c, "Cancel").OnClick(closeEditor)
	})
	if w.linkProblem != "" {
		mygoui.Text(c, w.linkProblem).Role(mygoui.RoleAlert).TextColor(c.Theme().Danger).Padding(0, 8, 6)
	}
}

func (w *workspaceWYSIWYG) followLink(app *workspaceWindow, address string) {
	if fragment, ok := strings.CutPrefix(address, "#"); ok && w.session.Document != nil {
		target, err := url.PathUnescape(fragment)
		if err != nil {
			return
		}
		doc := w.session.Document
		if target == "" {
			doc.SetSelection(0, 0)
			return
		}
		for offset, paragraph := range doc.Text().Paragraphs() {
			if paragraph.Style.Heading == 0 {
				continue
			}
			var title strings.Builder
			for _, run := range paragraph.Runs {
				title.WriteString(run.Text)
			}
			if workspace.HeadingAnchor(title.String()) == target {
				doc.SetSelection(offset, offset)
				break
			}
		}
		return
	}
	if target, ok := w.session.WikilinkTarget(address); ok {
		origin := app.previewOrigin()
		if name, _, _ := strings.Cut(target, "#"); workspace.IsPDFPath(strings.TrimSpace(name)) {
			if relative, page, resolved := origin.resolveWikiPDF(target); resolved {
				app.openVaultPDFAt(origin.vault, relative, page)
			} else {
				app.problem = app.tr("Could not open the linked PDF.", "无法打开链接中的 PDF。")
			}
			return
		}
		if origin.index != nil {
			if relative, resolved := origin.index.Resolve(origin.note, target); resolved {
				_, section, _ := strings.Cut(target, "#")
				app.openNoteAt(relative, true, markdown.Slug(section))
			}
		}
		return
	}
	if app.followLinkedFile(app.previewOrigin(), address) {
		return
	}
	openVisualLink(address)
}

func openVisualLink(target string) {
	if address := previewExternalURL(target); address != "" {
		go func() {
			if err := mygo.Shell.OpenExternal(address); err != nil {
				log.Printf("Open WYSIWYG link: %v", err)
			}
		}()
	}
}

const visualTypewriterManualHold = 650 * time.Millisecond

type visualTypewriterState struct {
	doc             *richtext.Document
	version         uint64
	anchor          int
	caret           int
	navigation      bool
	glance          bool
	manualHold      time.Time
	viewport        mygoui.Rect
	verticalPadding float32
	lastAnchor      int
	lastCaret       int
	hasFirstPara    bool
	firstParaStart  int
	firstParaTop    float32
	selfScrolled    bool
}

func (w *workspaceWYSIWYG) observeVisualTypewriterInput(doc *richtext.Document, event mygoui.InputEvent) {
	tw := &w.typewriter
	if tw.doc != doc {
		return
	}
	switch event.Kind {
	case mygoui.InputScroll:
		tw.manualHold = time.Now().Add(visualTypewriterManualHold)
	case mygoui.InputPointerDown, mygoui.InputPointerUp:
		// Glance separation: clicking/dragging with the pointer inspects or selects
		// without yanking the scroll viewport back to the typewriter anchor line.
		tw.glance = true
		tw.navigation = false
	case mygoui.InputText:
		tw.glance = false
	case mygoui.InputKeyDown:
		switch event.Key {
		case mygoui.KeyUp, mygoui.KeyDown, mygoui.KeyLeft, mygoui.KeyRight,
			mygoui.KeyHome, mygoui.KeyEnd, mygoui.KeyPageUp, mygoui.KeyPageDown:
			tw.glance = false
			if !tw.navigation {
				tw.anchor, tw.caret = doc.Selection()
				tw.navigation = true
			}
		case mygoui.KeyEnter, mygoui.KeyBackspace, mygoui.KeyDelete:
			tw.glance = false
		}
	}
}

func (w *workspaceWYSIWYG) applyVisualTypewriter(c *mygoui.Context, app *workspaceWindow, edit mygoui.Element,
	doc *richtext.Document, viewport mygoui.Rect, verticalPadding float32, text richtext.Text, boxes []richtext.ParagraphBox, anchor, caret int) {
	tw := &w.typewriter
	if tw.doc != doc {
		*tw = visualTypewriterState{doc: doc, version: doc.Version(), anchor: anchor, caret: caret}
	}
	version := doc.Version()
	edited := tw.version != version
	moved := tw.navigation && (tw.anchor != anchor || tw.caret != caret)
	selfScrolled := tw.selfScrolled
	tw.version, tw.navigation, tw.selfScrolled = version, false, false
	if edited {
		tw.glance = false
	}
	// Detect manual wheel or scrollbar scrolling handled directly by richtext.Editor.
	if !edited && !moved && !selfScrolled &&
		tw.hasFirstPara && len(boxes) > 0 &&
		tw.viewport == viewport && tw.verticalPadding == verticalPadding &&
		tw.lastAnchor == anchor && tw.lastCaret == caret &&
		(boxes[0].Start != tw.firstParaStart || math.Abs(float64(boxes[0].Top-tw.firstParaTop)) > 0.5) {
		tw.manualHold = time.Now().Add(visualTypewriterManualHold)
	}
	recordFrame := func() {
		tw.viewport = viewport
		tw.verticalPadding = verticalPadding
		tw.lastAnchor, tw.lastCaret = anchor, caret
		tw.hasFirstPara = len(boxes) > 0
		if tw.hasFirstPara {
			tw.firstParaStart, tw.firstParaTop = boxes[0].Start, boxes[0].Top
		}
	}
	if app.preferences == nil || !app.preferences.TypewriterMode || app.modalOpen || !edit.Focused() ||
		tw.glance || time.Now().Before(tw.manualHold) || (!edited && !moved) || viewport.H <= 0 {
		recordFrame()
		return
	}
	paraStart, paraEnd := text.ParagraphRange(caret)
	for _, box := range boxes {
		if box.Start != paraStart {
			continue
		}
		lineH := float32(w.fontSize()) * 1.5
		if box.Height <= 0 || lineH >= viewport.H {
			recordFrame()
			return
		}
		caretY := box.Top + box.Height/2
		if box.Height > lineH*1.5 && paraEnd > paraStart {
			frac := float32(caret-paraStart) / float32(paraEnd-paraStart)
			caretY = box.Top + min(max(0, box.Height-lineH), frac*box.Height) + lineH/2
		}
		targetY := lineH/2 + (viewport.H-lineH)*float32(typewriterPosition(app.preferences.TypewriterPosition))
		delta := caretY - targetY
		if math.Abs(float64(delta)) > 1.5 && doc.ScrollBy(delta) {
			tw.selfScrolled = true
			c.Invalidate()
		}
		recordFrame()
		return
	}
	recordFrame()
}

type workspaceDisclosureEdit struct {
	block     *wysiwyg.DisclosureBlock
	offset    int
	summary   string
	body      string
	focus     bool
	focusBody bool
}

type disclosureCardKey struct{ offset int }

func (w *workspaceWYSIWYG) beginDisclosureEdit(app *workspaceWindow, offset int, block *wysiwyg.DisclosureBlock, focusBody bool) {
	if !w.editable(app) {
		return
	}
	if w.disclosureEdit.block == block && w.disclosureEdit.offset == offset {
		return
	}
	w.finishDisclosureEdit(app, true, false)
	w.finishRawBlockEdit(app, true, false)
	w.finishDiagramEdit(app, true, false)
	w.finishQueryEdit(app, true, false)
	w.finishAPIEdit(app, true, false)
	w.disclosureEdit = workspaceDisclosureEdit{
		block:     block,
		offset:    offset,
		summary:   block.Summary,
		body:      block.Body,
		focus:     true,
		focusBody: focusBody,
	}
}

func (w *workspaceWYSIWYG) finishDisclosureEdit(app *workspaceWindow, commit, focus bool) {
	edit := w.disclosureEdit
	if edit.block == nil {
		return
	}
	w.disclosureEdit = workspaceDisclosureEdit{}
	if commit && w.session != nil && w.session.Current(app.draft) {
		if _, changed := w.session.ChangeDisclosure(edit.offset, edit.block, edit.summary, edit.body, edit.block.Open); changed {
			w.session.Sync(app.draft)
		}
	}
	w.focus = focus
}

func (w *workspaceWYSIWYG) drawDisclosureCard(c *mygoui.Context, app *workspaceWindow, box richtext.ParagraphBox, block *wysiwyg.DisclosureBlock, view visualImageFrame) {
	width := max(1, view.viewport.W-2*view.padding)
	p := app.studioPalette(c)
	editing := w.disclosureEdit.block == block && w.disclosureEdit.offset == box.Start
	summaryLabel := strings.TrimSpace(block.Summary)
	if summaryLabel == "" {
		summaryLabel = app.tr("Details", "折叠详情")
	}
	const headerHeight = float32(36)
	bodyFontSize := max(float32(12), float32(w.fontSize())*0.92)
	bodyFont := mygoui.Font{Family: c.Theme().Font, Size: bodyFontSize, LineHeight: 1.45}
	height := headerHeight
	var bodyEditorHeight float32
	if editing {
		lines := min(14, max(3, strings.Count(w.disclosureEdit.body, "\n")+2))
		bodyEditorHeight = float32(lines)*19 + 14
		height = headerHeight + 1 + bodyEditorHeight + 16
	} else if block.Open {
		displayBody := block.Body
		if strings.TrimSpace(displayBody) == "" {
			displayBody = app.tr("Empty disclosure", "空折叠内容")
		}
		_, textH := mygoui.ShapeText(displayBody, bodyFont, max(1, width-24)).Size()
		height = headerHeight + 1 + max(22, textH) + 20
	}

	top := box.Top + 4
	card := mygoui.Column(c.Key(disclosureCardKey{offset: box.Start})).Absolute().Left(view.padding).Top(top).
		Width(width).Height(height).Background(p.Inset).Border(1, p.HairlineSubtle).Radius(8).Clip().
		Role(mygoui.RoleGroup).Label("Disclosure: " + summaryLabel).
		HandleInput(func(mygoui.InputEvent) bool { return false })
	toggleOpen := func() {
		if !w.editable(app) {
			return
		}
		if editing {
			nextSummary, nextBody := w.disclosureEdit.summary, w.disclosureEdit.body
			if next, changed := w.session.ChangeDisclosure(box.Start, block, nextSummary, nextBody, !block.Open); changed && next != nil {
				w.disclosureEdit.block = next
				w.sync(app)
			}
			return
		}
		if _, changed := w.session.ChangeDisclosure(box.Start, block, block.Summary, block.Body, !block.Open); changed {
			w.sync(app)
		}
	}
	card.Children(func() {
		mygoui.Row(c.Key("header")).FillWidth().Height(headerHeight).Padding(0, 10).Gap(8).
			AlignItems(mygoui.Center).Children(func() {
			toggleLabel := app.tr("Expand disclosure", "展开折叠块")
			if block.Open {
				toggleLabel = app.tr("Collapse disclosure", "收起折叠块")
			}
			mygoui.ButtonBase(c.Key("toggle")).Size(22, 22).Shrink(0).Center().Radius(5).KeepFocus().
				Cursor(mygoui.CursorPointer).Role(mygoui.RoleButton).Label(toggleLabel).
				AccessSelected(block.Open).Disabled(!w.editable(app)).OnClick(toggleOpen).
				DrawOver(func(painter *mygoui.Painter, r mygoui.Rect) {
					cx, cy := r.X+r.W/2, r.Y+r.H/2
					if block.Open {
						painter.StrokePolyline([][2]float32{{cx - 4, cy - 2}, {cx, cy + 3}, {cx + 4, cy - 2}}, 1.8, p.TextMuted)
					} else {
						painter.StrokePolyline([][2]float32{{cx - 2, cy - 4}, {cx + 3, cy}, {cx - 2, cy + 4}}, 1.8, p.TextMuted)
					}
				})
			if editing {
				edit := &w.disclosureEdit
				commit := func() { w.finishDisclosureEdit(app, true, true) }
				cancel := func() { w.finishDisclosureEdit(app, false, true) }
				summaryInput := mygoui.TextInput(c.Key("summary"), &edit.summary).
					Label("Disclosure summary").Placeholder(app.tr("Summary", "标题")).
					Grow(1).MinWidth(0).FontSize(13).OnSubmit(commit).OnShortcut(0, mygoui.KeyEscape, cancel)
				if edit.focus && !edit.focusBody {
					end := utf8.RuneCountInString(edit.summary)
					summaryInput.Focus().SetTextSelection(end, end)
					edit.focus = false
				}
				mygoui.Button(c.Key("done"), app.tr("Done", "完成")).Height(24).Padding(0, 8).FontSize(11).
					Radius(5).KeepFocus().OnClick(commit)
				mygoui.Button(c.Key("cancel"), app.tr("Cancel", "取消")).Height(24).Padding(0, 8).FontSize(11).
					Radius(5).KeepFocus().OnClick(cancel)
			} else {
				mygoui.ButtonBase(c.Key("summary-btn")).Grow(1).MinWidth(0).Height(28).
					AlignItems(mygoui.Center).Justify(mygoui.Start).
					KeepFocus().Cursor(mygoui.CursorPointer).Label(summaryLabel).Disabled(!w.editable(app)).
					OnClick(func() { w.beginDisclosureEdit(app, box.Start, block, false) }).Children(func() {
					mygoui.Text(c, summaryLabel).FontSize(13.5).FontWeight(500).TextColor(p.TextHeading).
						SingleLine().Role(mygoui.RoleNone).IgnoreInput(true)
				})
				if w.editable(app) {
					mygoui.Button(c.Key("edit"), app.tr("Edit", "编辑")).Height(22).Padding(0, 8).FontSize(11).
						TextColor(p.TextMuted).Background(p.Page).Border(1, p.HairlineSubtle).Radius(5).
						KeepFocus().Label("Edit disclosure").
						OnClick(func() { w.beginDisclosureEdit(app, box.Start, block, false) })
				}
			}
		})
		if editing {
			edit := &w.disclosureEdit
			mygoui.Box(c.Key("divider")).FillWidth().Height(1).Background(p.HairlineSubtle).Role(mygoui.RoleNone)
			mygoui.Box(c.Key("body-wrap")).FillWidth().Padding(8, 10).Children(func() {
				bodyInput := mygoui.TextArea(c.Key("body"), &edit.body).
					FillWidth().Height(bodyEditorHeight).FontSize(12.5).
					Label("Disclosure body").Placeholder(app.tr("Details content...", "折叠内容...")).
					OnTextKey(func(key mygoui.TextKey) bool {
						switch {
						case key.Key == mygoui.KeyEscape && key.Mods == 0:
							w.finishDisclosureEdit(app, false, true)
						case key.Key == mygoui.KeyEnter && (key.Mods == mygoui.Cmd || key.Mods == mygoui.Ctrl):
							w.finishDisclosureEdit(app, true, true)
						default:
							return false
						}
						return true
					})
				if edit.focus && edit.focusBody {
					end := utf8.RuneCountInString(edit.body)
					bodyInput.Focus().SetTextSelection(end, end)
					edit.focus = false
				}
			})
		} else if block.Open {
			mygoui.Box(c.Key("divider")).FillWidth().Height(1).Background(p.HairlineSubtle).Role(mygoui.RoleNone)
			bodyColor := p.TextPrimary
			displayBody := block.Body
			if strings.TrimSpace(displayBody) == "" {
				displayBody = app.tr("Empty disclosure", "空折叠内容")
				bodyColor = p.TextMuted
			}
			mygoui.ButtonBase(c.Key("body-btn")).FillWidth().Padding(10, 12).KeepFocus().
				Cursor(mygoui.CursorText).Label("Disclosure content").Disabled(!w.editable(app)).
				OnClick(func() { w.beginDisclosureEdit(app, box.Start, block, true) }).Children(func() {
				mygoui.Text(c, displayBody).FillWidth().FontSize(bodyFontSize).TextColor(bodyColor).
					Wrap().Role(mygoui.RoleNone).IgnoreInput(true)
			})
		}
	})
	if editing && card.PressedOutside() {
		w.finishDisclosureEdit(app, true, false)
		c.Invalidate()
	}
	w.reserveAttachmentHeight(c, box.Start, block, height+8)
}

type workspaceRawBlockEdit struct {
	block  *wysiwyg.RawBlock
	offset int
	source string
	focus  bool
}

type rawBlockCardKey struct{ offset int }

func (w *workspaceWYSIWYG) beginRawBlockEdit(app *workspaceWindow, offset int, block *wysiwyg.RawBlock) {
	if !w.editable(app) {
		return
	}
	if w.rawEdit.block == block && w.rawEdit.offset == offset {
		return
	}
	w.finishRawBlockEdit(app, true, false)
	w.finishDisclosureEdit(app, true, false)
	w.finishDiagramEdit(app, true, false)
	w.finishQueryEdit(app, true, false)
	w.finishAPIEdit(app, true, false)
	w.rawEdit = workspaceRawBlockEdit{
		block:  block,
		offset: offset,
		source: block.Source,
		focus:  true,
	}
}

func (w *workspaceWYSIWYG) finishRawBlockEdit(app *workspaceWindow, commit, focus bool) {
	edit := w.rawEdit
	if edit.block == nil {
		return
	}
	w.rawEdit = workspaceRawBlockEdit{}
	if commit && w.session != nil && w.session.Current(app.draft) {
		if _, changed := w.session.ChangeRawBlock(edit.offset, edit.block, edit.source); changed {
			w.session.Sync(app.draft)
		}
	}
	w.focus = focus
}

func (w *workspaceWYSIWYG) drawRawBlockCard(c *mygoui.Context, app *workspaceWindow, box richtext.ParagraphBox, block *wysiwyg.RawBlock, view visualImageFrame) {
	width := max(1, view.viewport.W-2*view.padding)
	p := app.studioPalette(c)
	editing := w.rawEdit.block == block && w.rawEdit.offset == box.Start
	const headerHeight = float32(28)
	monoFont := mygoui.Font{Family: visualMathMono, Size: 12.5, LineHeight: 1.45}
	var bodyHeight float32
	if editing {
		lines := min(16, max(2, strings.Count(w.rawEdit.source, "\n")+2))
		bodyHeight = float32(lines)*18 + 16
	} else {
		display := block.Source
		if display == "" {
			display = " "
		}
		_, textH := mygoui.ShapeText(display, monoFont, max(1, width-20)).Size()
		bodyHeight = max(20, textH)
	}
	height := headerHeight + 1 + bodyHeight + 16
	top := box.Top + 4
	card := mygoui.Column(c.Key(rawBlockCardKey{offset: box.Start})).Absolute().Left(view.padding).Top(top).
		Width(width).Height(height).Background(p.Inset).Border(1, p.HairlineSubtle).Radius(8).Clip().
		Role(mygoui.RoleGroup).Label(block.Badge + " block").
		HandleInput(func(mygoui.InputEvent) bool { return false })
	card.Children(func() {
		mygoui.Row(c.Key("header")).FillWidth().Height(headerHeight).Padding(0, 10).Gap(8).
			AlignItems(mygoui.Center).Children(func() {
			mygoui.Box(c.Key("badge")).Padding(1, 6).Radius(4).Background(p.Page).Border(1, p.HairlineSubtle).
				Role(mygoui.RoleNone).Children(func() {
				mygoui.Text(c, block.Badge).FontSize(10.5).FontWeight(600).TextColor(p.TextMuted).
					SingleLine().Role(mygoui.RoleNone)
			})
			mygoui.Box(c).Grow(1).Role(mygoui.RoleNone)
			if editing {
				mygoui.Button(c.Key("done"), app.tr("Done", "完成")).Height(20).Padding(0, 8).FontSize(10.5).
					Radius(4).KeepFocus().OnClick(func() { w.finishRawBlockEdit(app, true, true) })
				mygoui.Button(c.Key("cancel"), app.tr("Cancel", "取消")).Height(20).Padding(0, 8).FontSize(10.5).
					Radius(4).KeepFocus().OnClick(func() { w.finishRawBlockEdit(app, false, true) })
			} else if w.editable(app) {
				mygoui.Button(c.Key("edit"), app.tr("Edit", "编辑")).Height(20).Padding(0, 8).FontSize(10.5).
					TextColor(p.TextMuted).Background(p.Page).Border(1, p.HairlineSubtle).Radius(4).
					KeepFocus().Label("Edit raw block").
					OnClick(func() { w.beginRawBlockEdit(app, box.Start, block) })
			}
		})
		mygoui.Box(c.Key("divider")).FillWidth().Height(1).Background(p.HairlineSubtle).Role(mygoui.RoleNone)
		mygoui.Box(c.Key("body")).FillWidth().Padding(8, 10).Children(func() {
			if editing {
				edit := &w.rawEdit
				fencedSourceInput(c, &edit.source, &edit.focus, "Raw Markdown source", bodyHeight, func(commit, focus bool) {
					w.finishRawBlockEdit(app, commit, focus)
				}).Font(visualMathMono).FontSize(12.5).Padding(6).Radius(5).
					TextColor(p.TextPrimary).Background(p.Page).Border(1, p.Hairline)
			} else {
				mygoui.ButtonBase(c.Key("raw-source-btn")).FillWidth().KeepFocus().Cursor(mygoui.CursorText).
					Label(block.Badge + " source").Disabled(!w.editable(app)).
					OnClick(func() { w.beginRawBlockEdit(app, box.Start, block) }).Children(func() {
					mygoui.Text(c, block.Source).FillWidth().Font(visualMathMono).FontSize(12.5).
						TextColor(p.TextPrimary).Wrap().Role(mygoui.RoleNone).IgnoreInput(true)
				})
			}
		})
	})
	w.reserveAttachmentHeight(c, box.Start, block, height+8)
}
