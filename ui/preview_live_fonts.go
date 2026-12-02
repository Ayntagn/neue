package ui

import (
	"strings"

	"github.com/egoist/mygo"
)

type previewLiveFonts struct {
	page       *mygo.Page
	family     string
	stylesheet string
	grants     []string
}

func (fonts *previewLiveFonts) clear() {
	for _, grant := range fonts.grants {
		previewFontAssets.Revoke(fonts.page, grant)
	}
	*fonts = previewLiveFonts{}
}

func (fonts *previewLiveFonts) css(page *mygo.Page, theme documentPreviewTheme) string {
	if !pageAssetAvailable(page) || theme.editorFont == nil {
		fonts.clear()
		return theme.fontFaces()
	}
	font := editorPreviewFonts[theme.editorFont.family]
	if fonts.page == page && fonts.family == font.name {
		return fonts.stylesheet
	}
	fonts.clear()
	if font.inline == nil {
		return ""
	}
	fonts.page, fonts.family = page, font.name
	var css strings.Builder
	for _, variant := range font.variants {
		data, err := bundledSourceFont(variant.file)
		if err != nil {
			fonts.clear()
			return font.inline()
		}
		grant, ok := previewFontAssets.AddBytes(page, previewFontAssetMIME, data)
		if !ok {
			fonts.clear()
			return font.inline()
		}
		fonts.grants = append(fonts.grants, grant)
		css.WriteString(previewFontFaceRule(font.name, variant.style, variant.weights, localAssetOrigin+previewFontAssetPath+grant))
	}
	fonts.stylesheet = css.String()
	return fonts.stylesheet
}
