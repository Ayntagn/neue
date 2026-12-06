package externalcode

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
)

var ErrLidelleNotFound = errors.New("could not find the local Lidelle executable")

type launchCommand struct {
	executable string
	arguments  []string
}

func lidelleLauncher(systemApplications string) (launchCommand, error) {
	var candidates []string
	home, _ := os.UserHomeDir()
	switch runtime.GOOS {
	case "darwin":
		applications := []string{systemApplications}
		if home != "" {
			applications = append(applications, filepath.Join(home, "Applications"))
		}
		for _, directory := range applications {
			candidates = append(candidates, filepath.Join(directory, "Lidelle.app", "Contents", "MacOS", "Lidelle"))
		}
	case "windows":
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates, filepath.Join(local, "Programs", "Lidelle", "Lidelle.exe"))
		}
	}
	if runtime.GOOS == "windows" {
		candidates = append(candidates, "Lidelle.exe")
	} else {
		candidates = append(candidates, "lidelle")
		if home != "" {
			candidates = append(candidates, filepath.Join(home, ".local", "bin", "lidelle"), filepath.Join(home, "bin", "lidelle"))
		}
	}
	for _, candidate := range candidates {
		if path, err := exec.LookPath(candidate); err == nil {
			return launchCommand{executable: path}, nil
		}
	}
	return launchCommand{}, ErrLidelleNotFound
}
