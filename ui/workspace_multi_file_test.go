// spec: FEAT-071 / EV-MYGO-168, EV-MYGO-174. The workspace mounts only
// Markdown, routes edits to each document, and shows compact tiles.
package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/transfer"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestMultiFileWorkspaceRoutesEditsAndEnforcesMarkdown(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	app, tester, filename := snippetsWorkspace(t, "Alpha.md", "# Alpha\n", splitMode)
	root := filepath.Dir(filename)
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	app.vault, app.root = vault, root
	primary := app.workspaceTab
	if _, err := vault.CreateDocument("Beta.md", "# Beta\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := vault.CreateDocument("Gamma.markdown", "# Gamma\n"); err != nil {
		t.Fatal(err)
	}
	foreign := app.blankTab()
	app.setTabDocument(foreign, workspace.Document{Path: "data.csv", Text: "name,count\n"})
	app.tabs = append(app.tabs, foreign)
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	replace := func(label, markdown string) {
		t.Helper()
		click(label)
		tester.Key(mygoui.Cmd, mygoui.KeyA)
		tester.Type(markdown)
	}
	bounds := func(role mygoui.Role, label string) mygoui.Rect {
		t.Helper()
		item, ok := tester.AccessByRole(role, label)
		if !ok || item.Offscreen {
			t.Fatalf("missing visible %q: %+v", label, item)
		}
		return item.Bounds
	}
	assertCompact := func(firstContent mygoui.Rect, inset float32) {
		t.Helper()
		board := bounds(mygoui.RoleGroup, "Multi-file workspace")
		pane := bounds(mygoui.RoleGroup, "Alpha.md")
		if pane.Y != board.Y || firstContent.Y != pane.Y+inset+1 {
			t.Fatalf("content should start after the existing border and inset: board=%+v, pane=%+v, editor=%+v", board, pane, firstContent)
		}
		if _, ok := tester.Access("Multi-file controls"); ok {
			t.Fatal("the multi-file workspace still mounts a controls row")
		}
		for _, label := range []string{"Source", "Rendered", "Columns", "Rows", "Grid", "Select Alpha.md", "Edit rendered", "Done"} {
			if _, ok := tester.AccessByRole(mygoui.RoleButton, label); ok {
				t.Fatalf("the multi-file workspace still mounts %q", label)
			}
		}
	}
	shortcut := func(key mygoui.Key) { tester.Key(mygoui.Cmd|mygoui.Alt, key) }
	click("More actions")
	if err := tester.ChooseMenuItem("Multi-file View"); err != nil {
		t.Fatal(err)
	}
	app.openVaultFileByPreference("Beta.md", mygoui.Cmd, false)
	beta := app.workspaceTab
	app.openVaultRow("Gamma.markdown", false)
	app.openVaultRow("handout.pdf", false)
	app.openPickedFile(filepath.Join(root, "image.png"))
	app.togglePDFPreview()
	tester.Frame()
	if !app.multiFile.active || len(app.tabs) != 4 || app.pdfPreview.enabled || app.problem != multiFileMarkdownOnly {
		t.Fatal("opening Markdown or rejecting a non-Markdown preview changed the workspace incorrectly")
	}
	if _, ok := tester.Access("Source editor — data.csv"); ok {
		t.Fatal("a pre-existing CSV tab appeared in the Markdown workspace")
	}
	assertCompact(bounds(mygoui.RoleTextField, "Source editor — Alpha.md"), sourceTextTopInset)
	replace("Source editor — Alpha.md", "# Alpha changed\n")
	replace("Source editor — Beta.md", "# Beta changed\n")
	if primary.draft.String() != "# Alpha changed\n" || beta.draft.String() != "# Beta changed\n" ||
		app.workspaceTab != beta || app.mode != splitMode || !app.saveTab(beta, nil) {
		t.Fatalf("independent drafts lost edits: %q / %q, active %s", primary.draft.String(), beta.draft.String(), app.title())
	}
	disk, err := os.ReadFile(filepath.Join(root, "Beta.md"))
	if err != nil || string(disk) != "# Beta changed\n" {
		t.Fatalf("save reached the wrong document: %q, %v", disk, err)
	}

	shortcut(mygoui.Key2)
	if app.multiFile.layout.arrangement != multiFileRows {
		t.Fatal("workspace layout shortcut did not apply with an editor focused")
	}
	shortcut(mygoui.Key4)
	for _, name := range []string{"Alpha.md", "Beta.md", "Gamma.markdown"} {
		if _, ok := tester.Access("Rendered — " + name); !ok {
			t.Fatalf("missing rendered Markdown %q", name)
		}
		if _, ok := tester.Access("Source editor — " + name); ok {
			t.Fatalf("a Source editor for %q remained mounted", name)
		}
	}
	reading, ok := tester.Access("Rendered — Alpha.md")
	if !ok {
		t.Fatal("missing Alpha's reading area")
	}
	assertCompact(reading.Bounds, 0)
	tester.ClickAt(reading.Bounds.X+reading.Bounds.W/2, reading.Bounds.Y+reading.Bounds.H/2)
	if app.workspaceTab != primary {
		t.Fatal("clicking document content did not select its tab")
	}
	tab := bounds(mygoui.RoleTab, "Beta.md")
	tester.ClickAt(tab.X+tab.W/2, tab.Y+tab.H/2)
	shortcut(mygoui.Key5)
	if app.multiFile.editing != beta || !tester.Focused("WYSIWYG editor") {
		t.Fatal("the edit shortcut did not focus the active rendered document")
	}
	replace("WYSIWYG editor", "Visual edit")
	shortcut(mygoui.Key5)
	if app.multiFile.editing != nil || !tester.Focused("Rendered — Beta.md") ||
		!strings.Contains(beta.draft.String(), "Visual edit") || strings.Contains(primary.draft.String(), "Visual edit") {
		t.Fatal("finishing rendered edits did not keep the active file and focus")
	}
	click("More actions")
	if err := tester.ChooseMenuItem("Multi-file Layout", "Grid"); err != nil || app.multiFile.layout.arrangement != multiFileGrid {
		t.Fatalf("the grid menu did not change the arrangement: %v", err)
	}
	tabBar := bounds(mygoui.RoleTabList, "tab bar")
	tester.ClickAt(tabBar.X+tabBar.W/2, tabBar.Y+tabBar.H+tabBarGap/2)
	if tester.Focused("Rendered — Beta.md") {
		t.Fatal("clicking the blank tab strip gap did not clear editor focus")
	}
	shortcut(mygoui.Key4)
	if app.multiFile.rendered {
		t.Fatal("the view shortcut did not return the full group to Source without editor focus")
	}
	click("More actions")
	if err := tester.ChooseMenuItem("Multi-file View"); err != nil {
		t.Fatal(err)
	}
	if app.multiFile.active || app.mode != splitMode {
		t.Fatal("leaving the workspace did not restore the tab's prior mode")
	}
}

// spec: FEAT-071 / EV-ARCMD-015, EV-ARCMD-021. Scrolling a long reading tile retains the
// geometry and full-document selection needed for its links and clipboard.
func TestMultiFileRenderedReusesLayoutDuringScroll(t *testing.T) {
	const beginning = "Select the beginning of the note."
	const jump = "Jump to the last heading"
	const footer = "The cross-screen footnote."
	const repeated = "A paragraph of mixed 中文 and Unicode 🧭 below the first screen.\n\n"
	source := "# Reader fixture\n\n" + beginning + "\n\n" + "[" + jump + "](#last-heading)\n\n" +
		strings.Repeat(repeated, 1200) + "# Last heading\n\nHere is a reference.[^tail]\n\n[^tail]: " + footer + "\n"
	tab := &workspaceTab{mode: splitMode}
	app := &workspaceWindow{workspaceTab: tab, preferences: &workspacePreferences{}}
	app.multiFile.active, app.multiFile.rendered = true, true
	app.setTabDocument(tab, workspace.Document{Path: "Reader.md", Text: source})
	builds := 0
	reader := mygoui.NewTester(func(c *mygoui.Context) {
		builds++
		app.nativeImageReaders = app.nativeImageReaders[:0]
		app.drawMultiFileMarkdown(c, tab, nil)
	}, 760, 520)
	if err := reader.Click(beginning); err != nil {
		t.Fatal(err)
	}
	reader.Key(mygoui.Cmd, mygoui.KeyA)
	reader.Move(660, 350)
	before, ok := reader.AccessByRole(mygoui.RoleLink, jump)
	if !ok || before.Offscreen {
		t.Fatalf("link not visible before scroll: %+v", before)
	}
	baseline := builds
	reader.Scroll(660, 350, 0, 32)
	after, ok := reader.AccessByRole(mygoui.RoleLink, jump)
	if !ok || after.Offscreen || after.Bounds.Y != before.Bounds.Y-32 {
		t.Fatalf("link did not move with the reader: before %+v, after %+v", before, after)
	}
	if builds != baseline {
		t.Fatalf("precise scroll rebuilt the reader %d times", builds-baseline)
	}
	// A wheel event can be the first pointer input over the tile.
	reader.Move(-1, -1)
	baseline = builds
	reader.Wheel(660, 350, 0, 24)
	reader.Advance(50 * time.Millisecond)
	midWheel, ok := reader.AccessByRole(mygoui.RoleLink, jump)
	if !ok || midWheel.Offscreen || midWheel.Bounds.Y >= after.Bounds.Y || midWheel.Bounds.Y <= after.Bounds.Y-24 {
		t.Fatalf("the wheel did not glide through an intermediate position: %+v to %+v", after.Bounds, midWheel.Bounds)
	}
	reader.Advance(150 * time.Millisecond)
	settled, ok := reader.AccessByRole(mygoui.RoleLink, jump)
	if !ok || settled.Offscreen || settled.Bounds.Y != after.Bounds.Y-24 {
		t.Fatalf("the wheel did not settle at the requested position: %+v", settled)
	}
	if built := builds - baseline; built != 1 {
		t.Fatalf("ordinary vertical wheel rebuilt the reader %d times, want one for pointer entry", built)
	}

	reader.Wheel(660, 350, 0, -16)
	reader.Advance(50 * time.Millisecond)
	baseline = builds
	reader.SetSize(740, 520)
	if builds == baseline {
		t.Fatal("resizing during the wheel glide did not rebuild the reader")
	}
	reader.Advance(150 * time.Millisecond)
	after, ok = reader.AccessByRole(mygoui.RoleLink, jump)
	if !ok || after.Offscreen || after.Bounds.Y != settled.Bounds.Y+16 {
		t.Fatalf("resizing interrupted the wheel glide: %+v", after)
	}
	reader.Key(mygoui.Cmd, mygoui.KeyC)
	clip, err := reader.ClipboardData().Read(transfer.Markdown)
	if err != nil || !strings.Contains(string(clip), beginning) || !strings.Contains(string(clip), "[^tail]: "+footer) {
		t.Fatalf("the Markdown selection lost content across the viewport, bytes=%d: %v", len(clip), err)
	}
	reader.ClickAt(after.Bounds.X+after.Bounds.W/2, after.Bounds.Y+after.Bounds.H/2)
	reader.Frame()
	if heading, ok := reader.Access("Last heading"); !ok || heading.Offscreen {
		t.Fatalf("the link after retained scrolling could not reach the end: %+v", heading)
	}
}

func TestMultiFileEmptyWorkspaceCannotSaveHiddenTab(t *testing.T) {
	const original = "item,count\nalpha,1\n"
	root := t.TempDir()
	file := filepath.Join(root, "Hidden.csv")
	if err := os.WriteFile(file, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	doc, err := vault.ReadTextDocument("Hidden.csv")
	if err != nil {
		t.Fatal(err)
	}
	tab := &workspaceTab{mode: splitMode}
	app := &workspaceWindow{vault: vault, root: root, workspaceTab: tab, tabs: []*workspaceTab{tab}, preferences: &workspacePreferences{}}
	app.setTabDocument(tab, doc)
	tab.draft.Edit(editor.Edit{Start: len(original), End: len(original), Text: "beta,2\n"})
	app.toggleMultiFile()
	if !app.multiFile.active || app.save() || !tab.dirty() {
		t.Fatal("the empty Markdown workspace accepted a save targeting a hidden CSV")
	}
	if disk, err := os.ReadFile(file); err != nil || string(disk) != original {
		t.Fatalf("the hidden CSV was changed: %q, %v", disk, err)
	}
}

func TestMultiFileRenderedUsesCurrentDraftAndSpacing(t *testing.T) {
	tab := &workspaceTab{mode: splitMode}
	app := &workspaceWindow{workspaceTab: tab, preferences: &workspacePreferences{}}
	app.preferences.Export.LineSpacing = "2.0"
	app.setTabDocument(tab, workspace.Document{Path: "Spacing.md", Text: "---\nline-height: 1.0\n---\nBefore  \nLine two\n"})
	reader := mygoui.NewTester(func(c *mygoui.Context) { app.drawMultiFileMarkdown(c, tab, nil) }, 640, 430)
	height := func(paragraph string) float32 {
		t.Helper()
		reader.Frame()
		bounds, ok := reader.Find(paragraph)
		if !ok {
			t.Fatalf("rendered draft is missing %q", paragraph)
		}
		return bounds.H
	}
	before := height("Before\nLine two")
	// A reloaded tab can replace the buffer with the same initial version.
	app.setTabDocument(tab, workspace.Document{Path: "Spacing.md", Text: "After  \nLine two\n"})
	if wide := height("After\nLine two"); wide <= before {
		t.Fatalf("replacement draft did not pick up settings line spacing: %v <= %v", wide, before)
	}
	app.preferences.Export.LineSpacing = "1.0"
	if narrow := height("After\nLine two"); narrow != before {
		t.Fatalf("unchanged draft used stale settings line spacing: %v != %v", narrow, before)
	}
	tab.draft.Edit(editor.Edit{Start: 0, End: len("After"), Text: "Updated"})
	height("Updated\nLine two")
}
