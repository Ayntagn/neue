package window

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

const fileTreeBulkTrashThreshold = 50

var errFileTreeRecoveryDraft = errors.New("window: unresolved recovery draft")

type fileTreeEdit struct {
	kind       fileTreeRowKind
	parent     string
	original   string // absolute path for a rename
	initial    string
	text       string
	validation string
	focus      bool
}

type fileTreeTrashConfirmation struct {
	row   fileTreeRow
	count int
	info  os.FileInfo
}

type fileTreeUndoKind uint8

const (
	fileTreeUndoRenameNote fileTreeUndoKind = iota
	fileTreeUndoRenameFolder
	fileTreeUndoMoveNote
	fileTreeUndoMoveFolder
	fileTreeUndoTrashNote
	fileTreeUndoTrashFolder
)

type fileTreeUndoEntry struct {
	id            uint64
	info          os.FileInfo
	kind          fileTreeUndoKind
	name          string
	oldPath       string
	newPath       string
	trashedFolder vault.TrashedFolder
}

func (a *AppState) fileTreeCommandEligible(id keymap.CommandID) bool {
	ft := &a.fileTree
	switch id {
	case keymap.NewPage, keymap.NewPageInFolder, keymap.Rename, keymap.Duplicate, keymap.Trash:
		return !ft.focusSearch && !ft.filterFocused && ft.edit == nil && ft.drag == nil && ft.confirmTrash == nil
	default:
		return true
	}
}

func (a *AppState) fileTreeCommandState(id keymap.CommandID, label string) shell.VerbState {
	state := shell.VerbState{Label: label}
	switch id {
	case keymap.NewPage, keymap.NewPageInFolder, keymap.RevealInFinder:
		state.Enabled = a.ensureFileTreeVault() != ""
	case keymap.Rename, keymap.Duplicate, keymap.Trash:
		row, ok := a.selectedFileTreeRow()
		state.Enabled = ok && (id != keymap.Duplicate || row.Kind == fileTreeRowNote)
	case keymap.FindInSheet, keymap.ClosePage, keymap.ToggleFileTree, keymap.QuickOpen:
		state.Enabled = true
	}
	switch id {
	case keymap.NewPage:
		state.Label = locales.FileTreeNewNote()
	case keymap.NewPageInFolder:
		state.Label = locales.FileTreeNewFolder()
	}
	state.Enabled = state.Enabled && a.fileTreeCommandEligible(id)
	return state
}

func (a *AppState) handleFileTreeMenuCommand(id keymap.CommandID, w *mygo.Window) bool {
	return a.isFileTreeWindow(w) && a.runFileTreeCommand(id)
}

func (a *AppState) runFileTreeCommand(id keymap.CommandID) bool {
	if !a.fileTreeCommandState(id, "").Enabled {
		return false
	}
	ft := &a.fileTree
	switch id {
	case keymap.NewPage:
		a.startFileTreeCreate(fileTreeRowNote, a.fileTreeCreateParent())
	case keymap.NewPageInFolder:
		a.startFileTreeCreate(fileTreeRowFolder, a.fileTreeCreateParent())
	case keymap.Rename:
		row, _ := a.selectedFileTreeRow()
		a.startFileTreeRename(row)
	case keymap.Duplicate:
		row, _ := a.selectedFileTreeRow()
		a.fileTreeDuplicate(row)
	case keymap.Trash:
		row, _ := a.selectedFileTreeRow()
		a.requestFileTreeTrash(row)
	case keymap.FindInSheet:
		a.finishFileTreeEdit(false)
		a.setFileTreeTrashConfirmation(nil)
		ft.focusList = false
		ft.focusSearch = true
		a.markMenuDirty()
	case keymap.ClosePage, keymap.ToggleFileTree:
		a.CloseFileTree()
	case keymap.QuickOpen:
		a.finishFileTreeEdit(false)
		a.revealMainWindow(true)
		a.Shell.OpenSwitcher()
	case keymap.RevealInFinder:
		reveal := ft.vaultRoot
		if row, ok := a.selectedFileTreeRow(); ok {
			reveal = row.AbsPath
		}
		a.RevealPathInFinder(reveal)
	}
	a.redraw()
	return true
}

func (a *AppState) selectedFileTreeRow() (fileTreeRow, bool) {
	ft := &a.fileTree
	if ft.mode != fileTreeModeFiles {
		return fileTreeRow{}, false
	}
	rows := a.materializeFileTreeRows()
	if ft.selectedIdx < 0 || ft.selectedIdx >= len(rows) {
		return fileTreeRow{}, false
	}
	row := rows[ft.selectedIdx]
	return row, row.Kind == fileTreeRowNote || row.Kind == fileTreeRowFolder
}

func (a *AppState) fileTreeCreateParent() string {
	row, ok := a.selectedFileTreeRow()
	if !ok {
		return ""
	}
	if row.Kind == fileTreeRowFolder {
		return row.RelPath
	}
	return noteRelDir(row.RelPath)
}

func (a *AppState) startFileTreeCreate(kind fileTreeRowKind, parent string) {
	if a.ensureFileTreeVault() == "" {
		if kind == fileTreeRowNote {
			a.openFileTreeVaultDialog()
		}
		return
	}
	a.finishFileTreeEdit(false)
	a.prepareFileTreeEdit(parent)
	a.fileTree.edit = &fileTreeEdit{kind: kind, parent: parent, focus: true}
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) startFileTreeRename(row fileTreeRow) {
	// The same command can arrive through the native menu while its input is open.
	if a.fileTree.edit != nil && a.fileTree.edit.original == row.AbsPath {
		return
	}
	a.finishFileTreeEdit(false)
	parent := noteRelDir(row.RelPath)
	a.cancelFileTreeDrag()
	ft := &a.fileTree
	a.setFileTreeTrashConfirmation(nil)
	ft.focusSearch, ft.focusList = false, false
	ft.filterInput, ft.filterPending = ft.filterApplied, false
	name := filepath.Base(row.AbsPath)
	if row.Kind == fileTreeRowNote {
		name = fileTreeNoteStem(row.AbsPath)
	}
	ft.edit = &fileTreeEdit{
		kind: row.Kind, parent: parent, original: row.AbsPath,
		initial: name, text: name, focus: true,
	}
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) prepareFileTreeEdit(parent string) {
	ft := &a.fileTree
	a.cancelFileTreeDrag()
	a.setFileTreeTrashConfirmation(nil)
	ft.mode = fileTreeModeFiles
	ft.focusSearch, ft.focusList = false, false
	a.clearFileTreeFilter()
	a.expandFileTreeAncestors(parent)
}

func fileTreeNoteStem(path string) string {
	return strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
}

func (edit *fileTreeEdit) validate(parent string) (string, error) {
	name, err := vault.ValidateFolderName(edit.text)
	if err != nil {
		return "", err
	}
	filename := name
	if edit.kind == fileTreeRowNote {
		ext := ".md"
		if edit.original != "" {
			ext = filepath.Ext(edit.original)
		}
		filename = vault.SanitizeFilename(name) + ext
		if len(filename) > 255 {
			return "", vault.ErrFolderNameTooLong
		}
	}
	target := filepath.Join(parent, filename)
	if info, err := os.Lstat(target); err == nil {
		if original, err := os.Lstat(edit.original); err == nil && os.SameFile(original, info) {
			return name, nil
		}
		return "", os.ErrExist
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return name, nil
}

func fileTreeErrorMessage(err error) string {
	switch {
	case errors.Is(err, errFileTreeRecoveryDraft):
		return locales.FileTreeErrRecoveryDraft()
	case errors.Is(err, vault.ErrExternalConflict):
		return locales.FileTreeErrConflict()
	case errors.Is(err, os.ErrExist):
		return locales.FileTreeErrExists()
	case errors.Is(err, vault.ErrFolderNameHidden):
		return locales.FileTreeErrHidden()
	case errors.Is(err, vault.ErrFolderNameTooLong):
		return locales.FileTreeErrTooLong()
	case errors.Is(err, vault.ErrFolderNameEmpty), errors.Is(err, vault.ErrFolderNameInvalid):
		return locales.FileTreeErrInvalidChars()
	default:
		return locales.FileTreeErrFolderOpFailed()
	}
}

func (a *AppState) cancelFileTreeEdit() {
	a.fileTree.edit = nil
	a.fileTree.focusList = true
	a.markMenuDirty()
}

func (a *AppState) finishFileTreeEdit(submit bool) {
	ft := &a.fileTree
	edit := ft.edit
	if edit == nil {
		return
	}
	if edit.original != "" && edit.text == edit.initial {
		a.cancelFileTreeEdit()
		return
	}
	parent := filepath.Join(ft.vaultRoot, filepath.FromSlash(edit.parent))
	name, err := edit.validate(parent)
	if err != nil {
		if submit {
			edit.validation = fileTreeErrorMessage(err)
		} else {
			a.cancelFileTreeEdit()
		}
		return
	}

	var path string
	if edit.original != "" {
		path, err = a.renameFileTreeItem(edit, name)
	} else if edit.kind == fileTreeRowFolder {
		path, err = a.vault.mgr.CreateFolder(parent, name)
	} else {
		path, _, err = a.vault.mgr.CreateNoteInDir(parent, name, "")
	}
	if err != nil {
		if errors.Is(err, os.ErrExist) && submit {
			edit.validation = locales.FileTreeErrExists()
			return
		}
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		if !submit {
			a.cancelFileTreeEdit()
		}
		return
	}
	a.cancelFileTreeEdit()
	a.bumpVaultState()
	if edit.original != "" && ft.filterApplied != "" {
		a.selectVisibleFileTreePath(path)
	} else {
		a.selectFileTreePath(path)
	}
	if edit.original == "" && edit.kind == fileTreeRowNote {
		a.lastCreateTarget = a.vaultFolderTarget(ft.vaultRoot, "", edit.parent)
		openMode := openInPlace
		if a.stripModeEnabled() {
			openMode = openNewTab
		}
		a.fileTreeOpenRow(fileTreeRow{Kind: fileTreeRowNote, AbsPath: path}, openMode, false)
	}
	a.redraw()
}

func (a *AppState) renameFileTreeItem(edit *fileTreeEdit, name string) (string, error) {
	old := edit.original
	folder := edit.kind == fileTreeRowFolder
	defer func() { a.recomputeDiskAutosaveSchedule(time.Now(), false) }()
	if _, err := a.flushFileTreeSessions(old, folder); err != nil {
		return "", err
	}
	var path string
	kind := fileTreeUndoRenameNote
	if folder {
		move, err := a.vault.mgr.RenameFolder(old, name)
		if err != nil {
			return "", err
		}
		path = move.NewDir
		kind = fileTreeUndoRenameFolder
		if move.NewDir != move.OldDir {
			a.rebindDiskPathPrefix(move.OldDir, move.NewDir)
		}
	} else {
		canon := canonicalDiskKey(old)
		var err error
		path, _, err = a.vault.mgr.RenameNote(old, name)
		if err != nil {
			return "", err
		}
		a.rebindFileTreeNote(canon, old, path)
	}
	if path != old {
		a.recordFileTreeUndo(fileTreeUndoEntry{
			kind: kind, name: edit.initial, oldPath: old, newPath: path,
		})
	}
	return path, nil
}

// flushFileTreeSessions checks all conflicts before saving any of the affected
// notes. A failed save aborts the filesystem operation and leaves the sheets open.
func (a *AppState) flushFileTreeSessions(path string, folder bool) ([]*sheetSession, error) {
	a.waitDiskAutosaves()
	sessions := a.fileTreeSessions(path, folder)
	for _, sess := range sessions {
		if sess.diskConflict {
			return nil, vault.ErrExternalConflict
		}
	}
	for _, sess := range sessions {
		if a.isDiskSessionDirty(sess) {
			if err := a.saveDiskSession(sess); err != nil {
				return nil, err
			}
		}
	}
	return sessions, nil
}

func (a *AppState) fileTreeSessions(path string, folder bool) []*sheetSession {
	if !folder {
		if sess := a.diskSessionForPath(path); sess != nil {
			return []*sheetSession{sess}
		}
		return nil
	}
	var sessions []*sheetSession
	for _, sess := range a.diskSessions {
		if fileTreePathWithin(sess.diskPath, path) {
			sessions = append(sessions, sess)
		}
	}
	return sessions
}

func fileTreePathWithin(path, parent string) bool {
	return path == parent || strings.HasPrefix(path, parent+string(filepath.Separator))
}

func (a *AppState) rebindFileTreeNote(oldCanon, oldPath, newPath string) {
	if oldPath == newPath {
		return
	}
	a.updateOpenDiskSessionPath(oldCanon, oldPath, newPath)
	a.moveFileTreeDraft(oldCanon, canonicalDiskKey(newPath))
}

func (a *AppState) moveFileTreeDraft(oldCanon, newCanon string) {
	if oldCanon == newCanon {
		return
	}
	if ds := a.vault.mgr.DraftStore(); ds != nil {
		if draft, ok := ds.LoadDraft(oldCanon); ok {
			if existing, ok := ds.LoadDraft(newCanon); ok && !bytes.Equal(existing.Content, draft.Content) {
				return
			}
			seq := a.nextDraftSeq(newCanon)
			if written, err := a.writeDraftGuarded(ds, newCanon, seq, draft.Content, draft.BaseHash, draft.Reason); err == nil && written {
				_, _ = a.clearDiskDraft(oldCanon, sha256.Sum256(draft.Content))
			}
		}
	}
}

func (a *AppState) fileTreeDuplicate(row fileTreeRow) {
	defer func() { a.recomputeDiskAutosaveSchedule(time.Now(), false) }()
	if _, err := a.flushFileTreeSessions(row.AbsPath, false); err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return
	}
	path, _, err := a.vault.mgr.DuplicateNote(row.AbsPath)
	if err != nil {
		a.postFileTreeToast(locales.CouldntDuplicateSheet(), fileTreeToastError)
		return
	}
	a.bumpVaultState()
	a.selectFileTreePath(path)
	a.redraw()
}

func (a *AppState) fileTreePinned(row fileTreeRow) bool {
	if row.Kind == fileTreeRowFolder {
		return a.vault.mgr.IsFolderPinned(row.AbsPath)
	}
	return a.vault.mgr.IsNotePinned(row.AbsPath)
}

func (a *AppState) toggleFileTreePin(row fileTreeRow) {
	pin := !a.fileTreePinned(row)
	set := a.vault.mgr.SetNotePinned
	if row.Kind == fileTreeRowFolder {
		set = a.vault.mgr.SetFolderPinned
	}
	if err := set(row.AbsPath, pin); err != nil {
		a.postFileTreeToast(locales.CouldntPin(), fileTreeToastError)
		return
	}
	a.bumpVaultState()
	a.redraw()
}

func (a *AppState) copyFileTreeWikilink(row fileTreeRow) {
	a.writeClipboardText("[[" + a.vault.index.WikilinkTarget(row.AbsPath) + "]]")
	a.postFileTreeToast(locales.FileTreeCopiedWikilink(), fileTreeToastInfo)
}

func (a *AppState) searchInFileTreeFolder(row fileTreeRow) {
	scope := a.vaultNameForRoot(a.fileTree.vaultRoot) + "/" + row.RelPath
	a.Shell.ShowField()
	a.Shell.SetFieldQuery("$in:" + query.Literal(scope))
	a.revealMainWindow(true)
	a.redraw()
}

func (a *AppState) collapseFileTreeFolders(parent string) {
	ft := &a.fileTree
	for rel := range ft.expanded {
		if parent == "" || strings.HasPrefix(rel, parent+"/") {
			delete(ft.expanded, rel)
		}
	}
	ft.expandedRev++
	if parent == "" {
		ft.lastSyncedNote = a.activeDiskNotePath()
		ft.selectedIdx = 0
		ft.scroll.Y = 0
	}
	a.redraw()
}

func (a *AppState) fileTreeMove(row fileTreeRow, destRel string) bool {
	ft := &a.fileTree
	if !fileTreeValidDestination(row, destRel) {
		return false
	}
	defer func() { a.recomputeDiskAutosaveSchedule(time.Now(), false) }()
	folder := row.Kind == fileTreeRowFolder
	if _, err := a.flushFileTreeSessions(row.AbsPath, folder); err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return false
	}
	dest := filepath.Join(ft.vaultRoot, filepath.FromSlash(destRel))
	if info, err := os.Lstat(dest); err != nil || !info.IsDir() {
		a.postFileTreeToast(locales.FileTreeErrFolderOpFailed(), fileTreeToastError)
		return false
	}
	entry := fileTreeUndoEntry{name: row.Name, oldPath: row.AbsPath}
	var err error
	if folder {
		var move vault.FolderMove
		move, err = a.vault.mgr.MoveFolder(row.AbsPath, dest)
		if err == nil {
			a.rebindDiskPathPrefix(move.OldDir, move.NewDir)
			entry.kind, entry.newPath = fileTreeUndoMoveFolder, move.NewDir
		}
	} else {
		canon := canonicalDiskKey(row.AbsPath)
		entry.newPath, _, err = a.vault.mgr.MoveNote(row.AbsPath, dest)
		if err == nil {
			a.rebindFileTreeNote(canon, row.AbsPath, entry.newPath)
			entry.kind = fileTreeUndoMoveNote
		}
	}
	if err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return false
	}
	undoID := a.recordFileTreeUndo(entry)
	a.bumpVaultState()
	a.selectFileTreePath(entry.newPath)
	name := filepath.Base(dest)
	if destRel == "" {
		name = locales.FileTreeVaultRoot()
	}
	a.postFileTreeUndoToast(locales.FileTreeMovedTo(name), undoID)
	return true
}

func (a *AppState) requestFileTreeTrash(row fileTreeRow) {
	a.finishFileTreeEdit(false)
	if row.Kind == fileTreeRowFolder {
		info, err := os.Lstat(row.AbsPath)
		if err != nil || !info.IsDir() {
			a.postFileTreeToast(locales.FileTreeErrFolderOpFailed(), fileTreeToastError)
			return
		}
		count := 0
		err = filepath.WalkDir(row.AbsPath, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.Type().IsRegular() && isMarkdownExt(path) {
				count++
			}
			return err
		})
		if err != nil {
			a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
			return
		}
		if count >= fileTreeBulkTrashThreshold {
			a.selectFileTreePath(row.AbsPath)
			a.setFileTreeTrashConfirmation(&fileTreeTrashConfirmation{row: row, count: count, info: info})
			a.fileTree.focusSearch = false
			a.fileTree.focusList = true
			a.redraw()
			return
		}
	}
	a.trashFileTreeRow(row)
}

func (a *AppState) setFileTreeTrashConfirmation(pending *fileTreeTrashConfirmation) {
	if a.fileTree.confirmTrash != pending {
		a.fileTree.confirmTrash = pending
		a.markMenuDirty()
	}
}

func (a *AppState) confirmFileTreeTrash() {
	if pending := a.fileTree.confirmTrash; pending != nil {
		a.setFileTreeTrashConfirmation(nil)
		a.fileTree.focusList = true
		if info, err := os.Lstat(pending.row.AbsPath); err != nil || !os.SameFile(pending.info, info) {
			a.postFileTreeToast(locales.FileTreeErrFolderOpFailed(), fileTreeToastError)
			return
		}
		a.trashFileTreeRowChecked(pending.row, pending.info)
	}
}

func draftMatchesDisk(path string, content []byte) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	raw, err := os.ReadFile(path)
	return err == nil && bytes.Equal(raw, content)
}

func (a *AppState) checkDiskTrashDrafts(path string, folder bool) error {
	byPath := map[string]*sheetSession{}
	for _, sess := range a.fileTreeSessions(path, folder) {
		if sess.draftPending && !draftMatchesDisk(sess.diskPath, []byte(sess.draftContent)) {
			return errFileTreeRecoveryDraft
		}
		byPath[canonicalDiskKey(sess.diskPath)] = sess
	}
	drafts, err := a.vault.mgr.DraftStore().ListDrafts()
	if err != nil || len(drafts) == 0 {
		return err
	}
	canon := canonicalDiskKey(path)
	aliases := map[string]bool{}
	if folder {
		// A closed symlink note's draft is keyed by its target, which can lie
		// outside this subtree. Inspect the directory entries for those aliases.
		if err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
			if err == nil && d.Type()&os.ModeSymlink != 0 && isMarkdownPath(p) {
				aliases[canonicalDiskKey(p)] = true
			}
			return err
		}); err != nil {
			return err
		}
	}
	for _, draft := range drafts {
		p := draft.CanonicalPath
		if p != canon && (!folder || !fileTreePathWithin(p, canon) && !aliases[p]) && byPath[p] == nil {
			continue
		}
		if draftMatchesDisk(p, draft.Content) {
			continue
		}
		// A draft of the currently edited bytes can be flushed by the normal
		// save path. Any distinct recovery content must remain available.
		if sess := byPath[p]; sess != nil && !sess.draftPending && a.isDiskSessionDirty(sess) {
			if job, ok := a.buildDiskSaveJob(sess, vault.SaveOptions{}); ok {
				raw := job.rawBytes
				if raw == nil {
					raw, err = markdown.SerializeRoundTrip(job.snap, job.sourceMap, job.opts.Markdown)
				}
				if err == nil && bytes.Equal(raw, draft.Content) {
					continue
				}
			}
		}
		return errFileTreeRecoveryDraft
	}
	return nil
}

func (a *AppState) trashFileTreeRow(row fileTreeRow) {
	a.trashFileTreeRowChecked(row, nil)
}

func (a *AppState) trashFileTreeRowChecked(row fileTreeRow, expected os.FileInfo) {
	defer func() { a.recomputeDiskAutosaveSchedule(time.Now(), false) }()
	folder := row.Kind == fileTreeRowFolder
	a.waitDiskAutosaves()
	if err := a.checkDiskTrashDrafts(row.AbsPath, folder); err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return
	}
	sessions, err := a.flushFileTreeSessions(row.AbsPath, folder)
	if err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return
	}
	if expected != nil {
		info, err := os.Lstat(row.AbsPath)
		if err != nil || !os.SameFile(expected, info) {
			a.postFileTreeToast(locales.FileTreeErrFolderOpFailed(), fileTreeToastError)
			return
		}
	}

	entry := fileTreeUndoEntry{kind: fileTreeUndoTrashNote, name: row.Name, oldPath: row.AbsPath}
	message := locales.FileTreeTrashedNote(row.Name)
	if folder {
		entry.trashedFolder, err = a.vault.mgr.TrashFolder(row.AbsPath)
		entry.kind = fileTreeUndoTrashFolder
		message = locales.FileTreeTrashedFolder(row.Name)
		entry.newPath = entry.trashedFolder.TrashPath
	} else {
		entry.newPath, err = a.vault.mgr.TrashNote(row.AbsPath)
	}
	if err != nil {
		a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
		return
	}

	a.discardTrashedDiskSessions(sessions)
	undoID := a.recordFileTreeUndo(entry)
	a.bumpVaultState()
	a.postFileTreeUndoToast(message, undoID)
}

func (a *AppState) discardTrashedDiskSessions(sessions []*sheetSession) {
	if len(sessions) == 0 {
		return
	}
	for _, sess := range sessions {
		if err := a.Workspace.Discard(sess.page); err != nil {
			a.fail(locales.CouldntCloseSheet(), err)
			continue
		}
		sess.close()
		a.dropSession(sess.page)
	}
	a.selectMounted()
	a.Shell.RestoreDeskTree(a.Workspace.Tree())
	a.deskTreeDirty = true
}

func (a *AppState) recordFileTreeUndo(entry fileTreeUndoEntry) uint64 {
	ft := &a.fileTree
	info, err := os.Lstat(entry.newPath)
	if err != nil {
		return 0
	}
	ft.undoSeq++
	entry.id, entry.info = ft.undoSeq, info
	ft.undoStack = append(ft.undoStack, entry)
	return entry.id
}

func (a *AppState) undoFileTreeOp() { a.undoFileTreeOpID(0) }

func (a *AppState) undoFileTreeOpID(id uint64) {
	ft := &a.fileTree
	if a.vault == nil {
		return
	}
	for i := len(ft.undoStack) - 1; i >= 0; i-- {
		entry := ft.undoStack[i]
		if id != 0 && id != entry.id {
			continue
		}
		info, err := os.Lstat(entry.newPath)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || err == nil && !os.SameFile(info, entry.info) {
			ft.undoStack = slices.Delete(ft.undoStack, i, i+1)
			if id == 0 && i > 0 {
				continue
			}
			a.postFileTreeToast(locales.FileTreeErrFolderOpFailed(), fileTreeToastError)
			return
		}
		defer func() { a.recomputeDiskAutosaveSchedule(time.Now(), false) }()
		if err == nil {
			err = a.reverseFileTreeOp(entry)
		}
		if err != nil {
			a.postFileTreeToast(fileTreeErrorMessage(err), fileTreeToastError)
			return
		}
		ft.undoStack = slices.Delete(ft.undoStack, i, i+1)
		a.bumpVaultState()
		a.selectFileTreePath(entry.oldPath)
		a.postFileTreeToast(locales.FileTreeRestored(entry.name), fileTreeToastInfo)
		return
	}
}

func (a *AppState) reverseFileTreeOp(entry fileTreeUndoEntry) error {
	mgr := a.vault.mgr
	switch entry.kind {
	case fileTreeUndoTrashNote:
		return mgr.RestoreTrashedNote(entry.newPath, entry.oldPath)
	case fileTreeUndoTrashFolder:
		move, err := mgr.RestoreTrashedFolder(entry.trashedFolder)
		if err == nil {
			a.rebindDiskPathPrefix(move.OldDir, move.NewDir)
		}
		return err
	}
	folder := entry.kind == fileTreeUndoRenameFolder || entry.kind == fileTreeUndoMoveFolder
	if _, err := a.flushFileTreeSessions(entry.newPath, folder); err != nil {
		return err
	}
	if folder {
		var move vault.FolderMove
		var err error
		if entry.kind == fileTreeUndoRenameFolder {
			move, err = mgr.RenameFolder(entry.newPath, filepath.Base(entry.oldPath))
		} else {
			move, err = mgr.MoveFolder(entry.newPath, filepath.Dir(entry.oldPath))
		}
		if err == nil {
			a.rebindDiskPathPrefix(move.OldDir, move.NewDir)
		}
		return err
	}
	canon := canonicalDiskKey(entry.newPath)
	if err := mgr.MoveNoteToPath(entry.newPath, entry.oldPath); err != nil {
		return err
	}
	a.rebindFileTreeNote(canon, entry.newPath, entry.oldPath)
	return nil
}
