import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import vm from "node:vm";

const scripts = ["mermaid", "vega", "scroll", "blocks"].map(name =>
  readFileSync(new URL(`../../ui/preview_${name}.js`, import.meta.url), "utf8")).join("\n");
const mathRenderer = readFileSync(new URL("../../ui/preview_math.go", import.meta.url), "utf8")
  .match(/const previewMathRenderer = `([^]*?)`/)[1];
const expandCode = readFileSync(new URL("../../ui/preview_code.go", import.meta.url), "utf8")
  .match(/function setPreviewCodeExpanded\([^]*?\n  \}/)[0];

class Element {
  constructor(tagName, attributes = {}, children = []) {
    this.tagName = tagName;
    this.nodeType = tagName === "#fragment" ? 11 : 1;
    this.attributes = { ...attributes };
    this.childNodes = [];
    this.parentNode = null;
    this.textContent = "";
    this.top = 0;
    this.dataset = new Proxy({}, {
      get: (_, name) => this.attributes[dataAttribute(name)],
      set: (_, name, value) => {
        this.setAttribute(dataAttribute(name), value);
        return true;
      },
    });
    this.classList = { contains: name => this.className.split(/\s+/).includes(name) };
    this.style = { setProperty() {} };
    this.append(...children);
  }

  get className() { return this.attributes.class ?? ""; }
  set className(value) { this.attributes.class = value; }
  get firstElementChild() { return this.childNodes[0]; }
  get parentElement() { return this.parentNode; }
  get open() { return this.hasAttribute("open"); }
  set open(value) { this.toggleAttribute("open", value); }
  get isConnected() { return this.tagName === "#document" || !!this.parentNode?.isConnected; }
  get outerHTML() {
    const attributes = Object.entries(this.attributes).map(([name, value]) => ` ${name}="${value}"`).join("");
    return `<${this.tagName}${attributes}>${this.textContent}${this.childNodes.map(child => child.outerHTML).join("")}</${this.tagName}>`;
  }

  getAttribute(name) { return this.attributes[name] ?? null; }
  hasAttribute(name) { return name in this.attributes; }
  setAttribute(name, value) { this.attributes[name] = String(value); }
  removeAttribute(name) { delete this.attributes[name]; }
  toggleAttribute(name, enabled) {
    if (enabled) this.setAttribute(name, "");
    else this.removeAttribute(name);
  }
  getBoundingClientRect() { return { top: this.top, bottom: this.top + 20 }; }
  matches(selector) {
    return selector.split(",").some(part => {
      if (part.trim() === ".math-inline" || part.trim() === ".math-display") return this.classList.contains(part.trim().slice(1));
      if (part === "main" || part === " article.markdown-body") return this.tagName === "main";
      if (part === "pre.mermaid") return this.tagName === "pre" && this.classList.contains("mermaid");
      if (part === "details.markdown-details[data-source-line]") {
        return this.tagName === "details" && this.classList.contains("markdown-details") && this.hasAttribute("data-source-line");
      }
      if (part === "pre[data-code-lines][data-source-line]") {
        return this.tagName === "pre" && this.hasAttribute("data-code-lines") && this.hasAttribute("data-source-line");
      }
      if (part === "[data-source-line]") return this.hasAttribute("data-source-line");
      if (part.startsWith("[data-vega-preview]")) {
        return this.hasAttribute("data-vega-preview") && (!part.includes(":not") || !this.hasAttribute("data-vega-done"));
      }
      if (part.startsWith("a.preview-code-copy")) {
        return this.tagName === "a" && this.classList.contains("preview-code-copy") &&
          this.getAttribute("href")?.startsWith("cyberwriter-copy-code://block/");
      }
      assert.fail(`Unexpected selector: ${part}`);
    });
  }

  closest(selector) {
    return this.matches(selector) ? this : this.parentNode?.closest(selector);
  }

  querySelectorAll(selector) {
    return this.childNodes.flatMap(child => [
      ...(child.matches(selector) ? [child] : []), ...child.querySelectorAll(selector),
    ]);
  }

  querySelector(selector) {
    if (selector === ":scope > .preview-code-header > .preview-code-toggle") {
      const header = this.childNodes.find(node => node.classList.contains("preview-code-header"));
      return header?.childNodes.find(node => node.classList.contains("preview-code-toggle")) ?? null;
    }
    return this.querySelectorAll(selector)[0] ?? null;
  }

  append(...children) { for (const child of children) this.insertBefore(child, null); }
  insertBefore(child, after) {
    if (child.nodeType === 11) {
      for (const item of child.childNodes.slice()) this.insertBefore(item, after);
      return;
    }
    child.remove();
    const index = after === null ? this.childNodes.length : this.childNodes.indexOf(after);
    assert.ok(index >= 0);
    this.childNodes.splice(index, 0, child);
    child.parentNode = this;
  }
  replaceChildren(...children) {
    for (const child of this.childNodes.slice()) child.remove();
    this.append(...children);
  }
  replaceWith(replacement) {
    this.parentNode.insertBefore(replacement, this);
    this.remove();
  }
  remove() {
    if (!this.parentNode) return;
    const siblings = this.parentNode.childNodes;
    siblings.splice(siblings.indexOf(this), 1);
    this.parentNode = null;
  }
}

function dataAttribute(name) {
  return "data-" + name.replace(/[A-Z]/g, character => "-" + character.toLowerCase());
}

function runtime(preview, { templates = new Map(), intersection = false, fetch } = {}) {
  const page = new Element("#document", {}, [preview]);
  const window = Object.assign(new EventTarget(), { innerHeight: 100 });
  const seen = new Set();
  let onIntersection;
  class IntersectionObserver {
    constructor(callback) { onIntersection = callback; }
    observe(node) { seen.add(node); }
    unobserve(node) { seen.delete(node); }
    disconnect() { seen.clear(); }
  }
  const document = {
    body: page, documentElement: page,
    querySelector: selector => page.querySelector(selector),
    querySelectorAll: selector => page.querySelectorAll(selector),
    createElement(tagName) {
      if (tagName !== "template") return new Element(tagName);
      const content = new Element("#fragment");
      return { content, set innerHTML(html) { content.append(...templates.get(html)()); } };
    },
  };
  Object.defineProperty(preview, "innerHTML", {
    set(html) { preview.replaceChildren(...templates.get(html)()); },
  });
  const context = vm.createContext({ window, document, fetch, AbortController, URL, Node: { ELEMENT_NODE: 1 },
    getComputedStyle: () => ({ backgroundColor: "rgb(255, 255, 255)", color: "rgb(0, 0, 0)", getPropertyValue: () => "" }),
    IntersectionObserver: intersection ? IntersectionObserver : undefined,
    queueMicrotask,
    // These fixtures contain no inline note templates.
    hydrateInlineNoteEmbeds() {},
  });
  vm.runInContext(scripts + "\n" + expandCode + "\nfunction preparePreviewMath() {}\n" + mathRenderer, context);
  return { window, document, seen,
    intersection(entries) { onIntersection(entries); },
    call(name, ...args) { return vm.runInContext(name, context)(...args); } };
}

function paragraph(line, text) {
  const block = new Element("p", { "data-source-line": String(line) });
  block.textContent = text;
  return block;
}

function copyBlock(line, revision, index) {
  const link = new Element("a", { class: "preview-code-copy", href: `cyberwriter-copy-code://block/${revision}/${index}` });
  return new Element("div", { "data-source-line": String(line) }, [link]);
}

function chart(id, top = 0) {
  const spec = new Element("code", { class: "vega-source" });
  spec.textContent = JSON.stringify({ id });
  const block = new Element("div", { class: "vega", "data-vega-preview": "" }, [spec]);
  block.top = top;
  return block;
}

function diagram(source) {
  const block = new Element("pre", { class: "mermaid", "data-mermaid-background": "transparent" });
  block.textContent = source;
  return block;
}

function deferredCharts(window) {
  const started = [];
  const finished = [];
  const resolve = new Map();
  window.vega = { parse() {}, formats() {}, loader: () => ({ load() {} }) };
  window.d3 = { dsvFormat() {} };
  window.vegaEmbed = (_, spec) => {
    started.push(spec.id);
    return new Promise(done => resolve.set(spec.id, () => done({ finalize: () => finished.push(spec.id) })));
  };
  return { started, finished, complete: id => resolve.get(id)() };
}

const flush = () => new Promise(setImmediate);

test("a body patch returns live top-level nodes and keeps line anchors and code copies equivalent to a full frame", () => {
  const lead = copyBlock(1, 1, 1);
  const removed = paragraph(3, "old body");
  const priorChart = chart("same");
  priorChart.dataset.sourceLine = 4;
  const tail = copyBlock(9, 1, 2);
  const preview = new Element("main", {}, [lead, removed, priorChart, tail]);
  const makeInsert = () => {
    const sameChart = chart("same");
    sameChart.dataset.sourceLine = 8;
    return [paragraph(3, "new body"), sameChart, copyBlock(11, 2, 2)];
  };
  const { call } = runtime(preview, { templates: new Map([["insert", makeInsert]]) });

  const changed = call("applyPreviewBodyPatch", preview, {
    before: 4, start: 1, delete: 2, insert: 3, html: "insert", copies: 3,
    shifts: [{ start: 3, count: 1, delta: 5 }],
  }, 2);
  assert.deepEqual(Array.from(changed), preview.childNodes.slice(1, 4));
  assert.deepEqual(preview.childNodes.map(node => node.dataset.sourceLine), ["1", "3", "8", "11", "14"]);
  assert.deepEqual(preview.querySelectorAll("a.preview-code-copy[href^=\"cyberwriter-copy-code://block/\"]")
    .map(node => node.getAttribute("href")), [
    "cyberwriter-copy-code://block/2/1", "cyberwriter-copy-code://block/2/2", "cyberwriter-copy-code://block/2/3",
  ]);
  assert.equal(preview.childNodes[0], lead);
  assert.equal(preview.childNodes[2], priorChart);
  assert.equal(preview.childNodes[4], tail);
  assert.equal(removed.isConnected, false);
});

test("a rejected copy count leaves the acknowledged body untouched", () => {
  const retained = copyBlock(1, 1, 1);
  const removed = paragraph(2, "old body");
  const preview = new Element("main", {}, [retained, removed]);
  const { call } = runtime(preview, { templates: new Map([["insert", () => [copyBlock(2, 2, 2)]]]) });
  const patch = { before: 2, start: 1, delete: 1, insert: 1, html: "insert", copies: 3 };
  assert.equal(Boolean(call("applyPreviewBodyPatch", preview, patch, 2)), false);
  assert.deepEqual(preview.childNodes, [retained, removed]);
  assert.equal(retained.firstElementChild.getAttribute("href"), "cyberwriter-copy-code://block/1/1");
});

test("a single disclosure patch matches the full nested DOM and scans only its formulas", () => {
  const formula = value => new Element("span", { class: "math-inline" }, [paragraph(4, value)]);
  const disclosure = (line, word) => new Element("details", { "data-source-line": String(line), open: "" }, [
    new Element("summary", {}, [paragraph(line + 1, "Summary")]),
    new Element("details", { "data-source-line": String(line + 2) }, [
      new Element("summary", {}, [paragraph(line + 3, "Nested")]),
      formula(word),
    ]),
  ]);
  const before = disclosure(1, "unchanged");
  const after = disclosure(15, "unchanged");
  const preview = new Element("main", {}, [before, disclosure(8, "old"), after]);
  const { call, window } = runtime(preview, { templates: new Map([["detail", () => [disclosure(8, "new")]]]) });
  const expected = new Element("main", {}, [disclosure(1, "unchanged"), disclosure(8, "new"), disclosure(15, "unchanged")]);
  const changed = call("applyPreviewBodyPatch", preview, { before: 3, start: 1, delete: 1, insert: 1, html: "detail" }, 2);
  assert.equal(preview.outerHTML, expected.outerHTML);
  assert.equal(preview.childNodes[0], before);
  assert.equal(preview.childNodes[2], after);
  const rendered = [];
  window.katex = { render: (_, element) => rendered.push(element) };
  call("renderMath", changed);
  assert.deepEqual(rendered, changed[0].querySelectorAll(".math-inline"));
  call("renderMath", changed);
  assert.equal(rendered.length, 1);
});

test("eligible full frames retain unchanged blocks and return only the new nodes", () => {
  const preview = new Element("main");
  const first = "first".padEnd(64 * 1024);
  const second = "second".padEnd(64 * 1024);
  const { call } = runtime(preview, { templates: new Map([
    [first, () => [copyBlock(1, 1, 1), paragraph(3, "first"), paragraph(5, "tail")]],
    [second, () => [copyBlock(1, 2, 1), paragraph(3, "second"), paragraph(5, "tail")]],
  ]) });
  call("replacePreviewBody", preview, first, false);
  const [lead, , tail] = preview.childNodes;
  const changed = call("replacePreviewBody", preview, second, true);
  assert.equal(preview.childNodes[0], lead);
  assert.equal(preview.childNodes[2], tail);
  assert.deepEqual(Array.from(changed), [preview.childNodes[1]]);
  assert.equal(lead.firstElementChild.getAttribute("href"), "cyberwriter-copy-code://block/2/1");
});

test("detaching frees the document nodes and keeps disclosure and code display state", () => {
  const build = () => {
    const disclosure = new Element("details", {class: "markdown-details", "data-source-line": "2"});
    const toggle = new Element("button", {class: "preview-code-toggle", "aria-expanded": "false"});
    const header = new Element("div", {class: "preview-code-header"}, [toggle]);
    const pre = new Element("pre", {"data-code-lines": "1\n2", "data-source-line": "5"});
    const block = new Element("div", {"data-compact-code": "go"}, [header, pre]);
    return {disclosure, toggle, pre, block};
  };
  const before = build();
  before.disclosure.open = true;
  before.block.toggleAttribute("data-code-expanded", true);
  before.pre.scrollTop = 20;
  before.pre.scrollLeft = 12;
  const preview = new Element("main", {}, [before.disclosure, before.block]);
  const {call} = runtime(preview);
  const readingPosition = call("rememberPreviewReadingPosition", preview);
  call("clearPreviewBody", preview);
  assert.equal(preview.childNodes.length, 0);
  assert.equal(before.disclosure.isConnected, false);
  const reloaded = build();
  preview.append(reloaded.disclosure, reloaded.block);
  call("restorePreviewReadingPosition", preview, readingPosition);
  assert.equal(reloaded.disclosure.open, true);
  assert.equal(reloaded.toggle.getAttribute("aria-expanded"), "true");
  assert.equal(reloaded.pre.scrollTop, 20);
  assert.equal(reloaded.pre.scrollLeft, 12);
});

test("Vega fills two slots with visible charts, then follows the viewport to the next charts", async () => {
  const far = chart("far", 500), visible = chart("visible", 20),
    lower = chart("lower", 60), near = chart("near", 120), next = chart("next", 700);
  const preview = new Element("main", {}, [far, visible, lower, near, next]);
  const { window, call, seen, intersection } = runtime(preview, { intersection: true });
  const { started, complete } = deferredCharts(window);

  const rendering = call("renderVegaCharts", preview, { prioritizeViewport: true });
  await flush();
  assert.deepEqual(started, ["visible", "lower"]);
  assert.deepEqual([...seen], [far, near, next]);

  far.top = 10;
  near.top = -400;
  next.top = 40;
  intersection([{ target: next, isIntersecting: true }]);
  complete("visible");
  await flush();
  assert.deepEqual(started, ["visible", "lower", "next"]);
  complete("lower");
  await flush();
  assert.deepEqual(started, ["visible", "lower", "next", "far"]);
  complete("next");
  await flush();
  assert.deepEqual(started, ["visible", "lower", "next", "far", "near"]);
  complete("far");
  complete("near");
  await rendering;
  assert.ok(preview.childNodes.every(node => node.dataset.vegaDone === "rendered"));
});

test("Vega releases removed views and finalizes results that arrive after document switch or pagehide", async () => {
  const removed = chart("removed"), old = chart("old"), pending = chart("pending"), drop = chart("drop");
  const switched = chart("switched"), next = chart("next"), queued = chart("queued");
  const preview = new Element("main", {}, [removed, old, pending, drop]);
  const { window, call } = runtime(preview, { templates: new Map([["switched", () => [switched, next, queued]]]) });
  const { started, complete, finished } = deferredCharts(window);

  call("renderVegaCharts", preview);
  await flush();
  assert.deepEqual(started, ["removed", "old"]);
  complete("removed");
  await flush();
  call("applyPreviewBodyPatch", preview, { before: 4, start: 0, delete: 1, insert: 0 }, 2);
  assert.deepEqual(finished, ["removed"]);

  call("replacePreviewBody", preview, "switched", false);
  call("renderVegaCharts", preview);
  await flush();
  assert.deepEqual(started, ["removed", "old", "pending"], "cancelled work occupies its slot until it settles");
  complete("old");
  await flush();
  const expected = ["removed", "old", "pending", "switched"];
  assert.deepEqual(started, expected, "only one slot became available");
  assert.deepEqual(finished, ["removed", "old"]);
  window.dispatchEvent(new Event("pagehide"));
  complete("pending");
  complete("switched");
  await flush();
  assert.deepEqual(finished, expected);
  assert.deepEqual(started, expected);
  assert.notEqual(switched.dataset.vegaDone, "rendered");
});

test("a shared local Vega request aborts when its final chart is removed", async () => {
  const charts = [chart("first"), chart("second")];
  const url = "cyberwriter-local-assets://localhost/AAAAAAAAAAAAAAAAAAAAAAAAAA";
  for (const node of charts) {
    node.setAttribute("data-vega-scoped-values", "");
    node.firstElementChild.textContent = JSON.stringify({ data: { url } });
  }
  const preview = new Element("main", {}, charts);
  const requested = [];
  const aborted = [];
  const fetch = (url, { signal }) => new Promise((_, reject) => {
    requested.push(url);
    signal?.addEventListener("abort", () => { aborted.push(url); reject(signal.reason); }, { once: true });
  });
  const { window, call } = runtime(preview, { fetch });
  deferredCharts(window);

  const rendering = call("renderVegaCharts", preview);
  await flush();
  assert.deepEqual(requested, [url]);
  call("applyPreviewBodyPatch", preview, { before: 2, start: 0, delete: 1, insert: 0 }, 2);
  assert.deepEqual(aborted, []);
  call("applyPreviewBodyPatch", preview, { before: 1, start: 0, delete: 1, insert: 0 }, 3);
  await rendering;
  assert.deepEqual(aborted, [url]);
});

test("a removed Vega chart aborts its remote data request", async () => {
  const preview = new Element("main", {}, [chart("remote")]);
  const { window, call } = runtime(preview);
  deferredCharts(window);
  const requested = [];
  const aborted = [];
  const url = "https://example.invalid/series.json";
  window.vega.loader = ({ http: { signal } }) => ({
    load: url => new Promise((_, reject) => {
      requested.push(url);
      signal?.addEventListener("abort", () => { aborted.push(url); reject(signal.reason); }, { once: true });
    }),
  });
  window.vegaEmbed = (_, _spec, { loader }) => loader.load(url);

  const rendering = call("renderVegaCharts", preview);
  await flush();
  assert.deepEqual(requested, [url]);
  call("applyPreviewBodyPatch", preview, { before: 1, start: 0, delete: 1, insert: 0 }, 2);
  await rendering;
  assert.deepEqual(aborted, [url]);
});

test("an eager Vega render accepts a top-level chart and waits for its completed view", async () => {
  const figure = chart("export");
  const preview = new Element("main", {}, [figure]);
  const { window, call } = runtime(preview);
  const { started, complete } = deferredCharts(window);
  let done = false;
  const rendering = call("renderVegaCharts", figure).then(() => { done = true; });
  await flush();
  assert.deepEqual(started, ["export"]);
  assert.equal(done, false);
  complete("export");
  await rendering;
  assert.equal(figure.dataset.vegaDone, "rendered");
});

test("Vega ready discovers the initial document once and page unload releases a completed view", async () => {
  const initial = chart("initial");
  const preview = new Element("main", { "data-live-preview": "" }, [initial]);
  const { window, call } = runtime(preview);
  const { started, complete, finished } = deferredCharts(window);
  await call("renderVegaCharts", []);
  window.dispatchEvent(new Event("cyberwriter:vega-ready"));
  await flush();
  assert.deepEqual(started, ["initial"]);
  complete("initial");
  await flush();

  const unrelated = chart("unrelated");
  const inserted = chart("inserted");
  preview.append(unrelated, inserted);
  window.dispatchEvent(new Event("cyberwriter:vega-ready"));
  const rendering = call("renderVegaCharts", [inserted], { prioritizeViewport: true });
  await flush();
  assert.deepEqual(started, ["initial", "inserted"]);
  window.dispatchEvent(new Event("pagehide"));
  assert.deepEqual(finished, ["initial"]);
  complete("inserted");
  await rendering;
  await flush();
  assert.deepEqual(finished, ["initial", "inserted"]);
});

test("charts still read CSV after the Vega library is replaced", async () => {
  const first = chart("before"), second = chart("after");
  const preview = new Element("main", {}, [first, second]);
  const { window, call } = runtime(preview);
  const parsed = [];
  window.d3 = { dsvFormat: delimiter => ({ parseRows: text => text.split("\n").map(row => row.split(delimiter)) }) };
  function installVega() {
    const formats = new Map();
    window.vega = { parse() {}, formats: (kind, read) => formats.set(kind, read), loader: () => ({ load() {} }) };
    window.vegaEmbed = async () => {
      const [row] = formats.get("csv")("Item,Amount\nCoffee,3", {});
      parsed.push(`${row.Item} ${row.Amount}`);
      return { finalize() {} };
    };
  }

  installVega();
  await call("renderVegaCharts", first);
  assert.equal(first.dataset.vegaDone, "rendered");
  installVega();
  await call("renderVegaCharts", second);
  assert.equal(second.dataset.vegaDone, "rendered");
  assert.deepEqual(parsed, ["Coffee 3", "Coffee 3"]);
});

test("Mermaid ready scans the document once and updates only newly inserted scopes", async () => {
  const original = diagram("graph TD; A-->B");
  const unrelated = diagram("graph TD; C-->D");
  const inserted = diagram("graph TD; E-->F");
  const later = diagram("graph TD; G-->H");
  const preview = new Element("main", {}, [original]);
  const { window, call } = runtime(preview);
  const started = [];
  let settle;
  window.mermaid = { initialize() {}, render: (_, source) => {
    started.push(source);
    return new Promise(resolve => { settle = () => resolve({ svg: "<svg></svg>" }); });
  } };

  window.dispatchEvent(new Event("cyberwriter:mermaid-ready"));
  await flush();
  assert.deepEqual(started, [original.textContent]);
  preview.append(unrelated, inserted, later);
  call("renderDiagrams", [inserted]);
  call("renderDiagrams", [later]);
  settle();
  await flush();
  assert.deepEqual(started, [original.textContent, inserted.textContent]);
  settle();
  await flush();
  assert.deepEqual(started, [original.textContent, inserted.textContent, later.textContent]);
  settle();
  await flush();
  window.dispatchEvent(new Event("cyberwriter:mermaid-ready"));
  await flush();
  assert.equal(later.dataset.mermaidState, "rendered");
  assert.equal(unrelated.dataset.mermaidState, undefined);
});

