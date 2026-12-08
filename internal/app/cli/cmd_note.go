package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/caelyreth/incipit/internal/app/markdown"
	"github.com/caelyreth/incipit/internal/editor/profile"
)

type noteReadData struct {
	Path        string            `json:"path"`
	RelPath     string            `json:"relPath"`
	Vault       string            `json:"vault"`
	Hash        string            `json:"hash"`
	Size        int64             `json:"size"`
	ModTime     string            `json:"modTime"`
	Frontmatter map[string]string `json:"frontmatter"`
	Title       string            `json:"title"`
	Tags        []string          `json:"tags"`
	Aliases     []string          `json:"aliases"`
	Body        *string           `json:"body,omitempty"`
}

func (s *session) runNote(args []string) (string, *cmdResult, error) {
	if len(args) == 0 {
		return "note", nil, errUsage("note requires a subcommand: read | write | create | append | move | delete")
	}
	sub := args[0]
	rest := args[1:]

	switch sub {
	case "read":
		res, err := s.noteRead(rest)
		return "note.read", res, err
	case "write":
		res, err := s.noteWrite(rest)
		return "note.write", res, err
	case "create":
		res, err := s.noteCreate(rest)
		return "note.create", res, err
	case "append":
		res, err := s.noteAppend(rest)
		return "note.append", res, err
	case "move":
		res, err := s.noteMove(rest)
		return "note.move", res, err
	case "delete":
		res, err := s.noteDelete(rest)
		return "note.delete", res, err
	default:
		return "note." + sub, nil, errUsage("unknown note subcommand %q (expected: read | write | create | append | move | delete)", sub)
	}
}

func (s *session) noteRead(args []string) (*cmdResult, error) {
	var (
		pathArg  string
		metaOnly bool
		bodyOnly bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch tok {
		case "--meta":
			metaOnly = true
		case "--body":
			bodyOnly = true
		default:
			if strings.HasPrefix(tok, "-") {
				return nil, errUsage("unknown flag for note read: %s", tok)
			}
			if pathArg != "" {
				return nil, errUsage("note read accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}
	if pathArg == "" {
		return nil, errUsage("note read requires <path>")
	}
	if metaOnly && bodyOnly {
		return nil, errUsage("cannot combine --meta and --body")
	}

	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, true)
	if err != nil {
		return nil, err
	}
	raw, info, err := readNoteFile(vaultRoot, absPath, relPath)
	if err != nil {
		return nil, classifyNoteFSErr("read", absPath, err)
	}

	parsed := parseNoteContent(absPath, raw)
	hash := sha256Hex(raw)
	body := parsed.Body

	data := noteReadData{
		Path:        absPath,
		RelPath:     relPath,
		Vault:       vaultRoot,
		Hash:        hash,
		Size:        info.Size(),
		ModTime:     info.ModTime().UTC().Format(time.RFC3339),
		Frontmatter: parsed.Frontmatter,
		Title:       parsed.Title,
		Tags:        parsed.Tags,
		Aliases:     parsed.Aliases,
	}
	if !metaOnly {
		data.Body = &body
	}

	var human string
	switch {
	case bodyOnly:
		human = body
	case metaOnly:
		human = fmt.Sprintf("Path:  %s\nTitle: %s\nHash:  %s\nSize:  %d bytes\nTags:  %s\n",
			data.Path, data.Title, data.Hash, data.Size, strings.Join(data.Tags, ", "))
	default:
		var b strings.Builder
		fmt.Fprintf(&b, "# %s\n", data.Title)
		fmt.Fprintf(&b, "Path: %s | Hash: %s | Size: %d bytes\n\n", data.Path, data.Hash[:12], data.Size)
		b.WriteString(body)
		human = b.String()
	}

	return &cmdResult{
		Cmd:      "note.read",
		Data:     data,
		Human:    human,
		RawHuman: bodyOnly,
	}, nil
}

func (s *session) noteWrite(args []string) (*cmdResult, error) {
	var (
		pathArg    string
		ifHash     string
		content    string
		hasContent bool
		fromStdin  bool
		force      bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--if-hash":
			if i+1 >= len(args) {
				return nil, errUsage("--if-hash requires a sha256 hex prefix (min 12 chars)")
			}
			i++
			ifHash = args[i]
		case strings.HasPrefix(tok, "--if-hash="):
			ifHash = strings.TrimPrefix(tok, "--if-hash=")
		case tok == "--content":
			if i+1 >= len(args) {
				return nil, errUsage("--content requires a text value")
			}
			i++
			content = args[i]
			hasContent = true
		case strings.HasPrefix(tok, "--content="):
			content = strings.TrimPrefix(tok, "--content=")
			hasContent = true
		case tok == "--stdin":
			fromStdin = true
		case tok == "--force":
			force = true
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for note write: %s", tok)
		default:
			if pathArg != "" {
				return nil, errUsage("note write accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}

	if pathArg == "" {
		return nil, errUsage("note write requires <path>")
	}
	if ifHash == "" && !force {
		return nil, errUsage("note write refuses to overwrite without --if-hash <sha256-prefix> (or pass --force)")
	}
	if hasContent && fromStdin {
		return nil, errUsage("cannot combine --content and --stdin")
	}
	if !hasContent && !fromStdin {
		return nil, errUsage("note write requires either --content <text> or --stdin")
	}

	var normPrefix string
	if ifHash != "" {
		var cerr *CLIError
		normPrefix, cerr = validateHashPrefix(ifHash)
		if cerr != nil {
			return nil, cerr
		}
	}

	var dataBytes []byte
	if fromStdin {
		b, err := io.ReadAll(s.stdin)
		if err != nil {
			return nil, errInternal("read stdin: %v", err)
		}
		dataBytes = b
	} else {
		dataBytes = []byte(content)
	}

	mustExist := ifHash != ""
	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, mustExist)
	if err != nil {
		return nil, err
	}

	if !s.opts.DryRun {
		dataDir, derr := s.ensureDataDir()
		if derr != nil {
			return nil, derr
		}
		unlock, lerr := lockNotePath(dataDir, absPath)
		if lerr != nil {
			return nil, errInternal("lock %s: %v", absPath, lerr)
		}
		defer unlock()
	}

	var prevHash string
	var existingPerm os.FileMode
	curRaw, info, rerr := readNoteFile(vaultRoot, absPath, relPath)
	if rerr == nil {
		if info.IsDir() {
			return nil, errUsage("path is a directory, not a note: %s", absPath)
		}
		existingPerm = info.Mode().Perm()
		prevHash = sha256Hex(curRaw)
		if normPrefix != "" && !strings.HasPrefix(prevHash, normPrefix) {
			return nil, errConflict(
				fmt.Sprintf("hash conflict writing %s: current hash does not match --if-hash %s", relPath, normPrefix),
				map[string]any{
					"path":            absPath,
					"current_hash":    prevHash,
					"expected_prefix": normPrefix,
				},
			)
		}
	} else if errors.Is(rerr, errPathEscapesVault) {
		return nil, errUsage("note path %q escapes vault root", pathArg)
	} else if errors.Is(rerr, os.ErrNotExist) {
		if normPrefix != "" {
			return nil, errNotFound("note not found: %s", absPath)
		}
	} else {
		return nil, errInternal("read current note %s: %v", absPath, rerr)
	}

	newHash := sha256Hex(dataBytes)
	if !s.opts.DryRun {
		if err := atomicWriteNoteFile(vaultRoot, absPath, relPath, dataBytes, existingPerm); err != nil {
			return nil, classifyNoteFSErr("write", absPath, err)
		}
	}

	data := map[string]any{
		"path":    absPath,
		"relPath": relPath,
		"hash":    newHash,
		"bytes":   len(dataBytes),
	}
	if prevHash != "" {
		data["previousHash"] = prevHash
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}

	prefix := ""
	if s.opts.DryRun {
		prefix = "[dry-run] "
	}
	return &cmdResult{
		Cmd:   "note.write",
		Data:  data,
		Human: fmt.Sprintf("%sWrote %s (%d bytes, sha256:%s)\n", prefix, absPath, len(dataBytes), newHash[:12]),
	}, nil
}

func (s *session) noteCreate(args []string) (*cmdResult, error) {
	var (
		pathArg    string
		content    string
		hasContent bool
		fromStdin  bool
		overwrite  bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--content":
			if i+1 >= len(args) {
				return nil, errUsage("--content requires a text value")
			}
			i++
			content = args[i]
			hasContent = true
		case strings.HasPrefix(tok, "--content="):
			content = strings.TrimPrefix(tok, "--content=")
			hasContent = true
		case tok == "--stdin":
			fromStdin = true
		case tok == "--overwrite":
			overwrite = true
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for note create: %s", tok)
		default:
			if pathArg != "" {
				return nil, errUsage("note create accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}
	if pathArg == "" {
		return nil, errUsage("note create requires <path>")
	}
	if hasContent && fromStdin {
		return nil, errUsage("cannot combine --content and --stdin")
	}

	var dataBytes []byte
	if fromStdin {
		b, err := io.ReadAll(s.stdin)
		if err != nil {
			return nil, errInternal("read stdin: %v", err)
		}
		dataBytes = b
	} else {
		dataBytes = []byte(content)
	}

	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, false)
	if err != nil {
		return nil, err
	}

	if !s.opts.DryRun {
		dataDir, derr := s.ensureDataDir()
		if derr != nil {
			return nil, derr
		}
		unlock, lerr := lockNotePath(dataDir, absPath)
		if lerr != nil {
			return nil, errInternal("lock %s: %v", absPath, lerr)
		}
		defer unlock()
	}

	if !overwrite {
		var (
			info    os.FileInfo
			statErr error
		)
		if vaultRoot != "" && relPath != "" {
			info, statErr = lstatNoteInRoot(vaultRoot, relPath)
		} else {
			info, statErr = os.Lstat(absPath)
		}
		if statErr == nil {
			detail := map[string]any{"path": absPath}
			if !info.IsDir() {
				if raw, _, rerr := readNoteFile(vaultRoot, absPath, relPath); rerr == nil {
					detail["current_hash"] = sha256Hex(raw)
				}
			}
			return nil, errConflict(fmt.Sprintf("note already exists: %s (pass --overwrite to replace)", absPath), detail)
		} else if errors.Is(statErr, errPathEscapesVault) {
			return nil, errUsage("note path %q escapes vault root", pathArg)
		}
	}

	newHash := sha256Hex(dataBytes)
	if !s.opts.DryRun {
		if overwrite {
			if err := atomicWriteNoteFile(vaultRoot, absPath, relPath, dataBytes, 0); err != nil {
				return nil, classifyNoteFSErr("create", absPath, err)
			}
		} else {
			if err := createNoteExclusive(vaultRoot, absPath, relPath, dataBytes, 0); err != nil {
				if errors.Is(err, os.ErrExist) {
					return nil, errConflict(fmt.Sprintf("note already exists: %s", absPath), map[string]any{"path": absPath})
				}
				return nil, classifyNoteFSErr("create", absPath, err)
			}
		}
	}

	data := map[string]any{
		"path":    absPath,
		"relPath": relPath,
		"hash":    newHash,
		"bytes":   len(dataBytes),
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}
	prefix := ""
	if s.opts.DryRun {
		prefix = "[dry-run] "
	}
	return &cmdResult{
		Cmd:   "note.create",
		Data:  data,
		Human: fmt.Sprintf("%sCreated %s (%d bytes, sha256:%s)\n", prefix, absPath, len(dataBytes), newHash[:12]),
	}, nil
}

func (s *session) noteAppend(args []string) (*cmdResult, error) {
	var (
		pathArg    string
		content    string
		hasContent bool
		fromStdin  bool
		ifHash     string
		addNewline bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--content":
			if i+1 >= len(args) {
				return nil, errUsage("--content requires a text value")
			}
			i++
			content = args[i]
			hasContent = true
		case strings.HasPrefix(tok, "--content="):
			content = strings.TrimPrefix(tok, "--content=")
			hasContent = true
		case tok == "--stdin":
			fromStdin = true
		case tok == "--if-hash":
			if i+1 >= len(args) {
				return nil, errUsage("--if-hash requires a sha256 hex prefix (min 12 chars)")
			}
			i++
			ifHash = args[i]
		case strings.HasPrefix(tok, "--if-hash="):
			ifHash = strings.TrimPrefix(tok, "--if-hash=")
		case tok == "--newline":
			addNewline = true
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for note append: %s", tok)
		default:
			if pathArg != "" {
				return nil, errUsage("note append accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}
	if pathArg == "" {
		return nil, errUsage("note append requires <path>")
	}
	if hasContent && fromStdin {
		return nil, errUsage("cannot combine --content and --stdin")
	}
	if !hasContent && !fromStdin {
		return nil, errUsage("note append requires either --content <text> or --stdin")
	}

	var normPrefix string
	if ifHash != "" {
		var cerr *CLIError
		normPrefix, cerr = validateHashPrefix(ifHash)
		if cerr != nil {
			return nil, cerr
		}
	}

	var appendBytes []byte
	if fromStdin {
		b, err := io.ReadAll(s.stdin)
		if err != nil {
			return nil, errInternal("read stdin: %v", err)
		}
		appendBytes = b
	} else {
		appendBytes = []byte(content)
	}

	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, true)
	if err != nil {
		return nil, err
	}

	if !s.opts.DryRun {
		dataDir, derr := s.ensureDataDir()
		if derr != nil {
			return nil, derr
		}
		unlock, lerr := lockNotePath(dataDir, absPath)
		if lerr != nil {
			return nil, errInternal("lock %s: %v", absPath, lerr)
		}
		defer unlock()
	}

	curRaw, info, err := readNoteFile(vaultRoot, absPath, relPath)
	if err != nil {
		return nil, classifyNoteFSErr("read", absPath, err)
	}
	prevHash := sha256Hex(curRaw)
	if normPrefix != "" && !strings.HasPrefix(prevHash, normPrefix) {
		return nil, errConflict(
			fmt.Sprintf("hash conflict appending to %s: current hash does not match --if-hash %s", relPath, normPrefix),
			map[string]any{
				"path":            absPath,
				"current_hash":    prevHash,
				"expected_prefix": normPrefix,
			},
		)
	}

	combined := make([]byte, 0, len(curRaw)+len(appendBytes)+1)
	combined = append(combined, curRaw...)
	if addNewline && len(curRaw) > 0 && curRaw[len(curRaw)-1] != '\n' {
		combined = append(combined, '\n')
	}
	combined = append(combined, appendBytes...)

	newHash := sha256Hex(combined)
	if !s.opts.DryRun {
		if err := atomicWriteNoteFile(vaultRoot, absPath, relPath, combined, info.Mode().Perm()); err != nil {
			return nil, classifyNoteFSErr("append", absPath, err)
		}
	}

	data := map[string]any{
		"path":          absPath,
		"relPath":       relPath,
		"hash":          newHash,
		"previousHash":  prevHash,
		"bytes":         len(combined),
		"appendedBytes": len(appendBytes),
	}
	if s.opts.DryRun {
		data["dryRun"] = true
	}
	prefix := ""
	if s.opts.DryRun {
		prefix = "[dry-run] "
	}
	return &cmdResult{
		Cmd:   "note.append",
		Data:  data,
		Human: fmt.Sprintf("%sAppended %d bytes to %s (total %d bytes, sha256:%s)\n", prefix, len(appendBytes), absPath, len(combined), newHash[:12]),
	}, nil
}

func (s *session) noteMove(args []string) (*cmdResult, error) {
	var pos []string
	for _, tok := range args {
		if strings.HasPrefix(tok, "-") {
			return nil, errUsage("unknown flag for note move: %s", tok)
		}
		pos = append(pos, tok)
	}
	if len(pos) != 2 {
		return nil, errUsage("note move requires <src> <dst>")
	}
	srcArg, dstArg := pos[0], pos[1]

	srcAbs, srcVault, srcRel, err := s.resolveNotePath(srcArg, true)
	if err != nil {
		return nil, err
	}
	mounted, err := s.mountedVaults()
	if err != nil {
		return nil, err
	}

	// Determine whether dstArg refers to a directory or a full file path.
	dstEndsSlash := strings.HasSuffix(dstArg, "/") || strings.HasSuffix(dstArg, string(filepath.Separator))
	var (
		dstAbs   string
		dstVault string
	)
	isDirTarget := false

	if filepath.IsAbs(dstArg) {
		dstAbs = filepath.Clean(dstArg)
		if v, ok := vaultForPathIn(mounted, dstAbs); ok {
			dstVault = v.Root
		} else if srcVault != "" {
			if _, ok := relInsideDir(srcVault, dstAbs); ok {
				dstVault = srcVault
			}
		}
		if dstVault != "" {
			if dRel, ok := relInsideDir(dstVault, dstAbs); ok && dRel != "." && dRel != "" {
				if info, serr := statNoteInRoot(dstVault, dRel); serr == nil && info.IsDir() {
					isDirTarget = true
				} else if serr != nil && errors.Is(serr, errPathEscapesVault) {
					return nil, errUsage("destination path %q escapes vault root", dstArg)
				} else if dstEndsSlash {
					isDirTarget = true
				}
			} else if dRel == "." || dstEndsSlash {
				isDirTarget = true
			}
		} else if info, serr := os.Stat(dstAbs); serr == nil && info.IsDir() {
			isDirTarget = true
		} else if dstEndsSlash {
			isDirTarget = true
		}
	} else {
		baseRoot := srcVault
		if strings.TrimSpace(s.opts.Vault) != "" {
			if v, verr := s.resolveVaultSpec(s.opts.Vault); verr == nil {
				baseRoot = v.Root
			}
		}
		if baseRoot == "" && len(mounted) > 0 {
			baseRoot = mounted[0].Root
		}
		if baseRoot != "" {
			joined, ok := safeJoinUnder(baseRoot, dstArg)
			if !ok {
				return nil, errUsage("destination path %q escapes vault root", dstArg)
			}
			dstAbs = joined
			dstVault = baseRoot
			if dRel, okRel := relInsideDir(dstVault, dstAbs); okRel && dRel != "." && dRel != "" {
				if info, serr := statNoteInRoot(dstVault, dRel); serr == nil && info.IsDir() {
					isDirTarget = true
				} else if serr != nil && errors.Is(serr, errPathEscapesVault) {
					return nil, errUsage("destination path %q escapes vault root", dstArg)
				} else if dstEndsSlash {
					isDirTarget = true
				}
			} else if dRel == "." || dstEndsSlash {
				isDirTarget = true
			}
		} else {
			abs, aerr := filepath.Abs(dstArg)
			if aerr != nil {
				return nil, errInternal("resolve destination %q: %v", dstArg, aerr)
			}
			dstAbs = abs
			if info, serr := os.Stat(dstAbs); serr == nil && info.IsDir() {
				isDirTarget = true
			} else if dstEndsSlash {
				isDirTarget = true
			}
		}
	}

	finalDst := dstAbs
	if isDirTarget {
		finalDst = filepath.Join(dstAbs, filepath.Base(srcAbs))
	} else if filepath.Ext(finalDst) == "" {
		ext := filepath.Ext(srcAbs)
		if ext == "" {
			ext = ".md"
		}
		finalDst += ext
	}

	var finalDstRel string
	if dstVault != "" {
		r, ok := relInsideDir(dstVault, finalDst)
		if !ok {
			return nil, errUsage("destination path %q escapes vault root", dstArg)
		}
		finalDstRel = r
		if cerr := checkTargetContainmentInRoot(dstVault, finalDstRel); cerr != nil {
			return nil, classifyNoteFSErr("check destination", dstArg, cerr)
		}
	}

	if finalDst == srcAbs {
		rel := filepath.Base(finalDst)
		if srcVault != "" {
			if r, ok := relInsideDir(srcVault, finalDst); ok {
				rel = r
			}
		}
		return &cmdResult{
			Cmd: "note.move",
			Data: map[string]any{
				"from":    srcAbs,
				"to":      finalDst,
				"relPath": rel,
				"moved":   false,
			},
			Human: fmt.Sprintf("Source and destination are identical: %s\n", srcAbs),
		}, nil
	}

	if !s.opts.DryRun {
		dataDir, derr := s.ensureDataDir()
		if derr != nil {
			return nil, derr
		}
		unlock, lerr := lockTwoNotePaths(dataDir, srcAbs, finalDst)
		if lerr != nil {
			return nil, errInternal("lock move %s -> %s: %v", srcAbs, finalDst, lerr)
		}
		defer unlock()
	}

	if !isDirTarget {
		var serr error
		if dstVault != "" && finalDstRel != "" {
			_, serr = lstatNoteInRoot(dstVault, finalDstRel)
		} else {
			_, serr = os.Lstat(finalDst)
		}
		if serr == nil {
			return nil, errConflict(fmt.Sprintf("destination already exists: %s", finalDst), map[string]any{"path": finalDst})
		} else if errors.Is(serr, errPathEscapesVault) {
			return nil, errUsage("destination path %q escapes vault root", dstArg)
		}
	}

	if s.opts.DryRun {
		rel := filepath.Base(finalDst)
		if srcVault != "" {
			if r, ok := relInsideDir(srcVault, finalDst); ok {
				rel = r
			}
		}
		return &cmdResult{
			Cmd: "note.move",
			Data: map[string]any{
				"from":    srcAbs,
				"to":      finalDst,
				"relPath": rel,
				"dryRun":  true,
			},
			Human: fmt.Sprintf("[dry-run] Move %s -> %s\n", srcAbs, finalDst),
		}, nil
	}

	mgr, idx, err := s.ensureWritableManager()
	if err != nil {
		return nil, err
	}

	var movedPath string
	if isDirTarget {
		if srcVault != "" && dstVault == srcVault && srcRel != "" && finalDstRel != "" {
			if err := moveNoteInRootAtomicNoReplace(srcVault, srcRel, finalDstRel); err != nil {
				if errors.Is(err, os.ErrExist) {
					return nil, errConflict(fmt.Sprintf("destination already exists: %s", finalDst), map[string]any{"path": finalDst})
				}
				return nil, classifyNoteFSErr("move", finalDst, err)
			}
			if _, err := mgr.MigratePageKey(srcAbs, finalDst); err != nil {
				_ = moveNoteInRootAtomicNoReplace(srcVault, finalDstRel, srcRel)
				return nil, errInternal("migrate page key: %v", err)
			}
			_ = idx.RenamePath(srcAbs, finalDst)
			movedPath = finalDst
		} else {
			p, _, merr := mgr.MoveNote(srcAbs, dstAbs)
			if merr != nil {
				return nil, errInternal("move note: %v", merr)
			}
			movedPath = p
		}
	} else if srcVault != "" && dstVault == srcVault && srcRel != "" && finalDstRel != "" {
		if err := moveNoteInRootAtomicNoReplace(srcVault, srcRel, finalDstRel); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil, errConflict(fmt.Sprintf("destination already exists: %s", finalDst), map[string]any{"path": finalDst})
			}
			return nil, classifyNoteFSErr("move", finalDst, err)
		}
		if _, err := mgr.MigratePageKey(srcAbs, finalDst); err != nil {
			_ = moveNoteInRootAtomicNoReplace(srcVault, finalDstRel, srcRel)
			return nil, errInternal("migrate page key: %v", err)
		}
		_ = idx.RenamePath(srcAbs, finalDst)
		movedPath = finalDst
	} else {
		// Cross-vault or non-vault move + rename in one safe operation.
		if err := os.MkdirAll(filepath.Dir(finalDst), 0o755); err != nil {
			return nil, errInternal("create destination directory: %v", err)
		}
		if err := moveFileAtomicNoReplace(srcAbs, finalDst); err != nil {
			if errors.Is(err, os.ErrExist) {
				return nil, errConflict(fmt.Sprintf("destination already exists: %s", finalDst), map[string]any{"path": finalDst})
			}
			return nil, errInternal("move %s -> %s: %v", srcAbs, finalDst, err)
		}
		if _, err := mgr.MigratePageKey(srcAbs, finalDst); err != nil {
			_ = moveFileAtomicNoReplace(finalDst, srcAbs)
			return nil, errInternal("migrate page key: %v", err)
		}
		_ = idx.RenamePath(srcAbs, finalDst)
		movedPath = finalDst
	}

	rel := filepath.Base(movedPath)
	if v, ok := mgr.VaultForPath(movedPath); ok {
		if r, ok := relInsideDir(v.Root, movedPath); ok {
			rel = r
		}
	} else if srcVault != "" {
		if r, ok := relInsideDir(srcVault, movedPath); ok {
			rel = r
		}
	}

	return &cmdResult{
		Cmd: "note.move",
		Data: map[string]any{
			"from":    srcAbs,
			"to":      movedPath,
			"relPath": rel,
		},
		Human: fmt.Sprintf("Moved %s -> %s\n", srcAbs, movedPath),
	}, nil
}

func moveFileAtomicNoReplace(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Link(src, dst); err == nil {
		_ = syncDir(filepath.Dir(dst))
		if rmErr := os.Remove(src); rmErr != nil {
			_ = os.Remove(dst)
			return rmErr
		}
		_ = syncDir(filepath.Dir(src))
		return nil
	} else if errors.Is(err, os.ErrExist) {
		return err
	}
	// Fallback for cross-device / filesystems without hard links.
	raw, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	info, err := os.Stat(src)
	if err != nil {
		return err
	}
	if err := createFileExclusive(dst, raw, info.Mode().Perm()); err != nil {
		return err
	}
	if rmErr := os.Remove(src); rmErr != nil {
		_ = os.Remove(dst)
		return rmErr
	}
	_ = syncDir(filepath.Dir(src))
	return nil
}

func (s *session) noteDelete(args []string) (*cmdResult, error) {
	var (
		pathArg   string
		ifHash    string
		force     bool
		permanent bool
	)
	for i := 0; i < len(args); i++ {
		tok := args[i]
		switch {
		case tok == "--if-hash":
			if i+1 >= len(args) {
				return nil, errUsage("--if-hash requires a sha256 hex prefix (min 12 chars)")
			}
			i++
			ifHash = args[i]
		case strings.HasPrefix(tok, "--if-hash="):
			ifHash = strings.TrimPrefix(tok, "--if-hash=")
		case tok == "--force":
			force = true
		case tok == "--permanent":
			permanent = true
		case strings.HasPrefix(tok, "-"):
			return nil, errUsage("unknown flag for note delete: %s", tok)
		default:
			if pathArg != "" {
				return nil, errUsage("note delete accepts exactly one <path> argument")
			}
			pathArg = tok
		}
	}
	if pathArg == "" {
		return nil, errUsage("note delete requires <path>")
	}
	if ifHash == "" && !force {
		return nil, errUsage("note delete requires --if-hash <sha256-prefix> (or pass --force)")
	}

	var normPrefix string
	if ifHash != "" {
		var cerr *CLIError
		normPrefix, cerr = validateHashPrefix(ifHash)
		if cerr != nil {
			return nil, cerr
		}
	}

	absPath, vaultRoot, relPath, err := s.resolveNotePath(pathArg, true)
	if err != nil {
		return nil, err
	}

	if !s.opts.DryRun {
		dataDir, derr := s.ensureDataDir()
		if derr != nil {
			return nil, derr
		}
		unlock, lerr := lockNotePath(dataDir, absPath)
		if lerr != nil {
			return nil, errInternal("lock %s: %v", absPath, lerr)
		}
		defer unlock()
	}

	raw, _, err := readNoteFile(vaultRoot, absPath, relPath)
	if err != nil {
		return nil, classifyNoteFSErr("read", absPath, err)
	}
	curHash := sha256Hex(raw)
	if normPrefix != "" && !strings.HasPrefix(curHash, normPrefix) {
		return nil, errConflict(
			fmt.Sprintf("hash conflict deleting %s: current hash does not match --if-hash %s", relPath, normPrefix),
			map[string]any{
				"path":            absPath,
				"current_hash":    curHash,
				"expected_prefix": normPrefix,
			},
		)
	}

	if s.opts.DryRun {
		return &cmdResult{
			Cmd: "note.delete",
			Data: map[string]any{
				"path":      absPath,
				"relPath":   relPath,
				"hash":      curHash,
				"permanent": permanent,
				"dryRun":    true,
			},
			Human: fmt.Sprintf("[dry-run] Delete %s (permanent=%v)\n", absPath, permanent),
		}, nil
	}

	var trashedPath string
	if permanent {
		if err := removeNoteFile(vaultRoot, absPath, relPath); err != nil {
			return nil, classifyNoteFSErr("delete", absPath, err)
		}
		if s.idx != nil {
			s.idx.RemoveFile(absPath)
		}
	} else {
		mgr, _, err := s.ensureWritableManager()
		if err != nil {
			return nil, err
		}
		tp, err := mgr.TrashNote(absPath)
		if err != nil {
			return nil, errInternal("trash %s: %v", absPath, err)
		}
		trashedPath = tp
	}

	data := map[string]any{
		"path":      absPath,
		"relPath":   relPath,
		"hash":      curHash,
		"permanent": permanent,
	}
	if trashedPath != "" {
		data["trashedPath"] = trashedPath
	}

	human := fmt.Sprintf("Moved %s to trash (%s)\n", absPath, trashedPath)
	if permanent {
		human = fmt.Sprintf("Permanently deleted %s\n", absPath)
	}
	return &cmdResult{
		Cmd:   "note.delete",
		Data:  data,
		Human: human,
	}, nil
}

func classifyNoteFSErr(op, target string, err error) error {
	if errors.Is(err, errPathEscapesVault) {
		return errUsage("note path %q escapes vault root", target)
	}
	if errors.Is(err, os.ErrNotExist) {
		return errNotFound("note not found: %s", target)
	}
	return errInternal("%s %s: %v", op, target, err)
}

type parsedNote struct {
	Frontmatter map[string]string
	Title       string
	Tags        []string
	Aliases     []string
	Body        string
}

func parseNoteContent(absPath string, raw []byte) parsedNote {
	text := strings.TrimPrefix(string(raw), "\uFEFF")
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	lines := strings.Split(text, "\n")

	out := parsedNote{
		Frontmatter: map[string]string{},
		Tags:        []string{},
		Aliases:     []string{},
	}

	bodyStart := 0
	var props []profile.FrontmatterProp
	if len(lines) > 0 {
		delim := strings.TrimRight(lines[0], " \t")
		if delim == "---" || delim == "+++" {
			for j := 1; j < len(lines); j++ {
				t := strings.TrimRight(lines[j], " \t")
				if t == delim || (delim == "---" && t == "...") {
					fmBlock := delim + "\n" + strings.Join(lines[1:j], "\n") + "\n" + delim + "\n"
					if parsed, err := markdown.ParseDocument([]byte(fmBlock)); err == nil && parsed.Snapshot.Root().Slot(0).Len() > 0 {
						n0 := parsed.Snapshot.Root().Slot(0).Child(0)
						if n0.Kind() == profile.KindFrontmatter {
							props = profile.FrontmatterPropsOf(n0)
						}
					}
					bodyStart = j + 1
					break
				}
			}
		}
	}

	tagSeen := map[string]bool{}
	addTag := func(tag string) {
		tag = strings.TrimPrefix(strings.TrimSpace(tag), "#")
		if tag == "" || !profile.TagNamed(tag) {
			return
		}
		k := profile.TagKey(tag)
		if !tagSeen[k] {
			tagSeen[k] = true
			out.Tags = append(out.Tags, tag)
		}
	}

	var fmTitle string
	for _, p := range props {
		if p.Key != "" {
			out.Frontmatter[p.Key] = p.Value
		}
		switch strings.ToLower(p.Key) {
		case "title":
			if t := strings.TrimSpace(p.Value); t != "" {
				fmTitle = t
			}
		case "tags", "tag":
			for _, t := range markdown.ParseFrontmatterList(p.Value) {
				addTag(t)
			}
		case "aliases", "alias":
			for _, a := range markdown.ParseFrontmatterList(p.Value) {
				a = strings.TrimSpace(a)
				if a != "" && !slices.Contains(out.Aliases, a) {
					out.Aliases = append(out.Aliases, a)
				}
			}
		}
	}

	bodyLines := lines[bodyStart:]
	out.Body = strings.Join(bodyLines, "\n")

	// Extract first H1 heading and inline #tags from body, skipping fenced code.
	var firstH1 string
	var fenceChar byte
	fenceLen := 0
	for _, line := range bodyLines {
		trimmed := strings.TrimLeft(line, " ")
		if fenceChar != 0 {
			if len(line)-len(trimmed) <= 3 &&
				strings.HasPrefix(trimmed, strings.Repeat(string(fenceChar), fenceLen)) &&
				strings.TrimSpace(strings.TrimLeft(trimmed, string(fenceChar))) == "" {
				fenceChar, fenceLen = 0, 0
			}
			continue
		}
		if len(line)-len(trimmed) <= 3 && (strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~")) {
			ch := trimmed[0]
			c := 0
			for c < len(trimmed) && trimmed[c] == ch {
				c++
			}
			fenceChar, fenceLen = ch, c
			continue
		}
		if firstH1 == "" {
			if lvl, txt, ok := parseATXHeading(line); ok && lvl == 1 {
				firstH1 = txt
			}
		}
		for _, tag := range extractInlineTags(line) {
			addTag(tag)
		}
	}

	switch {
	case fmTitle != "":
		out.Title = fmTitle
	case firstH1 != "":
		out.Title = firstH1
	default:
		base := filepath.Base(absPath)
		out.Title = strings.TrimSuffix(base, filepath.Ext(base))
	}
	return out
}

func extractInlineTags(line string) []string {
	var tags []string
	inCode := false
	for i := 0; i < len(line); i++ {
		if line[i] == '`' {
			inCode = !inCode
			continue
		}
		if inCode || line[i] != '#' {
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(line[:i])
			if unicode.IsLetter(prev) || unicode.IsDigit(prev) || prev == '_' || prev == '/' || prev == '#' {
				continue
			}
		}
		j := i + 1
		for j < len(line) {
			r, sz := utf8.DecodeRuneInString(line[j:])
			if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '/' {
				j += sz
			} else {
				break
			}
		}
		if j > i+1 {
			cand := strings.TrimRight(line[i+1:j], "/")
			if cand != "" {
				tags = append(tags, cand)
			}
			i = j - 1
		}
	}
	return tags
}
