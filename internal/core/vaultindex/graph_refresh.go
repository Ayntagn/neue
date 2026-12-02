package vaultindex

import (
	"maps"
	"slices"
	"strings"

	"cyberwriter/internal/core/workspace"
)

func (index *Index) refreshGraph(previous *Index, changes map[string]metadataNoteChange, structural bool) bool {
	tags := make(pathGroupChanges[string])
	backlinks := make(pathGroupChanges[string])
	refreshReferences := make(map[string]struct{})
	refreshEdges := make(map[string]struct{})
	nodesChanged := structural
	for relative, change := range changes {
		var oldTags, newTags []string
		var oldTargets, newTargets map[string]struct{}
		if change.before != nil {
			oldTags, oldTargets = change.before.graphTags, change.before.graphTargets
		}
		if change.after != nil {
			newTags, newTargets = change.after.graphTags, change.after.graphTargets
		}
		tagsChanged := !slices.Equal(oldTags, newTags)
		nodesChanged = nodesChanged || tagsChanged
		if tagsChanged || change.before == nil || change.after == nil || !change.before.entry.SameListingAttributes(change.after.entry) {
			for _, tag := range oldTags {
				tags.set(tag, relative, false)
			}
			for _, tag := range newTags {
				tags.set(tag, relative, true)
			}
		}
		name := graphNoteName(relative)
		if !maps.Equal(oldTargets, newTargets) {
			refreshReferences[name] = struct{}{}
			for target := range oldTargets {
				backlinks.set(target, relative, false)
			}
			for target := range newTargets {
				backlinks.set(target, relative, true)
			}
		}
		if change.before != nil && change.after != nil {
			continue
		}
		oldFirst, oldLast := previous.graphNameEndpoints(name)
		first, last := index.graphNameEndpoints(name)
		if oldFirst != first || oldLast != last {
			refreshEdges[name] = struct{}{}
		}
		if oldLast != last {
			for _, source := range previous.wikiBacklinks[name] {
				refreshReferences[graphNoteName(source)] = struct{}{}
				if len(refreshReferences) > maxMetadataDependents {
					return false
				}
			}
		}
	}
	index.wikiBacklinks = backlinks.apply(previous.wikiBacklinks)
	index.graph.Linked = len(index.wikiBacklinks)
	index.refreshGraphTagFiles(previous, tags)
	if nodesChanged {
		index.refreshGraphNotes(previous, changes, structural)
	}
	index.refreshGraphReferences(previous, refreshReferences, refreshEdges)
	return index.refreshGraphEdges(previous, refreshEdges, structural)
}

// The first path determines a basename group's drawing order. The last
// path is the canonical endpoint, even if an earlier note provides its links.
func (index *Index) graphNameEndpoints(name string) (first, last string) {
	group, exists := index.metadata.graphNames.groups[name]
	if !exists {
		return "", ""
	}
	return index.notes[group.first].entry.Path, index.notes[group.last].entry.Path
}

func (index *Index) refreshGraphTagFiles(previous *Index, tags pathGroupChanges[string]) {
	if len(tags) == 0 {
		return
	}
	index.graphTagFiles = maps.Clone(previous.graphTagFiles)
	countsChanged := false
	for tag, replacements := range tags {
		before := previous.graphTagFiles[tag]
		files := make([]workspace.Entry, 0, len(before)+len(replacements))
		for _, entry := range before {
			if _, changed := replacements[entry.Path]; !changed {
				files = append(files, entry)
			}
		}
		for relative, present := range replacements {
			if present {
				files = append(files, index.notes[index.byPath[relative]].entry)
			}
		}
		countsChanged = countsChanged || len(files) != len(before)
		if len(files) == 0 {
			delete(index.graphTagFiles, tag)
			continue
		}
		slices.SortFunc(files, func(a, b workspace.Entry) int { return strings.Compare(a.Path, b.Path) })
		index.graphTagFiles[tag] = files
	}
	if countsChanged {
		index.graph.Tags = graphTagCounts(index.graphTagFiles)
	}
}

func (index *Index) refreshGraphNotes(previous *Index, changes map[string]metadataNoteChange, structural bool) {
	if !structural {
		index.graph.Notes = slices.Clone(previous.graph.Notes)
		for relative, change := range changes {
			index.graph.Notes[index.byPath[relative]].Tags = change.after.graphTags
		}
		return
	}
	index.graph.Notes = make([]GraphNote, len(index.notes))
	for id, note := range index.notes {
		index.graph.Notes[id] = GraphNote{Path: note.entry.Path, Tags: note.graphTags}
	}
}

func (index *Index) refreshGraphReferences(previous *Index, refresh, refreshEdges map[string]struct{}) {
	changed := false
	for name := range refresh {
		references := index.graphReferences(index.metadata.graphNames, index.graphTargetsFrom(name))
		before := previous.wikiLinks[name]
		if slices.Equal(before, references) {
			continue
		}
		if !changed {
			index.wikiLinks = maps.Clone(previous.wikiLinks)
			changed = true
		}
		if len(references) == 0 {
			delete(index.wikiLinks, name)
		} else {
			index.wikiLinks[name] = references
		}
		index.graph.Links += len(references) - len(before)
		refreshEdges[name] = struct{}{}
	}
	index.graph.layoutTargets = nil
	if len(index.metadata.graphNames.duplicates) != 0 {
		index.graph.layoutTargets = index.wikiLinks
	}
}

func (index *Index) graphTargetsFrom(name string) map[string]struct{} {
	names := index.metadata.graphNames
	group, exists := names.groups[name]
	if !exists {
		return nil
	}
	if targets := index.notes[group.last].graphTargets; len(targets) != 0 {
		return targets
	}
	ids := names.duplicates[name]
	for at := len(ids) - 2; at >= 0; at-- {
		if targets := index.notes[ids[at]].graphTargets; len(targets) != 0 {
			return targets
		}
	}
	return nil
}

func (index *Index) refreshGraphEdges(previous *Index, dirty map[string]struct{}, structural bool) bool {
	if len(dirty) > maxMetadataDependents {
		return false
	}
	// Reciprocal links share one edge. Changing the first link can expose or
	// hide its counterpart, even though that other note wasn't written.
	refresh := maps.Clone(dirty)
	for name := range dirty {
		for _, snapshot := range []*Index{previous, index} {
			for _, target := range snapshot.wikiLinks[name] {
				if target.Path != "" && target.Name != name && graphReferencesName(snapshot.wikiLinks[target.Name], name) {
					refresh[target.Name] = struct{}{}
					if len(refresh) > maxMetadataDependents {
						return false
					}
				}
			}
		}
	}
	edgesChanged := false
	count := len(previous.graph.Edges)
	for name := range refresh {
		edges := index.graphEdgesFrom(name)
		old := previous.metadata.graphEdges[name]
		if slices.Equal(old, edges) {
			continue
		}
		if !edgesChanged {
			index.metadata.graphEdges = maps.Clone(previous.metadata.graphEdges)
			edgesChanged = true
		}
		if len(edges) == 0 {
			delete(index.metadata.graphEdges, name)
		} else {
			index.metadata.graphEdges[name] = edges
		}
		count += len(edges) - len(old)
	}
	if structural || edgesChanged {
		// Graph exposes dense note IDs and edges in snapshot order. Only the
		// edge groups above were recomputed. Rebase retained edges for display.
		index.graph.Edges = nil
		if count > 0 {
			index.graph.Edges = make([]GraphEdge, 0, count)
			for _, name := range index.metadata.graphNames.order {
				targets := index.metadata.graphEdges[name]
				if len(targets) == 0 {
					continue
				}
				from := index.metadata.graphNames.groups[name].last
				for _, target := range targets {
					index.graph.Edges = append(index.graph.Edges, GraphEdge{From: from, To: index.byPath[target]})
				}
			}
		}
	}
	return true
}

func (index *Index) graphEdgesFrom(name string) []string {
	first, _ := index.graphNameEndpoints(name)
	if first == "" {
		return nil
	}
	var edges []string
	for _, target := range index.wikiLinks[name] {
		if target.Path == "" || target.Name == name {
			continue
		}
		other, _ := index.graphNameEndpoints(target.Name)
		if other < first && graphReferencesName(index.wikiLinks[target.Name], name) {
			continue
		}
		edges = append(edges, target.Path)
	}
	return edges
}

func graphReferencesName(references []WikiLinkTarget, name string) bool {
	_, found := slices.BinarySearchFunc(references, name, func(target WikiLinkTarget, name string) int {
		return strings.Compare(target.Name, name)
	})
	return found
}
