package ui

import (
	"runtime"
	"strings"
	"unicode/utf8"

	"cyberwriter/internal/core/mdshortcuts"
	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
)

// MyGo performs all placeholder edits and Tab traversal. This guard gives an
// active expansion priority over any new rule matching the text in its stops.
type markdownShortcutSession struct {
	code          *editor.State
	start, end    int
	documentSize  int
	stop, stopMax int
	undoVersion   uint64
	original      editor.Selection
	tabOwned      bool
}

func (app *workspaceWindow) applySourceMarkdownShortcut(event mygoui.InputEvent) bool {
	if app.preferences == nil {
		return false
	}
	config := &app.preferences.MarkdownShortcuts
	if !config.Enabled || app.draft == nil || !app.sourceEditing() ||
		app.document.Path != "" && !workspace.IsMarkdownPath(app.document.Path) {
		app.markdownShortcutSession = markdownShortcutSession{}
		return false
	}
	return applyEditorMarkdownShortcut(app.code, config, &app.markdownShortcutSession, event, false, 0)
}

func applyEditorMarkdownShortcut(code *editor.State, config *mdshortcuts.Config, session *markdownShortcutSession, event mygoui.InputEvent, useForcedMode bool, forcedMode mdshortcuts.Mode) bool {
	session.tabOwned = false
	if code == nil || code.Buffer == nil || config == nil || !config.Enabled {
		*session = markdownShortcutSession{}
		return false
	}
	draft := code.Buffer
	if session.code == code && session.undoVersion != 0 && session.undoVersion == draft.Version() &&
		markdownShortcutUndo(event) {
		// The snippet was applied to a temporary selection over the trigger.
		// Undo should restore the user's caret or original selection.
		selection := session.original
		*session = markdownShortcutSession{}
		if code.Run(editor.Undo) {
			code.SetSelections(selection)
			return true
		}
	}
	if config.MatrixShortcuts && applyEditorMatrixShortcut(code, event, useForcedMode, forcedMode) {
		session.syncBounds(code)
		return true
	}
	// Keep tracking active snippet bounds, but ONLY yield Tab/Shift+Tab to
	// MyGo's snippet traversal. Typed text inside snippet stops (such as
	// typing `sr` inside `dm` -> `$$\n$0\n$$`, `mk` -> `$$0$`, or `ff` ->
	// `\frac{$0}{$1}`) must still trigger automatic LaTeX shortcuts.
	if session.handleTabOrTrack(code, event) {
		session.tabOwned = true
		return false
	}
	var typed string
	switch {
	case event.Kind == mygoui.InputText:
		typed = event.Text
		if typed == "" {
			return false
		}
	case event.Kind == mygoui.InputKeyDown && event.Key == mygoui.KeyTab && event.Mods == 0:
	default:
		return false
	}
	selections := code.Selections()
	if len(selections) != 1 {
		return false
	}
	original := selections[0]
	snapshot := draft.Snapshot()
	start, end := original.Start(), original.End()
	lineStart := snapshot.LineStart(snapshot.LineOf(start))
	lineEnd := snapshot.LineEnd(snapshot.LineOf(end))
	lineBefore := snapshot.Slice(lineStart, start)
	lineAfter := snapshot.Slice(end, lineEnd)

	if len(config.Rules) > 0 {
		program, err := config.Program()
		if err == nil {
			match, ok := program.MatchChunks(mdshortcuts.ChunkInput{
				LineStart:     lineStart,
				Start:         start,
				End:           end,
				LineBefore:    lineBefore,
				Selection:     snapshot.Slice(start, end),
				LineAfter:     lineAfter,
				Typed:         typed,
				Chunks:        snapshot.Chunks,
				UseForcedMode: useForcedMode,
				ForcedMode:    forcedMode,
			})
			if ok {
				if commitEditorShortcutExpansion(code, session, original, match, config.AutoEnlargeBrackets) {
					return true
				}
			}
		}
	}
	if config.Autofraction && typed == "/" && start == end {
		mode := forcedMode
		if !useForcedMode {
			mode = mdshortcuts.ModeAt(snapshot.Chunks, lineStart, lineBefore, typed, lineAfter)
		}
		if mode == mdshortcuts.InlineMathMode || mode == mdshortcuts.BlockMathMode {
			if match, ok := mdshortcuts.Autofraction(lineStart, lineBefore); ok {
				return commitEditorShortcutExpansion(code, session, original, match, config.AutoEnlargeBrackets)
			}
		}
	}
	return false
}

func commitEditorShortcutExpansion(code *editor.State, session *markdownShortcutSession, original editor.Selection, match mdshortcuts.Expansion, enlargeBrackets bool) bool {
	snippet, err := editor.ParseSnippet(match.Template)
	if err != nil {
		return false
	}
	draft := code.Buffer
	beforeVersion := draft.Version()
	outerActive := session.code == code && session.stopMax > 0
	if match.TabStops == 0 && outerActive {
		// Apply a 0-tabstop expansion (like `sr` -> `^{2}` or `@a` -> `\alpha`)
		// in place so an enclosing snippet session (like `dm`, `mk`, or `ff`)
		// keeps its remaining Tab stops intact.
		snapshot := draft.Snapshot()
		target := mygoui.TextInputRange{
			Start: snapshotUTF16Len(snapshot, match.Start),
			End:   snapshotUTF16Len(snapshot, match.End),
		}
		text := snippet.Text()
		code.ReplaceTextInput(&target, text, len(text))
		if enlargeBrackets {
			maybeAutoEnlargeBrackets(code)
		}
		session.syncBounds(code)
		return true
	}
	code.Select(match.Start, match.End)
	if !code.InsertSnippet(snippet) {
		code.SetSelections(original)
		return false
	}
	if enlargeBrackets {
		maybeAutoEnlargeBrackets(code)
	}
	*session = markdownShortcutSession{
		code: code, start: match.Start, end: match.Start + len(snippet.Text()),
		documentSize: draft.Len(), stopMax: match.TabStops, original: original,
	}
	if version := draft.Version(); version != beforeVersion {
		session.undoVersion = version
	}
	return true
}

// expandCommittedSourceShortcut checks whether a just-committed ASCII IME text
// burst (e.g. pressing Enter to commit "sr" from Chinese Pinyin IME) ends with
// an automatic Markdown/LaTeX shortcut trigger and expands it in place.
func (app *workspaceWindow) expandCommittedSourceShortcut(committedBytes int) bool {
	if committedBytes <= 0 || app.preferences == nil {
		return false
	}
	config := &app.preferences.MarkdownShortcuts
	if !config.Enabled || app.draft == nil || !app.sourceEditing() ||
		app.document.Path != "" && !workspace.IsMarkdownPath(app.document.Path) {
		return false
	}
	sels := app.code.Selections()
	if len(sels) != 1 || sels[0].Start() != sels[0].End() {
		return false
	}
	caret := sels[0].Start()
	if caret < committedBytes {
		return false
	}
	snapshot := app.draft.Snapshot()
	start := caret - committedBytes
	line := snapshot.LineOf(caret)
	lineStart := snapshot.LineStart(line)
	if start < lineStart {
		return false
	}
	lineEnd := snapshot.LineEnd(line)
	lineBefore := snapshot.Slice(lineStart, start)
	typed := snapshot.Slice(start, caret)
	lineAfter := snapshot.Slice(caret, lineEnd)
	if len(config.Rules) > 0 {
		if program, err := config.Program(); err == nil {
			if match, ok := program.MatchChunks(mdshortcuts.ChunkInput{
				LineStart:  lineStart,
				Start:      start,
				End:        caret,
				LineBefore: lineBefore,
				LineAfter:  lineAfter,
				Typed:      typed,
				Chunks:     snapshot.Chunks,
			}); ok {
				match.End = caret
				return commitEditorShortcutExpansion(app.code, &app.markdownShortcutSession, sels[0], match, config.AutoEnlargeBrackets)
			}
		}
	}
	if config.Autofraction && typed == "/" {
		mode := mdshortcuts.ModeAt(snapshot.Chunks, lineStart, lineBefore, typed, lineAfter)
		if mode == mdshortcuts.InlineMathMode || mode == mdshortcuts.BlockMathMode {
			if match, ok := mdshortcuts.Autofraction(lineStart, lineBefore); ok {
				match.End = caret
				return commitEditorShortcutExpansion(app.code, &app.markdownShortcutSession, sels[0], match, config.AutoEnlargeBrackets)
			}
		}
	}
	return false
}

func maybeAutoEnlargeBrackets(code *editor.State) {
	sels := code.Selections()
	if len(sels) != 1 {
		return
	}
	caret := sels[0].Start()
	draft := code.Buffer
	snapshot := draft.Snapshot()
	line := snapshot.LineOf(caret)
	lineStart, lineEnd := snapshot.LineStart(line), snapshot.LineEnd(line)
	lineText := snapshot.Slice(lineStart, lineEnd)
	enlarge, ok := mdshortcuts.FindAutoEnlargeBrackets(lineText, caret-lineStart)
	if !ok {
		return
	}
	// Insert \right before closer, then \left before opener, keeping selection aligned.
	openAt := lineStart + enlarge.OpenPos
	closeAt := lineStart + enlarge.ClosePos
	draft.Edit(
		editor.Edit{Start: openAt, End: openAt, Text: enlarge.LeftPrefix},
		editor.Edit{Start: closeAt, End: closeAt, Text: enlarge.RightPrefix},
	)
	shift := len(enlarge.LeftPrefix)
	code.Select(sels[0].Start()+shift, sels[0].End()+shift)
}

func applyEditorMatrixShortcut(code *editor.State, event mygoui.InputEvent, useForcedMode bool, forcedMode mdshortcuts.Mode) bool {
	if event.Kind != mygoui.InputKeyDown {
		return false
	}
	isTab := event.Key == mygoui.KeyTab && event.Mods == 0
	isEnter := event.Key == mygoui.KeyEnter && (event.Mods == 0 || event.Mods == mygoui.Shift)
	if !isTab && !isEnter {
		return false
	}
	sels := code.Selections()
	if len(sels) != 1 || sels[0].Start() != sels[0].End() {
		return false
	}
	caret := sels[0].Start()
	draft := code.Buffer
	snapshot := draft.Snapshot()
	line := snapshot.LineOf(caret)
	lineStart, lineEnd := snapshot.LineStart(line), snapshot.LineEnd(line)
	lineBefore := snapshot.Slice(lineStart, caret)
	lineAfter := snapshot.Slice(caret, lineEnd)
	mode := forcedMode
	if !useForcedMode {
		mode = mdshortcuts.ModeAt(snapshot.Chunks, lineStart, lineBefore, "", lineAfter)
	}
	if mode != mdshortcuts.InlineMathMode && mode != mdshortcuts.BlockMathMode {
		return false
	}
	// Bound the window scanned for \begin{...} / \end{...} to 4 KiB around caret.
	winStart := max(0, caret-4096)
	winEnd := min(snapshot.Len(), caret+4096)
	env, ok := mdshortcuts.InsideMatrixEnv(snapshot.Slice(winStart, caret), snapshot.Slice(caret, winEnd))
	if !ok {
		return false
	}
	switch {
	case isTab:
		draft.Edit(editor.Edit{Start: caret, End: caret, Text: " & "})
		code.Select(caret+3, caret+3)
		return true
	case event.Mods == mygoui.Shift:
		if step, ok := mdshortcuts.MatrixExitStep(env, snapshot.Slice(caret, winEnd)); ok {
			code.Select(caret+step, caret+step)
			return true
		}
	default:
		indent := ""
		for _, ch := range lineBefore {
			if ch == ' ' || ch == '\t' {
				indent += string(ch)
			} else {
				break
			}
		}
		insert := " \\\\\n" + indent
		draft.Edit(editor.Edit{Start: caret, End: caret, Text: insert})
		code.Select(caret+len(insert), caret+len(insert))
		return true
	}
	return false
}

func markdownShortcutUndo(event mygoui.InputEvent) bool {
	if event.Kind == mygoui.InputCommand {
		return event.Text == "undo"
	}
	modifier := mygoui.Ctrl
	if runtime.GOOS == "darwin" {
		modifier = mygoui.Cmd
	}
	return event.Kind == mygoui.InputKeyDown && event.Key == mygoui.KeyZ && event.Mods == modifier
}

func (session *markdownShortcutSession) syncBounds(code *editor.State) {
	if session.code != code || session.stopMax == 0 || code == nil || code.Buffer == nil {
		return
	}
	size := code.Buffer.Len()
	session.end += size - session.documentSize
	session.documentSize = size
}

// handleTabOrTrack maintains active snippet bounds across edits and returns
// true ONLY when Tab / Shift+Tab should be delegated to MyGo's snippet tab-stop
// navigation instead of triggering a manual shortcut or TabOut.
func (session *markdownShortcutSession) handleTabOrTrack(code *editor.State, event mygoui.InputEvent) bool {
	if session.code == nil || session.stopMax == 0 {
		return false
	}
	if session.code != code || event.Kind == mygoui.InputPointerDown ||
		event.Kind == mygoui.InputKeyDown && (event.Key == mygoui.KeyEscape || event.Key == mygoui.KeyZ && event.Mods&(mygoui.Cmd|mygoui.Ctrl) != 0) ||
		event.Kind == mygoui.InputCommand && (event.Text == "undo" || event.Text == "redo") {
		*session = markdownShortcutSession{}
		return false
	}
	session.syncBounds(code)
	for _, selected := range code.Selections() {
		if selected.Start() < session.start || selected.End() > session.end {
			*session = markdownShortcutSession{}
			return false
		}
	}
	if event.Kind == mygoui.InputKeyDown && event.Key == mygoui.KeyTab {
		switch event.Mods {
		case 0:
			session.stop++
			if session.stop == session.stopMax {
				session.stopMax = 0
			}
			return true
		case mygoui.Shift:
			session.stop = max(0, session.stop-1)
			return true
		}
	}
	return false
}

// applyVisualProseMarkdownShortcut evaluates prose-scoped mdshortcuts rules
// (such as `mk` -> inline math popup and `dm` -> display math block) directly
// inside the WYSIWYG rich-text editor.
func (w *workspaceWYSIWYG) applyVisualProseMarkdownShortcut(app *workspaceWindow, doc *richtext.Document, event mygoui.InputEvent) bool {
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
	style := text.ParagraphStyleAt(paraStart)
	if style.CodeBlock {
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
	if !ok {
		return false
	}
	if match.Start < 0 || match.Start > len(lineBefore) {
		return false
	}
	runeStart := paraStart + utf8.RuneCountInString(lineBefore[:match.Start])
	runeEnd := end
	for _, run := range text.Runs(runeStart, runeEnd) {
		if run.Attributes.Code || run.Attributes.Attachment != nil || run.Attributes.Link != "" {
			return false
		}
	}
	tpl := strings.TrimSpace(match.Template)
	// Display math trigger (e.g. `dm` -> `$$\n$0\n$$`).
	if strings.HasPrefix(tpl, "$$") && strings.HasSuffix(tpl, "$$") && strings.Contains(tpl, "\n") {
		inner := strings.TrimPrefix(tpl, "$$")
		inner = strings.TrimSuffix(inner, "$$")
		inner = strings.TrimSpace(strings.NewReplacer("$0", "", "${0}", "").Replace(inner))
		doc.SetSelection(runeStart, runeEnd)
		if f, inserted := w.session.InsertDisplayFormula(inner); inserted {
			w.math.focusBlock = f.ID
			w.focus = false
			w.sync(app)
			return true
		}
		return false
	}
	// Inline math trigger (e.g. `mk` -> `$$0$`).
	if strings.HasPrefix(tpl, "$") && strings.HasSuffix(tpl, "$") && !strings.HasPrefix(tpl, "$$") && len(tpl) >= 2 {
		inner := strings.TrimPrefix(tpl, "$")
		inner = strings.TrimSuffix(inner, "$")
		inner = strings.NewReplacer("$0", "", "${0}", "").Replace(inner)
		w.session.ReplaceInlineFormula(runeStart, runeEnd, inner)
		doc.SetSelection(runeStart, runeStart+1)
		w.math.popupFocus = true
		w.sync(app)
		return true
	}
	// General prose snippet expansion.
	snippet, err := editor.ParseSnippet(match.Template)
	if err != nil {
		return false
	}
	expanded := snippet.Text()
	newCaret := runeStart + utf8.RuneCountInString(expanded)
	doc.Edit(func(edit *richtext.Edit) {
		edit.ReplaceString(runeStart, runeEnd, expanded, attrs)
		edit.Select(newCaret, newCaret)
	})
	w.sync(app)
	return true
}
