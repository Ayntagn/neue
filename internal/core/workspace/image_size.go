package workspace

import (
	"strconv"
	"strings"
)

// ParseImageSize reads a positive width or a width and height separated by x.
// A zero width leaves the label available as alt text or a caption.
func ParseImageSize(text string) (width, height int) {
	widthText, heightText, hasHeight := strings.Cut(strings.TrimSpace(text), "x")
	width = imageSizeDimension(widthText)
	if width == 0 {
		return 0, 0
	}
	if hasHeight {
		height = imageSizeDimension(heightText)
		if height == 0 {
			return 0, 0
		}
	}
	return width, height
}

// ParseWikiImageLabel reads a size on its own or after an alias and a pipe.
// A label without a recognized size is returned unchanged.
func ParseWikiImageLabel(label string) (alias string, width, height int) {
	size := label
	if pipe := strings.LastIndexByte(label, '|'); pipe >= 0 {
		// GFM tables escape the separator to keep it in the same cell.
		alias, size = strings.TrimSpace(strings.TrimSuffix(label[:pipe], "\\")), label[pipe+1:]
	}
	width, height = ParseImageSize(size)
	if width == 0 {
		return label, 0, 0
	}
	return alias, width, height
}

func imageSizeDimension(text string) int {
	if text == "" || strings.Trim(text, "0123456789") != "" {
		return 0
	}
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return value
}
