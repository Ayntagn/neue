package ui

import (
	"context"
	_ "embed"
	"fmt"
	"html"
	"io"
)

//go:embed workspace_attachment_pdf.js
var workspacePDFModule string

const workspacePDFHeader = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="%s">
<title>PDF</title>
<style>
  html, body { height: 100%%; margin: 0; }
  body { color-scheme: light dark; background: Canvas; color: CanvasText; font: 14px system-ui, sans-serif; }
  #pages { box-sizing: border-box; height: 100%%; overflow: auto; container-type: inline-size; }
  .pdf-page {
    --page-scale: var(--manual-scale, calc(100cqw / var(--spread-width)));
    --display-width: calc(var(--manual-width, var(--page-width)) * var(--page-scale));
    width: var(--display-width);
    aspect-ratio: var(--page-aspect);
    position: relative; margin: calc(9.5 * var(--page-scale)) auto 0; background: white;
    overflow: hidden; box-shadow: 0 1px 3px #0008;
  }
  #pages.zoomed .pdf-page {
    --manual-width: var(--actual-width, var(--page-width));
    margin-inline: max(calc(4 * var(--page-scale)), calc((100%% - var(--display-width)) / 2));
  }
  .pdf-page:first-child { margin-top: calc(4.75 * var(--page-scale)); }
  .pdf-page:last-child { margin-bottom: calc(4.75 * var(--page-scale)); }
  .pdf-page canvas { position: absolute; inset: 0; width: 100%%; height: 100%%; }
  .text-layer {
    position: absolute; inset: 0; text-align: left; line-height: 1;
    transform-origin: 0 0; text-size-adjust: none; -webkit-text-size-adjust: none;
    --min-font-size: 1;
    --scale-round-x: 1px;
    --scale-round-y: 1px;
    --text-scale: calc(var(--total-scale-factor) * var(--min-font-size));
  }
  .text-layer :is(span, br) {
    position: absolute; color: transparent; white-space: pre; cursor: text; transform-origin: 0 0;
  }
  .text-layer span {
    font-size: calc(var(--text-scale) * var(--font-height, 0px));
    transform: rotate(var(--rotate, 0deg)) scaleX(var(--scale-x, 1)) scale(calc(1 / var(--min-font-size)));
  }
  .text-layer[data-main-rotation="90"] { transform: rotate(90deg) translateY(-100%%); }
  .text-layer[data-main-rotation="180"] { transform: rotate(180deg) translate(-100%%, -100%%); }
  .text-layer[data-main-rotation="270"] { transform: rotate(270deg) translateX(-100%%); }
  .text-layer ::selection { background: #2680e76b; }
  #status, #failure { position: absolute; inset: 0; align-content: center; text-align: center; margin: 0; padding: 24px; }
  #status { pointer-events: none; }
  #failure h1 { margin: 0 0 6px; font-size: 18px; }
  #failure p { margin: 0; color: color-mix(in srgb, CanvasText 72%%, Canvas); overflow-wrap: anywhere; }
  #failure p + p { margin-top: 4px; }
</style>
</head>
<body>
<main id="pages" aria-label="PDF pages" tabindex="0" aria-busy="true"%s></main>
<p id="status" role="status">Opening PDF…</p>
<section id="failure" role="alert" hidden>
  <h1>Could not open PDF</h1>
  <p>%s</p>
  <p id="failure-reason">The file may be corrupt or password-protected.</p>
</section>`

func writeWorkspacePDF(w io.Writer, title string, data []byte) error {
	return writeWorkspacePDFPage(context.Background(), w, title, data, 0)
}

func writeWorkspacePDFPage(ctx context.Context, w io.Writer, title string, data []byte, initialPage int) error {
	var startPage string
	if initialPage > 0 {
		startPage = fmt.Sprintf(` data-start-page="%d"`, initialPage)
	}
	if _, err := fmt.Fprintf(w, workspacePDFHeader, pdfContentPolicy(workspacePDFModule), startPage, html.EscapeString(title)); err != nil {
		return err
	}
	if err := writePortablePDFBlobs(ctx, w, data); err != nil {
		return err
	}
	_, err := io.WriteString(w, `<script type="module">`+workspacePDFModule+`</script></body></html>`)
	return err
}
