package window

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/idebridge"
	"github.com/caelyreth/incipit/internal/app/keymap"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/internal/app/themes"
	"github.com/caelyreth/incipit/internal/app/workspace"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestRound4VaultThemeProseColorsAndParagraphIndentPropagation(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "essay.md")
	if err := os.WriteFile(notePath, []byte("# Essay\n\nA ==highlighted== and `coded` paragraph.\n"), 0o644); err != nil {
		t.Fatalf("write note: %v", err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatalf("MountVault: %v", err)
	}
	if _, err := app.OpenDiskFile(notePath, false); err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected open page.Element")
	}
	if el.ParagraphIndent {
		t.Fatal("default ParagraphIndent should be false")
	}

	// 1. Apply App Settings overrides: Sky highlight, Clay inline code, ParagraphIndent=true.
	for _, ch := range []appsettings.AppearanceChange{
		{Kind: appsettings.SetHighlightPreset, Preset: appsettings.HighlightPresetSky},
		{Kind: appsettings.SetInlineCodePreset, Preset: appsettings.InlineCodePresetClay},
		{Kind: appsettings.SetParagraphIndent, ParagraphIndent: true},
	} {
		app.Settings.Apply(appsettings.NewAppearanceChange(ch))
	}
	if !el.ParagraphIndent {
		t.Fatal("expected ParagraphIndent=true propagated to open page.Element")
	}
	sem := app.Shell.Settings.Semantic()
	sky, _ := themes.HighlightPresetByID("sky")
	clay, _ := themes.InlineCodePresetByID("clay")
	wantHlBg := ui.Color{R: sky.Dark.Bg.R, G: sky.Dark.Bg.G, B: sky.Dark.Bg.B, A: sky.Dark.Bg.A}
	wantIcFg := ui.Color{R: clay.Dark.Fg.R, G: clay.Dark.Fg.G, B: clay.Dark.Fg.B, A: clay.Dark.Fg.A}
	if sem.Prose.HighlightBg != wantHlBg {
		t.Fatalf("app highlight bg = %+v, want sky dark %+v", sem.Prose.HighlightBg, wantHlBg)
	}
	if sem.Prose.InlineCodeFg != wantIcFg {
		t.Fatalf("app inline code fg = %+v, want clay dark %+v", sem.Prose.InlineCodeFg, wantIcFg)
	}

	// 2. Write vault .incipit-theme.json overriding highlight and disabling paragraphIndent.
	themeFile := filepath.Join(vaultDir, themes.FileExtension)
	vaultJSON := `{
  "overrides": {
    "prose": {
      "highlight": {
        "dark": { "fg": "#F0F1F2", "bg": "#112233" }
      },
      "paragraphIndent": "off"
    }
  }
}`
	if err := os.WriteFile(themeFile, []byte(vaultJSON), 0o644); err != nil {
		t.Fatalf("write vault theme: %v", err)
	}
	app.invalidateVaultThemes()
	app.showAppearance()
	app.refreshSettingsData()

	if el.ParagraphIndent {
		t.Fatal("expected vault .incipit-theme.json paragraphIndent=\"off\" to override App Settings")
	}
	sem = app.Shell.Settings.Semantic()
	wantVaultHlBg := ui.Color{R: 0x11, G: 0x22, B: 0x33, A: 0xFF}
	if sem.Prose.HighlightBg != wantVaultHlBg {
		t.Fatalf("vault highlight bg = %+v, want %+v", sem.Prose.HighlightBg, wantVaultHlBg)
	}
	// Inline code was not overridden by vault theme, so App Settings Clay must still apply.
	if sem.Prose.InlineCodeFg != wantIcFg {
		t.Fatalf("inline code fg after vault partial override = %+v, want clay %+v", sem.Prose.InlineCodeFg, wantIcFg)
	}
	if app.Settings.VaultThemeOverridePath != themeFile {
		t.Fatalf("VaultThemeOverridePath = %q, want %q", app.Settings.VaultThemeOverridePath, themeFile)
	}
	if app.Settings.OnOpenVaultThemeFile == nil {
		t.Fatal("expected OnOpenVaultThemeFile callback to be wired when vault theme overrides prose")
	}
}

func TestRound4WikilinkClickNavigationAndUndo(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	alphaPath := filepath.Join(vaultDir, "Alpha.md")
	betaPath := filepath.Join(vaultDir, "Beta.md")
	if err := os.WriteFile(alphaPath, []byte("# Alpha\n\nSee [[Beta#Target Section]] and [[Missing Note]].\n"), 0o644); err != nil {
		t.Fatalf("write Alpha: %v", err)
	}
	if err := os.WriteFile(betaPath, []byte("# Beta\n\nIntro paragraph.\n\n## Target Section\n\nDetails here.\n"), 0o644); err != nil {
		t.Fatalf("write Beta: %v", err)
	}

	if err := app.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatalf("MountVault: %v", err)
	}
	if _, err := app.OpenDiskFile(alphaPath, false); err != nil {
		t.Fatalf("OpenDiskFile Alpha: %v", err)
	}
	el := app.pageElement()
	if el == nil || el.ResolveWikilink == nil || el.OnFollowLink == nil {
		t.Fatal("expected ResolveWikilink and OnFollowLink to be wired on page.Element")
	}
	if !el.ResolveWikilink("Beta") {
		t.Fatal("expected Beta wikilink to resolve")
	}
	if el.ResolveWikilink("NonExistentNote") {
		t.Fatal("expected NonExistentNote wikilink to be unresolved")
	}

	// 1. Plain click on resolved [[Beta#Target Section]] opens Beta in place and scrolls to heading.
	app.Notices.take() // clear any prior notices
	el.OnFollowLink(page.LinkClick{
		Target:     "Beta",
		Heading:    "Target Section",
		IsWikilink: true,
	})
	sess, _, ok := app.activeSession()
	if !ok || canonicalDiskKey(sess.diskPath) != canonicalDiskKey(betaPath) {
		t.Fatalf("expected active session to be Beta, got %+v", sess)
	}
	for _, ch := range app.Notices.take() {
		if ch.notice.Title == locales.WikilinkHeadingNotFound() {
			t.Fatal("did not expect Heading not found toast for existing heading")
		}
	}

	// 2. Missing heading shows WikilinkHeadingNotFound toast.
	betaEl := app.pageElement()
	betaEl.OnFollowLink(page.LinkClick{
		Target:     "",
		Heading:    "No Such Heading",
		IsWikilink: true,
	})
	foundNotFoundToast := false
	for _, ch := range app.Notices.take() {
		if ch.notice.Title == locales.WikilinkHeadingNotFound() {
			foundNotFoundToast = true
		}
	}
	if !foundNotFoundToast {
		t.Fatal("expected WikilinkHeadingNotFound toast for missing same-note heading")
	}

	// 3. Cmd-click opens [[Alpha]] as a new tab in the same Desk leaf.
	betaEl.OnFollowLink(page.LinkClick{
		Target:     "Alpha",
		IsWikilink: true,
		Mods:       ui.Cmd,
	})
	leaves := app.Workspace.Tree().Leaves()
	if len(leaves) != 1 || len(leaves[0].Tabs) != 2 {
		t.Fatalf("expected 1 leaf with 2 tabs after Cmd-click, got %d leaves (tabs=%d)", len(leaves), len(leaves[0].Tabs))
	}

	// 4. Cmd+Alt-click opens [[Beta]] beside (split right).
	alphaEl := app.pageElement()
	alphaEl.OnFollowLink(page.LinkClick{
		Target:     "Beta",
		IsWikilink: true,
		Mods:       ui.Cmd | ui.Alt,
	})
	leaves = app.Workspace.Tree().Leaves()
	if len(leaves) < 2 {
		t.Fatalf("expected split right (>=2 leaves) after Cmd+Alt-click, got %d", len(leaves))
	}

	// 5. Unresolved wikilink creates <Target>.md, posts 6s toast with Undo, and Undo deletes untouched note.
	app.Notices.take()
	alphaEl.OnFollowLink(page.LinkClick{
		Target:     "Brand New Note",
		IsWikilink: true,
	})
	createdPath := filepath.Join(vaultDir, "Brand New Note.md")
	if _, err := os.Stat(createdPath); err != nil {
		t.Fatalf("expected created note at %s: %v", createdPath, err)
	}
	var undoNotice *Notice
	for _, ch := range app.Notices.take() {
		if ch.notice.Action == locales.WikilinkUndo() {
			n := ch.notice
			undoNotice = &n
		}
	}
	if undoNotice == nil || undoNotice.OnAction == nil {
		t.Fatal("expected WikilinkCreatedNote toast with Undo action")
	}
	if undoNotice.Timeout != 6*time.Second {
		t.Fatalf("undo toast timeout = %v, want 6s", undoNotice.Timeout)
	}
	undoNotice.OnAction()
	if _, err := os.Stat(createdPath); !os.IsNotExist(err) {
		t.Fatalf("expected Undo to delete untouched created note %s, stat err=%v", createdPath, err)
	}

	// 6. Unresolved wikilink Undo refuses to delete if the user edited the created note.
	app.Notices.take()
	alphaEl.OnFollowLink(page.LinkClick{
		Target:     "Edited Note",
		IsWikilink: true,
	})
	editedPath := filepath.Join(vaultDir, "Edited Note.md")
	var editedUndo *Notice
	for _, ch := range app.Notices.take() {
		if ch.notice.Action == locales.WikilinkUndo() {
			n := ch.notice
			editedUndo = &n
		}
	}
	if editedUndo == nil || editedUndo.OnAction == nil {
		t.Fatal("expected undo notice for Edited Note")
	}
	// Simulate user typing into the newly created note.
	editedEl := app.pageElement()
	if editedEl != nil {
		editedEl.Editor.Do(vocab.Type{Text: "User wrote something"}, time.Now())
	}
	editedUndo.OnAction()
	if _, err := os.Stat(editedPath); err != nil {
		t.Fatalf("Undo must NOT delete a created note that was edited; stat err=%v", err)
	}
}

func TestRound4ExternalIDECodeBlockRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock script test")
	}

	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	app.ideCacheDir = filepath.Join(t.TempDir(), "ide-cache")
	app.idePollInterval = 25 * time.Millisecond
	app.ideDebounceDelay = 30 * time.Millisecond

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "code_note.md")
	initialMD := "Before code.\n\n```go\npackage main\n\nfunc main() {}\n```\n\nAfter code.\n"
	if err := os.WriteFile(notePath, []byte(initialMD), 0o644); err != nil {
		t.Fatalf("write code_note: %v", err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatalf("MountVault: %v", err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	el := app.pageElement()
	if el == nil || el.OnOpenCodeInIDE == nil || el.OnCodeIDEPillClick == nil {
		t.Fatal("expected IDE callbacks wired on page.Element")
	}

	// Locate the code block unit ID.
	snap := sess.engine.Snapshot()
	var codeID doc.ID
	for _, ch := range snap.Root().Slot(0).Children() {
		if ch.Kind() == profile.Code {
			codeID = ch.ID()
			break
		}
	}
	if codeID == 0 {
		t.Fatal("could not find code block in parsed note")
	}

	// 1. Missing/invalid custom IDE shows CodeIDENotConfigured toast.
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:   appsettings.SetExternalIDEPreset,
		Preset: appsettings.ExternalIDEPresetCustom,
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:    appsettings.SetExternalIDECommand,
		Command: "/nonexistent/path/to/fake-ide {file}",
	}))
	app.Notices.take()
	el.OnOpenCodeInIDE(codeID)
	notConfiguredToast := false
	for _, ch := range app.Notices.take() {
		if ch.notice.Title == locales.CodeIDENotConfigured() {
			notConfiguredToast = true
		}
	}
	if !notConfiguredToast {
		t.Fatal("expected CodeIDENotConfigured toast when IDE binary is missing")
	}

	// 2. Real round-trip via mock script: edits temp file, waits, exits cleanly.
	mockScript := filepath.Join(t.TempDir(), "mock-ide.sh")
	scriptBody := `#!/bin/sh
FILE="$1"
sleep 0.08
printf 'package main\n\nfunc main() { println("from ide") }\n' > "$FILE"
sleep 0.12
`
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatalf("write mock-ide.sh: %v", err)
	}
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:    appsettings.SetExternalIDECommand,
		Command: mockScript + " {file}",
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:        appsettings.SetExternalIDEReturnFocus,
		ReturnFocus: false,
	}))

	el.OnOpenCodeInIDE(codeID)

	// Wait for the mock IDE process to write, sync, and exit -> badge becomes CodeIDEBack.
	deadline := time.Now().Add(4 * time.Second)
	wantCode := "package main\n\nfunc main() { println(\"from ide\") }"
	for time.Now().Before(deadline) {
		app.drainIDEEvents()
		badge, ok := el.CodeIDEBadgeOf(codeID)
		if ok && badge.State == page.CodeIDEBack {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}

	badge, ok := el.CodeIDEBadgeOf(codeID)
	if !ok || badge.State != page.CodeIDEBack {
		t.Fatalf("expected CodeIDEBack badge after IDE exit, got (%+v, %v)", badge, ok)
	}
	if badge.PulseUntil.IsZero() {
		t.Fatal("expected non-zero 600ms Accent PulseUntil on CodeIDEBack badge")
	}

	// Verify code block content was replaced without disturbing surrounding prose.
	updatedNode, found := sess.engine.Snapshot().Node(codeID)
	if !found {
		t.Fatal("code block node missing after sync")
	}
	gotCode := updatedNode.Slot(0).Content().Flat()
	if gotCode != wantCode {
		t.Fatalf("code block content = %q, want %q", gotCode, wantCode)
	}
	children := sess.engine.Snapshot().Root().Slot(0).Children()
	if len(children) != 3 || !strings.Contains(children[0].Text(), "Before code.") || !strings.Contains(children[2].Text(), "After code.") {
		t.Fatalf("surrounding paragraphs disturbed after IDE sync: count=%d", len(children))
	}

	// Verify temp files were cleaned up from cache dir.
	entries, err := os.ReadDir(app.ideCacheDir)
	if err != nil {
		t.Fatalf("ReadDir cache: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 leftover temp files after IDE close, got %d", len(entries))
	}
}

func TestRound4LazyFileTreeMaterialization1000Notes(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()

	// Create 20 folders × 50 notes = 1,000 nested notes + 5 root notes = 1,005 notes.
	const (
		numFolders     = 20
		notesPerFolder = 50
		numRootNotes   = 5
		totalNotes     = numFolders*notesPerFolder + numRootNotes
	)
	for r := 0; r < numRootNotes; r++ {
		p := filepath.Join(vaultDir, "root-"+string(rune('a'+r))+".md")
		if err := os.WriteFile(p, []byte("# Root Note\n"), 0o644); err != nil {
			t.Fatalf("write root note: %v", err)
		}
	}
	for f := 0; f < numFolders; f++ {
		fName := "folder-" + twoDigits(f)
		dir := filepath.Join(vaultDir, fName)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", fName, err)
		}
		for n := 0; n < notesPerFolder; n++ {
			name := "note-" + twoDigits(f) + "-" + twoDigits(n) + ".md"
			if err := os.WriteFile(filepath.Join(dir, name), []byte("# Note\n"), 0o644); err != nil {
				t.Fatalf("write nested note: %v", err)
			}
		}
	}

	if err := app.InitVault(dataDir); err != nil {
		t.Fatalf("InitVault: %v", err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatalf("MountVault: %v", err)
	}

	count, _, _ := app.vault.index.VaultStats(vaultDir)
	if count != totalNotes {
		t.Fatalf("VaultStats noteCount = %d, want %d", count, totalNotes)
	}

	// Collapsed state: ONLY 20 folders + 5 root notes = 25 materialized rows (NOT 1,005!).
	rows := app.materializeFileTreeRows()
	wantCollapsed := numFolders + numRootNotes
	if len(rows) != wantCollapsed {
		t.Fatalf("collapsed materialized rows = %d, want %d", len(rows), wantCollapsed)
	}

	// Expand one folder -> ONLY its 50 notes are added (25 + 50 = 75).
	app.toggleFileTreeFolder("folder-00")
	rows = app.materializeFileTreeRows()
	wantOneExpanded := wantCollapsed + notesPerFolder
	if len(rows) != wantOneExpanded {
		t.Fatalf("after expanding folder-00: rows = %d, want %d", len(rows), wantOneExpanded)
	}
	if rows[0].Kind != fileTreeRowFolder || !rows[0].Expanded || rows[1].Depth != 1 {
		t.Fatalf("expected folder-00 expanded with depth-1 children, got rows[0]=%+v rows[1]=%+v", rows[0], rows[1])
	}

	// Collapse it again -> back to 25 rows.
	app.toggleFileTreeFolder("folder-00")
	rows = app.materializeFileTreeRows()
	if len(rows) != wantCollapsed {
		t.Fatalf("after collapsing folder-00: rows = %d, want %d", len(rows), wantCollapsed)
	}

	// Filtering uses the index and attaches folder breadcrumbs.
	app.fileTree.filterApplied = "note-07-12"
	filtered := app.materializeFileTreeRows()
	if len(filtered) == 0 {
		t.Fatal("expected filtered results for note-07-12")
	}
	foundMatch := false
	for _, r := range filtered {
		if strings.Contains(r.RelPath, "folder-07/note-07-12.md") && r.Breadcrumb == "folder-07" {
			foundMatch = true
			break
		}
	}
	if !foundMatch {
		t.Fatalf("expected folder-07/note-07-12.md with Breadcrumb=folder-07 in %+v", filtered)
	}
}

func TestRound4InactiveTabTrimmingAndSourceRawCleanup(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	if app.Shell.OnToggleFileTree == nil {
		t.Fatal("expected Shell.OnToggleFileTree to be wired in BindShell")
	}

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	p1 := filepath.Join(vaultDir, "One.md")
	p2 := filepath.Join(vaultDir, "Two.md")
	if err := os.WriteFile(p1, []byte("# One\n\nParagraph one.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte("# Two\n\nParagraph two.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	s1, err := app.OpenDiskFile(p1, false)
	if err != nil {
		t.Fatal(err)
	}
	el1 := app.pageElement()
	if el1 == nil {
		t.Fatal("expected page.Element for One.md")
	}
	// Populate a clean cached sourceRaw buffer as if Source mode had been opened.
	s1.sourceRaw = "# One\n\nParagraph one.\n"
	s1.sourceDirty = false
	s1.sourcePendingFlush = false

	// Open Two.md as a second tab in the same leaf so One.md becomes a hidden tab.
	if _, err := app.openDiskFileWithMode(p2, openNewTab); err != nil {
		t.Fatal(err)
	}
	app.trimInactiveElements(time.Now())
	if s1.sourceRaw != "" {
		t.Fatalf("expected clean sourceRaw to be cleared after leaving Source mode, got %q", s1.sourceRaw)
	}

	// Switch to Field and advance >5s -> trimInactiveElements releases all Desk editors.
	app.Shell.ShowField()
	t0 := time.Now()
	app.trimInactiveElements(t0)
	if app.fieldTrimmed {
		t.Fatal("fieldTrimmed should wait for 5s grace period")
	}
	app.trimInactiveElements(t0.Add(6 * time.Second))
	if !app.fieldTrimmed {
		t.Fatal("expected fieldTrimmed=true after >5s on Field")
	}
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

func TestRound4IDEBridgeEngineGenMismatchRejectsAndPreservesTemp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock script test")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	app.ideCacheDir = filepath.Join(t.TempDir(), "ide-cache")
	app.idePollInterval = 20 * time.Millisecond
	app.ideDebounceDelay = 20 * time.Millisecond

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "fences.md")
	initialMD := "```go\nblockOne()\n```\n\n```python\nblockTwo()\n```\n"
	if err := os.WriteFile(notePath, []byte(initialMD), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected page.Element")
	}

	var firstCodeID doc.ID
	for _, ch := range sess.engine.Snapshot().Root().Slot(0).Children() {
		if ch.Kind() == profile.Code {
			firstCodeID = ch.ID()
			break
		}
	}
	if firstCodeID == 0 {
		t.Fatal("missing first code block")
	}

	// Mock IDE waits briefly, writes edits, and exits.
	gateFile := filepath.Join(t.TempDir(), "go-ahead")
	mockScript := filepath.Join(t.TempDir(), "mock-ide-reparse.sh")
	scriptBody := fmt.Sprintf(`#!/bin/sh
FILE="$1"
while [ ! -f %q ]; do sleep 0.02; done
printf 'from_stale_ide()\n' > "$FILE"
sleep 0.06
`, gateFile)
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:   appsettings.SetExternalIDEPreset,
		Preset: appsettings.ExternalIDEPresetCustom,
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:    appsettings.SetExternalIDECommand,
		Command: mockScript + " {file}",
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:        appsettings.SetExternalIDEReturnFocus,
		ReturnFocus: false,
	}))

	if err := app.openCodeBlockInIDE(sess, el, firstCodeID); err != nil {
		t.Fatalf("openCodeBlockInIDE: %v", err)
	}

	// User switches to Source mode, swaps fences, and exits -> replaces sess.engine & bumps engineGen.
	swappedMD := "```python\nblockTwo()\n```\n\n```go\nblockOne()\n```\n"
	if err := app.syncSourceToEngine(sess, swappedMD); err != nil {
		t.Fatalf("syncSourceToEngine: %v", err)
	}
	reopenedEl := app.pageElement()
	if reopenedEl == nil {
		t.Fatal("expected reopened page.Element after source sync")
	}

	// Now let the external IDE save and exit.
	if err := os.WriteFile(gateFile, []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.drainIDEEvents()
		if !app.hasActiveIDESession(sess) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	app.drainIDEEvents()

	// Verify ZERO code blocks in the swapped document were overwritten with stale IDE text.
	for _, ch := range sess.engine.Snapshot().Root().Slot(0).Children() {
		if ch.Kind() == profile.Code {
			txt := ch.Slot(0).Content().Flat()
			if strings.Contains(txt, "from_stale_ide") {
				t.Fatalf("stale IDE edit overwrote reparsed code block: %q", txt)
			}
		}
	}
	// Verify badge became CodeIDEConflict.
	badge, ok := reopenedEl.CodeIDEBadgeOf(firstCodeID)
	if !ok || badge.State != page.CodeIDEConflict {
		t.Fatalf("expected CodeIDEConflict badge after engine mismatch, got (%+v, %v)", badge, ok)
	}
	// Verify temp file was preserved on disk with the IDE's edits.
	entries, err := os.ReadDir(app.ideCacheDir)
	if err != nil {
		t.Fatalf("ReadDir cache: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 preserved temp file in cache dir, got %d", len(entries))
	}
	rawTemp, err := os.ReadFile(filepath.Join(app.ideCacheDir, entries[0].Name()))
	if err != nil || !strings.Contains(string(rawTemp), "from_stale_ide()") {
		t.Fatalf("preserved temp file content = %q (err=%v), want from_stale_ide()", string(rawTemp), err)
	}
}

func TestRound4IDEBridgeCloseLastTabPersistsFinalEditAndDefersCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock script test")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	app.ideCacheDir = filepath.Join(t.TempDir(), "ide-cache")
	app.idePollInterval = 20 * time.Millisecond
	app.ideDebounceDelay = 20 * time.Millisecond

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "closed_tab.md")
	if err := os.WriteFile(notePath, []byte("# Title\n\n```go\norig()\n```\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	el := app.pageElement()
	var codeID doc.ID
	for _, ch := range sess.engine.Snapshot().Root().Slot(0).Children() {
		if ch.Kind() == profile.Code {
			codeID = ch.ID()
			break
		}
	}

	gateFile := filepath.Join(t.TempDir(), "release")
	mockScript := filepath.Join(t.TempDir(), "mock-ide-closed-tab.sh")
	scriptBody := fmt.Sprintf(`#!/bin/sh
FILE="$1"
while [ ! -f %q ]; do sleep 0.02; done
printf 'saved_after_tab_close()\n' > "$FILE"
sleep 0.06
`, gateFile)
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:   appsettings.SetExternalIDEPreset,
		Preset: appsettings.ExternalIDEPresetCustom,
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:    appsettings.SetExternalIDECommand,
		Command: mockScript + " {file}",
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:        appsettings.SetExternalIDEReturnFocus,
		ReturnFocus: false,
	}))

	if err := app.openCodeBlockInIDE(sess, el, codeID); err != nil {
		t.Fatalf("openCodeBlockInIDE: %v", err)
	}

	// Close the sheet's last tab while the IDE is still editing!
	col, ok := app.Workspace.Front()
	if !ok {
		t.Fatal("expected front column")
	}
	app.closeColumn(columnName(col))
	if len(sess.columns) != 0 {
		t.Fatalf("expected 0 open columns on closed sheet, got %d", len(sess.columns))
	}
	if sess.engine == nil {
		t.Fatal("engine must NOT be evicted while an external IDE session is active")
	}

	// Release mock IDE so it writes and exits while no page.Element exists.
	if err := os.WriteFile(gateFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.drainIDEEvents()
		if !app.hasActiveIDESession(sess) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	app.drainIDEEvents()

	// Final edit must be persisted to the markdown file on disk even with no open tab.
	diskRaw, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatalf("ReadFile note: %v", err)
	}
	if !strings.Contains(string(diskRaw), "saved_after_tab_close()") {
		t.Fatalf("expected final IDE edit persisted to disk after closing last tab, got:\n%s", string(diskRaw))
	}
	// Deferred cleanup should remove temp file only after persistence succeeded.
	entries, err := os.ReadDir(app.ideCacheDir)
	if err != nil {
		t.Fatalf("ReadDir cache: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 temp files after successful deferred finalize, got %d", len(entries))
	}
}

func TestRound4WikilinkCreateNoTruncateAndSymlinkSafe(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	outsideDir := t.TempDir()
	alphaPath := filepath.Join(vaultDir, "Alpha.md")
	if err := os.WriteFile(alphaPath, []byte("# Alpha\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenDiskFile(alphaPath, false); err != nil {
		t.Fatal(err)
	}
	el := app.pageElement()

	// 1. Pre-existing file NOT yet in the index (O_EXCL race): must NOT be truncated or offer Undo delete.
	racedPath := filepath.Join(vaultDir, "PreExisting.md")
	wantContent := "# PreExisting\n\nImportant existing content.\n"
	if err := os.WriteFile(racedPath, []byte(wantContent), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Notices.take()
	el.OnFollowLink(page.LinkClick{Target: "PreExisting", IsWikilink: true})
	gotRaw, err := os.ReadFile(racedPath)
	if err != nil {
		t.Fatalf("ReadFile PreExisting: %v", err)
	}
	if string(gotRaw) != wantContent {
		t.Fatalf("O_EXCL race truncated existing note! got %q, want %q", string(gotRaw), wantContent)
	}
	for _, ch := range app.Notices.take() {
		if ch.notice.Action == locales.WikilinkUndo() {
			t.Fatal("must NOT post Undo delete toast when opening a pre-existing file")
		}
	}

	// 2. Symlink inside vault pointing outside vault: must refuse creation outside vault.
	if runtime.GOOS != "windows" {
		escapeLink := filepath.Join(vaultDir, "escape")
		if err := os.Symlink(outsideDir, escapeLink); err != nil {
			t.Fatalf("Symlink: %v", err)
		}
		el.OnFollowLink(page.LinkClick{Target: "escape/EscapedNote", IsWikilink: true})
		if _, err := os.Stat(filepath.Join(outsideDir, "EscapedNote.md")); !os.IsNotExist(err) {
			t.Fatalf("wikilink creation escaped vault via symlink! stat err=%v", err)
		}
	}
}

func TestRound4VaultThemeDoesNotLeakToNotebookOrOtherVault(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultA := t.TempDir()
	vaultB := t.TempDir()
	noteA := filepath.Join(vaultA, "a.md")
	noteB := filepath.Join(vaultB, "b.md")
	if err := os.WriteFile(noteA, []byte("# A\n\nBody A.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("# B\n\nBody B.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	vaultATheme := `{
  "overrides": {
    "prose": {
      "highlight": { "dark": { "fg": "#EEEEEE", "bg": "#224466" } },
      "paragraphIndent": "2em"
    }
  }
}`
	if err := os.WriteFile(filepath.Join(vaultA, themes.FileExtension), []byte(vaultATheme), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultA); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultB); err != nil {
		t.Fatal(err)
	}

	// Capture native notebook sheet created by NewAppState.
	notebookSess, _, ok := app.activeSession()
	if !ok || app.isDiskSession(notebookSess) {
		t.Fatalf("expected initial native notebook session, got %+v", notebookSess)
	}

	// Open Vault A sheet (makes Vault A active in Shell.Settings) and Vault B sheet beside it.
	sessA, err := app.OpenDiskFile(noteA, false)
	if err != nil {
		t.Fatal(err)
	}
	sessB, err := app.OpenDiskFile(noteB, true)
	if err != nil {
		t.Fatal(err)
	}
	// Focus Vault A so Shell.Settings carries Vault A's overrides.
	if _, err := app.OpenDiskFile(noteA, false); err != nil {
		t.Fatal(err)
	}
	app.showAppearance()

	wantVaultABg := ui.Color{R: 0x22, G: 0x44, B: 0x66, A: 0xFF}
	semA := app.sheetThemeSettings(sessA, sheetName(sessA.page)).Semantic()
	if semA.Prose.HighlightBg != wantVaultABg || !app.paragraphIndentFor(sessA) {
		t.Fatalf("Vault A sheet missing overrides: bg=%+v indent=%v", semA.Prose.HighlightBg, app.paragraphIndentFor(sessA))
	}

	// Vault B sheet (no .incipit-theme.json) must NOT inherit Vault A's colors or 2em indent.
	setB := app.sheetThemeSettings(sessB, sheetName(sessB.page))
	if setB.VaultProseOverrides != nil {
		t.Fatalf("Vault B sheet leaked VaultProseOverrides: %+v", setB.VaultProseOverrides)
	}
	if app.paragraphIndentFor(sessB) {
		t.Fatal("Vault B sheet leaked Vault A's 2em paragraph indent")
	}
	if setB.Semantic().Prose.HighlightBg == wantVaultABg {
		t.Fatal("Vault B sheet leaked Vault A's highlight color")
	}

	// Native notebook sheet must NOT inherit Vault A's colors or 2em indent.
	setNB := app.sheetThemeSettings(notebookSess, sheetName(notebookSess.page))
	if setNB.VaultProseOverrides != nil {
		t.Fatalf("Notebook sheet leaked VaultProseOverrides: %+v", setNB.VaultProseOverrides)
	}
	if app.paragraphIndentFor(notebookSess) {
		t.Fatal("Notebook sheet leaked Vault A's 2em paragraph indent")
	}
	if setNB.Semantic().Prose.HighlightBg == wantVaultABg {
		t.Fatal("Notebook sheet leaked Vault A's highlight color")
	}
}

func TestRound4ColdTabHeadingLinkStaysPendingUntilViewportReady(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	alphaPath := filepath.Join(vaultDir, "Alpha.md")
	betaPath := filepath.Join(vaultDir, "Beta.md")
	if err := os.WriteFile(alphaPath, []byte("# Alpha\n\n[[Beta#Deep Section]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(betaPath, []byte("# Beta\n\nIntro.\n\n## Deep Section\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.OpenDiskFile(alphaPath, false); err != nil {
		t.Fatal(err)
	}
	el := app.pageElement()

	app.Notices.take()
	el.OnFollowLink(page.LinkClick{
		Target:     "Beta",
		Heading:    "Deep Section",
		IsWikilink: true,
	})

	// Viewport is unmeasured in headless test -> heading MUST remain pending and NOT toast not-found.
	if app.pendingHeading != "Deep Section" {
		t.Fatalf("expected pendingHeading = %q while viewport unmeasured, got %q", "Deep Section", app.pendingHeading)
	}
	for _, ch := range app.Notices.take() {
		if ch.notice.Title == locales.WikilinkHeadingNotFound() {
			t.Fatal("unexpected WikilinkHeadingNotFound toast for existing heading on cold tab")
		}
	}

	// First sheetView pass before viewport is measured must KEEP pendingHeading instead of clearing it.
	col, ok := app.Workspace.Front()
	if !ok {
		t.Fatal("expected front column")
	}
	betaEl := app.pageElement()
	app.applyPendingHeadingScroll(nil, col, betaEl)
	if app.pendingHeading != "Deep Section" {
		t.Fatalf("applyPendingHeadingScroll cleared pending heading before viewport measured! got %q", app.pendingHeading)
	}

	// Missing heading on a cold tab clears pending immediately and posts WikilinkHeadingNotFound.
	app.Notices.take()
	app.pendingHeading = "Nonexistent Heading"
	app.pendingHeadingCol = col
	app.applyPendingHeadingScroll(nil, col, betaEl)
	if app.pendingHeading != "" {
		t.Fatalf("expected pendingHeading cleared for missing heading, got %q", app.pendingHeading)
	}
	foundToast := false
	for _, ch := range app.Notices.take() {
		if ch.notice.Title == locales.WikilinkHeadingNotFound() {
			foundToast = true
		}
	}
	if !foundToast {
		t.Fatal("expected WikilinkHeadingNotFound toast for truly missing heading")
	}
}

func TestRound4UnindexedVaultWikilinkDoesNotCreateDuplicate(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	subDir := filepath.Join(vaultDir, "nested")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	alphaPath := filepath.Join(vaultDir, "Alpha.md")
	nestedBeta := filepath.Join(subDir, "Beta.md")
	directPath := filepath.Join(vaultDir, "Direct.md")
	if err := os.WriteFile(alphaPath, []byte("# Alpha\n\n[[Beta]]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(nestedBeta, []byte("# Beta\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(directPath, []byte("# Direct\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}
	// Simulate startup state before background vault index has published nested notes.
	app.vault.index.RemoveFile(nestedBeta)
	app.vault.index.RemoveFile(directPath)
	app.vault.index.SetVaultIndexed(vaultDir, false)

	if _, err := app.OpenDiskFile(alphaPath, false); err != nil {
		t.Fatal(err)
	}
	el := app.pageElement()

	// Clicking [[Beta]] while VaultIndexed == false must NOT create a duplicate root Beta.md.
	el.OnFollowLink(page.LinkClick{Target: "Beta", IsWikilink: true})
	if _, err := os.Stat(filepath.Join(vaultDir, "Beta.md")); !os.IsNotExist(err) {
		t.Fatalf("created duplicate Beta.md while vault was not indexed! stat err=%v", err)
	}

	// Clicking [[Direct]] when Direct.md exists directly on disk opens it cleanly without creating duplicates.
	el.OnFollowLink(page.LinkClick{Target: "Direct", IsWikilink: true})
	sess, _, ok := app.activeSession()
	if !ok || canonicalDiskKey(sess.diskPath) != canonicalDiskKey(directPath) {
		t.Fatalf("expected Direct.md to open from direct disk check, got %+v", sess)
	}
}

func TestRound4IDESplitReadOnlyColZeroReturnConflictBadgeAndMenu(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell mock script test")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	app.ideCacheDir = filepath.Join(t.TempDir(), "ide-cache")
	app.idePollInterval = 20 * time.Millisecond
	app.ideDebounceDelay = 20 * time.Millisecond

	// Use the workspace's initial column 0 session so we specifically verify P1 #16 (ColumnID == 0 focus return).
	originCol, ok := app.Workspace.Front()
	if !ok || originCol != workspace.ColumnID(0) {
		t.Fatalf("expected initial column 0, got (%v, %v)", originCol, ok)
	}
	sess, _, ok := app.activeSession()
	if !ok || sess == nil {
		t.Fatal("expected active session in column 0")
	}
	if err := app.syncSourceToEngine(sess, "# Code\n\n```go\ninitial()\n```\n"); err != nil {
		t.Fatalf("syncSourceToEngine: %v", err)
	}
	el0 := app.pageElement()
	if el0 == nil {
		t.Fatal("expected page.Element for column 0")
	}
	var codeID doc.ID
	for _, ch := range sess.engine.Snapshot().Root().Slot(0).Children() {
		if ch.Kind() == profile.Code {
			codeID = ch.ID()
			break
		}
	}

	gateFile := filepath.Join(t.TempDir(), "done")
	mockScript := filepath.Join(t.TempDir(), "mock-ide-hold.sh")
	scriptBody := fmt.Sprintf(`#!/bin/sh
FILE="$1"
while [ ! -f %q ]; do sleep 0.02; done
printf 'final_from_ide()\n' > "$FILE"
sleep 0.05
`, gateFile)
	if err := os.WriteFile(mockScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:   appsettings.SetExternalIDEPreset,
		Preset: appsettings.ExternalIDEPresetCustom,
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:    appsettings.SetExternalIDECommand,
		Command: mockScript + " {file}",
	}))
	app.Settings.Apply(appsettings.NewExternalIDEChange(appsettings.ExternalIDEChange{
		Kind:        appsettings.SetExternalIDEReturnFocus,
		ReturnFocus: true,
	}))

	if err := app.openCodeBlockInIDE(sess, el0, codeID); err != nil {
		t.Fatalf("openCodeBlockInIDE: %v", err)
	}

	// P1 #14: Split into a second pane AFTER IDE session started -> new pane MUST inherit read-only badge.
	splitCol, err := app.Workspace.Split(originCol)
	if err != nil {
		t.Fatalf("Split: %v", err)
	}
	app.selectMounted()
	elSplit := app.columnElement(sess, splitCol)
	if elSplit == nil || !elSplit.IsUnitReadOnly(codeID) {
		t.Fatalf("new split pane bypassed IDE read-only guard! el=%v readOnly=%v", elSplit != nil, elSplit != nil && elSplit.IsUnitReadOnly(codeID))
	}

	// P1 #18: Pill menu hides "Bring Forward" when MacAppName == "", shows it when populated.
	mgr := app.currentIDEBridge()
	key := codeBlockKey(sess, codeID)
	info, exists := mgr.SessionForBlock(key)
	if !exists {
		t.Fatal("expected active IDE session")
	}
	noAppInfo := info
	noAppInfo.MacAppName = ""
	itemsNoApp := codeIDEPillMenuItems(mgr, noAppInfo)
	for _, it := range itemsNoApp {
		if strings.Contains(it.Label, locales.CodeIDEBringForward(noAppInfo.IDEName)) {
			t.Fatalf("expected Bring Forward hidden when MacAppName is empty, got %q", it.Label)
		}
	}
	withAppInfo := info
	withAppInfo.MacAppName = "Cursor"
	itemsWithApp := codeIDEPillMenuItems(mgr, withAppInfo)
	foundBring := false
	for _, it := range itemsWithApp {
		if it.Label == locales.CodeIDEBringForward(withAppInfo.IDEName) {
			foundBring = true
		}
	}
	if !foundBring {
		t.Fatal("expected Bring Forward menu item when MacAppName is populated")
	}

	// P1 #17: Sync while host note is conflicted must keep CodeIDEConflict badge (never overwrite with Synced).
	sess.diskConflict = true
	app.notifyIDEBridgeDiskEvent(sess)
	if curInfo, ok := mgr.Session(info.ID); !ok || curInfo.State != idebridge.StateConflict {
		t.Fatalf("expected manager state StateConflict, got (%+v, %v)", curInfo, ok)
	}
	app.applyIDEBridgeSync(info.ID, key, "mid_sync()")
	if b, ok := el0.CodeIDEBadgeOf(codeID); !ok || b.State != page.CodeIDEConflict {
		t.Fatalf("badge after sync during conflict = (%+v, %v), want CodeIDEConflict", b, ok)
	}
	// Clear conflict so close can save cleanly and test column 0 focus return.
	sess.diskConflict = false
	_ = app.Workspace.Focus(splitCol)
	if front, _ := app.Workspace.Front(); front != splitCol {
		t.Fatalf("expected front=%v before returnFocus, got %v", splitCol, front)
	}

	// P1 #16: On natural IDE close with ReturnFocus=true, focus MUST return to workspace column 0.
	if err := os.WriteFile(gateFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		app.drainIDEEvents()
		if !app.hasActiveIDESession(sess) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	app.drainIDEEvents()
	if front, ok := app.Workspace.Front(); !ok || front != workspace.ColumnID(0) {
		t.Fatalf("expected IDE focus return to restore column 0, got (%v, %v)", front, ok)
	}
}

func TestRound4FileTreeEnterMenuShowMainZeroIOAndOverflow(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatalf("NewAppState: %v", err)
	}
	defer func() { _ = app.Close() }()

	dataDir := t.TempDir()
	vaultDir := t.TempDir()
	subDir := filepath.Join(vaultDir, "docs")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetNote := filepath.Join(subDir, "TargetSpec.md")
	if err := os.WriteFile(targetNote, []byte("# TargetSpec\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Create 505 notes matching "bulk-" to test >500 overflow pagination.
	bulkDir := filepath.Join(vaultDir, "bulk")
	if err := os.MkdirAll(bulkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 505; i++ {
		p := filepath.Join(bulkDir, fmt.Sprintf("bulk-%04d.md", i))
		if err := os.WriteFile(p, []byte("# Bulk\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	// P2 #3: Expanding "docs" folder uses DirectNotesMeta (zero disk reads).
	// Remove a non-opened file from disk after indexing to prove zero disk I/O during folder toggle.
	ghostNote := filepath.Join(subDir, "Ghost.md")
	if err := os.WriteFile(ghostNote, []byte("# Ghost\n\nBody.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.vault.index.IndexFile(ghostNote); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(ghostNote); err != nil {
		t.Fatal(err)
	}
	app.toggleFileTreeFolder("docs")
	rows := app.materializeFileTreeRows()
	foundGhost := false
	for _, r := range rows {
		if r.RelPath == "docs/Ghost.md" {
			foundGhost = true
		}
	}
	if !foundGhost {
		t.Fatal("expected DirectNotesMeta to materialize docs/Ghost.md without touching disk")
	}

	// P1 #11 + P1 #13: Enter during pending filter debounce flushes filter immediately, opens note, and calls showMain!
	showMainCalls := 0
	app.showMainHook = func(bool) { showMainCalls++ }
	app.fileTree.filterInput = "TargetSpec"
	app.fileTree.filterApplied = ""
	app.fileTree.filterPending = true
	if !app.activateSelectedFileTreeRow(openInPlace) {
		t.Fatal("expected activateSelectedFileTreeRow to flush pending filter and open TargetSpec")
	}
	sess, _, ok := app.activeSession()
	if !ok || canonicalDiskKey(sess.diskPath) != canonicalDiskKey(targetNote) {
		t.Fatalf("expected active session TargetSpec.md after Enter, got %+v", sess)
	}
	if showMainCalls == 0 {
		t.Fatal("expected opening note from File Tree to invoke showMain when main window is closed")
	}

	// P1 #12: Native menu shortcuts (⌘W, ⌘F, ⌘⇧B) route to File Tree when focused, NOT background Desk.
	openColsBefore := len(app.Workspace.Columns())
	app.fileTree.focused = true
	app.fileTree.focusSearch = false
	if !app.handleFileTreeMenuCommand(keymap.FindInSheet, nil) {
		t.Fatal("expected ⌘F to route to File Tree when focused")
	}
	if !app.fileTree.focusSearch {
		t.Fatal("expected ⌘F to focus File Tree filter bar")
	}
	if !app.handleFileTreeMenuCommand(keymap.ClosePage, nil) {
		t.Fatal("expected ⌘W to route to File Tree when focused")
	}
	if len(app.Workspace.Columns()) != openColsBefore {
		t.Fatalf("⌘W closed a Desk sheet while File Tree was focused! before=%d after=%d", openColsBefore, len(app.Workspace.Columns()))
	}
	if app.fileTree.focused {
		t.Fatal("expected ⌘W to close/unfocus File Tree")
	}

	// P2 #4: Search overflow shows "500+" (NOT misleading "501") and paginates by +500 on click.
	app.fileTree.filterInput = "bulk-"
	app.fileTree.filterApplied = "bulk-"
	app.fileTree.filterPending = false
	app.fileTree.filterLimit = fileTreeFilterCap
	bulkRows := app.materializeFileTreeRows()
	if len(bulkRows) != fileTreeFilterCap+1 {
		t.Fatalf("expected %d rows (500 + Show all), got %d", fileTreeFilterCap+1, len(bulkRows))
	}
	overflowRow := bulkRows[len(bulkRows)-1]
	if overflowRow.Kind != fileTreeRowShowAll {
		t.Fatalf("expected last row to be fileTreeRowShowAll, got %+v", overflowRow)
	}
	if strings.Contains(overflowRow.Name, "501") || !strings.Contains(overflowRow.Name, "500+") {
		t.Fatalf("overflow row label = %q, want 500+ (never 501)", overflowRow.Name)
	}
	app.fileTreeOpenRow(overflowRow, openInPlace, false)
	bulkRows2 := app.materializeFileTreeRows()
	if len(bulkRows2) != 505 {
		t.Fatalf("after clicking Show all (+500 page), expected all 505 matches without overflow row, got %d", len(bulkRows2))
	}
}
