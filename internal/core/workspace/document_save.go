package workspace

import (
	"path/filepath"
	"sync"
)

// Individually opened notes and Vault tabs can have separate Vault handles.
var documentSaveLocks = struct {
	sync.Mutex
	paths map[string]*documentSaveLock
}{paths: make(map[string]*documentSaveLock)}

type documentSaveLock struct {
	sync.Mutex
	users int
}

// CanonicalDocumentPath resolves aliases in the parent directory even when the
// document itself does not exist.
func CanonicalDocumentPath(path string) string {
	if path == "" {
		return ""
	}
	if parent, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		return filepath.Join(parent, filepath.Base(path))
	}
	return filepath.Clean(path)
}

func lockDocumentSave(path string) func() {
	path = CanonicalDocumentPath(path)
	documentSaveLocks.Lock()
	lock := documentSaveLocks.paths[path]
	if lock == nil {
		lock = new(documentSaveLock)
		documentSaveLocks.paths[path] = lock
	}
	lock.users++
	documentSaveLocks.Unlock()
	lock.Lock()
	return func() {
		lock.Unlock()
		documentSaveLocks.Lock()
		lock.users--
		if lock.users == 0 {
			delete(documentSaveLocks.paths, path)
		}
		documentSaveLocks.Unlock()
	}
}
