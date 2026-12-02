package externalcode

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

// ErrZedNotFound indicates that a local Zed CLI was not found.
var ErrZedNotFound = errors.New("could not find the local Zed command")

type launchCommand struct {
	executable string
	arguments  []string
}

func zedLauncher() (launchCommand, error) {
	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = append(candidates, "zed")
		applications := []string{"/Applications"}
		if home, err := os.UserHomeDir(); err == nil {
			applications = append(applications, filepath.Join(home, "Applications"))
		}
		for _, edition := range []string{"Zed.app", "Zed Preview.app", "Zed Nightly.app"} {
			for _, directory := range applications {
				candidates = append(candidates, filepath.Join(directory, edition, "Contents", "MacOS", "cli"))
			}
		}
	case "windows":
		if path, err := exec.LookPath("zed.exe"); err == nil {
			// In the installed layout, the GUI and CLI have the same name.
			candidates = append(candidates, filepath.Join(filepath.Dir(path), "bin", "zed.exe"), path)
		}
		var programs []string
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			programs = append(programs, filepath.Join(local, "Programs"))
		}
		for _, name := range []string{"ProgramFiles", "ProgramFiles(x86)", "ProgramW6432"} {
			if directory := os.Getenv(name); directory != "" {
				programs = append(programs, directory)
			}
		}
		for _, edition := range []string{"Zed", "Zed Preview", "Zed Nightly"} {
			for _, directory := range programs {
				candidates = append(candidates, filepath.Join(directory, edition, "bin", "zed.exe"))
			}
		}
	case "linux":
		candidates = append(candidates, "zeditor", "zed")
		if home, err := os.UserHomeDir(); err == nil {
			candidates = append(candidates, filepath.Join(home, ".local", "bin", "zed"))
		}
	default:
		candidates = append(candidates, "zed")
	}
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			if runtime.GOOS == "linux" && candidate == "zed" && filepath.Base(filepath.Dir(path)) == "sbin" {
				// This name is also used by the ZFS event daemon.
				continue
			}
			return launchCommand{executable: path}, nil
		}
	}
	return launchCommand{}, ErrZedNotFound
}
