package window

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/engine"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	browserModeLite         = "lite"
	browserModeWeb          = "web"
	maxLiveWebSessions      = 3
	maxWarmWebSessions      = 2
	warmWebIdleCutoff       = 90 * time.Second
	browserNavDedupWindow   = 250 * time.Millisecond
	webProgressPollInterval = 100 * time.Millisecond
	webIdlePollInterval     = 400 * time.Millisecond
	maxClipRetries          = 1000
	maxBrowserThumbCache    = 16
	maxBrowserThumbBytes    = 2 << 20 // 2 MB cap per video poster thumbnail
	browserThumbTimeout     = 8 * time.Second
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
	app    *AppState
	pageID workspace.PageID
	mu     sync.Mutex
	mode   string
	// addressInput is owned exclusively by the UI thread (read/written by ui.TextInputBase).
	addressInput   string
	addressFocused bool
	omnibarEditGen uint64
	focusAddress   bool
	lastNavInput   string
	lastNavAt      time.Time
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

	// Live or warm-hidden WKWebView session & single-writer overlay placement state.
	webSession          webhost.Session
	webSessionEphemeral bool
	webSnapSeq          uint64
	warmHiddenAt        time.Time
	webURL              string
	webTitle            string
	webProgress         float64
	webLoading          bool
	webCanBack          bool
	webCanForward       bool
	webSecure           bool
	webErr              string
	hostWindow          *mygo.Window
	hostGeneration      uint64
	hostBound           bool
	placed              bool
	placement           webPlacement
	webUnsupported      bool
	frameRect           ui.Rect
	drawnRect           ui.Rect
	drawnClip           ui.Rect
	frameSeenGen        uint64
	frameThemeDark      bool
	frameBgRGB          uint32
	lastActive          time.Time

	// Persistent login, private mode, and Lite auth-wall state.
	privateMode          bool
	lastRequestedURL     string
	dismissedAuthDomains map[string]bool
	authReturnURL        string
	authStartLoadGen     uint64
	waitingAuthPanel     bool
	authReturning        bool
	authRetriedURL       string
	authRetryFailed      bool

	thumbs     map[string]*browserThumb
	thumbOrder []string
}

func (bp *browserPane) Title() string {
	bp.mu.Lock()
	mode := bp.mode
	ws := bp.webSession
	pg := bp.page
	webTitle := bp.webTitle
	webURL := bp.webURL
	var histURL string
	if bp.historyIdx >= 0 && bp.historyIdx < len(bp.history) {
		histURL = bp.history[bp.historyIdx]
	}
	bp.mu.Unlock()
	if mode == browserModeWeb {
		if strings.TrimSpace(webTitle) != "" {
			return strings.TrimSpace(webTitle)
		}
		if ws != nil {
			if t, err := ws.Title(); err == nil && strings.TrimSpace(t) != "" {
				return strings.TrimSpace(t)
			}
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
	bp.mu.Lock()
	isPrivate := bp.privateMode
	bp.mu.Unlock()

	lbCfg := litebrowser.Config{
		SearchEngine:   searchEngine,
		PreferMarkdown: &preferMD,
		Transport:      bp.app.browserTransport,
		AllowedRoots:   allowedRoots,
	}
	if !isPrivate && cfg.RememberLogins && cfg.ShareCookiesWithLite {
		lbCfg.CookieProvider = bp.app.webCookieProvider()
		lbCfg.UseAuthCookies = true
		lbCfg.PersistSetCookies = true
		lbCfg.SafariUserAgent = bp.app.safariUserAgent()
	}
	return litebrowser.NewClient(lbCfg)
}

func (bp *browserPane) navigate(input string) {
	input = strings.TrimSpace(input)
	if input == "" {
		return
	}
	now := time.Now()
	bp.mu.Lock()
	if bp.lastNavInput == input && !bp.lastNavAt.IsZero() && now.Sub(bp.lastNavAt) < browserNavDedupWindow {
		bp.mu.Unlock()
		return
	}
	bp.lastNavInput = input
	bp.lastNavAt = now
	bp.lastActive = now
	bp.authReturning = false
	bp.authRetryFailed = false
	bp.authRetriedURL = ""
	if bp.historyIdx < len(bp.history)-1 {
		bp.history = bp.history[:bp.historyIdx+1]
	}
	if len(bp.history) == 0 || bp.history[len(bp.history)-1] != input {
		bp.history = append(bp.history, input)
		bp.historyIdx = len(bp.history) - 1
	}
	mode := bp.mode
	bp.mu.Unlock()

	bp.addressInput = input
	bp.omnibarEditGen++
	editGen := bp.omnibarEditGen

	if mode == browserModeWeb {
		bp.loadInWebMode(input, true)
		return
	}
	bp.fetchLite(input, editGen)
}

func (bp *browserPane) fetchLite(input string, editGen uint64) {
	client := bp.newClient()
	requestedURL := strings.TrimSpace(input)
	if resolved, _ := client.ResolveInput(requestedURL); resolved != "" {
		requestedURL = resolved
	}

	bp.mu.Lock()
	if bp.cancel != nil {
		bp.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	bp.cancel = cancel
	bp.loadGen++
	gen := bp.loadGen
	bp.lastRequestedURL = requestedURL
	bp.loading = true
	bp.loadErr = ""
	bp.pendingResult = nil
	bp.mu.Unlock()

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
			bp.authReturning = false
		} else if pg != nil {
			bp.page = pg
			bp.loadErr = ""
			if bp.authReturning {
				bp.authReturning = false
				if pg.AuthRequired {
					bp.authRetryFailed = true
				} else {
					bp.authRetryFailed = false
					bp.authRetriedURL = ""
				}
			}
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
		bp.webErr = ""
		bp.loadErr = ""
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
	now := time.Now()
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
	bp.lastActive = now
	if mode == browserModeLite && ws != nil {
		bp.warmHiddenAt = now
	} else if mode == browserModeWeb {
		bp.warmHiddenAt = time.Time{}
	}
	bp.mu.Unlock()

	if mode == browserModeLite {
		// Retain warm WebView up to warmWebIdleCutoff (90s) and maxWarmWebSessions (2),
		// retiring its overlay and suspending media immediately.
		if ws != nil {
			bp.placeWebSession(webPlacement{})
			bp.app.enforceWarmWebSessionCap(bp)
		}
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
	bp.loadInWebMode(curURL, false)
	bp.app.scheduleBrowserIdleSweep()
	bp.app.redraw()
}

// togglePrivateMode switches between persistent and ephemeral WebKit/Lite cookie modes.
func (bp *browserPane) togglePrivateMode() {
	bp.mu.Lock()
	bp.privateMode = !bp.privateMode
	mode := bp.mode
	bp.mu.Unlock()

	bp.unloadWebSession()
	cur := bp.currentURL()
	if mode == browserModeWeb {
		bp.loadInWebMode(cur, true)
	} else if cur != "" {
		bp.fetchLite(cur, bp.omnibarEditGen)
	}
	bp.app.scheduleBrowserIdleSweep()
	bp.app.redraw()
}

func (bp *browserPane) isAuthDomainDismissed(domain string) bool {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" {
		return false
	}
	bp.mu.Lock()
	defer bp.mu.Unlock()
	return bp.dismissedAuthDomains != nil && bp.dismissedAuthDomains[d]
}

func (bp *browserPane) dismissAuthDomain(domain string) {
	d := strings.ToLower(strings.TrimSpace(domain))
	if d == "" {
		return
	}
	bp.mu.Lock()
	if bp.dismissedAuthDomains == nil {
		bp.dismissedAuthDomains = map[string]bool{}
	}
	bp.dismissedAuthDomains[d] = true
	bp.authRetryFailed = false
	bp.mu.Unlock()
}

func (bp *browserPane) cancelFetch() {
	bp.mu.Lock()
	cancel := bp.cancel
	bp.cancel = nil
	if cancel != nil || bp.loading || bp.pendingResult != nil {
		bp.loadGen++
	}
	bp.loading = false
	bp.pendingResult = nil
	bp.authReturning = false
	bp.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (bp *browserPane) startAuthSignIn(rawURL string) {
	target := strings.TrimSpace(rawURL)
	if target == "" {
		target = bp.currentURL()
	}
	if target == "" {
		return
	}
	bp.mu.Lock()
	isPrivate := bp.privateMode
	returnURL := target
	if bp.lastRequestedURL != "" && (strings.TrimSpace(rawURL) == "" || (bp.page != nil && bp.page.FinalURL == target)) {
		returnURL = bp.lastRequestedURL
	}
	bp.authReturnURL = returnURL
	bp.authStartLoadGen = bp.loadGen
	bp.authRetryFailed = false
	bp.authReturning = false
	bp.mu.Unlock()

	// Private panes and RememberLogins=false never open the persistent AuthPanel;
	// switch directly into ephemeral Web mode instead.
	if isPrivate || !bp.app.Product.Toolkit.Browser.Normalized().RememberLogins {
		bp.switchToWebURL(target)
		return
	}

	err := bp.app.webHostOpenAuthWindow(target)
	if err != nil {
		// Fall back to embedded Web mode when native Sign-In panel is unavailable.
		bp.switchToWebURL(target)
		return
	}
	bp.mu.Lock()
	bp.waitingAuthPanel = true
	bp.mu.Unlock()
	bp.app.authPanelActive = true
	bp.app.authPanelWaitingPane = bp.pageID
	bp.app.authPanelLastPoll = time.Time{}
	bp.app.redraw()
}

// switchToWebURL switches the pane into Web mode and explicitly loads targetURL
// (used by Video Poster Cards' "Play here" button and Auth/Bot banners without
// overwriting targetURL with bp.page.FinalURL).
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
	bp.warmHiddenAt = time.Time{}
	bp.lastActive = time.Now()
	if bp.historyIdx < len(bp.history)-1 {
		bp.history = bp.history[:bp.historyIdx+1]
	}
	if len(bp.history) == 0 || bp.history[len(bp.history)-1] != targetURL {
		bp.history = append(bp.history, targetURL)
		bp.historyIdx = len(bp.history) - 1
	}
	bp.mu.Unlock()
	bp.loadInWebMode(targetURL, true)
	bp.app.scheduleBrowserIdleSweep()
	bp.app.redraw()
}

func (bp *browserPane) loadInWebMode(rawInput string, reloadIfSame bool) {
	bp.mu.Lock()
	bp.lastActive = time.Now()
	bp.warmHiddenAt = time.Time{}
	bp.loadErr = ""
	bp.webErr = ""
	isPrivate := bp.privateMode
	bp.mu.Unlock()

	wantEphemeral := isPrivate || !bp.app.Product.Toolkit.Browser.Normalized().RememberLogins

	targetURL := strings.TrimSpace(rawInput)
	if targetURL != "" {
		if resolved, _ := bp.newClient().ResolveInput(targetURL); resolved != "" {
			targetURL = resolved
		}
		bp.addressInput = targetURL
		bp.omnibarEditGen++
	}

	if !bp.app.webHostSupported() {
		bp.mu.Lock()
		bp.webUnsupported = true
		if targetURL != "" {
			bp.webURL = targetURL
		}
		bp.mu.Unlock()
		return
	}

	bp.mu.Lock()
	sess := bp.webSession
	sessEphemeral := bp.webSessionEphemeral
	prevWebURL := bp.webURL
	bp.mu.Unlock()

	if sess != nil && sessEphemeral != wantEphemeral {
		bp.unloadWebSession()
		sess = nil
	}

	reused := false
	if sess == nil {
		bp.app.enforceWebSessionCap(bp)
		created, err := bp.app.newWebSession(wantEphemeral)
		if err != nil {
			bp.mu.Lock()
			bp.webUnsupported = true
			bp.loadErr = err.Error()
			if targetURL != "" {
				bp.webURL = targetURL
			}
			bp.mu.Unlock()
			return
		}
		bp.mu.Lock()
		bp.webSession = created
		bp.webSessionEphemeral = wantEphemeral
		bp.webUnsupported = false
		sess = created
		bp.mu.Unlock()
		bp.bindWebSession(bp.app.browserWindow(bp.pageID))
	} else {
		reused = true
	}

	if targetURL != "" {
		existingURL := prevWebURL
		if reused {
			if live, err := sess.CurrentURL(); err == nil && strings.TrimSpace(live) != "" {
				existingURL = strings.TrimSpace(live)
			}
		}
		bp.mu.Lock()
		bp.webURL = targetURL
		bp.mu.Unlock()
		if !reused || reloadIfSame || targetURL != existingURL {
			if err := sess.LoadURL(targetURL); err != nil {
				bp.mu.Lock()
				bp.loadErr = err.Error()
				bp.webErr = err.Error()
				bp.mu.Unlock()
			}
		}
	}
}

func (bp *browserPane) unloadWebSession() {
	bp.mu.Lock()
	sess := bp.webSession
	bp.webSession = nil
	bp.webSessionEphemeral = false
	bp.webSnapSeq = 0
	bp.warmHiddenAt = time.Time{}
	bp.hostWindow = nil
	bp.hostBound = false
	bp.placed = false
	bp.placement = webPlacement{}
	bp.webLoading = false
	bp.webProgress = 0
	bp.webCanBack = false
	bp.webCanForward = false
	bp.webSecure = false
	bp.webErr = ""
	bp.webTitle = ""
	bp.mu.Unlock()
	if sess != nil {
		_ = sess.Close()
	}
}

func (bp *browserPane) close() {
	if pop := bp.app.bookmarkPopover; pop != nil && pop.owner == bp {
		bp.app.closeBookmarkPopover()
	}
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
