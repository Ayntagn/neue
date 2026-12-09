package settings

import (
	"fmt"
	"hash/fnv"
	"net/url"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// Terminal start directory modes.
const (
	TerminalStartDirNote  = "note"
	TerminalStartDirVault = "vault"
	TerminalStartDirHome  = "home"

	DefaultTerminalStartDir = TerminalStartDirNote
)

// TerminalStartDirs lists all valid terminal start directory choices in display order.
var TerminalStartDirs = []string{
	TerminalStartDirNote,
	TerminalStartDirVault,
	TerminalStartDirHome,
}

// Terminal font size bounds and default.
const (
	MinTerminalFontSize     = 10
	MaxTerminalFontSize     = 24
	DefaultTerminalFontSize = 13
)

// Terminal scrollback choices and default.
const DefaultTerminalScrollback = 5000

// TerminalScrollbacks lists all valid terminal scrollback buffer line counts.
var TerminalScrollbacks = []int{1000, 3000, 5000, 10000}

// Terminal cursor styles.
const (
	TerminalCursorBar       = "bar"
	TerminalCursorBlock     = "block"
	TerminalCursorUnderline = "underline"

	DefaultTerminalCursorStyle = TerminalCursorBar
)

// TerminalCursorStyles lists all valid terminal cursor styles in display order.
var TerminalCursorStyles = []string{
	TerminalCursorBar,
	TerminalCursorBlock,
	TerminalCursorUnderline,
}

// Browser note link targets.
const (
	BrowserLinkTargetLite   = "lite"
	BrowserLinkTargetSystem = "system"

	DefaultBrowserNoteLinkTarget = BrowserLinkTargetLite
)

// BrowserNoteLinkTargets lists all valid link open target choices.
var BrowserNoteLinkTargets = []string{
	BrowserLinkTargetLite,
	BrowserLinkTargetSystem,
}

// Browser web escalation strategies.
const (
	BrowserEscalationWebKit = "webkit"
	BrowserEscalationSystem = "system"
	BrowserEscalationAsk    = "ask"
)

// BrowserWebEscalations lists all valid web escalation choices.
var BrowserWebEscalations = []string{
	BrowserEscalationWebKit,
	BrowserEscalationSystem,
	BrowserEscalationAsk,
}

// DefaultBrowserWebEscalation returns "webkit" on macOS and "system" elsewhere.
func DefaultBrowserWebEscalation() string {
	if runtime.GOOS == "darwin" {
		return BrowserEscalationWebKit
	}
	return BrowserEscalationSystem
}

// Browser image loading policies.
const (
	BrowserImagesAuto  = "auto"
	BrowserImagesClick = "click"
	BrowserImagesOff   = "off"

	DefaultBrowserImages = BrowserImagesAuto
)

// BrowserImageModes lists all valid browser image loading modes.
var BrowserImageModes = []string{
	BrowserImagesAuto,
	BrowserImagesClick,
	BrowserImagesOff,
}

// Browser idle tab unload choices and default.
const DefaultBrowserIdleUnloadMinutes = 5

// BrowserIdleUnloadOptions lists all valid idle unload durations in minutes.
var BrowserIdleUnloadOptions = []int{2, 5, 15}

// Browser search engines.
const (
	BrowserSearchDDG    = "ddg"
	BrowserSearchKagi   = "kagi"
	BrowserSearchBing   = "bing"
	BrowserSearchCustom = "custom"

	DefaultBrowserSearchEngine = BrowserSearchDDG
	DefaultBrowserClipFolder   = "Clippings"
)

// BrowserSearchEngines lists all valid search engine choices.
var BrowserSearchEngines = []string{
	BrowserSearchDDG,
	BrowserSearchKagi,
	BrowserSearchBing,
	BrowserSearchCustom,
}

// MaxBrowserBookmarks caps the number of persisted browser bookmarks.
const MaxBrowserBookmarks = 200

// BrowserBookmark is a pinned web bookmark shown on the browser bookmarks bar.
type BrowserBookmark struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// TerminalSettings configures the integrated terminal tool.
type TerminalSettings struct {
	Enabled      bool
	Shell        string
	LoginShell   bool
	StartDir     string
	FontSize     int
	Scrollback   int
	CursorStyle  string
	OptionAsMeta bool
	ConfirmClose bool
}

// BrowserSettings configures the built-in lite browser and web escalation tools.
type BrowserSettings struct {
	Enabled              bool
	NoteLinkTarget       string
	WebEscalation        string
	SuggestWebForJS      bool
	PreferMarkdown       bool
	Images               string
	IdleUnloadMinutes    int
	SearchEngine         string
	CustomSearchURL      string
	ClipFolder           string
	RememberLogins       bool
	ShareCookiesWithLite bool
	ShowBookmarksBar     bool
	Bookmarks            []BrowserBookmark
}

// ToolkitSettings groups the integrated terminal and built-in browser settings.
type ToolkitSettings struct {
	Terminal TerminalSettings
	Browser  BrowserSettings
}

// DefaultTerminal returns the default integrated terminal configuration.
func DefaultTerminal() TerminalSettings {
	return TerminalSettings{
		Enabled:      true,
		Shell:        "",
		LoginShell:   true,
		StartDir:     DefaultTerminalStartDir,
		FontSize:     DefaultTerminalFontSize,
		Scrollback:   DefaultTerminalScrollback,
		CursorStyle:  DefaultTerminalCursorStyle,
		OptionAsMeta: false,
		ConfirmClose: true,
	}
}

// DefaultBrowser returns the default built-in browser configuration.
func DefaultBrowser() BrowserSettings {
	return BrowserSettings{
		Enabled:              true,
		NoteLinkTarget:       DefaultBrowserNoteLinkTarget,
		WebEscalation:        DefaultBrowserWebEscalation(),
		SuggestWebForJS:      true,
		PreferMarkdown:       true,
		Images:               DefaultBrowserImages,
		IdleUnloadMinutes:    DefaultBrowserIdleUnloadMinutes,
		SearchEngine:         DefaultBrowserSearchEngine,
		CustomSearchURL:      "",
		ClipFolder:           DefaultBrowserClipFolder,
		RememberLogins:       true,
		ShareCookiesWithLite: true,
		ShowBookmarksBar:     true,
	}
}

// DefaultToolkit returns the default Toolkit configuration.
func DefaultToolkit() ToolkitSettings {
	return ToolkitSettings{
		Terminal: DefaultTerminal(),
		Browser:  DefaultBrowser(),
	}
}

// ValidTerminalStartDir reports whether v is a valid TerminalSettings.StartDir.
func ValidTerminalStartDir(v string) bool {
	switch v {
	case TerminalStartDirNote, TerminalStartDirVault, TerminalStartDirHome:
		return true
	}
	return false
}

// ValidTerminalScrollback reports whether v is a valid TerminalSettings.Scrollback.
func ValidTerminalScrollback(v int) bool {
	switch v {
	case 1000, 3000, 5000, 10000:
		return true
	}
	return false
}

// ValidTerminalCursorStyle reports whether v is a valid TerminalSettings.CursorStyle.
func ValidTerminalCursorStyle(v string) bool {
	switch v {
	case TerminalCursorBar, TerminalCursorBlock, TerminalCursorUnderline:
		return true
	}
	return false
}

// ValidBrowserNoteLinkTarget reports whether v is a valid BrowserSettings.NoteLinkTarget.
func ValidBrowserNoteLinkTarget(v string) bool {
	switch v {
	case BrowserLinkTargetLite, BrowserLinkTargetSystem:
		return true
	}
	return false
}

// ValidBrowserWebEscalation reports whether v is a valid BrowserSettings.WebEscalation.
func ValidBrowserWebEscalation(v string) bool {
	switch v {
	case BrowserEscalationWebKit, BrowserEscalationSystem, BrowserEscalationAsk:
		return true
	}
	return false
}

// ValidBrowserImages reports whether v is a valid BrowserSettings.Images mode.
func ValidBrowserImages(v string) bool {
	switch v {
	case BrowserImagesAuto, BrowserImagesClick, BrowserImagesOff:
		return true
	}
	return false
}

// ValidBrowserIdleUnloadMinutes reports whether v is a valid BrowserSettings.IdleUnloadMinutes.
func ValidBrowserIdleUnloadMinutes(v int) bool {
	switch v {
	case 2, 5, 15:
		return true
	}
	return false
}

// ValidBrowserSearchEngine reports whether v is a valid BrowserSettings.SearchEngine.
func ValidBrowserSearchEngine(v string) bool {
	switch v {
	case BrowserSearchDDG, BrowserSearchKagi, BrowserSearchBing, BrowserSearchCustom:
		return true
	}
	return false
}

// NormalizeBrowserClipFolder validates and normalizes a BrowserSettings.ClipFolder
// value as a clean relative subfolder path inside a vault. Empty input defaults to
// DefaultBrowserClipFolder ("Clippings"). Absolute paths, drive letters, ".." or "."
// traversal segments, backslashes, and control/null bytes are rejected.
func NormalizeBrowserClipFolder(raw string) (string, bool) {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == 0 || c == '\r' || c == '\n' || c == '\\' || c < 0x20 || c == 0x7f {
			return "", false
		}
	}
	v := strings.TrimSpace(raw)
	if v == "" {
		return DefaultBrowserClipFolder, true
	}
	if strings.HasPrefix(v, "/") || filepath.IsAbs(v) || filepath.VolumeName(v) != "" {
		return "", false
	}
	v = strings.TrimRight(v, "/")
	if v == "" {
		return "", false
	}
	for _, seg := range strings.Split(v, "/") {
		trimmedSeg := strings.TrimSpace(seg)
		if seg == "" || seg == "." || seg == ".." || trimmedSeg == "." || trimmedSeg == ".." {
			return "", false
		}
		if len(seg) >= 2 && ((seg[0] >= 'a' && seg[0] <= 'z') || (seg[0] >= 'A' && seg[0] <= 'Z')) && seg[1] == ':' {
			return "", false
		}
	}
	cleaned := path.Clean(v)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "/") || strings.HasPrefix(cleaned, "../") || cleaned != v {
		return "", false
	}
	return v, true
}

// ValidBrowserClipFolder reports whether v is a safe relative BrowserSettings.ClipFolder.
func ValidBrowserClipFolder(v string) bool {
	_, ok := NormalizeBrowserClipFolder(v)
	return ok
}

// Normalized returns a copy of s with valid enums, bounded font size, and trimmed strings.
func (s TerminalSettings) Normalized() TerminalSettings {
	s.Shell = cleanSingleLine(s.Shell)
	s.StartDir = strings.ToLower(strings.TrimSpace(s.StartDir))
	if !ValidTerminalStartDir(s.StartDir) {
		s.StartDir = DefaultTerminalStartDir
	}
	if s.FontSize == 0 {
		s.FontSize = DefaultTerminalFontSize
	} else {
		s.FontSize = max(MinTerminalFontSize, min(s.FontSize, MaxTerminalFontSize))
	}
	if !ValidTerminalScrollback(s.Scrollback) {
		s.Scrollback = DefaultTerminalScrollback
	}
	s.CursorStyle = strings.ToLower(strings.TrimSpace(s.CursorStyle))
	if !ValidTerminalCursorStyle(s.CursorStyle) {
		s.CursorStyle = DefaultTerminalCursorStyle
	}
	return s
}

// Normalized returns a copy of s with valid enums and trimmed strings.
func (s BrowserSettings) Normalized() BrowserSettings {
	s.NoteLinkTarget = strings.ToLower(strings.TrimSpace(s.NoteLinkTarget))
	if !ValidBrowserNoteLinkTarget(s.NoteLinkTarget) {
		s.NoteLinkTarget = DefaultBrowserNoteLinkTarget
	}
	s.WebEscalation = strings.ToLower(strings.TrimSpace(s.WebEscalation))
	if !ValidBrowserWebEscalation(s.WebEscalation) {
		s.WebEscalation = DefaultBrowserWebEscalation()
	}
	s.Images = strings.ToLower(strings.TrimSpace(s.Images))
	if !ValidBrowserImages(s.Images) {
		s.Images = DefaultBrowserImages
	}
	if !ValidBrowserIdleUnloadMinutes(s.IdleUnloadMinutes) {
		s.IdleUnloadMinutes = DefaultBrowserIdleUnloadMinutes
	}
	s.SearchEngine = strings.ToLower(strings.TrimSpace(s.SearchEngine))
	if !ValidBrowserSearchEngine(s.SearchEngine) {
		s.SearchEngine = DefaultBrowserSearchEngine
	}
	s.CustomSearchURL = cleanSingleLine(s.CustomSearchURL)
	if norm, ok := NormalizeBrowserClipFolder(s.ClipFolder); ok {
		s.ClipFolder = norm
	} else {
		s.ClipFolder = DefaultBrowserClipFolder
	}
	s.Bookmarks = NormalizeBrowserBookmarks(s.Bookmarks)
	return s
}

// NormalizeBrowserBookmarkURL validates and normalizes a bookmark URL, keeping
// only valid http:// or https:// URLs with a non-empty host. It returns the
// normalized URL, a canonical deduplication key, and whether the URL is valid.
func NormalizeBrowserBookmarkURL(raw string) (canonical string, key string, ok bool) {
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == 0 || c == '\r' || c == '\n' || c < 0x20 || c == 0x7f {
			return "", "", false
		}
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", "", false
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	canonical = u.String()

	keyURL := *u
	if keyURL.Path == "/" {
		keyURL.Path = ""
	}
	if port := keyURL.Port(); (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		h := keyURL.Hostname()
		if strings.Contains(h, ":") {
			keyURL.Host = "[" + h + "]"
		} else {
			keyURL.Host = h
		}
	}
	return canonical, keyURL.String(), true
}

// NormalizeBrowserBookmarks cleans, deduplicates, caps, and assigns deterministic
// IDs to a browser bookmark slice.
func NormalizeBrowserBookmarks(raw []BrowserBookmark) []BrowserBookmark {
	if len(raw) == 0 {
		return nil
	}
	out := make([]BrowserBookmark, 0, min(len(raw), MaxBrowserBookmarks))
	seenURL := make(map[string]struct{}, len(raw))
	seenID := make(map[string]struct{}, len(raw))
	for _, bm := range raw {
		if len(out) >= MaxBrowserBookmarks {
			break
		}
		cleanURL, key, ok := NormalizeBrowserBookmarkURL(bm.URL)
		if !ok {
			continue
		}
		if _, dup := seenURL[key]; dup {
			continue
		}
		seenURL[key] = struct{}{}

		title := cleanBookmarkTitle(bm.Title)
		if title == "" {
			if u, err := url.Parse(cleanURL); err == nil {
				title = u.Hostname()
				if title == "" {
					title = u.Host
				}
			}
		}

		id := cleanSingleLine(bm.ID)
		if id == "" {
			id = deterministicBookmarkID(key)
		}
		if _, dup := seenID[id]; dup {
			base := deterministicBookmarkID(key)
			id = base
			for suffix := 2; ; suffix++ {
				if _, exists := seenID[id]; !exists {
					break
				}
				id = fmt.Sprintf("%s-%d", base, suffix)
			}
		}
		seenID[id] = struct{}{}
		out = append(out, BrowserBookmark{
			ID:    id,
			Title: title,
			URL:   cleanURL,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func cleanBookmarkTitle(s string) string {
	s = strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
	return strings.TrimSpace(s)
}

func deterministicBookmarkID(key string) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(key))
	return fmt.Sprintf("bm-%016x", h.Sum64())
}

// Normalized returns a normalized copy of both Terminal and Browser settings.
func (s ToolkitSettings) Normalized() ToolkitSettings {
	return ToolkitSettings{
		Terminal: s.Terminal.Normalized(),
		Browser:  s.Browser.Normalized(),
	}
}

func cleanSingleLine(s string) string {
	s = strings.TrimSpace(s)
	if strings.ContainsAny(s, "\r\n") {
		return ""
	}
	return s
}

// ToolkitKind identifies one Toolkit setting mutation.
type ToolkitKind uint8

const (
	SetTerminalEnabled ToolkitKind = iota + 1
	SetTerminalShell
	SetTerminalLoginShell
	SetTerminalStartDir
	SetTerminalFontSize
	SetTerminalScrollback
	SetTerminalCursorStyle
	SetTerminalOptionAsMeta
	SetTerminalConfirmClose

	SetBrowserEnabled
	SetBrowserNoteLinkTarget
	SetBrowserWebEscalation
	SetBrowserSuggestWebForJS
	SetBrowserPreferMarkdown
	SetBrowserImages
	SetBrowserIdleUnloadMinutes
	SetBrowserSearchEngine
	SetBrowserCustomSearchURL
	SetBrowserClipFolder
	SetBrowserRememberLogins
	SetBrowserShareCookiesWithLite
	SetBrowserShowBookmarksBar
	SetBrowserBookmarks
)

// ToolkitChange is one typed Toolkit configuration request.
type ToolkitChange struct {
	Kind      ToolkitKind
	Bool      bool
	Int       int
	String    string
	Bookmarks []BrowserBookmark
}

// NewToolkitChange wraps a ToolkitChange as a Change.
func NewToolkitChange(change ToolkitChange) Change {
	return Change{Kind: ChangeToolkit, Toolkit: change}
}

// Apply mutates a candidate ToolkitSettings and reports whether change was valid.
func (s *ToolkitSettings) Apply(change ToolkitChange) bool {
	if s == nil {
		return false
	}
	switch change.Kind {
	case SetTerminalEnabled:
		s.Terminal.Enabled = change.Bool
	case SetTerminalShell:
		v := strings.TrimSpace(change.String)
		if strings.ContainsAny(v, "\r\n") {
			return false
		}
		s.Terminal.Shell = v
	case SetTerminalLoginShell:
		s.Terminal.LoginShell = change.Bool
	case SetTerminalStartDir:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidTerminalStartDir(v) {
			return false
		}
		s.Terminal.StartDir = v
	case SetTerminalFontSize:
		if change.Int < MinTerminalFontSize || change.Int > MaxTerminalFontSize {
			return false
		}
		s.Terminal.FontSize = change.Int
	case SetTerminalScrollback:
		if !ValidTerminalScrollback(change.Int) {
			return false
		}
		s.Terminal.Scrollback = change.Int
	case SetTerminalCursorStyle:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidTerminalCursorStyle(v) {
			return false
		}
		s.Terminal.CursorStyle = v
	case SetTerminalOptionAsMeta:
		s.Terminal.OptionAsMeta = change.Bool
	case SetTerminalConfirmClose:
		s.Terminal.ConfirmClose = change.Bool

	case SetBrowserEnabled:
		s.Browser.Enabled = change.Bool
	case SetBrowserNoteLinkTarget:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidBrowserNoteLinkTarget(v) {
			return false
		}
		s.Browser.NoteLinkTarget = v
	case SetBrowserWebEscalation:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidBrowserWebEscalation(v) {
			return false
		}
		s.Browser.WebEscalation = v
	case SetBrowserSuggestWebForJS:
		s.Browser.SuggestWebForJS = change.Bool
	case SetBrowserPreferMarkdown:
		s.Browser.PreferMarkdown = change.Bool
	case SetBrowserImages:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidBrowserImages(v) {
			return false
		}
		s.Browser.Images = v
	case SetBrowserIdleUnloadMinutes:
		if !ValidBrowserIdleUnloadMinutes(change.Int) {
			return false
		}
		s.Browser.IdleUnloadMinutes = change.Int
	case SetBrowserSearchEngine:
		v := strings.ToLower(strings.TrimSpace(change.String))
		if !ValidBrowserSearchEngine(v) {
			return false
		}
		s.Browser.SearchEngine = v
	case SetBrowserCustomSearchURL:
		v := strings.TrimSpace(change.String)
		if strings.ContainsAny(v, "\r\n") {
			return false
		}
		s.Browser.CustomSearchURL = v
	case SetBrowserClipFolder:
		norm, ok := NormalizeBrowserClipFolder(change.String)
		if !ok {
			return false
		}
		s.Browser.ClipFolder = norm
	case SetBrowserRememberLogins:
		s.Browser.RememberLogins = change.Bool
	case SetBrowserShareCookiesWithLite:
		s.Browser.ShareCookiesWithLite = change.Bool
	case SetBrowserShowBookmarksBar:
		s.Browser.ShowBookmarksBar = change.Bool
	case SetBrowserBookmarks:
		s.Browser.Bookmarks = NormalizeBrowserBookmarks(change.Bookmarks)
	default:
		return false
	}
	return true
}
