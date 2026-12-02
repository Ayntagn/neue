package ui

import (
	"math"
	"slices"

	mygoui "github.com/egoist/mygo/ui"
)

const (
	graphHitCellSize        = 32 // DIPs
	graphHitGridSide        = 128
	graphHitCoordinateLimit = 1 << 30 // Keep cell coordinates in the range of int.
)

// graphFlatFrame caches flat geometry and its hit grid. The grid includes
// offscreen centers whose hit margins can reach the viewport.
type graphFlatFrame struct {
	projection graphFlatProjection
	scale      float64
	dirty      bool
	reach      float32

	left, top     float64
	cellScale     float64
	columns, rows int
	heads, links  []int
}

func (v *graphCanvas) projectFlat(projection graphFlatProjection) {
	frame := &v.flatFrame
	n := len(v.flat)
	if !frame.dirty && frame.projection == projection && frame.scale == v.scale && len(v.projected) == n {
		return
	}
	frame.projection, frame.scale, frame.dirty = projection, v.scale, false
	v.projected = slices.Grow(v.projected[:0], n)[:n]
	flatRadius := max(7, 2.2*math.Sqrt(float64(n)))
	left, top := float32(math.Inf(1)), float32(math.Inf(1))
	right, bottom := float32(math.Inf(-1)), float32(math.Inf(-1))
	for i, point := range v.flat {
		if len(v.pins) != 0 {
			if pin, ok := v.pins[v.graph.Notes[i].Path]; ok {
				point = pin
			}
		}
		screen := projection.point(point)
		v.projected[i] = graphProjectedNote{point: screen, baseRadius: float32(v.nodeRadii[i] * v.scale / flatRadius)}
		left, right = min(left, screen.X), max(right, screen.X)
		top, bottom = min(top, screen.Y), max(bottom, screen.Y)
	}
	frame.index(v.projected, float64(left), float64(top), float64(right), float64(bottom))
}

func (frame *graphFlatFrame) index(projected []graphProjectedNote, left, top, right, bottom float64) {
	frame.heads = frame.heads[:0]
	if !(max(math.Abs(left), math.Abs(top), math.Abs(right), math.Abs(bottom)) < graphHitCoordinateLimit) {
		return
	}
	frame.left, frame.top = left, top
	// A far-off pin can make the graph arbitrarily large. Increase cell size
	// to bound dense storage, with one reusable link per note.
	frame.cellScale = min(1.0/graphHitCellSize, (graphHitGridSide-1)/max(right-left, bottom-top))
	frame.columns = frame.column(right) + 1
	frame.rows = frame.row(bottom) + 1
	count := frame.columns * frame.rows
	frame.heads = slices.Grow(frame.heads, count)[:count]
	clear(frame.heads)
	frame.links = slices.Grow(frame.links[:0], len(projected))[:len(projected)]
	for i, note := range projected {
		cell := frame.row(float64(note.point.Y))*frame.columns + frame.column(float64(note.point.X))
		frame.links[i] = frame.heads[cell]
		frame.heads[cell] = i + 1 // zero is the empty list
	}
}

func (frame *graphFlatFrame) column(x float64) int { return int((x - frame.left) * frame.cellScale) }
func (frame *graphFlatFrame) row(y float64) int    { return int((y - frame.top) * frame.cellScale) }

func (frame *graphFlatFrame) hit(projected []graphProjectedNote, at mygoui.Point) (int, bool) {
	if len(frame.heads) == 0 || len(frame.links) != len(projected) {
		return -1, false
	}
	// Allow for float32 distance rounding at cell boundaries. Candidates
	// still have to pass the exact presented radius test below.
	reach := float64(frame.reach) * (1 + (1.0 / (1 << 21)))
	x, y := float64(at.X), float64(at.Y)
	if !(max(math.Abs(x), math.Abs(y))+reach < graphHitCoordinateLimit) {
		return -1, false
	}
	left, right := max(0, frame.column(x-reach)), min(frame.columns-1, frame.column(x+reach))
	top, bottom := max(0, frame.row(y-reach)), min(frame.rows-1, frame.row(y+reach))
	if left > right || top > bottom {
		return -1, true
	}
	if (right-left+1)*(bottom-top+1) > max(8, len(projected)) {
		return -1, false
	}
	best, distance := -1, float32(math.Inf(1))
	for row := top; row <= bottom; row++ {
		offset := row * frame.columns
		for col := left; col <= right; col++ {
			for link := frame.heads[offset+col]; link != 0; link = frame.links[link-1] {
				i := link - 1
				point := projected[i]
				if point.radius == 0 {
					continue
				}
				dx, dy := at.X-point.point.X, at.Y-point.point.Y
				d := dx*dx + dy*dy
				reach := graphHitReach(point.radius)
				if d <= reach*reach && (d < distance || d == distance && i < best) {
					best, distance = i, d
				}
			}
		}
	}
	return best, true
}
