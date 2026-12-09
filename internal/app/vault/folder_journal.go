package vault

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type folderOp string

const (
	folderRelocate folderOp = "move"
	folderTrash    folderOp = "trash"
	folderRestore  folderOp = "restore"
)

type folderIntent struct {
	Op             folderOp
	From, To       string
	Source, Target [2]uint64
	Backup, Stage  string
	Trash          TrashedFolder
}

func folderID(path string) ([2]uint64, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return [2]uint64{}, err
	}
	if !info.IsDir() {
		return [2]uint64{}, syscall.ENOTDIR
	}
	id := fileIdentityFromInfo(info)
	if id.valid {
		return [2]uint64{id.dev, id.ino}, nil
	}
	return platformFolderID(path)
}

func (m *Manager) folderJournalPath() string {
	return filepath.Join(m.dataDir, "folder-operation.json")
}

func (m *Manager) writeFolderIntent(intent folderIntent) error {
	data, err := json.Marshal(intent)
	if err != nil {
		return err
	}
	return atomicWriteFile(m.folderJournalPath(), data, 0o600)
}

func (m *Manager) clearFolderIntent() error {
	if err := os.Remove(m.folderJournalPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return syncDir(m.dataDir)
}

// transactFolder writes intent before changing the namespace. Cross-volume
// moves retain the original in a private sibling until metadata is durable.
// Caller holds the tree write lock.
func (m *Manager) transactFolder(src, dst rootedPath, op folderOp, trash TrashedFolder) error {
	unlock, err := lockStateFile(m.folderJournalPath()+".lock", true)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.replayFolderIntent(); err != nil {
		return err
	}

	sourceID, err := folderID(src.path())
	if err != nil {
		return err
	}
	intent := folderIntent{Op: op, From: src.path(), To: dst.path(), Source: sourceID, Target: sourceID, Trash: trash}
	if err := m.writeFolderIntent(intent); err != nil {
		return err
	}

	var backup rootedPath
	err = renameFolderRooted(src, dst, op == folderRelocate)
	if errors.Is(err, syscall.EXDEV) {
		backup, err = m.transferFolderAcrossVolumes(src, dst, &intent)
	}
	if err != nil {
		// A failed transfer leaves the original at src.
		_ = m.clearFolderIntent()
		return err
	}
	syncMoveParents(src, dst)
	m.treeGen++

	if err := m.applyFolderIntent(intent); err != nil {
		var rollbackErr error
		if backup.dir == nil {
			rollbackErr = renameFolderRooted(dst, src, op == folderRelocate)
		} else {
			rollbackErr = renameRooted(backup, src)
			if rollbackErr == nil {
				_ = removeFolderCopy(dst, intent.Target)
				_ = backup.dir.Remove(filepath.Dir(backup.name))
			}
		}
		if rollbackErr != nil {
			return errors.Join(err, fmt.Errorf("vault: roll back folder move: %w", rollbackErr))
		}
		syncMoveParents(dst, src)
		_ = m.clearFolderIntent()
		return err
	}
	if backup.dir != nil {
		if err := removeFolderCopy(backup, intent.Source); err != nil {
			return nil // Startup can retry cleaning up the retained original.
		}
		_ = backup.dir.Remove(filepath.Dir(backup.name))
	}
	_ = m.clearFolderIntent()
	return nil
}

func renameFolderRooted(src, dst rootedPath, allowAlias bool) error {
	err := renameRooted(src, dst)
	if !allowAlias || !errors.Is(err, os.ErrExist) || src.dir.Name() != dst.dir.Name() {
		return err
	}
	// On a case-insensitive filesystem a case-only rename names the same entry.
	oldInfo, oldErr := src.dir.Lstat(src.name)
	newInfo, newErr := src.dir.Lstat(dst.name)
	if oldErr == nil && newErr == nil && os.SameFile(oldInfo, newInfo) {
		return src.dir.Rename(src.name, dst.name)
	}
	return err
}

func (m *Manager) transferFolderAcrossVolumes(src, dst rootedPath, intent *folderIntent) (rootedPath, error) {
	stage, err := newTransferDir(dst.dir)
	if err != nil {
		return rootedPath{}, err
	}
	defer stage.dir.RemoveAll(stage.name)
	copy, err := stageFolderCopy(src, stage)
	if err != nil {
		return rootedPath{}, err
	}
	backupDir, err := newTransferDir(src.dir)
	if err != nil {
		return rootedPath{}, err
	}
	defer backupDir.dir.Remove(backupDir.name) // Empty until the source is moved.
	backup := rootedPath{src.dir, filepath.Join(backupDir.name, "tree")}
	intent.Backup = backup.path()
	intent.Stage = copy.path()
	intent.Target, err = folderID(copy.path())
	if err != nil {
		return rootedPath{}, err
	}
	if err := m.writeFolderIntent(*intent); err != nil {
		return rootedPath{}, err
	}
	if err := renameRooted(copy, dst); err != nil {
		return rootedPath{}, err
	}
	_ = syncDir(dst.dir.Name())
	if err := renameRooted(src, backup); err != nil {
		_ = removeFolderCopy(dst, intent.Target)
		return rootedPath{}, err
	}
	_ = syncDir(backupDir.path())
	return backup, nil
}

func removeFolderCopy(p rootedPath, owned [2]uint64) error {
	got, err := folderID(p.path())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || got != owned {
		return fmt.Errorf("vault: folder changed during operation: %s", p.path())
	}
	return p.dir.RemoveAll(p.name)
}

// replayFolderIntent is idempotent. The recorded identity distinguishes the
// moved tree from a replacement created at either endpoint after a crash.
func (m *Manager) replayFolderIntent() error {
	data, err := os.ReadFile(m.folderJournalPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var intent folderIntent
	if err := json.Unmarshal(data, &intent); err != nil {
		return err
	}
	from, fromErr := folderID(intent.From)
	to, toErr := folderID(intent.To)
	// A case-only rename can resolve both spellings to the same inode. Check
	// which name is actually present in the parent directory.
	if fromErr == nil && from == intent.Source && toErr == nil && to == intent.Target && from == to {
		entries, err := os.ReadDir(filepath.Dir(intent.To))
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Name() == filepath.Base(intent.To) {
				fromErr = os.ErrNotExist
				break
			}
		}
	}
	if toErr == nil && to == intent.Target && (fromErr != nil || from != intent.Source) {
		if err := m.applyFolderIntent(intent); err != nil {
			return err
		}
		if err := cleanupFolderTransfer(intent.Backup, intent.Source); err != nil {
			return err
		}
	} else if fromErr != nil || from != intent.Source {
		return fmt.Errorf("vault: could not locate the tree for interrupted %s of %s", intent.Op, intent.From)
	}
	if err := cleanupFolderTransfer(intent.Stage, intent.Target); err != nil {
		return err
	}
	return m.clearFolderIntent()
}

func cleanupFolderTransfer(path string, owned [2]uint64) error {
	if path == "" {
		return nil
	}
	parent := filepath.Dir(path)
	if filepath.Base(path) != "tree" || !strings.HasPrefix(filepath.Base(parent), ".tmp-folder-") {
		return ErrFolderOutsideRoot
	}
	root, err := openFolderPath(parent, parent, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := removeFolderCopy(rootedPath{root, "tree"}, owned); err != nil {
		return err
	}
	return os.Remove(parent)
}
