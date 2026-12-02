package ui

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
)

type openedVaultTab struct {
	owner              *workspaceWindow
	tab                *workspaceTab
	relative, absolute string
}

func (app *workspaceWindow) openedVaultTabs(relative string, folder bool) []openedVaultTab {
	inside := func(candidate string) bool {
		return candidate == relative || folder && strings.HasPrefix(candidate, relative+"/")
	}
	canonicalRoot, err := filepath.EvalSymlinks(app.root)
	if err != nil {
		canonicalRoot = app.root
	}
	var found []openedVaultTab
	for _, owner := range app.documentWindows() {
		for _, tab := range owner.tabs {
			absolute := owner.absoluteDocument(tab)
			if absolute == "" {
				continue
			}
			candidate, ok := app.relativeToVault(absolute)
			if !ok || !inside(candidate) {
				candidate, ok = relativeWorkspacePath(canonicalRoot, workspace.CanonicalDocumentPath(absolute))
			}
			if ok && inside(candidate) {
				found = append(found, openedVaultTab{owner: owner, tab: tab, relative: candidate, absolute: absolute})
			}
		}
	}
	return found
}

func waitForOpenedVaultTabs(open []openedVaultTab) {
	for _, item := range open {
		item.owner.waitForTabSave(item.tab)
	}
}

func openedVersionAliases(root string, open []openedVaultTab) map[string][]string {
	var aliases map[string][]string
	for _, item := range open {
		if item.absolute == filepath.Join(root, filepath.FromSlash(item.relative)) || slices.Contains(aliases[item.relative], item.absolute) {
			continue
		}
		if aliases == nil {
			aliases = make(map[string][]string)
		}
		aliases[item.relative] = append(aliases[item.relative], item.absolute)
	}
	return aliases
}

func (app *workspaceWindow) checkVaultMoveTarget(to string, folder bool) error {
	if open := app.openedVaultTabs(to, folder); len(open) != 0 {
		return fmt.Errorf("%q is already open in another tab: %w", open[0].relative, fs.ErrExist)
	}
	return nil
}

func (app *workspaceWindow) moveVaultEntry(from, to string, expected fs.FileInfo) error {
	if from == to {
		return nil
	}
	folder := expected.IsDir()
	if err := app.checkVaultMoveTarget(to, folder); err != nil {
		return err
	}
	open := app.openedVaultTabs(from, folder)
	waitForOpenedVaultTabs(open)
	var moved workspace.EntryMove
	var err error
	if folder {
		moved, err = app.vault.MoveFolder(from, to, expected)
	} else {
		moved, err = app.vault.MoveAttachment(from, to, expected)
	}
	if err != nil {
		return err
	}
	app.finishVaultMove(moved, open, from, to, folder)
	return nil
}

func (app *workspaceWindow) finishVaultMove(moved workspace.EntryMove, open []openedVaultTab, from, to string, folder bool) {
	for _, item := range open {
		item.owner.relocateVaultTab(item.tab, moved, item.relative, app.vault, app.root)
	}
	app.relocateVaultEntries(moved)
	app.refreshAttachmentRows(from, to)
	if folder {
		app.rebaseVaultFolderOrder(from, to, moved)
	}
	if folder || workspace.CanBrowseVaultVersions(from) {
		history, err := workspaceVersionHistory()
		if err == nil {
			err = history.MoveEntryWithAliases(moved, openedVersionAliases(app.root, open))
		}
		if err != nil {
			app.problem = fmt.Sprintf("%q was moved. Could not move its version history. %v", from, err)
		}
	}
	if app.win != nil {
		app.persistSession()
	}
}

func (app *workspaceWindow) relocateVaultEntries(moved workspace.EntryMove) {
	for _, owner := range app.documentWindows() {
		if owner.root == app.root {
			for i, recent := range owner.recentPaths {
				owner.recentPaths[i], _ = moved.Rebase(recent)
			}
			for relative := range owner.vaultTree.expanded {
				if target, affected := moved.Rebase(relative); affected {
					owner.setVaultFolderOpen(relative, false)
					owner.setVaultFolderOpen(target, true)
				}
			}
		}
	}
	if application := app.application; application != nil {
		for previous := range application.pdfWindows {
			relative, _ := app.relativeToVault(previous)
			if target, affected := moved.Rebase(relative); affected {
				application.relocatePDFWindow(previous, filepath.Join(app.root, filepath.FromSlash(target)))
			}
		}
		for previous := range application.imageWindows {
			relative, _ := app.relativeToVault(previous)
			if target, affected := moved.Rebase(relative); affected {
				application.relocateImageWindow(previous, filepath.Join(app.root, filepath.FromSlash(target)))
			}
		}
	}
}

func (app *workspaceWindow) relocateVaultTab(tab *workspaceTab, moved workspace.EntryMove, source string, vault *workspace.Vault, root string) {
	if tab.deferred {
		tab.document.Path, _ = moved.Rebase(source)
	} else if tab.drawing != nil {
		tab.drawing.file = tab.drawing.file.RelocatedAt(moved, source)
		tab.drawing.storage = vault
		tab.document.Path = tab.drawing.file.Path
	} else {
		tab.document = moved.RelocateDocumentAt(tab.document, source)
	}
	// An individually opened file may have storage rooted in the old parent.
	old := tab.storage
	if app.vault == vault {
		tab.storage, tab.folderRoot = nil, ""
	} else {
		tab.storage, tab.folderRoot = vault, root
		if tab.deferred {
			tab.storage = nil
		}
	}
	if old != tab.storage {
		_ = app.closeUnusedVault(old)
	}
	if win := app.win; win != nil {
		if tab == app.workspaceTab {
			win.SetTitle(tab.title())
			win.SetRepresentedFile(app.absoluteDocument(tab))
		}
		win.Invalidate()
	}
}
