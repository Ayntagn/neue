const pages = document.getElementById("pages");
const initialPage = Number(pages.dataset.startPage);
const status = document.getElementById("status");
const failure = document.getElementById("failure");
const drawings = new Map();
const maxCanvasPixels = 16_777_216;
const maxCanvasSide = 4096;
const maxPageRenders = 2;
const zoomStep = 2 ** 0.25;
let pdfTask;
let pdf;
let pdfjs;
let sizeObserver;
let renderTimer;
let rendersInFlight = 0;
let canvasPixels = 0;
let fitSpreadWidth;
let manualScale = null;
let closed = false;

function takeBytes(id) {
  const element = document.getElementById(id);
  const encoded = element.textContent;
  element.remove();
  if (typeof Uint8Array.fromBase64 === "function") return Uint8Array.fromBase64(encoded);
  const decoded = atob(encoded);
  const bytes = new Uint8Array(decoded.length);
  for (let i = 0; i < decoded.length; i++) bytes[i] = decoded.charCodeAt(i);
  return bytes;
}

async function importBundledModule(id) {
  const url = URL.createObjectURL(new Blob([takeBytes(id)], { type: "text/javascript" }));
  try {
    return await import(url);
  } finally {
    URL.revokeObjectURL(url);
  }
}

function releaseCanvas(drawing) {
  if (!drawing.canvas) return;
  drawing.canvas.width = drawing.canvas.height = 0;
  canvasPixels -= drawing.pixels;
  drawing.canvas = null;
  drawing.pixels = 0;
}

function clearPage(element, drawing) {
  drawings.delete(element);
  drawing.task?.cancel();
  drawing.text?.cancel();
  releaseCanvas(drawing);
  element.replaceChildren();
}

function canvasSize(width, height, pixelLimit) {
  const scale = Math.min(window.devicePixelRatio || 1, maxCanvasSide / width, maxCanvasSide / height,
    Math.sqrt(pixelLimit / width / height));
  // Keep very thin pages within the budget when one side rounds up to one pixel.
  const pixelsWide = Math.max(1, Math.min(pixelLimit, Math.floor(width * scale)));
  const pixelsHigh = Math.max(1, Math.min(Math.floor(pixelLimit / pixelsWide), Math.floor(height * scale)));
  return [pixelsWide, pixelsHigh];
}

function viewportPages() {
  const height = pages.clientHeight;
  if (!height) return [];
  const { top, left } = pages.getBoundingClientRect();
  const bottom = top + height;
  const right = left + pages.clientWidth;
  const center = top + height / 2;
  const margin = height * 0.4;
  // Page sections stay in document order, including after zoom and resize.
  let start = 0;
  let end = pages.children.length;
  while (start < end) {
    const middle = (start + end) >>> 1;
    if (pages.children[middle].getBoundingClientRect().bottom <= top - margin) start = middle + 1;
    else end = middle;
  }
  const nearby = [];
  for (let index = start; index < pages.children.length; index++) {
    const element = pages.children[index];
    const rect = element.getBoundingClientRect();
    if (rect.top >= bottom + margin) break;
    if (!(rect.width > 0 && rect.height > 0) || rect.right <= left || rect.left >= right) continue;
    nearby.push({ element, rect, visible: rect.bottom > top && rect.top < bottom,
      distance: Math.max(top - rect.bottom, rect.top - bottom, 0),
      centerDistance: Math.max(rect.top - center, center - rect.bottom, 0),
    });
  }
  return nearby.sort((a, b) => Number(b.visible) - Number(a.visible) ||
    a.distance - b.distance || a.centerDistance - b.centerDistance);
}

function planPageRenders() {
  const nearby = viewportPages();
  let visiblePixels = 0;
  for (const target of nearby) {
    const [width, height] = canvasSize(target.rect.width, target.rect.height, maxCanvasPixels);
    target.pixels = width * height;
    if (target.visible) visiblePixels += target.pixels;
  }
  const plan = new Map();
  const visibleShare = Math.min(1, maxCanvasPixels / visiblePixels);
  let remaining = maxCanvasPixels;
  for (const target of nearby) {
    if (!remaining) break;
    // Reserve space for visible pages before scheduling nearby preloads.
    if (target.visible && visibleShare < 1) {
      target.pixels = Math.min(remaining, Math.max(1, Math.floor(target.pixels * visibleShare)));
    }
    if (target.pixels > remaining) continue;
    remaining -= target.pixels;
    plan.set(target.element, target);
  }
  return plan;
}

function needsLargerCanvas(drawing, target) {
  if (!target.visible || !drawing.canvas || target.pixels <= drawing.pixelLimit) return false;
  const { width, height } = drawing.viewport;
  const [pixelsWide, pixelsHigh] = canvasSize(width, height, target.pixels);
  return pixelsWide > drawing.canvas.width || pixelsHigh > drawing.canvas.height;
}

function reconcilePageRenders() {
  if (closed) return;
  const plan = planPageRenders();
  for (const [element, drawing] of drawings) {
    const target = plan.get(element);
    if (!target || drawing.width !== target.rect.width || drawing.height !== target.rect.height ||
        drawing.pixels > target.pixels || needsLargerCanvas(drawing, target)) {
      clearPage(element, drawing);
    } else {
      drawing.pixelLimit = target.pixels;
    }
  }

  let slotsNeeded = rendersInFlight - maxPageRenders;
  for (const [element, target] of plan) {
    if (!target.visible) break;
    if (!drawings.has(element)) slotsNeeded++;
  }
  for (const [element, target] of plan) {
    if (slotsNeeded <= 0) break;
    const drawing = drawings.get(element);
    if (!target.visible && drawing?.running) {
      clearPage(element, drawing);
      slotsNeeded--;
    }
  }

  for (const [element, target] of plan) {
    if (rendersInFlight >= maxPageRenders) break;
    if (drawings.has(element)) continue;
    const drawing = { width: target.rect.width, height: target.rect.height,
      pixelLimit: target.pixels, pixels: 0, running: true };
    drawings.set(element, drawing);
    rendersInFlight++;
    void drawPage(element, drawing);
  }
}

function schedulePageRenders() {
  if (closed || renderTimer !== undefined) return;
  renderTimer = setTimeout(() => {
    renderTimer = undefined;
    reconcilePageRenders();
  }, 0);
}

async function drawPage(element, drawing) {
  let page;
  try {
    page = await pdf.getPage(Number(element.dataset.page));
    if (drawings.get(element) !== drawing) return;
    const base = page.getViewport({ scale: 1 });
    if (!validPageSize(base)) throw new Error("Invalid PDF page size");
    element.style.setProperty("--actual-width", base.width);
    element.style.setProperty("--page-aspect", base.width / base.height);
    const bounds = element.getBoundingClientRect();
    if (drawing.width !== bounds.width || drawing.height !== bounds.height) {
      drawing.width = bounds.width;
      drawing.height = bounds.height;
      // A different page size can move other pages into or out of the viewport.
      reconcilePageRenders();
      if (drawings.get(element) !== drawing) return;
    }
    const viewport = page.getViewport({ scale: drawing.width / base.width });
    if (!validPageSize(viewport)) throw new Error("Invalid PDF page size");

    const pixelLimit = Math.min(drawing.pixelLimit, maxCanvasPixels - canvasPixels);
    if (pixelLimit <= 0) {
      clearPage(element, drawing);
      return;
    }
    const [width, height] = canvasSize(viewport.width, viewport.height, pixelLimit);

    const canvas = document.createElement("canvas");
    canvas.setAttribute("aria-hidden", "true");
    drawing.canvas = canvas;
    drawing.viewport = viewport;
    drawing.pixels = width * height;
    canvasPixels += drawing.pixels;
    canvas.width = 0;
    canvas.height = height;
    canvas.width = width;
    element.append(canvas);
    drawing.task = page.render({
      canvas, viewport,
      transform: [canvas.width / viewport.width, 0, 0, canvas.height / viewport.height, 0, 0],
      background: "#fff",
    });
    await drawing.task.promise;
    drawing.task = null;
    if (drawings.get(element) !== drawing) return;

    const text = document.createElement("div");
    text.className = "text-layer";
    text.style.setProperty("--total-scale-factor", viewport.scale * viewport.userUnit);
    element.append(text);
    drawing.text = new pdfjs.TextLayer({ textContentSource: page.streamTextContent(), container: text, viewport });
    try {
      await drawing.text.render();
    } catch {
      text.remove();
    }
  } catch {
    if (drawings.get(element) !== drawing) return;
    releaseCanvas(drawing);
    element.replaceChildren();
    const message = document.createElement("p");
    message.textContent = "Could not display this page.";
    message.style.cssText = "text-align:center;color:#333";
    element.append(message);
  } finally {
    drawing.task = null;
    drawing.text = null;
    drawing.running = false;
    rendersInFlight--;
    page?.cleanup();
    schedulePageRenders();
  }
}

function validPageSize({ width, height }) {
  return width > 0 && height > 0 && Number.isFinite(width + height);
}

window.scrollAttachmentPDFPage = () => {
  const number = window.attachmentPDFPage ?? initialPage;
  if (closed || !Number.isSafeInteger(number) || number <= 0) return;
  const target = pages.children[number - 1];
  if (!target) return;
  if (initialPage) {
    pages.scrollTop += target.getBoundingClientRect().top - pages.getBoundingClientRect().top;
  } else {
    target.scrollIntoView({ block: "start", inline: "nearest" });
  }
  schedulePageRenders();
};

window.adjustAttachmentPDFZoom = action => {
  if (closed || !fitSpreadWidth) return;
  const scale = manualScale ?? pages.clientWidth / fitSpreadWidth;
  let nextScale;
  switch (action) {
    case "in":
      nextScale = Math.max(scale, Math.min(scale * zoomStep, 8));
      break;
    case "out":
      nextScale = Math.min(scale, Math.max(scale / zoomStep, 0.125));
      break;
    case "actual":
      nextScale = 1;
      break;
    case "fit":
      nextScale = null;
      break;
    default:
      return;
  }
  if (nextScale === manualScale) return;

  const bounds = pages.getBoundingClientRect();
  const centerX = bounds.left + pages.clientWidth / 2;
  const centerY = bounds.top + pages.clientHeight / 2;
  const anchor = viewportPages()[0];
  manualScale = nextScale;
  pages.classList.toggle("zoomed", nextScale !== null);
  if (nextScale === null) {
    pages.style.removeProperty("--manual-scale");
  } else {
    pages.style.setProperty("--manual-scale", `${nextScale}px`);
  }
  if (anchor) {
    const { element, rect: original } = anchor;
    const current = element.getBoundingClientRect();
    pages.scrollLeft += current.left + (centerX - original.left) * current.width / original.width - centerX;
    pages.scrollTop += current.top + (centerY - original.top) * current.height / original.height - centerY;
  }
  schedulePageRenders();
};

function stop() {
  if (closed) return;
  closed = true;
  clearTimeout(renderTimer);
  pages.removeEventListener("scroll", schedulePageRenders);
  sizeObserver?.disconnect();
  for (const [element, drawing] of drawings) clearPage(element, drawing);
  pdfTask?.destroy().catch(() => {});
}

async function openPDF() {
  // The worker module registers PDF.js's local loopback transport.
  await importBundledModule("pdf-worker");
  if (closed) return;
  pdfjs = await importBundledModule("pdf-js");
  if (closed) return;
  pdfTask = pdfjs.getDocument({
    data: takeBytes("pdf-bytes"), useWasm: false, useWorkerFetch: false,
    disableWorkerRendering: true, enableHWA: false, isEvalSupported: false,
  });
  pdf = await pdfTask.promise;
  if (closed) return;
  if (!pdf.numPages) throw new Error("PDF has no pages");
  if (initialPage > pdf.numPages) {
    document.getElementById("failure-reason").textContent = "Page " + initialPage + " is outside this PDF.";
    throw new Error("PDF page out of range");
  }
  const firstPage = await pdf.getPage(1);
  if (closed) return;
  const first = firstPage.getViewport({ scale: 1 });
  if (!validPageSize(first)) throw new Error("Invalid PDF page size");

  // Start with the first page's dimensions. Visible pages with a different
  // orientation or size update their own aspect ratio after being read.
  fitSpreadWidth = first.width + 8;
  pages.style.setProperty("--page-width", first.width);
  pages.style.setProperty("--spread-width", fitSpreadWidth);
  pages.style.setProperty("--page-aspect", first.width / first.height);

  const fragment = document.createDocumentFragment();
  for (let number = 1; number <= pdf.numPages; number++) {
    const element = document.createElement("section");
    element.className = "pdf-page";
    element.dataset.page = number;
    element.setAttribute("aria-label", "Page " + number);
    fragment.append(element);
  }
  pages.append(fragment);
  window.scrollAttachmentPDFPage();
  pages.removeAttribute("aria-busy");
  status.remove();
  if (!initialPage) pages.focus({ preventScroll: true });

  pages.addEventListener("scroll", schedulePageRenders, { passive: true });
  sizeObserver = new ResizeObserver(schedulePageRenders);
  sizeObserver.observe(pages);
  schedulePageRenders();
}

window.addEventListener("pagehide", stop, { once: true });

try {
  await openPDF();
} catch {
  if (!closed) {
    stop();
    pages.hidden = true;
    status.remove();
    failure.hidden = false;
  }
}
