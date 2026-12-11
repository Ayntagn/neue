package window

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/litebrowser"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/modules/webhost"
	"github.com/egoist/mygo/ui"
)

type mockPlacement struct {
	x, y, w, h float64
	visible    bool
	dark       bool
	bgRGB      uint32
}

type mockWebSession struct {
	mu             sync.Mutex
	ephemeral      bool
	loadedURLs     []string
	placements     []mockPlacement
	mediaSuspended bool
	hostWindowPtr  uint64
	closed         bool
	snap           webhost.SessionSnapshot
	popupURL       string
}

func (m *mockWebSession) NativeView() uintptr { return 0 }
func (m *mockWebSession) Close() error {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	return nil
}
func (m *mockWebSession) LoadURL(raw string) error {
	m.mu.Lock()
	m.loadedURLs = append(m.loadedURLs, raw)
	m.snap.URL = raw
	m.snap.Seq++
	m.mu.Unlock()
	return nil
}
func (m *mockWebSession) GoBack() error    { return nil }
func (m *mockWebSession) GoForward() error { return nil }
func (m *mockWebSession) Reload() error    { return nil }
func (m *mockWebSession) Stop() error      { return nil }
func (m *mockWebSession) CurrentURL() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap.URL, nil
}
func (m *mockWebSession) Title() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap.Title, nil
}
func (m *mockWebSession) CanGoBack() (bool, error)    { return m.snap.CanGoBack, nil }
func (m *mockWebSession) CanGoForward() (bool, error) { return m.snap.CanGoForward, nil }
func (m *mockWebSession) IsLoading() (bool, error)    { return m.snap.IsLoading, nil }
func (m *mockWebSession) SetHidden(hidden bool) error { return nil }
func (m *mockWebSession) SetPlacement(x, y, w, h, clipX, clipY, clipW, clipH float64, visible, dark bool, bgRGB uint32) error {
	m.mu.Lock()
	m.placements = append(m.placements, mockPlacement{x: x, y: y, w: w, h: h, visible: visible, dark: dark, bgRGB: bgRGB})
	m.mu.Unlock()
	return nil
}
func (m *mockWebSession) Snapshot() (webhost.SessionSnapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snap, nil
}
func (m *mockWebSession) ConsumePopupURL() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.popupURL
	m.popupURL = ""
	m.snap.PendingPopupURL = ""
	return u, nil
}
func (m *mockWebSession) SetMediaSuspended(suspended bool) error {
	m.mu.Lock()
	m.mediaSuspended = suspended
	m.mu.Unlock()
	return nil
}
func (m *mockWebSession) SetHostWindow(windowPtr uint64) error {
	m.mu.Lock()
	m.hostWindowPtr = windowPtr
	m.mu.Unlock()
	return nil
}

type browserRoundTripFunc func(*http.Request) (*http.Response, error)

func (f browserRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestBrowserWebOverlayReconcilerAndWarmCache(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var sessions []*mockWebSession
	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
	}

	app.Shell.ShowDesk()
	pageID, err := app.OpenBrowser("", true)
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	bp := app.browsers[pageID]
	if bp == nil {
		t.Fatal("expected browserPane registered")
	}

	// Switch to Web mode with RememberLogins=true (default) -> persistent session (ephemeral=false).
	bp.switchToWebURL("https://example.com/docs")
	if len(sessions) != 1 || sessions[0].ephemeral {
		t.Fatalf("expected 1 persistent web session, got %d (ephemeral=%v)", len(sessions), len(sessions) > 0 && sessions[0].ephemeral)
	}
	ws := sessions[0]
	ws.mu.Lock()
	ws.snap.Title = "Example Docs"
	ws.snap.URL = "https://example.com/docs"
	ws.snap.CanGoBack = true
	ws.snap.Seq = 2
	ws.mu.Unlock()

	// Simulate rendered frame bounds and reconcile -> visible placement recorded.
	app.frameGen = 7
	bp.mu.Lock()
	bp.frameSeenGen = 7
	bp.frameRect = ui.Rect{X: 120, Y: 80, W: 700, H: 520}
	bp.frameThemeDark = true
	bp.frameBgRGB = 0x1e1e20
	bp.mu.Unlock()
	app.reconcileWebOverlays(nil)

	ws.mu.Lock()
	if len(ws.placements) == 0 || !ws.placements[len(ws.placements)-1].visible {
		t.Fatalf("expected visible placement, got %+v", ws.placements)
	}
	ws.mu.Unlock()
	if bp.Title() != "Example Docs" {
		t.Fatalf("expected synced title 'Example Docs', got %q", bp.Title())
	}

	// Opening Graph overlay hides the Web overlay immediately via single writer.
	app.Shell.ShowGraph()
	app.reconcileWebOverlays(nil)
	ws.mu.Lock()
	last := ws.placements[len(ws.placements)-1]
	if last.visible || !ws.mediaSuspended {
		t.Fatalf("expected overlay hidden & media suspended while Graph is open, got visible=%v mediaSuspended=%v", last.visible, ws.mediaSuspended)
	}
	ws.mu.Unlock()
	app.Shell.CloseGraph()

	// Switching Web -> Lite keeps the warm session alive (suspended) for 90s instead of destroying it.
	bp.setMode(browserModeLite)
	ws.mu.Lock()
	closedAfterSwitch := ws.closed
	ws.mu.Unlock()
	if closedAfterSwitch {
		t.Fatal("expected Web->Lite switch to retain warm WebKit session for 90s")
	}

	// Switching back Lite -> Web reuses the exact same session without cold spawn!
	bp.setMode(browserModeWeb)
	if len(sessions) != 1 {
		t.Fatalf("expected warm session reuse (1 total session), got %d", len(sessions))
	}

	// Sweeping after warmWebIdleCutoff (90s) reclaims hidden warm session.
	bp.setMode(browserModeLite)
	bp.mu.Lock()
	bp.warmHiddenAt = time.Now().Add(-warmWebIdleCutoff - time.Second)
	bp.mu.Unlock()
	app.sweepIdleWebSessions(time.Now())
	ws.mu.Lock()
	closedAfterIdle := ws.closed
	ws.mu.Unlock()
	if !closedAfterIdle {
		t.Fatal("expected warm hidden session reclaimed after 90s idle")
	}
}

func TestBrowserCookieBridgePrivateModeAndAuthPanelReturn(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var authOpened []string
	var panelState webhost.AuthPanelState
	var clearedMu sync.Mutex
	var clearedDomains []string
	var savedBridge []webhost.BridgeCookie
	var sessions []*mockWebSession
	uaCalls := 0

	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
		cookiesForURL: func(ctx context.Context, rawURL string) ([]webhost.BridgeCookie, error) {
			return []webhost.BridgeCookie{
				{Name: "sid", Value: "secret-session", Domain: "docs.example.com", Path: "/", Secure: true, HTTPOnly: true},
			}, nil
		},
		setCookies: func(ctx context.Context, rawURL string, cookies []webhost.BridgeCookie) error {
			savedBridge = append(savedBridge, cookies...)
			return nil
		},
		siteRecords: func(ctx context.Context) ([]webhost.SiteRecord, error) {
			return []webhost.SiteRecord{
				{Domain: "docs.example.com", HasSessionCookie: true, CookieCount: 2},
			}, nil
		},
		clearSiteData: func(ctx context.Context, domain string) error {
			clearedMu.Lock()
			clearedDomains = append(clearedDomains, domain)
			clearedMu.Unlock()
			return nil
		},
		userAgent: func() (string, error) {
			uaCalls++
			if uaCalls == 1 {
				return "", nil // Early empty probe must NOT be cached.
			}
			return "Mozilla/5.0 (Macintosh; Intel Mac OS X) AppleWebKit/605.1.15 Safari/605.1.15", nil
		},
		openAuthWindow: func(rawURL string) error {
			authOpened = append(authOpened, rawURL)
			panelState = webhost.AuthPanelState{Open: true}
			return nil
		},
		getAuthPanelState: func() (webhost.AuthPanelState, error) {
			return panelState, nil
		},
	}

	// Verify cookie provider bridges cookies from WebKit into litebrowser.Cookie.
	cookies, err := app.webCookieProvider().CookiesForURL(context.Background(), "https://docs.example.com/private")
	if err != nil || len(cookies) != 1 || cookies[0].Name != "sid" {
		t.Fatalf("expected bridged cookie sid, got %+v err=%v", cookies, err)
	}

	// Verify cookie deletion sends ExpiresUnix=-1, session sends 0, persistent sends >0.
	future := time.Now().Add(time.Hour).UTC().Truncate(time.Second)
	err = app.webCookieProvider().SaveCookies(context.Background(), "https://docs.example.com/", []litebrowser.Cookie{
		{Name: "del_tok", Domain: "docs.example.com", Path: "/", Deleted: true, Expires: time.Unix(-1, 0).UTC()},
		{Name: "sess_tok", Value: "s", Domain: "docs.example.com", Path: "/"},
		{Name: "pers_tok", Value: "p", Domain: "docs.example.com", Path: "/", Expires: future},
	})
	if err != nil || len(savedBridge) != 3 {
		t.Fatalf("SaveCookies failed: err=%v saved=%+v", err, savedBridge)
	}
	if savedBridge[0].ExpiresUnix != -1 || savedBridge[1].ExpiresUnix != 0 || savedBridge[2].ExpiresUnix != future.Unix() {
		t.Fatalf("unexpected BridgeCookie ExpiresUnix: del=%d sess=%d pers=%d", savedBridge[0].ExpiresUnix, savedBridge[1].ExpiresUnix, savedBridge[2].ExpiresUnix)
	}

	// Verify Safari UA cache does not cache empty probe and retries once Swift is ready.
	if ua := app.safariUserAgent(); ua != "" {
		t.Fatalf("expected empty UA on first probe, got %q", ua)
	}
	if ua := app.safariUserAgent(); !strings.Contains(ua, "Safari") {
		t.Fatalf("expected Safari UA on retry, got %q", ua)
	}
	if ua := app.safariUserAgent(); !strings.Contains(ua, "Safari") || uaCalls != 2 {
		t.Fatalf("expected cached Safari UA without re-probing, got ua=%q calls=%d", ua, uaCalls)
	}

	// Verify private mode disables persistent AuthPanel and opens ephemeral Web mode instead.
	pageID, err := app.OpenBrowser("", false)
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	bp := app.browsers[pageID]
	bp.mu.Lock()
	bp.privateMode = true
	bp.mu.Unlock()
	if client := bp.newClient(); client == nil {
		t.Fatal("expected non-nil litebrowser client in private mode")
	}
	bp.startAuthSignIn("https://docs.example.com/private")
	if len(authOpened) != 0 || app.authPanelActive {
		t.Fatalf("private pane must not open persistent AuthPanel, opened=%v active=%v", authOpened, app.authPanelActive)
	}
	if len(sessions) != 1 || !sessions[0].ephemeral {
		t.Fatalf("private pane sign-in should open ephemeral Web mode, sessions=%d ephemeral=%v", len(sessions), len(sessions) > 0 && sessions[0].ephemeral)
	}

	// Verify visibleDeskColumns returns all open columns in strip mode (not only Front).
	pageID2, err := app.OpenBrowser("", true)
	if err != nil {
		t.Fatalf("OpenBrowser 2: %v", err)
	}
	vis := app.visibleDeskColumns()
	if len(vis) < 2 {
		t.Fatalf("expected >=2 visible strip columns, got %d", len(vis))
	}

	// Verify non-private Auth panel sign-in -> completion triggers Settings site refresh and Lite auto-return.
	bp2 := app.browsers[pageID2]
	app.browserTransport = browserRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		return nil, context.Canceled
	})
	bp2.startAuthSignIn("https://docs.example.com/private")
	if len(authOpened) != 1 || !app.authPanelActive {
		t.Fatalf("expected auth panel active for non-private pane, opened=%v active=%v", authOpened, app.authPanelActive)
	}
	panelState = webhost.AuthPanelState{Open: false, CompletedDomain: "docs.example.com", FinalURL: "https://docs.example.com/private"}
	app.pollAuthPanel(nil)
	if app.authPanelActive {
		t.Fatal("expected authPanelActive cleared after completion")
	}

	// Verify Settings sign-out callback invokes ClearSiteData.
	app.Settings.OnSignOutBrowserSite("docs.example.com")
	deadline := time.Now().Add(2 * time.Second)
	var gotCleared []string
	for time.Now().Before(deadline) {
		clearedMu.Lock()
		if len(clearedDomains) > 0 {
			gotCleared = append([]string(nil), clearedDomains...)
			clearedMu.Unlock()
			break
		}
		clearedMu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if len(gotCleared) != 1 || gotCleared[0] != "docs.example.com" {
		t.Fatalf("expected ClearSiteData(docs.example.com), got %v", gotCleared)
	}

	// Sanity-check litebrowser.Cookie type interoperability.
	var _ litebrowser.CookieProvider = app.webCookieProvider()
}

func TestBrowserPrivatePopupsAndSchemeFiltering(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var liteFetchCount atomic.Int32
	app.browserTransport = browserRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		liteFetchCount.Add(1)
		return nil, context.Canceled
	})

	var sessions []*mockWebSession
	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
	}

	app.Shell.ShowDesk()
	parentID, err := app.OpenBrowser("", false)
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	parent := app.browsers[parentID]
	parent.mu.Lock()
	parent.privateMode = true
	parent.mu.Unlock()
	parent.switchToWebURL("https://private.example/start")
	if len(sessions) != 1 || !sessions[0].ephemeral {
		t.Fatalf("expected private parent to use ephemeral session")
	}

	// 1. Malicious file:// popup must be rejected without opening a pane or fetching.
	sessions[0].mu.Lock()
	sessions[0].popupURL = "file:///etc/passwd"
	sessions[0].snap.PendingPopupURL = "file:///etc/passwd"
	sessions[0].mu.Unlock()
	app.reconcileWebOverlays(nil)
	if len(app.browsers) != 1 {
		t.Fatalf("file:// popup should be rejected, got %d browser panes", len(app.browsers))
	}
	if liteFetchCount.Load() != 0 {
		t.Fatalf("unexpected Lite fetch on rejected popup: %d", liteFetchCount.Load())
	}

	// 2. Valid https:// popup from private parent must inherit privateMode=true,
	// open directly in ephemeral Web mode, and NEVER run an unrequested Lite fetch.
	sessions[0].mu.Lock()
	sessions[0].popupURL = "https://oauth.example/popup"
	sessions[0].snap.PendingPopupURL = "https://oauth.example/popup"
	sessions[0].mu.Unlock()
	app.reconcileWebOverlays(nil)
	if len(app.browsers) != 2 {
		t.Fatalf("expected popup pane opened, got %d panes", len(app.browsers))
	}
	if liteFetchCount.Load() != 0 {
		t.Fatalf("popup must open directly in Web mode without Lite fetch, got %d fetches", liteFetchCount.Load())
	}
	if len(sessions) != 2 || !sessions[1].ephemeral {
		t.Fatalf("popup from private parent must use ephemeral session, sessions=%d ephemeral=%v", len(sessions), len(sessions) > 1 && sessions[1].ephemeral)
	}
	var popupPane *browserPane
	for id, bp := range app.browsers {
		if id != parentID {
			popupPane = bp
		}
	}
	popupPane.mu.Lock()
	gotPriv := popupPane.privateMode
	gotMode := popupPane.mode
	popupPane.mu.Unlock()
	if !gotPriv || gotMode != browserModeWeb {
		t.Fatalf("popup pane = private:%v mode:%q, want private:true mode:web", gotPriv, gotMode)
	}
}

func TestBrowserRememberLoginsOffAndClearDataQuiesce(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var sessions []*mockWebSession
	var clearAllErr atomic.Bool
	clearAllCalled := make(chan struct{}, 2)

	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
		clearAllData: func(ctx context.Context) error {
			select {
			case clearAllCalled <- struct{}{}:
			default:
			}
			if clearAllErr.Load() {
				return errors.New("webkit store busy")
			}
			return nil
		},
	}

	fetchStarted := make(chan struct{}, 1)
	fetchCanceled := make(chan struct{}, 1)
	app.browserTransport = browserRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		select {
		case fetchStarted <- struct{}{}:
		default:
		}
		<-req.Context().Done()
		select {
		case fetchCanceled <- struct{}{}:
		default:
		}
		return nil, req.Context().Err()
	})

	app.Shell.ShowDesk()
	webID, _ := app.OpenBrowser("", false)
	liteID, _ := app.OpenBrowser("", true)
	webPane := app.browsers[webID]
	litePane := app.browsers[liteID]

	webPane.switchToWebURL("https://account.example/home")
	if len(sessions) != 1 || sessions[0].ephemeral {
		t.Fatalf("expected persistent Web session before toggle")
	}
	litePane.navigate("https://slow.example/doc")
	<-fetchStarted

	// Turning RememberLogins OFF must cancel in-flight Lite fetches and replace
	// non-ephemeral Web sessions with ephemeral sessions immediately.
	app.Settings.Apply(appsettings.NewToolkitChange(appsettings.ToolkitChange{
		Kind: appsettings.SetBrowserRememberLogins,
		Bool: false,
	}))
	select {
	case <-fetchCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight Lite fetch was not canceled when RememberLogins turned OFF")
	}
	sessions[0].mu.Lock()
	oldClosed := sessions[0].closed
	sessions[0].mu.Unlock()
	if !oldClosed {
		t.Fatal("expected persistent Web session closed when RememberLogins turned OFF")
	}
	if len(sessions) != 2 || !sessions[1].ephemeral {
		t.Fatalf("expected active Web pane recreated as ephemeral, got %d sessions", len(sessions))
	}

	// ClearBrowsingData must cancel in-flight Lite fetches, unload Web sessions,
	// and post a UI notice when ClearAllData fails.
	clearAllErr.Store(true)
	litePane.navigate("https://slow.example/doc2")
	<-fetchStarted
	app.Settings.OnBrowserClearData()
	select {
	case <-fetchCanceled:
	case <-time.After(2 * time.Second):
		t.Fatal("in-flight Lite fetch was not canceled by ClearBrowsingData")
	}
	sessions[1].mu.Lock()
	ephemClosed := sessions[1].closed
	sessions[1].mu.Unlock()
	if !ephemClosed {
		t.Fatal("expected Web session unloaded by ClearBrowsingData")
	}
	select {
	case <-clearAllCalled:
	case <-time.After(2 * time.Second):
		t.Fatal("expected ClearAllData invoked")
	}
	// Wait briefly for error notice to be queued (describeNotice capitalizes first letter).
	deadline := time.Now().Add(2 * time.Second)
	foundNotice := false
	for time.Now().Before(deadline) {
		app.Notices.mu.Lock()
		for _, ch := range app.Notices.pending {
			if ch.notice.Kind == NoticeError && strings.Contains(strings.ToLower(ch.notice.Description), "webkit store busy") {
				foundNotice = true
				break
			}
		}
		app.Notices.mu.Unlock()
		if foundNotice {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundNotice {
		t.Fatal("expected ClearAllData error surfaced via UI notice")
	}

	// Verify ClearSiteData error is also surfaced via UI notice.
	app.browserHost.clearSiteData = func(ctx context.Context, domain string) error {
		return errors.New("site removal denied")
	}
	app.Settings.OnSignOutBrowserSite("account.example")
	deadline = time.Now().Add(2 * time.Second)
	foundSiteNotice := false
	for time.Now().Before(deadline) {
		app.Notices.mu.Lock()
		for _, ch := range app.Notices.pending {
			if ch.notice.Kind == NoticeError && strings.Contains(strings.ToLower(ch.notice.Description), "site removal denied") {
				foundSiteNotice = true
				break
			}
		}
		app.Notices.mu.Unlock()
		if foundSiteNotice {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !foundSiteNotice {
		t.Fatal("expected ClearSiteData error surfaced via UI notice")
	}
}

func TestBrowserAuthReturnOriginalURLAndGenerationGuard(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var panelState webhost.AuthPanelState
	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		openAuthWindow: func(rawURL string) error {
			panelState = webhost.AuthPanelState{Open: true}
			return nil
		},
		getAuthPanelState: func() (webhost.AuthPanelState, error) {
			return panelState, nil
		},
	}

	var mu sync.Mutex
	var fetchedURLs []string
	fetchDone := make(chan string, 8)
	app.browserTransport = browserRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		fetchedURLs = append(fetchedURLs, req.URL.String())
		mu.Unlock()
		defer func() {
			select {
			case fetchDone <- req.URL.String():
			default:
			}
		}()
		h := make(http.Header)
		h.Set("Content-Type", "text/html")
		if req.URL.String() == "https://app.example/secret-doc" {
			h.Set("Location", "https://accounts.google.com/o/oauth2/v2/auth")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
		}
		return &http.Response{
			StatusCode: http.StatusOK, Header: h, Request: req,
			Body: io.NopCloser(strings.NewReader("<html><head><title>Page</title></head><body><p>Body</p></body></html>")),
		}, nil
	})

	id, err := app.OpenBrowser("", false)
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	bp := app.browsers[id]
	bp.navigate("https://app.example/secret-doc")
	// Wait for redirect chain to finish.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		bp.mu.Lock()
		done := !bp.loading && bp.page != nil
		bp.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// 1. Clicking Sign In after an IdP redirect must save the original requested URL
	// (https://app.example/secret-doc), NOT the IdP URL, as authReturnURL.
	bp.mu.Lock()
	finalURL := bp.page.FinalURL
	bp.mu.Unlock()
	if !strings.Contains(finalURL, "accounts.google.com") {
		t.Fatalf("expected IdP redirect finalURL, got %q", finalURL)
	}
	bp.startAuthSignIn(finalURL)
	bp.mu.Lock()
	savedReturn := bp.authReturnURL
	bp.mu.Unlock()
	if savedReturn != "https://app.example/secret-doc" {
		t.Fatalf("authReturnURL = %q, want original requested URL https://app.example/secret-doc", savedReturn)
	}

	// 2. If the user navigates elsewhere while the AuthPanel is open (bumping loadGen),
	// pollAuthPanel must NOT overwrite the newer navigation when the panel closes.
	bp.navigate("https://other.example/new-article")
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		bp.mu.Lock()
		done := !bp.loading && bp.page != nil && bp.page.FinalURL == "https://other.example/new-article"
		bp.mu.Unlock()
		if done {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	mu.Lock()
	countBefore := len(fetchedURLs)
	mu.Unlock()

	panelState = webhost.AuthPanelState{Open: false, CompletedDomain: "app.example", FinalURL: "https://app.example/secret-doc"}
	app.pollAuthPanel(nil)
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	countAfter := len(fetchedURLs)
	mu.Unlock()
	if countAfter != countBefore {
		t.Fatalf("pollAuthPanel overwrote newer user navigation: fetched %v", fetchedURLs[countBefore:])
	}
}

func TestBrowserWarmBeforeLiveEvictionCollapsedHideAndStripIdle(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var sessions []*mockWebSession
	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
	}

	app.Shell.ShowDesk()
	// Create 3 panes: 2 live Web-mode panes (older) + 1 warm hidden Lite pane (newer).
	id1, _ := app.OpenBrowser("", false)
	id2, _ := app.OpenBrowser("", true)
	id3, _ := app.OpenBrowser("", true)
	id4, _ := app.OpenBrowser("", true)
	p1, p2, p3, p4 := app.browsers[id1], app.browsers[id2], app.browsers[id3], app.browsers[id4]

	p1.switchToWebURL("https://one.example/")
	p2.switchToWebURL("https://two.example/")
	p3.switchToWebURL("https://three.example/")
	// Switch p3 to Lite so it becomes a warm hidden session with a VERY recent timestamp,
	// while p1 and p2 remain live active Web-mode panes with older lastActive timestamps.
	p3.setMode(browserModeLite)
	now := time.Now()
	p1.mu.Lock()
	p1.lastActive = now.Add(-10 * time.Minute)
	p1.mu.Unlock()
	p2.mu.Lock()
	p2.lastActive = now.Add(-5 * time.Minute)
	p2.mu.Unlock()
	p3.mu.Lock()
	p3.lastActive = now
	p3.warmHiddenAt = now
	p3.mu.Unlock()

	// Opening Web mode in p4 hits maxLiveWebSessions (3) and MUST evict warm p3 BEFORE live p1/p2.
	p4.switchToWebURL("https://four.example/")
	sessions[2].mu.Lock()
	p3Closed := sessions[2].closed
	sessions[2].mu.Unlock()
	sessions[0].mu.Lock()
	p1Closed := sessions[0].closed
	sessions[0].mu.Unlock()
	sessions[1].mu.Lock()
	p2Closed := sessions[1].closed
	sessions[1].mu.Unlock()
	if !p3Closed || p1Closed || p2Closed {
		t.Fatalf("expected warm p3 evicted before live p1/p2: p1Closed=%v p2Closed=%v p3Closed=%v", p1Closed, p2Closed, p3Closed)
	}

	// Collapsed hostBox (W <= 1) must be explicitly hidden by reconcileWebOverlays.
	app.frameGen = 42
	p1.mu.Lock()
	p1.frameSeenGen = 42
	p1.frameRect = ui.Rect{X: 0, Y: 0, W: 700, H: 500}
	p1.mu.Unlock()
	app.reconcileWebOverlays(nil)
	p1.mu.Lock()
	p1.frameRect = ui.Rect{X: 0, Y: 0, W: 0, H: 500}
	p1.mu.Unlock()
	app.reconcileWebOverlays(nil)
	sessions[0].mu.Lock()
	lastPlace := sessions[0].placements[len(sessions[0].placements)-1]
	sessions[0].mu.Unlock()
	if lastPlace.visible {
		t.Fatalf("collapsed hostBox (W=0) must be hidden by reconcileWebOverlays, got visible=true")
	}

	// Offscreen strip pane (frameSeenGen != app.frameGen when frameGen > 0) must NOT
	// have lastActive refreshed and must be unloaded after idle cutoff.
	p2.mu.Lock()
	p2.frameSeenGen = 1 // offscreen: not rendered in frame 42
	p2.lastActive = now.Add(-app.browserIdleCutoff() - time.Minute)
	p2.mu.Unlock()
	app.sweepIdleWebSessions(now)
	sessions[1].mu.Lock()
	p2ClosedAfterSweep := sessions[1].closed
	sessions[1].mu.Unlock()
	if !p2ClosedAfterSweep {
		t.Fatal("offscreen strip pane should be unloaded after idle cutoff instead of refreshing lastActive")
	}
}

func TestBrowserBookmarksToggleCRUDAndPopoverOverlay(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer app.Close()

	var sessions []*mockWebSession
	app.browserHost = &browserWebHostOps{
		supported: func() bool { return true },
		newSession: func(ephemeral bool) (webhost.Session, error) {
			s := &mockWebSession{ephemeral: ephemeral}
			sessions = append(sessions, s)
			return s, nil
		},
	}

	app.Shell.ShowDesk()
	pageID, err := app.OpenBrowser("", false)
	if err != nil {
		t.Fatalf("OpenBrowser: %v", err)
	}
	bp := app.browsers[pageID]

	// 1. Non-http(s) or empty URL must be ignored by toggleBookmarkForPane.
	if app.toggleBookmarkForPane(bp) {
		t.Fatal("expected toggleBookmarkForPane to return false on empty URL")
	}
	bp.addressInput = "javascript:alert(1)"
	if app.toggleBookmarkForPane(bp) {
		t.Fatal("expected toggleBookmarkForPane to reject non-http(s) URL")
	}

	// 2. Toggle adds bookmark with page title, and deduplicates normalized URL variants on second toggle (removal).
	bp.mu.Lock()
	bp.page = &litebrowser.Page{
		Title:    "Go Documentation",
		FinalURL: "HTTPS://Go.Dev/",
	}
	bp.mu.Unlock()
	if !app.toggleBookmarkForPane(bp) {
		t.Fatal("expected toggleBookmarkForPane to add bookmark")
	}
	bms := app.Product.Toolkit.Browser.Normalized().Bookmarks
	if len(bms) != 1 || bms[0].Title != "Go Documentation" || bms[0].URL != "https://go.dev/" || bms[0].ID == "" {
		t.Fatalf("bookmarks after add = %+v", bms)
	}
	if _, ok := app.findBookmarkByURL("https://go.dev"); !ok {
		t.Fatal("expected normalized URL without trailing slash to match bookmarked page")
	}

	// Navigating to equivalent URL variant (no trailing slash, default port) toggles removal instead of duplicating.
	bp.mu.Lock()
	bp.page = &litebrowser.Page{
		Title:    "Go Home",
		FinalURL: "https://go.dev:443",
	}
	bp.mu.Unlock()
	if !app.toggleBookmarkForPane(bp) {
		t.Fatal("expected toggleBookmarkForPane to remove matching normalized URL")
	}
	if len(app.Product.Toolkit.Browser.Normalized().Bookmarks) != 0 {
		t.Fatalf("expected bookmarks empty after toggle remove, got %+v", app.Product.Toolkit.Browser.Bookmarks)
	}

	// 3. saveBookmark add, dedup update, edit, reorder, and delete via a.Product.
	if app.saveBookmark("", "Bad", "file:///etc/passwd") {
		t.Fatal("saveBookmark must reject non-http(s) URL")
	}
	if !app.saveBookmark("", "MDN", "https://developer.mozilla.org/") {
		t.Fatal("saveBookmark add 1 failed")
	}
	if !app.saveBookmark("", "Go", "https://go.dev/doc") {
		t.Fatal("saveBookmark add 2 failed")
	}
	// Adding same normalized URL updates title in place without duplicating.
	if !app.saveBookmark("", "MDN Web Docs", "https://developer.mozilla.org") {
		t.Fatal("saveBookmark dedup update failed")
	}
	bms = app.Product.Toolkit.Browser.Normalized().Bookmarks
	if len(bms) != 2 || bms[0].Title != "MDN Web Docs" || bms[1].Title != "Go" {
		t.Fatalf("bookmarks after add/dedup = %+v", bms)
	}

	// Edit existing bookmark by ID.
	firstID := bms[0].ID
	secondID := bms[1].ID
	if !app.saveBookmark(secondID, "Go Docs", "https://go.dev/doc/") {
		t.Fatal("saveBookmark edit failed")
	}
	bms = app.Product.Toolkit.Browser.Normalized().Bookmarks
	if len(bms) != 2 || bms[1].ID != secondID || bms[1].Title != "Go Docs" || bms[1].URL != "https://go.dev/doc/" {
		t.Fatalf("bookmarks after edit = %+v", bms)
	}

	// Reorder: move second bookmark left.
	if app.moveBookmark(firstID, -1) {
		t.Fatal("moveBookmark left at index 0 should fail")
	}
	if !app.moveBookmark(secondID, -1) {
		t.Fatal("moveBookmark left at index 1 failed")
	}
	bms = app.Product.Toolkit.Browser.Normalized().Bookmarks
	if len(bms) != 2 || bms[0].ID != secondID || bms[1].ID != firstID {
		t.Fatalf("bookmarks after move left = %+v", bms)
	}
	if !app.moveBookmark(secondID, 1) {
		t.Fatal("moveBookmark right failed")
	}
	bms = app.Product.Toolkit.Browser.Normalized().Bookmarks
	if bms[0].ID != firstID || bms[1].ID != secondID {
		t.Fatalf("bookmarks after move right = %+v", bms)
	}

	// Delete bookmark.
	if !app.deleteBookmark(firstID) {
		t.Fatal("deleteBookmark failed")
	}
	bms = app.Product.Toolkit.Browser.Normalized().Bookmarks
	if len(bms) != 1 || bms[0].ID != secondID {
		t.Fatalf("bookmarks after delete = %+v", bms)
	}

	// 4. bookmarkPopoverOpen() sets browserOverlayActive() == true and hides live WKWebView.
	bp.switchToWebURL("https://go.dev/doc/")
	app.frameGen = 11
	bp.mu.Lock()
	bp.frameSeenGen = 11
	bp.frameRect = ui.Rect{X: 100, Y: 90, W: 700, H: 500}
	bp.mu.Unlock()
	app.reconcileWebOverlays(nil)
	if app.browserOverlayActive() {
		t.Fatal("expected browserOverlayActive() == false before opening bookmark popover")
	}

	app.openBookmarkPopoverForPane(bp)
	if !app.bookmarkPopoverOpen() || !app.browserOverlayActive() {
		t.Fatalf("expected bookmarkPopoverOpen() && browserOverlayActive(), got open=%v active=%v", app.bookmarkPopoverOpen(), app.browserOverlayActive())
	}
	app.reconcileWebOverlays(nil)
	sessions[0].mu.Lock()
	hiddenWhilePopover := len(sessions[0].placements) > 0 && !sessions[0].placements[len(sessions[0].placements)-1].visible
	sessions[0].mu.Unlock()
	if !hiddenWhilePopover {
		t.Fatal("expected WKWebView overlay hidden while bookmark popover is open")
	}
	app.closeBookmarkPopover()
	if app.bookmarkPopoverOpen() || app.browserOverlayActive() {
		t.Fatalf("expected popover closed and browserOverlayActive() == false")
	}

	// 5. openBookmarkInSplit from a Web-mode pane opens the split pane in Web mode too.
	app.openBookmarkInSplit(bp, "https://example.org/split")
	if len(app.browsers) != 2 {
		t.Fatalf("expected 2 browser panes after openBookmarkInSplit, got %d", len(app.browsers))
	}
	if len(sessions) != 2 {
		t.Fatalf("expected split pane from Web mode to open in Web mode (2 sessions), got %d", len(sessions))
	}
}
