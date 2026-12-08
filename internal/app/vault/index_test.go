package vault

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

func buildTestVault(t *testing.T) (*Manager, *VaultIndex, string) {
	t.Helper()
	tmp := t.TempDir()
	mgr, err := NewManager(filepath.Join(tmp, "data"))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(tmp, "Vault")
	writeTestFile(t, filepath.Join(root, "Thesis", "2024", "Notes.md"), `---
tags:
  - research/2024/papers
aliases: [Annual Notes]
---
# Thesis Notes

See [[Overview]] and [[Missing Ghost]].
`)
	writeTestFile(t, filepath.Join(root, "Work", "2024", "Notes.md"), `# Work Notes

Linked to [[Thesis/2024/Notes|Thesis]] and tagged #work/q4.
`)
	writeTestFile(t, filepath.Join(root, "Overview.md"), `# Overview

Discusses Quantum Computing without brackets yet.
Also links to [[Quantum Computing]] on another line.
And mentions `+"`Quantum Computing`"+` inside inline code.
`)
	writeTestFile(t, filepath.Join(root, "Research", "Quantum Computing.md"), `---
aliases: [QC Theory]
---
# Quantum Computing

Referenced by overview and mentions Annual Notes unlinked.
`)
	writeTestFile(t, filepath.Join(root, ".obsidian", "workspace.md"), "# Ignored hidden dir\n")

	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}
	return mgr, idx, root
}

func TestVaultIndexDisambiguationTagsAndSubfolderGroups(t *testing.T) {
	_, idx, root := buildTestVault(t)

	notes := idx.Notes(root)
	if len(notes) != 4 {
		t.Fatalf("indexed %d notes, want 4 (hidden .obsidian must be skipped)", len(notes))
	}

	// Title collision disambiguation: Thesis/2024/Notes.md vs Work/2024/Notes.md.
	thesisPath := filepath.Join(root, "Thesis", "2024", "Notes.md")
	workPath := filepath.Join(root, "Work", "2024", "Notes.md")
	overviewPath := filepath.Join(root, "Overview.md")

	thesis, ok := idx.Note(thesisPath)
	if !ok {
		t.Fatal("missing thesis note")
	}
	if thesis.Disambiguation != "Thesis/2024" || thesis.DisambiguationLabel() != "· Thesis/2024" {
		t.Fatalf("thesis disambiguation = %q (%q), want Thesis/2024", thesis.Disambiguation, thesis.DisambiguationLabel())
	}
	if !slices.Contains(thesis.Tags, "research/2024/papers") {
		t.Fatalf("missing nested tag research/2024/papers in %v", thesis.Tags)
	}

	work, _ := idx.Note(workPath)
	if work.Disambiguation != "Work/2024" {
		t.Fatalf("work disambiguation = %q, want Work/2024", work.Disambiguation)
	}
	if !slices.Contains(work.Tags, "work/q4") {
		t.Fatalf("missing nested body tag work/q4 in %v", work.Tags)
	}

	overview, _ := idx.Note(overviewPath)
	if overview.Disambiguation != "" {
		t.Fatalf("unique note should have empty disambiguation, got %q", overview.Disambiguation)
	}

	// SubfolderGroups: root ("") + Research + Thesis + Work, with hover breadcrumbs.
	groups := idx.SubfolderGroups(root)
	var groupNames []string
	for _, g := range groups {
		groupNames = append(groupNames, g.Name)
		if g.Name == "Thesis" {
			if len(g.Notes) != 1 || g.Notes[0].Breadcrumb != "Thesis / 2024" {
				t.Fatalf("unexpected Thesis group notes: %+v", g.Notes)
			}
		}
	}
	wantGroups := []string{"", "Research", "Thesis", "Work"}
	if !slices.Equal(groupNames, wantGroups) {
		t.Fatalf("SubfolderGroups = %v, want %v", groupNames, wantGroups)
	}
}

func TestWikilinksBacklinksUnlinkedMentionsAndSearch(t *testing.T) {
	_, idx, root := buildTestVault(t)

	thesisPath := filepath.Join(root, "Thesis", "2024", "Notes.md")
	workPath := filepath.Join(root, "Work", "2024", "Notes.md")
	overviewPath := filepath.Join(root, "Overview.md")
	qcPath := filepath.Join(root, "Research", "Quantum Computing.md")

	// ResolveWikilink: path-qualified, stem, and alias.
	if got, ok := idx.ResolveWikilink(workPath, "Thesis/2024/Notes#Thesis Notes"); !ok || got != thesisPath {
		t.Fatalf("ResolveWikilink(path) = %q, %v; want %q", got, ok, thesisPath)
	}
	if got, ok := idx.ResolveWikilink(overviewPath, "QC Theory"); !ok || got != qcPath {
		t.Fatalf("ResolveWikilink(alias) = %q, %v; want %q", got, ok, qcPath)
	}

	// Backlinks to Overview.md (from Thesis/2024/Notes.md).
	bls := idx.Backlinks(overviewPath)
	if len(bls) != 1 || bls[0].SourcePath != thesisPath {
		t.Fatalf("Backlinks(Overview) = %+v, want 1 from Thesis", bls)
	}

	// UnlinkedMentions for Quantum Computing: matches line 3 of Overview.md,
	// MUST NOT match line 4 (already [[Quantum Computing]]) or line 5 (`inline code`).
	mentions := idx.UnlinkedMentions(qcPath)
	if len(mentions) != 1 || mentions[0].SourcePath != overviewPath || mentions[0].Line != 3 {
		t.Fatalf("UnlinkedMentions(QC) = %+v, want 1 match at Overview line 3", mentions)
	}

	// UnlinkedMentions via alias: "Annual Notes" in Quantum Computing.md -> Thesis/2024/Notes.md.
	thesisMentions := idx.UnlinkedMentions(thesisPath)
	foundAlias := slices.ContainsFunc(thesisMentions, func(m UnlinkedMention) bool {
		return m.SourcePath == qcPath && m.MatchedTerm == "Annual Notes"
	})
	if !foundAlias {
		t.Fatalf("UnlinkedMentions(Thesis) missing alias mention from QC: %+v", thesisMentions)
	}

	// Search by nested tag and by title.
	tagHits := idx.Search("#research/2024", root, 10)
	if len(tagHits) != 1 || tagHits[0].Path != thesisPath {
		t.Fatalf("Search(#research/2024) = %+v", tagHits)
	}
	titleHits := idx.Search("Quantum", root, 10)
	if len(titleHits) == 0 || titleHits[0].Path != qcPath {
		t.Fatalf("Search(Quantum) = %+v", titleHits)
	}
}

func TestGraphAndLocalGraph(t *testing.T) {
	_, idx, root := buildTestVault(t)
	overviewPath := filepath.Join(root, "Overview.md")
	thesisPath := filepath.Join(root, "Thesis", "2024", "Notes.md")
	qcPath := filepath.Join(root, "Research", "Quantum Computing.md")

	g := idx.BuildGraph(root)
	// 4 real notes + 1 unresolved ghost ("Missing Ghost").
	if len(g.Nodes) != 5 {
		t.Fatalf("BuildGraph nodes = %d, want 5: %+v", len(g.Nodes), g.Nodes)
	}
	if len(g.Edges) != 4 {
		t.Fatalf("BuildGraph edges = %d, want 4: %+v", len(g.Edges), g.Edges)
	}
	foundGhost := false
	for _, n := range g.Nodes {
		if n.Unresolved && n.Title == "Missing Ghost" {
			foundGhost = true
		}
	}
	if !foundGhost {
		t.Fatalf("expected unresolved ghost node 'Missing Ghost' in %+v", g.Nodes)
	}

	// 1-hop local graph around Overview.md should contain Overview, Thesis, and QC
	// (NOT Work/2024/Notes.md or Missing Ghost).
	local := idx.LocalGraph(overviewPath, 1)
	var ids []string
	for _, n := range local.Nodes {
		ids = append(ids, n.ID)
	}
	wantIDs := []string{overviewPath, qcPath, thesisPath}
	slices.Sort(wantIDs)
	if !slices.Equal(ids, wantIDs) {
		t.Fatalf("LocalGraph(Overview, 1) nodes = %v, want %v", ids, wantIDs)
	}
}

type unsupportedBackend struct{}

func (unsupportedBackend) ScanVault(string) ([]NoteMeta, error) { return nil, errors.ErrUnsupported }
func (unsupportedBackend) Search(string, string, int) ([]SearchHit, error) {
	return nil, errors.ErrUnsupported
}

func TestFastBackendUnsupportedFallback(t *testing.T) {
	_, idx, root := buildTestVault(t)
	idx.SetFastBackend(unsupportedBackend{})
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault with ErrUnsupported backend failed: %v", err)
	}
	if hits := idx.Search("Overview", root, 5); len(hits) == 0 {
		t.Fatal("Search fallback returned no hits")
	}
}
