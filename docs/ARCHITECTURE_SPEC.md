# object-N-A (Incipit Foundation) — Architecture & Implementation Specification

> **Design Thesis (agreed in Roundtable with Claude Opus 5.5 + Codex CLI 128-capture Incipit probe):**
> *Keep 100% of Incipit's visual aesthetic, spatial Field-to-Desk transition, warm Starfield/Daybreak tonal hierarchy, 52pt quiet edge lanes, 40pt centered search horizon, 17pt serif prose measure, and 90/200/280/420ms motion grammar.*
> **Zero chrome creep:** Every added feature lives inside one of five places Incipit already owns: a **Field group**, a **Desk pane**, a **pill scope**, a **lane token**, or the **end of a sheet**. At rest with 1–2 panes and no hover, screenshots stay faithful to Incipit's calm surface.

---

## 1. Codebase Foundation & Licensing (`AGPL-3.0-only` + `BRAND.md`)

- **Legacy Safety Branch:** Previous `object-N-A` codebase is preserved in full on git branch `legacy-v0.4` (`50686f5`) for clean cherry-picking of pure-Go core packages (`mdshortcuts`, `callout`, `vaultcontext`, `aiworkspace`, `exportdoc`, `snippets`, `templates`, `markdowndetails`).
- **New Foundation:** Cloned directly from [`caelyreth/incipit`](https://github.com/caelyreth/incipit) (`go 1.27.3`, `CGO_ENABLED=0`, `mygo v0.10.0` via `evil-mygo` replace, `untie` TeX/Typst, `limn` syntax, `bleve/v2`, `modernc.org/sqlite`, `goldmark`).
- **Clean Branding & Legal Attribution (per `BRAND.md`):**
  - Retain `LICENSE` (`AGPL-3.0-only`) and credit Incipit clearly in `README.md` and About/Settings ("based on Incipit").
  - Replace all All-Rights-Reserved `assets/` icon files with `object-N-A`'s own application icon & wordmark.
  - Update `mygo.json`: `name: "object-N-A"`, `slug: "object-n-a"`, `identifier: "dev.ayntagn.object-n-a"`, removing `*.elm.fm` update feeds and `incipit-notarize`.
  - Add macOS `CFBundleDocumentTypes` for `.md` / `.markdown` so Finder "Open With" and drag-to-Dock work natively.

---

## 2. Feature & Architecture Blueprint

### Pillar A — Direct Local `.md` Files & Obsidian Vault Editing (Lossless Round-Trip)
- **Dual-Backend Document Store (`internal/app/vault/`):**
  - Incipit's native SQLite notebook remains intact AND coexists cleanly with **Mounted Local Vaults** (any folder / Obsidian vault) and **Loose `.md` Files** (opened via `⌘O`, `⌘⇧O`, CLI args / `OnSecondInstance`, or Finder drag-drop onto Field/Desk).
  - Stable `PageKey` mapping persisted in a tiny local sidecar table (`file_path ↔ PageKey`, mtime, SHA-256) so Incipit's Desk layout, Kept bookmarks, Tray staging, and Search work seamlessly for disk files without polluting the user's Vault!
- **Lossless Block-Preserving Markdown Round-Trip (ArcMD pattern):**
  - Extend `internal/app/markdown` with `ImportSource` / `blockSemanticHash` boundary matching: untouched blocks (YAML/TOML frontmatter, comments, HTML, unrecognized Obsidian syntax, line endings) are preserved **byte-for-byte** on save; only edited blocks re-serialize.
  - Extend `internal/editor/profile/kinds.go` & `tags.go`: support `Link`, `Highlight` (`==text==`), `Wikilink` (`[[target|alias]]`), `Callout` (`> [!tip]`), `Disclosure` (`<details>`), `Frontmatter`, and nested Obsidian `#a/b/c` tags.
  - Relative & Obsidian-attachment image resolution (`window/pictures.go`) + native `mygo.Watch` live disk reload (silent 420ms cross-fade when clean; non-blocking 32pt slide-down conflict bar *"Changed on disk · Reload · Keep mine · Compare"* when dirty; `Missing` badge if deleted).
- **Incipit-Native UI Surface:**
  - Mounted vaults appear as **Field groups** (with hover subfolder breadcrumbs & path disambiguation only on title collisions), selectable via a **Vault scope token** in the 40pt search pill (`⌘⇧O` / Finder folder drop).
  - Loose `.md` files open directly onto the Desk (via `⌘O` or Desk drop) or into a `Loose` Field group (via Field drop, subtle 4pt hollow corner dot).

### Pillar B — Free 2D Drag-and-Drop Note / Page / Pane Composition on the Desk
- **Recursive 2D Split + Tab-Stack Model (`internal/app/workspace/`):**
  - Generalize `Workspace` from flat 1D `[]column` to a recursive `PaneNode` (`PaneLeaf{Tabs []PaneTab, Active int}` | `PaneSplit{Axis Horizontal|Vertical, Ratio float32, First, Second *PaneNode}`).
  - **Rest-state invariant:** A leaf with 1 tab renders **zero tab strip** — identical to stock Incipit. Multi-tab leaves render a quiet 28pt tab row (`13pt` sans, `16×1pt` active underline, right fade overflow).
- **Drag & Drop Grammar (`internal/ui/shell/drop.go` + `desk.go`):**
  - Top bar background remains `.DragWindow()`. Dragging a pane starts from the **pane title text** (after 6pt move / 150ms hold) or `⌥`-drag anywhere in the pane.
  - **Drop Targets:**
    - Outer 24pt edge between sibling columns → `2pt` accent `landingLine` (reorder).
    - Target pane 20% Left / Right / Top / Bottom bands → `dropHighlight` (`Accent.Hint` + `1px` accent rim, radius 10) for **2D H/V split**.
    - Target pane center 40% → **stack as tab** in that pane.
    - Field cards / Tray cards can also be dragged directly onto Desk preview or pane edges to compose!
  - **Resizable 1pt Dividers:** Existing 1pt hairline with 9pt invisible hit zone, subtle `3×24pt` grip pill on hover, double-click equalizes split (`50/50`), min pane `320×160pt`.
  - **Keyboard Parity:** `⌘\` split right, `⌘⇧\` split down, `⌃Tab` cycle stack, `⌘⌥←→↑↓` move focus, `⌘P` Desk Switcher showing composed panes & tabs, `Esc` cancels drag.

### Pillar C — Curated `object-N-A` + `ArcMD` Markdown & Knowledge Power Features
All built strictly inside Incipit's `internal/editor` ghost-notation grammar and quiet surfaces:
1. **LaTeX Suite Policy (`internal/core/mdshortcuts` ported from `legacy-v0.4`):** `mk` (`$|$`), `dm` (`$$`), `sr` (`^2`), `ff` (`\frac{}{}`), `@a`–`@z` Greek letters, Tab-stop navigation — rendered natively by Incipit's `untie` TeX/Typst engine (zero WebView!).
2. **1-Backspace Smart Rollback & Paired Symbols (`TabOut`):** Immediate Backspace after any auto-transform (`**bold**`, `==hi==`, smart quote, math snippet, callout) reverts to literal keystrokes.
3. **Rich Obsidian Markdown Constructs:**
   - **YAML Properties:** Compact 1-line collapsed summary above title (*"3 properties · research, draft"*), click to expand into clean 2-column key/value grid.
   - **Callouts (`> [!tip]`):** 2pt left rule + 3–4% surface tint across 4 muted warm tones (`note`, `tip`, `warn`, `danger`), foldable `[!tip]-`.
   - **Collapsible `<details>`:** Gutter chevron outside the prose measure so line alignment never shifts.
   - **`[[Wikilinks]]` + Inline Autocomplete:** Ghosted brackets, resolved/unresolved underline, click / `⌘`-click (adjacent pane) / `⌥`-click (peek), caret-anchored 320pt autocomplete (`#` headings, `|` alias, *"Create 'X'"*).
   - **`==Highlight==`:** Warm amber wash (22% dark / 35% light).
   - **Per-Pane Raw Source View (`⌘E`):** 200ms cross-fade to 14.5pt mono preserving caret & scroll, with subtle `Source` pill in header.
4. **Quiet Power Tools (Zero Sidebar Bloat):**
   - **Backlinks & Unlinked Mentions:** Rendered cleanly at the **end of the sheet** (`REFERENCED BY · N` + collapsed Unlinked Mentions with hover `Link` action) and summarized in Sheet Info (`⌘I`).
   - **Knowledge Graph ("Constellation" Field Mode + Local Graph in Sheet Info):** Clean warm-neutral GPU-rendered constellation view respecting Vault scope, no neon jitter.
   - **AI Workspace + Local Vault RAG (`⌘J`):** First-class Desk pane type using the same serif prose + inline wikilink citations + same Pill scope token (`aiworkspace` + `vaultcontext` ported from `legacy-v0.4`).
   - **Snippets (`;;`) & Templates (`_templates/` in Field `+`) + Export (Markdown / Vector PDF / HTML / DOCX).**

### Pillar D — Performance Optimization & MyGo Native Module (`modules/vaultcore` in Rust)
1. **Fix Incipit's 4 Built-In Hot-Path Bottlenecks First:**
   - Gate `Saver.writePending()`'s `store.Verify` (3× encode + decode on every 250ms save!) behind startup/periodic check instead of every autosave.
   - Replace `AppState.View()`'s per-frame full `a.sessions` O(N) loops + per-frame `syncMenu()` with an `open/dirty` session set and version-dirty menu sync.
   - Remove `theme uintptr` from `page.layoutKey` so animated theme transitions don't trigger full text re-shaping every frame; evict closed `sheetSession.engine` instances.
2. **Build `modules/vaultcore` — Zero-cgo MyGo Native Module in Rust (`//mygo:native`):**
   - Leverages MyGo v0.10's `//mygo:native` + `mygo/ffi` (`purego`, `CGO_ENABLED=0` preserved) with clean pure-Go fallback via `errors.ErrUnsupported`.
   - Stateful opaque `Vault` handle in Rust implementing:
     - **Parallel SIMD Vault Scan & Metadata Extraction** (`rayon` + `ignore` + `memchr`): extracts title, YAML frontmatter, `#tags`, `[[wikilinks]]`, headings, and mtime across 4,501+ Markdown files in single-digit milliseconds with near-zero Go heap allocation.
     - **Sub-Millisecond Full-Text & Fuzzy Quick-Switch Search** (`memchr::memmem` + `nucleo-matcher`): returns ranked Top-K hits with byte snippets across thousands of notes in `< 1.5 ms`.
     - **ARM NEON SIMD `f32` Cosine Top-K Vector Search** (ingesting embeddings via zero-copy `*native.Buffer`): accelerates Vault RAG / related notes by 15–40× with zero Go allocations.
   - Includes a Go benchmark suite (`BenchmarkVaultCore_GoVsRust`) comparing pure-Go baseline vs Rust `vaultcore` on the 4,501-note synthetic vault!

---

## 3. Execution Waves & Verification Gates

1. **Wave 0 (Baseline Rebase):** Copy clean `caelyreth/incipit` into workspace, rebrand to `object-N-A` (custom icon, `mygo.json`, AGPL-3.0 attribution), run `go tool fetch`, verify `go test ./...` and macOS app build launch cleanly.
2. **Wave 1 (Incipit Perf Fixes + Rust Native Module `modules/vaultcore`):** Fix Incipit's 4 core hot-path bottlenecks + build, generate, test, and benchmark `modules/vaultcore` (Rust `//mygo:native` + pure-Go fallback).
3. **Wave 2 (Pillar A — Local `.md` & Obsidian Vault Engine + Lossless Round-Trip):** Mountable Vaults, loose `.md` open/drop/CLI, lossless block-preserving Markdown round-trip, live watcher + conflict bar, Field groups & Pill vault scopes.
4. **Wave 3 (Pillar B — Free 2D Drag-and-Drop Desk Composition):** Recursive `PaneNode` split + tab-stack engine, title drag handle, 2D edge split & center tab drop zones, sibling `landingLine`, draggable 1pt dividers, `⌘\` / `⌘⇧\` / `⌘P` integration.
5. **Wave 4 (Pillar C — Editor Superpowers & Quiet Power Tools):** LaTeX Suite (`mdshortcuts`), 1-Backspace rollback + TabOut, Callouts, `<details>`, `==highlight==`, `[[wikilinks]]` + autocomplete, YAML Properties, `⌘E` Source view, Backlinks at sheet end, Constellation Graph, AI Desk pane (`⌘J`), Snippets/Templates/DOCX+HTML Export.
6. **Wave 5 (Codex CLI Review + Live Interactive Visual QA + Benchmarks + Ship):**
   - Full `go test ./...`, `-race` tests, Rust `cargo test`, `BenchmarkVaultCore`, 4,501-note `footprint` benchmark.
   - Codex CLI (`gpt-6.2-sol`, `max`) full code review + live interactive UI QA comparing screenshots side-by-side against stock `/Applications/Incipit.app` (enforcing rest-state visual fidelity!).
   - Fix all P1/P2 findings, build & install `~/Applications/object-N-A.app`, push to GitHub, and write final walkthrough.
