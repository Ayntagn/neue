package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/tags"
)

func parseTagsPrefixFlag(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", errUsage("--prefix requires a non-empty tag value")
	}
	k, ok := tags.Canon(v)
	if !ok {
		return "", errUsage("invalid tag prefix %q", raw)
	}
	return k, nil
}

func parseTagsSortFlag(raw string) (string, error) {
	mode := strings.ToLower(strings.TrimSpace(raw))
	if mode != "count" && mode != "name" {
		return "", errUsage("--sort must be 'count' or 'name', got %q", raw)
	}
	return mode, nil
}

func (s *session) runTags(args []string) (*cmdResult, error) {
	var (
		asTree      bool
		canonPrefix string
		sortMode    = "count"
		minCount    = 1
		limit       = 0
	)

	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--tree":
			asTree = true
		case tok == "--prefix":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--prefix requires a value")
			}
			i++
			k, err := parseTagsPrefixFlag(args[i])
			if err != nil {
				return nil, err
			}
			canonPrefix = k
		case strings.HasPrefix(tok, "--prefix="):
			k, err := parseTagsPrefixFlag(strings.TrimPrefix(tok, "--prefix="))
			if err != nil {
				return nil, err
			}
			canonPrefix = k
		case tok == "--sort":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--sort requires 'count' or 'name'")
			}
			i++
			mode, err := parseTagsSortFlag(args[i])
			if err != nil {
				return nil, err
			}
			sortMode = mode
		case strings.HasPrefix(tok, "--sort="):
			mode, err := parseTagsSortFlag(strings.TrimPrefix(tok, "--sort="))
			if err != nil {
				return nil, err
			}
			sortMode = mode
		case tok == "--min":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--min requires a non-negative integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return nil, errUsage("--min must be a non-negative integer")
			}
			minCount = n
		case strings.HasPrefix(tok, "--min="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--min="))
			if err != nil || n < 0 {
				return nil, errUsage("--min must be a non-negative integer")
			}
			minCount = n
		case tok == "--limit":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return nil, errUsage("--limit requires a non-negative integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 0 {
				return nil, errUsage("--limit must be a non-negative integer")
			}
			limit = n
		case strings.HasPrefix(tok, "--limit="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--limit="))
			if err != nil || n < 0 {
				return nil, errUsage("--limit must be a non-negative integer")
			}
			limit = n
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for tags: %s", tok)
		default:
			return nil, errUsage("unexpected argument for tags: %s", tok)
		}
	}

	sortByName := sortMode == "name"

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

	snap := idx.Tags()

	if asTree {
		roots := snap.TreeInVault(vaultScope)
		roots = filterAndSortTagTree(roots, canonPrefix, minCount, sortByName)
		if limit > 0 && len(roots) > limit {
			roots = roots[:limit]
		}
		if roots == nil {
			roots = []*vault.TagNode{}
		}
		totalNodes := countTagTreeNodes(roots)

		var human strings.Builder
		if len(roots) == 0 {
			human.WriteString("No tags found.\n")
		} else {
			writeTagTreeHuman(&human, roots, 0)
			fmt.Fprintf(&human, "\n%d tags\n", totalNodes)
		}
		return &cmdResult{
			Cmd:     "tags",
			ListKey: "tree",
			Data: map[string]any{
				"tree":   roots,
				"total":  totalNodes,
				"prefix": canonPrefix,
				"sort":   sortMode,
				"min":    minCount,
			},
			Human: human.String(),
		}, nil
	}

	list := snap.List(vault.TagListOpts{
		Prefix:     canonPrefix,
		SortByName: sortByName,
		Min:        minCount,
		Limit:      limit,
		VaultRoot:  vaultScope,
	})
	if list == nil {
		list = []vault.TagSummary{}
	}

	var human strings.Builder
	if len(list) == 0 {
		human.WriteString("No tags found.\n")
	} else {
		for _, t := range list {
			if t.Direct != t.Total {
				fmt.Fprintf(&human, "#%-32s  %4d (%d direct)\n", t.Label, t.Total, t.Direct)
			} else {
				fmt.Fprintf(&human, "#%-32s  %4d\n", t.Label, t.Total)
			}
		}
		fmt.Fprintf(&human, "\n%d tags\n", len(list))
	}

	return &cmdResult{
		Cmd:     "tags",
		ListKey: "tags",
		Data: map[string]any{
			"tags":   list,
			"total":  len(list),
			"prefix": canonPrefix,
			"sort":   sortMode,
			"min":    minCount,
		},
		Human: human.String(),
	}, nil
}

func filterAndSortTagTree(nodes []*vault.TagNode, prefix string, minCount int, sortByName bool) []*vault.TagNode {
	var out []*vault.TagNode
	for _, n := range nodes {
		if n.Total < minCount {
			continue
		}
		if prefix != "" {
			if tags.MatchesPrefix(n.Key, prefix) {
				cp := *n
				cp.Children = filterAndSortTagTree(n.Children, prefix, minCount, sortByName)
				out = append(out, &cp)
			} else if tags.MatchesPrefix(prefix, n.Key) {
				// Current node is an ancestor of prefix; descend to lift matching subtree.
				out = append(out, filterAndSortTagTree(n.Children, prefix, minCount, sortByName)...)
			}
			continue
		}
		cp := *n
		cp.Children = filterAndSortTagTree(n.Children, "", minCount, sortByName)
		out = append(out, &cp)
	}
	slices.SortFunc(out, func(a, b *vault.TagNode) int {
		if sortByName {
			return strings.Compare(a.Key, b.Key)
		}
		if a.Total != b.Total {
			return b.Total - a.Total
		}
		return strings.Compare(a.Key, b.Key)
	})
	return out
}

func countTagTreeNodes(nodes []*vault.TagNode) int {
	total := 0
	for _, n := range nodes {
		total += 1 + countTagTreeNodes(n.Children)
	}
	return total
}

func writeTagTreeHuman(b *strings.Builder, nodes []*vault.TagNode, depth int) {
	indent := strings.Repeat("  ", depth)
	for _, n := range nodes {
		if n.Direct != n.Total {
			fmt.Fprintf(b, "%s#%s (%d, %d direct)\n", indent, n.Segment, n.Total, n.Direct)
		} else {
			fmt.Fprintf(b, "%s#%s (%d)\n", indent, n.Segment, n.Total)
		}
		if len(n.Children) > 0 {
			writeTagTreeHuman(b, n.Children, depth+1)
		}
	}
}
