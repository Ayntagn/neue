package idebridge

import "strings"

var langExtensions = map[string]string{
	"go":          ".go",
	"golang":      ".go",
	"zig":         ".zig",
	"rust":        ".rs",
	"rs":          ".rs",
	"python":      ".py",
	"py":          ".py",
	"python3":     ".py",
	"typescript":  ".ts",
	"ts":          ".ts",
	"tsx":         ".tsx",
	"javascript":  ".js",
	"js":          ".js",
	"jsx":         ".jsx",
	"c":           ".c",
	"cpp":         ".cpp",
	"c++":         ".cpp",
	"cc":          ".cpp",
	"cxx":         ".cpp",
	"objc":        ".m",
	"objective-c": ".m",
	"objectivec":  ".m",
	"swift":       ".swift",
	"java":        ".java",
	"kotlin":      ".kt",
	"kt":          ".kt",
	"bash":        ".sh",
	"sh":          ".sh",
	"zsh":         ".sh",
	"shell":       ".sh",
	"sql":         ".sql",
	"json":        ".json",
	"jsonc":       ".json",
	"yaml":        ".yaml",
	"yml":         ".yaml",
	"toml":        ".toml",
	"html":        ".html",
	"htm":         ".html",
	"css":         ".css",
	"scss":        ".scss",
	"markdown":    ".md",
	"md":          ".md",
	"latex":       ".tex",
	"tex":         ".tex",
	"lua":         ".lua",
	"ruby":        ".rb",
	"rb":          ".rb",
	"php":         ".php",
	"xml":         ".xml",
	"dockerfile":  ".dockerfile",
	"docker":      ".dockerfile",
}

// ExtForLanguage returns the file extension (including leading dot) for a
// fenced code block language identifier, falling back to ".txt".
func ExtForLanguage(lang string) string {
	lang = strings.TrimSpace(lang)
	if lang == "" {
		return ".txt"
	}
	// Fence info strings may carry extra metadata after whitespace (e.g. `go title="main.go"`).
	if fields := strings.Fields(lang); len(fields) > 0 {
		lang = fields[0]
	}
	lang = strings.ToLower(strings.TrimPrefix(lang, "."))
	if ext, ok := langExtensions[lang]; ok {
		return ext
	}
	return ".txt"
}
