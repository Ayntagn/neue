package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"runtime/debug"

	"cyberwriter/ui"
)

const version = "v0.4.0"

func init() {
	// Keep Go heap headroom tight for desktop memory footprint unless the user
	// explicitly overrides GOGC or GOMEMLIMIT.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(128 << 20)
	}
}

func main() {
	vault := flag.String("vault", "", "open a Vault directory on startup")
	showVersion := flag.Bool("version", false, "print the application version")
	flag.Parse()
	if *showVersion {
		fmt.Println("object-N/A", version)
		return
	}
	if err := ui.Run(*vault); err != nil {
		log.Fatal(err)
	}
}
