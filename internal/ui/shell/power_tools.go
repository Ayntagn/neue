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

// GraphNode is one note (or unresolved wikilink ghost) in a knowledge graph.
type GraphNode struct {
	ID         string
	Path       string
	Title      string
	Folder     string
	Unresolved bool
	Degree     int
	Active     bool
}

// GraphEdge is a directed wikilink edge in a knowledge graph.
type GraphEdge struct {
	Source string
	Target string
	Weight int
}

// GraphData is a full-vault Constellation or 1-hop Sheet Info graph.
type GraphData struct {
	Nodes    []GraphNode
	Edges    []GraphEdge
	ActiveID string
	Rev      uint64
}

// TemplateItem describes a discovered Markdown template in a vault's _templates/.
type TemplateItem struct {
	VaultRoot string
	VaultName string
	Filename  string
	Title     string
}

// AICitation is a retrieved Vault RAG note passage cited in an AI turn.
type AICitation struct {
	Path    string
	Title   string
	Snippet string
	Score   float64
}

// AIMessage is one turn in the AI Workspace Desk pane.
type AIMessage struct {
	Role      string // "user" or "assistant"
	Content   string
	Citations []AICitation
	Streaming bool
	Error     string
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
	s.graph.open = true
	s.graph.focus = true
	s.graph.hoveredID = ""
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

// AIShown reports whether the AI Workspace Desk pane is open.
func (s *State) AIShown() bool { return s != nil && s.ai.open }

// ShowAI opens the AI Workspace Desk pane (bringing the Desk forward when a
// sheet is open).
func (s *State) ShowAI() {
	if s == nil {
		return
	}
	s.ai.open = true
	s.ai.focusInput = true
	if len(s.Open) > 0 {
		s.ShowDesk()
	}
}

// HideAI closes the AI Workspace Desk pane.
func (s *State) HideAI() {
	if s == nil {
		return
	}
	s.ai.open = false
	s.ai.focused = false
}

// ToggleAI toggles the AI Workspace Desk pane and returns its new state.
func (s *State) ToggleAI() bool {
	if s == nil {
		return false
	}
	if s.ai.open {
		s.HideAI()
		return false
	}
	s.ShowAI()
	return true
}
