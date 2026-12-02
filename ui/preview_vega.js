
  const vegaSelector = "[data-vega-preview]";
  const localVegaURL = /^cyberwriter-local-assets:\/\/localhost\/[A-Z2-7]{26,}$/;
  const vegaViews = new Map();
  const vegaJobs = new Map();
  const vegaFormatLibraries = new WeakSet();
  const vegaParallelism = 2;
  let vegaQueue = new Set();
  let vegaInFlight = 0;
  let vegaDrainScheduled = false;
  let vegaViewportWatched = false;
  let vegaObserver;
  let vegaPriorityDirty = false;
  let vegaPageClosed = false;

  function vegaKey(node) {
    return JSON.stringify([node.className, node.firstElementChild.textContent]);
  }

  function releaseVegaChart(node) {
    const job = vegaJobs.get(node);
    if (job) retireVegaJob(job);
    const view = vegaViews.get(node);
    vegaViews.delete(node);
    if (view) {
      view.controller.abort();
      view.result.finalize();
    }
  }

  function retireVegaJob(job) {
    const {node, controller} = job;
    if (vegaJobs.get(node) !== job) return;
    vegaJobs.delete(node);
    if (vegaQueue.delete(job)) vegaObserver?.unobserve(node);
    if (!vegaViews.has(node)) controller?.abort();
    for (const request of job.localRequests ?? []) {
      request.jobs.delete(job);
      if (request.controller && request.jobs.size === 0) {
        job.localLoads.delete(request.url);
        request.controller.abort();
      }
    }
    job.resolve();
  }

  function vegaConfig() {
    const body = getComputedStyle(document.body);
    const ink = body.getPropertyValue("--pdf-chart-ink").trim() || body.color;
    return {
      background: "transparent", view: { stroke: "transparent" },
      title: { color: ink, subtitleColor: ink },
      axis: { labelColor: ink, titleColor: ink, gridColor: "rgba(128,128,128,.25)",
        domainColor: "rgba(128,128,128,.5)", tickColor: "rgba(128,128,128,.5)" },
      legend: { labelColor: ink, titleColor: ink },
    };
  }

  function vegaDataLoader(options, signal) {
    const loader = window.vega.loader({ http: { credentials: "omit", referrerPolicy: "no-referrer", signal } });
    const load = loader.load.bind(loader);
    loader.load = async (source, options) => {
      const raw = source.trim();
      const url = new URL(raw.startsWith("//") ? "https:" + raw : raw);
      if (!["http:", "https:", "data:"].includes(url.protocol) || url.username || url.password) {
        throw new Error("Unavailable chart data source");
      }
      return load(url.href, options);
    };
    if (options.blockLinks) {
      const sanitize = loader.sanitize.bind(loader);
      loader.sanitize = async (source, request) => {
        if (request?.context === "href") throw new Error("Chart links are disabled here");
        return sanitize(source, request);
      };
    }
    return loader;
  }

  // D3's object converter uses dynamic code generation. Read rows and give
  // Vega the same columns and string cells for its own type inference.
  function delimitedData(delimiter) {
    const read = (text, format) => {
      const parser = window.d3.dsvFormat(delimiter ?? format.delimiter);
      const rows = parser.parseRows(String(text).replace(/^\uFEFF/, ""));
      const columns = format?.header ?? rows.shift() ?? [];
      const values = rows.map(row => Object.fromEntries(columns.map((name, index) => [name, row[index] ?? ""])));
      values.columns = columns;
      return values;
    };
    read.responseType = "text";
    return read;
  }

  function vegaError(node, message, options, invalidJSON = false) {
    node.dataset.vegaDone = "error";
    const status = document.createElement("pre");
    status.className = "vega-error";
    status.setAttribute("role", "status");
    status.textContent = options.errorText?.(message) ?? "Vega: " + (invalidJSON ? "invalid JSON - " : "") + message;
    node.append(status);
  }

  function loadLocalVegaValues(job, url) {
    let request = job.localLoads.get(url);
    if (!request) {
      const controller = new AbortController();
      request = {url, controller, jobs: new Set()};
      request.promise = (async () => {
        const response = await fetch(url, {credentials: "omit", signal: controller.signal});
        if (!response.ok) throw new Error("Unavailable local chart data");
        return {
          text: new TextDecoder("utf-8", {ignoreBOM: true}).decode(await response.arrayBuffer()),
          json: response.headers.get("Content-Type") === "application/json",
        };
      })().finally(() => {
        request.controller = null;
        request.jobs.clear();
      });
      job.localLoads.set(url, request);
    }
    if (request.controller) {
      (job.localRequests ??= new Set()).add(request);
      request.jobs.add(job);
    }
    return request.promise;
  }

  async function hydrateLocalVegaValues(spec, job) {
    const pending = [];
    function visit(value) {
      if (!value || typeof value !== "object") return;
      if (Array.isArray(value)) {
        for (const child of value) visit(child);
        return;
      }
      for (const [key, child] of Object.entries(value)) {
        if (key === "values") continue;
        if (key === "data") {
          for (const data of Array.isArray(child) ? child : [child]) {
            const url = data?.url;
            if (typeof url !== "string" || !localVegaURL.test(url)) continue;
            pending.push(loadLocalVegaValues(job, url).then(({text, json}) => {
              data.values = json ? JSON.parse(text) : text;
              delete data.url;
            }));
          }
        }
        visit(child);
      }
    }
    visit(spec);
    await Promise.all(pending);
  }

  async function renderVegaChart(job) {
    const {node, embed, options, controller} = job;
    const active = () => vegaJobs.get(node) === job && node.isConnected;
    let spec;
    try {
      spec = JSON.parse(node.firstElementChild.textContent);
    } catch (error) {
      vegaError(node, error.message, options, true);
      return;
    }
    if (!spec || typeof spec !== "object" || Array.isArray(spec)) {
      vegaError(node, "expected a chart specification object", options);
      return;
    }
    let mode = node.classList.contains("vega") ? "vega" : "vega-lite";
    if (typeof spec.$schema === "string") {
      if (spec.$schema.includes("vega-lite")) mode = "vega-lite";
      else if (spec.$schema.includes("/vega/")) mode = "vega";
    }
    if (mode === "vega-lite" && spec.width === undefined &&
      !spec.facet && !spec.repeat && !spec.hconcat && !spec.vconcat && !spec.concat) {
      spec.width = "container";
    }
    // Embed options belong to the preview host, while the note supplies the spec.
    if (spec.usermeta && typeof spec.usermeta === "object") delete spec.usermeta.embedOptions;
    const stage = document.createElement("div");
    stage.className = "vega-stage";
    try {
      if (node.hasAttribute("data-vega-scoped-values")) await hydrateLocalVegaValues(spec, job);
      if (!active()) return;
      node.append(stage);
      const result = await embed(stage, spec, {
        actions: false, mode, renderer: "svg", config: vegaConfig(), ast: true, loader: vegaDataLoader(options, controller.signal),
      });
      if (!active()) {
        result.finalize();
        return;
      }
      vegaViews.set(node, {result, controller});
      node.dataset.vegaDone = "rendered";
    } catch (error) {
      stage.remove();
      if (active()) vegaError(node, error?.message || String(error), options);
    }
  }

  function watchVegaViewport() {
    if (vegaViewportWatched) return;
    vegaViewportWatched = true;
    const markDirty = () => { vegaPriorityDirty = true; };
    window.addEventListener("scroll", markDirty, { passive: true });
    window.addEventListener("resize", markDirty, { passive: true });
    window.visualViewport?.addEventListener("scroll", markDirty, { passive: true });
    window.visualViewport?.addEventListener("resize", markDirty, { passive: true });
    if (typeof IntersectionObserver === "function") {
      vegaObserver = new IntersectionObserver(entries => {
        for (const entry of entries) {
          const job = vegaJobs.get(entry.target);
          if (!vegaQueue.has(job) || job.intersecting === entry.isIntersecting) continue;
          job.intersecting = entry.isIntersecting;
          markDirty();
        }
      });
    }
  }

  function prioritizeVegaQueue() {
    if (!vegaPriorityDirty) return;
    vegaPriorityDirty = false;
    if (vegaQueue.size < 2) return;
    const top = window.visualViewport?.offsetTop ?? 0;
    const bottom = top + (window.visualViewport?.height || window.innerHeight);
    const ranked = Array.from(vegaQueue, job => {
      if (!job.options.prioritizeViewport) return {job, distance: 0};
      const bounds = job.node.getBoundingClientRect();
      const distance = Math.max(0, bounds.top - bottom, top - bounds.bottom);
      return {job, distance: job.intersecting && distance === 0 ? -1 : distance};
    });
    ranked.sort((a, b) => a.distance - b.distance);
    vegaQueue = new Set(ranked.map(({job}) => job));
  }

  function scheduleVegaQueue() {
    if (vegaDrainScheduled || vegaPageClosed || vegaInFlight >= vegaParallelism || vegaQueue.size === 0) return;
    vegaDrainScheduled = true;
    // Frame-driven scroll restoration and heading jumps run before ranking.
    queueMicrotask(() => {
      vegaDrainScheduled = false;
      if (vegaPageClosed) return;
      prioritizeVegaQueue();
      for (const job of vegaQueue) {
        if (vegaInFlight >= vegaParallelism) break;
        const {node} = job;
        if (!node.isConnected) {
          retireVegaJob(job);
          continue;
        }
        vegaQueue.delete(job);
        vegaObserver?.unobserve(node);
        vegaInFlight++;
        job.controller = new AbortController();
        void renderVegaChart(job).finally(() => {
          // Cancellation revokes resources immediately. The slot remains
          // occupied until the underlying render actually settles.
          vegaInFlight--;
          retireVegaJob(job);
          scheduleVegaQueue();
        });
      }
    });
  }

  async function renderVegaCharts(scopes, options = {}) {
    const embed = window.vegaEmbed;
    const vega = window.vega;
    if (!scopes || vegaPageClosed || typeof embed !== "function" || typeof vega?.parse !== "function" ||
      typeof window.d3?.dsvFormat !== "function") return;
    if (!vegaFormatLibraries.has(vega)) {
      vega.formats("csv", delimitedData(","));
      vega.formats("tsv", delimitedData("\t"));
      vega.formats("dsv", delimitedData());
      vegaFormatLibraries.add(vega);
    }
    const charts = new Set();
    for (const scope of Array.isArray(scopes) ? scopes : [scopes]) {
      if (scope.matches?.(vegaSelector)) charts.add(scope);
      for (const node of scope.querySelectorAll?.(vegaSelector) ?? []) charts.add(node);
    }
    if (!charts.size) return;
    const localLoads = new Map();
    const pending = [];
    for (const node of charts) {
      const current = vegaJobs.get(node);
      if (current) {
        pending.push(current.completion);
        continue;
      }
      if (node.dataset.vegaDone || !node.isConnected) continue;
      const job = {node, embed, options, localLoads, intersecting: false};
      job.completion = new Promise(resolve => { job.resolve = resolve; });
      pending.push(job.completion);
      node.dataset.vegaDone = "pending";
      vegaJobs.set(node, job);
      vegaQueue.add(job);
      if (options.prioritizeViewport) {
        watchVegaViewport();
        vegaPriorityDirty = true;
        vegaObserver?.observe(node);
      }
    }
    scheduleVegaQueue();
    await Promise.all(pending);
  }

  window.addEventListener("cyberwriter:vega-ready", () => {
    const preview = document.querySelector("main, article.markdown-body");
    renderVegaCharts(preview, { prioritizeViewport: preview?.hasAttribute("data-live-preview") });
  }, { once: true });

  window.addEventListener("pagehide", event => {
    if (event.persisted) return;
    vegaPageClosed = true;
    for (const node of vegaJobs.keys()) releaseVegaChart(node);
    for (const node of vegaViews.keys()) releaseVegaChart(node);
    vegaObserver?.disconnect();
  });
