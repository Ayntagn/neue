package ui

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/richtext"
)

var editorPairs = map[rune]rune{
	'(': ')', '[': ']', '{': '}', '"': '"', '\'': '\'',
	'`': '`', '$': '$', '*': '*', '~': '~',
	'（': '）', '［': '］', '｛': '｝', '【': '】', '〔': '〕',
	'〈': '〉', '《': '》', '「': '」', '『': '』', '“': '”', '‘': '’',
}

// selectionWrapPairs defines custom wrappers when text is selected.
var selectionWrapPairs = map[rune][2]string{
	'~': {"~~", "~~"},
	'=': {"==", "=="},
	'_': {"_", "_"},
}

const editorClosers = ")]}\"'`$*~）］｝】〕〉》」』”’"

// taboutClosers matches multi-character LaTeX and Markdown closing delimiters
// for Tab-out navigation (ordered longest-first).
var taboutMultiClosers = []string{
	`\urcorner`, `\rfloor`, `\rceil`, `\rbrack`, `\rbrace`, `\rangle`, `\rvert`, `\rVert`, `\}`,
	`$$`, `**`, `~~`, `==`, `]]`, "``",
}

type pairInput uint8

const (
	noPair pairInput = iota
	insertPair
	skipCloser
	deletePair
	expandDoublePair
	cancelStarBullet
)

// Zero with ok reports a plain Backspace. Non-pair keystrokes can bypass
// the buffer and document inspection.
func pairInputRune(event mygoui.InputEvent) (typed rune, ok bool) {
	switch event.Kind {
	case mygoui.InputKeyDown:
		return 0, event.Key == mygoui.KeyBackspace && event.Mods == 0
	case mygoui.InputText:
		r, size := utf8.DecodeRuneInString(event.Text)
		if len(event.Text) != size {
			return 0, false
		}
		if r == ' ' {
			return r, true
		}
		_, wraps := selectionWrapPairs[r]
		return r, editorPairs[r] != 0 || wraps || strings.ContainsRune(editorClosers, r)
	default:
		return 0, false
	}
}

func pairInputAction(typed, left, right rune, selected bool) (pairInput, rune, rune) {
	if typed == 0 {
		if !selected && right != 0 && editorPairs[left] == right {
			return deletePair, left, right
		}
		return noPair, 0, 0
	}
	if typed == ' ' {
		if !selected && left == '*' && right == '*' {
			return cancelStarBullet, '*', '*'
		}
		return noPair, 0, 0
	}
	if selected {
		if _, ok := selectionWrapPairs[typed]; ok {
			return insertPair, typed, typed
		}
		if close, ok := editorPairs[typed]; ok {
			return insertPair, typed, close
		}
		return noPair, 0, 0
	}
	// Empty paired Markdown/Math markers expand into their double form when typed again:
	// $|$ + $ -> $$|$$, *|* + * -> **|**, ~|~ + ~ -> ~~|~~.
	if (typed == '$' || typed == '*' || typed == '~') && left == typed && right == typed {
		return expandDoublePair, typed, typed
	}
	if typed == right && strings.ContainsRune(editorClosers, typed) {
		return skipCloser, 0, typed
	}
	close, ok := editorPairs[typed]
	if !ok {
		return noPair, 0, 0
	}
	if typed == '\'' && (unicode.IsLetter(left) || unicode.IsNumber(left) || unicode.IsMark(left) || left == '_') {
		return noPair, 0, 0
	}
	if (typed == '`' || typed == '$' || typed == '*' || typed == '~') && left == typed {
		return noPair, 0, 0
	}
	if typed == '$' && unicode.IsDigit(right) {
		return noPair, 0, 0
	}
	if right != 0 && !unicode.IsSpace(right) && !strings.ContainsRune(editorClosers+".,?!;:。，、！？；：", right) {
		return noPair, 0, 0
	}
	return insertPair, typed, close
}

var escapePairSnippet = strings.NewReplacer("\\", "\\\\", "$", "\\$", "}", "\\}")

func (app *workspaceWindow) pairSourceInput(event mygoui.InputEvent) bool {
	if app.tabOutSourceInput(event) {
		return true
	}
	typed, ok := pairInputRune(event)
	if !ok {
		return false
	}
	sels := app.code.Selections()
	if len(sels) != 1 {
		return false
	}
	selection := sels[0]
	start, end := selection.Start(), selection.End()
	snapshot := app.draft.Snapshot()
	var left, right rune
	if start > 0 {
		left, _ = utf8.DecodeLastRuneInString(snapshot.Slice(max(0, start-utf8.UTFMax), start))
	}
	if end < snapshot.Len() {
		right, _ = utf8.DecodeRuneInString(snapshot.Slice(end, min(snapshot.Len(), end+utf8.UTFMax)))
	}
	action, open, close := pairInputAction(typed, left, right, start != end)
	if action == noPair {
		return false
	}
	// Do not auto-pair '~' at line start where users type '~~~' fenced code blocks.
	if action == insertPair && start == end && open == '~' {
		lineStart := snapshot.LineStart(snapshot.LineOf(start))
		if strings.Trim(snapshot.Slice(lineStart, start), " \t>+-*.)0123456789") == "" {
			return false
		}
	}
	// Only cancel '*|*' on Space when at the start of a bullet list line.
	if action == cancelStarBullet {
		lineStart := snapshot.LineStart(snapshot.LineOf(start))
		beforeStar := snapshot.Slice(lineStart, max(lineStart, start-1))
		if strings.Trim(beforeStar, " \t>") != "" {
			return false
		}
		leftEnd := snapshotUTF16Len(snapshot, start)
		target := mygoui.TextInputRange{Start: leftEnd, End: leftEnd + 1}
		app.code.ReplaceTextInput(&target, " ", 1)
		return true
	}
	// Only expand $|$ -> $$|$$ (or *|* -> **|**, ~|~ -> ~~|~~) once, not on already-doubled pairs.
	if action == expandDoublePair {
		openLen := utf8.RuneLen(open)
		if start >= 2*openLen && snapshot.Slice(start-2*openLen, start-openLen) == string(open) {
			action = skipCloser
		}
	}
	openAt := start
	if action == deletePair {
		openAt -= utf8.RuneLen(open)
	}
	if openAt > 0 && snapshot.Slice(openAt-1, openAt) == "\\" {
		line := snapshot.Slice(snapshot.LineStart(snapshot.LineOf(openAt)), openAt)
		if !mixedSpacingUnescaped(line, len(line)) {
			return false
		}
	}
	switch action {
	case insertPair:
		if start != end {
			openStr, closeStr := string(open), string(close)
			if custom, ok := selectionWrapPairs[open]; ok {
				openStr, closeStr = custom[0], custom[1]
			}
			// A final snippet stop keeps the selected text selected after
			// wrapping and redo, without starting a tab-stop session.
			snippet, err := editor.ParseSnippet(escapePairSnippet.Replace(openStr) + "${0:" + escapePairSnippet.Replace(snapshot.Slice(start, end)) + "}" + escapePairSnippet.Replace(closeStr))
			return err == nil && app.code.InsertSnippet(snippet)
		}
		opening, caret := app.sourceMarkdownInsertion(snapshot, start, end, string(open))
		app.code.ReplaceTextInput(nil, opening+string(close), caret)
	case expandDoublePair:
		app.code.ReplaceTextInput(nil, string(open)+string(close), utf8.RuneLen(open))
	case skipCloser:
		after := start + utf8.RuneLen(close)
		app.code.Select(after, after)
	case deletePair:
		leftEnd := snapshotUTF16Len(snapshot, start)
		target := mygoui.TextInputRange{
			Start: leftEnd - mygoui.UTF16Len(string(open)),
			End:   leftEnd + mygoui.UTF16Len(string(close)),
		}
		app.code.ReplaceTextInput(&target, "", 0)
	}
	return true
}

func (app *workspaceWindow) tabOutSourceInput(event mygoui.InputEvent) bool {
	if app.markdownShortcutSession.tabOwned {
		return false
	}
	return tabOutEditorInput(app.code, event)
}

func tabOutEditorInput(code *editor.State, event mygoui.InputEvent) bool {
	if code == nil || code.Buffer == nil || event.Kind != mygoui.InputKeyDown || event.Key != mygoui.KeyTab || event.Mods != 0 {
		return false
	}
	sels := code.Selections()
	if len(sels) != 1 || sels[0].Start() != sels[0].End() {
		return false
	}
	caret := sels[0].Start()
	snapshot := code.Buffer.Snapshot()
	if caret >= snapshot.Len() {
		return false
	}
	lineStart := snapshot.LineStart(snapshot.LineOf(caret))
	if strings.Trim(snapshot.Slice(lineStart, caret), " \t") == "" {
		// Preserve Tab indentation at line start.
		return false
	}
	ahead := snapshot.Slice(caret, min(snapshot.Len(), caret+16))
	step := taboutStepBytes(ahead)
	if step == 0 {
		return false
	}
	code.Select(caret+step, caret+step)
	return true
}

var mathEditorPairs = map[rune]rune{
	'(': ')', '[': ']', '{': '}',
}

const mathEditorClosers = ")]}"

// pairMathEditorInput handles bracket pairing, closer skip, paired backspace,
// and Tab-out navigation inside an embedded LaTeX formula editor.
func pairMathEditorInput(code *editor.State, event mygoui.InputEvent) bool {
	if tabOutEditorInput(code, event) {
		return true
	}
	if code == nil || code.Buffer == nil {
		return false
	}
	var typed rune
	switch event.Kind {
	case mygoui.InputKeyDown:
		if event.Key != mygoui.KeyBackspace || event.Mods != 0 {
			return false
		}
	case mygoui.InputText:
		r, size := utf8.DecodeRuneInString(event.Text)
		if len(event.Text) != size || (mathEditorPairs[r] == 0 && !strings.ContainsRune(mathEditorClosers, r)) {
			return false
		}
		typed = r
	default:
		return false
	}
	sels := code.Selections()
	if len(sels) != 1 {
		return false
	}
	selection := sels[0]
	start, end := selection.Start(), selection.End()
	snapshot := code.Buffer.Snapshot()
	var left, right rune
	if start > 0 {
		left, _ = utf8.DecodeLastRuneInString(snapshot.Slice(max(0, start-utf8.UTFMax), start))
	}
	if end < snapshot.Len() {
		right, _ = utf8.DecodeRuneInString(snapshot.Slice(end, min(snapshot.Len(), end+utf8.UTFMax)))
	}
	switch {
	case typed == 0:
		if start != end || right == 0 || mathEditorPairs[left] != right {
			return false
		}
		openAt := start - utf8.RuneLen(left)
		if openAt > 0 && snapshot.Slice(openAt-1, openAt) == "\\" {
			line := snapshot.Slice(snapshot.LineStart(snapshot.LineOf(openAt)), openAt)
			if !mixedSpacingUnescaped(line, len(line)) {
				return false
			}
		}
		leftEnd := snapshotUTF16Len(snapshot, start)
		target := mygoui.TextInputRange{
			Start: leftEnd - mygoui.UTF16Len(string(left)),
			End:   leftEnd + mygoui.UTF16Len(string(right)),
		}
		code.ReplaceTextInput(&target, "", 0)
		return true
	case start != end:
		close, ok := mathEditorPairs[typed]
		if !ok {
			return false
		}
		snippet, err := editor.ParseSnippet(escapePairSnippet.Replace(string(typed)) + "${0:" + escapePairSnippet.Replace(snapshot.Slice(start, end)) + "}" + escapePairSnippet.Replace(string(close)))
		return err == nil && code.InsertSnippet(snippet)
	case typed == right && strings.ContainsRune(mathEditorClosers, typed):
		after := start + utf8.RuneLen(right)
		code.Select(after, after)
		return true
	default:
		close, ok := mathEditorPairs[typed]
		if !ok {
			return false
		}
		if start > 0 && snapshot.Slice(start-1, start) == "\\" {
			line := snapshot.Slice(snapshot.LineStart(snapshot.LineOf(start)), start)
			if !mixedSpacingUnescaped(line, len(line)) {
				return false
			}
		}
		if right != 0 && !unicode.IsSpace(right) && !strings.ContainsRune(mathEditorClosers+".,?!;:^_\\&", right) {
			return false
		}
		code.ReplaceTextInput(nil, string(typed)+string(close), utf8.RuneLen(typed))
		return true
	}
}

func taboutStepBytes(ahead string) int {
	if ahead == "" {
		return 0
	}
	for _, token := range taboutMultiClosers {
		if strings.HasPrefix(ahead, token) {
			return len(token)
		}
	}
	r, size := utf8.DecodeRuneInString(ahead)
	if strings.ContainsRune(editorClosers+"=", r) {
		return size
	}
	return 0
}

func snapshotUTF16Len(snapshot editor.Snapshot, end int) int {
	total := 0
	snapshot.Chunks(0, end, func(chunk string) bool {
		total += mygoui.UTF16Len(chunk)
		return true
	})
	return total
}

func (w *workspaceWYSIWYG) pairVisualInput(app *workspaceWindow, doc *richtext.Document, event mygoui.InputEvent) bool {
	if w.applyVisualProseMarkdownShortcut(app, doc, event) {
		return true
	}
	typed, ok := pairInputRune(event)
	if !ok || !w.editable(app) || w.session.Document != doc || app.inspection ||
		app.document.Path != "" && !workspace.IsMarkdownPath(app.document.Path) {
		return false
	}
	anchor, caret := doc.Selection()
	start, end := min(anchor, caret), max(anchor, caret)
	text := doc.Text()
	action, open, close := pairInputAction(typed, text.RuneAt(start-1), text.RuneAt(end), start != end)
	if action == noPair {
		return false
	}
	openAt := start
	if action == deletePair {
		openAt--
	}
	if text.RuneAt(openAt-1) == '\\' {
		lineStart, _ := text.ParagraphRange(openAt)
		before := text.Slice(lineStart, openAt).String()
		if !mixedSpacingUnescaped(before, len(before)) {
			return false
		}
	}
	attrs := doc.TypingAttributes()
	if attrs.Attachment != nil || attrs.Tag == wysiwyg.FormulaColorTag {
		return false
	}
	// In WYSIWYG mode, Markdown/LaTeX syntax markers (`$`, `*`, `~`, `=`, `_`, `` ` ``)
	// are handled by WYSIWYG's own inline atom and formatting commands.
	if open == '`' || open == '$' || open == '*' || open == '~' || open == '=' || open == '_' || close == '$' || close == '`' {
		return false
	}
	if action == cancelStarBullet {
		return false
	}
	if action == expandDoublePair {
		if start >= 2 && text.RuneAt(start-2) == open {
			action = skipCloser
		}
	}
	switch action {
	case insertPair:
		// Insert around the selection to preserve its character styles.
		doc.Edit(func(edit *richtext.Edit) {
			edit.ReplaceString(end, end, string(close), attrs)
			edit.ReplaceString(start, start, string(open), attrs)
			edit.Select(anchor+1, caret+1)
		})
	case expandDoublePair:
		doc.Edit(func(edit *richtext.Edit) {
			edit.ReplaceString(start, start, string(open)+string(close), attrs)
			edit.Select(start+1, start+1)
		})
	case skipCloser:
		doc.SetSelection(start+1, start+1)
		if close == ']' {
			w.completeTypedWikilink(app, doc)
		}
		return true
	case deletePair:
		doc.Edit(func(edit *richtext.Edit) {
			edit.ReplaceString(openAt, end+1, "", attrs)
			edit.Select(openAt, openAt)
		})
	}
	w.sync(app)
	return true
}
