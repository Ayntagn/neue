package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/caelyreth/incipit/internal/core/vaultcontext"
	"github.com/caelyreth/incipit/modules/vaultcore"
	"github.com/go-text/typesetting/segmenter"
	"golang.org/x/text/cases"
	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
)

const maxContextK = 10000

type contextPassage struct {
	Path    string  `json:"path"`
	RelPath string  `json:"relPath"`
	Vault   string  `json:"vault"`
	Heading string  `json:"heading,omitempty"`
	Score   float64 `json:"score"`
	Offset  int     `json:"offset"`
	Snippet string  `json:"snippet"`
}

// mirroredVaultContextJSON matches vaultcontext.Index's exported MarshalJSON
// representation so we can invoke vaultcore's NEON SIMD TopKCosine with any
// user-requested --k (not just vaultcontext's internal 5-chunk chat cap).
type mirroredVaultContextJSON struct {
	Dimension   int            `json:"dimension"`
	Paths       []string       `json:"files"`
	Frequencies map[string]int `json:"docFrequencies"`
	CorpusSize  *int           `json:"tfidfTotalDocs"`
	Chunks      []struct {
		File   int       `json:"file"`
		Offset int       `json:"byteOffset"`
		Text   string    `json:"text"`
		Vector []float32 `json:"vector"`
	} `json:"chunks"`
}

func (s *session) runContext(args []string) (*cmdResult, error) {
	var (
		queryParts []string
		k          = 8
		depth      = vaultcontext.Balanced
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--k":
			if i+1 >= len(args) {
				return nil, errUsage("--k requires a positive integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return nil, errUsage("--k must be a positive integer")
			}
			k = n
		case strings.HasPrefix(tok, "--k="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--k="))
			if err != nil || n < 1 {
				return nil, errUsage("--k must be a positive integer")
			}
			k = n
		case tok == "--depth":
			if i+1 >= len(args) {
				return nil, errUsage("--depth requires quick | balanced | deep")
			}
			i++
			d, derr := parseContextDepth(args[i])
			if derr != nil {
				return nil, derr
			}
			depth = d
		case strings.HasPrefix(tok, "--depth="):
			d, derr := parseContextDepth(strings.TrimPrefix(tok, "--depth="))
			if derr != nil {
				return nil, derr
			}
			depth = d
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for context: %s", tok)
		default:
			queryParts = append(queryParts, tok)
		}
	}

	query := strings.TrimSpace(strings.Join(queryParts, " "))
	if query == "" {
		return nil, errUsage("context requires a <query>")
	}

	targets, err := s.targetVaultRoots(true)
	if err != nil {
		return nil, err
	}
	if err := s.ensureIndexed(targets); err != nil {
		return nil, err
	}
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}

	vaultScope := ""
	if strings.TrimSpace(s.opts.Vault) != "" && len(targets) == 1 {
		vaultScope = targets[0].Root
	}
	notes := idx.Notes(vaultScope)

	type docOrigin struct {
		absPath   string
		relPath   string
		vaultRoot string
		raw       string
	}
	origins := make(map[string]docOrigin, len(notes))
	docs := make([]vaultcontext.Document, 0, len(notes))
	multiVault := len(targets) > 1 && vaultScope == ""

	for i, n := range notes {
		rawBytes, _, rerr := readNoteFile(n.VaultRoot, n.Path, n.RelPath)
		if rerr != nil {
			continue
		}
		rawStr := string(rawBytes)
		docKey := strings.TrimPrefix(n.RelPath, "/")
		if multiVault {
			docKey = fmt.Sprintf("v%d/%s", i, docKey)
		}
		if _, dup := origins[docKey]; dup {
			docKey = fmt.Sprintf("n%d/%s", i, docKey)
		}
		origins[docKey] = docOrigin{
			absPath:   n.Path,
			relPath:   n.RelPath,
			vaultRoot: n.VaultRoot,
			raw:       rawStr,
		}
		docs = append(docs, vaultcontext.Document{
			Path: docKey,
			Text: rawStr,
		})
	}

	vcIdx, err := vaultcontext.Build(s.ctx, docs, depth)
	if err != nil {
		return nil, errInternal("build vaultcontext index: %v", err)
	}

	// Clamp k cleanly to 1 <= k <= min(corpusChunks, maxContextK) (or 0 for empty
	// corpus) before any slice allocation or int32 narrowing.
	chunkCount := vcIdx.ChunkCount()
	effectiveK := 0
	if chunkCount > 0 {
		capK := min(chunkCount, maxContextK)
		effectiveK = min(max(1, k), capK)
	}
	passages := make([]contextPassage, 0, effectiveK)
	if effectiveK > 0 {
		rawJSON, merr := vcIdx.MarshalJSON()
		if merr != nil {
			return nil, errInternal("serialize vaultcontext index: %v", merr)
		}
		var snap mirroredVaultContextJSON
		if uerr := json.Unmarshal(rawJSON, &snap); uerr != nil {
			return nil, errInternal("decode vaultcontext index: %v", uerr)
		}

		dims := snap.Dimension
		corpusSize := len(snap.Chunks)
		if snap.CorpusSize != nil && *snap.CorpusSize > 0 {
			corpusSize = *snap.CorpusSize
		}
		queryVec := buildContextQueryVector(query, snap.Frequencies, corpusSize, dims)
		queryNorm := l2Norm(queryVec)

		if queryNorm > 0 && dims > 0 && len(snap.Chunks) > 0 {
			topK := min(effectiveK, len(snap.Chunks))
			flat := make([]float32, len(snap.Chunks)*dims)
			for row, ch := range snap.Chunks {
				copy(flat[row*dims:(row+1)*dims], ch.Vector)
			}
			corpusBuf := vaultcore.PackFloat32Buffer(flat)

			var hits []vaultcore.VectorHit
			eng, engErr := vaultcore.NewEngine()
			if engErr == nil && eng != nil {
				hits, err = eng.TopKCosine(queryVec, corpusBuf, int32(dims), int32(topK))
				if errors.Is(err, errors.ErrUnsupported) {
					hits, err = vaultcore.TopKCosinePureGo(queryVec, corpusBuf, int32(dims), int32(topK))
				}
			} else {
				hits, err = vaultcore.TopKCosinePureGo(queryVec, corpusBuf, int32(dims), int32(topK))
			}
			if err != nil {
				return nil, errInternal("vaultcore TopKCosine: %v", err)
			}

			for _, hit := range hits {
				ci := int(hit.Index)
				if ci < 0 || ci >= len(snap.Chunks) {
					continue
				}
				ch := snap.Chunks[ci]
				if ch.File < 0 || ch.File >= len(snap.Paths) {
					continue
				}
				score := float64(hit.Score)
				if score <= 0 || math.IsNaN(score) || math.IsInf(score, 0) {
					continue
				}
				if score > 1 {
					score = 1
				}
				docKey := snap.Paths[ch.File]
				orig := origins[docKey]
				heading := headingAtByteOffset(orig.raw, ch.Offset)
				snippet := strings.TrimSpace(ch.Text)
				if len(snippet) > 400 {
					snippet = truncateUTF8String(snippet, 400) + "..."
				}
				passages = append(passages, contextPassage{
					Path:    orig.absPath,
					RelPath: orig.relPath,
					Vault:   orig.vaultRoot,
					Heading: heading,
					Score:   math.Round(score*10000) / 10000,
					Offset:  ch.Offset,
					Snippet: snippet,
				})
			}
		}
	}

	var human strings.Builder
	if len(passages) == 0 {
		human.WriteString("No relevant passages found.\n")
	} else {
		for i, p := range passages {
			hdr := p.RelPath
			if p.Heading != "" {
				hdr += " § " + p.Heading
			}
			fmt.Fprintf(&human, "%d. %s (score=%.4f)\n   %s\n\n", i+1, hdr, p.Score, strings.ReplaceAll(p.Snippet, "\n", " "))
		}
	}

	return &cmdResult{
		Cmd:     "context",
		ListKey: "passages",
		Data: map[string]any{
			"query":      query,
			"k":          effectiveK,
			"depth":      string(depth),
			"nativeSIMD": vaultcontext.UsingNativeSIMD(),
			"chunkCount": chunkCount,
			"count":      len(passages),
			"passages":   passages,
		},
		Human: human.String(),
	}, nil
}

func parseContextDepth(raw string) (vaultcontext.Depth, *CLIError) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "quick":
		return vaultcontext.Quick, nil
	case "balanced":
		return vaultcontext.Balanced, nil
	case "deep":
		return vaultcontext.Deep, nil
	default:
		return "", errUsage("invalid --depth %q (expected: quick | balanced | deep)", raw)
	}
}

// buildContextQueryVector matches vaultcontext's Fast 256d TF-IDF embedder
// exactly so query vectors align 1:1 with vaultcontext.Build chunk vectors.
func buildContextQueryVector(query string, frequencies map[string]int, corpusSize, dims int) []float32 {
	if dims <= 0 {
		return nil
	}
	text := norm.NFC.String(cases.Lower(language.Und).String(query))
	var seg segmenter.Segmenter
	seg.InitWithString(text)
	counts := map[string]int{}
	start, letters := 0, 0
	graphemes := seg.GraphemeIterator()
	for graphemes.Next() {
		span := graphemes.Grapheme()
		if first := span.Text[0]; unicode.IsLetter(first) || unicode.IsNumber(first) {
			if letters == 0 {
				start = span.OffsetInBytes
			}
			letters++
			continue
		}
		if letters >= 2 {
			counts[text[start:span.OffsetInBytes]]++
		}
		letters = 0
	}
	if letters >= 2 {
		counts[text[start:]]++
	}

	weights := make([]float32, dims)
	n := max(1, corpusSize)
	for _, token := range slices.Sorted(maps.Keys(counts)) {
		df := max(0, frequencies[token])
		idf := math.Log(float64(n+1)/float64(df+1)) + 1.0
		weight := math.Log(1+float64(counts[token])) * idf
		var bucket uint8 = 5381 & 0xff
		for i := range len(token) {
			bucket = bucket*33 + token[i]
		}
		weights[int(bucket)%dims] += float32(weight)
	}
	if n := l2Norm(weights); n > 0 {
		for i, w := range weights {
			weights[i] = float32(float64(w) / n)
		}
	}
	return weights
}

func l2Norm(v []float32) float64 {
	var sum float64
	for _, x := range v {
		f := float64(x)
		sum += f * f
	}
	return math.Sqrt(sum)
}

func truncateUTF8String(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xc0) == 0x80 {
		cut--
	}
	return s[:cut]
}
