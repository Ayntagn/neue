package workspace

import (
	"fmt"
	"strings"
)

const markdownBOM = "\ufeff"

// ReadDocumentFrontmatter returns the frontmatter of a saved Markdown note.
// A short prefix check skips body reads for documents without an opening marker.
func (v *Vault) ReadDocumentFrontmatter(relative string) (string, error) {
	if !IsMarkdownPath(relative) {
		return "", fmt.Errorf("invalid Vault note path %q", relative)
	}
	name, err := lifecyclePath(relative)
	if err != nil {
		return "", err
	}
	const markerLength = len("---")
	head, _, err := readRegularFilePrefix(v.root, name, int64(len(markdownBOM)+markerLength))
	if err != nil {
		return "", err
	}
	start := strings.TrimPrefix(string(head), markdownBOM)
	if len(start) < markerLength || !isFrontmatterMarker(start[:markerLength]) {
		return "", nil
	}
	doc, err := v.ReadDocument(relative)
	if err != nil {
		return "", err
	}
	prefix, _, _ := SplitFrontmatter(doc.Text)
	if prefix == markdownBOM {
		return "", nil
	}
	return strings.Clone(prefix), nil
}

func isFrontmatterMarker(marker string) bool {
	return marker == "---" || marker == "+++"
}

// SplitFrontmatter returns the preserved prefix, its YAML or TOML text, and the body.
func SplitFrontmatter(source string) (prefix, properties, body string) {
	body = strings.TrimPrefix(source, markdownBOM)
	bom := source[:len(source)-len(body)]
	open, rest, more := strings.Cut(body, "\n")
	marker := strings.TrimRight(open, " \t\r")
	if !more || !isFrontmatterMarker(marker) {
		return bom, "", body
	}
	for tail := rest; tail != ""; {
		line, next, _ := strings.Cut(tail, "\n")
		end := strings.TrimRight(line, " \t\r")
		if end == marker || (marker == "---" && end == "...") {
			return source[:len(source)-len(next)], rest[:len(rest)-len(tail)], next
		}
		tail = next
	}
	return bom, "", body
}
