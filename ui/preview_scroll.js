  let lastSourceFraction = 0;
  let pauseFraction = null;
  let manualUntil = 0;
  let pointerDown = false;
  let sourceLineAnchors = null;
  let sourceSyncTarget = null;
  let expectedScrollY = null;
  let scrollLayoutObserver = null;

  function invalidatePreviewScrollAnchors() {
    sourceLineAnchors = null;
  }

  function releasePreviewSourceScroll() {
    sourceSyncTarget = null;
  }

  function resetPreviewScroll() {
    releasePreviewSourceScroll();
    lastSourceFraction = 0;
    pauseFraction = null;
    manualUntil = 0;
    pointerDown = false;
    expectedScrollY = null;
  }

  function setPreviewScrollPadding(enabled) {
    document.documentElement.toggleAttribute("data-cw-scroll-past-end", enabled);
  }

  function markScrollIntent() {
    manualUntil = performance.now() + 50;
  }

  function previewHasScrollIntent() {
    return pointerDown || performance.now() < manualUntil;
  }

  window.addEventListener("wheel", markScrollIntent, { passive: true });
  window.addEventListener("touchmove", markScrollIntent, { passive: true });
  window.addEventListener("keydown", event => {
    if (["ArrowDown", "ArrowUp", "PageDown", "PageUp", "Home", "End", " "].includes(event.key)) {
      markScrollIntent();
    }
  });
  window.addEventListener("mousedown", () => { pointerDown = true; });
  window.addEventListener("mouseup", () => { pointerDown = false; });
  window.addEventListener("blur", () => { pointerDown = false; });
  window.addEventListener("scroll", () => {
    const commanded = expectedScrollY !== null && Math.abs(window.scrollY - expectedScrollY) <= 1;
    expectedScrollY = null;
    if (!commanded && previewHasScrollIntent()) {
      pauseFraction = lastSourceFraction;
      releasePreviewSourceScroll();
    }
  }, { passive: true });

  function previewSourceLines(useCache) {
    if (useCache && sourceLineAnchors) return sourceLineAnchors;
    const byLine = new Map();
    for (const node of document.querySelectorAll("[data-source-line]")) {
      const line = Number(node.dataset.sourceLine);
      if (Number.isSafeInteger(line) && line > 0 && !byLine.has(line)) byLine.set(line, node);
    }
    const anchors = Array.from(byLine).sort((a, b) => a[0] - b[0]);
    if (useCache) sourceLineAnchors = anchors;
    return anchors;
  }

  function previewAnchorOffset(node) {
    for (let closed = node.parentElement?.closest("details:not([open])"); closed;
         closed = closed.parentElement?.closest("details:not([open])")) {
      if (node.closest("summary")?.parentElement !== closed) return null;
    }
    const rect = node.getClientRects()[0];
    return rect ? rect.top + window.scrollY : null;
  }

  function previewSourcePosition(position, useCache, interpolate, endLine) {
    const anchors = previewSourceLines(useCache);
    let low = 0;
    let high = anchors.length;
    while (low < high) {
      const mid = (low + high) >>> 1;
      if (anchors[mid][0] <= position) low = mid + 1;
      else high = mid;
    }
    let start = null;
    for (let i = low - 1; i >= 0; i--) {
      const [line, node] = anchors[i];
      const top = previewAnchorOffset(node);
      if (top === null) continue;
      start = { line, top };
      break;
    }
    if (!interpolate) return start?.top;
    let end = null;
    for (let i = low; i < anchors.length; i++) {
      const [line, node] = anchors[i];
      const top = previewAnchorOffset(node);
      if (top === null) continue;
      end = { line, top };
      break;
    }
    if (!start && !end) return undefined;
    start ??= { line: 1, top: 0 };
    if (!end) {
      const body = document.querySelector("main");
      if (!body || endLine <= start.line) return start.top;
      end = { line: endLine, top: body.getBoundingClientRect().bottom + window.scrollY };
    }
    if (end.line <= start.line || end.top <= start.top) return start.top;
    const portion = Math.min(1, Math.max(0, (position - start.line) / (end.line - start.line)));
    return start.top + portion * (end.top - start.top);
  }

  function movePreviewScroll(top) {
    const root = document.scrollingElement;
    const limit = Math.max(0, root.scrollHeight - root.clientHeight);
    top = Math.min(limit, Math.max(0, top));
    if (Math.abs(window.scrollY - top) < 0.5) return;
    expectedScrollY = top;
    window.scrollTo({ left: window.scrollX, top, behavior: "instant" });
  }

  function revealPreviewSourceLine(line) {
    const top = previewSourcePosition(line, true, false);
    if (top !== undefined) movePreviewScroll(top);
  }

  function alignPreviewScroll(target, useCache) {
    const root = document.scrollingElement;
    const padded = document.documentElement.hasAttribute("data-cw-scroll-past-end");
    if (target.lines && !padded && target.percentage >= 1) {
      movePreviewScroll(root.scrollHeight - root.clientHeight);
      return;
    }
    if (target.line > 0) {
      const top = previewSourcePosition(target.line, useCache, false);
      if (top !== undefined || target.lines) movePreviewScroll(top ?? 0);
      return;
    }
    if (target.position > 0) {
      const top = previewSourcePosition(target.position, useCache, true, target.lines + 1);
      if (top !== undefined) {
        movePreviewScroll(top);
        return;
      }
    }
    const padding = padded ? window.innerHeight * 0.7 : 0;
    const extent = Math.max(0, root.scrollHeight - root.clientHeight - padding);
    const fraction = target.percentage;
    movePreviewScroll(extent * (fraction >= 0.98 ? 1 : fraction));
  }

  function scrollPreview(target, useCachedSourceLines = false) {
    const useCache = useCachedSourceLines === true;
    if (Number.isSafeInteger(target.heading) && target.heading > 0) {
      const heading = document.querySelector('main :is(h1,h2,h3,h4,h5,h6)[data-source-line="' + target.heading + '"]');
      if (!heading) return;
      releasePreviewSourceScroll();
      for (let details = heading.parentElement.closest("details:not([open])"); details;
           details = details.parentElement?.closest("details:not([open])")) {
        details.open = true;
      }
      heading.scrollIntoView();
      return;
    }
    if (target.disabled) {
      resetPreviewScroll();
      return;
    }
    if (target.passive && sourceSyncTarget === null) return;
    const fraction = target.percentage;
    lastSourceFraction = fraction;
    if (!target.line && pauseFraction !== null && Math.abs(fraction - pauseFraction) <= 0.03) return;
    pauseFraction = null;

    alignPreviewScroll(target, useCache);
    if (useCache) sourceSyncTarget = target;
  }

  let scrollResizeFrame = 0;

  function trackPreviewScrollLayout(preview) {
    if (scrollLayoutObserver !== null || typeof ResizeObserver !== "function") return;
    scrollLayoutObserver = new ResizeObserver(() => {
      if (!sourceSyncTarget || previewHasScrollIntent()) return;
      if (typeof requestAnimationFrame === "function") {
        if (scrollResizeFrame !== 0) return;
        scrollResizeFrame = requestAnimationFrame(() => {
          scrollResizeFrame = 0;
          if (sourceSyncTarget && !previewHasScrollIntent()) alignPreviewScroll(sourceSyncTarget, true);
        });
        return;
      }
      alignPreviewScroll(sourceSyncTarget, true);
    });
    scrollLayoutObserver.observe(preview);
  }
