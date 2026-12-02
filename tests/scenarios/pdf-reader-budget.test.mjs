import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const source = readFileSync(new URL("../../ui/workspace_attachment_pdf.js", import.meta.url), "utf8");
const budget = 16_777_216;

async function openReader({ count = 60, pageWidth = 300, pageHeight = 80, width = 300, height = 180, startPage } = {}) {
  const canvases = [];
  const paints = [];
  const timers = new Map();
  let peakPixels = 0;
  let peakPaints = 0;
  let nextTimer = 0;
  let destroyed = false;
  let zoomed = false;
  let focused = false;
  let outerScrolls = 0;

  class Element extends EventTarget {
    style = new Map();
    dataset = {};
    children = [];

    constructor(tag) {
      super();
      this.tag = tag;
      this.style.setProperty = this.style.set.bind(this.style);
      this.style.removeProperty = this.style.delete.bind(this.style);
    }

    append(...children) {
      for (const child of children) {
        if (child.tag === "fragment") {
          this.append(...child.children);
        } else {
          child.parent = this;
          this.children.push(child);
        }
      }
    }

    remove() {
      if (!this.parent) return;
      this.parent.children.splice(this.parent.children.indexOf(this), 1);
      this.parent = undefined;
    }

    replaceChildren() {
      for (const child of this.children) child.parent = undefined;
      this.children = [];
    }

    setAttribute() {}
    removeAttribute() {}
    focus() { focused = true; }

    getBoundingClientRect() {
      if (this === pages) return { top: 0, left: 0, right: width, bottom: height, width, height };
      const pageScale = zoomed ? Number.parseFloat(pages.style.get("--manual-scale")) : width / pages.style.get("--spread-width");
      const pageBox = element => {
        const boxWidth = (zoomed && element.style.get("--actual-width") || pageWidth) * pageScale;
        return { width: boxWidth, height: boxWidth / (element.style.get("--page-aspect") || pageWidth / pageHeight) };
      };
      const box = pageBox(this);
      let top = 4.75 * pageScale - pages.scrollTop;
      for (let index = 0; index < this.dataset.page - 1; index++) {
        top += pageBox(pages.children[index]).height + 9.5 * pageScale;
      }
      const left = Math.max(4 * pageScale, (width - box.width) / 2) - pages.scrollLeft;
      return { ...box, top, left, right: left + box.width, bottom: top + box.height };
    }

    scrollIntoView() {
      outerScrolls++;
      pages.scrollTop += this.getBoundingClientRect().top;
    }
  }

  const pages = Object.assign(new Element("main"), {
    clientWidth: width, clientHeight: height, scrollTop: 0, scrollLeft: 0,
    classList: { toggle(_name, value) { zoomed = value; } },
  });
  pages.dataset.startPage = startPage;
  const window = Object.assign(new EventTarget(), { devicePixelRatio: 2 });
  const ids = new Map(["status", "failure", "failure-reason", "pdf-worker", "pdf-js", "pdf-bytes"].map(id => [id, new Element(id)]));
  ids.set("pages", pages);
  for (const id of ["pdf-worker", "pdf-js", "pdf-bytes"]) ids.get(id).textContent = "AA==";

  function livePixels() {
    return canvases.reduce((total, canvas) => total + canvas.width * canvas.height, 0);
  }

  function paintPage(number, options) {
    let resolve, reject;
    const promise = new Promise((done, fail) => { resolve = done; reject = fail; });
    const paint = { number, ...options, pending: true };
    paint.finish = () => { paint.pending = false; resolve(); };
    paint.fail = () => { paint.pending = false; reject(new Error("Raster failed")); };
    paint.cancel = () => { paint.canceled = true; paint.fail(); };
    paints.push(paint);
    peakPixels = Math.max(peakPixels, livePixels());
    peakPaints = Math.max(peakPaints, paints.filter(item => item.pending).length);
    return { promise, cancel: paint.cancel };
  }

  const pdf = {
    numPages: count,
    async getPage(number) {
      return {
        getViewport: ({ scale }) => ({ width: pageWidth * scale, height: pageHeight * scale, scale, userUnit: 1 }),
        render: options => paintPage(number, options),
        streamTextContent() { return `Selectable text on page ${number}`; },
        cleanup() {},
      };
    },
  };
  const pdfjs = {
    getDocument: () => ({ promise: Promise.resolve(pdf), async destroy() { destroyed = true; } }),
    TextLayer: class {
      constructor({ textContentSource, container }) { this.source = textContentSource; this.container = container; }
      async render() { this.container.textContent = this.source; }
      cancel() {}
    },
  };

  const context = vm.createContext({
    window, Blob, atob,
    URL: { createObjectURL: () => "blob:bundled", revokeObjectURL() {} },
    loadBundledModule: async () => pdfjs,
    document: {
      getElementById: id => ids.get(id),
      createElement(tag) {
        const element = new Element(tag);
        if (tag === "canvas") {
          const dimensions = { width: 300, height: 150 };
          for (const axis of Object.keys(dimensions)) {
            Object.defineProperty(element, axis, {
              get: () => dimensions[axis],
              set(value) {
                dimensions[axis] = value;
                peakPixels = Math.max(peakPixels, livePixels());
              },
            });
          }
          canvases.push(element);
        }
        return element;
      },
      createDocumentFragment: () => new Element("fragment"),
    },
    ResizeObserver: class { observe() {} disconnect() {} },
    setTimeout(callback) { timers.set(++nextTimer, callback); return nextTimer; },
    clearTimeout(timer) { timers.delete(timer); },
  });
  await vm.runInContext(`(async () => { ${source.replace("import(url)", "loadBundledModule(url)")} })()`, context);
  assert.equal(pages.children.length, startPage > count ? 0 : count, "the reader creates each page placeholder for a valid document");

  async function flush() {
    for (let attempt = 0; attempt < 20; attempt++) {
      await new Promise(setImmediate);
      if (!timers.size) return;
      for (const [id, callback] of Array.from(timers)) {
        if (timers.delete(id)) callback();
      }
    }
    assert.fail("the render queue did not settle");
  }

  async function updateViewport() {
    pages.dispatchEvent(new Event("scroll"));
    await flush();
  }

  function jumpTo(number, offset = 0) {
    window.attachmentPDFPage = number;
    window.scrollAttachmentPDFPage();
    pages.scrollTop += offset;
  }

  return {
    pages, paints, window, jumpTo, updateViewport, flush, livePixels,
    get peakPixels() { return peakPixels; },
    get peakPaints() { return peakPaints; },
    get destroyed() { return destroyed; },
    get focused() { return focused; },
    get outerScrolls() { return outerScrolls; },
    get failureReason() { return ids.get("failure-reason").textContent; },
  };
}

test("high-zoom pages share the canvas budget while both renders are pending", async () => {
  const reader = await openReader({ count: 12, pageWidth: 1024, pageHeight: 1024, width: 1200, height: 1400 });
  reader.window.adjustAttachmentPDFZoom("actual");
  for (let step = 0; step < 12; step++) reader.window.adjustAttachmentPDFZoom("in");
  reader.jumpTo(5, -700);
  await reader.updateViewport();

  const pending = reader.paints.filter(paint => paint.pending);
  assert.deepEqual(pending.map(paint => paint.number).sort(), [4, 5]);
  assert.ok(reader.peakPixels <= budget, `${reader.peakPixels} live canvas pixels exceed ${budget}`);
  for (const { canvas, viewport, transform, finish } of pending) {
    assert.ok(canvas.width > 0 && canvas.height > 0);
    assert.ok(canvas.width < viewport.width);
    assert.equal(transform[0], canvas.width / viewport.width);
    assert.equal(transform[3], canvas.height / viewport.height);
    finish();
  }
  await reader.flush();
  for (const number of [4, 5]) {
    const text = reader.pages.children[number - 1].children.find(child => child.className === "text-layer");
    assert.equal(text?.textContent, `Selectable text on page ${number}`);
  }

  reader.window.adjustAttachmentPDFZoom("fit");
  await reader.updateViewport();
  for (const { canvas } of pending) assert.deepEqual([canvas.width, canvas.height], [0, 0]);
  assert.ok(reader.peakPixels <= budget);
});

test("a high-zoom page repaints at full resolution when it becomes the only visible page", async () => {
  const reader = await openReader({ count: 12, pageWidth: 1024, pageHeight: 1024, width: 1200, height: 1400 });
  reader.window.adjustAttachmentPDFZoom("actual");
  for (let step = 0; step < 12; step++) reader.window.adjustAttachmentPDFZoom("in");
  reader.jumpTo(5, -700);
  await reader.updateViewport();
  const shared = reader.paints.filter(paint => paint.pending);
  assert.deepEqual(shared.map(paint => paint.number).sort(), [4, 5]);
  const first = shared.find(paint => paint.number === 5);
  const sharedWidth = first.canvas.width;
  for (const paint of shared) paint.finish();
  await reader.flush();

  reader.jumpTo(5, 600);
  await reader.updateViewport();
  const sharper = reader.paints.find(paint => paint.pending && paint.number === 5);
  assert.ok(sharper && sharper.canvas.width > sharedWidth, "the visible page should use the freed canvas budget");
  assert.equal(sharper.viewport.width, first.viewport.width);
  assert.ok(reader.peakPixels <= budget);
  sharper.finish();
  await reader.flush();
  assert.equal(reader.paints.filter(paint => paint.number === 5).length, 2);
});

test("fast page jumps cancel stale canvases and keep at most two renders in flight", async () => {
  const reader = await openReader();
  await reader.updateViewport();
  const first = reader.paints.filter(paint => paint.pending);

  reader.jumpTo(40);
  await reader.updateViewport();
  const second = reader.paints.slice(first.length).filter(paint => paint.pending);
  reader.jumpTo(55);
  await reader.updateViewport();
  const latest = reader.paints.slice(first.length + second.length).filter(paint => paint.pending);

  assert.equal(reader.peakPaints, 2, `started ${reader.peakPaints} simultaneous renders`);
  for (const paint of [...first, ...second]) {
    assert.equal(paint.canceled, true);
    assert.deepEqual([paint.canvas.width, paint.canvas.height], [0, 0]);
  }
  assert.deepEqual(latest.map(paint => paint.number), [56, 55]);

  reader.window.dispatchEvent(new Event("pagehide"));
  await reader.flush();
  assert.equal(reader.livePixels(), 0);
  assert.equal(reader.destroyed, true);
  assert.ok(latest.every(paint => paint.canceled));
  assert.equal(reader.paints.length, first.length + second.length + latest.length);
});

test("visible pages take the render slots from a preload that is still nearby", async () => {
  const reader = await openReader({ height: 90 });
  await reader.updateViewport();
  assert.deepEqual(reader.paints.map(paint => paint.number), [1, 2]);
  const preload = reader.paints[1];

  reader.pages.scrollTop += reader.pages.children[2].getBoundingClientRect().top;
  await reader.updateViewport();
  assert.equal(preload.canceled, true);
  assert.deepEqual([preload.canvas.width, preload.canvas.height], [0, 0]);
  assert.deepEqual(reader.paints.filter(paint => paint.pending).map(paint => paint.number), [3, 4]);
});

test("a failed render releases its canvas and retries only after the reader returns to the page", async () => {
  const reader = await openReader();
  await reader.updateViewport();
  const paint = reader.paints[0];
  paint.fail();
  await reader.flush();

  assert.deepEqual([paint.canvas.width, paint.canvas.height], [0, 0]);
  const element = reader.pages.children[paint.number - 1];
  assert.equal(paint.canvas.parent, undefined);
  assert.match(element.children[0].textContent, /could not display/i);
  assert.equal(reader.paints.filter(item => item.number === paint.number).length, 1);

  reader.jumpTo(40);
  await reader.updateViewport();
  reader.jumpTo(paint.number);
  await reader.updateViewport();
  const retry = reader.paints.find(item => item.number === paint.number && item.pending);
  assert.ok(retry);
  retry.finish();
  await reader.flush();
  assert.equal(element.children.find(child => child.className === "text-layer")?.textContent,
    `Selectable text on page ${paint.number}`);
});

test("an embedded PDF anchors its initial page inside the reader", async () => {
  const reader = await openReader({ count: 14, startPage: 8 });
  await reader.updateViewport();
  const target = reader.pages.children[7];
  assert.ok(Math.abs(target.getBoundingClientRect().top) < 0.01);
  assert.ok(reader.paints.some(paint => paint.number === 8));
  assert.equal(reader.outerScrolls, 0);
  assert.equal(reader.focused, false);
});

test("an embedded PDF reports a requested page beyond its end", async () => {
  const reader = await openReader({ count: 2, startPage: 3 });
  assert.equal(reader.failureReason, "Page 3 is outside this PDF.");
  assert.equal(reader.destroyed, true);
});
