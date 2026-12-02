package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"runtime"
	"time"

	"cyberwriter/internal/core/exportdoc"
	"github.com/egoist/mygo"
)

const pdfMaximumViewportHeight = 100000

// WebKitGTK 2.52 PrintContext uses a 1.25 minimum shrink factor. Use the
// same CSS zoom during measurement and capture so text rounding is identical.
const pdfGTKPrintZoom = 1.25

type pdfGeometry struct {
	Height    float64
	Manual    []float64
	Ordinary  []float64
	Links     []pdfLink
	KeepWhole []exportdoc.PDFPageBlock
}

type pdfLink struct {
	URL         string    `json:"url,omitempty"`
	Destination []float64 `json:"destination,omitempty"`
	Rect        []float64 `json:"rect"`
}

// EV-UI-132: markers occupy zero height in the capture document. Collect cut
// coordinates before the final resize, using screen media.
const pdfMeasureGeometry = `
document.head.appendChild(Object.assign(document.createElement("style"), {
  id: "pdf-capture-markers",
  textContent: ".page-break, div[style*='page-break-after'] {"
    + "height:0!important;max-height:0!important;margin:0!important;padding:0!important;"
    + "border:0!important;overflow:hidden!important;visibility:hidden!important;break-after:auto!important;}"
}));
await document.fonts.ready;
let bottom = 0;
for (const block of document.querySelectorAll("body > *, article.markdown-body > *")) {
  const bounds = block.getBoundingClientRect();
  if (bounds.height > 0) bottom = Math.max(bottom, bounds.bottom + scrollY);
}
const height = Math.max(1, Math.ceil(bottom || document.body.getBoundingClientRect().height) + 1);
const manual = new Set();
for (const block of document.querySelectorAll(".page-break, div[style*='page-break-after']")) {
  manual.add(Math.round(block.getBoundingClientRect().top + scrollY));
}
const ordinary = new Set();
for (const block of document.querySelectorAll("h1,h2,h3,h4,h5,h6,p,pre,blockquote,table,ul,ol,hr,.markdown-body > *")) {
  const {top, bottom} = block.getBoundingClientRect();
  if (top + scrollY > 0) ordinary.add(Math.round(top + scrollY));
  ordinary.add(Math.round(bottom + scrollY));
}
const keepWhole = Array.from(document.querySelectorAll("span[data-cw-print-pdf] > img"), image => {
  const {top, bottom} = image.parentElement.getBoundingClientRect();
  return {top: top + scrollY, bottom: bottom + scrollY};
});
return JSON.stringify({height, manual: [...manual], ordinary: [...ordinary], keepWhole});
`

const pdfMeasureLinks = `
await new Promise(resolve => setTimeout(resolve, 100));
await document.fonts.ready;
const links = [];
const destinations = new Map();
for (const anchor of document.querySelectorAll("article a[href]")) {
  const url = anchor.getAttribute("href");
  let target;
  if (url.startsWith("#")) {
    if (!destinations.has(url)) {
      let element;
      try { element = document.getElementById(decodeURIComponent(url.slice(1))); } catch (_) {}
      if (element) {
        const bounds = element.getBoundingClientRect();
        target = [bounds.left + scrollX, bounds.top + scrollY];
      }
      destinations.set(url, target);
    } else {
      target = destinations.get(url);
    }
    if (!target) continue;
  }
  for (const box of anchor.getClientRects()) {
    if (box.width > 0 && box.height > 0)
      links.push({url, destination: target, rect: [box.left + scrollX, box.top + scrollY, box.right + scrollX, box.bottom + scrollY]});
  }
}
return JSON.stringify(links);
`

// An unmapped WebKitGTK window can report a 0px viewport even after resize.
// Give its screen layout the paper's content width before preparing the page.
func setHiddenPDFLayoutWidth(ctx context.Context, page *mygo.Page, width int) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := evalPDFScript(ctx, page, fmt.Sprintf(`
if (innerWidth === 0) {
  const style = document.createElement("style");
  style.textContent = "@media screen { html { width: %dpx !important; } }";
  document.head.appendChild(style);
}
return true;
`, width))
	if err != nil {
		return fmt.Errorf("prepare PDF layout width: %w", err)
	}
	return nil
}

func measurePDFGeometry(ctx context.Context, window *mygo.Window, width, paperContentHeight int) (pdfGeometry, error) {
	if err := ctx.Err(); err != nil {
		return pdfGeometry{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	page := window.Page()
	var geometry pdfGeometry
	if runtime.GOOS == "linux" {
		if err := setPDFGTKMeasurementZoom(ctx, page, width); err != nil {
			return geometry, fmt.Errorf("prepare PDF measurement: %w", err)
		}
	}
	if err := decodePDFScript(ctx, page, pdfMeasureGeometry, &geometry); err != nil {
		return geometry, fmt.Errorf("measure PDF content: %w", err)
	}
	if geometry.Height <= 0 || math.IsNaN(geometry.Height) || math.IsInf(geometry.Height, 0) {
		return geometry, errors.New("the WebView reported an invalid PDF height")
	}
	if err := ctx.Err(); err != nil {
		return geometry, err
	}
	if runtime.GOOS != "linux" {
		window.SetContentSize(width, max(paperContentHeight, int(min(geometry.Height, pdfMaximumViewportHeight))))
	}
	if err := decodePDFScript(ctx, page, pdfMeasureLinks, &geometry.Links); err != nil {
		return geometry, fmt.Errorf("measure PDF links: %w", err)
	}
	if runtime.GOOS == "linux" {
		geometry.normalizeGTKPoints()
	}
	links := geometry.Links[:0]
	for _, link := range geometry.Links {
		if len(link.Destination) == 2 {
			link.URL = ""
		} else if link.URL = previewExternalURL(link.URL); link.URL == "" {
			continue
		}
		links = append(links, link)
	}
	geometry.Links = links
	return geometry, nil
}

func setPDFGTKMeasurementZoom(ctx context.Context, page *mygo.Page, width int) error {
	_, err := evalPDFScript(ctx, page, fmt.Sprintf(`
document.head.appendChild(Object.assign(document.createElement("style"), {
  media: "screen",
  textContent: "html { width: %dpx !important; zoom: %g !important; }"
}));
await document.fonts.ready;
const article = document.querySelector("article.markdown-body");
const paperRight = document.documentElement.getBoundingClientRect().right;
const contentRight = Math.min(paperRight, article.getBoundingClientRect().right);
for (const table of article.querySelectorAll("table")) {
  const parentRight = Math.min(contentRight, table.parentElement.getBoundingClientRect().right);
  let box = table.getBoundingClientRect();
  if (box.right <= parentRight || parentRight - box.left <= 2) continue;
  let zoom = Number.parseFloat(getComputedStyle(table).zoom) || 1;
  // A wide table can make WebKit shrink the entire print, invalidating
  // every measured cut and link. Fit the table before measuring the page.
  for (let attempt = 0; attempt < 4 && box.right > parentRight; attempt++) {
    const available = parentRight - box.left - 1;
    if (available <= 0 || box.width <= 0) break;
    zoom *= available / box.width;
    table.style.setProperty("zoom", String(zoom), "important");
    box = table.getBoundingClientRect();
  }
}`, width, pdfGTKPrintZoom))
	return err
}

func (geometry *pdfGeometry) normalizeGTKPoints() {
	geometry.Height = math.Ceil(geometry.Height / pdfGTKPrintZoom)
	for index := range geometry.KeepWhole {
		block := &geometry.KeepWhole[index]
		block.Top /= pdfGTKPrintZoom
		block.Bottom /= pdfGTKPrintZoom
	}
	for _, points := range [][]float64{geometry.Manual, geometry.Ordinary} {
		for i := range points {
			points[i] /= pdfGTKPrintZoom
		}
	}
	for _, link := range geometry.Links {
		for _, points := range [][]float64{link.Rect, link.Destination} {
			for i := range points {
				points[i] /= pdfGTKPrintZoom
			}
		}
	}
}

func decodePDFScript(ctx context.Context, page *mygo.Page, script string, result any) error {
	value, err := evalPDFScript(ctx, page, script)
	if err != nil {
		return err
	}
	encoded, ok := value.(string)
	if !ok {
		return fmt.Errorf("unexpected WebView result %T", value)
	}
	return json.Unmarshal([]byte(encoded), result)
}
