  const bufferedPreviewMedia = new Map();
  const bufferedMediaSelector = ".wiki-media[data-preview-media-route]";

  function updateBufferedMediaRow(row, entry) {
    if (entry.rows.get(row)) return;
    const button = row.querySelector("[data-preview-media-load]");
    const status = row.querySelector("[role=status]");
    button.setAttribute("aria-disabled", "true");
    if (!entry.url) {
      status.textContent = entry.failed ? "Could not load in preview." : "Loading…";
      status.hidden = false;
      return;
    }

    const player = document.createElement(entry.kind);
    player.controls = true;
    player.preload = "metadata";
    player.setAttribute("aria-label", row.dataset.previewMediaLabel);
    player.addEventListener("error", () => {
      if (!player.isConnected) return;
      status.textContent = "Could not play in preview.";
      status.hidden = false;
    });
    row.insertBefore(player, status);
    player.src = entry.url;
    const restoreFocus = document.activeElement === button;
    button.hidden = true;
    status.hidden = true;
    if (restoreFocus) player.focus({preventScroll: true});
    entry.rows.set(row, player);
  }

  function syncBufferedPreviewMedia(preview, sameDocument) {
    if (bufferedPreviewMedia.size === 0) return;
    const current = new Map();
    if (sameDocument) {
      for (const row of preview.querySelectorAll(bufferedMediaSelector)) {
        const route = row.dataset.previewMediaRoute;
        if (!bufferedPreviewMedia.has(route)) continue;
        if (!current.has(route)) current.set(route, new Set());
        current.get(route).add(row);
      }
    }
    for (const [route, entry] of bufferedPreviewMedia) {
      const rows = current.get(route);
      for (const [row, player] of entry.rows) {
        if (rows?.has(row)) continue;
        if (player) {
          player.pause();
          player.removeAttribute("src");
          player.load();
        }
        entry.rows.delete(row);
      }
      if (!rows) {
        bufferedPreviewMedia.delete(route);
        entry.controller?.abort();
        if (entry.url) URL.revokeObjectURL(entry.url);
        continue;
      }
      for (const row of rows) updateBufferedMediaRow(row, entry);
    }
  }

  document.addEventListener("click", async event => {
    const button = event.target.closest?.("button[data-preview-media-load]");
    const row = button?.closest(bufferedMediaSelector);
    const preview = row?.closest("main");
    if (!preview) return;
    const {previewMediaRoute: route, previewMediaKind: kind, previewMediaSize: size} = row.dataset;
    if (!/^\/[A-Z2-7]{26,}$/.test(route) || kind !== "audio" && kind !== "video" || bufferedPreviewMedia.has(route)) return;

    const controller = new AbortController();
    const entry = {controller, kind, rows: new Map()};
    bufferedPreviewMedia.set(route, entry);
    syncBufferedPreviewMedia(preview, true);
    try {
      const response = await fetch(previewMediaFetchOrigin + route, {signal: controller.signal});
      if (!response.ok) throw new Error("Media route is unavailable");
      const blob = await response.blob();
      if (blob.size !== Number(size) || !blob.type.startsWith(kind + "/")) throw new Error("Invalid media response");
      if (bufferedPreviewMedia.get(route) !== entry) return;
      entry.url = URL.createObjectURL(blob);
    } catch {
      entry.failed = true;
    }
    entry.controller = null;
    if (bufferedPreviewMedia.get(route) === entry) syncBufferedPreviewMedia(preview, true);
  });

  window.addEventListener("pagehide", () => syncBufferedPreviewMedia(null, false));
