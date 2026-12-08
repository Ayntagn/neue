package components

import (
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// A bar's groups hold while what they are offered for keeps changing, as
// a selection being dragged: a new set is taken once it has stood, each
// group shown taking its tools' states as they are meanwhile.
func TestToolGroupsSettleBeforeTheyChange(t *testing.T) {
	marks := ToolGroup{Key: "marks", Tools: []Tool{{ID: "strong"}}}
	kind := ToolGroup{Key: "kind", Tools: []Tool{{ID: "paragraph"}}}
	on := ToolGroup{Key: "marks", Tools: []Tool{{ID: "strong", On: true}}}
	var s ToolSettle
	at := time.Unix(100, 0)
	keys := func(groups []ToolGroup) []string {
		var out []string
		for _, g := range groups {
			out = append(out, g.Key)
		}
		return out
	}

	s.settled([]ToolGroup{kind, marks}, at)
	got, wait := s.settled([]ToolGroup{on}, at.Add(50*time.Millisecond))
	if len(got) != 2 || wait <= 0 || !got[1].Tools[0].On {
		t.Fatalf("A new set at once shows %v (wait %v), want both held, the marks as they are now.", keys(got), wait)
	}
	s.settled([]ToolGroup{kind, marks}, at.Add(100*time.Millisecond))
	got, _ = s.settled([]ToolGroup{on}, at.Add(250*time.Millisecond))
	if len(got) != 2 {
		t.Fatalf("A set that changed back and forth was taken before it stood: %v.", keys(got))
	}
	got, wait = s.settled([]ToolGroup{on}, at.Add(500*time.Millisecond))
	if len(got) != 1 || wait != 0 {
		t.Fatalf("A set that stood is not taken: %v.", keys(got))
	}
}

func TestPopoverTransitionFlipsWithAttachment(t *testing.T) {
	tr := PopoverTransition(theme.DefaultUIFontSize)
	if tr.Enter == nil || tr.Exit == nil {
		t.Fatal("PopoverTransition missing Enter or Exit")
	}
	if tr.Enter.Y >= 0 || tr.Exit.Y >= 0 || !tr.Enter.Flip || !tr.Exit.Flip {
		t.Fatalf("PopoverTransition = enter %+v exit %+v, want negative Y with Flip enabled", tr.Enter, tr.Exit)
	}

	semantic := theme.DefaultSettings().Semantic()
	open := ""
	var settle ToolSettle
	groups := []ToolGroup{{
		Key:   "kind",
		Label: "Block",
		Shape: ToolChoice,
		Tools: []Tool{
			{ID: "paragraph", Label: "Paragraph", Enabled: true, On: true},
			{ID: "heading", Label: "Heading 1", Enabled: true},
		},
	}}
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).Fill().Justify(ui.End).Padding(12).Children(func() {
			ToolBar{
				Key:     "dock",
				Label:   "Dock",
				Groups:  groups,
				Room:    400,
				Animate: true,
				Side:    HintAbove,
				Open:    &open,
				Settle:  &settle,
			}.View(c, semantic)
		})
	}, 440, 260)
	tt.Frame()

	trigger, ok := tt.Find("Paragraph")
	if !ok {
		t.Fatalf("trigger not found in %v", tt.Texts())
	}
	if err := tt.Click("Paragraph"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	item, ok := tt.Find("Heading 1")
	if !ok {
		t.Fatalf("popover item not found after opening: %v", tt.Texts())
	}
	if item.Y+item.H > trigger.Y {
		t.Fatalf("bottom-docked choice popover item %v did not flip above trigger %v", item, trigger)
	}
}
