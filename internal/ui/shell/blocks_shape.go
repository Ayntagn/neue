package shell

import (
	"fmt"
	"math"
	"strings"

	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// A block is a group as the field shows it: its head, then what it holds
// in full, row by row, as the sheet list showed it, one column wide and no
// taller than its half of the field holds, the rest counted. A block is as
// tall as what it holds, laid out once and moved as a whole
// (stageFrame), its layer kept.

// shape is how a block stands: its rows, column by column, its size, and
// how many of its sheets it leaves out.
type shape struct {
	size stageSize
	cols [][]row
	more int
}

// row is one row of a card: a group inside it, a sheet, a command, a
// settings section, a note's line, the area that makes a sheet there, or
// what it leaves out.
type row struct {
	group   *GroupItem
	entry   *entry
	command *Command
	setting *SettingsSection
	line    *noteLine
	create  bool
	h       float32
}

// blockMetrics are the measures blocks are laid out to, at the type's
// size, for a field w by h.
type blockMetrics struct {
	scale, k       float32
	col, pad, head float32
	// headGap is the room between a card's head and its first row, and
	// rowGap between rows: no two things that light under the pointer
	// touch (field-and-desk.md §4.7.2).
	headGap float32
	// tall is how tall a block's rows may stand in its half of the field.
	rowGap, tall      float32
	groupRow, control float32
	horizon           stageHorizon
}

// measureStep is the step, at the reference type size, the field's
// measures are taken in from the window's.
const measureStep = 8

// fieldGap is the room between columns in the field and between the field
// and the desk lane, at the reference type size.
const fieldGap = 14

// fieldMetrics are the normal field's column measures, fixed for the
// window's size and type scale regardless of what query is shown.
func (s *State) fieldMetrics(w, h float32) blockMetrics {
	return s.columnMetrics(w, h, 260, 340)
}

func (s *State) blockMetrics(w, h float32) blockMetrics {
	// Live settings cards are wider, for a setting's words and its control
	// to stand side by side; category cards share the library's measure.
	if s.settingsLive() {
		return s.columnMetrics(w, h, 400, 560)
	}
	return s.fieldMetrics(w, h)
}

func (s *State) columnMetrics(w, h, least, most float32) blockMetrics {
	scale := s.Settings.UIFontSize
	k := scale / theme.DefaultUIFontSize
	pad, gap := 6*k, fieldGap*k
	cols, col := stageColumns(w-48*k, least*k, most*k, gap)
	// What the window gives is taken in steps, so that resizing it lays
	// the cards out again a step at a time and between steps only moves
	// them, as they were drawn.
	step := measureStep * k
	if col < most*k {
		col = max(step, float32(math.Floor(float64(col/step)))*step)
	}
	band := 40*k + 2*gap
	// What a card takes past its rows: its head, the room under it, and
	// its padding.
	head, headGap := 36*k, 6*k
	frame := head + headGap + 2*pad
	return blockMetrics{
		scale: scale, k: k,
		col: col - 2*pad, pad: pad, head: head, headGap: headGap, rowGap: 4 * k,
		// A block is no taller than its half of the field holds, alone in
		// its row or not: one that stood as tall as the window took the
		// pill up to the window's top.
		tall:     max(160*k, float32(math.Floor(float64((h/2-band/2-gap-frame)/step)))*step),
		groupRow: 2*theme.Space06.DIPs(scale) + theme.TextSmall.LineHeight(scale),
		control:  theme.DefaultControls.Scaled(scale).Height,
		horizon:  stageHorizon{Cols: cols, Col: col, Gap: gap, Above: band / 2, Below: band / 2},
	}
}

// shapes are the cards' shapes, in their order, each worked out again only
// when what they hold or the measures change: a card found again by
// another query, as the list is sorted another way, keeps its shape. Past
// a few queries' worth, the shapes no query shows any more are let go.
func (s *State) shapes(c *ui.Context, f found, m blockMetrics) []shape {
	key := shapesKey{rev: f.rev, held: f.held, measures: s.field.measures, open: f.open, m: m}
	if s.field.shapesKey != key || len(s.field.shapes) > 4*len(f.cards)+256 {
		s.field.shapes, s.field.shapesKey = map[shapeID]shape{}, key
	}
	out := make([]shape, len(f.cards))
	for i, cd := range f.cards {
		id := shapeID{listed: f.listed, id: cd.id, look: cd.look}
		sh, ok := s.field.shapes[id]
		if !ok {
			sh = cd.kind.shape(s, c, m)
			s.field.shapes[id] = sh
		}
		out[i] = sh
	}
	return out
}

// shapesKey is what all the cards' shapes are laid out against: the
// library as it stood, the sheets open, the tray, and the measures.
type shapesKey struct {
	rev, held, measures uint64
	open                string
	m                   blockMetrics
}

// shapeID names a card's shape: the view it is shaped for, as a group's
// card in the field is its divider in the list, each view keeping its own
// so turning between them shapes nothing again; its id, and its look.
type shapeID struct {
	listed   bool
	id, look string
}

// shapeKey is what a block is shaped from: what kind of block it is, its
// group, and the rows it shows, each sheet's by where its text matches,
// if it does, and the group it says it is in; the sheets themselves
// change only with the library. The rows a shape keeps are the block's
// that shaped it, the same as the block's that finds it again.
func (b block) shapeKey() string {
	var k strings.Builder
	fmt.Fprintf(&k, "%t%t%t%t%t%q", b.single, b.create, b.folderHit, b.divider, b.trashed, b.section)
	if b.group != nil {
		k.WriteString(b.group.ID)
	}
	if len(b.path) > 0 {
		k.WriteString("|p")
		k.WriteString(strings.Join(b.path, "/"))
	}
	for _, g := range b.groups {
		k.WriteString("|g")
		k.WriteString(g.ID)
	}
	for _, e := range b.entries {
		k.WriteString("|s")
		k.WriteString(e.sheet.ID)
		k.WriteByte(':')
		k.WriteString(e.in)
		k.WriteByte(':')
		k.WriteString(e.line)
	}
	return k.String()
}

func (b block) shape(s *State, c *ui.Context, m blockMetrics) shape {
	switch {
	case b.single:
		h := entryHeight(c, b.entries[0], m, 4)
		return shape{size: stageSize{W: m.col + 2*m.pad, H: h + 2*m.pad}, cols: [][]row{{{entry: &b.entries[0], h: h}}}}
	case b.create:
		return shape{size: stageSize{W: m.col + 2*m.pad, H: m.control + 2*m.pad}, cols: [][]row{{{create: true, h: m.control}}}}
	case b.folderHit:
		// Compact 56 DIP-class interactive folder search card (Opus 5.5 §5).
		return shape{size: stageSize{W: m.col + 2*m.pad, H: 44*m.k + 2*m.pad}}
	case b.divider || b.section != "":
		// Across the list, as wide as its columns.
		z := m.horizon
		return shape{size: stageSize{W: float32(z.Cols)*z.Col + float32(z.Cols-1)*z.Gap, H: m.head}}
	}
	rows := make([]row, 0, len(b.groups)+len(b.entries)+1)
	pinnedFirst(b.groups, b.entries, func(i int) {
		rows = append(rows, row{group: &b.groups[i], h: m.groupRow})
	}, func(i int) {
		rows = append(rows, row{entry: &b.entries[i], h: entryHeight(c, b.entries[i], m, 2)})
	})
	// Where sheets can be made, the area that makes one ends the block.
	if g := b.group; g != nil && !b.trashed && !g.Smart() {
		rows = append(rows, row{create: true, h: m.control})
	}
	return stack(rows, m)
}

func (b block) rows() []string {
	if b.folderHit && b.group != nil {
		return []string{"folder:" + b.group.ID}
	}
	ids := make([]string, 0, len(b.groups)+len(b.entries)+1)
	// A group's card is its head's row first, as the keys go.
	if b.group != nil && !b.single && !b.create {
		ids = append(ids, "group:"+b.group.ID)
	}
	pinnedFirst(b.groups, b.entries, func(i int) {
		ids = append(ids, "group:"+b.groups[i].ID)
	}, func(i int) {
		ids = append(ids, "sheet:"+b.entries[i].sheet.ID)
	})
	return ids
}

func (b block) ground() bool { return !b.create && !b.divider && b.section == "" }

// A block is drawn anew while its group's or sheet's name is being written.
func (b block) drawsLive(s *State) bool {
	if b.group != nil && s.field.renaming == b.group.ID && !b.create {
		return true
	}
	if s.field.renamingSheet != "" {
		for _, e := range b.entries {
			if e.sheet.ID == s.field.renamingSheet {
				return true
			}
		}
	}
	return false
}

// The parts of a sheet's row, as the sheet list set them.
func rowPad(scale float32) float32 { return theme.Space08.DIPs(scale) }
func rowGap(scale float32) float32 { return theme.Space02.DIPs(scale) }

// tagsHeight is the height of a row's line of tags.
func tagsHeight(scale float32) float32 {
	return theme.TextXSmall.LineHeight(scale) + 3*theme.Space04.DIPs(scale)
}

// entryHeight is how tall a sheet's row stands: its title and time, its
// opening, or where it matches, in up to lines lines beside its picture,
// its tags, and its words.
func entryHeight(c *ui.Context, e entry, m blockMetrics, lines int) float32 {
	pad, gap := rowPad(m.scale), rowGap(m.scale)
	xs := theme.TextXSmall.LineHeight(m.scale)
	h := 2*pad + theme.TextSmall.LineHeight(m.scale) + gap + xs
	width, thumb := m.col-2*pad, float32(0)
	if e.sheet.Picture != "" {
		thumb = thumbSide(m, lines)
		width -= thumb + pad
	}
	body := float32(0)
	if text := entryBody(e); text != "" {
		body = float32(bodyLines(c, text, width, m.scale, lines)) * xs
	}
	if body = max(body, thumb); body > 0 {
		h += gap + body
	}
	if len(e.sheet.Tags) > 0 {
		h += gap + tagsHeight(m.scale)
	}
	return h
}

func entryBody(e entry) string {
	if e.line != "" {
		return e.line
	}
	return e.sheet.Excerpt
}

// thumbSide is how wide and tall a card's picture stands beside its
// opening: two of its lines in a group's card, three in a card of its own.
func thumbSide(m blockMetrics, lines int) float32 {
	return float32(min(lines, 3)) * theme.TextXSmall.LineHeight(m.scale)
}

// bodyLines is how many lines, up to most, body takes width wide.
func bodyLines(c *ui.Context, body string, width, scale float32, most int) int {
	span := ui.Span{Text: body, Font: theme.UIFontFamily, Size: theme.TextXSmall.Size(scale)}
	_, one := c.MeasureText(0, ui.Span{Text: "Ag", Font: span.Font, Size: span.Size})
	_, h := c.MeasureText(width, span)
	return max(1, min(most, int(h/one+0.5)))
}
