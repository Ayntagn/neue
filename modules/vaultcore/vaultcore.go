// Package vaultcore is a zero-cgo MyGo native module (Rust with automatic
// pure-Go fallback) providing parallel Markdown vault scanning, metadata
// extraction, stateful off-heap full-text, fuzzy, and nested folder search,
// and zero-copy ARM NEON SIMD float32 cosine Top-K vector search.
package vaultcore

import (
	"io"

	"github.com/egoist/mygo/native"
)

var (
	// ErrInvalidRoot is returned when a vault root does not exist or is not a directory.
	ErrInvalidRoot = native.NewError("invalid_root")
	// ErrInvalidPath is returned when a relative path escapes the vault root or is invalid.
	ErrInvalidPath = native.NewError("invalid_path")
	// ErrNotFound is returned when a requested note file does not exist.
	ErrNotFound = native.NewError("not_found")
	// ErrInvalidDims is returned when vector dimensions or corpus buffer length are invalid.
	ErrInvalidDims = native.NewError("invalid_dims")
)

// HeadingEntry holds a parsed ATX Markdown heading with its 1-based line number.
type HeadingEntry struct {
	Level int
	Text  string
	Line  int
}

// LinkEntry holds a parsed [[wikilink]] reference with target, optional heading
// fragment and display alias, 1-based line number, and trimmed line context.
type LinkEntry struct {
	Target  string
	Heading string
	Alias   string
	Raw     string
	Context string
	Line    int
}

// SlimLinkEntry holds compact [[wikilink]] edge metadata without raw/context
// strings so large vaults keep permanent graph RAM minimal.
type SlimLinkEntry struct {
	Target  string
	Heading string
	Alias   string
	Line    int
}

// SlimNoteMeta holds compact metadata for initial vault indexing without
// transferring Excerpt, Frontmatter, Headings, or LinkEntry.Context over FFI.
type SlimNoteMeta struct {
	RelPath   string
	Title     string
	FmTitle   string
	ModTimeMs int64
	Size      int64
	Aliases   []string
	Tags      []string
	Wikilinks []SlimLinkEntry
	WordCount int
}

// NoteMeta holds extracted metadata for a single Markdown file in a vault.
type NoteMeta struct {
	RelPath         string
	Title           string
	Excerpt         string
	ModTimeMs       int64
	Size            int64
	Frontmatter     []byte
	FrontmatterKind string // "yaml", "toml", or "" when no frontmatter
	Aliases         []string
	Tags            []string
	Wikilinks       []LinkEntry
	Headings        []HeadingEntry
	WordCount       int
}

// SearchHit is a ranked full-text search result from a scanned Vault.
type SearchHit struct {
	RelPath    string
	Title      string
	Score      int
	Line       int
	ByteOffset int
	Snippet    string
}

// FuzzyHit is a ranked fuzzy match for Quick Switcher and wikilink autocomplete.
type FuzzyHit struct {
	RelPath string
	Title   string
	Score   int
}

// FolderHit is a ranked nested folder search result from a scanned Vault.
type FolderHit struct {
	RelPath        string
	Name           string
	NoteCount      int32
	SubfolderCount int32
	Score          int
}

// VectorHit is a ranked cosine similarity result for a row in a vector corpus.
type VectorHit struct {
	Index int32
	Score float32
}

// Engine is the native module entry point for vaultcore.
//
//mygo:native
type Engine interface {
	// Open opens a stateful vault handle rooted at rootDir.
	// Scanned note bodies remain in native memory outside Go's GC heap.
	Open(rootDir string) (Vault, error)
	// TopKCosine computes Top-K cosine similarity between query and a contiguous
	// little-endian float32 matrix [N x dims] stored in a zero-copy native.Buffer.
	TopKCosine(query []float32, corpus *native.Buffer, dims int32, k int32) ([]VectorHit, error)
}

// Vault holds an in-memory native index of a Markdown vault.
type Vault interface {
	io.Closer
	// Scan walks all Markdown (.md) files under the vault root in parallel,
	// updates the native corpus, and returns NoteMeta sorted by RelPath.
	Scan() ([]NoteMeta, error)
	// ScanSlim walks all Markdown (.md/.markdown) files under the vault root in
	// parallel, updates the compact native inverted index, and returns slim
	// metadata (omitting Excerpt, Frontmatter, Headings, and link contexts)
	// sorted by RelPath.
	ScanSlim() ([]SlimNoteMeta, error)
	// UpdateFile re-reads and re-parses a single relative Markdown path.
	UpdateFile(relPath string) (NoteMeta, error)
	// RemoveFile deletes a relative Markdown path from the in-memory corpus.
	RemoveFile(relPath string) error
	// Search runs case-insensitive full-text search over the scanned corpus.
	Search(query string, limit int) ([]SearchHit, error)
	// FuzzyPaths runs fuzzy scoring over note relative paths and titles.
	FuzzyPaths(query string, limit int) ([]FuzzyHit, error)
	// SearchFolders searches indexed nested folders containing Markdown notes.
	SearchFolders(query string, limit int) ([]FolderHit, error)
	// TopKCosine computes Top-K cosine similarity using the vault's native SIMD backend.
	TopKCosine(query []float32, corpus *native.Buffer, dims int32, k int32) ([]VectorHit, error)
	// TrimMemory releases unused native allocator pages back to the OS.
	TrimMemory() error
}
