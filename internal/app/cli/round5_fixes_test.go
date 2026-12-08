package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/cli"
	"github.com/caelyreth/incipit/internal/app/vault"
)

func TestConcurrentIfHashWriteSerializedByPerNoteLock(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// Read initial hash of alpha.md.
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "alpha.md"}, "")
	if code != cli.ExitOK {
		t.Fatalf("note read failed: %d", code)
	}
	origHash := env.Data["hash"].(string)

	// Race 12 concurrent writers all claiming the exact same --if-hash prefix.
	// Per-note flock + in-process lock MUST serialize check+commit so EXACTLY ONE
	// writer succeeds and ALL other 11 receive ExitConflict (4).
	const workers = 12
	var (
		wg        sync.WaitGroup
		succeeded atomic.Int32
		conflicts atomic.Int32
		others    atomic.Int32
		winner    atomic.Int32
	)
	start := make(chan struct{})
	for i := range workers {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			c, _, _ := runCLIJSON(t, []string{
				"--data-dir", dataDir,
				"note", "write", "alpha.md",
				"--if-hash", origHash[:16],
				"--content", fmt.Sprintf("winner-%d\n", id),
			}, "")
			switch c {
			case cli.ExitOK:
				succeeded.Add(1)
				winner.Store(int32(id))
			case cli.ExitConflict:
				conflicts.Add(1)
			default:
				others.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if succeeded.Load() != 1 || conflicts.Load() != workers-1 || others.Load() != 0 {
		t.Fatalf("concurrent --if-hash results: ok=%d conflict=%d other=%d, want 1 / %d / 0",
			succeeded.Load(), conflicts.Load(), others.Load(), workers-1)
	}
	gotDisk, err := os.ReadFile(filepath.Join(vaultRoot, "alpha.md"))
	if err != nil {
		t.Fatal(err)
	}
	wantContent := fmt.Sprintf("winner-%d\n", winner.Load())
	if string(gotDisk) != wantContent {
		t.Fatalf("disk content = %q, want %q", string(gotDisk), wantContent)
	}

	// Verify <dataDir>/locks exists with 0700 permissions on Unix.
	if runtime.GOOS != "windows" {
		info, err := os.Lstat(filepath.Join(dataDir, "locks"))
		if err != nil {
			t.Fatalf("stat locks dir: %v", err)
		}
		if info.Mode().Perm() != 0o700 {
			t.Fatalf("locks dir perm = %04o, want 0700", info.Mode().Perm())
		}
	}
}

func TestReadOnlyCLICommandsNeverRewriteVaultsJSON(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)
	statePath := filepath.Join(dataDir, "vaults.json")

	beforeBytes, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read initial vaults.json: %v", err)
	}
	// Backdate vaults.json mtime so any rewrite is immediately detectable.
	past := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	if err := os.Chtimes(statePath, past, past); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	beforeInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}

	outHTML := filepath.Join(t.TempDir(), "ro-export.html")
	roCommands := [][]string{
		{"--data-dir", dataDir, "vault", "list"},
		{"--data-dir", dataDir, "vault", "info"},
		{"--data-dir", dataDir, "vault", "stats"},
		{"--data-dir", dataDir, "search", "optimistic concurrency"},
		{"--data-dir", dataDir, "links", "out", "alpha.md"},
		{"--data-dir", dataDir, "links", "back", "alpha.md"},
		{"--data-dir", dataDir, "links", "unresolved"},
		{"--data-dir", dataDir, "links", "graph"},
		{"--data-dir", dataDir, "outline", "alpha.md"},
		{"--data-dir", dataDir, "context", "Rust SIMD", "--depth", "quick"},
		{"--data-dir", dataDir, "export", "alpha.md", "--format", "html", "--out", outHTML},
		{"--data-dir", dataDir, "note", "read", "alpha.md"},
	}

	for _, args := range roCommands {
		code, env, errOut := runCLIJSON(t, args, "")
		if code != cli.ExitOK || !env.OK {
			t.Fatalf("read-only command %v failed: code=%d env=%+v stderr=%q", args, code, env, errOut)
		}
	}

	afterBytes, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatalf("read vaults.json after RO commands: %v", err)
	}
	if !bytes.Equal(beforeBytes, afterBytes) {
		t.Fatalf("read-only CLI commands rewrote vaults.json!\nbefore:\n%s\nafter:\n%s", beforeBytes, afterBytes)
	}
	afterInfo, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !afterInfo.ModTime().Equal(beforeInfo.ModTime()) {
		t.Fatalf("vaults.json mtime changed on read-only CLI run: before=%v after=%v", beforeInfo.ModTime(), afterInfo.ModTime())
	}

	// Also verify ad-hoc --vault against a non-existent --data-dir creates NOTHING in data-dir.
	freshDataDir := filepath.Join(t.TempDir(), "never-created")
	code, env, _ := runCLIJSON(t, []string{"--data-dir", freshDataDir, "--vault", vaultRoot, "note", "read", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("ad-hoc note read failed: code=%d env=%+v", code, env)
	}
	if _, err := os.Stat(freshDataDir); !os.IsNotExist(err) {
		t.Fatalf("read-only CLI command unexpectedly created dataDir %s", freshDataDir)
	}
}

func TestVaultSymlinkContainmentBlocksEscapes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink containment test requires Unix symlinks")
	}
	dataDir, vaultRoot := setupTestVault(t)
	outsideDir := t.TempDir()
	secretFile := filepath.Join(outsideDir, "secret.md")
	const secretContent = "# Top Secret Outside Vault\n"
	if err := os.WriteFile(secretFile, []byte(secretContent), 0o600); err != nil {
		t.Fatal(err)
	}

	// Create escaping symlinks inside the vault.
	escapeNote := filepath.Join(vaultRoot, "escape-note.md")
	escapeDir := filepath.Join(vaultRoot, "escape-dir")
	danglingEscape := filepath.Join(vaultRoot, "dangling-escape.md")
	if err := os.Symlink(secretFile, escapeNote); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideDir, escapeDir); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outsideDir, "new-outside.md"), danglingEscape); err != nil {
		t.Fatal(err)
	}

	blocked := [][]string{
		{"--data-dir", dataDir, "note", "read", "escape-note.md"},
		{"--data-dir", dataDir, "note", "read", escapeNote},
		{"--data-dir", dataDir, "note", "write", "escape-note.md", "--force", "--content", "pwned"},
		{"--data-dir", dataDir, "note", "write", "dangling-escape.md", "--force", "--content", "pwned"},
		{"--data-dir", dataDir, "note", "create", "escape-dir/pwn.md", "--content", "pwned"},
		{"--data-dir", dataDir, "note", "append", "escape-note.md", "--content", "pwned"},
		{"--data-dir", dataDir, "note", "delete", "escape-note.md", "--force", "--permanent"},
		{"--data-dir", dataDir, "note", "move", "alpha.md", "escape-dir/moved.md"},
		{"--data-dir", dataDir, "outline", "escape-note.md"},
		{"--data-dir", dataDir, "export", "escape-note.md", "--format", "html", "--out", filepath.Join(t.TempDir(), "x.html")},
	}
	for _, args := range blocked {
		code, env, _ := runCLIJSON(t, args, "")
		if code == cli.ExitOK || env.OK {
			t.Fatalf("expected symlink escape to be blocked for %v, got code=%d env=%+v", args, code, env)
		}
	}

	// Verify outside secret file was NEVER modified and no new file was created outside!
	gotSecret, err := os.ReadFile(secretFile)
	if err != nil || string(gotSecret) != secretContent {
		t.Fatalf("outside secret file tampered: err=%v content=%q", err, string(gotSecret))
	}
	for _, p := range []string{
		filepath.Join(outsideDir, "new-outside.md"),
		filepath.Join(outsideDir, "pwn.md"),
		filepath.Join(outsideDir, "moved.md"),
	} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("outside file unexpectedly created: %s", p)
		}
	}
}

func TestOverwritePreservesPermissionsAndNewFileHonorsUmask(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission bits test requires Unix")
	}
	dataDir, vaultRoot := setupTestVault(t)

	// 1. Existing 0600 note preserves 0600 across note write, note append, and note create --overwrite!
	secretNote := filepath.Join(vaultRoot, "private.md")
	if err := os.WriteFile(secretNote, []byte("secret v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(secretNote, 0o600); err != nil {
		t.Fatal(err)
	}

	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "private.md"}, "")
	if code != cli.ExitOK {
		t.Fatalf("read private.md: %d", code)
	}
	h1 := env.Data["hash"].(string)

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "write", "private.md", "--if-hash", h1[:12], "--content", "secret v2\n"}, "")
	if code != cli.ExitOK {
		t.Fatalf("write private.md: %d %+v", code, env)
	}
	if info, err := os.Stat(secretNote); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("after note write: perm = %04o, want 0600 (err=%v)", info.Mode().Perm(), err)
	}

	h2 := env.Data["hash"].(string)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "append", "private.md", "--if-hash", h2[:12], "--content", "line2\n"}, "")
	if code != cli.ExitOK {
		t.Fatalf("append private.md: %d %+v", code, env)
	}
	if info, err := os.Stat(secretNote); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("after note append: perm = %04o, want 0600 (err=%v)", info.Mode().Perm(), err)
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "create", "private.md", "--overwrite", "--content", "secret v3\n"}, "")
	if code != cli.ExitOK {
		t.Fatalf("create --overwrite private.md: %d %+v", code, env)
	}
	if info, err := os.Stat(secretNote); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("after note create --overwrite: perm = %04o, want 0600 (err=%v)", info.Mode().Perm(), err)
	}

	// 2. Export overwriting an existing 0600 file preserves 0600!
	outHTML := filepath.Join(t.TempDir(), "private-out.html")
	if err := os.WriteFile(outHTML, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(outHTML, 0o600); err != nil {
		t.Fatal(err)
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "export", "alpha.md", "--format", "html", "--out", outHTML}, "")
	if code != cli.ExitOK {
		t.Fatalf("export overwrite: %d %+v", code, env)
	}
	if info, err := os.Stat(outHTML); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("after export overwrite: perm = %04o, want 0600 (err=%v)", info.Mode().Perm(), err)
	}

	// 3. New file created via note create matches the kernel umask applied to 0o666.
	probePath := filepath.Join(t.TempDir(), "umask-probe")
	pf, err := os.OpenFile(probePath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		t.Fatal(err)
	}
	_ = pf.Close()
	probeInfo, err := os.Stat(probePath)
	if err != nil {
		t.Fatal(err)
	}
	wantNewPerm := probeInfo.Mode().Perm()

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "create", "umask-new.md", "--content", "hello"}, "")
	if code != cli.ExitOK {
		t.Fatalf("note create umask-new.md: %d %+v", code, env)
	}
	if info, err := os.Stat(filepath.Join(vaultRoot, "umask-new.md")); err != nil || info.Mode().Perm() != wantNewPerm {
		t.Fatalf("new file perm = %04o, want umask-derived %04o (err=%v)", info.Mode().Perm(), wantNewPerm, err)
	}
}

func TestContextHugeKClampedAndSingleNoteVaultQuickDepthScoresPositive(t *testing.T) {
	dataDir, _ := setupTestVault(t)

	// 1. Huge --k must NOT panic or overflow int32; cleanly clamped to corpus size.
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "context", "Rust SIMD", "--k", "999999999999"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("context huge --k failed: code=%d env=%+v", code, env)
	}
	gotK := int(env.Data["k"].(float64))
	chunkCount := int(env.Data["chunkCount"].(float64))
	if gotK < 1 || gotK > chunkCount || gotK > 10000 {
		t.Fatalf("clamped k = %d, want 1 <= k <= min(%d, 10000)", gotK, chunkCount)
	}

	// 2. Single-note vault with --depth quick MUST return positive cosine score!
	soloDataDir := shortTempDir(t)
	soloVault := t.TempDir()
	if err := os.WriteFile(filepath.Join(soloVault, "only.md"), []byte("# Only Note\n\nOptimistic concurrency with atomic storage protocol.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mgr, err := vault.NewManager(soloDataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(soloVault); err != nil {
		t.Fatal(err)
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", soloDataDir, "context", "atomic storage protocol", "--depth", "quick", "--k", "5"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("1-note vault quick context failed: code=%d env=%+v", code, env)
	}
	passages := env.Data["passages"].([]any)
	if len(passages) != 1 {
		t.Fatalf("expected 1 passage in 1-note vault, got %d: %+v", len(passages), env.Data)
	}
	score := passages[0].(map[string]any)["score"].(float64)
	if score <= 0 {
		t.Fatalf("expected positive cosine score on 1-note vault, got %v", score)
	}

	// 3. Empty vault with huge --k returns k=0, count=0 cleanly without panic.
	emptyDataDir := shortTempDir(t)
	emptyVault := t.TempDir()
	emgr, err := vault.NewManager(emptyDataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := emgr.MountVault(emptyVault); err != nil {
		t.Fatal(err)
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", emptyDataDir, "context", "anything", "--k", "999999999999"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("empty vault huge --k failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["k"].(float64)) != 0 || int(env.Data["count"].(float64)) != 0 {
		t.Fatalf("empty vault expected k=0 count=0, got %+v", env.Data)
	}
}
