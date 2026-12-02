package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/transfer"
)

func (app *workspaceWindow) applyNoteDrop(tab *workspaceTab, data transfer.Data, prepare func() bool, insert func(string, bool)) {
	items := classifyNoteDrop(data)
	if len(items) == 0 {
		return
	}
	vault := app.noteDropVault(tab)
	path, draft := tab.document.Path, tab.draft
	win := app.win
	canInsert := func() bool {
		if win != nil && (win.IsDestroyed() || app.win != win) {
			return false
		}
		if app.modalOpen || !slices.Contains(app.tabs, tab) || tab.document.Path != path ||
			tab.draft != draft || app.noteDropVault(tab) != vault || !prepare() {
			app.problem = app.tr("The drop location changed. Drop the item again.", "插入位置已变化，请重新拖入。")
			return false
		}
		return true
	}
	finish := func(resolved map[string]resolvedNoteDrop) {
		if !canInsert() {
			return
		}
		if source, images := app.noteDropItemsMarkdown(tab, items, resolved); source != "" {
			insert(source, images)
		}
	}
	hasFile := slices.ContainsFunc(items, noteDropItem.fileLink)
	hasRemoteImage := slices.ContainsFunc(items, func(item noteDropItem) bool { return item.remoteImage })
	if vault == nil || path == "" || !hasFile && !hasRemoteImage {
		finish(nil)
		return
	}

	if !canInsert() {
		return
	}
	if hasFile {
		app.problem = app.tr("Importing files…", "正在导入文件…")
	} else {
		app.problem = app.tr("Downloading image…", "正在下载图片…")
	}
	download := app.noteDropDownload
	if download == nil {
		download = workspace.DownloadImage
	}
	resolve := func() map[string]resolvedNoteDrop {
		results := make(map[string]resolvedNoteDrop)
		for _, item := range items {
			if item.fileLink() {
				destination, err := vault.ImportAttachment(path, item.file)
				results[item.file] = resolvedNoteDrop{attachment: destination, err: err}
			}
		}
		if !hasRemoteImage {
			return results
		}
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		for _, item := range items {
			if item.remoteImage {
				data, err := download(ctx, item.address)
				results[item.address] = resolvedNoteDrop{data: data, err: err}
			}
		}
		return results
	}
	if win == nil {
		finish(resolve())
		return
	}
	go func() {
		resolved := resolve()
		win.Update(func() { finish(resolved) })
	}()
}

func (app *workspaceWindow) noteDropVault(tab *workspaceTab) *workspace.Vault {
	if tab.storage != nil {
		return tab.storage
	}
	return app.vault
}

// Match the unchanged side of the drop point after an edit during the download.
// If both sides changed, the original insertion point may no longer exist.
func rebaseNoteDropOffset(before, after string, offset int) (int, bool) {
	if strings.HasPrefix(after, before[:offset]) {
		return offset, true
	}
	if suffix := before[offset:]; strings.HasSuffix(after, suffix) {
		return len(after) - len(suffix), true
	}
	return 0, false
}
