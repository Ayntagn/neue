package ui

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

const currentNoteVersion = "Current Document"

func workspaceVersionHistory() (workspace.VersionHistory, error) {
	file, err := preferenceFile()
	if err != nil {
		return workspace.VersionHistory{}, err
	}
	return workspace.VersionHistory{Directory: filepath.Join(filepath.Dir(file), "note-versions")}, nil
}

func (app *workspaceWindow) reportSaveHistory(tab *workspaceTab, err error) {
	if err != nil {
		app.problem = fmt.Sprintf("%q was saved. Could not record the previous version. %v", tab.title(), err)
	}
}

func (app *workspaceWindow) retireVersionHistory(relative string, aliases ...string) {
	history, err := workspaceVersionHistory()
	if err == nil {
		err = history.Retire(filepath.Join(app.root, filepath.FromSlash(relative)))
		for _, alias := range aliases {
			err = errors.Join(err, history.Retire(alias))
		}
	}
	if err != nil {
		app.problem = fmt.Sprintf("%q was moved to Vault Trash. Could not archive its version history. %v", relative, err)
	}
}

type workspaceVersionBrowser struct {
	app             *workspaceWindow
	win             *mygo.Window
	tab             *workspaceTab
	history         workspace.VersionHistory
	path            string
	labels          []string
	milestoneLabels []string
	versions        map[string]workspace.NoteVersion
	selection       string
	openedText      string
	current         string
	preview         string
	loaded          bool
	changed         bool
	problem         string

	milestonesOnly     bool
	namingMilestone    bool
	focusMilestoneName bool
	milestoneName      string
	milestoneProblem   string

	diff        *editor.DiffState
	diffSummary string
}

func (app *workspaceWindow) canBrowseVersions() bool {
	return !app.modalOpen && app.workspaceTab != nil && app.draft != nil && app.document.Path != "" && app.permitsActiveDocument()
}

func (app *workspaceWindow) showVersionHistory() {
	if app.canBrowseVersions() {
		app.browseVersions(app.workspaceTab)
	}
}

func (app *workspaceWindow) showNoteVersionHistory(relative string) {
	if app.modalOpen || app.vault == nil || isDrawingPath(relative) {
		return
	}
	if app.multiFile.active && !workspace.IsMarkdownPath(relative) {
		app.problem = multiFileMarkdownOnly
		return
	}
	tab := app.findVaultTab(relative)
	if tab == nil {
		doc, err := app.vault.ReadTextDocument(relative)
		if err != nil {
			app.problem = fmt.Sprintf("Could not read %q. %v", relative, err)
			return
		}
		tab = app.blankTab()
		app.setTabDocument(tab, doc)
	}
	app.browseVersions(tab)
}

func (app *workspaceWindow) browseVersions(tab *workspaceTab) {
	if !app.loadDeferredTab(tab) {
		return
	}
	app.wys.sync(app)
	app.waitForTabSave(tab)
	current := tab.draft.String()
	history, err := workspaceVersionHistory()
	browser := &workspaceVersionBrowser{
		app: app, tab: tab, history: history, path: app.absoluteDocument(tab),
		selection: currentNoteVersion, labels: []string{currentNoteVersion},
		milestoneLabels: []string{currentNoteVersion}, openedText: tab.document.Text, current: current, preview: current,
	}
	if err == nil {
		browser.loadVersions(workspace.NoteVersion{})
	} else {
		browser.problem = fmt.Sprintf("Could not load version history. %v", err)
	}

	app.modalOpen = true
	browser.win = mygo.NewWindow(mygo.WindowOptions{
		Title: "Version History", Width: 720, Height: 530, MinWidth: 560, MinHeight: 360,
		Parent: app.win, Modal: true, DisableMinimize: true, DisableMaximize: true,
		Content: mygoui.View(browser.draw),
	})
	browser.win.OnClosed(func() {
		app.modalOpen = false
		app.win.Invalidate()
	})
	app.win.Invalidate()
}

func (b *workspaceVersionBrowser) loadVersions(selected workspace.NoteVersion) {
	versions, err := b.history.List(b.path)
	b.selection = currentNoteVersion
	b.labels = []string{currentNoteVersion}
	b.milestoneLabels = []string{currentNoteVersion}
	b.versions = make(map[string]workspace.NoteVersion, len(versions))
	for i, version := range versions {
		label := version.RecordedAt.Local().Format("Jan 2, 2006 · 15:04:05.000")
		if version.Label != "" {
			label = version.Label + " · " + label
		}
		if _, exists := b.versions[label]; exists {
			label = fmt.Sprintf("%s (%d)", label, i+1)
		}
		b.labels = append(b.labels, label)
		b.versions[label] = version
		if version.Label != "" {
			b.milestoneLabels = append(b.milestoneLabels, label)
		}
		if version == selected {
			b.selection = label
		}
	}
	b.selectVersion()
	if err != nil {
		b.problem = fmt.Sprintf("Could not load version history. %v", err)
	}
}

func (b *workspaceVersionBrowser) draw(c *mygoui.Context) {
	b.app.applyAppearance(c)
	done := func() { b.win.Close() }
	c.OnWindowShortcut(0, mygoui.KeyEscape, func() {
		if b.namingMilestone {
			b.cancelMilestone()
			return
		}
		done()
	})
	labels := b.labels
	if b.milestonesOnly {
		labels = b.milestoneLabels
	}
	mygoui.Column(c).Fill().Padding(20).Gap(10).Background(c.Theme().Background).Children(func() {
		mygoui.Text(c, b.tab.document.Path).FontSize(19).Bold().Role(mygoui.RoleHeading).
			SingleLine().Ellipsis("…")
		mygoui.Row(c).FillWidth().Gap(12).AlignItems(mygoui.Center).Children(func() {
			mygoui.Select(c, &b.selection, labels).Label("Document version").Grow(1).MinWidth(0).
				Disabled(len(labels) == 1 || b.namingMilestone).OnChange(b.selectVersion)
			mygoui.Checkbox(c, &b.milestonesOnly, "Milestones only").Disabled(b.namingMilestone).
				OnChange(b.filterMilestones)
		})
		if b.diff == nil {
			mygoui.TextArea(c.Key(b.selection), &b.preview).ReadOnly(true).Label(b.selection).
				Font("monospace").Grow(1).MinHeight(0).FillWidth()
		} else {
			mygoui.Text(c, b.diffSummary).Role(mygoui.RoleStatus).TextColor(c.Theme().TextMuted)
			editor.DiffView(c.Key("version comparison"), b.diff).Role(mygoui.RoleGroup).Label("Version comparison").
				Grow(1).MinHeight(0).FillWidth()
		}
		b.drawStatus(c)
		if b.namingMilestone {
			b.drawMilestoneForm(c)
		}
		mygoui.Row(c).Role(mygoui.RoleToolbar).Label("Version Browsing Controls").
			FillWidth().Gap(8).Justify(mygoui.End).Children(func() {
			mygoui.Button(c, "Save as Milestone…").Disabled(!b.canSaveMilestone() || b.namingMilestone).OnClick(func() {
				b.namingMilestone, b.focusMilestoneName = true, true
			})
			compareLabel := "Compare with Current"
			if b.diff != nil {
				compareLabel = "Show Version"
			}
			mygoui.Button(c, compareLabel).Disabled(!b.loaded || b.namingMilestone).OnClick(b.toggleComparison)
			mygoui.Button(c, "Restore").Disabled(!b.canRestore() || b.namingMilestone).OnClick(b.restore)
			mygoui.Button(c, "Done").OnClick(done)
		})
	})
}

func (b *workspaceVersionBrowser) drawMilestoneForm(c *mygoui.Context) {
	mygoui.Row(c).FillWidth().Gap(8).AlignItems(mygoui.Center).Children(func() {
		input := mygoui.TextInput(c, &b.milestoneName).Label("Milestone name").Placeholder("Milestone name").
			Grow(1).MinWidth(0).OnChange(func() { b.milestoneProblem = "" }).OnSubmit(b.saveMilestone)
		if b.focusMilestoneName {
			input.Focus()
			b.focusMilestoneName = false
		}
		mygoui.Button(c, "Cancel").OnClick(b.cancelMilestone)
		mygoui.Button(c, "Save Milestone").Disabled(strings.TrimSpace(b.milestoneName) == "").OnClick(b.saveMilestone)
	})
	if b.milestoneProblem != "" {
		mygoui.Text(c, b.milestoneProblem).Role(mygoui.RoleAlert).TextColor(c.Theme().Danger).Wrap()
	}
}

func (b *workspaceVersionBrowser) drawStatus(c *mygoui.Context) {
	var status string
	switch {
	case b.problem != "":
		mygoui.Text(c, b.problem).Role(mygoui.RoleAlert).TextColor(c.Theme().Danger).Wrap()
		return
	case b.selection == currentNoteVersion && b.tab.dirty():
		status = "Save the note before creating a milestone from the current document."
	case b.milestonesOnly && len(b.milestoneLabels) == 1:
		status = "No milestones yet."
	case len(b.labels) == 1:
		status = "No previous versions. Saving an edit keeps the previous saved text."
	case b.selection == currentNoteVersion:
		return
	case b.tab.dirty():
		status = "Save or discard the note’s unsaved changes before restoring a version."
	case !b.changed:
		status = "This version has the same text as the current document."
	default:
		status = "Restore loads an unsaved draft. Save the draft to update the file."
	}
	mygoui.Text(c, status).Role(mygoui.RoleStatus).TextColor(c.Theme().TextMuted)
}

func (b *workspaceVersionBrowser) selectVersion() {
	b.problem, b.preview, b.loaded, b.changed = "", b.current, false, false
	b.diff, b.diffSummary = nil, ""
	version, selected := b.versions[b.selection]
	if !selected {
		return
	}
	text, err := b.history.Read(b.path, version)
	if err != nil {
		b.preview = ""
		b.problem = fmt.Sprintf("Could not read this version. %v", err)
		return
	}
	b.preview, b.loaded = text, true
	// The editor uses LF internally and preserves the open note's line endings.
	b.changed = strings.ReplaceAll(text, "\r\n", "\n") != b.current
}

func (b *workspaceVersionBrowser) filterMilestones() {
	if b.milestonesOnly && b.selection != currentNoteVersion && b.versions[b.selection].Label == "" {
		b.selection = currentNoteVersion
		b.selectVersion()
	}
}

func (b *workspaceVersionBrowser) toggleComparison() {
	if !b.loaded || b.namingMilestone {
		return
	}
	if b.diff != nil {
		b.diff, b.diffSummary = nil, ""
		return
	}
	b.diff = &editor.DiffState{
		Old: editor.NewBuffer(b.current), New: editor.NewBuffer(b.preview),
		Layout: editor.DiffUnified, Indicators: editor.DiffClassic, Inline: editor.DiffInlineChar,
	}
	added, removed := b.diff.Stats()
	b.diffSummary = fmt.Sprintf("Restore · +%d / −%d lines", added, removed)
}

func (b *workspaceVersionBrowser) canSaveMilestone() bool {
	return b.history.Directory != "" && (b.loaded || (b.selection == currentNoteVersion && !b.tab.dirty()))
}

func (b *workspaceVersionBrowser) cancelMilestone() {
	b.namingMilestone, b.focusMilestoneName = false, false
	b.milestoneName, b.milestoneProblem = "", ""
}

func (b *workspaceVersionBrowser) saveMilestone() {
	if !b.namingMilestone || strings.TrimSpace(b.milestoneName) == "" {
		return
	}
	b.app.wys.sync(b.app)
	if !b.canSaveMilestone() {
		b.milestoneProblem = "The selected version is unavailable. Reopen Version History to try again."
		return
	}
	if err := b.checkCurrentDocument("save a milestone"); err != nil {
		b.milestoneProblem = err.Error()
		return
	}
	text := b.openedText
	if b.loaded {
		text = b.preview
	}
	version, err := b.history.SaveMilestone(b.path, b.milestoneName, text)
	if err != nil {
		b.milestoneProblem = fmt.Sprintf("Could not save the milestone. %v", err)
		return
	}
	b.cancelMilestone()
	b.loadVersions(version)
}

func (b *workspaceVersionBrowser) canRestore() bool {
	return b.problem == "" && b.changed && !b.tab.dirty()
}

func (b *workspaceVersionBrowser) checkCurrentDocument(action string) error {
	if b.app.absoluteDocument(b.tab) != b.path {
		return fmt.Errorf("The note moved. Reopen Version History to %s.", action)
	}
	// A different window may be saving the same note. Settle those writes
	// before checking the disk revision used by this history action.
	canonical := workspace.CanonicalDocumentPath(b.path)
	for _, window := range b.app.documentWindows() {
		for _, tab := range window.tabs {
			if tab.autoSave.pending != nil && workspace.CanonicalDocumentPath(window.absoluteDocument(tab)) == canonical {
				window.waitForTabSave(tab)
			}
		}
	}
	vault := b.tab.storage
	if vault == nil {
		vault = b.app.vault
	}
	current, err := vault.ReadTextDocument(b.tab.document.Path)
	if err != nil {
		return fmt.Errorf("Could not read the current document. %w", err)
	}
	if current.Text != b.openedText || current.Text != b.tab.document.Text {
		return fmt.Errorf("The note changed on disk. Reload it before you %s.", action)
	}
	return nil
}

func (b *workspaceVersionBrowser) restore() {
	app := b.app
	app.wys.sync(app)
	if !b.canRestore() {
		return
	}
	if err := b.checkCurrentDocument("restore a version"); err != nil {
		b.problem = err.Error()
		return
	}

	b.tab.draft.Set(b.preview)
	b.tab.wys.reset()
	if !slices.Contains(app.tabs, b.tab) {
		app.tabs = append(app.tabs, b.tab)
	}
	if app.workspaceTab != b.tab {
		app.activateTab(b.tab)
	} else {
		app.syncDocumentEdited()
	}
	b.win.Close()
}
