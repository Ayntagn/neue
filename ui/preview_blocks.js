  // Bound the retained markup copy and keep the direct path for small pages.
  const minPreviewPatchLength = 64 * 1024;
  const maxPreviewPatchLength = 2 * 1024 * 1024;
  const codeCopyPrefix = "cyberwriter-copy-code://block/";
  const codeCopySelector = 'a.preview-code-copy[href^="' + codeCopyPrefix + '"]';
  const codeCopyRevision = /(<a class="preview-code-copy" href="cyberwriter-copy-code:\/\/block\/)\d+(\/\d+")/g;
  const chartSelector = diagramSelector + "," + vegaSelector;
  let previewBlockKeys = null;

  function previewScopedElements(scopes, selector) {
    const matches = [];
    for (const scope of scopes) {
      if (scope.matches?.(selector)) matches.push(scope);
      for (const element of scope.querySelectorAll?.(selector) ?? []) matches.push(element);
    }
    return matches;
  }

  function releasePreviewChart(node) {
    if (node.matches(diagramSelector)) releaseMermaidDiagram(node);
    else releaseVegaChart(node);
  }

  function reusePreviewCharts(existing, incoming) {
    if (existing.length === 0) return;
    const chartKey = node => node.matches(diagramSelector) ? diagramKey(node) : vegaKey(node);
    const available = new Map();
    for (const node of existing) {
      const key = chartKey(node);
      if (!available.has(key)) available.set(key, []);
      available.get(key).push(node);
    }
    for (const node of incoming.querySelectorAll(chartSelector)) {
      const prior = available.get(chartKey(node))?.shift();
      if (prior) {
        const line = node.getAttribute("data-source-line");
        if (line === null) prior.removeAttribute("data-source-line");
        else prior.setAttribute("data-source-line", line);
        node.replaceWith(prior);
      }
    }
    for (const nodes of available.values()) for (const node of nodes) releasePreviewChart(node);
  }

  function hashPreviewMarkup(text) {
    let h1 = 0x811c9dc5;
    let h2 = 5381;
    for (let i = 0; i < text.length; i++) {
      const c = text.charCodeAt(i);
      h1 ^= c;
      h1 = Math.imul(h1, 0x01000193);
      h2 = Math.imul(h2, 33) ^ c;
    }
    return text.length + ":" + (h1 >>> 0).toString(36) + ":" + (h2 >>> 0).toString(36);
  }

  function previewBlockKey(node) {
    const markup = node.outerHTML ?? ("\0" + node.nodeType + ":" + node.nodeValue);
    const hasCopy = markup.includes(codeCopyPrefix);
    const normalized = hasCopy ? markup.replace(codeCopyRevision, "$1$2") : markup;
    return hashPreviewMarkup(normalized) + (hasCopy ? ":c" : "");
  }

  function refreshPreviewCopyLinks(previous, incoming, key) {
    if (!key.endsWith(":c")) return true;
    const oldLinks = previewScopedElements([previous], codeCopySelector);
    const nextLinks = previewScopedElements([incoming], codeCopySelector);
    if (oldLinks.length !== nextLinks.length) return false;
    for (let i = 0; i < nextLinks.length; i++) {
      // Copy requests must use the revision registered by the current frame.
      oldLinks[i].setAttribute("href", nextLinks[i].getAttribute("href"));
    }
    return true;
  }

  // All indices refer to the acknowledged body, before this splice.
  function applyPreviewBodyPatch(preview, patch, revision) {
    const {before, start, insert} = patch;
    const end = start + patch.delete;
    const copies = patch.copies ?? 0;
    if (preview.childNodes.length !== before || !Number.isSafeInteger(start) || start < 0 ||
        !Number.isSafeInteger(end) || end < start || end > before ||
        !Number.isSafeInteger(insert) || insert < 0 || !Number.isSafeInteger(copies) || copies < 0) return null;

    const template = document.createElement("template");
    if (insert > 0) template.innerHTML = patch.html;
    if (insert > 0) hydrateInlineNoteEmbeds(template.content, patch.html);
    if (template.content.childNodes.length !== insert) return null;

    const changes = [];
    const queueLine = (anchor, delta) => {
      const line = Number(anchor.getAttribute("data-source-line")) + delta;
      if (!Number.isSafeInteger(line) || line <= 0) return false;
      changes.push([anchor, String(line)]);
      return true;
    };
    for (const shift of patch.shifts || []) {
      const limit = shift.start + shift.count;
      if (!Number.isSafeInteger(shift.start) || shift.start < 0 || !Number.isSafeInteger(limit) ||
          limit <= shift.start || limit > before || (end > start && shift.start < end && limit > start) ||
          !Number.isSafeInteger(shift.delta)) return null;
      for (let index = shift.start; index < limit; index++) {
        const node = preview.childNodes[index];
        if (node.nodeType !== Node.ELEMENT_NODE) return null;
        if (node.hasAttribute("data-source-line") && !queueLine(node, shift.delta)) return null;
        for (const anchor of node.querySelectorAll("[data-source-line]")) {
          if (!queueLine(anchor, shift.delta)) return null;
        }
      }
    }

    const removed = [];
    const after = preview.childNodes[end] || null;
    for (let index = start; index < end; index++) removed.push(preview.childNodes[index]);

    // Validate before moving nodes so a rejected patch can request a resync.
    if (copies > 0) {
      const keptCount = preview.querySelectorAll(codeCopySelector).length -
        previewScopedElements(removed, codeCopySelector).length;
      if (keptCount + template.content.querySelectorAll(codeCopySelector).length !== copies) return null;
    }
    previewBlockKeys = null;
    reusePreviewCharts(previewScopedElements(removed, chartSelector), template.content);
    const inserted = Array.from(template.content.childNodes);
    for (const node of removed) if (node.parentNode === preview) node.remove();
    if (insert > 0) preview.insertBefore(template.content, after);
    for (const [anchor, line] of changes) {
      anchor.setAttribute("data-source-line", line);
    }
    if (copies > 0) {
      const links = preview.querySelectorAll(codeCopySelector);
      for (let i = 0; i < links.length; i++) {
        links[i].setAttribute("href", codeCopyPrefix + revision + "/" + (i + 1));
      }
    }
    return inserted;
  }

  function replacePreviewBody(preview, html, reuse) {
    // Keep unchanged readers, media players and local images mounted during edits.
    const track = html.length <= maxPreviewPatchLength &&
      (html.length >= minPreviewPatchLength || html.includes('class="wiki-pdf-embed"') || html.includes('class="wiki-media"') ||
        html.includes('cyberwriter-preview-image') || html.includes("data-cw-svg-transform="));
    const previous = previewBlockKeys;
    previewBlockKeys = null;

    if (!track || !reuse || previous?.length !== preview.childNodes.length) {
      const charts = preview.querySelectorAll(chartSelector);
      if (!track && (!reuse || charts.length === 0)) {
        for (const chart of charts) releasePreviewChart(chart);
        preview.innerHTML = html;
        hydrateInlineNoteEmbeds(preview, html);
        return Array.from(preview.childNodes);
      }
      const frame = document.createElement("template");
      frame.innerHTML = html;
      if (track) previewBlockKeys = Array.from(frame.content.childNodes, previewBlockKey);
      hydrateInlineNoteEmbeds(frame.content, html);
      if (reuse) reusePreviewCharts(charts, frame.content);
      else for (const chart of charts) releasePreviewChart(chart);
      preview.replaceChildren(frame.content);
      return Array.from(preview.childNodes);
    }

    const frame = document.createElement("template");
    frame.innerHTML = html;
    const incoming = Array.from(frame.content.childNodes);
    const next = incoming.map(previewBlockKey);
    hydrateInlineNoteEmbeds(frame.content, html);
    const current = Array.from(preview.childNodes);
    let first = 0;
    let oldEnd = previous.length;
    let newEnd = next.length;
    const keep = (oldIndex, newIndex) => {
      if (previous[oldIndex] !== next[newIndex] ||
          !refreshPreviewCopyLinks(current[oldIndex], incoming[newIndex], next[newIndex])) return false;
      incoming[newIndex].remove();
      return true;
    };
    while (first < oldEnd && first < newEnd && keep(first, first)) {
      first++;
    }
    while (first < oldEnd && first < newEnd && keep(oldEnd - 1, newEnd - 1)) {
      oldEnd--;
      newEnd--;
    }

    const removed = current.slice(first, oldEnd);
    reusePreviewCharts(previewScopedElements(removed, chartSelector), frame.content);
    const inserted = Array.from(frame.content.childNodes);
    for (const node of removed) {
      if (node.parentNode === preview) node.remove();
    }
    if (first < newEnd) preview.insertBefore(frame.content, current[oldEnd] ?? null);
    previewBlockKeys = next;
    return inserted;
  }

  function releasePreviewNodeResources(root) {
    const stack = Array.from(root.childNodes ?? []);
    while (stack.length > 0) {
      const node = stack.pop();
      if (!node || node.nodeType !== Node.ELEMENT_NODE) continue;
      const tag = node.tagName;
      if (tag === "CANVAS") {
        node.width = 0;
        node.height = 0;
      } else if (tag === "IMG") {
        node.removeAttribute?.("src");
        node.removeAttribute?.("srcset");
      } else if (tag === "VIDEO" || tag === "AUDIO") {
        node.pause?.();
        node.removeAttribute?.("src");
        node.load?.();
      }
      if (node.childNodes && node.childNodes.length > 0) {
        for (let i = 0; i < node.childNodes.length; i++) stack.push(node.childNodes[i]);
      }
    }
  }

  function clearPreviewBody(preview) {
    previewBlockKeys = null;
    for (const chart of preview.querySelectorAll(chartSelector)) releasePreviewChart(chart);
    releasePreviewNodeResources(preview);
    preview.replaceChildren();
  }

  function rememberPreviewReadingPosition(preview) {
    const details = new Map();
    const code = new Map();
    // Keep only source positions and display state while the DOM is detached.
    for (const node of preview.querySelectorAll("details.markdown-details[data-source-line]")) {
      details.set(Number(node.dataset.sourceLine), node.hasAttribute("open"));
    }
    for (const pre of preview.querySelectorAll("pre[data-code-lines][data-source-line]")) {
      const expanded = pre.parentElement.hasAttribute("data-code-expanded");
      if (expanded || pre.scrollLeft || pre.scrollTop) {
        code.set(Number(pre.dataset.sourceLine), {expanded, x: pre.scrollLeft, y: pre.scrollTop});
      }
    }
    return {details, code};
  }

  function restorePreviewReadingPosition(preview, {details, code}) {
    if (details.size > 0) {
      for (const node of preview.querySelectorAll("details.markdown-details[data-source-line]")) {
        const open = details.get(Number(node.dataset.sourceLine));
        if (open !== undefined) node.open = open;
      }
    }
    if (code.size > 0) {
      for (const pre of preview.querySelectorAll("pre[data-code-lines][data-source-line]")) {
        const position = code.get(Number(pre.dataset.sourceLine));
        if (!position) continue;
        const block = pre.parentElement;
        const toggle = block.querySelector(":scope > .preview-code-header > .preview-code-toggle");
        if (toggle) setPreviewCodeExpanded(block, toggle, position.expanded);
        pre.scrollLeft = position.x;
        pre.scrollTop = position.y;
      }
    }
  }
