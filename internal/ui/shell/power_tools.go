package shell

import "time"

// DiskBanner reports external filesystem state for a disk-backed sheet.
type DiskBanner struct {
	// Conflict is true when the file changed on disk while the buffer has
	// unsaved edits; rendered as a non-blocking 32pt slide-down bar.
	Conflict bool
	// Missing is true when the file was deleted on disk; rendered as a subtle
	// badge in the pane head.
	Missing bool
	// DraftRecovered is true when a crash-safe recovery draft exists with
	// unsaved changes that differ from the current on-disk file.
	DraftRecovered bool
	// DraftSavedAt is when the recovery draft was persisted.
	DraftSavedAt time.Time
	// SaveFailed is true when the most recent disk write failed and is retrying.
	SaveFailed bool
	// SavedAt is the timestamp of the last explicit Save (⌘S), driving a brief
	// quiet "Saved" caption fade in the sheet head.
	SavedAt time.Time
	// OnReload reloads the file from disk, discarding local unsaved edits.
	OnReload func()
	// OnKeepMine keeps the in-memory buffer and writes it back on save.
	OnKeepMine func()
	// OnKeepDraft loads the recovered draft into the editor and marks it dirty.
	OnKeepDraft func()
	// OnDiscardDraft deletes the recovery draft and keeps the on-disk file.
	OnDiscardDraft func()
}

// BacklinkItem is one resolved incoming [[wikilink]] to the current note.
type BacklinkItem struct {
	SourcePath  string
	SourceTitle string
	SourceRel   string
	Line        int
	Context     string
	Alias       string
	Heading     string
}

// UnlinkedMentionItem is one unlinked prose mention of the current note.
type UnlinkedMentionItem struct {
	SourcePath  string
	SourceTitle string
	SourceRel   string
	MatchedTerm string
	Line        int
	ByteOffset  int
	Context     string
}

// BacklinksData carries incoming links and unlinked mentions for the quiet
// end-of-sheet footer.
type BacklinksData struct {
	TargetPath   string
	TargetTitle  string
	Rev          uint64
	Incoming     []BacklinkItem
	Unlinked     []UnlinkedMentionItem
	LoadUnlinked func() []UnlinkedMentionItem
	OnOpen       func(path string, alongside bool)
	OnLink       func(m UnlinkedMentionItem)
}

// GraphNodeKind distinguishes note nodes, tag hub nodes, and unresolved
// wikilink ghost nodes inside a knowledge graph.
type GraphNodeKind uint8

const (
	GraphNodeNote GraphNodeKind = iota
	GraphNodeTag
	GraphNodeUnresolved
)

// GraphEdgeKind distinguishes wikilinks, note-to-tag membership edges, and
// nested tag hierarchy edges (#a -> #a/b).
type GraphEdgeKind uint8

const (
	GraphEdgeLink GraphEdgeKind = iota
	GraphEdgeMembership
	GraphEdgeTagParent
)

// GraphNode is one note, tag hub, or unresolved wikilink ghost in a knowledge graph.
type GraphNode struct {
	ID         string
	Path       string
	Title      string
	Folder     string
	RelPath    string
	VaultRoot  string
	Kind       GraphNodeKind
	Tags       []string
	PrimaryTag string
	Unresolved bool
	Degree     int
	InDegree   int
	OutDegree  int
	Orphan     bool
	Active     bool
}

func (n GraphNode) effectiveKind() GraphNodeKind {
	if n.Kind != GraphNodeNote {
		return n.Kind
	}
	if n.Unresolved {
		return GraphNodeUnresolved
	}
	return GraphNodeNote
}

// GraphEdge is a directed edge in a knowledge graph.
type GraphEdge struct {
	Source string
	Target string
	Kind   GraphEdgeKind
	Weight int
}

// GraphData is a full-vault Constellation or N-hop local knowledge graph.
type GraphData struct {
	Nodes    []GraphNode
	Edges    []GraphEdge
	ActiveID string
	Rev      uint64
	Scope    string
	Depth    int
}

// GraphQuery describes the active filter and topology options requested by the
// Constellation Graph UI.
type GraphQuery struct {
	Scope          string // "global" or "local"
	ActiveID       string
	Depth          int // 1, 2, or 3
	Filter         string
	ShowTags       bool
	ShowOrphans    bool
	ShowUnresolved bool
}

// GraphLabels supplies localized UI strings for Constellation Graph controls
// from the host window layer. Empty fields fall back cleanly to existing
// catalog messages or compact symbols.
type GraphLabels struct {
	Global            string
	Local             string
	HopFormat         func(hops int) string
	FilterPlaceholder string
	TagHubs           string
	ColorByTag        string
	Orphans           string
	Unresolved        string
	Fit               string
	Legend            string
	Other             string
	InLinks           string
	OutLinks          string
	OpenNote          string
	FilterByTag       string
	ClearFilter       string
}

// TemplateItem describes a discovered Markdown template in a vault's _templates/.
type TemplateItem struct {
	VaultRoot string
	VaultName string
	Filename  string
	Title     string
}

// IsSourceMode reports whether column is currently showing raw Markdown source
// instead of Incipit's live shaped prose.
func (s *State) IsSourceMode(column string) bool {
	if s == nil || column == "" || s.desk.sourceColumns == nil {
		return false
	}
	return s.desk.sourceColumns[column]
}

// SetSourceMode sets raw Markdown source mode for column.
func (s *State) SetSourceMode(column string, on bool) {
	if s == nil || column == "" {
		return
	}
	if !on {
		delete(s.desk.sourceColumns, column)
		return
	}
	if s.desk.sourceColumns == nil {
		s.desk.sourceColumns = map[string]bool{}
	}
	s.desk.sourceColumns[column] = true
}

// ToggleSourceMode toggles per-pane raw Markdown source mode for column (or
// ActiveColumn when column is empty) and returns the new state.
func (s *State) ToggleSourceMode(column string) bool {
	if s == nil {
		return false
	}
	if column == "" {
		column = s.ActiveColumn
	}
	if column == "" {
		return false
	}
	next := !s.IsSourceMode(column)
	s.SetSourceMode(column, next)
	return next
}

// GraphShown reports whether the Constellation Knowledge Graph is open.
func (s *State) GraphShown() bool { return s != nil && s.graph.open }

// ShowGraph opens the Constellation Knowledge Graph view.
func (s *State) ShowGraph() {
	if s == nil {
		return
	}
	s.graph.ensureDefaults()
	s.graph.open = true
	s.graph.focus = true
	s.graph.hoveredID = ""
	s.graph.needsReload = true
	s.field.focus = false
}

// CloseGraph dismisses the Constellation Knowledge Graph view.
func (s *State) CloseGraph() {
	if s == nil {
		return
	}
	s.graph.open = false
	s.graph.focus = false
	s.graph.hoveredID = ""
	s.graph.panning = false
	s.graph.draggingNode = -1
}

// SetGraphFilter sets the Constellation Graph filter query immediately and
// triggers a data reload on the next frame.
func (s *State) SetGraphFilter(filter string) {
	if s == nil {
		return
	}
	s.graph.ensureDefaults()
	s.graph.filterInput = filter
	s.graph.filterApplied = filter
	s.graph.filterPending = false
	s.graph.needsReload = true
}

// InvalidateBacklinksCache clears cached backlinks and unlinked mentions data.
func (s *State) InvalidateBacklinksCache() {
	if s == nil || s.desk.backlinksCache == nil {
		return
	}
	clear(s.desk.backlinksCache)
}

// ToggleGraph toggles the Constellation Knowledge Graph view.
func (s *State) ToggleGraph() bool {
	if s == nil {
		return false
	}
	if s.graph.open {
		s.CloseGraph()
		return false
	}
	s.ShowGraph()
	return true
}
