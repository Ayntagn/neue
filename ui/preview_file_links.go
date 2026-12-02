package ui

import (
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui/markdown"
)

const previewFileScheme = "cyberwriter-file"

func previewFileDestination(relative, fragment string) string {
	if workspace.IsPDFPath(relative) {
		return previewPDFDestination(relative, linkedPDFPage(fragment))
	}
	query := url.Values{"path": {relative}}
	return (&url.URL{Scheme: previewFileScheme, Host: "open", RawQuery: query.Encode(), Fragment: fragment}).String()
}

func linkedPDFPage(fragment string) int {
	_, page, _ := splitWikiPDFTarget("#" + fragment)
	return page
}

func previewFileNavigation(raw string) (relative, fragment string, ok bool) {
	link, err := url.Parse(raw)
	if err != nil || link.Scheme != previewFileScheme || link.Host != "open" || link.User != nil ||
		link.Path != "" && link.Path != "/" {
		return "", "", false
	}
	query, err := url.ParseQuery(link.RawQuery)
	relative = query.Get("path")
	if err != nil || len(query) != 1 || len(query["path"]) != 1 ||
		!fs.ValidPath(relative) || strings.ContainsAny(relative, "\\\x00\r\n") {
		return "", "", false
	}
	return relative, link.Fragment, true
}

func (origin previewResourceOrigin) resolveLocalLink(target string) (relative, fragment string, ok bool) {
	if relative, fragment, ok := origin.vault.ResolveLinkedFile(origin.note, target); ok {
		return relative, fragment, true
	}
	if origin.index != nil {
		if relative, ok := origin.index.ResolveMarkdown(origin.note, target); ok {
			link, _ := url.Parse(strings.TrimSpace(target))
			return relative, link.Fragment, true
		}
	}
	return "", "", false
}

func (app *workspaceWindow) followLinkedFile(origin previewResourceOrigin, target string) bool {
	relative, fragment, ok := origin.vault.ResolveLinkedFile(origin.note, target)
	if ok {
		app.openLinkedFile(origin.vault, relative, fragment)
	}
	return ok
}

func (app *workspaceWindow) openLinkedFile(vault *workspace.Vault, relative, fragment string) {
	if app.modalOpen || vault == nil {
		return
	}
	info, err := vault.StatLinkedFile(relative)
	if err != nil {
		app.problem = fmt.Sprintf("Could not open %q. %v", relative, err)
		return
	}
	if workspace.IsPDFPath(relative) {
		app.openVaultPDFAt(vault, relative, linkedPDFPage(fragment))
		return
	}
	if vault == app.vault {
		switch {
		case workspace.IsMarkdownPath(relative):
			app.openNoteAt(relative, true, markdown.Slug(fragment))
			return
		case workspace.IsRasterImagePath(relative):
			app.openVaultImage(relative)
			return
		case !app.multiFile.active && (workspace.IsSourceTextPath(relative) || isDrawingPath(relative)):
			app.openVaultRow(relative, true)
			return
		}
	}
	absolute := filepath.Join(vault.RootPath(), filepath.FromSlash(relative))
	// Hand the OS only the locally resolved path. Check that it still names
	// the regular file observed through the pinned Vault directory.
	current, err := os.Lstat(absolute)
	if err != nil || !os.SameFile(info, current) {
		app.problem = fmt.Sprintf("Could not open %q. The file changed on disk.", relative)
		return
	}
	switch {
	case workspace.IsRasterImagePath(relative):
		app.openPickedImage(absolute)
	case workspace.IsMarkdownPath(relative) || !app.multiFile.active && (workspace.IsSourceTextPath(relative) || isDrawingPath(relative)):
		app.openPickedFile(absolute)
		if workspace.IsMarkdownPath(relative) && app.absoluteDocument(app.workspaceTab) == absolute {
			app.followPreviewAnchor(markdown.Slug(fragment))
		}
	case info.Mode().Perm()&0o111 == 0 && viewerAttachmentPath(relative):
		if err := mygo.Shell.OpenPath(absolute); err != nil {
			app.problem = fmt.Sprintf("Could not open %q. %v", relative, err)
		}
	default:
		mygo.Shell.ShowItemInFolder(absolute)
	}
}

// Unrecognized formats and launchers stay selectable in the file manager.
func viewerAttachmentPath(relative string) bool {
	if workspace.IsPreviewImagePath(relative) || workspace.IsPreviewMediaPath(relative) {
		return true
	}
	switch strings.ToLower(path.Ext(relative)) {
	case ".doc", ".docx", ".xls", ".xlsx", ".ppt", ".pptx", ".odt", ".ods", ".odp",
		".pages", ".numbers", ".key", ".epub", ".zip", ".7z", ".rar", ".tar", ".gz", ".bz2", ".xz",
		".heic", ".heif", ".bmp", ".tif", ".tiff", ".flac", ".aac", ".mov", ".mkv":
		return true
	}
	return false
}
