<div align="center">

# object-N/A

**A Local-First Markdown Knowledge Workspace Built with Go and MyGo**

[![Release](https://img.shields.io/badge/release-v0.4.0-2563EB?style=flat-square)](https://github.com/Ayntagn/object-N-A/releases/tag/v0.4.0)
[![Go](https://img.shields.io/badge/Go-1.27.3-00ADD8?style=flat-square&logo=go&logoColor=white)](https://go.dev/doc/)
[![MyGo](https://img.shields.io/badge/MyGo-v0.8.3-6366F1?style=flat-square)](https://mygo.egoist.dev/)
[![Platforms](https://img.shields.io/badge/platform-macOS%20%7C%20Windows%20%7C%20Linux-475569?style=flat-square)](#build-and-installation)
[![Language](https://img.shields.io/badge/UI-English%20%2F%20%E7%AE%80%E4%BD%93%E4%B8%AD%E6%96%87-0F766E?style=flat-square)](#interface-language)

<p>
  <a href="#key-features">Features</a> ·
  <a href="#performance-and-memory">Performance &amp; Memory</a> ·
  <a href="#getting-started">Getting Started</a> ·
  <a href="#build-and-installation">Build &amp; Installation</a> ·
  <a href="#vault-management">Vault Management</a> ·
  <a href="#architecture-and-stack">Architecture</a> ·
  <a href="#documentation">Documentation</a>
</p>

</div>

---

**object-N/A** is a native, local-first Markdown desktop application engineered for high-volume knowledge bases. It unifies file-based vault management, rapid Markdown and LaTeX authoring, real-time rendering, PDF reading and export, and interactive knowledge graphs within a single lightweight workspace.

All documents are stored as plain files on the local filesystem. Opening any existing directory as a Vault immediately provides tree navigation, live preview, backlink and tag indexing, and graph exploration—without proprietary formats, mandatory cloud synchronization, or Electron runtime overhead.

---

## Key Features

| Capability | Description |
| :--- | :--- |
| **File & Vault Management** | Operates directly on standard local directories with a virtualized file tree engineered for multi-thousand-note vaults. Supports opening existing Obsidian or plain Markdown repositories as well as creating new vaults. |
| **Markdown Authoring & Live Preview** | Offers Source, Split, Preview, and WYSIWYG editing modes. Includes paired delimiter auto-completion and selection wrapping (`$`, `$$`, `*`, `**`, `~`, `~~`, `` ` ``, and ASCII/CJK brackets), TabOut navigation, and intelligent CJK/Latin/inline-math spacing (Easy Typing style). Preview and exported PDFs automatically inherit the configured editor typography. |
| **LaTeX Snippet & Math Suite** | Compatible with Obsidian LaTeX Suite syntax and one-click `data.json` import. Expands rules automatically inside `$...$`, `$$...$$`, fenced ```` ```latex ````/`tex`/`math` blocks, and WYSIWYG display math editors. Supports nested automatic expansions inside active `$0`/`$1` tab stops (e.g., `dm`, `mk`, `ff`, `pmat`) while preserving `Tab` traversal, IME ASCII commit expansion, Autofraction (`/`), Matrix Shortcuts, Auto-Enlarge Brackets (`\left...\right`), and built-in snippet variables. |
| **Obsidian Ecosystem Compatibility** | Native support for **Dataview** (`dataview` query blocks, `AS` aliases, `FROM ""`, `file.*` metadata fields, and inline `$=dv.pages()` / `= this.*` expressions), **minimal-tabs** tabbed code blocks, **multi-column-markdown** layouts, **functionplot** SVG graphs, `preamble.sty` KaTeX macros, `cssclasses` and `.obsidian/snippets`, **Floating TOC**, auto-numbered academic **Callouts** (`theorem`, `definition`, `proof` with QED and `callout-manager` import), **nearest-picture** image pasting, and core workflow commands (Homepage, Daily Notes, Random Note, Bookmarks, Note Refactor, and Quick Switcher live preview). |
| **External Code Editor (Lidelle)** | Supports opening fenced code blocks directly in Lidelle via keyboard shortcut from both Source and WYSIWYG modes, synchronizing saved changes back to the active note. |
| **PDF Reading & Export** | Integrated PDF reader and high-fidelity Markdown-to-PDF export with language-aware syntax highlighting for code blocks. |
| **Knowledge Graph & Multi-Document Workspace** | Interactive 2D/3D graph visualization of wikilinks, backlinks, and tags, alongside multi-tab and multi-document editing within a single window. |
| **Bilingual Interface** | Full native localization in **English** and **Simplified Chinese (简体中文)** across settings, menus, command palettes, guides, and shortcuts, updated immediately and persisted across restarts. |

---

## Performance and Memory

### Comparison Against Obsidian (`v0.4.0` Baseline)

Benchmarked on **Apple M5, 24 GiB RAM, macOS 27.0.1**. Both applications opened an identical synthetic Vault containing **4,501 notes** and replayed a scripted split-view editing workload on a **119 KiB** Markdown document. Values represent medians across three alternating runs (physical memory includes the main process and all WebKit or Electron helper processes; CPU is normalized to 100% per core):

| Metric | object-N/A v0.4.0 | Obsidian 1.15.1 | Reduction |
| :--- | ---: | ---: | ---: |
| **Idle Physical Memory** | **331.5 MiB** | 492.4 MiB | `-32.7%` |
| **Idle Average CPU** | **1.16%** | 2.09% | `-44.5%` |
| **Editing Physical Memory** | **386.6 MiB** | 567.2 MiB | `-31.8%` |
| **Editing Peak Physical Memory** | **426.3 MiB** | 629.6 MiB | `-32.3%` |
| **Editing Average CPU** | **17.90%** | 24.47% | `-26.8%` |

> Full per-run measurements, first-window timings, methodology, and reproducible fixture scripts are documented in [docs/PERFORMANCE.md](docs/PERFORMANCE.md).

### Memory & Hot-Path Optimizations on `main`

Building on `v0.4.0`, the `main` branch introduces targeted reductions across the Metal rendering backend, WebView lifecycle, Go runtime, and editor hot paths:

- **MyGo Metal Backend & Frame Pacing**: Enables `framebufferOnly = 1` by default (toggling dynamically only when backdrop effects are present) for Apple Silicon lossless framebuffer compression; tracks exact `OpHole` geometry so Split Mode presents asynchronously via `presentDrawable:` + background drawable prefetching whenever the WebView hole is stationary (eliminating per-frame `waitUntilScheduled` main-thread GPU stalls); keeps triple-buffering (`maximumDrawableCount = 3`) for 120 Hz ProMotion smoothness while idle/occluded Metal trimming (`1s` idle / `500ms` occluded, plus 8s caret blink timeout) shrinks all drawables to `1×1` and releases GPU textures (persisted via `cmd/assets/mygo/`).
- **Zero-Stall Typing, Scroll Sync & Preview Pipeline**: Tiered typing preview debounce (`16ms` / `48ms` / `180ms`), `60 Hz` coalesced scroll-sync IPC with trailing flush, `rAF`-coalesced preview resize observer, fast zero-allocation `<details>`/`<summary>` disclosure projection (**6.17× faster**, `-91%` allocs), SWAR 8-byte `UTF16Len` (**10.79× faster**, `0 allocs`), fast chunk-skip mixed-spacing scanner (**7.68× faster**), cached `custom.css` stat/TTL lookup (eliminating 120/s disk reads), cached editor/workspace themes and status bar metric strings, and zero-allocation per-frame CJK `runeBytes` scratch buffers (`-38%` bytes/frame).
- **Idle WebView, Tab & Runtime Reclamation**: Destroys hidden Preview `WKWebView` instances after `15s` and releases the hidden WYSIWYG formula renderer after `8s`; clears WebKit `<canvas>`/`<img>`/`<video>` backing stores on detach; trims inactive-tab WYSIWYG image bitmaps, query caches, and duplicate dirty text buffers on tab/mode switches; configures `GOGC=35`, `128 MiB` soft `GOMEMLIMIT`, and debounced OS page scavenging on idle, detach, and window blur alongside `unique.Make` string interning and slab-packed `vaultindex`.

Measured on the same **4,501-note** benchmark vault on Apple M5 / macOS using Apple's `footprint` profiler (main process):

| Main Process `footprint` Metric | Pre-Optimization | Current `main` | Reduction |
| :--- | ---: | ---: | ---: |
| **Active Split Footprint at 3s (`phys_footprint`)** | 288 MB | **195 MB** | `-32.3%` |
| **Peak Physical Footprint (`phys_footprint_peak`)** | 325 MB | **197 MB** | `-39.4%` |
| **Foreground Reading Idle at 11s (`phys_footprint`)** | 266 MB | **143 MB** | `-46.2%` |
| **Occluded / Backgrounded (`phys_footprint`)** | 266 MB | **121 MB** | `-54.5%` |
| **`IOSurface` (Active / Idle)** | 116 MB / 67 MB | **50 MB / 17 MB** | `-56.9%` / `-74.6%` |
| **Idle / Occluded Metal GPU Buffers** | 108 MB | **4.5 MB / 2.3 MB** | `-95.8%` / `-97.9%` |
| **Go Heap (`Untagged`)** | 37 MB | **30 MB** | `-18.9%` |

---

## Getting Started

> [!TIP]
> **Prebuilt Binaries**: Signed installers and archives for **macOS (arm64)**, **Windows (amd64)**, and **Linux (amd64)**—along with SHA-256 checksums—are available on [GitHub Releases (v0.4.0)](https://github.com/Ayntagn/object-N-A/releases/tag/v0.4.0). To run the latest `main` branch optimizations and features, build from source below.

### Prerequisites

| Component | Requirement |
| :--- | :--- |
| **Go** | `1.27.3` |
| **MyGo** | `v0.8.3` |
| **macOS** | macOS 13 or later (system WKWebView) |
| **Windows** | Windows 10 or later (Microsoft Edge WebView2 Runtime) |
| **Linux** | Desktop environment with GTK 3 and WebKitGTK 4.1 |

### 1. Clone the Repository

Clone the latest `main` branch:

```bash
git clone --depth 1 https://github.com/Ayntagn/object-N-A.git
cd object-N-A
```

To build the tagged `v0.4.0` release instead, pass `--branch v0.4.0` or download the release source archive from [GitHub Releases](https://github.com/Ayntagn/object-N-A/releases).

### 2. Prepare Assets and Patched MyGo Sources

From the repository root, run:

```bash
go version
go run ./cmd/assets
```

> [!NOTE]
> Initial setup requires network access to fetch pinned Go modules, bundled fonts, and rendering assets, and to assemble the locally patched MyGo source tree (~**185 MB** of upstream assets in total).

---

## Build and Installation

| Platform | Build Output | Default Installation Path |
| :--- | :--- | :--- |
| **macOS** | `dist/object-n-a` | `~/Applications/object-N-A.app` |
| **Windows** | `dist/object-n-a.exe` | `%LOCALAPPDATA%\Programs\object-N-A` |
| **Linux** | `dist/object-n-a` | `~/.local/bin/object-n-a` |

### macOS

Requires **macOS 13** or later.

**Build and verify:**

```bash
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o dist/object-n-a ./cmd/app
./dist/object-n-a -version
```

**Package, install, and launch:**

```bash
sh packaging/install-macos.sh dist/object-n-a
open "$HOME/Applications/object-N-A.app"
```

To open a specific Vault directly on launch:

```bash
open "$HOME/Applications/object-N-A.app" --args -vault "$HOME/Notes"
```

---

### Windows

Requires **Windows 10** or later.

> [!IMPORTANT]
> Markdown preview and PDF rendering require the **Microsoft Edge WebView2 Evergreen Runtime**. Windows 11 includes it by default; on Windows 10 or systems without it, download the runtime from the [Microsoft WebView2 page](https://developer.microsoft.com/microsoft-edge/webview2/).

**Build and run in PowerShell:**

```powershell
New-Item -ItemType Directory -Force dist | Out-Null
$env:CGO_ENABLED = '0'
go build -trimpath -ldflags="-H=windowsgui" -o dist/object-n-a.exe ./cmd/app
.\dist\object-n-a.exe
```

**Install for the current user and register a Start Menu shortcut:**

```powershell
powershell.exe -NoProfile -ExecutionPolicy RemoteSigned -File .\packaging\install-windows.ps1 -Binary .\dist\object-n-a.exe
```

**Launch with a specific Vault:**

```powershell
.\dist\object-n-a.exe -vault "C:\path\to\Notes"
```

---

### Linux

Requires **GTK 3** and **WebKitGTK 4.1**:

- **Debian / Ubuntu**: `sudo apt install libwebkit2gtk-4.1-0`
- **Fedora**: `sudo dnf install gtk3 webkit2gtk4.1`
- **Arch Linux**: `sudo pacman -S gtk3 webkit2gtk-4.1`

**Build and run:**

```bash
mkdir -p dist
CGO_ENABLED=0 go build -trimpath -o dist/object-n-a ./cmd/app
./dist/object-n-a
```

**Install the binary and desktop entry:**

```bash
sh packaging/install-linux.sh dist/object-n-a
"$HOME/.local/bin/object-n-a" -vault "$HOME/Notes"
```

---

## Vault Management

object-N/A treats any standard directory as a Vault with zero lock-in. After launching, choose **Open Vault** to open an existing directory or **Create Vault** to initialize a new workspace, or specify a path via the `-vault` CLI flag:

```bash
object-n-a -vault "$HOME/Notes"
```

### Interface Language

Switch between **English** and **Simplified Chinese (简体中文)** at any time; the preference applies immediately and persists across sessions:

| Target Language | Settings Path |
| :--- | :--- |
| **English** | `设置` → `通用` → `设置与帮助语言` → **English** |
| **Simplified Chinese (简体中文)** | `Settings` → `General` → `Settings & Help Language` → **简体中文** |

---

## Architecture and Stack

object-N/A is built on [MyGo](https://github.com/egoist/mygo), implementing core indexing, editing, and native windowing in pure Go (`CGO_ENABLED=0`) while delegating document preview and rich visual rendering to each platform's native WebView engine:

| Layer | Technology |
| :--- | :--- |
| **Core & Indexing** | Go (`CGO_ENABLED=0`) |
| **Native UI & Windowing** | MyGo (Metal on macOS, Direct3D/OpenGL on Windows/Linux) |
| **Document Rendering** | Platform-native WebView (`WKWebView` / `WebView2` / `WebKitGTK`) |
| **Math & Diagrams** | Bundled KaTeX, Mermaid, Vega-Lite, and native SVG function plotting |

---

## Documentation

- [Performance Methodology and Per-Run Benchmarks](docs/PERFORMANCE.md)
- [Third-Party Dependencies and Licenses](docs/THIRD_PARTY.md)
- [GitHub Releases](https://github.com/Ayntagn/object-N-A/releases)
- [MyGo Documentation](https://mygo.egoist.dev/) · [Go Documentation](https://go.dev/doc/)

---

## Acknowledgments

Built with Go, MyGo, and the open-source libraries listed in [docs/THIRD_PARTY.md](docs/THIRD_PARTY.md).
