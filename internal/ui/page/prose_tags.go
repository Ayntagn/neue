package page

import (
	"strings"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/egoist/mygo/ui"
)

type tagHit struct {
	unit    doc.ID
	surface int
	rg      ui.TextInputRange
	key     string
	raw     string
}

type surfaceTagSpan struct {
	rg  ui.TextInputRange
	key string
	raw string
}

type linePiece struct {
	lineStart int
	lineEnd   int
	u0        int
}

func sameTagHit(a, b *tagHit) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.unit == b.unit && a.surface == b.surface && a.rg == b.rg && a.key == b.key
}

func (el *Element) setHoverTag(hit *tagHit) bool {
	if sameTagHit(el.hoverTag, hit) {
		el.hoverTag = hit
		return false
	}
	el.hoverTag = hit
	return true
}

// shouldFollowInlineTag reports whether a hover/click with mods activates an
// inline #tag: primary modifier (⌘/Ctrl/Super) in normal editor mode, or plain
// / Option click (excluding Shift selection-extend) in ReadOnlyReader mode.
// Returns false when no OnTagClick handler is installed (e.g. Lite Reader).
func (el *Element) shouldFollowInlineTag(mods ui.Modifiers) bool {
	if el.OnTagClick == nil {
		return false
	}
	if isPrimaryMod(mods) {
		return true
	}
	if !el.ReadOnlyReader {
		return false
	}
	if mods&ui.Shift != 0 {
		return false
	}
	return true
}

func isTagScannableSurface(snap *doc.Snapshot, u *unitLayout, s *surfaceLayout) bool {
	if u == nil || s == nil || u.sketch || !s.shown || s.layout == nil || s.card {
		return false
	}
	if u.pres.Group == profile.GroupCode {
		return false
	}
	if n := u.pres.Node; n != nil {
		switch n.Kind() {
		case profile.Code, profile.KindFrontmatter, profile.KindRawBlock:
			return false
		}
	}
	if snap != nil {
		if n, ok := snap.Node(s.slot.Node); ok {
			if spec, ok := profile.Schema().Kind(n.Kind()); ok {
				if s.slot.Slot >= len(spec.Slots) {
					return false
				}
				slotSpec := spec.Slots[s.slot.Slot]
				if slotSpec.Literal || slotSpec.Marks == nil {
					return false
				}
			}
		}
	}
	return true
}

func lineSpanToUTF16(line string, pieces []linePiece, start, end int) (int, int, bool) {
	u0, u1 := -1, -1
	for _, pc := range pieces {
		if u0 < 0 && start >= pc.lineStart && start < pc.lineEnd {
			u0 = pc.u0 + utf16Len(line[pc.lineStart:start])
		}
		if end > pc.lineStart && end <= pc.lineEnd {
			u1 = pc.u0 + utf16Len(line[pc.lineStart:end])
			break
		}
	}
	if u0 < 0 || u1 <= u0 {
		return 0, 0, false
	}
	return u0, u1, true
}

// surfaceTagSpans scans prose segments of s with tags.ScanLine, masking inline
// code, links, wikilinks, and inline objects, and maps each valid inline tag
// span to its UTF-16 range in s.layout.
func surfaceTagSpans(snap *doc.Snapshot, u *unitLayout, s *surfaceLayout) []surfaceTagSpan {
	if !isTagScannableSurface(snap, u, s) || !strings.ContainsRune(s.text, '#') {
		return nil
	}
	var out []surfaceTagSpan
	var lineBuf strings.Builder
	var pieces []linePiece

	flushLine := func() {
		if lineBuf.Len() == 0 {
			pieces = pieces[:0]
			return
		}
		line := lineBuf.String()
		for _, sp := range tags.ScanLine(line) {
			u0, u1, ok := lineSpanToUTF16(line, pieces, sp.Start, sp.End)
			if !ok || u1 <= u0 {
				continue
			}
			out = append(out, surfaceTagSpan{
				rg:  ui.TextInputRange{Start: u0, End: u1},
				key: sp.Key,
				raw: sp.Raw,
			})
		}
		lineBuf.Reset()
		pieces = pieces[:0]
	}

	for _, sg := range s.segs {
		switch sg.kind {
		case segGhost, segComposition, segSuggestion:
			continue
		case segBreak:
			flushLine()
		case segBox:
			lineBuf.WriteByte(0)
		case segText:
			if sg.u0 >= sg.u1 || sg.text == "" {
				continue
			}
			masked := hasGroup(sg.groups, profile.GroupCodeMark) ||
				hasGroup(sg.groups, present.GroupLink) ||
				hasGroup(sg.groups, present.GroupWikilink)
			if !masked && snap != nil {
				if _, isLink := linkMarkAt(snap, s.slot, sg.from); isLink {
					masked = true
				}
			}
			if masked {
				for i := 0; i < len(sg.text); i++ {
					if sg.text[i] == '\n' {
						flushLine()
					} else {
						lineBuf.WriteByte(0)
					}
				}
				continue
			}
			rest := sg.text
			curU := sg.u0
			for {
				nl := strings.IndexByte(rest, '\n')
				var chunk string
				if nl < 0 {
					chunk = rest
				} else {
					chunk = rest[:nl]
				}
				if chunk != "" {
					start := lineBuf.Len()
					lineBuf.WriteString(chunk)
					pieces = append(pieces, linePiece{
						lineStart: start,
						lineEnd:   lineBuf.Len(),
						u0:        curU,
					})
					curU += utf16Len(chunk)
				}
				if nl < 0 {
					break
				}
				flushLine()
				curU++
				rest = rest[nl+1:]
			}
		}
	}
	flushLine()
	return out
}

// tagAt hit-tests page point (x, y) against inline #tag spans in prose.
func (el *Element) tagAt(x, y float32) (*tagHit, bool) {
	if el == nil || el.Editor == nil || el.Editor.layout == nil {
		return nil, false
	}
	pl := el.Editor.layout
	var snap *doc.Snapshot
	if el.Editor.Engine != nil {
		snap = el.Editor.Engine.Snapshot()
	}
	u, _ := pl.unitAt(x, y)
	if u == nil || u.sketch || len(u.surfaces) == 0 {
		return nil, false
	}
	for _, s := range u.surfaces {
		if !isTagScannableSurface(snap, u, s) || !strings.ContainsRune(s.text, '#') {
			continue
		}
		ox, oy := u.origin(s)
		if x < ox || x >= ox+s.w || y < oy || y >= oy+s.h {
			continue
		}
		lx, ly := x-ox, y-oy
		for _, sp := range surfaceTagSpans(snap, u, s) {
			hit := false
			for _, r := range s.layout.SelectionRects(sp.rg) {
				box := glyphBox(s, r)
				box.H += 4
				if contains(box, lx, ly) {
					hit = true
					break
				}
			}
			if !hit {
				continue
			}
			return &tagHit{
				unit:    u.pres.Unit,
				surface: s.index,
				rg:      sp.rg,
				key:     sp.key,
				raw:     sp.raw,
			}, true
		}
	}
	return nil, false
}

// paintHoverTag paints a subtle hover wash and crisp 1px underline beneath an
// hovered inline #tag when it is clickable (⌘-hover in editor, plain hover in
// ReadOnlyReader).
func (el *Element) paintHoverTag(p *ui.Painter, pl *pageLayout, ox, oy float32) {
	if !el.pointerIn || el.hoverTag == nil || pl == nil || el.OnTagClick == nil || !el.shouldFollowInlineTag(el.hoverMods) {
		return
	}
	hit := el.hoverTag
	u := pl.unitOf(hit.unit)
	if u == nil || u.sketch || hit.surface < 0 || hit.surface >= len(u.surfaces) {
		return
	}
	s := u.surfaces[hit.surface]
	if !s.shown || s.layout == nil {
		return
	}
	rows := clipped(u, decoRows(s, hit.rg, u.x+s.x, u.y+s.y))
	wash := el.Theme.Accent.Foreground.Alpha(0.07)
	underline := el.Theme.Accent.Foreground.Alpha(0.55)
	for _, row := range rows {
		if row.object || row.box.W <= 0 {
			continue
		}
		box := ui.Rect{
			X: ox + row.box.X - 2,
			Y: oy + row.box.Y - 1,
			W: row.box.W + 4,
			H: row.box.H + 2,
		}
		p.Fill(box, wash, 3)
		ly := oy + row.base + 2
		p.Line(ox+row.box.X, ly, ox+row.box.X+row.box.W, ly, 1, underline)
	}
}
