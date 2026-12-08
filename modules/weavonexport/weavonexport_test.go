package weavonexport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"
)

const richMarkdown = `---
title: Architecture Notes
author: Incipit Team
tags:
  - design
  - weavon
---

# Architecture Overview

Welcome to **Incipit** — 现代 Markdown 写作与排版工具。中文排版与数学公式测试。

## Inline & Display Math

Euler's identity $e^{i\pi} + 1 = 0$ and mass-energy equivalence:

$$
E = mc^2 \quad \text{and} \quad \int_0^\infty e^{-x^2}\,dx = \frac{\sqrt{\pi}}{2}
$$

## Feature Matrix

| Format | Kind | Notes |
| --- | --- | --- |
| PDF | Binary | Embedded Weavon 1.7 engine |
| HTML | Text | Standalone & self-contained |
| DOCX | Binary | Word OOXML archive |

## Embedded Media & Code

<img src="diagram.png" width="50%" align="left" alt="Pipeline Diagram">

` + "```go\nfunc main() {\n\tprintln(\"hello weavon\")\n}\n```" + `

## Conclusion

- Fast Rust pipeline
- Sandboxed execution
- 支持多语言与 Unicode 字符
`

func TestEngineAvailabilityAndFormats(t *testing.T) {
	if !Available() {
		t.Fatal("expected native libWeavonexport to be available")
	}
	ver := Version()
	if ver == "" {
		t.Fatal("expected non-empty Weavon version")
	}
	t.Logf("weavon version = %s", ver)

	formats, err := ListOutputFormats()
	if err != nil {
		t.Fatalf("ListOutputFormats: %v", err)
	}
	want := []Format{
		FormatMarkdown, FormatPDF, FormatHTML, FormatDOCX, FormatEPUB,
		FormatLaTeX, FormatTypst, FormatODT, FormatRTF, FormatPPTX,
		FormatRST, FormatOrg, FormatAsciiDoc, FormatMediaWiki, FormatJSON,
	}
	have := make(map[string]bool, len(formats))
	for _, f := range formats {
		have[f] = true
	}
	for _, w := range want {
		if !have[string(w)] {
			t.Errorf("expected output format %q in ListOutputFormats (%v)", w, formats)
		}
	}
}

func TestConvertRichMarkdownAllFormats(t *testing.T) {
	if !Available() {
		t.Skip("native library unavailable")
	}

	cases := []struct {
		name  string
		fmt   Format
		opts  Options
		check func(t *testing.T, res Result)
	}{
		{
			name: "PDF",
			fmt:  FormatPDF,
			opts: Options{TOC: true, TOCDepth: 3, PageSize: "a4", Title: "Rich Architecture"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte("%PDF-")) {
					t.Fatalf("expected %%PDF- header, got %q", res.Data[:min(16, len(res.Data))])
				}
				if res.Pages < 1 {
					t.Fatalf("expected Pages >= 1, got %d", res.Pages)
				}
				if res.Format != "pdf" || res.EngineVersion == "" {
					t.Fatalf("unexpected metadata: format=%q version=%q", res.Format, res.EngineVersion)
				}
			},
		},
		{
			name: "HTML",
			fmt:  FormatHTML,
			opts: Options{Standalone: true, SelfContained: true, TOC: true, Title: "Rich HTML"},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "<!DOCTYPE html>") {
					t.Fatalf("expected <!DOCTYPE html> in standalone HTML")
				}
				if !strings.Contains(s, `id="TOC"`) {
					t.Fatalf("expected TOC nav in standalone HTML")
				}
				if !strings.Contains(s, "<svg") {
					t.Fatalf("expected inline SVG math for self-contained HTML")
				}
				if !strings.Contains(s, "中文排版与数学公式测试") {
					t.Fatalf("expected CJK text preserved in HTML")
				}
				if !strings.Contains(s, "weavon") {
					t.Fatalf("expected weavon generator tag in HTML")
				}
			},
		},
		{
			name: "DOCX",
			fmt:  FormatDOCX,
			opts: Options{TOC: true, Title: "Rich DOCX"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte("PK")) {
					t.Fatalf("expected ZIP/PK header for DOCX, got %x", res.Data[:min(8, len(res.Data))])
				}
			},
		},
		{
			name: "EPUB",
			fmt:  FormatEPUB,
			opts: Options{Standalone: true, TOC: true, Title: "Rich EPUB"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte("PK")) {
					t.Fatalf("expected ZIP/PK header for EPUB, got %x", res.Data[:min(8, len(res.Data))])
				}
			},
		},
		{
			name: "LaTeX",
			fmt:  FormatLaTeX,
			opts: Options{Standalone: true, PageSize: "a4", Title: "Rich LaTeX"},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, `\documentclass`) {
					t.Fatalf("expected \\documentclass in standalone LaTeX")
				}
				if !strings.Contains(s, "中文排版与数学公式测试") {
					t.Fatalf("expected CJK text preserved in LaTeX")
				}
			},
		},
		{
			name: "Typst",
			fmt:  FormatTypst,
			opts: Options{Standalone: true, Title: "Rich Typst"},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "Architecture Overview") || !strings.Contains(s, "中文排版与数学公式测试") {
					t.Fatalf("unexpected Typst output: %q", s[:min(200, len(s))])
				}
			},
		},
		{
			name: "ODT",
			fmt:  FormatODT,
			opts: Options{Title: "Rich ODT"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte("PK")) {
					t.Fatalf("expected ZIP/PK header for ODT, got %x", res.Data[:min(8, len(res.Data))])
				}
			},
		},
		{
			name: "RTF",
			fmt:  FormatRTF,
			opts: Options{Standalone: true, Title: "Rich RTF"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte(`{\rtf`)) {
					t.Fatalf("expected {\\rtf header, got %q", res.Data[:min(16, len(res.Data))])
				}
			},
		},
		{
			name: "PPTX",
			fmt:  FormatPPTX,
			opts: Options{Title: "Rich PPTX"},
			check: func(t *testing.T, res Result) {
				if !bytes.HasPrefix(res.Data, []byte("PK")) {
					t.Fatalf("expected ZIP/PK header for PPTX, got %x", res.Data[:min(8, len(res.Data))])
				}
			},
		},
		{
			name: "RST",
			fmt:  FormatRST,
			opts: Options{},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "Architecture Overview") || !strings.Contains(s, "中文排版与数学公式测试") {
					t.Fatalf("unexpected RST output: %q", s[:min(200, len(s))])
				}
			},
		},
		{
			name: "Org",
			fmt:  FormatOrg,
			opts: Options{},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "* Architecture Overview") {
					t.Fatalf("expected Org heading in output: %q", s[:min(200, len(s))])
				}
			},
		},
		{
			name: "AsciiDoc",
			fmt:  FormatAsciiDoc,
			opts: Options{},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "Architecture Overview") {
					t.Fatalf("unexpected AsciiDoc output: %q", s[:min(200, len(s))])
				}
			},
		},
		{
			name: "MediaWiki",
			fmt:  FormatMediaWiki,
			opts: Options{},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if !strings.Contains(s, "= Architecture Overview =") {
					t.Fatalf("expected MediaWiki heading in output: %q", s[:min(200, len(s))])
				}
			},
		},
		{
			name: "JSON",
			fmt:  FormatJSON,
			opts: Options{},
			check: func(t *testing.T, res Result) {
				var doc map[string]any
				if err := json.Unmarshal(res.Data, &doc); err != nil {
					t.Fatalf("invalid JSON AST: %v", err)
				}
				if _, ok := doc["pandoc-api-version"]; !ok {
					t.Fatalf("missing pandoc-api-version in JSON AST")
				}
				if _, ok := doc["blocks"]; !ok {
					t.Fatalf("missing blocks in JSON AST")
				}
			},
		},
		{
			name: "Markdown",
			fmt:  FormatMarkdown,
			opts: Options{StripFrontMatter: true},
			check: func(t *testing.T, res Result) {
				s := string(res.Data)
				if strings.Contains(s, "author: Incipit Team") {
					t.Fatalf("expected front matter stripped when StripFrontMatter=true")
				}
				if !strings.Contains(s, "Architecture Overview") {
					t.Fatalf("expected body preserved in Markdown round-trip")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			res, err := ConvertMarkdown([]byte(richMarkdown), tc.fmt, tc.opts)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("ConvertMarkdown(%s): %v", tc.fmt, err)
			}
			if len(res.Data) == 0 {
				t.Fatalf("empty output for %s", tc.fmt)
			}
			tc.check(t, res)
			t.Logf("%-10s %6d bytes  pages=%d  latency=%s", tc.name, len(res.Data), res.Pages, elapsed)
		})
	}
}

func TestValidationAndCancellation(t *testing.T) {
	if !Available() {
		t.Skip("native library unavailable")
	}

	if _, err := ConvertMarkdown([]byte("# Hi"), Format("nonexistent_fmt"), Options{}); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("unknown format err = %v, want ErrInvalidArg", err)
	}
	if _, err := ConvertMarkdown([]byte("# Hi"), FormatPDF, Options{PageSize: "not-a-page"}); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("invalid page size err = %v, want ErrInvalidArg", err)
	}
	if _, err := ConvertMarkdown([]byte("# Hi"), FormatHTML, Options{MathMethod: "bogus"}); !errors.Is(err, ErrInvalidArg) {
		t.Fatalf("invalid math method err = %v, want ErrInvalidArg", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ConvertMarkdownWithContext(ctx, []byte(richMarkdown), FormatHTML, Options{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled context err = %v, want context.Canceled", err)
	}

	// Normal ConvertMarkdownWithContext succeeds with deadline.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel2()
	res, err := ConvertMarkdownWithContext(ctx2, []byte(richMarkdown), FormatHTML, Options{Standalone: true})
	if err != nil {
		t.Fatalf("ConvertMarkdownWithContext: %v", err)
	}
	if !strings.Contains(string(res.Data), "<!DOCTYPE html>") {
		t.Fatalf("expected HTML output")
	}
}

func TestConcurrentConversions(t *testing.T) {
	if !Available() {
		t.Skip("native library unavailable")
	}

	formats := []Format{FormatHTML, FormatPDF, FormatDOCX, FormatLaTeX, FormatTypst, FormatJSON}
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		f := formats[i%len(formats)]
		wg.Add(1)
		go func(target Format) {
			defer wg.Done()
			res, err := ConvertMarkdownWithContext(context.Background(), []byte(richMarkdown), target, Options{Standalone: true})
			if err != nil {
				t.Errorf("concurrent convert %s failed: %v", target, err)
				return
			}
			if len(res.Data) == 0 {
				t.Errorf("concurrent convert %s returned empty data", target)
			}
		}(f)
	}
	wg.Wait()
}

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.SetRGBA(x, y, color.RGBA{R: 0x33, G: 0x66, B: 0xcc, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestConvertLocalAssetsEmbedded(t *testing.T) {
	if !Available() {
		t.Skip("native library unavailable")
	}

	pngData := testPNGBytes(t)
	assets := []Asset{{Path: "assets/hero.png", MIME: "image/png", Data: pngData}}

	docs := []struct {
		name string
		md   string
	}{
		{
			name: "MarkdownAndHTMLImg",
			md: "# Asset Test\n\n![Hero Alt](assets/hero.png)\n\n" +
				"<img src=\"assets/hero.png\" width=\"50%\" align=\"left\">\n",
		},
		{
			name: "HTMLImgOnly",
			md: "# HTML Image Only\n\n" +
				"<img src=\"assets/hero.png\" width=\"50%\" align=\"left\" alt=\"Hero HTML\">\n",
		},
	}

	for _, doc := range docs {
		t.Run(doc.name, func(t *testing.T) {
			md := []byte(doc.md)

			// PDF: must contain /Subtype /Image XObject.
			pdfRes, err := ConvertMarkdown(md, FormatPDF, Options{Assets: assets})
			if err != nil {
				t.Fatalf("PDF convert: %v", err)
			}
			if !bytes.Contains(pdfRes.Data, []byte("/Subtype /Image")) {
				t.Fatalf("PDF output missing embedded /Subtype /Image XObject")
			}

			// DOCX: ZIP must contain word/media/* AND word/document.xml referencing blip & drawing.
			docxRes, err := ConvertMarkdown(md, FormatDOCX, Options{Assets: assets})
			if err != nil {
				t.Fatalf("DOCX convert: %v", err)
			}
			zr, err := zip.NewReader(bytes.NewReader(docxRes.Data), int64(len(docxRes.Data)))
			if err != nil {
				t.Fatalf("DOCX zip.NewReader: %v", err)
			}
			var hasMedia, hasDrawing, hasBlip bool
			for _, f := range zr.File {
				if strings.HasPrefix(f.Name, "word/media/") {
					hasMedia = true
				}
				if f.Name == "word/document.xml" {
					rc, err := f.Open()
					if err != nil {
						t.Fatalf("open word/document.xml: %v", err)
					}
					xmlBytes, _ := io.ReadAll(rc)
					_ = rc.Close()
					xmlStr := string(xmlBytes)
					hasDrawing = strings.Contains(xmlStr, "drawing")
					hasBlip = strings.Contains(xmlStr, "blip")
				}
			}
			if !hasMedia || !hasDrawing || !hasBlip {
				t.Fatalf("DOCX missing embedded image: media=%v drawing=%v blip=%v", hasMedia, hasDrawing, hasBlip)
			}

			// EPUB: ZIP must contain the packaged PNG image file.
			epubRes, err := ConvertMarkdown(md, FormatEPUB, Options{Standalone: true, Assets: assets})
			if err != nil {
				t.Fatalf("EPUB convert: %v", err)
			}
			ezr, err := zip.NewReader(bytes.NewReader(epubRes.Data), int64(len(epubRes.Data)))
			if err != nil {
				t.Fatalf("EPUB zip.NewReader: %v", err)
			}
			var hasEpubPNG bool
			for _, f := range ezr.File {
				if strings.HasSuffix(strings.ToLower(f.Name), ".png") {
					rc, err := f.Open()
					if err != nil {
						t.Fatalf("open EPUB entry %s: %v", f.Name, err)
					}
					data, _ := io.ReadAll(rc)
					_ = rc.Close()
					if bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
						hasEpubPNG = true
					}
				}
			}
			if !hasEpubPNG {
				t.Fatalf("EPUB output missing packaged PNG image entry")
			}

			// Self-contained HTML: must embed as data:image/png;base64,.
			htmlRes, err := ConvertMarkdown(md, FormatHTML, Options{
				Standalone:    true,
				SelfContained: true,
				Assets:        assets,
			})
			if err != nil {
				t.Fatalf("HTML convert: %v", err)
			}
			htmlStr := string(htmlRes.Data)
			if !strings.Contains(htmlStr, "data:image/png;base64,") {
				t.Fatalf("Self-contained HTML missing data:image/png;base64, URI")
			}
			if strings.Contains(htmlStr, `src="assets/hero.png"`) {
				t.Fatalf("Self-contained HTML still contains unembedded src=\"assets/hero.png\"")
			}
		})
	}
}

func TestCancelSessionStress(t *testing.T) {
	if !Available() {
		t.Skip("native library unavailable")
	}

	formats := []Format{FormatPDF, FormatHTML, FormatDOCX, FormatEPUB}
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			timeout := time.Duration(rand.IntN(6)) * time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), timeout)
			defer cancel()

			target := formats[idx%len(formats)]
			res, err := ConvertMarkdownWithContext(ctx, []byte(richMarkdown), target, Options{
				Standalone: true,
			})
			if err != nil {
				if errors.Is(err, context.DeadlineExceeded) ||
					errors.Is(err, context.Canceled) ||
					errors.Is(err, ErrCancelled) ||
					errors.Is(err, ErrTimeout) {
					return
				}
				t.Errorf("stress[%d] %s unexpected error: %v", idx, target, err)
				return
			}
			if len(res.Data) == 0 {
				t.Errorf("stress[%d] %s returned empty data without error", idx, target)
			}
		}(i)
	}
	wg.Wait()
}
