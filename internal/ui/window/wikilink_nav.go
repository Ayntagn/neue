package window

import (
	"crypto/sha256"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type diskOpenMode uint8

const (
	openInPlace diskOpenMode = iota
	openNewTab
	openBeside
)

// wikilinkCreatedFile identifies the exact empty note file created exclusively
// by an unresolved wikilink click so rollback and 6s Undo can never delete a
// pre-existing, replaced, or edited file.
type wikilinkCreatedFile struct {
	rootDir     string
	relOS       string
	path        string
	info        os.FileInfo
	initialHash [32]byte
}

func openModeFromMods(mods ui.Modifiers) diskOpenMode {
	primary := mods&(ui.Cmd|ui.Super|ui.Ctrl) != 0
	if primary && mods&ui.Alt != 0 {
		return openBeside
	}
	if primary {
		return openNewTab
	}
	return openInPlace
}

func isSafeExternalURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return true
	default:
		return false
	}
}

// openDiskFileWithMode opens absPath onto the Desk in place, as a new tab in
// the focused leaf, or split beside the focused leaf.
func (a *AppState) openDiskFileWithMode(absPath string, mode diskOpenMode) (*sheetSession, error) {
	vb, err := a.ensureVault()
	if err != nil {
		return nil, err
	}
	norm, err := filepath.Abs(absPath)
	if err != nil {
		return nil, err
	}
	norm = filepath.Clean(norm)
	if _, inVault := vb.mgr.VaultForPath(norm); !inVault {
		if _, _, err := vb.mgr.OpenLooseFile(norm); err != nil {
			return nil, err
		}
	}
	_ = vb.index.IndexFile(norm)

	session, err := a.ensureDiskSession(norm)
	if err != nil {
		return nil, err
	}

	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil && a.Shell.DeskComposed() {
			a.Workspace.SetTree(shellTree)
		}
	}

	restoreTree := false
	switch mode {
	case openNewTab:
		if paneID, ok := a.Workspace.FrontPane(); ok {
			_, err = a.Workspace.StackSheet(paneID, session.page)
			restoreTree = true
		} else {
			err = a.Workspace.Open(session.page)
		}
	case openBeside:
		if paneID, ok := a.Workspace.FrontPane(); ok {
			_, _, err = a.Workspace.SplitHorizontal(paneID, session.page)
			restoreTree = true
		} else {
			err = a.Workspace.Open(session.page)
		}
	default:
		err = a.Workspace.OpenInPlace(session.page)
	}
	if err != nil {
		return nil, err
	}

	a.bumpVaultState()
	a.selectMounted()
	if a.Shell != nil {
		if restoreTree {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
			a.deskTreeDirty = true
		}
		a.Shell.ShowDesk()
	}
	return session, nil
}

func (a *AppState) sourceVaultRootForSession(session *sheetSession) string {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return ""
	}
	if session != nil && session.diskPath != "" {
		if v, ok := a.vault.mgr.VaultForPath(session.diskPath); ok {
			return v.Root
		}
		return ""
	}
	return a.activeVaultRoot()
}

func (a *AppState) resolveWikilinkForSession(session *sheetSession, target string) (string, bool) {
	target = strings.TrimSpace(target)
	if target == "" || a == nil || a.vault == nil || a.vault.index == nil {
		return "", false
	}
	fromPath := ""
	if session != nil && session.diskPath != "" {
		fromPath = session.diskPath
	} else if root := a.activeVaultRoot(); root != "" {
		fromPath = filepath.Join(root, "note.md")
	}
	return a.vault.index.ResolveWikilink(fromPath, target)
}

// findExistingWikilinkOnDisk safely checks direct candidate locations inside
// vaultRoot without creating any file (used while startup indexing is still in
// progress so clicking a wikilink never creates a duplicate note).
func findExistingWikilinkOnDisk(baseDir, vaultRoot, relPath string) (string, bool) {
	canonVault, err := filepath.EvalSymlinks(vaultRoot)
	if err != nil {
		return "", false
	}
	root, err := os.OpenRoot(canonVault)
	if err != nil {
		return "", false
	}
	defer func() { _ = root.Close() }()

	relOS := filepath.FromSlash(relPath)
	candidates := make([]string, 0, 2)
	if baseDir != "" {
		if canonBase, berr := filepath.EvalSymlinks(baseDir); berr == nil && isPathWithinDir(canonVault, canonBase) {
			if sub, rerr := filepath.Rel(canonVault, canonBase); rerr == nil && sub != "." && sub != "" {
				candidates = append(candidates, filepath.Join(sub, relOS))
			}
		}
	}
	candidates = append(candidates, relOS)

	for _, cand := range candidates {
		if st, serr := root.Stat(cand); serr == nil && !st.IsDir() {
			return filepath.Join(canonVault, cand), true
		}
	}
	return "", false
}

func (a *AppState) followLinkForSession(session *sheetSession, el *page.Element, click page.LinkClick) {
	if a == nil {
		return
	}
	if !click.IsWikilink {
		if isSafeExternalURL(click.URL) {
			_ = mygo.Shell.OpenExternal(strings.TrimSpace(click.URL))
		}
		return
	}

	target := strings.TrimSpace(click.Target)
	heading := strings.TrimSpace(click.Heading)

	// Same-note heading jump: [[#Heading]].
	if target == "" && heading != "" {
		if el != nil {
			found, scrolled := el.ScrollToHeadingStatus(heading)
			if !found {
				a.Notices.Post(Notice{
					ID:    "wikilink.heading",
					Kind:  NoticeInfo,
					Title: locales.WikilinkHeadingNotFound(),
				})
			} else if !scrolled {
				if col, ok := a.Workspace.Front(); ok {
					a.pendingHeadingCol = col
					a.pendingHeading = heading
				}
			}
		}
		return
	}
	if target == "" {
		return
	}

	mode := openModeFromMods(click.Mods)

	// Resolved target note.
	if resolvedPath, ok := a.resolveWikilinkForSession(session, target); ok {
		targetSess, err := a.openDiskFileWithMode(resolvedPath, mode)
		if err != nil {
			a.fail(locales.CouldntOpenNote(), err)
			return
		}
		if heading != "" {
			a.scrollOpenedNoteToHeading(targetSess, heading)
		}
		return
	}

	// Unresolved target note: determine destination folder and canonical vault root.
	sourceVaultRoot := a.sourceVaultRootForSession(session)
	baseDir := ""
	if session != nil && session.diskPath != "" {
		baseDir = filepath.Dir(session.diskPath)
	} else if sourceVaultRoot != "" {
		baseDir = sourceVaultRoot
	}
	if baseDir == "" {
		return
	}
	relPath, ok := sanitizeWikilinkNoteRelPath(target)
	if !ok {
		return
	}

	// Startup race protection: never create a duplicate note before the vault's
	// initial background index scan has published. Check direct disk candidates
	// safely instead, and return cleanly if not found yet.
	if sourceVaultRoot != "" && a.vault != nil && a.vault.index != nil && !a.vault.index.VaultIndexed(sourceVaultRoot) {
		if existingPath, found := findExistingWikilinkOnDisk(baseDir, sourceVaultRoot, relPath); found {
			targetSess, err := a.openDiskFileWithMode(existingPath, mode)
			if err != nil {
				a.fail(locales.CouldntOpenNote(), err)
				return
			}
			if heading != "" {
				a.scrollOpenedNoteToHeading(targetSess, heading)
			}
			return
		}
		a.StartBackgroundVaultIndex()
		return
	}

	canonBase, err := filepath.EvalSymlinks(baseDir)
	if err != nil {
		return
	}
	if sourceVaultRoot != "" {
		canonVault, verr := filepath.EvalSymlinks(sourceVaultRoot)
		if verr != nil || !isPathWithinDir(canonVault, canonBase) {
			return
		}
	}

	root, err := os.OpenRoot(canonBase)
	if err != nil {
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	defer func() { _ = root.Close() }()

	relOS := filepath.FromSlash(relPath)
	if parentRel := filepath.Dir(relOS); parentRel != "." && parentRel != "" {
		if err := root.MkdirAll(parentRel, 0o755); err != nil {
			a.fail(locales.CouldntCreateSheet(), err)
			return
		}
	}

	// Symlink-safe, race-free exclusive creation inside canonBase.
	f, err := root.OpenFile(relOS, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			// Existing note (or race winner): never truncate or post Undo toast.
			if st, serr := root.Stat(relOS); serr == nil && !st.IsDir() {
				existingPath := filepath.Join(canonBase, relOS)
				targetSess, openErr := a.openDiskFileWithMode(existingPath, mode)
				if openErr != nil {
					a.fail(locales.CouldntOpenNote(), openErr)
					return
				}
				if heading != "" {
					a.scrollOpenedNoteToHeading(targetSess, heading)
				}
				return
			}
		}
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	createdInfo, statErr := f.Stat()
	closeErr := f.Close()

	createdPath := filepath.Join(canonBase, relOS)
	initialHash := sha256.Sum256(nil)
	created := wikilinkCreatedFile{
		rootDir:     canonBase,
		relOS:       relOS,
		path:        createdPath,
		info:        createdInfo,
		initialHash: initialHash,
	}
	if statErr != nil {
		removeCreatedWikilinkFile(created)
		a.fail(locales.CouldntCreateSheet(), statErr)
		return
	}
	if closeErr != nil {
		removeCreatedWikilinkFile(created)
		a.fail(locales.CouldntCreateSheet(), closeErr)
		return
	}

	if _, err := a.openDiskFileWithMode(createdPath, mode); err != nil {
		removeCreatedWikilinkFile(created)
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}

	a.Notices.Post(Notice{
		ID:      "wikilink.created:" + createdPath,
		Kind:    NoticeInfo,
		Title:   locales.WikilinkCreatedNote(filepath.Base(createdPath)),
		Timeout: 6 * time.Second,
		Action:  locales.WikilinkUndo(),
		OnAction: func() {
			a.undoWikilinkCreatedNote(created)
		},
	})
}

func (a *AppState) scrollOpenedNoteToHeading(targetSess *sheetSession, heading string) {
	if a == nil || targetSess == nil || heading == "" {
		return
	}
	col, ok := a.Workspace.Front()
	if !ok {
		return
	}
	targetEl := a.columnElement(targetSess, col)
	if targetEl == nil {
		return
	}
	found, scrolled := targetEl.ScrollToHeadingStatus(heading)
	if !found {
		a.pendingHeading = ""
		a.pendingHeadingCol = 0
		a.Notices.Post(Notice{
			ID:    "wikilink.heading",
			Kind:  NoticeInfo,
			Title: locales.WikilinkHeadingNotFound(),
		})
		return
	}
	if !scrolled {
		// Viewport is not measured yet (e.g. cold tab): defer until layout completes.
		a.pendingHeadingCol = col
		a.pendingHeading = heading
		return
	}
	a.pendingHeading = ""
	a.pendingHeadingCol = 0
}

func (a *AppState) applyPendingHeadingScroll(c *ui.Context, col workspace.ColumnID, el *page.Element) {
	if a == nil || el == nil || a.pendingHeading == "" || a.pendingHeadingCol != col {
		return
	}
	found, scrolled := el.ScrollToHeadingStatus(a.pendingHeading)
	if !found {
		a.pendingHeading = ""
		a.pendingHeadingCol = 0
		a.Notices.Post(Notice{
			ID:    "wikilink.heading",
			Kind:  NoticeInfo,
			Title: locales.WikilinkHeadingNotFound(),
		})
		return
	}
	if !scrolled {
		// Keep pending until el.View(c) measures the viewport on this frame.
		if c != nil {
			c.AnimationFrame()
		}
		return
	}
	a.pendingHeading = ""
	a.pendingHeadingCol = 0
}

// verifyCreatedWikilinkFileUntouched confirms the target path inside rootDir is
// still the exact untouched regular file created by this operation.
func verifyCreatedWikilinkFileUntouched(rec wikilinkCreatedFile) bool {
	if rec.rootDir == "" || rec.relOS == "" || rec.info == nil {
		return false
	}
	root, err := os.OpenRoot(rec.rootDir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()

	curInfo, err := root.Lstat(rec.relOS)
	if err != nil {
		return false
	}
	if curInfo.IsDir() || curInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if !os.SameFile(rec.info, curInfo) {
		return false
	}
	raw, err := root.ReadFile(rec.relOS)
	if err != nil {
		return false
	}
	return sha256.Sum256(raw) == rec.initialHash
}

func removeCreatedWikilinkFile(rec wikilinkCreatedFile) bool {
	if rec.rootDir == "" || rec.relOS == "" || rec.info == nil {
		return false
	}
	root, err := os.OpenRoot(rec.rootDir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()

	curInfo, err := root.Lstat(rec.relOS)
	if err != nil {
		return false
	}
	if curInfo.IsDir() || curInfo.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if !os.SameFile(rec.info, curInfo) {
		return false
	}
	raw, err := root.ReadFile(rec.relOS)
	if err != nil || sha256.Sum256(raw) != rec.initialHash {
		return false
	}
	return root.Remove(rec.relOS) == nil
}

// undoWikilinkCreatedNote deletes rec ONLY if this operation created the file
// and the user has not edited or replaced it in memory or on disk.
func (a *AppState) undoWikilinkCreatedNote(rec wikilinkCreatedFile) bool {
	if a == nil || rec.path == "" {
		return false
	}
	sess := a.diskSessionForPath(rec.path)
	if sess != nil {
		if a.isDiskSessionDirty(sess) {
			return false
		}
		if sess.engine != nil && sess.handed != nil && sess.engine.Snapshot().Root() != sess.handed.Root() {
			return false
		}
		if sess.hasDiskHash && sess.diskHash != rec.initialHash {
			return false
		}
	}
	if !verifyCreatedWikilinkFileUntouched(rec) {
		return false
	}
	if !removeCreatedWikilinkFile(rec) {
		return false
	}

	if sess != nil {
		_ = a.Workspace.ClosePage(sess.page)
		a.dropSession(sess.page)
	}
	if a.vault != nil {
		if a.vault.index != nil {
			a.vault.index.RemoveFile(rec.path)
		}
		if a.vault.mgr != nil {
			_ = a.vault.mgr.CloseLooseFile(rec.path)
		}
	}
	a.bumpVaultState()
	a.selectMounted()
	return true
}

func sanitizeWikilinkNoteRelPath(target string) (string, bool) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(target), "\\", "/")
	cleaned = strings.Trim(cleaned, "/")
	if cleaned == "" {
		return "", false
	}
	parts := strings.Split(cleaned, "/")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			return "", false
		}
		p = strings.Map(func(r rune) rune {
			switch r {
			case ':', '*', '?', '"', '<', '>', '|', '\x00':
				return -1
			default:
				return r
			}
		}, p)
		p = strings.TrimSpace(p)
		if p == "" || p == "." || p == ".." {
			return "", false
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return "", false
	}
	last := out[len(out)-1]
	if !strings.HasSuffix(strings.ToLower(last), ".md") {
		out[len(out)-1] = last + ".md"
	}
	return strings.Join(out, "/"), true
}

func resolveSymlinksBestEffort(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Walk upward until an existing ancestor can be EvalSymlinks-resolved, then
	// rejoin the remaining non-existent suffix cleanly.
	cur := abs
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isPathWithinDir(dir, target string) bool {
	absDir, err1 := resolveSymlinksBestEffort(dir)
	absTarget, err2 := resolveSymlinksBestEffort(target)
	if err1 != nil || err2 != nil {
		return false
	}
	rel, err := filepath.Rel(absDir, absTarget)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
