package page

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/egoist/mygo/ui"
)

func TestObjectGaps(t *testing.T) {
	schema := profile.Schema()
	p := profile.NewParagraph()
	table := profile.NewTable(1, 1)
	figure := profile.NewFigure(schema, profile.Picture{Width: 40, Height: 30}, "")
	divider := vocab.NewBlock(schema, profile.Divider, doc.Attrs{})
	math := vocab.NewBlock(schema, profile.Math, doc.Attrs{})
	var gap *doc.Node // An expected caret stop between blocks, not a block to paste.
	at := time.Unix(100, 0)
	caret := func(n *doc.Node, offset int) doc.Caret { return doc.CaretAt(doc.Pos{Node: n.ID(), Offset: offset}) }
	sameKind := func(a, b *doc.Node) bool { return a.Kind() == b.Kind() }

	check := func(name string, quoted bool, sequence ...*doc.Node) {
		t.Run(name, func(t *testing.T) {
			var blocks []*doc.Node
			for _, n := range sequence {
				if n != gap {
					blocks = append(blocks, n)
				}
			}
			nodes := blocks
			if quoted {
				nodes = []*doc.Node{p, doc.NewNode(profile.Quote, doc.Attrs{}, doc.BlockSlot(blocks...)), p}
			}
			open := func(t *testing.T) (*Element, *doc.Node) {
				t.Helper()
				el := newElement(t)
				t.Cleanup(el.Editor.Close)
				el.Editor.Do(vocab.Paste{Slice: vocab.Slice{Nodes: nodes}}, at)
				el.relayout()
				parent := el.Editor.Engine.Snapshot().Root()
				if !slices.EqualFunc(parent.Slot(0).Children(), nodes, sameKind) {
					t.Fatal("paste changed the page's block kinds or order")
				}
				if quoted {
					parent = parent.Slot(0).Child(1)
					if !slices.EqualFunc(parent.Slot(0).Children(), blocks, sameKind) {
						t.Fatal("paste changed the quote's block kinds or order")
					}
				}
				return el, parent
			}

			el, parent := open(t)
			ed := el.Editor
			root := ed.Engine.Snapshot().Root()
			var path []doc.Caret
			if quoted {
				path = append(path, caret(root.Slot(0).Child(0), 0))
			}
			offset := 0
			for _, n := range sequence {
				if n == gap {
					path = append(path, caret(parent, offset))
					continue
				}
				child := parent.Slot(0).Child(offset)
				offset++
				switch child.Kind() {
				case profile.Divider:
					continue // A divider has no text of its own.
				case profile.Table:
					child = child.Slot(0).Child(0).Slot(0).Child(0) // The only cell.
				}
				path = append(path, caret(child, 0))
			}
			if quoted {
				path = append(path, caret(root.Slot(0).Child(2), 0))
			}

			ed.Do(vocab.Place{Stop: path[0]}, at)
			el.relayout()
			press := func(key ui.Key, want doc.Caret) {
				t.Helper()
				from := ed.Selection().Head
				el.handle(ui.InputEvent{Kind: ui.InputKeyDown, Key: key, Time: at}, ui.Services{})
				el.relayout()
				if got := ed.Selection(); got != doc.Collapsed(want) {
					t.Fatalf("%v from %v: selection %+v, want caret %v", key, from, got, want)
				}
			}
			if got := ed.Selection(); got != doc.Collapsed(path[0]) {
				t.Fatalf("starting selection %+v, want caret %v", got, path[0])
			}
			for _, stop := range path[1:] {
				press(ui.KeyDown, stop)
			}
			press(ui.KeyDown, path[len(path)-1])
			for i := len(path) - 2; i >= 0; i-- {
				press(ui.KeyUp, path[i])
			}
			press(ui.KeyUp, path[0])
			if !reflect.DeepEqual(ed.Engine.Snapshot().Root(), root) {
				t.Fatal("moving the caret changed the document")
			}

			for _, stop := range path {
				if stop.Pos.Node != parent.ID() {
					continue
				}
				i := stop.Pos.Offset
				t.Run(fmt.Sprintf("type-at-%d", i), func(t *testing.T) {
					el, parent := open(t)
					el.Editor.Do(vocab.Place{Stop: caret(parent, i)}, at)
					typeText(el, "x")
					after, ok := el.Editor.Engine.Snapshot().Node(parent.ID())
					if !ok {
						t.Fatal("typing removed the gap's parent")
					}
					old, got := parent.Slot(0).Children(), after.Slot(0).Children()
					if len(got) != len(old)+1 || !reflect.DeepEqual(got[:i], old[:i]) || !reflect.DeepEqual(got[i+1:], old[i:]) {
						t.Fatal("typing at the gap did not insert exactly one block between the original siblings")
					}
					inserted := got[i]
					if inserted.Kind() != profile.Paragraph || inserted.Text() != "x" || el.Editor.Selection() != doc.Collapsed(caret(inserted, 1)) {
						t.Fatalf("inserted %s %q, selection %+v; want a paragraph with the caret after x", schema.KindName(inserted.Kind()), inserted.Text(), el.Editor.Selection())
					}
				})
			}
		})
	}

	objects := []*doc.Node{table, figure, math, divider}
	for _, a := range objects {
		name := schema.KindName(a.Kind())
		check("first/"+name, false, gap, a, p)
		check("last/"+name, false, p, a, gap)
		check("only/"+name, false, gap, a, gap)
		check("between-paragraphs/"+name, false, p, a, p)
		check("inside-quote/"+name, true, gap, a, gap)
		for _, b := range objects {
			check("adjacent/"+name+"-"+schema.KindName(b.Kind()), false, p, a, gap, b, p)
		}
	}
	check("consecutive-dividers", false, p, table, gap, divider, gap, divider, p)
	check("empty-paragraph-separates-objects", false, gap, table, p, figure, gap)
}
