package ui

import (
	"encoding/base64"
	"fmt"
	"html"
	"image"
	"io"
	"math"
	"strconv"
	"strings"

	"cyberwriter/ui/wysiwyg"
)

func (m *previewMarkup) writeTransformedFigure(src, alt, caption, title, anchor string, transform wysiwyg.ImageTransform, size previewImageSize) {
	m.writeTransformedImage(src, alt, caption, title, anchor, transform, size, false)
}

func (m *previewMarkup) writeTransformedInlineImage(src, alt, title string, transform wysiwyg.ImageTransform, size previewImageSize) {
	m.writeTransformedImage(src, alt, "", title, "", transform, size, true)
}

func (m *previewMarkup) writeTransformedImage(src, alt, caption, title, anchor string, transform wysiwyg.ImageTransform, size previewImageSize, inline bool) {
	frame := size.width > 0 && size.height > 0
	naturalW, naturalH, ok := size.width, size.height, frame
	if !frame && m.isPreviewSVG(src) {
		if !inline {
			fmt.Fprintf(&m.out, `<figure class="md-figure"%s>`, anchor)
		}
		m.writeDeferredSVGImage(src, alt, title, transform, inline)
		if !inline {
			if caption != "" {
				m.writeFigureCaption(caption)
			}
			m.out.WriteString("</figure>")
		}
		return
	}
	if !frame {
		naturalW, naturalH, ok = m.imageDimensions(src)
	}
	if !ok {
		if inline {
			m.writeSizedImage(src, alt, title, size)
		} else if caption != "" {
			m.writeCaptionedFigure(src, alt, caption, title, anchor)
		} else {
			if src == "" {
				src = "data:,"
			}
			fmt.Fprintf(&m.out, "<p%s>", anchor)
			m.writeImage(src, alt, title, 0)
			m.out.WriteString("</p>")
		}
		return
	}

	width, height := transform.DisplaySize(float64(naturalW), float64(naturalH), math.Inf(1))
	orientedW, orientedH := naturalW, naturalH
	if transform.SwapsAxes() {
		orientedW, orientedH = naturalH, naturalW
	}
	widthCSS := strconv.FormatFloat(width, 'f', -1, 64)
	imagePercent := 100 * float64(naturalW) / float64(orientedW)
	var boxStyle, imageStyle string
	if frame {
		heightCSS := strconv.FormatFloat(height, 'f', -1, 64)
		boxStyle = "height:" + heightCSS + "px;container-type:inline-size"
		imageStyle = "width:100%;height:100%;object-fit:fill"
		if transform.SwapsAxes() {
			// The pre-rotation bitmap's height becomes the fitted frame width.
			imageStyle = "width:" + heightCSS + "px;height:" + widthCSS + "px;height:100cqw;object-fit:fill"
		}
	} else {
		boxStyle = fmt.Sprintf("aspect-ratio:%d/%d", orientedW, orientedH)
		imageStyle = fmt.Sprintf("width:%g%%;height:auto", imagePercent)
	}

	if inline {
		fmt.Fprintf(&m.out, `<span class="md-inline-image" style="display:inline-block;vertical-align:middle;position:relative;overflow:hidden;width:min(100%%,%spx);%s">`,
			widthCSS, boxStyle)
	} else {
		fmt.Fprintf(&m.out, `<figure class="md-figure"%s><span style="display:block;position:relative;overflow:hidden;margin-inline:auto;width:min(100%%,%spx);%s">`,
			anchor, widthCSS, boxStyle)
	}
	fmt.Fprintf(&m.out, `<img src="%s" alt="%s" style="position:absolute;left:50%%;top:50%%;%s;max-width:none;transform:translate(-50%%,-50%%) rotate(%ddeg)"`,
		src, html.EscapeString(alt), imageStyle, transform.Rotation)
	if title != "" {
		fmt.Fprintf(&m.out, ` title="%s"`, html.EscapeString(title))
	}
	m.out.WriteString("></span>")
	if !inline {
		if caption != "" {
			m.writeFigureCaption(caption)
		}
		m.out.WriteString("</figure>")
	}
}

func previewImageDimensions(src string) (width, height int, ok bool) {
	mime, encoded, found := strings.Cut(src, ",")
	if !found || !strings.HasPrefix(mime, "data:image/") || !strings.HasSuffix(mime, ";base64") {
		return 0, 0, false
	}
	return previewRasterDimensions(func() io.Reader {
		return base64.NewDecoder(base64.StdEncoding, strings.NewReader(encoded))
	})
}

func previewRasterDimensions(open func() io.Reader) (width, height int, ok bool) {
	config, format, err := image.DecodeConfig(open())
	if err != nil || config.Width <= 0 || config.Height <= 0 {
		return 0, 0, false
	}
	// Both the browser and MyGo apply JPEG orientation when showing the
	// bitmap. DecodeConfig supplies the encoded axes for the same image.
	if format == "jpeg" && jpegOrientationSwapsAxes(open()) {
		return config.Height, config.Width, true
	}
	return config.Width, config.Height, true
}
