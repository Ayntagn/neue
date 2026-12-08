package window

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	"github.com/caelyreth/incipit/internal/app/markdown"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo/ui"
)

const (
	browserModeLite       = "lite"
	browserModeWeb        = "web"
	maxLiveWebSessions    = 3
	maxClipRetries        = 1000
	maxBrowserThumbCache  = 16
	maxBrowserThumbBytes  = 2 << 20 // 2 MB cap per video poster thumbnail
	browserThumbTimeout   = 8 * time.Second
)

type browserFetchResult struct {
	gen      uint64
	editGen  uint64
	page     *litebrowser.Page
	loadErr  string
	finalURL string
}

type browserThumb struct {
	loading bool
	failed  bool
	bitmap  *ui.Bitmap
}

type browserPane struct {
	app            *AppState
	pageID         workspace.PageID
	mu             sync.Mutex
	mode           string
	// addressInput is owned exclusively by the UI thread (read/written by ui.TextInputBase).
	addressInput   string
	omnibarEditGen uint64
	focusAddress   bool
	history        []string
	historyIdx     int
	loading        bool
	loadErr        string
	loadGen        uint64
	cancel         context.CancelFunc
	pendingResult  *browserFetchResult
	page           *litebrowser.Page
	tocOpen        bool
	readerEngine   *engine.Engine
	readerEl       *page.Element
	readerMarkdown string
	webSession     webhost.Session
	webURL         string
	webHidden      bool
	webUnsupported bool
	lastActive     time.Time
	thumbs         map[string]*browserThumb
	thumbOrder     []string
}

func (bp *browserPane) Title() string {
	bp.mu.Lock()
	mode := bp.mode
	ws := bp.webSession
	pg := bp.page
	webURL := bp.webURL
	var histURL string
	if bp.historyIdx >= 0 && bp.historyIdx < len(bp.history) {
		histURL = bp.history[bp.historyIdx]
	}
	bp.mu.Unlock()
	if mode == browserModeWeb && ws != nil {
		if t, err := ws.Title(); err == nil && strings.TrimSpace(t) != "" {
			return strings.TrimSpace(t)
		}
	}
	if pg != nil && strings.TrimSpace(pg.Title) != "" {
		return strings.TrimSpace(pg.Title)
	}
	for _, raw := range []string{webURL, histURL} {
		if u, err := url.Parse(strings.TrimSpace(raw)); err == nil && u.Host != "" {
			return u.Host
		}
	}
	return locales.BrowserTitle()
}

func (bp *browserPane) currentURL() string {
	bp.mu.Lock()
	mode := bp.mode
	ws := bp.webSession
	webURL := bp.webURL
	pg := bp.page
	var histURL string
	if bp.historyIdx >= 0 && bp.historyIdx < len(bp.history) {
		histURL = bp.history[bp.historyIdx]
	}
	bp.mu.Unlock()

	if mode == browserModeWeb && ws != nil {
		if live, err := ws.CurrentURL(); err == nil && strings.TrimSpace(live) != "" {
			return strings.TrimSpace(live)
		}
	}
	if mode == browserModeWeb && strings.TrimSpace(webURL) != "" {
		return strings.TrimSpace(webURL)
	}
	if pg != nil && pg.FinalURL != "" {
		return pg.FinalURL
	}
	if histURL != "" {
		return histURL
	}
	return strings.TrimSpace(bp.addressInput)
}

func (bp *browserPane) newClient() *litebrowser.Client {
	cfg := bp.app.Product.Toolkit.Browser.Normalized()
	preferMD := cfg.PreferMarkdown
	searchEngine := cfg.SearchEngine
	if searchEngine == appsettings.BrowserSearchCustom && strings.TrimSpace(cfg.CustomSearchURL) != "" {
		searchEngine = strings.TrimSpace(cfg.CustomSearchURL)
	}
	var allowedRoots []string
	if bp.app.vault != nil && bp.app.vault.mgr != nil {
		for _, v := range bp.app.vault.mgr.Vaults() {
			allowedRoots = append(allowedRoots, v.Root)
		}
	}
	return litebrowser.NewClient(litebrowser.Config{
		SearchEngine:   searchEngine,
		PreferMarkdown: &preferMD,
		Transport:      bp.app.browserTransport,
		AllowedRoots:   allowedRoots,
	})
}

func (bp *browserPane) navigate(input string) {
	input = strings.TrimSpace(input)
	if input == "" {
		return
	}
	bp.addressInput = input
	bp.omnibarEditGen++
	editGen := bp.omnibarEditGen
	bp.mu.Lock()
	bp.lastActive = time.Now()
	if bp.historyIdx < len(bp.history)-1 {
		bp.history = bp.history[:bp.historyIdx+1]
	}
	if len(bp.history) == 0 || bp.history[len(bp.history)-1] != input {
		bp.history = append(bp.history, input)
		bp.historyIdx = len(bp.history) - 1
	}
	mode := bp.mode
	bp.mu.Unlock()

	if mode == browserModeWeb {
		bp.loadInWebMode(input)
		return
	}
	bp.fetchLite(input, editGen)
}

func (bp *browserPane) fetchLite(input string, editGen uint64) {
	bp.mu.Lock()
	if bp.cancel != nil {
		bp.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	bp.cancel = cancel
	bp.loadGen++
	gen := bp.loadGen
	bp.loading = true
	bp.loadErr = ""
	bp.pendingResult = nil
	bp.mu.Unlock()

	client := bp.newClient()
	go func() {
		pg, err := client.Fetch(ctx, input)
		res := &browserFetchResult{
			gen:     gen,
			editGen: editGen,
			page:    pg,
		}
		if err != nil {
			res.loadErr = err.Error()
		} else if pg != nil {
			res.finalURL = pg.FinalURL
		}
		bp.mu.Lock()
		if bp.loadGen != gen {
			bp.mu.Unlock()
			return
		}
		bp.loading = false
		bp.cancel = nil
		// Keep legacy direct page/err visibility while deferring any UI-thread
		// addressInput mutation until drainFetchResult() runs on the UI thread.
		if err != nil {
			bp.loadErr = err.Error()
		} else if pg != nil {
			bp.page = pg
			bp.loadErr = ""
			if pg.FinalURL != "" && bp.historyIdx >= 0 && bp.historyIdx < len(bp.history) {
				bp.history[bp.historyIdx] = pg.FinalURL
			}
		}
		bp.pendingResult = res
		bp.mu.Unlock()
		bp.app.wakeNonBlocking()
	}()
}

// drainFetchResult applies completed background fetch results strictly on the UI
// thread, updating bp.addressInput only if the user has not edited the omnibar since.
func (bp *browserPane) drainFetchResult() {
	bp.mu.Lock()
	res := bp.pendingResult
	bp.pendingResult = nil
	bp.mu.Unlock()
	if res == nil {
		return
	}
	if res.finalURL != "" && bp.omnibarEditGen == res.editGen {
		bp.addressInput = res.finalURL
	}
}

func (bp *browserPane) goBack() {
	bp.mu.Lock()
	if bp.mode == browserModeWeb && bp.webSession != nil {
		ws := bp.webSession
		bp.mu.Unlock()
		_ = ws.GoBack()
		return
	}
	if bp.historyIdx <= 0 {
		bp.mu.Unlock()
		return
	}
	bp.historyIdx--
	target := bp.history[bp.historyIdx]
	bp.mu.Unlock()
	bp.addressInput = target
	bp.omnibarEditGen++
	bp.fetchLite(target, bp.omnibarEditGen)
}

func (bp *browserPane) goForward() {
	bp.mu.Lock()
	if bp.mode == browserModeWeb && bp.webSession != nil {
		ws := bp.webSession
		bp.mu.Unlock()
		_ = ws.GoForward()
		return
	}
	if bp.historyIdx+1 >= len(bp.history) {
		bp.mu.Unlock()
		return
	}
	bp.historyIdx++
	target := bp.history[bp.historyIdx]
	bp.mu.Unlock()
	bp.addressInput = target
	bp.omnibarEditGen++
	bp.fetchLite(target, bp.omnibarEditGen)
}

func (bp *browserPane) reload() {
	bp.mu.Lock()
	if bp.mode == browserModeWeb && bp.webSession != nil {
		ws := bp.webSession
		bp.mu.Unlock()
		_ = ws.Reload()
		return
	}
	bp.mu.Unlock()
	target := strings.TrimSpace(bp.addressInput)
	if target != "" {
		bp.fetchLite(target, bp.omnibarEditGen)
	}
}

func (bp *browserPane) setMode(mode string) {
	if mode != browserModeLite && mode != browserModeWeb {
		return
	}
	bp.mu.Lock()
	prev := bp.mode
	ws := bp.webSession
	pg := bp.page
	webURL := bp.webURL
	bp.mu.Unlock()

	curURL := strings.TrimSpace(bp.addressInput)
	if prev == browserModeWeb && ws != nil {
		if live, err := ws.CurrentURL(); err == nil && strings.TrimSpace(live) != "" {
			curURL = strings.TrimSpace(live)
		} else if strings.TrimSpace(webURL) != "" {
			curURL = strings.TrimSpace(webURL)
		}
	} else if pg != nil && pg.FinalURL != "" {
		curURL = pg.FinalURL
	}

	bp.mu.Lock()
	bp.mode = mode
	bp.lastActive = time.Now()
	bp.mu.Unlock()

	if mode == browserModeLite {
		bp.unloadWebSession()
		if prev == browserModeWeb && curURL != "" {
			bp.addressInput = curURL
			bp.omnibarEditGen++
			bp.mu.Lock()
			if len(bp.history) == 0 || bp.history[len(bp.history)-1] != curURL {
				bp.history = append(bp.history, curURL)
				bp.historyIdx = len(bp.history) - 1
			}
			bp.mu.Unlock()
			bp.fetchLite(curURL, bp.omnibarEditGen)
		}
		bp.app.scheduleBrowserIdleSweep()
		bp.app.redraw()
		return
	}
	bp.loadInWebMode(curURL)
	bp.app.scheduleBrowserIdleSweep()
	bp.app.redraw()
}

// switchToWebURL switches the pane into Web mode and explicitly loads targetURL
// (used by Video Poster Cards' "Play here" button without overwriting targetURL
// with bp.page.FinalURL).
func (bp *browserPane) switchToWebURL(targetURL string) {
	targetURL = strings.TrimSpace(targetURL)
	if targetURL == "" {
		bp.setMode(browserModeWeb)
		return
	}
	resolved, _ := bp.newClient().ResolveInput(targetURL)
	if resolved != "" {
		targetURL = resolved
	}
	bp.addressInput = targetURL
	bp.omnibarEditGen++
	bp.mu.Lock()
	bp.mode = browserModeWeb
	bp.webURL = targetURL
	bp.lastActive = time.Now()
	if bp.historyIdx < len(bp.history)-1 {
		bp.history = bp.history[:bp.historyIdx+1]
	}
	if len(bp.history) == 0 || bp.history[len(bp.history)-1] != targetURL {
		bp.history = append(bp.history, targetURL)
		bp.historyIdx = len(bp.history) - 1
	}
	bp.mu.Unlock()
	bp.loadInWebMode(targetURL)
	bp.app.scheduleBrowserIdleSweep()
	bp.app.redraw()
}

func (bp *browserPane) loadInWebMode(rawInput string) {
	bp.mu.Lock()
	bp.lastActive = time.Now()
	bp.loadErr = ""
	bp.mu.Unlock()

	targetURL := strings.TrimSpace(rawInput)
	if targetURL != "" {
		if resolved, _ := bp.newClient().ResolveInput(targetURL); resolved != "" {
			targetURL = resolved
		}
		bp.addressInput = targetURL
		bp.omnibarEditGen++
		bp.mu.Lock()
		bp.webURL = targetURL
		bp.mu.Unlock()
	}

	if !webhost.Supported() {
		bp.mu.Lock()
		bp.webUnsupported = true
		bp.mu.Unlock()
		return
	}
	bp.app.enforceWebSessionCap(bp)
	bp.mu.Lock()
	sess := bp.webSession
	bp.mu.Unlock()
	if sess == nil {
		created, err := webhost.NewSession(true)
		if err != nil {
			bp.mu.Lock()
			bp.webUnsupported = true
			bp.loadErr = err.Error()
			bp.mu.Unlock()
			return
		}
		bp.mu.Lock()
		bp.webSession = created
		bp.webUnsupported = false
		bp.webHidden = false
		sess = created
		bp.mu.Unlock()
	}
	if targetURL != "" {
		if err := sess.LoadURL(targetURL); err != nil {
			bp.mu.Lock()
			bp.loadErr = err.Error()
			bp.mu.Unlock()
		}
	}
}

func (bp *browserPane) unloadWebSession() {
	bp.mu.Lock()
	sess := bp.webSession
	bp.webSession = nil
	bp.webHidden = false
	bp.mu.Unlock()
	if sess != nil {
		_ = sess.Close()
	}
}

func (bp *browserPane) close() {
	bp.mu.Lock()
	cancel := bp.cancel
	bp.cancel = nil
	thumbs := bp.thumbs
	bp.thumbs = nil
	bp.thumbOrder = nil
	bp.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, th := range thumbs {
		if th != nil && th.bitmap != nil {
			th.bitmap.ReleasePixels()
		}
	}
	bp.unloadWebSession()
	if bp.readerEl != nil {
		bp.readerEl.Editor.Close()
		bp.readerEl = nil
	}
	bp.readerEngine = nil
}

// clipToVault writes the current Lite Reader page as a clean YAML-frontmatter
// Markdown note inside Toolkit.Browser.ClipFolder of the active vault using
// os.OpenRoot containment and atomic non-replacing creation.
func (bp *browserPane) clipToVault() (string, error) {
	bp.mu.Lock()
	pg := bp.page
	bp.mu.Unlock()
	if pg == nil {
		return "", fmt.Errorf("browser: no page to clip")
	}
	vaultRoot := bp.app.activeVaultRoot()
	if vaultRoot == "" {
		return "", fmt.Errorf("browser: no mounted vault")
	}
	rawFolder := strings.TrimSpace(bp.app.Product.Toolkit.Browser.ClipFolder)
	var folder string
	if rawFolder == "" {
		folder = appsettings.DefaultBrowserClipFolder
	} else {
		norm, ok := appsettings.NormalizeBrowserClipFolder(rawFolder)
		if !ok || !appsettings.ValidBrowserClipFolder(norm) {
			return "", fmt.Errorf("browser: invalid clip folder %q", rawFolder)
		}
		folder = norm
	}
	canonVault := vaultRoot
	if eval, err := filepath.EvalSymlinks(vaultRoot); err == nil {
		canonVault = eval
	}
	root, err := os.OpenRoot(canonVault)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()

	clipRelDir := filepath.FromSlash(folder)
	if err := root.MkdirAll(clipRelDir, 0o755); err != nil {
		return "", err
	}

	content := []byte(litebrowser.FormatClipMarkdown(pg))
	baseName := sanitizeClipFilename(pg.Title)

	// Stage content into a unique temporary file inside clipRelDir first, then
	// hard-link atomically without replacing existing files, retrying ONLY on os.ErrExist.
	tmpRel := filepath.Join(clipRelDir, fmt.Sprintf(".clip-tmp-%d-%d.md", os.Getpid(), time.Now().UnixNano()))
	tmpFile, err := root.OpenFile(tmpRel, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", err
	}
	_, werr := tmpFile.Write(content)
	serr := tmpFile.Sync()
	cerr := tmpFile.Close()
	defer func() { _ = root.Remove(tmpRel) }()
	if werr != nil {
		return "", werr
	}
	if serr != nil {
		return "", serr
	}
	if cerr != nil {
		return "", cerr
	}

	var relDst string
	for i := 1; i <= maxClipRetries; i++ {
		name := baseName + ".md"
		if i >= 2 {
			name = fmt.Sprintf("%s-%d.md", baseName, i)
		}
		cand := filepath.Join(clipRelDir, name)
		lerr := root.Link(tmpRel, cand)
		if lerr == nil {
			relDst = cand
			break
		}
		if errors.Is(lerr, os.ErrExist) {
			continue
		}
		// Fallback for filesystems that do not support hard links: exclusive O_CREATE|O_EXCL write.
		if errors.Is(lerr, errors.ErrUnsupported) {
			f, oerr := root.OpenFile(cand, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
			if oerr == nil {
				_, fwErr := f.Write(content)
				fsErr := f.Sync()
				fcErr := f.Close()
				if fwErr != nil {
					_ = root.Remove(cand)
					return "", fwErr
				}
				if fsErr != nil {
					_ = root.Remove(cand)
					return "", fsErr
				}
				if fcErr != nil {
					_ = root.Remove(cand)
					return "", fcErr
				}
				relDst = cand
				break
			}
			if errors.Is(oerr, os.ErrExist) {
				continue
			}
			return "", oerr
		}
		return "", lerr
	}
	if relDst == "" {
		return "", fmt.Errorf("browser: clip filename retries exhausted")
	}

	dst := filepath.Join(canonVault, relDst)
	if bp.app.vault != nil && bp.app.vault.index != nil {
		_ = bp.app.vault.index.IndexFile(dst)
		bp.app.bumpVaultState()
	}
	if bp.app.Notices != nil {
		bp.app.Notices.Post(Notice{
			ID:      "browser.clipped",
			Kind:    NoticeInfo,
			Title:   locales.BrowserClippedNotice(),
			Timeout: 4 * time.Second,
		})
	}
	return dst, nil
}

func sanitizeClipFilename(title string) string {
	s := strings.TrimSpace(title)
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\x00', '\n', '\r':
			return '-'
		default:
			return r
		}
	}, s)
	s = strings.Trim(s, ". -")
	if s == "" {
		return "clip"
	}
	if len(s) > 80 {
		s = strings.TrimSpace(s[:80])
	}
	return s
}

// OpenBrowser opens a new Lite Browser pane on the Desk, optionally loading initialURL.
func (a *AppState) OpenBrowser(initialURL string, splitBeside bool) (workspace.PageID, error) {
	return a.openBrowserWithAxis(initialURL, splitBeside, workspace.AxisHorizontal)
}

func (a *AppState) openBrowserWithAxis(initialURL string, splitBeside bool, axis workspace.SplitAxis) (workspace.PageID, error) {
	if a == nil || a.Workspace == nil {
		return 0, fmt.Errorf("window: workspace unavailable")
	}
	if !a.Product.Toolkit.Browser.Normalized().Enabled {
		return 0, fmt.Errorf("window: browser disabled")
	}
	bp := &browserPane{
		app:          a,
		mode:         browserModeLite,
		addressInput: strings.TrimSpace(initialURL),
		historyIdx:   -1,
		focusAddress: strings.TrimSpace(initialURL) == "",
		lastActive:   time.Now(),
	}
	pageID, err := a.openCustomDeskPageAxis(bp, splitBeside, axis)
	if err != nil {
		return 0, err
	}
	bp.pageID = pageID
	if a.browsers == nil {
		a.browsers = map[workspace.PageID]*browserPane{}
	}
	a.browsers[pageID] = bp
	if strings.TrimSpace(initialURL) != "" {
		bp.navigate(initialURL)
	}
	a.refreshShell()
	a.redraw()
	return pageID, nil
}

func (a *AppState) enforceWebSessionCap(keep *browserPane) {
	var active []*browserPane
	for _, bp := range a.browsers {
		if bp == keep {
			continue
		}
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		bp.mu.Unlock()
		if hasWeb {
			active = append(active, bp)
		}
	}
	for len(active) >= maxLiveWebSessions {
		oldestIdx := 0
		for i := 1; i < len(active); i++ {
			if active[i].lastActive.Before(active[oldestIdx].lastActive) {
				oldestIdx = i
			}
		}
		victim := active[oldestIdx]
		victim.mu.Lock()
		victim.mode = browserModeLite
		victim.mu.Unlock()
		victim.unloadWebSession()
		active = append(active[:oldestIdx], active[oldestIdx+1:]...)
	}
}

func (a *AppState) browserIdleCutoff() time.Duration {
	if a == nil {
		return time.Duration(appsettings.DefaultBrowserIdleUnloadMinutes) * time.Minute
	}
	mins := a.Product.Toolkit.Browser.Normalized().IdleUnloadMinutes
	if mins <= 0 {
		mins = appsettings.DefaultBrowserIdleUnloadMinutes
	}
	return time.Duration(mins) * time.Minute
}

func (a *AppState) browserVisiblePages() map[workspace.PageID]bool {
	vis := map[workspace.PageID]bool{}
	if a == nil || a.Workspace == nil || a.Shell == nil || !a.Shell.OnDesk() {
		return vis
	}
	visibleCols := a.visibleDeskColumns()
	for _, col := range a.Workspace.Columns() {
		if visibleCols[col.ID] {
			vis[col.Page.ID] = true
		}
	}
	return vis
}

func (a *AppState) sweepIdleWebSessions(now time.Time) {
	if a == nil || len(a.browsers) == 0 {
		return
	}
	cutoff := a.browserIdleCutoff()
	visiblePages := a.browserVisiblePages()
	unloadedAny := false
	for id, bp := range a.browsers {
		if visiblePages[id] {
			bp.mu.Lock()
			bp.lastActive = now
			bp.mu.Unlock()
			continue
		}
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		idle := hasWeb && !bp.lastActive.IsZero() && now.Sub(bp.lastActive) >= cutoff
		if idle {
			bp.mode = browserModeLite
		}
		bp.mu.Unlock()
		if idle {
			bp.unloadWebSession()
			unloadedAny = true
		}
	}
	if unloadedAny {
		a.scheduleBrowserIdleSweep()
	}
}

// scheduleBrowserIdleSweep arms a single timer for the earliest hidden WebKit
// tab's idle-unload deadline so inactive Web sessions are reclaimed even while
// the app is completely idle with no frames being drawn.
func (a *AppState) scheduleBrowserIdleSweep() {
	if a == nil || a.closing.Load() {
		return
	}
	cutoff := a.browserIdleCutoff()
	visiblePages := a.browserVisiblePages()
	now := time.Now()
	var earliest time.Time
	for id, bp := range a.browsers {
		if visiblePages[id] {
			continue
		}
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		last := bp.lastActive
		bp.mu.Unlock()
		if !hasWeb {
			continue
		}
		if last.IsZero() {
			last = now
		}
		deadline := last.Add(cutoff)
		if earliest.IsZero() || deadline.Before(earliest) {
			earliest = deadline
		}
	}

	a.browserIdleMu.Lock()
	if a.browserIdleTimer != nil {
		a.browserIdleTimer.Stop()
		a.browserIdleTimer = nil
	}
	if !earliest.IsZero() && !a.closing.Load() {
		delay := earliest.Sub(now)
		if delay < 20*time.Millisecond {
			delay = 20 * time.Millisecond
		}
		a.browserIdleTimer = time.AfterFunc(delay, func() {
			if a.closing.Load() {
				return
			}
			a.wakeNonBlocking()
		})
	}
	a.browserIdleMu.Unlock()
}

func (a *AppState) stopBrowserIdleTimer() {
	if a == nil {
		return
	}
	a.browserIdleMu.Lock()
	if a.browserIdleTimer != nil {
		a.browserIdleTimer.Stop()
		a.browserIdleTimer = nil
	}
	a.browserIdleMu.Unlock()
}

func (a *AppState) clearBrowserData() {
	if a == nil {
		return
	}
	for _, bp := range a.browsers {
		bp.unloadWebSession()
	}
	a.stopBrowserIdleTimer()
}

func (a *AppState) closeBrowsers() {
	if a == nil {
		return
	}
	a.stopBrowserIdleTimer()
	for id, bp := range a.browsers {
		bp.close()
		delete(a.browsers, id)
	}
}

func (a *AppState) browserOverlayActive() bool {
	if a == nil || a.Shell == nil {
		return false
	}
	return a.Shell.ModalOpen ||
		a.linkPopoverOpen() ||
		a.imageInspectorOpen() ||
		a.Shell.GraphShown() ||
		a.Shell.InfoShown() ||
		!a.Shell.OnDesk() ||
		a.Shell.DeskDragActive()
}

func (a *AppState) syncWebSessionVisibility() {
	if a == nil || len(a.browsers) == 0 {
		return
	}
	hideAll := a.browserOverlayActive()
	visibleCols := a.visibleDeskColumns()
	for id, bp := range a.browsers {
		bp.mu.Lock()
		ws := bp.webSession
		prevHidden := bp.webHidden
		bp.mu.Unlock()
		if ws == nil {
			continue
		}
		isVisible := !hideAll
		if isVisible {
			found := false
			for _, col := range a.Workspace.Columns() {
				if col.Page.ID == id && visibleCols[col.ID] {
					found = true
					break
				}
			}
			isVisible = found
		}
		wantHidden := !isVisible
		if wantHidden != prevHidden {
			_ = ws.SetHidden(wantHidden)
			bp.mu.Lock()
			bp.webHidden = wantHidden
			bp.mu.Unlock()
			if wantHidden {
				a.scheduleBrowserIdleSweep()
			}
		}
	}
}

func (a *AppState) browserPaneView(c *ui.Context, pg shell.Page, frame shell.PaneFrame) bool {
	pageID, ok := pageOf(pg.ID)
	if !ok {
		return false
	}
	bp, ok := a.browsers[pageID]
	if !ok || bp == nil {
		return false
	}
	semantic := frame.Theme
	scale := frame.UIFontSize
	if scale <= 0 {
		scale = theme.DefaultUIFontSize
	}
	k := scale / theme.DefaultUIFontSize
	animate := components.MotionEnabled(c, a.Shell.Appearance.Motion)

	if frame.Focus && c.Shortcut(ui.Cmd, ui.KeyL) {
		bp.focusAddress = true
	}

	bp.drainFetchResult()

	bp.mu.Lock()
	mode := bp.mode
	loading := bp.loading
	loadErr := bp.loadErr
	curPage := bp.page
	canBack := bp.historyIdx > 0
	canForward := bp.historyIdx >= 0 && bp.historyIdx+1 < len(bp.history)
	ws := bp.webSession
	webUnsupported := bp.webUnsupported
	if a.Shell != nil && a.Shell.OnDesk() {
		bp.lastActive = c.Now()
	}
	bp.mu.Unlock()

	ui.Column(c.Key("browser-pane-" + pg.Column)).Fill().Background(semantic.Surface.Page).Children(func() {
		a.browserAddressBar(c, bp, pg.Column, semantic, k, animate, mode, canBack, canForward, curPage)
		components.HorizontalDivider(c, semantic, components.VariantDivider)

		if mode == browserModeWeb {
			a.browserWebBody(c, bp, pg.Column, semantic, k, animate, ws, webUnsupported, loadErr)
			return
		}
		a.browserLiteBody(c, bp, pg.Column, frame, semantic, k, animate, loading, loadErr, curPage)
	})
	return true
}

func (a *AppState) browserAddressBar(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	semantic theme.Theme,
	k float32,
	animate bool,
	mode string,
	canBack, canForward bool,
	curPage *litebrowser.Page,
) {
	ui.Row(c.Key("br-bar-" + colKey)).WidthPercent(100).Height(36*k).Shrink(0).
		PaddingX(8*k).Gap(4*k).AlignItems(ui.Center).Background(semantic.Surface.Elevated).Children(func() {
		components.IconButton{
			Key: "br-back-" + colKey, Label: locales.BrowserBack(), Tooltip: locales.BrowserBack(),
			Icon: components.IconBack.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canBack && mode == browserModeLite,
			Animate: animate, Action: bp.goBack,
		}.View(c, semantic)

		components.IconButton{
			Key: "br-fwd-" + colKey, Label: locales.BrowserForward(), Tooltip: locales.BrowserForward(),
			Icon: components.IconChevronRight.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canForward && mode == browserModeLite,
			Animate: animate, Action: bp.goForward,
		}.View(c, semantic)

		components.IconButton{
			Key: "br-reload-" + colKey, Label: locales.BrowserReload(), Tooltip: locales.BrowserReload(),
			Icon: components.IconRefresh.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate, Action: bp.reload,
		}.View(c, semantic)

		ui.Row(c.Key("br-url-box-" + colKey)).Grow(1).MinWidth(0).Height(26*k).
			PaddingX(8*k).AlignItems(ui.Center).Radius(6*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			beforeInput := bp.addressInput
			in := ui.TextInputBase(c.Key("br-url-in-"+colKey), &bp.addressInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.BrowserAddressPlaceholder()).
				Label(locales.BrowserAddressPlaceholder())
			if bp.addressInput != beforeInput {
				bp.omnibarEditGen++
			}
			in.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEnter {
					bp.addressInput = key.Text()
					bp.navigate(bp.addressInput)
					return true
				}
				return false
			})
			if in.Submitted() {
				bp.navigate(bp.addressInput)
			}
			if bp.focusAddress {
				bp.focusAddress = false
				in.Focus()
			}
		})

		// [Lite | Web] pill
		ui.Row(c.Key("br-mode-pill-" + colKey)).Height(24*k).Padding(2*k).Gap(2*k).Radius(6*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).AlignItems(ui.Center).Shrink(0).Children(func() {
			liteStyle := components.SubtleButton
			webStyle := components.SubtleButton
			if mode == browserModeLite {
				liteStyle = components.PrimaryButton
			} else {
				webStyle = components.PrimaryButton
			}
			components.Button{
				Key: "br-mode-lite-" + colKey, Label: locales.BrowserModeLite(),
				Style: liteStyle, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeLite) },
			}.View(c, semantic)
			components.Button{
				Key: "br-mode-web-" + colKey, Label: locales.BrowserModeWeb(),
				Style: webStyle, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})

		if mode == browserModeLite && curPage != nil && len(curPage.TOC) > 0 {
			components.IconButton{
				Key: "br-toc-" + colKey, Label: locales.BrowserTOC(), Tooltip: locales.BrowserTOC(),
				Icon: components.IconList.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
				IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate,
				Action: func() { bp.tocOpen = !bp.tocOpen },
			}.View(c, semantic)
		}

		components.Button{
			Key: "br-clip-" + colKey, Label: locales.BrowserClip(),
			Style: components.SubtleButton, Size: components.CompactButton,
			Disabled: curPage == nil, Animate: animate,
			Action: func() {
				if _, err := bp.clipToVault(); err != nil {
					a.fail(locales.CouldntSaveFile(), err)
				}
			},
		}.View(c, semantic)

		components.IconButton{
			Key: "br-ext-" + colKey, Label: locales.BrowserOpenExternal(), Tooltip: locales.BrowserOpenExternal(),
			Icon: components.IconExport.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Animate: animate,
			Action: func() {
				if u := bp.currentURL(); u != "" {
					a.openExternalURL(u)
				}
			},
		}.View(c, semantic)
	})
}

func (a *AppState) browserWebBody(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	semantic theme.Theme,
	k float32,
	animate bool,
	ws webhost.Session,
	unsupported bool,
	loadErr string,
) {
	if unsupported || ws == nil {
		ui.Column(c.Key("br-web-unavail-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(12*k).Padding(24*k).Children(func() {
			ui.Text(c, locales.BrowserWebKitUnsupported()).Font(theme.UIFontFamily).
				FontSize(13 * k).TextColor(semantic.Text.Muted)
			if loadErr != "" {
				ui.Text(c, loadErr).Font(theme.UIFontFamily).FontSize(12 * k).TextColor(semantic.Text.Muted)
			}
			components.Button{
				Key: "br-web-ext-" + colKey, Label: locales.BrowserOpenExternal(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() {
					if u := bp.currentURL(); u != "" {
						a.openExternalURL(u)
					}
				},
			}.View(c, semantic)
		})
		return
	}
	if loadErr != "" {
		ui.Row(c.Key("br-web-err-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserLoadError()).Font(theme.UIFontFamily).FontSize(12 * k).
				FontWeight(600).TextColor(semantic.Text.Heading).Shrink(0)
			ui.Text(c, loadErr).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}
	hide := a.browserOverlayActive()
	if hide != bp.webHidden {
		_ = ws.SetHidden(hide)
		bp.mu.Lock()
		bp.webHidden = hide
		bp.mu.Unlock()
		if hide {
			a.scheduleBrowserIdleSweep()
		}
	}
	ui.NativeView(c.Key("br-native-web-"+colKey), ws).WidthPercent(100).Grow(1).MinHeight(0)
}

func (a *AppState) browserLiteBody(
	c *ui.Context,
	bp *browserPane,
	colKey string,
	frame shell.PaneFrame,
	semantic theme.Theme,
	k float32,
	animate bool,
	loading bool,
	loadErr string,
	curPage *litebrowser.Page,
) {
	cfg := a.Product.Toolkit.Browser.Normalized()
	if loading && curPage == nil {
		ui.Column(c.Key("br-loading-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, locales.BrowserLoading()).Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		return
	}
	if loadErr != "" && curPage == nil {
		ui.Column(c.Key("br-err-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Gap(8*k).Padding(24*k).Children(func() {
			ui.Text(c, locales.BrowserLoadError()).Font(theme.UIFontFamily).FontSize(14 * k).FontWeight(600).TextColor(semantic.Text.Heading)
			ui.Text(c, loadErr).Font(theme.UIFontFamily).FontSize(12 * k).TextColor(semantic.Text.Muted)
			components.Button{
				Key: "br-err-web-" + colKey, Label: locales.BrowserSwitchToWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})
		return
	}
	if curPage == nil {
		ui.Column(c.Key("br-empty-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
			AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Text(c, locales.BrowserAddressPlaceholder()).Font(theme.UIFontFamily).FontSize(13 * k).TextColor(semantic.Text.Muted)
		})
		return
	}

	if curPage.NeedsJS && cfg.SuggestWebForJS {
		ui.Row(c.Key("br-js-banner-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserNeedsJSBanner()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-js-switch-" + colKey, Label: locales.BrowserSwitchToWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.setMode(browserModeWeb) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}

	if len(curPage.Videos) > 0 {
		ui.Column(c.Key("br-videos-" + colKey)).WidthPercent(100).Padding(8*k, 16*k, 8*k, 16*k).
			Gap(6*k).Shrink(0).Children(func() {
			for i, v := range curPage.Videos {
				vid := v
				ui.Row(c.Key(fmt.Sprintf("br-vid-%s-%d", colKey, i))).WidthPercent(100).
					Padding(8*k, 12*k, 8*k, 12*k).Gap(10*k).AlignItems(ui.Center).Radius(8*k).
					Background(semantic.Surface.Elevated).Border(1, semantic.Border.Variant).Children(func() {
					if thumbURL := strings.TrimSpace(vid.ThumbnailURL); thumbURL != "" && cfg.Images != appsettings.BrowserImagesOff {
						bm, isLoading, _ := bp.thumbState(thumbURL, cfg.Images == appsettings.BrowserImagesAuto)
						if bm != nil {
							ui.Box(c.Key(fmt.Sprintf("br-vid-thumb-%s-%d", colKey, i))).Size(96*k, 54*k).
								Radius(6*k).Clip().Shrink(0).Background(semantic.Surface.Inset).Children(func() {
								ui.Image(c, bm).WidthPercent(100).HeightPercent(100).Fit(ui.Cover)
							})
						} else if cfg.Images == appsettings.BrowserImagesClick && !isLoading {
							tb := ui.ButtonBase(c.Key(fmt.Sprintf("br-vid-thumb-btn-%s-%d", colKey, i))).
								Size(96*k, 54*k).Radius(6*k).Shrink(0).
								AlignItems(ui.Center).Justify(ui.Center).
								Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
								FocusRing(false).KeepFocus().Label(locales.BrowserVideoPlayHere())
							if tb.Clicked() {
								bp.requestThumb(thumbURL)
							}
							tb.Children(func() {
								ui.Icon(c, components.IconGlobe.SVG()).FontSize(16 * k).TextColor(semantic.Icon.Muted)
							})
						}
					}
					label := strings.TrimSpace(vid.Title)
					if label == "" {
						label = vid.WatchURL
					}
					ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
						FontWeight(500).TextColor(semantic.Text.Default).Grow(1).MinWidth(0).SingleLine()
					components.Button{
						Key: fmt.Sprintf("br-vid-play-%s-%d", colKey, i), Label: locales.BrowserVideoPlayHere(),
						Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
						Action: func() {
							target := vid.WatchURL
							if target == "" {
								target = vid.EmbedURL
							}
							if cfg.WebEscalation == appsettings.BrowserEscalationSystem {
								a.openExternalURL(target)
								return
							}
							bp.switchToWebURL(target)
						},
					}.View(c, semantic)
					components.Button{
						Key: fmt.Sprintf("br-vid-ext-%s-%d", colKey, i), Label: locales.BrowserVideoOpenExternal(),
						Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
						Action: func() {
							target := vid.WatchURL
							if target == "" {
								target = vid.EmbedURL
							}
							a.openExternalURL(target)
						},
					}.View(c, semantic)
				})
			}
		})
	}

	ui.Row(c.Key("br-content-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).Children(func() {
		if bp.tocOpen && len(curPage.TOC) > 0 {
			ui.Column(c.Key("br-toc-side-" + colKey)).Width(200*k).FillHeight().Shrink(0).
				Padding(10*k).Gap(4*k).Background(semantic.Surface.Elevated).Children(func() {
				ui.Text(c, locales.BrowserTOC()).Font(theme.UIFontFamily).FontSize(11.5 * k).
					FontWeight(600).TextColor(semantic.Text.Muted).SingleLine()
				for i, item := range curPage.TOC {
					heading := item.Title
					indent := float32(max(0, item.Level-1)) * 10 * k
					rowBtn := ui.ButtonBase(c.Key(fmt.Sprintf("br-toc-i-%s-%d", colKey, i))).
						WidthPercent(100).Padding(3*k, 6*k, 3*k, 6*k+indent).Radius(5*k).
						FocusRing(false).KeepFocus().Label(heading)
					if rowBtn.Clicked() && bp.readerEl != nil {
						bp.readerEl.ScrollToHeadingStatus(heading)
					}
					rowBtn.Children(func() {
						ui.Text(c, heading).Font(theme.UIFontFamily).FontSize(12 * k).
							TextColor(semantic.Text.Default).SingleLine()
					})
				}
			})
			components.VerticalDivider(c, semantic)
		}

		bp.ensureReaderElement(curPage.Markdown, curPage.FinalURL)
		if bp.readerEl != nil {
			el := bp.readerEl
			el.ReadOnlyReader = true
			el.Theme = semantic
			el.Prose = a.Shell.Settings.Prose()
			el.UIFontSize = k * theme.DefaultUIFontSize
			el.CodeLineNumbers = a.Product.CodeLineNumbers
			el.Top = 20 * k
			el.Bottom = 48 * k
			el.LayoutWidth = max(240, frame.Width)
			if bp.tocOpen && len(curPage.TOC) > 0 {
				el.LayoutWidth = max(200, el.LayoutWidth-200*k)
			}
			measure := min(float32(680), max(240, el.LayoutWidth-48*k))
			el.Inset = max(20*k, (el.LayoutWidth-measure)/2)
			ui.Box(c.Key("br-reader-" + colKey)).Grow(1).MinWidth(0).FillHeight().Clip().Children(func() {
				el.View(c)
			})
		}
	})
}

func (bp *browserPane) ensureReaderElement(mdText, baseRaw string) {
	if bp.readerEl != nil && bp.readerMarkdown == mdText {
		return
	}
	parsed, err := markdown.ParseDocument([]byte(mdText))
	if err != nil || parsed == nil || parsed.Snapshot == nil {
		return
	}
	if bp.readerEl != nil {
		bp.readerEl.Editor.Close()
		bp.readerEl = nil
	}
	eng := engine.New(parsed.Snapshot, bp.app.Product.Program, engine.Options{})
	bp.app.nextView++
	ed := page.NewEditor(eng, bp.app.nextView)
	el := page.NewElement(ed)
	el.ReadOnlyReader = true
	el.OnFollowLink = func(click page.LinkClick) {
		target := strings.TrimSpace(click.URL)
		if target == "" {
			target = strings.TrimSpace(click.Target)
		}
		if target == "" {
			return
		}
		if strings.HasPrefix(target, "#") {
			el.ScrollToHeadingStatus(strings.TrimPrefix(target, "#"))
			return
		}
		if base, err := url.Parse(baseRaw); err == nil {
			if ref, rerr := url.Parse(target); rerr == nil {
				target = base.ResolveReference(ref).String()
			}
		}
		bp.navigate(target)
	}
	bp.readerEngine = eng
	bp.readerEl = el
	bp.readerMarkdown = mdText
}

func (bp *browserPane) thumbState(thumbURL string, autoFetch bool) (*ui.Bitmap, bool, bool) {
	u := strings.TrimSpace(thumbURL)
	if u == "" {
		return nil, false, false
	}
	bp.mu.Lock()
	th := bp.thumbs[u]
	if th != nil {
		bm, loading, failed := th.bitmap, th.loading, th.failed
		bp.mu.Unlock()
		return bm, loading, failed
	}
	bp.mu.Unlock()
	if autoFetch {
		bp.requestThumb(u)
		return nil, true, false
	}
	return nil, false, false
}

func (bp *browserPane) requestThumb(thumbURL string) {
	u := strings.TrimSpace(thumbURL)
	parsed, err := url.Parse(u)
	if err != nil || (strings.ToLower(parsed.Scheme) != "http" && strings.ToLower(parsed.Scheme) != "https") {
		return
	}
	bp.mu.Lock()
	if bp.thumbs == nil {
		bp.thumbs = map[string]*browserThumb{}
	}
	if _, exists := bp.thumbs[u]; exists {
		bp.mu.Unlock()
		return
	}
	for len(bp.thumbOrder) >= maxBrowserThumbCache {
		oldest := bp.thumbOrder[0]
		bp.thumbOrder = bp.thumbOrder[1:]
		if prev := bp.thumbs[oldest]; prev != nil && prev.bitmap != nil {
			prev.bitmap.ReleasePixels()
		}
		delete(bp.thumbs, oldest)
	}
	entry := &browserThumb{loading: true}
	bp.thumbs[u] = entry
	bp.thumbOrder = append(bp.thumbOrder, u)
	transport := bp.app.browserTransport
	bp.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), browserThumbTimeout)
		defer cancel()
		hc := &http.Client{Timeout: browserThumbTimeout, Transport: transport}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if rerr != nil {
			bp.finishThumb(u, nil)
			return
		}
		resp, derr := hc.Do(req)
		if derr != nil || resp == nil {
			bp.finishThumb(u, nil)
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			bp.finishThumb(u, nil)
			return
		}
		raw, ierr := io.ReadAll(io.LimitReader(resp.Body, maxBrowserThumbBytes+1))
		if ierr != nil || len(raw) == 0 || len(raw) > maxBrowserThumbBytes {
			bp.finishThumb(u, nil)
			return
		}
		bm, berr := ui.DecodeBitmapScaled(raw, 320)
		if berr != nil {
			bp.finishThumb(u, nil)
			return
		}
		bp.finishThumb(u, bm)
	}()
}

func (bp *browserPane) finishThumb(thumbURL string, bm *ui.Bitmap) {
	bp.mu.Lock()
	th := bp.thumbs[thumbURL]
	if th == nil {
		bp.mu.Unlock()
		if bm != nil {
			bm.ReleasePixels()
		}
		return
	}
	th.loading = false
	th.bitmap = bm
	th.failed = bm == nil
	bp.mu.Unlock()
	if bp.app != nil {
		bp.app.wakeNonBlocking()
	}
}
