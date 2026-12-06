// Package vaultindex indexes saved Markdown notes in an open Vault.
package vaultindex

import (
	"errors"
	"path"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"unique"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Index is a read-only snapshot. A caller can rebuild and replace it when the
// Vault changes.
type Index struct {
	vault         *workspace.Vault
	retainBody    bool
	notes         []note
	byPath        map[string]int
	byStem        map[string][]int
	byName        map[string][]int
	incoming      map[string][]string
	outgoing      map[string][]string
	graph         Graph
	graphTagFiles map[string][]workspace.Entry
	wikiLinks     map[string][]WikiLinkTarget
	wikiBacklinks map[string][]string
	metadata      *metadataRefreshState
}

type note struct {
	entry        workspace.Entry
	stamp        workspace.IndexedNoteStamp
	lowerPath    string
	lowerBody    string
	tags         []string
	graphTags    []string
	graphTargets []string
	properties   map[string]workspace.Property
	links        []noteLink
}

// Edge is one directed relationship between two Vault-relative note paths.
type Edge struct {
	Source string
	Target string
}

// Build reads notes from entries, or lists the Vault when entries is nil.
// A note with unreadable content is still available by name and path.
func Build(vault *workspace.Vault, entries []workspace.Entry) (*Index, error) {
	return build(vault, entries, nil)
}

func build(vault *workspace.Vault, entries []workspace.Entry, readNote func(workspace.Document)) (*Index, error) {
	return buildSnapshot(vault, entries, nil, readNote, true)
}

// Refresh builds the next read-only snapshot, reusing parsed notes whose
// on-disk identity and change time are unchanged. New paths still participate
// in resolving links from every note.
func (previous *Index) Refresh(vault *workspace.Vault, entries []workspace.Entry) (*Index, error) {
	return buildSnapshot(vault, entries, previous, nil, true)
}

// RefreshMetadata builds a workspace snapshot for links, tags, properties,
// and the graph. SearchSidebar reads saved body text as needed. A nil
// receiver builds the first snapshot.
func (previous *Index) RefreshMetadata(vault *workspace.Vault, entries []workspace.Entry) (*Index, error) {
	return buildSnapshot(vault, entries, previous, nil, false)
}

func buildSnapshot(vault *workspace.Vault, entries []workspace.Entry, previous *Index, readNote func(workspace.Document), retainBody bool) (*Index, error) {
	if vault == nil {
		return nil, errors.New("open a Vault before indexing")
	}
	if entries == nil {
		var err error
		entries, err = vault.Entries()
		if err != nil {
			return nil, err
		}
	}
	index := &Index{vault: vault, retainBody: retainBody, notes: collectNotes(make([]note, 0, countNotes(entries)), entries)}
	if previous != nil && (previous.vault != vault || previous.retainBody != retainBody) {
		previous = nil
	}
	slices.SortFunc(index.notes, func(a, b note) int {
		return strings.Compare(a.entry.Path, b.entry.Path)
	})
	same := previous != nil && len(index.notes) == len(previous.notes)
	versioned := !retainBody && vault.HasIndexedTextVersions()
	if readNote == nil && len(index.notes) >= 64 {
		workers := min(runtime.GOMAXPROCS(0), 6)
		if workers < 1 {
			workers = 1
		}
		var nextID atomic.Int64
		var sameBits atomic.Bool
		sameBits.Store(same)
		var versionedBits atomic.Bool
		versionedBits.Store(versioned)
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				doc := parser.New(parser.GFM | parser.ExtFootnotes | parser.ExtMath | parser.ExtDollarMath)
				defer doc.Set("")
				localSame := true
				localVersioned := true
				for {
					id := int(nextID.Add(1) - 1)
					if id >= len(index.notes) {
						break
					}
					current := &index.notes[id]
					var old *note
					if previous != nil {
						if from, ok := previous.byPath[current.entry.Path]; ok {
							old = &previous.notes[from]
						}
					}
					if current.loadWithParser(doc, vault, old, nil, retainBody) {
						localSame = localSame && current.entry.SameListingAttributes(old.entry)
					} else {
						localSame = false
					}
					localVersioned = localVersioned && current.stamp != (workspace.IndexedNoteStamp{})
				}
				if !localSame {
					sameBits.Store(false)
				}
				if !localVersioned {
					versionedBits.Store(false)
				}
			}()
		}
		wg.Wait()
		same = sameBits.Load()
		versioned = versionedBits.Load()
	} else {
		doc := parser.New(parser.GFM | parser.ExtFootnotes | parser.ExtMath | parser.ExtDollarMath)
		defer doc.Set("")
		for id := range index.notes {
			current := &index.notes[id]
			var old *note
			if previous != nil {
				if from, ok := previous.byPath[current.entry.Path]; ok {
					old = &previous.notes[from]
				}
			}
			if current.loadWithParser(doc, vault, old, readNote, retainBody) {
				same = same && current.entry.SameListingAttributes(old.entry)
			} else {
				same = false
			}
			versioned = versioned && current.stamp != (workspace.IndexedNoteStamp{})
		}
	}
	if same {
		return previous, nil
	}
	if versioned {
		index.metadata = &metadataRefreshState{}
	}
	index.buildLookups()
	index.buildRelationships()
	return index, nil
}

func (n *note) load(vault *workspace.Vault, old *note, readNote func(workspace.Document), retainBody bool) (reused bool) {
	return n.loadWithParser(nil, vault, old, readNote, retainBody)
}

func (n *note) loadWithParser(doc *parser.Document, vault *workspace.Vault, old *note, readNote func(workspace.Document), retainBody bool) (reused bool) {
	source := n.entry.Path
	var text string
	if readNote != nil {
		document, err := vault.ReadDocument(source)
		if err != nil {
			return false
		}
		readNote(document)
		text = document.Text
	} else {
		var stamp workspace.IndexedNoteStamp
		if old != nil {
			stamp = old.stamp
		}
		content, currentStamp, unchanged, err := vault.ReadIndexedNote(source, stamp)
		if err != nil {
			return false
		}
		if unchanged {
			entry := n.entry
			*n = *old
			n.entry = entry
			return true
		}
		text, n.stamp = content, currentStamp
	}
	n.graphTargets = collectGraphTargets(text)
	_, properties, body := workspace.SplitFrontmatter(text)
	if properties != "" {
		if parsed, err := workspace.ReadProperties(text); err == nil && len(parsed.Rows) > 0 {
			n.properties = make(map[string]workspace.Property, len(parsed.Rows))
			for _, property := range parsed.Rows {
				key := internString(strings.ToLower(property.Key))
				n.properties[key] = internProperty(property)
			}
		}
	}
	n.graphTags = collectGraphTags(text, properties)
	if retainBody {
		n.lowerBody = strings.ToLower(body)
	}
	metadata := parseMetadataWithParser(doc, properties, body)
	n.tags = metadata.tags
	n.links = metadata.links
	if len(n.links) > 0 {
		// Retain each target only once and detach it from the source buffer.
		slices.SortFunc(n.links, func(a, b noteLink) int {
			if a.markdown != b.markdown {
				if a.markdown {
					return 1
				}
				return -1
			}
			return strings.Compare(a.target, b.target)
		})
		n.links = slices.Clone(slices.Compact(n.links))
		for at := range n.links {
			n.links[at].target = internString(n.links[at].target)
		}
	}
	return false
}

func (index *Index) buildLookups() {
	n := len(index.notes)
	index.byPath = make(map[string]int, n)
	index.byStem = make(map[string][]int, n)
	index.byName = make(map[string][]int, n)
	// Pack single-element lookup slices into two contiguous slabs instead of
	// allocating ~2N tiny 1-element []int slices on the heap.
	stemSlab := make([]int, n)
	nameSlab := make([]int, n)
	for id, note := range index.notes {
		relative := note.entry.Path
		stem := markdownStem(relative)
		name := markdownStem(path.Base(relative))
		index.byPath[relative] = id
		if cur, exists := index.byStem[stem]; !exists {
			stemSlab[id] = id
			index.byStem[stem] = stemSlab[id : id+1 : id+1]
		} else {
			index.byStem[stem] = append(cur, id)
		}
		if cur, exists := index.byName[name]; !exists {
			nameSlab[id] = id
			index.byName[name] = nameSlab[id : id+1 : id+1]
		} else {
			index.byName[name] = append(cur, id)
		}
	}
}

func (index *Index) buildRelationships() {
	index.incoming = make(map[string][]string)
	index.outgoing = make(map[string][]string)
	index.wikiBacklinks = make(map[string][]string)
	var dependents map[linkLookup][]string
	if index.metadata != nil {
		dependents = make(map[linkLookup][]string)
		index.metadata.dependents = dependents
	}
	graphLinks := make(map[string][]string)
	for id := range index.notes {
		note := &index.notes[id]
		source := note.entry.Path
		if len(note.graphTargets) > 0 {
			graphLinks[graphNoteName(source)] = note.graphTargets
			for _, target := range note.graphTargets {
				index.wikiBacklinks[target] = append(index.wikiBacklinks[target], source)
			}
		}
		var record func(linkLookup)
		if dependents != nil {
			record = func(lookup linkLookup) {
				paths := dependents[lookup]
				if len(paths) == 0 || paths[len(paths)-1] != source {
					dependents[lookup] = append(paths, source)
				}
			}
		}
		targets := index.resolveNoteLinks(note, record)
		if len(targets) > 0 {
			index.outgoing[source] = targets
		}
		for _, target := range targets {
			index.incoming[target] = append(index.incoming[target], source)
		}
		if note.stamp == (workspace.IndexedNoteStamp{}) {
			note.links = nil
		}
	}
	for k, v := range index.incoming {
		index.incoming[k] = slices.Clip(v)
	}
	for k, v := range index.outgoing {
		index.outgoing[k] = slices.Clip(v)
	}
	for k, v := range index.wikiBacklinks {
		index.wikiBacklinks[k] = slices.Clip(v)
	}
	index.graph = index.buildGraph(graphLinks)
}

func internString(s string) string {
	if s == "" {
		return ""
	}
	return unique.Make(strings.Clone(s)).Value()
}

func internProperty(p workspace.Property) workspace.Property {
	p.Key = internString(p.Key)
	if len(p.Text) <= 64 {
		p.Text = internString(p.Text)
	} else {
		p.Text = strings.Clone(p.Text)
	}
	if len(p.Items) > 0 {
		items := make([]workspace.Property, len(p.Items))
		for i, item := range p.Items {
			items[i] = internProperty(item)
		}
		p.Items = items
	}
	return p
}

func lowerPathOrShare(s string) string {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b >= 'A' && b <= 'Z') || b >= 0x80 {
			return strings.ToLower(s)
		}
	}
	return s
}

func countNotes(entries []workspace.Entry) int {
	count := 0
	for _, entry := range entries {
		if entry.IsDir {
			count += countNotes(entry.Children)
		} else if workspace.IsMarkdownPath(entry.Path) {
			count++
		}
	}
	return count
}

func collectNotes(notes []note, entries []workspace.Entry) []note {
	for _, entry := range entries {
		if entry.IsDir {
			notes = collectNotes(notes, entry.Children)
		} else if workspace.IsMarkdownPath(entry.Path) {
			entry.Children = nil
			notes = append(notes, note{entry: entry, lowerPath: lowerPathOrShare(entry.Path)})
		}
	}
	return notes
}

// Search matches each whitespace-delimited term against the path, source body,
// or tags, without case distinctions. A term starting with # matches a whole tag.
// Entries are ordered by path. An empty query returns every indexed note.
// Source body matching requires a snapshot built with Build or Refresh.
func (index *Index) Search(query string) []workspace.Entry {
	return index.SearchWithGraphTag(query, "")
}

// SearchWithGraphTag applies the Graph sidebar's selected tag to note search.
func (index *Index) SearchWithGraphTag(query, tag string) []workspace.Entry {
	terms := strings.Fields(strings.ToLower(query))
	var matches []workspace.Entry
	for _, note := range index.notes {
		if (tag == "" || slices.Contains(note.graphTags, tag)) && note.matches(terms) {
			matches = append(matches, note.entry)
		}
	}
	return matches
}

func (note note) matches(terms []string) bool {
	for _, term := range terms {
		if tag, ok := strings.CutPrefix(term, "#"); ok {
			if !slices.Contains(note.tags, tag) {
				return false
			}
			continue
		}
		if strings.Contains(note.lowerPath, term) || strings.Contains(note.lowerBody, term) {
			continue
		}
		if !slices.ContainsFunc(note.tags, func(tag string) bool { return strings.Contains(tag, term) }) {
			return false
		}
	}
	return true
}

// HasNoteName reports whether a bare name has any indexed Markdown candidate,
// including targets for which Resolve cannot select one note.
func (index *Index) HasNoteName(name string) bool {
	return len(index.byName[markdownStem(name)]) > 0
}

// HasNotePath reports whether a canonical Vault-relative path has any indexed
// candidate. A path without an extension may match more than one note.
func (index *Index) HasNotePath(relative string) bool {
	if workspace.IsMarkdownPath(relative) {
		_, ok := index.byPath[relative]
		return ok
	}
	return len(index.byStem[relative]) > 0
}

func markdownStem(name string) string {
	if workspace.IsMarkdownPath(name) {
		return strings.TrimSuffix(name, path.Ext(name))
	}
	return name
}

// LinksFrom returns the distinct notes referenced by relative.
func (index *Index) LinksFrom(relative string) []workspace.Entry {
	return index.entries(index.outgoing[relative])
}

// Backlinks returns the distinct notes that reference relative.
func (index *Index) Backlinks(relative string) []workspace.Entry {
	return index.entries(index.incoming[relative])
}

// Neighbors returns the distinct notes linked to or from relative.
func (index *Index) Neighbors(relative string) []workspace.Entry {
	neighbors := slices.Concat(index.incoming[relative], index.outgoing[relative])
	slices.Sort(neighbors)
	return index.entries(slices.Compact(neighbors))
}

func (index *Index) entries(paths []string) []workspace.Entry {
	if len(paths) == 0 {
		return nil
	}
	entries := make([]workspace.Entry, len(paths))
	for i, relative := range paths {
		entries[i] = index.notes[index.byPath[relative]].entry
	}
	return entries
}

// Tags returns normalized tag names in lexical order, without leading #.
func (index *Index) Tags(relative string) []string {
	if id, ok := index.byPath[relative]; ok {
		return slices.Clone(index.notes[id].tags)
	}
	return nil
}

// Edges returns all distinct directed note relationships in path order.
func (index *Index) Edges() []Edge {
	var edges []Edge
	for _, note := range index.notes {
		source := note.entry.Path
		for _, target := range index.outgoing[source] {
			edges = append(edges, Edge{Source: source, Target: target})
		}
	}
	return edges
}
