package main

// Brand artwork (assets/icon.png, assets/brand.svg, and packaging/object-n-a.icns)
// is original checked-in object-N-A artwork configured in mygo.json.

import (
	"cmp"
	"fmt"
	"os"
	"runtime/debug"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/ui/window"
	"github.com/egoist/mygo"
)

func main() {
	// Keep Go's heap compact (~40-50% smaller than default GOGC=100) unless
	// explicitly overridden by the user's GOGC environment variable.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
	// The version is mygo.json's, which a packaged build carries; a build
	// of go run has none.
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(cmp.Or(mygo.App.Version(), "dev"))
		return
	}
	// A development build checks what the editor's rewrites declare.
	manifest.Checked = mygo.IsDev()
	storage.VerifyOnAutosave = mygo.IsDev()
	window.MustRun()
}
