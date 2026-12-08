package keymap

import (
	"sync"

	"github.com/caelyreth/incipit/internal/app/manifest"
	"github.com/caelyreth/incipit/internal/editor/policy"
)

var (
	defaultCatalogOnce sync.Once
	defaultCatalog     policy.Catalog
)

func testCatalog() policy.Catalog {
	defaultCatalogOnce.Do(func() {
		prog, err := manifest.Compile(nil, false)
		if err != nil {
			panic(err)
		}
		defaultCatalog = prog.Catalog()
	})
	return defaultCatalog
}

// declared is the product's commands for the current platform.
func declared() []Command {
	return declaredFor(PlatformCurrent)
}

func declaredFor(platform Platform) []Command {
	return DeclaredFor(testCatalog(), platform)
}

// defaulted are the declared commands with a default key.
func defaulted() []Command {
	return defaultedFor(PlatformCurrent)
}

func defaultedFor(platform Platform) []Command {
	var out []Command
	for _, c := range declaredFor(platform) {
		if c.Default.Valid() {
			out = append(out, c)
		}
	}
	return out
}
