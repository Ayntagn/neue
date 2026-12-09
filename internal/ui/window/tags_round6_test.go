package window

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/ui/shell"
)

func setupRound6TagVault(t *testing.T, files map[string]string, mtimes map[string]time.Time) (*AppState, string) {
	t.Helper()
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close() })

	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	vaultDir := filepath.Join(t.TempDir(), "TestVault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for rel, body := range files {
		abs := filepath.Join(vaultDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if ts, ok := mtimes[rel]; ok {
			if err := os.Chtimes(abs, ts, ts); err != nil {
				t.Fatal(err)
			}
		}
	}
	v, err := app.MountVault(vaultDir)
	if err != nil {
		t.Fatalf("MountVault failed: %v", err)
	}
	return app, v.Root
}

func foundSheetTitles(f shell.Found) []string {
	out := make([]string, 0, len(f.Sheets))
	for _, s := range f.Sheets {
		out = append(out, s.Title)
	}
	return out
}

func TestVaultTagQueriesUnifiedSearch(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	app, _ := setupRound6TagVault(t, map[string]string{
		"Arch.md":          "---\ntitle: Arch Design\ntags: [Project/Arch, Work]\n---\n\nArchitecture details with [[Overview]].\n",
		"Overview.md":      "---\ntitle: Project Overview\ntags: [Project, Work, Draft]\n---\n\nHigh level overview.\n",
		"Work/2026/Sub.md": "---\ntitle: Sync Spec\ntags: [Project/Arch/Sync, Personal]\n---\n\nSynchronization protocol details.\n",
		"Plain.md":         "# Plain Note\n\nThis note carries no tags at all.\n",
	}, map[string]time.Time{
		"Arch.md":          now.Add(-1 * time.Hour),
		"Overview.md":      now.Add(-2 * time.Hour),
		"Work/2026/Sub.md": now.Add(-30 * time.Minute),
		"Plain.md":         now.Add(-3 * time.Hour),
	})

	// 1. Pure hierarchical parent tag matches parent + all nested descendants in ModTime desc order.
	resParent := app.Search("#project")
	gotParent := foundSheetTitles(resParent)
	wantParent := []string{"Sub", "Arch", "Overview"}
	if !slices.Equal(gotParent, wantParent) {
		t.Fatalf("#project got %v, want %v", gotParent, wantParent)
	}

	// 2. Nested subtree tag #project/arch matches Arch and Sub, not Overview.
	resSub := app.Search("#project/arch")
	gotSub := foundSheetTitles(resSub)
	wantSub := []string{"Sub", "Arch"}
	if !slices.Equal(gotSub, wantSub) {
		t.Fatalf("#project/arch got %v, want %v", gotSub, wantSub)
	}

	// 3. Exact tag match $tag:=project matches ONLY Overview.
	resExact := app.Search("$tag:=project")
	gotExact := foundSheetTitles(resExact)
	if !slices.Equal(gotExact, []string{"Overview"}) {
		t.Fatalf("$tag:=project got %v, want [Overview]", gotExact)
	}

	// 4. Multi-tag AND: #project #work matches Arch and Overview.
	resAnd := app.Search("#project #work")
	gotAnd := foundSheetTitles(resAnd)
	wantAnd := []string{"Arch", "Overview"}
	if !slices.Equal(gotAnd, wantAnd) {
		t.Fatalf("#project #work got %v, want %v", gotAnd, wantAnd)
	}

	// 5. OR: #personal | #draft matches Sub and Overview.
	resOr := app.Search("#personal | #draft")
	gotOr := foundSheetTitles(resOr)
	wantOr := []string{"Sub", "Overview"}
	if !slices.Equal(gotOr, wantOr) {
		t.Fatalf("#personal | #draft got %v, want %v", gotOr, wantOr)
	}

	// 6. Negation: #project -#draft excludes Overview.
	resNot := app.Search("#project -#draft")
	gotNot := foundSheetTitles(resNot)
	wantNot := []string{"Sub", "Arch"}
	if !slices.Equal(gotNot, wantNot) {
		t.Fatalf("#project -#draft got %v, want %v", gotNot, wantNot)
	}

	// 7. Untagged: $tag:none returns Plain (and no tagged vault notes).
	resNone := app.Search("$tag:none")
	gotNone := foundSheetTitles(resNone)
	if !slices.Contains(gotNone, "Plain") {
		t.Fatalf("$tag:none missing Plain: %v", gotNone)
	}
	for _, banned := range []string{"Arch", "Overview", "Sub"} {
		if slices.Contains(gotNone, banned) {
			t.Fatalf("$tag:none unexpectedly included tagged note %q: %v", banned, gotNone)
		}
	}

	// 8. Scoped folder + tag: $in:Work/2026 #project/arch matches only Sub.
	resScoped := app.Search("$in:Work/2026 #project/arch")
	gotScoped := foundSheetTitles(resScoped)
	if !slices.Equal(gotScoped, []string{"Sub"}) {
		t.Fatalf("$in:Work/2026 #project/arch got %v, want [Sub]", gotScoped)
	}

	// 9. Vault-qualified subfolder + tag: $in:TestVault/Work/2026 #project/arch matches only Sub.
	resVaultScoped := app.Search("$in:TestVault/Work/2026 #project/arch")
	gotVaultScoped := foundSheetTitles(resVaultScoped)
	if !slices.Equal(gotVaultScoped, []string{"Sub"}) {
		t.Fatalf("$in:TestVault/Work/2026 #project/arch got %v, want [Sub]", gotVaultScoped)
	}

	// 10. Combined free-text Term + tag: protocol #project/arch matches Sub.
	resMixed := app.Search("protocol #project/arch")
	gotMixed := foundSheetTitles(resMixed)
	if !slices.Equal(gotMixed, []string{"Sub"}) {
		t.Fatalf("protocol #project/arch got %v, want [Sub]", gotMixed)
	}
}

func TestNotebookTagsAndCountValuesMergeVault(t *testing.T) {
	app, _ := setupRound6TagVault(t, map[string]string{
		"One.md":      "---\ntitle: One\ntags: [Shared, Project/Arch]\n---\n\nBody one.\n",
		"Two.md":      "---\ntitle: Two\ntags: [Shared, Project/UI]\n---\n\nBody two.\n",
		"Untagged.md": "# Untagged\n\nNo tags here.\n",
	}, nil)

	// Add an SQLite sheet carrying #Shared and #LocalOnly so we test combined SQLite + Vault counts.
	typeIntoActivePage(t, app, "Notebook sheet #Shared #LocalOnly")
	settleSearch(app)

	merged := app.notebookTags(nil, "")
	for _, want := range []string{"Shared", "Project", "Project/Arch", "Project/UI", "LocalOnly"} {
		found := false
		for _, got := range merged {
			if strings.EqualFold(got, want) {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("notebookTags missing %q: got %v", want, merged)
		}
	}
	if len(merged) == 0 || !strings.EqualFold(merged[0], "Shared") {
		t.Fatalf("expected highest-count tag Shared first, got %v", merged)
	}

	// SearchNames("tag") should match notebookTags.
	if sn := app.SearchNames("tag"); !slices.Equal(sn, merged) {
		t.Fatalf("SearchNames(tag) = %v, want %v", sn, merged)
	}

	// CountValues on empty query must combine SQLite + Vault with rolled-up hierarchy counts.
	counts := app.CountValues("", "tag", []string{"Shared", "Project", "Project/Arch", "=Project", "LocalOnly", "none", "any"})
	if counts["Shared"] != 3 {
		t.Fatalf("CountValues Shared = %d, want 3 (1 SQLite + 2 Vault)", counts["Shared"])
	}
	if counts["Project"] != 2 {
		t.Fatalf("CountValues Project = %d, want 2 (rolled up)", counts["Project"])
	}
	if counts["Project/Arch"] != 1 {
		t.Fatalf("CountValues Project/Arch = %d, want 1", counts["Project/Arch"])
	}
	if counts["=Project"] != 0 {
		t.Fatalf("CountValues =Project = %d, want 0 (no direct #Project note)", counts["=Project"])
	}
	if counts["LocalOnly"] != 1 {
		t.Fatalf("CountValues LocalOnly = %d, want 1", counts["LocalOnly"])
	}
	if counts["none"] < 1 {
		t.Fatalf("CountValues none = %d, want >= 1 (Untagged vault note)", counts["none"])
	}
	if counts["any"] < 3 {
		t.Fatalf("CountValues any = %d, want >= 3", counts["any"])
	}

	// CountValues scoped to an active base query (#Project) counts within intersection.
	scopedCounts := app.CountValues("#Project", "tag", []string{"Project/Arch", "Shared", "LocalOnly"})
	if scopedCounts["Project/Arch"] != 1 || scopedCounts["Shared"] != 2 || scopedCounts["LocalOnly"] != 0 {
		t.Fatalf("scoped CountValues under #Project = %#v, want Project/Arch=1 Shared=2 LocalOnly=0", scopedCounts)
	}
}

func TestConstellationGraphDataForGlobalAndLocal(t *testing.T) {
	app, root := setupRound6TagVault(t, map[string]string{
		"Sub/A.md":  "---\ntitle: Note A\ntags: [Project/Arch]\n---\n\nLinks to [[B]] and [[GhostTarget]].\n",
		"B.md":      "---\ntitle: Note B\ntags: [Work]\n---\n\nLinks to [[C]].\n",
		"C.md":      "---\ntitle: Note C\ntags: [Work]\n---\n\nLeaf note.\n",
		"Orphan.md": "# Orphan\n\nNo links and no tags.\n",
	}, nil)

	noteA := filepath.Join(root, "Sub", "A.md")
	noteB := filepath.Join(root, "B.md")
	noteC := filepath.Join(root, "C.md")
	noteOrphan := filepath.Join(root, "Orphan.md")

	global := app.constellationGraphDataFor(shell.GraphQuery{
		Scope:          "global",
		ActiveID:       noteA,
		ShowTags:       true,
		ShowOrphans:    true,
		ShowUnresolved: true,
	})
	if global.Scope != "global" || global.Rev == 0 || global.Rev != app.constellationGraphRev() {
		t.Fatalf("unexpected global graph header: scope=%q rev=%d wantRev=%d", global.Scope, global.Rev, app.constellationGraphRev())
	}

	nodeByID := map[string]shell.GraphNode{}
	for _, n := range global.Nodes {
		nodeByID[n.ID] = n
	}

	nA, ok := nodeByID[noteA]
	if !ok {
		t.Fatalf("global graph missing Note A (%s)", noteA)
	}
	if nA.Kind != shell.GraphNodeNote || !nA.Active || nA.VaultRoot != root || nA.RelPath != "Sub/A.md" || nA.Folder != "Sub" {
		t.Fatalf("Note A metadata mismatch: %#v", nA)
	}
	if nA.PrimaryTag != "project" || len(nA.Tags) != 1 {
		t.Fatalf("Note A tags mismatch: primary=%q tags=%v", nA.PrimaryTag, nA.Tags)
	}
	if nA.OutDegree == 0 {
		t.Fatalf("Note A OutDegree should be > 0: %#v", nA)
	}

	if nOrph, ok := nodeByID[noteOrphan]; !ok || !nOrph.Orphan {
		t.Fatalf("expected Orphan node with Orphan=true, got ok=%v node=%#v", ok, nOrph)
	}
	if tagHub, ok := nodeByID["tag:project/arch"]; !ok || tagHub.Kind != shell.GraphNodeTag || tagHub.PrimaryTag != "project" {
		t.Fatalf("expected tag hub tag:project/arch with GraphNodeTag, got ok=%v node=%#v", ok, tagHub)
	}
	if ghost, ok := nodeByID["unresolved:ghosttarget"]; !ok || ghost.Kind != shell.GraphNodeUnresolved || !ghost.Unresolved {
		t.Fatalf("expected unresolved ghost node, got ok=%v node=%#v", ok, ghost)
	}

	hasLink, hasMembership, hasTagParent := false, false, false
	for _, e := range global.Edges {
		switch e.Kind {
		case shell.GraphEdgeLink:
			if e.Source == noteA && e.Target == noteB && e.Weight >= 1 {
				hasLink = true
			}
		case shell.GraphEdgeMembership:
			if e.Source == noteA && e.Target == "tag:project/arch" {
				hasMembership = true
			}
		case shell.GraphEdgeTagParent:
			if e.Source == "tag:project/arch" && e.Target == "tag:project" {
				hasTagParent = true
			}
		}
	}
	if !hasLink || !hasMembership || !hasTagParent {
		t.Fatalf("expected all 3 edge kinds (link=%v membership=%v tag_parent=%v), edges=%#v", hasLink, hasMembership, hasTagParent, global.Edges)
	}

	// Filtered global graph: #work without tags/orphans/unresolved.
	filtered := app.constellationGraphDataFor(shell.GraphQuery{
		Scope:          "global",
		Filter:         "#work",
		ShowTags:       false,
		ShowOrphans:    false,
		ShowUnresolved: false,
	})
	for _, n := range filtered.Nodes {
		if n.Kind != shell.GraphNodeNote {
			t.Fatalf("filtered graph unexpectedly included non-note node: %#v", n)
		}
		if n.Path != noteB && n.Path != noteC {
			t.Fatalf("filtered #work graph included unexpected note: %s", n.Path)
		}
	}
	if len(filtered.Nodes) != 2 {
		t.Fatalf("filtered #work graph expected 2 notes (B, C), got %d", len(filtered.Nodes))
	}

	// Local 1-hop BFS graph centered on A: must include A and B (+ tags), NOT 2-hop C or Orphan.
	local := app.constellationGraphDataFor(shell.GraphQuery{
		Scope:    "local",
		ActiveID: noteA,
		Depth:    1,
		ShowTags: true,
	})
	if local.Scope != "local" || local.Depth != 1 || local.ActiveID != noteA {
		t.Fatalf("unexpected local graph metadata: scope=%q depth=%d active=%q", local.Scope, local.Depth, local.ActiveID)
	}
	localIDs := map[string]bool{}
	for _, n := range local.Nodes {
		localIDs[n.ID] = true
	}
	if !localIDs[noteA] || !localIDs[noteB] || !localIDs["tag:project/arch"] {
		t.Fatalf("local 1-hop graph missing expected nodes: %v", localIDs)
	}
	if localIDs[noteC] || localIDs[noteOrphan] {
		t.Fatalf("local 1-hop graph should exclude 2-hop C and Orphan: %v", localIDs)
	}

	// Constellation rev changes when active disk note changes.
	rev0 := app.constellationGraphRev()
	if _, err := app.OpenDiskFile(noteA, false); err != nil {
		t.Fatal(err)
	}
	rev1 := app.constellationGraphRev()
	if _, err := app.OpenDiskFile(noteB, false); err != nil {
		t.Fatal(err)
	}
	rev2 := app.constellationGraphRev()
	if rev0 == rev1 || rev1 == rev2 {
		t.Fatalf("expected constellationGraphRev to change with active note: rev0=%d rev1=%d rev2=%d", rev0, rev1, rev2)
	}
}

func TestFollowTagClickReplaceAndAppend(t *testing.T) {
	app, _ := setupRound6TagVault(t, map[string]string{
		"One.md": "---\ntitle: One\ntags: [Project/Arch, Work]\n---\n\nHello.\n",
	}, nil)

	app.Shell.ShowGraph()
	if !app.Shell.GraphShown() {
		t.Fatal("expected graph to be shown")
	}

	// Replace mode.
	app.followTagClick("#Project/Arch", false)
	if app.Shell.GraphShown() {
		t.Fatal("followTagClick should close Graph overlay")
	}
	if app.Shell.OnDesk() {
		t.Fatal("followTagClick should switch to Field view")
	}
	if got := app.Shell.FieldQuery(); got != "$tag:project/arch" {
		t.Fatalf("replace followTagClick query = %q, want $tag:project/arch", got)
	}

	// Append mode adds second tag without removing first.
	app.followTagClick("Work", true)
	got := app.Shell.FieldQuery()
	if !strings.Contains(got, "$tag:project/arch") || !strings.Contains(got, "$tag:work") {
		t.Fatalf("append followTagClick query = %q, want both $tag:project/arch and $tag:work", got)
	}

	// Duplicate append does not duplicate tag.
	app.followTagClick("#WORK", true)
	if got2 := app.Shell.FieldQuery(); got2 != got {
		t.Fatalf("duplicate append changed query from %q to %q", got, got2)
	}

	// Untagged special token.
	app.followTagClick("$tag:none", false)
	if gotNone := app.Shell.FieldQuery(); gotNone != "$tag:none" {
		t.Fatalf("$tag:none followTagClick query = %q, want $tag:none", gotNone)
	}
}

func TestFileTreeTagAggregationRowsAndFacets(t *testing.T) {
	app, _ := setupRound6TagVault(t, map[string]string{
		"One.md":      "---\ntitle: One\ntags: [Project/Arch, Work]\n---\n\nBody.\n",
		"Two.md":      "---\ntitle: Two\ntags: [Project/UI, Design]\n---\n\nBody.\n",
		"Three.md":    "---\ntitle: Three\ntags: [Solo]\n---\n\nBody.\n",
		"Untagged.md": "# Untagged\n\nNo tags.\n",
	}, nil)

	app.setFileTreeMode(fileTreeModeTags)
	if app.fileTree.mode != fileTreeModeTags {
		t.Fatal("expected fileTree mode to switch to fileTreeModeTags")
	}

	// 1. Default hierarchical tree (collapsed): roots sorted by count desc (project=2 first).
	rows := app.materializeFileTreeTagRows()
	if len(rows) != 4 {
		t.Fatalf("expected 4 top-level tag roots, got %d: %#v", len(rows), rows)
	}
	if rows[0].Key != "project" || rows[0].Count != 2 || !rows[0].HasChildren || rows[0].Expanded {
		t.Fatalf("unexpected first root tag row: %#v", rows[0])
	}

	// 2. Expanding "project" reveals depth-1 children "project/arch" and "project/ui".
	app.toggleFileTreeTagExpanded("project")
	expandedRows := app.materializeFileTreeTagRows()
	if len(expandedRows) != 6 {
		t.Fatalf("expected 6 rows after expanding project, got %d: %#v", len(expandedRows), expandedRows)
	}
	if expandedRows[1].Depth != 1 || expandedRows[2].Depth != 1 {
		t.Fatalf("expected depth-1 children under project, got %#v, %#v", expandedRows[1], expandedRows[2])
	}

	// Collapse again, then test filter auto-expand!
	app.toggleFileTreeTagExpanded("project")
	app.fileTree.tagFilterInput = "arch"
	filteredRows := app.materializeFileTreeTagRows()
	if len(filteredRows) != 2 || filteredRows[0].Key != "project" || !filteredRows[0].Expanded || filteredRows[1].Key != "project/arch" {
		t.Fatalf("filter auto-expand failed: %#v", filteredRows)
	}
	app.fileTree.tagFilterInput = ""

	// 3. Sort A-Z toggle orders top-level roots alphabetically.
	app.fileTree.tagSortByName = true
	sortedRows := app.materializeFileTreeTagRows()
	gotKeys := make([]string, len(sortedRows))
	for i, r := range sortedRows {
		gotKeys[i] = r.Key
	}
	if !slices.Equal(gotKeys, []string{"design", "project", "solo", "work"}) {
		t.Fatalf("sort A-Z got %v, want [design project solo work]", gotKeys)
	}
	app.fileTree.tagSortByName = false

	// 4. AND facet mode (⌘-click / hover +) uses CoOccurringTags and folds non-co-occurring under "Other tags".
	app.addFileTreeTagAND("project")
	if !app.fileTree.tagFacetMode {
		t.Fatal("expected addFileTreeTagAND to activate facet mode")
	}
	if q := app.Shell.FieldQuery(); q != "$tag:project" {
		t.Fatalf("FieldQuery after addFileTreeTagAND(project) = %q, want $tag:project", q)
	}
	facetRows := app.materializeFileTreeTagRows()
	var coKeys []string
	var otherHeader *fileTreeTagRow
	for i := range facetRows {
		r := &facetRows[i]
		if r.Kind == fileTreeTagRowOtherHeader {
			otherHeader = r
		} else if !r.Dimmed {
			coKeys = append(coKeys, r.Key)
		}
	}
	if !slices.Contains(coKeys, "work") || !slices.Contains(coKeys, "design") {
		t.Fatalf("expected co-occurring tags work & design in facet rows, got %v", coKeys)
	}
	if slices.Contains(coKeys, "solo") {
		t.Fatalf("non-co-occurring tag solo should be folded into Other tags, got %v", coKeys)
	}
	if otherHeader == nil || otherHeader.Count != 1 || otherHeader.Expanded {
		t.Fatalf("expected collapsed Other tags header with count 1, got %#v", otherHeader)
	}

	// Expanding Other tags reveals dimmed "solo".
	app.fileTree.tagOtherExpanded = true
	expandedFacetRows := app.materializeFileTreeTagRows()
	foundDimmedSolo := false
	for _, r := range expandedFacetRows {
		if r.Key == "solo" && r.Dimmed && r.Depth == 1 {
			foundDimmedSolo = true
		}
	}
	if !foundDimmedSolo {
		t.Fatalf("expected dimmed solo row after expanding Other tags: %#v", expandedFacetRows)
	}

	// 5. NOT facet (⌥-click) adds -$tag:design to Field query.
	app.addFileTreeTagNOT("design")
	if q := app.Shell.FieldQuery(); !strings.Contains(q, "$tag:project") || !strings.Contains(q, "-$tag:design") {
		t.Fatalf("FieldQuery after addFileTreeTagNOT(design) = %q", q)
	}

	// 6. Untagged live count & click -> $tag:none.
	if gotUntagged := app.fileTreeTagUntaggedCount(); gotUntagged != 1 {
		t.Fatalf("fileTreeTagUntaggedCount() = %d, want 1", gotUntagged)
	}
	app.selectFileTreeTagUntagged()
	if !app.fileTree.tagUntaggedActive || app.Shell.FieldQuery() != "$tag:none" {
		t.Fatalf("selectFileTreeTagUntagged state active=%v query=%q", app.fileTree.tagUntaggedActive, app.Shell.FieldQuery())
	}

	// 7. Clear restores empty selection and full hierarchy.
	app.clearFileTreeTagSelection()
	if app.fileTree.tagUntaggedActive || len(app.fileTree.tagSelectedAND) != 0 || len(app.fileTree.tagSelectedNOT) != 0 || app.Shell.FieldQuery() != "" {
		t.Fatalf("clearFileTreeTagSelection did not reset state: query=%q", app.Shell.FieldQuery())
	}
}
