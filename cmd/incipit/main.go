package main

// Brand artwork (assets/icon.png, assets/brand.svg, and packaging/object-n-a.icns)
// is original checked-in object-N-A artwork configured in mygo.json.

import (
	"cmp"
	"os"
	"runtime/debug"

	"github.com/caelyreth/incipit/internal/app/cli"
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
	cli.Version = cmp.Or(mygo.App.Version(), "dev")
	if cli.IsCLICommand(os.Args[1:]) {
		os.Exit(cli.Run(os.Args[1:]))
	}
	// A development build checks what the editor's rewrites declare.
	manifest.Checked = mygo.IsDev()
	storage.VerifyOnAutosave = mygo.IsDev()
	window.MustRun()
}
