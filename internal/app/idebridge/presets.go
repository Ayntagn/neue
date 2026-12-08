package idebridge

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// Preset identifiers matching settings.ExternalIDEPreset.
const (
	PresetVSCode   = "vscode"
	PresetCursor   = "cursor"
	PresetZed      = "zed"
	PresetWindsurf = "windsurf"
	PresetCustom   = "custom"
)

var (
	// ErrInvalidTemplate indicates a malformed or empty command template.
	ErrInvalidTemplate = errors.New("idebridge: invalid command template")
	// ErrMissingFilePlaceholder indicates a command template lacks {file}.
	ErrMissingFilePlaceholder = errors.New("idebridge: command template must contain {file}")
	// ErrCommandNotFound indicates the configured IDE binary could not be located.
	ErrCommandNotFound = errors.New("idebridge: IDE command not found")
	// ErrSessionNotFound indicates the requested session does not exist or has closed.
	ErrSessionNotFound = errors.New("idebridge: session not found")
	// ErrManagerClosed indicates Open was called after CloseAll.
	ErrManagerClosed = errors.New("idebridge: manager is closed")
	// ErrNoAppTarget indicates no macOS application name or .app bundle could be
	// resolved for the session's IDE command (e.g. a pure CLI binary).
	ErrNoAppTarget = errors.New("idebridge: no application target available for IDE")
)

// Preset describes a supported external IDE CLI template and macOS fallback locations.
type Preset struct {
	ID          string   // "vscode", "cursor", "zed", "windsurf", "custom"
	Name        string   // "VS Code", "Cursor", "Zed", "Windsurf", "Custom"
	Command     string   // e.g. "code --wait {file}"
	MacAppName  string   // e.g. "Visual Studio Code", "Cursor", "Zed", "Windsurf"
	MacBinPaths []string // fallback binary paths inside /Applications/*.app/...
}

var builtinPresets = []Preset{
	{
		ID:         PresetVSCode,
		Name:       "VS Code",
		Command:    "code --wait {file}",
		MacAppName: "Visual Studio Code",
		MacBinPaths: []string{
			"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code",
			"~/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code",
			"/opt/homebrew/bin/code",
			"/usr/local/bin/code",
		},
	},
	{
		ID:         PresetCursor,
		Name:       "Cursor",
		Command:    "cursor --wait {file}",
		MacAppName: "Cursor",
		MacBinPaths: []string{
			"/Applications/Cursor.app/Contents/Resources/app/bin/cursor",
			"~/Applications/Cursor.app/Contents/Resources/app/bin/cursor",
			"/opt/homebrew/bin/cursor",
			"/usr/local/bin/cursor",
		},
	},
	{
		ID:         PresetZed,
		Name:       "Zed",
		Command:    "zed --wait {file}",
		MacAppName: "Zed",
		MacBinPaths: []string{
			"/Applications/Zed.app/Contents/MacOS/cli",
			"~/Applications/Zed.app/Contents/MacOS/cli",
			"/opt/homebrew/bin/zed",
			"/usr/local/bin/zed",
		},
	},
	{
		ID:         PresetWindsurf,
		Name:       "Windsurf",
		Command:    "windsurf --wait {file}",
		MacAppName: "Windsurf",
		MacBinPaths: []string{
			"/Applications/Windsurf.app/Contents/Resources/app/bin/windsurf",
			"~/Applications/Windsurf.app/Contents/Resources/app/bin/windsurf",
			"/opt/homebrew/bin/windsurf",
			"/usr/local/bin/windsurf",
		},
	},
	{
		ID:   PresetCustom,
		Name: "Custom",
	},
}

// Presets returns a copy of all built-in IDE presets in display order.
func Presets() []Preset {
	out := make([]Preset, len(builtinPresets))
	for i, p := range builtinPresets {
		if len(p.MacBinPaths) > 0 {
			p.MacBinPaths = append([]string(nil), p.MacBinPaths...)
		}
		out[i] = p
	}
	return out
}

// PresetByID looks up a built-in preset by its ID.
func PresetByID(id string) (Preset, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, p := range builtinPresets {
		if p.ID == id {
			if len(p.MacBinPaths) > 0 {
				p.MacBinPaths = append([]string(nil), p.MacBinPaths...)
			}
			return p, true
		}
	}
	return Preset{}, false
}

// CommandVars supplies placeholder values for FormatCommand.
type CommandVars struct {
	File string
	Line int
	Ext  string // with or without leading dot; substituted without leading dot
}

// DetectCommand resolves the binary path, command template, and display name for
// the given preset and custom command template.
func DetectCommand(preset, customCmd string) (resolvedBin string, template string, displayName string, found bool) {
	id := strings.ToLower(strings.TrimSpace(preset))
	if id == "" {
		id = PresetVSCode
	}
	spec, ok := PresetByID(id)
	if !ok {
		return "", "", "", false
	}
	displayName = spec.Name
	if id == PresetCustom {
		template = strings.TrimSpace(customCmd)
	} else {
		template = spec.Command
	}
	if template == "" || !strings.Contains(template, "{file}") {
		return "", template, displayName, false
	}
	tokens, err := SplitCommand(template)
	if err != nil || len(tokens) == 0 {
		return "", template, displayName, false
	}
	resolved, ok := resolveBinary(tokens[0], spec.MacBinPaths)
	if !ok {
		return "", template, displayName, false
	}
	return resolved, template, displayName, true
}

// SplitCommand splits a command template into tokens, honoring single quotes,
// double quotes, and backslash escapes outside single quotes.
func SplitCommand(cmdline string) ([]string, error) {
	var (
		tokens  []string
		cur     strings.Builder
		inToken bool
		inS     bool
		inD     bool
		escaped bool
	)
	for i := 0; i < len(cmdline); i++ {
		c := cmdline[i]
		if escaped {
			cur.WriteByte(c)
			inToken = true
			escaped = false
			continue
		}
		if inS {
			if c == '\'' {
				inS = false
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if inD {
			switch c {
			case '"':
				inD = false
			case '\\':
				if i+1 < len(cmdline) && (cmdline[i+1] == '"' || cmdline[i+1] == '\\' || cmdline[i+1] == '$' || cmdline[i+1] == '`') {
					escaped = true
				} else {
					cur.WriteByte(c)
				}
			default:
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\\':
			escaped = true
			inToken = true
		case '\'':
			inS = true
			inToken = true
		case '"':
			inD = true
			inToken = true
		case ' ', '\t', '\r', '\n':
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
		default:
			cur.WriteByte(c)
			inToken = true
		}
	}
	if escaped || inS || inD {
		return nil, ErrInvalidTemplate
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}

// FormatCommand parses template, validates that {file} is present, substitutes
// {file}, {line}, and {ext}, and returns the executable path and argument list.
func FormatCommand(template, resolvedBin string, vars CommandVars) (bin string, args []string, err error) {
	template = strings.TrimSpace(template)
	if template == "" {
		return "", nil, ErrInvalidTemplate
	}
	tokens, err := SplitCommand(template)
	if err != nil || len(tokens) == 0 {
		return "", nil, ErrInvalidTemplate
	}
	hasFile := false
	for _, tok := range tokens[1:] {
		if strings.Contains(tok, "{file}") {
			hasFile = true
			break
		}
	}
	if !hasFile {
		return "", nil, ErrMissingFilePlaceholder
	}
	lineStr := "1"
	if vars.Line > 0 {
		lineStr = strconv.Itoa(vars.Line)
	}
	extStr := strings.TrimPrefix(strings.TrimSpace(vars.Ext), ".")
	if extStr == "" {
		extStr = "txt"
	}
	replacer := strings.NewReplacer(
		"{file}", vars.File,
		"{line}", lineStr,
		"{ext}", extStr,
	)
	bin = resolvedBin
	if bin == "" {
		bin = expandHome(tokens[0])
	}
	args = make([]string, len(tokens)-1)
	for i, tok := range tokens[1:] {
		args[i] = replacer.Replace(tok)
	}
	return bin, args, nil
}

func resolveBinary(bin string, fallbackPaths []string) (string, bool) {
	bin = expandHome(strings.TrimSpace(bin))
	if bin == "" {
		return "", false
	}
	// Explicit path (absolute or relative with separator).
	if strings.ContainsRune(bin, filepath.Separator) || strings.ContainsRune(bin, '/') {
		if isExecutableFile(bin) {
			if abs, err := filepath.Abs(bin); err == nil {
				return abs, true
			}
			return bin, true
		}
		return "", false
	}
	// Standard PATH lookup first.
	if found, err := exec.LookPath(bin); err == nil && found != "" {
		return found, true
	}
	// Preset macOS app bundle CLI locations & standard Homebrew/local paths.
	candidates := make([]string, 0, len(fallbackPaths)+2)
	candidates = append(candidates, fallbackPaths...)
	candidates = append(candidates,
		filepath.Join("/opt/homebrew/bin", bin),
		filepath.Join("/usr/local/bin", bin),
	)
	for _, candidate := range candidates {
		path := expandHome(candidate)
		if isExecutableFile(path) {
			return path, true
		}
	}
	return "", false
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return info.Mode().Perm()&0o111 != 0
}

// ResolveMacAppTarget resolves a macOS .app bundle path (for example
// "/Applications/Sublime Text.app") from a CLI binary path, following symlinks
// first. Returns "" when resolvedBin does not reside inside a .app bundle.
func ResolveMacAppTarget(resolvedBin string) string {
	path := expandHome(strings.TrimSpace(resolvedBin))
	if path == "" {
		return ""
	}
	if realPath, err := filepath.EvalSymlinks(path); err == nil && realPath != "" {
		if app := extractMacAppBundle(realPath); app != "" {
			return app
		}
	}
	return extractMacAppBundle(path)
}

func extractMacAppBundle(path string) string {
	cleaned := filepath.Clean(path)
	if cleaned == "" || cleaned == "." || cleaned == string(filepath.Separator) {
		return ""
	}
	// Walk ancestors (never matching the binary filename itself) and return
	// the outermost *.app bundle directory containing the binary.
	var outermost string
	cur := filepath.Dir(cleaned)
	for {
		base := filepath.Base(cur)
		if len(base) > 4 && strings.EqualFold(base[len(base)-4:], ".app") {
			outermost = cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return outermost
}
