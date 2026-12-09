package vault

import (
	"time"

	"github.com/caelyreth/incipit/internal/editor/profile"
)

// FastBackend is a pluggable native accelerator (such as Wave 1C's Rust
// modules/vaultcore) that VaultIndex delegates scanning and full-text search
// to when attached. Returning errors.ErrUnsupported transparently falls back
// to the pure-Go implementation.
type FastBackend interface {
	ScanVault(root string) ([]NoteMeta, error)
	Search(query string, vaultRoot string, limit int) ([]SearchHit, error)
}

// FastBackendLifecycle is an optional interface implemented by stateful
// FastBackends (such as NativeFastBackend) to synchronize root unmount,
// renames, and incremental updates with VaultIndex.
type FastBackendLifecycle interface {
	HasRoot(root string) bool
	UnmountRoot(root string) error
	RenamePath(oldPath, newPath string) error
	UpdateAbsPath(absPath string) error
	RemoveAbsPath(absPath string) error
}

// FastBackendNoteUpdater is an optional interface implemented by FastBackends
// whose single-file update already reads and parses the note natively, avoiding
// a redundant Go disk read and body parse during VaultIndex.IndexFile.
type FastBackendNoteUpdater interface {
	UpdateAbsPathMeta(absPath string, key PageKey) (NoteMeta, bool, error)
}

// FastBackendFolderSearch is an optional interface implemented by FastBackends
// that maintain a native nested folder index (such as Rust vaultcore).
type FastBackendFolderSearch interface {
	SearchAllFolders(query string, limit int) ([]FolderHit, error)
}

// FastBackendScopedFolderSearch is an optional interface implemented by
// FastBackends that apply vault and subtree folder scoping before truncation.
type FastBackendScopedFolderSearch interface {
	SearchFoldersInScope(query, vaultRoot, folderPrefix string, limit int) ([]FolderHit, error)
}

// WikilinkRef is one [[target|alias]] reference inside a note.
type WikilinkRef struct {
	Target       string // note target without #heading
	Heading      string // optional #heading or #^block fragment
	Alias        string // optional display alias after |
	Raw          string // raw text inside [[...]]
	Line         int    // 1-based line number
	Context      string // trimmed source line for backlinks UI
	ResolvedPath string // absolute path when resolved, empty if unresolved
}

// HeadingRef is one Markdown heading inside a note.
type HeadingRef struct {
	Level int
	Text  string
	Line  int
}

// NoteMeta holds indexed metadata for a single local Markdown file.
type NoteMeta struct {
	Path           string
	VaultRoot      string
	RelPath        string // slash-separated path relative to VaultRoot (or base name for loose)
	PageKey        PageKey
	Title          string
	Disambiguation string // shortest unique folder suffix on title collision (e.g. "Thesis/2024")
	Folder         string // top-level subfolder inside VaultRoot ("" for root)
	Breadcrumb     string // slash-separated parent directory breadcrumb (e.g. "Research / 2024")
	Properties     []profile.FrontmatterProp
	Aliases        []string
	Tags           []string // deduplicated, includes nested #a/b tags
	Wikilinks      []WikilinkRef
	Headings       []HeadingRef
	Mtime          time.Time
	Size           int64
	WordCount      int
	Excerpt        string
	body           string       // normalized body text cached for search & unlinked mentions
	fileID         fileIdentity // platform (dev, ino) identity for hints-only watcher correlation
}

// DisambiguationLabel formats Disambiguation as "· <suffix>" when non-empty.
func (n NoteMeta) DisambiguationLabel() string {
	if n.Disambiguation == "" {
		return ""
	}
	return "· " + n.Disambiguation
}

// SearchHit is one ranked search match returned by VaultIndex.Search.
type SearchHit struct {
	Path           string
	VaultRoot      string
	RelPath        string
	PageKey        PageKey
	Title          string
	Disambiguation string
	Snippet        string
	Score          float64
}

// FolderHit is one ranked nested folder match returned by VaultIndex.SearchFolders.
type FolderHit struct {
	VaultRoot      string
	VaultName      string
	RelPath        string // e.g. "Work/2026/Q4"
	AbsPath        string // absolute directory path on disk
	Name           string // leaf folder name, e.g. "Q4"
	Breadcrumb     string // parent breadcrumb, e.g. "Work / 2026"
	NoteCount      int32  // recursive Markdown note count
	SubfolderCount int32  // recursive subfolder count
	Score          float64
	Pinned         bool
}

// Backlink is a resolved incoming [[wikilink]] from SourcePath to a target note.
type Backlink struct {
	SourcePath  string
	SourceTitle string
	SourceRel   string
	Line        int
	Context     string
	Alias       string
	Heading     string
}

// UnlinkedMention is an occurrence of a note's title or alias in another note's
// prose that is not already inside a [[wikilink]] or code span/block.
type UnlinkedMention struct {
	SourcePath  string
	SourceTitle string
	SourceRel   string
	MatchedTerm string
	Line        int
	ByteOffset  int
	Context     string
}

// FolderGroup maps a vault's top-level folder (or root) to an Incipit Field
// group along with per-note hover breadcrumb paths.
type FolderGroup struct {
	VaultRoot string
	Name      string // top-level folder name, or "" for root notes
	Path      string // relative folder path ("" for root)
	Notes     []FolderNoteEntry
}

// FolderNoteEntry is one note inside a FolderGroup.
type FolderNoteEntry struct {
	Path           string
	PageKey        PageKey
	Title          string
	Disambiguation string
	Breadcrumb     string // hover breadcrumb path, e.g. "Thesis / 2024"
	RelPath        string
	Mtime          time.Time
}

// Graph is a knowledge graph view for Constellation mode or Sheet Info 1-hop.
type Graph struct {
	Nodes []GraphNode
	Edges []GraphEdge
}

// GraphOptions configures BuildGraphWithOptions for Constellation / Graph view.
type GraphOptions struct {
	ActivePath     string
	ShowTags       bool
	ShowOrphans    bool
	ShowUnresolved bool
	Query          string
	VaultRoot      string
}

// GraphNode is one note, tag hub, or unresolved wikilink ghost in a Graph.
type GraphNode struct {
	ID         string // abs path for notes, "tag:<key>" for tags, or "unresolved:<target>"
	Path       string
	RelPath    string
	PageKey    PageKey
	Title      string
	VaultRoot  string
	Folder     string
	Tags       []string
	Kind       string // "note", "tag", or "unresolved"
	PrimaryTag string // top-level segment of note's first tag (or tag hub root)
	InDegree   int
	OutDegree  int
	Degree     int
	Orphan     bool
	Unresolved bool
	Active     bool
}

// GraphEdge is a directed edge from Source to Target in a Graph.
type GraphEdge struct {
	Source string
	Target string
	Kind   string // "link", "membership", or "tag_parent"
	Weight int
}
