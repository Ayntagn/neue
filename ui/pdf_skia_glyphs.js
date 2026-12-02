function readSkiaGlyphFont(api, font, context) {
  const name = api.PDFName.of;
  function number(value) {
    if (!(value instanceof api.PDFNumber) || !Number.isFinite(value.asNumber())) unsupportedSkiaGlyphFont();
    return value.asNumber();
  }
  function codeNumber(value, max) {
    const code = number(value);
    if (!Number.isInteger(code) || code < 0 || code > max) unsupportedSkiaGlyphFont();
    return code;
  }
  function decode(ref) {
    const stream = context.lookup(ref);
    if (!(stream instanceof api.PDFRawStream)) unsupportedSkiaGlyphFont();
    return api.decodePDFRawStream(stream).decode();
  }
  function reader(digits, matrix, read) {
    const glyphs = new Map();
    const max = digits === 2 ? 255 : 65535;
    return {
      digits,
      matrix,
      glyph(code) {
        if (!Number.isInteger(code) || code < 0 || code > max) unsupportedSkiaGlyphFont();
        if (!glyphs.has(code)) glyphs.set(code, read(code));
        return glyphs.get(code);
      },
    };
  }

  const subtype = font.get(name("Subtype"))?.toString();
  if (subtype === "/Type3") {
    const matrix = font.lookup(name("FontMatrix"), api.PDFArray).asArray().map(number);
    if (matrix.length !== 6 || !(matrix[0] > 0) || !matrix[3] ||
        matrix[1] || matrix[2] || matrix[4] || matrix[5]) unsupportedSkiaGlyphFont();
    const first = codeNumber(font.get(name("FirstChar")), 255);
    const widths = font.lookup(name("Widths"), api.PDFArray);
    const procedures = font.lookup(name("CharProcs"), api.PDFDict);
    const differences = font.lookup(name("Encoding"), api.PDFDict).lookup(name("Differences"), api.PDFArray);
    const encoding = new Map();
    let code;
    for (const entry of differences.asArray()) {
      if (entry instanceof api.PDFNumber) {
        code = codeNumber(entry, 255);
      } else {
        if (!(entry instanceof api.PDFName) || code === undefined || code > 255) unsupportedSkiaGlyphFont();
        encoding.set(code++, entry);
      }
    }
    const decimal = "[-+]?(?:\\d+(?:\\.\\d*)?|\\.\\d+)";
    const d1 = new RegExp("^(?:" + decimal + "\\s+){6}d1$");
    const decoder = new TextDecoder();
    return reader(2, matrix, code => {
      const glyphName = encoding.get(code);
      if (!glyphName || code < first || code - first >= widths.size()) unsupportedSkiaGlyphFont();
      const program = decode(procedures.get(glyphName));
      const newline = program.indexOf(10);
      const metric = decoder.decode(newline < 0 ? program : program.subarray(0, newline)).trim();
      if (!d1.test(metric)) unsupportedSkiaGlyphFont();
      const [wx, wy, ...box] = metric.split(/\s+/).slice(0, 6).map(Number);
      const width = number(widths.get(code - first));
      if (wy !== 0 || Math.abs(width - wx) >= .01) unsupportedSkiaGlyphFont();
      return {
        box: box[0] === box[2] || box[1] === box[3] ? null : box,
        advance: matrix[0] * width,
      };
    });
  }

  if (subtype !== "/Type0" || font.get(name("Encoding"))?.toString() !== "/Identity-H") unsupportedSkiaGlyphFont();
  const descendants = font.lookup(name("DescendantFonts"), api.PDFArray);
  if (descendants.size() !== 1) unsupportedSkiaGlyphFont();
  const cid = descendants.lookup(0, api.PDFDict);
  if (cid.get(name("Subtype"))?.toString() !== "/CIDFontType2") unsupportedSkiaGlyphFont();
  const descriptor = cid.lookup(name("FontDescriptor"), api.PDFDict);
  const face = font.get(name("BaseFont"))?.decodeText().replace(/^[A-Z]{6}\+/, "");
  const {units, bounds} = readSkiaTrueTypeGlyphs(decode(descriptor.get(name("FontFile2"))), face);
  const mapping = cid.get(name("CIDToGIDMap"));
  const mappedBytes = mapping && mapping.toString() !== "/Identity" ? decode(mapping) : null;
  if (mappedBytes && mappedBytes.byteLength % 2) unsupportedSkiaGlyphFont();
  const gids = mappedBytes && new DataView(mappedBytes.buffer, mappedBytes.byteOffset, mappedBytes.byteLength);

  // PDF-declared widths determine the text advance. The embedded TrueType
  // face supplies ink bounds in unitsPerEm, including composite glyphs.
  const defaultWidth = cid.has(name("DW")) ? number(cid.get(name("DW"))) : 1000;
  const widths = cid.lookupMaybe(name("W"), api.PDFArray)?.asArray() ?? [];
  const ranges = [];
  for (let index = 0; index < widths.length;) {
    const first = codeNumber(widths[index++], 65535);
    const second = widths[index++];
    if (second instanceof api.PDFArray) {
      const entries = second.asArray().map(number);
      ranges.push({ first, last: first + entries.length - 1, entries });
    } else {
      ranges.push({ first, last: codeNumber(second, 65535), width: number(widths[index++]) });
    }
    const { last } = ranges[ranges.length - 1];
    if (last < first || last > 65535) unsupportedSkiaGlyphFont();
  }
  return reader(4, [1 / units, 0, 0, 1 / units, 0, 0], code => {
    if (gids && 2 * code + 2 > gids.byteLength) unsupportedSkiaGlyphFont();
    const gid = gids ? gids.getUint16(2 * code) : code;
    const range = ranges.find(({ first, last }) => first <= code && code <= last);
    const width = range?.entries ? range.entries[code - range.first] : range?.width ?? defaultWidth;
    return { box: bounds(gid), advance: width / 1000 };
  });
}

function unsupportedSkiaGlyphFont() {
  throw new Error("Unsupported Skia glyph font");
}

function readSkiaTrueTypeGlyphs(bytes, face) {
  const file = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  function tablesAt(offset) {
    if (file.getUint32(offset) !== 0x00010000) unsupportedSkiaGlyphFont();
    const tables = new Map();
    const count = file.getUint16(offset + 4);
    for (let i = 0; i < count; i++) {
      const p = offset + 12 + 16 * i;
      const tag = String.fromCharCode(...bytes.subarray(p, p + 4));
      const start = file.getUint32(p + 8), size = file.getUint32(p + 12);
      if (start + size > bytes.byteLength || tables.has(tag)) unsupportedSkiaGlyphFont();
      tables.set(tag, new DataView(bytes.buffer, bytes.byteOffset + start, size));
    }
    return tables;
  }
  function table(tables, name, minimum) {
    const data = tables.get(name);
    if (!data || data.byteLength < minimum) unsupportedSkiaGlyphFont();
    return data;
  }
  function namesFace(tables) {
    const data = table(tables, "name", 6);
    const count = data.getUint16(2), strings = data.getUint16(4);
    for (let i = 0; i < count; i++) {
      const p = 6 + 12 * i;
      const platform = data.getUint16(p), id = data.getUint16(p + 6);
      if (id !== 6 || ![0, 1, 3].includes(platform)) continue;
      const size = data.getUint16(p + 8), start = strings + data.getUint16(p + 10);
      if (start + size > data.byteLength) unsupportedSkiaGlyphFont();
      const value = new TextDecoder(platform === 1 ? "ascii" : "utf-16be")
        .decode(new Uint8Array(data.buffer, data.byteOffset + start, size));
      if (face === value) return true;
    }
    return false;
  }

  let tables;
  if (file.getUint32(0) === 0x74746366) { // ttcf
    const count = file.getUint32(8);
    if (count < 1 || 12 + count * 4 > file.byteLength) unsupportedSkiaGlyphFont();
    for (let i = 0; i < count; i++) {
      const candidate = tablesAt(file.getUint32(12 + 4 * i));
      if (!namesFace(candidate)) continue;
      if (tables) unsupportedSkiaGlyphFont();
      tables = candidate;
    }
    if (!tables) unsupportedSkiaGlyphFont();
  } else {
    tables = tablesAt(0);
  }
  const head = table(tables, "head", 54), maxp = table(tables, "maxp", 6);
  const units = head.getUint16(18), format = head.getInt16(50), count = maxp.getUint16(4);
  if (!units || !count || (format !== 0 && format !== 1)) unsupportedSkiaGlyphFont();
  const locations = table(tables, "loca", (count + 1) * (format ? 4 : 2));
  const outlines = table(tables, "glyf", 0);
  const offset = gid => format ? locations.getUint32(4 * gid) : 2 * locations.getUint16(2 * gid);
  return {
    units,
    bounds(gid) {
      if (gid >= count) unsupportedSkiaGlyphFont();
      const start = offset(gid), end = offset(gid + 1);
      if (end < start || end > outlines.byteLength) unsupportedSkiaGlyphFont();
      if (end === start) return null;
      if (end - start < 10) unsupportedSkiaGlyphFont();
      return [2, 4, 6, 8].map(field => outlines.getInt16(start + field));
    },
  };
}
