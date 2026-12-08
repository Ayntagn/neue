package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type searchHitData struct {
	Path    string   `json:"path"`
	RelPath string   `json:"relPath"`
	Vault   string   `json:"vault"`
	Title   string   `json:"title"`
	Score   float64  `json:"score"`
	Snippet string   `json:"snippet,omitempty"`
	Tags    []string `json:"tags"`
	Aliases []string `json:"aliases"`
}

func (s *session) runSearch(args []string) (*cmdResult, error) {
	var (
		queryParts []string
		tagFilter  string
		folder     string
		alias      string
		limit      = 20
		offset     = 0
	)

	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--tag":
			if i+1 >= len(args) {
				return nil, errUsage("--tag requires a value")
			}
			i++
			tagFilter = args[i]
		case strings.HasPrefix(tok, "--tag="):
			tagFilter = strings.TrimPrefix(tok, "--tag=")
		case tok == "--folder":
			if i+1 >= len(args) {
				return nil, errUsage("--folder requires a value")
			}
			i++
			folder = args[i]
		case strings.HasPrefix(tok, "--folder="):
			folder = strings.TrimPrefix(tok, "--folder=")
		case tok == "--alias":
			if i+1 >= len(args) {
				return nil, errUsage("--alias requires a value")
			}
			i++
			alias = args[i]
		case strings.HasPrefix(tok, "--alias="):
			alias = strings.TrimPrefix(tok, "--alias=")
		case tok == "--limit":
			if i+1 >= len(args) {
				return nil, errUsage("--limit requires an integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return nil, errUsage("--limit must be a positive integer")
			}
			limit = n
		case strings.HasPrefix(tok, "--limit="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--limit="))
			if err != nil || n < 1 {
				return nil, errUsage("--limit must be a positive integer")
			}
			limit = n
		case tok == "--offset":
			if i+1 >= len(args) {
				return nil, errUsage("--offset requires a non-negative integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return nil, errUsage("--offset must be a non-negative integer")
			}
			offset = n
		case strings.HasPrefix(tok, "--offset="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--offset="))
			if err != nil || n < 0 {
				return nil, errUsage("--offset must be a non-negative integer")
			}
			offset = n
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for search: %s", tok)
		default:
			queryParts = append(queryParts, tok)
		}
	}

	query := strings.TrimSpace(strings.Join(queryParts, " "))
	tagFilter = strings.TrimPrefix(strings.TrimSpace(tagFilter), "#")
	folder = strings.Trim(strings.ReplaceAll(strings.TrimSpace(folder), "\\", "/"), "/")
	alias = strings.TrimSpace(alias)

	if query == "" && tagFilter == "" && folder == "" && alias == "" {
		return nil, errUsage("search requires a <query> or at least one filter (--tag, --folder, --alias)")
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

	var matched []searchHitData
	if query != "" {
		allNotesCount := len(idx.Notes(vaultScope))
		fetchLimit := max(allNotesCount, offset+limit)
		if fetchLimit < 50 {
			fetchLimit = 50
		}
		rawHits := idx.SearchWithFolderScope(query, vaultScope, folder, fetchLimit)
		for _, h := range rawHits {
			meta, ok := idx.Note(h.Path)
			if !ok {
				continue
			}
			if !matchesTagFilter(meta.Tags, tagFilter) || !matchesAliasFilter(meta.Aliases, alias) {
				continue
			}
			tags := meta.Tags
			if tags == nil {
				tags = []string{}
			}
			aliases := meta.Aliases
			if aliases == nil {
				aliases = []string{}
			}
			matched = append(matched, searchHitData{
				Path:    h.Path,
				RelPath: h.RelPath,
				Vault:   h.VaultRoot,
				Title:   h.Title,
				Score:   h.Score,
				Snippet: h.Snippet,
				Tags:    tags,
				Aliases: aliases,
			})
		}
	} else {
		notes := idx.Notes(vaultScope)
		for _, meta := range notes {
			if folder != "" && !relMatchesFolder(meta.RelPath, folder) {
				continue
			}
			if !matchesTagFilter(meta.Tags, tagFilter) || !matchesAliasFilter(meta.Aliases, alias) {
				continue
			}
			tags := meta.Tags
			if tags == nil {
				tags = []string{}
			}
			aliases := meta.Aliases
			if aliases == nil {
				aliases = []string{}
			}
			matched = append(matched, searchHitData{
				Path:    meta.Path,
				RelPath: meta.RelPath,
				Vault:   meta.VaultRoot,
				Title:   meta.Title,
				Score:   1,
				Snippet: idx.NoteExcerpt(meta.Path),
				Tags:    tags,
				Aliases: aliases,
			})
		}
		slices.SortFunc(matched, func(a, b searchHitData) int {
			return strings.Compare(a.RelPath, b.RelPath)
		})
	}

	total := len(matched)
	paged := matched
	if offset >= len(paged) {
		paged = []searchHitData{}
	} else {
		paged = paged[offset:]
		if len(paged) > limit {
			paged = paged[:limit]
		}
	}

	var human strings.Builder
	if len(paged) == 0 {
		human.WriteString("No matching notes found.\n")
	} else {
		for _, h := range paged {
			fmt.Fprintf(&human, "%-36s  %-28s  (score=%.1f)\n", h.RelPath, h.Title, h.Score)
			if h.Snippet != "" {
				fmt.Fprintf(&human, "    %s\n", strings.ReplaceAll(h.Snippet, "\n", " "))
			}
		}
		fmt.Fprintf(&human, "\nShowing %d of %d matches (offset=%d, limit=%d)\n", len(paged), total, offset, limit)
	}

	return &cmdResult{
		Cmd:     "search",
		ListKey: "hits",
		Data: map[string]any{
			"query":  query,
			"total":  total,
			"limit":  limit,
			"offset": offset,
			"hits":   paged,
		},
		Human: human.String(),
	}, nil
}

func matchesTagFilter(tags []string, want string) bool {
	if want == "" {
		return true
	}
	w := strings.ToLower(want)
	for _, t := range tags {
		tl := strings.ToLower(strings.TrimPrefix(t, "#"))
		if tl == w || strings.HasPrefix(tl, w+"/") {
			return true
		}
	}
	return false
}

func matchesAliasFilter(aliases []string, want string) bool {
	if want == "" {
		return true
	}
	w := strings.ToLower(want)
	for _, a := range aliases {
		if strings.Contains(strings.ToLower(a), w) {
			return true
		}
	}
	return false
}

func relMatchesFolder(relPath, folder string) bool {
	rel := strings.TrimPrefix(strings.ReplaceAll(relPath, "\\", "/"), "/")
	f := strings.ToLower(strings.Trim(folder, "/"))
	rl := strings.ToLower(rel)
	return strings.HasPrefix(rl, f+"/")
}
