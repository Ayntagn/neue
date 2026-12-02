package ui

import (
	"image"
	"io/fs"
	"net/url"
	"strconv"
	"strings"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"
)

const nativeWikiImageScheme = "cyberwriter-wiki-image:"

func (origin previewResourceOrigin) enableNativeMarkdownImages(options *markdown.Options, svg *workspaceSVGPreview) *nativePreviewImages {
	if origin.vault == nil || origin.note == "" {
		return nil
	}
	images := &nativePreviewImages{vault: origin.vault, options: options}
	options.InlineImages = true
	options.ImageSize = nativeWikiImageDisplaySize
	options.ImageStretch = true
	options.ObserveImage = images.use
	options.LoadImage = func(destination string) (mygoui.ImageSource, error) {
		load := new(nativeImageLoad)
		bitmap, err := origin.loadMarkdownImage(destination, svg, func(relative string, version nativeImageVersion) {
			load.files = append(load.files, nativeImageDependency{relative, version})
		})
		if len(load.files) > 0 {
			images.loads.Store(destination, load)
		}
		return bitmap, err
	}
	return images
}

// The native viewer accepts standard Markdown links and images. Project only
// actual prose spans and use private destinations for Vault files.
func projectNativeWikiAssets(source string, extensions parser.Extensions, origin previewResourceOrigin) string {
	return rewriteNativeWikilinks(source, extensions, origin, nil, nil)
}

func rewriteNativeWikilinks(source string, extensions parser.Extensions, origin previewResourceOrigin, stage *nativeMarkdownStage, noteDestination func(string) string) string {
	if !strings.Contains(source, "[[") {
		return source
	}
	doc := parser.New(extensions)
	doc.Set(source)
	var output strings.Builder
	start := 0
	for block := 1; block < doc.Len(); block++ {
		inlines := doc.Inlines(block)
		for index := 0; index < len(inlines); index++ {
			inline := inlines[index]
			if inline.Kind == parser.Link || inline.Kind == parser.Image {
				index = inline.Next - 1
				continue
			}
			if inline.Kind != parser.Text || inline.Start < start || inline.End > len(source) || !strings.Contains(inline.Text, "[[") {
				continue
			}
			for _, link := range vaultindex.Wikilinks(source[inline.Start:inline.End]) {
				var token string
				if link.Embed && origin.vault != nil && workspace.IsPreviewImagePath(link.Target) {
					label, width, height := workspace.ParseWikiImageLabel(link.Label)
					destination := nativeWikiImageScheme + url.PathEscape(link.Target)
					if width > 0 {
						destination += "?" + strconv.Itoa(width)
						if height > 0 {
							destination += "x" + strconv.Itoa(height)
						}
					}
					if label == "" {
						label = link.Target
					}
					token = "!" + droppedMarkdownLink(label, destination)
				} else if !link.Embed {
					if relative, page, ok := origin.resolveWikiPDF(link.Target); ok {
						token = droppedMarkdownLink(link.Label, previewPDFDestination(relative, page))
					} else if noteDestination != nil {
						if dest := noteDestination(link.Target); dest != "" {
							token = droppedMarkdownLink(link.Label, dest)
						}
					}
				}
				if token == "" {
					continue
				}
				linkStart, linkEnd := inline.Start+link.Start, inline.Start+link.End
				output.WriteString(source[start:linkStart])
				renderedStart := output.Len()
				output.WriteString(token)
				stage.record(linkStart, linkEnd, renderedStart, output.Len(), true)
				start = linkEnd
			}
		}
	}
	if start == 0 {
		return source
	}
	output.WriteString(source[start:])
	return output.String()
}

func nativeWikiImageDisplaySize(destination string, _, _ float32) (float32, float32) {
	encoded, wiki := strings.CutPrefix(destination, nativeWikiImageScheme)
	if !wiki {
		return 0, 0
	}
	_, label, _ := strings.Cut(encoded, "?")
	size := parsePreviewImageSize(label)
	return float32(size.width), float32(size.height)
}

func (origin previewResourceOrigin) loadMarkdownImage(destination string, renderer *workspaceSVGPreview,
	observe func(string, nativeImageVersion)) (mygoui.ImageSource, error) {
	source := destination
	encoded, wiki := strings.CutPrefix(destination, nativeWikiImageScheme)
	if wiki {
		encoded, _, _ = strings.Cut(encoded, "?")
		target, err := url.PathUnescape(encoded)
		if err != nil {
			return nil, err
		}
		source = target
	}
	bitmap, err := origin.loadImageBitmap(origin.imageCandidates(source, wiki), renderer, nil, observe)
	if err != nil {
		return nil, err
	}
	return bitmap, nil
}

func (origin previewResourceOrigin) imageCandidates(source string, wiki bool) []string {
	if wiki {
		return origin.previewWikiImageCandidates(source)
	}
	if relative, ok := workspace.ResolvePreviewImagePath(origin.note, source); ok {
		return []string{relative}
	}
	return nil
}

func (origin previewResourceOrigin) loadImageBitmap(candidates []string, renderer *workspaceSVGPreview,
	shrink func(w, h int) float32, observe func(string, nativeImageVersion)) (*mygoui.Bitmap, error) {
	for _, relative := range candidates {
		if !workspace.IsRasterImagePath(relative) {
			bitmap, version, err := renderer.load(origin.vault, relative, observe != nil)
			if observe != nil {
				observe(relative, version)
			}
			if err == nil {
				return bitmap, nil
			}
			continue
		}
		data, mime, version, err := readNativePreviewImage(origin.vault, relative, observe != nil)
		if observe != nil {
			observe(relative, version)
		}
		if err != nil {
			continue
		}
		var decode func([]byte, int) (image.Image, error)
		switch mime {
		case "image/png":
			decode = decodeVisualPNGPreview
		case "image/jpeg":
			decode = decodeVisualJPEGPreview
		}
		bitmap, err := mygoui.DecodeBitmapPreview(data, shrink, decode)
		if err == nil {
			return bitmap, nil
		}
	}
	return nil, fs.ErrNotExist
}
