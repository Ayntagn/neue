package window

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/caelyreth/incipit/internal/app/vault"
)

const (
	vaultGroupPrefix       = "vault:"
	vaultFolderGroupPrefix = "vaultfolder:"
	looseGroupID           = "loose"
	diskSheetPrefix        = "disk:"
)

type queuedVaultBatch struct {
	root   string
	gen    uint64
	deltas []vault.WatchDelta
}

// vaultBridge connects AppState to internal/app/vault (Manager, VaultIndex,
// Rust NativeFastBackend, and WatchVault filesystem watchers).
type vaultBridge struct {
	mu          sync.Mutex
	dataDir     string
	mgr         *vault.Manager
	index       *vault.VaultIndex
	backend     *vault.NativeFastBackend
	watchCtx    context.Context
	watchCancel context.CancelFunc
	watchers    map[string]func() error
	rootGen     map[string]uint64
	genSeq      uint64
	rev         uint64
	closed      bool

	// Nonblocking watcher delivery queue (P1-6): watcher goroutines push tagged
	// delta batches here and trigger wakeNonBlocking(); the UI thread drains
	// them in View() and FlushPending(), eliminating UI-thread shutdown deadlocks.
	pendingMu sync.Mutex
	pending   []queuedVaultBatch

	// Background initial vault scan state: allows app startup to open the window
	// immediately and populate large (10,000+ note) vaults asynchronously.
	bgWg         sync.WaitGroup
	bgIndexDirty atomic.Bool
	bgDeferred   bool
}

// InitVault initializes (or re-initializes) the local vault manager, index,
// and Rust fast backend synchronously using dataDir to store vaults.json metadata.
func (a *AppState) InitVault(dataDir string) error {
	return a.initVault(dataDir, false)
}

// InitVaultDeferred initializes the vault manager and restores persisted desk
// sheets immediately, deferring full multi-thousand-note vault indexing to
// StartBackgroundVaultIndex() so the window appears without waiting for disk scans.
func (a *AppState) InitVaultDeferred(dataDir string) error {
	return a.initVault(dataDir, true)
}

func (a *AppState) initVault(dataDir string, deferIndex bool) error {
	if a == nil {
		return nil
	}
	if a.vault != nil {
		a.closeVault()
	}
	if strings.TrimSpace(dataDir) == "" {
		dir, err := os.MkdirTemp("", "object-na-vault-*")
		if err != nil {
			return err
		}
		dataDir = dir
	}
	mgr, err := vault.NewManager(dataDir)
	if err != nil {
		return err
	}
	idx := vault.NewIndex(mgr)
	backend := vault.NewNativeFastBackend(mgr)
	idx.SetFastBackend(backend)

	ctx, cancel := context.WithCancel(context.Background())
	vb := &vaultBridge{
		dataDir:     dataDir,
		mgr:         mgr,
		index:       idx,
		backend:     backend,
		watchCtx:    ctx,
		watchCancel: cancel,
		watchers:    map[string]func() error{},
		rootGen:     map[string]uint64{},
		bgDeferred:  deferIndex,
	}
	a.vault = vb

	if !deferIndex {
		// Re-index previously persisted vaults & loose files synchronously.
		for _, v := range mgr.Vaults() {
			if err := idx.IndexMountedVault(v.Root); err != nil {
				log.Printf("vault: index %s: %v", v.Root, err)
				continue
			}
			if a.watchersStarted {
				a.startVaultWatcher(v.Root)
			}
		}
		for _, lf := range mgr.LooseFiles() {
			_ = idx.IndexFile(lf.Path)
		}
	}
	vb.rev++
	a.bumpVaultState()
	_ = a.RestorePersistedDeskTree()
	return nil
}

// StartBackgroundVaultIndex launches asynchronous indexing of remembered vaults
// and loose files when InitVaultDeferred was used at startup. Safe to call once
// after showMain(); cancels and drains cleanly on closeVault().
func (a *AppState) StartBackgroundVaultIndex() {
	if a == nil || a.vault == nil || a.closing.Load() {
		return
	}
	vb := a.vault
	vb.mu.Lock()
	if vb.closed || !vb.bgDeferred {
		vb.mu.Unlock()
		return
	}
	vb.bgDeferred = false
	vaults := vb.mgr.Vaults()
	loose := vb.mgr.LooseFiles()
	ctx := vb.watchCtx
	idx := vb.index
	vb.bgWg.Add(1)
	vb.mu.Unlock()

	go func() {
		defer vb.bgWg.Done()
		changed := false
		for _, v := range vaults {
			if ctx.Err() != nil || a.closing.Load() {
				return
			}
			if err := idx.IndexMountedVault(v.Root); err != nil {
				log.Printf("vault: background index %s: %v", v.Root, err)
				continue
			}
			changed = true
			vb.bgIndexDirty.Store(true)
			a.wakeNonBlocking()
		}
		for _, lf := range loose {
			if ctx.Err() != nil || a.closing.Load() {
				return
			}
			if err := idx.IndexFile(lf.Path); err == nil {
				changed = true
			}
		}
		if changed && ctx.Err() == nil && !a.closing.Load() {
			vb.bgIndexDirty.Store(true)
			a.wakeNonBlocking()
		}
		// Immediately return startup scan peak allocations back to the OS.
		runtime.GC()
		debug.FreeOSMemory()
	}()
}

// StartVaultWatchers marks the app ready for filesystem watchers and starts
// watching all mounted vaults synchronously (used by tests and explicit mounts).
func (a *AppState) StartVaultWatchers() {
	if a == nil {
		return
	}
	a.watchersStarted = true
	if a.vault == nil {
		return
	}
	for _, v := range a.vault.mgr.Vaults() {
		a.startVaultWatcher(v.Root)
	}
}

// StartVaultWatchersAsync starts watching remembered vaults off the UI thread
// so recursive OS watcher registration on large vaults never stalls first paint.
func (a *AppState) StartVaultWatchersAsync() {
	if a == nil || a.closing.Load() {
		return
	}
	a.watchersStarted = true
	vb := a.vault
	if vb == nil {
		return
	}
	vb.mu.Lock()
	if vb.closed {
		vb.mu.Unlock()
		return
	}
	vaults := vb.mgr.Vaults()
	if len(vaults) == 0 {
		vb.mu.Unlock()
		return
	}
	ctx := vb.watchCtx
	vb.bgWg.Add(1)
	vb.mu.Unlock()

	go func() {
		defer vb.bgWg.Done()
		for _, v := range vaults {
			if ctx.Err() != nil || a.closing.Load() {
				return
			}
			a.startVaultWatcher(v.Root)
		}
	}()
}

// ensureVault lazily initializes the vault bridge on demand (e.g., in headless
// tests or before userDataDir is configured).
func (a *AppState) ensureVault() (*vaultBridge, error) {
	if a.vault != nil {
		return a.vault, nil
	}
	dir := a.userDataDir
	if dir == "" && a.notebook != nil && a.notebook.store != nil {
		dir = a.notebook.store.Root()
	}
	if err := a.InitVault(dir); err != nil {
		return nil, err
	}
	return a.vault, nil
}

// closeVault cancels all filesystem watchers and releases Rust native handles.
// Because watcher callbacks never block on the UI thread, stopping watchers is
// guaranteed not to deadlock during shutdown or unmount.
func (a *AppState) closeVault() {
	if a == nil || a.vault == nil {
		return
	}
	vb := a.vault
	vb.mu.Lock()
	if vb.closed {
		vb.mu.Unlock()
		return
	}
	vb.closed = true
	watchers := vb.watchers
	vb.watchers = nil
	vb.rootGen = nil
	cancel := vb.watchCancel
	backend := vb.backend
	vb.mu.Unlock()

	vb.pendingMu.Lock()
	vb.pending = nil
	vb.pendingMu.Unlock()

	if cancel != nil {
		cancel()
	}
	vb.bgWg.Wait()
	a.quickContentWg.Wait()
	if err := vb.mgr.FlushRecentNotes(); err != nil {
		log.Printf("vault: persist recent opens: %v", err)
	}
	for _, stop := range watchers {
		if stop != nil {
			_ = stop()
		}
	}
	if backend != nil {
		if err := backend.Close(); err != nil {
			log.Printf("vault: close native backend: %v", err)
		}
	}
}

func (a *AppState) bumpVaultState() {
	if a.vault != nil {
		a.vault.mu.Lock()
		a.vault.rev++
		a.vault.mu.Unlock()
	}
	a.sessionsRev++
	a.backlinksCache = nil
	a.markMenuDirty()
	if a.Shell != nil {
		a.Shell.InvalidateBacklinksCache()
		a.Shell.ReconcileLibrary()
		a.refreshShell()
	}
	if a.fileTree.win != nil && !a.fileTree.win.IsDestroyed() {
		a.fileTree.win.Invalidate()
	}
}

func (a *AppState) vaultRev() uint64 {
	if a == nil || a.vault == nil {
		return 0
	}
	a.vault.mu.Lock()
	defer a.vault.mu.Unlock()
	return a.vault.rev
}

// MountVault mounts root as a local Obsidian/Markdown vault, indexes it, starts
// watching for live disk changes (once watchers are enabled), and exposes it as
// a Field group.
func (a *AppState) MountVault(root string) (vault.Vault, error) {
	vb, err := a.ensureVault()
	if err != nil {
		return vault.Vault{}, err
	}
	v, err := vb.mgr.MountVault(root)
	if err != nil {
		return vault.Vault{}, err
	}
	if err := vb.index.IndexVault(v.Root); err != nil {
		return v, err
	}
	if a.watchersStarted {
		a.startVaultWatcher(v.Root)
	}
	a.invalidateVaultThemes()
	a.bumpVaultState()
	if a.Shell != nil {
		a.showAppearance()
		a.refreshSettingsData()
	}
	return v, nil
}

// UnmountVault removes root from mounted vaults without deleting user files.
func (a *AppState) UnmountVault(root string) error {
	if a == nil || a.vault == nil {
		return nil
	}
	vb := a.vault
	a.stopVaultWatcher(root)
	if err := vb.mgr.UnmountVault(root); err != nil {
		return err
	}
	vb.index.UnmountRoot(root)
	a.invalidateVaultThemes()
	a.bumpVaultState()
	if a.Shell != nil {
		a.showAppearance()
		a.refreshSettingsData()
	}
	return nil
}

func normVaultRoot(root string) string {
	if abs, err := filepath.Abs(root); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(root)
}

func (a *AppState) startVaultWatcher(root string) {
	vb := a.vault
	if vb == nil {
		return
	}
	norm := normVaultRoot(root)
	vb.mu.Lock()
	if vb.closed {
		vb.mu.Unlock()
		return
	}
	if _, exists := vb.watchers[norm]; exists {
		vb.mu.Unlock()
		return
	}
	vb.genSeq++
	gen := vb.genSeq
	vb.rootGen[norm] = gen
	ctx := vb.watchCtx
	vb.mu.Unlock()

	stop, err := vb.mgr.WatchVault(ctx, norm, func(deltas []vault.WatchDelta) {
		if a.closing.Load() || len(deltas) == 0 {
			return
		}
		vb.enqueueDeltas(norm, gen, deltas)
		a.wakeNonBlocking()
	})
	if err != nil {
		log.Printf("vault: watch %s: %v", norm, err)
		return
	}
	vb.mu.Lock()
	if vb.closed || vb.rootGen[norm] != gen {
		vb.mu.Unlock()
		_ = stop()
		return
	}
	vb.watchers[norm] = stop
	vb.mu.Unlock()
}

func (a *AppState) stopVaultWatcher(root string) {
	vb := a.vault
	if vb == nil {
		return
	}
	norm := normVaultRoot(root)
	vb.mu.Lock()
	stop := vb.watchers[norm]
	delete(vb.watchers, norm)
	delete(vb.rootGen, norm)
	vb.mu.Unlock()

	vb.dropQueuedRoot(norm)

	if stop != nil {
		_ = stop()
	}
}

func (vb *vaultBridge) enqueueDeltas(root string, gen uint64, deltas []vault.WatchDelta) {
	if vb == nil || len(deltas) == 0 {
		return
	}
	vb.mu.Lock()
	active := !vb.closed && vb.rootGen[root] == gen
	vb.mu.Unlock()
	if !active {
		return
	}
	cp := make([]vault.WatchDelta, len(deltas))
	copy(cp, deltas)

	vb.pendingMu.Lock()
	defer vb.pendingMu.Unlock()
	// Coalesce consecutive batches for the same root & mount generation.
	if n := len(vb.pending); n > 0 && vb.pending[n-1].root == root && vb.pending[n-1].gen == gen {
		vb.pending[n-1].deltas = append(vb.pending[n-1].deltas, cp...)
		return
	}
	vb.pending = append(vb.pending, queuedVaultBatch{root: root, gen: gen, deltas: cp})
}

func (vb *vaultBridge) dropQueuedRoot(root string) {
	if vb == nil {
		return
	}
	vb.pendingMu.Lock()
	defer vb.pendingMu.Unlock()
	kept := vb.pending[:0]
	for _, b := range vb.pending {
		if b.root != root {
			kept = append(kept, b)
		}
	}
	vb.pending = kept
}

// drainVaultEvents processes queued watcher batches on the UI thread, dropping
// any batch whose mountGen no longer matches or when shutdown has started.
func (a *AppState) drainVaultEvents() {
	if a == nil || a.vault == nil || a.closing.Load() {
		return
	}
	vb := a.vault
	if vb.bgIndexDirty.Swap(false) {
		a.bumpVaultState()
	}
	vb.pendingMu.Lock()
	if len(vb.pending) == 0 {
		vb.pendingMu.Unlock()
		return
	}
	batches := vb.pending
	vb.pending = nil
	vb.pendingMu.Unlock()

	var valid []vault.WatchDelta
	vb.mu.Lock()
	if !vb.closed {
		for _, b := range batches {
			if vb.rootGen[b.root] == b.gen {
				valid = append(valid, b.deltas...)
			}
		}
	}
	vb.mu.Unlock()

	if len(valid) > 0 && !a.closing.Load() {
		a.handleVaultDeltas(valid)
	}
}
