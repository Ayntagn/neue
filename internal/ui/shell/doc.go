// Package shell composes the native window: the library and settings field
// under its horizon pill and side lanes, the desk beside it holding the open
// sheets (in horizontally scrolling strip, 2D split, or stacked tab modes),
// and floating overlays around the pages the app supplies.
//
// Key subsystem file map:
//   - view.go, scene.go, stage*.go: Field-to-Desk spatial transition and layout.
//   - desk.go, desk_columns.go, desk_sheets.go, desk_front.go, desk_scrub.go:
//     1D horizontal sliding strip, focus rules, and bottom-left scrubber.
//   - desk_tree.go, desk_tree_ops.go, desk_compose.go, desk_strip_node.go, desk_drag.go:
//     hybrid 2D split, embedded sliding strip, tab-stack tree, and drag-and-drop composition.
//   - desk_switch.go, desk_switch_rows.go, desk_switch_view.go:
//     bottom-left ⌘P Quick Switcher & ⌘⇧N Quick Create palette.
//   - field*.go, blocks*.go, cards.go, pill.go, ribbons.go, lane.go, tray.go:
//     Field library navigation, search conditions, and grouping views.
//   - graph.go, graph_layout.go, graph_draw.go, backlinks.go, info.go:
//     Barnes-Hut Constellation Graph, sheet backlinks, and info drawer.
package shell
