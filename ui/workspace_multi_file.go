package ui

import (
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const multiFileMarkdownOnly = "Multi-file View opens Markdown files only."

const multiFileShortcutHint = "⌘⌥1 Columns · ⌘⌥2 Rows · ⌘⌥3 Grid\n⌘⌥4 Source / Rendered · ⌘⌥5 Edit / Done"

var multiFileShortcutModifiers = mygoui.Cmd | mygoui.Alt

type workspaceMultiFile struct {
	active, rendered bool
	editing          *workspaceTab
	focusReader      bool
	layout           workspaceMultiLayout
}

var multiFileArrangements = [...]struct {
	arrangement multiFileArrangement
	title       string
	key         mygoui.Key
}{
	{multiFileColumns, "Columns", mygoui.Key1},
	{multiFileRows, "Rows", mygoui.Key2},
	{multiFileGrid, "Grid", mygoui.Key3},
}

func multiFileTabEligible(tab *workspaceTab) bool {
	return tab != nil && tab.draft != nil && !tab.inspection && tab.drawing == nil &&
		(tab.document.Path == "" || workspace.IsMarkdownPath(tab.document.Path))
}

func multiFileTabCandidate(tab *workspaceTab) bool {
	return multiFileTabEligible(tab) || tab != nil && tab.deferred && workspace.IsMarkdownPath(tab.document.Path)
}

func (app *workspaceWindow) canToggleMultiFile() bool {
	return !app.modalOpen && (app.multiFile.active || app.vault != nil || slices.ContainsFunc(app.tabs, multiFileTabCandidate))
}

func (app *workspaceWindow) permitsActiveDocument() bool {
	return !app.multiFile.active || multiFileTabEligible(app.workspaceTab)
}

func (app *workspaceWindow) toggleMultiFile() {
	if !app.canToggleMultiFile() {
		return
	}
	var problem string
	if app.multiFile.active {
		app.stopMultiFileRenderedEdit()
		app.multiFile.active = false
	} else {
		app.wys.flush(app)
		app.multiFile.active = true
		app.focusMode = false
		problem = app.loadMultiFileTabs()
		if !multiFileTabEligible(app.workspaceTab) {
			if index := slices.IndexFunc(app.tabs, multiFileTabEligible); index >= 0 {
				app.activateTab(app.tabs[index])
			}
		}
	}
	app.problem = problem
	app.modeChanged()
	app.multiFile.focusReader = app.multiFile.active && app.multiFile.rendered
	if app.multiFile.focusReader {
		app.focusSource = false
	}
}

func (app *workspaceWindow) loadMultiFileTabs() string {
	var problem string
	if app.multiFile.active {
		for _, tab := range app.tabs {
			if tab.deferred && multiFileTabCandidate(tab) && !app.loadDeferredTab(tab) && problem == "" {
				problem = app.problem
			}
		}
	}
	return problem
}

func (app *workspaceWindow) setMultiFileRendered(rendered bool) {
	if app.modalOpen || !app.multiFile.active || app.multiFile.rendered == rendered {
		return
	}
	app.stopMultiFileRenderedEdit()
	app.multiFile.rendered = rendered
	app.focusSource = !rendered
	app.multiFile.focusReader = rendered
	app.problem = ""
}

func (app *workspaceWindow) toggleMultiFileRendered() {
	app.setMultiFileRendered(!app.multiFile.rendered)
}

func (app *workspaceWindow) selectMultiFileTile(tab *workspaceTab) {
	if app.modalOpen || !app.multiFile.active || app.workspaceTab == tab {
		return
	}
	problem := app.problem
	app.activateTab(tab)
	app.problem = problem
	// Pointer and keyboard events already have a concrete target.
	app.focusSource = false
}

func (app *workspaceWindow) editMultiFileRendered(tab *workspaceTab) {
	if app.modalOpen || !app.multiFile.active || !app.multiFile.rendered || !multiFileTabEligible(tab) {
		return
	}
	app.selectMultiFileTile(tab)
	app.wys.openSession(app)
	if app.wys.session.Document == nil {
		app.problem = "This Markdown uses features that require Source mode."
		return
	}
	app.multiFile.editing = tab
	app.wys.focus = true
	app.focusSource = false
	app.problem = ""
}

func (app *workspaceWindow) stopMultiFileRenderedEdit() {
	if app.multiFile.editing != nil {
		app.wys.flush(app)
		app.wys.closeFind()
		app.wys.closeBlockControls()
		app.wys.closeTableControls()
		app.multiFile.editing = nil
	}
}

func (app *workspaceWindow) forgetMultiFileTab(tab *workspaceTab) {
	if app.multiFile.editing == tab {
		app.stopMultiFileRenderedEdit()
	}
	app.multiFile.layout.forgetTab(tab)
}

func (app *workspaceWindow) toggleMultiFileRenderedEdit() {
	if app.modalOpen || !app.multiFile.active || !app.multiFile.rendered {
		return
	}
	if app.multiFile.editing != nil {
		app.stopMultiFileRenderedEdit()
		app.multiFile.focusReader = true
		return
	}
	app.editMultiFileRendered(app.workspaceTab)
}

func (app *workspaceWindow) registerMultiFileShortcuts(c *mygoui.Context) {
	if !app.multiFile.active {
		return
	}
	for _, item := range multiFileArrangements {
		c.OnWindowShortcut(multiFileShortcutModifiers, item.key, func() {
			app.multiFile.layout.arrangement = item.arrangement
		})
	}
	c.OnWindowShortcut(multiFileShortcutModifiers, mygoui.Key4, app.toggleMultiFileRendered)
	c.OnWindowShortcut(multiFileShortcutModifiers, mygoui.Key5, app.toggleMultiFileRenderedEdit)
}

func (app *workspaceWindow) multiFileContextMenu(menu *mygoui.Menu) {
	for _, item := range multiFileArrangements {
		if menu.Item(item.title).Radio(item.arrangement == app.multiFile.layout.arrangement).
			Shortcut(multiFileShortcutModifiers, item.key).Chosen() {
			app.multiFile.layout.arrangement = item.arrangement
		}
	}
	menu.Separator()
	mode := "Show Rendered"
	if app.multiFile.rendered {
		mode = "Show Source"
	}
	if menu.Item(mode).Shortcut(multiFileShortcutModifiers, mygoui.Key4).Chosen() {
		app.toggleMultiFileRendered()
	}
	edit := "Edit Current Rendered File"
	if app.multiFile.editing != nil {
		edit = "Finish Editing Rendered File"
	}
	if menu.Item(edit).Disabled(!app.multiFile.rendered || !multiFileTabEligible(app.workspaceTab)).
		Shortcut(multiFileShortcutModifiers, mygoui.Key5).Chosen() {
		app.toggleMultiFileRenderedEdit()
	}
}

func (app *workspaceWindow) drawMultiFileWorkspace(c *mygoui.Context) {
	var tiles []*workspaceTab
	for _, tab := range app.tabs {
		if multiFileTabEligible(tab) {
			tiles = append(tiles, tab)
		}
	}
	mygoui.Column(c.Key("multi-file workspace")).Role(mygoui.RoleGroup).Label("Multi-file workspace").
		Grow(1).MinWidth(0).MinHeight(0).Padding(0, 8, 4).AlignItems(mygoui.Stretch).Children(func() {
		if len(tiles) == 0 {
			mygoui.Text(c, "Open Markdown files to view them together.").FontSize(13).Padding(14, 8)
		}
		var math *workspaceMathRender
		draw := func() {
			app.multiFile.layout.draw(c, tiles, func(c *mygoui.Context, tab *workspaceTab) {
				app.drawMultiFileTile(c, tab, math)
			})
		}
		if !app.multiFile.rendered || app.win == nil || len(tiles) == 0 {
			draw()
			return
		}
		// The reading grid owns one renderer. Switching to Source releases it.
		readers := mygoui.Column(c.Key("multi-file readers")).Fill().MinWidth(0).MinHeight(0)
		math = mygoui.Local(readers, "formula renderer", func() workspaceMathRender { return workspaceMathRender{} })
		readers.Children(draw)
	})
}

func (app *workspaceWindow) drawMultiFileTile(c *mygoui.Context, tab *workspaceTab, math *workspaceMathRender) {
	theme := c.Theme()
	edge := theme.Border
	if tab == app.workspaceTab {
		edge = theme.Accent.Alpha(0.7)
	}
	title := tab.title()
	mygoui.Column(c).Fill().MinHeight(0).MinWidth(0).Radius(7).Border(1, edge).Clip().
		Role(mygoui.RoleGroup).Label(title).Children(func() {
		switch {
		case !app.multiFile.rendered:
			app.drawSourceEditor(c, tab, "Source editor — "+title)
		case app.multiFile.editing == tab:
			app.drawMultiFileVisualEditor(c, math)
		default:
			app.drawMultiFileMarkdown(c, tab, math)
		}
	})
}

func (app *workspaceWindow) drawMultiFileVisualEditor(c *mygoui.Context, math *workspaceMathRender) {
	w := &app.wys
	w.openSession(app)
	if w.session.Document == nil {
		app.multiFile.editing = nil
		app.drawMultiFileMarkdown(c, app.workspaceTab, math)
		return
	}
	if w.find.open {
		w.drawFind(c, app)
	}
	if w.linkOpen {
		w.linkEditor(c, app)
	}
	w.editor(c, app, 16)
}

type multiFileMarkdownReader struct {
	nativeMarkdownReader
	scroll       mygoui.ScrollState
	draft        *editor.Buffer
	draftVersion uint64
	body         string
	lineSpacing  float64 // Frontmatter override, or zero to use settings.
}

func (app *workspaceWindow) drawMultiFileMarkdown(c *mygoui.Context, tab *workspaceTab, math *workspaceMathRender) {
	scroll := mygoui.Scroll(c.Key("multi-file Markdown")).Grow(1).MinWidth(0).MinHeight(0).
		Label("Rendered — "+tab.title()).Padding(12, 16).Focusable().IgnoreInput(app.modalOpen)
	if app.multiFile.focusReader && tab == app.workspaceTab {
		scroll.Focus()
		app.multiFile.focusReader = false
	}
	state := mygoui.Local(scroll, "multi-file Markdown reader", func() multiFileMarkdownReader { return multiFileMarkdownReader{} })
	origin := app.tabPreviewOrigin(tab)
	assets := origin
	assets.index = nil
	if state.options == nil || state.assets != assets {
		state.reset(app, tab, assets, app.withNativeMarkdownCallouts(withMarkdownCodeBadges(&markdown.Options{
			Extensions:           wysiwyg.Extensions | parser.ExtTaskStatusMarkers | nativeFootnoteExtensions,
			FootnotesByReference: true, WrapCode: true,
		})))
	}
	draft := tab.draft
	var snapshot editor.Snapshot
	if draft != nil {
		snapshot = draft.Snapshot()
	}
	version := snapshot.Version()
	if state.draft != draft || state.draftVersion != version {
		// Scroll frames reuse the flattened draft and frontmatter from the same revision.
		source := tab.textForSnapshot(snapshot)
		_, _, state.body = workspace.SplitFrontmatter(source)
		state.lineSpacing = previewLineSpacing(source, 0)
		state.draft, state.draftVersion = draft, version
	}
	state.scroll.ReuseLayout(len(state.body) >= longPreviewBytes && app.multiFile.editing == nil)
	scroll.TrackScroll(&state.scroll)
	theme := app.resolvePreviewTheme(tab.previewThemeID).withEditorFont(app.preferences.EditorFont)
	scroll.FontFeatures(theme.editorFont.features)
	if !c.Preferences().HighContrast {
		scroll.Background(mygoui.Hex(theme.BackgroundColor))
		spacing := state.lineSpacing
		if spacing == 0 {
			spacing = app.preferences.Export.spacing()
		}
		state.options.Theme = theme.markdownTheme(100, spacing)
		theme.colorPreviewEmphasis(c, state.options.Theme)
		state.options.Theme.CodeColors = nativeDocumentCodeTheme(theme.dark())
	} else {
		state.options.Theme = &markdown.Theme{}
		theme.editorFont.applyNative(state.options.Theme)
	}
	if math != nil {
		configureNativeReadingMath(c, scroll, app.win, state.options, math)
	}
	focused := mygoui.Local(scroll, "multi-file reader focused", func() bool { return false })
	if within := scroll.FocusWithin(); within != *focused {
		*focused = within
		if within {
			app.selectMultiFileTile(tab)
		}
	}
	scroll.ObserveInput(func(event mygoui.InputEvent) {
		if event.Kind == mygoui.InputPointerDown && event.Button == 0 {
			app.selectMultiFileTile(tab)
		}
	}).Children(func() {
		state.draw(c.Key(app.preferences.PreviewPreserveSoftBreaks), tab, state.body, origin).FillWidth()
	})
}

func (app *workspaceWindow) openMultiFileLink(tab *workspaceTab, destination string) {
	if app.modalOpen || !app.multiFile.active {
		return
	}
	if relative, page, ok := previewPDFNavigation(destination); ok {
		app.openVaultPDFAt(app.tabPreviewOrigin(tab).vault, relative, page)
		return
	}
	link, err := url.Parse(destination)
	if err != nil {
		return
	}
	if link.Scheme != "" || link.Host != "" {
		openPreviewExternalLink(destination)
		return
	}
	if link.Path == "" {
		tab.previewAnchor = link.Fragment
		return
	}
	if path.IsAbs(link.Path) || strings.ContainsAny(link.Path, "\\\x00") || !workspace.IsMarkdownPath(link.Path) {
		app.problem = multiFileMarkdownOnly
		return
	}
	relative := path.Join(path.Dir(tab.document.Path), link.Path)
	if !fs.ValidPath(relative) {
		return
	}
	if tab.storage != nil {
		absolute := filepath.Join(tab.folderRoot, filepath.FromSlash(relative))
		app.openPickedFile(absolute)
		if app.absoluteDocument(app.workspaceTab) == absolute {
			app.followPreviewAnchor(link.Fragment)
		}
	} else {
		app.openNoteAt(relative, true, link.Fragment)
	}
}
