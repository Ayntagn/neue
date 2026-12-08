package window

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/egoist/mygo/ui"
)

func TestPriorityDiskAutosaveNoStarvationAndOrdering(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	activePath := filepath.Join(dir, "Active.md")
	pinnedPath := filepath.Join(dir, "Pinned.md")
	bgPath := filepath.Join(dir, "Background.md")
	for _, p := range []string{activePath, pinnedPath, bgPath} {
		if err := os.WriteFile(p, []byte("# Note\n\nInitial.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	bgSess, err := app.OpenDiskFile(bgPath, false)
	if err != nil {
		t.Fatal(err)
	}
	pinnedSess, err := app.OpenDiskFile(pinnedPath, true)
	if err != nil {
		t.Fatal(err)
	}
	activeSess, err := app.OpenDiskFile(activePath, true)
	if err != nil {
		t.Fatal(err)
	}
	if !app.Pin("sheet:"+app.diskSheetID(pinnedPath), true) {
		t.Fatal("failed to pin disk note")
	}

	// Render a frame to open engines for all three sessions.
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// Verify active session is P0Active, pinned is P0Pinned, background is P1Normal.
	if got := app.diskSessionPriority(activeSess); got != diskPriorityP0Active {
		t.Fatalf("active priority = %v, want P0Active", got)
	}
	if got := app.diskSessionPriority(pinnedSess); got != diskPriorityP0Pinned {
		t.Fatalf("pinned priority = %v, want P0Pinned", got)
	}
	if got := app.diskSessionPriority(bgSess); got != diskPriorityP1Normal {
		t.Fatalf("background priority = %v, want P1Normal", got)
	}

	// 1. P0 hard 2s max-wait ceiling: continuous typing cannot defer past firstDirtyAt+2s.
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	activeSess.diskDirty = true
	activeSess.firstDirtyAt = t0
	activeSess.lastEditAt = t0.Add(1900 * time.Millisecond)
	due := app.diskSessionDueAt(activeSess, diskPriorityP0Active, t0.Add(1900*time.Millisecond))
	if want := t0.Add(diskP0MaxWait); !due.Equal(want) {
		t.Fatalf("P0 max-wait ceiling due = %v, want %v", due, want)
	}

	// 2. Zero timer starvation on unchanged View() frames.
	now := time.Now()
	activeSess.firstDirtyAt = now
	activeSess.lastEditAt = now
	app.markSessionDirty(activeSess)
	app.recomputeDiskAutosaveSchedule(now, true)
	app.diskSaveMu.Lock()
	initialDeadline := app.diskSaveDeadline
	app.diskSaveMu.Unlock()
	if initialDeadline.IsZero() {
		t.Fatal("expected autosave timer deadline to be armed")
	}
	// Simulate 10 unchanged View() frames advancing time by 20ms each: deadline MUST NOT push forward!
	for i := 1; i <= 10; i++ {
		app.recomputeDiskAutosaveSchedule(now.Add(time.Duration(i)*20*time.Millisecond), false)
		app.diskSaveMu.Lock()
		cur := app.diskSaveDeadline
		app.diskSaveMu.Unlock()
		if cur.After(initialDeadline) {
			t.Fatalf("timer starved! deadline pushed from %v to %v on unchanged frame %d", initialDeadline, cur, i)
		}
	}

	// 3. Strict P0Active > P0Pinned > P1Normal job ordering.
	pinnedSess.diskDirty = true
	pinnedSess.firstDirtyAt = t0
	pinnedSess.lastEditAt = t0
	bgSess.diskDirty = true
	bgSess.firstDirtyAt = t0
	bgSess.lastEditAt = t0
	activeSess.firstDirtyAt = t0.Add(100 * time.Millisecond) // even if newer, P0Active goes first!
	activeSess.lastEditAt = t0.Add(100 * time.Millisecond)
	app.markSessionDirty(pinnedSess)
	app.markSessionDirty(bgSess)
	app.markSessionDirty(activeSess)

	// At t0+400ms, only P0Active & P0Pinned are due; P1Normal is deferred to nextDue.
	jobsP0, nextDue := app.collectDueDiskSaveJobs(t0.Add(400*time.Millisecond), false)
	if len(jobsP0) != 2 {
		t.Fatalf("at +400ms expected 2 P0 jobs, got %d", len(jobsP0))
	}
	if jobsP0[0].path != activePath || jobsP0[1].path != pinnedPath {
		t.Fatalf("unexpected P0 order: %q then %q", jobsP0[0].path, jobsP0[1].path)
	}
	if nextDue.IsZero() || !nextDue.Equal(t0.Add(diskP1Delay)) {
		t.Fatalf("expected P1 nextDue = %v, got %v", t0.Add(diskP1Delay), nextDue)
	}

	// When all 3 are due, order is strictly P0Active, P0Pinned, P1Normal.
	allJobs, _ := app.collectDueDiskSaveJobs(t0.Add(6*time.Second), false)
	if len(allJobs) != 3 {
		t.Fatalf("expected 3 jobs, got %d", len(allJobs))
	}
	if allJobs[0].path != activePath || allJobs[1].path != pinnedPath || allJobs[2].path != bgPath {
		t.Fatalf("unexpected priority order: %q, %q, %q", allJobs[0].path, allJobs[1].path, allJobs[2].path)
	}

	// 4. Explicit SaveActiveDiskSheet (⌘S) sets explicitSavedAt for the quiet "Saved" caption.
	if err := app.SaveActiveDiskSheet(); err != nil {
		t.Fatalf("SaveActiveDiskSheet failed: %v", err)
	}
	banner := app.diskBannerFor(sheetName(activeSess.page))
	if banner.SavedAt.IsZero() {
		t.Fatal("expected explicitSavedAt to be populated after SaveActiveDiskSheet")
	}
}

func TestCrashSafeDraftRecoveryKeepAndDiscard(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	dataDir := t.TempDir()
	if err := app.InitVault(dataDir); err != nil {
		t.Fatal(err)
	}

	// --- Keep flow ---
	noteKeep := filepath.Join(t.TempDir(), "KeepMe.md")
	if err := os.WriteFile(noteKeep, []byte("# KeepMe\n\nOn-disk version.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.vault.mgr.DraftStore().WriteDraft(noteKeep, []byte("# KeepMe\n\nRecovered crash draft.\n"), "", "autosave"); err != nil {
		t.Fatal(err)
	}

	sessKeep, err := app.OpenDiskFile(noteKeep, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	if !sessKeep.draftPending {
		t.Fatal("expected draftPending=true after opening file with differing crash draft")
	}
	banner := app.diskBannerFor(sheetName(sessKeep.page))
	if !banner.DraftRecovered || banner.OnKeepDraft == nil || banner.OnDiscardDraft == nil {
		t.Fatalf("expected DraftRecovered banner with handlers, got %#v", banner)
	}
	if !tester.HasText("Keep") || !tester.HasText("Discard") {
		t.Fatalf("expected recovery strip actions in UI, got texts: %#v", tester.Texts())
	}

	// Choose Keep: draft content loads into editor, saves to disk, and clears DraftStore.
	banner.OnKeepDraft()
	if sessKeep.draftPending {
		t.Fatal("draftPending should clear after Keep")
	}
	if err := app.FlushPending(); err != nil {
		t.Fatalf("FlushPending after Keep failed: %v", err)
	}
	saved, err := os.ReadFile(noteKeep)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "Recovered crash draft.") {
		t.Fatalf("expected kept draft on disk, got:\n%s", string(saved))
	}
	if app.vault.mgr.DraftStore().HasDraft(noteKeep) {
		t.Fatal("draft should be cleared from DraftStore after atomic target save succeeds")
	}

	// --- Discard flow ---
	noteDiscard := filepath.Join(t.TempDir(), "DiscardMe.md")
	if err := os.WriteFile(noteDiscard, []byte("# DiscardMe\n\nOriginal disk body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := app.vault.mgr.DraftStore().WriteDraft(noteDiscard, []byte("# DiscardMe\n\nUnwanted draft.\n"), "", "autosave"); err != nil {
		t.Fatal(err)
	}
	sessDiscard, err := app.OpenDiskFile(noteDiscard, false)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !sessDiscard.draftPending {
		t.Fatal("expected draftPending=true for DiscardMe")
	}
	app.diskBannerFor(sheetName(sessDiscard.page)).OnDiscardDraft()
	if sessDiscard.draftPending {
		t.Fatal("draftPending should clear after Discard")
	}
	if app.vault.mgr.DraftStore().HasDraft(noteDiscard) {
		t.Fatal("draft should be deleted from DraftStore after Discard")
	}
	stillOnDisk, _ := os.ReadFile(noteDiscard)
	if !strings.Contains(string(stillOnDisk), "Original disk body.") {
		t.Fatalf("Discard should keep on-disk content intact, got:\n%s", string(stillOnDisk))
	}
}

func TestVaultFileOpsPinAndFolderSearch(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultRoot := filepath.Join(t.TempDir(), "Knowledge")
	dirWork := filepath.Join(vaultRoot, "Work", "2026")
	dirArchive := filepath.Join(vaultRoot, "Archive")
	if err := os.MkdirAll(dirWork, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dirArchive, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dirWork, "Roadmap.md")
	if err := os.WriteFile(notePath, []byte("# Roadmap\n\n计划 Q4 launch targets.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	archiveNote := filepath.Join(dirArchive, "Old.md")
	if err := os.WriteFile(archiveNote, []byte("# Old\n\nQ4 archive note.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	v, err := app.MountVault(vaultRoot)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Nested subfolder browsing: Vault -> Work -> Work/2026.
	topSub := app.Groups(vaultGroupID(v.Root))
	if len(topSub) != 2 {
		t.Fatalf("expected 2 top-level vault folders (Archive, Work), got %#v", topSub)
	}
	nestedSub := app.Groups(vaultFolderID(v.Root, "Work"))
	if len(nestedSub) != 1 || nestedSub[0].Name != "2026" || nestedSub[0].RelPath != "Work/2026" {
		t.Fatalf("expected nested Work/2026 subfolder, got %#v", nestedSub)
	}
	if g, ok := app.Group(vaultFolderID(v.Root, "Work/2026")); !ok || g.Count != 1 {
		t.Fatalf("expected vaultGroup(Work/2026) with count=1, got ok=%v g=%#v", ok, g)
	}

	// 2. Folder search populates Found.Groups and $in:Work/2026 scopes sheet hits.
	foundFolder := app.Search("2026")
	if len(foundFolder.Groups) == 0 || foundFolder.Groups[0].Group.RelPath != "Work/2026" {
		t.Fatalf("expected Found.Groups to match Work/2026, got %#v", foundFolder.Groups)
	}
	if len(foundFolder.Groups[0].Path) < 2 || foundFolder.Groups[0].Path[0] != "Knowledge" || foundFolder.Groups[0].Path[1] != "Work" {
		t.Fatalf("unexpected breadcrumb path: %#v", foundFolder.Groups[0].Path)
	}

	scoped := app.Search("$in:Work/2026 Q4")
	if len(scoped.Sheets) != 1 || scoped.Sheets[0].Title != "Roadmap" {
		t.Fatalf("expected $in:Work/2026 to return only Roadmap, got %#v", scoped.Sheets)
	}

	// 3. Zig textkernel exercised via SheetInfo on closed disk note with CJK + ASCII.
	info, ok := app.SheetInfo(app.diskSheetID(notePath))
	if !ok || info.CJK != 2 || info.Words < 5 {
		t.Fatalf("expected textkernel CJK=2 and Words>=5 on closed disk note, got ok=%v info=%#v", ok, info)
	}

	// 4. Pin persistence for vault, subfolder, and note.
	if !app.Pin("group:"+vaultGroupID(v.Root), true) {
		t.Fatal("failed to pin vault")
	}
	if !app.Pin("group:"+vaultFolderID(v.Root, "Work/2026"), true) {
		t.Fatal("failed to pin vault subfolder")
	}
	roadmapID := app.diskSheetID(notePath)
	if !app.Pin("sheet:"+roadmapID, true) {
		t.Fatal("failed to pin disk note")
	}
	if vg, ok := app.Group(vaultGroupID(v.Root)); !ok || !vg.Pinned {
		t.Fatalf("expected vault pinned=true, got %#v", vg)
	}
	if fg, ok := app.Group(vaultFolderID(v.Root, "Work/2026")); !ok || !fg.Pinned {
		t.Fatalf("expected subfolder pinned=true, got %#v", fg)
	}
	sheets := app.Sheets(shell.Place{Kind: shell.PlaceGroup, Group: vaultFolderID(v.Root, "Work/2026")})
	if len(sheets) != 1 || !sheets[0].Pinned {
		t.Fatalf("expected pinned disk sheet in Work/2026, got %#v", sheets)
	}

	// 5. NewSheet inside vault subfolder creates a real .md file on disk and opens it.
	app.NewSheet(vaultFolderID(v.Root, "Work/2026"), shell.Last)
	createdSess, _, hasActive := app.activeSession()
	if !hasActive || !app.isDiskSession(createdSess) {
		t.Fatal("expected NewSheet in vault subfolder to open a new disk session")
	}
	if filepath.Dir(createdSess.diskPath) != dirWork {
		t.Fatalf("new sheet created in %q, want %q", filepath.Dir(createdSess.diskPath), dirWork)
	}
	createdID := sheetName(createdSess.page)

	// 6. RenameSheet preserves PageKey and updates open session diskPath.
	origKey := createdSess.key
	if !app.RenameSheet(createdID, "Q4 Milestones") {
		t.Fatal("RenameSheet failed")
	}
	if filepath.Base(createdSess.diskPath) != "Q4 Milestones.md" {
		t.Fatalf("expected renamed file Q4 Milestones.md, got %q", createdSess.diskPath)
	}
	if createdSess.key != origKey {
		t.Fatalf("RenameSheet changed PageKey: got %d, want %d", createdSess.key, origKey)
	}

	// 7. DuplicateSheet creates a copy on disk.
	dupID := app.DuplicateSheet(createdID)
	if dupID == "" {
		t.Fatal("DuplicateSheet returned empty ID")
	}
	dupPath, ok := app.diskPathForSheetID(dupID)
	if !ok {
		t.Fatalf("could not resolve duplicated disk sheet %q", dupID)
	}
	if _, err := os.Stat(dupPath); err != nil {
		t.Fatalf("duplicated file missing on disk: %v", err)
	}

	// 8. MoveSheet moves open disk sheet to Archive, preserving PageKey & updating diskPath.
	if !app.MoveSheet(createdID, vaultFolderID(v.Root, "Archive"), shell.Last) {
		t.Fatal("MoveSheet to Archive failed")
	}
	if filepath.Dir(createdSess.diskPath) != dirArchive {
		t.Fatalf("moved sheet dir = %q, want %q", filepath.Dir(createdSess.diskPath), dirArchive)
	}
	if createdSess.key != origKey {
		t.Fatalf("MoveSheet changed PageKey: got %d, want %d", createdSess.key, origKey)
	}
	movedPath := createdSess.diskPath

	// 9. TrashSheet moves safely to dataDir/trash/ with Undo; RestoreSheet brings it back.
	if !app.TrashSheet(createdID) {
		t.Fatal("TrashSheet failed")
	}
	if _, err := os.Stat(movedPath); !os.IsNotExist(err) {
		t.Fatalf("trashed file should no longer exist at %q", movedPath)
	}
	if !app.RestoreSheet(createdID) {
		t.Fatal("RestoreSheet Undo failed")
	}
	if _, err := os.Stat(movedPath); err != nil {
		t.Fatalf("restored file missing at %q: %v", movedPath, err)
	}
}

func TestBacklinksCacheAvoidsRequeryOnSameVaultRev(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultRoot := filepath.Join(t.TempDir(), "LinksVault")
	if err := os.MkdirAll(vaultRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(vaultRoot, "Target.md")
	source := filepath.Join(vaultRoot, "Source.md")
	_ = os.WriteFile(target, []byte("# Target\n\nBody.\n"), 0o644)
	_ = os.WriteFile(source, []byte("# Source\n\nSee [[Target]].\n"), 0o644)
	if _, err := app.MountVault(vaultRoot); err != nil {
		t.Fatal(err)
	}

	id := app.diskSheetID(target)
	first := app.backlinksDataForLazy(id, false)
	if len(first.Incoming) != 1 || first.Rev == 0 {
		t.Fatalf("unexpected first backlinks: %#v", first)
	}
	if app.backlinksCache == nil || app.backlinksCacheRev != first.Rev {
		t.Fatal("expected backlinks cache to be populated for current vaultRev")
	}
	second := app.backlinksDataForLazy(id, false)
	if second.Rev != first.Rev || len(second.Incoming) != 1 {
		t.Fatalf("unexpected cached backlinks: %#v", second)
	}
	app.bumpVaultState()
	if app.backlinksCache != nil {
		t.Fatal("expected bumpVaultState to invalidate backlinks cache")
	}
}

func TestTrashSheetFlushesUnsavedEditsAndPreservesOnFailure(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	// (a) Unsaved edits waiting for autosave are flushed before trashing and restored on Undo.
	dir := t.TempDir()
	notePath := filepath.Join(dir, "UnsavedTrash.md")
	if err := os.WriteFile(notePath, []byte("# Title\n\nOriginal body.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	// Make unsaved edits (do NOT flush to disk yet).
	if err := app.syncSourceToEngine(sess, "# Title\n\nFresh unsaved edit before trash.\n"); err != nil {
		t.Fatal(err)
	}
	// Cancel timer so autosave hasn't written to disk yet.
	app.cancelDiskAutosaveTimer()
	if rawBefore, _ := os.ReadFile(notePath); strings.Contains(string(rawBefore), "Fresh unsaved edit") {
		t.Fatalf("expected edits to still be unsaved before TrashSheet, got:\n%s", string(rawBefore))
	}

	sheetID := sheetName(sess.page)
	if !app.TrashSheet(sheetID) {
		t.Fatal("TrashSheet failed for dirty open disk note")
	}
	if _, err := os.Stat(notePath); !os.IsNotExist(err) {
		t.Fatalf("expected trashed note to be removed from %q", notePath)
	}
	if app.diskSessionForPath(notePath) != nil {
		t.Fatal("expected disk session to be dropped after successful TrashSheet")
	}
	if !app.RestoreSheet(sheetID) {
		t.Fatal("RestoreSheet Undo failed")
	}
	restored, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatalf("restored note missing: %v", err)
	}
	if !strings.Contains(string(restored), "Fresh unsaved edit before trash.") {
		t.Fatalf("expected restored note to preserve unsaved edits, got:\n%s", string(restored))
	}

	// (b) Failed trash (external conflict OR filesystem error) keeps open session and edits intact.
	conflictPath := filepath.Join(dir, "ConflictTrash.md")
	if err := os.WriteFile(conflictPath, []byte("# Conflict\n\nBase.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cSess, err := app.OpenDiskFile(conflictPath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := app.syncSourceToEngine(cSess, "# Conflict\n\nLocal edits.\n"); err != nil {
		t.Fatal(err)
	}
	cSess.diskConflict = true
	if app.TrashSheet(sheetName(cSess.page)) {
		t.Fatal("TrashSheet must fail when disk session has an unresolved conflict")
	}
	if app.diskSessionForPath(conflictPath) == nil || cSess.engine == nil {
		t.Fatal("failed TrashSheet on conflict must keep open session and editor intact")
	}
	if raw := app.serializeSessionRaw(cSess); !strings.Contains(raw, "Local edits.") {
		t.Fatalf("expected local edits preserved after failed TrashSheet, got:\n%s", raw)
	}

	// Also verify TrashNote filesystem failure keeps open session & edits intact.
	roDir := filepath.Join(t.TempDir(), "readonly")
	if err := os.MkdirAll(roDir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(roDir, 0o755) }()
	roPath := filepath.Join(roDir, "Locked.md")
	if err := os.WriteFile(roPath, []byte("# Locked\n\nKeep me.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	roSess, err := app.OpenDiskFile(roPath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := os.Chmod(roDir, 0o555); err != nil {
		t.Fatal(err)
	}
	if app.TrashSheet(sheetName(roSess.page)) {
		t.Fatal("expected TrashSheet to fail when parent dir is read-only")
	}
	if app.diskSessionForPath(roPath) == nil || roSess.engine == nil {
		t.Fatal("failed TrashNote must leave open session and editor intact")
	}
}

func TestKeepRecoveredDraftPostCrashExternalEditEntersConflict(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	notePath := filepath.Join(t.TempDir(), "PostCrash.md")
	v1 := []byte("# PostCrash\n\nVersion 1 before crash.\n")
	v1Hash := sha256.Sum256(v1)
	if err := os.WriteFile(notePath, v1, 0o644); err != nil {
		t.Fatal(err)
	}
	// Crash draft based on v1.
	if err := app.vault.mgr.DraftStore().WriteDraft(
		notePath,
		[]byte("# PostCrash\n\nUnsaved crash draft edits.\n"),
		hex.EncodeToString(v1Hash[:]),
		"autosave",
	); err != nil {
		t.Fatal(err)
	}
	// Another app modifies the file AFTER the crash.
	v2 := []byte("# PostCrash\n\nExternal app post-crash edits.\n")
	v2Hash := sha256.Sum256(v2)
	if err := os.WriteFile(notePath, v2, 0o644); err != nil {
		t.Fatal(err)
	}

	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	if !sess.draftPending || !sess.hasDraftBaseHash || sess.draftBaseHash != v1Hash {
		t.Fatalf("expected draftPending with v1 baseHash, got pending=%v hasBase=%v", sess.draftPending, sess.hasDraftBaseHash)
	}

	// User clicks Keep: MUST enter conflict resolution instead of silently overwriting v2!
	app.diskBannerFor(sheetName(sess.page)).OnKeepDraft()
	if !sess.diskConflict {
		t.Fatal("expected KeepRecoveredDraft after post-crash external edit to set diskConflict=true")
	}
	if !sess.hasObservedDiskHash || sess.observedDiskHash != v2Hash {
		t.Fatalf("expected observedDiskHash to match v2, got has=%v", sess.hasObservedDiskHash)
	}
	if sess.diskHash != v1Hash {
		t.Fatal("expected session.diskHash to remain pre-crash draftBaseHash (v1), not v2")
	}
	if !app.vault.mgr.DraftStore().HasDraft(notePath) {
		t.Fatal("expected recovery draft to stay persisted while conflict is unresolved")
	}
	if raw := app.serializeSessionRaw(sess); !strings.Contains(raw, "Unsaved crash draft edits.") {
		t.Fatalf("expected recovered draft loaded into editor, got:\n%s", raw)
	}

	// FlushPending must return PendingConflictError and leave external v2 untouched on disk!
	flushErr := app.FlushPending()
	var pce *PendingConflictError
	if !errors.As(flushErr, &pce) {
		t.Fatalf("expected PendingConflictError from FlushPending, got %v", flushErr)
	}
	onDisk, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(onDisk), "External app post-crash edits.") {
		t.Fatalf("post-crash external edits were overwritten! onDisk:\n%s", string(onDisk))
	}
}

func TestAsyncDraftWritesSequenceGuardedNoStaleOverwriteOrResurrection(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	notePath := filepath.Join(t.TempDir(), "OrderedDraft.md")
	if err := os.WriteFile(notePath, []byte("# Ordered\n\nBase.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	canon := sess.diskCanonicalPath
	if canon == "" {
		canon = canonicalDiskKey(notePath)
	}

	// Pause seq=1 before I/O so seq=2 completes first; verify seq=1 cannot overwrite seq=2.
	var mu sync.Mutex
	var holdSeq uint64 = 1
	started := make(chan uint64, 4)
	release := make(chan struct{})
	app.draftMu.Lock()
	app.draftBeforeIO = func(p string, seq uint64) {
		if p != canon {
			return
		}
		mu.Lock()
		target := holdSeq
		ch := release
		mu.Unlock()
		if seq == target {
			started <- seq
			<-ch
		}
	}
	app.draftMu.Unlock()

	if err := app.syncSourceToEngine(sess, "# Ordered\n\nDraft V1 older.\n"); err != nil {
		t.Fatal(err)
	}
	app.cancelDiskAutosaveTimer()
	now := time.Now()
	app.persistDiskDraft(sess, now, "autosave", true)
	if got := <-started; got != 1 {
		t.Fatalf("expected seq=1 to pause, got %d", got)
	}
	// lastDraftRaw must NOT be optimistically advanced before the async write confirms on UI thread.
	if sess.lastDraftRaw != "" {
		t.Fatalf("lastDraftRaw should not advance before async write confirms, got %q", sess.lastDraftRaw)
	}

	// Issue newer snapshot V2 (seq=2), which completes immediately.
	if err := app.syncSourceToEngine(sess, "# Ordered\n\nDraft V2 newer.\n"); err != nil {
		t.Fatal(err)
	}
	app.cancelDiskAutosaveTimer()
	app.persistDiskDraft(sess, now.Add(2*time.Second), "autosave", true)

	// Wait briefly until seq=2 writes V2 to disk, then release stale seq=1.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if d, ok := app.vault.mgr.DraftStore().LoadDraft(canon); ok && strings.Contains(string(d.Content), "Draft V2 newer.") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	app.waitDiskAutosaves()

	draft, ok := app.vault.mgr.DraftStore().LoadDraft(canon)
	if !ok {
		t.Fatal("expected Draft V2 to remain in DraftStore")
	}
	if !strings.Contains(string(draft.Content), "Draft V2 newer.") {
		t.Fatalf("stale seq=1 overwrote newer Draft V2! got:\n%s", string(draft.Content))
	}
	if !strings.Contains(sess.lastDraftRaw, "Draft V2 newer.") {
		t.Fatalf("expected session.lastDraftRaw to confirm V2, got %q", sess.lastDraftRaw)
	}

	// Part 2: pause seq=3 before I/O, call clearDiskDraft (seq=4), then release seq=3;
	// stale seq=3 MUST NOT resurrect the cleared draft!
	release2 := make(chan struct{})
	mu.Lock()
	holdSeq = 3
	release = release2
	mu.Unlock()

	if err := app.syncSourceToEngine(sess, "# Ordered\n\nDraft V3 before clear.\n"); err != nil {
		t.Fatal(err)
	}
	app.cancelDiskAutosaveTimer()
	app.persistDiskDraft(sess, now.Add(4*time.Second), "autosave", true)
	if got := <-started; got != 3 {
		t.Fatalf("expected seq=3 to pause, got %d", got)
	}
	if _, err := app.clearDiskDraft(canon); err != nil {
		t.Fatalf("clearDiskDraft failed: %v", err)
	}
	close(release2)
	app.waitDiskAutosaves()

	if app.vault.mgr.DraftStore().HasDraft(canon) {
		t.Fatal("stale async draft write resurrected a cleared draft")
	}
}

func TestPersistentDiskSaveErrorBacksOffDeduplicatesNoticeAndRetriesOnCmdS(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(t.TempDir(), "ro-save")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(dir, 0o755) }()

	notePath := filepath.Join(dir, "Backoff.md")
	if err := os.WriteFile(notePath, []byte("# Backoff\n\nInitial.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()

	if err := app.syncSourceToEngine(sess, "# Backoff\n\nEdited while read-only.\n"); err != nil {
		t.Fatal(err)
	}
	app.cancelDiskAutosaveTimer()
	// Make directory read-only so atomic temp-file save fails with a persistent ordinary error.
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}

	// Failure #1 via background autosave.
	_ = app.Notices.take() // clear prior dismiss/info notices before triggering write error
	sess.firstDirtyAt = time.Now().Add(-5 * time.Second)
	sess.lastEditAt = time.Now().Add(-5 * time.Second)
	app.diskSaveDue.Store(true)
	app.startPendingDiskAutosaves()
	app.waitDiskAutosaves()

	if sess.diskSaveFailures != 1 {
		t.Fatalf("expected diskSaveFailures=1, got %d", sess.diskSaveFailures)
	}
	if !sess.diskSaveErrorNotified {
		t.Fatal("expected diskSaveErrorNotified=true after first failure")
	}
	if time.Until(sess.diskSaveNextRetry) <= 500*time.Millisecond {
		t.Fatalf("expected ~2s backoff on first failure, got nextRetry=%v", sess.diskSaveNextRetry)
	}
	firstNotices := app.Notices.take()
	if len(firstNotices) != 1 || firstNotices[0].notice.Kind != NoticeError {
		t.Fatalf("expected 1 error notice on first save error, got %#v", firstNotices)
	}

	// Must NOT schedule an immediate retry while inside backoff window.
	jobs, nextDue := app.collectDueDiskSaveJobs(time.Now(), false)
	if len(jobs) != 0 {
		t.Fatalf("expected 0 due jobs during backoff, got %d", len(jobs))
	}
	if !nextDue.Equal(sess.diskSaveNextRetry) {
		t.Fatalf("expected nextDue=%v, got %v", sess.diskSaveNextRetry, nextDue)
	}
	// Repeated save() frames during backoff must not trigger tight-loop retries.
	app.save()
	app.save()
	if sess.diskSaveFailures != 1 {
		t.Fatalf("expected no tight-loop retry during backoff, failures=%d", sess.diskSaveFailures)
	}

	// Failure #2 after backoff expires: grows to ~5s, deduplicates notice, no redundant draft write.
	canon := sess.diskCanonicalPath
	if canon == "" {
		canon = canonicalDiskKey(notePath)
	}
	draftBefore, ok := app.vault.mgr.DraftStore().LoadDraft(canon)
	if !ok {
		t.Fatal("expected recovery draft to exist after first write failure")
	}
	sess.diskSaveNextRetry = time.Now().Add(-time.Second)
	app.diskSaveDue.Store(true)
	app.startPendingDiskAutosaves()
	app.waitDiskAutosaves()

	if sess.diskSaveFailures != 2 {
		t.Fatalf("expected diskSaveFailures=2, got %d", sess.diskSaveFailures)
	}
	if time.Until(sess.diskSaveNextRetry) <= 3*time.Second {
		t.Fatalf("expected ~5s backoff on second failure, got %v", time.Until(sess.diskSaveNextRetry))
	}
	if gotNotices := len(app.Notices.take()); gotNotices != 0 {
		t.Fatalf("expected 0 duplicate failure notices on second retry, got %d", gotNotices)
	}
	draftAfter, ok := app.vault.mgr.DraftStore().LoadDraft(canon)
	if !ok || !draftAfter.SavedAt.Equal(draftBefore.SavedAt) {
		t.Fatalf("expected no redundant draft rewrite on unchanged retry: before=%v after=%v", draftBefore.SavedAt, draftAfter.SavedAt)
	}

	// Restore permissions and press explicit ⌘S (SaveActiveDiskSheet) while still inside 5s backoff.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := app.SaveActiveDiskSheet(); err != nil {
		t.Fatalf("explicit ⌘S SaveActiveDiskSheet failed after permissions restored: %v", err)
	}
	if sess.diskSaveFailures != 0 || !sess.diskSaveNextRetry.IsZero() || sess.diskSaveErrorNotified {
		t.Fatalf("expected backoff state reset after ⌘S save, got failures=%d nextRetry=%v notified=%v",
			sess.diskSaveFailures, sess.diskSaveNextRetry, sess.diskSaveErrorNotified)
	}
	saved, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(saved), "Edited while read-only.") {
		t.Fatalf("expected ⌘S to flush edited content, got:\n%s", string(saved))
	}
}

func TestFolderScopeSearchAppliesSubtreeFilterBeforeLimit(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultRoot := filepath.Join(t.TempDir(), "BigVault")
	otherDir := filepath.Join(vaultRoot, "Other")
	workDir := filepath.Join(vaultRoot, "Work", "2026")
	workSubDir := filepath.Join(workDir, "SubTarget")
	if err := os.MkdirAll(otherDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workSubDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// 65 notes outside Work/2026 matching "alpha" (with title match so they score higher).
	for i := 1; i <= 65; i++ {
		p := filepath.Join(otherDir, fmt.Sprintf("Alpha %02d.md", i))
		if err := os.WriteFile(p, []byte(fmt.Sprintf("# Alpha %02d\n\nalpha content outside scope.\n", i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 30 subfolders outside Work/2026 matching "Sub".
	for i := 1; i <= 30; i++ {
		sub := filepath.Join(otherDir, fmt.Sprintf("Sub%02d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(sub, "Note.md"), []byte("# Note\n\nBody.\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 1 note inside Work/2026 matching "alpha" only in body (lower score than 65 title matches!).
	targetNote := filepath.Join(workDir, "Target.md")
	if err := os.WriteFile(targetNote, []byte("# Target\n\nHidden alpha inside Work 2026.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workSubDir, "Leaf.md"), []byte("# Leaf\n\nNested folder note.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := app.MountVault(vaultRoot); err != nil {
		t.Fatal(err)
	}

	res := app.Search("$in:Work/2026 alpha")
	if len(res.Sheets) != 1 || res.Sheets[0].Title != "Target" {
		t.Fatalf("expected $in:Work/2026 alpha to find Target despite 65 outside hits, got %#v", res.Sheets)
	}

	fRes := app.Search("$in:Work/2026 Sub")
	foundSubTarget := false
	for _, fg := range fRes.Groups {
		if fg.Group.RelPath == "Work/2026/SubTarget" {
			foundSubTarget = true
			break
		}
	}
	if !foundSubTarget {
		t.Fatalf("expected $in:Work/2026 Sub to find Work/2026/SubTarget despite 30 outside folders, got %#v", fRes.Groups)
	}
}

func TestTwoVaultsSameRelativeSubfolderDisambiguated(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	base := t.TempDir()
	rootA := filepath.Join(base, "VaultA")
	rootB := filepath.Join(base, "VaultB")
	if err := os.MkdirAll(filepath.Join(rootA, "Work", "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(rootB, "Work", "2026"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootA, "Work", "2026", "NoteA.md"), []byte("# NoteA\n\nsharedterm from A.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootB, "Work", "2026", "NoteB.md"), []byte("# NoteB\n\nsharedterm from B.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	vA, err := app.MountVault(rootA)
	if err != nil {
		t.Fatal(err)
	}
	vB, err := app.MountVault(rootB)
	if err != nil {
		t.Fatal(err)
	}

	gB, ok := app.Group(vaultFolderID(vB.Root, "Work/2026"))
	if !ok {
		t.Fatal("missing VaultB Work/2026 group")
	}
	if got := gB.ScopeValue(); got != "VaultB/Work/2026" {
		t.Fatalf("VaultB/Work/2026 ScopeValue() = %q, want %q", got, "VaultB/Work/2026")
	}

	// Selecting VaultB/Work/2026 via Shell Field query must open VaultB's folder, never VaultA's.
	app.Shell.ShowField()
	app.Shell.SetFieldQuery("$in:" + gB.ScopeValue())
	if got, want := app.Shell.CurrentGroup(), vaultFolderID(vB.Root, "Work/2026"); got != want {
		t.Fatalf("Shell.CurrentGroup() = %q, want %q (VaultA would be %q)", got, want, vaultFolderID(vA.Root, "Work/2026"))
	}
	sheets := app.Sheets(shell.Place{Kind: shell.PlaceGroup, Group: app.Shell.CurrentGroup()})
	if len(sheets) != 1 || sheets[0].Title != "NoteB" {
		t.Fatalf("expected only NoteB in VaultB/Work/2026, got %#v", sheets)
	}

	// Scoped search in VaultB/Work/2026 must only return NoteB.
	scoped := app.Search("$in:VaultB/Work/2026 sharedterm")
	if len(scoped.Sheets) != 1 || scoped.Sheets[0].Title != "NoteB" {
		t.Fatalf("expected $in:VaultB/Work/2026 search to return only NoteB, got %#v", scoped.Sheets)
	}
}

func TestDiskSheetRenameWiredIntoShellUIAndLiveTextkernelStats(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultRoot := filepath.Join(t.TempDir(), "RenameVault")
	workDir := filepath.Join(vaultRoot, "Work")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(workDir, "DraftNote.md")
	if err := os.WriteFile(notePath, []byte("# DraftNote\n\n你好 world.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultRoot); err != nil {
		t.Fatal(err)
	}

	// 1. Opening a live disk sheet warms Zig textkernel stats (cached by snapshot root).
	sess, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	if sess.textStatsRoot == nil || sess.textStats.CJKCount != 2 {
		t.Fatalf("expected live disk sheet textkernel CJKCount=2, got root=%v stats=%#v", sess.textStatsRoot, sess.textStats)
	}

	// 2. Drive the real Shell Field inline rename UI for the disk sheet.
	app.Shell.ShowField()
	app.Shell.SetFieldQuery("$in:RenameVault/Work")
	for range 12 {
		tester.Advance(50 * time.Millisecond)
		tester.Frame()
	}
	// Move keyboard focus from search pill to the first row (DraftNote).
	tester.Key(0, ui.KeyDown)
	for range 4 {
		tester.Advance(50 * time.Millisecond)
		tester.Frame()
	}
	if !app.Shell.Verb(shell.VerbRename).Enabled {
		t.Fatal("expected shell VerbRename to be enabled when a disk sheet is selected")
	}
	app.Shell.DoVerb(shell.VerbRename)
	tester.Frame()
	tester.Frame()
	if !app.Shell.Typing() {
		t.Fatal("expected shell Typing()=true while inline sheet rename input is active")
	}
	tester.Type("Renamed Via UI")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()

	wantPath := filepath.Join(workDir, "Renamed Via UI.md")
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected renamed file at %q via shell UI, err=%v", wantPath, err)
	}
	if filepath.Base(sess.diskPath) != "Renamed Via UI.md" {
		t.Fatalf("expected open disk session path updated to Renamed Via UI.md, got %q", sess.diskPath)
	}
}

func TestSelfSaveAtomicRenameDoesNotFalseConflict(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close() }()
	if err := app.InitVault(t.TempDir()); err != nil {
		t.Fatal(err)
	}

	vaultRoot := filepath.Join(t.TempDir(), "ConflictFreeVault")
	if err := os.MkdirAll(vaultRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	noteA := filepath.Join(vaultRoot, "A.md")
	noteB := filepath.Join(vaultRoot, "B.md")
	if err := os.WriteFile(noteA, []byte("# A\n\nInitial A.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("# B\n\nInitial B.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := app.MountVault(vaultRoot); err != nil {
		t.Fatal(err)
	}

	sessB, err := app.OpenDiskFile(noteB, false)
	if err != nil {
		t.Fatal(err)
	}
	sessA, err := app.OpenDiskFile(noteA, true)
	if err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(app.View, 1200, 800)
	tester.Frame()
	if !sessA.hasDiskHash || !sessB.hasDiskHash {
		t.Fatalf("expected both open disk sessions to have loaded diskHash (A=%v B=%v)", sessA.hasDiskHash, sessB.hasDiskHash)
	}

	// 1. Simulate dirty edit on A + macOS FSEvents DeltaRemove emitted during
	// atomic rename while A.md still exists on disk with matching hash.
	sessA.sourceRaw = "# A\n\nEdited A locally.\n"
	sessA.sourceDirty = true
	sessA.sourcePendingFlush = true
	sessA.diskDirty = true
	app.handleVaultDeltas([]vault.WatchDelta{{
		VaultRoot: vaultRoot,
		Path:      noteA,
		Op:        vault.DeltaRemove,
	}})
	if sessA.diskMissing || sessA.diskConflict {
		t.Fatalf("macOS atomic-rename DeltaRemove while file exists must NOT trigger missing/conflict (missing=%v conflict=%v)", sessA.diskMissing, sessA.diskConflict)
	}

	// 2. Even if a stale diskConflict flag was set while on-disk hash still
	// matches session.diskHash, saveDiskSession must auto-heal and save cleanly.
	sessA.diskConflict = true
	if err := app.saveDiskSession(sessA); err != nil {
		t.Fatalf("expected stale diskConflict with matching hash to auto-heal, got %v", err)
	}
	if sessA.diskConflict {
		t.Fatal("expected diskConflict cleared after auto-healed save")
	}

	// 3. Background tab B gets a REAL external modification conflict, while active
	// tab A has a clean local edit. Pressing explicit ⌘S (SaveActiveDiskSheet) on
	// tab A must save tab A cleanly without failing due to background tab B.
	sessB.sourceRaw = "# B\n\nLocal edit on B.\n"
	sessB.sourceDirty = true
	sessB.sourcePendingFlush = true
	sessB.diskDirty = true
	if err := os.WriteFile(noteB, []byte("# B\n\nExternal edit on B.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if status, err := app.CheckDiskSession(sessB); err != nil || status != vault.ExternalConflict {
		t.Fatalf("expected real ExternalConflict on B, got status=%v err=%v", status, err)
	}
	if !sessB.diskConflict {
		t.Fatal("expected sessB.diskConflict=true on real external edit")
	}

	// Edit active tab A and run SaveActiveDiskSheet (⌘S).
	sessA.sourceRaw = "# A\n\nSecond clean save on A.\n"
	sessA.sourceDirty = true
	sessA.sourcePendingFlush = true
	sessA.diskDirty = true
	if err := app.SaveActiveDiskSheet(); err != nil {
		t.Fatalf("SaveActiveDiskSheet on active clean tab A must not fail because background tab B has conflict, got: %v", err)
	}
	gotA, err := os.ReadFile(noteA)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotA) != "# A\n\nSecond clean save on A.\n" {
		t.Fatalf("unexpected A.md content on disk: %q", string(gotA))
	}
	// Resolve B cleanly so deferred app.Close() succeeds.
	if err := app.ReloadDiskSession(sessB); err != nil {
		t.Fatal(err)
	}
}
