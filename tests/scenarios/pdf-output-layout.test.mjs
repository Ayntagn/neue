import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { gunzipSync } from "node:zlib";

const lib = { exports: {} };
const bundle = readFileSync(new URL("../../ui/webassets/pdf-lib/pdf-lib.min.js.gz", import.meta.url));
new Function("module", "exports", gunzipSync(bundle).toString())(lib, lib.exports);
const api = lib.exports;
const scripts = ["pdf_skia_glyphs", "pdf_skia_visual_fonts", "pdf_skia_text", "pdf_output"]
  .map(name => readFileSync(new URL(`../../ui/${name}.js`, import.meta.url), "utf8"));
const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor;
const compose = new AsyncFunction("window", "document", "plan", scripts.join("\n"));

const paper = {
  Width: 120, Height: 100, ContentWidth: 90, Left: 10, Top: 20, Bottom: 10,
  NumberPosition: 0, Paper: [1, 1, 1],
};

async function capture(top, height) {
  const input = await api.PDFDocument.create();
  input.addPage([paper.ContentWidth, height]).drawRectangle({ x: 1, y: 1, width: 2, height: 2 });
  return { top, height, input };
}

async function output(plan, sources, printed) {
  const window = { PDFLib: api, cyberwriterPDFSources: sources, cyberwriterPrintedPDF: printed };
  const { Data, Pages } = JSON.parse(await compose(window, { title: "Layout fixture" }, { ...paper, ...plan }));
  const doc = await api.PDFDocument.load(Buffer.from(Data, "base64"));
  assert.equal(Pages, doc.getPageCount());
  return doc;
}

function annotations(page) {
  const name = api.PDFName.of;
  return (page.node.Annots()?.asArray() || []).map(ref => {
    const annotation = page.doc.context.lookup(ref, api.PDFDict);
    const rect = annotation.lookup(name("Rect"), api.PDFArray).asArray().map(value => value.asNumber());
    const action = annotation.lookupMaybe(name("A"), api.PDFDict);
    if (action) return { rect, url: action.lookup(name("URI"), api.PDFHexString).decodeText() };
    const [target, location, ...coordinates] = annotation.lookup(name("Dest"), api.PDFArray).asArray();
    assert.equal(location.decodeText(), "XYZ");
    return { rect, target: target.toString(), coordinates: coordinates.map(value => value.asNumber()) };
  });
}

function drawingOperators(page) {
  return page.node.Contents().asArray().map(ref => {
    const stream = page.doc.context.lookup(ref);
    return Buffer.from(api.decodePDFRawStream(stream).decode()).toString("ascii");
  }).join("\n");
}

function clipRectangles(page) {
  return [...drawingOperators(page).matchAll(/^([\d. -]+) re\nW\nn$/gm)].map(match => match[1].split(" ").map(Number));
}

function drawnText(page) {
  const match = drawingOperators(page).match(/^<([0-9A-F]+)> Tj$/m);
  return match ? Buffer.from(match[1], "hex").toString() : "";
}

test("PDF output keeps clip rectangles and ordered links across selected pages", async () => {
  const doc = await output({
    Pages: [{ start: 0, end: 60, number: "i" }, { start: 120, end: 180, number: "iii" }, { start: 180, end: 240, number: "iv" }],
    Links: [
      { url: "https://example.org/across", rect: [-2, 130.25, 20, 190.25] },
      { destination: [12.5, 180], rect: [3, 25, 9, 30] },
      { destination: [0, 60], rect: [3, 35, 9, 40] },
      { url: "https://example.org/right", rect: [75, 28, 94, 60] },
      { url: "https://example.org/gap", rect: [1, 50, 8, 125] },
      { destination: [0, 240], rect: [3, 30, 9, 42] },
      { url: "https://example.org/omitted", rect: [1, 60, 8, 120] },
    ],
  }, [await capture(0, 130), await capture(130, 110)]);

  const pages = doc.getPages();
  assert.deepEqual(pages.map(page => page.getSize()), Array.from({ length: 3 }, () => ({ width: 120, height: 100 })));
  assert.deepEqual(pages.map(drawnText), ["i", "iii", "iv"]);
  assert.deepEqual(pages.map(clipRectangles), [
    [[10, 20, 90, 60]], [[10, 70, 90, 10], [10, 20, 90, 50]], [[10, 20, 90, 60]],
  ]);
  assert.deepEqual(pages.map(annotations), [
    [
      { rect: [13, 50, 19, 55], target: pages[2].ref.toString(), coordinates: [22.5, 80, 0] },
      { rect: [85, 20, 100, 52], url: "https://example.org/right" },
      { rect: [11, 20, 18, 30], url: "https://example.org/gap" },
    ],
    [
      { rect: [10, 20, 30, 69.75], url: "https://example.org/across" },
      { rect: [11, 75, 18, 80], url: "https://example.org/gap" },
    ],
    [{ rect: [10, 69.75, 30, 80], url: "https://example.org/across" }],
  ]);
});

test("Skia PDF output preserves page text and clips annotations across selected pages", async () => {
  const input = await api.PDFDocument.create();
  input.setProducer("Skia/PDF m145");
  const source = input.addPage([90, 180]);
  const { context } = input;
  const name = api.PDFName.of;
  const glyph = context.register(context.flateStream("1000 0 d0\n0 0 10 10 re\nf\n"));
  const font = context.register(context.obj({
    Type: "Font", Subtype: "Type3", FontBBox: [0, 0, 10, 10], FontMatrix: [.001, 0, 0, .001, 0, 0],
    CharProcs: { A: glyph, B: glyph }, Encoding: { Type: "Encoding", Differences: [65, "A", "B"] },
    FirstChar: 65, LastChar: 66, Widths: [1000, 1000], Resources: {},
  }));
  source.node.Resources().set(name("Font"), context.obj({ F0: font }));
  source.node.set(name("Contents"), context.register(context.flateStream(
    "BT\n/F0 12 Tf\n1 0 0 1 5 160 Tm\n<41> Tj\nET\nBT\n/F0 12 Tf\n1 0 0 1 5 35 Tm\n<42> Tj\nET\n")));

  const doc = await output({
    SkiaPageText: true,
    Pages: [{ start: 0, end: 60 }, { start: 120, end: 180 }],
    Links: [{ url: "https://example.org/continued", rect: [5, 50, 10, 145] }],
  }, [{ top: 0, height: 180, input }]);
  const pages = doc.getPages();
  assert.deepEqual(pages.map(drawnText), ["A", "B"]);
  assert.deepEqual(pages.map(clipRectangles), [[[10, 20, 90, 60]], [[10, 20, 90, 60]]]);
  assert.deepEqual(pages.map(annotations), [
    [{ rect: [15, 20, 20, 30], url: "https://example.org/continued" }],
    [{ rect: [15, 55, 20, 80], url: "https://example.org/continued" }],
  ]);
});

test("system print fallback retains selected pages and their original numbers", async () => {
  const input = await api.PDFDocument.create();
  input.addPage([120, 100]);
  input.addPage([120, 200]);
  input.addPage([120, 300]);
  const doc = await output({
    SystemPrint: true,
    Pages: [{ start: 0, number: "1" }, { start: 2, number: "3" }],
  }, [], input);
  const pages = doc.getPages();
  assert.deepEqual(pages.map(page => page.getHeight()), [100, 300]);
  assert.deepEqual(pages.map(drawnText), ["1", "3"]);
});

test("PDF output reads each link rectangle once across a long export", async () => {
  const pageCount = 100;
  let reads = 0;
  const pages = Array.from({ length: pageCount }, (_, i) => ({ start: i * 60, end: (i + 1) * 60 }));
  const links = pages.flatMap(({ start }) => Array.from({ length: 10 }, (_, i) => ({
    get rect() {
      reads++;
      return [1, start + i, 4, start + i + 1];
    },
    url: "https://example.org/fixture",
  })));
  const doc = await output({ Pages: pages, Links: links }, [await capture(0, pageCount * 60)]);
  assert.ok(doc.getPages().every(page => page.node.Annots()?.size() === 10));
  assert.equal(reads, links.length);
});
