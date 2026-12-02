/** Keep glyphs visible on adjacent pages while exposing their text on one page.
 * Keys in fontCodes are names such as /F3. Each value is the complete set of
 * hex character codes still painted on a non-owning page for that font.
 * Validate every font and code before adding any font aliases.
 */
function cloneSkiaVisualFonts(api, context, resourceDict, fontCodes) {
  const {PDFName, PDFDict, PDFArray, PDFStream} = api;
  if (fontCodes.size === 0) return new Map();
  const name = PDFName.of;
  const resources = resourceDict.lookup(name('Font'), PDFDict);
  const aliases = [];
  let serial = 0;
  for (const [sourceName, sourceCodes] of fontCodes) {
    if (!/^\/F\d+$/.test(sourceName) || !sourceCodes?.size) throw new Error('expected a used Skia font');
    const source = resources.lookup(name(sourceName.slice(1)), PDFDict);
    const type = source.get(name('Subtype'))?.toString();
    let width;
    if (type === '/Type3' && source.lookupMaybe(name('CharProcs'), PDFDict)) {
      width = 2;
    } else if (type === '/Type0' && source.get(name('Encoding'))?.toString() === '/Identity-H') {
      const descendants = source.lookup(name('DescendantFonts'), PDFArray);
      if (descendants.size() !== 1) throw new Error('unexpected CID font descendants');
      const cid = descendants.lookup(0, PDFDict);
      if (cid.get(name('Subtype'))?.toString() !== '/CIDFontType2' ||
        !cid.lookup(name('FontDescriptor'), PDFDict).lookupMaybe(name('FontFile2'), PDFStream)) {
        throw new Error('unverified embedded CID font');
      }
      width = 4;
    } else {
      throw new Error('unverified Skia font encoding');
    }
    const codes = new Set();
    for (const code of sourceCodes) {
      if (typeof code !== 'string' || !/^[0-9A-Fa-f]+$/.test(code) || code.length !== width) {
        throw new Error('invalid Skia character code');
      }
      codes.add(code.toUpperCase());
    }
    let alias;
    do alias = name('CWVisualFont' + (++serial)); while (resources.has(alias));
    aliases.push({sourceName,source,alias,width,codes:[...codes].sort()});
  }

  const output = new Map();
  const encoder = new TextEncoder();
  for (const {sourceName,source,alias,width,codes} of aliases) {
    const operators = [
      '/CIDInit /ProcSet findresource begin', '12 dict begin', 'begincmap',
      '/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def',
      '/CMapName ' + alias + ' def', '/CMapType 2 def', '1 begincodespacerange',
      '<' + '0'.repeat(width) + '> <' + 'F'.repeat(width) + '>', 'endcodespacerange',
    ];
    for (let offset = 0; offset < codes.length; offset += 100) {
      const group = codes.slice(offset, offset + 100);
      operators.push(group.length + ' beginbfchar');
      for (const code of group) operators.push('<' + code + '> <0020>');
      operators.push('endbfchar');
    }
    operators.push('endcmap', 'CMapName currentdict /CMap defineresource pop', 'end', 'end');
    const copy = source.clone(context);
    const unicode = context.flateStream(encoder.encode(operators.join('\n')));
    copy.set(name('ToUnicode'), context.register(unicode));
    resources.set(alias, context.register(copy));
    output.set(sourceName, alias.toString());
  }
  return output;
}
