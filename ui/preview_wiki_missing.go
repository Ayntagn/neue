package ui

import (
	"errors"
	"fmt"
	"html"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"unicode"

	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
)

const previewMissingWikiNoteCSS = `
  .wikilink.is-unresolved { opacity: .72; text-decoration-style: dashed; }
  @media (prefers-contrast: more) { .wikilink.is-unresolved { opacity: 1; } }
`

var errMissingWikiNoteInUse = errors.New("A note with that name already exists.")

type previewMissingWikiNoteFrame struct {
	// Match the complete link target to its originating note, including embeds.
	sources map[string]string
}

func (m *previewMarkup) writeMissingWikiNote(link vaultindex.Wikilink) bool {
	res := m.resources
	if link.Embed || res.index == nil || res.vault == nil {
		return false
	}
	if !unresolvedWikiNoteCanBeCreated(res.index, link.Target) {
		return false
	}
	label := html.EscapeString(link.Label)
	if res.missingWikiNotes == nil {
		fmt.Fprintf(&m.out, `<span class="wikilink is-unresolved">%s</span>`, label)
		return true
	}
	frame := res.missingWikiNotes
	if frame.sources == nil {
		frame.sources = make(map[string]string)
	}
	if earlier, seen := frame.sources[link.Target]; !seen {
		frame.sources[link.Target] = m.relative
	} else if earlier != m.relative {
		// Shared targets in different embeds have no single source folder.
		frame.sources[link.Target] = ""
	}
	dest := (&url.URL{Scheme: previewNoteScheme, Host: "create", RawQuery: url.Values{"name": {link.Target}}.Encode()}).String()
	fmt.Fprintf(&m.out, `<a class="wikilink is-unresolved" href="%s">%s</a>`, html.EscapeString(dest), label)
	return true
}

func unresolvedWikiNoteCanBeCreated(index *vaultindex.Index, target string) bool {
	name, _ := missingWikiNoteParts(target)
	if index == nil || name == "" {
		return false
	}
	if strings.ContainsRune(name, '/') {
		return !index.HasNotePath(name)
	}
	return !index.HasNoteName(name)
}

func missingWikiNoteParts(target string) (name, section string) {
	name, section, heading := strings.Cut(target, "#")
	name, section = strings.TrimSpace(name), strings.TrimSpace(section)
	if !validMissingWikiNoteTarget(name) {
		return "", ""
	}
	if heading && (section == "" || strings.HasPrefix(section, "^") || strings.ContainsFunc(section, unicode.IsControl)) {
		return "", ""
	}
	return name, section
}

func validMissingWikiNoteTarget(target string) bool {
	if !fs.ValidPath(target) {
		return false
	}
	for component := range strings.SplitSeq(target, "/") {
		if strings.HasPrefix(component, ".") || strings.HasSuffix(component, ".") || strings.TrimSpace(component) != component ||
			strings.ContainsAny(component, `\:#^[]?*"<>|`) || strings.ContainsFunc(component, unicode.IsControl) {
			return false
		}
	}
	ext := path.Ext(target)
	if ext != "" && !workspace.IsMarkdownPath(target) {
		return false
	}
	stem := strings.TrimSuffix(path.Base(target), ext)
	if strings.TrimSpace(stem) != stem || strings.HasSuffix(stem, ".") {
		return false
	}
	_, err := filepath.Localize(markdownFilename(target))
	return err == nil
}

func (p *workspacePreview) handleMissingWikiNoteNavigation(app *workspaceWindow, view *previewViewport, target string) bool {
	link, err := url.Parse(target)
	if err != nil || link.Scheme != previewNoteScheme || link.Host != "create" {
		return false
	}
	if link.User != nil || link.Path != "" && link.Path != "/" || link.Fragment != "" {
		return true
	}
	query, err := url.ParseQuery(link.RawQuery)
	wikiTarget := query.Get("name")
	name, _ := missingWikiNoteParts(wikiTarget)
	if err != nil || len(query) != 1 || len(query["name"]) != 1 || name == "" {
		return true
	}
	win, vault, tab, document := app.win, p.linkVault, p.tab, p.document
	if vault == nil {
		return true
	}
	win.Update(func() {
		source, permitted := p.missingWikiNotes[wikiTarget]
		if !permitted || win.IsDestroyed() || view.IsDestroyed() || p.view != view || !p.ready || p.document != document ||
			app.workspaceTab != tab || p.draft != app.draft || p.path != app.document.Path || app.modalOpen ||
			app.vault != vault || app.previewOrigin().vault != vault || app.previewDocumentType() != documentMarkdown {
			return
		}
		app.openOrCreateMissingWikiNote(vault, source, wikiTarget)
	})
	return true
}

func (app *workspaceWindow) openOrCreateMissingWikiNote(vault *workspace.Vault, source, target string) {
	existing, created, err := findOrCreateMissingWikiNote(vault, app.index.data, source, target)
	switch {
	case err != nil:
		name, _ := missingWikiNoteParts(target)
		app.problem = fmt.Sprintf("Could not create %q. %v", name, err)
	case existing != "":
		app.openNoteAt(existing, true, previewWikiNavigationAnchor(target))
	case created.Path != "":
		app.openCreatedNote(created)
	}
}

func findOrCreateMissingWikiNote(vault *workspace.Vault, index *vaultindex.Index, source, target string) (string, workspace.Document, error) {
	var none workspace.Document
	name, _ := missingWikiNoteParts(target)
	if vault == nil || index == nil || name == "" {
		return "", none, nil
	}
	if strings.ContainsRune(name, '/') {
		existing, err := existingWikiNotePath(vault, name)
		if existing != "" || err != nil {
			return existing, none, err
		}
		return createMissingWikiNote(vault, markdownFilename(name))
	}
	if existing, ok := index.Resolve(source, name); ok {
		return existing, none, nil
	}
	if index.HasNoteName(name) {
		return "", none, errMissingWikiNoteInUse
	}
	// The preview's index can lag filesystem changes. Check names again at
	// activation time, including case variants that might collide on disk.
	entries, err := vault.Entries()
	if err != nil {
		return "", none, err
	}
	stem := strings.TrimSuffix(name, path.Ext(name))
	existing, ambiguous := matchMissingWikiNoteStem(entries, stem)
	if ambiguous {
		return "", none, errMissingWikiNoteInUse
	}
	if existing != "" {
		base := path.Base(existing)
		if base == name || path.Ext(name) == "" && strings.TrimSuffix(base, path.Ext(base)) == name {
			return existing, none, nil
		}
		return "", none, errMissingWikiNoteInUse
	}

	return createMissingWikiNote(vault, markdownFilename(name))
}

func existingWikiNotePath(vault *workspace.Vault, target string) (string, error) {
	candidate := target
	if !workspace.IsMarkdownPath(target) {
		entries, err := vault.TerminalEntries(path.Dir(target), 0)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		candidate = ""
		stem := path.Base(target)
		for _, entry := range entries {
			if entry.IsDir || !workspace.IsMarkdownPath(entry.Name) || strings.TrimSuffix(entry.Name, path.Ext(entry.Name)) != stem {
				continue
			}
			if candidate != "" {
				return "", errMissingWikiNoteInUse
			}
			candidate = entry.Path
		}
		if candidate == "" {
			return "", nil
		}
	}
	info, err := vault.StatEntry(candidate)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is a Vault directory", candidate)
	}
	return candidate, nil
}

func createMissingWikiNote(vault *workspace.Vault, name string) (string, workspace.Document, error) {
	create := vault.CreateDocument
	if strings.ContainsRune(name, '/') {
		create = vault.CreateTextDocument
	}
	created, err := create(name, "")
	if errors.Is(err, fs.ErrExist) {
		if info, statErr := vault.StatEntry(name); statErr == nil && info.Mode().IsRegular() {
			return name, workspace.Document{}, nil
		}
	}
	return "", created, err
}

func matchMissingWikiNoteStem(entries []workspace.Entry, stem string) (match string, ambiguous bool) {
	for _, entry := range entries {
		var found string
		if entry.IsDir {
			var multiple bool
			found, multiple = matchMissingWikiNoteStem(entry.Children, stem)
			if multiple {
				return "", true
			}
		} else if workspace.IsMarkdownPath(entry.Name) && strings.EqualFold(strings.TrimSuffix(entry.Name, path.Ext(entry.Name)), stem) {
			found = entry.Path
		}
		if found == "" {
			continue
		}
		if match != "" {
			return "", true
		}
		match = found
	}
	return match, false
}
