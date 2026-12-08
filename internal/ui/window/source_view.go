package window

import (
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// sourceView renders a Desk pane's 14.5pt monospace raw Markdown source view
// (⌘E) centered at the reading measure, syncing any text edits back to the
// document engine and disk-backed SourceMap.
func (a *AppState) sourceView(c *ui.Context, semantic theme.Theme, session *sheetSession, column string, frame shell.SheetFrame) {
	if session == nil {
		return
	}
	a.refreshSourceFromEngine(session)
	before := session.sourceRaw
	k := frame.UIFontSize / theme.DefaultUIFontSize
	if k <= 0 {
		k = 1
	}

	scroll := ui.Scroll(c).Key("source-scroll-"+column).WidthPercent(100).Grow(1).MinHeight(0)
	scroll.Children(func() {
		ui.Column(c).Key("source-measure-"+column).WidthPercent(100).
			Padding(frame.Top, frame.Inset, frame.Bottom, frame.Inset).Children(func() {
			area := ui.TextAreaBase(c.Key("source-editor-"+column), &session.sourceRaw).
				WidthPercent(100).MinHeight(400 * k).
				Font(theme.MonoFontFamily).FontSize(14.5 * k).
				TextColor(semantic.Text.Default).
				Label(locales.MarkdownSource())
			if frame.Claim || (frame.Focus && !a.Shell.FocusWithin(c) && !a.Shell.Typing()) {
				area.Focus()
			}
		})
	})

	if session.sourceRaw != before {
		session.sourceDirty = true
		_ = a.syncSourceToEngine(session, session.sourceRaw)
	}
}
