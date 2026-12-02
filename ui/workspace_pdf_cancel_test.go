package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestPDFViewerInvalidatesPendingGenerationForEachRequest(t *testing.T) {
	var viewer pdfViewer
	win := new(mygo.Window)
	t.Cleanup(viewer.clear)
	first := exportDocument{source: "first"}
	viewer.request(win, first)
	firstGeneration, firstTimer := viewer.generation, viewer.debounce
	viewer.request(win, exportDocument{source: "second"})
	viewer.request(win, first)
	if viewer.generation == firstGeneration {
		t.Error("the first request can still publish after the same document is requested again")
	}
	if firstTimer.Stop() {
		t.Error("the first request still has a pending render timer")
	}
}

func TestPDFViewerCancelsActiveRender(t *testing.T) {
	for _, test := range []struct {
		name string
		stop func(*workspacePDFPreview)
	}{
		{"replacement", func(p *workspacePDFPreview) {
			p.viewer.request(new(mygo.Window), exportDocument{source: "replacement"})
		}},
		{"refresh", func(p *workspacePDFPreview) { p.viewer.reload(nil) }},
		{"refresh cached", func(p *workspacePDFPreview) {
			p.viewer.payload = []byte("cached PDF")
			p.viewer.reload(nil)
		}},
		{"hide", func(p *workspacePDFPreview) { p.viewer.pauseRender() }},
		{"disable", (*workspacePDFPreview).disable},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := workspacePDFPreview{enabled: true, viewer: pdfViewer{renderCancel: cancel}}
			t.Cleanup(p.viewer.clear)
			test.stop(&p)
			if !errors.Is(ctx.Err(), context.Canceled) {
				t.Error("the previous render remains active")
			}
		})
	}
}

func TestPDFLoadWaitReturnsWhenGenerationIsCanceled(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- waitForPDFLoad(ctx, make(chan error)) }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("waiting for the PDF load returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("the PDF load wait outlived the render context")
	}
}

func TestCanceledPDFGenerationSkipsNativeWork(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	doc := exportDocument{source: "# Pending PDF"}
	if _, err := generateExportPDFWithFigures(ctx, nil, doc, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF generation returned %v", err)
	}
	if err := writePDFPrintDocument(ctx, "", "", pdfPrintAttachments{}); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF staging returned %v", err)
	}
	if err := preparePDFPage(ctx, nil, "", doc); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF page preparation returned %v", err)
	}
	if _, err := measurePDFGeometry(ctx, nil, 90, 100); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF geometry returned %v", err)
	}
	if _, err := capturePDFContent(ctx, nil, 90, 100, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF capture returned %v", err)
	}
	if _, err := composePDF(ctx, nil, pdfComposition{}, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("PDF composition returned %v", err)
	}
	if _, err := printPDFPage(ctx, nil, mygo.PDFOptions{}); !errors.Is(err, context.Canceled) {
		t.Errorf("system PDF printing returned %v", err)
	}
}
