package ui

import (
	"path"
	"slices"
	"strings"
	"time"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/go-text/typesetting/segmenter"
)

type documentType uint8

const (
	documentUndetermined documentType = iota
	documentMarkdown
	documentHTML
	documentCode
	documentPlainText
)

var documentTypeChoices = [...]documentType{documentMarkdown, documentHTML, documentCode, documentPlainText}
var documentTypeLabels = [...]string{"Markdown", "Markdown", "HTML", "Code", "Plain Text"}
var documentTypeIcons = [...]string{"text.document", "text.document", "globe", "chevron.left.forwardslash.chevron.right", "doc.text"}

type workspaceDocumentType struct {
	kind, suggested documentType
	overridden      bool
	filename        string
	version         uint64
	suggestionDue   time.Time
}

const documentTypeSampleUnits = 2048

func (tab *workspaceTab) documentTypeSnapshot() editor.Snapshot {
	if tab.draft == nil {
		return tab.textSnapshot
	}
	return tab.draft.Snapshot()
}

func (tab *workspaceTab) documentTypePrefix(snapshot editor.Snapshot) string {
	if tab.draft == nil {
		return tab.text[:mygoui.UTF16ByteOffset(tab.text, documentTypeSampleUnits)]
	}
	return tab.metricDraft(snapshot).Slice(0, snapshot.FromUTF16(documentTypeSampleUnits))
}

func (app *workspaceWindow) previewDocumentType() documentType {
	state := &app.documentType
	if state.kind == documentUndetermined || state.filename != app.document.Path {
		snapshot := app.documentTypeSnapshot()
		if !state.overridden {
			state.kind = app.detectDocumentType(snapshot)
		}
		state.filename = app.document.Path
		state.version = snapshot.Version()
		state.suggested, state.suggestionDue = documentUndetermined, time.Time{}
	}
	return state.kind
}

func (app *workspaceWindow) observeDocumentType(c *mygoui.Context) {
	kind := app.previewDocumentType()
	snapshot := app.documentTypeSnapshot()
	state := &app.documentType
	if state.version != snapshot.Version() {
		state.version = snapshot.Version()
		state.suggestionDue = c.Now().Add(300 * time.Millisecond)
	}
	if state.suggestionDue.IsZero() {
		return
	}
	if remaining := state.suggestionDue.Sub(c.Now()); remaining > 0 {
		c.After(remaining)
		return
	}
	state.suggestionDue = time.Time{}
	state.suggested = documentUndetermined
	if suggested := detectDocumentBody(app.documentTypePrefix(snapshot)); suggested != kind && suggested != documentPlainText {
		state.suggested = suggested
	}
}

func (app *workspaceWindow) selectDocumentType(kind documentType) {
	snapshot := app.documentTypeSnapshot()
	overridden := kind != documentUndetermined
	if !overridden {
		kind = app.detectDocumentType(snapshot)
	}
	app.documentType = workspaceDocumentType{
		kind: kind, overridden: overridden, filename: app.document.Path, version: snapshot.Version(),
	}
	if app.pdfPreview.enabled {
		app.pdfPreview.disable()
	}
	app.previewPane.refresh()
	if kind != documentHTML && (app.problem == htmlPDFExportProblem || app.problem == htmlDocumentExportProblem) {
		app.problem = ""
	}
}

func (app *workspaceWindow) documentTypeMenu(m *mygoui.Menu) {
	current := app.previewDocumentType()
	for _, kind := range documentTypeChoices {
		if m.Item(documentTypeLabels[kind]).Checked(current == kind).Chosen() {
			app.selectDocumentType(kind)
		}
	}
	m.Separator()
	if m.Item("Auto-detect").Chosen() {
		app.selectDocumentType(documentUndetermined)
	}
	if suggested := app.documentType.suggested; suggested != documentUndetermined {
		m.Separator()
		if m.Item("Switch to " + documentTypeLabels[suggested]).Chosen() {
			app.selectDocumentType(suggested)
		}
	}
}

// EV-UI-056 records the extension priority and the bounded content scan.
func detectDocumentType(filename, source string) documentType {
	return classifyDocumentType(filename, source[:mygoui.UTF16ByteOffset(source, documentTypeSampleUnits)],
		filename == "" && strings.TrimSpace(source) == "")
}

func (tab *workspaceTab) detectDocumentType(snapshot editor.Snapshot) documentType {
	filename := tab.document.Path
	if tab.draft == nil {
		return detectDocumentType(filename, tab.text)
	}
	return classifyDocumentType(filename, tab.documentTypePrefix(snapshot), filename == "" && !snapshot.HasNonSpace())
}

func classifyDocumentType(filename, sample string, blank bool) documentType {
	ext := strings.ToLower(path.Ext(filename))
	if ext == ".html" || ext == ".htm" {
		return documentHTML
	}
	if blank {
		return documentMarkdown
	}
	if detected := detectDocumentBody(sample); detected != documentPlainText {
		return detected
	}
	switch ext {
	case ".md", ".markdown", ".mdown", ".mkd", ".mkdn":
		return documentMarkdown
	case ".xhtml":
		return documentHTML
	case "", ".txt", ".text", ".log":
		return documentPlainText
	default:
		return documentCode
	}
}

var documentHTMLMarkers = []string{
	"<div", "<svg", "<table", "<section", "<article", "<nav", "<header", "<footer",
	"<main", "<form", "<canvas", "<style", "<span style",
}
var documentMarkdownMarkers = []string{
	"# ", "## ", "```", "- [ ]", "- [x]", "![", "[pagebreak]", "---\n", "[[", "**", "__",
}

func detectDocumentBody(source string) documentType {
	source = strings.ToLower(strings.TrimSpace(source))
	header := documentCharacterPrefix(source, 500)
	if slices.ContainsFunc([]string{"<!", "<html", "<head", "<body"}, func(marker string) bool {
		return strings.HasPrefix(header, marker)
	}) {
		return documentHTML
	}
	html := documentCharacterPrefix(source, 2000)
	if slices.ContainsFunc(documentHTMLMarkers, func(marker string) bool { return strings.HasPrefix(html, marker) }) {
		return documentHTML
	}
	md := documentCharacterPrefix(source, 1000)
	if slices.ContainsFunc(documentMarkdownMarkers, func(marker string) bool { return strings.Contains(md, marker) }) ||
		strings.Contains(md, "[") && strings.Contains(md, "](") {
		return documentMarkdown
	}
	if slices.ContainsFunc(documentHTMLMarkers, func(marker string) bool { return strings.Contains(html, marker) }) {
		return documentHTML
	}
	return documentPlainText
}

func documentCharacterPrefix(source string, limit int) string {
	if len(source) <= limit {
		return source
	}
	var segments segmenter.Segmenter
	_ = segments.InitWithString(source)
	graphemes := segments.GraphemeIterator()
	for i := 0; graphemes.Next(); i++ {
		if i == limit {
			return source[:graphemes.Grapheme().OffsetInBytes]
		}
	}
	return source
}
