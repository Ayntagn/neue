package vault

import (
	"path/filepath"
	"strings"
)

// ResolveWikilink resolves an Obsidian [[target]] link from fromPath using
// Obsidian's shortest-path, relative, stem, and alias rules.
func (idx *VaultIndex) ResolveWikilink(fromPath, target string) (string, bool) {
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	return idx.resolveWikilinkLocked(fromPath, target)
}

// WikilinkTarget returns a short stem when it identifies a single indexed
// note, and the vault-relative path otherwise.
func (idx *VaultIndex) WikilinkTarget(absPath string) string {
	stem := strings.TrimSuffix(filepath.Base(absPath), filepath.Ext(absPath))
	idx.mu.RLock()
	defer idx.mu.RUnlock()
	n := idx.notes[absPath]
	if n == nil {
		return stem
	}
	key := strings.ToLower(stem)
	unique := true
	for _, bucket := range []noteBucket{idx.links.byRelNoExt[key], idx.links.byTitleLower[key], idx.links.byAliasLower[key]} {
		bucket.forEach(func(other *indexedNote) { unique = unique && other.path == absPath })
	}
	if resolved, ok := idx.resolveWikilinkLocked("", stem); unique && ok && resolved == absPath {
		return stem
	}
	return strings.TrimSuffix(n.relPath, filepath.Ext(n.relPath))
}

func (idx *VaultIndex) resolveWikilinkLocked(fromPath, rawTarget string) (string, bool) {
	t := strings.TrimSpace(rawTarget)
	if pipe := strings.IndexByte(t, '|'); pipe >= 0 {
		t = strings.TrimSpace(t[:pipe])
	}
	if hash := strings.IndexByte(t, '#'); hash >= 0 {
		t = strings.TrimSpace(t[:hash])
	}
	if t == "" {
		// Same-note heading link [[#Heading]].
		if fromPath != "" {
			if abs, err := normalizeAbsPath(fromPath); err == nil {
				if tn, ok := idx.notes[abs]; ok {
					return tn.path, true
				}
			}
		}
		return "", false
	}

	t = filepath.ToSlash(strings.TrimPrefix(t, "./"))
	tLower := strings.ToLower(t)
	tStemLower := strings.TrimSuffix(tLower, ".md")
	tStemLower = strings.TrimSuffix(tStemLower, ".markdown")

	fromAbs, _ := normalizeAbsPath(fromPath)
	fromVault := ""
	fromDir := ""
	if fn, ok := idx.notes[fromAbs]; ok {
		fromVault = fn.vaultRoot
		fromDir = filepath.ToSlash(filepath.Dir(fn.relPath))
	}

	type candidate struct {
		path  string
		score int
	}
	var best candidate
	considerNote := func(n *indexedNote, baseScore int) {
		score := baseScore
		if fromVault != "" && n.vaultRoot == fromVault {
			score += 10
			if fromDir != "" && filepath.ToSlash(filepath.Dir(n.relPath)) == fromDir {
				score += 5
			}
		}
		if score > best.score || (score == best.score && (best.path == "" || n.path < best.path)) {
			best = candidate{path: n.path, score: score}
		}
	}
	consider := func(b noteBucket, baseScore int) {
		if b.first == nil {
			return
		}
		considerNote(b.first, baseScore)
		for _, n := range b.rest {
			considerNote(n, baseScore)
		}
	}

	// Fast O(1) lookup via precomputed compact maps built in rebuildDerivedLocked.
	// Evaluate every matching tier so same-vault (+10) / same-dir (+5) bonuses
	// rank identically to a full scan.
	consider(idx.links.byRelNoExt[tStemLower], 100)
	if strings.Contains(tStemLower, "/") {
		consider(idx.links.bySuffix[tStemLower], 90)
	} else {
		consider(idx.links.byTitleLower[tStemLower], 80)
	}
	consider(idx.links.byAliasLower[tStemLower], 60)
	if best.path == "" {
		return "", false
	}
	return best.path, true
}
