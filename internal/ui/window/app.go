package window

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/caelyreth/incipit/internal/app/fonts"
	"github.com/caelyreth/incipit/internal/app/ipc"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/ui/onboarding"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// openFileQueue buffers OS file-open events (Finder / Dock / file association)
// delivered before the workspace is ready and forwards live events once attached.
type openFileQueue struct {
	mu      sync.Mutex
	pending []string
	app     *AppState
	ready   bool
}

func (q *openFileQueue) Receive(path string) {
	path = strings.TrimSpace(path)
	if path == "" {
		return
	}
	q.mu.Lock()
	if !q.ready || q.app == nil {
		q.pending = append(q.pending, path)
		q.mu.Unlock()
		return
	}
	app := q.app
	q.mu.Unlock()

	if app.closing.Load() {
		return
	}
	app.showMain()
	app.HandleExternalPathsFrom([]string{path}, "", true)
}

func (q *openFileQueue) AttachAndTake(app *AppState) []string {
	if q == nil {
		return nil
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.app = app
	q.ready = true
	pending := q.pending
	q.pending = nil
	return pending
}

func Run() error {
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	// Register OnOpenFile BEFORE RequestSingleInstanceLock and mygo.App.Run()
	// so cold-launch macOS Finder/file-association deliveries are never dropped.
	openQueue := &openFileQueue{}
	mygo.App.OnOpenFile(func(path string) {
		openQueue.Receive(path)
	})

	// neue runs once: launched again, it brings the running window
	// forward. A notebook moved elsewhere (NEUE_HOME) runs apart, as
	// the notebook's own lock keeps each to one process.
	if os.Getenv(storage.HomeVariable) == "" && !mygo.App.RequestSingleInstanceLock() {
		return nil
	}
	useSystemSpelling()
	appFolders(runtime.GOOS)
	userData, _ := mygo.App.Path(mygo.PathUserData)
	if home := strings.TrimSpace(os.Getenv(storage.HomeVariable)); home != "" {
		userData = home
	}
	logsDir, _ := mygo.App.Path(mygo.PathLogs)
	if logsDir == "" && userData != "" {
		logsDir = filepath.Join(userData, "Logs")
	}
	if path := keepLog(logsDir); path != "" {
		log.Printf("neue %s started, logging to %s", mygo.App.Version(), path)
	}
	root, chosen, locErr := notebookRoot(userData)
	// The app opens on the notebook once its folder is chosen: at once on
	// every launch after the first, and on the first as its walkthrough
	// ends. Whatever is pending is written before the app goes, and once
	// more should the loop stop some other way.
	var app *AppState
	closeApp := func() {
		if app == nil {
			return
		}
		app.closing.Store(true)
		if err := app.Close(); err != nil {
			log.Printf("saving the notebook: %v", err)
		}
	}
	defer closeApp()
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding || app == nil {
			return
		}
		if !app.flushForQuit() {
			e.PreventDefault()
		}
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { closeApp() })
	var lost *onboarding.Lost
	switch {
	case locErr != nil:
		if root == "" {
			root = userData
		}
		lost = lostFromLocationError(root, locErr)
	case chosen:
		if app, lost = openChosen(root, userData); app != nil {
			mygo.Theme.SetSource(themeSource(app.Product.Appearance.Appearance))
		}
	}
	mygo.App.WhenReady(func() {
		if app != nil {
			app.startWithQueue(openQueue)
			return
		}
		offered := root
		if lost != nil {
			offered, _ = defaultRoot()
		}
		welcome(offered, userData, lost, openQueue, func(opened *AppState) { app = opened })
	})
	return mygo.App.Run()
}

// appFolders names the app's own folders, its data, cache and logs, as
// storage.FolderName does on goos: on Linux in lowercase, in the XDG
// config and cache folders, where MyGo would take the app's name as it is
// written. Elsewhere MyGo's own stand.
func appFolders(goos string) {
	if goos != "linux" {
		return
	}
	name := storage.FolderName(goos)
	if dir, err := os.UserConfigDir(); err == nil {
		data := filepath.Join(dir, name)
		if err := os.MkdirAll(data, 0o755); err != nil {
			log.Printf("making the app's data folder: %v", err)
		}
		mygo.App.SetPath(mygo.PathUserData, data)
		mygo.App.SetPath(mygo.PathLogs, filepath.Join(data, "logs"))
	}
	if dir, err := os.UserCacheDir(); err == nil {
		mygo.App.SetPath(mygo.PathCache, filepath.Join(dir, name))
	}
}

// notebookRoot is the notebook's folder and whether it has been chosen:
// INCIPIT_HOME's, or the one recorded on the first launch; else the
// folder the walkthrough offers, not chosen yet. A corrupt or unreadable
// location record reports an error so an existing user is not silently
// dropped into fresh onboarding.
func notebookRoot(userData string) (string, bool, error) {
	if os.Getenv(storage.HomeVariable) != "" {
		root, err := storage.Root("", runtime.GOOS)
		return root, true, err
	}
	root, ok, err := storage.ChosenRoot(userData)
	if err != nil {
		log.Printf("reading where the notebook is: %v", err)
		fallback, _ := defaultRoot()
		return fallback, false, err
	}
	if ok {
		return root, true, nil
	}
	root, err = defaultRoot()
	return root, false, err
}

// defaultRoot is the folder the walkthrough offers for a notebook.
func defaultRoot() (string, error) {
	base, _ := notebookBase(runtime.GOOS)
	return storage.Root(base, runtime.GOOS)
}

func lostFromLocationError(defaultFolder string, locErr error) *onboarding.Lost {
	return &onboarding.Lost{
		Root:   defaultFolder,
		Reason: describeNotice(locErr),
	}
}

// openChosen opens the notebook recorded in root, or says why it is lost:
// a folder that holds no notebook is never made one unasked, as one moved,
// deleted or on a drive not connected would be, and one that will not open
// keeps the app from opening on nothing. INCIPIT_HOME's folder is made
// as it is named, for development and tests.
func openChosen(root, userData string) (*AppState, *onboarding.Lost) {
	if os.Getenv(storage.HomeVariable) == "" && !storage.Holds(root) {
		return nil, &onboarding.Lost{Root: root}
	}
	app, err := openApp(root, userData)
	if err != nil {
		log.Printf("opening the notebook in %s: %v", root, err)
		return nil, &onboarding.Lost{Root: root, Reason: err.Error()}
	}
	return app, nil
}

// openApp opens the notebook in root, with the fonts kept in userData.
func openApp(root, userData string) (*AppState, error) {
	t0 := time.Now()
	store, err := storage.Open(root)
	if err != nil {
		return nil, fmt.Errorf("opening the notebook in %s: %w", root, err)
	}
	tStore := time.Since(t0)
	t1 := time.Now()
	app, err := openAppStateNoDeskRestore(store)
	if err != nil {
		_ = store.Close()
		return nil, err
	}
	tState := time.Since(t1)
	app.userDataDir = userData
	if dir, err := fonts.Dir(userData); err == nil {
		app.useFonts(openFonts(dir))
	} else {
		log.Printf("fonts folder: %v", err)
		if app.Notices != nil {
			app.Notices.Post(Notice{
				ID:          "fonts.dir",
				Kind:        NoticeWarning,
				Title:       locales.FontsFolderUnavailable(),
				Description: err.Error(),
			})
		}
	}
	var tVault time.Duration
	if userData != "" {
		app.useThemes(openThemes(filepath.Join(userData, "themes")))
		tv := time.Now()
		if err := app.InitVaultDeferred(userData); err != nil {
			log.Printf("vault init: %v", err)
		}
		tVault = time.Since(tv)
	} else {
		_ = app.RestorePersistedDeskTree()
	}
	app.useUpdater(userData)
	log.Printf("startup: openApp total=%s (store=%s state=%s vaultInit=%s)",
		time.Since(t0).Round(time.Millisecond), tStore.Round(time.Millisecond),
		tState.Round(time.Millisecond), tVault.Round(time.Millisecond))
	return app, nil
}

// start shows the main window, once the app is ready, and follows the
// system from then on.
func (a *AppState) start() {
	a.startWithQueue(nil)
}

func (a *AppState) startWithQueue(openQueue *openFileQueue) {
	a.nativeUI.Store(true)
	a.language = mygo.App.ChosenLocale()
	mygo.Theme.SetSource(themeSource(a.Product.Appearance.Appearance))
	a.followSystem()
	mygo.App.OnLocaleChanged(func(string) { a.localeChanged() })
	mygo.App.SetMenu(a.MainMenu())
	a.Notices.SetWake(a.wakeNonBlocking)
	if a.finder != nil {
		a.finder.SetWake(a.wakeNonBlocking)
	}
	if a.updater != nil {
		a.updater.Start()
	}
	if a.userDataDir != "" {
		if err := a.startIPCServer(a.userDataDir); err != nil {
			log.Printf("ipc server: %v", err)
		}
	}
	// Show the main window immediately, then start filesystem watchers and
	// background vault indexing off the UI thread so large vaults never block first paint.
	ts := time.Now()
	a.showMain()
	tShow := time.Since(ts)
	tw := time.Now()
	a.StartVaultWatchersAsync()
	tWatch := time.Since(tw)
	a.StartBackgroundVaultIndex()
	log.Printf("startup: ready showMain=%s watchers=%s", tShow.Round(time.Millisecond), tWatch.Round(time.Millisecond))

	// Drain buffered cold-launch OnOpenFile events first, then CLI args,
	// deduplicating identical paths so associated files open once in stable order.
	if openQueue != nil {
		if buffered := openQueue.AttachAndTake(a); len(buffered) > 0 {
			a.HandleExternalPathsFrom(buffered, "", true)
		}
	}
	if len(os.Args) > 1 {
		a.HandleExternalPathsFrom(os.Args[1:], "", true)
	}
	mygo.App.OnSecondInstance(func(args []string, cwd string) {
		a.showMain()
		if len(args) > 1 {
			a.HandleExternalPathsFrom(args[1:], cwd, true)
		}
	})
	if openQueue == nil {
		mygo.App.OnOpenFile(func(path string) {
			if path == "" {
				return
			}
			a.showMain()
			a.HandleExternalPathsFrom([]string{path}, "", true)
		})
	}
	// On macOS Incipit keeps running with its window closed, as Mac
	// apps do, and opens it again from the Dock; elsewhere closing it
	// quits.
	if runtime.GOOS == "darwin" {
		mygo.App.OnWindowAllClosed(func() {})
		mygo.App.OnActivate(func(visible bool) {
			if !visible {
				a.showMain()
			}
		})
	}
}

// notebookBase returns the parent directory holding Incipit's notebook: the
// XDG data folder on Linux, and the user's Documents directory elsewhere.
func notebookBase(goos string) (string, error) {
	if goos == "linux" {
		return storage.XDGDataHome()
	}
	return mygo.App.Path(mygo.PathDocuments)
}

// showMain brings the main window forward, opening it again when it was
// closed.
func (a *AppState) showMain() {
	a.showMainWithFocus(true)
}

func (a *AppState) showMainWithFocus(makeKey bool) {
	if w := a.mainWindow; w != nil && !w.IsDestroyed() {
		if makeKey {
			w.Restore()
			w.Focus()
		} else if w.IsMinimized() || !w.IsVisible() {
			fileTree := a.fileTree.win
			keepFocus := fileTree != nil && !fileTree.IsDestroyed() && fileTree.IsFocused()
			if w.IsMinimized() {
				w.Restore()
			}
			w.ShowInactive()
			if keepFocus && !fileTree.IsFocused() {
				fileTree.Focus()
			}
		}
		return
	}
	if a.showMainHook != nil {
		a.showMainHook(makeKey)
		return
	}
	window := mygo.NewWindow(mygo.WindowOptions{
		Title:                "neue",
		Width:                1260,
		Height:               850,
		MinWidth:             760,
		MinHeight:            420,
		TitleBarStyle:        mygo.TitleBarHidden,
		TrafficLightPosition: trafficLights(),
		StateKey:             "neue.main",
		Content:              ui.View(a.View),
		BackgroundColor:      colorHex(a.Shell.Settings.Semantic().Surface.Background),
	})
	window.OnFileDrop(func(e *mygo.FileDropEvent) {
		if e == nil || len(e.Paths) == 0 {
			return
		}
		openOnDesk := a.Shell != nil && a.Shell.OnDesk()
		if a.HandleExternalPaths(e.Paths, openOnDesk) > 0 {
			window.Invalidate()
		}
	})
	window.OnFocus(func() {
		a.focusedFloat = nil
		a.markMenuDirty()
		a.syncMenu()
		if a.themes.store != nil {
			a.reloadThemes()
		}
		a.invalidateVaultThemes()
		a.showAppearance()
		a.refreshSettingsData()
		a.refreshShell()
	})
	window.OnBlur(func() {
		// A shortcut is recorded in the field: leaving the window ends
		// the recording, which gives the menu its keys back.
		a.Settings.StopRecording()
		window.Invalidate()
	})
	window.OnClose(func(e *mygo.CloseEvent) {
		if a.closing.Load() || a.quitConfirmed {
			return
		}
		if a.exportingBusy() {
			e.PreventDefault()
			a.warnExportBusy(a.exportWindow)
			return
		}
		if runtime.GOOS != "darwin" && len(a.floating) == 0 && !a.flushForQuit() {
			e.PreventDefault()
			return
		}
		// Closed, the window draws no frame to tell it by.
		a.noteViewed(time.Now(), false)
	})
	window.OnClosed(func() {
		if a.mainWindow == window {
			a.closeDeskBrowserHosts(window)
			a.mainWindow = nil
			a.mainWindowPtr.Store(nil)
		}
	})
	a.mainWindow = window
	a.mainWindowPtr.Store(window)
	if !makeKey {
		window.ShowInactive()
	}
}

// ensureMainWindowVisible focuses the main window if open, or recreates it via
// showMain() when the app is running with its main window closed (e.g. macOS).
func (a *AppState) ensureMainWindowVisible() {
	if a == nil {
		return
	}
	if w := a.mainWindow; w != nil && !w.IsDestroyed() {
		w.Restore()
		w.Focus()
		return
	}
	if a.showMainHook != nil || a.running || a.mainWindow != nil {
		a.showMain()
	}
}

func (a *AppState) focusConflictedPage(pageID workspace.PageID) {
	if a == nil || a.Workspace == nil {
		return
	}
	if fp := a.floatingForPage(pageID); fp != nil {
		a.focusFloatingPane(fp)
		return
	}
	for _, col := range a.Workspace.Columns() {
		if col.Page.ID == pageID {
			_ = a.Workspace.Focus(col.ID)
			if a.Shell != nil {
				a.Shell.ShowDesk()
			}
			a.selectMounted()
			return
		}
	}
	if err := a.Workspace.Open(pageID); err == nil {
		if a.Shell != nil {
			a.Shell.ShowDesk()
		}
		a.selectMounted()
	}
}

// flushForQuit attempts to persist pending edits and guard against active
// exports before quitting or closing the main window on non-macOS systems.
func (a *AppState) flushForQuit() bool {
	if a == nil || a.quitConfirmed {
		return true
	}
	if a.exportingBusy() {
		a.warnExportBusy(a.exportWindow)
		return false
	}
	if err := a.FlushPending(); err != nil {
		var pce *PendingConflictError
		if errors.As(err, &pce) {
			a.focusConflictedPage(pce.Page)
			if a.Notices != nil {
				a.Notices.Post(Notice{
					ID:          saveNotice,
					Kind:        NoticeError,
					Sticky:      true,
					Title:       locales.ChangesNotSaved(),
					Description: describeNotice(err),
				})
			}
		} else if a.Notices != nil {
			if a.notebook != nil && a.notebook.saver != nil {
				a.Notices.Post(saveFailure(a.notebook.saver, err, a.Notices))
			} else {
				a.fail(locales.CouldntSaveFile(), err)
			}
		}
		a.confirmQuitWithUnsaved(err)
		return false
	}
	if fp, err := a.unresolvedFloatingSheet(); err != nil {
		a.focusFloatingPane(fp)
		a.confirmQuitWithUnsaved(err)
		return false
	}
	if reason := a.customQuitWarning(); reason != "" {
		a.askBeforeQuit(locales.QuitActivePanesTitle(), reason, locales.QuitNow())
		return false
	}
	return true
}

// redraw asks the app's open windows for a frame built anew. Main thread
// only: wake asks it from anywhere.
func (a *AppState) redraw() {
	for _, w := range []*mygo.Window{a.mainWindow, a.exportWindow, a.fileTree.win} {
		if w != nil && !w.IsDestroyed() {
			w.Invalidate()
		}
	}
	a.wakeFloatingWindows()
}

func (a *AppState) wake() { mygo.RunOnMain(a.redraw) }

// wakeNonBlocking schedules a redraw from any goroutine without waiting on the
// main thread (safe for filesystem watchers and background workers during quit).
func (a *AppState) wakeNonBlocking() {
	if a == nil || a.closing.Load() {
		return
	}
	if w := a.mainWindowPtr.Load(); w != nil && !w.IsDestroyed() {
		w.Invalidate()
	}
	if ft := a.fileTree.winPtr.Load(); ft != nil && !ft.IsDestroyed() {
		ft.Invalidate()
	}
	a.wakeFloatingWindows()
}

// onUI runs f on the UI thread and redraws the windows open then, at once
// without a window, as in tests. Skips scheduling once shutdown has begun
// so background workers closing on quit cannot deadlock against OnWillQuit.
func (a *AppState) onUI(f func()) {
	if a == nil || a.closing.Load() {
		return
	}
	if !a.nativeUI.Load() {
		f()
		return
	}
	mygo.RunOnMain(func() {
		if a.closing.Load() {
			return
		}
		f()
		a.redraw()
	})
}

// trafficLights places the close button's leading edge on the chrome gutter
// and centers the controls vertically in the title bar.
func trafficLights() *mygo.Point {
	return &mygo.Point{X: int(theme.DefaultLayout.ChromeGutter), Y: 13}
}

func MustRun() {
	if err := Run(); err != nil {
		log.Fatal(err)
	}
}

// colorHex is color as a window's background takes it.
func colorHex(color ui.Color) string {
	return fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B)
}

type pendingIPCRequest struct {
	ctx   context.Context
	fn    func() ipc.Response
	resCh chan ipc.Response
}

func (a *AppState) startIPCServer(dataDir string) error {
	if a == nil || strings.TrimSpace(dataDir) == "" {
		return nil
	}
	if a.ipcServer != nil {
		return nil
	}
	a.ipcMu.Lock()
	a.ipcClosed = false
	a.ipcMu.Unlock()
	srv := ipc.NewServer(dataDir)
	if err := srv.Start(context.Background(), a.handleIPCRequest); err != nil {
		return err
	}
	a.ipcServer = srv
	a.ipcRunning = true
	a.refreshSettingsData()
	return nil
}

func (a *AppState) cancelPendingIPCRequests() {
	if a == nil {
		return
	}
	a.ipcMu.Lock()
	a.ipcClosed = true
	pending := a.ipcPending
	a.ipcPending = nil
	a.ipcMu.Unlock()
	for _, req := range pending {
		select {
		case req.resCh <- ipc.Response{OK: false, Error: "closing"}:
		default:
		}
	}
}

func (a *AppState) removePendingIPC(target *pendingIPCRequest) {
	if a == nil || target == nil {
		return
	}
	a.ipcMu.Lock()
	for i, req := range a.ipcPending {
		if req == target {
			a.ipcPending = append(a.ipcPending[:i], a.ipcPending[i+1:]...)
			break
		}
	}
	a.ipcMu.Unlock()
}

// drainIPCRequests executes queued IPC requests on the UI thread without ever
// requiring IPC worker goroutines to block synchronously on mygo.RunOnMain.
func (a *AppState) drainIPCRequests() {
	if a == nil {
		return
	}
	a.ipcMu.Lock()
	if len(a.ipcPending) == 0 {
		a.ipcMu.Unlock()
		return
	}
	pending := a.ipcPending
	a.ipcPending = nil
	a.ipcMu.Unlock()

	ran := false
	for _, req := range pending {
		if a.closing.Load() || req.ctx.Err() != nil {
			errMsg := "closing"
			if req.ctx.Err() != nil && !a.closing.Load() {
				errMsg = req.ctx.Err().Error()
			}
			select {
			case req.resCh <- ipc.Response{OK: false, Error: errMsg}:
			default:
			}
			continue
		}
		res := req.fn()
		ran = true
		select {
		case req.resCh <- res:
		default:
		}
	}
	if ran {
		a.redraw()
	}
}

func (a *AppState) stopIPCServer() {
	if a == nil {
		return
	}
	a.cancelPendingIPCRequests()
	srv := a.ipcServer
	a.ipcServer = nil
	a.ipcRunning = false
	if srv != nil {
		_ = srv.Close()
	}
}

func (a *AppState) runOnUISync(ctx context.Context, fn func() ipc.Response) ipc.Response {
	if a == nil || a.closing.Load() {
		return ipc.Response{OK: false, Error: "closing"}
	}
	if !a.nativeUI.Load() && !a.ipcForceQueue {
		return fn()
	}
	req := &pendingIPCRequest{
		ctx:   ctx,
		fn:    fn,
		resCh: make(chan ipc.Response, 1),
	}
	a.ipcMu.Lock()
	if a.ipcClosed || a.closing.Load() {
		a.ipcMu.Unlock()
		return ipc.Response{OK: false, Error: "closing"}
	}
	first := len(a.ipcPending) == 0
	a.ipcPending = append(a.ipcPending, req)
	a.ipcMu.Unlock()

	if first && a.nativeUI.Load() {
		// IPC can create a window. Execute outside rendering even with the
		// Desk hidden, closed, or showing a modal.
		a.deferWindowAction(a.drainIPCRequests)
	}
	select {
	case res := <-req.resCh:
		return res
	case <-ctx.Done():
		a.removePendingIPC(req)
		return ipc.Response{OK: false, Error: ctx.Err().Error()}
	}
}

func (a *AppState) resolveIPCPath(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	if root := a.activeVaultRoot(); root != "" {
		cand := filepath.Clean(filepath.Join(root, filepath.FromSlash(p)))
		if _, err := os.Stat(cand); err == nil {
			return cand
		}
	}
	if a.vault != nil && a.vault.mgr != nil {
		for _, v := range a.vault.mgr.Vaults() {
			cand := filepath.Clean(filepath.Join(v.Root, filepath.FromSlash(p)))
			if _, err := os.Stat(cand); err == nil {
				return cand
			}
		}
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return p
}

func (a *AppState) handleIPCRequest(ctx context.Context, req ipc.Request) ipc.Response {
	switch req.Action {
	case ipc.ActionPing:
		return ipc.Response{OK: true}
	case ipc.ActionFocus:
		return a.runOnUISync(ctx, func() ipc.Response {
			a.ensureMainWindowVisible()
			return ipc.Response{OK: true}
		})
	case ipc.ActionOpen:
		return a.runOnUISync(ctx, func() ipc.Response {
			if err := a.openFromIPC(ctx, req); err != nil {
				return ipc.Response{Error: err.Error()}
			}
			return ipc.Response{OK: true}
		})
	case ipc.ActionCode:
		var waitChs []<-chan struct{}
		resp := a.runOnUISync(ctx, func() ipc.Response {
			paths := req.Paths
			if len(paths) == 0 && strings.TrimSpace(req.Path) != "" {
				paths = []string{req.Path}
			}
			if len(paths) == 0 {
				return ipc.Response{OK: false, Error: "missing_path"}
			}
			for i, rawPath := range paths {
				resolved := a.resolveIPCPath(rawPath)
				if resolved == "" {
					return ipc.Response{OK: false, Error: "missing_path"}
				}
				opts := codeOpenOptions{
					Path:       resolved,
					Mode:       req.Mode,
					Float:      req.Float,
					ReadOnly:   req.ReadOnly,
					SourcePage: req.SourcePage,
				}
				if i == 0 {
					opts.Line = req.Line
					opts.Col = req.Col
				}
				_, wch, err := a.OpenCodeFile(opts)
				if err != nil {
					return ipc.Response{OK: false, Error: err.Error()}
				}
				if req.Wait && wch != nil {
					waitChs = append(waitChs, wch)
				}
			}
			if !req.Float {
				a.ensureMainWindowVisible()
			}
			return ipc.Response{OK: true}
		})
		if !resp.OK || !req.Wait || len(waitChs) == 0 {
			return resp
		}
		for _, ch := range waitChs {
			select {
			case <-ch:
			case <-ctx.Done():
				return ipc.Response{OK: false, Error: ctx.Err().Error()}
			}
		}
		return ipc.Response{OK: true}
	case ipc.ActionReveal:
		return a.runOnUISync(ctx, func() ipc.Response {
			resolved := a.resolveIPCPath(req.Path)
			if resolved == "" {
				return ipc.Response{OK: false, Error: "missing_path"}
			}
			if !a.revealPathInFileTree(resolved) {
				return ipc.Response{OK: false, Error: "path_not_found"}
			}
			a.ensureMainWindowVisible()
			return ipc.Response{OK: true}
		})
	default:
		return ipc.Response{OK: false, Error: "unknown_action"}
	}
}
