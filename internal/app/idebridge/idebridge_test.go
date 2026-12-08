package idebridge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestExtForLanguage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		lang string
		want string
	}{
		{"go", ".go"},
		{"Go", ".go"},
		{"go title=\"main.go\"", ".go"},
		{"zig", ".zig"},
		{"rust", ".rs"},
		{"rs", ".rs"},
		{"python", ".py"},
		{"py", ".py"},
		{"typescript", ".ts"},
		{"ts", ".ts"},
		{"tsx", ".tsx"},
		{"javascript", ".js"},
		{"js", ".js"},
		{"jsx", ".jsx"},
		{"c", ".c"},
		{"cpp", ".cpp"},
		{"c++", ".cpp"},
		{"cc", ".cpp"},
		{"objc", ".m"},
		{"swift", ".swift"},
		{"java", ".java"},
		{"kotlin", ".kt"},
		{"kt", ".kt"},
		{"bash", ".sh"},
		{"sh", ".sh"},
		{"zsh", ".sh"},
		{"shell", ".sh"},
		{"sql", ".sql"},
		{"json", ".json"},
		{"yaml", ".yaml"},
		{"yml", ".yaml"},
		{"toml", ".toml"},
		{"html", ".html"},
		{"css", ".css"},
		{"scss", ".scss"},
		{"markdown", ".md"},
		{"md", ".md"},
		{"latex", ".tex"},
		{"tex", ".tex"},
		{"lua", ".lua"},
		{"ruby", ".rb"},
		{"rb", ".rb"},
		{"php", ".php"},
		{"xml", ".xml"},
		{"dockerfile", ".dockerfile"},
		{"unknownlang", ".txt"},
		{"", ".txt"},
	}
	for _, tc := range tests {
		if got := ExtForLanguage(tc.lang); got != tc.want {
			t.Errorf("ExtForLanguage(%q) = %q, want %q", tc.lang, got, tc.want)
		}
	}
}

func TestSplitAndFormatCommand(t *testing.T) {
	t.Parallel()

	tpl := `"/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code" --wait --goto "{file}:{line}" --ext={ext}`
	bin, args, err := FormatCommand(tpl, "", CommandVars{
		File: "/tmp/my note-12345678.go",
		Line: 42,
		Ext:  ".go",
	})
	if err != nil {
		t.Fatalf("FormatCommand failed: %v", err)
	}
	wantBin := "/Applications/Visual Studio Code.app/Contents/Resources/app/bin/code"
	wantArgs := []string{"--wait", "--goto", "/tmp/my note-12345678.go:42", "--ext=go"}
	if bin != wantBin {
		t.Fatalf("bin = %q, want %q", bin, wantBin)
	}
	if !slices.Equal(args, wantArgs) {
		t.Fatalf("args = %#v, want %#v", args, wantArgs)
	}

	// Single quotes & backslash escapes.
	toks, err := SplitCommand(`'/path/with spaces/bin' --arg\ 1 {file}`)
	if err != nil {
		t.Fatalf("SplitCommand failed: %v", err)
	}
	if !slices.Equal(toks, []string{"/path/with spaces/bin", "--arg 1", "{file}"}) {
		t.Fatalf("toks = %#v", toks)
	}

	// Unclosed quote fails cleanly.
	if _, err := SplitCommand(`"unclosed {file}`); !errors.Is(err, ErrInvalidTemplate) {
		t.Fatalf("unclosed quote err = %v, want ErrInvalidTemplate", err)
	}

	// Custom template missing {file} is rejected.
	if _, _, err := FormatCommand("code --wait", "", CommandVars{File: "/tmp/a.go"}); !errors.Is(err, ErrMissingFilePlaceholder) {
		t.Fatalf("missing {file} err = %v, want ErrMissingFilePlaceholder", err)
	}

	// DetectCommand with custom executable path containing spaces.
	dir := filepath.Join(t.TempDir(), "My IDE Dir")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	mockBin := filepath.Join(dir, "mock-ide")
	if err := os.WriteFile(mockBin, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	resolved, gotTpl, name, found := DetectCommand(PresetCustom, fmt.Sprintf(`"%s" --wait {file}`, mockBin))
	if !found || resolved != mockBin || name != "Custom" || !strings.Contains(gotTpl, "{file}") {
		t.Fatalf("DetectCommand(custom) = (%q, %q, %q, %v)", resolved, gotTpl, name, found)
	}
	if _, _, _, found := DetectCommand(PresetCustom, fmt.Sprintf(`"%s" --wait`, mockBin)); found {
		t.Fatal("DetectCommand accepted custom template missing {file}")
	}
}

func TestLiveSessionRoundTrip(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	cacheDir := filepath.Join(dir, "ide-cache")
	gateFile := filepath.Join(dir, "gate")
	scriptPath := filepath.Join(dir, "mock-ide.sh")

	// Mock --wait IDE script:
	// 1. Writes edit #1 with CRLF + trailing newline.
	// 2. Waits until test creates gateFile (proving edit #1 synced live while IDE stayed open).
	// 3. Writes edit #2 (with an intentional extra trailing newline) and exits immediately.
	script := fmt.Sprintf(`#!/bin/sh
set -eu
FILE="$1"
# Edit 1 (with CRLF)
printf 'package main\r\nfunc a() {}\r\n' > "$FILE.tmp"
mv "$FILE.tmp" "$FILE"

# Wait for test to acknowledge edit 1
while [ ! -f %q ]; do
  sleep 0.02
done

# Edit 2 (extra blank line preserved after stripping exactly one trailing LF)
printf 'package main\nfunc b() {}\n\n' > "$FILE.tmp"
mv "$FILE.tmp" "$FILE"
`, gateFile)
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu                sync.Mutex
		syncs             []string
		closedCode        string
		closedFocus       bool
		closedErr         error
		tempPath          string
		tempExistInClose  bool
	)
	edit1Synced := make(chan struct{}, 1)
	closedCh := make(chan struct{})

	mgr := NewManager(Config{
		CacheDir:      cacheDir,
		PollInterval:  25 * time.Millisecond,
		DebounceDelay: 35 * time.Millisecond,
		Callbacks: Callbacks{
			OnSync: func(id SessionID, key BlockKey, newCode string) {
				mu.Lock()
				syncs = append(syncs, newCode)
				n := len(syncs)
				mu.Unlock()
				if n == 1 {
					select {
					case edit1Synced <- struct{}{}:
					default:
					}
				}
			},
			OnClose: func(id SessionID, key BlockKey, finalCode string, returnFocus bool, err error) {
				mu.Lock()
				p := tempPath
				closedCode = finalCode
				closedFocus = returnFocus
				closedErr = err
				if p != "" {
					_, statErr := os.Stat(p)
					tempExistInClose = statErr == nil
				}
				mu.Unlock()
				close(closedCh)
			},
		},
	})
	defer mgr.CloseAll()

	info, err := mgr.Open(OpenRequest{
		SheetKey:    "notes/hello.md",
		UnitID:      "block-1",
		NoteTitle:   "Hello World!",
		BlockIndex:  0,
		Language:    "go",
		Code:        "package main\nfunc init() {}",
		Line:        2,
		Preset:      PresetCustom,
		CustomCmd:   fmt.Sprintf(`"%s" {file} {line} {ext}`, scriptPath),
		ReturnFocus: true,
	})
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	mu.Lock()
	tempPath = info.TempPath
	mu.Unlock()
	if !strings.HasSuffix(info.TempPath, ".go") || !strings.HasPrefix(filepath.Base(info.TempPath), "hello-world-") {
		t.Fatalf("unexpected temp path: %q", info.TempPath)
	}

	// Duplicate Open for same block must return existing session without spawning a second IDE.
	dup, err := mgr.Open(OpenRequest{
		SheetKey:  "notes/hello.md",
		UnitID:    "block-1",
		NoteTitle: "Hello World!",
		Language:  "go",
		Code:      "should not overwrite",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
	})
	if err != nil {
		t.Fatalf("duplicate Open failed: %v", err)
	}
	if dup.ID != info.ID {
		t.Fatalf("duplicate Open created new session %q, want %q", dup.ID, info.ID)
	}

	// Wait for live edit #1 sync.
	select {
	case <-edit1Synced:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for edit #1 OnSync")
	}

	mu.Lock()
	got1 := syncs[0]
	mu.Unlock()
	want1 := "package main\nfunc a() {}"
	if got1 != want1 {
		t.Fatalf("edit #1 sync = %q, want %q", got1, want1)
	}

	// Let mock IDE write edit #2 and exit.
	if err := os.WriteFile(gateFile, []byte("go"), 0o644); err != nil {
		t.Fatal(err)
	}

	select {
	case <-closedCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnClose")
	}
	// Wait for post-OnClose temp file cleanup goroutine to finish.
	mgr.CloseAll()

	want2 := "package main\nfunc b() {}\n"
	mu.Lock()
	defer mu.Unlock()
	if !tempExistInClose {
		t.Fatal("temp file was deleted BEFORE OnClose ran")
	}
	if closedErr != nil {
		t.Fatalf("OnClose err = %v", closedErr)
	}
	if !closedFocus {
		t.Fatal("expected returnFocus=true on natural IDE exit")
	}
	if closedCode != want2 {
		t.Fatalf("OnClose finalCode = %q, want %q", closedCode, want2)
	}
	if len(syncs) < 2 || syncs[len(syncs)-1] != want2 {
		t.Fatalf("syncs = %#v, want final sync %q", syncs, want2)
	}
	if _, err := os.Stat(info.TempPath); !os.IsNotExist(err) {
		t.Fatalf("temp file %q was not cleaned up (err=%v)", info.TempPath, err)
	}
	if _, ok := mgr.Session(info.ID); ok {
		t.Fatal("session still registered after close")
	}
}

func TestPullNowKeepTempAndConflict(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "waiter.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu     sync.Mutex
		synced []string
		states []SessionState
	)
	mgr := NewManager(Config{
		CacheDir:      filepath.Join(dir, "cache"),
		PollInterval:  5 * time.Second, // long poll so PullNow must do the work
		DebounceDelay: 5 * time.Second,
		Callbacks: Callbacks{
			OnSync: func(id SessionID, key BlockKey, newCode string) {
				mu.Lock()
				synced = append(synced, newCode)
				mu.Unlock()
			},
			OnStateChange: func(info SessionInfo) {
				mu.Lock()
				states = append(states, info.State)
				mu.Unlock()
			},
		},
	})
	defer mgr.CloseAll()

	info, err := mgr.Open(OpenRequest{
		SheetKey:  "sheet-a",
		UnitID:    "u1",
		NoteTitle: "Draft",
		Language:  "python",
		Code:      "x = 1",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Modify file externally and PullNow immediately.
	if err := os.WriteFile(info.TempPath, []byte("x = 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, changed, err := mgr.PullNow(info.ID)
	if err != nil || !changed || code != "x = 2" {
		t.Fatalf("PullNow = (%q, %v, %v), want (\"x = 2\", true, nil)", code, changed, err)
	}

	// MarkConflict and KeepTempFile.
	if !mgr.MarkConflict(info.ID) {
		t.Fatal("MarkConflict returned false")
	}
	if !mgr.KeepTempFile(info.ID) {
		t.Fatal("KeepTempFile returned false")
	}
	snap, ok := mgr.SessionForBlock(BlockKey{SheetKey: "sheet-a", UnitID: "u1"})
	if !ok || snap.State != StateConflict || !snap.KeepTemp {
		t.Fatalf("SessionForBlock = %+v, %v", snap, ok)
	}

	if err := mgr.EndSession(info.ID); err != nil {
		t.Fatalf("EndSession failed: %v", err)
	}
	// Temp file must be kept because KeepTempFile was called!
	if _, err := os.Stat(info.TempPath); err != nil {
		t.Fatalf("expected temp file to be kept, stat err=%v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Contains(synced, "x = 2") {
		t.Fatalf("OnSync did not receive pulled edit: %#v", synced)
	}
	if !slices.Contains(states, StateConflict) || !slices.Contains(states, StateClosed) {
		t.Fatalf("unexpected state transitions: %#v", states)
	}
}

func TestEndSessionAndCloseAllRaceSafe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "sleep-ide.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu          sync.Mutex
		closedIDs   []SessionID
		returnFlags []bool
	)
	mgr := NewManager(Config{
		CacheDir:      filepath.Join(dir, "cache"),
		PollInterval:  20 * time.Millisecond,
		DebounceDelay: 20 * time.Millisecond,
		Callbacks: Callbacks{
			OnClose: func(id SessionID, key BlockKey, finalCode string, returnFocus bool, err error) {
				mu.Lock()
				closedIDs = append(closedIDs, id)
				returnFlags = append(returnFlags, returnFocus)
				mu.Unlock()
			},
		},
	})

	s1, err := mgr.Open(OpenRequest{
		SheetKey:    "note-1",
		UnitID:      "u1",
		Language:    "rust",
		Code:        "fn main() {}",
		Preset:      PresetCustom,
		CustomCmd:   fmt.Sprintf(`"%s" {file}`, scriptPath),
		ReturnFocus: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	s2, err := mgr.Open(OpenRequest{
		SheetKey:    "note-2",
		UnitID:      "u2",
		Language:    "ts",
		Code:        "export const x = 1;",
		Preset:      PresetCustom,
		CustomCmd:   fmt.Sprintf(`"%s" {file}`, scriptPath),
		ReturnFocus: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if got := len(mgr.ActiveSessions()); got != 2 {
		t.Fatalf("ActiveSessions = %d, want 2", got)
	}

	// End s1 explicitly.
	if err := mgr.EndSession(s1.ID); err != nil {
		t.Fatalf("EndSession(s1): %v", err)
	}
	if _, err := os.Stat(s1.TempPath); !os.IsNotExist(err) {
		t.Fatalf("s1 temp file still exists: %v", err)
	}
	if err := mgr.EndSession(s1.ID); !errors.Is(err, ErrSessionNotFound) {
		t.Fatalf("second EndSession(s1) = %v, want ErrSessionNotFound", err)
	}

	// CloseAll closes s2 and marks manager closed.
	mgr.CloseAll()
	mgr.CloseAll() // idempotent

	if _, err := os.Stat(s2.TempPath); !os.IsNotExist(err) {
		t.Fatalf("s2 temp file still exists: %v", err)
	}
	if got := len(mgr.ActiveSessions()); got != 0 {
		t.Fatalf("ActiveSessions after CloseAll = %d, want 0", got)
	}

	// Opening after CloseAll fails with ErrManagerClosed.
	if _, err := mgr.Open(OpenRequest{
		SheetKey:  "note-3",
		UnitID:    "u3",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
	}); !errors.Is(err, ErrManagerClosed) {
		t.Fatalf("Open after CloseAll = %v, want ErrManagerClosed", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(closedIDs) != 2 {
		t.Fatalf("closedIDs = %#v, want 2", closedIDs)
	}
	for _, rf := range returnFlags {
		if rf {
			t.Fatalf("expected returnFocus=false on manual EndSession/CloseAll: %#v", returnFlags)
		}
	}
}

func TestDeferCleanupAndKeepTempInOnClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "edit-and-exit.sh")
	script := "#!/bin/sh\nprintf 'edited = 42\\n' > \"$1\"\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	// 1. Synchronous caller calling KeepTempFile inside OnClose preserves the temp file.
	var syncMgr *Manager
	syncClosed := make(chan SessionID, 1)
	syncMgr = NewManager(Config{
		CacheDir:      filepath.Join(dir, "cache-sync"),
		PollInterval:  15 * time.Millisecond,
		DebounceDelay: 15 * time.Millisecond,
		Callbacks: Callbacks{
			OnClose: func(id SessionID, key BlockKey, finalCode string, returnFocus bool, err error) {
				if !syncMgr.KeepTempFile(id) {
					t.Errorf("KeepTempFile(%q) inside OnClose returned false", id)
				}
				syncClosed <- id
			},
		},
	})
	infoSync, err := syncMgr.Open(OpenRequest{
		SheetKey:  "sync-note",
		UnitID:    "u1",
		Language:  "python",
		Code:      "edited = 0",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-syncClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for sync OnClose")
	}
	syncMgr.CloseAll()
	if _, err := os.Stat(infoSync.TempPath); err != nil {
		t.Fatalf("expected temp file preserved when KeepTempFile called in OnClose, stat err=%v", err)
	}

	// 2. DeferCleanup: true keeps temp file on disk until caller confirms via FinalizeSession or RemoveTempFile.
	deferClosed := make(chan SessionID, 3)
	deferMgr := NewManager(Config{
		CacheDir:      filepath.Join(dir, "cache-defer"),
		PollInterval:  15 * time.Millisecond,
		DebounceDelay: 15 * time.Millisecond,
		DeferCleanup:  true,
		Callbacks: Callbacks{
			OnClose: func(id SessionID, key BlockKey, finalCode string, returnFocus bool, err error) {
				deferClosed <- id
			},
		},
	})

	openOne := func(unit string) SessionInfo {
		t.Helper()
		info, err := deferMgr.Open(OpenRequest{
			SheetKey:  "defer-note",
			UnitID:    unit,
			Language:  "python",
			Code:      "edited = 0",
			Preset:    PresetCustom,
			CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
		})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-deferClosed:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for OnClose (%s)", unit)
		}
		return info
	}

	// Session A: FinalizeSession(id, false) preserves temp file (e.g. tab closed before UI apply).
	sA := openOne("uA")
	if _, err := os.Stat(sA.TempPath); err != nil {
		t.Fatalf("DeferCleanup deleted sA temp file prematurely: %v", err)
	}
	if err := deferMgr.FinalizeSession(sA.ID, false); err != nil {
		t.Fatalf("FinalizeSession(sA, false): %v", err)
	}
	if _, err := os.Stat(sA.TempPath); err != nil {
		t.Fatalf("FinalizeSession(sA, false) deleted temp file: %v", err)
	}

	// Session B: FinalizeSession(id, true) removes temp file after UI confirms persistence.
	sB := openOne("uB")
	if _, err := os.Stat(sB.TempPath); err != nil {
		t.Fatalf("DeferCleanup deleted sB temp file prematurely: %v", err)
	}
	if err := deferMgr.FinalizeSession(sB.ID, true); err != nil {
		t.Fatalf("FinalizeSession(sB, true): %v", err)
	}
	if _, err := os.Stat(sB.TempPath); !os.IsNotExist(err) {
		t.Fatalf("FinalizeSession(sB, true) did not remove temp file: %v", err)
	}

	// Session C: KeepTempFile wins even if FinalizeSession(id, true) is later called; RemoveTempFile cleans up explicitly.
	sC := openOne("uC")
	if !deferMgr.KeepTempFile(sC.ID) {
		t.Fatal("KeepTempFile on deferred pending session returned false")
	}
	if err := deferMgr.FinalizeSession(sC.ID, true); err != nil {
		t.Fatalf("FinalizeSession(sC, true): %v", err)
	}
	if _, err := os.Stat(sC.TempPath); err != nil {
		t.Fatalf("KeepTempFile was overridden by FinalizeSession(sC, true): %v", err)
	}
	if err := deferMgr.RemoveTempFile(sC.TempPath); err != nil {
		t.Fatalf("RemoveTempFile(sC): %v", err)
	}
	if _, err := os.Stat(sC.TempPath); !os.IsNotExist(err) {
		t.Fatalf("RemoveTempFile did not remove sC temp file: %v", err)
	}
	// RemoveTempFile refuses paths outside the manager's cache dir.
	outside := filepath.Join(dir, "outside.txt")
	if err := os.WriteFile(outside, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := deferMgr.RemoveTempFile(outside); err == nil {
		t.Fatal("RemoveTempFile allowed removing file outside cache dir")
	}
	deferMgr.CloseAll()
}

func TestUniqueTempFilesAcrossManagers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	sharedCache := filepath.Join(dir, "shared-ide-cache")
	scriptPath := filepath.Join(dir, "sleep-ide.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr1 := NewManager(Config{CacheDir: sharedCache, PollInterval: time.Second, DebounceDelay: time.Second})
	mgr2 := NewManager(Config{CacheDir: sharedCache, PollInterval: time.Second, DebounceDelay: time.Second})
	defer mgr1.CloseAll()
	defer mgr2.CloseAll()

	req := OpenRequest{
		SheetKey:   "notes/shared.md",
		UnitID:     "block-1",
		NoteTitle:  "Shared Title",
		BlockIndex: 0,
		Language:   "go",
		Code:       "package a",
		Preset:     PresetCustom,
		CustomCmd:  fmt.Sprintf(`"%s" {file}`, scriptPath),
	}
	s1, err := mgr1.Open(req)
	if err != nil {
		t.Fatal(err)
	}
	req2 := req
	req2.Code = "package b"
	s2, err := mgr2.Open(req2)
	if err != nil {
		t.Fatal(err)
	}
	if s1.TempPath == s2.TempPath {
		t.Fatalf("independent managers collided on temp path %q", s1.TempPath)
	}
	raw1, err := os.ReadFile(s1.TempPath)
	if err != nil || string(raw1) != "package a\n" {
		t.Fatalf("mgr1 temp file = (%q, %v), want \"package a\\n\"", string(raw1), err)
	}
	raw2, err := os.ReadFile(s2.TempPath)
	if err != nil || string(raw2) != "package b\n" {
		t.Fatalf("mgr2 temp file = (%q, %v), want \"package b\\n\"", string(raw2), err)
	}
	// Closing mgr1 must NOT delete mgr2's temp file.
	mgr1.CloseAll()
	if _, err := os.Stat(s1.TempPath); !os.IsNotExist(err) {
		t.Fatalf("mgr1 temp file not cleaned up: %v", err)
	}
	if _, err := os.Stat(s2.TempPath); err != nil {
		t.Fatalf("closing mgr1 affected mgr2 temp file: %v", err)
	}
}

func TestResolveMacAppTargetAndBringAppForward(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlinks test")
	}

	dir := t.TempDir()
	appBundle := filepath.Join(dir, "Sublime Text.app")
	binDir := filepath.Join(appBundle, "Contents", "SharedSupport", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realBin := filepath.Join(binDir, "subl")
	if err := os.WriteFile(realBin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(dir, "local", "bin")
	if err := os.MkdirAll(linkDir, 0o755); err != nil {
		t.Fatal(err)
	}
	symlinkBin := filepath.Join(linkDir, "subl")
	if err := os.Symlink(realBin, symlinkBin); err != nil {
		t.Fatal(err)
	}

	wantBundle, err := filepath.EvalSymlinks(appBundle)
	if err != nil {
		wantBundle = appBundle
	}
	if got := ResolveMacAppTarget(symlinkBin); got != wantBundle {
		t.Fatalf("ResolveMacAppTarget(%q) = %q, want %q", symlinkBin, got, wantBundle)
	}
	// Direct synthetic path without existing filesystem entry still extracts .app bundle.
	if got := ResolveMacAppTarget("/Applications/Sublime Text.app/Contents/SharedSupport/bin/subl"); got != "/Applications/Sublime Text.app" {
		t.Fatalf("ResolveMacAppTarget(synthetic) = %q", got)
	}
	// Pure CLI binary outside any .app bundle returns "".
	plainBin := filepath.Join(linkDir, "nvim")
	if err := os.WriteFile(plainBin, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := ResolveMacAppTarget(plainBin); got != "" {
		t.Fatalf("ResolveMacAppTarget(plain) = %q, want empty", got)
	}

	// BringAppForward returns ErrNoAppTarget when target is empty.
	if err := BringAppForward(""); !errors.Is(err, ErrNoAppTarget) {
		t.Fatalf("BringAppForward(\"\") = %v, want ErrNoAppTarget", err)
	}

	// Custom preset session resolves SessionInfo.MacAppName from symlinked .app bundle.
	mgr := NewManager(Config{CacheDir: filepath.Join(dir, "cache")})
	defer mgr.CloseAll()

	info, err := mgr.Open(OpenRequest{
		SheetKey:  "note",
		UnitID:    "u-app",
		Language:  "go",
		Code:      "package main",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, symlinkBin),
	})
	if err != nil {
		t.Fatal(err)
	}
	if info.MacAppName != wantBundle {
		t.Fatalf("custom .app SessionInfo.MacAppName = %q, want %q", info.MacAppName, wantBundle)
	}

	plainInfo, err := mgr.Open(OpenRequest{
		SheetKey:  "note",
		UnitID:    "u-cli",
		Language:  "go",
		Code:      "package main",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, plainBin),
	})
	if err != nil {
		t.Fatal(err)
	}
	if plainInfo.MacAppName != "" {
		t.Fatalf("plain CLI SessionInfo.MacAppName = %q, want empty", plainInfo.MacAppName)
	}
	if err := mgr.BringIDEForward(plainInfo.ID); !errors.Is(err, ErrNoAppTarget) {
		t.Fatalf("BringIDEForward(plain CLI) = %v, want ErrNoAppTarget", err)
	}
}

func TestUnchangedCRLFSaveReturnsToSynced(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script mock requires POSIX shell")
	}

	dir := t.TempDir()
	scriptPath := filepath.Join(dir, "sleep-ide.sh")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nsleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	var (
		mu        sync.Mutex
		states    []SessionState
		syncCount int
	)
	stateCh := make(chan SessionState, 32)
	mgr := NewManager(Config{
		CacheDir:      filepath.Join(dir, "cache"),
		PollInterval:  15 * time.Millisecond,
		DebounceDelay: 35 * time.Millisecond,
		Callbacks: Callbacks{
			OnSync: func(id SessionID, key BlockKey, newCode string) {
				mu.Lock()
				syncCount++
				mu.Unlock()
			},
			OnStateChange: func(info SessionInfo) {
				mu.Lock()
				states = append(states, info.State)
				mu.Unlock()
				select {
				case stateCh <- info.State:
				default:
				}
			},
		},
	})
	defer mgr.CloseAll()

	waitState := func(want SessionState) {
		t.Helper()
		deadline := time.After(3 * time.Second)
		for {
			select {
			case st := <-stateCh:
				if st == want {
					return
				}
			case <-deadline:
				mu.Lock()
				got := append([]SessionState(nil), states...)
				mu.Unlock()
				t.Fatalf("timed out waiting for state %v; observed=%v", want, got)
			}
		}
	}

	info, err := mgr.Open(OpenRequest{
		SheetKey:  "crlf-note",
		UnitID:    "u1",
		Language:  "go",
		Code:      "line1\nline2",
		Preset:    PresetCustom,
		CustomCmd: fmt.Sprintf(`"%s" {file}`, scriptPath),
	})
	if err != nil {
		t.Fatal(err)
	}
	waitState(StateSynced)

	// Rewrite identical normalized content using CRLF line endings.
	if err := os.WriteFile(info.TempPath, []byte("line1\r\nline2\r\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitState(StateSyncing)
	waitState(StateSynced)

	snap, ok := mgr.Session(info.ID)
	if !ok || snap.State != StateSynced {
		t.Fatalf("session state after CRLF-identical save = %+v (ok=%v), want StateSynced", snap, ok)
	}
	mu.Lock()
	gotSyncs := syncCount
	mu.Unlock()
	if gotSyncs != 0 {
		t.Fatalf("OnSync fired %d times for CRLF-identical content, want 0", gotSyncs)
	}
}
