package ui

import (
	"runtime"
	"testing"
	"weak"

	"github.com/egoist/mygo"
)

func TestAttachmentOriginReleasesClosedWorkspace(t *testing.T) {
	a := &workspaceApplication{}
	origin, closed := func() (workspaceAttachmentOrigin, weak.Pointer[workspaceWindow]) {
		app := &workspaceWindow{application: a, win: &mygo.Window{}}
		a.windows, a.active = []*workspaceWindow{app}, app
		origin := app.attachmentOrigin()
		if origin.workspace() != app {
			t.Fatal("attachment source did not resolve to its open workspace")
		}
		closed := weak.Make(app)
		a.releaseWindow(app)
		return origin, closed
	}()
	if origin.workspace() != nil {
		t.Fatal("attachment source still resolves after the workspace closes")
	}
	refocus := origin.refocus
	runtime.GC()
	if closed.Value() != nil {
		t.Error("attachment refocus callback kept the closed workspace alive")
	}
	runtime.KeepAlive(refocus)
}
