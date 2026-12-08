// Package page is the native renderer of a page: it lays out the units the
// engine presents, paints them with their decorations, and turns pointer,
// key and text-input events into intents. It holds no document state of its
// own beyond geometry; everything it shows comes from the engine.
package page

import (
	"cmp"

	"github.com/caelyreth/incipit/internal/editor/policies/notation"
	"github.com/caelyreth/incipit/internal/editor/policies/obsidian"
	"github.com/caelyreth/incipit/internal/editor/present"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/egoist/mygo/ui"
)

// headingScale is each heading level's size over the body's.
var headingScale = [7]float32{1, 1.75, 1.45, 1.25, 1.12, 1.05, 1}

// Theme maps the vocabulary's highlight groups to styles in the product's
// semantic colors. Policy groups fall back to these through their chains.
func Theme(t theme.Theme) present.Theme {
	th := present.Theme{
		vocab.GroupText: {Set: present.SetFont | present.SetColor, Font: present.FontBody, Color: pack(t.Prose.Text)},
		profile.GroupHeading: {Set: present.SetFont | present.SetWeight | present.SetColor | present.SetSpace, Font: present.FontHeading,
			Weight: 700, Color: pack(t.Prose.Strong), Space: 1.6},
		profile.GroupEmphasis: {Set: present.SetColor | present.SetBackground,
			Color: pack(t.Prose.Emphasis), Background: pack(t.Prose.EmphasisBackground)},
		profile.GroupStrong: {Set: present.SetWeight | present.SetColor | present.SetBackground, Weight: 700,
			Color: pack(t.Prose.StrongForeground), Background: pack(t.Prose.StrongBackground)},
		profile.GroupCodeMark: {Set: present.SetFont | present.SetColor | present.SetBackground | present.SetSize, Font: present.FontMono,
			Size: 0.9, Color: pack(t.Prose.InlineCodeFg), Background: pack(t.Prose.InlineCodeBg)},
		profile.GroupStrike:        {Set: present.SetStrike | present.SetColor, Strike: true, Color: pack(t.Text.Muted)},
		profile.GroupWavy: {Set: present.SetLine | present.SetLineColor,
			Line: present.LineWave, LineColor: pack(wavyColor(t))},
		// Extended Obsidian marks: warm luminous gold/amber highlight with dedicated fg/bg,
		// 1pt offset-2pt underlines for links/wikilinks, dashed underline for unresolved
		// wikilinks, and 35%-opacity caret-revealed ghosts for == and [[/]].
		present.GroupHighlight: {Set: present.SetColor | present.SetBackground,
			Color: pack(t.Prose.HighlightFg), Background: pack(t.Prose.HighlightBg)},
		present.GroupLink: {Set: present.SetColor | present.SetLine | present.SetLineColor,
			Color: pack(t.Accent.Foreground), Line: present.LineLink, LineColor: pack(t.Accent.Foreground.Alpha(0.35))},
		present.GroupWikilink: {Set: present.SetColor | present.SetLine | present.SetLineColor,
			Color: pack(t.Accent.Foreground), Line: present.LineLink, LineColor: pack(t.Accent.Foreground.Alpha(0.40))},
		obsidian.GroupWikilinkUnresolved: {Set: present.SetColor | present.SetLine | present.SetLineColor,
			Color: pack(t.Text.Muted), Line: present.LineDotted, LineColor: pack(t.Text.Muted.Alpha(0.65))},
		notation.GroupCaretGhost: {Set: present.SetColor | present.SetOpacity,
			Color: pack(t.Prose.Notation), Opacity: 0.35},
		present.GroupCallout:     {Set: present.SetSpace, Space: 1.1},
		present.GroupDisclosure:  {Set: present.SetSpace, Space: 0.8},
		present.GroupFrontmatter: {Set: present.SetFont | present.SetSize | present.SetSpace | present.SetAfter, Font: present.FontMono, Size: 0.85, Space: 0.4, After: 1.1},
		present.GroupRawBlock:    {Set: present.SetFont | present.SetSize | present.SetPanel, Font: present.FontMono, Size: 0.88, Panel: true},
		vocab.GroupGhost:         {Set: present.SetColor, Color: pack(t.Prose.Notation)},
		profile.GroupCode:          {Set: present.SetFont | present.SetSize | present.SetPanel, Font: present.FontMono, Size: 0.9, Panel: true},
		profile.GroupFormulaSource: {Set: present.SetFont | present.SetColor, Font: present.FontMono, Color: pack(t.Accent.Foreground)},
		profile.GroupQuote:         {Set: present.SetColor, Color: pack(t.Text.Muted)},
		profile.GroupListMarker:    {Set: present.SetColor, Color: pack(t.Prose.Notation)},
		// Code in a language is coloured by what each piece is, in
		// Cosmofi's Éclat syntax roles, its comments set back as notes are.
		profile.GroupCodeKeyword:     {Set: present.SetColor, Color: pack(t.Code.Keyword)},
		profile.GroupCodeType:        {Set: present.SetColor, Color: pack(t.Code.Type)},
		profile.GroupCodeConstant:    {Set: present.SetColor | present.SetWeight, Color: pack(t.Code.Constant), Weight: 600},
		profile.GroupCodeNumber:      {Set: present.SetColor, Color: pack(t.Code.Number)},
		profile.GroupCodeString:      {Set: present.SetColor, Color: pack(t.Code.String)},
		profile.GroupCodeEscape:      {Set: present.SetColor, Color: pack(t.Code.Escape)},
		profile.GroupCodeComment:     {Set: present.SetColor | present.SetItalic, Color: pack(t.Code.Comment), Italic: true},
		profile.GroupCodeFunc:        {Set: present.SetColor | present.SetItalic, Color: pack(t.Code.Func), Italic: true},
		profile.GroupCodeVariable:    {Set: present.SetColor, Color: pack(t.Code.Variable)},
		profile.GroupCodeProperty:    {Set: present.SetColor, Color: pack(t.Code.Property)},
		profile.GroupCodeOperator:    {Set: present.SetColor, Color: pack(t.Code.Operator)},
		profile.GroupCodePunctuation: {Set: present.SetColor, Color: pack(t.Code.Punctuation)},
		profile.GroupCodeSection:     {Set: present.SetColor | present.SetWeight, Color: pack(t.Code.Section), Weight: 700},
		profile.GroupCodeInserted:    {Set: present.SetColor, Color: pack(t.Code.Inserted)},
		profile.GroupCodeDeleted:     {Set: present.SetColor, Color: pack(t.Code.Deleted)},
		profile.GroupCodeError:        {Set: present.SetColor, Color: pack(t.Code.Error)},
		profile.GroupCodeFocus:        {},
		profile.GroupCodeUnfocused:    {},
		profile.GroupCodeFocusComment: {Set: present.SetColor, Color: pack(t.Text.Muted)},
		profile.GroupCodeHighlight:    {},
		profile.GroupCodeHint: {Set: present.SetColor | present.SetItalic | present.SetOpacity,
			Color: pack(t.Prose.Notation), Italic: true, Opacity: 0.55},
		// A caption is set smaller than the text, so it reads as the
		// picture's and not as a paragraph's.
		profile.GroupCaption: {Set: present.SetColor | present.SetSize, Color: pack(t.Text.Muted), Size: 0.8},
		// A table stands apart from the text around it: further than a
		// figure, short of a line, so an empty line by it still reads as
		// one. Its header is set as the app's own headings are.
		profile.GroupTable:      {Set: present.SetSpace | present.SetAfter, Space: 1.75, After: 1.75},
		profile.GroupCellHeader: {Set: present.SetWeight, Weight: 600},
		vocab.GroupComposition: {Set: present.SetLine | present.SetLineColor, Line: present.LineUnder,
			LineColor: pack(t.Families[theme.Halo].Foreground)},
		// Every paint has a look on text and around an object it holds
		// whole: the selection washes text and outlines an object in the
		// accent; what the next delete takes is outlined in the danger hue
		// wherever it is, text or object, so one look means "goes next".
		vocab.GroupSelection: {Set: present.SetBackground | present.SetOutline, Background: pack(t.Prose.Selection),
			Outline: pack(t.Accent.Strong)},
		vocab.GroupArmed: {Set: present.SetLine | present.SetLineColor | present.SetOutline,
			Line: present.LineBox, LineColor: pack(t.Families[theme.Remnant].Foreground), Outline: pack(t.Families[theme.Remnant].Foreground)},
		// A tag reads as one, quietly: the neutral fill a list shows tags
		// in, so tags add no hue to the page.
		profile.GroupTag: {Set: present.SetBackground | present.SetColor,
			Background: pack(t.Tag.Background), Color: pack(t.Tag.Foreground)},
		// A word the checker does not know waves under it in the danger
		// hue's emphasis, and grammar it questions in a calmer hue's, as
		// the system's do: the strongest of each, so the wave reads on the
		// selection's wash too.
		profile.GroupMisspelled: {Set: present.SetLine | present.SetLineColor, Line: present.LineWave,
			LineColor: pack(t.Families[theme.Remnant].Emphasis)},
		profile.GroupGrammar: {Set: present.SetLine | present.SetLineColor, Line: present.LineWave,
			LineColor: pack(t.Families[theme.Life].Emphasis)},
		profile.GroupCorrected: {Set: present.SetLine | present.SetLineColor, Line: present.LineUnder,
			LineColor: pack(t.Families[theme.Halo].Foreground)},
		// An inline prediction reads as text not yet written.
		profile.GroupSuggestion: {Set: present.SetColor, Color: pack(t.Text.Muted)},

		vocab.GroupPairMatch: {Set: present.SetBackground, Background: pack(t.Families[t.AccentFamily].Surface.Alpha(0.60))},
		vocab.GroupScope: {Set: present.SetLine | present.SetLineColor, Line: present.LineUnder,
			LineColor: pack(t.Families[t.AccentFamily].Muted)},
		vocab.GroupPulse: {Set: present.SetBackground | present.SetLine | present.SetLineColor | present.SetOutline,
			Background: pack(t.Families[theme.Life].Surface.Alpha(0.65)), Line: present.LineUnder,
			LineColor: pack(t.Families[theme.Life].Foreground), Outline: pack(t.Families[theme.Life].Foreground)},
	}
	// A find's matches are underlined in Regolith, quietly; the one the
	// selection went to flashes in the hue and keeps the selection's wash,
	// so the current match is the loudest on the page.
	th[vocab.GroupFindMatch] = present.Style{Set: present.SetLine | present.SetLineColor, Line: present.LineUnder,
		LineColor: pack(t.Families[theme.Regolith].Foreground)}
	th[vocab.GroupFindFlash] = present.Style{Set: present.SetBackground | present.SetLine | present.SetLineColor | present.SetOutline,
		Background: pack(t.Families[theme.Regolith].Muted), Line: present.LineBox,
		LineColor: pack(t.Families[theme.Regolith].Foreground), Outline: pack(t.Families[theme.Regolith].Foreground)}
	for level := 1; level <= 6; level++ {
		th[profile.GroupHeadings[level]] = present.Style{Set: present.SetSize, Size: headingScale[level]}
	}
	return th
}

// family is a font role's family under m.
func family(r present.FontRole, m Metrics) string {
	switch r {
	case present.FontMono, present.FontMath:
		// A formula's source is mono; its math is set by internal/ui/formula
		// (formulas.go).
		return theme.MonoFontFamily
	}
	return cmp.Or(m.Family, theme.ProseFontFamily)
}

func pack(c ui.Color) uint32 {
	return uint32(c.R)<<24 | uint32(c.G)<<16 | uint32(c.B)<<8 | uint32(c.A)
}

// resolveGroups resolves highlight groups while enforcing overlap precedence:
// ==highlight== yields foreground/background to inner inline code, and yields
// foreground to inner links/wikilinks so links keep Accent ink on highlight bg.
func resolveGroups(th present.Theme, groups []vocab.Group) present.Style {
	hlIdx := -1
	innerIdx := -1
	for i, g := range groups {
		switch g {
		case present.GroupHighlight:
			hlIdx = i
		case profile.GroupCodeMark, present.GroupLink, present.GroupWikilink, obsidian.GroupWikilinkUnresolved:
			if innerIdx < 0 {
				innerIdx = i
			}
		}
	}
	if hlIdx < 0 || innerIdx < 0 || hlIdx < innerIdx {
		return th.Resolve(groups)
	}
	// Move GroupHighlight before the first inner mark (inline code / link / wikilink)
	// using a small stack buffer when possible to avoid heap allocations.
	var stack [16]vocab.Group
	ordered := stack[:0]
	if len(groups) > len(stack) {
		ordered = make([]vocab.Group, 0, len(groups))
	}
	for i, g := range groups {
		if i == innerIdx {
			ordered = append(ordered, present.GroupHighlight)
		}
		if i == hlIdx {
			continue
		}
		ordered = append(ordered, g)
	}
	return th.Resolve(ordered)
}

// wavyColor returns the warm Afterglow amber stroke color for MarkWavy:
// 85% opacity in Starfield Dark and a darker contrast-safe amber step in
// Daybreak Light, always distinct from red spellcheck squiggles.
func wavyColor(t theme.Theme) ui.Color {
	if t.Dark {
		return t.Families[theme.Afterglow].Foreground.Alpha(0.85)
	}
	return t.Families[theme.Afterglow].Emphasis
}

func unpack(v uint32) ui.Color {
	return ui.RGBA(uint8(v>>24), uint8(v>>16), uint8(v>>8), float32(uint8(v))/255)
}

// span is a style's span of text under m, at its body size.
// Colors are resolved at paint time so theme transitions do not invalidate text shaping.
func span(text string, s present.Style, m Metrics) ui.Span {
	return ui.Span{
		Text:          text,
		Font:          family(s.Font, m),
		Size:          m.Body * s.Size,
		Weight:        s.Weight,
		Italic:        s.Italic,
		Strikethrough: s.Strike,
	}
}

func styleColor(s present.Style) ui.Color {
	if s.Set&present.SetColor == 0 {
		return ui.Color{}
	}
	c := unpack(s.Color)
	if s.Opacity < 1 {
		c = c.Alpha(float32(c.A) / 255 * s.Opacity)
	}
	return c
}

const layoutStyleMask = present.SetFont | present.SetSize | present.SetWeight | present.SetItalic |
	present.SetLine | present.SetStrike | present.SetSpace | present.SetAfter |
	present.SetPanel | present.SetBackground | present.SetOutline

func hasDecoStyle(s present.Style) bool {
	return s.Set&(present.SetBackground|present.SetOutline) != 0 || s.Line != present.LineNone
}

func sameLayoutStyle(a, b present.Style) bool {
	if a.Set&layoutStyleMask != b.Set&layoutStyleMask {
		return false
	}
	return a.Font == b.Font && a.Size == b.Size && a.Weight == b.Weight && a.Italic == b.Italic &&
		a.Line == b.Line && a.Strike == b.Strike && a.Space == b.Space && a.After == b.After &&
		a.Panel == b.Panel
}

func sameLayoutTheme(a, b present.Theme) bool {
	if len(a) != len(b) {
		return false
	}
	for k, sa := range a {
		sb, ok := b[k]
		if !ok || !sameLayoutStyle(sa, sb) {
			return false
		}
	}
	return true
}
