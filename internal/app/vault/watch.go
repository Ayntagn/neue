package vault

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"golang.org/x/text/unicode/norm"
)

// DeltaOp describes the kind of filesystem change reported by WatchVault.
type DeltaOp string

const (
	DeltaCreate     DeltaOp = "create"
	DeltaWrite      DeltaOp = "write"
	DeltaRemove     DeltaOp = "remove"
	DeltaRename     DeltaOp = "rename"
	DeltaRescan     DeltaOp = "rescan"
	DeltaAttachment DeltaOp = "attachment"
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
		w = mygoWatcher{mgr: m}
	} else if mw, ok := w.(mygoWatcher); ok && mw.mgr == nil {
		mw.mgr = m
		w = mw
	}
	return w.Watch(ctx, abs, onDelta)
}

const vaultThemeFileName = ".incipit-theme.json"

type noteStamp struct {
	mtimeUnixNano int64
	size          int64
	id            fileIdentity
}

func noteStampFromInfo(info os.FileInfo) noteStamp {
	return noteStamp{
		mtimeUnixNano: info.ModTime().UnixNano(),
		size:          info.Size(),
		id:            fileIdentityFromInfo(info),
	}
}

func noteStampEqual(prev, cur noteStamp) bool {
	if prev.size != cur.size {
		return false
	}
	if prev.id.valid && cur.id.valid && (prev.id.dev != cur.id.dev || prev.id.ino != cur.id.ino) {
		return false
	}
	return prev.mtimeUnixNano == cur.mtimeUnixNano
}

type attachDirSnap struct {
	count int
	hash  uint64
}

func fnv1a64String(s string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= 1099511628211
	}
	return h
}

type mygoWatcher struct {
	mgr *Manager
}

func (w mygoWatcher) Watch(ctx context.Context, root string, onDelta func([]WatchDelta)) (func() error, error) {
	wctx, cancel := context.WithCancel(ctx)
	opts := mygo.FileWatchOptions{
		Recursive: true,
		Ignore:    ignoreVaultPath,
		Debounce:  50 * time.Millisecond,
		MaxDelay:  300 * time.Millisecond,
		HintsOnly: true,
	}
	fw, err := mygo.WatchFiles(wctx, root, opts)
	if errors.Is(err, errors.ErrUnsupported) {
		opts.HintsOnly = false
		fw, err = mygo.WatchFiles(wctx, root, opts)
	}
	if err != nil {
		cancel()
		return nil, err
	}

	differ := newHintDiffer(w.mgr, root)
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
			var hintPaths []string
			for _, ev := range events {
				if ev.Op == mygo.FileHint {
					hintPaths = append(hintPaths, ev.Path)
					continue
				}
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
			if len(hintPaths) > 0 {
				deltas = append(deltas, differ.reconcileBatch(hintPaths)...)
			}
			if len(deltas) > 0 {
				onDelta(deltas)
			}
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

// hintDiffer turns coarse mygo.FileHint directory notifications (HintsOnly: true)
// into precise WatchDelta events by diffing ONLY the hinted directory subtree
// against the attached VaultIndex (holding zero duplicate file snapshot maps in
// RAM once VaultIndex is populated).
type hintDiffer struct {
	mgr           *Manager
	root          string
	dataDir       string
	fallbackSnap  map[string]noteStamp     // used only if no attached VaultIndex has indexed root
	fallbackDirs  map[string]fileIdentity  // used only if no attached VaultIndex has indexed root
	dirIDs        map[string]fileIdentity  // absDir -> platform (dev, ino) for external dir rename correlation
	attachDirHash map[string]attachDirSnap // relDir -> lightweight count+hash of non-.md attachments
	themeSnap     noteStamp
	themeExists   bool
}

func newHintDiffer(mgr *Manager, root string) *hintDiffer {
	dataDir := ""
	if mgr != nil && mgr.DataDir() != "" {
		if dd, derr := normalizeAbsPath(mgr.DataDir()); derr == nil {
			dataDir = dd
		}
	}
	dirIDs := scanDiskDirs(root, "", dataDir)
	d := &hintDiffer{
		mgr:           mgr,
		root:          root,
		dataDir:       dataDir,
		dirIDs:        dirIDs,
		attachDirHash: scanAttachmentDirHashes(root, ""),
	}
	if info, err := os.Stat(filepath.Join(root, vaultThemeFileName)); err == nil && !info.IsDir() {
		d.themeExists = true
		d.themeSnap = noteStampFromInfo(info)
	}
	if d.indexedVault() == nil {
		d.fallbackSnap = scanDiskStamps(root, "")
		d.fallbackDirs = make(map[string]fileIdentity, len(dirIDs))
		for p, id := range dirIDs {
			d.fallbackDirs[p] = id
		}
	}
	return d
}

func (d *hintDiffer) indexedVault() *VaultIndex {
	if d.mgr == nil {
		return nil
	}
	for _, idx := range d.mgr.attachedIndexes() {
		if idx != nil && idx.VaultIndexed(d.root) {
			return idx
		}
	}
	return nil
}

func (d *hintDiffer) reconcile(hintRel string) []WatchDelta {
	return d.reconcileBatch([]string{hintRel})
}

func (d *hintDiffer) reconcileBatch(hintRels []string) []WatchDelta {
	if len(hintRels) == 0 {
		return nil
	}
	spelled := make([]string, len(hintRels))
	for i, hint := range hintRels {
		spelled[i] = d.diskHintPath(hint)
	}
	relDirs := collapseHintDirs(spelled)

	var deltas []WatchDelta

	// Check vault root theme file (.incipit-theme.json) when root is hinted.
	if slices.Contains(relDirs, "") {
		themePath := filepath.Join(d.root, vaultThemeFileName)
		info, err := os.Stat(themePath)
		if err == nil && !info.IsDir() {
			st := noteStampFromInfo(info)
			if !d.themeExists {
				d.themeExists = true
				d.themeSnap = st
				deltas = append(deltas, WatchDelta{VaultRoot: d.root, Path: themePath, Op: DeltaCreate})
			} else if !noteStampEqual(d.themeSnap, st) {
				d.themeSnap = st
				deltas = append(deltas, WatchDelta{VaultRoot: d.root, Path: themePath, Op: DeltaWrite})
			}
		} else if d.themeExists {
			d.themeExists = false
			d.themeSnap = noteStamp{}
			deltas = append(deltas, WatchDelta{VaultRoot: d.root, Path: themePath, Op: DeltaRemove})
		}
	}

	known := map[string]noteStamp{}
	knownDirs := map[string]fileIdentity{}
	useFallback := false
	if idx := d.indexedVault(); idx != nil {
		d.fallbackSnap = nil
		d.fallbackDirs = nil
		for _, relDir := range relDirs {
			for p, st := range idx.subtreeNoteStamps(d.root, relDir) {
				known[p] = st
			}
			for dirAbs := range idx.subtreeDirs(d.root, relDir) {
				knownDirs[dirAbs] = d.dirIDs[dirAbs]
			}
		}
	} else {
		useFallback = true
		if d.fallbackSnap == nil {
			d.fallbackSnap = map[string]noteStamp{}
		}
		if d.fallbackDirs == nil {
			d.fallbackDirs = map[string]fileIdentity{}
		}
		for _, relDir := range relDirs {
			for p, st := range d.fallbackSubtree(relDir) {
				known[p] = st
			}
			for dirAbs, id := range d.fallbackDirSubtree(relDir) {
				knownDirs[dirAbs] = id
			}
		}
	}

	seen := map[string]noteStamp{}
	seenDirs := map[string]fileIdentity{}
	seenAttach := map[string]attachDirSnap{}
	attachSamples := map[string]string{}

	for _, relDir := range relDirs {
		targetDir := d.root
		if relDir != "" {
			targetDir = filepath.Join(d.root, filepath.FromSlash(relDir))
		}
		info, statErr := os.Lstat(targetDir)
		if statErr != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			continue
		}
		_ = filepath.WalkDir(targetDir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			cleanPath := filepath.Clean(path)
			if d.dataDir != "" && cleanPath == d.dataDir {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			rel, relErr := filepath.Rel(d.root, path)
			if relErr != nil {
				return nil
			}
			if rel != "." && ignoreVaultPath(rel, entry.IsDir()) {
				if entry.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			if entry.IsDir() {
				if rel != "." && entry.Type()&os.ModeSymlink == 0 {
					var id fileIdentity
					if fi, ierr := entry.Info(); ierr == nil {
						id = fileIdentityFromInfo(fi)
					}
					seenDirs[cleanPath] = id
				}
				return nil
			}
			if !isMarkdownFile(entry.Name()) {
				if rel == vaultThemeFileName {
					return nil
				}
				dirRel := normalizeRelDir(filepath.Dir(rel))
				snap := seenAttach[dirRel]
				snap.count++
				snap.hash ^= fnv1a64String(entry.Name())
				seenAttach[dirRel] = snap
				if _, ok := attachSamples[dirRel]; !ok {
					attachSamples[dirRel] = filepath.Clean(path)
				}
				return nil
			}
			fi, ierr := entry.Info()
			if ierr != nil {
				return nil
			}
			if !fi.Mode().IsRegular() {
				if fi.Mode()&os.ModeSymlink == 0 {
					return nil
				}
				if resolved, serr := os.Stat(path); serr != nil || !resolved.Mode().IsRegular() {
					return nil
				} else {
					fi = resolved
				}
			}
			norm := filepath.Clean(path)
			seen[norm] = noteStampFromInfo(fi)
			return nil
		})
	}

	created := map[string]noteStamp{}
	removed := map[string]noteStamp{}
	for path, st := range seen {
		prev, existed := known[path]
		if !existed {
			created[path] = st
		} else if !noteStampEqual(prev, st) {
			deltas = append(deltas, WatchDelta{
				VaultRoot: d.root,
				Path:      path,
				Op:        DeltaWrite,
			})
		}
	}
	for path, st := range known {
		if _, stillPresent := seen[path]; !stillPresent {
			removed[path] = st
		}
	}

	// Correlate unambiguous 1:1 (dev, ino) matches between removed and created
	// Markdown files in the same batch as external DeltaRename events.
	if len(removed) > 0 && len(created) > 0 {
		remByID := map[fileIdentity][]string{}
		for path, st := range removed {
			if st.id.valid {
				remByID[st.id] = append(remByID[st.id], path)
			}
		}
		creByID := map[fileIdentity][]string{}
		for path, st := range created {
			if st.id.valid {
				creByID[st.id] = append(creByID[st.id], path)
			}
		}
		for id, remPaths := range remByID {
			crePaths := creByID[id]
			if len(remPaths) == 1 && len(crePaths) == 1 {
				oldPath := remPaths[0]
				newPath := crePaths[0]
				deltas = append(deltas, WatchDelta{
					VaultRoot: d.root,
					OldPath:   oldPath,
					Path:      newPath,
					Op:        DeltaRename,
				})
				delete(removed, oldPath)
				delete(created, newPath)
			}
		}
	}

	for path := range created {
		deltas = append(deltas, WatchDelta{
			VaultRoot: d.root,
			Path:      path,
			Op:        DeltaCreate,
		})
	}
	for path := range removed {
		deltas = append(deltas, WatchDelta{
			VaultRoot: d.root,
			Path:      path,
			Op:        DeltaRemove,
		})
	}

	// Detect directory create/remove/rename events (IsDir: true) without
	// following symlinks or introducing polling overhead.
	createdDirs := map[string]fileIdentity{}
	removedDirs := map[string]fileIdentity{}
	for dirAbs, id := range seenDirs {
		if _, existed := knownDirs[dirAbs]; !existed {
			createdDirs[dirAbs] = id
		}
	}
	for dirAbs, id := range knownDirs {
		if _, stillPresent := seenDirs[dirAbs]; !stillPresent {
			removedDirs[dirAbs] = id
		}
	}
	if len(removedDirs) > 0 && len(createdDirs) > 0 {
		remByID := map[fileIdentity][]string{}
		for p, id := range removedDirs {
			if id.valid {
				remByID[id] = append(remByID[id], p)
			}
		}
		creByID := map[fileIdentity][]string{}
		for p, id := range createdDirs {
			if id.valid {
				creByID[id] = append(creByID[id], p)
			}
		}
		for id, remPaths := range remByID {
			crePaths := creByID[id]
			if len(remPaths) == 1 && len(crePaths) == 1 {
				oldDir := remPaths[0]
				newDir := crePaths[0]
				deltas = append(deltas, WatchDelta{
					VaultRoot: d.root,
					OldPath:   oldDir,
					Path:      newDir,
					Op:        DeltaRename,
					IsDir:     true,
				})
				delete(removedDirs, oldDir)
				delete(createdDirs, newDir)
			}
		}
	}
	for dirAbs := range createdDirs {
		deltas = append(deltas, WatchDelta{
			VaultRoot: d.root,
			Path:      dirAbs,
			Op:        DeltaCreate,
			IsDir:     true,
		})
	}
	for dirAbs := range removedDirs {
		deltas = append(deltas, WatchDelta{
			VaultRoot: d.root,
			Path:      dirAbs,
			Op:        DeltaRemove,
			IsDir:     true,
		})
	}
	if d.dirIDs == nil {
		d.dirIDs = map[string]fileIdentity{}
	}
	for dirAbs := range knownDirs {
		if _, stillPresent := seenDirs[dirAbs]; !stillPresent {
			delete(d.dirIDs, dirAbs)
		}
	}
	for dirAbs, id := range seenDirs {
		d.dirIDs[dirAbs] = id
	}

	// Detect non-.md attachment create/remove/rename inside hinted subtrees.
	if d.attachDirHash == nil {
		d.attachDirHash = map[string]attachDirSnap{}
	}
	attachChanged := false
	attachPath := ""
	for dirRel, snap := range seenAttach {
		if prev, ok := d.attachDirHash[dirRel]; !ok || prev != snap {
			d.attachDirHash[dirRel] = snap
			attachChanged = true
			if attachPath == "" {
				attachPath = attachSamples[dirRel]
			}
		}
	}
	for dirRel := range d.attachDirHash {
		if !dirWithinAnyHint(dirRel, relDirs) {
			continue
		}
		if _, ok := seenAttach[dirRel]; !ok {
			delete(d.attachDirHash, dirRel)
			attachChanged = true
			if attachPath == "" {
				if dirRel == "" {
					attachPath = d.root
				} else {
					attachPath = filepath.Join(d.root, filepath.FromSlash(dirRel))
				}
			}
		}
	}
	if attachChanged {
		deltas = append(deltas, WatchDelta{
			VaultRoot: d.root,
			Path:      attachPath,
			Op:        DeltaAttachment,
		})
	}

	if useFallback {
		for path := range known {
			if _, stillPresent := seen[path]; !stillPresent {
				delete(d.fallbackSnap, path)
			}
		}
		for path, st := range seen {
			d.fallbackSnap[path] = st
		}
		for dirAbs := range knownDirs {
			if _, stillPresent := seenDirs[dirAbs]; !stillPresent {
				delete(d.fallbackDirs, dirAbs)
			}
		}
		for dirAbs, id := range seenDirs {
			d.fallbackDirs[dirAbs] = id
		}
	}

	if len(deltas) > 1 {
		slices.SortFunc(deltas, func(a, b WatchDelta) int {
			if a.Path != b.Path {
				return strings.Compare(a.Path, b.Path)
			}
			if a.Op != b.Op {
				return strings.Compare(string(a.Op), string(b.Op))
			}
			if a.IsDir != b.IsDir {
				if a.IsDir {
					return -1
				}
				return 1
			}
			return strings.Compare(a.OldPath, b.OldPath)
		})
	}
	return deltas
}

// A watch hint can use a canonically equivalent spelling. Rescan the parent
// of the first such segment so WalkDir supplies the actual directory entries
// on both normalization-sensitive and normalization-insensitive volumes.
func (d *hintDiffer) diskHintPath(hint string) string {
	var parent string
	for _, seg := range strings.Split(normalizeRelDir(hint), "/") {
		if norm.NFC.String(seg) != norm.NFD.String(seg) {
			return parent
		}
		if parent == "" {
			parent = seg
		} else {
			parent += "/" + seg
		}
	}
	return parent
}

func collapseHintDirs(hintRels []string) []string {
	norm := make([]string, 0, len(hintRels))
	for _, h := range hintRels {
		d := normalizeRelDir(h)
		if d == "" {
			return []string{""}
		}
		norm = append(norm, d)
	}
	slices.Sort(norm)
	norm = slices.Compact(norm)
	out := make([]string, 0, len(norm))
	for _, d := range norm {
		covered := false
		for _, prev := range out {
			if d == prev || strings.HasPrefix(d, prev+"/") {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, d)
		}
	}
	return out
}

func dirWithinAnyHint(dirRel string, relDirs []string) bool {
	for _, h := range relDirs {
		if h == "" || dirRel == h || strings.HasPrefix(dirRel, h+"/") {
			return true
		}
	}
	return false
}

func scanAttachmentDirHashes(root, relDir string) map[string]attachDirSnap {
	out := map[string]attachDirSnap{}
	target := root
	if relDir != "" {
		target = filepath.Join(root, filepath.FromSlash(relDir))
	}
	_ = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		if rel != "." && ignoreVaultPath(rel, entry.IsDir()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || isMarkdownFile(entry.Name()) || rel == vaultThemeFileName {
			return nil
		}
		dirRel := normalizeRelDir(filepath.Dir(rel))
		snap := out[dirRel]
		snap.count++
		snap.hash ^= fnv1a64String(entry.Name())
		out[dirRel] = snap
		return nil
	})
	return out
}

func (d *hintDiffer) fallbackSubtree(relDir string) map[string]noteStamp {
	if relDir == "" {
		out := make(map[string]noteStamp, len(d.fallbackSnap))
		for p, st := range d.fallbackSnap {
			out[p] = st
		}
		return out
	}
	prefix := filepath.Join(d.root, filepath.FromSlash(relDir)) + string(filepath.Separator)
	out := map[string]noteStamp{}
	for p, st := range d.fallbackSnap {
		if strings.HasPrefix(p, prefix) {
			out[p] = st
		}
	}
	return out
}

func (d *hintDiffer) fallbackDirSubtree(relDir string) map[string]fileIdentity {
	if relDir == "" {
		out := make(map[string]fileIdentity, len(d.fallbackDirs))
		for p, id := range d.fallbackDirs {
			out[p] = id
		}
		return out
	}
	target := filepath.Join(d.root, filepath.FromSlash(relDir))
	prefix := target + string(filepath.Separator)
	out := map[string]fileIdentity{}
	for p, id := range d.fallbackDirs {
		if p == target || strings.HasPrefix(p, prefix) {
			out[p] = id
		}
	}
	return out
}

func scanDiskDirs(root, relDir, dataDir string) map[string]fileIdentity {
	out := map[string]fileIdentity{}
	target := root
	if relDir != "" {
		target = filepath.Join(root, filepath.FromSlash(relDir))
	}
	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return out
	}
	_ = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		cleanPath := filepath.Clean(path)
		if dataDir != "" && cleanPath == dataDir {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil || rel == "." {
			return nil
		}
		if ignoreVaultPath(rel, entry.IsDir()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			var id fileIdentity
			if fi, ierr := entry.Info(); ierr == nil {
				id = fileIdentityFromInfo(fi)
			}
			out[cleanPath] = id
		}
		return nil
	})
	return out
}

func scanDiskStamps(root, relDir string) map[string]noteStamp {
	out := map[string]noteStamp{}
	target := root
	if relDir != "" {
		target = filepath.Join(root, filepath.FromSlash(relDir))
	}
	_ = filepath.WalkDir(target, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return nil
		}
		if rel != "." && ignoreVaultPath(rel, entry.IsDir()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !isMarkdownFile(entry.Name()) {
			return nil
		}
		fi, ierr := entry.Info()
		if ierr != nil {
			return nil
		}
		if !fi.Mode().IsRegular() {
			if fi.Mode()&os.ModeSymlink == 0 {
				return nil
			}
			if resolved, serr := os.Stat(path); serr != nil || !resolved.Mode().IsRegular() {
				return nil
			} else {
				fi = resolved
			}
		}
		out[filepath.Clean(path)] = noteStampFromInfo(fi)
		return nil
	})
	return out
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
