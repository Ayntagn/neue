package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/caelyreth/incipit/internal/app/cli"
	"github.com/caelyreth/incipit/internal/app/ipc"
	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/modules/weavonexport"
)

type testEnvelope struct {
	Version  int            `json:"v"`
	OK       bool           `json:"ok"`
	Cmd      string         `json:"cmd"`
	Data     map[string]any `json:"data"`
	Warnings []string       `json:"warnings"`
	Error    *struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Detail  map[string]any `json:"detail"`
	} `json:"error"`
}

func runCLI(t *testing.T, args []string, stdin string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := cli.RunWithIO(args, strings.NewReader(stdin), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func runCLIJSON(t *testing.T, args []string, stdin string) (int, testEnvelope, string) {
	t.Helper()
	code, out, errOut := runCLI(t, args, stdin)
	var env testEnvelope
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &env); err != nil {
		t.Fatalf("args=%v exit=%d invalid JSON stdout=%q stderr=%q err=%v", args, code, out, errOut, err)
	}
	if env.Version != 1 {
		t.Fatalf("args=%v envelope version = %d, want 1", args, env.Version)
	}
	return code, env, errOut
}

func shortTempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ona-cli-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// setupTestVault creates a temporary dataDir and mounts a rich test vault with
// notes, frontmatter, tags, aliases, wikilinks, broken links, and headings.
func setupTestVault(t *testing.T) (dataDir, vaultRoot string) {
	t.Helper()
	dataDir = shortTempDir(t)
	vaultRoot = t.TempDir()

	writeNote := func(rel, content string) {
		full := filepath.Join(vaultRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}

	writeNote("alpha.md", `---
title: Alpha Architecture
tags: [design, systems/storage]
aliases: [AlphaSpec, Primary Blueprint]
---
# Alpha Architecture

This document explains the atomic file storage design and optimistic concurrency protocol used across neue vaults.

## Concurrency Model

Every write verifies a SHA-256 prefix before atomically renaming a synced temporary file over the target note.
See [[beta|Beta Engine]] and [[missing-doc]] for follow-up details.

### Edge Cases

Symlinks are resolved to their underlying target before renaming so link topology stays intact. #reliability

## Duplicate Heading

First section with duplicate heading title.

## Duplicate Heading

Second section with duplicate heading title.
`)

	writeNote("beta.md", "---\ntitle: Beta Engine\ntags: [rust, performance]\naliases: [VaultCore]\n---\n# Beta Engine\n\nBeta implements zero-cgo Rust SIMD cosine similarity search and parallel Markdown scanning for sub-millisecond vault retrieval.\n\nBack-reference to [[alpha#Concurrency Model]].\n\n```markdown\n# Not A Heading Inside Code Fence\n```\n\nSetext Section\n--------------\n\nAdditional details about NEON acceleration and memory-mapped inverted indices.\n")

	writeNote("projects/roadmap.md", `---
title: Q4 Roadmap
tags: [planning, design]
---
# Q4 Roadmap

Roadmap milestones connect [[alpha]] with [[beta]] and track [[ghost-milestone]].
Focus areas include headless CLI workflows, IPC desktop integration, and export pipelines.
`)

	mgr, err := vault.NewManager(dataDir)
	if err != nil {
		t.Fatalf("vault.NewManager: %v", err)
	}
	if _, err := mgr.MountVault(vaultRoot); err != nil {
		t.Fatalf("MountVault: %v", err)
	}
	return dataDir, vaultRoot
}

func TestIsCLICommand(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want bool
	}{
		{"empty", nil, false},
		{"bare markdown file", []string{"notes/todo.md"}, false},
		{"abs markdown file", []string{"/Users/me/Vault/doc.md"}, false},
		{"folder path", []string{"/Users/me/Vault"}, false},
		{"macos psn flag", []string{"-psn_0_123456"}, false},
		{"unknown flag", []string{"--unknown"}, false},
		{"global flag alone", []string{"--json"}, false},
		{"global flag with bare md", []string{"--json", "foo.md"}, false},
		{"help", []string{"help"}, true},
		{"--help", []string{"--help"}, true},
		{"-h", []string{"-h"}, true},
		{"version", []string{"version"}, true},
		{"--version", []string{"--version"}, true},
		{"vault", []string{"vault", "list"}, true},
		{"note", []string{"note", "read", "a.md"}, true},
		{"search", []string{"search", "hello"}, true},
		{"tags", []string{"tags", "--tree"}, true},
		{"links", []string{"links", "graph"}, true},
		{"outline", []string{"outline", "a.md"}, true},
		{"context", []string{"context", "query"}, true},
		{"export", []string{"export", "a.md"}, true},
		{"open", []string{"open", "a.md"}, true},
		{"focus", []string{"focus"}, true},
		{"reveal", []string{"reveal", "a.md"}, true},
		{"cli", []string{"cli", "status"}, true},
		{"agent-guide", []string{"agent-guide"}, true},
		{"global flags before command", []string{"--json", "--vault", "Work", "note", "read", "a.md"}, true},
		{"global flag=val before command", []string{"--data-dir=/tmp/x", "vault", "list"}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := cli.IsCLICommand(tc.args); got != tc.want {
				t.Fatalf("IsCLICommand(%v) = %v, want %v", tc.args, got, tc.want)
			}
		})
	}
}

func TestDataDirResolution(t *testing.T) {
	t.Setenv(storage.HomeVariable, "/tmp/neue-home-test")
	t.Setenv(storage.LegacyObjectNAHomeVariable, "/tmp/ona-home-test")
	t.Setenv(storage.LegacyHomeVariable, "/tmp/incipit-home-test")

	d, err := cli.DataDir("/tmp/override-dir")
	if err != nil || d != "/tmp/override-dir" {
		t.Fatalf("override DataDir = %q, %v", d, err)
	}
	d, err = cli.DataDir("")
	if err != nil || d != "/tmp/neue-home-test" {
		t.Fatalf("NEUE_HOME DataDir = %q, %v", d, err)
	}
	t.Setenv(storage.HomeVariable, "")
	d, err = cli.DataDir("")
	if err != nil || d != "/tmp/ona-home-test" {
		t.Fatalf("legacy OBJECT_NA_HOME DataDir = %q, %v", d, err)
	}
	t.Setenv(storage.LegacyObjectNAHomeVariable, "")
	d, err = cli.DataDir("")
	if err != nil || d != "/tmp/incipit-home-test" {
		t.Fatalf("INCIPIT_HOME DataDir = %q, %v", d, err)
	}
}

func TestVaultCommandsAndMissingVaultExit5(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// vault list
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "vault", "list"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "vault.list" {
		t.Fatalf("vault list failed: code=%d env=%+v", code, env)
	}
	vaults := env.Data["vaults"].([]any)
	if len(vaults) != 1 {
		t.Fatalf("expected 1 mounted vault, got %d", len(vaults))
	}

	// vault info (global flag AFTER subcommand too!)
	code, env, _ = runCLIJSON(t, []string{"vault", "info", "--data-dir", dataDir}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "vault.info" {
		t.Fatalf("vault info failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["noteCount"].(float64)) != 3 {
		t.Fatalf("noteCount = %v, want 3", env.Data["noteCount"])
	}

	// vault stats
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "vault", "stats", vaultRoot}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "vault.stats" {
		t.Fatalf("vault stats failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["unresolvedLinkCount"].(float64)) != 2 {
		t.Fatalf("unresolvedLinkCount = %v, want 2", env.Data["unresolvedLinkCount"])
	}

	// vault reindex
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "vault", "reindex"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "vault.reindex" {
		t.Fatalf("vault reindex failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["totalNotes"].(float64)) != 3 {
		t.Fatalf("totalNotes = %v, want 3", env.Data["totalNotes"])
	}

	// Missing vault -> Exit Code 5
	emptyDataDir := t.TempDir()
	code, env, _ = runCLIJSON(t, []string{"--data-dir", emptyDataDir, "vault", "info"}, "")
	if code != cli.ExitVaultMissing || env.OK || env.Error == nil || env.Error.Code != cli.CodeVaultMissing {
		t.Fatalf("expected ExitVaultMissing (5), got code=%d env=%+v", code, env)
	}
}

func TestNoteReadWriteCreateAppendMoveDeleteAndIfHash(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// 1. note read
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "note.read" {
		t.Fatalf("note read failed: code=%d env=%+v", code, env)
	}
	origHash, _ := env.Data["hash"].(string)
	if len(origHash) != 64 {
		t.Fatalf("expected 64-char sha256 hex hash, got %q", origHash)
	}
	if env.Data["title"] != "Alpha Architecture" {
		t.Fatalf("title = %v, want Alpha Architecture", env.Data["title"])
	}
	if body, _ := env.Data["body"].(string); !strings.Contains(body, "Concurrency Model") {
		t.Fatalf("unexpected body: %q", body)
	}

	// note read --meta omits body
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "alpha.md", "--meta"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("note read --meta failed: code=%d env=%+v", code, env)
	}
	if _, hasBody := env.Data["body"]; hasBody {
		t.Fatalf("expected --meta to omit body, got %v", env.Data["body"])
	}

	// note read missing -> Exit 3
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "does-not-exist.md"}, "")
	if code != cli.ExitNotFound || env.Error == nil || env.Error.Code != cli.CodeNotFound {
		t.Fatalf("expected ExitNotFound (3), got code=%d env=%+v", code, env)
	}

	// 2. note write WITHOUT --if-hash or --force -> Exit 2 (usage)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "write", "alpha.md", "--content", "nope"}, "")
	if code != cli.ExitUsage || env.OK || env.Error == nil || env.Error.Code != cli.CodeUsage {
		t.Fatalf("expected refusal ExitUsage (2) without --if-hash, got code=%d env=%+v", code, env)
	}

	// note write with short --if-hash (<12 chars) -> Exit 2
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "write", "alpha.md", "--if-hash", origHash[:8], "--content", "nope"}, "")
	if code != cli.ExitUsage || env.Error == nil || env.Error.Code != cli.CodeUsage {
		t.Fatalf("expected ExitUsage (2) for short --if-hash, got code=%d env=%+v", code, env)
	}

	// note write with WRONG --if-hash -> Exit 4 (conflict) with detail.current_hash!
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "write", "alpha.md", "--if-hash", "deadbeefcafe0000", "--content", "nope"}, "")
	if code != cli.ExitConflict || env.OK || env.Error == nil || env.Error.Code != cli.CodeConflict {
		t.Fatalf("expected ExitConflict (4), got code=%d env=%+v", code, env)
	}
	if env.Error.Detail["current_hash"] != origHash {
		t.Fatalf("detail.current_hash = %v, want %s", env.Error.Detail["current_hash"], origHash)
	}

	// note write --dry-run succeeds without modifying file
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "--dry-run", "note", "write", "alpha.md", "--if-hash", origHash[:12], "--content", "dry run text"}, "")
	if code != cli.ExitOK || !env.OK || env.Data["dryRun"] != true {
		t.Fatalf("note write --dry-run failed: code=%d env=%+v", code, env)
	}
	afterDry, _ := os.ReadFile(filepath.Join(vaultRoot, "alpha.md"))
	if string(afterDry) == "dry run text" {
		t.Fatal("--dry-run unexpectedly modified alpha.md")
	}

	// note write with valid --if-hash prefix via --stdin succeeds atomically!
	updated := "# Alpha Updated\n\nUpdated safely via stdin.\n"
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "write", "alpha.md", "--if-hash", origHash[:12], "--stdin"}, updated)
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("note write valid --if-hash failed: code=%d env=%+v", code, env)
	}
	newHash := env.Data["hash"].(string)
	if newHash == origHash {
		t.Fatal("expected new hash after write")
	}
	gotDisk, _ := os.ReadFile(filepath.Join(vaultRoot, "alpha.md"))
	if string(gotDisk) != updated {
		t.Fatalf("disk content mismatch: %q", string(gotDisk))
	}

	// 3. note create (exclusive) + collision -> Exit 4 + --overwrite
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "create", "fresh/created.md", "--content", "Line 1"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "note.create" {
		t.Fatalf("note create failed: code=%d env=%+v", code, env)
	}
	createdHash := env.Data["hash"].(string)

	// Duplicate create without --overwrite -> Exit 4
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "create", "fresh/created.md", "--content", "Line 2"}, "")
	if code != cli.ExitConflict || env.Error == nil || env.Error.Code != cli.CodeConflict {
		t.Fatalf("expected ExitConflict on duplicate create, got code=%d env=%+v", code, env)
	}

	// 4. note append with --if-hash and --newline
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "append", "fresh/created.md", "--if-hash", "000000000000", "--content", "bad"}, "")
	if code != cli.ExitConflict {
		t.Fatalf("expected ExitConflict on mismatched append --if-hash, got %d", code)
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "append", "fresh/created.md", "--if-hash", createdHash[:12], "--newline", "--content", "Line 2"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("note append failed: code=%d env=%+v", code, env)
	}
	appendedHash := env.Data["hash"].(string)
	rawCreated, _ := os.ReadFile(filepath.Join(vaultRoot, "fresh", "created.md"))
	if string(rawCreated) != "Line 1\nLine 2" {
		t.Fatalf("appended content = %q, want %q", string(rawCreated), "Line 1\nLine 2")
	}

	// 5. note move
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "move", "fresh/created.md", "archive/renamed.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "note.move" {
		t.Fatalf("note move failed: code=%d env=%+v", code, env)
	}
	if _, err := os.Stat(filepath.Join(vaultRoot, "fresh", "created.md")); !os.IsNotExist(err) {
		t.Fatal("source file still exists after move")
	}
	if _, err := os.Stat(filepath.Join(vaultRoot, "archive", "renamed.md")); err != nil {
		t.Fatalf("destination file missing after move: %v", err)
	}

	// 6. note delete: refused without --if-hash/--force, rejected on wrong hash, trash on valid hash
	code, _, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "delete", "archive/renamed.md"}, "")
	if code != cli.ExitUsage {
		t.Fatalf("expected ExitUsage (2) for delete without --if-hash/--force, got %d", code)
	}
	code, _, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "delete", "archive/renamed.md", "--if-hash", "111111111111"}, "")
	if code != cli.ExitConflict {
		t.Fatalf("expected ExitConflict (4) for delete with wrong hash, got %d", code)
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "delete", "archive/renamed.md", "--if-hash", appendedHash[:12]}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "note.delete" {
		t.Fatalf("note delete to trash failed: code=%d env=%+v", code, env)
	}
	trashedPath, _ := env.Data["trashedPath"].(string)
	if trashedPath == "" {
		t.Fatal("expected non-empty trashedPath")
	}
	if _, err := os.Stat(trashedPath); err != nil {
		t.Fatalf("trashed file missing at %s: %v", trashedPath, err)
	}
	if _, err := os.Stat(filepath.Join(vaultRoot, "archive", "renamed.md")); !os.IsNotExist(err) {
		t.Fatal("deleted note still exists in vault")
	}

	// Permanent delete with --force
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "create", "temp.md", "--content", "bye"}, "")
	if code != cli.ExitOK {
		t.Fatalf("create temp.md failed: %d", code)
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "delete", "temp.md", "--force", "--permanent"}, "")
	if code != cli.ExitOK || env.Data["permanent"] != true {
		t.Fatalf("permanent delete failed: code=%d env=%+v", code, env)
	}
	if _, err := os.Stat(filepath.Join(vaultRoot, "temp.md")); !os.IsNotExist(err) {
		t.Fatal("permanently deleted note still exists")
	}
}

func TestSearchLinksOutlineContextExport(t *testing.T) {
	dataDir, _ := setupTestVault(t)

	// 1. search (full-text + tag + folder + alias + limit/offset)
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "search", "optimistic concurrency"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "search" {
		t.Fatalf("search failed: code=%d env=%+v", code, env)
	}
	hits := env.Data["hits"].([]any)
	if len(hits) == 0 {
		t.Fatal("expected at least one hit for 'optimistic concurrency'")
	}
	if hits[0].(map[string]any)["relPath"] != "alpha.md" {
		t.Fatalf("expected alpha.md as top hit, got %+v", hits[0])
	}

	// Filter by tag + folder
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "design", "--folder", "projects"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("filtered search failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "projects/roadmap.md" {
		t.Fatalf("expected projects/roadmap.md only, got %+v", hits)
	}

	// Filter by alias
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--alias", "VaultCore"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("alias search failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "beta.md" {
		t.Fatalf("expected beta.md for alias VaultCore, got %+v", hits)
	}

	// 2. links out / back / unresolved / graph
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "links", "out", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "links.out" {
		t.Fatalf("links out failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["count"].(float64)) != 2 {
		t.Fatalf("links out count = %v, want 2", env.Data["count"])
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "links", "back", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "links.back" {
		t.Fatalf("links back failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["count"].(float64)) != 2 {
		t.Fatalf("links back count = %v, want 2 (beta + roadmap)", env.Data["count"])
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "links", "unresolved"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "links.unresolved" {
		t.Fatalf("links unresolved failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["count"].(float64)) != 2 {
		t.Fatalf("unresolved count = %v, want 2", env.Data["count"])
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "links", "graph", "--depth", "1", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "links.graph" {
		t.Fatalf("links graph failed: code=%d env=%+v", code, env)
	}
	if int(env.Data["nodeCount"].(float64)) < 3 || int(env.Data["edgeCount"].(float64)) < 2 {
		t.Fatalf("unexpected graph sizes: nodes=%v edges=%v", env.Data["nodeCount"], env.Data["edgeCount"])
	}
	if _, ok := env.Data["adjacency"].(map[string]any); !ok {
		t.Fatal("expected adjacency map in links.graph output")
	}

	// 3. outline
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "outline", "alpha.md"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "outline" {
		t.Fatalf("outline failed: code=%d env=%+v", code, env)
	}
	headings := env.Data["headings"].([]any)
	if len(headings) != 5 {
		t.Fatalf("alpha.md heading count = %d, want 5: %+v", len(headings), headings)
	}
	h0 := headings[0].(map[string]any)
	h3 := headings[3].(map[string]any)
	h4 := headings[4].(map[string]any)
	if h0["text"] != "Alpha Architecture" || int(h0["level"].(float64)) != 1 {
		t.Fatalf("unexpected first heading: %+v", h0)
	}
	if h3["slug"] != "duplicate-heading" || h4["slug"] != "duplicate-heading-1" {
		t.Fatalf("duplicate heading slugs not disambiguated: %v / %v", h3["slug"], h4["slug"])
	}
	if int(h3["endLine"].(float64)) >= int(h4["line"].(float64)) {
		t.Fatalf("h3 endLine=%v should be < h4 line=%v", h3["endLine"], h4["line"])
	}

	// Verify code fence skipped & setext heading parsed in beta.md
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "outline", "beta.md"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("outline beta.md failed: code=%d env=%+v", code, env)
	}
	betaHeadings := env.Data["headings"].([]any)
	if len(betaHeadings) != 2 {
		t.Fatalf("beta.md heading count = %d, want 2 (code fence skipped + setext parsed): %+v", len(betaHeadings), betaHeadings)
	}
	if betaHeadings[1].(map[string]any)["text"] != "Setext Section" {
		t.Fatalf("expected setext heading, got %+v", betaHeadings[1])
	}

	// 4. context (vaultcontext + vaultcore TopKCosine)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "context", "Rust SIMD cosine similarity NEON", "--k", "8"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "context" {
		t.Fatalf("context failed: code=%d env=%+v", code, env)
	}
	passages := env.Data["passages"].([]any)
	if len(passages) == 0 {
		t.Fatalf("expected non-empty context passages, got env=%+v", env.Data)
	}
	topPassage := passages[0].(map[string]any)
	if topPassage["relPath"] != "beta.md" {
		t.Fatalf("expected beta.md as top passage, got %+v", topPassage)
	}
	if topPassage["score"].(float64) <= 0 {
		t.Fatalf("expected positive cosine score, got %v", topPassage["score"])
	}

	// 5. export (html + md, and pdf when native weavonexport is available)
	outHTML := filepath.Join(t.TempDir(), "alpha.html")
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "export", "alpha.md", "--format", "html", "--out", outHTML}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "export" {
		t.Fatalf("export html failed: code=%d env=%+v", code, env)
	}
	htmlBytes, err := os.ReadFile(outHTML)
	if err != nil || !strings.Contains(string(htmlBytes), "Alpha Architecture") {
		t.Fatalf("exported html invalid: err=%v len=%d", err, len(htmlBytes))
	}

	outMD := filepath.Join(t.TempDir(), "alpha-copy.md")
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "export", "alpha.md", "--format", "md", "--out", outMD}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("export md failed: code=%d env=%+v", code, env)
	}
	if _, err := os.Stat(outMD); err != nil {
		t.Fatalf("exported md missing: %v", err)
	}

	if weavonexport.Available() {
		outPDF := filepath.Join(t.TempDir(), "alpha.pdf")
		code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "export", "alpha.md", "--format", "pdf", "--out", outPDF}, "")
		if code != cli.ExitOK || !env.OK {
			t.Fatalf("export pdf failed: code=%d env=%+v", code, env)
		}
		pdfBytes, err := os.ReadFile(outPDF)
		if err != nil || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
			t.Fatalf("exported pdf missing %%PDF- header: err=%v len=%d", err, len(pdfBytes))
		}
	}
}

func TestGUIIPCCommandsRoundTripAndUnreachableExit6(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// Without GUI server -> Exit Code 6 (ipc_unreachable)
	for _, args := range [][]string{
		{"--data-dir", dataDir, "focus"},
		{"--data-dir", dataDir, "open", "alpha.md#Concurrency Model", "--split"},
		{"--data-dir", dataDir, "reveal", "alpha.md"},
	} {
		code, env, _ := runCLIJSON(t, args, "")
		if code != cli.ExitIPCUnreachable || env.OK || env.Error == nil || env.Error.Code != cli.CodeIPCUnreachable {
			t.Fatalf("args=%v expected ExitIPCUnreachable (6), got code=%d env=%+v", args, code, env)
		}
	}

	// Start a live IPC server and verify full CLI -> Unix socket -> GUI round-trip!
	srv := ipc.NewServer(dataDir)
	var lastReq ipc.Request
	if err := srv.Start(context.Background(), func(_ context.Context, req ipc.Request) ipc.Response {
		lastReq = req
		return ipc.Response{OK: true, Message: "handled:" + req.Action}
	}); err != nil {
		t.Fatalf("ipc.Server.Start: %v", err)
	}
	defer srv.Close()

	// open <path>#<heading> --split
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "open", "alpha.md#Concurrency Model", "--split"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "open" {
		t.Fatalf("open failed: code=%d env=%+v", code, env)
	}
	wantAbs := filepath.Join(vaultRoot, "alpha.md")
	if lastReq.Action != ipc.ActionOpen || lastReq.Path != wantAbs || lastReq.Heading != "Concurrency Model" || !lastReq.Split {
		t.Fatalf("unexpected IPC open request: %+v", lastReq)
	}

	// focus
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "focus"}, "")
	if code != cli.ExitOK || !env.OK || lastReq.Action != ipc.ActionFocus {
		t.Fatalf("focus failed: code=%d env=%+v req=%+v", code, env, lastReq)
	}

	// reveal
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "reveal", "beta.md"}, "")
	if code != cli.ExitOK || !env.OK || lastReq.Action != ipc.ActionReveal || lastReq.Path != filepath.Join(vaultRoot, "beta.md") {
		t.Fatalf("reveal failed: code=%d env=%+v req=%+v", code, env, lastReq)
	}
}

func TestCLIInstallStatusUninstallAndAgentGuideAndFormats(t *testing.T) {
	dataDir, _ := setupTestVault(t)
	prefix := t.TempDir()

	// cli status (not installed)
	code, env, _ := runCLIJSON(t, []string{"cli", "status", "--prefix", prefix}, "")
	if code != cli.ExitOK || !env.OK || env.Data["installed"] != false {
		t.Fatalf("cli status before install: code=%d env=%+v", code, env)
	}

	// cli install
	code, env, _ = runCLIJSON(t, []string{"cli", "install", "--prefix", prefix}, "")
	if code != cli.ExitOK || !env.OK || env.Data["installed"] != true {
		t.Fatalf("cli install failed: code=%d env=%+v", code, env)
	}

	// cli status (installed)
	code, env, _ = runCLIJSON(t, []string{"cli", "status", "--prefix", prefix}, "")
	if code != cli.ExitOK || !env.OK || env.Data["installed"] != true || env.Data["targetMatches"] != true {
		t.Fatalf("cli status after install: code=%d env=%+v", code, env)
	}

	// cli uninstall
	code, env, _ = runCLIJSON(t, []string{"cli", "uninstall", "--prefix", prefix}, "")
	if code != cli.ExitOK || !env.OK || env.Data["removed"] != true {
		t.Fatalf("cli uninstall failed: code=%d env=%+v", code, env)
	}

	// agent-guide (human + json)
	code, out, _ := runCLI(t, []string{"agent-guide", "--human"}, "")
	if code != cli.ExitOK || !strings.Contains(out, "--if-hash") || !strings.Contains(out, "Exit Codes") {
		t.Fatalf("agent-guide --human missing expected reference: code=%d out=%q", code, out)
	}

	// version + help
	code, env, _ = runCLIJSON(t, []string{"version"}, "")
	if code != cli.ExitOK || !env.OK || env.Data["version"] == "" {
		t.Fatalf("version failed: code=%d env=%+v", code, env)
	}
	code, env, _ = runCLIJSON(t, []string{"help", "note"}, "")
	if code != cli.ExitOK || !env.OK || !strings.Contains(env.Data["usage"].(string), "--if-hash") {
		t.Fatalf("help note failed: code=%d env=%+v", code, env)
	}

	// --fields projection on single-object response (note read)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "note", "read", "alpha.md", "--fields", "path,hash"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("note read --fields failed: code=%d env=%+v", code, env)
	}
	if len(env.Data) != 2 || env.Data["path"] == nil || env.Data["hash"] == nil {
		t.Fatalf("expected only path & hash in projected data, got %+v", env.Data)
	}

	// --fields projection on collection response (search)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "Beta", "--fields", "relPath,title"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --fields failed: code=%d env=%+v", code, env)
	}
	hit0 := env.Data["hits"].([]any)[0].(map[string]any)
	if len(hit0) != 2 || hit0["relPath"] == nil || hit0["title"] == nil {
		t.Fatalf("expected only relPath & title per hit, got %+v", hit0)
	}

	// --ndjson + --fields streams one JSON object per line
	code, ndOut, _ := runCLI(t, []string{"--data-dir", dataDir, "outline", "alpha.md", "--ndjson", "--fields", "level,slug"}, "")
	if code != cli.ExitOK {
		t.Fatalf("outline --ndjson failed: code=%d out=%q", code, ndOut)
	}
	lines := strings.Split(strings.TrimSpace(ndOut), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 ndjson lines, got %d: %q", len(lines), ndOut)
	}
	var item map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &item); err != nil {
		t.Fatalf("invalid ndjson line: %v", err)
	}
	if len(item) != 2 || item["slug"] != "alpha-architecture" {
		t.Fatalf("unexpected ndjson item: %+v", item)
	}
}

func TestCLITagsAndEnhancedSearch(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// Add an untagged note to test --untagged and $tag:none.
	untaggedPath := filepath.Join(vaultRoot, "scratch.md")
	if err := os.WriteFile(untaggedPath, []byte("# Scratch\n\nPlain text without any tags.\n"), 0o644); err != nil {
		t.Fatalf("write scratch.md: %v", err)
	}

	// 1. tags flat list sorted by count (design=2 should be first)
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "tags", "--sort", "count"}, "")
	if code != cli.ExitOK || !env.OK || env.Cmd != "tags" {
		t.Fatalf("tags failed: code=%d env=%+v", code, env)
	}
	tagItems := env.Data["tags"].([]any)
	if len(tagItems) < 5 {
		t.Fatalf("expected >= 5 tags, got %+v", tagItems)
	}
	firstTag := tagItems[0].(map[string]any)
	if firstTag["key"] != "design" || int(firstTag["total"].(float64)) != 2 {
		t.Fatalf("expected top tag design(2), got %+v", firstTag)
	}

	// 2. tags --min 2 returns only design
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "tags", "--min", "2"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("tags --min 2 failed: code=%d env=%+v", code, env)
	}
	tagItems = env.Data["tags"].([]any)
	if len(tagItems) != 1 || tagItems[0].(map[string]any)["key"] != "design" {
		t.Fatalf("tags --min 2 = %+v, want only design", tagItems)
	}

	// 3. tags --prefix systems --sort name
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "tags", "--prefix", "systems", "--sort", "name"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("tags --prefix systems failed: code=%d env=%+v", code, env)
	}
	tagItems = env.Data["tags"].([]any)
	if len(tagItems) != 2 || tagItems[0].(map[string]any)["key"] != "systems" || tagItems[1].(map[string]any)["key"] != "systems/storage" {
		t.Fatalf("tags --prefix systems = %+v", tagItems)
	}

	// 4. tags --tree --vault <path> (ad-hoc vault without needing mounted entry)
	adHocDataDir := t.TempDir()
	code, env, _ = runCLIJSON(t, []string{"--data-dir", adHocDataDir, "tags", "--tree", "--vault", vaultRoot, "--prefix", "systems"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("tags --tree failed: code=%d env=%+v", code, env)
	}
	tree := env.Data["tree"].([]any)
	if len(tree) != 1 {
		t.Fatalf("expected 1 root in systems subtree, got %+v", tree)
	}
	sysRoot := tree[0].(map[string]any)
	children := sysRoot["children"].([]any)
	if sysRoot["key"] != "systems" || len(children) != 1 || children[0].(map[string]any)["key"] != "systems/storage" {
		t.Fatalf("unexpected systems tree: %+v", sysRoot)
	}

	// 5. search with repeatable --tag and --not-tag
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "design", "--not-tag", "planning"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --tag --not-tag failed: code=%d env=%+v", code, env)
	}
	hits := env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "alpha.md" {
		t.Fatalf("search --tag design --not-tag planning = %+v, want alpha.md", hits)
	}

	// 6. search --any-tag rust --any-tag planning
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--any-tag", "rust", "--any-tag", "planning"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --any-tag failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 2 {
		t.Fatalf("search --any-tag rust --any-tag planning = %d hits, want 2: %+v", len(hits), hits)
	}

	// 7. search --tag systems (hierarchical match -> alpha.md) vs --tag systems --exact (0 hits)
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "systems"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --tag systems failed: code=%d env=%+v", code, env)
	}
	if len(env.Data["hits"].([]any)) != 1 {
		t.Fatalf("expected 1 hierarchical hit for --tag systems, got %+v", env.Data["hits"])
	}
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "systems", "--exact"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --tag systems --exact failed: code=%d env=%+v", code, env)
	}
	if len(env.Data["hits"].([]any)) != 0 {
		t.Fatalf("expected 0 exact hits for --tag systems --exact, got %+v", env.Data["hits"])
	}

	// 8. search --untagged -> scratch.md
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--untagged"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --untagged failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "scratch.md" {
		t.Fatalf("search --untagged = %+v, want scratch.md", hits)
	}

	// 9. structured query string "#design -#planning"
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "#design -#planning"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("structured search failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "alpha.md" {
		t.Fatalf("structured search '#design -#planning' = %+v, want alpha.md", hits)
	}
}

func TestCLISearchAndTagsValidationRound6(t *testing.T) {
	dataDir, vaultRoot := setupTestVault(t)

	// Add:
	// 1) an untagged note with a blockquote containing "Roundtable" (not a heading)
	// 2) a note literally tagged #none
	if err := os.WriteFile(
		filepath.Join(vaultRoot, "untagged-quote.md"),
		[]byte("# Notes\n\n> Roundtable discussion notes without any tags.\n"),
		0o644,
	); err != nil {
		t.Fatalf("write untagged-quote.md: %v", err)
	}
	if err := os.WriteFile(
		filepath.Join(vaultRoot, "literal-none.md"),
		[]byte("---\ntitle: Literal None\ntags: [none]\n---\n# Literal None\n\nLiterally tagged #none.\n"),
		0o644,
	); err != nil {
		t.Fatalf("write literal-none.md: %v", err)
	}

	// 1. Empty flag values and missing flag args followed by '-' must fail with non-zero ExitUsage.
	badSearchCases := []struct {
		name string
		args []string
	}{
		{"empty --not-tag=", []string{"--data-dir", dataDir, "search", "--not-tag="}},
		{"empty --tag=", []string{"--data-dir", dataDir, "search", "--tag="}},
		{"empty --any-tag=", []string{"--data-dir", dataDir, "search", "--any-tag="}},
		{"missing --tag before --untagged", []string{"--data-dir", dataDir, "search", "--tag", "--untagged"}},
		{"missing --not-tag before --json", []string{"--data-dir", dataDir, "search", "--not-tag", "--json"}},
		{"missing --any-tag before --exact", []string{"--data-dir", dataDir, "search", "--any-tag", "--exact"}},
		{"malformed tag with space", []string{"--data-dir", dataDir, "search", "--not-tag", "bad tag!"}},
		{"malformed tag with double slash", []string{"--data-dir", dataDir, "search", "--tag", "a//b"}},
		{"malformed tag bare equals", []string{"--data-dir", dataDir, "search", "--tag", "="}},
		{"malformed tag double hash", []string{"--data-dir", dataDir, "search", "--tag", "##design"}},
		{"unsupported $heading predicate", []string{"--data-dir", dataDir, "search", "$heading:Roundtable"}},
		{"unsupported $quote predicate", []string{"--data-dir", dataDir, "search", "$quote:Roundtable"}},
		{"unknown $foo predicate", []string{"--data-dir", dataDir, "search", "$foo:bar"}},
		{"malformed empty $tag:", []string{"--data-dir", dataDir, "search", "$tag:"}},
		{"malformed $tag value", []string{"--data-dir", dataDir, "search", "$tag:bad!tag"}},
	}
	for _, tc := range badSearchCases {
		t.Run("search/"+tc.name, func(t *testing.T) {
			code, env, _ := runCLIJSON(t, tc.args, "")
			if code != cli.ExitUsage || env.OK || env.Error == nil || env.Error.Code != cli.CodeUsage {
				t.Fatalf("args=%v: expected ExitUsage (%d), got code=%d env=%+v", tc.args, cli.ExitUsage, code, env)
			}
		})
	}

	// 2. tags flag validation failures.
	badTagsCases := []struct {
		name string
		args []string
	}{
		{"missing --prefix before --tree", []string{"--data-dir", dataDir, "tags", "--prefix", "--tree"}},
		{"empty --prefix=", []string{"--data-dir", dataDir, "tags", "--prefix="}},
		{"malformed --prefix", []string{"--data-dir", dataDir, "tags", "--prefix", "bad tag!"}},
		{"invalid --sort", []string{"--data-dir", dataDir, "tags", "--sort", "recent"}},
		{"missing --sort before --tree", []string{"--data-dir", dataDir, "tags", "--sort", "--tree"}},
		{"negative --min", []string{"--data-dir", dataDir, "tags", "--min", "-1"}},
		{"negative --limit", []string{"--data-dir", dataDir, "tags", "--limit", "-5"}},
	}
	for _, tc := range badTagsCases {
		t.Run("tags/"+tc.name, func(t *testing.T) {
			code, env, _ := runCLIJSON(t, tc.args, "")
			if code != cli.ExitUsage || env.OK || env.Error == nil || env.Error.Code != cli.CodeUsage {
				t.Fatalf("args=%v: expected ExitUsage (%d), got code=%d env=%+v", tc.args, cli.ExitUsage, code, env)
			}
		})
	}

	// Verify --min 0 and --limit 0 are accepted.
	code, env, _ := runCLIJSON(t, []string{"--data-dir", dataDir, "tags", "--min", "0", "--limit", "0"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("tags --min 0 --limit 0 failed: code=%d env=%+v", code, env)
	}

	// 3. search "#none" matches ONLY notes literally tagged #none, NOT untagged notes.
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "#none"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search '#none' failed: code=%d env=%+v", code, env)
	}
	hits := env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "literal-none.md" {
		t.Fatalf("search '#none' = %+v, want only literal-none.md", hits)
	}

	// Whereas $tag:none and --untagged match ONLY untagged notes (untagged-quote.md), NOT literal-none.md!
	for _, args := range [][]string{
		{"--data-dir", dataDir, "search", "$tag:none"},
		{"--data-dir", dataDir, "search", "--untagged"},
	} {
		code, env, _ = runCLIJSON(t, args, "")
		if code != cli.ExitOK || !env.OK {
			t.Fatalf("args=%v failed: code=%d env=%+v", args, code, env)
		}
		hits = env.Data["hits"].([]any)
		if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "untagged-quote.md" {
			t.Fatalf("args=%v = %+v, want only untagged-quote.md", args, hits)
		}
	}

	// 4. Valid prefixed tag flags (# and =) work properly.
	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "#systems"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --tag '#systems' failed: code=%d env=%+v", code, env)
	}
	hits = env.Data["hits"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["relPath"] != "alpha.md" {
		t.Fatalf("search --tag '#systems' = %+v, want alpha.md", hits)
	}

	code, env, _ = runCLIJSON(t, []string{"--data-dir", dataDir, "search", "--tag", "=systems"}, "")
	if code != cli.ExitOK || !env.OK {
		t.Fatalf("search --tag '=systems' failed: code=%d env=%+v", code, env)
	}
	if len(env.Data["hits"].([]any)) != 0 {
		t.Fatalf("search --tag '=systems' expected 0 direct hits, got %+v", env.Data["hits"])
	}
}
