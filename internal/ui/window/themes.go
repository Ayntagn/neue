package window

import (
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/themes"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
)

type cachedVaultTheme struct {
	exists  bool
	modTime time.Time
	size    int64
	theme   themes.VaultTheme
}

// themeState holds built-in and custom color schemes loaded from <userData>/themes.
type themeState struct {
	store   *themes.Store
	entries []themes.Entry
	issues  []themes.LoadIssue
}

func openThemes(dir string) *themeState {
	ts := &themeState{}
	if dir != "" {
		ts.store = &themes.Store{Dir: dir}
	}
	ts.entries, ts.issues = ts.store.LoadAll()
	return ts
}

func (ts *themeState) reload() bool {
	entries, issues := ts.store.LoadAll()
	sameEntries := slices.EqualFunc(ts.entries, entries, func(a, b themes.Entry) bool {
		return a.Builtin == b.Builtin && a.Path == b.Path && a.Palette == b.Palette
	})
	sameIssues := slices.EqualFunc(ts.issues, issues, func(a, b themes.LoadIssue) bool {
		return a.Path == b.Path && a.Name == b.Name && a.Err.Error() == b.Err.Error()
	})
	if sameEntries && sameIssues {
		return false
	}
	ts.entries, ts.issues = entries, issues
	return true
}

func (ts *themeState) find(id string) (themes.Entry, bool) {
	for _, e := range ts.entries {
		if e.Spec.ID == id {
			return e, true
		}
	}
	return themes.Entry{}, false
}

func (a *AppState) useThemes(ts *themeState) {
	a.themes = ts
	a.showAppearance()
	a.refreshSettingsData()
}

func (a *AppState) activeTheme() themes.ResolvedPalette {
	values := a.Product.Appearance
	dark := values.Appearance.Resolved(a.systemDark) != appsettings.Daybreak
	return themes.Resolve(a.themes.entries, values.ResolvedThemeID(a.systemDark), dark).Palette
}

func (a *AppState) reloadThemes() {
	if !a.themes.reload() {
		return
	}
	a.showAppearance()
	a.refreshSettingsData()
}

func (a *AppState) bindThemeSettings() {
	a.Settings.Themes = a.themes.entries
	a.Settings.ThemeIssues = a.themes.issues
	a.Settings.ExportTheme = a.exportThemeDialog
	if a.themes.store != nil {
		a.Settings.ImportTheme = a.importThemeDialog
		a.Settings.OpenThemesFolder = a.openThemesFolder
		a.Settings.RemoveTheme = a.removeThemeDialog
	} else {
		a.Settings.ImportTheme = nil
		a.Settings.OpenThemesFolder = nil
		a.Settings.RemoveTheme = nil
	}
	a.bindVaultThemeSettings()
}

func (a *AppState) bindVaultThemeSettings() {
	vt := a.activeVaultTheme()
	if vt.Exists && !vt.Prose.Empty() && vt.Path != "" {
		path := vt.Path
		a.Settings.VaultThemeOverridePath = path
		a.Settings.OnOpenVaultThemeFile = func() {
			if err := mygo.Shell.OpenPath(path); err != nil {
				a.fail(locales.ThemeFolderUnavailable(), err)
			}
		}
		return
	}
	a.Settings.VaultThemeOverridePath = ""
	a.Settings.OnOpenVaultThemeFile = nil
}

// appProseOverrides translates App Settings prose highlight, inline code, and
// paragraph indent settings into layered themes.ProseOverrides.
func appProseOverrides(values appsettings.AppearanceSettings) *themes.ProseOverrides {
	var ov themes.ProseOverrides

	hlPreset := strings.ToLower(strings.TrimSpace(values.HighlightPreset))
	if hlPreset == appsettings.HighlightPresetCustom {
		ov.Highlight.DarkFg = parseProseHexOverride(values.HighlightDarkFg)
		ov.Highlight.DarkBg = parseProseHexOverride(values.HighlightDarkBg)
		ov.Highlight.LightFg = parseProseHexOverride(values.HighlightLightFg)
		ov.Highlight.LightBg = parseProseHexOverride(values.HighlightLightBg)
	} else if hlPreset != "" && hlPreset != appsettings.DefaultHighlightPreset {
		ov.Highlight.Preset = hlPreset
	}

	icPreset := strings.ToLower(strings.TrimSpace(values.InlineCodePreset))
	if icPreset == appsettings.InlineCodePresetCustom {
		ov.InlineCode.DarkFg = parseProseHexOverride(values.InlineCodeDarkFg)
		ov.InlineCode.DarkBg = parseProseHexOverride(values.InlineCodeDarkBg)
		ov.InlineCode.DarkBorder = parseProseHexOverride(values.InlineCodeDarkBorder)
		ov.InlineCode.LightFg = parseProseHexOverride(values.InlineCodeLightFg)
		ov.InlineCode.LightBg = parseProseHexOverride(values.InlineCodeLightBg)
		ov.InlineCode.LightBorder = parseProseHexOverride(values.InlineCodeLightBorder)
	} else if icPreset != "" && icPreset != appsettings.DefaultInlineCodePreset {
		ov.InlineCode.Preset = icPreset
	}

	ov.HasParagraphIndent = true
	ov.ParagraphIndent = values.ParagraphIndent
	return &ov
}

func parseProseHexOverride(raw string) themes.ProseColorOverride {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return themes.ProseColorOverride{}
	}
	col, err := themes.ParseHexColor(raw)
	if err != nil {
		return themes.ProseColorOverride{}
	}
	return themes.ProseColorOverride{Set: true, Color: col}
}

// activeVaultRoot returns the vault root relevant to the current active note,
// selected library group, floating file tree, or first mounted vault.
func (a *AppState) activeVaultRoot() string {
	if a == nil || a.vault == nil || a.vault.mgr == nil {
		return ""
	}
	if sess, _, ok := a.activeSession(); ok && a.isDiskSession(sess) && sess.diskPath != "" {
		if v, found := a.vault.mgr.VaultForPath(sess.diskPath); found {
			return v.Root
		}
	}
	if a.Shell != nil {
		group := a.Shell.CurrentGroup()
		if root, ok := strings.CutPrefix(group, vaultGroupPrefix); ok && root != "" {
			return root
		}
		if root, _, ok := parseVaultFolderID(group); ok && root != "" {
			return root
		}
	}
	if a.fileTree.vaultRoot != "" {
		for _, v := range a.vault.mgr.Vaults() {
			if v.Root == a.fileTree.vaultRoot {
				return v.Root
			}
		}
	}
	if vaults := a.vault.mgr.Vaults(); len(vaults) > 0 {
		return vaults[0].Root
	}
	return ""
}

// vaultThemeForRoot loads and caches <root>/.incipit-theme.json, reloading
// automatically whenever the file's mtime, size, or existence changes.
func (a *AppState) vaultThemeForRoot(root string) themes.VaultTheme {
	if a == nil || strings.TrimSpace(root) == "" {
		return themes.VaultTheme{}
	}
	norm := normVaultRoot(root)
	path := filepath.Join(norm, themes.FileExtension)
	info, statErr := os.Stat(path)
	exists := statErr == nil && !info.IsDir()
	var modTime time.Time
	var size int64
	if exists {
		modTime = info.ModTime()
		size = info.Size()
	}
	if a.vaultThemes != nil {
		if cached, ok := a.vaultThemes[norm]; ok {
			if cached.exists == exists && (!exists || (cached.modTime.Equal(modTime) && cached.size == size)) {
				return cached.theme
			}
		}
	} else {
		a.vaultThemes = map[string]cachedVaultTheme{}
	}
	var vt themes.VaultTheme
	if exists {
		loaded, err := themes.LoadVaultTheme(norm)
		if err != nil {
			log.Printf("themes: loading vault theme %s: %v", path, err)
		} else {
			vt = loaded
		}
	} else {
		vt.Path = path
	}
	a.vaultThemes[norm] = cachedVaultTheme{
		exists:  exists,
		modTime: modTime,
		size:    size,
		theme:   vt,
	}
	return vt
}

func (a *AppState) invalidateVaultThemes() {
	if a != nil {
		a.vaultThemes = nil
	}
}

func (a *AppState) activeVaultTheme() themes.VaultTheme {
	return a.vaultThemeForRoot(a.activeVaultRoot())
}

func (a *AppState) vaultProseOverridesForRoot(root string) *themes.ProseOverrides {
	vt := a.vaultThemeForRoot(root)
	if !vt.Exists || vt.Prose.Empty() {
		return nil
	}
	cp := vt.Prose
	return &cp
}

func (a *AppState) activeVaultProseOverrides() *themes.ProseOverrides {
	return a.vaultProseOverridesForRoot(a.activeVaultRoot())
}

func (a *AppState) vaultProseOverridesForSession(session *sheetSession) *themes.ProseOverrides {
	if a == nil || session == nil || !a.isDiskSession(session) || session.diskPath == "" || a.vault == nil || a.vault.mgr == nil {
		return nil
	}
	v, ok := a.vault.mgr.VaultForPath(session.diskPath)
	if !ok {
		return nil
	}
	return a.vaultProseOverridesForRoot(v.Root)
}

func (a *AppState) currentSceneVaultProseOverrides() *themes.ProseOverrides {
	if a == nil {
		return nil
	}
	if a.Shell == nil || a.Shell.OnDesk() {
		if sess, _, ok := a.activeSession(); ok {
			return a.vaultProseOverridesForSession(sess)
		}
		return nil
	}
	group := a.Shell.CurrentGroup()
	if root, ok := strings.CutPrefix(group, vaultGroupPrefix); ok && root != "" {
		return a.vaultProseOverridesForRoot(root)
	}
	if root, _, ok := parseVaultFolderID(group); ok && root != "" {
		return a.vaultProseOverridesForRoot(root)
	}
	return nil
}

// propagateParagraphIndent updates ParagraphIndent on every currently open page.Element.
func (a *AppState) propagateParagraphIndent() {
	if a == nil {
		return
	}
	for _, session := range a.openSessions {
		indent := a.paragraphIndentFor(session)
		for _, el := range session.columns {
			if el != nil {
				el.ParagraphIndent = indent
			}
		}
	}
}

func (a *AppState) openThemesFolder() {
	dir := a.themes.store.Dir
	if err := os.MkdirAll(dir, 0o755); err != nil {
		a.fail(locales.ThemeFolderUnavailable(), err)
		return
	}
	if err := mygo.Shell.OpenPath(dir); err != nil {
		a.fail(locales.ThemeFolderUnavailable(), err)
	}
}

func (a *AppState) importThemeDialog() {
	win := a.mainWindow
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   win,
			Title:    locales.ImportThemeTitle(),
			Multiple: true,
			Filters:  []mygo.FileFilter{{Name: locales.ThemeFiles(), Extensions: []string{"json"}}},
		})
		if err != nil {
			a.fail(locales.CouldntOpenDialog(), err)
			return
		}
		for _, p := range paths {
			data, readErr := os.ReadFile(p)
			if readErr != nil {
				a.fail(locales.ThemeImportFailedTitle(), readErr)
				continue
			}
			a.importThemeData(data, filepath.Base(p))
		}
	}()
}

// importThemeData validates and installs a theme JSON payload into the user's
// themes folder, prompting on custom ID conflicts. Shared by the file picker
// and future global drag-and-drop import flows.
func (a *AppState) importThemeData(data []byte, filename string) {
	store := a.themes.store
	plan, err := store.InspectImport(data, filename)
	if err != nil {
		a.fail(locales.ThemeImportFailedTitle(), err)
		return
	}
	overwrite := false
	if plan.Conflict {
		res, dialogErr := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             a.mainWindow,
			Type:               mygo.MessageWarning,
			Title:              locales.ThemeOverwriteTitle(),
			Message:            locales.ThemeOverwriteMessage(plan.Entry.Spec.ID, plan.Entry.Spec.Name),
			Buttons:            []string{locales.Cancel(), locales.ThemeOverwriteAction()},
			DefaultButton:      0,
			CancelButton:       0,
			DestructiveButtons: []int{1},
		})
		if dialogErr != nil {
			a.fail(locales.CouldntOpenDialog(), dialogErr)
			return
		}
		if res.Button != 1 {
			return
		}
		overwrite = true
	}
	entry, err := store.CommitImport(plan, overwrite)
	if err != nil {
		a.fail(locales.ThemeImportFailedTitle(), err)
		return
	}
	a.onUI(func() {
		a.reloadThemes()
		kind := appsettings.SetLightTheme
		if entry.Palette.Dark {
			kind = appsettings.SetDarkTheme
		}
		a.Settings.Apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
			Kind:    kind,
			ThemeID: entry.Spec.ID,
		}))
		a.Notices.Post(Notice{
			Kind:  NoticeInfo,
			Title: locales.ThemeImportedTitle(entry.Spec.Name),
		})
	})
}

func (a *AppState) exportThemeDialog(id string) {
	entry, ok := a.themes.find(id)
	if !ok {
		return
	}
	data, err := themes.Export(entry)
	if err != nil {
		a.fail(locales.ThemeExportFailedTitle(), err)
		return
	}
	win := a.mainWindow
	defaultName := entry.Spec.ID + themes.FileExtension
	go func() {
		path, dialogErr := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      win,
			Title:       locales.ExportThemeTitle(),
			DefaultPath: defaultName,
			Filters:     []mygo.FileFilter{{Name: locales.ThemeFiles(), Extensions: []string{"json"}}},
		})
		if dialogErr != nil {
			a.fail(locales.CouldntOpenDialog(), dialogErr)
			return
		}
		if path == "" {
			return
		}
		if writeErr := os.WriteFile(path, data, 0o644); writeErr != nil {
			a.fail(locales.ThemeExportFailedTitle(), writeErr)
			return
		}
		a.onUI(func() {
			a.Notices.Post(Notice{
				Kind:  NoticeInfo,
				Title: locales.ThemeExportedTitle(entry.Spec.Name),
			})
		})
	}()
}

func (a *AppState) removeThemeDialog(id string) {
	entry, ok := a.themes.find(id)
	if !ok || entry.Builtin {
		return
	}
	store := a.themes.store
	win := a.mainWindow
	go func() {
		res, dialogErr := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:             win,
			Type:               mygo.MessageWarning,
			Title:              locales.ThemeRemoveTitle(),
			Message:            locales.ThemeRemoveMessage(entry.Spec.Name),
			Buttons:            []string{locales.Cancel(), locales.Remove()},
			DefaultButton:      0,
			CancelButton:       0,
			DestructiveButtons: []int{1},
		})
		if dialogErr != nil {
			a.fail(locales.CouldntOpenDialog(), dialogErr)
			return
		}
		if res.Button != 1 {
			return
		}
		if err := store.Remove(id); err != nil {
			log.Printf("removing theme %s: %v", id, err)
			a.fail(locales.ThemeRemoveFailedTitle(), err)
			return
		}
		a.onUI(func() {
			a.reloadThemes()
		})
	}()
}
