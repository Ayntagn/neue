package window

import (
	"archive/zip"
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/shell"
	"github.com/caelyreth/incipit/locales"
	"github.com/caelyreth/incipit/modules/weavonexport"
	"github.com/egoist/mygo/ui"
)

func TestWeavonExportMultiFormatPlanWriteAndUI(t *testing.T) {
	if !weavonexport.Available() {
		t.Skip("weavon native library unavailable")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	app.NewSheet("", shell.Last)
	app.Shell.ShowDesk()
	el := app.pageElement()
	if el == nil {
		t.Fatal("expected front editor")
	}
	el.Editor.Do(vocab.Type{Text: "# Quarterly Report"}, time.Unix(10, 0))
	el.Editor.Do(vocab.Break{}, time.Unix(11, 0))
	el.Editor.Do(vocab.Type{Text: "Results with **bold** emphasis and clean prose."}, time.Unix(12, 0))
	app.summarize()

	sheetID := app.Shell.ActivePage
	job, ok := app.exportJob("sheet:" + sheetID)
	if !ok {
		t.Fatalf("exportJob(sheet:%s) failed", sheetID)
	}
	outDir := t.TempDir()
	job.dir = outDir
	app.exporting = job

	cases := []struct {
		name      string
		format    weavonexport.Format
		ext       string
		binary    bool
		checkData func(t *testing.T, data []byte)
	}{
		{
			name:   "Markdown",
			format: weavonexport.FormatMarkdown,
			ext:    ".md",
			binary: false,
			checkData: func(t *testing.T, data []byte) {
				if !strings.Contains(string(data), "Quarterly Report") {
					t.Fatalf("markdown missing title: %q", string(data))
				}
			},
		},
		{
			name:   "Weavon PDF",
			format: weavonexport.FormatPDF,
			ext:    ".pdf",
			binary: true,
			checkData: func(t *testing.T, data []byte) {
				if !bytes.HasPrefix(data, []byte("%PDF-")) {
					t.Fatalf("pdf missing %%PDF- header (%d bytes)", len(data))
				}
			},
		},
		{
			name:   "HTML",
			format: weavonexport.FormatHTML,
			ext:    ".html",
			binary: false,
			checkData: func(t *testing.T, data []byte) {
				s := string(data)
				if !strings.Contains(s, "<!DOCTYPE html>") || !strings.Contains(s, "Quarterly Report") {
					t.Fatalf("html missing expected content: %q", s[:min(len(s), 200)])
				}
			},
		},
		{
			name:   "DOCX",
			format: weavonexport.FormatDOCX,
			ext:    ".docx",
			binary: true,
			checkData: func(t *testing.T, data []byte) {
				if !bytes.HasPrefix(data, []byte("PK")) {
					t.Fatalf("docx missing ZIP PK header (%d bytes)", len(data))
				}
			},
		},
		{
			name:   "LaTeX",
			format: weavonexport.FormatLaTeX,
			ext:    ".tex",
			binary: false,
			checkData: func(t *testing.T, data []byte) {
				if !strings.Contains(string(data), `\documentclass`) {
					t.Fatalf("latex missing \\documentclass: %q", string(data))
				}
			},
		},
		{
			name:   "Typst",
			format: weavonexport.FormatTypst,
			ext:    ".typ",
			binary: false,
			checkData: func(t *testing.T, data []byte) {
				if !strings.Contains(string(data), "Quarterly Report") {
					t.Fatalf("typst missing title: %q", string(data))
				}
			},
		},
		{
			name:   "More ODT",
			format: weavonexport.FormatODT,
			ext:    ".odt",
			binary: true,
			checkData: func(t *testing.T, data []byte) {
				if !bytes.HasPrefix(data, []byte("PK")) {
					t.Fatalf("odt missing ZIP PK header (%d bytes)", len(data))
				}
			},
		},
	}

	tester := ui.NewTester(app.exportView, 1020, 700)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app.exportFormat = tc.format
			app.exportPDF = tc.format == weavonexport.FormatPDF
			if tc.format == weavonexport.FormatPDF {
				app.exportPDFEngine = pdfEngineWeavon
			}
			if !isPrimaryExportFormat(tc.format) {
				app.exportMoreFormat = tc.format
			}
			plan, err := app.planExportSync(context.Background(), job)
			if err != nil {
				t.Fatalf("planExportSync(%s): %v", tc.format, err)
			}
			if len(plan.Files) == 0 {
				t.Fatalf("empty plan for %s", tc.format)
			}
			f := plan.Files[0]
			if !strings.HasSuffix(f.Path, tc.ext) {
				t.Fatalf("planned path = %q, want suffix %q", f.Path, tc.ext)
			}
			if f.Binary != tc.binary {
				t.Fatalf("binary = %v, want %v", f.Binary, tc.binary)
			}
			job.plan = &plan
			job.shown = f.Path
			job.planning = false

			// Render Export UI headlessly for each format and verify format tabs + dynamic footer button.
			tester.Frame()
			wantBtn := locales.ExportActionFormat(formatInfoOf(tc.format).Label())
			if !tester.HasText(wantBtn) {
				t.Fatalf("missing dynamic export button %q in %v", wantBtn, tester.Texts())
			}
			if tc.binary && tc.format != weavonexport.FormatMarkdown {
				if !tester.HasText(weavonEngineCaption()) {
					t.Fatalf("binary preview missing Weavon engine caption %q in %v", weavonEngineCaption(), tester.Texts())
				}
			}

			// Write converted plan to temp dir and validate output bytes.
			top, err := plan.Write(nil)
			if err != nil {
				t.Fatalf("plan.Write(%s): %v", tc.format, err)
			}
			raw, err := os.ReadFile(top)
			if err != nil {
				t.Fatalf("read written %s: %v", top, err)
			}
			tc.checkData(t, raw)
		})
	}

	// Dismissing the temporary More format tab returns cleanly to Markdown.
	app.dismissMoreExportFormat()
	if app.exportMoreFormat != "" || app.activeExportFormat() != weavonexport.FormatMarkdown {
		t.Fatalf("dismissMoreExportFormat left more=%q active=%q", app.exportMoreFormat, app.activeExportFormat())
	}
}

func TestWeavonExportDiskBackedMarkdownSheet(t *testing.T) {
	if !weavonexport.Available() {
		t.Skip("weavon native library unavailable")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	notePath := filepath.Join(vaultDir, "field-notes.md")
	content := "# Field Notes\n\nObserved stars over the ridge with $E = mc^2$.\n"
	if err := os.WriteFile(notePath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	session, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	// Evict live engine so we also exercise the cold disk read path in exportSheet!
	session.close()

	job, ok := app.exportJob("sheet:" + sheetName(session.page))
	if !ok {
		t.Fatal("exportJob failed for disk-backed sheet")
	}
	job.dir = t.TempDir()

	// Export disk note to HTML and PDF via Weavon.
	app.exportFormat = weavonexport.FormatHTML
	htmlPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("disk note HTML plan failed: %v", err)
	}
	htmlTop, err := htmlPlan.Write(nil)
	if err != nil {
		t.Fatalf("disk note HTML write failed: %v", err)
	}
	htmlBytes, err := os.ReadFile(htmlTop)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(htmlBytes), "Field Notes") || !strings.Contains(string(htmlBytes), "Observed stars") {
		t.Fatalf("disk note HTML output missing body:\n%s", string(htmlBytes))
	}

	app.exportFormat = weavonexport.FormatPDF
	app.exportPDF = true
	app.exportPDFEngine = pdfEngineWeavon
	pdfPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("disk note PDF plan failed: %v", err)
	}
	pdfTop, err := pdfPlan.Write(nil)
	if err != nil {
		t.Fatalf("disk note PDF write failed: %v", err)
	}
	pdfBytes, err := os.ReadFile(pdfTop)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("disk note PDF missing %%PDF- header (%d bytes)", len(pdfBytes))
	}
}

func makeSamplePNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 12))
	for y := 0; y < 12; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 180, G: 120, B: 210, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestWeavonExportLocalImagesEmbeddedAcrossPDFDOCXAndHTML(t *testing.T) {
	if !weavonexport.Available() {
		t.Skip("weavon native library unavailable")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	vaultDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(vaultDir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(vaultDir, "assets", "hero.png"), makeSamplePNGBytes(t), 0o644); err != nil {
		t.Fatal(err)
	}
	notePath := filepath.Join(vaultDir, "Showcase.md")
	src := "# Showcase\n\n<img src=\"assets/hero.png\" alt=\"Hero\" width=\"50%\" hspace=\"16\" align=\"left\">\n\nParagraph text.\n"
	if err := os.WriteFile(notePath, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	session, err := app.OpenDiskFile(notePath, false)
	if err != nil {
		t.Fatalf("OpenDiskFile: %v", err)
	}
	job, ok := app.exportJob("sheet:" + sheetName(session.page))
	if !ok {
		t.Fatal("exportJob failed")
	}

	// 1. Weavon PDF embeds the image XObject.
	job.dir = t.TempDir()
	app.exportFormat = weavonexport.FormatPDF
	app.exportPDF = true
	app.exportPDFEngine = pdfEngineWeavon
	pdfPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("PDF plan: %v", err)
	}
	pdfTop, err := pdfPlan.Write(nil)
	if err != nil {
		t.Fatalf("PDF write: %v", err)
	}
	pdfBytes, err := os.ReadFile(pdfTop)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(pdfBytes, []byte("/Subtype /Image")) {
		t.Fatalf("exported PDF missing embedded /Subtype /Image XObject (%d bytes)", len(pdfBytes))
	}

	// 2. Weavon DOCX packages media and references it.
	job.dir = t.TempDir()
	app.exportFormat = weavonexport.FormatDOCX
	docxPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("DOCX plan: %v", err)
	}
	docxTop, err := docxPlan.Write(nil)
	if err != nil {
		t.Fatalf("DOCX write: %v", err)
	}
	docxBytes, err := os.ReadFile(docxTop)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(docxBytes), int64(len(docxBytes)))
	if err != nil {
		t.Fatalf("DOCX zip invalid: %v", err)
	}
	hasMedia := false
	for _, f := range zr.File {
		if strings.HasPrefix(f.Name, "word/media/") {
			hasMedia = true
			break
		}
	}
	if !hasMedia {
		t.Fatalf("exported DOCX missing word/media/ entry")
	}

	// 3. Linked HTML copies assets/ alongside the exported .html file.
	linkedDir := t.TempDir()
	job.dir = linkedDir
	app.exportFormat = weavonexport.FormatHTML
	app.updateExportOptions(weavonexport.FormatHTML, func(o *exportFormatOptions) {
		o.Standalone = true
		o.SelfContained = false
	})
	linkedPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("linked HTML plan: %v", err)
	}
	if _, err := linkedPlan.Write(nil); err != nil {
		t.Fatalf("linked HTML write: %v", err)
	}
	if _, err := os.Stat(filepath.Join(linkedDir, "assets", "hero.png")); err != nil {
		t.Fatalf("linked HTML did not copy assets/hero.png: %v", err)
	}

	// 4. Self-contained HTML embeds data:image/png;base64, directly.
	embedDir := t.TempDir()
	job.dir = embedDir
	app.updateExportOptions(weavonexport.FormatHTML, func(o *exportFormatOptions) {
		o.Standalone = true
		o.SelfContained = true
	})
	embedPlan, err := app.planExportSync(context.Background(), job)
	if err != nil {
		t.Fatalf("self-contained HTML plan: %v", err)
	}
	embedTop, err := embedPlan.Write(nil)
	if err != nil {
		t.Fatalf("self-contained HTML write: %v", err)
	}
	embedBytes, err := os.ReadFile(embedTop)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(embedBytes, []byte("data:image/png;base64,")) {
		t.Fatalf("self-contained HTML missing embedded base64 PNG")
	}
}

func TestWeavonExportPlanConcurrentOptionMutationRace(t *testing.T) {
	if !weavonexport.Available() {
		t.Skip("weavon native library unavailable")
	}
	app, err := NewAppState()
	if err != nil {
		t.Fatal(err)
	}
	app.NewSheet("", shell.Last)
	job, ok := app.exportJob("sheet:" + app.Shell.ActivePage)
	if !ok {
		t.Fatal("exportJob failed")
	}
	job.dir = t.TempDir()
	app.exporting = job

	formats := []weavonexport.Format{
		weavonexport.FormatPDF,
		weavonexport.FormatHTML,
		weavonexport.FormatDOCX,
		weavonexport.FormatLaTeX,
		weavonexport.FormatTypst,
	}
	for i := 0; i < 20; i++ {
		f := formats[i%len(formats)]
		app.setExportFormat(f)
		app.updateExportOptions(f, func(o *exportFormatOptions) {
			o.TOC = i%2 == 0
			o.SelfContained = i%3 == 0
		})
	}
	if job.cancelPlan != nil {
		job.cancelPlan()
	}
}
