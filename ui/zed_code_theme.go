package ui

import (
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// Arcaea (Tairitsu), from the user's Zed theme. Only code colors are
// mirrored. See zed_code_theme.LICENSE for the upstream credit.
var zedCodeTheme = func() *editor.Theme {
	theme := &editor.Theme{
		Background: mygoui.Hex("#1c1c1c"),
		Text:       mygoui.Hex("#bdbcdb"),
	}
	for kind := range theme.Tokens {
		theme.Tokens[kind].Color = theme.Text
	}
	set := func(hex string, kinds ...editor.TokenKind) {
		color := mygoui.Hex(hex)
		for _, kind := range kinds {
			theme.Tokens[kind].Color = color
		}
	}
	set("#be54a7", editor.TokenKeyword, editor.TokenBuiltinType, editor.TokenOperator, editor.TokenTag, editor.TokenMeta, editor.TokenHeading)
	set("#4f9dc4", editor.TokenFunction, editor.TokenType, editor.TokenString, editor.TokenLink)
	set("#a57eb3", editor.TokenConstant, editor.TokenNumber, editor.TokenAttribute)
	set("#d6d65b", editor.TokenEscape, editor.TokenRegexp)
	set("#bdbcdb66", editor.TokenComment)
	set("#70c184", editor.TokenInserted)
	set("#cc7f65", editor.TokenDeleted, editor.TokenInvalid)
	return theme
}()
