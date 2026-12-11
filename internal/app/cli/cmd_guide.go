package cli

import (
	"fmt"
	"runtime"
	"strings"
)

func cmdVersion() *cmdResult {
	data := map[string]any{
		"version":   Version,
		"goVersion": runtime.Version(),
		"goos":      runtime.GOOS,
		"goarch":    runtime.GOARCH,
	}
	return &cmdResult{
		Cmd:   "version",
		Data:  data,
		Human: fmt.Sprintf("neue %s (%s %s/%s)\n", Version, runtime.Version(), runtime.GOOS, runtime.GOARCH),
	}
}

func cmdHelp(args []string) *cmdResult {
	topic := ""
	if len(args) > 0 {
		topic = strings.ToLower(strings.TrimSpace(args[0]))
	}
	text := helpTextFor(topic)
	return &cmdResult{
		Cmd: "help",
		Data: map[string]any{
			"topic": topic,
			"usage": text,
		},
		Human: text,
	}
}

func helpTextFor(topic string) string {
	switch topic {
	case "vault":
		return `Usage: neue vault <subcommand> [flags]

Subcommands:
  vault list               List mounted vaults
  vault info [<vault>]     Show metadata and note/word counts for a vault
  vault stats [<vault>]    Show detailed stats (bytes, links, tags, folders)
  vault reindex [<vault>]  Force a full re-scan of one or all vaults
`
	case "note":
		return `Usage: neue note <subcommand> [flags]

Subcommands:
  note read <path> [--meta] [--body]
      Read a note with sha256 hash, frontmatter, tags, aliases, and body.
  note write <path> --if-hash <sha256-prefix>=12 [--content <text> | --stdin] [--force]
      Atomically overwrite a note. Refuses without --if-hash unless --force is set.
  note create <path> [--content <text> | --stdin] [--overwrite]
      Atomically create a new note (O_CREATE|O_EXCL unless --overwrite).
  note append <path> [--content <text> | --stdin] [--if-hash <prefix>] [--newline]
      Atomically append text to an existing note.
  note move <src> <dst>
      Atomically move or rename a note inside the vault while preserving PageKey.
  note delete <path> --if-hash <prefix> [--force] [--permanent]
      Move a note to vault trash (or permanently delete with --permanent).
`
	case "search":
		return `Usage: neue search [<query>] [--tag <t>]... [--any-tag <t>]... [--not-tag <t>]... [--untagged] [--exact] [--folder <f>] [--alias <a>] [--limit N] [--offset N]

Full-text, structured query (#tag, $tag:none, $tag:=exact, $in:folder), and metadata search powered by VaultIndex + Rust vaultcore.
`
	case "tags":
		return `Usage: neue tags [--tree] [--prefix <tag>] [--sort count|name] [--min N] [--limit N]

List or display the hierarchical tag tree across mounted vaults (or --vault <path>) with deduplicated rolled-up counts.
`
	case "links":
		return `Usage: neue links <subcommand> [flags]

Subcommands:
  links out <path>              Outgoing wikilinks from a note
  links back <path>             Incoming backlinks pointing to a note
  links unresolved              Broken/unresolved wikilinks across vault(s)
  links graph [--depth N] [<path>]
                                Knowledge graph nodes, edges, and adjacency map
`
	case "outline":
		return `Usage: neue outline <path>

Extract Markdown headings (level, text, slug, line, endLine) with exact line ranges.
`
	case "context":
		return `Usage: neue context <query> [--k 8] [--depth quick|balanced|deep]

Retrieve top-K relevant vault passages using vaultcontext + Rust NEON SIMD TopKCosine.
`
	case "export":
		return `Usage: neue export <path> --format <fmt> --out <file> [options]

Formats: md, html, pdf, docx, epub, latex, typst, odt, rtf, pptx, rst, org, asciidoc, mediawiki, json
Options: --standalone, --no-standalone, --self-contained, --toc, --toc-depth N, --page-size a4|letter, --strip-frontmatter, --title T
`
	case "open", "code", "focus", "reveal":
		return `Usage:
  neue open <note[#heading] | http(s)-url> [--split | --float] [--no-launch]
  neue gui open ...  (same arguments as neue open)
  neue code <path>[:line[:col]]... [--slide|--split|--tab|--in-place] [--float] [--wait] [--read-only]
  neue focus
  neue reveal <path>

Send live control commands to a running neue GUI over its local Unix socket.
Returns exit code 6 (ipc_unreachable) if no GUI is running.
`
	case "cli":
		return `Usage: neue cli <install|uninstall|status> [--prefix ~/.local/bin] [--force]

Manage the neue CLI symlink on your PATH.
`
	default:
		return `neue — Headless AI-Facing CLI & Local GUI Controller

Usage:
  neue [global flags] <command> [command flags]

Commands:
  vault       list | info | stats | reindex
  note        read | write | create | append | move | delete
  search      Full-text, tag, folder, and alias search
  tags        List or inspect hierarchical tags (--tree, --prefix, --sort, --min)
  links       out | back | unresolved | graph
  outline     Extract Markdown heading tree with line ranges
  context     Top-K semantic/TF-IDF passage retrieval (NEON SIMD)
  export      Convert notes to md, html, pdf, docx, epub, latex, typst, ...
  open        Open a note (optional #heading) or HTTP(S) URL; --float opens its own window
  focus       Bring the running GUI window to the front
  reveal      Reveal a note in the running GUI sidebar
  cli         install | uninstall | status (manage PATH symlink)
  agent-guide Print concise Markdown reference doc for AI agents
  version     Show CLI version
  help        Show help for all commands or a specific topic

Global Flags (accepted before or after subcommand):
  --vault <name-or-path>   Target a specific mounted vault or folder path
  --data-dir <dir>         Override application data directory
  --json                   Emit v1 JSON envelope (default when stdout is not a TTY)
  --human                  Emit human-readable text (default on TTY)
  --ndjson                 Emit newline-delimited JSON items
  --fields <a,b,c>         Project only selected fields in JSON/NDJSON output
  --dry-run                Validate and preview mutations without modifying disk
  --quiet, -q              Suppress non-error output (human) or warnings (JSON)

Exit Codes:
  0 OK | 1 Internal | 2 Usage | 3 Not found | 4 Hash conflict | 5 Vault missing | 6 GUI unreachable
`
	}
}

const agentGuideMarkdown = `# neue CLI — AI Agent Quick Reference

neue provides a 100% headless, scriptable CLI designed for AI coding agents (Claude Code, Codex, Antigravity) and automation pipelines.

## Output Protocol & Global Flags

- **Default output**: When stdout is NOT a TTY (pipes, agent tool calls), every command automatically emits a single-line **v1 JSON envelope**:
  ` + "```json" + `
  {"v":1,"ok":true,"cmd":"note.read","data":{...},"warnings":[],"error":null}
  ` + "```" + `
  On failure:
  ` + "```json" + `
  {"v":1,"ok":false,"cmd":"note.write","warnings":[],"error":{"code":"conflict","message":"...","detail":{"current_hash":"..."}}}
  ` + "```" + `
- **Global flags** (accepted before OR after any subcommand):
  - ` + "`--vault <name-or-path>`" + ` — Scope to a mounted vault name or directory path.
  - ` + "`--data-dir <dir>`" + ` — Override metadata directory (default: ` + "`NEUE_HOME`" + ` -> ` + "`OBJECT_NA_HOME`" + ` -> ` + "`INCIPIT_HOME`" + ` -> OS config dir).
  - ` + "`--json`" + ` / ` + "`--human`" + ` / ` + "`--ndjson`" + ` — Select output encoding.
  - ` + "`--fields <k1,k2>`" + ` — Return only selected fields to minimize context tokens.
  - ` + "`--dry-run`" + ` — Validate preconditions (including ` + "`--if-hash`" + `) without writing to disk.
  - ` + "`--quiet`" + ` — Suppress non-essential output/warnings.

## Optimistic Concurrency (` + "`--if-hash`" + `)

Never blindly overwrite a user's note! ` + "`note write`" + ` and ` + "`note delete`" + ` **refuse to run without ` + "`--if-hash <sha256-prefix>`" + ` (minimum 12 hex chars)** unless ` + "`--force`" + ` is explicitly passed.

Safe read-modify-write loop:
1. Read current note and capture ` + "`data.hash`" + `:
   ` + "```sh" + `
   neue note read notes/plan.md --json
   ` + "```" + `
2. Write updated content guarded by the hash prefix (atomic temp + fsync + rename):
   ` + "```sh" + `
   neue note write notes/plan.md --if-hash a1b2c3d4e5f6 --stdin < updated.md
   ` + "```" + `
3. If the note changed concurrently, the CLI exits with **code 4 (` + "`conflict`" + `)** and returns ` + "`error.detail.current_hash`" + ` so you can re-read and merge safely.

## Command Reference

| Command | Purpose |
|---|---|
| ` + "`vault list`" + ` / ` + "`vault info [<v>]`" + ` / ` + "`vault stats [<v>]`" + ` / ` + "`vault reindex [<v>]`" + ` | Inspect and re-scan mounted vaults |
| ` + "`note read <path> [--meta] [--body]`" + ` | Read note content, frontmatter, tags, aliases, and sha256 ` + "`hash`" + ` |
| ` + "`note write <path> --if-hash <hex>=12 [--content <t> \\| --stdin] [--force]`" + ` | Atomic guarded overwrite |
| ` + "`note create <path> [--content <t> \\| --stdin] [--overwrite]`" + ` | Atomic exclusive note creation |
| ` + "`note append <path> [--content <t> \\| --stdin] [--if-hash <hex>] [--newline]`" + ` | Atomic append with optional hash guard |
| ` + "`note move <src> <dst>`" + ` | Atomic safe move/rename preserving PageKey |
| ` + "`note delete <path> --if-hash <hex> [--force] [--permanent]`" + ` | Move to vault trash (or permanent delete) |
| ` + "`search [<query>] [--tag T]... [--any-tag T]... [--not-tag T]... [--untagged] [--exact] [--folder F] [--alias A]`" + ` | Fast full-text, tag-hierarchy, & metadata search |
| ` + "`tags [--tree] [--prefix X] [--sort count|name] [--min N]`" + ` | List or display hierarchical vault tags |
| ` + "`links out <path>`" + ` / ` + "`links back <path>`" + ` / ` + "`links unresolved`" + ` / ` + "`links graph [--depth N] [<path>]`" + ` | Inspect wikilinks, backlinks, broken links, and graph adjacency |
| ` + "`outline <path>`" + ` | Extract Markdown headings with ` + "`level, text, slug, line, endLine`" + ` |
| ` + "`context <query> [--k 8] [--depth quick\\|balanced\\|deep]`" + ` | Top-K relevant vault passages via NEON SIMD cosine search |
| ` + "`export <path> --format md\\|html\\|pdf\\|docx\\|epub\\|latex\\|typst --out <file>`" + ` | Export notes via Weavon |
| ` + "`open <note[#heading] or URL> [--float\\|--split]`" + ` / ` + "`code <path>[:line[:col]] [--float] [--wait]`" + ` / ` + "`focus`" + ` / ` + "`reveal <path>`" + ` | Control a live desktop GUI over local Unix socket |
| ` + "`cli install\\|uninstall\\|status [--prefix ~/.local/bin]`" + ` | Manage CLI symlink on PATH |

## Standard Exit Codes

| Code | Error Code | Meaning |
|---|---|---|
| ` + "`0`" + ` | — | Success |
| ` + "`1`" + ` | ` + "`internal`" + ` | Unexpected internal or I/O error |
| ` + "`2`" + ` | ` + "`usage`" + ` | Invalid arguments or missing required ` + "`--if-hash`" + ` |
| ` + "`3`" + ` | ` + "`not_found`" + ` | Note or path does not exist |
| ` + "`4`" + ` | ` + "`conflict`" + ` | ` + "`--if-hash`" + ` mismatch or destination already exists |
| ` + "`5`" + ` | ` + "`vault_missing`" + ` | No mounted vault or target vault not found |
| ` + "`6`" + ` | ` + "`ipc_unreachable`" + ` | Desktop GUI is not running / IPC socket unreachable |
`

func cmdAgentGuide() *cmdResult {
	return &cmdResult{
		Cmd: "agent-guide",
		Data: map[string]any{
			"version":  1,
			"markdown": agentGuideMarkdown,
		},
		Human:    agentGuideMarkdown,
		RawHuman: true,
	}
}
