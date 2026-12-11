// Package window owns native window creation, AppState orchestration, macOS
// menus and command routing, multi-window lifecycles, and bridges between
// domain services (vault, workspace, storage, terminal, browser, idebridge)
// and shell/page UI views.
//
// Subsystem file map:
//   - app.go, state.go, view.go, routing.go, menu.go, commands.go:
//     application startup/shutdown, command dispatch, and menu sync.
//   - vault_bridge.go, vault_io.go, vault_library.go, vault_connections.go,
//     disk_autosave.go, wikilink_nav.go: local Vault I/O, autosave, backlinks,
//     knowledge graph, and wikilink navigation.
//   - quick_library.go, quick_content.go, desk_tree_persist.go:
//     Quick Switcher/Create backend and 2D Desk tree persistence.
//   - file_tree_window.go, file_tree_tags.go, file_tree_ops.go,
//     file_tree_controls.go, file_tree_dnd.go: Floating File Tree window.
//   - browser_pane.go, browser_lifecycle.go, browser_view.go, browser_auth.go,
//     browser_bookmarks.go: Hybrid Lite/WebKit browser panes.
//   - code_doc.go, code_highlight.go, code_editing.go, code_pane.go, code_view.go:
//     minimalist embedded & floating code editor panes (`neue code <file>`).
//   - terminal_pane.go, code_ide_bridge.go, export.go, export_view.go,
//     image_inspector.go, link_popover.go: Toolkit and auxiliary windows.
package window
