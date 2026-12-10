package window

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/egoist/mygo/ui"
)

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
