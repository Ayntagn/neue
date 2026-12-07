package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestPreviewSpacingMatchesFrontmatterAcrossEdits(t *testing.T) {
	for _, source := range []string{
		"", "body", "---", "+++garbage\nline-height: 1.5\n+++",
		"\ufeff--- \t\r\nline-height: '1.35' # note\r\n...\r\nbody",
		"+++\nline-height: 4.5\nline-height: 1.75\n+++",
		"---\nline-height: 2.0\n+++", "---\na: 1\n---\nline-height: 2",
		"---\nline-height: 0\nline-height: 1.5\nline-height: 2\n---\nbody",
		"---\n" + strings.Repeat(" ", 8000) + "\nline-height: 2\n---" + strings.Repeat(" ", 6000),
	} {
		buf := editor.NewBuffer(source)
		var cache previewSpacingCache
		check := func() {
			t.Helper()
			s, got := cache.read(buf, 1.25)
			if want := previewLineSpacing(s.String(), 1.25); got != want {
				t.Fatalf("initial source %q, spacing = %v, want %v", source, got, want)
			}
		}
		check()
		buf.Edit(editor.Edit{Start: buf.Len(), End: buf.Len(), Text: "x"})
		check()
		buf.Edit(editor.Edit{Start: buf.Len(), End: buf.Len(), Text: "\n---\n"})
		check()
		buf.Undo()
		buf.Undo()
		check()
		buf.Edit(editor.Edit{Text: "x"})
		check()
		buf.Undo()
		check()
	}
}

func TestPreviewDefersDraftUntilRender(t *testing.T) {
	start := time.Now()
	const header = "---\nline-height: 1.5\n---\n"
	source := header + strings.Repeat("word ", longPreviewBytes/5+1)
	tab := &workspaceTab{draft: editor.NewBuffer(source)}
	p := workspacePreview{kind: documentMarkdown}
	first := p.nextSource(tab, 0, true, false, start)
	if !first.render || first.text != source || first.spacing != 1.5 {
		t.Fatal("initial frame did not use current text and frontmatter")
	}
	p.source, p.lineSpacing, p.lastFrameAt = first.text, first.spacing, start
	firstSnapshot := tab.textSnapshot
	tab.draft.Edit(editor.Edit{Start: len(source), End: len(source), Text: "x"})
	if u := p.nextSource(tab, 0, false, false, start); u.wait != longPreviewInterval || u.render || tab.textSnapshot != firstSnapshot {
		t.Fatal("debouncing materialized the edited draft")
	}
	tab.draft.Undo()
	if u := p.nextSource(tab, 0, false, false, start.Add(longPreviewInterval)); u.render || u.wait != 0 || p.sourceVersion != tab.draft.Version() {
		t.Fatal("editing back to displayed text emitted another frame")
	}
	if u := p.nextSource(tab, 0, false, false, start); u.render || u.wait != 0 {
		t.Fatal("idle frame scheduled more work")
	}
	if u := p.nextSource(tab, 0, false, true, start); !u.render || u.text != source {
		t.Fatal("live API links did not refresh their version after undo")
	}

	tab.draft.Edit(editor.Edit{Start: len(source), End: len(source), Text: "x"})
	tab.draft.Edit(editor.Edit{Start: len(source) + 1, End: len(source) + 1, Text: "y"})
	if u := p.nextSource(tab, 0, false, false, start.Add(longPreviewInterval)); !u.render || u.text != source+"xy" {
		t.Fatal("the scheduled frame did not render the latest version")
	}
	p.lastFrameAt, p.source = start.Add(longPreviewInterval), source+"xy"
	tab.draft.Edit(editor.Edit{Start: len(source) + 1, End: len(source) + 2})
	if u := p.nextSource(tab, 0, true, false, p.lastFrameAt); !u.render || u.text != source+"x" {
		t.Fatal("an immediate theme or document switch waited for the debounce")
	}
	i := strings.Index(source, "1.5")
	tab.draft.Edit(editor.Edit{Start: i, End: i + 3, Text: "1.8"})
	if u := p.nextSource(tab, 0, false, false, start); !u.render || u.spacing != 1.8 || !strings.HasSuffix(u.text, "x") {
		t.Fatal("changed frontmatter line height did not render immediately")
	}

	reopened := &workspaceTab{draft: editor.NewBuffer("+++\nline-height: 2\n+++\nother")}
	if u := p.nextSource(reopened, 0, true, false, start); !u.render || u.spacing != 2 || u.text != reopened.draft.String() {
		t.Fatal("reopened document used the previous buffer's spacing or contents")
	}
}

func TestPreviewOutlineJumpRendersCurrentDraftWithinDebounce(t *testing.T) {
	now := time.Now()
	source := "# Heading\n" + strings.Repeat("text\n", longPreviewBytes/5)
	tab := &workspaceTab{draft: editor.NewBuffer(source)}
	p := workspacePreview{kind: documentMarkdown, source: source, lineSpacing: 1.25, lastFrameAt: now}
	tab.draft.Edit(editor.Edit{Text: "\n"})
	tab.previewOutline = previewOutlineTarget{line: 2, version: tab.draft.Version()}
	update := p.nextSource(tab, 1.25, false, false, now)
	if update.wait != 0 || !update.render || update.text != "\n"+source || p.sourceVersion != tab.previewOutline.version {
		t.Fatal("outline jump did not use the rendered line positions for the latest draft")
	}
}

func TestPreviewTieredTypingDebounce(t *testing.T) {
	now := time.Now()
	medium := strings.Repeat("word ", mediumPreviewBytes/5+10)
	tab := &workspaceTab{draft: editor.NewBuffer(medium)}
	p := workspacePreview{kind: documentMarkdown, source: medium, lastFrameAt: now}
	tab.draft.Edit(editor.Edit{Start: len(medium), End: len(medium), Text: "!"})
	if u := p.nextSource(tab, 0, false, false, now); u.wait != mediumPreviewInterval || u.render {
		t.Fatalf("medium doc wait = %v, render = %v; want %v, false", u.wait, u.render, mediumPreviewInterval)
	}
	if u := p.nextSource(tab, 0, false, false, now.Add(mediumPreviewInterval)); !u.render || u.wait != 0 {
		t.Fatalf("medium doc after interval wait = %v, render = %v; want 0, true", u.wait, u.render)
	}

	short := "# Hello\nshort note\n"
	tabShort := &workspaceTab{draft: editor.NewBuffer(short)}
	pShort := workspacePreview{kind: documentMarkdown, source: short, lastFrameAt: now}
	tabShort.draft.Edit(editor.Edit{Start: len(short), End: len(short), Text: "!"})
	if u := pShort.nextSource(tabShort, 0, false, false, now); u.wait != shortPreviewInterval || u.render {
		t.Fatalf("short doc wait = %v, render = %v; want %v, false", u.wait, u.render, shortPreviewInterval)
	}
	if u := pShort.nextSource(tabShort, 0, false, false, now.Add(shortPreviewInterval)); !u.render || u.wait != 0 {
		t.Fatalf("short doc after interval wait = %v, render = %v; want 0, true", u.wait, u.render)
	}
}
