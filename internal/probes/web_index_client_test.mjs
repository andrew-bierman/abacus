import assert from "node:assert/strict";
import fs from "node:fs";
import path from "node:path";
import test from "node:test";
import vm from "node:vm";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const htmlPath = path.join(here, "web_assets", "index.html");
const html = fs.readFileSync(htmlPath, "utf8");
const scriptMatch = html.match(/<script>([\s\S]*?)<\/script>/);
assert.ok(scriptMatch, "index.html must contain an inline script");
const inlineScript = scriptMatch[1];

const ELEMENT_IDS = [
  "host-pill", "health-pill", "updated-pill", "host-pills",
  "attention-only-toggle", "auto-refresh-toggle", "refresh-btn", "token-toggle-btn",
  "auth-bar", "auth-message", "auth-form", "token-input", "token-clear-btn",
  "rail-count", "rail-list", "hosts-summary", "lanes-grid", "spend-total-pill",
  "quota-spend-body", "card-search", "card-stale-toggle", "cards-count", "cards-grid",
  "task-search", "task-status-filter", "tasks-thead-row", "tasks-count", "tasks-tbody",
  "drawer-backdrop", "detail-drawer", "drawer-title", "drawer-subtitle",
  "drawer-actions", "drawer-body", "drawer-close-btn", "toast"
];

class ClassList {
  constructor(el) {
    this.el = el;
    this.names = new Set();
  }
  add(...names) {
    for (const n of names) if (n) this.names.add(n);
  }
  remove(...names) {
    for (const n of names) this.names.delete(n);
  }
  contains(name) {
    return this.names.has(name);
  }
  toggle(name) {
    if (this.names.has(name)) {
      this.names.delete(name);
      return false;
    }
    this.names.add(name);
    return true;
  }
}

class Element {
  constructor(tag, NS = null) {
    this.tagName = String(tag).toUpperCase();
    this.namespaceURI = NS;
    this.children = [];
    this.parentNode = null;
    this.attributes = Object.create(null);
    this.style = {};
    this.classList = new ClassList(this);
    this.listeners = Object.create(null);
    this._textContent = "";
    this.value = "";
    this.checked = false;
    this.type = "";
    this.open = false;
    this.id = "";
    this._rect = { left: 0, top: 0, width: 0, height: 0 };
    this._ctm = null;
  }
  get className() {
    return Array.from(this.classList.names).join(" ");
  }
  set className(value) {
    this.classList.names = new Set(String(value || "").split(/\s+/).filter(Boolean));
  }
  get firstChild() {
    return this.children[0] || null;
  }
  get textContent() {
    return this._textContent;
  }
  set textContent(value) {
    this._textContent = value === null || value === undefined ? "" : String(value);
  }
  appendChild(child) {
    child.parentNode = this;
    this.children.push(child);
    return child;
  }
  removeChild(child) {
    const idx = this.children.indexOf(child);
    if (idx >= 0) {
      this.children.splice(idx, 1);
      child.parentNode = null;
    }
    return child;
  }
  setAttribute(name, value) {
    this.attributes[name] = String(value);
    if (name === "id") this.id = String(value);
    if (name === "class") this.className = String(value);
  }
  getAttribute(name) {
    return Object.prototype.hasOwnProperty.call(this.attributes, name) ? this.attributes[name] : null;
  }
  addEventListener(type, fn) {
    (this.listeners[type] || (this.listeners[type] = [])).push(fn);
  }
  dispatch(type, event = {}) {
    const evt = {
      type,
      preventDefault() {},
      stopPropagation() {},
      target: this,
      ...event
    };
    for (const fn of this.listeners[type] || []) fn(evt);
  }
  focus() {}
  blur() {}
  getBoundingClientRect() {
    return this._rect;
  }
  getScreenCTM() {
    return this._ctm;
  }
  createSVGPoint() {
    return {
      x: 0,
      y: 0,
      matrixTransform(m) {
        return {
          x: m.a * this.x + m.c * this.y + m.e,
          y: m.b * this.x + m.d * this.y + m.f
        };
      }
    };
  }
  querySelectorAll(selector) {
    if (selector === "th[data-sort]") {
      return walk(this, (el) => el.tagName === "TH" && el.getAttribute("data-sort") !== null);
    }
    throw new Error("unsupported selector: " + selector);
  }
}

function walk(root, predicate, out = []) {
  for (const child of root.children) {
    if (predicate(child)) out.push(child);
    walk(child, predicate, out);
  }
  return out;
}

function textOf(el) {
  let out = el._textContent || "";
  for (const child of el.children) {
    const t = textOf(child);
    if (t) out += (out ? " " : "") + t;
  }
  return out;
}

function createDocument() {
  const byId = new Map();
  for (const id of ELEMENT_IDS) {
    const el = new Element("div");
    el.setAttribute("id", id);
    byId.set(id, el);
  }
  const autoRefresh = byId.get("auto-refresh-toggle");
  autoRefresh.checked = true;
  const statusFilter = byId.get("task-status-filter");
  statusFilter.value = "all";
  const thead = byId.get("tasks-thead-row");
  for (const key of ["priority", "id", "title", "status", "type", "assignee", "updated"]) {
    const th = new Element("th");
    th.setAttribute("data-sort", key);
    thead.appendChild(th);
  }
  const docListeners = Object.create(null);
  const document = {
    getElementById(id) {
      return byId.get(id) || null;
    },
    createElement(tag) {
      return new Element(tag);
    },
    createElementNS(ns, tag) {
      return new Element(tag, ns);
    },
    addEventListener(type, fn) {
      (docListeners[type] || (docListeners[type] = [])).push(fn);
    }
  };
  return { document, byId };
}

function okResponse(data) {
  return {
    ok: true,
    status: 200,
    async json() {
      return data;
    }
  };
}

function notFoundResponse() {
  return {
    ok: false,
    status: 404,
    async json() {
      return { error: "not found" };
    }
  };
}

function makeCtm({ rectLeft, rectTop, width, height }) {
  // SVG viewBox is 0 0 180 38 with default preserveAspectRatio="xMidYMid meet".
  const scale = Math.min(width / 180, height / 38);
  const offsetX = (width - 180 * scale) / 2;
  const offsetY = (height - 38 * scale) / 2;
  const a = scale;
  const e = rectLeft + offsetX;
  const f = rectTop + offsetY;
  return {
    a,
    b: 0,
    c: 0,
    d: scale,
    e,
    f,
    inverse() {
      return {
        a: 1 / a,
        b: 0,
        c: 0,
        d: 1 / scale,
        e: -e / a,
        f: -f / scale
      };
    }
  };
}

function clientXForSvgX(ctm, svgX) {
  return ctm.a * svgX + ctm.e;
}

function baseFixture() {
  return {
    "/healthz": { ok: true, host: "nucbox" },
    "/quota": { host: "nucbox", entries: [] },
    "/spend": { host: "nucbox", entries: [] },
    "/tasks": {
      host: "nucbox",
      entries: [
        { id: "t-1", title: "Blocked task", status: "blocked", priority: 1, updated_at: "2026-12-30T10:00:00Z" },
        { id: "t-2", title: "Open task", status: "open", priority: 2, updated_at: "2026-12-30T11:00:00Z" }
      ]
    },
    "/factory": {
      host: "nucbox",
      offline_hosts: ["nucbox2"],
      attention: [
        { id: "ab-3", kind: "run", host: "nucbox", reason: "stalled", tone: "warn", detail: "stuck", since: "2026-12-30T09:00:00Z" }
      ],
      lanes: [
        {
          host: "nucbox",
          quota_summary: "Q 50%",
          spend_summary: "$1.20/hr",
          items: [
            { kind: "run", id: "ab-1", title: "Run one", host: "nucbox", state: "running", duration: "2m", actor: "alice", workflow: "deploy" },
            { kind: "run", id: "ab-2", title: "Blocked run", host: "nucbox", state: "blocked", stalled: true }
          ]
        },
        { host: "nucbox2", offline: true, items: [] }
      ]
    },
    "/cards": [
      { id: "normal", title: "Normal", host: "nucbox", tone: "ok" },
      { id: "stale", title: "Stale", host: "nucbox", stale: true, collected_at: "2026-12-30T10:00:00Z" },
      {
        id: "charts",
        title: "Charts",
        host: "nucbox",
        tone: "ok",
        blocks: [
          {
            type: "table",
            title: "Usage",
            columns: [
              { key: "name", label: "Name" },
              { key: "cost", label: "Cost", align: "right" }
            ],
            rows: [
              ["b", "$20"],
              ["a", "$3"],
              ["zero", "$0"],
              ["c", "$100"]
            ]
          },
          { type: "sparkline", label: "Trend", unit: "ms", tone: "ok", values: [5, 10, 15, 20, 25] }
        ]
      },
      { id: "warn", title: "Warn", host: "nucbox", tone: "warn" },
      { id: "danger", title: "Danger", host: "nucbox", tone: "danger", error: "boom" }
    ]
  };
}

function boot(fixture, fetchOverride) {
  const { document, byId } = createDocument();
  const fetchCalls = [];
  const clipboardWrites = [];
  const fetchImpl = async (url) => {
    fetchCalls.push(url);
    if (fetchOverride) {
      const overridden = fetchOverride(url);
      if (overridden) return overridden;
    }
    if (!Object.prototype.hasOwnProperty.call(fixture, url)) {
      return notFoundResponse();
    }
    return okResponse(fixture[url]);
  };
  const sandbox = {
    document,
    window: {
      location: { host: "localhost:8080", origin: "http://localhost:8080" },
      confirm: () => true,
      open: () => {}
    },
    navigator: {
      clipboard: {
        writeText(value) {
          clipboardWrites.push(String(value));
          return Promise.resolve();
        }
      }
    },
    sessionStorage: {
      _data: new Map(),
      getItem(k) {
        return this._data.has(k) ? this._data.get(k) : null;
      },
      setItem(k, v) {
        this._data.set(k, String(v));
      },
      removeItem(k) {
        this._data.delete(k);
      }
    },
    fetch: fetchImpl,
    setTimeout: () => 0,
    setInterval: () => 0,
    clearInterval: () => {},
    URL
  };
  vm.createContext(sandbox);
  vm.runInContext(inlineScript, sandbox, { filename: "index.html" });
  return { byId, document, fetchCalls, clipboardWrites };
}

async function settle() {
  await new Promise((resolve) => setImmediate(resolve));
  await new Promise((resolve) => setImmediate(resolve));
}

function cardsInGrid(byId) {
  return byId.get("cards-grid").children;
}

function cardTitle(card) {
  const title = walk(card, (el) => el.className.split(/\s+/).includes("card-title"))[0];
  return title ? textOf(title) : "";
}

function findCard(byId, title) {
  return cardsInGrid(byId).find((card) => cardTitle(card) === title);
}

test("client sorts cards, tables, exports JSON, scrubs letterboxed sparklines, and renders live factory lanes", async () => {
  const { byId, fetchCalls, clipboardWrites } = boot(baseFixture());
  await settle();

  assert.ok(fetchCalls.includes("/factory"), "client should fetch /factory");

  // Card severity sorting: danger > warn > stale > normal, with stable original order for ties.
  assert.deepEqual(
    cardsInGrid(byId).map(cardTitle),
    ["Danger", "Warn", "Stale", "Normal", "Charts"]
  );

  // Card JSON export copies the actual card payload.
  const dangerCard = findCard(byId, "Danger");
  const jsonBtn = walk(dangerCard, (el) => el.tagName === "BUTTON" && textOf(el) === "JSON")[0];
  assert.ok(jsonBtn, "card should have a JSON export button");
  jsonBtn.dispatch("click");
  await settle();
  assert.ok(clipboardWrites.length > 0, "JSON export should write to clipboard");
  const exported = JSON.parse(clipboardWrites[clipboardWrites.length - 1]);
  assert.equal(exported.id, "danger");
  assert.equal(exported.error, "boom");

  // Sortable card table: numeric/currency sorting, desc, and reset to original order.
  const chartsCard = findCard(byId, "Charts");
  const table = walk(chartsCard, (el) => el.tagName === "TABLE")[0];
  assert.ok(table, "charts card should render a table");
  const headers = walk(table, (el) => el.tagName === "TH");
  assert.equal(headers.length, 2);
  const tbody = walk(table, (el) => el.tagName === "TBODY")[0];
  const rowNames = () => tbody.children.map((tr) => textOf(tr.children[0]));
  assert.deepEqual(rowNames(), ["b", "a", "zero", "c"]);
  headers[1].dispatch("click");
  assert.deepEqual(rowNames(), ["zero", "a", "b", "c"]);
  assert.equal(headers[1].getAttribute("aria-sort"), "ascending");
  headers[1].dispatch("click");
  assert.deepEqual(rowNames(), ["c", "b", "a", "zero"]);
  assert.equal(headers[1].getAttribute("aria-sort"), "descending");
  headers[1].dispatch("click");
  assert.deepEqual(rowNames(), ["b", "a", "zero", "c"]);
  assert.equal(headers[1].getAttribute("aria-sort"), "none");

  // Sparkline scrubbing maps pointer coordinates through the SVG CTM despite letterboxing.
  const svg = walk(chartsCard, (el) => el.tagName === "SVG" && el.className.split(/\s+/).includes("spark-svg"))[0];
  assert.ok(svg, "sparkline should render an svg.spark-svg");
  const sparkBlock = svg.parentNode;
  const head = sparkBlock.children[0];
  const readout = head.children[1];
  assert.equal(textOf(readout), "25 ms");

  // Wide card: 600px rendered width means the 180-unit viewBox is centered at x=+210.
  const wideRect = { left: 100, top: 40, width: 600, height: 38 };
  svg._rect = wideRect;
  const wideCtm = makeCtm({ rectLeft: wideRect.left, rectTop: wideRect.top, width: wideRect.width, height: wideRect.height });
  svg._ctm = wideCtm;

  const guide = walk(svg, (el) => el.tagName === "LINE")[0];
  const dot = walk(svg, (el) => el.tagName === "CIRCLE")[0];
  assert.equal(guide.style.display, "none");
  assert.equal(dot.style.display, "none");

  // Point index 2 has svg x = 4 + (2 / 4) * 172 = 90.
  svg.dispatch("pointermove", { clientX: clientXForSvgX(wideCtm, 90), clientY: 55 });
  assert.equal(textOf(readout), "15 ms (#3/5)");
  assert.equal(dot.getAttribute("cx"), "90.0");
  assert.notEqual(guide.style.display, "none");
  assert.notEqual(dot.style.display, "none");

  // Drawn first/last points must be hit-testable directly, not only in the letterbox margins.
  svg.dispatch("pointermove", { clientX: clientXForSvgX(wideCtm, 4), clientY: 55 });
  assert.equal(textOf(readout), "5 ms (#1/5)");
  assert.equal(dot.getAttribute("cx"), "4.0");

  svg.dispatch("pointermove", { clientX: clientXForSvgX(wideCtm, 176), clientY: 55 });
  assert.equal(textOf(readout), "25 ms (#5/5)");
  assert.equal(dot.getAttribute("cx"), "176.0");

  // Margins outside the plot still clamp to the nearest endpoint.
  svg.dispatch("pointermove", { clientX: wideCtm.e + 1, clientY: 55 });
  assert.equal(textOf(readout), "5 ms (#1/5)");
  svg.dispatch("pointermove", { clientX: wideCtm.e + 179, clientY: 55 });
  assert.equal(textOf(readout), "25 ms (#5/5)");

  svg.dispatch("pointerleave");
  assert.equal(textOf(readout), "25 ms");
  assert.equal(guide.style.display, "none");
  assert.equal(dot.style.display, "none");

  // Narrow card: 90px wide scales the viewBox by 0.5 and letterboxes vertically.
  const narrowRect = { left: 20, top: 10, width: 90, height: 38 };
  svg._rect = narrowRect;
  const narrowCtm = makeCtm({ rectLeft: narrowRect.left, rectTop: narrowRect.top, width: narrowRect.width, height: narrowRect.height });
  svg._ctm = narrowCtm;
  svg.dispatch("pointermove", { clientX: clientXForSvgX(narrowCtm, 90), clientY: narrowRect.top + narrowRect.height / 2 });
  assert.equal(textOf(readout), "15 ms (#3/5)");
  assert.equal(dot.getAttribute("cx"), "90.0");

  // Live /factory lanes replace task-derived lanes and expose item details in the drawer.
  const lanes = byId.get("lanes-grid");
  const laneCards = walk(lanes, (el) => el.className.split(/\s+/).includes("lane-card"));
  assert.ok(laneCards.length >= 2, "factory lane items should render as lane cards");
  const runLane = laneCards.find((el) => textOf(el).includes("Run one"));
  assert.ok(runLane, "factory lane item title should render");
  assert.ok(textOf(lanes).includes("Q 50% · $1.20/hr"), "lane meta summaries should render");
  assert.ok(textOf(lanes).includes("Host unreachable"), "offline host lane should render");
  assert.equal(byId.get("hosts-summary").textContent, "2 hosts");

  runLane.dispatch("click");
  assert.equal(byId.get("drawer-title").textContent, "Run one");
  assert.ok(byId.get("detail-drawer").classList.contains("open"), "factory item click should open drawer");
  const drawerText = textOf(byId.get("drawer-body"));
  assert.ok(drawerText.includes("ab-1"), "drawer should show factory item id");
  assert.ok(drawerText.includes("alice"), "drawer should show factory item actor");
  assert.ok(drawerText.includes("deploy"), "drawer should show factory item workflow");

  const copyId = walk(byId.get("drawer-actions"), (el) => el.tagName === "BUTTON" && textOf(el) === "Copy ID")[0];
  assert.ok(copyId, "factory drawer should offer Copy ID");
  copyId.dispatch("click");
  await settle();
  assert.equal(clipboardWrites[clipboardWrites.length - 1], "ab-1");

  // Factory attention item in the rail is clickable and opens the factory drawer.
  const rail = byId.get("rail-list");
  const attention = walk(rail, (el) => el.className.split(/\s+/).includes("rail-item") && textOf(el).includes("ab-3"))[0];
  assert.ok(attention, "factory attention item should render in the rail");
  attention.dispatch("click");
  assert.equal(byId.get("drawer-title").textContent, "ab-3");
  assert.ok(textOf(byId.get("drawer-body")).includes("stalled"));
});

test("client treats a missing /factory endpoint as optional and keeps task lanes", async () => {
  const { byId, fetchCalls } = boot(
    {
      ...baseFixture(),
      "/tasks": {
        host: "nucbox",
        entries: [
          { id: "t-1", title: "Blocked task", status: "blocked", priority: 1, updated_at: "2026-12-30T10:00:00Z" },
          { id: "t-2", title: "Open task", status: "open", priority: 2, updated_at: "2026-12-30T11:00:00Z" }
        ]
      }
    },
    (url) => (url === "/factory" ? notFoundResponse() : null)
  );
  await settle();

  assert.ok(fetchCalls.includes("/factory"), "client should still probe /factory");
  const railText = textOf(byId.get("rail-list"));
  assert.ok(!railText.includes("/factory"), "404 /factory must not surface as a rail endpoint error");
  const lanesText = textOf(byId.get("lanes-grid"));
  assert.ok(lanesText.includes("In Progress"), "task-derived lanes should render when /factory is absent");
  assert.ok(lanesText.includes("Blocked"), "blocked task lane should render");
});
