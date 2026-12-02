//go:build !darwin

package ui

import (
	"context"
	"runtime"
	"strconv"
	"time"

	"github.com/egoist/mygo"
)

const pdfInitialViewportHeight = 0

func capturePDFContent(window *mygo.Window, width, height float64, _ []pdfPageSlice) ([]pdfSource, error) {
	page := window.Page()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// Match the measured screen layout in points. WebKitGTK needs a different
	// scale and more paper slack to keep the capture on one page (EV-MYGO-381).
	rules, extraHeight := "zoom: 1.333333333333 !important;", 12.0
	if runtime.GOOS == "linux" {
		rules = "width: " + strconv.FormatFloat(width, 'f', -1, 64) + "px !important; " +
			"zoom: " + strconv.FormatFloat(pdfGTKPrintZoom, 'f', -1, 64) + " !important;"
		extraHeight = 64
	}
	if _, err := page.EvalContext(ctx, `
document.head.appendChild(Object.assign(document.createElement("style"), {
  id: "pdf-long-print", media: "print",
  textContent: "html { `+rules+` }"
}));`); err != nil {
		return nil, err
	}
	data, err := printPDFPage(page, mygo.PDFOptions{
		PageSize:   mygo.PageSize{Width: width / 72, Height: (height + extraHeight) / 72},
		Background: true,
		Margins:    &mygo.Margins{},
	})
	if err != nil {
		return nil, err
	}
	return []pdfSource{{Height: height, Data: data}}, nil
}
