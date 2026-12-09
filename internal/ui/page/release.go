package page

import "time"

// A long page keeps the shaping of the text near the view only: a unit
// more than keepViews views above or below it lets its surfaces' shaping
// go, keeping their sizes, and whatever reads one again, a caret moved
// there or the page scrolled to it, shapes it again, the same. A unit read
// while it is far, as one a highlight across the page covers, is held
// shaped until it comes near again, so no paint shapes it anew each time.

// keepViews is how many views either side of the view stay shaped.
const keepViews = 2

// releaseFar lets go the shaping of pl's units far from the view, top to
// bottom on the screen, the page's top at oy.
func releaseFar(pl *pageLayout, oy, top, bottom float32) {
	if pl == nil || len(pl.units) == 0 {
		return
	}
	band := keepViews * (bottom - top)
	keepStart, keepEnd := pl.visibleRange(top-band-oy, bottom+band-oy)
	for i := keepStart; i < keepEnd; i++ {
		u := pl.units[i]
		if u.sketch {
			continue
		}
		if uy := oy + u.y; uy+u.h >= top-band && uy <= bottom+band {
			u.far, u.held = false, false
		}
	}
	release := func(u *unitLayout) {
		if u.sketch || len(u.surfaces) == 0 {
			return
		}
		if uy := oy + u.y; uy+u.h >= top-band && uy <= bottom+band {
			u.far, u.held = false, false
			return
		}
		switch {
		case u.held:
		case u.far:
			u.held = shapedAgain(u)
		default:
			u.far = true
			for _, s := range u.surfaces {
				if s.layout != nil {
					s.layout.Release()
				}
			}
		}
	}
	for i := 0; i < keepStart; i++ {
		release(pl.units[i])
	}
	for i := keepEnd; i < len(pl.units); i++ {
		release(pl.units[i])
	}
}

// shapedAgain is whether a surface of u was shaped again since it was let
// go.
func shapedAgain(u *unitLayout) bool {
	for _, s := range u.surfaces {
		if s.layout != nil && s.layout.Shaped() {
			return true
		}
	}
	return false
}

func releaseUnitLayouts(u *unitLayout) {
	if u == nil {
		return
	}
	for _, s := range u.surfaces {
		if s.layout != nil {
			s.layout.Release()
		}
		for _, sg := range s.segs {
			if sg.segFace != nil {
				if sg.shaped != nil {
					sg.shaped.Release()
				}
				for _, gl := range sg.lines {
					if gl.shaped != nil {
						gl.shaped.Release()
					}
				}
			}
		}
		for _, h := range s.hints {
			if h.shaped != nil {
				h.shaped.Release()
			}
		}
		for _, nl := range s.lineNums {
			if nl != nil {
				nl.Release()
			}
		}
		s.lineNums = nil
	}
	if u.langPill != nil {
		u.langPill.Release()
		u.langPill = nil
	}
	if ob := u.obsidian; ob != nil {
		if ob.title != nil {
			ob.title.Release()
			ob.title = nil
		}
		if ob.headerMore != nil {
			ob.headerMore.Release()
			ob.headerMore = nil
		}
		if ob.badge != nil {
			ob.badge.Release()
			ob.badge = nil
		}
		for i := range ob.headerChips {
			if ob.headerChips[i].lay != nil {
				ob.headerChips[i].lay.Release()
				ob.headerChips[i].lay = nil
			}
		}
		for i := range ob.rows {
			if ob.rows[i].keyLay != nil {
				ob.rows[i].keyLay.Release()
				ob.rows[i].keyLay = nil
			}
			if ob.rows[i].valLay != nil {
				ob.rows[i].valLay.Release()
				ob.rows[i].valLay = nil
			}
			for j := range ob.rows[i].chips {
				if ob.rows[i].chips[j].lay != nil {
					ob.rows[i].chips[j].lay.Release()
					ob.rows[i].chips[j].lay = nil
				}
			}
		}
	}
}

// ReleaseInactive clears cached unit layouts, shaped text layouts, and
// transient paint caches when a tab is hidden or backgrounded. Document state,
// scroll position, selection, fold/frontmatter state, and active code-IDE
// badges are preserved so switching back lazily relayouts only the visible
// viewport band.
func (el *Element) ReleaseInactive() {
	if el == nil {
		return
	}
	if ed := el.Editor; ed != nil {
		if ed.layout != nil {
			for _, u := range ed.layout.units {
				releaseUnitLayouts(u)
			}
			ed.layout = nil
		}
		if ed.cache != nil {
			for _, u := range ed.cache.units {
				releaseUnitLayouts(u)
			}
			clear(ed.cache.units)
			clear(ed.cache.sketches)
			clear(ed.cache.gapOf)
			clear(ed.cache.resized)
		}
		ed.built = builtFrom{}
		ed.builtAsks = nil
	}
	clear(el.decos)
	clear(el.decoInView)
	clear(el.decoCounts)
	el.decoLayout = nil
	el.shownUnits = nil
	el.shownSurfacesBuf = nil
	el.spanColors = nil
	el.wavePts = nil
	el.left = nil
	clear(el.rooms)
	el.roomsOf = nil
	el.forgotOf = nil
	el.hoverLink = nil
	el.hoverLinkSince = time.Time{}
	el.hoverTag = nil
	el.hoverMods = 0
	if el.linkTooltipLay != nil {
		el.linkTooltipLay.Release()
		el.linkTooltipLay = nil
		el.linkTooltipKey = ""
	}
	if el.linkPillLay != nil {
		el.linkPillLay.Release()
		el.linkPillLay = nil
		el.linkPillKey = ""
	}
	el.drag = nil
}
