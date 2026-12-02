package ui

import (
	"slices"

	"cyberwriter/internal/core/workspace"
)

func (group *vaultWatchGroup) invalidatePreviewDependencies(changes vaultChanges) {
	type view struct {
		app   *workspaceWindow
		vault *workspace.Vault
	}
	views := make(map[view]struct{}, len(group.windows)+len(group.charts))
	for app := range group.windows {
		views[view{app, app.vault}] = struct{}{}
	}
	for sub := range group.charts {
		views[view{sub.owner, sub.vault}] = struct{}{}
	}
	bitmaps := make(map[*workspace.Vault]bool, len(views))
	for target := range views {
		if _, checked := bitmaps[target.vault]; !checked && target.app.application != nil {
			bitmaps[target.vault] = target.app.application.visualImages.invalidate(target.vault, changes)
		}
	}
	for target := range views {
		app, vault := target.app, target.vault
		web := &app.previewPane
		webChanged := web.referencesVaultChange(vault, changes)
		redraw := webChanged || bitmaps[vault]
		if webChanged {
			web.refreshPending = true
		}
		for _, reader := range app.nativeNoteReaders {
			if reader.previewNoteDependencies.affected(vault, changes) {
				reader.stale = true
				redraw = true
			}
		}
		for _, request := range app.nativeImageRequests() {
			if request.reader.vault == vault && slices.ContainsFunc(request.load.files, func(file nativeImageDependency) bool {
				return visualImagePathChanged(file.path, changes)
			}) {
				redraw = request.invalidate() || redraw
			}
		}
		if redraw && app.win != nil && !app.win.IsDestroyed() {
			app.win.Invalidate()
		}
	}
}

func (deps *previewNoteDependencies) affected(vault *workspace.Vault, changes vaultChanges) bool {
	if deps != nil && deps.vault == vault {
		for relative := range deps.files {
			if visualImagePathChanged(relative, changes) {
				return true
			}
		}
	}
	return false
}

func (p *workspacePreview) referencesVaultChange(vault *workspace.Vault, changes vaultChanges) bool {
	if p.noteDependencies.affected(vault, changes) {
		return true
	}
	if deps := p.imageDependencies; deps != nil && deps.vault == vault {
		for relative := range deps.inline {
			if visualImagePathChanged(relative, changes) {
				return true
			}
		}
	}
	for _, asset := range p.localImages {
		if asset.vault == vault && visualImagePathChanged(asset.relative, changes) {
			return true
		}
	}
	for _, asset := range p.localMedia {
		if asset.vault == vault && visualImagePathChanged(asset.relative, changes) {
			return true
		}
	}
	for key := range p.localPDFEmbeds {
		if key.vault == vault && visualImagePathChanged(key.relative, changes) {
			return true
		}
	}
	return false
}

// Polling may miss equal-size writes that restore mtime on volumes without
// dependable change times. Check only dependencies used by active previews.
func (group *vaultWatchGroup) checkPreviewDependencies() {
	if group.checkingDependencies {
		return
	}
	var checks []vaultPreviewCheck
	for app := range group.windows {
		check := vaultPreviewCheck{app: app, nativeNotes: slices.Clone(app.nativeNoteReaders), nativeImages: app.nativeImageRequests()}
		if pane := &app.previewPane; app.workspaceTab != nil && pane.tab == app.workspaceTab && pane.path == app.document.Path {
			check.notes, check.images = pane.noteDependencies, pane.imageDependencies
		}
		if check.notes != nil || check.images != nil || len(check.nativeNotes)+len(check.nativeImages) > 0 {
			checks = append(checks, check)
		}
	}
	if len(checks) == 0 {
		return
	}
	group.checkingDependencies = true
	go func() {
		for i := range checks {
			check := &checks[i]
			check.notesChanged, check.nativeNotes = checkPreviewNotes(check.notes, check.nativeNotes)
			check.imagesChanged = check.images.changed()
			check.nativeImages = changedNativeImages(check.nativeImages, nil)
		}
		if group.ctx.Err() == nil {
			group.dispatch(func() {
				group.checkingDependencies = false
				for _, check := range checks {
					if check.app.index.watch == group {
						check.publish()
					}
				}
			})
		}
	}()
}

type vaultPreviewCheck struct {
	app                         *workspaceWindow
	notes                       *previewNoteDependencies
	images                      *previewImageDependencies
	nativeNotes                 []*nativePreviewNoteDependencies
	nativeImages                []nativeImageRequest
	notesChanged, imagesChanged bool
}

func (check vaultPreviewCheck) publish() {
	app, redraw := check.app, false
	pane := &app.previewPane
	if check.notesChanged && pane.noteDependencies == check.notes || check.imagesChanged && pane.imageDependencies == check.images {
		pane.refreshPending = true
		redraw = true
	}
	for _, reader := range check.nativeNotes {
		reader.stale = true
		redraw = redraw || slices.Contains(app.nativeNoteReaders, reader)
	}
	for _, request := range check.nativeImages {
		if request.invalidate() && slices.Contains(app.nativeImageReaders, request.reader) {
			redraw = true
		}
	}
	if redraw && app.win != nil && !app.win.IsDestroyed() {
		app.win.Invalidate()
	}
}
