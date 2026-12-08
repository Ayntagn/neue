package vaultcore

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/native"
)

// OpenVault opens a stateful Vault rooted at rootDir using the Rust native
// module when available, automatically falling back to pure Go when native
// loading returns errors.ErrUnsupported. The boolean reports whether the
// native Rust implementation is active.
func OpenVault(rootDir string) (Vault, bool, error) {
	eng, err := NewEngine()
	if err == nil {
		v, openErr := eng.Open(rootDir)
		if openErr == nil {
			return v, true, nil
		}
		if !errors.Is(openErr, errors.ErrUnsupported) {
			return nil, false, openErr
		}
	} else if !errors.Is(err, errors.ErrUnsupported) {
		return nil, false, err
	}
	v, fbErr := NewPureGoVault(rootDir)
	return v, false, fbErr
}

// ScanVault is a convenience helper that opens rootDir, scans all Markdown
// files, closes the handle, and returns sorted NoteMeta.
func ScanVault(rootDir string) ([]NoteMeta, error) {
	v, _, err := OpenVault(rootDir)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	return v.Scan()
}

// SearchVault is a convenience helper that scans rootDir and searches query.
func SearchVault(rootDir, query string, limit int) ([]SearchHit, error) {
	v, _, err := OpenVault(rootDir)
	if err != nil {
		return nil, err
	}
	defer v.Close()
	if _, err := v.Scan(); err != nil {
		return nil, err
	}
	return v.Search(query, limit)
}

// PackFloat32Buffer allocates a zero-copy native.Buffer and writes vecs in
// little-endian IEEE 754 float32 format.
func PackFloat32Buffer(vecs []float32) *native.Buffer {
	buf := native.NewBuffer(len(vecs) * 4)
	raw := buf.Bytes()
	for i, v := range vecs {
		binary.LittleEndian.PutUint32(raw[i*4:i*4+4], math.Float32bits(v))
	}
	return buf
}

// NewPureGoVault opens a pure-Go fallback Vault rooted at rootDir.
func NewPureGoVault(rootDir string) (Vault, error) {
	info, err := os.Stat(rootDir)
	if err != nil || !info.IsDir() {
		return nil, ErrInvalidRoot
	}
	return &pureGoVault{
		root:   rootDir,
		byPath: make(map[string]int),
	}, nil
}

type parsedNoteGo struct {
	meta       NoteMeta
	body       string
	lowerBody  string
	lowerTitle string
	lowerPath  string
}

type pureGoVault struct {
	root   string
	mu     sync.RWMutex
	notes  []parsedNoteGo
	byPath map[string]int
}

func (v *pureGoVault) Close() error {
	v.mu.Lock()
	v.notes = nil
	v.byPath = nil
	v.mu.Unlock()
	return nil
}

func (v *pureGoVault) rebuildIndexLocked() {
	sort.Slice(v.notes, func(i, j int) bool {
		return v.notes[i].meta.RelPath < v.notes[j].meta.RelPath
	})
	v.byPath = make(map[string]int, len(v.notes))
	for i := range v.notes {
		v.byPath[v.notes[i].meta.RelPath] = i
	}
}

func (v *pureGoVault) Scan() ([]NoteMeta, error) {
	var parsed []parsedNoteGo
	err := filepath.WalkDir(v.root, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != v.root && (strings.HasPrefix(name, ".") || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, ".tmp-") || strings.HasSuffix(name, "~") {
			return nil
		}
		if !d.Type().IsRegular() {
			if d.Type()&fs.ModeSymlink == 0 {
				return nil
			}
			info, statErr := os.Stat(path)
			if statErr != nil || !info.Mode().IsRegular() {
				return nil
			}
		}
		if !isMarkdownFileName(name) {
			return nil
		}
		rel, relErr := filepath.Rel(v.root, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		note, readErr := readAndParseGo(rel, path)
		if readErr == nil {
			parsed = append(parsed, note)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	sort.Slice(parsed, func(i, j int) bool {
		return parsed[i].meta.RelPath < parsed[j].meta.RelPath
	})
	metas := make([]NoteMeta, len(parsed))
	for i := range parsed {
		metas[i] = cloneMeta(parsed[i].meta)
	}

	v.mu.Lock()
	v.notes = parsed
	v.byPath = make(map[string]int, len(parsed))
	for i := range parsed {
		v.byPath[parsed[i].meta.RelPath] = i
	}
	v.mu.Unlock()
	return metas, nil
}

func (v *pureGoVault) UpdateFile(relPath string) (NoteMeta, error) {
	cleanRel, err := sanitizeRelPathGo(relPath)
	if err != nil {
		return NoteMeta{}, err
	}
	full := filepath.Join(v.root, filepath.FromSlash(cleanRel))
	note, err := readAndParseGo(cleanRel, full)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return NoteMeta{}, ErrNotFound
		}
		return NoteMeta{}, err
	}
	meta := cloneMeta(note.meta)

	v.mu.Lock()
	if v.byPath == nil {
		v.byPath = make(map[string]int)
	}
	if idx, ok := v.byPath[cleanRel]; ok {
		v.notes[idx] = note
	} else {
		v.notes = append(v.notes, note)
		v.rebuildIndexLocked()
	}
	v.mu.Unlock()
	return meta, nil
}

func (v *pureGoVault) RemoveFile(relPath string) error {
	cleanRel, err := sanitizeRelPathGo(relPath)
	if err != nil {
		return err
	}
	v.mu.Lock()
	if idx, ok := v.byPath[cleanRel]; ok {
		v.notes = append(v.notes[:idx], v.notes[idx+1:]...)
		v.rebuildIndexLocked()
	}
	v.mu.Unlock()
	return nil
}

func (v *pureGoVault) Search(query string, limit int) ([]SearchHit, error) {
	q := strings.TrimSpace(query)
	if q == "" || limit <= 0 {
		return nil, nil
	}
	needle := []byte(strings.ToLower(q))

	v.mu.RLock()
	notes := v.notes
	var hits []SearchHit
	for i := range notes {
		if hit, ok := scoreSearchNoteGo(&notes[i], needle); ok {
			hits = append(hits, hit)
		}
	}
	v.mu.RUnlock()

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].RelPath < hits[j].RelPath
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (v *pureGoVault) FuzzyPaths(query string, limit int) ([]FuzzyHit, error) {
	if limit <= 0 {
		return nil, nil
	}
	q := strings.TrimSpace(query)

	v.mu.RLock()
	defer v.mu.RUnlock()

	if q == "" {
		n := min(limit, len(v.notes))
		hits := make([]FuzzyHit, 0, n)
		for i := 0; i < n; i++ {
			hits = append(hits, FuzzyHit{
				RelPath: v.notes[i].meta.RelPath,
				Title:   v.notes[i].meta.Title,
				Score:   0,
			})
		}
		return hits, nil
	}

	qRunes := []rune(strings.ToLower(q))
	var hits []FuzzyHit
	for i := range v.notes {
		note := &v.notes[i]
		pScore, pOK := fuzzyScoreGo(qRunes, note.lowerPath)
		tScore, tOK := fuzzyScoreGo(qRunes, note.lowerTitle)
		if tOK {
			tScore += 10
		}
		if !pOK && !tOK {
			continue
		}
		best := pScore
		if !pOK || (tOK && tScore > pScore) {
			best = tScore
		}
		hits = append(hits, FuzzyHit{
			RelPath: note.meta.RelPath,
			Title:   note.meta.Title,
			Score:   best,
		})
	}

	sort.Slice(hits, func(i, j int) bool {
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		return hits[i].RelPath < hits[j].RelPath
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (v *pureGoVault) TopKCosine(query []float32, corpus *native.Buffer, dims int32, k int32) ([]VectorHit, error) {
	return TopKCosinePureGo(query, corpus, dims, k)
}

// TopKCosinePureGo computes Top-K cosine similarity in pure Go (scalar fallback).
func TopKCosinePureGo(query []float32, corpus *native.Buffer, dims int32, k int32) ([]VectorHit, error) {
	if dims <= 0 || len(query) != int(dims) {
		return nil, ErrInvalidDims
	}
	d := int(dims)
	rowBytes := d * 4
	var raw []byte
	if corpus != nil {
		raw = corpus.Bytes()
	}
	if len(raw)%rowBytes != 0 {
		return nil, ErrInvalidDims
	}
	if k <= 0 || len(raw) == 0 {
		return nil, nil
	}

	var qNormSq float32
	for _, v := range query {
		qNormSq += v * v
	}
	if qNormSq <= 0 || math.IsNaN(float64(qNormSq)) || math.IsInf(float64(qNormSq), 0) {
		return nil, nil
	}
	invQNorm := float32(1.0 / math.Sqrt(float64(qNormSq)))

	n := len(raw) / rowBytes
	kLim := min(int(k), n)
	hits := make([]VectorHit, 0, kLim+1)

	for row := 0; row < n; row++ {
		base := row * rowBytes
		var dot, rNormSq float32
		for j := 0; j < d; j++ {
			off := base + j*4
			bv := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			dot += query[j] * bv
			rNormSq += bv * bv
		}
		var score float32
		if rNormSq > 0 && !math.IsNaN(float64(rNormSq)) && !math.IsInf(float64(rNormSq), 0) {
			score = dot * invQNorm / float32(math.Sqrt(float64(rNormSq)))
		}
		item := VectorHit{Index: int32(row), Score: score}
		if len(hits) < kLim {
			hits = append(hits, item)
			if len(hits) == kLim {
				sortVectorHits(hits)
			}
		} else if vectorHitBetter(item, hits[kLim-1]) {
			hits[kLim-1] = item
			for idx := kLim - 1; idx > 0 && vectorHitBetter(hits[idx], hits[idx-1]); idx-- {
				hits[idx], hits[idx-1] = hits[idx-1], hits[idx]
			}
		}
	}
	sortVectorHits(hits)
	if len(hits) > kLim {
		hits = hits[:kLim]
	}
	return hits, nil
}

func vectorHitBetter(a, b VectorHit) bool {
	if a.Score != b.Score {
		return a.Score > b.Score
	}
	return a.Index < b.Index
}

func sortVectorHits(hits []VectorHit) {
	sort.Slice(hits, func(i, j int) bool {
		return vectorHitBetter(hits[i], hits[j])
	})
}

func sanitizeRelPathGo(relPath string) (string, error) {
	norm := strings.ReplaceAll(relPath, "\\", "/")
	trimmed := strings.TrimPrefix(norm, "./")
	if trimmed == "" || strings.HasPrefix(trimmed, "/") {
		return "", ErrInvalidPath
	}
	for _, part := range strings.Split(trimmed, "/") {
		if part == "" || part == "." || part == ".." {
			return "", ErrInvalidPath
		}
	}
	return trimmed, nil
}

func readAndParseGo(relPath, fullPath string) (parsedNoteGo, error) {
	info, err := os.Stat(fullPath)
	if err != nil {
		return parsedNoteGo{}, err
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return parsedNoteGo{}, err
	}
	return parseMarkdownGo(relPath, info.ModTime().UnixMilli(), raw), nil
}

func scoreSearchNoteGo(note *parsedNoteGo, needle []byte) (SearchHit, bool) {
	titleMatch := bytes.Contains([]byte(note.lowerTitle), needle)
	pathMatch := bytes.Contains([]byte(note.lowerPath), needle)
	bodyBytes := []byte(note.lowerBody)
	firstOff := bytes.Index(bodyBytes, needle)

	if !titleMatch && !pathMatch && firstOff < 0 {
		return SearchHit{}, false
	}

	score := 0
	if titleMatch {
		score += 200
	}
	if pathMatch {
		score += 100
	}

	line := 1
	byteOffset := 0
	var snippet string
	if firstOff >= 0 {
		count := 1
		pos := firstOff + len(needle)
		for count < 50 && pos < len(bodyBytes) {
			rel := bytes.Index(bodyBytes[pos:], needle)
			if rel < 0 {
				break
			}
			count++
			pos += rel + len(needle)
		}
		score += count * 10
		if firstOff < 256 {
			score += 50
		}
		line = 1 + bytes.Count(bodyBytes[:firstOff], []byte{'\n'})
		byteOffset = firstOff
		snippet = extractSnippetGo(note.body, firstOff, len(needle))
	} else {
		snippet = extractSnippetGo(note.body, 0, 0)
	}

	return SearchHit{
		RelPath:    note.meta.RelPath,
		Title:      note.meta.Title,
		Score:      score,
		Line:       line,
		ByteOffset: byteOffset,
		Snippet:    snippet,
	}, true
}

func extractSnippetGo(body string, matchByteOff, matchLen int) string {
	if body == "" {
		return ""
	}
	center := min(matchByteOff, len(body))
	for center > 0 && !utf8.RuneStart(body[center]) {
		center--
	}
	start := max(center-40, 0)
	for start > 0 && !utf8.RuneStart(body[start]) {
		start--
	}
	end := min(center+matchLen+80, len(body))
	for end < len(body) && !utf8.RuneStart(body[end]) {
		end++
	}

	slice := body[start:end]
	var out strings.Builder
	out.Grow(len(slice))
	prevSpace := false
	for _, r := range slice {
		if r == '\n' || r == '\r' || r == '\t' || r == ' ' {
			if !prevSpace && out.Len() > 0 {
				out.WriteByte(' ')
				prevSpace = true
			}
		} else {
			out.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.TrimSpace(out.String())
}

func fuzzyScoreGo(query []rune, target string) (int, bool) {
	if len(query) == 0 {
		return 0, true
	}
	qi := 0
	score := 0
	prevMatchIdx := -1
	firstMatchIdx := -1
	var prevCh rune
	hasPrev := false
	targetLen := 0

	for idx, ch := range []rune(target) {
		targetLen = idx + 1
		if qi < len(query) && ch == query[qi] {
			score += 10
			if firstMatchIdx < 0 {
				firstMatchIdx = idx
				if idx == 0 {
					score += 25
				}
			}
			if prevMatchIdx >= 0 && idx == prevMatchIdx+1 {
				score += 15
			}
			if idx == 0 || (hasPrev && (prevCh == '/' || prevCh == '-' || prevCh == '_' || prevCh == ' ' || prevCh == '.')) {
				score += 20
			}
			prevMatchIdx = idx
			qi++
		}
		prevCh = ch
		hasPrev = true
	}

	if qi != len(query) {
		return 0, false
	}
	if targetLen == len(query) {
		score += 100
	}
	score -= targetLen
	return score, true
}

func cloneMeta(m NoteMeta) NoteMeta {
	out := m
	if len(m.Frontmatter) > 0 {
		out.Frontmatter = append([]byte(nil), m.Frontmatter...)
	} else {
		out.Frontmatter = nil
	}
	if len(m.Tags) > 0 {
		out.Tags = append([]string(nil), m.Tags...)
	} else {
		out.Tags = nil
	}
	if len(m.Wikilinks) > 0 {
		out.Wikilinks = append([]string(nil), m.Wikilinks...)
	} else {
		out.Wikilinks = nil
	}
	if len(m.Headings) > 0 {
		out.Headings = append([]string(nil), m.Headings...)
	} else {
		out.Headings = nil
	}
	return out
}
