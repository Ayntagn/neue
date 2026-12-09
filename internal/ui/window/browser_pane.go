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
	webHidden           bool
	webUnsupported      bool
	frameRect           ui.Rect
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
		// suspending media immediately while single-writer reconcile hides its overlay.
		if ws != nil {
			_ = ws.SetMediaSuspended(true)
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
		bp.webHidden = false
		sess = created
		bp.mu.Unlock()
	} else {
		reused = true
		_ = sess.SetMediaSuspended(false)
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
	bp.webHidden = false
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

func isSafeWebPopupURL(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

// openBrowserPopup opens a WebKit popup URL directly in Web mode (without an
// unrequested credentialed Lite fetch), strictly enforcing http(s) schemes and
// propagating the parent pane's privateMode.
func (a *AppState) openBrowserPopup(rawURL string, privateMode bool) (workspace.PageID, error) {
	if a == nil || a.Workspace == nil {
		return 0, fmt.Errorf("window: workspace unavailable")
	}
	if !a.Product.Toolkit.Browser.Normalized().Enabled {
		return 0, fmt.Errorf("window: browser disabled")
	}
	safeURL, ok := isSafeWebPopupURL(rawURL)
	if !ok {
		return 0, fmt.Errorf("window: rejected non-web popup URL")
	}
	bp := &browserPane{
		app:          a,
		mode:         browserModeWeb,
		privateMode:  privateMode,
		addressInput: safeURL,
		webURL:       safeURL,
		history:      []string{safeURL},
		historyIdx:   0,
		lastActive:   time.Now(),
	}
	pageID, err := a.openCustomDeskPageAxis(bp, true, workspace.AxisHorizontal)
	if err != nil {
		return 0, err
	}
	bp.pageID = pageID
	if a.browsers == nil {
		a.browsers = map[workspace.PageID]*browserPane{}
	}
	a.browsers[pageID] = bp
	bp.loadInWebMode(safeURL, true)
	a.scheduleBrowserIdleSweep()
	a.refreshShell()
	a.redraw()
	return pageID, nil
}

// enforceEphemeralBrowserSessions quiesces in-flight Lite fetches and replaces
// any non-ephemeral WebKit sessions when RememberLogins is toggled OFF.
func (a *AppState) enforceEphemeralBrowserSessions() {
	if a == nil {
		return
	}
	a.authPanelWaitingPane = 0
	for _, bp := range a.browsers {
		bp.cancelFetch()
		bp.mu.Lock()
		bp.waitingAuthPanel = false
		hasWeb := bp.webSession != nil
		wasEphemeral := bp.webSessionEphemeral
		mode := bp.mode
		bp.mu.Unlock()
		if hasWeb && !wasEphemeral {
			curURL := bp.currentURL()
			bp.unloadWebSession()
			if mode == browserModeWeb {
				bp.loadInWebMode(curURL, true)
			}
		}
	}
	a.scheduleBrowserIdleSweep()
}

func (a *AppState) cancelAllBrowserFetches() {
	if a == nil {
		return
	}
	for _, bp := range a.browsers {
		bp.cancelFetch()
	}
}

func (a *AppState) enforceWebSessionCap(keep *browserPane) {
	type webCandidate struct {
		bp        *browserPane
		timestamp time.Time
	}
	var warm []webCandidate
	var live []webCandidate
	for _, bp := range a.browsers {
		if bp == keep {
			continue
		}
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		mode := bp.mode
		warmAt := bp.warmHiddenAt
		lastAt := bp.lastActive
		bp.mu.Unlock()
		if !hasWeb {
			continue
		}
		if mode == browserModeLite {
			ts := warmAt
			if ts.IsZero() {
				ts = lastAt
			}
			warm = append(warm, webCandidate{bp: bp, timestamp: ts})
		} else {
			live = append(live, webCandidate{bp: bp, timestamp: lastAt})
		}
	}
	// Evict warm hidden sessions first before evicting any live active Web-mode pane.
	for len(warm)+len(live) >= maxLiveWebSessions {
		if len(warm) > 0 {
			oldestIdx := 0
			for i := 1; i < len(warm); i++ {
				if warm[i].timestamp.Before(warm[oldestIdx].timestamp) {
					oldestIdx = i
				}
			}
			victim := warm[oldestIdx].bp
			victim.unloadWebSession()
			warm = append(warm[:oldestIdx], warm[oldestIdx+1:]...)
			continue
		}
		oldestIdx := 0
		for i := 1; i < len(live); i++ {
			if live[i].timestamp.Before(live[oldestIdx].timestamp) {
				oldestIdx = i
			}
		}
		victim := live[oldestIdx].bp
		victim.mu.Lock()
		victim.mode = browserModeLite
		victim.mu.Unlock()
		victim.unloadWebSession()
		live = append(live[:oldestIdx], live[oldestIdx+1:]...)
	}
}

func (a *AppState) enforceWarmWebSessionCap(keep *browserPane) {
	var warm []*browserPane
	for _, bp := range a.browsers {
		if bp == keep {
			continue
		}
		bp.mu.Lock()
		isWarm := bp.mode == browserModeLite && bp.webSession != nil
		bp.mu.Unlock()
		if isWarm {
			warm = append(warm, bp)
		}
	}
	for len(warm) >= maxWarmWebSessions {
		oldestIdx := 0
		for i := 1; i < len(warm); i++ {
			warm[i].mu.Lock()
			tI := warm[i].warmHiddenAt
			warm[i].mu.Unlock()
			warm[oldestIdx].mu.Lock()
			tO := warm[oldestIdx].warmHiddenAt
			warm[oldestIdx].mu.Unlock()
			if tI.Before(tO) {
				oldestIdx = i
			}
		}
		victim := warm[oldestIdx]
		victim.unloadWebSession()
		warm = append(warm[:oldestIdx], warm[oldestIdx+1:]...)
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

func (a *AppState) isBrowserPaneVisible(id workspace.PageID, visiblePages map[workspace.PageID]bool, seenGen uint64) bool {
	if !visiblePages[id] || a.browserOverlayActive() {
		return false
	}
	if a.frameGen == 0 {
		// Headless unit tests without a frame render pass fall back to Desk column visibility.
		return true
	}
	return seenGen == a.frameGen
}

func (a *AppState) sweepIdleWebSessions(now time.Time) {
	if a == nil || len(a.browsers) == 0 {
		return
	}
	cutoff := a.browserIdleCutoff()
	visiblePages := a.browserVisiblePages()
	unloadedAny := false
	for id, bp := range a.browsers {
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		mode := bp.mode
		warmAt := bp.warmHiddenAt
		last := bp.lastActive
		seenGen := bp.frameSeenGen
		bp.mu.Unlock()
		if !hasWeb {
			continue
		}
		if mode == browserModeLite {
			if !warmAt.IsZero() && now.Sub(warmAt) >= warmWebIdleCutoff {
				bp.unloadWebSession()
				unloadedAny = true
			}
			continue
		}
		if a.isBrowserPaneVisible(id, visiblePages, seenGen) {
			bp.mu.Lock()
			bp.lastActive = now
			bp.mu.Unlock()
			continue
		}
		idle := !last.IsZero() && now.Sub(last) >= cutoff
		if idle {
			bp.mu.Lock()
			bp.mode = browserModeLite
			bp.mu.Unlock()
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
		bp.mu.Lock()
		hasWeb := bp.webSession != nil
		mode := bp.mode
		warmAt := bp.warmHiddenAt
		last := bp.lastActive
		seenGen := bp.frameSeenGen
		bp.mu.Unlock()
		if !hasWeb {
			continue
		}
		var deadline time.Time
		if mode == browserModeLite {
			if warmAt.IsZero() {
				warmAt = now
			}
			deadline = warmAt.Add(warmWebIdleCutoff)
		} else {
			if a.isBrowserPaneVisible(id, visiblePages, seenGen) {
				continue
			}
			if last.IsZero() {
				last = now
			}
			deadline = last.Add(cutoff)
		}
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
	a.authPanelWaitingPane = 0
	for _, bp := range a.browsers {
		bp.cancelFetch()
		bp.mu.Lock()
		bp.waitingAuthPanel = false
		bp.mu.Unlock()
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

func colorRGB24(col ui.Color) uint32 {
	return uint32(col.R)<<16 | uint32(col.G)<<8 | uint32(col.B)
}

func (a *AppState) browserOverlayActive() bool {
	if a == nil || a.Shell == nil {
		return false
	}
	return a.Shell.WebOverlayOccluded() ||
		a.linkPopoverOpen() ||
		a.imageInspectorOpen() ||
		a.bookmarkPopoverOpen()
}

// reconcileWebOverlays is the single-writer placement and telemetry reconciler
// for all live WKWebView overlay sessions. It runs once per frame after the
// shell layout pass, keeping zero per-frame hide/show thrash.
func (a *AppState) reconcileWebOverlays(c *ui.Context) {
	if a == nil || len(a.browsers) == 0 {
		return
	}
	type pendingWebPopup struct {
		url         string
		privateMode bool
	}
	hideAll := a.browserOverlayActive()
	var anyLoading bool
	var anyVisibleWeb bool
	var popups []pendingWebPopup

	for _, bp := range a.browsers {
		bp.mu.Lock()
		ws := bp.webSession
		mode := bp.mode
		isPrivate := bp.privateMode
		seenThisFrame := bp.frameSeenGen == a.frameGen
		rect := bp.frameRect
		dark := bp.frameThemeDark
		bgRGB := bp.frameBgRGB
		prevHidden := bp.webHidden
		prevSeq := bp.webSnapSeq
		bp.mu.Unlock()

		if ws == nil {
			continue
		}

		// Poll single-FFI KVO snapshot while in Web mode.
		if mode == browserModeWeb {
			if snap, err := ws.Snapshot(); err == nil {
				if snap.Seq != prevSeq || snap.IsLoading {
					bp.mu.Lock()
					bp.webSnapSeq = snap.Seq
					if strings.TrimSpace(snap.URL) != "" {
						bp.webURL = strings.TrimSpace(snap.URL)
					}
					if strings.TrimSpace(snap.Title) != "" {
						bp.webTitle = strings.TrimSpace(snap.Title)
					}
					bp.webProgress = snap.Progress
					bp.webLoading = snap.IsLoading
					bp.webCanBack = snap.CanGoBack
					bp.webCanForward = snap.CanGoForward
					bp.webSecure = snap.Secure
					bp.webErr = strings.TrimSpace(snap.LastError)
					bp.mu.Unlock()
					if !bp.addressFocused && strings.TrimSpace(snap.URL) != "" && bp.addressInput != strings.TrimSpace(snap.URL) {
						bp.addressInput = strings.TrimSpace(snap.URL)
					}
				}
				if snap.IsLoading {
					anyLoading = true
				}
				if strings.TrimSpace(snap.PendingPopupURL) != "" {
					if popupURL, perr := ws.ConsumePopupURL(); perr == nil && strings.TrimSpace(popupURL) != "" {
						popups = append(popups, pendingWebPopup{
							url:         strings.TrimSpace(popupURL),
							privateMode: isPrivate,
						})
					}
				}
			}
		}

		hasValidRect := rect.W > 1 && rect.H > 1
		wantVisible := !hideAll && mode == browserModeWeb && seenThisFrame && hasValidRect
		if wantVisible {
			anyVisibleWeb = true
			_ = ws.SetPlacement(
				float64(rect.X), float64(rect.Y), float64(rect.W), float64(rect.H),
				float64(rect.X), float64(rect.Y), float64(rect.W), float64(rect.H),
				true, dark, bgRGB,
			)
			if prevHidden {
				_ = ws.SetMediaSuspended(false)
				bp.mu.Lock()
				bp.webHidden = false
				bp.mu.Unlock()
			}
		} else {
			if !prevHidden || !seenThisFrame || hideAll || mode != browserModeWeb || !hasValidRect {
				_ = ws.SetPlacement(
					float64(rect.X), float64(rect.Y), float64(rect.W), float64(rect.H),
					float64(rect.X), float64(rect.Y), float64(rect.W), float64(rect.H),
					false, dark, bgRGB,
				)
				_ = ws.SetMediaSuspended(true)
			}
			if !prevHidden {
				bp.mu.Lock()
				bp.webHidden = true
				bp.mu.Unlock()
				a.scheduleBrowserIdleSweep()
			}
		}
	}

	if c != nil {
		if anyLoading {
			c.After(webProgressPollInterval)
		} else if anyVisibleWeb {
			c.After(webIdlePollInterval)
		}
	}
	for _, p := range popups {
		_, _ = a.openBrowserPopup(p.url, p.privateMode)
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
	if frame.Focus && c.Shortcut(ui.Cmd, ui.KeyD) {
		a.toggleBookmarkForPane(bp)
	}

	bp.drainFetchResult()

	bp.mu.Lock()
	mode := bp.mode
	loading := bp.loading
	loadErr := bp.loadErr
	curPage := bp.page
	canBack := bp.historyIdx > 0
	canForward := bp.historyIdx >= 0 && bp.historyIdx+1 < len(bp.history)
	if mode == browserModeWeb {
		canBack = bp.webCanBack
		canForward = bp.webCanForward
	}
	ws := bp.webSession
	webUnsupported := bp.webUnsupported
	webLoading := bp.webLoading
	webProgress := bp.webProgress
	webErr := bp.webErr
	privateMode := bp.privateMode
	if a.Shell != nil && a.Shell.OnDesk() && !a.browserOverlayActive() {
		bp.lastActive = c.Now()
	}
	bp.mu.Unlock()

	ui.Column(c.Key("browser-pane-" + pg.Column)).Fill().Background(semantic.Surface.Page).Children(func() {
		a.browserAddressBar(c, bp, pg.Column, semantic, k, animate, mode, canBack, canForward, privateMode, curPage)
		if a.Product.Toolkit.Browser.Normalized().ShowBookmarksBar {
			a.browserBookmarksBar(c, bp, pg.Column, frame, semantic, k, animate)
		}
		components.HorizontalDivider(c, semantic, components.VariantDivider)

		if mode == browserModeWeb {
			a.browserWebBody(c, bp, pg.Column, semantic, k, animate, ws, webUnsupported, webLoading, webProgress, webErr, loadErr)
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
	canBack, canForward, privateMode bool,
	curPage *litebrowser.Page,
) {
	ui.Row(c.Key("br-bar-" + colKey)).WidthPercent(100).Height(36*k).Shrink(0).
		PaddingX(8*k).Gap(4*k).AlignItems(ui.Center).Background(semantic.Surface.Elevated).Children(func() {
		components.IconButton{
			Key: "br-back-" + colKey, Label: locales.BrowserBack(), Tooltip: locales.BrowserBack(),
			Icon: components.IconBack.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canBack,
			Animate: animate, Action: bp.goBack,
		}.View(c, semantic)

		components.IconButton{
			Key: "br-fwd-" + colKey, Label: locales.BrowserForward(), Tooltip: locales.BrowserForward(),
			Icon: components.IconChevronRight.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: semantic.Icon.Muted, Disabled: !canForward,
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
			bp.addressFocused = in.Focused()
			if bp.addressInput != beforeInput {
				bp.omnibarEditGen++
			}
			submitted := false
			in.OnTextKey(func(key ui.TextKey) bool {
				if key.Key == ui.KeyEnter {
					bp.addressInput = key.Text()
					submitted = true
					bp.navigate(bp.addressInput)
					return true
				}
				return false
			})
			if !submitted && in.Submitted() {
				bp.navigate(bp.addressInput)
			}
			if bp.focusAddress {
				bp.focusAddress = false
				in.Focus()
			}
		})

		curURL := bp.currentURL()
		_, bookmarked := a.findBookmarkByURL(curURL)
		bmColor := semantic.Icon.Muted
		bmLabel := locales.BrowserBookmarkAdd()
		if bookmarked {
			bmColor = semantic.Accent.Foreground
			bmLabel = locales.BrowserBookmarkRemove()
		}
		components.IconButton{
			Key: "br-bm-toggle-" + colKey, Label: bmLabel, Tooltip: bmLabel,
			Icon: components.IconBookmark.SVG(), Style: components.SubtleButton, Size: components.CompactButton,
			IconSize: 13 * k, IconColor: bmColor, Disabled: normalizeBookmarkURL(curURL) == "",
			Animate: animate, Action: func() { a.toggleBookmarkForPane(bp) },
		}.View(c, semantic)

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

		privStyle := components.SubtleButton
		if privateMode {
			privStyle = components.PrimaryButton
		}
		components.Button{
			Key: "br-priv-" + colKey, Label: locales.BrowserPrivateMode(),
			Style: privStyle, Size: components.CompactButton, Animate: animate,
			Action: bp.togglePrivateMode,
		}.View(c, semantic)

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
	webLoading bool,
	webProgress float64,
	webErr string,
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

	// 2pt live loading progress bar beneath the address bar.
	if webLoading {
		pct := float32(webProgress)
		if pct < 0.08 {
			pct = 0.08
		}
		if pct > 1.0 {
			pct = 1.0
		}
		ui.Box(c.Key("br-web-prog-" + colKey)).WidthPercent(100).Height(2 * k).Shrink(0).
			Background(semantic.Surface.Inset).Children(func() {
			ui.Box(c.Key("br-web-prog-fill-" + colKey)).WidthPercent(pct * 100).Height(2 * k).
				Background(semantic.Accent.Foreground)
		})
	}

	errMsg := strings.TrimSpace(webErr)
	if errMsg == "" {
		errMsg = strings.TrimSpace(loadErr)
	}
	if errMsg != "" {
		ui.Row(c.Key("br-web-err-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserLoadError()).Font(theme.UIFontFamily).FontSize(12 * k).
				FontWeight(600).TextColor(semantic.Text.Heading).Shrink(0)
			ui.Text(c, errMsg).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0).SingleLine()
			components.Button{
				Key: "br-web-retry-" + colKey, Label: locales.BrowserRetry(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: bp.reload,
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	}

	// Direct AppKit Overlay Host placeholder box (bypasses evil-mygo's broken
	// ui.NativeView / OpHole path while keeping Metal at native frame rate).
	bgRGB := colorRGB24(semantic.Surface.Page)
	dark := semantic.Dark
	hostBox := ui.Box(c.Key("br-web-host-" + colKey)).WidthPercent(100).Grow(1).MinHeight(0).
		Background(semantic.Surface.Page)

	bp.mu.Lock()
	bp.frameSeenGen = a.frameGen
	bp.frameThemeDark = dark
	bp.frameBgRGB = bgRGB
	if b := hostBox.Bounds(); b.W > 1 && b.H > 1 {
		bp.frameRect = b
	}
	bp.mu.Unlock()

	hostBox.Draw(func(p *ui.Painter, r ui.Rect) {
		bp.mu.Lock()
		prevRect := bp.frameRect
		bp.frameRect = r
		activeSess := bp.webSession
		activeMode := bp.mode
		wasHidden := bp.webHidden
		initialFrame := prevRect.W <= 1 || prevRect.H <= 1
		collapsed := (prevRect.W > 1 && prevRect.H > 1) && (r.W <= 1 || r.H <= 1)
		if initialFrame && activeSess == ws && activeMode == browserModeWeb && !a.browserOverlayActive() && r.W > 1 && r.H > 1 {
			bp.webHidden = false
		}
		bp.mu.Unlock()
		// Keep reconcileWebOverlays as the single writer on steady-state frames.
		// Draw only places the overlay on its initial layout frame when frameRect was empty.
		if initialFrame && activeSess == ws && activeMode == browserModeWeb && !a.browserOverlayActive() && r.W > 1 && r.H > 1 {
			_ = ws.SetPlacement(
				float64(r.X), float64(r.Y), float64(r.W), float64(r.H),
				float64(r.X), float64(r.Y), float64(r.W), float64(r.H),
				true, dark, bgRGB,
			)
			if wasHidden {
				_ = ws.SetMediaSuspended(false)
			}
		} else if collapsed {
			// Wake UI so reconcileWebOverlays hides the collapsed hostBox immediately.
			a.wakeNonBlocking()
		}
	})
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

	bp.mu.Lock()
	authReturning := bp.authReturning
	authRetryFailed := bp.authRetryFailed
	bp.mu.Unlock()

	if authReturning {
		ui.Row(c.Key("br-auth-ret-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthReturning()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if curPage.BotChallenge {
		ui.Row(c.Key("br-bot-banner-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserBotChallengeBanner()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-bot-web-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if authRetryFailed && !bp.isAuthDomainDismissed(curPage.AuthDomain) {
		ui.Row(c.Key("br-auth-fail-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthStillWalled()).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Muted).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-auth-fail-web-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-fail-dismiss-" + colKey, Label: locales.BrowserDismiss(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.dismissAuthDomain(curPage.AuthDomain) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
	} else if curPage.AuthRequired && !bp.isAuthDomainDismissed(curPage.AuthDomain) {
		domain := curPage.AuthDomain
		if domain == "" {
			if u, err := url.Parse(curPage.FinalURL); err == nil {
				domain = u.Host
			}
		}
		ui.Row(c.Key("br-auth-banner-" + colKey)).WidthPercent(100).Padding(6*k, 12*k, 6*k, 12*k).
			Gap(8*k).AlignItems(ui.Center).Background(semantic.Surface.Inset).Shrink(0).Children(func() {
			ui.Text(c, locales.BrowserAuthBanner(domain)).Font(theme.UIFontFamily).FontSize(12 * k).
				TextColor(semantic.Text.Default).Grow(1).MinWidth(0)
			components.Button{
				Key: "br-auth-signin-" + colKey, Label: locales.BrowserAuthSignIn(),
				Style: components.PrimaryButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.startAuthSignIn(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-openweb-" + colKey, Label: locales.BrowserAuthOpenWeb(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.switchToWebURL(curPage.FinalURL) },
			}.View(c, semantic)
			components.Button{
				Key: "br-auth-dismiss-" + colKey, Label: locales.BrowserDismiss(),
				Style: components.SubtleButton, Size: components.CompactButton, Animate: animate,
				Action: func() { bp.dismissAuthDomain(domain) },
			}.View(c, semantic)
		})
		components.HorizontalDivider(c, semantic, components.VariantDivider)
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
