//go:build !unix

package cli

import (
	"path/filepath"
	"sync"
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

func lockNotePath(dataDir, canonPath string) (func(), error) {
	canon := canonicalLockPath(canonPath)
	key := filepath.Join(dataDir, "locks") + "\x00" + sha256Hex([]byte(canon))
	mu := getInProcNoteMutex(key)
	mu.Lock()
	var once sync.Once
	return func() { once.Do(mu.Unlock) }, nil
}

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
