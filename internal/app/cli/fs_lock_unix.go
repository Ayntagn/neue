//go:build unix

package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

var (
	noteLockTableMu sync.Mutex
	noteLockTable   = map[string]*sync.Mutex{}
)

func getInProcNoteMutex(key string) *sync.Mutex {
	noteLockTableMu.Lock()
	defer noteLockTableMu.Unlock()
	m, ok := noteLockTable[key]
	if !ok {
		m = &sync.Mutex{}
		noteLockTable[key] = m
	}
	return m
}

// canonicalLockPath resolves symlinks along p (or its parent directory if p
// does not exist yet) so aliases to the same underlying file share one lock.
func canonicalLockPath(p string) string {
	abs := filepath.Clean(p)
	if a, err := filepath.Abs(abs); err == nil {
		abs = filepath.Clean(a)
	}
	if ev, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(ev)
	}
	if evDir, err := filepath.EvalSymlinks(filepath.Dir(abs)); err == nil {
		return filepath.Join(filepath.Clean(evDir), filepath.Base(abs))
	}
	return abs
}

// lockNotePath acquires an exclusive in-process + cross-process advisory file
// lock (syscall.Flock) for canonPath under <dataDir>/locks/<sha256>.lock with
// a private 0700 locks directory. Call the returned unlock func via defer.
func lockNotePath(dataDir, canonPath string) (func(), error) {
	canon := canonicalLockPath(canonPath)
	hash := sha256Hex([]byte(canon))

	locksDir := filepath.Join(dataDir, "locks")
	if err := os.MkdirAll(locksDir, 0o700); err != nil {
		return nil, fmt.Errorf("create locks dir %s: %w", locksDir, err)
	}
	if info, err := os.Lstat(locksDir); err == nil && info.IsDir() && info.Mode().Perm() != 0o700 {
		_ = os.Chmod(locksDir, 0o700)
	}

	inProcKey := locksDir + "\x00" + hash
	inProcMu := getInProcNoteMutex(inProcKey)
	inProcMu.Lock()

	lockFilePath := filepath.Join(locksDir, hash+".lock")
	f, err := os.OpenFile(lockFilePath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		inProcMu.Unlock()
		return nil, fmt.Errorf("open note lock %s: %w", lockFilePath, err)
	}
	for {
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
			if errors.Is(err, syscall.EINTR) {
				continue
			}
			_ = f.Close()
			inProcMu.Unlock()
			return nil, fmt.Errorf("flock %s: %w", lockFilePath, err)
		}
		break
	}

	var once sync.Once
	unlock := func() {
		once.Do(func() {
			_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
			_ = f.Close()
			inProcMu.Unlock()
		})
	}
	return unlock, nil
}

// lockTwoNotePaths acquires exclusive locks for pathA and pathB in canonical
// lexicographical order to prevent deadlocks during concurrent moves/writes.
func lockTwoNotePaths(dataDir, pathA, pathB string) (func(), error) {
	ca := canonicalLockPath(pathA)
	cb := canonicalLockPath(pathB)
	if ca == cb {
		return lockNotePath(dataDir, ca)
	}
	if ca > cb {
		ca, cb = cb, ca
	}
	unlockA, err := lockNotePath(dataDir, ca)
	if err != nil {
		return nil, err
	}
	unlockB, err := lockNotePath(dataDir, cb)
	if err != nil {
		unlockA()
		return nil, err
	}
	return func() {
		unlockB()
		unlockA()
	}, nil
}
