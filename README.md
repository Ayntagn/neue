# neue

A calm, local-first spatial writing workspace built in zero-cgo Go (`CGO_ENABLED=0`) and rendered natively through [Evil MyGo](https://github.com/caelyreth/evil-mygo) without Electron.

Based on [Incipit](https://github.com/caelyreth/incipit)'s Field-to-Desk aesthetic and deterministic editor engine, **neue** extends the workspace for direct local Markdown files, Obsidian vaults, free 2D spatial pane layouts, native Rust indexing/export, an AI-facing headless CLI + GUI IPC bridge, an embedded pure-Go terminal, and a hybrid Lite/Web Browser.

> [!NOTE]
> **v2 Alpha:** neue is under active development. Keep backups of important vaults and notebooks.

## Highlights

- **Direct Local Markdown & Obsidian Vaults:** Open loose `.md`/`.markdown` files or mount entire Obsidian vaults with lossless round-trip editing, external-change detection (including attachment deltas), conflict resolution, 3-tier prioritized disk persistence (`P0` active/pinned > `P1` background > `P2` metadata, `2s` max-wait ceiling, parent-dir `fsync`, crash-safe recovery drafts in `<dataDir>/drafts/`), full disk file management (New in folder, Rename, Move, Duplicate, Trash with Undo, Pin), and nested folder search across Field and `⌘P` Switcher (`$in:<Vault>/<Subfolder>`).
- **Spatial 2D Desk & Free Drag-and-Drop:** Free 2D drag-and-drop horizontal and vertical pane splitting, nested split resizing, 5-zone drop preview, tab stacking directly on the Desk, and cross-window drag-and-drop from the Floating File Tree onto Desk panes.
- **Floating panes:** Use the pane's title menu, pop-out button, or command palette to move a note, code editor, terminal, or browser into its own window. Pin it above other windows or dock it back without restarting the session. `⌘W` closes only the focused view. From the terminal, use `neue open notes.md --float` for a note or `neue code main.go --float` for a manually saved code file.
- **Markdown Links, Reference Links & Local Links:** Full CommonMark inline (`[label](url)`), reference-style (`[label][ref]` + `[ref]: url`), local `.md`/attachment/`file://`, and `#heading` links with click modifiers (`⌘`-click open, `⌘⇧`-click split local note or copy external URL, `⌘⌥`-click reveal in File Tree/Finder), inline `⌘⇧K` insert/edit link popover (updating reference definitions and link spans in one undoable transaction), and `⌘⌥K` Unlink preserving inner formatting.
- **Embedded Pure-Go Terminal (`⌘J` / `⌘⇧J`):** Integrated VT100/ANSI/256-color/truecolor PTY terminal pane right on the Desk with scrollback selection and clipboard copy/paste, clickable OSC 8 / URL / file paths, configurable shell/start directory, and optional `ConfirmClose` protection for active foreground jobs.
- **Hybrid Lite & Web Browser (`⌘⇧L`):** Pure-Go zero-cgo Lite Reader converting HTML, Markdown, and RSS/Atom feeds into calm read-only publication typography with TOC sidebar, video poster cards (with configurable bounded thumbnail loading), 1-click symlink-safe atomic **Clip to Vault** (`os.OpenRoot`), and a **Bookmarks Bar**. Direct AppKit `WKWebView` overlay (`modules/webhost`) powers live Web mode with **Persistent Account Login & Cookie Bridge** plus idle-tab unloading.
- **Unified Go/Rust Tag Engine, File Tree Tags Tab & Barnes-Hut Knowledge Graph:** Consistent `#nested/tag` extraction across Go and Rust (`vaultcore`), a dedicated **Tags** tab in the Floating File Tree, and a Barnes-Hut accelerated **Constellation Knowledge Graph** for smooth navigation across large vaults.
- **AI-Facing Headless CLI & Local GUI IPC:** Scriptable `neue` CLI (with machine-readable `--json` output and `agent-guide`) for vault listing, note reading/editing/searching, backlinks/outline queries, and live GUI control (`open`, `focus`, `reveal`) over a local Unix domain socket.
- **Standalone 「多样化 / Toolkit」 Settings Page:** Unified configuration for CLI symlink installation & agent guide copy, embedded Terminal behavior, Lite/Web Browser preferences, and global Code Block Line Numbers.
- **Zero-cgo Rust & Optional Swift Native Modules (`mygo native`):**
  - **`modules/vaultcore` (Rust):** Single-pass parallel Markdown vault scanning (`ScanSlim` & `Scan`), compact single-arena delta-varint inverted trigram/Unicode posting index with on-demand OS page-cache verification (cutting physical RAM by **~66.5%**, from 641 MB down to ~215 MB on a 10,956-note / 23.4M-word vault), bounded tombstone auto-compaction, nested folder indexing/ranking (`SearchFolders`), fuzzy path search, and zero-copy ARM NEON SIMD float32 `TopKCosine` vector search — with an automatic pure-Go fallback.
  - **`modules/weavonexport` (Rust):** Sandboxed [Weavon](https://github.com/weavon/weavon) v0.3.0 (MIT/Apache-2.0) document export engine supporting zero-TeX Knuth-Plass **PDF**, standalone/self-contained **HTML**, **DOCX**, **EPUB**, **LaTeX**, **Typst**, **ODT**, **RTF**, **PPTX**, **RST**, **Org**, **AsciiDoc**, **MediaWiki**, and **JSON AST** with embedded local image assets.
  - **`modules/webhost` (optional macOS Swift):** Optional native `WKWebView` bridge for ephemeral Web-mode browsing inside the Hybrid Lite Browser, falling back cleanly when unavailable.
- **Rich Markdown, Typography & Editorial Authoring:**
  - **Semantic Prose Colors & `.incipit-theme.json` Overrides:** High-distinction default cool Sage `` `inline code` `` (independent ink + tinted pill + 1px hairline border) vs luminous warm gold/amber `==highlight==`, customizable in **Settings → Appearance → Prose Colors** (curated preset swatches, Custom Dark/Light Hex inputs with alpha-aware WCAG 4.5:1 contrast check, split Dark/Light live preview, Reset) and per-vault `.incipit-theme.json` (`overrides.prose.highlight`, `overrides.prose.inlineCode`, `overrides.prose.paragraphIndent`).
  - **Code Block Line Numbers & Shiki-Style Focus:** Toggle crisp code block line numbers globally, plus inline `// [!code focus]` / `[!code focus:N]` comments, canonical ```` ```lang focus=5-6,9 ```` fence metadata, `{1,3-5}` subtle line highlights, and interactive `Toggle Line Focus` (`⌘⌥L`).
  - **Paragraph First-Line Auto-Indent (`Off | 2em`):** Visual-only CJK/editorial `2em` first-line indentation on body paragraphs via native `ui.TextShape.Indent`, automatically excluded on headings, lists, blockquotes, code/math blocks, tables, image-only paragraphs, and Source mode.
  - **Code Block ↔ External IDE Round-Trip (`⌘⌥O` / hover `↗`):** Export any fenced code block to a unique temp file in VS Code, Cursor, Zed, Windsurf, or a custom `{file}` CLI; every `⌘S` live-syncs into the exact code block as one undoable edit (protected by engine-generation & read-only guards), and closing the temp tab (`⌘W`) flushes final edits and returns focus directly to neue.
  - **Floating Desk File Tree (`⌘⇧B` / title pill 📁) & Wikilink Click Navigation:** Independent native floating utility window with lazy O(1) folder expansion for 10,000+ notes, vault switcher, debounced filter, drag-to-Desk note opening, and keyboard/mouse navigation; plus in-document `[[wikilink]]` & `[[Note#Heading]]` click navigation (plain / `⌘`-tab / `⌘⌥`-split / `⌥`-edit caret, heading jump + Afterglow flash, race-free unresolved note creation with 6s Undo).
  - **Non-Colliding Floating Top-of-Sheet Banners:** Draft Recovery, Disk Conflict, and Save Failed notices float cleanly below the Desk header and multi-tab strip with priority stacking and automatic reading-top clearance.
  - **Typographic List Markers (`Notation: Hidden`):** Hides raw Markdown syntax while rendering crisp nested unordered bullets (`•`, `◦`, `–`) and aligned ordered numerals (`1.`, `2.`, …) in muted ink.
  - **Format Shortcuts & Wavy Underline:** `⌘⇧X` strikethrough (`~~text~~`), `⌘⇧H` highlight (`==text==`), and `⌘⇧U` warm amber sine-wave underline (`<u class="wavy">text</u>`, preserving plain `<u>` untouched).
  - **Code-Fence Auto-Completion & 1-Backspace Smart Rollback:** Typing ```` ``` ```` or `~~~` creates a code block with focused inline language entry; automatic formatting triggers, code fences, and LaTeX snippet expansions revert in a single backspace.
  - **LaTeX Suite & Matrix Shortcuts:** Live TeX/Typst formula rendering, `mk`/`dm` math entry, environment/calculus/accent/set snippets (`pmat`, `bmat`, `cases`, `align`, `dint`, `sum`, `lim`, `xhat`, etc.) with `${1:default}` placeholder selection, and matrix `Tab` (` & `) / `Enter` (` \\`) shortcuts.
  - **True Float Left / Right Image Text Wrapping & Layout Editor (`⌘⌥I`):** Scaled floated images wrap sibling paragraphs, list items, and blockquotes cleanly alongside the figure with a two-column metadata modal and lossless Markdown ↔ HTML `<img>` round-trip.
  - **120Hz Viewport & Scroll Performance:** O(log N) binary-search viewport culling, O(1) unit/wikilink lookup maps, pure-Go text/focus kernels, cached segment ink colors, cached revisioned backlinks, lazy full-text search index initialization, and zero relayouts on theme blends.
  - **Obsidian-Compatible Blocks:** Callouts (`> [!note]`), `<details>` disclosures, collapsed YAML frontmatter, language-highlighted code panels, per-pane Source view (`⌘E`), Typewriter mode, and UAX #29 + ICU CJK typography.
- **Knowledge Graph & Connections:** Live **Backlinks** and **Unlinked Mentions** footer, wikilink navigation & autocomplete, and an interactive **Constellation Graph** view.

## Editor & Native Architecture

- **[`internal/editor`](internal/editor):** Headless, deterministic editor engine with an immutable `doc.ID`-addressed AST, reversible transaction primitives, isolated policies (`vocab`/`manifest`), and memoised presentation (`present`).
- **[`internal/app/vault`](internal/app/vault) & [`internal/app/markdown`](internal/app/markdown):** Vault mount management, lossless Markdown round-tripping, backlink/mention indexing, and filesystem watching.
- **[`internal/app/cli`](internal/app/cli) & [`internal/app/ipc`](internal/app/ipc):** AI-facing headless CLI and local Unix-socket GUI control bridge.
- **[`internal/app/terminal`](internal/app/terminal) & [`internal/app/litebrowser`](internal/app/litebrowser):** Pure-Go PTY/VT100 terminal emulator and HTTP/HTML/Markdown/RSS Lite Reader engine.
- **[`modules/vaultcore`](modules/vaultcore):** Zero-cgo MyGo native module written in Rust (zero external Cargo dependencies) with a pure-Go fallback (`fallback.go`).
- **[`modules/weavonexport`](modules/weavonexport):** Zero-cgo MyGo native module wrapping [Weavon](https://github.com/weavon/weavon) v0.3.0 in Rust.
- **[`modules/webhost`](modules/webhost):** Optional macOS Swift MyGo native module wrapping `WKWebView` for ephemeral Web-mode browsing, with an automatic pure-Go fallback.

## Engineering Documentation

- **[Documentation Index (`docs/README.md`)](docs/README.md):** Full repository map and reading guide.
- **[System Architecture (`docs/ARCHITECTURE.md`)](docs/ARCHITECTURE.md):** Layer boundaries (§2.1), startup lifecycle, data directory topology, state flow, and performance/RAM budgets.
- **[Product & Interaction Design Manual (`docs/DESIGN_MANUAL.md`)](docs/DESIGN_MANUAL.md):** Aesthetic principles, Field↔Desk spatial model, Sliding Strip / 2D Split / Tab Stack composition, bottom-left `⌘P`/`⌘⇧N`, and Floating File Tree UX.
- **[Core Subsystems (`docs/SUBSYSTEMS.md`)](docs/SUBSYSTEMS.md):** Deterministic editor engine, Vault concurrency & crash journal, zero-cgo Rust/Swift native modules, CLI/IPC, terminal, browser, and external IDE bridge.
- **[Development & Maintenance Guide (`docs/DEVELOPMENT_GUIDE.md`)](docs/DEVELOPMENT_GUIDE.md):** Step-by-step extension recipes, test/race gates, macOS signing/packaging, and architectural invariants.

## Building & Installing

### Prerequisites

- Go (version specified in [`go.mod`](go.mod))
- Optional: Rust toolchain (`cargo` / `rustc`) for building the native `vaultcore` and `weavonexport` shared libraries (without it, `vaultcore` falls back automatically to pure Go); macOS Xcode Command Line Tools (`swiftc`) for the optional `webhost` Web-mode module.

### Run & Test from Source

```sh
go tool fetch
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go build ./cmd/neue
go run ./cmd/neue
```

To verify the native modules directly:

```sh
go tool mygo native check
```

### Build Production Packages

```sh
go tool fetch
go tool mygo build
```

### Install on macOS

Build and install `neue.app` into `~/Applications`:

```sh
./packaging/install-macos.sh
```

### Nix (Linux)

Linux packaging and development shells are defined in [`flake.nix`](flake.nix) and [`nix/package.nix`](nix/package.nix).

## Attribution & License

**Based on [Incipit](https://github.com/caelyreth/incipit)** (Copyright © 2026 Yu / Caelyreth).

- **Source code:** Licensed under [AGPL-3.0-only](LICENSE). Copyright © 2026 neue Contributors · Based on Incipit (Copyright © 2026 Yu / Caelyreth).
- **Brand & artwork:** `assets/brand.svg`, `assets/icon.png`, and `packaging/neue.icns` are original neue artwork; none of upstream Incipit's restricted brand artwork is included. See [`BRAND.md`](BRAND.md) for neue's artwork provenance and the preserved upstream Incipit brand policy.
- **Community & third-party:** See [Code of Conduct](CODE_OF_CONDUCT.md) and ICU/Unicode notices in [`internal/text/wordseg/LICENSES`](internal/text/wordseg/LICENSES).
