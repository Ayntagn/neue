package ui

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
)

type vaultBodyIndexJob struct {
	entries []workspace.Entry
	changes vaultChanges
}

// The optional on-disk search cache has one writer per mounted Vault.
// Queries validate candidates against the file version while this runs.
func (group *vaultWatchGroup) requestBodyIndex(next vaultWorkspaceSnapshot, changes vaultChanges) {
	if len(group.windows) == 0 || vaultindex.SidebarBodyCacheVersion == "" {
		return
	}
	changes.paths = slices.DeleteFunc(slices.Clone(changes.paths), func(relative string) bool { return !vaultSidebarPath(relative) })
	changes.directories = slices.DeleteFunc(slices.Clone(changes.directories), func(relative string) bool { return !vaultSidebarPath(relative) })
	if !changes.hasPaths() {
		return
	}
	if group.bodyFilename == "" {
		for app := range group.windows {
			if app.win == nil || !app.vault.HasIndexedTextVersions() {
				return
			}
			break
		}
		settings, err := preferenceFile()
		if err != nil {
			return
		}
		digest := sha256.Sum256([]byte(group.root))
		directory := filepath.Join(filepath.Dir(settings), ".vault-search", vaultindex.SidebarBodyCacheVersion)
		group.bodyFilename = filepath.Join(directory, hex.EncodeToString(digest[:])+".sqlite")
	}
	if group.bodyPending != nil {
		changes = group.bodyPending.changes.merge(changes)
	}
	group.bodyPending = &vaultBodyIndexJob{entries: next.entries, changes: changes}
	group.startBodyIndex()
}

func (group *vaultWatchGroup) startBodyIndex() {
	if group.bodyBuilding || group.bodyPending == nil || len(group.windows) == 0 || group.ctx.Err() != nil {
		return
	}
	job, filename := group.bodyPending, group.bodyFilename
	full := group.bodyCache == "" || job.changes.full || len(job.changes.directories) != 0
	group.bodyPending, group.bodyBuilding = nil, true
	go func() {
		err := group.writeBodyIndex(filename, job, full)
		if group.ctx.Err() == nil {
			group.dispatch(func() {
				group.bodyBuilding = false
				if err == nil && group.ctx.Err() == nil {
					group.bodyCache = filename
					for app := range group.windows {
						app.index.bodyCache = filename
					}
				} else if group.bodyPending != nil {
					// Reconcile next time if part of this batch could not be written.
					group.bodyPending.changes = vaultChanges{full: true}
				}
				group.startBodyIndex()
			})
		}
	}()
}

func (group *vaultWatchGroup) writeBodyIndex(filename string, job *vaultBodyIndexJob, full bool) error {
	if err := os.MkdirAll(filepath.Dir(filename), 0o700); err != nil {
		return err
	}
	vault, err := group.openVault()
	if err != nil {
		return err
	}
	defer vault.Close()
	if full {
		return vaultindex.RefreshSidebarBodyIndex(group.ctx, vault, job.entries, filename)
	}
	return vaultindex.RefreshSidebarBodyIndexPaths(group.ctx, vault, job.changes.paths, filename)
}
