package ui

import "cyberwriter/internal/core/workspace"

type previewImageSize struct {
	width, height int
}

func parsePreviewImageSize(text string) previewImageSize {
	width, height := workspace.ParseImageSize(text)
	return previewImageSize{width: width, height: height}
}
