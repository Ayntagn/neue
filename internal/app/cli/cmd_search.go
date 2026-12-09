package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/query"
	"github.com/caelyreth/incipit/internal/text/tags"
)

type parsedTagFlag struct {
	key   string
	exact bool
}

func parseSearchTagFlag(flagName, raw string) (parsedTagFlag, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return parsedTagFlag{}, errUsage("%s requires a non-empty tag value", flagName)
	}
	exact := false
	if strings.HasPrefix(v, "=") {
		exact = true
		v = v[1:]
		if v == "" || strings.HasPrefix(v, "=") || strings.HasPrefix(v, "#") {
			return parsedTagFlag{}, errUsage("invalid tag value %q for %s", raw, flagName)
		}
	}
	canon, ok := tags.Canon(v)
	if !ok {
		return parsedTagFlag{}, errUsage("invalid tag value %q for %s", raw, flagName)
	}
	return parsedTagFlag{key: canon, exact: exact}, nil
}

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
		allTags    []parsedTagFlag
		anyTags    []parsedTagFlag
		notTags    []parsedTagFlag
		untagged   bool
		exact      bool
		folder     string
		alias      string
		limit      = 20
		offset     = 0
	)

	endOfFlags := false
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if endOfFlags {
			queryParts = append(queryParts, tok)
			continue
		}
		switch {
		case tok == "--":
			endOfFlags = true
		case tok == "--tag":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--tag requires a value")
			}
			i++
			tf, err := parseSearchTagFlag("--tag", args[i])
			if err != nil {
				return nil, err
			}
			allTags = append(allTags, tf)
		case strings.HasPrefix(tok, "--tag="):
			tf, err := parseSearchTagFlag("--tag", strings.TrimPrefix(tok, "--tag="))
			if err != nil {
				return nil, err
			}
			allTags = append(allTags, tf)
		case tok == "--any-tag":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--any-tag requires a value")
			}
			i++
			tf, err := parseSearchTagFlag("--any-tag", args[i])
			if err != nil {
				return nil, err
			}
			anyTags = append(anyTags, tf)
		case strings.HasPrefix(tok, "--any-tag="):
			tf, err := parseSearchTagFlag("--any-tag", strings.TrimPrefix(tok, "--any-tag="))
			if err != nil {
				return nil, err
			}
			anyTags = append(anyTags, tf)
		case tok == "--not-tag":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--not-tag requires a value")
			}
			i++
			tf, err := parseSearchTagFlag("--not-tag", args[i])
			if err != nil {
				return nil, err
			}
			notTags = append(notTags, tf)
		case strings.HasPrefix(tok, "--not-tag="):
			tf, err := parseSearchTagFlag("--not-tag", strings.TrimPrefix(tok, "--not-tag="))
			if err != nil {
				return nil, err
			}
			notTags = append(notTags, tf)
		case tok == "--untagged":
			untagged = true
		case tok == "--exact":
			exact = true
		case tok == "--folder":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--folder requires a value")
			}
			i++
			if strings.TrimSpace(args[i]) == "" {
				return nil, errUsage("--folder requires a non-empty value")
			}
			folder = args[i]
		case strings.HasPrefix(tok, "--folder="):
			val := strings.TrimPrefix(tok, "--folder=")
			if strings.TrimSpace(val) == "" {
				return nil, errUsage("--folder requires a non-empty value")
			}
			folder = val
		case tok == "--alias":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--alias requires a value")
			}
			i++
			if strings.TrimSpace(args[i]) == "" {
				return nil, errUsage("--alias requires a non-empty value")
			}
			alias = args[i]
		case strings.HasPrefix(tok, "--alias="):
			val := strings.TrimPrefix(tok, "--alias=")
			if strings.TrimSpace(val) == "" {
				return nil, errUsage("--alias requires a non-empty value")
			}
			alias = val
		case tok == "--limit":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--limit requires a positive integer")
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
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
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
		case strings.HasPrefix(tok, "-#") || strings.HasPrefix(tok, "-$"):
			queryParts = append(queryParts, tok)
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for search: %s", tok)
		default:
			queryParts = append(queryParts, tok)
		}
	}

	queryStr := strings.TrimSpace(strings.Join(queryParts, " "))
	folder = strings.Trim(strings.ReplaceAll(strings.TrimSpace(folder), "\\", "/"), "/")
	alias = strings.TrimSpace(alias)
	hasTagFilter := len(allTags) > 0 || len(anyTags) > 0 || len(notTags) > 0 || untagged

	if queryStr == "" && !hasTagFilter && folder == "" && alias == "" {
		return nil, errUsage("search requires a <query> or at least one filter (--tag, --any-tag, --not-tag, --untagged, --folder, --alias)")
	}

	var parsed query.Query
	if queryStr != "" {
		parsed = query.Parse(queryStr)
		if err := validateSearchQuery(parsed); err != nil {
			return nil, err
		}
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

	var tagMatchedNotes []vault.NoteMeta
	var tagAllowed map[string]bool
	if hasTagFilter {
		tagMatchedNotes = matchTagFlags(idx, allTags, anyTags, notTags, exact, untagged, vaultScope)
		tagAllowed = make(map[string]bool, len(tagMatchedNotes))
		for _, m := range tagMatchedNotes {
			tagAllowed[m.Path] = true
		}
	}

	var matched []searchHitData
	if queryStr != "" {
		allNotesCount := len(idx.Notes(vaultScope))
		fetchLimit := max(allNotesCount, offset+limit)
		if fetchLimit < 50 {
			fetchLimit = 50
		}

		var rawHits []vault.SearchHit
		if hasStructuredQueryNode(parsed.Root) {
			rawHits = idx.EvalQueryInScope(parsed, vaultScope, fetchLimit)
		} else {
			rawHits = idx.SearchWithFolderScope(queryStr, vaultScope, folder, fetchLimit)
		}

		for _, h := range rawHits {
			if tagAllowed != nil && !tagAllowed[h.Path] {
				continue
			}
			if folder != "" && !relMatchesFolder(h.RelPath, folder) {
				continue
			}
			meta, ok := idx.Note(h.Path)
			if !ok {
				continue
			}
			if !matchesAliasFilter(meta.Aliases, alias) {
				continue
			}
			tagsSlice := meta.Tags
			if tagsSlice == nil {
				tagsSlice = []string{}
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
				Tags:    tagsSlice,
				Aliases: aliases,
			})
		}
	} else {
		var notes []vault.NoteMeta
		if hasTagFilter {
			notes = tagMatchedNotes
		} else {
			notes = idx.Notes(vaultScope)
		}
		for _, meta := range notes {
			if folder != "" && !relMatchesFolder(meta.RelPath, folder) {
				continue
			}
			if !matchesAliasFilter(meta.Aliases, alias) {
				continue
			}
			tagsSlice := meta.Tags
			if tagsSlice == nil {
				tagsSlice = []string{}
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
				Tags:    tagsSlice,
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
			"query":  queryStr,
			"total":  total,
			"limit":  limit,
			"offset": offset,
			"hits":   paged,
		},
		Human: human.String(),
	}, nil
}

func validateSearchQuery(parsed query.Query) error {
	if parsed.Root == nil {
		return nil
	}
	issued := parsed.Issued()
	var validationErr error
	query.Walk(parsed.Root, func(n query.Node) {
		if validationErr != nil {
			return
		}
		f, ok := n.(*query.Filter)
		if !ok {
			return
		}
		if f.Key == nil {
			validationErr = errUsage("unsupported search filter $%s (supported: #tag, $tag:, $in:, $title:)", f.Name)
			return
		}
		if f.HasIssue(issued) {
			raw := ""
			if f.From >= 0 && f.To <= len(parsed.Text) && f.From < f.To {
				raw = strings.TrimSpace(parsed.Text[f.From:f.To])
			}
			if raw == "" {
				raw = query.Format(f)
			}
			validationErr = errUsage("invalid search filter %q", raw)
			return
		}
		switch f.Key.Name {
		case "tag", "in", "title", "open":
			// Supported structured filters.
		default:
			validationErr = errUsage("unsupported search filter $%s (supported: #tag, $tag:, $in:, $title:)", f.Key.Name)
		}
	})
	return validationErr
}

func matchTagFlags(idx *vault.VaultIndex, allTags, anyTags, notTags []parsedTagFlag, exact, untagged bool, vaultScope string) []vault.NoteMeta {
	split := func(flags []parsedTagFlag) (subtree, direct []string) {
		for _, f := range flags {
			if exact || f.exact {
				direct = append(direct, f.key)
			} else {
				subtree = append(subtree, f.key)
			}
		}
		return subtree, direct
	}

	allSub, allDir := split(allTags)
	anySub, anyDir := split(anyTags)
	notSub, notDir := split(notTags)

	if len(allDir) == 0 && len(anyDir) == 0 && len(notDir) == 0 {
		return idx.NotesMatchingTags(vault.TagQuery{
			All:       allSub,
			Any:       anySub,
			None:      notSub,
			Exact:     false,
			Untagged:  untagged,
			VaultRoot: vaultScope,
		})
	}
	if len(allSub) == 0 && len(anySub) == 0 && len(notSub) == 0 {
		return idx.NotesMatchingTags(vault.TagQuery{
			All:       allDir,
			Any:       anyDir,
			None:      notDir,
			Exact:     true,
			Untagged:  untagged,
			VaultRoot: vaultScope,
		})
	}

	base := idx.NotesMatchingTags(vault.TagQuery{
		All:       allSub,
		None:      notSub,
		Exact:     false,
		Untagged:  untagged,
		VaultRoot: vaultScope,
	})
	if len(base) == 0 {
		return nil
	}

	if len(allDir) > 0 || len(notDir) > 0 {
		dirMatches := idx.NotesMatchingTags(vault.TagQuery{
			All:       allDir,
			None:      notDir,
			Exact:     true,
			VaultRoot: vaultScope,
		})
		allowed := make(map[string]bool, len(dirMatches))
		for _, m := range dirMatches {
			allowed[m.Path] = true
		}
		filtered := base[:0]
		for _, m := range base {
			if allowed[m.Path] {
				filtered = append(filtered, m)
			}
		}
		base = filtered
		if len(base) == 0 {
			return nil
		}
	}

	if len(anySub) > 0 || len(anyDir) > 0 {
		anyAllowed := make(map[string]bool)
		if len(anySub) > 0 {
			for _, m := range idx.NotesMatchingTags(vault.TagQuery{
				Any:       anySub,
				Exact:     false,
				VaultRoot: vaultScope,
			}) {
				anyAllowed[m.Path] = true
			}
		}
		if len(anyDir) > 0 {
			for _, m := range idx.NotesMatchingTags(vault.TagQuery{
				Any:       anyDir,
				Exact:     true,
				VaultRoot: vaultScope,
			}) {
				anyAllowed[m.Path] = true
			}
		}
		filtered := base[:0]
		for _, m := range base {
			if anyAllowed[m.Path] {
				filtered = append(filtered, m)
			}
		}
		base = filtered
	}
	return base
}

func hasStructuredQueryNode(root query.Node) bool {
	found := false
	query.Walk(root, func(n query.Node) {
		switch n.(type) {
		case *query.Filter, *query.Any, *query.Not, *query.Group:
			found = true
		}
	})
	return found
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
