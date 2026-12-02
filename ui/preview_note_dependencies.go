package ui

import (
	"crypto/sha256"

	"cyberwriter/internal/core/workspace"
)

type previewEmbeddedNote struct {
	text string
	err  error
}

type previewNoteDependency struct {
	stamp      workspace.IndexedNoteStamp
	digest     [sha256.Size]byte
	unreadable bool
}

// The published dependency snapshot stores no note text and is safe to read
// from a Vault scan while another preview frame is being rendered.
type previewNoteDependencies struct {
	vault *workspace.Vault
	files map[string]previewNoteDependency
}

type nativePreviewNoteDependencies struct {
	*previewNoteDependencies
	stale bool // Set by the workspace and consumed by the reader on the UI thread.
}

func readPreviewNoteDependency(vault *workspace.Vault, relative string) (string, previewNoteDependency, error) {
	source, stamp, _, err := vault.ReadIndexedNote(relative, workspace.IndexedNoteStamp{})
	return source, previewNoteDependency{
		stamp: stamp, digest: sha256.Sum256([]byte(source)), unreadable: err != nil,
	}, err
}

func (res *previewResources) embeddedNoteSource(relative string) (string, error) {
	if note, ok := res.embeddedNotes[relative]; ok {
		return note.text, note.err
	}
	source, version, err := readPreviewNoteDependency(res.vault, relative)
	if res.noteDependencies == nil {
		res.noteDependencies = &previewNoteDependencies{
			vault: res.vault,
			files: make(map[string]previewNoteDependency),
		}
		res.embeddedNotes = make(map[string]previewEmbeddedNote)
	}
	res.embeddedNotes[relative] = previewEmbeddedNote{text: source, err: err}
	res.noteDependencies.files[relative] = version
	return source, err
}

type previewNoteCheck struct {
	vault   *workspace.Vault
	path    string
	version previewNoteDependency
}

func (deps *previewNoteDependencies) changed(checked map[previewNoteCheck]bool) bool {
	if deps == nil {
		return false
	}
	for relative, previous := range deps.files {
		key := previewNoteCheck{vault: deps.vault, path: relative, version: previous}
		if changed, seen := checked[key]; seen {
			if changed {
				return true
			}
			continue
		}
		source, _, unchanged, err := deps.vault.ReadIndexedNote(relative, previous.stamp)
		changed := (err != nil) != previous.unreadable ||
			err == nil && !unchanged && sha256.Sum256([]byte(source)) != previous.digest
		if checked != nil {
			checked[key] = changed
		}
		if changed {
			return true
		}
	}
	return false
}

func checkPreviewNotes(web *previewNoteDependencies, native []*nativePreviewNoteDependencies) (bool, []*nativePreviewNoteDependencies) {
	// Readers with the same snapshot of a file can share one disk check.
	var checked map[previewNoteCheck]bool
	if len(native) > 1 || len(native) == 1 && web != nil {
		checked = make(map[previewNoteCheck]bool)
	}
	webChanged := web.changed(checked)
	var changed []*nativePreviewNoteDependencies
	for _, reader := range native {
		if reader.previewNoteDependencies.changed(checked) {
			changed = append(changed, reader)
		}
	}
	return webChanged, changed
}
