package ui

import (
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
)

type workspaceIndex struct {
	data       *vaultindex.Index
	wikiImages *wikiAttachmentNames
	wikiPDFs   *wikiPDFIndex
	wikiMedia  *wikiAttachmentNames
	watch      *vaultWatchGroup
	building   bool
	bodyCache  string
}

func (app *workspaceWindow) startVaultWatch() {
	if app.vault == nil || app.win == nil || app.application == nil || app.index.watch != nil {
		return
	}
	app.application.vaultObservers.attachWindow(app)
}

func (app *workspaceWindow) stopVaultWatch() {
	if group := app.index.watch; group != nil {
		delete(group.windows, app)
		app.index.watch = nil
		group.release()
	}
}

func (app *workspaceWindow) requestIndex() {
	if group := app.index.watch; group != nil {
		group.changed(vaultChanges{full: true})
	}
}

func (app *workspaceWindow) vaultFilesChanged(vault *workspace.Vault, paths ...string) {
	if len(paths) == 0 || vault == nil {
		return
	}
	group := app.index.watch
	if app.vault != vault || group == nil {
		if app.application == nil {
			return
		}
		identity, err := vault.RootInfo()
		if err != nil {
			return
		}
		group = app.application.vaultObservers.find(identity)
	}
	if group != nil {
		group.changed(vaultChanges{paths: paths})
	}
}

func (app *workspaceWindow) reconcileVaultFiles(paths ...string) {
	if app.index.watch == nil {
		app.refreshVault()
		return
	}
	app.problem = ""
	app.vaultFilesChanged(app.vault, paths...)
}

func readWorkspaceEntries(vault *workspace.Vault, all bool) ([]workspace.Entry, int, error) {
	entries, err := vault.SidebarEntries(all)
	if err != nil {
		return nil, 0, err
	}
	return entries, countVaultFiles(entries), nil
}

func countVaultFiles(entries []workspace.Entry) int {
	count := 0
	for _, entry := range entries {
		if entry.IsDir {
			count += countVaultFiles(entry.Children)
		} else {
			count++
		}
	}
	return count
}

// Record the native readers drawn by this frame of the workspace.
func (app *workspaceWindow) observeNativeNoteDependencies(reader *nativePreviewNoteDependencies) {
	if reader != nil && reader.vault == app.vault {
		app.nativeNoteReaders = append(app.nativeNoteReaders, reader)
	}
}
