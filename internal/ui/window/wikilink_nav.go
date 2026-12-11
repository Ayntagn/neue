package window

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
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
	openLinkedFloat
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
func (a *AppState) protectDiskTab(page workspace.PageID, mode diskOpenMode) diskOpenMode {
	if mode == openInPlace {
		if sess, _, ok := a.activeSession(); ok && sess.page != page && a.isDiskSession(sess) &&
			(sess.diskConflict || sess.draftPending || a.isDiskSessionDirty(sess)) {
			return openNewTab
		}
	}
	return mode
}

func (a *AppState) prepareDiskOpen(absPath string) (*sheetSession, error) {
	sess, err := a.prepareDiskOpenUntracked(absPath)
	if err == nil && !a.restoringDeskTree {
		a.vault.mgr.TouchNoteOpened(sess.diskPath, time.Now().UTC())
	}
	return sess, err
}

func (a *AppState) prepareDiskOpenUntracked(absPath string) (*sheetSession, error) {
	vb, err := a.ensureVault()
	if err != nil {
		return nil, err
	}
	norm, err := filepath.Abs(absPath)
	if err != nil {
		return nil, err
	}
	norm = filepath.Clean(norm)
	info, statErr := os.Stat(norm)
	if statErr != nil {
		return nil, statErr
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("window: cannot open non-regular file %s", norm)
	}
	if _, inVault := vb.mgr.VaultForPath(norm); !inVault {
		if _, _, err := vb.mgr.OpenLooseFile(norm); err != nil {
			return nil, err
		}
	}
	_ = vb.index.IndexFile(norm)

	return a.ensureDiskSession(norm)
}

func (a *AppState) openDiskFileWithMode(absPath string, mode diskOpenMode) (*sheetSession, error) {
	session, err := a.prepareDiskOpen(absPath)
	if err != nil {
		return nil, err
	}
	if err := a.placeDiskSession(session, mode); err != nil {
		return nil, err
	}
	return session, nil
}

func (a *AppState) placeDiskSession(session *sheetSession, mode diskOpenMode) error {
	var err error
	mode = a.protectDiskTab(session.page, mode)

	if a.Shell != nil {
		if shellTree := a.Shell.WorkspaceTree(); shellTree != nil {
			a.Workspace.SetTree(shellTree)
		}
	}

	stripPref := a.stripModeEnabled()
	restoreTree := false
	switch mode {
	case openNewTab:
		if stripPref {
			if paneID, ok := a.Workspace.FrontPane(); ok && !slices.Contains(a.Workspace.Opened(), session.page) {
				_, _, err = a.Workspace.SlideSheet(paneID, session.page, false)
			} else {
				err = a.Workspace.Open(session.page)
			}
			restoreTree = true
		} else if paneID, ok := a.Workspace.FrontPane(); ok {
			_, err = a.Workspace.StackSheet(paneID, session.page)
			restoreTree = true
		} else {
			err = a.Workspace.Open(session.page)
			restoreTree = true
		}
	case openBeside:
		if paneID, ok := a.Workspace.FrontPane(); ok {
			if stripPref || a.Workspace.PaneInStrip(paneID) {
				if slices.Contains(a.Workspace.Opened(), session.page) {
					err = a.Workspace.Open(session.page)
				} else {
					_, _, err = a.Workspace.SlideSheet(paneID, session.page, false)
				}
			} else {
				_, _, err = a.Workspace.SplitHorizontal(paneID, session.page)
			}
			restoreTree = true
		} else {
			err = a.Workspace.Open(session.page)
			restoreTree = true
		}
	default:
		err = a.Workspace.OpenInPlace(session.page)
	}
	if err != nil {
		return err
	}

	a.bumpVaultState()
	a.selectMounted()
	if a.Shell != nil {
		if restoreTree || a.Shell.DeskComposed() {
			a.Shell.RestoreDeskTree(a.Workspace.Tree())
			a.deskTreeDirty = true
		}
		a.Shell.ShowDesk()
	}
	return nil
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

func (a *AppState) openExternalURL(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	if a != nil && a.openExternalHook != nil {
		a.openExternalHook(raw)
		return
	}
	_ = mygo.Shell.OpenExternal(raw)
}

func (a *AppState) openPathExternal(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if a != nil && a.openPathHook != nil {
		a.openPathHook(path)
		return
	}
	_ = mygo.Shell.OpenPath(path)
}

func (a *AppState) showItemInFolder(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	if a != nil && a.showInFolderHook != nil {
		a.showInFolderHook(path)
		return
	}
	mygo.Shell.ShowItemInFolder(path)
}

func (a *AppState) writeClipboardText(text string) {
	if a != nil && a.clipboardWriteHook != nil {
		a.clipboardWriteHook(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}

func isMarkdownExt(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".md" || ext == ".markdown"
}

func normalizeHeadingSlug(s string) string {
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	prevSep := false
	for _, r := range s {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			prevSep = false
		case unicode.IsSpace(r) || r == '-' || r == '_':
			if b.Len() > 0 && !prevSep {
				b.WriteByte('-')
				prevSep = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

func headingExistsInSession(session *sheetSession, heading string) bool {
	want := normalizeHeadingSlug(heading)
	if want == "" || session == nil {
		return false
	}
	snap := session.text()
	if snap == nil || snap.Root() == nil {
		return false
	}
	found := false
	var walk func(n *doc.Node)
	walk = func(n *doc.Node) {
		if n == nil || found {
			return
		}
		if n.Kind() == profile.Heading {
			txt := strings.TrimSpace(n.Text())
			if strings.EqualFold(txt, strings.TrimSpace(heading)) || normalizeHeadingSlug(txt) == want {
				found = true
				return
			}
		}
		for _, slot := range n.Slots() {
			if slot.IsInline() {
				continue
			}
			for _, child := range slot.Children() {
				walk(child)
				if found {
					return
				}
			}
		}
	}
	walk(snap.Root())
	return found
}

// parseLocalLinkTarget strips file://, splits path#heading, and URL-decodes
// raw relative paths once without double-decoding file:// URLs.
func parseLocalLinkTarget(raw string) (pathPart, heading string) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		if u, err := url.Parse(s); err == nil {
			// url.Parse already percent-decodes u.Path and u.Fragment once.
			return strings.TrimSpace(u.Path), strings.TrimSpace(u.Fragment)
		}
		s = s[len("file://"):]
	}
	pathPart, heading, _ = strings.Cut(s, "#")
	if unesc, err := url.PathUnescape(pathPart); err == nil {
		pathPart = unesc
	}
	if unesc, err := url.PathUnescape(heading); err == nil {
		heading = unesc
	}
	return strings.TrimSpace(pathPart), strings.TrimSpace(heading)
}

func (a *AppState) resolveLocalLinkForSession(session *sheetSession, rawTarget string) (absPath, heading string, isMD, exists bool, displayPath string) {
	pathPart, headingPart := parseLocalLinkTarget(rawTarget)
	heading = headingPart
	if pathPart == "" && heading != "" {
		return "", heading, true, headingExistsInSession(session, heading), "#" + heading
	}
	if pathPart == "" {
		return "", "", false, false, ""
	}
	if strings.HasPrefix(pathPart, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			pathPart = filepath.Join(home, pathPart[2:])
		}
	}
	osPath := filepath.FromSlash(pathPart)
	isMD = isMarkdownExt(osPath)
	vaultRoot := a.sourceVaultRootForSession(session)

	var candidates []string
	if filepath.IsAbs(osPath) {
		candidates = append(candidates, filepath.Clean(osPath))
	} else {
		if session != nil && session.diskPath != "" {
			candidates = append(candidates, filepath.Clean(filepath.Join(filepath.Dir(session.diskPath), osPath)))
		}
		if vaultRoot != "" {
			cand := filepath.Clean(filepath.Join(vaultRoot, osPath))
			if len(candidates) == 0 || candidates[0] != cand {
				candidates = append(candidates, cand)
			}
		}
	}
	for _, cand := range candidates {
		if st, err := os.Stat(cand); err == nil {
			if isMD && !st.Mode().IsRegular() {
				continue
			}
			absPath = cand
			exists = true
			break
		}
	}
	if absPath == "" && len(candidates) > 0 {
		absPath = candidates[0]
	}
	if absPath != "" {
		if vaultRoot != "" && isPathWithinDir(vaultRoot, absPath) {
			if rel, err := filepath.Rel(vaultRoot, absPath); err == nil {
				displayPath = filepath.ToSlash(rel)
			}
		}
		if displayPath == "" {
			displayPath = filepath.Base(absPath)
		}
	}
	return absPath, heading, isMD, exists, displayPath
}

func (a *AppState) linkHoverHintFor(click page.LinkClick, resolved bool) string {
	if click.IsWikilink {
		if resolved {
			return locales.LinkHoverOpenHint()
		}
		return locales.LinkHoverCreateHint()
	}
	raw := strings.TrimSpace(click.URL)
	if isSafeExternalURL(raw) {
		return locales.LinkHoverOpenHint()
	}
	if resolved {
		return locales.LinkHoverOpenHint()
	}
	pathPart, _ := parseLocalLinkTarget(raw)
	if pathPart != "" && isMarkdownExt(pathPart) {
		return locales.LinkHoverCreateHint()
	}
	return locales.LinkNotFoundNotice()
}

func (a *AppState) followLinkForSession(session *sheetSession, el *page.Element, click page.LinkClick) {
	if a == nil {
		return
	}
	if !click.IsWikilink {
		a.followMarkdownLink(session, el, click)
		return
	}

	target := strings.TrimSpace(click.Target)
	heading := strings.TrimSpace(click.Heading)

	// Same-note heading jump: [[#Heading]].
	if target == "" && heading != "" {
		if el != nil {
			if fp := a.floatForEditor(session, el.Editor); fp != nil {
				a.scrollFloatingNoteToHeading(fp, session, heading)
				return
			}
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

	mode := a.noteLinkMode(session, el, openModeFromMods(click.Mods))

	// Resolved target note.
	if resolvedPath, ok := a.resolveWikilinkForSession(session, target); ok {
		if err := a.openLinkedNote(resolvedPath, heading, mode); err != nil {
			a.fail(locales.CouldntOpenNote(), err)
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
			if err := a.openLinkedNote(existingPath, heading, mode); err != nil {
				a.fail(locales.CouldntOpenNote(), err)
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
				if err := a.openLinkedNote(existingPath, heading, mode); err != nil {
					a.fail(locales.CouldntOpenNote(), err)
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

	if err := a.openLinkedNote(createdPath, heading, mode); err != nil {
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

func (a *AppState) followMarkdownLink(session *sheetSession, el *page.Element, click page.LinkClick) {
	raw := strings.TrimSpace(click.URL)
	if raw == "" {
		raw = strings.TrimSpace(click.Target)
	}
	if raw == "" {
		return
	}
	primary := click.Mods&(ui.Cmd|ui.Super|ui.Ctrl) != 0
	shift := click.Mods&ui.Shift != 0
	alt := click.Mods&ui.Alt != 0

	lower := strings.ToLower(raw)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		if primary && shift {
			a.writeClipboardText(raw)
			if a.Notices != nil {
				a.Notices.Post(Notice{
					ID:      "link.copied",
					Kind:    NoticeInfo,
					Title:   locales.LinkCopiedNotice(),
					Timeout: 3 * time.Second,
				})
			}
			return
		}
		tk := a.Product.Toolkit.Browser.Normalized()
		if tk.Enabled && tk.NoteLinkTarget == appsettings.BrowserLinkTargetLite {
			a.OpenBrowser(raw, true)
			return
		}
		a.openExternalURL(raw)
		return
	}
	if strings.HasPrefix(lower, "mailto:") {
		a.openExternalURL(raw)
		return
	}

	absPath, heading, isMD, exists, _ := a.resolveLocalLinkForSession(session, raw)

	// Same-note #heading jump.
	if absPath == "" && heading != "" {
		if el != nil {
			if fp := a.floatForEditor(session, el.Editor); fp != nil {
				a.scrollFloatingNoteToHeading(fp, session, heading)
				return
			}
			found, scrolled := el.ScrollToHeadingStatus(heading)
			if !found {
				if a.Notices != nil {
					a.Notices.Post(Notice{
						ID:    "wikilink.heading",
						Kind:  NoticeInfo,
						Title: locales.WikilinkHeadingNotFound(),
					})
				}
			} else if !scrolled {
				if col, ok := a.Workspace.Front(); ok {
					a.pendingHeadingCol = col
					a.pendingHeading = heading
				}
			}
		}
		return
	}
	if absPath == "" {
		return
	}

	// ⌘⌥-click: reveal in Floating File Tree (.md) or Finder (non-.md).
	if primary && alt {
		if !exists {
			if a.Notices != nil {
				a.Notices.Post(Notice{ID: "link.missing", Kind: NoticeInfo, Title: locales.LinkNotFoundNotice()})
			}
			return
		}
		if isMD {
			a.revealPathInFileTree(absPath)
		} else {
			a.showItemInFolder(absPath)
		}
		return
	}

	// Local Markdown note.
	if isMD {
		if st, serr := os.Stat(absPath); serr == nil && !st.Mode().IsRegular() {
			a.fail(locales.CouldntOpenNote(), fmt.Errorf("window: cannot open non-regular file %s", absPath))
			return
		}
		mode := openInPlace
		if shift {
			mode = openBeside
		}
		mode = a.noteLinkMode(session, el, mode)
		if exists {
			if err := a.openLinkedNote(absPath, heading, mode); err != nil {
				a.fail(locales.CouldntOpenNote(), err)
			}
			return
		}
		a.createAndOpenMissingMarkdownLink(session, absPath, heading, mode)
		return
	}

	// Local non-Markdown file or folder.
	if !exists {
		if a.Notices != nil {
			a.Notices.Post(Notice{ID: "link.missing", Kind: NoticeInfo, Title: locales.LinkNotFoundNotice()})
		}
		return
	}
	a.openPathExternal(absPath)
}

func (a *AppState) createAndOpenMissingMarkdownLink(session *sheetSession, absPath, heading string, mode diskOpenMode) {
	allowedRoot := a.sourceVaultRootForSession(session)
	if allowedRoot == "" && session != nil && session.diskPath != "" {
		allowedRoot = filepath.Dir(session.diskPath)
	}
	if allowedRoot == "" || !isPathWithinDir(allowedRoot, absPath) {
		if a.Notices != nil {
			a.Notices.Post(Notice{ID: "link.missing", Kind: NoticeInfo, Title: locales.LinkNotFoundNotice()})
		}
		return
	}
	canonRoot, err := filepath.EvalSymlinks(allowedRoot)
	if err != nil {
		return
	}
	resolvedTarget, err := resolveSymlinksBestEffort(absPath)
	if err != nil {
		return
	}
	relOS, err := filepath.Rel(canonRoot, resolvedTarget)
	if err != nil || relOS == "" || relOS == "." || strings.HasPrefix(relOS, "..") {
		if a.Notices != nil {
			a.Notices.Post(Notice{ID: "link.missing", Kind: NoticeInfo, Title: locales.LinkNotFoundNotice()})
		}
		return
	}
	root, err := os.OpenRoot(canonRoot)
	if err != nil {
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	defer func() { _ = root.Close() }()
	if parentRel := filepath.Dir(relOS); parentRel != "." && parentRel != "" {
		if err := root.MkdirAll(parentRel, 0o755); err != nil {
			a.fail(locales.CouldntCreateSheet(), err)
			return
		}
	}
	f, err := root.OpenFile(relOS, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			if err := a.openLinkedNote(filepath.Join(canonRoot, relOS), heading, mode); err != nil {
				a.fail(locales.CouldntOpenNote(), err)
			}
			return
		}
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	info, statErr := f.Stat()
	closeErr := f.Close()
	createdPath := filepath.Join(canonRoot, relOS)
	created := wikilinkCreatedFile{
		rootDir:     canonRoot,
		relOS:       relOS,
		path:        createdPath,
		info:        info,
		initialHash: sha256.Sum256(nil),
	}
	if statErr != nil || closeErr != nil {
		removeCreatedWikilinkFile(created)
		return
	}
	if err := a.openLinkedNote(createdPath, heading, mode); err != nil {
		removeCreatedWikilinkFile(created)
		a.fail(locales.CouldntCreateSheet(), err)
		return
	}
	if a.Notices != nil {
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
}

func (a *AppState) noteLinkMode(s *sheetSession, el *page.Element, mode diskOpenMode) diskOpenMode {
	if el != nil && a.floatForEditor(s, el.Editor) != nil {
		if mode != openBeside {
			return openLinkedFloat
		}
		a.ensureMainWindowVisible()
	}
	return mode
}

func (a *AppState) openLinkedNote(path, heading string, mode diskOpenMode) error {
	if mode == openLinkedFloat {
		s, err := a.prepareDiskOpen(path)
		if err != nil {
			return err
		}
		fp := a.floatingForPage(s.page)
		if fp == nil {
			fp, err = a.floatNewPage(s.page)
			if err != nil {
				return err
			}
		} else {
			a.focusFloatingPane(fp)
		}
		if heading != "" {
			a.scrollFloatingNoteToHeading(fp, s, heading)
		}
		return nil
	}
	s, err := a.openDiskFileWithMode(path, mode)
	if err == nil && heading != "" {
		a.scrollOpenedNoteToHeading(s, heading)
	}
	return err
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
