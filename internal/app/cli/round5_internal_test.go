package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func TestCreateFileExclusiveAtomicNoReplaceAndNoPartialReads(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "atomic.md")
	payload := bytes.Repeat([]byte("COMPLETE_PAYLOAD_BLOCK_0123456789\n"), 2048)

	// Concurrent reader polls target while exclusive creation runs: it must ONLY
	// ever observe ErrNotExist or the exact complete payload (never empty/partial).
	var wg sync.WaitGroup
	stop := make(chan struct{})
	errCh := make(chan string, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			got, err := os.ReadFile(target)
			if err != nil {
				continue
			}
			if !bytes.Equal(got, payload) {
				select {
				case errCh <- "observed partial or empty file during createFileExclusive":
				default:
				}
				return
			}
		}
	}()

	if err := createFileExclusive(target, payload, 0); err != nil {
		close(stop)
		wg.Wait()
		t.Fatalf("createFileExclusive: %v", err)
	}
	close(stop)
	wg.Wait()

	select {
	case msg := <-errCh:
		t.Fatal(msg)
	default:
	}

	// Second create MUST fail with os.ErrExist and preserve original content intact.
	if err := createFileExclusive(target, []byte("overwrite"), 0); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second createFileExclusive err = %v, want os.ErrExist", err)
	}
	got, err := os.ReadFile(target)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("existing file modified on collision: err=%v len=%d", err, len(got))
	}

	// No stray temp files left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "atomic.md" {
		t.Fatalf("unexpected entries left in dir: %+v", entries)
	}
}

func TestCollectLocalExportAssetsASTAndRootContainment(t *testing.T) {
	vaultDir := t.TempDir()
	outsideDir := t.TempDir()

	writeFile := func(base, rel, data string) string {
		full := filepath.Join(base, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
		return full
	}

	writeFile(vaultDir, "images/ref pic.png", "PNG_REF")
	writeFile(vaultDir, "images/angle dir/fig 2.png", "PNG_ANGLE")
	writeFile(vaultDir, "images/embed.png", "PNG_EMBED")
	writeFile(vaultDir, "images/html-pic.png", "PNG_HTML")
	writeFile(vaultDir, "images/in-code.png", "PNG_CODE_SKIP")
	outsideSecret := writeFile(outsideDir, "secret.png", "OUTSIDE_SECRET")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideSecret, filepath.Join(vaultDir, "images", "escape.png")); err != nil {
			t.Fatal(err)
		}
	}

	md := []byte(`---
title: Export AST Test
---
# Images

Reference image: ![Ref Alt][img-ref]

Angle-bracket path with spaces: ![Angle Alt](<images/angle dir/fig 2.png>)

Obsidian embed: ![[images/embed.png|300]]

HTML image: <img src="images/html-pic.png" alt="html">

Symlink escape: ![Escape](images/escape.png)
Traversal escape: ![Trav](../outside/secret.png)

` + "```markdown\n![CodeImg](images/in-code.png)\n![[images/in-code.png]]\n<img src=\"images/in-code.png\">\n```" + `

[img-ref]: <images/ref pic.png> "Ref Title"
`)

	assets := collectLocalExportAssetsInRoot(vaultDir, ".", md)
	got := map[string]string{}
	for _, a := range assets {
		got[a.Path] = string(a.Data)
	}

	want := map[string]string{
		"images/ref pic.png":         "PNG_REF",
		"images/angle dir/fig 2.png": "PNG_ANGLE",
		"images/embed.png":           "PNG_EMBED",
		"images/html-pic.png":        "PNG_HTML",
	}
	for k, w := range want {
		if got[k] != w {
			t.Errorf("asset %q = %q, want %q (all=%+v)", k, got[k], w, got)
		}
	}
	for _, forbidden := range []string{"images/escape.png", "../outside/secret.png", "images/in-code.png"} {
		if _, exists := got[forbidden]; exists {
			t.Errorf("forbidden asset %q was unexpectedly bundled", forbidden)
		}
	}
}

func TestExtractOutlineMultilineSetextBlockquoteAndListHeadings(t *testing.T) {
	raw := `---
title: Outline AST
---
First Line
Second Line
===========

Body under setext H1.

> # Blockquoted ATX
>
> > Nested Quoted
> > Setext H2
> > ---------

- ## List Item Heading

` + "```markdown\n# Heading Inside Fence\nAlso Not Setext\n===============\n```" + `

## Final Section
`
	headings, totalLines := extractOutline(raw)
	if totalLines != 24 {
		t.Fatalf("totalLines = %d, want 24", totalLines)
	}
	if len(headings) != 5 {
		t.Fatalf("got %d headings, want 5: %+v", len(headings), headings)
	}

	checks := []struct {
		level int
		text  string
		line  int
	}{
		{1, "First Line Second Line", 4},
		{1, "Blockquoted ATX", 10},
		{2, "Nested Quoted Setext H2", 12},
		{2, "List Item Heading", 16},
		{2, "Final Section", 24},
	}
	for i, want := range checks {
		got := headings[i]
		if got.Level != want.level || got.Text != want.text || got.Line != want.line {
			t.Errorf("heading[%d] = %+v, want level=%d text=%q line=%d", i, got, want.level, want.text, want.line)
		}
		if got.EndLine < got.Line || got.EndLine > totalLines {
			t.Errorf("heading[%d] invalid endLine=%d (line=%d total=%d)", i, got.EndLine, got.Line, totalLines)
		}
	}
	// First H1 ends right before the next H1 on line 10 -> EndLine == 9.
	if headings[0].EndLine != 9 {
		t.Errorf("headings[0].EndLine = %d, want 9", headings[0].EndLine)
	}
	// Nested Quoted Setext H2 (L12-L14) ends right before next H2 on L16 -> EndLine == 15.
	if headings[2].EndLine != 15 {
		t.Errorf("headings[2].EndLine = %d, want 15", headings[2].EndLine)
	}
}
