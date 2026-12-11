// Package cli implements the 100% headless, AI-facing command-line interface
// for neue. It performs zero GUI/MyGo window initialization and opens
// vault storage, native Rust vaultcore search/SIMD, vaultcontext, weavonexport,
// and local Unix-socket GUI IPC directly.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/vault"
)

// Version is reported by `version` / `--version`. Entry points (such as
// cmd/neue/main.go) may set this to the packaged app version before calling
// Run.
var Version = "dev"

// explicitCommands is the exact set of top-level commands owned by the CLI.
// Bare file/folder paths and macOS LaunchServices -psn_* flags are intentionally
// excluded so the GUI launches normally when invoked with them.
var explicitCommands = map[string]bool{
	"help":        true,
	"--help":      true,
	"-h":          true,
	"version":     true,
	"--version":   true,
	"vault":       true,
	"note":        true,
	"search":      true,
	"tags":        true,
	"links":       true,
	"outline":     true,
	"context":     true,
	"export":      true,
	"open":        true,
	"code":        true,
	"focus":       true,
	"reveal":      true,
	"cli":         true,
	"agent-guide": true,
}

// globalValueFlags are global flags that consume the next argument as a value.
var globalValueFlags = map[string]bool{
	"--vault":    true,
	"--data-dir": true,
	"--fields":   true,
}

// globalBoolFlags are boolean global flags.
var globalBoolFlags = map[string]bool{
	"--json":    true,
	"--human":   true,
	"--ndjson":  true,
	"--dry-run": true,
	"--quiet":   true,
	"-q":        true,
}

// subcommandValueFlags are subcommand flags that consume the following argument
// as a value, so global flag extraction never confuses a flag value (e.g.
// `--content "--json"`) with a global flag.
var subcommandValueFlags = map[string]bool{
	"--if-hash":    true,
	"--content":    true,
	"--tag":        true,
	"--any-tag":    true,
	"--not-tag":    true,
	"--sort":       true,
	"--min":        true,
	"--folder":     true,
	"--alias":      true,
	"--limit":      true,
	"--offset":     true,
	"--depth":      true,
	"--k":          true,
	"--format":     true,
	"--out":        true,
	"--prefix":     true,
	"--page-size":  true,
	"--title":      true,
	"--toc-depth":  true,
	"--math":       true,
	"--center":     true,
}

// IsCLICommand reports whether args (typically os.Args[1:]) should be handled
// by the headless CLI rather than launching the desktop GUI.
//
// It returns true ONLY when args invokes one of the explicit CLI commands
// (optionally preceded by recognized global CLI flags). Bare .md/folder paths,
// empty args, and macOS -psn_* flags always return false.
func IsCLICommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	// Allow recognized global flags before an explicit CLI command, e.g.:
	//   neue --json vault list
	//   neue --vault Work note read a.md
	// Never match bare paths, -psn_*, unknown flags, or global flags alone.
	i := 0
	gui := false
	for i < len(args) {
		tok := args[i]
		if tok == "gui" && !gui {
			gui = true
			i++
			continue
		}
		if explicitCommands[tok] {
			return !gui || tok == "open"
		}
		if globalBoolFlags[tok] {
			i++
			continue
		}
		if globalValueFlags[tok] {
			i += 2
			continue
		}
		if eq := strings.IndexByte(tok, '='); eq > 0 && globalValueFlags[tok[:eq]] {
			i++
			continue
		}
		return false
	}
	return false
}

// GlobalOpts holds parsed global CLI options accepted before or after the
// subcommand.
type GlobalOpts struct {
	Vault   string
	DataDir string
	Format  OutputFormat
	Fields  []string
	DryRun  bool
	Quiet   bool
}

// DataDir resolves the application metadata directory without initializing MyGo:
// override -> NEUE_HOME -> OBJECT_NA_HOME -> INCIPIT_HOME -> filepath.Join(os.UserConfigDir(), storage.FolderName(runtime.GOOS)).
func DataDir(override string) (string, error) {
	if d := strings.TrimSpace(override); d != "" {
		return filepath.Abs(d)
	}
	if home := strings.TrimSpace(os.Getenv(storage.HomeVariable)); home != "" {
		return filepath.Abs(home)
	}
	if home := strings.TrimSpace(os.Getenv(storage.LegacyObjectNAHomeVariable)); home != "" {
		return filepath.Abs(home)
	}
	if home := strings.TrimSpace(os.Getenv(storage.LegacyHomeVariable)); home != "" {
		return filepath.Abs(home)
	}
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(cfgDir, storage.FolderName(runtime.GOOS)), nil
}

// Run executes the headless CLI with standard OS I/O streams and returns the
// process exit code.
func Run(args []string) int {
	return RunWithIO(args, os.Stdin, os.Stdout, os.Stderr)
}

// RunWithIO executes the headless CLI using the provided stdin/stdout/stderr
// streams (ideal for unit tests and embedding) and returns the exit code.
func RunWithIO(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

	opts, rest, parseErr := extractGlobalFlags(args)
	if parseErr != nil {
		return emitError(stdout, stderr, opts, "cli", parseErr)
	}
	if len(rest) == 0 {
		res := cmdHelp(nil)
		if err := emitSuccess(stdout, opts, res); err != nil {
			return emitError(stdout, stderr, opts, "help", err)
		}
		return ExitOK
	}

	// Only this explicit pair is an alias. A directory named "gui" alone
	// remains a normal desktop launch argument.
	if len(rest) >= 2 && rest[0] == "gui" && rest[1] == "open" {
		rest = rest[1:]
	}
	cmd := rest[0]
	subArgs := rest[1:]

	// Handle help flags anywhere at top level (`help`, `--help`, `-h`).
	if cmd == "help" || cmd == "--help" || cmd == "-h" {
		res := cmdHelp(subArgs)
		if err := emitSuccess(stdout, opts, res); err != nil {
			return emitError(stdout, stderr, opts, "help", err)
		}
		return ExitOK
	}
	if cmd == "version" || cmd == "--version" {
		res := cmdVersion()
		if err := emitSuccess(stdout, opts, res); err != nil {
			return emitError(stdout, stderr, opts, "version", err)
		}
		return ExitOK
	}
	if cmd == "agent-guide" {
		res := cmdAgentGuide()
		if err := emitSuccess(stdout, opts, res); err != nil {
			return emitError(stdout, stderr, opts, "agent-guide", err)
		}
		return ExitOK
	}

	// Support `<cmd> --help` / `<cmd> -h` cleanly.
	if len(subArgs) > 0 && (subArgs[0] == "--help" || subArgs[0] == "-h") {
		res := cmdHelp([]string{cmd})
		if err := emitSuccess(stdout, opts, res); err != nil {
			return emitError(stdout, stderr, opts, "help", err)
		}
		return ExitOK
	}

	sess := &session{
		ctx:    context.Background(),
		opts:   opts,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}
	defer sess.Close()

	var (
		res     *cmdResult
		err     error
		cmdName = cmd
	)

	switch cmd {
	case "vault":
		cmdName, res, err = sess.runVault(subArgs)
	case "note":
		cmdName, res, err = sess.runNote(subArgs)
	case "search":
		cmdName = "search"
		res, err = sess.runSearch(subArgs)
	case "tags":
		cmdName = "tags"
		res, err = sess.runTags(subArgs)
	case "links":
		cmdName, res, err = sess.runLinks(subArgs)
	case "outline":
		cmdName = "outline"
		res, err = sess.runOutline(subArgs)
	case "context":
		cmdName = "context"
		res, err = sess.runContext(subArgs)
	case "export":
		cmdName = "export"
		res, err = sess.runExport(subArgs)
	case "open":
		cmdName = "open"
		res, err = sess.runOpen(subArgs)
	case "code":
		cmdName = "code"
		res, err = sess.runCode(subArgs)
	case "focus":
		cmdName = "focus"
		res, err = sess.runFocus(subArgs)
	case "reveal":
		cmdName = "reveal"
		res, err = sess.runReveal(subArgs)
	case "cli":
		cmdName, res, err = sess.runCLIInstall(subArgs)
	default:
		err = errUsage("unknown command %q (run 'help' for usage)", cmd)
	}

	if err != nil {
		return emitError(stdout, stderr, opts, cmdName, err)
	}
	if res == nil {
		res = &cmdResult{Cmd: cmdName}
	}
	if res.Cmd == "" {
		res.Cmd = cmdName
	}
	if err := emitSuccess(stdout, opts, res); err != nil {
		return emitError(stdout, stderr, opts, cmdName, err)
	}
	return ExitOK
}

// extractGlobalFlags strips recognized global flags from anywhere in args
// (stopping at `--` and respecting value arguments of subcommand flags).
func extractGlobalFlags(args []string) (GlobalOpts, []string, *CLIError) {
	var opts GlobalOpts
	rest := make([]string, 0, len(args))
	formatSet := false

	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			rest = append(rest, args[i:]...)
			break
		}

		// Preserve subcommand flags and their value arguments verbatim.
		if subcommandValueFlags[tok] {
			rest = append(rest, tok)
			if i+1 < len(args) {
				i++
				rest = append(rest, args[i])
			}
			continue
		}

		if globalValueFlags[tok] && (i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" || strings.HasPrefix(args[i+1], "-")) {
			return opts, nil, errUsage("flag %s requires a value (use %s=value for a value starting with '-')", tok, tok)
		}
		switch tok {
		case "--json":
			if formatSet && opts.Format != FormatJSON {
				return opts, nil, errUsage("cannot combine --json with --human or --ndjson")
			}
			opts.Format = FormatJSON
			formatSet = true
		case "--human":
			if formatSet && opts.Format != FormatHuman {
				return opts, nil, errUsage("cannot combine --human with --json or --ndjson")
			}
			opts.Format = FormatHuman
			formatSet = true
		case "--ndjson":
			if formatSet && opts.Format != FormatNDJSON {
				return opts, nil, errUsage("cannot combine --ndjson with --json or --human")
			}
			opts.Format = FormatNDJSON
			formatSet = true
		case "--dry-run":
			opts.DryRun = true
		case "--quiet", "-q":
			opts.Quiet = true
		case "--vault":
			i++
			opts.Vault = args[i]
		case "--data-dir":
			i++
			opts.DataDir = args[i]
		case "--fields":
			i++
			opts.Fields = append(opts.Fields, parseFieldsList(args[i])...)
		default:
			if val, ok := strings.CutPrefix(tok, "--vault="); ok {
				opts.Vault = val
			} else if val, ok := strings.CutPrefix(tok, "--data-dir="); ok {
				opts.DataDir = val
			} else if val, ok := strings.CutPrefix(tok, "--fields="); ok {
				opts.Fields = append(opts.Fields, parseFieldsList(val)...)
			} else {
				rest = append(rest, tok)
			}
		}
	}
	return opts, rest, nil
}

func parseFieldsList(raw string) []string {
	var out []string
	for part := range strings.SplitSeq(raw, ",") {
		f := strings.TrimSpace(part)
		if f != "" && !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

// session lazily initializes headless vault services and closes native handles
// cleanly on exit. Read-only commands use mountedVaults() and ensureIndex()
// without opening a writable vault.Manager, ensuring vaults.json and drafts/
// are never created or rewritten on read-only CLI runs.
type session struct {
	ctx    context.Context
	opts   GlobalOpts
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer

	dataDir       string
	roVaultsLoaded bool
	roVaults      []vault.Vault
	mgr           *vault.Manager
	idx           *vault.VaultIndex
	fastBackend   *vault.NativeFastBackend
	indexed       map[string]bool
}

func (s *session) Close() {
	if s.fastBackend != nil {
		_ = s.fastBackend.Close()
		s.fastBackend = nil
	}
}

func (s *session) ensureDataDir() (string, error) {
	if s.dataDir != "" {
		return s.dataDir, nil
	}
	dir, err := DataDir(s.opts.DataDir)
	if err != nil {
		return "", errInternal("resolve data directory: %v", err)
	}
	s.dataDir = dir
	return dir, nil
}

// loadMountedVaultsReadOnly reads the mounted vaults list from dataDir/vaults.json
// without creating dataDir, drafts/, or rewriting vaults.json.
func loadMountedVaultsReadOnly(dataDir string) ([]vault.Vault, error) {
	statePath := filepath.Join(dataDir, "vaults.json")
	data, err := os.ReadFile(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s: %w", statePath, err)
	}
	var st struct {
		Vaults []vault.Vault `json:"vaults,omitempty"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return nil, fmt.Errorf("parse %s: %w", statePath, err)
	}
	// Match vault.Manager.Vaults() ordering: pinned vaults first, then unpinned.
	out := make([]vault.Vault, 0, len(st.Vaults))
	for _, v := range st.Vaults {
		if v.Pinned {
			out = append(out, v)
		}
	}
	for _, v := range st.Vaults {
		if !v.Pinned {
			out = append(out, v)
		}
	}
	return out, nil
}

func (s *session) mountedVaults() ([]vault.Vault, error) {
	if s.mgr != nil {
		return s.mgr.Vaults(), nil
	}
	if s.roVaultsLoaded {
		return slices.Clone(s.roVaults), nil
	}
	dir, err := s.ensureDataDir()
	if err != nil {
		return nil, err
	}
	vs, err := loadMountedVaultsReadOnly(dir)
	if err != nil {
		return nil, errInternal("read vault registry: %v", err)
	}
	s.roVaults = vs
	s.roVaultsLoaded = true
	return slices.Clone(vs), nil
}

func vaultForPathIn(vaults []vault.Vault, absPath string) (vault.Vault, bool) {
	cleanAbs := filepath.Clean(absPath)
	var best vault.Vault
	found := false
	for _, v := range vaults {
		if _, ok := relInsideDir(v.Root, cleanAbs); ok {
			if !found || len(v.Root) > len(best.Root) {
				best = v
				found = true
			}
		}
	}
	return best, found
}

// ensureIndex lazily constructs a read-only VaultIndex + NativeFastBackend with
// nil Manager so IndexVault / IndexFile NEVER call EnsureNoteKeys or rewrite
// vaults.json.
func (s *session) ensureIndex() (*vault.VaultIndex, error) {
	if s.idx != nil {
		return s.idx, nil
	}
	idx := vault.NewIndex(nil)
	fast := vault.NewNativeFastBackend(nil)
	idx.SetFastBackend(fast)

	s.idx = idx
	s.fastBackend = fast
	s.indexed = map[string]bool{}
	return idx, nil
}

// ensureWritableManager opens a full writable vault.Manager for mutating
// commands that persist PageKeys or manage trash (note move, note delete).
func (s *session) ensureWritableManager() (*vault.Manager, *vault.VaultIndex, error) {
	idx, err := s.ensureIndex()
	if err != nil {
		return nil, nil, err
	}
	if s.mgr != nil {
		return s.mgr, idx, nil
	}
	dir, err := s.ensureDataDir()
	if err != nil {
		return nil, nil, err
	}
	mgr, err := vault.NewManager(dir)
	if err != nil {
		return nil, nil, errInternal("open vault manager: %v", err)
	}
	mgr.AttachIndex(idx)
	s.mgr = mgr
	return mgr, idx, nil
}

// resolveVaultSpec resolves a vault selector (either explicit name/path or
// --vault global option) into a canonical vault root directory.
func (s *session) resolveVaultSpec(spec string) (vault.Vault, error) {
	mounted, err := s.mountedVaults()
	if err != nil {
		return vault.Vault{}, err
	}
	if spec == "" {
		spec = s.opts.Vault
	}
	spec = strings.TrimSpace(spec)

	if spec == "" {
		if len(mounted) == 0 {
			return vault.Vault{}, errVaultMissing("no mounted vaults found; mount a vault or pass --vault <path>")
		}
		return mounted[0], nil
	}

	// 1. Exact path match against mounted vaults.
	if abs, absErr := filepath.Abs(spec); absErr == nil {
		cleanAbs := filepath.Clean(abs)
		if eval, evalErr := filepath.EvalSymlinks(cleanAbs); evalErr == nil {
			cleanAbs = eval
		}
		for _, v := range mounted {
			vRoot := filepath.Clean(v.Root)
			if vEval, e := filepath.EvalSymlinks(vRoot); e == nil {
				vRoot = vEval
			}
			if vRoot == cleanAbs || filepath.Clean(v.Root) == filepath.Clean(abs) {
				return v, nil
			}
		}
	}

	// 2. Name match (case-insensitive) against mounted vaults.
	for _, v := range mounted {
		if strings.EqualFold(v.Name, spec) {
			return v, nil
		}
	}

	// 3. Direct filesystem directory path (ad-hoc vault without modifying vaults.json).
	if abs, absErr := filepath.Abs(spec); absErr == nil {
		if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
			if eval, e := filepath.EvalSymlinks(abs); e == nil {
				abs = eval
			}
			return vault.Vault{
				Root: filepath.Clean(abs),
				Name: filepath.Base(abs),
			}, nil
		}
	}

	return vault.Vault{}, errVaultMissing("vault %q not found", spec)
}

// targetVaultRoots returns the vault root(s) in scope for multi-vault commands:
// if --vault is specified, returns just that vault; otherwise returns all
// mounted vaults (returning ExitVaultMissing if none exist).
func (s *session) targetVaultRoots(requireAtLeastOne bool) ([]vault.Vault, error) {
	if strings.TrimSpace(s.opts.Vault) != "" {
		v, err := s.resolveVaultSpec(s.opts.Vault)
		if err != nil {
			return nil, err
		}
		return []vault.Vault{v}, nil
	}
	mounted, err := s.mountedVaults()
	if err != nil {
		return nil, err
	}
	if len(mounted) == 0 && requireAtLeastOne {
		return nil, errVaultMissing("no mounted vaults found; mount a vault or pass --vault <path>")
	}
	return mounted, nil
}

// ensureIndexed ensures every vault root in roots has been scanned into s.idx.
func (s *session) ensureIndexed(roots []vault.Vault) error {
	idx, err := s.ensureIndex()
	if err != nil {
		return err
	}
	for _, v := range roots {
		if s.indexed[v.Root] {
			continue
		}
		if err := idx.IndexVault(v.Root); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return errVaultMissing("vault directory missing: %s", v.Root)
			}
			return errInternal("index vault %s: %v", v.Root, err)
		}
		s.indexed[v.Root] = true
	}
	return nil
}

// resolveNotePath resolves a note argument (absolute path or vault-relative
// path) into (absPath, vaultRoot, relPath). For vault-scoped paths, symlink
// containment is strictly enforced via os.OpenRoot so in-vault symlinks can
// never read or modify files outside the vault. When mustExist is true, returns
// ExitNotFound if the file cannot be located on disk.
func (s *session) resolveNotePath(raw string, mustExist bool) (string, string, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", "", "", errUsage("note path is required")
	}
	mounted, err := s.mountedVaults()
	if err != nil {
		return "", "", "", err
	}

	// Helper to derive vaultRoot + relPath for a concrete absPath.
	vaultMetaFor := func(abs string) (string, string) {
		if s.opts.Vault != "" {
			if v, vErr := s.resolveVaultSpec(s.opts.Vault); vErr == nil {
				if rel, ok := relInsideDir(v.Root, abs); ok {
					return v.Root, rel
				}
			}
		}
		if v, ok := vaultForPathIn(mounted, abs); ok {
			if rel, ok := relInsideDir(v.Root, abs); ok {
				return v.Root, rel
			}
		}
		return "", filepath.Base(abs)
	}

	// Case 1: Absolute path.
	if filepath.IsAbs(raw) {
		abs := filepath.Clean(raw)
		vRoot, rel := vaultMetaFor(abs)
		if vRoot != "" {
			if mustExist {
				info, statErr := statNoteInRoot(vRoot, rel)
				if statErr != nil {
					if errors.Is(statErr, errPathEscapesVault) {
						return "", "", "", errUsage("note path %q escapes vault root", raw)
					}
					if errors.Is(statErr, os.ErrNotExist) {
						return "", "", "", errNotFound("note not found: %s", abs)
					}
					return "", "", "", errInternal("stat %s: %v", abs, statErr)
				}
				if info.IsDir() {
					return "", "", "", errUsage("path is a directory, not a note: %s", abs)
				}
			} else {
				if cerr := checkTargetContainmentInRoot(vRoot, rel); cerr != nil {
					if errors.Is(cerr, errPathEscapesVault) {
						return "", "", "", errUsage("note path %q escapes vault root", raw)
					}
					return "", "", "", errInternal("check path %s: %v", abs, cerr)
				}
			}
			return abs, vRoot, rel, nil
		}
		if mustExist {
			info, statErr := os.Stat(abs)
			if statErr != nil {
				if errors.Is(statErr, os.ErrNotExist) {
					return "", "", "", errNotFound("note not found: %s", abs)
				}
				return "", "", "", errInternal("stat %s: %v", abs, statErr)
			}
			if info.IsDir() {
				return "", "", "", errUsage("path is a directory, not a note: %s", abs)
			}
		}
		return abs, vRoot, rel, nil
	}

	// Case 2: Relative path. Prefer explicitly selected --vault, then mounted vaults.
	var searchVaults []vault.Vault
	if strings.TrimSpace(s.opts.Vault) != "" {
		v, vErr := s.resolveVaultSpec(s.opts.Vault)
		if vErr != nil {
			return "", "", "", vErr
		}
		searchVaults = []vault.Vault{v}
	} else {
		searchVaults = mounted
	}

	if mustExist {
		candidates := []string{raw}
		if ext := strings.ToLower(filepath.Ext(raw)); ext == "" {
			candidates = append(candidates, raw+".md")
		}
		for _, v := range searchVaults {
			for _, cand := range candidates {
				joined, ok := safeJoinUnder(v.Root, cand)
				if !ok {
					return "", "", "", errUsage("note path %q escapes vault root", raw)
				}
				rel, okRel := relInsideDir(v.Root, joined)
				if !okRel {
					return "", "", "", errUsage("note path %q escapes vault root", raw)
				}
				info, statErr := statNoteInRoot(v.Root, rel)
				if statErr == nil && !info.IsDir() {
					return joined, v.Root, rel, nil
				}
				if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
					if errors.Is(statErr, errPathEscapesVault) {
						return "", "", "", errUsage("note path %q escapes vault root", raw)
					}
					return "", "", "", errInternal("stat %s: %v", joined, statErr)
				}
			}
		}
		// Fallback to CWD-relative path only when no explicit --vault was given.
		if strings.TrimSpace(s.opts.Vault) == "" {
			if abs, absErr := filepath.Abs(raw); absErr == nil {
				vRoot, rel := vaultMetaFor(abs)
				if vRoot != "" {
					info, statErr := statNoteInRoot(vRoot, rel)
					if statErr == nil && !info.IsDir() {
						return abs, vRoot, rel, nil
					}
					if statErr != nil && errors.Is(statErr, errPathEscapesVault) {
						return "", "", "", errUsage("note path %q escapes vault root", raw)
					}
				} else if info, statErr := os.Stat(abs); statErr == nil && !info.IsDir() {
					return abs, "", rel, nil
				}
			}
		}
		return "", "", "", errNotFound("note not found: %s", raw)
	}

	// Creating/targeting a new relative path.
	targetName := raw
	if filepath.Ext(targetName) == "" {
		targetName += ".md"
	}
	if len(searchVaults) > 0 {
		v := searchVaults[0]
		joined, ok := safeJoinUnder(v.Root, targetName)
		if !ok {
			return "", "", "", errUsage("note path %q escapes vault root", raw)
		}
		rel, okRel := relInsideDir(v.Root, joined)
		if !okRel {
			return "", "", "", errUsage("note path %q escapes vault root", raw)
		}
		if cerr := checkTargetContainmentInRoot(v.Root, rel); cerr != nil {
			if errors.Is(cerr, errPathEscapesVault) {
				return "", "", "", errUsage("note path %q escapes vault root", raw)
			}
			return "", "", "", errInternal("check path %s: %v", joined, cerr)
		}
		return joined, v.Root, rel, nil
	}
	abs, absErr := filepath.Abs(targetName)
	if absErr != nil {
		return "", "", "", errInternal("resolve path %q: %v", raw, absErr)
	}
	vRoot, rel := vaultMetaFor(abs)
	if vRoot != "" {
		if cerr := checkTargetContainmentInRoot(vRoot, rel); cerr != nil {
			if errors.Is(cerr, errPathEscapesVault) {
				return "", "", "", errUsage("note path %q escapes vault root", raw)
			}
			return "", "", "", errInternal("check path %s: %v", abs, cerr)
		}
	}
	return abs, vRoot, rel, nil
}

func safeJoinUnder(root, rel string) (string, bool) {
	cleanRoot := filepath.Clean(root)
	joined := filepath.Clean(filepath.Join(cleanRoot, filepath.FromSlash(rel)))
	r, err := filepath.Rel(cleanRoot, joined)
	if err != nil {
		return "", false
	}
	if r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "", false
	}
	return joined, true
}

func relInsideDir(root, abs string) (string, bool) {
	cleanRoot := filepath.Clean(root)
	cleanAbs := filepath.Clean(abs)
	if r, err := filepath.Rel(cleanRoot, cleanAbs); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return filepath.ToSlash(r), true
	}
	// Try canonical symlink resolution if prefixes differ (e.g. /var vs /private/var on macOS).
	evalRoot, err1 := filepath.EvalSymlinks(cleanRoot)
	evalAbs, err2 := filepath.EvalSymlinks(cleanAbs)
	if err1 == nil && err2 == nil {
		if r, err := filepath.Rel(evalRoot, evalAbs); err == nil && r != ".." && !strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(r), true
		}
	}
	return "", false
}
