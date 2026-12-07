package ui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
)

type studioHueFamily struct {
	Fg, Surface, Muted, Emphasis mygoui.Color
}

type studioPalette struct {
	Dark            bool
	Canvas          mygoui.Color
	Page            mygoui.Color
	Elevated        mygoui.Color
	Inset           mygoui.Color
	Hairline        mygoui.Color
	HairlineSubtle  mygoui.Color
	TextPrimary     mygoui.Color
	TextHeading     mygoui.Color
	TextMuted       mygoui.Color
	TextDim         mygoui.Color
	InverseFill     mygoui.Color
	OnInverse       mygoui.Color
	Accent          mygoui.Color
	Selection       mygoui.Color
	SelectionBorder mygoui.Color
	Halo            studioHueFamily
	Afterglow       studioHueFamily
	Remnant         studioHueFamily
	Unripe          studioHueFamily
	Life            studioHueFamily
	Regolith        studioHueFamily
}

var (
	studioDarkTokens = studioPalette{
		Dark:            true,
		Canvas:          mygoui.Hex("#171716"),
		Page:            mygoui.Hex("#1B1B19"),
		Elevated:        mygoui.Hex("#252423"),
		Inset:           mygoui.Hex("#21201F"),
		Hairline:        mygoui.Hex("#2C2C2A"),
		HairlineSubtle:  mygoui.Hex("#282826"),
		TextPrimary:     mygoui.Hex("#C1BFB3"),
		TextHeading:     mygoui.Hex("#D9D7CD"),
		TextMuted:       mygoui.Hex("#92918B"),
		TextDim:         mygoui.Hex("#6F6E69"),
		InverseFill:     mygoui.Hex("#D9D7CD"),
		OnInverse:       mygoui.Hex("#171716"),
		Accent:          mygoui.Hex("#A19EC2"),
		Selection:       mygoui.Hex("#2D2C3B"),
		SelectionBorder: mygoui.Hex("#58566F"),
		Halo: studioHueFamily{
			Fg:       mygoui.Hex("#A19EC2"),
			Surface:  mygoui.Hex("#2D2C3B"),
			Muted:    mygoui.Hex("#58566F"),
			Emphasis: mygoui.Hex("#8A83B0"),
		},
		Afterglow: studioHueFamily{
			Fg:       mygoui.Hex("#DC8789"),
			Surface:  mygoui.Hex("#3B2828"),
			Muted:    mygoui.Hex("#6E4344"),
			Emphasis: mygoui.Hex("#B57172"),
		},
		Remnant: studioHueFamily{
			Fg:       mygoui.Hex("#C88DA5"),
			Surface:  mygoui.Hex("#39282F"),
			Muted:    mygoui.Hex("#664552"),
			Emphasis: mygoui.Hex("#A77087"),
		},
		Unripe: studioHueFamily{
			Fg:       mygoui.Hex("#A0A77B"),
			Surface:  mygoui.Hex("#2D301F"),
			Muted:    mygoui.Hex("#575B3E"),
			Emphasis: mygoui.Hex("#838B61"),
		},
		Life: studioHueFamily{
			Fg:       mygoui.Hex("#7DAD96"),
			Surface:  mygoui.Hex("#21322A"),
			Muted:    mygoui.Hex("#3E5C4E"),
			Emphasis: mygoui.Hex("#62917B"),
		},
		Regolith: studioHueFamily{
			Fg:       mygoui.Hex("#BD9976"),
			Surface:  mygoui.Hex("#382B1F"),
			Muted:    mygoui.Hex("#624C37"),
			Emphasis: mygoui.Hex("#9E7D5C"),
		},
	}

	studioLightTokens = studioPalette{
		Dark:            false,
		Canvas:          mygoui.Hex("#F3F2EF"),
		Page:            mygoui.Hex("#FCFCFA"),
		Elevated:        mygoui.Hex("#FEFEFD"),
		Inset:           mygoui.Hex("#EDEDEA"),
		Hairline:        mygoui.Hex("#DAD9D5"),
		HairlineSubtle:  mygoui.Hex("#E7E6E3"),
		TextPrimary:     mygoui.Hex("#535248"),
		TextHeading:     mygoui.Hex("#45433D"),
		TextMuted:       mygoui.Hex("#6E6D68"),
		TextDim:         mygoui.Hex("#92918B"),
		InverseFill:     mygoui.Hex("#45433D"),
		OnInverse:       mygoui.Hex("#F3F2EF"),
		Accent:          mygoui.Hex("#696685"),
		Selection:       mygoui.Hex("#DDDBF0"),
		SelectionBorder: mygoui.Hex("#AFAEC5"),
		Halo: studioHueFamily{
			Fg:       mygoui.Hex("#696685"),
			Surface:  mygoui.Hex("#DDDBF0"),
			Muted:    mygoui.Hex("#AFAEC5"),
			Emphasis: mygoui.Hex("#726C96"),
		},
		Afterglow: studioHueFamily{
			Fg:       mygoui.Hex("#9A5255"),
			Surface:  mygoui.Hex("#F0D7D7"),
			Muted:    mygoui.Hex("#C49395"),
			Emphasis: mygoui.Hex("#8A474A"),
		},
		Remnant: studioHueFamily{
			Fg:       mygoui.Hex("#975172"),
			Surface:  mygoui.Hex("#EED7E0"),
			Muted:    mygoui.Hex("#C292A7"),
			Emphasis: mygoui.Hex("#854563"),
		},
		Unripe: studioHueFamily{
			Fg:       mygoui.Hex("#6A7038"),
			Surface:  mygoui.Hex("#DDE0CC"),
			Muted:    mygoui.Hex("#A8AD8B"),
			Emphasis: mygoui.Hex("#5D6330"),
		},
		Life: studioHueFamily{
			Fg:       mygoui.Hex("#4C7663"),
			Surface:  mygoui.Hex("#CEE4D9"),
			Muted:    mygoui.Hex("#8FB3A2"),
			Emphasis: mygoui.Hex("#426857"),
		},
		Regolith: studioHueFamily{
			Fg:       mygoui.Hex("#8D6135"),
			Surface:  mygoui.Hex("#ECDBCB"),
			Muted:    mygoui.Hex("#BE9E80"),
			Emphasis: mygoui.Hex("#7C542D"),
		},
	}
)

func studioDarkPalette() studioPalette {
	return studioDarkTokens
}

func studioLightPalette() studioPalette {
	return studioLightTokens
}

func (app *workspaceWindow) studioPalette(c *mygoui.Context) studioPalette {
	dark := false
	if c != nil {
		dark = c.Theme().Dark
	} else if app != nil {
		dark = app.blackout || app.appAppearance().themeSource() == mygo.ThemeDark
	}
	p := studioLightPalette()
	if dark {
		p = studioDarkPalette()
	}
	highContrast := c != nil && c.Preferences().HighContrast
	if !highContrast && app != nil && app.preferences != nil {
		if hex, ok := normalizeHexColor(app.preferences.AccentColor); ok {
			accent := mygoui.Hex(hex)
			p.Accent = accent
			if p.Dark {
				p.Selection = accent.Alpha(0.24)
				p.SelectionBorder = accent.Alpha(0.48)
			} else {
				p.Selection = accent.Alpha(0.18)
				p.SelectionBorder = accent.Alpha(0.42)
			}
		}
	}
	return p
}

func isKeycapModifierGlyph(r rune) bool {
	switch r {
	case '⌘', '⇧', '⌥', '⌃':
		return true
	default:
		return false
	}
}

func isKeycapSingleGlyph(r rune) bool {
	switch r {
	case '↵', '↩', '⌫', '⌦', '⇥', '⎋', '␣', '↑', '↓', '←', '→':
		return true
	default:
		return false
	}
}

func isMacGlyphPlusKey(s string) bool {
	if !strings.HasSuffix(s, "+") {
		return false
	}
	prefix := s[:len(s)-1]
	if prefix == "" {
		return false
	}
	for _, r := range prefix {
		if !isKeycapModifierGlyph(r) {
			return false
		}
	}
	return true
}

func splitKeycapTokens(shortcut string) []string {
	s := strings.TrimSpace(shortcut)
	if s == "" {
		return nil
	}
	if len(s) > 1 && strings.Contains(s, "+") && !isMacGlyphPlusKey(s) {
		var tokens []string
		for len(s) > 0 {
			if s == "+" {
				tokens = append(tokens, "+")
				break
			}
			idx := strings.IndexByte(s, '+')
			if idx < 0 {
				if tok := strings.TrimSpace(s); tok != "" {
					tokens = append(tokens, tok)
				}
				break
			}
			if idx == 0 {
				tokens = append(tokens, "+")
				s = s[1:]
				continue
			}
			if tok := strings.TrimSpace(s[:idx]); tok != "" {
				tokens = append(tokens, tok)
			}
			s = s[idx+1:]
		}
		return tokens
	}
	runes := []rune(s)
	var tokens []string
	for i := 0; i < len(runes); {
		r := runes[i]
		if r == ' ' || r == '\t' {
			i++
			continue
		}
		if isKeycapModifierGlyph(r) || isKeycapSingleGlyph(r) {
			tokens = append(tokens, string(r))
			i++
			continue
		}
		start := i
		for i < len(runes) && runes[i] != ' ' && runes[i] != '\t' &&
			!isKeycapModifierGlyph(runes[i]) && !isKeycapSingleGlyph(runes[i]) {
			i++
		}
		tokens = append(tokens, string(runes[start:i]))
	}
	return tokens
}

func studioKeycaps(c *mygoui.Context, p studioPalette, shortcut string) mygoui.Element {
	tokens := splitKeycapTokens(shortcut)
	if len(tokens) == 0 {
		return mygoui.Element{}
	}
	return mygoui.Row(c.Key("studio-keycaps:" + shortcut)).Gap(2).AlignItems(mygoui.Center).Shrink(0).
		Role(mygoui.RoleNone).Children(func() {
		for i, tok := range tokens {
			mygoui.Box(c.Key(fmt.Sprintf("%d:%s", i, tok))).MinWidth(20).Height(20).Padding(0, 4).
				Center().Shrink(0).Radius(5).Background(p.Page).Border(1, p.Hairline).
				Role(mygoui.RoleNone).Children(func() {
				mygoui.Text(c, tok).FontSize(11).TextColor(p.TextMuted).SingleLine().Role(mygoui.RoleNone)
			})
		}
	})
}

func studioEdgeFade(c *mygoui.Context, bg mygoui.Color, height float32, bottom bool) mygoui.Element {
	if height <= 0 {
		return mygoui.Element{}
	}
	stops := []mygoui.GradientStop{
		{Color: bg.Alpha(1), At: 0},
		{Color: bg.Alpha(0.844), At: 0.25},
		{Color: bg.Alpha(0.5), At: 0.5},
		{Color: bg.Alpha(0.156), At: 0.75},
		{Color: bg.Alpha(0), At: 1},
	}
	if bottom {
		stops = []mygoui.GradientStop{
			{Color: bg.Alpha(0), At: 0},
			{Color: bg.Alpha(0.156), At: 0.25},
			{Color: bg.Alpha(0.5), At: 0.5},
			{Color: bg.Alpha(0.844), At: 0.75},
			{Color: bg.Alpha(1), At: 1},
		}
	}
	edge := mygoui.Box(c).Absolute().Left(0).Right(0).Height(height).
		PassThrough().Role(mygoui.RoleNone).
		LinearGradient(mygoui.LinearGradient{Angle: 180, Stops: stops})
	if bottom {
		edge.Bottom(0)
	} else {
		edge.Top(0)
	}
	return edge
}

func studioRailCircleButton(c *mygoui.Context, p studioPalette, icon, label, tooltip string, active, disabled bool, onClick func()) mygoui.Element {
	tip := tooltip
	if tip == "" {
		tip = label
	}
	btn := mygoui.ButtonBase(c).Size(32, 32).Shrink(0).Center().Radius(16).
		Label(label).Tooltip(tip).AccessSelected(active).Disabled(disabled)
	if onClick != nil && !disabled {
		btn.OnClick(onClick)
	}
	ink := p.TextMuted
	if active {
		fill := p.InverseFill
		ink = p.OnInverse
		if !disabled && btn.Pressed() {
			fill = p.InverseFill.Mix(p.Canvas, 0.12)
		}
		btn.Background(fill)
	} else {
		fill := p.Page
		border := p.HairlineSubtle
		switch {
		case disabled:
			ink = p.TextDim
		case btn.Pressed():
			fill = p.Page.Mix(p.TextHeading, 0.12)
			border = p.Hairline
			ink = p.TextHeading
		case btn.Hovered():
			fill = p.Page.Mix(p.TextHeading, 0.08)
			border = p.Hairline
			ink = p.TextPrimary
		}
		btn.Background(fill).Border(1, border)
	}
	return btn.Children(func() {
		chromeIconColor(c, icon, 15, ink)
	})
}

func studioCard(c *mygoui.Context, p studioPalette, radius float32) mygoui.Element {
	if radius <= 0 {
		radius = 12
	}
	shadowAlpha := float32(0.06)
	if p.Dark {
		shadowAlpha = 0.24
	}
	return mygoui.Column(c).Radius(radius).
		Background(p.Elevated).
		Border(1, p.Hairline).
		Shadow(0, 2, 10, 0, mygoui.RGBA(0, 0, 0, shadowAlpha))
}
