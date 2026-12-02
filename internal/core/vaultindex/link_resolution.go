package vaultindex

import (
	"net/url"
	"path"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
)

type linkLookupKind uint8

const (
	lookupPath linkLookupKind = iota + 1
	lookupStem
	lookupBasename
	lookupShortName
)

// A lookup identifies the exact candidate group examined by the resolver.
// Remembering failed lookups lets an added note resolve an existing link.
type linkLookup struct {
	kind linkLookupKind
	name string
}

func notePathLookups(relative string) [4]linkLookup {
	base := path.Base(relative)
	return [4]linkLookup{
		{lookupPath, relative}, {lookupStem, markdownStem(relative)},
		{lookupBasename, base}, {lookupShortName, markdownStem(base)},
	}
}

// Resolve resolves a Wikilink target with an optional extension, heading or
// display alias. A bare name first matches the source folder, then a unique
// Vault-wide name. Explicit paths are relative to the Vault, or to the source
// folder if prefixed by ./ or ../.
func (index *Index) Resolve(source, target string) (string, bool) {
	first, fallback := wikiLinkLookups(source, target)
	return index.resolveLookups(first, fallback, nil)
}

func wikiLinkLookups(source, target string) (first, fallback linkLookup) {
	target = strings.TrimSpace(target)
	if strings.HasPrefix(target, "[[") || strings.HasPrefix(target, "![[") {
		links := Wikilinks(target)
		if len(links) != 1 || links[0].Start != 0 || links[0].End != len(target) {
			return first, fallback
		}
		target = links[0].Target
	} else {
		target, _ = wikiTargetAndLabel(target)
	}
	name, _, hasHeading := strings.Cut(target, "#")
	name = strings.TrimSpace(name)
	if name == "" {
		if hasHeading {
			first = linkLookup{lookupPath, source}
		}
		return first, fallback
	}
	if strings.HasSuffix(name, "/") {
		return first, fallback
	}
	switch {
	case strings.HasPrefix(name, "./"), strings.HasPrefix(name, "../"):
		return notePathLookup(path.Join(path.Dir(source), name)), fallback
	case strings.Contains(name, "/"):
		return notePathLookup(name), fallback
	}
	if source != "" {
		first = notePathLookup(path.Join(path.Dir(source), name))
	}
	fallback = linkLookup{lookupShortName, name}
	if workspace.IsMarkdownPath(name) {
		fallback.kind = lookupBasename
	}
	return first, fallback
}

// ResolveMarkdown resolves a relative Markdown URL against the source folder.
// Its URL path is decoded and must identify a note already in the index.
func (index *Index) ResolveMarkdown(source, destination string) (string, bool) {
	return index.resolveLookups(markdownLinkLookup(source, destination), linkLookup{}, nil)
}

func markdownLinkLookup(source, destination string) linkLookup {
	destination = strings.TrimSpace(destination)
	target, err := url.Parse(destination)
	if err != nil || target.IsAbs() || target.Host != "" ||
		strings.HasPrefix(target.Path, "/") || strings.HasSuffix(target.Path, "/") {
		return linkLookup{}
	}
	if target.Path == "" {
		if strings.HasPrefix(destination, "#") {
			return linkLookup{lookupPath, source}
		}
		return linkLookup{}
	}
	return notePathLookup(path.Join(path.Dir(source), target.Path))
}

func notePathLookup(relative string) linkLookup {
	relative = path.Clean(relative)
	if workspace.IsMarkdownPath(relative) {
		return linkLookup{lookupPath, relative}
	}
	return linkLookup{lookupStem, relative}
}

func (index *Index) resolveLookups(first, fallback linkLookup, record func(linkLookup)) (string, bool) {
	if record != nil && first.kind != 0 {
		record(first)
	}
	if target, ok := index.lookupNote(first); ok {
		return target, true
	}
	if record != nil && fallback.kind != 0 {
		record(fallback)
	}
	return index.lookupNote(fallback)
}

func (index *Index) lookupNote(lookup linkLookup) (string, bool) {
	switch lookup.kind {
	case lookupPath:
		if _, ok := index.byPath[lookup.name]; ok {
			return lookup.name, true
		}
	case lookupStem:
		if matches := index.byStem[lookup.name]; len(matches) == 1 {
			return index.notes[matches[0]].entry.Path, true
		}
	case lookupShortName:
		if matches := index.byName[lookup.name]; len(matches) == 1 {
			return index.notes[matches[0]].entry.Path, true
		}
	case lookupBasename:
		var match string
		for _, id := range index.byName[markdownStem(lookup.name)] {
			relative := index.notes[id].entry.Path
			if path.Base(relative) != lookup.name {
				continue
			}
			if match != "" {
				return "", false
			}
			match = relative
		}
		return match, match != ""
	}
	return "", false
}

func (index *Index) resolveNoteLinks(note *note, record func(linkLookup)) []string {
	var targets []string
	source := note.entry.Path
	for _, link := range note.links {
		var first, fallback linkLookup
		if link.markdown {
			first = markdownLinkLookup(source, link.target)
		} else {
			first, fallback = wikiLinkLookups(source, link.target)
		}
		if target, ok := index.resolveLookups(first, fallback, record); ok && target != source {
			targets = append(targets, target)
		}
	}
	slices.Sort(targets)
	return slices.Compact(targets)
}
