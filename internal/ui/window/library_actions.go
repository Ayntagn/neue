package window

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/library"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
)

// trashedDiskNote remembers a disk note moved to dataDir/trash/ so Undo can
// restore it back to its exact original path and re-index it.
type trashedDiskNote struct {
	trashedPath string
	origPath    string
}

func (a *AppState) vaultDirForGroup(group string) (string, bool) {
	if root, ok := strings.CutPrefix(group, vaultGroupPrefix); ok && root != "" {
		return root, true
	}
	if root, folder, ok := parseVaultFolderID(group); ok {
		return filepath.Join(root, filepath.FromSlash(folder)), true
	}
	return "", false
}

// NewSheet is part of shell.Library: an empty sheet at index in a group,
// the Inbox for none, opened alongside the sheets open. When group is a
// mounted Vault or vault subfolder, creates a real .md file on disk and opens
// it immediately.
func (a *AppState) NewSheet(group string, index int) {
	if targetDir, isVault := a.vaultDirForGroup(group); isVault && a.vault != nil {
		createdPath, _, err := a.vault.mgr.CreateNoteInDir(targetDir, locales.Untitled(), "")
		if err != nil {
			a.fail(locales.CouldntCreateSheet(), err)
			return
		}
		if _, err := a.OpenDiskFile(createdPath, false); err != nil {
			a.fail(locales.CouldntCreateSheet(), err)
		}
		return
	}
	target := groupOf(group)
	if target == 0 || a.library.GroupInTrash(target) {
		target = library.Inbox
	}
	id, err := a.Workspace.NewPage()
	if err != nil {
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	session, ok := a.sessions[id]
	if !ok {
		err = errors.New("new page has no session")
	} else {
		err = a.library.AddSheetAt(library.SheetID(session.key), target, time.Now(), index)
	}
	if err != nil {
		err = a.discardUnfiledPage(id, err)
		a.selectMounted()
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	if a.fresh == nil {
		a.fresh = map[workspace.PageID]bool{}
	}
	a.fresh[id] = true
	a.selectMounted()
	a.libraryChanged()
}

// OpenSheet is part of shell.Library: a sheet opens in place of the one
// in front, or alongside the sheets open when asked; one already open is
// brought forward.
func (a *AppState) OpenSheet(name string, alongside bool) {
	if strings.HasPrefix(name, diskSheetPrefix) {
		if path, ok := a.diskPathForSheetID(name); ok {
			if _, err := a.OpenDiskFile(path, alongside); err != nil {
				a.fail(locales.CouldntOpenSheet(), err)
			}
		}
		return
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return
	}
	open := a.Workspace.OpenInPlace
	if alongside {
		open = a.Workspace.Open
	}
	if err := open(session.page); err != nil {
		a.fail(locales.CouldntOpenSheet(), err)
		return
	}
	a.selectMounted()
}

// CreateNamedNoteInDir creates a new Markdown note inside dir using the exact
// user-supplied title (sanitized by vault.Manager.CreateNoteInDir), opens it
// onto the Desk in the requested mode, and returns its absolute path.
func (a *AppState) CreateNamedNoteInDir(dir, title string, mode diskOpenMode) (string, error) {
	if a == nil {
		return "", errors.New("window: app state is unavailable")
	}
	vb, err := a.ensureVault()
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(title)
	if name == "" {
		name = locales.Untitled()
	}
	createdPath, _, err := vb.mgr.CreateNoteInDir(dir, name, "")
	if err != nil {
		return "", err
	}
	if _, err := a.openDiskFileWithMode(createdPath, mode); err != nil {
		return createdPath, err
	}
	return createdPath, nil
}

// DuplicateSheet is part of shell.Library: a copy of the sheet as it is
// now, filed just after it.
func (a *AppState) DuplicateSheet(name string) string {
	if path, isDisk := a.diskPathForSheetID(name); isDisk && a.vault != nil {
		a.waitDiskAutosaves()
		if sess := a.diskSessionForPath(path); sess != nil {
			if sess.diskConflict {
				a.fail(locales.CouldntDuplicateSheet(), &PendingConflictError{
					Path:  sess.diskPath,
					Page:  sess.page,
					Cause: vault.ErrExternalConflict,
				})
				return ""
			}
			if a.isDiskSessionDirty(sess) {
				if err := a.saveDiskSession(sess); err != nil {
					a.fail(locales.CouldntDuplicateSheet(), err)
					return ""
				}
			}
		}
		newPath, _, err := a.vault.mgr.DuplicateNote(path)
		if err != nil {
			a.fail(locales.CouldntDuplicateSheet(), err)
			return ""
		}
		a.bumpVaultState()
		return a.diskSheetID(newPath)
	}
	source, ok := a.sessionOf(name)
	if !ok {
		return ""
	}
	sheet, ok := a.library.Sheet(library.SheetID(source.key))
	if !ok {
		return ""
	}
	id, err := a.Workspace.CreatePageFrom(func(id workspace.PageID) (workspace.Session, error) {
		return a.newSession(id, source.summary), nil
	})
	if err != nil {
		a.fail(locales.CouldntDuplicateSheet(), err)
		return ""
	}
	copied := library.SheetID(a.sessions[id].key)
	siblings := a.library.Sheets(sheet.Group)
	position := len(siblings)
	for index, sibling := range siblings {
		if sibling.ID == sheet.ID {
			position = index + 1
			break
		}
	}
	if err := a.library.AddSheetAt(copied, sheet.Group, time.Now(), position); err != nil {
		err = a.discardUnfiledPage(id, err)
		a.selectMounted()
		a.fail(locales.CouldntDuplicateSheet(), err)
		return ""
	}
	a.libraryChanged()
	return sheetName(id)
}

func (a *AppState) discardUnfiledPage(id workspace.PageID, cause error) error {
	if err := a.Workspace.Discard(id); err != nil {
		return errors.Join(cause, fmt.Errorf("discard unfiled page: %w", err))
	}
	if session, ok := a.sessions[id]; ok {
		session.close()
	}
	a.dropSession(id)
	return cause
}

// RenameSheet renames a disk-backed Markdown sheet on disk (preserving its
// PageKey and migrating pins, open session state, and index entries).
func (a *AppState) RenameSheet(name, newName string) bool {
	path, isDisk := a.diskPathForSheetID(name)
	if !isDisk || a.vault == nil {
		return false
	}
	a.waitDiskAutosaves()
	if sess := a.diskSessionForPath(path); sess != nil {
		if sess.diskConflict {
			a.fail(locales.CouldntRunCommand(), &PendingConflictError{
				Path:  sess.diskPath,
				Page:  sess.page,
				Cause: vault.ErrExternalConflict,
			})
			return false
		}
		if a.isDiskSessionDirty(sess) {
			if err := a.saveDiskSession(sess); err != nil {
				a.fail(locales.CouldntRunCommand(), err)
				return false
			}
		}
	}
	oldCanon := canonicalDiskKey(path)
	newPath, _, err := a.vault.mgr.RenameNote(path, newName)
	if err != nil {
		a.fail(locales.CouldntRunCommand(), err)
		return false
	}
	a.updateOpenDiskSessionPath(oldCanon, path, newPath)
	a.bumpVaultState()
	return true
}

func (a *AppState) updateOpenDiskSessionPath(oldCanon, oldPath, newPath string) {
	sess := a.diskSessionForPath(oldPath)
	if sess == nil && oldCanon != "" {
		sess = a.diskSessions[oldCanon]
	}
	if sess == nil {
		return
	}
	if sess.diskCanonicalPath != "" {
		delete(a.diskSessions, sess.diskCanonicalPath)
	}
	delete(a.diskSessions, oldPath)
	if oldCanon != "" {
		delete(a.diskSessions, oldCanon)
	}
	sess.diskPath = newPath
	sess.diskCanonicalPath = canonicalDiskKey(newPath)
	if a.diskSessions == nil {
		a.diskSessions = map[string]*sheetSession{}
	}
	a.diskSessions[sess.diskCanonicalPath] = sess
	stem := strings.TrimSuffix(filepath.Base(newPath), filepath.Ext(newPath))
	if sess.summary.Title == "" || sess.summary.Title == strings.TrimSuffix(filepath.Base(oldPath), filepath.Ext(oldPath)) {
		sess.summary.Title = stem
	}
	a.deskTreeDirty = true
}

// MoveSheet is part of shell.Library.
func (a *AppState) MoveSheet(name, group string, index int) bool {
	if path, isDisk := a.diskPathForSheetID(name); isDisk && a.vault != nil {
		targetDir, isVault := a.vaultDirForGroup(group)
		if !isVault {
			return false
		}
		a.waitDiskAutosaves()
		if sess := a.diskSessionForPath(path); sess != nil {
			if sess.diskConflict {
				a.fail(locales.CouldntMoveSheet(), &PendingConflictError{
					Path:  sess.diskPath,
					Page:  sess.page,
					Cause: vault.ErrExternalConflict,
				})
				return false
			}
			if a.isDiskSessionDirty(sess) {
				if err := a.saveDiskSession(sess); err != nil {
					a.fail(locales.CouldntMoveSheet(), err)
					return false
				}
			}
		}
		oldCanon := canonicalDiskKey(path)
		newPath, _, err := a.vault.mgr.MoveNote(path, targetDir)
		if err != nil {
			a.fail(locales.CouldntMoveSheet(), err)
			return false
		}
		a.updateOpenDiskSessionPath(oldCanon, path, newPath)
		a.bumpVaultState()
		return true
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return false
	}
	target := groupOf(group)
	sheet, _ := a.library.Sheet(library.SheetID(session.key))
	if err := a.library.MoveSheet(sheet.ID, target, index); err != nil {
		a.fail(locales.CouldntMoveSheet(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// Pin is part of shell.Library.
func (a *AppState) Pin(id string, pinned bool) bool {
	var err error
	if group, ok := strings.CutPrefix(id, "group:"); ok {
		if a.vault != nil {
			if root, isVault := strings.CutPrefix(group, vaultGroupPrefix); isVault {
				if err := a.vault.mgr.SetVaultPinned(root, pinned); err != nil {
					a.fail(locales.CouldntPin(), err)
					return false
				}
				a.bumpVaultState()
				return true
			}
			if root, folder, isFolder := parseVaultFolderID(group); isFolder {
				absDir := filepath.Join(root, filepath.FromSlash(folder))
				if err := a.vault.mgr.SetFolderPinned(absDir, pinned); err != nil {
					a.fail(locales.CouldntPin(), err)
					return false
				}
				a.bumpVaultState()
				return true
			}
		}
		err = a.library.PinGroup(groupOf(group), pinned)
	} else if name, ok := strings.CutPrefix(id, "sheet:"); ok {
		if path, isDisk := a.diskPathForSheetID(name); isDisk && a.vault != nil {
			if err := a.vault.mgr.SetNotePinned(path, pinned); err != nil {
				a.fail(locales.CouldntPin(), err)
				return false
			}
			a.bumpVaultState()
			return true
		}
		session, open := a.sessionOf(name)
		if !open {
			return false
		}
		err = a.library.PinSheet(library.SheetID(session.key), pinned)
	} else {
		return false
	}
	if err != nil {
		a.fail(locales.CouldntPin(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// TrashSheet is part of shell.Library: the sheet goes to the trash and
// closes. Disk-backed notes flush pending edits first, move safely into
// dataDir/trash/ with an Undo toast, and only close/drop the open session after
// TrashNote succeeds.
func (a *AppState) TrashSheet(name string) bool {
	if path, isDisk := a.diskPathForSheetID(name); isDisk && a.vault != nil {
		a.waitDiskAutosaves()
		if err := a.checkDiskTrashDrafts(path, false); err != nil {
			a.Notices.Post(Notice{Kind: NoticeWarning, Title: fileTreeErrorMessage(err)})
			a.recomputeDiskAutosaveSchedule(time.Now(), false)
			return false
		}
		sess := a.diskSessionForPath(path)
		if sess != nil {
			if sess.diskConflict {
				a.fail(locales.CouldntMoveSheetToTrash(), &PendingConflictError{
					Path:  sess.diskPath,
					Page:  sess.page,
					Cause: vault.ErrExternalConflict,
				})
				a.recomputeDiskAutosaveSchedule(time.Now(), false)
				return false
			}
			if a.isDiskSessionDirty(sess) {
				if err := a.saveDiskSession(sess); err != nil {
					a.fail(locales.CouldntMoveSheetToTrash(), err)
					a.recomputeDiskAutosaveSchedule(time.Now(), false)
					return false
				}
			}
		}
		trashedPath, err := a.vault.mgr.TrashNote(path)
		if err != nil {
			a.fail(locales.CouldntMoveSheetToTrash(), err)
			a.recomputeDiskAutosaveSchedule(time.Now(), false)
			return false
		}
		if sess != nil {
			a.discardTrashedDiskSessions([]*sheetSession{sess})
		}
		if a.diskTrashed == nil {
			a.diskTrashed = map[string]trashedDiskNote{}
		}
		rec := trashedDiskNote{trashedPath: trashedPath, origPath: path}
		a.diskTrashed[name] = rec
		stable := a.vault.mgr.StableID(path)
		a.diskTrashed[stable] = rec
		undoKey := name
		if a.Notices != nil {
			a.Notices.Post(Notice{
				ID:     "disk.trash:" + stable,
				Kind:   NoticeInfo,
				Title:  locales.DiskMovedToTrash(),
				Action: locales.Undo(),
				OnAction: func() {
					a.RestoreSheet(undoKey)
				},
			})
		}
		a.bumpVaultState()
		a.recomputeDiskAutosaveSchedule(time.Now(), false)
		return true
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return false
	}
	if err := a.library.TrashSheet(library.SheetID(session.key), time.Now()); err != nil {
		a.fail(locales.CouldntMoveSheetToTrash(), err)
		return false
	}
	a.closeSheets([]*sheetSession{session})
	a.libraryChanged()
	return true
}

// RestoreSheet is part of shell.Library.
func (a *AppState) RestoreSheet(name string) bool {
	if a.vault != nil && a.diskTrashed != nil {
		if rec, ok := a.diskTrashed[name]; ok {
			if err := a.vault.mgr.RestoreTrashedNote(rec.trashedPath, rec.origPath); err != nil {
				a.fail(locales.CouldntRunCommand(), err)
				return false
			}
			delete(a.diskTrashed, name)
			delete(a.diskTrashed, a.vault.mgr.StableID(rec.origPath))
			a.bumpVaultState()
			return true
		}
	}
	session, ok := a.sessionOf(name)
	if !ok {
		return false
	}
	if err := a.library.RestoreSheet(library.SheetID(session.key)); err != nil {
		a.fail(locales.CouldntRunCommand(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// DeleteSheet is part of shell.Library: the sheet is gone for good. The
// field asks first.
func (a *AppState) DeleteSheet(name string) {
	session, ok := a.sessionOf(name)
	if !ok {
		return
	}
	if err := a.library.DeleteSheet(library.SheetID(session.key)); err != nil {
		a.fail(locales.CouldntDeleteSheet(), err)
		return
	}
	a.discard([]library.SheetID{library.SheetID(session.key)})
}

// NewGroup is part of shell.Library.
func (a *AppState) NewGroup(parent string, index int) string {
	id, err := a.library.AddGroupAt(groupOf(parent), locales.UntitledGroup(), index)
	if err != nil {
		a.fail(locales.CouldntCreateGroup(), err)
		return ""
	}
	// A group starts in Halo, the accent of a page in no group.
	_ = a.library.StyleGroup(id, "", shell.TintHalo)
	a.libraryChanged()
	return groupName(id)
}

// NewSmartGroup is part of shell.Library.
func (a *AppState) NewSmartGroup(name, query string) string {
	id, err := a.library.AddSmartGroupAt(0, name, query, shell.Last)
	if err != nil {
		a.fail(locales.CouldntSaveSearch(), err)
		return ""
	}
	a.libraryChanged()
	return groupName(id)
}

// RenameGroup is part of shell.Library.
func (a *AppState) RenameGroup(id, name string) bool {
	if err := a.library.RenameGroup(groupOf(id), name); err != nil {
		a.fail(locales.CouldntRunCommand(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// StyleGroup is part of shell.Library.
func (a *AppState) StyleGroup(id, icon string, color int) bool {
	if err := a.library.StyleGroup(groupOf(id), icon, uint8(max(0, min(color, 255)))); err != nil {
		a.fail(locales.CouldntChangeSetting(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// KeepAsList is part of shell.Library.
func (a *AppState) KeepAsList(id string, listed bool) bool {
	if err := a.library.KeepAsList(groupOf(id), listed); err != nil {
		a.fail(locales.CouldntChangeSetting(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// MoveGroup is part of shell.Library.
func (a *AppState) MoveGroup(id, parent string, index int) bool {
	if err := a.library.MoveGroup(groupOf(id), groupOf(parent), index); err != nil {
		a.fail(locales.CouldntMoveGroup(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// TrashGroup is part of shell.Library: the group goes to the trash with all
// it holds, which close.
func (a *AppState) TrashGroup(id string) bool {
	group := groupOf(id)
	if err := a.library.TrashGroup(group, time.Now()); err != nil {
		a.fail(locales.CouldntMoveGroupToTrash(), err)
		return false
	}
	var closing []*sheetSession
	for _, session := range a.sessions {
		if a.library.SheetInTrash(library.SheetID(session.key)) {
			closing = append(closing, session)
		}
	}
	a.closeSheets(closing)
	a.libraryChanged()
	return true
}

// RestoreGroup is part of shell.Library.
func (a *AppState) RestoreGroup(id string) bool {
	if err := a.library.RestoreGroup(groupOf(id)); err != nil {
		a.fail(locales.CouldntMoveGroup(), err)
		return false
	}
	a.libraryChanged()
	return true
}

// DeleteGroup is part of shell.Library: the group and all it holds are
// gone for good. The field asks first.
func (a *AppState) DeleteGroup(id string) {
	deleted, err := a.library.DeleteGroup(groupOf(id))
	if err != nil {
		a.fail(locales.CouldntDeleteGroup(), err)
		return
	}
	a.discard(deleted)
}

// EmptyTrash is part of shell.Library: everything in the trash is gone for
// good. The field asks first.
func (a *AppState) EmptyTrash() {
	a.discard(a.library.EmptyTrash())
}

// discard lets deleted sheets' pages go, from the workspace and the disk.
func (a *AppState) discard(sheets []library.SheetID) {
	for _, sheet := range sheets {
		session, ok := a.sessionFor(sheet)
		if !ok {
			continue
		}
		if err := a.Workspace.Discard(session.page); err != nil {
			a.fail(locales.CouldntDeleteSheet(), err)
			continue
		}
		session.close()
		a.dropSession(session.page)
		if a.notebook != nil && !a.notebook.closed {
			a.notebook.saver.Delete(storage.PageKey(sheet))
		}
	}
	a.selectMounted()
	a.libraryChanged()
}

// closeSheets closes the sessions' sheets that are open.
func (a *AppState) closeSheets(sessions []*sheetSession) {
	for _, session := range sessions {
		a.retireFloatingPage(session.page)
		if err := a.Workspace.ClosePage(session.page); err != nil {
			a.fail(locales.CouldntCloseSheet(), err)
		}
	}
	a.selectMounted()
}

// fail tells the user what could not be done, and why. It is safe from
// any goroutine.
func (a *AppState) fail(title string, err error) {
	a.Notices.Report(title, err)
}

var _ shell.Library = (*AppState)(nil)
