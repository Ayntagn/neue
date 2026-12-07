package ui

import (
	"encoding/base64"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"

	mygoui "github.com/egoist/mygo/ui"
)

const documentThemeElements = `
  html[data-preview-theme] body {
    background: var(--doc-background); color: var(--doc-text);
    font-family: var(--doc-body-font); line-height: var(--preview-line-height, var(--doc-line-height));
    font-feature-settings: var(--doc-font-features);
  }
  html[data-preview-theme] :is(h1, h2, h3, h4, h5, h6) {
    color: var(--doc-heading); font-family: var(--doc-heading-font);
    margin-block: var(--doc-heading-gap) var(--doc-heading-after);
  }
  html[data-preview-theme] h6 { color: var(--doc-quote-text); }
  html[data-preview-theme] p { margin: 0 0 var(--doc-paragraph-gap); }
  html[data-preview-theme] a { color: var(--doc-link); text-decoration: underline 1px; text-underline-offset: 3px; }
  html[data-preview-theme] a:hover { color: var(--doc-link-hover); }
  html[data-preview-theme] code {
    font-family: var(--doc-code-font); line-height: var(--preview-line-height, var(--doc-line-height));
    font-feature-settings: var(--doc-font-features);
    background: var(--doc-code-background); color: var(--doc-code-text);
  }
  html[data-preview-theme] pre { background: var(--doc-code-background); }
  html[data-preview-theme] pre:not(.source-file-preview pre) { margin-block: var(--doc-paragraph-gap); }
  html[data-preview-theme] pre code { background: none; font-size: .85em; }
  html[data-preview-theme] blockquote {
    margin: var(--doc-paragraph-gap) 0; padding: 8px 16px;
    border-inline-start: 4px solid var(--doc-quote-border);
    background: var(--doc-code-background); color: var(--doc-quote-text);
  }
  html[data-preview-theme] blockquote p:last-child { margin-bottom: 0; }
  html[data-preview-theme] .table-scroll { margin-block: var(--doc-paragraph-gap); }
  html[data-preview-theme] table { width: 100%; }
  html[data-preview-theme] :is(td, th) { border-color: var(--doc-table-border); }
  html[data-preview-theme] th { background: var(--doc-table-header); font-weight: 600; }
`

const documentPreviewLayout = `
  html[data-preview-theme] *, html[data-preview-theme] *::before, html[data-preview-theme] *::after { box-sizing: border-box; }
  html[data-preview-theme] body { font-size: var(--doc-font-size); }
  html[data-preview-theme] main:not(:has(> :is(.source-file-preview, .delimited-preview))) { padding: 24px; max-width: 800px; }
`

var documentPreviewPalettes = func() string {
	var styles strings.Builder
	for _, theme := range previewThemes {
		styles.WriteString(theme.cssVariables())
		italic, bold := theme.emphasisColors()
		fmt.Fprintf(&styles, "html[data-preview-theme=%q] { --preview-italic: %s; --preview-bold: %s; }\n", theme.ID, italic, bold)
	}
	return styles.String()
}()

func (theme documentPreviewTheme) emphasisColors() (italic, bold string) {
	if theme.dark() {
		return "#c8a4f0", "#f5c277"
	}
	return "#694096", "#8c4b08"
}

const documentPreviewEmphasis = `
  main[data-color-emphasis] em { color: var(--preview-italic); }
  main[data-color-emphasis] strong { color: var(--preview-bold); }
  main[data-color-emphasis] strong em,
  main[data-color-emphasis] :is(a, code, pre) :is(em, strong) { color: inherit; }
`

func previewAccentHoverHex(accentHex string, dark bool) string {
	accent := mygoui.Hex(accentHex)
	var mixed mygoui.Color
	if dark {
		mixed = accent.Mix(mygoui.RGB(255, 255, 255), 0.18)
	} else {
		mixed = accent.Mix(mygoui.RGB(0, 0, 0), 0.14)
	}
	return fmt.Sprintf("#%02X%02X%02X", mixed.R, mixed.G, mixed.B)
}

func (theme documentPreviewTheme) cssVariables() string {
	scheme := "light"
	if theme.dark() {
		scheme = "dark"
	}
	features := "normal"
	if theme.editorFont != nil {
		features = theme.editorFont.cssFeatures
	}
	linkColor := theme.LinkColor
	linkHoverColor := theme.LinkHoverColor
	quoteBorder := theme.BlockquoteBorderColor
	accentRule := ""
	if accent, ok := normalizeHexColor(theme.accentOverride); ok {
		linkColor = accent
		linkHoverColor = previewAccentHoverHex(accent, theme.dark())
		quoteBorder = accent
		accentRule = fmt.Sprintf("    --doc-accent: %s;\n", accent)
	}
	fontSize := fmt.Sprintf("%dpt", theme.BaseFontSize)
	if theme.fontSizeOverride > 0 {
		fontSize = fmt.Sprintf("%dpx", normalizedPreviewFontSize(theme.fontSizeOverride))
	}
	base := fmt.Sprintf(`
  html[data-preview-theme=%q] {
    color-scheme: %s;
%s    --doc-background: %s; --doc-text: %s; --doc-heading: %s;
    --doc-link: %s; --doc-link-hover: %s; --mermaid-link: var(--doc-link);
    --doc-code-background: %s; --doc-code-text: %s;
    --doc-quote-border: %s; --doc-quote-text: %s;
    --doc-table-border: %s; --doc-table-header: %s;
    --doc-body-font: %s; --doc-heading-font: %s; --doc-code-font: %s;
    --doc-font-features: %s;
    --doc-font-size: %s; --doc-line-height: %g;
    --doc-paragraph-gap: %dpx; --doc-heading-gap: %dpx; --doc-heading-after: %dpx;
  }
`, theme.ID, scheme, accentRule, theme.BackgroundColor, theme.BodyTextColor, theme.HeadingColor,
		linkColor, linkHoverColor, theme.CodeBackgroundColor, theme.CodeTextColor,
		quoteBorder, theme.BlockquoteTextColor, theme.TableBorderColor, theme.TableHeaderBackground,
		theme.BodyFontFamily, theme.HeadingFontFamily, theme.CodeFontFamily, features, fontSize, theme.LineHeight,
		theme.ParagraphSpacing, theme.HeadingSpacing, theme.HeadingSpacing/2)
	if theme.maxWidthOverride < 0 {
		base += fmt.Sprintf("  html[data-preview-theme=%q] main:not(:has(> :is(.source-file-preview, .delimited-preview))) { max-width: none; }\n", theme.ID)
	} else if theme.maxWidthOverride > 0 {
		base += fmt.Sprintf("  html[data-preview-theme=%q] main:not(:has(> :is(.source-file-preview, .delimited-preview))) { max-width: %dpx; }\n", theme.ID, theme.maxWidthOverride)
	}
	return base
}

type documentEditorFont struct {
	family, nativeFamily, features, cssFamily, cssFeatures string
}

var documentEditorFonts sync.Map

func resolveDocumentEditorFont(preference string) *documentEditorFont {
	family := resolvedSourceFontFamily(preference)
	if existing, ok := documentEditorFonts.Load(family); ok {
		return existing.(*documentEditorFont)
	}
	native := sourceEditorFontFamily(family)
	font := &documentEditorFont{family: family, nativeFamily: native, features: sourceFontFeatures(native), cssFamily: "monospace"}
	if family == "" {
		font.nativeFamily = "monospace"
	} else {
		font.cssFamily = cssFontName(family) + ", monospace"
	}
	font.cssFeatures = cssFontFeatures(font.features)
	resolved, _ := documentEditorFonts.LoadOrStore(family, font)
	return resolved.(*documentEditorFont)
}

var cssFontNameEscape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "<", `\3c `, "\r", `\d `, "\n", `\a `, "\f", `\c `, "\x00", "�")

func cssFontName(family string) string {
	return `"` + cssFontNameEscape.Replace(family) + `"`
}

func cssFontFeatures(features string) string {
	var rules []string
	for _, feature := range strings.Split(features, ",") {
		tag, value, assigned := strings.Cut(strings.TrimSpace(feature), "=")
		if len(tag) != 4 {
			continue
		}
		rule := strconv.Quote(tag)
		if assigned {
			number, err := strconv.Atoi(value)
			if err != nil {
				continue
			}
			rule += " " + strconv.Itoa(number)
		}
		rules = append(rules, rule)
	}
	if len(rules) == 0 {
		return "normal"
	}
	return strings.Join(rules, ", ")
}

type previewFontVariant struct{ file, style, weights string }

type previewFontFamily struct {
	name     string
	variants []previewFontVariant
	inline   func() string
}

func newPreviewFontFamily(name string, variants ...previewFontVariant) previewFontFamily {
	return previewFontFamily{name: name, variants: variants, inline: sync.OnceValue(func() string {
		var css strings.Builder
		for _, variant := range variants {
			css.WriteString(previewFontFace(variant.file, name, variant.style, variant.weights))
		}
		return css.String()
	})}
}

var editorPreviewFonts = map[string]previewFontFamily{
	sourceFontDefaultFamily: newPreviewFontFamily(sourceFontDefaultFamily,
		previewFontVariant{"MapleMono-Regular", "normal", "400"},
		previewFontVariant{"MapleMono-Bold", "normal", "700"},
		previewFontVariant{"MapleMono-Italic", "italic", "400"},
		previewFontVariant{"MapleMono-BoldItalic", "italic", "700"}),
	"JetBrains Mono": newPreviewFontFamily("JetBrains Mono", previewFontVariant{"JetBrainsMono-Regular", "normal", "400"}),
	"Fira Code":      newPreviewFontFamily("Fira Code", previewFontVariant{"FiraCode-Regular", "normal", "400"}),
	"Cascadia Code":  newPreviewFontFamily("Cascadia Code", previewFontVariant{"CascadiaCode-Regular", "normal", "400"}),
	"Space Grotesk":  newPreviewFontFamily("Space Grotesk", previewFontVariant{"SpaceGrotesk-Variable", "normal", "300 700"}),
	"Nunito Sans": newPreviewFontFamily("Nunito Sans",
		previewFontVariant{"NunitoSans-Variable", "normal", "200 1000"},
		previewFontVariant{"NunitoSans-Italic-Variable", "italic", "200 1000"}),
	"Noto Sans": newPreviewFontFamily("Noto Sans",
		previewFontVariant{"NotoSans-Variable", "normal", "100 900"},
		previewFontVariant{"NotoSans-Italic-Variable", "italic", "100 900"}),
}

func (theme documentPreviewTheme) fontFaces() string {
	if theme.editorFont == nil {
		return previewThemeFonts(theme.ID)
	}
	if font := editorPreviewFonts[theme.editorFont.family]; font.inline != nil {
		return font.inline()
	}
	return ""
}

var spaceGroteskPreviewFont = editorPreviewFonts["Space Grotesk"].inline

func previewThemeFonts(id string) string {
	switch id {
	case "synthetic-editorial", "synthetic-editorial-black":
		return spaceGroteskPreviewFont()
	case "modern":
		return editorPreviewFonts["Nunito Sans"].inline()
	default:
		return ""
	}
}

func previewFontFace(file, family, style, weights string) string {
	data, err := bundledSourceFont(file)
	if err != nil {
		log.Printf("Load preview font %s: %v", family, err)
		return ""
	}
	return previewFontFaceRule(family, style, weights, "data:font/ttf;base64,"+base64.StdEncoding.EncodeToString(data))
}

func previewFontFaceRule(family, style, weights, source string) string {
	return fmt.Sprintf(`@font-face { font-family: %s; font-style: %s; font-weight: %s; src: url(%s) format("truetype"); }`,
		cssFontName(family), style, weights, source)
}
