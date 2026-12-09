package vault

import (
	"errors"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/modules/vaultcore"
)

// NativeFastBackend implements FastBackend using the zero-cgo Rust vaultcore
// native module (falling back transparently to pure Go when unsupported).
// Each mounted vault keeps a stateful off-GC-heap Rust handle for sub-ms
// repeated full-text and fuzzy search.
type NativeFastBackend struct {
	mu     sync.RWMutex
	mgr    *Manager
	vaults map[string]vaultcore.Vault
}

// NewNativeFastBackend creates a Rust-accelerated FastBackend for VaultIndex.
func NewNativeFastBackend(mgr *Manager) *NativeFastBackend {
	return &NativeFastBackend{
		mgr:    mgr,
		vaults: map[string]vaultcore.Vault{},
	}
}

// ScanVault scans root in a single parallel pass using Rust vaultcore's slim
// scanner to populate the compact off-heap inverted search/fuzzy/folder index
// and lean NoteMeta (omitting Excerpt, Properties, Headings, and link context,
// which VaultIndex hydrates lazily through its bounded LRU detail cache).
func (b *NativeFastBackend) ScanVault(root string) ([]NoteMeta, error) {
	return b.scanVault(root, true)
}

func (b *NativeFastBackend) scanVault(root string, persistKeys bool) ([]NoteMeta, error) {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		return nil, err
	}
	out, finish, err := b.stageVaultScan(absRoot)
	if err != nil {
		return nil, err
	}
	if b.mgr != nil && len(out) > 0 {
		paths := make([]string, len(out))
		for i := range out {
			paths[i] = out[i].Path
		}
		if keys, kerr := b.mgr.ensureNoteKeys(paths, persistKeys); kerr == nil {
			for i := range out {
				out[i].PageKey = keys[out[i].Path]
			}
		}
	}
	finish(true)
	return out, nil
}

// stageVaultScan builds a private native index so an aborted scan cannot
// replace the live corpus or allocate keys for paths that have since moved.
func (b *NativeFastBackend) stageVaultScan(absRoot string) ([]NoteMeta, func(bool), error) {
	v, _, err := vaultcore.OpenVault(absRoot)
	if err != nil {
		return nil, nil, err
	}

	raw, err := v.ScanSlim()
	if err != nil {
		_ = v.Close()
		return nil, nil, err
	}
	// Release the native allocator's temporary ScanSlim FFI Writer buffer back to
	// the OS now that Go has decoded the payload.
	_ = v.TrimMemory()

	out := make([]NoteMeta, len(raw))
	convertOne := func(i int) {
		out[i] = b.convertSlimMeta(absRoot, raw[i])
	}

	workers := min(runtime.GOMAXPROCS(0), 8)
	if len(raw) >= 128 && workers > 1 {
		var wg sync.WaitGroup
		chunk := (len(raw) + workers - 1) / workers
		for w := 0; w < workers; w++ {
			start := w * chunk
			if start >= len(raw) {
				break
			}
			end := min(start+chunk, len(raw))
			wg.Add(1)
			go func(lo, hi int) {
				defer wg.Done()
				for i := lo; i < hi; i++ {
					convertOne(i)
				}
			}(start, end)
		}
		wg.Wait()
	} else {
		for i := range raw {
			convertOne(i)
		}
	}

	return out, func(publish bool) {
		if !publish {
			_ = v.Close()
			return
		}
		b.mu.Lock()
		previous := b.vaults[absRoot]
		b.vaults[absRoot] = v
		b.mu.Unlock()
		if previous != nil {
			_ = previous.Close()
		}
	}, nil
}

// Search runs SIMD full-text search across one vault or all opened vaults.
func (b *NativeFastBackend) Search(query string, vaultRoot string, limit int) ([]SearchHit, error) {
	if limit <= 0 {
		limit = 50
	}
	var roots []string
	if vaultRoot != "" {
		abs, err := normalizeAbsPath(vaultRoot)
		if err != nil {
			return nil, err
		}
		roots = []string{abs}
	} else {
		b.mu.RLock()
		for r := range b.vaults {
			roots = append(roots, r)
		}
		b.mu.RUnlock()
		sort.Strings(roots)
	}
	var all []SearchHit
	for _, r := range roots {
		b.mu.RLock()
		v, ok := b.vaults[r]
		b.mu.RUnlock()
		if !ok {
			continue
		}
		hits, err := v.Search(query, limit)
		if err != nil {
			return nil, err
		}
		for _, h := range hits {
			absPath := filepath.Join(r, filepath.FromSlash(h.RelPath))
			var key PageKey
			if b.mgr != nil {
				b.mgr.mu.RLock()
				key = b.mgr.pathToKey[absPath]
				b.mgr.mu.RUnlock()
			}
			all = append(all, SearchHit{
				Path:      absPath,
				VaultRoot: r,
				RelPath:   h.RelPath,
				PageKey:   key,
				Title:     h.Title,
				Snippet:   h.Snippet,
				Score:     float64(h.Score),
			})
		}
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		return all[i].RelPath < all[j].RelPath
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// FuzzyPaths queries the native fuzzy path/title matcher for Quick Switcher and wikilink autocomplete.
func (b *NativeFastBackend) FuzzyPaths(vaultRoot, query string, limit int) ([]vaultcore.FuzzyHit, error) {
	abs, err := normalizeAbsPath(vaultRoot)
	if err != nil {
		return nil, err
	}
	b.mu.RLock()
	v := b.vaults[abs]
	b.mu.RUnlock()
	if v == nil {
		return nil, nil
	}
	return v.FuzzyPaths(query, limit)
}

// SearchAllFolders queries nested Markdown folders across all opened native vaults.
func (b *NativeFastBackend) SearchAllFolders(query string, limit int) ([]FolderHit, error) {
	return b.SearchFoldersInScope(query, "", "", limit)
}

// SearchFolders queries nested Markdown folders across one vault (when vaultRoot != "")
// or all opened native vaults.
func (b *NativeFastBackend) SearchFolders(query string, vaultRoot string, limit int) ([]FolderHit, error) {
	return b.SearchFoldersInScope(query, vaultRoot, "", limit)
}

// SearchFoldersInScope queries nested Markdown folders scoped to vaultRoot
// (when non-empty) and/or subtree folderPrefix (when non-empty), applying both
// filters BEFORE truncating to limit.
func (b *NativeFastBackend) SearchFoldersInScope(query, vaultRoot, folderPrefix string, limit int) ([]FolderHit, error) {
	if limit <= 0 {
		limit = 20
	}
	var roots []string
	if vaultRoot != "" {
		abs, err := normalizeAbsPath(vaultRoot)
		if err != nil {
			return nil, err
		}
		roots = []string{abs}
	} else {
		b.mu.RLock()
		for r := range b.vaults {
			roots = append(roots, r)
		}
		b.mu.RUnlock()
		sort.Strings(roots)
	}

	prefix := normalizeFolderPrefix(folderPrefix)
	fetchLimit := limit
	if prefix != "" {
		fetchLimit = math.MaxInt32
	}

	var all []FolderHit
	for _, r := range roots {
		b.mu.RLock()
		v, ok := b.vaults[r]
		b.mu.RUnlock()
		if !ok {
			continue
		}
		hits, err := v.SearchFolders(query, fetchLimit)
		if err != nil {
			return nil, err
		}
		vaultName := filepath.Base(r)
		for _, h := range hits {
			if prefix != "" && !relInFolderScope(h.RelPath, prefix) {
				continue
			}
			absDir := filepath.Join(r, filepath.FromSlash(h.RelPath))
			breadcrumb := ""
			if parent := filepath.ToSlash(filepath.Dir(h.RelPath)); parent != "." && parent != "" {
				breadcrumb = strings.Join(strings.Split(parent, "/"), " / ")
			}
			pinned := false
			if b.mgr != nil {
				pinned = b.mgr.IsFolderPinned(absDir)
			}
			all = append(all, FolderHit{
				VaultRoot:      r,
				VaultName:      vaultName,
				RelPath:        h.RelPath,
				AbsPath:        absDir,
				Name:           h.Name,
				Breadcrumb:     breadcrumb,
				NoteCount:      h.NoteCount,
				SubfolderCount: h.SubfolderCount,
				Score:          float64(h.Score),
				Pinned:         pinned,
			})
		}
	}

	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Score != all[j].Score {
			return all[i].Score > all[j].Score
		}
		if all[i].NoteCount != all[j].NoteCount {
			return all[i].NoteCount > all[j].NoteCount
		}
		return all[i].RelPath < all[j].RelPath
	})
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

// UpdateFile updates a single file inside the native vault corpus.
func (b *NativeFastBackend) UpdateFile(vaultRoot, relPath string) error {
	abs, err := normalizeAbsPath(vaultRoot)
	if err != nil {
		return err
	}
	b.mu.RLock()
	v, ok := b.vaults[abs]
	b.mu.RUnlock()
	if !ok {
		return nil
	}
	_, err = v.UpdateFile(filepath.ToSlash(relPath))
	return err
}

// RemoveFile removes a deleted file from the native vault corpus.
func (b *NativeFastBackend) RemoveFile(vaultRoot, relPath string) error {
	abs, err := normalizeAbsPath(vaultRoot)
	if err != nil {
		return err
	}
	b.mu.RLock()
	v, ok := b.vaults[abs]
	b.mu.RUnlock()
	if !ok {
		return nil
	}
	return v.RemoveFile(filepath.ToSlash(relPath))
}

// HasRoot reports whether root currently has an active native vault handle.
func (b *NativeFastBackend) HasRoot(root string) bool {
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return false
	}
	b.mu.RLock()
	_, ok := b.vaults[abs]
	b.mu.RUnlock()
	return ok
}

// UnmountRoot removes root from the native backend and releases its native handle
// so unmounted notes never linger in search results.
func (b *NativeFastBackend) UnmountRoot(root string) error {
	abs, err := normalizeAbsPath(root)
	if err != nil {
		return err
	}
	b.mu.Lock()
	v, ok := b.vaults[abs]
	delete(b.vaults, abs)
	b.mu.Unlock()
	if !ok || v == nil {
		return nil
	}
	return v.Close()
}

// RenamePath removes oldPath from its native vault corpus and updates newPath
// in its native vault corpus so renamed notes never linger under their old path.
func (b *NativeFastBackend) RenamePath(oldPath, newPath string) error {
	var firstErr error
	if strings.TrimSpace(oldPath) != "" {
		if err := b.RemoveAbsPath(oldPath); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if strings.TrimSpace(newPath) != "" {
		if err := b.UpdateAbsPath(newPath); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// UpdateAbsPath updates a single note inside whichever open native vault owns absPath.
func (b *NativeFastBackend) UpdateAbsPath(absPath string) error {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return err
	}
	if !isMarkdownFile(filepath.Base(abs)) {
		return nil
	}
	root, v := b.vaultForAbsPath(abs)
	if v == nil {
		return nil
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil
	}
	_, err = v.UpdateFile(filepath.ToSlash(rel))
	return err
}

// UpdateAbsPathMeta updates a single note inside whichever open native vault
// owns absPath and returns the converted NoteMeta so VaultIndex.IndexFile
// avoids a redundant Go disk read and Markdown parse.
func (b *NativeFastBackend) UpdateAbsPathMeta(absPath string, key PageKey) (NoteMeta, bool, error) {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return NoteMeta{}, false, err
	}
	if !isMarkdownFile(filepath.Base(abs)) {
		return NoteMeta{}, false, nil
	}
	root, v := b.vaultForAbsPath(abs)
	if v == nil {
		return NoteMeta{}, false, nil
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return NoteMeta{}, false, nil
	}
	wantRel := filepath.ToSlash(rel)
	rMeta, err := v.UpdateFile(wantRel)
	if err != nil {
		if errors.Is(err, vaultcore.ErrNotFound) {
			return NoteMeta{}, true, &os.PathError{Op: "stat", Path: abs, Err: os.ErrNotExist}
		}
		return NoteMeta{}, true, err
	}
	if rMeta.RelPath != wantRel {
		return NoteMeta{}, false, nil
	}
	return b.convertFullMeta(root, abs, rMeta, key), true, nil
}

// TrimMemory asks every open native vault handle to release unused allocator
// pages back to the OS.
func (b *NativeFastBackend) TrimMemory() error {
	b.mu.RLock()
	vaults := make([]vaultcore.Vault, 0, len(b.vaults))
	for _, v := range b.vaults {
		if v != nil {
			vaults = append(vaults, v)
		}
	}
	b.mu.RUnlock()
	var firstErr error
	for _, v := range vaults {
		if err := v.TrimMemory(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// RemoveAbsPath removes a note from whichever open native vault owns absPath.
func (b *NativeFastBackend) RemoveAbsPath(absPath string) error {
	abs, err := normalizeAbsPath(absPath)
	if err != nil {
		return err
	}
	root, v := b.vaultForAbsPath(abs)
	if v == nil {
		return nil
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return nil
	}
	return v.RemoveFile(filepath.ToSlash(rel))
}

func (b *NativeFastBackend) vaultForAbsPath(abs string) (string, vaultcore.Vault) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	var bestRoot string
	var bestVault vaultcore.Vault
	for r, v := range b.vaults {
		if pathWithin(abs, r) && len(r) > len(bestRoot) {
			bestRoot = r
			bestVault = v
		}
	}
	return bestRoot, bestVault
}

// Close releases all native Rust vault handles.
func (b *NativeFastBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	var firstErr error
	for root, v := range b.vaults {
		if err := v.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
		delete(b.vaults, root)
	}
	return firstErr
}

func (b *NativeFastBackend) convertSlimMeta(absRoot string, r vaultcore.SlimNoteMeta) NoteMeta {
	absPath := filepath.Join(absRoot, filepath.FromSlash(r.RelPath))
	folder, breadcrumb := "", ""
	dir := filepath.ToSlash(filepath.Dir(r.RelPath))
	if dir != "." && dir != "" {
		parts := strings.Split(dir, "/")
		folder = parts[0]
		breadcrumb = strings.Join(parts, " / ")
	}
	stem := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	title := stem
	if title == "" {
		title = r.Title
	}
	if title == "" {
		title = r.RelPath
	}

	var aliases []string
	if len(r.Aliases) > 0 {
		aliases = append([]string(nil), r.Aliases...)
	}
	if fmTitle := strings.TrimSpace(r.FmTitle); fmTitle != "" && !strings.EqualFold(fmTitle, title) {
		hasAlias := false
		for _, a := range aliases {
			if strings.EqualFold(a, fmTitle) {
				hasAlias = true
				break
			}
		}
		if !hasAlias {
			aliases = append(aliases, fmTitle)
		}
	}

	var tags []string
	if len(r.Tags) > 0 {
		tags = append([]string(nil), r.Tags...)
	}

	mtime := time.UnixMilli(r.ModTimeMs)
	var fid fileIdentity
	if fi, serr := os.Stat(absPath); serr == nil {
		mtime = fi.ModTime()
		fid = fileIdentityFromInfo(fi)
	}

	meta := NoteMeta{
		Path:       absPath,
		VaultRoot:  absRoot,
		RelPath:    r.RelPath,
		Title:      title,
		Folder:     folder,
		Breadcrumb: breadcrumb,
		Aliases:    aliases,
		Tags:       tags,
		Mtime:      mtime,
		Size:       r.Size,
		WordCount:  r.WordCount,
		fileID:     fid,
	}
	if len(r.Wikilinks) > 0 {
		meta.Wikilinks = make([]WikilinkRef, len(r.Wikilinks))
		for i, wl := range r.Wikilinks {
			meta.Wikilinks[i] = WikilinkRef{
				Target:  wl.Target,
				Heading: wl.Heading,
				Alias:   wl.Alias,
				Line:    wl.Line,
			}
		}
	}
	return meta
}

func (b *NativeFastBackend) convertFullMeta(absRoot, absPath string, r vaultcore.NoteMeta, key PageKey) NoteMeta {
	folder, breadcrumb := "", ""
	dir := filepath.ToSlash(filepath.Dir(r.RelPath))
	if dir != "." && dir != "" {
		parts := strings.Split(dir, "/")
		folder = parts[0]
		breadcrumb = strings.Join(parts, " / ")
	}
	stem := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	title := stem
	if title == "" {
		title = r.Title
	}
	if title == "" {
		title = r.RelPath
	}

	var props []profile.FrontmatterProp
	var fmTitle string
	if len(r.Frontmatter) > 0 {
		delim := "---"
		if r.FrontmatterKind == "toml" {
			delim = "+++"
		}
		fmDoc := make([]byte, 0, len(r.Frontmatter)+len(delim)*2+3)
		fmDoc = append(fmDoc, delim...)
		fmDoc = append(fmDoc, '\n')
		fmDoc = append(fmDoc, r.Frontmatter...)
		fmDoc = append(fmDoc, '\n')
		fmDoc = append(fmDoc, delim...)
		fmDoc = append(fmDoc, '\n')
		if parsed, err := markdown.ParseDocument(fmDoc); err == nil && parsed.Snapshot.Root().Slot(0).Len() > 0 {
			n0 := parsed.Snapshot.Root().Slot(0).Child(0)
			if n0.Kind() == profile.KindFrontmatter {
				props = cloneFrontmatterProps(profile.FrontmatterPropsOf(n0))
				for _, p := range props {
					if strings.EqualFold(p.Key, "title") {
						if t := strings.TrimSpace(p.Value); t != "" {
							fmTitle = strings.Clone(t)
						}
						break
					}
				}
			}
		}
	}

	var aliases []string
	if len(r.Aliases) > 0 {
		aliases = append([]string(nil), r.Aliases...)
	}
	if fmTitle != "" && !strings.EqualFold(fmTitle, title) {
		hasAlias := false
		for _, a := range aliases {
			if strings.EqualFold(a, fmTitle) {
				hasAlias = true
				break
			}
		}
		if !hasAlias {
			aliases = append(aliases, fmTitle)
		}
	}

	var tags []string
	if len(r.Tags) > 0 {
		tags = append([]string(nil), r.Tags...)
	}

	var links []WikilinkRef
	if len(r.Wikilinks) > 0 {
		links = make([]WikilinkRef, len(r.Wikilinks))
		for i, wl := range r.Wikilinks {
			links[i] = WikilinkRef{
				Target:  wl.Target,
				Heading: wl.Heading,
				Alias:   wl.Alias,
				Raw:     wl.Raw,
				Line:    wl.Line,
				Context: wl.Context,
			}
		}
	}

	var headings []HeadingRef
	if len(r.Headings) > 0 {
		headings = make([]HeadingRef, len(r.Headings))
		for i, h := range r.Headings {
			headings[i] = HeadingRef{
				Level: h.Level,
				Text:  h.Text,
				Line:  h.Line,
			}
		}
	}

	mtime := time.UnixMilli(r.ModTimeMs)
	var fid fileIdentity
	if fi, serr := os.Stat(absPath); serr == nil {
		mtime = fi.ModTime()
		fid = fileIdentityFromInfo(fi)
	}

	return NoteMeta{
		Path:       absPath,
		VaultRoot:  absRoot,
		RelPath:    r.RelPath,
		PageKey:    key,
		Title:      title,
		Folder:     folder,
		Breadcrumb: breadcrumb,
		Properties: props,
		Aliases:    aliases,
		Tags:       tags,
		Wikilinks:  links,
		Headings:   headings,
		Mtime:      mtime,
		Size:       r.Size,
		WordCount:  r.WordCount,
		Excerpt:    r.Excerpt,
		fileID:     fid,
	}
}
