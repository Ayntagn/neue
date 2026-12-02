package ui

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"

	"cyberwriter/ui/wysiwyg"
)

const previewSVGTransformMarker = "data-cw-svg-transform="

//go:embed preview_svg_transform.js
var previewSVGTransformScript string

var previewSVGTransformJS = "\nconst previewSVGMaxSide = " + strconv.Itoa(svgPreviewMaxSide) +
	";\nconst previewSVGMaxPixels = " + strconv.Itoa(svgPreviewMaxPixels) + ";\n" + previewSVGTransformScript

func (m *previewMarkup) isPreviewSVG(src string) bool {
	if route, owned := strings.CutPrefix(src, previewImageOrigin); owned && m.resources != nil && m.resources.fileImages != nil {
		return m.resources.fileImages.routes[route].svg
	}
	return strings.HasPrefix(src, "data:image/svg+xml;base64,")
}

// Keep an ordinary image visible if the viewer cannot run the transform.
func (m *previewMarkup) writeDeferredSVGImage(src, alt, title string, transform wysiwyg.ImageTransform, inline bool) {
	m.out.WriteString("<span ")
	if inline {
		m.out.WriteString(`class="md-inline-image" `)
	}
	fmt.Fprintf(&m.out, `%s"%g %d">`, previewSVGTransformMarker, transform.Ratio, transform.Rotation)
	m.writeImage(src, alt, title, 0)
	m.out.WriteString("</span>")
}
