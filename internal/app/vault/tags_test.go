package vault

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/text/query"
)

func buildRichTagTestVault(t *testing.T) (*VaultIndex, string) {
	t.Helper()
	root := t.TempDir()

	writeWithTime := func(rel, content string, offset time.Duration) string {
		full := filepath.Join(root, filepath.FromSlash(rel))
		writeTestFile(t, full, content)
		mt := time.Now().Add(offset)
		if err := os.Chtimes(full, mt, mt); err != nil {
			t.Fatalf("chtimes %s: %v", rel, err)
		}
		return full
	}

	// Note A: has BOTH #Project and #Project/Arch (must roll up ONCE under project!) + #Urgent
	writeWithTime("work/alpha.md", `---
tags:
- #Project
- Project/Arch
- Urgent
---
# Alpha

System architecture blueprint discussing consensus algorithms.
Links to [[beta]] and [[GhostNode]].
`, -10*time.Minute)

	// Note B: has #project/ui and #draft (inline CJK boundary + nested)
	writeWithTime("work/beta.md", `---
tags: #project/ui # comment ignored
---
# Beta

界面草稿（#draft）和 #2024/q4 规划。
Discusses consensus UI layout.
`, -5*time.Minute)

	// Note C: has #project/arch and #go (no direct #project)
	writeWithTime("notes/gamma.md", `# Gamma

Pure Go implementation #project/arch #go #Urgent.
`, -1*time.Minute)

	// Note D: untagged note (also an orphan with no links)
	writeWithTime("inbox/untagged.md", `# Scratchpad

Just plain prose with [anchor](#intro), [[note#heading]], #123, #ff00aa, and https://example.com/#frag.
`, -2*time.Minute)

	idx := NewIndex(nil)
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}
	return idx, root
}

func TestTagSnapshotHierarchyRollupAndFacets(t *testing.T) {
	idx, root := buildRichTagTestVault(t)
	alphaPath := filepath.Join(root, "work", "alpha.md")
	betaPath := filepath.Join(root, "work", "beta.md")
	gammaPath := filepath.Join(root, "notes", "gamma.md")
	untaggedPath := filepath.Join(root, "inbox", "untagged.md")

	// Verify untagged note ignored all masked/invalid tags (#intro, #heading, #123, #ff00aa, #frag).
	untagged := idx.UntaggedNotes()
	if len(untagged) != 1 || untagged[0].Path != untaggedPath {
		t.Fatalf("UntaggedNotes = %+v, want only %s", untagged, untaggedPath)
	}

	// Verify TagTree rolled-up deduplicated counts for "project":
	// alpha has #Project + #Project/Arch (counts ONCE under project!), beta has #project/ui, gamma has #project/arch.
	// So project: Direct=1 (alpha), Total=3 (alpha, beta, gamma).
	// project/arch: Direct=2 (alpha, gamma), Total=2.
	// project/ui: Direct=1 (beta), Total=1.
	tree := idx.TagTree()
	var projNode *TagNode
	for _, n := range tree {
		if n.Key == "project" {
			projNode = n
			break
		}
	}
	if projNode == nil {
		t.Fatalf("missing root tag node 'project' in %+v", tree)
	}
	if projNode.Direct != 1 || projNode.Total != 3 {
		t.Fatalf("project Direct=%d Total=%d, want Direct=1 Total=3", projNode.Direct, projNode.Total)
	}
	if len(projNode.Children) != 2 {
		t.Fatalf("project children = %d, want 2: %+v", len(projNode.Children), projNode.Children)
	}
	if projNode.Children[0].Key != "project/arch" || projNode.Children[0].Direct != 2 || projNode.Children[0].Total != 2 {
		t.Fatalf("unexpected first child: %+v", projNode.Children[0])
	}
	if projNode.Children[1].Key != "project/ui" || projNode.Children[1].Direct != 1 || projNode.Children[1].Total != 1 {
		t.Fatalf("unexpected second child: %+v", projNode.Children[1])
	}

	// TagList with prefix, min, sort, limit.
	subList := idx.TagList(TagListOpts{Prefix: "project", SortByName: true})
	var subKeys []string
	for _, s := range subList {
		subKeys = append(subKeys, s.Key)
	}
	if !slices.Equal(subKeys, []string{"project", "project/arch", "project/ui"}) {
		t.Fatalf("TagList(prefix=project) = %v", subKeys)
	}
	minTwo := idx.TagList(TagListOpts{Min: 2})
	for _, s := range minTwo {
		if s.Total < 2 {
			t.Fatalf("TagList(Min=2) returned %+v", s)
		}
	}

	// NoteTags.
	if nt := idx.NoteTags(alphaPath); len(nt) != 3 {
		t.Fatalf("NoteTags(alpha) = %v, want 3 tags", nt)
	}
	if idx.TagCount() < 7 {
		t.Fatalf("TagCount() = %d, want >= 7", idx.TagCount())
	}

	// NotesMatchingTags: All, Any, None, Exact, Untagged.
	archUrgent := idx.NotesMatchingTags(TagQuery{All: []string{"project/arch", "urgent"}})
	if len(archUrgent) != 2 || archUrgent[0].Path != gammaPath || archUrgent[1].Path != alphaPath {
		t.Fatalf("All(project/arch, urgent) = %+v, want [gamma, alpha] sorted by ModTime desc", archUrgent)
	}
	exactProj := idx.NotesMatchingTags(TagQuery{All: []string{"project"}, Exact: true})
	if len(exactProj) != 1 || exactProj[0].Path != alphaPath {
		t.Fatalf("Exact(project) = %+v, want only alpha", exactProj)
	}
	noDraft := idx.NotesMatchingTags(TagQuery{All: []string{"project"}, None: []string{"draft"}})
	if len(noDraft) != 2 || slices.ContainsFunc(noDraft, func(n NoteMeta) bool { return n.Path == betaPath }) {
		t.Fatalf("All(project) None(draft) = %+v", noDraft)
	}
	anyGoDraft := idx.NotesMatchingTags(TagQuery{Any: []string{"go", "draft"}})
	if len(anyGoDraft) != 2 {
		t.Fatalf("Any(go, draft) = %d, want 2", len(anyGoDraft))
	}

	// CoOccurringTags within selection ["project"].
	facets := idx.CoOccurringTags([]string{"project"}, 10)
	facetMap := map[string]int{}
	for _, f := range facets {
		facetMap[f.Key] = f.Count
	}
	if facetMap["project/arch"] != 2 || facetMap["urgent"] != 2 || facetMap["draft"] != 1 || facetMap["go"] != 1 {
		t.Fatalf("CoOccurringTags([project]) = %+v", facets)
	}
	if _, hasSelf := facetMap["project"]; hasSelf {
		t.Fatalf("CoOccurringTags should exclude already-selected tag 'project': %+v", facets)
	}
}

func TestEvalQueryFullAST(t *testing.T) {
	idx, root := buildRichTagTestVault(t)
	alphaPath := filepath.Join(root, "work", "alpha.md")
	betaPath := filepath.Join(root, "work", "beta.md")
	gammaPath := filepath.Join(root, "notes", "gamma.md")
	untaggedPath := filepath.Join(root, "inbox", "untagged.md")

	paths := func(qStr string) []string {
		hits := idx.EvalQuery(query.Parse(qStr), 50)
		out := make([]string, len(hits))
		for i, h := range hits {
			out[i] = h.Path
		}
		return out
	}

	// 1. Hierarchical tag #project matches alpha, beta, gamma sorted by ModTime desc (gamma > beta > alpha).
	if got := paths("#project"); !slices.Equal(got, []string{gammaPath, betaPath, alphaPath}) {
		t.Fatalf("EvalQuery(#project) = %v, want [gamma, beta, alpha]", got)
	}

	// 2. Nested tag #project/arch matches gamma, alpha.
	if got := paths("#project/arch"); !slices.Equal(got, []string{gammaPath, alphaPath}) {
		t.Fatalf("EvalQuery(#project/arch) = %v", got)
	}

	// 3. AND: #project #go -> only gamma.
	if got := paths("#project #go"); !slices.Equal(got, []string{gammaPath}) {
		t.Fatalf("EvalQuery(#project #go) = %v", got)
	}

	// 4. OR: #go | #draft -> gamma, beta.
	if got := paths("#go | #draft"); !slices.Equal(got, []string{gammaPath, betaPath}) {
		t.Fatalf("EvalQuery(#go | #draft) = %v", got)
	}

	// 5. NOT: #project -#draft -> gamma, alpha.
	if got := paths("#project -#draft"); !slices.Equal(got, []string{gammaPath, alphaPath}) {
		t.Fatalf("EvalQuery(#project -#draft) = %v", got)
	}

	// 6. $tag:none -> untagged only.
	if got := paths("$tag:none"); !slices.Equal(got, []string{untaggedPath}) {
		t.Fatalf("EvalQuery($tag:none) = %v", got)
	}

	// 7. $tag:any -> gamma, beta, alpha.
	if got := paths("$tag:any"); !slices.Equal(got, []string{gammaPath, betaPath, alphaPath}) {
		t.Fatalf("EvalQuery($tag:any) = %v", got)
	}

	// 8. Exact tag $tag:=project -> only alpha (not beta/gamma which only have children).
	if got := paths("$tag:=project"); !slices.Equal(got, []string{alphaPath}) {
		t.Fatalf("EvalQuery($tag:=project) = %v", got)
	}

	// 9. Folder + tag: $in:work #project -> beta, alpha (excludes notes/gamma.md).
	if got := paths("$in:work #project"); !slices.Equal(got, []string{betaPath, alphaPath}) {
		t.Fatalf("EvalQuery($in:work #project) = %v", got)
	}

	// 10. Tag + full-text term: #project consensus -> alpha and beta (excludes gamma which lacks "consensus").
	gotTerm := paths("#project consensus")
	if len(gotTerm) != 2 || !slices.Contains(gotTerm, alphaPath) || !slices.Contains(gotTerm, betaPath) {
		t.Fatalf("EvalQuery(#project consensus) = %v, want alpha + beta", gotTerm)
	}

	// 11. Mixed-digit nested tag #2024/q4 -> beta.
	if got := paths("#2024/q4"); !slices.Equal(got, []string{betaPath}) {
		t.Fatalf("EvalQuery(#2024/q4) = %v", got)
	}
}

func TestGraphWithOptionsTagHubsAndQuery(t *testing.T) {
	idx, root := buildRichTagTestVault(t)
	alphaPath := filepath.Join(root, "work", "alpha.md")
	orphanPath := filepath.Join(root, "inbox", "true_orphan.md")
	writeTestFile(t, orphanPath, "# True Orphan\n\nNo links and no tags at all.\n")
	if err := idx.IndexFile(orphanPath); err != nil {
		t.Fatalf("IndexFile(orphan): %v", err)
	}

	g := idx.BuildGraphWithOptions(GraphOptions{
		ActivePath:     alphaPath,
		ShowTags:       true,
		ShowOrphans:    false,
		ShowUnresolved: true,
		VaultRoot:      root,
	})

	nodeByID := map[string]GraphNode{}
	for _, n := range g.Nodes {
		nodeByID[n.ID] = n
	}

	// True orphan note (0 links, 0 tags) must be excluded when ShowOrphans=false.
	if _, hasOrphan := nodeByID[orphanPath]; hasOrphan {
		t.Fatalf("expected true orphan note to be excluded when ShowOrphans=false")
	}

	// Active note has Kind="note", Active=true, PrimaryTag="project".
	alphaNode, ok := nodeByID[alphaPath]
	if !ok || alphaNode.Kind != "note" || !alphaNode.Active || alphaNode.PrimaryTag != "project" {
		t.Fatalf("unexpected alpha graph node: %+v", alphaNode)
	}

	// Tag hub nodes must exist for project and project/arch.
	projHub, ok := nodeByID["tag:project"]
	if !ok || projHub.Kind != "tag" || projHub.PrimaryTag != "project" {
		t.Fatalf("missing/invalid tag:project hub: %+v", projHub)
	}
	archHub, ok := nodeByID["tag:project/arch"]
	if !ok || archHub.Kind != "tag" || archHub.PrimaryTag != "project" {
		t.Fatalf("missing/invalid tag:project/arch hub: %+v", archHub)
	}

	// Verify membership and tag_parent edges exist.
	hasMembership := false
	hasTagParent := false
	hasLink := false
	for _, e := range g.Edges {
		if e.Source == alphaPath && e.Target == "tag:project/arch" && e.Kind == "membership" {
			hasMembership = true
		}
		if e.Source == "tag:project/arch" && e.Target == "tag:project" && e.Kind == "tag_parent" {
			hasTagParent = true
		}
		if e.Source == alphaPath && e.Kind == "link" {
			hasLink = true
		}
	}
	if !hasMembership || !hasTagParent || !hasLink {
		t.Fatalf("missing edge kinds: membership=%v tag_parent=%v link=%v", hasMembership, hasTagParent, hasLink)
	}

	// Query-filtered graph (#go) should only include gamma (+ its tag hubs if ShowTags=true).
	filtered := idx.BuildGraphWithOptions(GraphOptions{
		Query:       "#go",
		ShowOrphans: true,
		VaultRoot:   root,
	})
	if len(filtered.Nodes) != 1 || filtered.Nodes[0].RelPath != "notes/gamma.md" {
		t.Fatalf("query-filtered graph = %+v, want only notes/gamma.md", filtered.Nodes)
	}
}

func TestLocalGraphOVisitedAnd400NodeCap(t *testing.T) {
	root := t.TempDir()
	// Create a hub note linked by 500 spoke notes + 100 unrelated notes.
	writeTestFile(t, filepath.Join(root, "hub.md"), "# Hub\nTagged #center.\n")
	for i := 0; i < 500; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("spoke_%03d.md", i)), "# Spoke\nSee [[hub]].\n")
	}
	for i := 0; i < 100; i++ {
		writeTestFile(t, filepath.Join(root, fmt.Sprintf("isolated_%03d.md", i)), "# Isolated\nNo links.\n")
	}

	idx := NewIndex(nil)
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}

	hubPath := filepath.Join(root, "hub.md")
	local := idx.LocalGraph(hubPath, 1)
	if len(local.Nodes) != maxLocalGraphNodes {
		t.Fatalf("LocalGraph(hub, 1) nodes = %d, want cap %d", len(local.Nodes), maxLocalGraphNodes)
	}
	foundHub := false
	for _, n := range local.Nodes {
		if n.ID == hubPath && n.Active && n.Kind == "note" {
			foundHub = true
		}
	}
	if !foundHub {
		t.Fatal("center hub missing or not marked Active in LocalGraph")
	}

	// LocalGraphWithOptions(..., includeTags=true) attaches #center tag hub.
	localTags := idx.LocalGraphWithOptions(filepath.Join(root, "spoke_000.md"), 1, true)
	hasTagHub := slices.ContainsFunc(localTags.Nodes, func(n GraphNode) bool {
		return n.ID == "tag:center" && n.Kind == "tag"
	})
	if !hasTagHub {
		t.Fatalf("expected tag:center hub in LocalGraphWithOptions(includeTags=true)")
	}
}

func TestTagSnapshotConcurrentReadsDuringUpdates(t *testing.T) {
	idx, root := buildRichTagTestVault(t)
	alphaPath := filepath.Join(root, "work", "alpha.md")

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
					_ = idx.TagTree()
					_ = idx.TagList(TagListOpts{})
					_ = idx.CoOccurringTags([]string{"project"}, 5)
					_ = idx.NoteTags(alphaPath)
				}
			}
		}()
	}

	for i := 0; i < 10; i++ {
		content := fmt.Sprintf("---\ntags: [project/arch, iter_%d]\n---\n# Alpha\n", i)
		writeTestFile(t, alphaPath, content)
		if err := idx.IndexFile(alphaPath); err != nil {
			t.Fatalf("IndexFile: %v", err)
		}
	}
	close(stop)
	wg.Wait()
}
