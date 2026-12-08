package vault

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// DeltaOp describes the kind of filesystem change reported by WatchVault.
type DeltaOp string

const (
	DeltaCreate DeltaOp = "create"
	DeltaWrite  DeltaOp = "write"
	DeltaRemove DeltaOp = "remove"
	DeltaRename DeltaOp = "rename"
	DeltaRescan DeltaOp = "rescan"
)

// WatchDelta is one normalized filesystem change inside a mounted vault.
type WatchDelta struct {
	VaultRoot string
	Path      string // absolute path
	OldPath   string // absolute previous path for DeltaRename
	Op        DeltaOp
	IsDir     bool
}

// Watcher abstracts recursive directory watching (backed by mygo.WatchFiles by
// default, and replaceable in tests).
type Watcher interface {
	Watch(ctx context.Context, root string, onDelta func([]WatchDelta)) (stop func() error, err error)
}

// WatchVault starts watching a mounted vault root for Markdown/folder changes
// and delivers batched deltas to onDelta until ctx is cancelled or stop is
// called.
func (m *Manager) WatchVault(ctx context.Context, root string, onDelta func([]WatchDelta)) (func() error, error) {
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	w := m.watcher
	m.mu.RUnlock()
	if w == nil {
		w = mygoWatcher{}
	}
	return w.Watch(ctx, abs, onDelta)
}

type mygoWatcher struct{}

func (mygoWatcher) Watch(ctx context.Context, root string, onDelta func([]WatchDelta)) (func() error, error) {
	wctx, cancel := context.WithCancel(ctx)
	fw, err := mygo.WatchFiles(wctx, root, mygo.FileWatchOptions{
		Recursive: true,
		Ignore:    ignoreVaultPath,
		Debounce:  50 * time.Millisecond,
		MaxDelay:  300 * time.Millisecond,
	})
	if err != nil {
		cancel()
		return nil, err
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			events, err := fw.Next(wctx)
			if err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return
				}
				return
			}
			if len(events) == 0 || onDelta == nil {
				continue
			}
			deltas := make([]WatchDelta, 0, len(events))
			for _, ev := range events {
				d := WatchDelta{
					VaultRoot: root,
					Path:      joinWatchPath(root, ev.Path),
					IsDir:     ev.IsDir,
					Op:        mapMyGoOp(ev.Op),
				}
				if ev.OldPath != "" {
					d.OldPath = joinWatchPath(root, ev.OldPath)
				}
				deltas = append(deltas, d)
			}
			onDelta(deltas)
		}
	}()

	stop := func() error {
		cancel()
		err := fw.Close()
		<-done
		return err
	}
	return stop, nil
}

func mapMyGoOp(op mygo.FileOp) DeltaOp {
	switch op {
	case mygo.FileCreate:
		return DeltaCreate
	case mygo.FileWrite:
		return DeltaWrite
	case mygo.FileRemove:
		return DeltaRemove
	case mygo.FileRename:
		return DeltaRename
	default:
		return DeltaRescan
	}
}

func joinWatchPath(root, rel string) string {
	if rel == "" || rel == "." {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

// ignoreVaultPath skips hidden metadata directories, build artifacts, and temp
// swap files when scanning or watching a vault.
func ignoreVaultPath(rel string, isDir bool) bool {
	if rel == "" || rel == "." {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, seg := range parts {
		if seg == "" {
			continue
		}
		if strings.HasPrefix(seg, ".") {
			return true
		}
		if isDir {
			switch seg {
			case "node_modules", ".git", ".obsidian", ".trash":
				return true
			}
		}
	}
	base := parts[len(parts)-1]
	if !isDir && (strings.HasPrefix(base, ".tmp-") || strings.HasSuffix(base, "~")) {
		return true
	}
	return false
}
