package ui

import (
	"context"
	"io/fs"
	"os"
	"path"
	"reflect"
	"slices"
	"strings"
	"time"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"object-na.local/vaultdelta"
)

const maxVaultChangePaths = 128

// vaultChanges records what is known about one batch. A directory or full hint
// requires reconciliation.
type vaultChanges struct {
	paths, directories []string
	full               bool
	poll               bool // Also verify active preview dependencies on a polling tick.
}

func (c vaultChanges) empty() bool {
	return !c.poll && !c.hasPaths()
}

func (c vaultChanges) hasPaths() bool {
	return c.full || len(c.paths)+len(c.directories) > 0
}

func (c vaultChanges) merge(next vaultChanges) vaultChanges {
	if c.full || next.full || len(c.paths)+len(next.paths)+len(c.directories)+len(next.directories) > maxVaultChangePaths {
		return vaultChanges{full: true, poll: c.poll || next.poll}
	}
	return vaultChanges{
		paths:       mergeVaultPaths(c.paths, next.paths),
		directories: mergeVaultPaths(c.directories, next.directories),
		poll:        c.poll || next.poll,
	}
}

func mergeVaultPaths(current, next []string) []string {
	paths := slices.Concat(current, next)
	slices.Sort(paths)
	return slices.Compact(paths)
}

func vaultWatchChanges(events []mygo.FileEvent) vaultChanges {
	var batch vaultChanges
	for _, e := range events {
		paths := []string{e.Path}
		switch e.Op {
		case mygo.FileRename:
			paths = append(paths, e.OldPath)
		case mygo.FileCreate, mygo.FileWrite, mygo.FileRemove, mygo.FileHint:
		default:
			return vaultChanges{full: true}
		}
		for _, name := range paths {
			if name == "." || !fs.ValidPath(name) || strings.ContainsRune(name, 0) ||
				len(batch.paths)+len(batch.directories) == maxVaultChangePaths {
				return vaultChanges{full: true}
			}
			if e.IsDir || e.Op == mygo.FileHint {
				batch.directories = append(batch.directories, name)
			} else {
				batch.paths = append(batch.paths, name)
			}
		}
	}
	return vaultChanges{}.merge(batch)
}

func watchWorkspaceVault(ctx context.Context, root string, emit func(vaultChanges)) {
	// Detailed watches provide the actual changed paths (including both rename
	// sides). If an OS entry limit is reached, the directory-only watch still
	// provides bounded, event-driven reconciliation.
	for _, hintsOnly := range [...]bool{false, true} {
		if ctx.Err() != nil {
			return
		}
		watch, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{
			Recursive: true, HintsOnly: hintsOnly, ReportUncertainChanges: true,
			Debounce: 500 * time.Millisecond, MaxDelay: time.Second,
			Ignore: func(relative string, _ bool) bool {
				first, _, _ := strings.Cut(relative, "/")
				return strings.EqualFold(first, workspace.TrashDirectory)
			},
		})
		if err != nil {
			continue
		}
		// Cover changes between reading the initial snapshot and enrollment.
		emit(vaultChanges{full: true})
		reader, _ := workspace.Open(root)
		for {
			events, err := watch.Next(ctx)
			if err != nil {
				break
			}
			changes := vaultWatchChanges(events)
			if reader != nil && slices.ContainsFunc(changes.paths, reader.EntryHasHardLinks) {
				// The event names one alias of the file. Its other paths can
				// be chart datasets or indexed notes in another directory.
				changes = vaultChanges{full: true}
			}
			emit(changes)
		}
		if reader != nil {
			reader.Close()
		}
		watch.Close()
		<-watch.Done()
	}
	if ctx.Err() != nil {
		return
	}
	pollWorkspaceVault(ctx, root, emit)
}

func pollWorkspaceVault(ctx context.Context, root string, emit func(vaultChanges)) {
	var vault *workspace.Vault
	defer func() {
		if vault != nil {
			vault.Close()
		}
	}()
	var previous *workspace.WatcherSnapshot
	scan := func() bool {
		if vault == nil {
			var err error
			vault, err = workspace.Open(root)
			if err != nil {
				return false
			}
		}
		next, delta, err := vault.PollWatcherSnapshot(previous)
		if err != nil {
			previous = nil
			return false
		}
		if previous == nil {
			emit(vaultChanges{full: true})
		} else {
			emit(vaultChanges{}.merge(vaultChanges{paths: delta.Files, directories: delta.Directories, poll: true}))
		}
		previous = next
		return true
	}
	if !scan() {
		emit(vaultChanges{full: true})
	}
	ticks := time.NewTicker(2 * time.Second)
	defer ticks.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticks.C:
			scan()
		}
	}
}

type vaultWatchRegistry struct {
	groups   map[*vaultWatchGroup]struct{}
	observe  func(context.Context, string, func(vaultChanges))
	dispatch func(func())
}

type vaultWorkspaceSnapshot struct {
	entries      []workspace.Entry
	index        *vaultindex.Index
	count        int
	all          bool
	treeRevision uint64 // Advances when the tree needs structural reconciliation.
	reconciled   bool   // This batch also requires a full body cache reconciliation.
}

type vaultWatchGroup struct {
	registry *vaultWatchRegistry
	root     string
	identity fs.FileInfo
	ctx      context.Context
	cancel   context.CancelFunc
	dispatch func(func())

	// Subscriptions, pending work and publication belong to the UI thread.
	windows              map[*workspaceWindow]struct{}
	charts               map[*vaultChartSubscription]struct{}
	latest               vaultWorkspaceSnapshot
	published            vaultWorkspaceSnapshot
	pending              vaultChanges
	bodyChanges          vaultChanges
	building             bool
	watching             bool
	checkingDependencies bool
	retryPending         bool
	retried              bool
	jobs                 chan vaultRefreshJob
	bodyCache            string
	bodyFilename         string
	bodyPending          *vaultBodyIndexJob
	bodyBuilding         bool
}

type vaultRefreshJob struct {
	previous vaultWorkspaceSnapshot
	changes  vaultChanges
	all      bool
}

func (r *vaultWatchRegistry) find(identity fs.FileInfo) *vaultWatchGroup {
	for group := range r.groups {
		if os.SameFile(identity, group.identity) {
			return group
		}
	}
	return nil
}

func (r *vaultWatchRegistry) retain(root string, identity fs.FileInfo) *vaultWatchGroup {
	if group := r.find(identity); group != nil {
		return group
	}
	ctx, cancel := context.WithCancel(context.Background())
	dispatch, observe := r.dispatch, r.observe
	if dispatch == nil {
		dispatch = mygo.RunOnMain
	}
	if observe == nil {
		observe = watchWorkspaceVault
	}
	group := &vaultWatchGroup{
		registry: r, root: root, identity: identity, ctx: ctx, cancel: cancel, dispatch: dispatch,
		windows: make(map[*workspaceWindow]struct{}), charts: make(map[*vaultChartSubscription]struct{}),
		jobs: make(chan vaultRefreshJob, 1),
	}
	if r.groups == nil {
		r.groups = make(map[*vaultWatchGroup]struct{})
	}
	r.groups[group] = struct{}{}
	go group.run()
	go observe(ctx, root, func(changes vaultChanges) {
		if ctx.Err() == nil && !changes.empty() {
			dispatch(func() {
				group.watching = true
				group.changed(changes)
			})
		}
	})
	return group
}

func (r *vaultWatchRegistry) attachWindow(app *workspaceWindow) {
	root := normalizedVaultEmbeddingOfferPath(app.vault.RootPath())
	identity, err := app.vault.RootInfo()
	if root == "" || err != nil {
		return
	}
	group := r.retain(root, identity)
	first := len(group.windows) == 0
	group.windows[app] = struct{}{}
	app.index.watch, app.index.building = group, group.building
	app.index.bodyCache = group.bodyCache
	if group.published.index != nil && group.published.all == app.preferences.VaultShowAllFiles {
		group.publishWindow(app, group.published)
	} else {
		// Keep the initial entries shown while the first shared snapshot builds.
		if group.latest.index == nil && !group.building {
			group.latest = vaultWorkspaceSnapshot{entries: app.entries, count: app.vaultFileCount, all: app.preferences.VaultShowAllFiles}
		}
		app.index.building = true
		if group.watching && (first || !group.building) {
			group.queue(vaultChanges{full: true})
		}
	}
}

func (group *vaultWatchGroup) release() {
	if len(group.windows) != 0 {
		return
	}
	group.latest, group.published = vaultWorkspaceSnapshot{}, vaultWorkspaceSnapshot{}
	group.pending, group.bodyChanges, group.bodyPending = vaultChanges{}, vaultChanges{}, nil
	if len(group.charts) == 0 {
		delete(group.registry.groups, group)
		group.cancel()
	}
}

func (group *vaultWatchGroup) changed(changes vaultChanges) {
	if group.ctx.Err() != nil {
		return
	}
	group.notifyCharts(changes)
	if changes.poll {
		group.checkPreviewDependencies()
	}
	if changes.hasPaths() {
		changes.poll = false
		group.invalidatePreviewDependencies(changes)
		if len(group.windows) > 0 {
			group.queue(changes)
		}
	}
}

func (group *vaultWatchGroup) queue(changes vaultChanges) {
	group.pending = group.pending.merge(changes)
	group.retried = false
	group.startRefresh()
}

func (group *vaultWatchGroup) startRefresh() {
	if group.ctx.Err() != nil || group.building || group.pending.empty() {
		return
	}
	job := vaultRefreshJob{previous: group.latest, changes: group.pending, all: group.latest.all}
	for app := range group.windows {
		job.all = app.preferences.VaultShowAllFiles
		app.index.building = true
	}
	group.pending, group.building = vaultChanges{}, true
	group.jobs <- job
}

func (group *vaultWatchGroup) run() {
	var vault *workspace.Vault
	defer func() {
		if vault != nil {
			vault.Close()
		}
	}()
	// This handle belongs to the coordinator. Closing either window's
	// document handle cannot interrupt a refresh for the other window.
	for {
		select {
		case <-group.ctx.Done():
			return
		case job := <-group.jobs:
			var next vaultWorkspaceSnapshot
			var err error
			if vault == nil {
				vault, err = group.openVault()
			}
			if err == nil && group.ctx.Err() == nil {
				next, err = refreshVaultSnapshot(vault, job)
			}
			if group.ctx.Err() == nil {
				group.dispatch(func() { group.finish(job, next, err) })
			}
		}
	}
}

func (group *vaultWatchGroup) openVault() (*workspace.Vault, error) {
	vault, err := workspace.Open(group.root)
	if err != nil {
		return nil, err
	}
	identity, err := vault.RootInfo()
	if err != nil || !os.SameFile(group.identity, identity) {
		vault.Close()
		return nil, fs.ErrNotExist
	}
	return vault, nil
}

func (group *vaultWatchGroup) finish(job vaultRefreshJob, next vaultWorkspaceSnapshot, err error) {
	if group.ctx.Err() != nil {
		return
	}
	group.building = false
	if len(group.windows) == 0 {
		return
	}
	if err != nil {
		group.pending = vaultChanges{full: true}
		for app := range group.windows {
			app.index.building = false
		}
		group.scheduleRetry()
		return
	}
	group.latest = next
	bodyChanges := job.changes
	if next.reconciled {
		bodyChanges = vaultChanges{full: true}
	}
	group.bodyChanges = group.bodyChanges.merge(bodyChanges)
	if !group.pending.empty() {
		// Reuse this result as a base while the next batch is in flight.
		group.startRefresh()
		return
	}
	for app := range group.windows {
		app.index.building = false
		if app.preferences.VaultShowAllFiles == next.all {
			group.publishWindow(app, next)
		}
	}
	group.published = next
	group.requestBodyIndex(next, group.bodyChanges)
	group.bodyChanges = vaultChanges{}
	scheduleMemoryTrim(1500 * time.Millisecond)
}

func (group *vaultWatchGroup) scheduleRetry() {
	if group.retried || group.retryPending || len(group.windows) == 0 {
		return
	}
	group.retried, group.retryPending = true, true
	go func() {
		wait := time.NewTimer(150 * time.Millisecond)
		defer wait.Stop()
		select {
		case <-group.ctx.Done():
		case <-wait.C:
			group.dispatch(func() {
				group.retryPending = false
				group.startRefresh()
			})
		}
	}()
}

func (group *vaultWatchGroup) publishWindow(app *workspaceWindow, next vaultWorkspaceSnapshot) {
	treeChanged := !shareVaultEntries(app.entries, next.entries)
	indexChanged := app.index.data != next.index
	if treeChanged {
		app.vaultFileCount = next.count
		if next.treeRevision == group.published.treeRevision && shareVaultEntries(app.entries, group.published.entries) {
			// The names, paths and ordering are unchanged by a content write.
			app.entries = next.entries
		} else {
			images := app.index.wikiImages
			app.updateEntries(next.entries)
			if app.index.wikiImages != images {
				app.previewPane.refreshPending = true
			}
		}
	}
	if indexChanged {
		app.index.data = next.index
		app.previewPane.refreshPending = true
		app.invalidateGraphWindow()
	}
	if treeChanged || indexChanged {
		app.syncAIVaultContext()
		if app.win != nil && !app.win.IsDestroyed() {
			app.win.Invalidate()
		}
	}
}

func sameVaultEntries(a, b []workspace.Entry) bool {
	return shareVaultEntries(a, b) || reflect.DeepEqual(a, b)
}

func shareVaultEntries(a, b []workspace.Entry) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

func refreshVaultSnapshot(vault *workspace.Vault, job vaultRefreshJob) (vaultWorkspaceSnapshot, error) {
	previous, changes := job.previous, job.changes
	full := changes.full || previous.all != job.all || previous.index == nil
	var dirs, notes, files []string
	for _, dir := range changes.directories {
		if vaultSidebarPath(dir) {
			full = true
			dirs = append(dirs, path.Dir(dir), dir)
		}
	}
	for _, file := range changes.paths {
		if vault.EntryHasHardLinks(file) {
			// The write can also have changed a differently named entry.
			full = true
		}
		if vaultSidebarPath(file) {
			files = append(files, file)
			dirs = append(dirs, path.Dir(file))
			if workspace.IsMarkdownPath(file) {
				notes = append(notes, file)
			}
		}
	}
	if !full {
		if entries, exact := vault.RefreshSidebarFiles(previous.entries, files); exact {
			index := previous.index
			if len(notes) > 0 {
				var err error
				index, err = index.RefreshMetadataPaths(vault, entries, notes)
				if err != nil {
					return previous, err
				}
			}
			previous.entries, previous.index = entries, index
			previous.reconciled = false
			return previous, nil
		}
	}
	scope := vaultdelta.Hints(dirs...)
	if full {
		scope = vaultdelta.Hints(".")
	}
	if scope.Empty() {
		return previous, nil
	}
	entries, used, err := vault.RefreshSidebarEntries(previous.entries, job.all, scope)
	if err != nil {
		return previous, err
	}
	treeChanged := !sameVaultEntries(previous.entries, entries)
	if !treeChanged {
		entries = previous.entries
	}
	full = full || used.Full()
	index := previous.index
	switch {
	case full:
		index, err = index.RefreshMetadata(vault, entries)
	case treeChanged || len(notes) > 0:
		if notes == nil {
			notes = []string{}
		}
		// A scoped directory refresh can also find a new directory whose
		// descendants weren't in the original path batch.
		index, err = index.RefreshMetadataPaths(vault, entries, notes)
	}
	if err != nil {
		return previous, err
	}
	count := previous.count
	treeRevision := previous.treeRevision
	if treeChanged {
		count = countVaultFiles(entries)
		treeRevision++
	}
	return vaultWorkspaceSnapshot{entries: entries, index: index, count: count, all: job.all, treeRevision: treeRevision, reconciled: full}, nil
}

func vaultSidebarPath(relative string) bool {
	for part := range strings.SplitSeq(relative, "/") {
		if strings.HasPrefix(part, ".") {
			return false
		}
	}
	return true
}
