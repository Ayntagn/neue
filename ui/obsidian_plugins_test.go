package ui

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/callout"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestObsidianDataviewBlockAndInlineExpressions(t *testing.T) {
	dir := t.TempDir()
	mustWrite := func(rel, body string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("Home.md", "---\ncssclass: dashboard\n---\n\n# 🏠 我的笔记空间\n\n- 总笔记：`$=dv.pages().length` 篇\n- 今日新建：`$=dv.pages().where(p => p.file.cday && dv.date(p.file.cday).ts === dv.date('today').ts).length` 篇\n\n```dataview\nTABLE file.mtime AS \"最后修改\"\nFROM \"\"\nSORT file.mtime DESC\nLIMIT 5\n```\n")
	mustWrite("Math/Note.md", "---\ntags: [math]\n---\n# Linear Algebra\n")

	vault, err := workspace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	idx, err := vaultindex.Build(vault, nil)
	if err != nil {
		t.Fatal(err)
	}

	doc, err := vault.ReadDocument("Home.md")
	if err != nil {
		t.Fatal(err)
	}
	markup := previewMarkup{
		doc:         parser.New(livePreviewExtensions),
		liveQueries: true,
		queryIndex:  idx,
		relative:    "Home.md",
	}
	rendered, _ := markup.render(doc.Text, "Home", false)
	if !strings.Contains(rendered, `<span class="dataview-inline">2</span>`) {
		t.Fatalf("inline dv.pages().length did not evaluate to 2:\n%s", rendered)
	}
	if !strings.Contains(rendered, `<th>最后修改</th>`) || !strings.Contains(rendered, `query-table`) {
		t.Fatalf("dataview TABLE with AS alias did not render:\n%s", rendered)
	}
	classes := extractNoteCSSClasses(doc.Text)
	if len(classes) != 1 || classes[0] != "dashboard" {
		t.Fatalf("extractNoteCSSClasses = %v, want [dashboard]", classes)
	}
}

func TestObsidianMinimalTabsMultiColumnPlotPreambleAndTheorems(t *testing.T) {
	md := strings.Join([]string{
		"````tabs",
		"tab: Go",
		"```go",
		"fmt.Println(1)",
		"```",
		"tab: Python",
		"```python",
		"print(1)",
		"```",
		"````",
		"",
		"--- start-multi-column: cols",
		"",
		"```column-settings",
		"Number of Columns: 2",
		"Border: on",
		"```",
		"",
		"Left column prose.",
		"",
		"--- column-break ---",
		"",
		"Right column prose.",
		"",
		"--- end-multi-column",
		"",
		"```functionplot",
		"title: Parabola",
		"bounds: [-5, 5, -5, 10]",
		"f(x) = x^2 - 2x + 1",
		"```",
		"",
		"> [!theorem] Fundamental Theorem",
		"> Every continuous function has an antiderivative.",
		"",
		"> [!def] Limit",
		"> Epsilon-delta definition.",
		"",
		"> [!proof]",
		"> Straightforward.",
	}, "\n")

	markup := previewMarkup{doc: parser.New(livePreviewExtensions), charts: true, codeTheme: zedCodeTheme}
	out, _ := markup.render(md, "Plugins", false)

	for _, needle := range []string{
		`class="minimal-tabs"`,
		`data-tab-index="0">Go</button>`,
		`data-tab-index="1">Python</button>`,
		`class="mcm-container mcm-bordered"`,
		`Left column prose.`,
		`Right column prose.`,
		`class="obsidian-functionplot"`,
		`<clipPath id="fp-clip-`,
		`<svg viewBox=`,
		`Theorem 1 · Fundamental Theorem`,
		`Definition 1 · Limit`,
		`callout-qed`,
	} {
		if !strings.Contains(out, needle) {
			t.Errorf("expected rendered HTML to contain %q\nHTML:\n%s", needle, out)
		}
	}

	macros := parseLatexPreamble(`\newcommand{\oiint}{\unicode{x222F}}` + "\n" + `\DeclareMathOperator{\Tr}{Tr}`)
	if macros[`\oiint`] != `\mathop{∯}` || macros[`\Tr`] != `\operatorname{Tr}` {
		t.Fatalf("parseLatexPreamble = %#v", macros)
	}

	cmStyles := callout.ParseObsidianCalloutManager([]byte(`{
		"callouts": {
			"custom": ["def"],
			"settings": {
				"def": [
					{"changes": {"icon": "lucide-book-open-text"}},
					{"condition": {"colorScheme": "light"}, "changes": {"color": "68, 207, 110"}}
				]
			}
		}
	}`))
	if len(cmStyles) != 1 || cmStyles[0].Kind != "def" || cmStyles[0].Color != "#44cf6e" || cmStyles[0].Icon != "📖" {
		t.Fatalf("ParseObsidianCalloutManager = %+v", cmStyles)
	}
}

func TestObsidianNearestPictureAndWorkspaceActions(t *testing.T) {
	dir := t.TempDir()
	// Create ancestor `picture` dir and nested note.
	if err := os.MkdirAll(filepath.Join(dir, "picture"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "Course", "Ch1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Course", "Ch1", "Notes.md"), []byte("# Ch1\n\nAlpha block\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Home.md"), []byte("# Home\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	vault, err := workspace.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()

	var pngBuf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	dest, err := vault.ImportPastedPNGNearestPicture("Course/Ch1/Notes.md", pngBuf.Bytes(), time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("ImportPastedPNGNearestPicture failed: %v", err)
	}
	if !strings.HasPrefix(dest, "../../picture/Pasted%20image%2020261206100000.png") {
		t.Fatalf("unexpected nearest picture destination %q", dest)
	}

	// Test Homepage, Daily Note, Bookmark, Note Refactor
	entries, err := vault.SidebarEntries(false)
	if err != nil {
		t.Fatal(err)
	}
	prefs := &workspacePreferences{}
	tab := &workspaceTab{}
	app := &workspaceWindow{
		vault:        vault,
		root:         dir,
		entries:      entries,
		preferences:  prefs,
		workspaceTab: tab,
		tabs:         []*workspaceTab{tab},
	}
	app.setTabDocument(tab, workspace.Document{Path: "Course/Ch1/Notes.md", Text: "# Ch1\n\n## Subtopic\nBody text\n"})
	tab.mode = sourceMode

	if hp := app.resolveVaultHomepage(); hp != "Home.md" {
		t.Fatalf("resolveVaultHomepage = %q, want Home.md", hp)
	}
	app.toggleCurrentBookmark()
	if !app.isBookmarked("Course/Ch1/Notes.md") {
		t.Fatal("expected note to be bookmarked")
	}
	app.toggleCurrentBookmark()
	if app.isBookmarked("Course/Ch1/Notes.md") {
		t.Fatal("expected bookmark to toggle off")
	}

	// Note Refactor: extract "## Subtopic\nBody text"
	selStart := strings.Index(app.draft.String(), "## Subtopic")
	app.code.Select(selStart, app.draft.Len())
	app.extractSelectionToNewNote()
	if !strings.Contains(app.draft.String(), "[[Subtopic]]") {
		t.Fatalf("extractSelectionToNewNote did not replace selection with wikilink: %q", app.draft.String())
	}
	extracted, err := vault.ReadDocument("Course/Ch1/Subtopic.md")
	if err != nil || !strings.Contains(extracted.Text, "Body text") {
		t.Fatalf("extracted note read failed: %q, %v", extracted.Text, err)
	}

	// Daily note creation
	app.openDailyNote()
	today := time.Now().Format("2006-01-02") + ".md"
	if _, err := vault.StatEntry(today); err != nil {
		t.Fatalf("openDailyNote did not create %s: %v", today, err)
	}
}
