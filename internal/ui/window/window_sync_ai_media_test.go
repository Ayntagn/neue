package window

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/core/aiworkspace"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/egoist/mygo/ui"
)

// P1-4: Linking an unlinked mention in an open target note applies the link
// directly to the open buffer (preserving unsaved edits & undo) and handles
// Unicode case-length differences safely while skipping fenced & inline code.
func TestLinkUnlinkedMentionPreservesOpenEditsAndUnicode(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultDir := filepath.Join(t.TempDir(), "LinkVault")
	if err := os.MkdirAll(vaultDir, 0o755); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(vaultDir, "Kelvin.md")
	if err := os.WriteFile(targetPath, []byte("# Kelvin\n\nTarget note.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	openSrcPath := filepath.Join(vaultDir, "OpenSource.md")
	openSrcRaw := "# OpenSource\n\n```\nKelvin in fence\n```\n\nInline `Kelvin` stays code, prose Kelvin becomes a link.\n"
	if err := os.WriteFile(openSrcPath, []byte(openSrcRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	unicodeSrcPath := filepath.Join(vaultDir, "UnicodeClosed.md")
	// Turkish dotted capital 'İ' (U+0130, 2 UTF-8 bytes) lowercases to 'i\u0307' (3 bytes),
	// shifting strings.ToLower byte offsets; 'K' (Kelvin sign, 3 bytes) folds to 'k' (1 byte).
	unicodeSrcRaw := "# UnicodeClosed\n\n```\nKelvin in fence\n```\n\n`Kelvin` in code.\n\nİstanbul study of Kelvin scale.\n"
	if err := os.WriteFile(unicodeSrcPath, []byte(unicodeSrcRaw), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	// Open OpenSource.md and make an unsaved in-memory edit.
	openSess, err := app.OpenDiskFile(openSrcPath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	tester.Type("UNSAVED ")
	tester.Frame()

	// Link mention inside the open note: MUST preserve "UNSAVED " and convert prose Kelvin!
	app.linkUnlinkedMention(shell.UnlinkedMentionItem{
		SourcePath:  openSrcPath,
		MatchedTerm: "Kelvin",
		Context:     "Inline `Kelvin` stays code, prose Kelvin becomes a link.",
	}, "Kelvin")

	afterOpen := app.serializeSessionRaw(openSess)
	if !strings.Contains(afterOpen, "UNSAVED") {
		t.Fatalf("linking mention discarded unsaved edit in open buffer:\n%s", afterOpen)
	}
	if !strings.Contains(afterOpen, "[[Kelvin]]") {
		t.Fatalf("expected [[Kelvin]] in open buffer after link:\n%s", afterOpen)
	}
	if !strings.Contains(afterOpen, "`Kelvin`") {
		t.Fatalf("inline code `Kelvin` should NOT be linked:\n%s", afterOpen)
	}

	// Link mention inside the closed Unicode note: zero panic, valid UTF-8, skips fence & inline code.
	app.linkUnlinkedMention(shell.UnlinkedMentionItem{
		SourcePath:  unicodeSrcPath,
		MatchedTerm: "Kelvin",
		Context:     "İstanbul study of Kelvin scale.",
	}, "Kelvin")

	unicodeAfterBytes, err := os.ReadFile(unicodeSrcPath)
	if err != nil {
		t.Fatal(err)
	}
	unicodeAfter := string(unicodeAfterBytes)
	if !strings.Contains(unicodeAfter, "İstanbul study of [[Kelvin]] scale.") {
		t.Fatalf("UTF-8-safe link failed on Unicode note:\n%s", unicodeAfter)
	}
	if !strings.Contains(unicodeAfter, "```\nKelvin in fence\n```") {
		t.Fatalf("fenced code block was altered:\n%s", unicodeAfter)
	}
	if !strings.Contains(unicodeAfter, "`Kelvin` in code.") {
		t.Fatalf("inline code was altered:\n%s", unicodeAfter)
	}
}

// P1-5: Editing a split sheet in rich view and then editing in Source view
// must refresh sourceRaw from the rich edit rather than erasing it.
func TestSourceRichSplitCoordinationPreservesRichEdit(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	notePath := filepath.Join(t.TempDir(), "SplitSync.md")
	if err := os.WriteFile(notePath, []byte("# SplitSync\n\nOriginal paragraph.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// Split the sheet so two columns share the same session: colA=Rich, colB=Source.
	colA := app.Shell.ActiveColumn
	app.splitColumn(colA)
	colB := app.Shell.ActiveColumn
	if colA == colB {
		t.Fatal("expected a second column after splitColumn")
	}
	app.Shell.SetSourceMode(colB, true)
	tester.Frame()

	// Focus Column A (Rich view) and type a rich edit.
	app.Shell.SelectColumn(colA)
	tester.Frame()
	tester.Type("RICH_EDIT ")
	tester.Frame()

	// Refresh/render frame: Source view's buffer must pick up RICH_EDIT automatically.
	if !strings.Contains(sess.sourceRaw, "RICH_EDIT") {
		t.Fatalf("sourceRaw was not refreshed after sibling rich edit:\n%s", sess.sourceRaw)
	}

	// Now edit in Source view on top of sourceRaw and flush to disk.
	updatedSource := sess.sourceRaw + "\nSOURCE_EDIT line.\n"
	if err := app.syncSourceToEngine(sess, updatedSource); err != nil {
		t.Fatalf("syncSourceToEngine failed: %v", err)
	}
	if err := app.FlushPending(); err != nil {
		t.Fatalf("FlushPending failed: %v", err)
	}
	onDisk, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "RICH_EDIT") || !strings.Contains(string(onDisk), "SOURCE_EDIT") {
		t.Fatalf("expected BOTH RICH_EDIT and SOURCE_EDIT on disk, got:\n%s", string(onDisk))
	}
}

// P1-7, P2-13 & Visual P2-6: Clear while AI request is in flight never panics
// or races under -race; local RAG caches by vaultRev with unique note keys and
// formats responses using the matching chunk text stripped of Markdown markers.
func TestAIWorkspaceConcurrentClearWhileBusyAndMatchingExcerpt(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	v1 := filepath.Join(t.TempDir(), "VaultOne")
	v2 := filepath.Join(t.TempDir(), "VaultTwo")
	if err := os.MkdirAll(v1, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(v2, 0o755); err != nil {
		t.Fatal(err)
	}

	welcomePath := filepath.Join(v1, "Welcome Note.md")
	welcomeBody := strings.Join([]string{
		"# Welcome Note",
		"",
		"Welcome to your quiet distraction-free writing space. This long introductory paragraph describes typography, color themes, and general aesthetics across many words so that a naive 220-character prefix slice would stop right here in the introduction without ever reaching the FAQ.",
		"",
		`<details name="faq">`,
		`<summary>How does **lossless** saving work?</summary>`,
		"Lossless saving preserves untouched ==YAML frontmatter== and [[Research/Field Notes|field notes]] byte-for-byte on disk.",
		`</details>`,
		"",
	}, "\n")
	if err := os.WriteFile(welcomePath, []byte(welcomeBody), 0o644); err != nil {
		t.Fatal(err)
	}
	// Duplicate relative filename in second vault to test unambiguous citation identity (P2-13).
	dupPath := filepath.Join(v2, "Welcome Note.md")
	if err := os.WriteFile(dupPath, []byte("# Duplicate Note\n\nCompletely unrelated astrophysics text about quasars.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(v1); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(v2); err != nil {
		t.Fatal(err)
	}

	// Part A: Visual P2-6 matching-chunk excerpt + Markdown stripping + P2-13 cache.
	app.sendAIPrompt("How does lossless saving work?")
	deadline := time.Now().Add(5 * time.Second)
	for app.ai.isBusy() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	msgs := app.ai.snapshotMessages()
	if len(msgs) != 2 {
		t.Fatalf("expected 2 AI messages, got %d", len(msgs))
	}
	reply := msgs[1]
	if !strings.Contains(strings.ToLower(reply.Content), "yaml frontmatter") {
		t.Fatalf("expected matching FAQ lossless explanation in excerpt, got:\n%s", reply.Content)
	}
	if strings.Contains(reply.Content, "**") || strings.Contains(reply.Content, "==") || strings.Contains(reply.Content, "[[") {
		t.Fatalf("expected raw Markdown markers stripped from AI excerpt, got:\n%s", reply.Content)
	}
	if len(reply.Citations) == 0 || reply.Citations[0].Path != welcomePath {
		t.Fatalf("expected citation pointing unambiguously to %q, got %#v", welcomePath, reply.Citations)
	}

	// Part B: P1-7 concurrent Clear() while a configured LLM request is in flight (-race).
	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce sync.Once
	app.ai.mu.Lock()
	app.ai.config = aiworkspace.Config{Protocol: aiworkspace.ProtocolOpenAI, Model: "mock-model"}
	app.ai.ragHook = func(ctx context.Context) {
		enteredOnce.Do(func() { close(entered) })
		select {
		case <-release:
		case <-ctx.Done():
		}
	}
	app.ai.chatFn = func(ctx context.Context, _ aiworkspace.Config, req []aiworkspace.Message, onDelta func(string, aiworkspace.StreamProgress)) (aiworkspace.ChatReply, error) {
		onDelta("chunk-1", aiworkspace.StreamProgress{})
		return aiworkspace.ChatReply{Text: "final reply"}, nil
	}
	app.ai.mu.Unlock()

	app.sendAIPrompt("First prompt to cancel")
	<-entered
	// Concurrently clear while worker is in flight — must NOT panic or race!
	app.ai.clear()
	close(release)
	time.Sleep(50 * time.Millisecond)

	if app.ai.isBusy() {
		t.Fatal("AI bridge should not remain busy after Clear()")
	}
	if got := app.ai.snapshotMessages(); len(got) != 0 {
		t.Fatalf("expected 0 messages after Clear(), got %d", len(got))
	}

	// A follow-up request after Clear() must complete cleanly.
	app.ai.mu.Lock()
	app.ai.ragHook = nil
	app.ai.mu.Unlock()
	app.sendAIPrompt("Second prompt after clear")
	deadline = time.Now().Add(5 * time.Second)
	for app.ai.isBusy() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	msgs2 := app.ai.snapshotMessages()
	if len(msgs2) != 2 || msgs2[1].Content != "final reply" {
		t.Fatalf("expected clean follow-up reply after clear, got %#v", msgs2)
	}
}

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 120, G: 80, B: 200, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// P2-6: Disk-backed Markdown notes resolve relative images directly from disk
// (not SQLite) and write inserted/pasted images to <noteDir>/assets/<slug>.<ext>.
func TestMediaDiskNoteRelativeResolutionAndAssetsWrite(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	noteDir := t.TempDir()
	pngBytes := makeTestPNG(t, 4, 3)
	if err := os.WriteFile(filepath.Join(noteDir, "photo.png"), pngBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(noteDir, "Gallery.md")
	if err := os.WriteFile(notePath, []byte("# Gallery\n\n![Photo](photo.png)\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	el := app.frontEditor()
	if el == nil || el.Pictures == nil {
		t.Fatal("expected active editor with disk picture resolver")
	}
	gotBytes, err := el.Pictures.Read("photo.png")
	if err != nil {
		t.Fatalf("disk picture resolver failed to read relative photo.png: %v", err)
	}
	if !bytes.Equal(gotBytes, pngBytes) {
		t.Fatal("read bytes do not match photo.png on disk")
	}

	// Insert/paste an image into the disk note -> must write <noteDir>/assets/<slug>.png!
	pastePNG := makeTestPNG(t, 6, 5)
	done := make(chan []profile.Picture, 1)
	app.keepDiskPictures(sess, []page.Incoming{{Data: pastePNG, Name: "My Diagram.png"}}, func(kept []profile.Picture) {
		done <- kept
	})
	kept := <-done
	if len(kept) != 1 || kept[0].Media != "assets/my-diagram.png" {
		t.Fatalf("unexpected kept disk picture: %#v", kept)
	}
	if kept[0].Width != 6 || kept[0].Height != 5 {
		t.Fatalf("unexpected dimensions: %dx%d", kept[0].Width, kept[0].Height)
	}
	written, err := os.ReadFile(filepath.Join(noteDir, "assets", "my-diagram.png"))
	if err != nil {
		t.Fatalf("attachment file was not written to assets/: %v", err)
	}
	if !bytes.Equal(written, pastePNG) {
		t.Fatal("written attachment bytes mismatch")
	}
}

// P2-7: Disk edits debounce off the synchronous View() frame, template discovery
// caches by vaultRev, and Shell.BacklinksFor loads unlinked mentions lazily.
func TestFlushDebouncedDiskSaveCachedTemplatesAndLazyBacklinks(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultDir := filepath.Join(t.TempDir(), "PerfVault")
	if err := os.MkdirAll(filepath.Join(vaultDir, "_templates"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "_templates", "Daily.md"), []byte("# {{title}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	targetPath := filepath.Join(vaultDir, "Orbit.md")
	if err := os.WriteFile(targetPath, []byte("# Orbit\n\nInitial body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mentionPath := filepath.Join(vaultDir, "Journal.md")
	if err := os.WriteFile(mentionPath, []byte("# Journal\n\nThinking about Orbit today.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultDir); err != nil {
		t.Fatal(err)
	}

	// 1. Template discovery caches by vaultRev without re-walking filesystem.
	t1 := app.discoverTemplates()
	if len(t1) != 1 {
		t.Fatalf("expected 1 template, got %d", len(t1))
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "_templates", "Meeting.md"), []byte("# {{title}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t2 := app.discoverTemplates()
	if len(t2) != 1 {
		t.Fatalf("expected cached templates (len=1) while vaultRev unchanged, got %d", len(t2))
	}
	app.bumpVaultState()
	t3 := app.discoverTemplates()
	if len(t3) != 2 {
		t.Fatalf("expected 2 templates after vaultRev bump, got %d", len(t3))
	}

	// 2. Lazy BacklinksFor defers unlinked mention scan until LoadUnlinked is invoked.
	sess, err := app.OpenDiskFile(targetPath, false)
	if err != nil {
		t.Fatal(err)
	}
	bl := app.Shell.BacklinksFor(sheetName(sess.page), false)
	if len(bl.Unlinked) != 0 {
		t.Fatalf("expected Unlinked to be empty when includeUnlinked=false, got %d", len(bl.Unlinked))
	}
	if bl.LoadUnlinked == nil {
		t.Fatal("expected lazy LoadUnlinked callback to be provided")
	}
	lazyUnlinked := bl.LoadUnlinked()
	if len(lazyUnlinked) != 1 || lazyUnlinked[0].MatchedTerm != "Orbit" {
		t.Fatalf("unexpected lazy unlinked mentions: %#v", lazyUnlinked)
	}

	// 3. Debounced disk autosave: editing on a frame does NOT synchronously write disk,
	// and saves cleanly once the debounce timer fires (or immediately on FlushPending).
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	tester.Type("DEBOUNCED ")
	tester.Frame()

	immediateDisk, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(immediateDisk), "DEBOUNCED") {
		t.Fatalf("disk write happened synchronously during View() frame instead of debouncing")
	}

	// Wait past diskAutosaveDelay (350ms), pump a frame to trigger background write, and wait.
	time.Sleep(diskAutosaveDelay + 80*time.Millisecond)
	tester.Frame()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		b, _ := os.ReadFile(targetPath)
		if strings.Contains(string(b), "DEBOUNCED") {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	afterDebounce, err := os.ReadFile(targetPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(afterDebounce), "DEBOUNCED") {
		t.Fatalf("debounced background disk save did not write edit:\n%s", string(afterDebounce))
	}
}
