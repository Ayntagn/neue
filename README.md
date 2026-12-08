# object-N-A

A calm, local-first spatial writing workspace built in zero-cgo Go (`CGO_ENABLED=0`) and rendered natively through [Evil MyGo](https://github.com/caelyreth/evil-mygo) without Electron or webviews.

Based on [Incipit](https://github.com/caelyreth/incipit)'s Field-to-Desk aesthetic and deterministic editor engine, **object-N-A v2** extends the workspace for direct local Markdown files, Obsidian vaults, free 2D spatial pane layouts, native Rust indexing/SIMD vector search, and an integrated local-RAG AI workspace.

> [!NOTE]
> **v2 Alpha:** object-N-A v2 is under active development. Keep backups of important vaults and notebooks.

## Highlights

- **Direct Local Markdown & Obsidian Vaults:** Open loose `.md`/`.markdown` files or mount entire Obsidian vaults with lossless round-trip editing, external-change detection, conflict resolution, and side-by-side SQLite notebook support.
- **Spatial 2D Desk:** Free drag-and-drop horizontal and vertical pane splitting, nested split resizing, and tab stacking directly on the Desk.
- **Zero-cgo Rust Native Modules (`mygo native`):**
  - **`modules/vaultcore`:** Parallel Markdown vault scanning, metadata extraction, off-heap full-text and fuzzy path search, and zero-copy ARM NEON SIMD float32 `TopKCosine` vector search — with an automatic pure-Go fallback.
  - **`modules/weavonexport`:** Sandboxed [Weavon](https://github.com/weavon/weavon) v0.3.0 (MIT/Apache-2.0) document export engine supporting zero-TeX Knuth-Plass **PDF**, standalone/self-contained **HTML**, **DOCX**, **EPUB**, **LaTeX**, **Typst**, **ODT**, **RTF**, **PPTX**, **RST**, **Org**, **AsciiDoc**, **MediaWiki**, and **JSON AST** with embedded local image assets.
- **Rich Markdown & Academic Authoring:**
  - **Code-Fence Auto-Completion:** Typing ```` ``` ```` or `~~~` immediately creates a code block with focused inline language entry and 1-Backspace rollback.
  - **LaTeX Suite & Matrix Shortcuts:** Live TeX/Typst formula rendering, `mk`/`dm` math entry, environment/calculus/accent/set snippets (`pmat`, `bmat`, `cases`, `align`, `dint`, `sum`, `lim`, `xhat`, etc.) with `${1:default}` placeholder selection, and matrix `Tab` (` & `) / `Enter` (` \\`) shortcuts.
  - **Image Metadata & Layout Editor (`⌘⌥I`):** Two-column modal with live wrap preview, natural dimensions, relative path/URL picker, pixel/`%` sizing with aspect lock, `hspace`/`vspace` spacing steppers, Block / Float Left / Center / Float Right alignment, Inline toggle, and lossless Markdown `![alt](src)` ↔ HTML `<img>` round-trip serialization.
  - **1-Backspace Smart Rollback:** Reverts automatic formatting triggers, code fences, and LaTeX snippet expansions in a single backspace.
  - **Obsidian-Compatible Blocks:** Callouts (`> [!note]`), `<details>` disclosures, collapsed YAML frontmatter, language-highlighted code panels, per-pane Source view (`⌘E`), Typewriter mode, and UAX #29 + ICU CJK typography.
- **Knowledge Graph & Connections:** Live **Backlinks** and **Unlinked Mentions** footer, wikilink navigation & autocomplete, and an interactive **Constellation Graph** view.
- **AI Workspace & Local NEON SIMD RAG:** Context-aware AI side pane with vault-indexed chunk retrieval, clickable citations, and local cosine similarity ranking accelerated by `vaultcore`.

## Editor & Native Architecture

- **[`internal/editor`](internal/editor):** Headless, deterministic editor engine with an immutable `doc.ID`-addressed AST, reversible transaction primitives, isolated policies (`vocab`/`manifest`), and memoised presentation (`present`).
- **[`internal/app/vault`](internal/app/vault) & [`internal/app/markdown`](internal/app/markdown):** Vault mount management, lossless Markdown round-tripping, backlink/mention indexing, and filesystem watching.
- **[`modules/vaultcore`](modules/vaultcore):** Zero-cgo MyGo native module written in Rust (zero external Cargo dependencies) with a pure-Go fallback (`fallback.go`).

## Building & Installing

### Prerequisites

- Go (version specified in [`go.mod`](go.mod))
- Optional: Rust toolchain (`cargo` / `rustc`) for building the native `vaultcore` shared library (`libVaultcore.dylib` / `libVaultcore.so` / `Vaultcore.dll`); without it, the pure-Go fallback is used automatically.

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
