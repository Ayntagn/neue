package vault

import (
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

func (b *NativeFastBackend) getOrOpen(absRoot string) (vaultcore.Vault, error) {
	b.mu.RLock()
	v, ok := b.vaults[absRoot]
	b.mu.RUnlock()
	if ok {
		return v, nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if v, ok := b.vaults[absRoot]; ok {
		return v, nil
	}
	v, _, err := vaultcore.OpenVault(absRoot)
	if err != nil {
		return nil, err
	}
	b.vaults[absRoot] = v
	return v, nil
}

// ScanVault scans root in parallel using Rust vaultcore to populate the
// off-heap search/fuzzy corpus, and enriches every note with full metadata
// (Body, Aliases, plain-text Excerpt, Wikilink locations, Headings) so initial
// mount has 100% parity with incremental indexing.
func (b *NativeFastBackend) ScanVault(root string) ([]NoteMeta, error) {
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		return nil, err
	}
	v, err := b.getOrOpen(absRoot)
	if err != nil {
		return nil, err
	}
	raw, err := v.Scan()
	if err != nil {
		return nil, err
	}

	out := make([]NoteMeta, len(raw))
	parseOne := func(i int) {
		r := raw[i]
		absPath := filepath.Join(absRoot, filepath.FromSlash(r.RelPath))
		if norm, nerr := normalizeAbsPath(absPath); nerr == nil {
			absPath = norm
		}
		if full, serr := scanMarkdownFile(absPath, absRoot, 0); serr == nil {
			out[i] = full
		} else {
			out[i] = b.convertMeta(absRoot, r)
		}
	}

	workers := min(runtime.GOMAXPROCS(0), 8)
	if len(raw) >= 32 && workers > 1 {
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
					parseOne(i)
				}
			}(start, end)
		}
		wg.Wait()
	} else {
		for i := range raw {
			parseOne(i)
		}
	}

	if b.mgr != nil && len(out) > 0 {
		paths := make([]string, len(out))
		for i := range out {
			paths[i] = out[i].Path
		}
		if keys, kerr := b.mgr.EnsureNoteKeys(paths); kerr == nil {
			for i := range out {
				if k, ok := keys[out[i].Path]; ok {
					out[i].PageKey = k
				}
			}
		}
	}
	return out, nil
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
	v, err := b.getOrOpen(abs)
	if err != nil {
		return nil, err
	}
	return v.FuzzyPaths(query, limit)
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

func (b *NativeFastBackend) convertMeta(absRoot string, r vaultcore.NoteMeta) NoteMeta {
	absPath := filepath.Join(absRoot, filepath.FromSlash(r.RelPath))
	folder, breadcrumb := "", ""
	dir := filepath.ToSlash(filepath.Dir(r.RelPath))
	if dir != "." && dir != "" {
		parts := strings.Split(dir, "/")
		folder = parts[0]
		breadcrumb = strings.Join(parts, " / ")
	}
	meta := NoteMeta{
		Path:       absPath,
		VaultRoot:  absRoot,
		RelPath:    r.RelPath,
		Title:      r.Title,
		Folder:     folder,
		Breadcrumb: breadcrumb,
		Tags:       r.Tags,
		Mtime:      time.UnixMilli(r.ModTimeMs),
		Size:       r.Size,
		WordCount:  r.WordCount,
	}
	if len(r.Frontmatter) > 0 {
		fmText := string(r.Frontmatter)
		if !strings.HasPrefix(strings.TrimSpace(fmText), "---") {
			fmText = "---\n" + fmText + "\n---\n"
		}
		if parsed, err := markdown.ParseDocument([]byte(fmText)); err == nil && parsed.Snapshot.Root().Slot(0).Len() > 0 {
			n0 := parsed.Snapshot.Root().Slot(0).Child(0)
			if n0.Kind() == profile.KindFrontmatter {
				meta.Properties = profile.FrontmatterPropsOf(n0)
			}
		}
	}
	for _, rawLink := range r.Wikilinks {
		target, alias, _ := strings.Cut(rawLink, "|")
		noteTarget, heading, _ := strings.Cut(target, "#")
		meta.Wikilinks = append(meta.Wikilinks, WikilinkRef{
			Target:  strings.TrimSpace(noteTarget),
			Heading: strings.TrimSpace(heading),
			Alias:   strings.TrimSpace(alias),
			Raw:     rawLink,
		})
	}
	for _, h := range r.Headings {
		trimmed := strings.TrimSpace(h)
		level := 0
		for level < len(trimmed) && trimmed[level] == '#' {
			level++
		}
		text := strings.TrimSpace(trimmed[level:])
		if level == 0 {
			level = 1
		}
		if text != "" {
			meta.Headings = append(meta.Headings, HeadingRef{Level: level, Text: text})
		}
	}
	return meta
}
