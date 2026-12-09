package export

import (
	"errors"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
)

func page(t *testing.T, blocks ...*doc.Node) func() (*doc.Snapshot, error) {
	t.Helper()
	bare, err := doc.NewSnapshot(profile.Schema(), doc.NewInterner(), doc.NewNodeWithID(1, profile.Page, doc.Attrs{}, "", doc.BlockSlot()), 1)
	if err != nil {
		t.Fatal(err)
	}
	tx := bare.Begin(doc.Origin{Class: doc.OriginCommand})
	if err := tx.Apply(doc.Insert{Parent: 1, Nodes: blocks}); err != nil {
		t.Fatal(err)
	}
	snap, err := tx.Commit()
	if err != nil {
		t.Fatal(err)
	}
	return func() (*doc.Snapshot, error) { return snap, nil }
}

func heading(text string) *doc.Node {
	return vocab.NewBlock(profile.Schema(), profile.Heading, doc.Attrs{}, doc.TextItem(text, nil))
}

func read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func paths(p Plan) []string {
	var out []string
	for _, f := range p.Files {
		out = append(out, f.Path)
	}
	return out
}

// A sheet is its Markdown in a file named by its title; its pictures are
// copied beside it, a picture used twice once, and its figures link them,
// to the assets folder it gets where one is there already.
func TestPlanSheetLinksItsPicturesWhereTheyGo(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(t.TempDir(), "ab12.png")
	if err := os.WriteFile(src, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := profile.Schema()
	sheet := Sheet{Title: "Tides: high/low", Read: page(t,
		heading("Tides"),
		profile.NewFigure(s, profile.Picture{Media: "ab12", Width: 4, Height: 3}, "Bay"),
		profile.NewFigure(s, profile.Picture{Media: "ab12", Width: 4, Height: 3}, "Again"),
		profile.NewFigure(s, profile.Picture{Media: "gone", Width: 4, Height: 3}, "Lost"),
	)}
	pictures := func(media string) (Picture, bool) {
		return Picture{Path: src, Name: "bay at dawn.png", Width: 4, Height: 3}, media == "ab12"
	}
	plan, err := PlanSheet(dir, sheet, pictures, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paths(plan), []string{"Tides high low.md", "assets 2", "assets 2/bay at dawn.png"}; !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	if plan.Files[1].Wanted != "assets" || !plan.Files[1].Assets || plan.Files[1].Pictures != 1 || plan.Files[2].Bytes != 3 {
		t.Fatalf("assets = %+v, picture = %+v", plan.Files[1], plan.Files[2])
	}
	want := "# Tides\n\n![Bay](<assets 2/bay at dawn.png>)\n\n![Again](<assets 2/bay at dawn.png>)\n\n![Lost](gone)\n"
	if text := plan.Text(plan.Files[0]); text != want {
		t.Fatalf("text = %q, want %q", text, want)
	}
	top, err := plan.Write(nil)
	if err != nil {
		t.Fatal(err)
	}
	if top != filepath.Join(dir, "Tides high low.md") || read(t, top) != want {
		t.Fatalf("wrote %s: %q", top, read(t, top))
	}
	if read(t, filepath.Join(dir, "assets 2", "bay at dawn.png")) != "png" {
		t.Fatal("the picture was not copied")
	}
}

// A group is a folder of its sheets, its groups folders within; a name
// taken at the destination or in the plan is numbered, and says so.
func TestPlanFolderMirrorsGroupsAndNumbersWhatIsTaken(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "Work"), 0o755); err != nil {
		t.Fatal(err)
	}
	folder := Folder{Name: "Work", Sheets: []Sheet{
		{Title: "Plan", Read: page(t, heading("Plan"))},
		{Title: "Plan", Read: page(t, heading("Plan"))},
		{Title: "...", Read: nil},
	}, Folders: []Folder{{Name: "Specs", Sheets: []Sheet{{Title: "API", Read: page(t, heading("API"))}}}}}
	plan, err := PlanFolder(dir, folder, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Work 2", "Work 2/Plan.md", "Work 2/Plan 2.md", "Work 2/_.md", "Work 2/Specs", "Work 2/Specs/API.md"}
	if got := paths(plan); !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	top := plan.Files[0]
	if top.Wanted != "Work" || top.Sheets != 4 || top.Folders != 1 || plan.Files[2].Wanted != "Plan.md" {
		t.Fatalf("folder = %+v, second plan = %+v", top, plan.Files[2])
	}
	if sheets, pictures, groups, _ := plan.Totals(); sheets != 4 || pictures != 0 || groups != 2 {
		t.Fatalf("totals = %d sheets, %d pictures, %d groups", sheets, pictures, groups)
	}
	var steps []int
	written, err := plan.Write(func(n int) { steps = append(steps, n) })
	if err != nil {
		t.Fatal(err)
	}
	if written != filepath.Join(dir, "Work 2") || len(steps) != len(plan.Files) {
		t.Fatalf("wrote %s in %v", written, steps)
	}
	if read(t, filepath.Join(dir, "Work 2", "Specs", "API.md")) != "# API\n" {
		t.Fatal("the group's group was not written")
	}
	// Written again, a plan whose names were taken since overwrites
	// nothing.
	if _, err := plan.Write(nil); !errors.Is(err, ErrTaken) {
		t.Fatalf("writing over what is there = %v, want ErrTaken", err)
	}
}

// Typeset, a sheet is written as the PDF the host makes of it, its
// pictures within it: no assets folder, no front matter.
func TestATypesetSheetIsWrittenAsItsPDF(t *testing.T) {
	dir := t.TempDir()
	sheet := Sheet{Title: "Notes", Read: page(t, heading("Notes"))}
	typeset := func(snap *doc.Snapshot, title string) ([]byte, int, error) {
		if snap == nil || title != "Notes" {
			t.Fatalf("typeset %v %q", snap, title)
		}
		return []byte("%PDF-1.7 notes"), 1, nil
	}
	plan, err := PlanSheet(dir, sheet, nil, typeset)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Files) != 1 || plan.Files[0].Path != "Notes.pdf" || plan.Size(plan.Files[0]) != 14 {
		t.Fatalf("plan = %#v", plan.Files)
	}
	plan.FrontMatter = true
	if _, err := plan.Write(nil); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(dir, "Notes.pdf")) != "%PDF-1.7 notes" {
		t.Fatal("the PDF is not what was typeset")
	}
}

// Front matter heads a sheet's file with its title, times and tags, as
// YAML reads them back, only where the plan says.
func TestFrontMatterSaysTheSheet(t *testing.T) {
	at := time.Date(2026, 11, 20, 9, 14, 0, 0, time.UTC)
	sheet := Sheet{Title: "Plan: Q4", Created: at, Updated: at.Add(time.Hour), Tags: []string{"work", "two words", "yes"},
		Read: page(t, heading("Plan"))}
	plan, err := PlanSheet(t.TempDir(), sheet, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if text := plan.Text(plan.Files[0]); text != "# Plan\n" {
		t.Fatalf("without front matter = %q", text)
	}
	plan.FrontMatter = true
	want := "---\ntitle: \"Plan: Q4\"\ncreated: 2026-11-20T09:14:00Z\nupdated: 2026-11-20T10:14:00Z\n" +
		"tags:\n  - work\n  - two words\n  - \"yes\"\n---\n\n# Plan\n"
	if text := plan.Text(plan.Files[0]); text != want {
		t.Fatalf("front matter = %q, want %q", text, want)
	}
	if plan.Size(plan.Files[0]) != int64(len(want)) {
		t.Fatal("the size is not the text's")
	}
}

// Export is a sink of the notebook's structure: it reads documents and
// writes files, and depends on nothing that holds the notebook or shows
// it, so what it writes is only what the host hands it.
func TestExportDependsOnlyOnStructure(t *testing.T) {
	allowed := []string{"internal/app/markdown", "internal/editor/doc"}
	for _, dir := range []string{".", "../markdown"} {
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				p, ok := strings.CutPrefix(strings.Trim(imp.Path.Value, `"`), "github.com/caelyreth/incipit/")
				if !ok {
					continue
				}
				if dir == "../markdown" {
					allowed = []string{"internal/editor/doc", "internal/editor/profile", "internal/editor/vocab", "internal/text/tags"}
				}
				if !slices.Contains(allowed, p) {
					t.Errorf("%s imports %s: export and markdown read structure only", file, p)
				}
			}
		}
	}
}

func TestWriteRollsBackCreatedArtifactsOnFailure(t *testing.T) {
	dir := t.TempDir()
	missingPic := filepath.Join(dir, "missing.png")
	plan, err := PlanFolder(dir, Folder{
		Name:   "Project",
		Sheets:  []Sheet{{Title: "Note", Read: page(t, heading("Hello"))}},
		Folders: []Folder{{
			Name: "Sub",
		}},
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Append a picture entry whose source file does not exist mid-write.
	plan.Files = append(plan.Files, File{
		Path:    "Project/broken.png",
		Kind:    KindPicture,
		Picture: Picture{Path: missingPic, Name: "broken.png"},
	})
	if _, err := plan.Write(nil); err == nil {
		t.Fatal("expected Write to fail on missing source picture")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected rollback to remove all newly created export artifacts, remaining: %v", entries)
	}
}

func TestPlanSheetWithFormatTextConversion(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "diagram.png")
	if err := os.WriteFile(src, []byte("pngdata"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := profile.Schema()
	sheet := Sheet{
		Title: "Design Notes",
		Tags:  []string{"spec"},
		Read: page(t,
			heading("Design Notes"),
			profile.NewFigure(s, profile.Picture{Media: "m1", Width: 10, Height: 10}, "Flow"),
		),
	}
	pictures := func(media string) (Picture, bool) {
		return Picture{Path: src, Name: "flow.png", Width: 10, Height: 10}, media == "m1"
	}

	var seenInput string
	spec := FormatSpec{
		Ext:                "html",
		Binary:             false,
		CopyAssets:         true,
		IncludeFrontMatter: true,
		EngineLabel:        "Weavon 0.3.0",
		Convert: func(md []byte, title string) ([]byte, int, error) {
			seenInput = string(md)
			return []byte("<!DOCTYPE html><title>" + title + "</title><body>ok</body>\n"), 0, nil
		},
	}

	plan, err := PlanSheetWithFormat(dir, sheet, pictures, spec)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := paths(plan), []string{"Design Notes.html", "assets", "assets/flow.png"}; !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}
	f := plan.Files[0]
	if f.OutputExt != ".html" || f.Binary || f.EngineLabel != "Weavon 0.3.0" {
		t.Fatalf("unexpected file metadata: %+v", f)
	}
	if !strings.Contains(seenInput, "title: Design Notes") || !strings.Contains(seenInput, "assets/flow.png") {
		t.Fatalf("unexpected markdown passed to converter: %q", seenInput)
	}
	wantHTML := "<!DOCTYPE html><title>Design Notes</title><body>ok</body>\n"
	if got := plan.Text(f); got != wantHTML {
		t.Fatalf("plan.Text = %q, want %q", got, wantHTML)
	}
	if got := plan.Size(f); got != int64(len(wantHTML)) {
		t.Fatalf("plan.Size = %d, want %d", got, len(wantHTML))
	}

	top, err := plan.Write(nil)
	if err != nil {
		t.Fatal(err)
	}
	if top != filepath.Join(dir, "Design Notes.html") {
		t.Fatalf("top = %q", top)
	}
	if read(t, top) != wantHTML {
		t.Fatalf("written HTML mismatch: %q", read(t, top))
	}
	if read(t, filepath.Join(dir, "assets", "flow.png")) != "pngdata" {
		t.Fatal("asset not copied")
	}
}

func TestPlanFolderWithFormatBinaryConversion(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(t.TempDir(), "pic.png")
	if err := os.WriteFile(src, []byte("png"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := profile.Schema()
	folder := Folder{
		Name: "Book",
		Sheets: []Sheet{
			{
				Title: "Chapter 1",
				Read: page(t,
					heading("Chapter 1"),
					profile.NewFigure(s, profile.Picture{Media: "p1", Width: 2, Height: 2}, "Cover"),
				),
			},
		},
		Folders: []Folder{
			{
				Name:   "Appendix",
				Sheets: []Sheet{{Title: "Refs", Read: page(t, heading("Refs"))}},
			},
		},
	}
	pictures := func(media string) (Picture, bool) {
		return Picture{Path: src, Name: "pic.png", Width: 2, Height: 2}, media == "p1"
	}

	spec := FormatSpec{
		Ext:         ".docx",
		Binary:      true,
		CopyAssets:  false,
		EngineLabel: "Weavon 0.3.0",
		Convert: func(md []byte, title string) ([]byte, int, error) {
			return []byte("PK\x03\x04" + title), 2, nil
		},
	}

	plan, err := PlanFolderWithFormat(dir, folder, pictures, spec)
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := []string{"Book", "Book/Chapter 1.docx", "Book/Appendix", "Book/Appendix/Refs.docx"}
	if got := paths(plan); !slices.Equal(got, wantPaths) {
		t.Fatalf("files = %v, want %v", got, wantPaths)
	}
	ch1 := plan.Files[1]
	if !ch1.Binary || ch1.OutputExt != ".docx" || ch1.Pages != 2 || ch1.EngineLabel != "Weavon 0.3.0" {
		t.Fatalf("unexpected binary file metadata: %+v", ch1)
	}
	if text := plan.Text(ch1); text != "" {
		t.Fatalf("expected empty Plan.Text for binary converted file, got %q", text)
	}
	if got, want := plan.Size(ch1), int64(len("PK\x03\x04Chapter 1")); got != want {
		t.Fatalf("size = %d, want %d", got, want)
	}

	top, err := plan.Write(nil)
	if err != nil {
		t.Fatal(err)
	}
	if top != filepath.Join(dir, "Book") {
		t.Fatalf("top = %q", top)
	}
	if got := read(t, filepath.Join(dir, "Book", "Chapter 1.docx")); got != "PK\x03\x04Chapter 1" {
		t.Fatalf("chapter 1 bytes = %q", got)
	}
	if got := read(t, filepath.Join(dir, "Book", "Appendix", "Refs.docx")); got != "PK\x03\x04Refs" {
		t.Fatalf("refs bytes = %q", got)
	}
}

func TestPlanSheetWithFormatPropagatesConvertError(t *testing.T) {
	wantErr := errors.New("boom")
	_, err := PlanSheetWithFormat(t.TempDir(), Sheet{
		Title: "Broken",
		Read:  page(t, heading("Broken")),
	}, nil, FormatSpec{
		Ext: ".pdf",
		Convert: func([]byte, string) ([]byte, int, error) {
			return nil, 0, wantErr
		},
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("err = %v, want %v", err, wantErr)
	}
}
