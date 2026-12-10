// Package vault manages mounted local Markdown vaults, loose files, stable
// PageKey identity persistence, atomic file and folder operations, crash-safe
// recovery drafts, filesystem watching, and in-memory indexing.
//
// Concurrency invariant: lock acquisition strictly follows the single-direction
// order treeMu -> lockPath(canonicalPath) -> mu. Single-note operations hold
// treeMu.RLock; folder tree mutations hold treeMu.Lock.
//
// File layout:
//   - manager.go: vault mounts, PageKey/pin/recent persistence, and locking.
//   - io.go, fileops.go, drafts.go: atomic note saves, CRUD, and recovery drafts.
//   - fileops_folder.go, folder_journal.go, tree_paths.go, tree_transfer.go:
//     crash-journaled atomic folder CRUD and cross-volume staged transfers.
//   - index.go, index_dirs.go, index_search.go, index_wikilinks.go:
//     note/directory/search/wikilink indexing and derived cache updates.
//   - links.go, tags.go, scan.go, watch.go, vaultcore_backend.go:
//     backlinks/graph, unified tag bitsets, scanning, watching, and Rust bridge.
package vault
