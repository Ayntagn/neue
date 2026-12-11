package window

import "github.com/egoist/mygo"

// Publish an immutable native-window list only on ownership changes. PTY,
// file watcher, autosave and highlighter goroutines never read the UI maps.
func (a *AppState) publishFloatingWindows() {
	if len(a.floating) == 0 {
		a.floatingWindows.Store(nil)
		return
	}
	wins := make([]*mygo.Window, 0, len(a.floating))
	for _, fp := range a.floating {
		if fp.win != nil {
			wins = append(wins, fp.win)
		}
	}
	a.floatingWindows.Store(&wins)
}

func (a *AppState) wakeFloatingWindows() {
	if all := a.floatingWindows.Load(); all != nil {
		for _, w := range *all {
			w.Invalidate()
		}
	}
}

// deferWindowAction is asynchronous on a native host, including when called
// by a View or a menu on the UI thread. It can also wake a windowless Mac app.
func (a *AppState) deferWindowAction(fn func()) {
	if !a.nativeUI.Load() {
		fn()
		return
	}
	run := func() {
		if !a.closing.Load() {
			fn()
		}
	}
	if w := a.mainWindowPtr.Load(); w != nil {
		w.Update(run)
	} else if all := a.floatingWindows.Load(); all != nil && len(*all) != 0 {
		(*all)[0].Update(run)
	} else {
		go mygo.RunOnMain(run)
	}
}
