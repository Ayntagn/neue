package settings

import "strings"

// External IDE preset IDs.
const (
	ExternalIDEPresetVSCode   = "vscode"
	ExternalIDEPresetCursor   = "cursor"
	ExternalIDEPresetZed      = "zed"
	ExternalIDEPresetWindsurf = "windsurf"
	ExternalIDEPresetCustom   = "custom"

	DefaultExternalIDEPreset = ExternalIDEPresetVSCode
)

// ExternalIDEPresets lists all valid external IDE preset IDs in display order.
var ExternalIDEPresets = []string{
	ExternalIDEPresetVSCode,
	ExternalIDEPresetCursor,
	ExternalIDEPresetZed,
	ExternalIDEPresetWindsurf,
	ExternalIDEPresetCustom,
}

// ValidExternalIDEPreset reports whether preset is a recognized external IDE preset ID.
func ValidExternalIDEPreset(preset string) bool {
	switch preset {
	case ExternalIDEPresetVSCode,
		ExternalIDEPresetCursor,
		ExternalIDEPresetZed,
		ExternalIDEPresetWindsurf,
		ExternalIDEPresetCustom:
		return true
	default:
		return false
	}
}

// ExternalIDESettings configures launching code blocks in an external IDE.
type ExternalIDESettings struct {
	ExternalIDEPreset      string
	ExternalIDECommand     string
	ExternalIDEReturnFocus bool
}

// DefaultExternalIDE returns the default external IDE configuration.
func DefaultExternalIDE() ExternalIDESettings {
	return ExternalIDESettings{
		ExternalIDEPreset:      DefaultExternalIDEPreset,
		ExternalIDEReturnFocus: true,
	}
}

// Normalized returns a copy with valid preset and trimmed custom command.
func (s ExternalIDESettings) Normalized() ExternalIDESettings {
	preset := strings.ToLower(strings.TrimSpace(s.ExternalIDEPreset))
	if !ValidExternalIDEPreset(preset) {
		preset = DefaultExternalIDEPreset
	}
	s.ExternalIDEPreset = preset
	s.ExternalIDECommand = strings.TrimSpace(s.ExternalIDECommand)
	return s
}

// Apply mutates a candidate external IDE setting and reports whether the change was valid.
func (s *ExternalIDESettings) Apply(change ExternalIDEChange) bool {
	if s == nil {
		return false
	}
	switch change.Kind {
	case SetExternalIDEPreset:
		preset := strings.ToLower(strings.TrimSpace(change.Preset))
		if !ValidExternalIDEPreset(preset) {
			return false
		}
		s.ExternalIDEPreset = preset
	case SetExternalIDECommand:
		cmd := strings.TrimSpace(change.Command)
		if strings.ContainsAny(cmd, "\r\n") {
			return false
		}
		s.ExternalIDECommand = cmd
	case SetExternalIDEReturnFocus:
		s.ExternalIDEReturnFocus = change.ReturnFocus
	default:
		return false
	}
	return true
}
