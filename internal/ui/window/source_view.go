package window

import (
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// Source widgets keep their selection and scroll outside the native window's
// element tree so moving the column doesn't reset the raw editor.
type sourceViewport struct {
	outer, inner  ui.ScrollState
	anchor, caret int
	restoreCaret  bool
	restoreScroll bool
	offsets       [4]float32
}

func (v *sourceViewport) rehost() {
	if v != nil {
		if !v.restoreScroll {
			v.offsets = [4]float32{v.outer.X, v.outer.Y, v.inner.X, v.inner.Y}
		}
		v.outer = ui.ScrollState{X: v.offsets[0], Y: v.offsets[1]}
		v.inner = ui.ScrollState{X: v.offsets[2], Y: v.offsets[3]}
		v.restoreCaret, v.restoreScroll = true, false
	}
}

// sourceView renders a Desk pane's 14.5pt monospace raw Markdown source view
// (⌘E) centered at the reading measure, syncing any text edits back to the
// document engine and disk-backed SourceMap.
func (a *AppState) sourceView(c *ui.Context, semantic theme.Theme, session *sheetSession, col workspace.ColumnID, frame shell.SheetFrame, focus bool) {
	if session == nil {
		return
	}
	a.refreshSourceFromEngine(session)
	before := session.sourceRaw
	column := columnName(col)
	place := session.sourceViews[col]
	if place == nil {
		place = &sourceViewport{}
		if session.sourceViews == nil {
			session.sourceViews = make(map[workspace.ColumnID]*sourceViewport)
		}
		session.sourceViews[col] = place
	}
	k := frame.UIFontSize / theme.DefaultUIFontSize
	if k <= 0 {
		k = 1
	}

	// SetTextSelection reveals the active end during layout. Restore the
	// independently scrolled viewport on the next build, after that reveal.
	if place.restoreScroll {
		place.outer.X, place.outer.Y = place.offsets[0], place.offsets[1]
		place.inner.X, place.inner.Y = place.offsets[2], place.offsets[3]
		place.restoreScroll = false
	}
	scroll := ui.Scroll(c).Key("source-scroll-"+column).WidthPercent(100).Grow(1).MinHeight(0).TrackScroll(&place.outer)
	scroll.Children(func() {
		ui.Column(c).Key("source-measure-"+column).WidthPercent(100).
			Padding(frame.Top, frame.Inset, frame.Bottom, frame.Inset).Children(func() {
			area := ui.TextAreaBase(c.Key("source-editor-"+column), &session.sourceRaw).
				WidthPercent(100).MinHeight(400 * k).
				Font(theme.MonoFontFamily).FontSize(14.5 * k).
				TextColor(semantic.Text.Default).
				Label(locales.MarkdownSource()).TrackScroll(&place.inner)
			if place.restoreCaret {
				area.SetTextSelection(place.anchor, place.caret)
				place.restoreCaret, place.restoreScroll = false, true
			}
			place.anchor, place.caret = area.TextAnchorCaret()
			if focus {
				area.Focus()
			}
		})
	})

	if session.sourceRaw != before {
		session.sourceDirty = true
		_ = a.syncSourceToEngine(session, session.sourceRaw)
	}
}
