package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/editor"
)

// resolveVaultHomepage locates the vault homepage note via user preference,
// Obsidian's `.obsidian/plugins/homepage/data.json`, or a top-level `Home.md`.
func (app *workspaceWindow) resolveVaultHomepage() string {
	if app.vault == nil || app.root == "" {
		return ""
	}
	tryNote := func(candidate string) string {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			return ""
		}
		if !strings.HasSuffix(strings.ToLower(candidate), ".md") {
			candidate += ".md"
		}
		if _, err := app.vault.StatEntry(candidate); err == nil {
			return candidate
		}
		return ""
	}
	if app.preferences != nil && app.preferences.Homepage != "" {
		if found := tryNote(app.preferences.Homepage); found != "" {
			return found
		}
	}
	if data, err := os.ReadFile(filepath.Join(app.root, ".obsidian", "plugins", "homepage", "data.json")); err == nil {
		var hp struct {
			Homepages map[string]struct {
				Value string `json:"value"`
			} `json:"homepages"`
			Value string `json:"value"`
		}
		if json.Unmarshal(data, &hp) == nil {
			if found := tryNote(hp.Value); found != "" {
				return found
			}
			for _, item := range hp.Homepages {
				if found := tryNote(item.Value); found != "" {
					return found
				}
			}
		}
	}
	for _, fallback := range []string{"Home.md", "home.md", "Index.md", "README.md"} {
		if found := tryNote(fallback); found != "" {
			return found
		}
	}
	return ""
}

func (app *workspaceWindow) openVaultHomepage() {
	if app.vault == nil || app.modalOpen {
		return
	}
	target := app.resolveVaultHomepage()
	if target == "" {
		app.problem = app.tr("No Homepage note found (create Home.md or configure Homepage).", "未找到主页笔记（请创建 Home.md 或在配置中指定主页）。")
		return
	}
	app.problem = ""
	app.openNoteAt(target, false, "")
}

func sanitizeVaultRelativeFolder(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if filepath.IsAbs(trimmed) || filepath.VolumeName(trimmed) != "" ||
		strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return "", errors.New("folder path must stay inside the vault")
	}
	slashed := strings.ReplaceAll(trimmed, `\`, "/")
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", errors.New("folder path cannot contain '..'")
		}
	}
	slashed = strings.TrimRight(slashed, "/")
	if slashed == "" {
		return "", nil
	}
	cleaned := path.Clean(slashed)
	if cleaned == "." || cleaned == "" {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", errors.New("folder path must stay inside the vault")
	}
	if _, err := filepath.Localize(cleaned); err != nil {
		return "", fmt.Errorf("invalid folder path: %w", err)
	}
	return cleaned, nil
}

func (app *workspaceWindow) resolveDailyNotePath(now time.Time) (string, error) {
	rawFolder := ""
	if app.preferences != nil {
		rawFolder = strings.TrimSpace(app.preferences.DailyNotesFolder)
	}
	if rawFolder == "" && app.root != "" {
		if data, err := os.ReadFile(filepath.Join(app.root, ".obsidian", "daily-notes.json")); err == nil {
			var cfg struct {
				Folder string `json:"folder"`
			}
			if json.Unmarshal(data, &cfg) == nil {
				rawFolder = strings.TrimSpace(cfg.Folder)
			}
		}
	}
	folder, err := sanitizeVaultRelativeFolder(rawFolder)
	if err != nil {
		return "", err
	}
	name := now.Format("2006-01-02") + ".md"
	if folder != "" {
		return path.Join(folder, name), nil
	}
	return name, nil
}

func (app *workspaceWindow) openDailyNote() {
	if app.vault == nil || app.modalOpen {
		return
	}
	now := time.Now()
	relative, err := app.resolveDailyNotePath(now)
	if err != nil {
		app.problem = fmt.Sprintf(app.tr("Could not open daily note: %v", "无法打开日记：%v"), err)
		return
	}
	if _, err := app.vault.StatEntry(relative); err != nil {
		initial := fmt.Sprintf("---\ndate: %s\ntags: [daily]\n---\n\n# %s\n\n", now.Format("2006-01-02"), now.Format("2006-01-02"))
		if _, err := app.vault.CreateTextDocument(relative, initial); err != nil {
			app.problem = fmt.Sprintf(app.tr("Could not create daily note %q: %v", "无法创建日记 %q：%v"), relative, err)
			return
		}
		app.reconcileVaultFiles(relative)
	}
	app.problem = ""
	app.openNoteAt(relative, false, "")
}

func collectMarkdownPaths(entries []workspace.Entry, out *[]string) {
	for _, entry := range entries {
		if entry.IsDir {
			collectMarkdownPaths(entry.Children, out)
		} else if workspace.IsMarkdownPath(entry.Path) {
			*out = append(*out, entry.Path)
		}
	}
}

func (app *workspaceWindow) openRandomNote() {
	if app.vault == nil || app.modalOpen {
		return
	}
	var notes []string
	collectMarkdownPaths(app.entries, &notes)
	if len(notes) == 0 {
		app.problem = app.tr("No Markdown notes in the current vault.", "当前资料库中没有 Markdown 笔记。")
		return
	}
	current := ""
	if app.workspaceTab != nil {
		current = app.document.Path
	}
	if len(notes) > 1 && current != "" {
		filtered := make([]string, 0, len(notes)-1)
		for _, p := range notes {
			if p != current {
				filtered = append(filtered, p)
			}
		}
		if len(filtered) > 0 {
			notes = filtered
		}
	}
	choice := notes[rand.IntN(len(notes))]
	app.problem = ""
	app.openNoteAt(choice, false, "")
}

func (app *workspaceWindow) vaultBookmarks() []string {
	if app.preferences == nil || app.root == "" {
		return nil
	}
	return app.preferences.Bookmarks[app.root]
}

func (app *workspaceWindow) isBookmarked(relative string) bool {
	return slices.Contains(app.vaultBookmarks(), relative)
}

func (app *workspaceWindow) toggleCurrentBookmark() {
	if app.preferences == nil || app.vault == nil || app.root == "" || app.workspaceTab == nil || app.document.Path == "" {
		return
	}
	target := app.document.Path
	if app.preferences.Bookmarks == nil {
		app.preferences.Bookmarks = make(map[string][]string)
	}
	list := slices.Clone(app.preferences.Bookmarks[app.root])
	if idx := slices.Index(list, target); idx >= 0 {
		list = slices.Delete(list, idx, idx+1)
	} else {
		list = append(list, target)
	}
	if len(list) == 0 {
		delete(app.preferences.Bookmarks, app.root)
	} else {
		app.preferences.Bookmarks[app.root] = list
	}
	app.preferencesChanged()
}

// extractSelectionToNewNote ports Obsidian's Note Refactor plugin:
// extracts selected source text into a new note beside the active document
// and replaces the selection with a `[[New Note]]` wikilink.
func (app *workspaceWindow) extractSelectionToNewNote() {
	if app.vault == nil || app.modalOpen || !app.sourceEditing() || app.workspaceTab == nil {
		return
	}
	sels := app.code.Selections()
	if len(sels) != 1 || sels[0].Start() == sels[0].End() {
		app.problem = app.tr("Select text to extract into a new note.", "请先选中要提取为新笔记的文本。")
		return
	}
	start, end := sels[0].Start(), sels[0].End()
	selected := app.draft.Slice(start, end)
	if strings.TrimSpace(selected) == "" {
		app.problem = app.tr("Select non-empty text to extract into a new note.", "请选中非空文本以提取为新笔记。")
		return
	}
	title := extractedNoteTitle(selected)
	dir := ""
	if app.document.Path != "" {
		if d := path.Dir(app.document.Path); d != "." {
			dir = d
		}
	}
	candidateTitle := title
	var dest string
	for suffix := 0; ; suffix++ {
		name := candidateTitle
		if suffix > 0 {
			name = fmt.Sprintf("%s %d", title, suffix)
		}
		if dir != "" {
			dest = path.Join(dir, name+".md")
		} else {
			dest = name + ".md"
		}
		if _, err := app.vault.StatEntry(dest); err != nil {
			candidateTitle = name
			break
		}
	}
	if _, err := app.vault.CreateDocument(dest, selected); err != nil {
		app.problem = fmt.Sprintf(app.tr("Could not create extracted note %q: %v", "无法创建提取笔记 %q：%v"), dest, err)
		return
	}
	link := "[[" + candidateTitle + "]]"
	app.draft.Edit(editor.Edit{Start: start, End: end, Text: link})
	app.code.Select(start+len(link), start+len(link))
	app.problem = ""
	app.reconcileVaultFiles(dest)
}

func extractedNoteTitle(selected string) string {
	for line := range strings.SplitSeq(selected, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#>-*+ ")
		trimmed = strings.TrimSpace(trimmed)
		if trimmed == "" {
			continue
		}
		clean := strings.Map(func(r rune) rune {
			if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*[]#`, r) {
				return '-'
			}
			return r
		}, trimmed)
		clean = strings.Trim(strings.TrimSpace(clean), " .")
		if len(clean) > 64 {
			clean = strings.TrimSpace(strings.ToValidUTF8(clean[:64], ""))
		}
		if clean != "" {
			return clean
		}
	}
	return "Extracted Note " + time.Now().Format("20060102-150405")
}
