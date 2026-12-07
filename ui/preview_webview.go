package ui

import (
	_ "embed"
	"fmt"
	"html"
	"log"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
	"weak"

	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/markdownhighlight"
	"cyberwriter/internal/core/mermaid"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const previewChangeEvent = "cyberwriter:preview-change"
const previewDetachEvent = "cyberwriter:preview-detach"

const (
	mediumPreviewBytes    = 4 << 10
	shortPreviewInterval  = 16 * time.Millisecond
	mediumPreviewInterval = 48 * time.Millisecond
	longPreviewBytes      = 64 << 10
	longPreviewInterval   = 180 * time.Millisecond
)

var previewChanged = mygo.NewEvent[previewFrame](previewChangeEvent)
var previewDetached = mygo.NewEvent[previewDetach](previewDetachEvent)
var previewStatsEnabled = os.Getenv("CYBERWRITER_PREVIEW_STATS") == "1"

type previewDetach struct {
	Document uint64 `json:"document"`
	Revision uint64 `json:"revision"`
	Remember bool   `json:"remember,omitempty"`
}

type previewFrame struct {
	Revision      uint64            `json:"revision"`
	Document      uint64            `json:"document"`
	Title         string            `json:"title"`
	Label         string            `json:"label,omitempty"`
	HTML          string            `json:"html"`
	Patch         *previewBodyPatch `json:"patch,omitempty"`
	Theme         string            `json:"theme"`
	ThemeFonts    string            `json:"themeFonts,omitempty"`
	CustomCSS     string            `json:"customCSS,omitempty"`
	ColorEmphasis bool              `json:"colorEmphasis,omitempty"`
	LineSpacing   float64           `json:"lineSpacing"`
	ScrollPastEnd bool              `json:"scrollPastEnd"`
	Anchor        string            `json:"anchor,omitempty"`
	RevealLine    int               `json:"revealLine,omitempty"`
	SourceVersion uint64            `json:"sourceVersion,omitempty"`
	Math          bool              `json:"math,omitempty"`
	CSSClasses    []string          `json:"cssClasses,omitempty"`
	MathMacros    map[string]string `json:"mathMacros,omitempty"`
}

type workspacePreview struct {
	view              *previewViewport
	html              workspaceHTMLPreview
	drawn             bool
	initAttempted     bool
	awaitingDOM       bool
	ready             bool
	refreshPending    bool
	mathRequested     bool
	mermaidRequested  bool
	vegaRequested     bool
	chartFiles        *previewChartFiles
	chartWatch        *vaultChartSubscription
	noteDependencies  *previewNoteDependencies
	imageDependencies *previewImageDependencies
	localCharts       map[previewChartAssetKey]previewChartAsset
	zoom              int
	theme             string
	editorFont        *documentEditorFont
	customCSS         string
	colorEmphasis     bool
	lineSpacing       float64
	keepSoftBreaks    bool
	scrollPastEnd     bool
	numberFigures     bool
	exportCallouts    []callout.Style
	calloutSnapshot   string
	sourceScroll      sourceScrollPosition
	scrollSyncAt      time.Time
	scrollPending     *previewScrollTarget
	scrollPendingPage *mygo.Page
	scrollPage        *mygo.Page
	scrollLines       []int
	tab               *workspaceTab
	draft             *editor.Buffer
	resumeTab         weak.Pointer[workspaceTab]
	resumeDraft       weak.Pointer[editor.Buffer]
	path, source      string
	sourceVersion     uint64
	spacingCache      previewSpacingCache
	kind              documentType
	parsed            *parser.Document
	linkVault         *workspace.Vault
	missingWikiNotes  map[string]string
	queryIndex        *vaultindex.Index
	queryVault        *workspace.Vault
	document          uint64
	revision          uint64
	lastFrameAt       time.Time
	apiEnabled        bool
	apiVersion        uint64
	apiDocument       uint64
	codeCopies        previewCodeCopies
	transport         previewTransport
	renderCache       previewRenderCache
	fonts             previewLiveFonts
	localImages       map[string]previewLocalImage
	localPDFEmbeds    map[previewPDFEmbedKey]previewPDFEmbedAsset
	localMedia        map[string]previewMediaAsset
	obsidianRoot       string
	obsidianMacros     map[string]string
	obsidianSnippets   string
	cachedUserCSS      string
	cachedSnippetsCSS  string
	cachedSnippetsOn   bool
	cachedCombinedCSS  string
	idleDestroy        *time.Timer
	idleWindow        *mygo.Window
}

const previewIdleDestroyDelay = 15 * time.Second

func (p *workspacePreview) cancelIdleDestroy() {
	if p.idleDestroy != nil {
		p.idleDestroy.Stop()
		p.idleDestroy = nil
	}
}

func (p *workspacePreview) armIdleDestroy() {
	if testing.Testing() || p.idleDestroy != nil || p.view == nil || p.view.IsDestroyed() ||
		p.idleWindow == nil || p.idleWindow.IsDestroyed() {
		return
	}
	win := p.idleWindow
	p.idleDestroy = time.AfterFunc(previewIdleDestroyDelay, func() {
		if win.IsDestroyed() {
			return
		}
		win.Update(func() {
			p.idleDestroy = nil
			if p.drawn || p.view == nil {
				return
			}
			view := p.view
			p.fonts.clear()
			p.detachMarkdown(false)
			p.view = nil
			p.initAttempted = false
			p.awaitingDOM = false
			p.ready = false
			p.obsidianRoot = ""
			p.obsidianMacros = nil
			p.obsidianSnippets = ""
			if !view.IsDestroyed() {
				view.Destroy()
			}
			scheduleMemoryTrim(500 * time.Millisecond)
		})
	})
}

func (p *workspacePreview) init(app *workspaceWindow) {
	win := app.win
	if p.initAttempted || win == nil || win.IsDestroyed() {
		return
	}
	p.initAttempted = true
	if !mygo.WebViewAvailable() {
		return
	}
	view, err := newPreviewViewport(win, mygo.WebViewOptions{
		Transparent: true,
		Page: mygo.PageOptions{
			Untrusted:     true,
			PreloadScript: workspacePreviewScript,
		},
	})
	if err != nil {
		log.Printf("Markdown Preview WebView: %v", err)
		return
	}
	p.view = view
	p.idleWindow = win
	p.awaitingDOM = true
	page := view.Page()
	markUnready := func() {
		if p.view == view && p.ready {
			p.ready = false
			win.Invalidate()
		}
	}
	page.OnDidNavigate(func(string) { markUnready() })
	loadFailed := func() {
		if p.view != view {
			return
		}
		p.awaitingDOM, p.ready = false, false
		p.fonts.clear()
		p.detachMarkdown(false)
		win.Invalidate()
	}
	page.OnDidFailLoad(func(*mygo.LoadError) { loadFailed() })
	page.OnRenderProcessGone(func(string) { loadFailed() })
	page.OnDOMReady(func() {
		if p.view != view {
			return
		}
		p.awaitingDOM, p.ready = false, true
		p.theme = ""
		p.zoom = 0
		p.refreshPending = true
		p.transport = previewTransport{}
		p.mathRequested = false
		p.mermaidRequested = false
		p.vegaRequested = false
		win.Invalidate()
	})
	page.OnDidFinishLoad(func() {
		if p.view == view {
			p.zoom = 0
			win.Invalidate()
		}
	})
	page.OnWillNavigate(func(e *mygo.NavigateEvent) {
		if !e.UserInitiated && livePreviewPDFEmbeds.allowLegacyFrameNavigation(page, e.URL) {
			return
		}
		e.PreventDefault()
		if e.URL == previewTransportResyncURL(p.document) {
			if p.view == view && p.ready && p.tab == app.workspaceTab {
				p.transport = previewTransport{}
				p.refreshPending = true
				win.Invalidate()
			}
			return
		}
		if !e.UserInitiated || p.handleCodeCopyNavigation(app, view, e.URL) ||
			p.handleAPINavigation(app, view, e.URL) || p.handleSnippetNavigation(app, view, e.URL) ||
			p.handleMediaNavigation(app, view, e.URL) || p.handleFileNavigation(app, view, e.URL) ||
			p.handleTagNavigation(app, view, e.URL) ||
			p.handleMissingWikiNoteNavigation(app, view, e.URL) {
			return
		}
		if relative, anchor, currentTab, ok := previewNoteNavigation(e.URL); ok {
			vault := app.vault
			tab := p.tab
			win.Update(func() {
				if !currentTab || app.workspaceTab == tab && app.vault == vault && app.document.Path == workspace.VaultHealthFile {
					app.openNoteAt(relative, !currentTab, anchor)
				}
			})
			return
		}
		openPreviewExternalLink(e.URL)
	})
	page.LoadHTML(previewPage, "")
	win.Invalidate()
}

func (p *workspacePreview) handleFileNavigation(app *workspaceWindow, view *previewViewport, target string) bool {
	relative, page, pdf := previewPDFNavigation(target)
	var fragment string
	if !pdf {
		var ok bool
		relative, fragment, ok = previewFileNavigation(target)
		if !ok {
			return false
		}
	}
	win, vault, tab, document := app.win, p.linkVault, p.tab, p.document
	if vault == nil {
		return true
	}
	win.Update(func() {
		if win.IsDestroyed() || view.IsDestroyed() || p.view != view || !p.ready || p.document != document ||
			app.workspaceTab != tab || p.draft != app.draft || p.path != app.document.Path ||
			app.previewDocumentType() != documentMarkdown || app.previewOrigin().vault != vault {
			return
		}
		if pdf {
			app.openVaultPDFAt(vault, relative, page)
		} else {
			app.openLinkedFile(vault, relative, fragment)
		}
	})
	return true
}

func (p *workspacePreview) refresh() {
	p.refreshPending = true
	p.html.refreshPending = true
	p.mathRequested = false
	p.mermaidRequested = false
	p.vegaRequested = false
	if p.view != nil && !p.view.IsDestroyed() && !p.ready {
		p.awaitingDOM = true
		p.view.Page().LoadHTML(previewPage, "")
	}
}

func (p *workspacePreview) detachTab(tab *workspaceTab) {
	if tab != nil && (p.tab == tab || p.html.tab == tab || p.resumeTab.Value() == tab) {
		p.detachDocument()
	}
}

func (p *workspacePreview) detachDocument() {
	p.cancelIdleDestroy()
	p.detachMarkdown(false)
	p.detachScrollPage(p.html.view)
	p.html.close()
}

func (p *workspacePreview) detachMarkdown(rememberPosition bool) {
	if rememberPosition {
		p.armIdleDestroy()
	}
	wasDetached := p.resumeTab.Value() != nil
	if !rememberPosition {
		p.resumeTab, p.resumeDraft = weak.Pointer[workspaceTab]{}, weak.Pointer[editor.Buffer]{}
	}
	p.clearResources()
	if p.tab == nil {
		if wasDetached && !rememberPosition {
			p.emitDetach(false)
		}
		return
	}
	if rememberPosition {
		p.resumeTab, p.resumeDraft = weak.Make(p.tab), weak.Make(p.draft)
	}
	p.detachScrollPage(p.view)
	p.emitDetach(rememberPosition)
	hadSource := p.source != ""
	p.tab, p.draft, p.parsed = nil, nil, nil
	p.path, p.source, p.sourceVersion = "", "", 0
	p.spacingCache = previewSpacingCache{}
	p.linkVault, p.queryVault, p.queryIndex = nil, nil, nil
	p.apiEnabled, p.apiVersion, p.apiDocument = false, 0, 0
	p.codeCopies = previewCodeCopies{}
	p.transport = previewTransport{}
	p.renderCache = previewRenderCache{}
	p.scrollLines = nil
	if hadSource {
		scheduleMemoryTrim(2 * time.Second)
	}
}

func (p *workspacePreview) emitDetach(remember bool) {
	if p.ready && p.view != nil && !p.view.IsDestroyed() {
		_ = previewDetached.EmitPage(p.view.Page(), previewDetach{Document: p.document, Revision: p.revision, Remember: remember})
	}
}

func (p *workspacePreview) detachScrollPage(view *previewViewport) {
	if view == nil {
		return
	}
	page := view.Page()
	if p.sourceScroll.page == page {
		p.stopSourceScroll()
	}
	if p.scrollPage == page {
		p.scrollPage = nil
	}
}

// EV-UI-060: Return to preview recreates the document's preview host.
func (p *workspacePreview) returnToDocument(app *workspaceWindow) {
	view := p.view
	p.fonts.clear()
	p.detachDocument()
	*p = workspacePreview{}
	if view != nil && !view.IsDestroyed() {
		view.Destroy()
	}
	if app.previewDocumentType() != documentHTML {
		p.init(app)
	}
}

func (p *workspacePreview) draw(c *mygoui.Context, app *workspaceWindow) {
	p.drawn = true
	p.cancelIdleDestroy()
	defaultSpacing := app.preferences.Export.spacing()
	theme := app.resolvePreviewTheme(app.previewThemeSelection())
	zoom := normalizedPreviewZoom(app.previewZoom)
	kind := app.previewDocumentType()
	label := documentTypeLabels[kind] + " Preview"
	filename := app.document.Path
	codeLanguage := sourceFileCodeLanguage(kind, filename)
	if app.inspection {
		filename = ""
	}
	badge := sourceFileBadge(filename, documentTypeLabels[kind])
	if kind == documentHTML {
		p.detachMarkdown(false)
		p.html.draw(c, app, app.workingText(), zoom)
		if p.html.ready {
			p.scrollPage = p.html.view.Page()
		}
		return
	}
	if kind == documentMarkdown {
		theme = theme.withEditorFont(app.preferences.EditorFont)
	}
	p.detachScrollPage(p.html.view)
	p.html.close()
	p.init(app)
	if p.awaitingDOM && p.view != nil && !p.view.IsDestroyed() {
		// Wait for the small WebView shell instead of laying out the entire
		// document once in the native fallback and once in the WebView.
		mygoui.WebView(c, p.view).Grow(1).MinWidth(0).MinHeight(0).Label(label)
		return
	}
	if p.view == nil || p.view.IsDestroyed() || !p.ready {
		text := app.workingText()
		if kind != documentMarkdown {
			drawSourceFilePreview(c, label, text, badge, zoom, codeLanguage)
			return
		}
		spacing := previewLineSpacing(text, defaultSpacing)
		style := theme.markdownTheme(zoom, spacing)
		theme.colorPreviewEmphasis(c, style)
		style.CodeColors = nativeDocumentCodeTheme(theme.dark())
		scroll := mygoui.Scroll(c).Grow(1).MinHeight(0).FillWidth().Label("Markdown Preview").Padding(24).
			Background(mygoui.Hex(theme.BackgroundColor)).FontFeatures(theme.editorFont.features)
		state := mygoui.Local(scroll, "Markdown preview reader", func() nativeMarkdownReader { return nativeMarkdownReader{} })
		origin := app.previewOrigin()
		assets := origin
		assets.index = nil
		if state.options == nil || state.assets != assets {
			options := app.withNativeMarkdownCallouts(withMarkdownCodeBadges(&markdown.Options{
				Extensions: parser.GFM | parser.ExtTaskStatusMarkers | nativeFootnoteExtensions, FootnotesByReference: true,
			}))
			state.reset(app, app.workspaceTab, assets, options)
		}
		state.options.Theme = style
		scroll.Children(func() {
			state.draw(c.Key(app.preferences.PreviewPreserveSoftBreaks), app.workspaceTab, text, origin)
		})
		return
	}

	if p.zoom != zoom {
		p.zoom = zoom
		p.view.setZoom(zoom)
	}
	var customCSS string
	if kind == documentMarkdown {
		if app.root != p.obsidianRoot {
			p.obsidianRoot = app.root
			p.obsidianMacros = loadVaultMathMacros(app.root)
			p.obsidianSnippets = loadVaultObsidianSnippets(app.root)
		}
		userCSS := app.activeCustomStylesheet()
		snippetsOn := app.preferences != nil && app.preferences.LoadObsidianSnippets && p.obsidianSnippets != ""
		if userCSS != p.cachedUserCSS || p.obsidianSnippets != p.cachedSnippetsCSS || snippetsOn != p.cachedSnippetsOn {
			p.cachedUserCSS = userCSS
			p.cachedSnippetsCSS = p.obsidianSnippets
			p.cachedSnippetsOn = snippetsOn
			if snippetsOn {
				if userCSS != "" {
					p.cachedCombinedCSS = p.obsidianSnippets + "\n\n" + userCSS
				} else {
					p.cachedCombinedCSS = p.obsidianSnippets
				}
			} else {
				p.cachedCombinedCSS = userCSS
			}
		}
		customCSS = p.cachedCombinedCSS
	}
	switched := p.tab != app.workspaceTab || p.draft != app.draft || p.path != app.document.Path || p.kind != kind
	if switched {
		resume := p.resumeTab.Value() == app.workspaceTab && p.resumeDraft.Value() == app.draft && p.kind == kind
		if resume {
			p.resumeTab, p.resumeDraft = weak.Pointer[workspaceTab]{}, weak.Pointer[editor.Buffer]{}
		} else {
			p.detachMarkdown(false)
		}
		p.tab, p.draft, p.path, p.kind = app.workspaceTab, app.draft, app.document.Path, kind
		if kind == documentMarkdown {
			p.parsed = parser.New(livePreviewExtensions)
		}
		if !resume {
			p.document++
		}
	}
	apiEnabled := kind == documentMarkdown && app.previewAPIEnabled()
	themeChanged := p.theme != theme.ID || p.editorFont != theme.editorFont
	stylesheetChanged := p.customCSS != customCSS
	colorEmphasis := kind == documentMarkdown && !c.Preferences().HighContrast
	preserveSoftBreaks := kind == documentMarkdown && app.preferences.PreviewPreserveSoftBreaks
	immediate := switched || themeChanged || p.customCSS != customCSS ||
		p.colorEmphasis != colorEmphasis || p.scrollPastEnd != app.preferences.ScrollPastEnd ||
		p.keepSoftBreaks != preserveSoftBreaks || p.numberFigures != app.preferences.NumberFigures || app.previewAnchor != "" ||
		app.previewRevealLine > 0 || p.apiEnabled != apiEnabled
	update := p.nextSource(app.workspaceTab, defaultSpacing, immediate, apiEnabled, c.Now())
	if update.wait > 0 {
		// Rebuild from the latest draft once at the end of the interval. The
		// current WebView stays mounted, including its selection and scroll.
		c.After(update.wait)
	} else if update.render {
		text, spacing := update.text, update.spacing
		// Queries take a fresh snapshot on document changes or after a detach.
		if switched || p.source != text || p.queryIndex == nil || p.queryVault != app.vault {
			p.queryVault, p.queryIndex = app.vault, app.index.data
		}
		var themeFonts string
		if themeChanged {
			themeFonts = "@layer builtin {" + theme.cssVariables() + "}" + p.fonts.css(p.view.Page(), theme)
		}
		p.refreshPending = false
		p.source, p.customCSS = text, customCSS
		p.lineSpacing = spacing
		p.keepSoftBreaks = preserveSoftBreaks
		p.scrollPastEnd = app.preferences.ScrollPastEnd
		p.numberFigures = app.preferences.NumberFigures
		p.apiEnabled, p.apiVersion = apiEnabled, p.sourceVersion
		var render livePreviewRender
		var linkVault *workspace.Vault
		var noteDependencies *previewNoteDependencies
		var chartFiles *previewChartFiles
		var imageDependencies previewImageDependencies
		var missingWikiNotes previewMissingWikiNoteFrame
		var images previewImageFrame
		pdfEmbeds := previewPDFEmbedFrame{previous: p.localPDFEmbeds}
		media := newPreviewMediaFrame(p.localMedia)
		charts := previewChartAssetFrame{page: p.view.Page(), previous: p.localCharts}
		title := app.title()
		copies := previewCodeCopies{revision: p.revision + 1}
		var renderStart, emitStart time.Time
		if previewStatsEnabled {
			renderStart = time.Now()
		}
		if kind == documentMarkdown {
			origin := app.previewOrigin()
			resources := origin.resources()
			linkVault = origin.vault
			if resources != nil && mygo.Protocol.IsHandled(previewImageScheme) {
				images.previous = p.localImages
				resources.fileImages = &images
			}
			if resources != nil && mygo.Protocol.IsHandled(previewPDFEmbedScheme) {
				resources.pdfEmbeds = &pdfEmbeds
			}
			if resources != nil {
				resources.previousChartFiles = p.chartFiles
				resources.media = &media
				resources.missingWikiNotes = &missingWikiNotes
				imageDependencies.vault = origin.vault
				resources.inlineImageVersions = &imageDependencies
			}
			if resources != nil && pageAssetAvailable(charts.page) {
				resources.chartAssets = &charts
			}
			if resources != nil && app.storage == nil && p.path == workspace.VaultHealthFile && vaultindex.IsGeneratedHealthReport(text) {
				resources.resolveReportNote = vaultindex.HealthReportNoteResolver(app.entries)
			}
			figures := figureRender{numbered: p.numberFigures}
			markup := previewMarkup{doc: p.parsed, resources: resources, relative: p.path, charts: true,
				figures: &figures, liveQueries: true, queryIndex: p.queryIndex, liveAPIFences: true,
				codeTheme: zedCodeTheme, codeCopies: &copies,
				snippets: loadPreviewSnippets(text), calloutStyles: app.calloutStyles(), preserveSoftBreaks: preserveSoftBreaks}
			if apiEnabled {
				if p.apiDocument == 0 {
					p.apiDocument = newPreviewAPIDocument()
				}
				markup.apiActions = &previewAPIActions{version: p.apiVersion, document: p.apiDocument}
			}
			render = markup.renderLive(text, title, &p.renderCache, previewStatsEnabled)
			if resources != nil {
				chartFiles = resources.chartFiles
				noteDependencies = resources.noteDependencies
			}
		} else if table, ok := renderDelimitedPreview(text, filename, theme.dark()); ok {
			render.html, render.title = table, title
		} else {
			render.html, render.title = sourceFilePreview(text, badge, theme.dark(), codeLanguage), title
		}
		var renderTime time.Duration
		if previewStatsEnabled {
			renderTime = time.Since(renderStart)
		}
		p.revision++
		frame := previewFrame{Revision: p.revision, Document: p.document, Title: render.title, Label: label,
			Theme: theme.ID, ThemeFonts: themeFonts, CustomCSS: customCSS, ColorEmphasis: colorEmphasis, LineSpacing: spacing,
			ScrollPastEnd: p.scrollPastEnd, Anchor: app.previewAnchor, RevealLine: app.previewRevealLine,
			SourceVersion: p.sourceVersion, Math: render.math,
			CSSClasses: extractNoteCSSClasses(text), MathMacros: p.obsidianMacros}
		if !themeChanged && !stylesheetChanged {
			frame.Patch = p.transport.patch(p.document, p.revision, render.blocks)
		}
		if frame.Patch == nil {
			frame.HTML = render.fullHTML()
		}
		if previewStatsEnabled {
			emitStart = time.Now()
		}
		if p.localImages != nil || images.files != nil {
			livePreviewImages.publish(p.view.Page(), images.routes)
			p.localImages = images.files
		}
		if p.localPDFEmbeds != nil || pdfEmbeds.files != nil {
			livePreviewPDFEmbeds.publish(p.view.Page(), pdfEmbeds.routes)
			p.localPDFEmbeds = pdfEmbeds.files
		}
		if p.localMedia != nil || media.files != nil {
			livePreviewMedia.publish(p.view.Page(), media.routes)
			p.localMedia = media.files
		}
		p.localCharts = charts.publish()
		err := previewChanged.EmitPage(p.view.Page(), frame)
		if previewStatsEnabled {
			emitTime := time.Since(emitStart)
			payload := len(frame.HTML)
			if frame.Patch != nil {
				payload = len(frame.Patch.HTML)
			}
			log.Printf("cyberwriter: preview rev=%d patch=%t source_bytes=%d html_bytes=%d payload_html_bytes=%d font_css_bytes=%d blocks=%d rendered=%d reused=%d fence_hits=%d prepare_us=%d render_us=%d emit_us=%d",
				p.revision, frame.Patch != nil, len(text), render.bytes, payload, len(frame.ThemeFonts), len(render.blocks), render.rendered, render.reused,
				render.fenceHits, render.prepare.Microseconds(), renderTime.Microseconds(), emitTime.Microseconds())
		}
		if err != nil {
			p.refreshPending = true
			p.transport = previewTransport{}
			p.clearResources()
			log.Printf("Update Markdown Preview: %v", err)
		} else {
			p.transport.commit(p.document, p.revision, render.blocks)
			p.scrollLines = render.scrollLines
			p.lastFrameAt = c.Now()
			p.linkVault = linkVault
			p.watchChartFiles(app, chartFiles)
			p.noteDependencies = noteDependencies
			p.imageDependencies = nil
			if len(imageDependencies.inline) != 0 || len(images.files) != 0 {
				imageDependencies.routed = images.files
				p.imageDependencies = &imageDependencies
			}
			p.missingWikiNotes = missingWikiNotes.sources
			p.theme, p.editorFont = theme.ID, theme.editorFont
			p.colorEmphasis = colorEmphasis
			p.codeCopies = copies
			app.previewAnchor = ""
			app.previewRevealLine = 0
			if !p.mathRequested && render.math {
				p.mathRequested = true
				go loadPreviewAsset(p.view.Page(), "Math", previewMathProtocolLoader, previewMathLoader)
			}
			if !p.mermaidRequested && render.mermaid {
				p.mermaidRequested = true
				go loadPreviewAsset(p.view.Page(), "Mermaid", mermaidProtocolLoader, mermaidLoader)
			}
			if !p.vegaRequested && render.vega {
				p.vegaRequested = true
				go loadPreviewAsset(p.view.Page(), "Vega", vegaProtocolLoader, vegaLoader)
			}
		}
	}
	mygoui.WebView(c, p.view).Grow(1).MinWidth(0).MinHeight(0).Label(label)
	p.scrollPage = p.view.Page()
}

type previewSourceUpdate struct {
	text    string
	spacing float64
	wait    time.Duration
	render  bool
}

// Delay materializing the snapshot until a frame will actually render it.
func (p *workspacePreview) nextSource(tab *workspaceTab, spacing float64, immediate, apiEnabled bool, now time.Time) previewSourceUpdate {
	var snapshot editor.Snapshot
	size := len(tab.text)
	var changed bool
	if tab.draft != nil {
		snapshot, spacing = p.spacingCache.read(tab.draft, spacing)
		size, changed = snapshot.Len(), p.sourceVersion != snapshot.Version()
	} else {
		changed = tab.text != p.source
		spacing = previewLineSpacing(tab.text, spacing)
	}
	immediate = immediate || spacing != p.lineSpacing
	if p.kind == documentMarkdown && changed && !immediate && tab.pendingOutlineLine() == 0 && !p.lastFrameAt.IsZero() {
		interval := shortPreviewInterval
		switch {
		case size >= longPreviewBytes:
			interval = longPreviewInterval
		case size >= mediumPreviewBytes:
			interval = mediumPreviewInterval
		}
		if wait := p.lastFrameAt.Add(interval).Sub(now); wait > 0 {
			return previewSourceUpdate{wait: wait}
		}
	}
	forced := immediate || p.refreshPending || apiEnabled && p.apiVersion != snapshot.Version()
	if !changed && !forced {
		return previewSourceUpdate{}
	}
	text := tab.text
	if tab.draft != nil {
		text = tab.textForSnapshot(snapshot)
	}
	p.sourceVersion = snapshot.Version()
	if !forced && text == p.source {
		return previewSourceUpdate{}
	}
	return previewSourceUpdate{text: text, spacing: spacing, render: true}
}

func previewExternalURL(dest string) string {
	if !mygoui.SafeToOpen(dest) {
		return ""
	}
	target, err := url.Parse(dest)
	if err != nil {
		return ""
	}
	switch target.Scheme {
	case "http", "https":
		if target.Hostname() != "" && target.User == nil {
			return target.String()
		}
	case "mailto":
		if target.Opaque != "" {
			return target.String()
		}
	}
	return ""
}

const previewExtensions = parser.GFM | parser.ExtAlerts | parser.ExtFootnotes
const nativeFootnoteExtensions = parser.ExtFootnotes | parser.ExtInlineFootnotes
const webPreviewExtensions = previewExtensions | parser.ExtMath | parser.ExtDollarMath | parser.ExtInlineFootnotes
const livePreviewExtensions = webPreviewExtensions | parser.ExtTaskStatusMarkers

func renderPreview(doc *parser.Document, text, fallbackTitle string) (body, title string) {
	return renderPreviewResources(doc, text, fallbackTitle, nil, "", false)
}

func renderPreviewResources(doc *parser.Document, text, fallbackTitle string, resources *previewResources, relative string, charts bool) (body, title string) {
	return renderPreviewDocument(doc, text, fallbackTitle, resources, relative, charts, false, nil)
}

func renderPreviewDocument(doc *parser.Document, text, fallbackTitle string, resources *previewResources, relative string, charts, trackLines bool, figures *figureRender) (body, title string) {
	markup := previewMarkup{doc: doc, resources: resources, relative: relative, charts: charts, figures: figures}
	return markup.render(text, fallbackTitle, trackLines)
}

func (m *previewMarkup) render(text, fallbackTitle string, trackLines bool) (body, title string) {
	m.prepare(text, trackLines)
	m.blocks(0)
	m.writeSnippetHoverTemplates()
	return m.out.String(), m.renderedTitle(fallbackTitle)
}

func (m *previewMarkup) prepare(text string, trackLines bool) {
	m.noteSource = text
	if m.embedParent == nil {
		m.embedTarget = noteEmbedTarget(m.relative, "")
	}
	prefix, _, source := workspace.SplitFrontmatter(text)
	m.setSource(source)
	if m.apiActions != nil {
		m.apiPrefix = len(prefix)
		if len(m.doc.Source()) != len(source) {
			m.apiOriginalOffsets = previewAPIRequestOffsets(m.doc, source)
		}
	}
	m.anchors = make(map[string]int)
	m.exportHeadingIDs = nil
	if trackLines {
		if m.standalone == htmlInApp {
			m.lineStarts = previewLineStarts(m.doc.Source(), false)
			m.lineOffset = strings.Count(prefix, "\n")
		} else {
			m.lineStarts = previewLineStarts(m.doc.Source(), strings.ContainsRune(prefix, '\n'))
		}
	}
}

func (m *previewMarkup) renderedTitle(fallback string) string {
	if m.title != "" {
		return m.title
	}
	return fallback
}

// previewMarkup renders parsed Markdown for previews and standalone exports.
type previewMarkup struct {
	doc                   *parser.Document
	highlights            []markdownhighlight.Marker
	out                   strings.Builder
	anchors               map[string]int
	exportHeadingIDs      map[int]string
	title                 string
	resources             *previewResources
	relative              string
	embedded              bool
	embedParent           *previewMarkup
	embedTarget           wikiEmbedTarget
	noteSource            string
	inLink                bool
	charts                bool
	figures               *figureRender
	lineStarts            []int
	lineOffset            int
	trackScrollLines      bool
	scrollLines           []int
	standalone            standaloneHTMLMode
	preserveSoftBreaks    bool
	codeTheme             *editor.Theme
	codeCopies            *previewCodeCopies
	liveQueries           bool
	queryIndex            *vaultindex.Index
	wikiFigures           []deferredWikiFigure
	snippets              *previewSnippetLibrary
	liveAPIFences         bool
	apiActions            *previewAPIActions
	apiPrefix             int
	apiOriginalOffsets    map[int]int
	calloutStyles         []callout.Style
	calloutHeaders        map[int]callout.Header
	theoremCounts         map[string]int
	footnotes             []previewFootnote
	footnoteNumbers       map[int]int
	footnoteEmbedNumber   int
	details               map[int]previewDetailsBoundary
	quoteDepth            int
	fenceHighlights       *previewFencePass
	splitHighlightedFence bool
	highlightedFence      *previewHighlightedFence
}

func previewLineStarts(source string, strippedFrontmatter bool) []int {
	start := 0
	if strippedFrontmatter {
		// The frozen renderer starts line numbering after leading newlines in the body.
		start = len(source) - len(strings.TrimLeft(source, "\r\n\v\f\u0085\u2028\u2029"))
	}
	starts := []int{start}
	for i := start; i < len(source); i++ {
		if source[i] == '\n' || source[i] == '\r' && (i+1 == len(source) || source[i+1] != '\n') {
			starts = append(starts, i+1)
		}
	}
	return starts
}

func (m *previewMarkup) lineAttribute(block *parser.Block) string {
	return m.lineAttributeAt(block.Start)
}

func (m *previewMarkup) liveLineAttribute(block *parser.Block) string {
	if m.standalone != htmlInApp {
		return ""
	}
	return m.lineAttribute(block)
}

func (m *previewMarkup) lineAttributeAt(offset int) string {
	line := m.sourceLineAt(offset)
	if line == 0 {
		return ""
	}
	if m.trackScrollLines {
		m.scrollLines = append(m.scrollLines, line)
	}
	return ` data-source-line="` + strconv.Itoa(line) + `"`
}

func (m *previewMarkup) sourceLineAt(offset int) int {
	line := sort.Search(len(m.lineStarts), func(i int) bool { return m.lineStarts[i] > offset })
	if line == 0 {
		return 0
	}
	return line + m.lineOffset
}

func (m *previewMarkup) blocks(parent int) {
	if parent == 0 {
		m.highlights = markdownhighlight.Markers(m.doc)
	}
	m.blocksFrom(parent, parent+1)
	if parent == 0 {
		m.writeFootnoteSection()
	}
}

func (m *previewMarkup) blocksFrom(parent, first int) {
	var previous int
	skipUntil := 0
	for i := range m.doc.Children(parent) {
		if i < skipUntil {
			continue
		}
		prior := previous
		previous = i
		if i < first {
			continue
		}
		if m.multiColumnMarkerOf(m.doc.Block(i)) == multiColumnStart {
			if nextIdx, ok := m.writeMultiColumnRegion(parent, i); ok {
				skipUntil = nextIdx
				continue
			}
		}
		m.writeBlock(parent, i, prior)
	}
}

func (m *previewMarkup) writeBlock(parent, i, prior int) {
	block := m.doc.Block(i)
	switch block.Kind {
	case parser.Paragraph:
		if prior > 0 && wikiHasDetachedMarker(m.doc.Block(prior)) {
			if marker := readWikiBlockMarker(m.doc, i); marker.id != "" && marker.inline < 0 {
				return
			}
		}
		if parent > 0 {
			item := m.doc.Block(parent)
			if item.Kind == parser.Item && m.doc.Block(item.Parent).Tight {
				m.inlineBlock("", i)
				return
			}
		}
		m.inlineBlock("p", i)
	case parser.Heading:
		m.heading(i, block)
	case parser.ThematicBreak:
		fmt.Fprintf(&m.out, "<hr%s>", m.lineAttribute(block))
	case parser.CodeBlock:
		source := m.doc.Lines(i)
		anchor := m.lineAttribute(block)
		if m.liveQueries && wysiwyg.IsQueryFence(block) {
			m.writeQueryBlock(strings.TrimSuffix(source, "\n"), anchor)
			return
		}
		if block.Fenced && !block.Open {
			lang := block.Language()
			if strings.EqualFold(lang, "tabs") && m.writeMinimalTabsBlock(source, anchor) {
				return
			}
			if (strings.EqualFold(lang, "functionplot") || strings.EqualFold(lang, "plot")) && m.writeFunctionPlotBlock(source, anchor) {
				return
			}
		}
		if (m.liveAPIFences || m.embedded) && m.writeLiveAPIFence(i, prior, source, anchor) {
			return
		}
		if m.charts && block.Fenced && !block.Open {
			if background, ok := mermaid.Background(block.Info()); ok {
				fmt.Fprintf(&m.out, mermaidBlockStart+`%s"%s>`, html.EscapeString(background), anchor)
				if m.standalone != htmlInApp {
					m.out.WriteString(html.EscapeString(strings.TrimSuffix(source, "\n")))
				} else {
					fmt.Fprintf(&m.out, "<code>%s</code>", html.EscapeString(source))
				}
				m.out.WriteString("</pre>")
				return
			}
			if mode := wysiwyg.VegaMode(block.Info()); mode != "" {
				prepared := m.preparedVega(source, mode)
				var scoped string
				if m.resources != nil && m.resources.chartAssets != nil && strings.Contains(prepared, localAssetOrigin+"/") {
					scoped = " data-vega-scoped-values"
				}
				fmt.Fprintf(&m.out, `<div class="%s"%s%s`+vegaBlockMarker+`<code class="vega-source">%s</code></div>`,
					mode, anchor, scoped, html.EscapeString(prepared))
				return
			}
		}
		if block.Fenced && !block.Open {
			m.writeFencedCode(block.Language(), anchor, source, m.doc.LineCount(i))
			return
		}
		fmt.Fprintf(&m.out, "<pre%s><code>%s</code></pre>", anchor, html.EscapeString(source))
	case parser.MathBlock:
		anchor := m.liveLineAttribute(block)
		if block.Open {
			source := m.doc.Source()[block.Start:block.End]
			fmt.Fprintf(&m.out, `<div class="raw-markup"%s>%s</div>`, anchor, html.EscapeString(source))
		} else {
			tex := strings.TrimSuffix(m.doc.Lines(i), "\n")
			fmt.Fprintf(&m.out, `<div class="math-display"%s>%s</div>`, anchor, html.EscapeString(tex))
		}
	case parser.HTMLBlock:
		if m.writeDetailsBoundary(block.Start) {
			return
		}
		if !m.writeNoteHTMLBlock(i, block) {
			fmt.Fprintf(&m.out, `<div class="raw-markup"%s>%s</div>`, m.liveLineAttribute(block), html.EscapeString(m.doc.Lines(i)))
		}
	case parser.Quote:
		m.writeQuote(i, block)
	case parser.List:
		m.list(i, block)
	case parser.Item:
		if block.Task == parser.Unchecked || block.Task == parser.Checked {
			fmt.Fprintf(&m.out, "<li%s>", m.liveLineAttribute(block))
		} else {
			fmt.Fprintf(&m.out, "<li%s>", m.lineAttribute(block))
		}
		switch block.Task {
		case parser.Unchecked:
			m.out.WriteString(`<input type="checkbox" disabled aria-label="Incomplete"> `)
		case parser.Checked:
			m.out.WriteString(`<input type="checkbox" checked disabled aria-label="Complete"> `)
		}
		m.blocks(i)
		m.out.WriteString("</li>")
	case parser.Table:
		m.table(i, block.Align)
	case parser.FootnoteDefinition:
		// Excerpts of the exported note link to the original definition.
		if !m.numberedFootnotes() && (!m.embedded || m.relative != m.standaloneRoot().relative) {
			fmt.Fprintf(&m.out, `<aside class="footnote" id="%s">`, html.EscapeString(footnoteID(block.Label())))
			m.blocks(i)
			m.out.WriteString("</aside>")
		}
	}
}

func (m *previewMarkup) heading(i int, block *parser.Block) {
	in := m.doc.Inlines(i)
	plain := strings.TrimSpace(parser.PlainText(in))
	if m.title == "" && block.Parent == 0 && (m.standalone == htmlInApp || block.Level == 1) {
		m.title = plain
	}
	slug := markdown.Slug(plain)
	tag := fmt.Sprintf("h%d", block.Level)
	contentsAnchor := ""
	if block.Parent == 0 {
		line, _, _ := strings.Cut(m.doc.Source()[block.Start:], "\n")
		marks := len(line) - len(strings.TrimLeft(line, "#"))
		if marks == block.Level {
			contentsAnchor = workspace.HeadingAnchor(line[marks:])
		}
	}
	m.out.WriteByte('<')
	m.out.WriteString(tag)
	if slug != "" && !m.embedded {
		var id string
		if m.standalone != htmlInApp || m.printsPDF() {
			id = m.standaloneHeadingID(i)
		} else {
			id = reservePreviewHeadingID(m.anchors, slug)
		}
		fmt.Fprintf(&m.out, ` id="%s"%s`, html.EscapeString(id), m.lineAttribute(block))
		if contentsAnchor != "" && contentsAnchor != id {
			fmt.Fprintf(&m.out, ` data-contents-anchor="%s"`, html.EscapeString(contentsAnchor))
		}
	} else {
		m.out.WriteString(m.lineAttribute(block))
	}
	if block.Parent == 0 && !m.embedded && m.standalone == htmlInApp && m.resources != nil && m.resources.index != nil {
		fmt.Fprintf(&m.out, ` data-wiki-heading="%s"`, html.EscapeString(strings.ToLower(plain)))
	}
	m.out.WriteByte('>')
	m.inlines(in, 0, len(in))
	fmt.Fprintf(&m.out, "</%s>", tag)
}

func (m *previewMarkup) list(i int, block *parser.Block) {
	anchor := m.lineAttribute(block) + m.wikiDetachedAnchorAttribute(block)
	if block.Ordered {
		fmt.Fprintf(&m.out, `<ol start="%d"%s>`, block.Number, anchor)
		m.blocks(i)
		m.out.WriteString("</ol>")
		return
	}
	contents := i > 1 && block.Parent == 0 && m.doc.Block(i-1).Kind == parser.Heading &&
		strings.EqualFold(parser.PlainText(m.doc.Inlines(i-1)), "Table of Contents")
	if contents {
		fmt.Fprintf(&m.out, `<ul class="document-contents"%s>`, anchor)
	} else {
		fmt.Fprintf(&m.out, "<ul%s>", anchor)
	}
	m.blocks(i)
	m.out.WriteString("</ul>")
}

func (m *previewMarkup) table(i int, align []parser.Align) {
	block := m.doc.Block(i)
	fmt.Fprintf(&m.out, `<div class="table-scroll"><table%s>`, m.lineAttribute(block)+m.wikiDetachedAnchorAttribute(block))
	for row := range m.doc.Children(i) {
		fmt.Fprintf(&m.out, "<tr%s>", m.liveLineAttribute(m.doc.Block(row)))
		tag := "td"
		if m.doc.Block(row).Header {
			tag = "th"
		}
		col := 0
		for cell := range m.doc.Children(row) {
			fmt.Fprintf(&m.out, "<%s", tag)
			if col < len(align) {
				switch align[col] {
				case parser.AlignCenter:
					m.out.WriteString(` class="center"`)
				case parser.AlignRight:
					m.out.WriteString(` class="right"`)
				}
			}
			m.out.WriteByte('>')
			m.inlineBlock("", cell)
			fmt.Fprintf(&m.out, "</%s>", tag)
			col++
		}
		m.out.WriteString("</tr>")
	}
	m.out.WriteString("</table></div>")
}

func (m *previewMarkup) inlineBlock(tag string, i int) {
	in := m.doc.Inlines(i)
	var blockAnchor string
	if marker := readWikiBlockMarker(m.doc, i); marker.id != "" && marker.inline >= 0 {
		in = marker.trimInline(m.doc.Source(), in)
		if !m.embedded {
			blockAnchor = marker.anchorAttribute()
		}
	}
	if tag == "" {
		if blockAnchor != "" {
			m.out.WriteString("<span" + blockAnchor + "></span>")
		}
		m.inlines(in, 0, len(in))
		return
	}
	block := m.doc.Block(i)
	m.inlineBlockContent(tag, in, m.lineAttribute(block)+blockAnchor, block.Parent == 0)
}

func (m *previewMarkup) inlineBlockContent(tag string, in []parser.Inline, anchor string, topLevel bool) {
	if tag == "p" && len(in) == 1 && in[0].Kind == parser.Text && strings.TrimSpace(in[0].Text) == "[pagebreak]" {
		if m.standalone != htmlInApp {
			m.out.WriteString(`<hr class="page-break">`)
		} else {
			fmt.Fprintf(&m.out, `<div class="page-break" role="separator" aria-label="Page break"%s></div>`, anchor)
		}
		return
	}
	if tag == "p" {
		if !m.embedded && m.writeSnippetEmbed(in, anchor) {
			return
		}
		if m.resources != nil && (m.standalone != htmlInApp || topLevel && !m.embedded) && m.embedParagraph(in, anchor) {
			return
		}
	}
	if tag == "p" && m.figures != nil && m.figureParagraph(in, anchor, topLevel) {
		return
	}
	fmt.Fprintf(&m.out, "<%s%s>", tag, anchor)
	m.inlines(in, 0, len(in))
	fmt.Fprintf(&m.out, "</%s>", tag)
}

func (m *previewMarkup) inlineGroup(tag string, in []parser.Inline, start, end int) {
	fmt.Fprintf(&m.out, "<%s>", tag)
	m.inlines(in, start, end)
	fmt.Fprintf(&m.out, "</%s>", tag)
}

func (m *previewMarkup) inlines(in []parser.Inline, start, end int) {
	var raw previewInlineHTML
	for i := start; i < end; i = in[i].Next {
		n := in[i]
		if n.Kind == parser.HTML {
			if raw.hidden == "" {
				if last, ok := m.writeInlineForeignHTML(in, i, end); ok {
					i = last
					continue
				}
			}
			raw.write(m, m.noteHTMLPolicy().InlineTag(n.Text))
			continue
		}
		if raw.hidden != "" {
			continue
		}
		switch n.Kind {
		case parser.Text:
			m.highlightProse(n)
		case parser.SoftBreak:
			if m.preserveSoftBreaks || m.quoteDepth > 0 && callout.ExplicitQuoteBreak(m.rawInline(n), m.quoteDepth) {
				m.out.WriteString("<br>")
			} else {
				m.out.WriteByte('\n')
			}
		case parser.LineBreak:
			m.out.WriteString("<br>")
		case parser.Code:
			if m.liveQueries && m.queryIndex != nil && (strings.HasPrefix(n.Text, "$=") || strings.HasPrefix(n.Text, "= ")) {
				if evaluated, ok := m.queryIndex.EvalInlineDataview(n.Text, m.relative); ok {
					fmt.Fprintf(&m.out, `<span class="dataview-inline">%s</span>`, html.EscapeString(evaluated))
					break
				}
			}
			fmt.Fprintf(&m.out, "<code>%s</code>", html.EscapeString(n.Text))
		case parser.Math:
			class := "math-inline"
			if n.Display {
				class = "math-display"
			}
			fmt.Fprintf(&m.out, `<span class="%s">%s</span>`, class, html.EscapeString(n.Text))
		case parser.Emphasis:
			m.inlineGroup("em", in, i+1, n.Next)
		case parser.Strong:
			m.inlineGroup("strong", in, i+1, n.Next)
		case parser.Strikethrough:
			m.inlineGroup("del", in, i+1, n.Next)
		case parser.Link:
			m.link(n, in, i+1)
		case parser.Image:
			alt := parser.PlainText(in[i+1 : n.Next])
			if src := m.markdownImageSource(n.Dest); src != "" {
				size := parsePreviewImageSize(alt)
				if size.width > 0 {
					alt = n.Dest
				}
				if transform, _, ok := wysiwyg.ReadInlineImageTransform(m.doc.Source(), n.End); ok &&
					n.End > 0 && m.doc.Source()[n.End-1] == ')' {
					m.writeTransformedInlineImage(src, alt, n.Title, transform, size)
				} else {
					m.writeSizedImage(src, alt, n.Title, size)
				}
			} else if m.figures != nil && m.figures.pdf {
				m.writeImage("data:,", alt, n.Title, 0)
			} else if alt != "" {
				fmt.Fprintf(&m.out, `<span class="image-description" role="img" aria-label="%s">%s</span>`, html.EscapeString(alt), html.EscapeString(alt))
			}
		case parser.FootnoteRef:
			m.writeNamedFootnote(n.Text)
		case parser.InlineFootnote:
			m.writeInlineFootnote(in, i+1, n.Next)
		}
	}
	for len(raw.open) > 0 {
		raw.pop(m)
	}
}

func (m *previewMarkup) previewLinkDestination(target string) (dest string, external bool) {
	dest = previewExternalURL(target)
	external = dest != ""
	if m.printsPDF() && !external {
		return m.pdfMarkdownDestination(target), false
	}
	if strings.HasPrefix(target, "#") && m.standalone == htmlInApp {
		dest = target
		if m.embedParent != nil {
			if fragment, err := url.Parse(target); err == nil {
				dest = m.noteDestination(m.relative, previewWikiNavigationAnchor("#"+fragment.Fragment), false)
			}
		}
	} else if dest == "" && m.standalone != htmlInApp {
		dest = m.standaloneMarkdownDestination(target)
	} else if dest == "" && m.resources != nil {
		dest = m.previewLocalLinkDestination(target)
	}
	return dest, external
}

func (m *previewMarkup) previewLocalLinkDestination(target string) string {
	origin := previewResourceOrigin{vault: m.resources.vault, index: m.resources.index, note: m.relative}
	relative, fragment, ok := origin.resolveLocalLink(target)
	if !ok {
		return ""
	}
	if workspace.IsMarkdownPath(relative) && origin.index != nil {
		return m.noteDestination(relative, markdown.Slug(fragment), false)
	}
	return previewFileDestination(relative, fragment)
}

func (m *previewMarkup) link(n parser.Inline, in []parser.Inline, start int) {
	dest, external := m.previewLinkDestination(n.Dest)
	if dest == "" || m.inLink {
		m.inlines(in, start, n.Next)
		return
	}
	fmt.Fprintf(&m.out, `<a href="%s"`, html.EscapeString(dest))
	if external && m.standalone == htmlPageSetup {
		m.out.WriteString(` target="_blank" rel="noopener noreferrer"`)
	}
	if n.Title != "" {
		fmt.Fprintf(&m.out, ` title="%s"`, html.EscapeString(n.Title))
	}
	m.out.WriteByte('>')
	wasInLink := m.inLink
	m.inLink = true
	m.inlines(in, start, n.Next)
	m.inLink = wasInLink
	m.out.WriteString("</a>")
}

const noteHTMLResourcePolicy = "; img-src data: https: http:; media-src data: https: http:; frame-src https: http:"

const previewContentPolicy = "default-src 'none'; script-src '" + mermaidScriptHash + "' " + vegaScriptHashes +
	"; connect-src https: http: data:" + noteHTMLResourcePolicy + "; font-src data:; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'"

// EV-UI-014 and EV-UI-063 record the markup styles and document theme variables.
var previewStyles = `
  :root { color-scheme: light dark; }
  body { margin: 0; color: CanvasText; background: Canvas; font: 15px/var(--preview-line-height, 1.5) system-ui, sans-serif; overflow-wrap: anywhere; }
  main { margin: 0 auto; max-width: 800px; padding: 24px; }
  h1, h2, h3, h4, h5, h6 { line-height: 1.3; letter-spacing: -0.015em; }
  h1, h2, h3 { text-wrap: balance; }
  h1 { font-size: 2em; } h2 { font-size: 1.5em; } h3 { font-size: 1.25em; }
  h4 { font-size: 1.1em; } h5 { font-size: 1em; } h6 { font-size: 0.9em; }
  a { text-decoration-thickness: 1px; text-underline-offset: 3px; }
  code { font: 0.9em ui-monospace, monospace; padding: 2px 6px; border-radius: 4px; background: rgba(127,127,127,.14); }
  pre { overflow-x: auto; padding: 16px; border-radius: 8px; background: rgba(127,127,127,.14); }
  pre code { background: transparent; padding: 0; }
  blockquote { margin-inline: 0; border-inline-start: 3px solid rgba(127,127,127,.4); padding-inline-start: 1em; }
  mark.cw-highlight {
    background: rgba(255,214,92,.32); color: inherit; border-radius: 2px;
    padding: 0 1px; -webkit-box-decoration-break: clone; box-decoration-break: clone;
  }
  .table-scroll { overflow-x: auto; }
  table { border-collapse: collapse; font-variant-numeric: tabular-nums; }
  th, td { padding: 8px 12px; text-align: left; border: 1px solid rgba(127,127,127,.35); overflow-wrap: break-word; }
  th.center, td.center { text-align: center; }
  th.right, td.right { text-align: right; white-space: nowrap; }
  .raw-markup { white-space: pre-wrap; }
  .image-description { font-style: italic; }
  figure.md-figure { margin: 1.2em 0; padding: 0; text-align: center; break-inside: avoid; }
  figure.md-figure img { max-width: 100%; border-radius: 6px; }
  figure.md-figure > figcaption { margin-top: .5em; font-size: .88em; line-height: 1.4; opacity: .75; }
  figure.md-figure .figure-label { font-weight: 600; opacity: .9; }
  img { display: inline-block; max-width: 100%; height: auto; }
  .note-embed { display: block; padding-inline-start: 1em; border-inline-start: 3px solid rgba(127,127,127,.4); }
  .math-display > .katex-display { overflow-x: auto; overflow-y: hidden; }
  .math-display > .katex-display > .katex { min-width: 100%; width: max-content; }
  .footnote { font-size: 0.9em; }
  .document-contents, .document-contents ul { padding-inline-start: 24px; }
  .document-contents li, .document-contents ul { margin-block: 16px 0; }
  .query-list { padding-inline-start: 24px; }
  .query-table { width: 100%; table-layout: auto; font-variant-numeric: tabular-nums; }
  .query-table th, .query-table td { padding: 6px 10px; }
  .query-table td:not(:first-child), .query-table th:not(:first-child) { white-space: nowrap; }
  .query-empty, .query-error { font-size: .9em; }
  .query-empty { opacity: .65; }
  .query-error { color: #e05252; }
  .page-break { margin: 1.5em 0; border-top: 1px dashed rgba(127,127,127,.4); }
` + previewMermaidCSS + previewVegaCSS + previewAPICSS + previewSnippetCSS + previewCalloutCSS + previewMinimalTabsCSS + previewMultiColumnCSS + previewFunctionPlotCSS + previewFloatingTOCCSS + previewWikiPDFEmbedCSS + previewWikiMediaCSS + previewMissingWikiNoteCSS + sourceFilePreviewCSS + delimitedPreviewCSS + previewScrollCSS +
	documentPreviewPalettes + documentThemeElements + documentPreviewLayout + documentPreviewEmphasis + previewCodeCSS + renderedCodeCSS

var previewPage = previewHTMLShell("Markdown Preview", "", workspacePreviewContentPolicy(), "", 0, "", "")

func workspacePreviewContentPolicy() string {
	policy := strings.Replace(previewStaticScriptPolicy(previewContentPolicy), "img-src data:", "img-src data: "+previewImageScheme+":", 1)
	policy = strings.Replace(policy, "frame-src https: http:", "frame-src https: http: "+previewPDFEmbedOrigin, 1)
	return previewFontAssetPolicy(localAssetConnectPolicy(previewMediaContentPolicy(policy)))
}

//go:embed preview_blocks.js
var previewBlocksScript string

const previewInlineNoteEmbedJS = `
  function hydrateInlineNoteEmbeds(root, html) {
    if (html !== undefined && !html.includes("` + inlineNoteEmbedMarker + `")) return;
    for (const template of root.querySelectorAll("template[` + inlineNoteEmbedMarker + `]")) {
      // Inert parsing keeps the host paragraph, list and table structure intact.
      hydrateInlineNoteEmbeds(template.content);
      template.replaceWith(template.content);
    }
  }
`

// MyGo installs the preload before the pinned renderers are requested.
var workspacePreviewScript = `(() => {
  function renderMath(scopes) {
    window.renderWorkspacePreviewMath?.(scopes);
  }
` + previewMermaidJS + previewVegaJS + previewScrollJS + previewAPIScript + previewSnippetScript + previewCodeScript + previewSVGTransformJS +
	previewBlocksScript + previewInlineNoteEmbedJS + previewMinimalTabsJS + previewFloatingTOCJS + previewMediaPreload() + `
  let revision = 0;
  let documentID = 0;
  let sourceVersion = 0;
  let detachedState = null;
  let pendingMath = null;
  let pendingSourceScroll = null;
  let previewResyncPending = false;
  function findPreviewAnchor(id) {
    const direct = document.getElementById(id);
    const prefix = "` + wikiHeadingAnchorPrefix + `";
    if (direct || !id.startsWith(prefix)) return direct;
    const path = id.slice(prefix.length).split("#");
    const ancestors = [];
    for (const heading of document.querySelectorAll("main :is(h1,h2,h3,h4,h5,h6)[data-wiki-heading]")) {
      const level = Number(heading.localName.slice(1)) - 1;
      ancestors.length = level + 1;
      ancestors[level] = heading.dataset.wikiHeading;
      const last = path.length - 1;
      if (ancestors[level] !== path[last]) continue;
      let part = last - 1;
      for (let depth = level - 1; depth >= 0 && part >= 0; depth--) {
        if (ancestors[depth] === path[part]) part--;
      }
      if (part < 0) return heading;
    }
    return null;
  }
  function revealPreview(frame) {
    if (frame.anchor || frame.revealLine > 0) releasePreviewSourceScroll();
    if (frame.anchor) findPreviewAnchor(frame.anchor)?.scrollIntoView();
    if (frame.revealLine > 0) revealPreviewSourceLine(frame.revealLine);
  }

  window.addEventListener("` + previewMathReadyEvent + `", () => {
    const preview = document.querySelector("main");
    const pending = pendingMath;
    pendingMath = null;
    if (!preview || detachedState !== null) return;
    const samePosition = pending?.scrollY === window.scrollY;
    renderMath(preview);
    invalidatePreviewScrollAnchors();
    if (samePosition) revealPreview(pending.frame);
  }, { once: true });

  window.mygo.on("` + previewDetachEvent + `", detached => {
    const preview = document.querySelector("main");
    if (!preview || detached.document !== documentID || detached.revision < revision) return;
    if (detachedState !== null) {
      if (!detached.remember) detachedState = {};
      return;
    }
    detachedState = detached.remember
      ? { y: window.scrollY, sourceVersion, position: rememberPreviewReadingPosition(preview) }
      : {};
    hideSnippetPreview();
    syncBufferedPreviewMedia(preview, false);
    clearPreviewBody(preview);
    pendingMath = null;
    pendingSourceScroll = null;
    invalidatePreviewScrollAnchors();
    resetPreviewScroll();
  });

  window.mygo.on("` + previewScrollEvent + `", target => {
    if (detachedState !== null && target.document === documentID && target.revision <= revision) return;
    if (target.document === documentID && target.revision === revision) {
      scrollPreview(target, true);
    } else if (target.revision > revision &&
               (!pendingSourceScroll || target.revision >= pendingSourceScroll.revision)) {
      pendingSourceScroll = target;
    }
  });
  window.mygo.on("` + previewChangeEvent + `", frame => {
    const preview = document.querySelector("main");
    if (!preview || frame.revision <= revision) return;
    const sameDocument = frame.document === documentID;
    const sameTheme = frame.theme === document.documentElement.dataset.previewTheme;
    const resume = sameDocument ? detachedState : null;
    const scrollY = sameDocument ? (resume?.y ?? window.scrollY) : 0;
    const stylesheet = document.getElementById("custom-stylesheet");
    const css = frame.customCSS || "";
    const sameStylesheet = stylesheet.textContent === css;
    let changed;
    if (frame.patch) {
      if (!previewResyncPending && detachedState === null && sameDocument && sameTheme && sameStylesheet &&
          frame.patch.baseRevision === revision) {
        changed = applyPreviewBodyPatch(preview, frame.patch, frame.revision);
      }
      if (!changed) {
        if (!previewResyncPending) {
          previewResyncPending = true;
          window.location.assign("` + previewResyncScheme + `" + frame.document);
        }
        return;
      }
    }
    detachedState = null;
    previewResyncPending = false;
    if (!sameDocument) resetPreviewScroll();
    if (!sameTheme || frame.themeFonts) {
      document.documentElement.dataset.previewTheme = frame.theme;
      document.getElementById("preview-theme-fonts").textContent = frame.themeFonts || "";
    }
    if (!sameStylesheet) stylesheet.textContent = css;
    window.__cwMathMacros = frame.mathMacros || null;
    if (Array.isArray(frame.cssClasses) && frame.cssClasses.length > 0) preview.className = frame.cssClasses.join(" ");
    else preview.removeAttribute("class");
    preview.toggleAttribute("data-color-emphasis", frame.colorEmphasis === true);
    preview.setAttribute("data-live-preview", "");
    setPreviewScrollPadding(frame.scrollPastEnd);
    if (frame.lineSpacing > 0) document.documentElement.style.setProperty("--preview-line-height", String(frame.lineSpacing));
    else document.documentElement.style.removeProperty("--preview-line-height");
    hideSnippetPreview();
    if (!frame.patch) {
      const html = frame.html || "";
      const code = sameDocument ? rememberPreviewCode(preview, html) : null;
      changed = replacePreviewBody(preview, html, sameDocument && sameTheme && sameStylesheet);
      restorePreviewCode(preview, code);
      if (resume?.position && resume.sourceVersion === frame.sourceVersion) {
        restorePreviewReadingPosition(preview, resume.position);
      }
    }
    syncBufferedPreviewMedia(preview, sameDocument);
    if ((frame.patch?.html || frame.html || "").includes("` + previewSVGTransformMarker + `")) {
      renderPreviewSVGTransforms(preview);
    }
    invalidatePreviewScrollAnchors();
    renderMath(changed);
    renderDiagrams(changed);
    renderVegaCharts(changed, { prioritizeViewport: true });
    updateFloatingTOC(preview);
    document.title = frame.title;
    preview.setAttribute("aria-label", frame.label || "Markdown Preview");
    movePreviewScroll(scrollY);
    revealPreview(frame);
    pendingMath = frame.math && !window.renderWorkspacePreviewMath
      ? {frame: {anchor: frame.anchor, revealLine: frame.revealLine}, scrollY: window.scrollY}
      : null;
    revision = frame.revision;
    documentID = frame.document;
    sourceVersion = frame.sourceVersion;
    if (pendingSourceScroll && pendingSourceScroll.revision <= revision) {
      const target = pendingSourceScroll;
      pendingSourceScroll = null;
      if (target.document === documentID && target.revision === revision) scrollPreview(target, true);
    }
    trackPreviewScrollLayout(preview);
  });
  document.addEventListener("click", event => {
    const link = event.target.closest?.("a[href]");
    const fragment = link?.getAttribute("href");
    if (!fragment?.startsWith("#")) return;
    event.preventDefault();
    releasePreviewSourceScroll();
    try {
      const id = decodeURIComponent(fragment.slice(1));
      if (id) {
        const inContents = link.closest(".document-contents");
        const match = inContents && Array.from(document.querySelectorAll("[data-contents-anchor]")).find(node => node.dataset.contentsAnchor === id);
        (match || findPreviewAnchor(id))?.scrollIntoView();
      }
      else window.scrollTo(0, 0);
    } catch {
      // A malformed fragment leaves the current viewport in place.
    }
  });
})();`
