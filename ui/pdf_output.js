const api = window.PDFLib;
const paper = api.rgb(...plan.Paper);
const skiaText = plan.SkiaPageText ? await prepareSkiaPDFText(api, plan, window.cyberwriterPDFSources) : null;
const doc = plan.SystemPrint ? window.cyberwriterPrintedPDF : (skiaText?.document ?? await api.PDFDocument.create());
if (!plan.SystemPrint) doc.setTitle(document.title);
const font = plan.Pages.some(page => page.number) ? await doc.embedFont(api.StandardFonts.Helvetica) : null;

function drawNumber(page, text, height) {
  if (!text) return;
  const size = 10;
  const textWidth = font.widthOfTextAtSize(text, size);
  const position = plan.NumberPosition;
  let x = plan.Left + (plan.ContentWidth - textWidth) / 2;
  if (position === 1 || position === 4) x = plan.Left + plan.ContentWidth - textWidth;
  if (position === 2 || position === 5) x = plan.Left;
  const y = position >= 3 ? height - plan.Top / 2 - 6 : plan.Bottom / 2 - 6;
  page.drawText(text, {x, y, font, size, color: api.rgb(103 / 255, 103 / 255, 103 / 255)});
}

if (plan.SystemPrint) {
  const selected = new Map(plan.Pages.map(slice => [slice.start, slice.number]));
  const pages = doc.getPages();
  for (let i = pages.length - 1; i >= 0; i--) {
    if (!selected.has(i)) {
      doc.removePage(i);
      continue;
    }
    const page = pages[i];
    const {x, y, width, height} = page.getMediaBox();
    const stream = doc.context.contentStream([
      api.pushGraphicsState(), api.setFillingColor(paper),
      api.rectangle(x, y, width, height), api.fill(), api.popGraphicsState(),
    ]);
    const reference = doc.context.register(stream);
    page.node.addContentStream(reference);
    const contents = page.node.normalizedEntries().Contents;
    contents.remove(contents.size() - 1);
    contents.insert(0, reference);
    drawNumber(page, selected.get(i), height);
  }
} else {
  const sources = [];
  if (!skiaText) {
    for (const {top, height: captureHeight, input} of window.cyberwriterPDFSources) {
      if (plan.Unicode) restorePDFUnicode(api, input, plan.Unicode);
      const page = input.getPage(0);
      const {width, height} = page.getMediaBox();
      if (width < plan.ContentWidth - 1 || height < captureHeight - 1)
        throw new Error("PDF capture was clipped by the system WebView");
      const form = page.node.Contents() ? await doc.embedPage(page) : null;
      sources.push({top, height: captureHeight, form, mediaHeight: height});
    }
  }
  const pages = plan.Pages.map(slice => ({...slice, page: doc.addPage([plan.Width, plan.Height])}));
  const contentTop = plan.Height - plan.Top;
  // Selected pages are ordered by source position and can have gaps.
  function firstPageEndingAfter(y) {
    let low = 0;
    let high = pages.length;
    while (low < high) {
      const mid = Math.floor((low + high) / 2);
      if (pages[mid].end <= y) low = mid + 1;
      else high = mid;
    }
    return low;
  }
  const pageLinks = pages.map(() => []);
  for (const link of plan.Links || []) {
    const [x0, y0, x1, y1] = link.rect;
    const left = Math.max(x0, 0);
    const right = Math.min(x1, plan.ContentWidth);
    if (left >= right || y0 >= y1) continue;
    const first = firstPageEndingAfter(y0);
    if (first === pages.length || pages[first].start >= y1) continue;
    let action;
    if (link.url) {
      const encoded = Array.from(new TextEncoder().encode(link.url), byte => byte.toString(16).padStart(2, "0")).join("");
      action = {A: {Type: "Action", S: "URI", URI: api.PDFHexString.of(encoded)}};
    } else {
      const [x, y] = link.destination;
      const target = pages[firstPageEndingAfter(y)];
      if (!target || y < target.start) continue;
      action = {Dest: [target.page.ref, api.PDFName.of("XYZ"), plan.Left + x, contentTop + target.start - y, 0]};
    }
    const annotation = {left, right, y0, y1, action};
    for (let i = first; i < pages.length && pages[i].start < y1; i++) pageLinks[i].push(annotation);
  }

  // Capture chunks are ordered and disjoint. A chunk can cover several pages.
  let captureIndex = 0;
  for (let i = 0; i < pages.length; i++) {
    const slice = pages[i];
    const {page, start, end} = slice;
    if (skiaText) skiaText.useResources(page);
    page.drawRectangle({x: 0, y: 0, width: plan.Width, height: plan.Height, color: paper});
    if (skiaText) {
      skiaText.drawSource(page, slice, contentTop);
    } else {
      while (captureIndex < sources.length && sources[captureIndex].top + sources[captureIndex].height <= start) captureIndex++;
      for (let j = captureIndex; j < sources.length && sources[j].top < end; j++) {
        const source = sources[j];
        const top = Math.max(start, source.top);
        const bottom = Math.min(end, source.top + source.height);
        if (top >= bottom || !source.form) continue;
        page.pushOperators(
          api.pushGraphicsState(),
          api.rectangle(plan.Left, contentTop + start - bottom, plan.ContentWidth, bottom - top),
          api.clip(), api.endPath(),
        );
        page.drawPage(source.form, {x: plan.Left, y: contentTop + start - source.top - source.mediaHeight});
        page.pushOperators(api.popGraphicsState());
      }
    }
    for (const {left, right, y0, y1, action} of pageLinks[i]) {
      const top = Math.max(y0, start);
      const bottom = Math.min(y1, end);
      const rect = [plan.Left + left, contentTop + start - bottom, plan.Left + right, contentTop + start - top];
      page.node.addAnnot(doc.context.register(doc.context.obj({
        Type: "Annot", Subtype: "Link", Border: [0, 0, 0], Rect: rect, ...action,
      })));
    }
    drawNumber(page, slice.number, plan.Height);
  }
}
const saveOptions = {updateFieldAppearances: false};
const Pages = doc.getPageCount();
if (!plan.Upload) return JSON.stringify({Data: await doc.saveAsBase64(saveOptions), Pages});
const data = await doc.save(saveOptions);
if (data.length >= plan.Upload.minBytes && data.length <= plan.Upload.maxBytes) {
  try {
    const chunkBytes = plan.Upload.chunkBytes;
    // WebKit reads each request on the UI thread. Await the response before sending the next chunk.
    const payload = new Uint8Array(Math.min(data.length, chunkBytes) + 8);
    const header = new DataView(payload.buffer);
    header.setUint32(0, data.length);
    for (let offset = 0; offset < data.length; offset += chunkBytes) {
      const chunk = data.subarray(offset, offset + chunkBytes);
      header.setUint32(4, offset);
      payload.set(chunk, 8);
      const response = await fetch(plan.Upload.url, {
        method: "POST", body: payload.subarray(0, chunk.length + 8), credentials: "omit"
      });
      if (!response.ok) throw new Error("PDF result upload failed");
    }
    return JSON.stringify({Uploaded: true, Pages});
  } catch (_) {
    // Older WebViews can deliver the same bytes in the Eval result.
  }
}
let Data = "";
// Encode whole Base64 quanta at a time to keep each function call small.
for (let at = 0; at < data.length; at += 24576)
  Data += btoa(String.fromCharCode(...data.subarray(at, at + 24576)));
return JSON.stringify({Data, Pages});
