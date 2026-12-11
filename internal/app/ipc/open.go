package ipc

import (
	"errors"
	"net/url"
	"strings"
)

// IsWebOpenTarget recognizes an HTTP(S) scheme before a CLI target is treated
// as a filesystem path. ValidateOpen checks the rest of the URL.
func IsWebOpenTarget(raw string) bool {
	scheme, _, ok := strings.Cut(strings.TrimSpace(raw), ":")
	return ok && (strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https"))
}

// ValidateOpen checks ActionOpen's target and placement before either client
// or host does any filesystem, network or window work.
func (r Request) ValidateOpen() error {
	if r.Split && r.Float {
		return errors.New("cannot combine --split with --float")
	}
	raw := strings.TrimSpace(r.URL)
	path := strings.TrimSpace(r.Path)
	if raw == "" {
		if path == "" {
			return errors.New("missing_path")
		}
		return nil
	}
	if path != "" || strings.TrimSpace(r.Heading) != "" {
		return errors.New("open expects a note with optional heading or a URL, not both")
	}
	if !IsWebOpenTarget(raw) {
		return errors.New("unsupported open URL; use an HTTP(S) URL or a local note path")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return errors.New("open expects an HTTP(S) URL with a host")
	}
	return nil
}
