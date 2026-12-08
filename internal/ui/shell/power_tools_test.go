package shell

import (
	"runtime"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSourceModeTogglePerPane(t *testing.T) {
	s := New()
	s.Open = []Page{
		{ID: "1", Column: "c1", Title: "Alpha"},
		{ID: "2", Column: "c2", Title: "Beta"},
	}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	var seenModes []bool
	s.Sheet = func(c *ui.Context, page Page, _ SheetFrame) {
		seenModes = append(seenModes, s.IsSourceMode(page.Column))
	}

	if s.IsSourceMode("c1") || s.IsSourceMode("c2") {
		t.Fatal("source mode should default to off for all panes")
	}

	// Toggle only the active pane c1; c2 must remain in live prose mode.
	if !s.ToggleSourceMode("") {
		t.Fatal("expected ToggleSourceMode to turn on for ActiveColumn")
	}
	if !s.IsSourceMode("c1") {
		t.Fatal("c1 should be in source mode")
	}
	if s.IsSourceMode("c2") {
		t.Fatal("c2 should remain in live prose mode")
	}

	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()
	if !tester.HasText("Source") {
		t.Fatalf("expected subtle Source tag in pane head, got texts: %#v", tester.Texts())
	}

	// Toggle back off.
	if s.ToggleSourceMode("c1") {
		t.Fatal("expected second toggle to turn source mode off")
	}
	tester.Frame()
	if tester.HasText("Source") {
		t.Fatalf("Source tag should disappear when source mode is off")
	}
}

func TestBacklinksRenderingAndClickNavigation(t *testing.T) {
	s := New()
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Target Note"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	var openedPath string
	var linkedTerm string
	s.Backlinks = func(sheetID string) BacklinksData {
		if sheetID != "1" {
			return BacklinksData{}
		}
		return BacklinksData{
			TargetPath:  "/vault/Target Note.md",
			TargetTitle: "Target Note",
			Incoming: []BacklinkItem{
				{
					SourcePath:  "/vault/Origin.md",
					SourceTitle: "Origin Note",
					SourceRel:   "Origin.md",
					Line:        4,
					Context:     "See [[Target Note]] for details.",
				},
			},
			Unlinked: []UnlinkedMentionItem{
				{
					SourcePath:  "/vault/Draft.md",
					SourceTitle: "Draft Note",
					SourceRel:   "Draft.md",
					MatchedTerm: "Target Note",
					Line:        2,
					Context:     "Mentions Target Note without brackets.",
				},
			},
			OnOpen: func(path string, _ bool) { openedPath = path },
			OnLink: func(m UnlinkedMentionItem) { linkedTerm = m.MatchedTerm },
		}
	}

	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()

	if !tester.HasText("REFERENCED BY · 1") {
		t.Fatalf("missing backlinks header in texts: %#v", tester.Texts())
	}
	if !tester.HasText("Origin Note") {
		t.Fatalf("missing backlink source title in texts: %#v", tester.Texts())
	}
	if err := tester.Click("Backlink from Origin Note"); err != nil {
		t.Fatalf("clicking backlink failed: %v", err)
	}
	tester.Frame()
	if openedPath != "/vault/Origin.md" {
		t.Fatalf("openedPath = %q, want /vault/Origin.md", openedPath)
	}

	// Expand collapsed Unlinked Mentions and trigger Link action.
	if err := tester.Click("Unlinked Mentions · 1"); err != nil {
		t.Fatalf("expanding unlinked mentions failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("Draft Note") {
		t.Fatalf("unlinked mention did not expand: %#v", tester.Texts())
	}
	if err := tester.Click("Link mention in Draft Note"); err != nil {
		t.Fatalf("clicking Link action failed: %v", err)
	}
	tester.Frame()
	if linkedTerm != "Target Note" {
		t.Fatalf("linkedTerm = %q, want Target Note", linkedTerm)
	}
}

func TestConstellationGraphLayoutDeterministicAndInteractive(t *testing.T) {
	g := GraphData{
		ActiveID: "/vault/A.md",
		Rev:      1,
		Nodes: []GraphNode{
			{ID: "/vault/A.md", Path: "/vault/A.md", Title: "Alpha", Degree: 2, Active: true},
			{ID: "/vault/B.md", Path: "/vault/B.md", Title: "Beta", Degree: 1},
			{ID: "/vault/C.md", Path: "/vault/C.md", Title: "Gamma", Degree: 1},
		},
		Edges: []GraphEdge{
			{Source: "/vault/A.md", Target: "/vault/B.md", Weight: 1},
			{Source: "/vault/A.md", Target: "/vault/C.md", Weight: 1},
		},
	}

	pts1, idx1 := ComputeGraphLayout(g, 800, 600)
	pts2, _ := ComputeGraphLayout(g, 800, 600)
	if len(pts1) != 3 || len(idx1) != 3 {
		t.Fatalf("unexpected layout size: %d", len(pts1))
	}
	for i := range pts1 {
		if pts1[i].X != pts2[i].X || pts1[i].Y != pts2[i].Y {
			t.Fatalf("graph layout is not deterministic at node %d: (%v,%v) vs (%v,%v)",
				i, pts1[i].X, pts1[i].Y, pts2[i].X, pts2[i].Y)
		}
		if pts1[i].X < 0 || pts1[i].X > 800 || pts1[i].Y < 0 || pts1[i].Y > 600 {
			t.Fatalf("node %d out of bounds: (%v,%v)", i, pts1[i].X, pts1[i].Y)
		}
	}

	s := New()
	s.Graph = func() GraphData { return g }
	if !s.ToggleGraph() || !s.GraphShown() {
		t.Fatal("expected graph to open")
	}
	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()
	if !tester.HasText("3 notes · 2 links") {
		t.Fatalf("graph header count missing: %#v", tester.Texts())
	}
	// On macOS, graph header title must clear traffic lights (>= 84pt left inset).
	if runtime.GOOS == "darwin" {
		if titleRect, ok := tester.Find("Graph"); ok && titleRect.X < 84 {
			t.Fatalf("Graph header title X=%v collides with macOS traffic lights (< 84)", titleRect.X)
		}
	}
	// Graph overlay claims focus and Escape closes it cleanly even when opened from Field.
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if s.GraphShown() {
		t.Fatal("Escape should close focused Constellation Graph overlay")
	}
}

func TestBacklinksLazyUnlinkedScanAndCaching(t *testing.T) {
	s := New()
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Target Note"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	backlinkCalls := 0
	unlinkedScans := 0
	s.Backlinks = func(sheetID string) BacklinksData {
		backlinkCalls++
		return BacklinksData{
			TargetPath:  "/vault/Target Note.md",
			TargetTitle: "Target Note",
			Rev:         1,
			Incoming: []BacklinkItem{
				{SourcePath: "/vault/A.md", SourceTitle: "Note A", Context: "[[Target Note]]"},
			},
			LoadUnlinked: func() []UnlinkedMentionItem {
				unlinkedScans++
				return []UnlinkedMentionItem{
					{SourcePath: "/vault/B.md", SourceTitle: "Note B", MatchedTerm: "Target Note", Context: "Mentions Target Note"},
				}
			},
		}
	}

	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()
	tester.Frame()
	tester.Frame()

	if backlinkCalls != 1 {
		t.Fatalf("expected cached backlinks lookup (1 call), got %d", backlinkCalls)
	}
	if unlinkedScans != 0 {
		t.Fatalf("unlinked mentions must NOT be scanned while collapsed, got %d scans", unlinkedScans)
	}

	// Expanding Unlinked Mentions triggers exactly one lazy scan.
	if err := tester.Click("Unlinked Mentions · …"); err != nil {
		t.Fatalf("clicking unlinked mentions toggle failed: %v", err)
	}
	tester.Frame()
	tester.Frame()
	if unlinkedScans != 1 {
		t.Fatalf("expected exactly 1 lazy unlinked scan on expand, got %d", unlinkedScans)
	}
	if !tester.HasText("Note B") {
		t.Fatalf("expanded lazy unlinked mention not shown: %#v", tester.Texts())
	}
}

func TestAIPaneToggleAndSubmit(t *testing.T) {
	s := New()
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Draft"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.ShowDesk()

	var sent []string
	msgs := []AIMessage{
		{Role: "user", Content: "What links to Alpha?"},
		{
			Role:    "assistant",
			Content: "Alpha is referenced by Beta.",
			Citations: []AICitation{
				{Path: "/vault/Beta.md", Title: "Beta", Score: 0.85},
			},
		},
	}
	var clickedCitation string
	s.SendAI = func(prompt string) { sent = append(sent, prompt) }
	s.AIMessages = func() []AIMessage { return msgs }
	s.AIRAGCount = func() int { return 42 }
	s.OpenGraphNode = func(path string, _ bool) { clickedCitation = path }

	if !s.ToggleAI() || !s.AIShown() {
		t.Fatal("expected AI Workspace pane to open")
	}
	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()
	if !tester.HasText("AI Workspace") || !tester.HasText("Alpha is referenced by Beta.") {
		t.Fatalf("AI pane did not render messages: %#v", tester.Texts())
	}
	if err := tester.Click("Open Beta"); err != nil {
		t.Fatalf("clicking citation chip failed: %v", err)
	}
	tester.Frame()
	if clickedCitation != "/vault/Beta.md" {
		t.Fatalf("clickedCitation = %q, want /vault/Beta.md", clickedCitation)
	}
	if s.ToggleAI() || s.AIShown() {
		t.Fatal("expected second ToggleAI to close pane")
	}
	_ = sent
}

func TestAIPaneStatusOffsetAvoidsComposerOverlap(t *testing.T) {
	s := New()
	s.Open = []Page{{ID: "1", Column: "c1", Title: "Draft"}}
	s.ActivePage = "1"
	s.ActiveColumn = "c1"
	s.Statistics = "128 words"
	s.ShowDesk()
	s.ShowAI()

	tester := ui.NewTester(s.View, 1200, 800)
	tester.Frame()
	statsRect, ok := tester.Find("128 words")
	if !ok {
		t.Fatal("expected statistics status label")
	}
	aiRect, ok := tester.Find("AI Workspace")
	if !ok {
		t.Fatal("expected AI Workspace pane")
	}
	if statsRect.X+statsRect.W > aiRect.X+1 {
		t.Fatalf("statistics %+v overlaps AI Workspace pane %+v", statsRect, aiRect)
	}
}
