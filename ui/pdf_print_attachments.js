async function renderPDFPrintAttachments(preview, paperWidth, paperHeight) {
  // Keep both capture boundaries outside the painted image.
  const capturePadding = paperHeight > 2 ? 1 : 0;
  const fitHeight = Math.max(1, paperHeight - 2 * capturePadding);
  const attachmentID = /^cw-print-pdf-\d+$/;
  const payloads = new Map();
  for (const script of document.querySelectorAll('script[type="application/octet-stream"][id]')) {
    if (script.id === "pdf-js" || script.id === "pdf-worker" || attachmentID.test(script.id)) {
      payloads.set(script.id, script);
    }
  }

  function takeBytes(id) {
    const script = payloads.get(id);
    payloads.delete(id);
    const encoded = script.textContent;
    script.remove();
    script.textContent = "";
    if (typeof Uint8Array.fromBase64 === "function") return Uint8Array.fromBase64(encoded);
    const decoded = atob(encoded);
    const bytes = new Uint8Array(decoded.length);
    for (let i = 0; i < decoded.length; i++) bytes[i] = decoded.charCodeAt(i);
    return bytes;
  }

  function moduleURL(id) {
    return URL.createObjectURL(new Blob([takeBytes(id)], { type: "text/javascript" }));
  }

  const attachments = new Map();
  for (const span of preview.querySelectorAll("span[data-cw-print-pdf]")) {
    const id = span.dataset.cwPrintPdf;
    const number = Number(span.dataset.pdfPage);
    if (!attachmentID.test(id) || !payloads.has(id) || !Number.isSafeInteger(number) || number < 1) continue;
    if (!attachments.has(id)) attachments.set(id, new Map());
    const pages = attachments.get(id);
    if (!pages.has(number)) pages.set(number, []);
    pages.get(number).push(span);
  }

  const images = new Set();
  let closed = false;
  let task;

  async function closeDocument() {
    const loadingTask = task;
    task = undefined;
    await loadingTask?.destroy().catch(() => {});
  }

  async function encodePage(canvas, rows) {
    if (rows === canvas.height) return new Promise(resolve => canvas.toBlob(resolve, "image/png"));
    const crop = document.createElement("canvas");
    crop.width = canvas.width;
    crop.height = rows;
    try {
      crop.getContext("2d").drawImage(canvas, 0, 0);
      return await new Promise(resolve => crop.toBlob(resolve, "image/png"));
    } finally {
      crop.width = crop.height = 0;
    }
  }

  async function mountPage(pdf, number, spans) {
    const page = await pdf.getPage(number);
    const canvas = document.createElement("canvas");
    const rasters = new Map();
    const used = new Set();
    try {
      const { width, height } = page.getViewport({ scale: 1 });
      const fit = Math.min(paperWidth / width, fitHeight / height);
      if (!(width > 0 && height > 0 && fit > 0 && Number.isFinite(fit))) return;
      const displayWidth = width * fit;
      const fullHeight = height * fit;
      // Use up to 288 PPI at the printed size and cap the canvas at 2048² pixels.
      const maxSide = 2048;
      const viewport = page.getViewport({ scale: Math.min(fit * 4, maxSide / Math.max(width, height)) });
      canvas.width = Math.min(maxSide, Math.max(1, Math.ceil(viewport.width)));
      canvas.height = Math.min(maxSide, Math.max(1, Math.ceil(viewport.height)));
      await page.render({ canvas, viewport, intent: "print", background: "#fff" }).promise;
      for (const span of spans) {
        if (closed) break;
        const limit = Number(span.dataset.pdfHeight);
        const visibleHeight = Number.isFinite(limit) && limit > 0 ? Math.min(limit, fullHeight) : fullHeight;
        // The overflow clip alone still lets the GTK print surface paginate
        // for the whole bitmap. Give print the exact visible image.
        const rows = Math.max(1, Math.ceil(canvas.height * (visibleHeight / fullHeight)));
        if (!rasters.has(rows)) {
          const png = await encodePage(canvas, rows);
          rasters.set(rows, png && !closed ? URL.createObjectURL(png) : "");
        }
        const url = rasters.get(rows);
        if (!url || closed) continue;
        const image = new Image();
        image.alt = span.textContent;
        Object.assign(image.style, {
          display: "block", maxWidth: "100%", height: "auto",
          width: displayWidth + "px", aspectRatio: displayWidth + " / " + visibleHeight,
        });
        image.src = url;
        try {
          await image.decode();
        } catch (_) {
          continue;
        }
        if (closed) break;
        span.style.display = "block";
        span.style.breakInside = "avoid";
        span.style.paddingTop = capturePadding + "px";
        span.style.paddingBottom = capturePadding + "px";
        span.replaceChildren(image);
        used.add(url);
      }
    } finally {
      canvas.width = canvas.height = 0;
      for (const url of rasters.values()) {
        if (!url) continue;
        if (used.has(url) && !closed) images.add(url);
        else URL.revokeObjectURL(url);
      }
      page.cleanup();
    }
  }

  let apiURL, workerURL;
  try {
    if (!attachments.size || !(paperWidth > 0 && paperHeight > 0)) return;
    window.addEventListener("pagehide", () => {
      closed = true;
      void closeDocument();
      for (const url of images) URL.revokeObjectURL(url);
      images.clear();
    }, { once: true });

    apiURL = moduleURL("pdf-js");
    workerURL = moduleURL("pdf-worker");
    // Register the bundled worker for PDF.js's file-origin loopback transport.
    await import(workerURL);
    const pdfjs = await import(apiURL);
    for (const [id, pages] of attachments) {
      if (closed) break;
      try {
        task = pdfjs.getDocument({ data: takeBytes(id), useWasm: false, useWorkerFetch: false,
          disableWorkerRendering: true, enableHWA: false, isEvalSupported: false });
        const pdf = await task.promise;
        for (const [number, spans] of pages) {
          if (closed) break;
          if (number <= pdf.numPages) await mountPage(pdf, number, spans).catch(() => {});
        }
      } catch (_) {
        // This attachment keeps its existing label when the PDF cannot open.
      } finally {
        await closeDocument();
      }
    }
  } catch (_) {
    // Keep the labels if PDF.js cannot load in the export WebView.
  } finally {
    if (apiURL) URL.revokeObjectURL(apiURL);
    if (workerURL) URL.revokeObjectURL(workerURL);
    for (const script of payloads.values()) script.remove();
    payloads.clear();
  }
}
