package cli

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/vault"
)

type vaultListItem struct {
	Name      string `json:"name"`
	Root      string `json:"root"`
	Pinned    bool   `json:"pinned"`
	MountedAt string `json:"mountedAt,omitempty"`
	Exists    bool   `json:"exists"`
}

type vaultInfoData struct {
	Name          string `json:"name"`
	Root          string `json:"root"`
	Pinned        bool   `json:"pinned"`
	MountedAt     string `json:"mountedAt,omitempty"`
	NoteCount     int    `json:"noteCount"`
	WordCount     int    `json:"wordCount"`
	HasSubfolders bool   `json:"hasSubfolders"`
	FolderCount   int    `json:"folderCount"`
	TagCount      int    `json:"tagCount"`
}

type tagCountItem struct {
	Tag   string `json:"tag"`
	Count int    `json:"count"`
}

type vaultStatsData struct {
	Name                string         `json:"name"`
	Root                string         `json:"root"`
	NoteCount           int            `json:"noteCount"`
	WordCount           int            `json:"wordCount"`
	TotalBytes          int64          `json:"totalBytes"`
	LinkCount           int            `json:"linkCount"`
	UnresolvedLinkCount int            `json:"unresolvedLinkCount"`
	TagCount            int            `json:"tagCount"`
	TopTags             []tagCountItem `json:"topTags"`
	FolderCount         int            `json:"folderCount"`
	HasSubfolders       bool           `json:"hasSubfolders"`
}

type reindexItem struct {
	Name       string `json:"name"`
	Root       string `json:"root"`
	NoteCount  int    `json:"noteCount"`
	WordCount  int    `json:"wordCount"`
	DurationMs int64  `json:"durationMs"`
}

func (s *session) runVault(args []string) (string, *cmdResult, error) {
	if len(args) == 0 {
		return "vault", nil, errUsage("vault requires a subcommand: list | info | stats | reindex")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "list":
		if len(rest) > 0 {
			return "vault.list", nil, errUsage("vault list takes no positional arguments")
		}
		res, err := s.vaultList()
		return "vault.list", res, err

	case "info":
		if len(rest) > 1 {
			return "vault.info", nil, errUsage("vault info accepts at most one [<vault>] argument")
		}
		spec := ""
		if len(rest) == 1 {
			spec = rest[0]
		}
		res, err := s.vaultInfo(spec)
		return "vault.info", res, err

	case "stats":
		if len(rest) > 1 {
			return "vault.stats", nil, errUsage("vault stats accepts at most one [<vault>] argument")
		}
		spec := ""
		if len(rest) == 1 {
			spec = rest[0]
		}
		res, err := s.vaultStats(spec)
		return "vault.stats", res, err

	case "reindex":
		if len(rest) > 1 {
			return "vault.reindex", nil, errUsage("vault reindex accepts at most one [<vault>] argument")
		}
		spec := ""
		if len(rest) == 1 {
			spec = rest[0]
		}
		res, err := s.vaultReindex(spec)
		return "vault.reindex", res, err

	default:
		return "vault." + sub, nil, errUsage("unknown vault subcommand %q (expected: list | info | stats | reindex)", sub)
	}
}

func (s *session) vaultList() (*cmdResult, error) {
	mounted, err := s.mountedVaults()
	if err != nil {
		return nil, err
	}
	items := make([]vaultListItem, 0, len(mounted))
	var human strings.Builder
	for _, v := range mounted {
		info, statErr := os.Stat(v.Root)
		exists := statErr == nil && info.IsDir()
		mountedAt := ""
		if !v.MountedAt.IsZero() {
			mountedAt = v.MountedAt.UTC().Format(time.RFC3339)
		}
		items = append(items, vaultListItem{
			Name:      v.Name,
			Root:      v.Root,
			Pinned:    v.Pinned,
			MountedAt: mountedAt,
			Exists:    exists,
		})
		pin := " "
		if v.Pinned {
			pin = "*"
		}
		status := ""
		if !exists {
			status = " [missing]"
		}
		fmt.Fprintf(&human, "%s %-24s %s%s\n", pin, v.Name, v.Root, status)
	}
	if len(items) == 0 {
		human.WriteString("No vaults mounted.\n")
	}
	return &cmdResult{
		Cmd:     "vault.list",
		ListKey: "vaults",
		Data: map[string]any{
			"count":  len(items),
			"vaults": items,
		},
		Human: human.String(),
	}, nil
}

func (s *session) vaultInfo(spec string) (*cmdResult, error) {
	v, err := s.resolveVaultSpec(spec)
	if err != nil {
		return nil, err
	}
	if err := s.ensureIndexed([]vault.Vault{v}); err != nil {
		return nil, err
	}
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}
	noteCount, wordCount, hasSub := idx.VaultStats(v.Root)
	notes := idx.Notes(v.Root)

	folders := map[string]struct{}{}
	tags := map[string]struct{}{}
	for _, n := range notes {
		if n.Folder != "" {
			folders[n.Folder] = struct{}{}
		}
		for _, t := range n.Tags {
			tags[strings.ToLower(t)] = struct{}{}
		}
	}

	mountedAt := ""
	if !v.MountedAt.IsZero() {
		mountedAt = v.MountedAt.UTC().Format(time.RFC3339)
	}
	data := vaultInfoData{
		Name:          v.Name,
		Root:          v.Root,
		Pinned:        v.Pinned,
		MountedAt:     mountedAt,
		NoteCount:     noteCount,
		WordCount:     wordCount,
		HasSubfolders: hasSub,
		FolderCount:   len(folders),
		TagCount:      len(tags),
	}
	human := fmt.Sprintf("Vault: %s\nRoot:  %s\nNotes: %d (%d words, %d tags, %d top-level folders)\n",
		data.Name, data.Root, data.NoteCount, data.WordCount, data.TagCount, data.FolderCount)
	return &cmdResult{
		Cmd:   "vault.info",
		Data:  data,
		Human: human,
	}, nil
}

func (s *session) vaultStats(spec string) (*cmdResult, error) {
	v, err := s.resolveVaultSpec(spec)
	if err != nil {
		return nil, err
	}
	if err := s.ensureIndexed([]vault.Vault{v}); err != nil {
		return nil, err
	}
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}

	noteCount, wordCount, hasSub := idx.VaultStats(v.Root)
	notes := idx.Notes(v.Root)

	var totalBytes int64
	linkCount := 0
	unresolvedCount := 0
	folders := map[string]struct{}{}
	tagCounts := map[string]int{}

	for _, n := range notes {
		totalBytes += n.Size
		if n.Folder != "" {
			folders[n.Folder] = struct{}{}
		}
		for _, t := range n.Tags {
			tagCounts[t]++
		}
		for _, wl := range n.Wikilinks {
			linkCount++
			if wl.ResolvedPath == "" {
				unresolvedCount++
			}
		}
	}

	topTags := make([]tagCountItem, 0, len(tagCounts))
	for tag, count := range tagCounts {
		topTags = append(topTags, tagCountItem{Tag: tag, Count: count})
	}
	slices.SortFunc(topTags, func(a, b tagCountItem) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Tag, b.Tag)
	})
	if len(topTags) > 20 {
		topTags = topTags[:20]
	}

	data := vaultStatsData{
		Name:                v.Name,
		Root:                v.Root,
		NoteCount:           noteCount,
		WordCount:           wordCount,
		TotalBytes:          totalBytes,
		LinkCount:           linkCount,
		UnresolvedLinkCount: unresolvedCount,
		TagCount:            len(tagCounts),
		TopTags:             topTags,
		FolderCount:         len(folders),
		HasSubfolders:       hasSub,
	}

	var human strings.Builder
	fmt.Fprintf(&human, "Vault:      %s (%s)\n", data.Name, data.Root)
	fmt.Fprintf(&human, "Notes:      %d\n", data.NoteCount)
	fmt.Fprintf(&human, "Words:      %d\n", data.WordCount)
	fmt.Fprintf(&human, "Bytes:      %d\n", data.TotalBytes)
	fmt.Fprintf(&human, "Links:      %d (%d unresolved)\n", data.LinkCount, data.UnresolvedLinkCount)
	fmt.Fprintf(&human, "Tags:       %d\n", data.TagCount)
	fmt.Fprintf(&human, "Folders:    %d\n", data.FolderCount)

	return &cmdResult{
		Cmd:   "vault.stats",
		Data:  data,
		Human: human.String(),
	}, nil
}

func (s *session) vaultReindex(spec string) (*cmdResult, error) {
	var targets []vault.Vault
	if strings.TrimSpace(spec) != "" || strings.TrimSpace(s.opts.Vault) != "" {
		v, err := s.resolveVaultSpec(spec)
		if err != nil {
			return nil, err
		}
		targets = []vault.Vault{v}
	} else {
		var err error
		targets, err = s.targetVaultRoots(true)
		if err != nil {
			return nil, err
		}
	}

	idx, err := s.ensureIndex()
	if err != nil {
		return nil, err
	}

	items := make([]reindexItem, 0, len(targets))
	totalNotes := 0
	var human strings.Builder
	for _, v := range targets {
		start := time.Now()
		if err := idx.IndexVault(v.Root); err != nil {
			if os.IsNotExist(err) {
				return nil, errVaultMissing("vault directory missing: %s", v.Root)
			}
			return nil, errInternal("reindex vault %s: %v", v.Root, err)
		}
		s.indexed[v.Root] = true
		noteCount, wordCount, _ := idx.VaultStats(v.Root)
		dur := time.Since(start).Milliseconds()
		totalNotes += noteCount
		items = append(items, reindexItem{
			Name:       v.Name,
			Root:       v.Root,
			NoteCount:  noteCount,
			WordCount:  wordCount,
			DurationMs: dur,
		})
		fmt.Fprintf(&human, "Reindexed %s (%s): %d notes, %d words in %dms\n", v.Name, v.Root, noteCount, wordCount, dur)
	}

	return &cmdResult{
		Cmd:     "vault.reindex",
		ListKey: "vaults",
		Data: map[string]any{
			"totalNotes": totalNotes,
			"vaults":     items,
		},
		Human: human.String(),
	}, nil
}
