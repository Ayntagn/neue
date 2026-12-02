package ui

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"

	"cyberwriter/internal/core/workspace"
)

func (app *workspaceWindow) moveVaultEntry(from, to string, expected fs.FileInfo) error {
	if from == to {
		return nil
	}
	folder := expected.IsDir()
	for _, owner := range app.documentWindows() {
		for _, tab := range owner.tabs {
			if relative, ok := app.relativeToVault(owner.absoluteDocument(tab)); ok &&
				(relative == to || folder && strings.HasPrefix(relative, to+"/")) {
				return fmt.Errorf("%q is already open in another tab: %w", relative, fs.ErrExist)
			}
		}
	}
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
	app.relocateVaultEntries(moved)
	app.refreshAttachmentRows(from, to)
	if folder {
		app.rebaseVaultFolderOrder(from, to, moved)
	}
	if folder || workspace.CanBrowseVaultVersions(from) {
		history, err := workspaceVersionHistory()
		if err == nil {
			err = history.MoveEntry(moved)
		}
		if err != nil {
			app.problem = fmt.Sprintf("%q was moved. Could not move its version history. %v", from, err)
		}
	}
	if app.win != nil {
		app.persistSession()
	}
	return nil
}

func (app *workspaceWindow) relocateVaultEntries(moved workspace.EntryMove) {
	for _, owner := range app.documentWindows() {
		for _, tab := range owner.tabs {
			relative, _ := app.relativeToVault(owner.absoluteDocument(tab))
			if _, affected := moved.Rebase(relative); affected {
				owner.relocateVaultTab(tab, moved, app.vault, app.root)
			}
		}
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

func (app *workspaceWindow) relocateVaultTab(tab *workspaceTab, moved workspace.EntryMove, vault *workspace.Vault, root string) {
	if tab.drawing != nil {
		tab.drawing.file = tab.drawing.file.Relocated(moved)
		tab.drawing.storage = vault
		tab.document.Path = tab.drawing.file.Path
	} else {
		tab.document = moved.RelocateDocument(tab.document)
	}
	// An individually opened file may have storage rooted in the old parent.
	old := tab.storage
	if app.vault == vault {
		tab.storage, tab.folderRoot = nil, ""
	} else {
		tab.storage, tab.folderRoot = vault, root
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
