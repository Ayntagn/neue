package notation

import (
	"slices"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/editor/policies/core"
	"github.com/caelyreth/incipit/internal/editor/policies/lists"
	"github.com/caelyreth/incipit/internal/editor/policies/markdown"
	"github.com/caelyreth/incipit/internal/editor/policies/navigation"
	"github.com/caelyreth/incipit/internal/editor/policies/pairs"
	"github.com/caelyreth/incipit/internal/editor/policy"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

type page struct {
	t   *testing.T
	e   *engine.Engine
	now time.Time
}

func open(t *testing.T) *page { return openWith(t, nil) }

func openWith(t *testing.T, values policy.Values) *page {
	t.Helper()
	prog, err := policy.Compile(policy.Manifest{Profile: profile.Profile,
		Enabled: []*policy.Policy{core.Policy, Policy, pairs.Policy, markdown.Policy, lists.Policy, navigation.Policy},
		Strict:  true,
	}, values)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := profile.EmptyPage(1, 5, doc.NewInterner())
	if err != nil {
		t.Fatal(err)
	}
	e := engine.New(snap, prog, engine.Options{Trace: true})
	e.OpenView(1)
	return &page{t: t, e: e, now: time.Unix(10, 0)}
}

func (p *page) do(in vocab.Intent) {
	p.t.Helper()
	p.now = p.now.Add(time.Second)
	if _, err := p.e.Do(1, vocab.Input{Intent: in, At: p.now}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *page) typeText(s string) {
	p.t.Helper()
	for _, r := range s {
		p.do(vocab.Type{Text: string(r)})
	}
}

func (p *page) item() *doc.Node {
	p.t.Helper()
	return p.e.Snapshot().Root().Slot(0).Child(0).Slot(0).Child(0)
}

func (p *page) marker() string {
	p.t.Helper()
	item := p.item()
	pres := p.e.Present(1, []doc.ID{item.ID()})[0]
	var out string
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind == present.GhostItem {
			out += string(it.Spelling)
		}
	}
	return out
}

func TestTypedGlyphsToggleATaskBox(t *testing.T) {
	p := open(t)
	p.typeText("- [ ] ")
	if got := p.marker(); got != "- [ ] " {
		t.Fatalf("marker spells %q, want an open task", got)
	}
	p.do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward})
	p.typeText("x")
	if got := profile.TaskOf(p.item()); got != profile.TaskDone {
		t.Fatalf("typing x made task %v, want done", got)
	}
	if text := p.item().Slot(0).Content().Text(); text != "" {
		t.Fatalf("typing x left %q in the item", text)
	}
	if got := p.marker(); got != "- [x] " {
		t.Fatalf("marker spells %q, want a done task", got)
	}
	p.typeText(" ")
	if got := profile.TaskOf(p.item()); got != profile.TaskOpen {
		t.Fatalf("typing space made task %v, want open", got)
	}
}

func TestTaskCommandTogglesTheItemAtTheCaret(t *testing.T) {
	p := open(t)
	p.typeText("- [ ] ")
	if _, ok := p.e.Program().Command("lists.toggleTask"); !ok {
		t.Fatal("the program has no core.toggleTask command")
	}
	p.do(vocab.Command{ID: "lists.toggleTask"})
	if got := profile.TaskOf(p.item()); got != profile.TaskDone {
		t.Fatalf("the command made task %v, want done", got)
	}
	p.do(vocab.Command{ID: "lists.toggleTask"})
	if got := profile.TaskOf(p.item()); got != profile.TaskOpen {
		t.Fatalf("the second command made task %v, want open", got)
	}
}

// A click on a task's marker toggles its box and leaves the caret where
// it was; a click on a plain item's marker places the caret.
func TestAClickOnATaskBoxTogglesIt(t *testing.T) {
	p := open(t)
	p.typeText("- [ ] ")
	p.do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Backward})
	view, _ := p.e.View(1)
	box := view.Selection.Head
	p.do(vocab.Move{Unit: vocab.ByGrapheme, Dir: vocab.Forward})
	p.typeText("milk")
	view, _ = p.e.View(1)
	was := view.Selection
	p.do(vocab.Place{Stop: box, Clicks: 1})
	if got := profile.TaskOf(p.item()); got != profile.TaskDone {
		t.Fatalf("a click on the box made task %v, want done", got)
	}
	if view, _ = p.e.View(1); view.Selection != was {
		t.Fatalf("the caret moved to %+v, want it kept at %+v", view.Selection, was)
	}
	if text := p.item().Slot(0).Content().Text(); text != "milk" {
		t.Fatalf("the click left %q in the item", text)
	}
	p.do(vocab.Place{Stop: box, Clicks: 1})
	if got := profile.TaskOf(p.item()); got != profile.TaskOpen {
		t.Fatalf("a second click made task %v, want open", got)
	}
	p.do(vocab.Place{Stop: box, Clicks: 1, Extend: true})
	if got := profile.TaskOf(p.item()); got != profile.TaskOpen {
		t.Fatalf("a shift-click should select, not toggle: %v", got)
	}
}

func (p *page) ghostsOf(id doc.ID) (visible []string, groups [][]vocab.Group, hiddenCount int) {
	p.t.Helper()
	pres := p.e.Present(1, []doc.ID{id})[0]
	for _, it := range pres.Surfaces[0].Flow.Items {
		if it.Kind == present.GhostItem {
			if it.Spelling == "" {
				hiddenCount++
				continue
			}
			visible = append(visible, string(it.Spelling))
			groups = append(groups, it.Groups)
		}
	}
	return visible, groups, hiddenCount
}

func TestHiddenNotationShowsTypographicNestedBulletsAndHidesMarks(t *testing.T) {
	p := openWith(t, policy.Values{ID + ".reveal": RevealHidden})
	// Depth 1 item with inline emphasis and strong.
	p.typeText("- top *em* **strong**")
	p.do(vocab.Break{})
	// Depth 2 item.
	p.do(profile.Nest{Dir: vocab.Forward})
	p.typeText("second")
	p.do(vocab.Break{})
	// Depth 3 item.
	p.do(profile.Nest{Dir: vocab.Forward})
	p.typeText("third")
	p.do(vocab.Break{})
	// Depth 4 item.
	p.do(profile.Nest{Dir: vocab.Forward})
	p.typeText("fourth")

	rootList := p.e.Snapshot().Root().Slot(0).Child(0)
	item1 := rootList.Slot(0).Child(0)
	item2 := item1.Slot(1).Child(0).Slot(0).Child(0)
	item3 := item2.Slot(1).Child(0).Slot(0).Child(0)
	item4 := item3.Slot(1).Child(0).Slot(0).Child(0)

	cases := []struct {
		name       string
		id         doc.ID
		want       string
		wantHidden int
	}{
		{"depth 1", item1.ID(), "• ", 4},
		{"depth 2", item2.ID(), "◦ ", 0},
		{"depth 3", item3.ID(), "– ", 0},
		{"depth 4", item4.ID(), "– ", 0},
	}
	for _, tc := range cases {
		spellings, groups, hidden := p.ghostsOf(tc.id)
		if len(spellings) != 1 || spellings[0] != tc.want {
			t.Errorf("%s: visible ghosts = %q, want [%q]", tc.name, spellings, tc.want)
			continue
		}
		if hidden != tc.wantHidden {
			t.Errorf("%s: hidden mark ghosts = %d, want %d", tc.name, hidden, tc.wantHidden)
		}
		if !slices.Contains(groups[0], profile.GroupListMarker) {
			t.Errorf("%s: groups = %v, want GroupListMarker", tc.name, groups[0])
		}
	}

	// Under RevealShown, raw "- " markers stay untouched at every depth.
	shown := openWith(t, policy.Values{ID + ".reveal": RevealShown})
	shown.typeText("- top")
	shown.do(vocab.Break{})
	shown.do(profile.Nest{Dir: vocab.Forward})
	shown.typeText("second")
	sList := shown.e.Snapshot().Root().Slot(0).Child(0)
	sItem1 := sList.Slot(0).Child(0)
	sItem2 := sItem1.Slot(1).Child(0).Slot(0).Child(0)
	for _, id := range []doc.ID{sItem1.ID(), sItem2.ID()} {
		spellings, _, _ := shown.ghostsOf(id)
		if len(spellings) != 1 || spellings[0] != "- " {
			t.Errorf("RevealShown item %v: ghosts = %q, want [\"- \"]", id, spellings)
		}
	}
}

func TestHiddenNotationShowsComputedOrderedNumbers(t *testing.T) {
	p := openWith(t, policy.Values{ID + ".reveal": RevealHidden})
	p.typeText("1. first *em*")
	p.do(vocab.Break{})
	p.typeText("second **bold**")

	list := p.e.Snapshot().Root().Slot(0).Child(0)
	item1 := list.Slot(0).Child(0)
	item2 := list.Slot(0).Child(1)

	for i, tc := range []struct {
		id         doc.ID
		want       string
		wantHidden int
	}{
		{item1.ID(), "1. ", 2},
		{item2.ID(), "2. ", 2},
	} {
		spellings, groups, hidden := p.ghostsOf(tc.id)
		if len(spellings) != 1 || spellings[0] != tc.want {
			t.Errorf("item %d: visible ghosts = %q, want [%q]", i+1, spellings, tc.want)
			continue
		}
		if hidden != tc.wantHidden {
			t.Errorf("item %d: hidden mark ghosts = %d, want %d", i+1, hidden, tc.wantHidden)
		}
		if !slices.Contains(groups[0], profile.GroupListMarker) {
			t.Errorf("item %d: groups = %v, want GroupListMarker", i+1, groups[0])
		}
	}

	// Custom start number (FieldListStart = 9 -> "9. ", "10. ").
	p2 := openWith(t, policy.Values{ID + ".reveal": RevealHidden})
	p2.typeText("9. nine")
	p2.do(vocab.Break{})
	p2.typeText("ten")
	list2 := p2.e.Snapshot().Root().Slot(0).Child(0)
	for i, want := range []string{"9. ", "10. "} {
		id := list2.Slot(0).Child(i).ID()
		spellings, groups, _ := p2.ghostsOf(id)
		if len(spellings) != 1 || spellings[0] != want {
			t.Errorf("custom-start item %d: ghosts = %q, want [%q]", i, spellings, want)
			continue
		}
		if !slices.Contains(groups[0], profile.GroupListMarker) {
			t.Errorf("custom-start item %d: groups = %v, want GroupListMarker", i, groups[0])
		}
	}
}
