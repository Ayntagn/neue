package ui

import (
	"crypto/rand"
	"net/url"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui/markdown/parser"
)

const nativeWikiCreateURL = "cyberwriter-note://native-create/"

func (state *nativeMarkdownProjection) wikiNoteDestination(target string) string {
	origin := state.origin
	anchor := previewWikiNavigationAnchor(target)
	if strings.HasPrefix(target, "#") && anchor != "" {
		return (&url.URL{Fragment: anchor}).String()
	}
	if origin.vault == nil || origin.index == nil || origin.note == "" {
		return ""
	}
	if relative, ok := origin.index.Resolve(origin.note, target); ok {
		if dest := previewNoteURL(origin.note, relative, anchor); dest != "" {
			return dest
		}
		return "#"
	}
	if !unresolvedWikiNoteCanBeCreated(origin.index, target) {
		return ""
	}
	if state.missingNotes == nil {
		state.missingNotes = make(map[string]string)
	}
	destination := nativeWikiCreateURL + rand.Text()
	state.missingNotes[destination] = target
	return destination
}

func (reader *nativeMarkdownReader) followLink(app *workspaceWindow, tab *workspaceTab, destination string) {
	if app.modalOpen || !app.multiFile.active && app.workspaceTab != tab {
		return
	}
	origin := app.tabPreviewOrigin(tab)
	if origin.vault != reader.assets.vault || origin.note != reader.assets.note {
		return
	}
	if strings.HasPrefix(destination, "#") {
		if link, err := url.Parse(destination); err == nil && link.Fragment != "" {
			tab.previewAnchor = link.Fragment
			if app.win != nil {
				app.win.Invalidate()
			}
		}
		return
	}
	if relative, page, ok := previewPDFNavigation(destination); ok {
		if origin.vault != nil {
			app.openVaultPDFAt(origin.vault, relative, page)
		}
		return
	}
	if tab.storage == nil && origin.vault != nil && origin.vault == app.vault {
		if relative, anchor, _, ok := previewNoteNavigation(destination); ok {
			app.openNoteAt(relative, true, anchor)
			return
		}
		if target := reader.projection.missingNotes[destination]; target != "" && tab == app.workspaceTab {
			app.openOrCreateMissingWikiNote(origin.vault, origin.note, target)
			return
		}
	}
	if relative, fragment, ok := previewFileNavigation(destination); ok {
		app.openLinkedFile(origin.vault, relative, fragment)
		return
	}
	if app.followLinkedFile(origin, destination) {
		return
	}
	if app.multiFile.active {
		app.openMultiFileLink(tab, destination)
	} else {
		openPreviewExternalLink(destination)
	}
}

func (state *nativeMarkdownProjection) anchorBlock(doc *parser.Document, anchor string) int {
	if target, ok := strings.CutPrefix(anchor, previewOutlineAnchorPrefix); ok {
		line, err := strconv.Atoi(target)
		starts := previewLineStarts(doc.Source(), false)
		if err != nil || line <= 0 || line > len(starts) {
			return 0
		}
		start, end := starts[line-1], len(doc.Source())
		if line < len(starts) {
			end = starts[line]
		}
		for i := 1; i < doc.Len(); i++ {
			block := doc.Block(i)
			if block.Kind == parser.Heading && block.Start >= start && block.Start < end {
				return i
			}
		}
		return 0
	}
	if path, ok := strings.CutPrefix(anchor, wikiHeadingAnchorPrefix); ok {
		return wikiHeadingBlock(doc, path)
	}
	if offset, found := state.anchors[anchor]; found {
		for i := 1; i < doc.Len(); i++ {
			if doc.Block(i).Start == offset {
				return i
			}
		}
	}
	return 0
}

// Blank out valid marker text while keeping its original byte offsets for
// copying. Detached markers point to the preceding list, table, or quote.
func nativeWikiBlockAnchors(source string, extensions parser.Extensions) (string, map[string]int) {
	if !strings.HasPrefix(source, "^") && !strings.Contains(source, " ^") &&
		!strings.Contains(source, "\n^") && !strings.Contains(source, "\t^") && !strings.Contains(source, "\r^") {
		return source, nil
	}
	doc := parser.New(extensions)
	doc.Set(source)
	var rendered []byte
	var anchors map[string]int
	var previousRoot, root int
	for i := 1; i < doc.Len(); i++ {
		block := doc.Block(i)
		if block.Parent == 0 {
			previousRoot, root = root, i
		}
		marker := readWikiBlockMarker(doc, i)
		if marker.id == "" {
			continue
		}
		offset := block.Start
		if marker.inline < 0 {
			if previousRoot == 0 || !wikiHasDetachedMarker(doc.Block(previousRoot)) {
				continue
			}
			offset = doc.Block(previousRoot).Start
		}
		if rendered == nil {
			rendered = []byte(source)
			anchors = make(map[string]int)
		}
		anchor := "^" + marker.id
		if _, exists := anchors[anchor]; !exists {
			anchors[anchor] = offset
		}
		for j := marker.start; j < marker.start+len(anchor); j++ {
			rendered[j] = ' '
		}
	}
	if rendered == nil {
		return source, nil
	}
	return string(rendered), anchors
}
