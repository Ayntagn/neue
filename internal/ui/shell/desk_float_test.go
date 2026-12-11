package shell

import (
	"testing"

	"github.com/caelyreth/incipit/locales"
)

func TestFloatHeaderTargetsTheHoveredColumn(t *testing.T) {
	for _, layout := range []string{"single", "split", "strip"} {
		t.Run(layout, func(t *testing.T) {
			s, tester := composeDesk(t)
			target := s.Open[0].Column
			var floated []string
			s.FloatColumnID = func(column string) { floated = append(floated, column) }
			if layout != "single" {
				s.Appearance.StripMode = layout == "strip"
				joining(s, tester, sheetPage("other", "Other"))
			}
			tester.Move(-20, -20)
			settle(tester)
			if _, ok := tester.Find(locales.CommandFloatPane()); ok {
				t.Fatal("float control should not occupy the resting header")
			}
			body, ok := tester.Find("Body of " + target)
			if !ok {
				t.Fatal("target pane missing")
			}
			tester.Move(body.X+body.W/2, body.Y+body.H/2)
			settle(tester)
			if err := tester.Click(locales.CommandFloatPane()); err != nil {
				t.Fatal(err)
			}
			if len(floated) != 1 || floated[0] != target {
				t.Fatalf("floated %v, want column %q", floated, target)
			}
		})
	}
}

func TestFloatInactiveTabContextMenuKeepsExactColumn(t *testing.T) {
	s, tester := composeDesk(t)
	s.Open = []Page{{ID: "same", Column: "original", Title: "Original view"}}
	s.ActivePage, s.ActiveColumn = "same", "original"
	settle(tester)
	leaf := s.DeskPaneTree().Leaf.ID
	if !s.StackPaneSheet(leaf, Page{ID: "same", Column: "second", Title: "Second view"}) {
		t.Fatal("could not stack second view")
	}
	var floated string
	s.FloatColumnID = func(column string) { floated = column }
	settle(tester)
	if err := tester.RightClick("Original view"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem(locales.CommandFloatPane()); err != nil {
		t.Fatal(err)
	}
	if floated != "original" || s.ActiveColumn != "second" {
		t.Fatalf("floated %q with %q active", floated, s.ActiveColumn)
	}
}

func TestDeskCommandPaletteFloatsItsOriginatingColumn(t *testing.T) {
	s, tester := composeDesk(t)
	first := s.ActiveColumn
	joining(s, tester, sheetPage("next", "Next"))
	var floated string
	s.FloatColumnID = func(column string) { floated = column }
	s.SearchCommands()
	inFront(s, first)
	settle(tester)
	tester.Type(" " + locales.CommandFloatPane())
	settle(tester)
	if err := tester.Click(locales.CommandFloatPane()); err != nil {
		t.Fatal(err)
	}
	if floated != "next" {
		t.Fatalf("palette floated %q instead of the column it was opened from", floated)
	}
}
