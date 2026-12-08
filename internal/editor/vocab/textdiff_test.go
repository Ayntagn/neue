package vocab

import (
	"testing"

	"github.com/caelyreth/incipit/internal/editor/doc"
)

func TestMinimalTextChangesKeepsInsertionsToTheirText(t *testing.T) {
	empty := doc.NewInterner().Empty()
	changes := MinimalTextChanges(
		[]doc.Item{doc.TextItem("你好English", empty)},
		[]doc.Item{doc.TextItem("你好 English", empty)},
	)
	if len(changes) != 1 || changes[0].From != len("你好") || changes[0].To != changes[0].From ||
		len(changes[0].Items) != 1 || changes[0].Items[0].Text != " " {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestMinimalTextChangesFindsSeparateHunks(t *testing.T) {
	empty := doc.NewInterner().Empty()
	changes := MinimalTextChanges(
		[]doc.Item{doc.TextItem("a,b...c", empty)},
		[]doc.Item{doc.TextItem("a, b…c", empty)},
	)
	if len(changes) != 2 {
		t.Fatalf("changes = %#v", changes)
	}
	if changes[0].From != 2 || changes[0].To != 2 || changes[0].Items[0].Text != " " {
		t.Fatalf("spacing change = %#v", changes[0])
	}
	if changes[1].From != 3 || changes[1].To != 6 || changes[1].Items[0].Text != "…" {
		t.Fatalf("ellipsis change = %#v", changes[1])
	}
}

func TestMinimalTextChangesRepresentsMarkChanges(t *testing.T) {
	in := doc.NewInterner()
	bold := in.Intern([]doc.Mark{{Kind: 2}})
	changes := MinimalTextChanges(
		[]doc.Item{doc.TextItem("ab", in.Empty())},
		[]doc.Item{doc.TextItem("a", in.Empty()), doc.TextItem("b", bold)},
	)
	if len(changes) != 1 || changes[0].From != 1 || changes[0].To != 2 ||
		len(changes[0].Items) != 1 || changes[0].Items[0].Marks != bold {
		t.Fatalf("changes = %#v", changes)
	}
}

func TestMapOffsetThroughChanges(t *testing.T) {
	empty := doc.NewInterner().Empty()

	// Insertion right at caret stays ahead of caret when keepBeforeAt is true.
	ins := []TextChange{{From: 1, To: 1, Items: []doc.Item{doc.TextItem(" ", empty)}}}
	if got := MapOffsetThroughChanges(1, ins, true); got != 1 {
		t.Fatalf("insertion at caret (keepBeforeAt=true) = %d, want 1", got)
	}
	if got := MapOffsetThroughChanges(1, ins, false); got != 2 {
		t.Fatalf("insertion at caret (keepBeforeAt=false) = %d, want 2", got)
	}
	if got := MapOffsetThroughChanges(3, ins, true); got != 4 {
		t.Fatalf("offset after insertion = %d, want 4", got)
	}

	// Replacement ending at caret advances caret past the replacement.
	rep := []TextChange{{From: 1, To: 2, Items: []doc.Item{doc.TextItem("，", empty)}}}
	if got := MapOffsetThroughChanges(2, rep, true); got != 4 {
		t.Fatalf("offset after replacement = %d, want 4", got)
	}

	// Separate delimiter replacements around caret (e.g. "你好 (测试)") keep caret before ')'.
	parens := []TextChange{
		{From: 7, To: 8, Items: []doc.Item{doc.TextItem("（", empty)}},
		{From: 14, To: 15, Items: []doc.Item{doc.TextItem("）", empty)}},
	}
	if got := MapOffsetThroughChanges(14, parens, true); got != 16 {
		t.Fatalf("offset between fullwidth parens = %d, want 16", got)
	}
}
