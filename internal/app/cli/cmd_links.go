package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/caelyreth/incipit/internal/app/vault"
)

type outLinkItem struct {
	Target       string `json:"target"`
	Heading      string `json:"heading,omitempty"`
	Alias        string `json:"alias,omitempty"`
	Line         int    `json:"line"`
	Context      string `json:"context,omitempty"`
	ResolvedPath string `json:"resolvedPath,omitempty"`
	Resolved     bool   `json:"resolved"`
}

type backlinkItem struct {
	SourcePath  string `json:"sourcePath"`
	SourceRel   string `json:"sourceRel"`
	SourceTitle string `json:"sourceTitle"`
	Line        int    `json:"line"`
	Context     string `json:"context,omitempty"`
	Alias       string `json:"alias,omitempty"`
	Heading     string `json:"heading,omitempty"`
}

type unresolvedLinkItem struct {
	SourcePath  string `json:"sourcePath"`
	SourceRel   string `json:"sourceRel"`
	SourceTitle string `json:"sourceTitle"`
	Target      string `json:"target"`
	Heading     string `json:"heading,omitempty"`
	Alias       string `json:"alias,omitempty"`
	Line        int    `json:"line"`
}

type graphNodeItem struct {
	ID         string   `json:"id"`
	Path       string   `json:"path,omitempty"`
	Title      string   `json:"title"`
	Vault      string   `json:"vault,omitempty"`
	Folder     string   `json:"folder,omitempty"`
	Tags       []string `json:"tags"`
	Unresolved bool     `json:"unresolved"`
	Degree     int      `json:"degree"`
}

type graphEdgeItem struct {
	Source string `json:"source"`
	Target string `json:"target"`
	Weight int    `json:"weight"`
}

func (s *session) runLinks(args []string) (string, *cmdResult, error) {
	if len(args) == 0 {
		return "links", nil, errUsage("links requires a subcommand: out | back | unresolved | graph")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "out":
		res, err := s.linksOut(rest)
		return "links.out", res, err
	case "back":
		res, err := s.linksBack(rest)
		return "links.back", res, err
	case "unresolved":
		res, err := s.linksUnresolved(rest)
		return "links.unresolved", res, err
	case "graph":
		res, err := s.linksGraph(rest)
		return "links.graph", res, err
	default:
		return "links." + sub, nil, errUsage("unknown links subcommand %q (expected: out | back | unresolved | graph)", sub)
	}
}

func (s *session) linksOut(args []string) (*cmdResult, error) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return nil, errUsage("links out requires <path>")
	}
	absPath, vaultRoot, relPath, err := s.resolveNotePath(args[0], true)
	if err != nil {
		return nil, err
	}

	targets, err := s.targetVaultRoots(false)
	if err != nil {
		return nil, err
	}
	if vaultRoot != "" {
		hasRoot := false
		for _, v := range targets {
			if v.Root == vaultRoot {
				hasRoot = true
				break
			}
		}
		if !hasRoot {
			targets = append(targets, vault.Vault{Root: vaultRoot})
		}
	}
	if err := s.ensureIndexed(targets); err != nil {
		return nil, err
	}
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}
	if _, ok := idx.Note(absPath); !ok {
		if ierr := idx.IndexFile(absPath); ierr != nil {
			return nil, errInternal("index note %s: %v", absPath, ierr)
		}
	}

	meta, ok := idx.NoteDetail(absPath)
	if !ok {
		return nil, errNotFound("note not indexed: %s", absPath)
	}

	items := make([]outLinkItem, 0, len(meta.Wikilinks))
	var human strings.Builder
	for _, wl := range meta.Wikilinks {
		item := outLinkItem{
			Target:       wl.Target,
			Heading:      wl.Heading,
			Alias:        wl.Alias,
			Line:         wl.Line,
			Context:      wl.Context,
			ResolvedPath: wl.ResolvedPath,
			Resolved:     wl.ResolvedPath != "",
		}
		items = append(items, item)
		status := "resolved -> " + wl.ResolvedPath
		if !item.Resolved {
			status = "unresolved"
		}
		fmt.Fprintf(&human, "L%-4d [[%s]] (%s)\n", item.Line, item.Target, status)
	}
	if len(items) == 0 {
		human.WriteString("No outgoing links.\n")
	}

	return &cmdResult{
		Cmd:     "links.out",
		ListKey: "links",
		Data: map[string]any{
			"path":    absPath,
			"relPath": relPath,
			"count":   len(items),
			"links":   items,
		},
		Human: human.String(),
	}, nil
}

func (s *session) linksBack(args []string) (*cmdResult, error) {
	if len(args) != 1 || strings.HasPrefix(args[0], "-") {
		return nil, errUsage("links back requires <path>")
	}
	absPath, vaultRoot, relPath, err := s.resolveNotePath(args[0], true)
	if err != nil {
		return nil, err
	}

	targets, err := s.targetVaultRoots(false)
	if err != nil {
		return nil, err
	}
	if vaultRoot != "" {
		hasRoot := false
		for _, v := range targets {
			if v.Root == vaultRoot {
				hasRoot = true
				break
			}
		}
		if !hasRoot {
			targets = append(targets, vault.Vault{Root: vaultRoot})
		}
	}
	if err := s.ensureIndexed(targets); err != nil {
		return nil, err
	}
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}

	bls := idx.Backlinks(absPath)
	items := make([]backlinkItem, 0, len(bls))
	var human strings.Builder
	for _, bl := range bls {
		items = append(items, backlinkItem{
			SourcePath:  bl.SourcePath,
			SourceRel:   bl.SourceRel,
			SourceTitle: bl.SourceTitle,
			Line:        bl.Line,
			Context:     bl.Context,
			Alias:       bl.Alias,
			Heading:     bl.Heading,
		})
		fmt.Fprintf(&human, "%s:%d  %s\n", bl.SourceRel, bl.Line, bl.Context)
	}
	if len(items) == 0 {
		human.WriteString("No backlinks.\n")
	}

	return &cmdResult{
		Cmd:     "links.back",
		ListKey: "backlinks",
		Data: map[string]any{
			"path":      absPath,
			"relPath":   relPath,
			"count":     len(items),
			"backlinks": items,
		},
		Human: human.String(),
	}, nil
}

func (s *session) linksUnresolved(args []string) (*cmdResult, error) {
	if len(args) > 0 {
		return nil, errUsage("links unresolved takes no arguments")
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
	items := make([]unresolvedLinkItem, 0)
	for _, n := range notes {
		for _, wl := range n.Wikilinks {
			if wl.Target != "" && wl.ResolvedPath == "" {
				items = append(items, unresolvedLinkItem{
					SourcePath:  n.Path,
					SourceRel:   n.RelPath,
					SourceTitle: n.Title,
					Target:      wl.Target,
					Heading:     wl.Heading,
					Alias:       wl.Alias,
					Line:        wl.Line,
				})
			}
		}
	}
	slices.SortFunc(items, func(a, b unresolvedLinkItem) int {
		if a.SourceRel != b.SourceRel {
			return strings.Compare(a.SourceRel, b.SourceRel)
		}
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Target, b.Target)
	})

	var human strings.Builder
	for _, item := range items {
		fmt.Fprintf(&human, "%s:%d  [[%s]]\n", item.SourceRel, item.Line, item.Target)
	}
	if len(items) == 0 {
		human.WriteString("No unresolved wikilinks.\n")
	}

	return &cmdResult{
		Cmd:     "links.unresolved",
		ListKey: "unresolved",
		Data: map[string]any{
			"count":      len(items),
			"unresolved": items,
		},
		Human: human.String(),
	}, nil
}

func (s *session) linksGraph(args []string) (*cmdResult, error) {
	var (
		depth      = 0
		hasDepth   = false
		centerPath string
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--depth":
			if i+1 >= len(args) {
				return nil, errUsage("--depth requires a positive integer")
			}
			i++
			n, err := strconv.Atoi(args[i])
			if err != nil || n < 1 {
				return nil, errUsage("--depth must be a positive integer")
			}
			depth = n
			hasDepth = true
		case strings.HasPrefix(tok, "--depth="):
			n, err := strconv.Atoi(strings.TrimPrefix(tok, "--depth="))
			if err != nil || n < 1 {
				return nil, errUsage("--depth must be a positive integer")
			}
			depth = n
			hasDepth = true
		case tok == "--center":
			if i+1 >= len(args) {
				return nil, errUsage("--center requires a note path")
			}
			i++
			centerPath = args[i]
		case strings.HasPrefix(tok, "--center="):
			centerPath = strings.TrimPrefix(tok, "--center=")
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for links graph: %s", tok)
		default:
			if centerPath != "" {
				return nil, errUsage("links graph accepts at most one [<path>] argument")
			}
			centerPath = tok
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

	var g vault.Graph
	var resolvedCenter string
	if centerPath != "" {
		absPath, _, _, rerr := s.resolveNotePath(centerPath, true)
		if rerr != nil {
			return nil, rerr
		}
		resolvedCenter = absPath
		hops := depth
		if !hasDepth {
			hops = 1
		}
		g = idx.LocalGraph(absPath, hops)
	} else {
		vaultScope := ""
		if strings.TrimSpace(s.opts.Vault) != "" && len(targets) == 1 {
			vaultScope = targets[0].Root
		}
		g = idx.BuildGraph(vaultScope)
	}

	nodes := make([]graphNodeItem, 0, len(g.Nodes))
	adjacency := make(map[string][]string, len(g.Nodes))
	for _, n := range g.Nodes {
		tags := n.Tags
		if tags == nil {
			tags = []string{}
		}
		nodes = append(nodes, graphNodeItem{
			ID:         n.ID,
			Path:       n.Path,
			Title:      n.Title,
			Vault:      n.VaultRoot,
			Folder:     n.Folder,
			Tags:       tags,
			Unresolved: n.Unresolved,
			Degree:     n.Degree,
		})
		adjacency[n.ID] = []string{}
	}

	edges := make([]graphEdgeItem, 0, len(g.Edges))
	for _, e := range g.Edges {
		edges = append(edges, graphEdgeItem{
			Source: e.Source,
			Target: e.Target,
			Weight: e.Weight,
		})
		adjacency[e.Source] = append(adjacency[e.Source], e.Target)
	}

	data := map[string]any{
		"nodeCount": len(nodes),
		"edgeCount": len(edges),
		"nodes":     nodes,
		"edges":     edges,
		"adjacency": adjacency,
	}
	if resolvedCenter != "" {
		data["center"] = resolvedCenter
		if !hasDepth {
			depth = 1
		}
		data["depth"] = depth
	}

	var human strings.Builder
	fmt.Fprintf(&human, "Graph: %d nodes, %d edges\n", len(nodes), len(edges))
	for _, e := range edges {
		fmt.Fprintf(&human, "  %s -> %s (weight=%d)\n", e.Source, e.Target, e.Weight)
	}

	return &cmdResult{
		Cmd:     "links.graph",
		ListKey: "nodes",
		Data:    data,
		Human:   human.String(),
	}, nil
}
