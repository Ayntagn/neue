package wysiwyg

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

func TestEditableFallbackCoversRealMarkdownConstructs(t *testing.T) {
	cases := []struct {
		name   string
		source string
		edit   string
	}{
		{
			name:   "details disclosure",
			source: "Intro\n\n<details>\n<summary>Click me</summary>\n\nHidden body\n</details>\n\nOutro\n",
		},
		{
			name:   "details open",
			source: "<details open>\n<summary>Expanded</summary>\n\nLine 1\nLine 2\n</details>\n",
		},
		{
			name:   "footnote ref and def",
			source: "Body with footnote[^1] here.\n\n[^1]: Footnote explanation text.\n",
		},
		{
			name:   "aliased wikilink",
			source: "See [[Folder/Target Note|Custom Alias]] and [[Plain Note]].\n",
		},
		{
			name:   "note embed",
			source: "Embedded note: ![[Daily/Summary]] and ![[Daily/Summary|Brief]].\n",
		},
		{
			name:   "raw html block",
			source: "<div align=\"center\">\n\n# Centered\n\n</div>\n",
		},
		{
			name:   "multi column directive",
			source: "--- start-multi-column: cols\n\nLeft col\n\n--- column-break ---\n\nRight col\n\n--- end-multi-column\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			draft := editor.NewBuffer(tc.source)
			session := Open(draft)
			if session.Document == nil {
				t.Fatalf("expected editable Document != nil for %s", tc.name)
			}
			// Untouched open must not dirty the draft.
			if session.Sync(draft) || draft.String() != tc.source {
				t.Fatalf("untouched sync altered source: got %q, want %q", draft.String(), tc.source)
			}
			// Appending a character and undoing must restore exact original source.
			end := session.Document.Text().Len()
			session.Document.SetSelection(end, end)
			session.Document.InsertText("!")
			if !session.Sync(draft) {
				t.Fatalf("expected sync after edit")
			}
			session.Document.Undo()
			if !session.Sync(draft) || draft.String() != tc.source {
				t.Fatalf("undo did not restore original source:\ngot:  %q\nwant: %q", draft.String(), tc.source)
			}
		})
	}
}

func TestDisclosureBlockEditAndRoundTrip(t *testing.T) {
	const src = "Before\n\n<details>\n<summary>Old Title</summary>\n\nOld body\n</details>\n\nAfter\n"
	draft := editor.NewBuffer(src)
	session := Open(draft)
	if session.Document == nil {
		t.Fatal("disclosure document fell back to read-only")
	}
	offset := strings.Index(session.Document.Text().String(), string('\ufffc'))
	if offset < 0 {
		t.Fatal("disclosure attachment not found")
	}
	block, ok := session.DisclosureAt(offset)
	if !ok || block.Summary != "Old Title" || block.Body != "Old body" || block.Open {
		t.Fatalf("unexpected disclosure block: %+v (%v)", block, ok)
	}
	next, changed := session.ChangeDisclosure(offset, block, "New Title", "Updated body", true)
	if !changed || next == nil {
		t.Fatal("ChangeDisclosure failed")
	}
	if !session.Sync(draft) {
		t.Fatal("Sync after ChangeDisclosure failed")
	}
	got := draft.String()
	if !strings.Contains(got, "<details open>\n<summary>New Title</summary>\n\nUpdated body\n</details>") {
		t.Fatalf("unexpected serialized disclosure:\n%s", got)
	}
	session.Document.Undo()
	if !session.Sync(draft) || draft.String() != src {
		t.Fatalf("undo disclosure failed: got %q", draft.String())
	}
}

func TestRawBlockEditAndRoundTrip(t *testing.T) {
	const src = "Text[^fn]\n\n[^fn]: Original note.\n"
	draft := editor.NewBuffer(src)
	session := Open(draft)
	if session.Document == nil {
		t.Fatal("footnote document fell back to read-only")
	}
	offset := strings.Index(session.Document.Text().String(), string('\ufffc'))
	if offset < 0 {
		t.Fatal("raw block attachment not found")
	}
	rb, ok := session.RawBlockAt(offset)
	if !ok || rb.Badge != "Footnote" || rb.Source != "[^fn]: Original note." {
		t.Fatalf("unexpected raw block: %+v (%v)", rb, ok)
	}
	if _, changed := session.ChangeRawBlock(offset, rb, "[^fn]: Revised note."); !changed {
		t.Fatal("ChangeRawBlock failed")
	}
	if !session.Sync(draft) {
		t.Fatal("Sync after ChangeRawBlock failed")
	}
	const want = "Text[^fn]\n\n[^fn]: Revised note.\n"
	if draft.String() != want {
		t.Fatalf("got %q, want %q", draft.String(), want)
	}
	session.Document.Undo()
	if !session.Sync(draft) || draft.String() != src {
		t.Fatalf("undo raw block failed: got %q", draft.String())
	}
}

func TestRealRepoDocsOpenEditable(t *testing.T) {
	for _, rel := range []string{"../../README.md", "../../docs/PERFORMANCE.md"} {
		t.Run(filepath.Base(rel), func(t *testing.T) {
			data, err := os.ReadFile(rel)
			if err != nil {
				t.Fatalf("read %s: %v", rel, err)
			}
			draft := editor.NewBuffer(string(data))
			session := Open(draft)
			if session.Document == nil {
				t.Fatalf("%s opened as read-only preview (Document == nil)", rel)
			}
		})
	}
}

func TestDisclosureContainingCalloutPreservesMarkdownOnEdit(t *testing.T) {
	const src = "Intro\n\n<details>\n<summary>Details</summary>\n\n> [!NOTE]\n> body\n</details>\n\nOutro\n"
	draft := editor.NewBuffer(src)
	session := Open(draft)
	if session.Document == nil {
		t.Fatal("disclosure containing callout fell back to read-only")
	}
	// Edit prose above the <details> block to trigger full serialization.
	session.Document.SetSelection(len("Intro"), len("Intro"))
	session.Document.InsertText(" updated")
	if !session.Sync(draft) {
		t.Fatal("expected Sync to update draft after prose edit")
	}
	got := draft.String()
	if strings.Contains(got, "cyberwriter-callout:") {
		t.Fatalf("callout placeholder leaked into disclosure:\n%s", got)
	}
	const wantBlock = "<details>\n<summary>Details</summary>\n\n> [!NOTE]\n> body\n</details>"
	if !strings.Contains(got, wantBlock) {
		t.Fatalf("disclosure callout markdown altered:\ngot:\n%s\nwant block:\n%s", got, wantBlock)
	}
	session.Document.Undo()
	if !session.Sync(draft) || draft.String() != src {
		t.Fatalf("undo did not restore original source:\ngot:  %q\nwant: %q", draft.String(), src)
	}
}

func TestDisclosureToggleOpenPreservesAttributesAndSummaryHTML(t *testing.T) {
	const src = "Before\n\n<details name=\"faq\"><summary><b>Answer</b></summary>\n\nBody\n</details>\n\nAfter\n"
	draft := editor.NewBuffer(src)
	session := Open(draft)
	if session.Document == nil {
		t.Fatal("disclosure document fell back to read-only")
	}
	offset := strings.IndexRune(session.Document.Text().String(), '\ufffc')
	if offset < 0 {
		t.Fatal("disclosure attachment not found")
	}
	block, ok := session.DisclosureAt(offset)
	if !ok {
		t.Fatal("DisclosureAt failed")
	}
	opened, changed := session.ChangeDisclosure(offset, block, block.Summary, block.Body, true)
	if !changed || opened == nil {
		t.Fatal("toggling disclosure open failed")
	}
	if !session.Sync(draft) {
		t.Fatal("Sync after opening disclosure failed")
	}
	gotOpen := draft.String()
	const wantOpen = "<details name=\"faq\" open><summary><b>Answer</b></summary>\n\nBody\n</details>"
	if !strings.Contains(gotOpen, wantOpen) {
		t.Fatalf("toggling open lost attributes or summary HTML:\ngot:\n%s\nwant:\n%s", gotOpen, wantOpen)
	}
	closed, changed := session.ChangeDisclosure(offset, opened, opened.Summary, opened.Body, false)
	if !changed || closed == nil {
		t.Fatal("toggling disclosure closed failed")
	}
	if !session.Sync(draft) {
		t.Fatal("Sync after closing disclosure failed")
	}
	if draft.String() != src {
		t.Fatalf("toggling closed did not restore exact source:\ngot:  %q\nwant: %q", draft.String(), src)
	}

	// Verify removing `open="open"` does not corrupt unrelated attributes like `data-open`.
	const attrSrc = "<details open=\"open\" name=\"faq\" data-open=\"1\"><summary><em>Title</em></summary>\n\nBody\n</details>\n"
	attrDraft := editor.NewBuffer(attrSrc)
	attrSession := Open(attrDraft)
	if attrSession.Document == nil {
		t.Fatal("attribute disclosure fell back to read-only")
	}
	attrOff := strings.IndexRune(attrSession.Document.Text().String(), '\ufffc')
	attrBlock, ok := attrSession.DisclosureAt(attrOff)
	if !ok || !attrBlock.Open {
		t.Fatalf("expected open disclosure block, got %+v (%v)", attrBlock, ok)
	}
	if _, changed := attrSession.ChangeDisclosure(attrOff, attrBlock, attrBlock.Summary, attrBlock.Body, false); !changed {
		t.Fatal("expected closing attribute disclosure to succeed")
	}
	if !attrSession.Sync(attrDraft) {
		t.Fatal("expected sync after closing attribute disclosure")
	}
	const wantClosedAttr = "<details name=\"faq\" data-open=\"1\"><summary><em>Title</em></summary>\n\nBody\n</details>\n"
	if attrDraft.String() != wantClosedAttr {
		t.Fatalf("closing attribute disclosure:\ngot:  %q\nwant: %q", attrDraft.String(), wantClosedAttr)
	}
}
