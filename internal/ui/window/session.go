package window

import (
	"time"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/theme"
)

// sheetSession is one page: its identity in the workspace and in the
// notebook, and what it is called.
type sheetSession struct {
	page workspace.PageID
	// key is the page's identity in the notebook.
	key storage.PageKey
	// summary names and describes the page: its first heading, an
	// excerpt and its words.
	summary storage.Summary
	// viewed is when the page was last in front of the writer, and before
	// when it was the time before that, once visited this run (noteViewed).
	viewed, before time.Time
	visited        bool
	// saved marks a page whose record the notebook holds as it is now.
	saved bool
	// engine holds the page's document from when it first shows; columns
	// are its editors, a view of it for each column it is open in; handed
	// is the snapshot last handed to the notebook to save.
	engine    *engine.Engine
	engineGen uint64
	columns   map[workspace.ColumnID]*page.Element
	sourceViews map[workspace.ColumnID]*sourceViewport
	handed  *doc.Snapshot
	// summarized is the snapshot the summary was last read from, and
	// summarizer what it keeps of the page's reading between snapshots.
	summarized *doc.Snapshot
	summarizer storage.Summarizer
	// colors blends this sheet's editor theme as its group's color or the
	// app's scheme changes; target holds the last semantic theme aimed for.
	colors theme.Transition
	target theme.Theme
	tinted bool

	// Disk-backed Markdown file state (empty/nil for native SQLite sheets).
	diskPath            string
	diskCanonicalPath   string
	sourceMap           *markdown.SourceMap
	diskHash            [32]byte
	hasDiskHash         bool
	diskModTime         time.Time
	observedDiskHash    [32]byte
	hasObservedDiskHash bool
	diskDirty           bool
	diskConflict        bool
	diskMissing         bool
	diskSaveErr           error
	diskSaveFailures      int
	diskSaveNextRetry     time.Time
	diskSaveErrorNotified bool
	explicitSavedAt       time.Time
	// Priority disk autosave tracking (never reset on unchanged View() frames).
	lastEditRoot      *doc.Node
	lastEditRaw       string
	lastEditAt        time.Time
	firstDirtyAt      time.Time
	lastDraftSeq      uint64
	lastDraftRoot     *doc.Node
	lastDraftRaw      string
	lastDraftAt       time.Time
	draftInFlight     bool
	draftInFlightSeq  uint64
	draftInFlightAt   time.Time
	draftInFlightRoot *doc.Node
	draftInFlightRaw  string
	// Crash-safe recovery draft loaded on OpenDiskFile.
	draftPending     bool
	draftContent     string
	draftSavedAt     time.Time
	draftBaseHash    [32]byte
	hasDraftBaseHash bool
	// Cached pure-Go line/word/CJK stats for the last measured snapshot root (0 work on scroll).
	textStatsRoot *doc.Node
	textStats     docTextStats
	// Raw Markdown source buffer while a pane shows Source view (⌘E).
	sourceRaw          string
	sourceSyncRoot     *doc.Node
	sourceDirty        bool
	sourcePendingFlush bool
	sourceParseErr     error
	// Per-session note-relative picture cache for disk-backed Markdown files.
	pictures *page.Pictures
}

// text is the page's newest snapshot this run: its engine's, or the one
// last handed to the notebook once the engine went; nil for a page not
// opened since launch, whose text is the store's.
func (s *sheetSession) text() *doc.Snapshot {
	if s.engine != nil {
		return s.engine.Snapshot()
	}
	return s.handed
}

// closeColumn lets go of the page's editor in one column; its engine
// stays, holding what is not saved yet.
func (s *sheetSession) closeColumn(id workspace.ColumnID) {
	if el, ok := s.columns[id]; ok {
		el.Editor.Close()
		delete(s.columns, id)
	}
}

// setEngine assigns or clears the session's engine and advances engineGen so
// async external IDE syncs can detect when the document tree was reparsed or
// reloaded (preventing shifted doc.ID overwrites).
func (s *sheetSession) setEngine(e *engine.Engine) {
	if s == nil {
		return
	}
	s.engine = e
	s.engineGen++
}

// close lets go of the page's editors and its engine.
func (s *sheetSession) close() {
	for id := range s.columns {
		s.closeColumn(id)
	}
	s.setEngine(nil)
}

// evictEngine releases an idle, clean closed session's engine to keep RAM low
// across large vaults.
func (s *sheetSession) evictEngine() bool {
	if s == nil || len(s.columns) > 0 || s.engine == nil || s.diskDirty || s.diskConflict || s.draftPending || s.sourceDirty || s.sourcePendingFlush || s.sourceParseErr != nil {
		return false
	}
	if s.handed == nil || s.engine.Snapshot().Root() != s.handed.Root() {
		return false
	}
	s.setEngine(nil)
	s.summarized = nil
	if s.diskPath != "" {
		s.sourceMap = nil
		s.handed = nil
		s.sourceRaw = ""
		s.sourceSyncRoot = nil
		s.pictures = nil
	}
	return true
}

// Title is what the page calls itself.
func (s *sheetSession) Title() string { return s.summary.Title }
