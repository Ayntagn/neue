# object-N-A

A calm, local-first spatial writing workspace built in zero-cgo Go (`CGO_ENABLED=0`) and rendered natively through [Evil MyGo](https://github.com/caelyreth/evil-mygo) without Electron or webviews.

Based on [Incipit](https://github.com/caelyreth/incipit)'s Field-to-Desk aesthetic and deterministic editor engine, **object-N-A v2** extends the workspace for direct local Markdown files, Obsidian vaults, free 2D spatial pane layouts, native Rust indexing/SIMD vector search, and an integrated local-RAG AI workspace.

> [!NOTE]
> **v2 Alpha:** object-N-A v2 is under active development. Keep backups of important vaults and notebooks.

## Highlights

- **Direct Local Markdown & Obsidian Vaults:** Open loose `.md`/`.markdown` files or mount entire Obsidian vaults with lossless round-trip editing, external-change detection, conflict resolution, 3-tier prioritized disk persistence (`P0` active/pinned > `P1` background > `P2` metadata, `2s` max-wait ceiling, parent-dir `fsync`, crash-safe recovery drafts in `<dataDir>/drafts/`), full disk file management (New in folder, Rename, Move, Duplicate, Trash with Undo, Pin), and nested folder search across Field and `⌘P` Switcher (`$in:<Vault>/<Subfolder>`).
- **Spatial 2D Desk:** Free drag-and-drop horizontal and vertical pane splitting, nested split resizing, and tab stacking directly on the Desk.
- **Zero-cgo Rust & Zig Native Modules (`mygo native`):**
  - **`modules/vaultcore` (Rust):** Single-pass parallel Markdown vault scanning (`ScanSlim` & `Scan`), compact single-arena delta-varint inverted trigram/Unicode posting index with on-demand OS page-cache verification (cutting physical RAM by **~66.5%**, from 641 MB down to ~215 MB on a 10,956-note / 23.4M-word vault), bounded tombstone auto-compaction, nested folder indexing/ranking (`SearchFolders`), fuzzy path search, and zero-copy ARM NEON SIMD float32 `TopKCosine` vector search — with an automatic pure-Go fallback.
  - **`modules/textkernel` (Zig 0.17.1):** Zero-cgo text/rendering kernel for single-pass code-focus directive scanning (`ParseCodeFocus`), phase-anchored sine-wave generation (`BuildSineWave`), line-start offset indexing (`LineStarts`), and CJK-aware word/line/character counting (`CountLinesAndCJK`) — with an automatic pure-Go fallback.
  - **`modules/weavonexport` (Rust):** Sandboxed [Weavon](https://github.com/weavon/weavon) v0.3.0 (MIT/Apache-2.0) document export engine supporting zero-TeX Knuth-Plass **PDF**, standalone/self-contained **HTML**, **DOCX**, **EPUB**, **LaTeX**, **Typst**, **ODT**, **RTF**, **PPTX**, **RST**, **Org**, **AsciiDoc**, **MediaWiki**, and **JSON AST** with embedded local image assets.
- **Rich Markdown, Typography & Editorial Authoring:**
  - **Semantic Prose Colors & `.incipit-theme.json` Overrides:** High-distinction default cool Sage `` `inline code` `` (independent ink + tinted pill + 1px hairline border) vs luminous warm gold/amber `==highlight==`, customizable in **Settings → Appearance → Prose Colors** (curated preset swatches, Custom Dark/Light Hex inputs with alpha-aware WCAG 4.5:1 contrast check, split Dark/Light live preview, Reset) and per-vault `.incipit-theme.json` (`overrides.prose.highlight`, `overrides.prose.inlineCode`, `overrides.prose.paragraphIndent`).
  - **Paragraph First-Line Auto-Indent (`Off | 2em`):** Visual-only CJK/editorial `2em` first-line indentation on body paragraphs via native `ui.TextShape.Indent`, automatically excluded on headings, lists, blockquotes, code/math blocks, tables, image-only paragraphs, and Source mode.
  - **Code Block ↔ External IDE Round-Trip (`⌘⌥O` / hover `↗`):** Export any fenced code block to a unique temp file in VS Code, Cursor, Zed, Windsurf, or a custom `{file}` CLI; every `⌘S` live-syncs into the exact code block as one undoable edit (protected by engine-generation & read-only guards), and closing the temp tab (`⌘W`) flushes final edits and returns focus directly to object-N-A.
  - **Floating Desk File Tree (`⌘⇧B` / title pill 📁) & Wikilink Click Navigation:** Independent native floating utility window with lazy O(1) folder expansion for 10,000+ notes, vault switcher, debounced filter, and keyboard/mouse navigation; plus in-document `[[wikilink]]` & `[[Note#Heading]]` click navigation (plain / `⌘`-tab / `⌘⌥`-split / `⌥`-edit caret, heading jump + Afterglow flash, race-free unresolved note creation with 6s Undo).
  - **Non-Colliding Floating Top-of-Sheet Banners:** Draft Recovery, Disk Conflict, and Save Failed notices float cleanly at `y=52` below the Desk header and multi-tab strip (zero overlap with traffic lights, title pill, or close button) with priority stacking and automatic reading-top clearance.
  - **Typographic List Markers (`Notation: Hidden`):** Hides raw Markdown syntax while rendering crisp nested unordered bullets (`•`, `◦`, `–`) and aligned ordered numerals (`1.`, `2.`, …) in muted ink.
  - **Format Shortcuts & Wavy Underline:** `⌘⇧X` strikethrough (`~~text~~`), `⌘⇧H` highlight (`==text==`), and `⌘⇧U` warm amber sine-wave underline (`<u class="wavy">text</u>`, preserving plain `<u>` untouched).
  - **Shiki-Style Code-Block Mist & Focus:** Supports inline `// [!code focus]` / `[!code focus:N]` comments (hidden at rest, muted on caret entry), canonical ```` ```lang focus=5-6,9 ```` fence metadata, `{1,3-5}` subtle line highlights, and interactive `Toggle Line Focus` (`⌘⌥L`). Unfocused lines softly mist away behind a `2 DIP` warm left focus rail with smooth `200ms` dissolve on hover, caret entry, or Find match.
  - **Code-Fence Auto-Completion:** Typing ```` ``` ```` or `~~~` immediately creates a code block with focused inline language entry and 1-Backspace rollback.
  - **LaTeX Suite & Matrix Shortcuts:** Live TeX/Typst formula rendering, `mk`/`dm` math entry, environment/calculus/accent/set snippets (`pmat`, `bmat`, `cases`, `align`, `dint`, `sum`, `lim`, `xhat`, etc.) with `${1:default}` placeholder selection, and matrix `Tab` (` & `) / `Enter` (` \\`) shortcuts.
  - **True Float Left / Right Image Text Wrapping & Layout Editor (`⌘⌥I`):** Scaled floated images (`<= 70%` width, `>= 220 DIP` remaining column) wrap sibling paragraphs, list items, and blockquotes cleanly alongside the figure with cap-height alignment, `hspace`/`vspace` margins, visual Up/Down navigation, automatic clearance on headings/code/tables/math, and a two-column metadata modal with lossless Markdown ↔ HTML `<img>` round-trip.
  - **120Hz Viewport & Scroll Performance:** O(log N) binary-search viewport culling (`7 ns/op`, 0 allocs on 500 paragraphs), O(1) unit/wikilink lookup maps, cached segment ink colors, cached revisioned backlinks, and zero relayouts on theme blends.
  - **1-Backspace Smart Rollback:** Reverts automatic formatting triggers, code fences, and LaTeX snippet expansions in a single backspace.
  - **Obsidian-Compatible Blocks:** Callouts (`> [!note]`), `<details>` disclosures, collapsed YAML frontmatter, language-highlighted code panels, per-pane Source view (`⌘E`), Typewriter mode, and UAX #29 + ICU CJK typography.
- **Knowledge Graph & Connections:** Live **Backlinks** and **Unlinked Mentions** footer, wikilink navigation & autocomplete, and an interactive **Constellation Graph** view.
- **AI Workspace & Local NEON SIMD RAG:** Context-aware AI side pane with vault-indexed chunk retrieval, clickable citations, and local cosine similarity ranking accelerated by `vaultcore`.

## Editor & Native Architecture

- **[`internal/editor`](internal/editor):** Headless, deterministic editor engine with an immutable `doc.ID`-addressed AST, reversible transaction primitives, isolated policies (`vocab`/`manifest`), and memoised presentation (`present`).
- **[`internal/app/vault`](internal/app/vault) & [`internal/app/markdown`](internal/app/markdown):** Vault mount management, lossless Markdown round-tripping, backlink/mention indexing, and filesystem watching.
- **[`modules/vaultcore`](modules/vaultcore):** Zero-cgo MyGo native module written in Rust (zero external Cargo dependencies) with a pure-Go fallback (`fallback.go`).
- **[`modules/textkernel`](modules/textkernel):** Zero-cgo MyGo native module written in Zig 0.17.1 with a pure-Go fallback (`fallback.go`).
- **[`modules/weavonexport`](modules/weavonexport):** Zero-cgo MyGo native module wrapping [Weavon](https://github.com/weavon/weavon) v0.3.0 in Rust.

## Building & Installing

### Prerequisites

- Go (version specified in [`go.mod`](go.mod))
- Optional: Rust toolchain (`cargo` / `rustc`) and Zig (`0.17.1+`) for building the native `vaultcore`, `textkernel`, and `weavonexport` shared libraries; without them, `vaultcore` and `textkernel` fall back automatically to pure Go.

### Run & Test from Source

```sh
go tool fetch
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go build ./cmd/incipit
go run ./cmd/incipit
```

To verify the `vaultcore` native module directly:

```sh
go tool mygo native check
```

### Build Production Packages

```sh
go tool fetch
go tool mygo build
```

### Install on macOS

Build and install `object-N-A.app` into `~/Applications`:

```sh
./packaging/install-macos.sh
```

### Nix (Linux)

Linux packaging and development shells are defined in [`flake.nix`](flake.nix) and [`nix/package.nix`](nix/package.nix).

## Attribution & License

**Based on [Incipit](https://github.com/caelyreth/incipit)** (Copyright © 2026 Yu / Caelyreth).

- **Source code:** Licensed under [AGPL-3.0-only](LICENSE). Copyright © 2026 object-N-A Contributors · Based on Incipit (Copyright © 2026 Yu / Caelyreth).
- **Brand & artwork:** `assets/brand.svg`, `assets/icon.png`, and `packaging/object-n-a.icns` are original object-N-A artwork; none of upstream Incipit's restricted brand artwork is included. See [`BRAND.md`](BRAND.md) for object-N-A's artwork provenance and the preserved upstream Incipit brand policy.
- **Community & third-party:** See [Code of Conduct](CODE_OF_CONDUCT.md) and ICU/Unicode notices in [`internal/text/wordseg/LICENSES`](internal/text/wordseg/LICENSES).
