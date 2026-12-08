package window

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/export"
	"github.com/caelyreth/incipit/internal/app/keymap"
	"github.com/caelyreth/incipit/internal/editor/doc"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/weavonexport"
	"github.com/egoist/mygo/ui"
)

func makeInspectorTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{R: 96, G: 132, B: 220, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageInspectorModalEditApplyUndoAndDelete(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	app.NewSheet("", shell.Last)
	app.Shell.ShowDesk()
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected front page element")
	}

	// Place a figure in the active sheet.
	el.Editor.Do(profile.PlaceFigures{
		Pictures: []profile.Picture{{Media: "assets/hero.png", Width: 1280, Height: 640}},
	}, time.Unix(100, 0))

	snap := el.Editor.Engine.Snapshot()
	var figID doc.ID
	for _, child := range snap.Root().Slot(0).Children() {
		if child.Kind() == profile.Figure {
			figID = child.ID()
			break
		}
	}
	if figID == 0 {
		t.Fatal("figure not placed")
	}

	// Select the figure node and open via keymap.EditImage (Cmd+Opt+I).
	el.Editor.Do(vocab.Place{Node: figID}, time.Unix(101, 0))
	if !app.commandState(keymap.EditImage, "").Enabled {
		t.Fatal("EditImage command should be enabled when a figure is selected")
	}
	if err := app.routeCommand(keymap.EditImage); err != nil {
		t.Fatalf("routeCommand(EditImage): %v", err)
	}
	if !app.imageInspectorOpen() {
		t.Fatal("expected Image Metadata Editor modal to open")
	}

	// Render headlessly and verify initial Markdown output preview & dimensions.
	tester := ui.NewTester(app.View, 1120, 760)
	tester.Frame()
	if !tester.HasText(locales.ImageInspectorHeading()) {
		t.Fatalf("missing heading %q in texts: %v", locales.ImageInspectorHeading(), tester.Texts())
	}
	if !tester.HasText(locales.ImageInspectorSavesMarkdown()) {
		t.Fatalf("expected Markdown output preview initially, texts=%v", tester.Texts())
	}
	if !tester.HasText(locales.ImageInspectorDimensions("1,280", "640")) {
		t.Fatalf("expected dimensions 1,280 × 640 px, texts=%v", tester.Texts())
	}

	// Edit width, spacing, align, and alt text.
	st := app.imageInspector
	st.widthText = "50%"
	st.altText = "Hero banner"
	st.draft.HSpace = 16
	st.draft.VSpace = 8
	st.draft.SetAlignMode(profile.ImageAlignFloatLeft)
	st.syncDraft()

	if !st.draft.NeedsHTML() {
		t.Fatal("expected NeedsHTML() == true after sizing/spacing/float edits")
	}
	mode, snippet := formatImageOutputPreview(st.draft, st.srcText, st.altText)
	if mode != locales.ImageInspectorSavesHTML() || !strings.Contains(snippet, `width="50%"`) || !strings.Contains(snippet, `align="left"`) {
		t.Fatalf("unexpected live preview: mode=%q snippet=%q", mode, snippet)
	}

	// Render updated modal and verify live HTML preview appears.
	tester.Frame()
	if !tester.HasText(locales.ImageInspectorSavesHTML()) {
		t.Fatalf("expected HTML output preview after edits, texts=%v", tester.Texts())
	}

	// Apply commits UpdateFigureMeta as a single undoable transaction and closes modal.
	app.applyImageInspector()
	if app.imageInspectorOpen() {
		t.Fatal("expected modal to close on Apply")
	}
	updated, ok := el.Editor.Engine.Snapshot().Node(figID)
	if !ok {
		t.Fatal("figure vanished after Apply")
	}
	gotShape := profile.ShapeOf(updated)
	if gotShape.DisplayWidth != "50%" || gotShape.HSpace != 16 || gotShape.VSpace != 8 ||
		gotShape.AlignMode() != profile.ImageAlignFloatLeft || gotShape.Alt != "Hero banner" || updated.Text() != "Hero banner" {
		t.Fatalf("unexpected applied shape: %+v text=%q", gotShape, updated.Text())
	}

	// Undo reverts the entire metadata edit in one step.
	el.Editor.Do(vocab.Undo{}, time.Unix(105, 0))
	reverted, ok := el.Editor.Engine.Snapshot().Node(figID)
	if !ok {
		t.Fatal("figure vanished after Undo")
	}
	revShape := profile.ShapeOf(reverted)
	if revShape.DisplayWidth != "" || revShape.HSpace != 0 || revShape.AlignMode() != profile.ImageAlignBlock {
		t.Fatalf("undo did not revert shape: %+v", revShape)
	}

	// Re-open via PictureEdit effect and delete image via Delete Image button handler.
	app.pictureAskedFor(nil, el.Editor, profile.PictureAsk{
		Use:    profile.PictureEdit,
		Figure: figID,
		Media:  "assets/hero.png",
	})
	if !app.imageInspectorOpen() {
		t.Fatal("PictureEdit effect did not open Image Metadata Editor modal")
	}
	app.deleteImageInspector()
	if app.imageInspectorOpen() {
		t.Fatal("modal should close after Delete Image")
	}
	if _, stillThere := el.Editor.Engine.Snapshot().Node(figID); stillThere {
		t.Fatal("figure should be removed after Delete Image")
	}
}

func TestImageInspectorDiskNoteRoundTripHTMLPromotion(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "demo.png"), makeInspectorTestPNG(t, 640, 320), 0o644); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dir, "note.md")
	initialMD := "Intro.\n\n![Demo](assets/demo.png)\n\nOutro.\n"
	if err := os.WriteFile(notePath, []byte(initialMD), 0o644); err != nil {
		t.Fatal(err)
	}

	session, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected disk sheet editor")
	}
	snap := el.Editor.Engine.Snapshot()
	var figID doc.ID
	for _, child := range snap.Root().Slot(0).Children() {
		if child.Kind() == profile.Figure {
			figID = child.ID()
			break
		}
	}
	if figID == 0 {
		t.Fatal("expected parsed figure in disk note")
	}

	if !app.openImageInspector(session, el.Editor, figID) {
		t.Fatal("openImageInspector failed on disk note figure")
	}
	st := app.imageInspector
	if st.naturalW != 640 || st.naturalH != 320 {
		t.Fatalf("natural dims = %dx%d, want 640x320", st.naturalW, st.naturalH)
	}
	st.widthText = "40%"
	st.draft.HSpace = 12
	st.draft.SetAlignMode(profile.ImageAlignFloatRight)
	app.applyImageInspector()

	if err := app.FlushPending(); err != nil {
		t.Fatalf("FlushPending: %v", err)
	}
	saved, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(saved)
	if !strings.Contains(got, `<img src="assets/demo.png" alt="Demo" width="40%" hspace="12" align="right">`) {
		t.Fatalf("disk note did not save promoted HTML <img>:\n%s", got)
	}
}

func TestImageInspectorHeadlessClickTypeAndTabFocus(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	assetsDir := filepath.Join(dir, "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assetsDir, "hero.png"), makeInspectorTestPNG(t, 800, 400), 0o644); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(dir, "note.md")
	if err := os.WriteFile(notePath, []byte("Intro.\n\n![Old alt](assets/hero.png)\n\nOutro.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := app.OpenDiskFile(notePath, false); err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected disk sheet editor")
	}
	snap := el.Editor.Engine.Snapshot()
	var figID doc.ID
	for _, child := range snap.Root().Slot(0).Children() {
		if child.Kind() == profile.Figure {
			figID = child.ID()
			break
		}
	}
	if figID == 0 {
		t.Fatal("expected parsed figure in disk note")
	}
	el.Editor.Do(vocab.Place{Node: figID}, time.Unix(100, 0))
	if err := app.routeCommand(keymap.EditImage); err != nil {
		t.Fatalf("routeCommand(EditImage): %v", err)
	}
	if !app.imageInspectorOpen() {
		t.Fatal("expected Image Metadata Editor modal to open")
	}

	tester := ui.NewTester(app.View, 1120, 760)
	tester.Frame()
	// A second frame verifies Shell.View / sheetView does NOT steal focus back to the editor or reset it to Close.
	tester.Frame()
	if !tester.Focused(locales.ImageInspectorSource()) {
		t.Fatalf("expected initial focus on Path input %q, close focused=%v",
			locales.ImageInspectorSource(), tester.Focused(locales.ImageInspectorClose()))
	}

	// Tab cleanly traverses Path -> Browse -> Alt -> Width -> Height without reverting to Close.
	tabOrder := []string{
		locales.ImageInspectorBrowse(),
		locales.ImageInspectorAlt(),
		locales.ImageInspectorWidth(),
		locales.ImageInspectorHeight(),
	}
	for _, want := range tabOrder {
		tester.Key(0, ui.KeyTab)
		tester.Frame()
		if !tester.Focused(want) {
			t.Fatalf("after Tab expected focus on %q (close focused=%v)", want, tester.Focused(locales.ImageInspectorClose()))
		}
	}

	// Click Width TextInputBase by coordinates (including inside its padding) and type "50%".
	widthInfo, ok := tester.AccessByRole(ui.RoleTextField, locales.ImageInspectorWidth())
	if !ok || widthInfo.Bounds.W <= 0 || widthInfo.Bounds.H <= 0 {
		t.Fatalf("Width input not found or zero bounds: ok=%v bounds=%+v", ok, widthInfo.Bounds)
	}
	tester.ClickAt(widthInfo.Bounds.X+widthInfo.Bounds.W/2, widthInfo.Bounds.Y+widthInfo.Bounds.H/2)
	tester.Frame()
	if !tester.Focused(locales.ImageInspectorWidth()) {
		t.Fatalf("clicking Width at (%v,%v) did not keep focus on Width",
			widthInfo.Bounds.X+widthInfo.Bounds.W/2, widthInfo.Bounds.Y+widthInfo.Bounds.H/2)
	}
	tester.Type("50%")
	tester.Frame()
	if app.imageInspector.widthText != "50%" {
		t.Fatalf("st.widthText = %q, want %q", app.imageInspector.widthText, "50%")
	}

	// Click Alt TextInputBase by coordinates, select all, and type "Updated alt".
	altInfo, ok := tester.AccessByRole(ui.RoleTextField, locales.ImageInspectorAlt())
	if !ok || altInfo.Bounds.W <= 0 || altInfo.Bounds.H <= 0 {
		t.Fatalf("Alt input not found or zero bounds: ok=%v bounds=%+v", ok, altInfo.Bounds)
	}
	tester.ClickAt(altInfo.Bounds.X+altInfo.Bounds.W/2, altInfo.Bounds.Y+altInfo.Bounds.H/2)
	tester.Frame()
	if !tester.Focused(locales.ImageInspectorAlt()) {
		t.Fatalf("clicking Alt did not keep focus on Alt")
	}
	selectAllMod := ui.Ctrl
	if runtime.GOOS == "darwin" {
		selectAllMod = ui.Cmd
	}
	tester.Key(selectAllMod, ui.KeyA)
	tester.Type("Updated alt")
	tester.Frame()
	if app.imageInspector.altText != "Updated alt" {
		t.Fatalf("st.altText = %q, want %q", app.imageInspector.altText, "Updated alt")
	}

	// Click Apply and verify persisted HTML <img> contains width="50%" and alt="Updated alt".
	if err := tester.Click(locales.ImageInspectorApply()); err != nil {
		t.Fatalf("Click(Apply): %v", err)
	}
	tester.Frame()
	if app.imageInspectorOpen() {
		t.Fatal("expected modal to close after clicking Apply")
	}
	if err := app.FlushPending(); err != nil {
		t.Fatalf("FlushPending: %v", err)
	}
	saved, err := os.ReadFile(notePath)
	if err != nil {
		t.Fatal(err)
	}
	got := string(saved)
	if !strings.Contains(got, `<img src="assets/hero.png" alt="Updated alt" width="50%">`) {
		t.Fatalf("saved note missing expected <img>:\n%s", got)
	}
}

func TestExportViewPreviewHeightAndActiveTab(t *testing.T) {
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	app.NewSheet("", shell.Last)
	app.Shell.ShowDesk()
	el := app.pageElement()
	el.Editor.Do(vocab.Type{Text: "# Feature Showcase"}, time.Unix(10, 0))
	app.summarize()

	job, ok := app.exportJob("sheet:" + app.Shell.ActivePage)
	if !ok {
		t.Fatal("exportJob failed")
	}
	job.dir = t.TempDir()
	app.exporting = job

	// Verify PDF binary card fits completely with zero clipping at default 960x680 export sheet size.
	app.exportFormat = weavonexport.FormatPDF
	app.exportPDF = true
	app.exportPDFEngine = pdfEngineWeavon
	pdfFile := export.File{
		Path:        "Feature Showcase.pdf",
		Kind:        export.KindSheet,
		Binary:      true,
		Pages:       1,
		EngineLabel: "Weavon 0.3.0",
		Converted:   bytes.Repeat([]byte("x"), 19*1024),
	}
	job.plan = &export.Plan{Files: []export.File{pdfFile}}
	job.shown = pdfFile.Path

	tester := ui.NewTester(app.exportView, 960, 680)
	tester.Frame()
	optsGroup, ok := tester.AccessByRole(ui.RoleGroup, locales.ExportOptions())
	if !ok || optsGroup.Bounds.H <= 0 {
		t.Fatalf("export options group not found: ok=%v bounds=%+v", ok, optsGroup.Bounds)
	}
	statsText := locales.PagesCount(1) + " · 19 KB"
	for _, want := range []string{"Feature Showcase.pdf", statsText, "Weavon 0.3.0"} {
		r, found := tester.Find(want)
		if !found || r.W <= 0 || r.H <= 0 {
			t.Fatalf("PDF card text %q not found: found=%v rect=%+v", want, found, r)
		}
		if r.Y+r.H > optsGroup.Bounds.Y {
			t.Fatalf("PDF card text %q clipped behind options: text bottom=%.1f > options top=%.1f",
				want, r.Y+r.H, optsGroup.Bounds.Y)
		}
	}

	// Verify active PDF tab has transparent background (not lavender Accent fill) at rest.
	pdfTab, ok := tester.Access(locales.Pdf())
	if !ok || pdfTab.Bounds.W <= 0 {
		t.Fatalf("PDF tab not found: ok=%v bounds=%+v", ok, pdfTab.Bounds)
	}
	img := tester.Image()
	px := img.RGBAAt(int(pdfTab.Bounds.X+4), int(pdfTab.Bounds.Y+4))
	bg := app.Shell.Settings.Semantic().Surface.Background
	if absDiffU8(px.R, bg.R) > 8 || absDiffU8(px.G, bg.G) > 8 || absDiffU8(px.B, bg.B) > 8 {
		t.Fatalf("active PDF tab pixel (%d,%d,%d) should match transparent/background (%d,%d,%d)",
			px.R, px.G, px.B, bg.R, bg.G, bg.B)
	}

	// Verify HTML preview shows 10+ visible lines cleanly at default 960x680 sheet size.
	app.exportFormat = weavonexport.FormatHTML
	app.exportPDF = false
	var htmlLines []string
	for i := 1; i <= 20; i++ {
		htmlLines = append(htmlLines, "<p>Line "+string(rune('A'+i-1))+"</p>")
	}
	htmlFile := export.File{
		Path:      "Feature Showcase.html",
		Kind:      export.KindSheet,
		Converted: []byte("<!DOCTYPE html>\n" + strings.Join(htmlLines, "\n")),
	}
	job.plan = &export.Plan{Files: []export.File{htmlFile}}
	job.shown = htmlFile.Path
	tester.Frame()
	htmlOpts, ok := tester.AccessByRole(ui.RoleGroup, locales.ExportOptions())
	if !ok || htmlOpts.Bounds.H <= 0 {
		t.Fatalf("HTML options group not found: ok=%v bounds=%+v", ok, htmlOpts.Bounds)
	}
	r, found := tester.Find("<p>Line I</p>")
	if !found || r.H <= 0 {
		t.Fatalf("HTML 10th line (<p>Line I</p>) not found: found=%v rect=%+v", found, r)
	}
	if r.Y+r.H > htmlOpts.Bounds.Y {
		t.Fatalf("HTML 10th line clipped behind options: line bottom=%.1f > options top=%.1f",
			r.Y+r.H, htmlOpts.Bounds.Y)
	}
}

func absDiffU8(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
