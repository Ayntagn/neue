package ui

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

var lightExportCodeTheme = func() *editor.Theme {
	palette := *lightNativeDocumentCode
	palette.Background = mygoui.Color{} // the explicit page setup color
	// Use readable comments on explicitly light paper.
	palette.Tokens[editor.TokenComment].Color = mygoui.Hex("#606168")
	return &palette
}()

var darkExportCodeTheme = func() *editor.Theme {
	palette := *zedCodeTheme
	palette.Background = mygoui.Color{} // the explicit page setup color
	return &palette
}()

func exportCodeTheme(appearance pdfAppearance) *editor.Theme {
	background := pdfCodePresets[pdfPresetIndex(pdfCodePresets, appearance.CodeBackground)].hex
	if background == "" {
		return zedCodeTheme
	}
	if lightPDFColor(background) {
		return lightExportCodeTheme
	}
	return darkExportCodeTheme
}

const pdfDocumentCSS = `
img { max-width: 100%; height: auto; }
html[data-preview-theme] a { text-decoration: none; }
html[data-preview-theme] pre { padding: 16px; border-radius: 8px; }
html[data-preview-theme] pre:not(.mermaid, .vega-error) { font-family: var(--doc-code-font); }
html[data-preview-theme] code { padding: 2px 6px; border-radius: 4px; font-size: .9em; }
html[data-preview-theme] pre code { padding: 0; font-size: .85em; }
html[data-preview-theme] :is(td, th) { padding: 8px 12px; }
html[data-preview-theme] .table-scroll { margin-block: 0; }
html[data-preview-theme] table { margin-block: var(--doc-paragraph-gap); }
html[data-preview-theme] pre.mermaid[data-mermaid-transparent] { padding: 16px 0; }
pre.mermaid:not([data-mermaid-transparent]) { background: var(--pdf-chart-surface, var(--doc-code-background)); }
pre.mermaid > svg { display: inline; margin: 0; }
.vega-stage > svg { max-width: 100%; height: auto; }
pre.mermaid[data-mermaid-state="rendered"] { white-space: normal; }
pre.vega-error, .mermaid-error { color: #9c2230; }
article.markdown-body { margin: 0; padding: 0; }
.note-embed { display: block; }
h1 { font-size: 2em; }
h2 { font-size: 1.5em; }
h3 { font-size: 1.25em; }
h4 { font-size: 1.1em; }
h5 { font-size: 1em; }
h6 { font-size: 0.9em; }
@media print {
  pre.mermaid, [data-vega-preview], .math-display { break-inside: avoid; }
}
` + renderedCodeCSS

// Quartz's PDF capture can duplicate glyphs in contextual substitutions when
// deriving the searchable text. Standard ligatures use a separate feature.
const pdfQuartzTextCSS = `
html[data-preview-theme] :is(body, code) { font-variant-ligatures: no-contextual; }
`

// Keep screen media decisions when the system print backend changes to print media.
const pdfStylesheetMedia = `
const stylesheet = document.getElementById("custom-stylesheet").sheet;
function useScreenMedia(rules) {
  for (let i = rules.cssRules.length - 1; i >= 0; i--) {
    const rule = rules.cssRules[i];
    if (rule.type === CSSRule.PAGE_RULE) {
      rules.deleteRule(i);
      continue;
    }
    if (rule instanceof CSSMediaRule) {
      rule.media.mediaText = matchMedia(rule.media.mediaText).matches ? "all" : "not all";
    }
    if (rule.cssRules) useScreenMedia(rule);
  }
}
useScreenMedia(stylesheet);
document.querySelector("article").getBoundingClientRect();
await document.fonts.ready;
`

func renderPDFHTML(doc exportDocument) (document, body string) {
	return renderPDFHTMLWithFigures(doc, nil, nil)
}

func renderPDFHTMLWithFigures(doc exportDocument, counter *int, attachments *pdfPrintAttachments) (document, body string) {
	baseTheme, _ := findPreviewTheme(doc.theme)
	theme := doc.pdfTheme(baseTheme)
	codeTheme := exportCodeTheme(doc.appearance)
	if doc.appearance.CodeBackground != "" && lightPDFColor(theme.CodeBackgroundColor) == lightPDFColor(theme.CodeTextColor) {
		theme.CodeTextColor = previewCodeColor(codeTheme.Text)
	}
	figures := figureRender{numbered: doc.numberFigures, pdf: true, pdfAttachments: attachments}
	if counter != nil {
		figures.counter = *counter
	}
	resources := doc.origin.resources()
	if resources == nil {
		resources = &previewResources{} // A draft can embed its own sections before it has a Vault path.
	}
	markup := previewMarkup{doc: parser.New(webPreviewExtensions), resources: resources, relative: doc.origin.note,
		charts: true, figures: &figures, codeTheme: codeTheme, liveAPIFences: doc.kind == documentMarkdown || doc.kind == documentUndetermined,
		calloutStyles: doc.calloutStyles()}
	body, title := markup.render(doc.source, doc.name, false)
	if counter != nil {
		*counter = figures.counter
	}
	policy := strings.Replace(previewContentPolicy, "script-src ", "script-src '"+pdfPaperScriptHash+"' ", 1)
	policy = strings.Replace(policy, noteHTMLResourcePolicy, "; img-src data:; media-src 'none'; frame-src 'none'", 1)
	policy = localAssetConnectPolicy(policy)
	policy = previewStaticScriptPolicy(policy)
	if attachments != nil && len(attachments.files) != 0 {
		policy = strings.Replace(policy, "script-src ", "script-src blob: ", 1)
		policy = strings.Replace(policy, "img-src data:;", "img-src data: blob:;", 1)
		policy = strings.Replace(policy, "font-src data:;", "font-src data: blob:; worker-src blob:;", 1)
	}
	css := previewMermaidCSS + previewVegaCSS + previewAPICSS + previewCalloutCSS
	if runtime.GOOS == "darwin" {
		css += pdfQuartzTextCSS
	}
	if baseTheme.ID != "" && doc.appearance != (pdfAppearance{}) {
		css += fmt.Sprintf("html { --pdf-chart-ink: %s; --pdf-chart-paper: %s; --pdf-chart-surface: %s; }",
			pdfChartColor(baseTheme.BodyTextColor), pdfChartColor(baseTheme.BackgroundColor), pdfChartColor(baseTheme.CodeBackgroundColor))
	}
	document = exportPDFPage(body, title, doc, theme, policy, css)
	return document, body
}

func (m *previewMarkup) printsPDF() bool {
	return m.figures != nil && m.figures.pdf
}

func (m *previewMarkup) pdfNoteAnchor(relative, fragment string) string {
	root := m.standaloneRoot()
	if relative != root.relative || fragment == "" {
		return ""
	}
	return root.standaloneWikilinkDestination("#" + fragment)
}

func (m *previewMarkup) pdfMarkdownDestination(target string) string {
	link, err := url.Parse(target)
	if err != nil || link.Fragment == "" {
		return ""
	}
	relative := m.relative
	if !strings.HasPrefix(target, "#") {
		if m.resources == nil || m.resources.index == nil {
			return ""
		}
		var found bool
		if relative, found = m.resources.index.ResolveMarkdown(m.relative, target); !found {
			return ""
		}
	}
	root := m.standaloneRoot()
	if relative != root.relative {
		return ""
	}
	fragment := link.Fragment
	if heading := wikiHeadingBlock(root.doc, fragment); heading != 0 {
		fragment = root.standaloneHeadingID(heading)
	}
	// Ordinary links can spell an authored HTML ID exactly, including its case.
	return (&url.URL{Fragment: fragment}).String()
}

func (doc exportDocument) pdfTheme(theme documentPreviewTheme) documentPreviewTheme {
	theme = doc.appearance.applyTo(theme)
	if pdfFontLabel(doc.layout.FontFamily) != pdfThemeDefault {
		family := doc.layout.FontFamily.CSSStack()
		theme.BodyFontFamily, theme.HeadingFontFamily, theme.CodeFontFamily = family, family, family
	} else if doc.hasEditorFont {
		theme = theme.withEditorFont(doc.editorFont)
		if runtime.GOOS == "darwin" && strings.Contains(theme.editorFont.features, mapleMonoOpenTypeFeatures) {
			// Maple explicitly enables calt, which overrides the CSS variant.
			font := *theme.editorFont
			font.features = strings.Replace(font.features, "calt,", "calt=0,", 1)
			font.cssFeatures = cssFontFeatures(font.features)
			theme.editorFont = &font
		}
	}
	return theme
}

func (doc exportDocument) pdfFontFaces(theme documentPreviewTheme) string {
	if pdfFontLabel(doc.layout.FontFamily) == pdfThemeDefault {
		return theme.fontFaces()
	}
	if font := pdfOverrideFonts[doc.layout.FontFamily]; font != nil {
		return font()
	}
	return ""
}

func pdfChartColor(value string) string {
	color := mygoui.Hex(value)
	return fmt.Sprintf("rgb(%d, %d, %d)", color.R, color.G, color.B)
}

// EV-UI-052 waits for typesetting and each chart's completed render before pagination.
func preparePDFPage(ctx context.Context, page *mygo.Page, body string, doc exportDocument) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	baseTheme, _ := findPreviewTheme(doc.theme)
	waitForFonts := doc.customCSS != "" || doc.pdfFontFaces(doc.pdfTheme(baseTheme)) != ""
	math := strings.Contains(body, `class="math-inline"`) || strings.Contains(body, `class="math-display"`)
	mermaid := strings.Contains(body, mermaidBlockStart)
	vega := strings.Contains(body, vegaBlockMarker)
	svgTransforms := strings.Contains(body, previewSVGTransformMarker)
	inlineNoteEmbeds := strings.Contains(body, inlineNoteEmbedMarker)
	pdfAttachments := strings.Contains(body, pdfPrintAttachmentMarker)
	if !math && !mermaid && !vega && !svgTransforms && !inlineNoteEmbeds && !pdfAttachments && !waitForFonts {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	var script strings.Builder
	script.WriteString(`const preview = document.querySelector("article.markdown-body");` + "\n")
	if inlineNoteEmbeds {
		script.WriteString(previewInlineNoteEmbedJS)
		// Wait for images mounted after the initial file-load event before measuring.
		script.WriteString(`hydrateInlineNoteEmbeds(preview);
await Promise.all(Array.from(preview.querySelectorAll(".note-embed img"), image => image.decode().catch(() => {})));
`)
	}
	if pdfAttachments {
		width, height := doc.layout.Dimensions()
		script.WriteString(pdfPrintAttachmentScript)
		fmt.Fprintf(&script, "\nawait renderPDFPrintAttachments(preview, %d, %d);\n",
			max(1, int(width-doc.layout.Left-doc.layout.Right)), max(1, int(height-doc.layout.Top-doc.layout.Bottom)))
	}
	if svgTransforms {
		script.WriteString(previewSVGTransformJS)
		script.WriteString("await renderPreviewSVGTransforms(preview);\n")
	}
	if math {
		if err := loadPDFAsset(ctx, page, "KaTeX", previewMathProtocolLoader, previewMathLoader); err != nil {
			return err
		}
		script.WriteString("window.renderWorkspacePreviewMath(preview);\n")
	}
	if mermaid {
		if err := loadPDFAsset(ctx, page, "Mermaid", mermaidProtocolLoader, mermaidLoader); err != nil {
			return err
		}
		script.WriteString(previewMermaidJS)
		script.WriteString("await renderDiagrams(preview);\n")
	}
	if vega {
		if err := loadPDFAsset(ctx, page, "Vega", vegaProtocolLoader, vegaLoader); err != nil {
			return err
		}
		script.WriteString(previewVegaJS)
		script.WriteString("await renderVegaCharts(preview);\n")
	}
	// Measure after the renderers update the DOM so the font promise covers the new glyphs.
	script.WriteString("preview.getBoundingClientRect();\nawait document.fonts.ready;\nreturn true;")
	value, err := evalPDFScript(ctx, page, script.String())
	if err != nil {
		return fmt.Errorf("Could not render PDF content. %w", err)
	}
	if value != true {
		return errors.New("PDF content did not finish rendering")
	}
	return nil
}

func loadPDFAsset(ctx context.Context, page *mygo.Page, name string, preferred, fallback func() (string, error)) error {
	if err := evalLivePreviewAsset(ctx, page, preferred, fallback); err != nil {
		return fmt.Errorf("Could not load %s for PDF export. %w", name, err)
	}
	return nil
}

func evalPDFScript(ctx context.Context, page *mygo.Page, body string) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Eval can run the renderer directly when the script is an expression.
	value, err := page.EvalContext(ctx, "(async () => {\n"+body+"\n})()")
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	return value, err
}
