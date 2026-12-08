package locales

import "runtime"

// RevealInFileManager returns the platform-native label for revealing a file
// or folder in the system file manager.
func RevealInFileManager() string {
	return revealInFileManager(runtime.GOOS)
}

func revealInFileManager(goos string) string {
	switch goos {
	case "darwin":
		return ShowInFinder()
	case "windows":
		return ShowInExplorer()
	default:
		return ShowInFileManager()
	}
}
