const skiaNumber = "[-+]?(?:\\d+(?:\\.\\d*)?|\\.\\d+)";
const skiaFontPattern = new RegExp("^(\\/F\\d+) (" + skiaNumber + ") Tf$");
const skiaGlyphPattern = new RegExp("^(?:(" + skiaNumber + ") (" + skiaNumber + ") Td )?<((?:[0-9A-F]{2})+)> Tj$");

async function prepareSkiaPDFText(api, plan, sources) {
  const name = api.PDFName.of;
  if (sources.length !== 1 || !plan.Pages.length) return null;
  const [{ input, top, height }] = sources;
  if (top !== 0 || input.getProducer() !== "Skia/PDF m145" || input.getPageCount() !== 1) return null;
  if (plan.Pages.length === 1 && plan.Pages[0].start === 0 && plan.Pages[0].end === height) return null;

  // Stage resources and streams in a new document. A rejected capture leaves
  // the ordinary compositor's source and destination untouched.
  try {
    const base = input.getPage(0);
    const { x, y, width, height: mediaHeight } = base.getMediaBox();
    if (x || y || width !== plan.ContentWidth || mediaHeight < height ||
        base.getRotation().angle || base.node.has(name("Group"))) return null;
    if (plan.Pages.some(({ start, end }, i) => !(start >= (plan.Pages[i - 1]?.end ?? 0) &&
        end > start && end <= height))) return null;
    const source = base.node.Contents();
    if (!(source instanceof api.PDFRawStream)) return null;

    const resources = base.node.Resources();
    const states = resources.lookupMaybe(name("ExtGState"), api.PDFDict);
    if (states?.entries().some(([, ref]) => input.context.lookup(ref, api.PDFDict).has(name("Font")))) return null;
    const xobjects = resources.lookupMaybe(name("XObject"), api.PDFDict);
    const images = new Set((xobjects?.entries() ?? []).filter(([, ref]) =>
      input.context.lookup(ref)?.dict?.get(name("Subtype"))?.toString() === "/Image")
      .map(([key]) => key.toString()));
    const parsed = readSkiaPDFSections(api, plan.Pages, base, source, mediaHeight, images);
    const { lines, runs, visualCodes } = parsed;

    const document = await api.PDFDocument.create();
    const context = document.context;
    const copier = api.PDFObjectCopier.for(input.context, context);
    const copiedResources = copier.copy(resources);
    const resourceRef = context.register(copiedResources);
    const aliases = cloneSkiaVisualFonts(api, context, copiedResources, visualCodes);
    const streams = new Map();
    function register(parts) {
      const program = parts.join("\n") + "\n";
      if (!program.trim()) return undefined;
      if (!streams.has(program)) streams.set(program, context.register(context.flateStream(program)));
      return streams.get(program);
    }
    const sections = runs.map(({ owner, neighbors, start, pieces }, i) => {
      const end = runs[i + 1]?.start ?? lines.length;
      let cursor = start;
      const graphics = [];
      const visual = [];
      for (const piece of pieces) {
        const before = lines.slice(cursor, piece.start).join("\n");
        graphics.push(before);
        if (neighbors.length) {
          visual.push(before, ...lines.slice(piece.start, piece.end + 1).map(line => {
            const match = skiaFontPattern.exec(line.trim());
            return match && aliases.has(match[1]) ? line.replace(match[1], aliases.get(match[1])) : line;
          }));
        }
        cursor = piece.end + 1;
      }
      const after = lines.slice(cursor, end).join("\n");
      graphics.push(after);
      if (neighbors.length) visual.push(after);
      return {
        owner,
        neighbors,
        full: owner === undefined ? undefined : register(lines.slice(start, end)),
        graphics: plan.Pages.length === 1 && owner !== undefined ? undefined : register(graphics),
        visual: neighbors.length ? register(visual) : undefined,
      };
    });

    return {
      document,
      useResources(page) {
        page.node.set(name("Resources"), resourceRef);
      },
      drawSource(page, slice, contentTop) {
        page.pushOperators(
          api.pushGraphicsState(),
          api.rectangle(plan.Left, contentTop + slice.start - slice.end, plan.ContentWidth, slice.end - slice.start),
          api.clip(), api.endPath(),
          api.translate(plan.Left, contentTop + slice.start - mediaHeight),
        );
        // A page's Contents streams execute in sequence. Keep the original
        // operator order and the original graphics state across each boundary.
        for (const section of sections) {
          const ref = section.owner === slice.start ? section.full :
            section.neighbors.includes(slice.start) ? section.visual : section.graphics;
          if (ref) page.node.addContentStream(ref);
        }
        page.node.addContentStream(context.getPopGraphicsStateContentStream());
        if (slice.number) page.getContentStream(false);
      },
    };
  } catch (_) {
    return null;
  }
}

function readSkiaPDFSections(api, pages, page, stream, mediaHeight, images) {
  function sections({ lines, text, fonts }) {
    const runs = [];
    const visualCodes = new Map();
    for (const piece of text) {
      const owner = pages.find(({ start, end }) => piece.baseline >= start && piece.baseline < end)?.start;
      const neighbors = pages
        .filter(({ start, end }) => start !== owner && piece.top < end + .08 && piece.bottom > start - .08)
        .map(({ start }) => start);
      const key = [owner, ...neighbors].join(",");
      if (runs.at(-1)?.key !== key) {
        runs.push({ key, owner, neighbors, start: runs.length ? piece.start : 0, pieces: [] });
      }
      runs.at(-1).pieces.push(piece);
      if (!neighbors.length) continue;
      let font;
      for (let index = piece.start + 1; index < piece.end; index++) {
        const line = lines[index].trim();
        const selectFont = skiaFontPattern.exec(line);
        const show = skiaGlyphPattern.exec(line);
        if (selectFont) {
          font = selectFont[1];
        } else if (show) {
          if (!visualCodes.has(font)) visualCodes.set(font, new Set());
          const codes = visualCodes.get(font);
          const digits = fonts.get(font).digits;
          for (let at = 0; at < show[3].length; at += digits) {
            codes.add(show[3].slice(at, at + digits));
          }
        }
      }
    }
    return { lines, runs, visualCodes };
  }

  // Most documents only need conservative font bounds. Read the printed glyph
  // bounds when a font envelope may cross a page or the text is transformed.
  try {
    const plain = sections(readSkiaPDFText(api, page, stream, mediaHeight, images, false));
    if (!plain.visualCodes.size) return plain;
  } catch (_) {
    // The precise reader supports additional Skia text matrices.
  }
  return sections(readSkiaPDFText(api, page, stream, mediaHeight, images, true));
}

function readSkiaPDFText(api, page, stream, mediaHeight, images, precise) {
  const name = api.PDFName.of;
  const fail = () => { throw new Error("Unsupported Skia PDF text stream"); };
  function numbers(dict, key, count) {
    const list = dict.lookup(name(key), api.PDFArray);
    if (list.size() !== count) fail();
    return list.asArray().map(value => {
      if (!(value instanceof api.PDFNumber) || !Number.isFinite(value.asNumber())) fail();
      return value.asNumber();
    });
  }
  function multiply(a, b) {
    return [
      a[0]*b[0] + a[2]*b[1], a[1]*b[0] + a[3]*b[1],
      a[0]*b[2] + a[2]*b[3], a[1]*b[2] + a[3]*b[3],
      a[0]*b[4] + a[2]*b[5] + a[4], a[1]*b[4] + a[3]*b[5] + a[5],
    ];
  }

  const fonts = new Map();
  const dict = page.node.Resources().lookup(name("Font"), api.PDFDict);
  for (const [key, ref] of dict.entries()) {
    // The compositor adds page numbers with a separate Helvetica resource.
    if (!/^\/F\d+$/.test(key.toString())) fail();
    const font = page.doc.context.lookup(ref, api.PDFDict);
    const subtype = font.get(name("Subtype"))?.toString();
    if (subtype === "/Type3") {
      fonts.set(key.toString(), { font, digits: 2, box: numbers(font, "FontBBox", 4), matrix: numbers(font, "FontMatrix", 6) });
    } else if (subtype === "/Type0" && font.get(name("Encoding"))?.toString() === "/Identity-H") {
      const descendants = font.lookup(name("DescendantFonts"), api.PDFArray);
      if (descendants.size() !== 1) fail();
      const cid = descendants.lookup(0, api.PDFDict);
      if (cid.get(name("Subtype"))?.toString() !== "/CIDFontType2") continue;
      const descriptor = cid.lookup(name("FontDescriptor"), api.PDFDict);
      if (!descriptor.has(name("FontFile2"))) continue;
      fonts.set(key.toString(), { font, digits: 4, box: numbers(descriptor, "FontBBox", 4), matrix: [.001, 0, 0, .001, 0, 0] });
    }
  }

  const bytes = api.decodePDFRawStream(stream).decode();
  if (!bytes.every(value => value <= 127)) fail();
  const lines = new TextDecoder().decode(bytes).split("\n");
  const matrixPattern = new RegExp("^(?:" + skiaNumber + " ){5}" + skiaNumber + " (cm|Tm)$");
  function addBox(piece, box, transform) {
    const left = box[0]*transform[1];
    const right = box[2]*transform[1];
    const low = box[1]*transform[3];
    const high = box[3]*transform[3];
    const origin = mediaHeight - transform[5];
    piece.top = Math.min(piece.top, origin - Math.max(left, right) - Math.max(low, high));
    piece.bottom = Math.max(piece.bottom, origin - Math.min(left, right) - Math.min(low, high));
  }
  const text = [];
  const stack = [];
  let transform = [1, 0, 0, 1, 0, 0];
  let piece;
  for (const [index, source] of lines.entries()) {
    const line = source.trim();
    if (line.includes("ActualText") || /(?:^|\s)(?:BI|ID|EI|BMC|BDC|EMC|T\*|TD|Ts|Tz|TL|Tc|Tw)$/.test(line)) fail();
    const matrix = matrixPattern.exec(line);
    let glyph;
    if (line === "BT") {
      if (piece) fail();
      piece = { start: index, baseline: undefined, top: Infinity, bottom: -Infinity };
    } else if (piece) {
      if (line === "ET") {
        if (piece.baseline === undefined || !Number.isFinite(piece.top) || !Number.isFinite(piece.bottom)) fail();
        piece.end = index;
        text.push(piece);
        piece = undefined;
      } else if (matrix?.[1] === "Tm") {
        const painted = multiply(transform, line.split(" ").slice(0, 6).map(Number));
        const baseline = mediaHeight - painted[5];
        if (!Number.isFinite(baseline) || (!precise && (painted[1] !== 0 || painted[2] !== 0 ||
            (piece.baseline !== undefined && Math.abs(piece.baseline - baseline) >= .01)))) fail();
        piece.baseline ??= baseline;
        piece.lineTransform = painted;
        piece.transform = painted;
      } else if ((glyph = skiaGlyphPattern.exec(line))) {
        if (!piece.font || !piece.transform) fail();
        const size = piece.size;
        const sizing = [size, 0, 0, size, 0, 0];
        const data = piece.font;
        if (glyph[3].length % data.digits !== 0) fail();
        if (precise) {
          const { digits, matrix, glyph: bounds } = data.precise;
          if (glyph[1] !== undefined) {
            piece.lineTransform = multiply(piece.lineTransform, [1, 0, 0, 1, Number(glyph[1]), Number(glyph[2])]);
            piece.transform = piece.lineTransform;
          }
          for (let at = 0; at < glyph[3].length; at += digits) {
            const code = Number.parseInt(glyph[3].slice(at, at + digits), 16);
            const { box, advance } = bounds(code);
            if (box) {
              addBox(piece, box, multiply(piece.transform, multiply(sizing, matrix)));
            } else {
              const y = mediaHeight - piece.transform[5];
              piece.top = Math.min(piece.top, y);
              piece.bottom = Math.max(piece.bottom, y);
            }
            piece.transform = multiply(piece.transform, [1, 0, 0, 1, advance * size, 0]);
          }
        } else {
          if (glyph[2] !== undefined && Number(glyph[2]) !== 0) fail();
          const painted = multiply(piece.transform, multiply(sizing, data.matrix));
          if (painted[1] !== 0 || painted[2] !== 0) fail();
          addBox(piece, data.box, painted);
        }
      } else if (line !== "0 Tr") {
        const matched = skiaFontPattern.exec(line);
        if (!matched || !fonts.has(matched[1]) || !(Number(matched[2]) > 0)) fail();
        piece.font = fonts.get(matched[1]);
        piece.size = Number(matched[2]);
        if (precise) piece.font.precise ??= readSkiaGlyphFont(api, piece.font.font, page.doc.context);
      }
    } else if (line === "q") {
      stack.push(transform);
    } else if (line === "Q") {
      transform = stack.pop();
      if (!transform) fail();
    } else if (matrix?.[1] === "cm") {
      transform = multiply(transform, line.split(" ").slice(0, 6).map(Number));
    } else if (line.endsWith(" Do")) {
      if (!images.has(line.slice(0, -3))) fail();
    } else if (/(?:^|\s)(?:BT|ET|Tm|Td|Tf|Tr|Tj|TJ|['"]|cm|q|Q|Do)(?:\s|$)/.test(line)) {
      fail();
    }
  }
  if (stack.length || piece || !text.length) fail();
  return { lines, text, fonts };
}
